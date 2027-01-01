// This file was changed for symplegate; see third_party/README.md.

package jsonschema

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/message"
)

func (sch *Schema) Validate(v any) error {
	return sch.validate(v, nil, nil, nil, false, nil, false, nil)
}

// ValidateFirst is Validate that stops at the first violation it finds. It
// still builds the error of that violation, with its location and kind, but
// no others: a value full of violations costs no more than a valid one.
// Properties are visited in the order of their names and items in the order
// of their index, so the same value gives the same violation each time.
//
// Changed for symplegate: ValidateFirst and the field firstOnly are new.
func (sch *Schema) ValidateFirst(v any) error {
	return sch.validate(v, nil, nil, nil, false, nil, true, nil)
}

// ErrTooManySchemas is the error of ValidateFirstWithin for a value whose
// check needs more work than it may do.
//
// Changed for symplegate: new, see ValidateFirstWithin.
var ErrTooManySchemas = errors.New("jsonschema: the check meets too many schemas")

// ValidateFirstWithin is ValidateFirst that stops once the check has done
// max units of work, and then returns ErrTooManySchemas. A unit is one of:
//   - a schema that the check meets, counted once for every value and every
//     path that leads to it;
//   - a name or an item that a keyword walks, also one that it only skips,
//     and a name or an item that unevaluatedProperties, unevaluatedItems or
//     a vocabulary keeps track of;
//   - a name that a keyword looks up;
//   - a value that uniqueItems hashes or compares;
//   - HashBytesPerUnit bytes of a name or string that a keyword hashes or
//     compares;
//   - BytesPerUnit bytes of a string that a length, format or content
//     keyword reads;
//   - StepsPerUnit steps of a pattern match of a CountedRegexp, which
//     charges them as the match goes and stops once the bound is spent;
//   - for a pattern of another Regexp, BytesPerUnit bytes of the string or
//     name, counted before the match begins.
//
// The costly kinds count more (see sameValueUnits): a schema that checks
// the same value as the schema it belongs to, and the scopes above it that
// its check of cycles walks, an error that the check builds, a name or an
// item copied for unevaluatedProperties or unevaluatedItems into a large
// map, the compares of a sort, a number read exactly, and a number of an
// enum or a const that is no float64. A keyword of a vocabulary may count
// its own work (ValidatorContext.Take).
//
// It also stops once ctx ends, and returns its error: it looks at ctx after
// every 1024 units, before each walk or read that takes more, and at each
// charge of a match.
//
// Changed for symplegate: new.
func (sch *Schema) ValidateFirstWithin(ctx context.Context, v any, max int64) error {
	_, err := sch.ValidateFirstLeft(ctx, v, max)
	return err
}

// ValidateFirstLeft is ValidateFirstWithin that also returns the units of
// max that the check left, for a caller that checks several values on one
// bound: max less the units that the check did, below 0 once the bound is
// spent. The steps of a pattern match that make no whole unit are not
// carried over.
//
// Changed for symplegate: new.
func (sch *Schema) ValidateFirstLeft(ctx context.Context, v any, max int64) (int64, error) {
	l := &limit{ctx: ctx, left: max, look: lookEvery}
	err := sch.validate(v, nil, nil, nil, false, nil, true, l)
	if l.err != nil {
		return l.left, l.err
	}
	return l.left, err
}

// BytesPerUnit is the part of a string that counts as one unit of work
// when a keyword reads it (changed for symplegate, see ValidateFirstWithin).
const BytesPerUnit = 16

// lookEvery is the work between two looks at the context (changed for
// symplegate).
const lookEvery = 1024

// limit counts the work of a check.
//
// Changed for symplegate: new, see ValidateFirstWithin.
type limit struct {
	ctx   context.Context
	left  int64 // the units that the check may still do
	look  int64 // the units until the next look at ctx
	steps int64 // the steps of pattern matches not yet counted as a unit
	err   error
}

// take counts n units and reports whether the check may go on. Once it may
// not, every later call says so: a not or an anyOf that turns the failure
// into a pass cannot let the check go on.
func (l *limit) take(n int64) bool {
	if l == nil {
		return true
	}
	if l.err != nil {
		return false
	}
	l.left -= n
	l.look -= n
	switch {
	case l.left < 0:
		l.err = ErrTooManySchemas
	case l.look <= 0:
		l.look = lookEvery
		l.err = l.ctx.Err()
	}
	return l.err == nil
}

// spent reports whether the check may not go on (changed for symplegate).
// validateSelf, validateVal and validateValue then fail before unevalFrom
// copies the names or items of the value, so the members of an anyOf, a
// oneOf or a dependentSchemas and the items of a contains that follow cost
// almost nothing. contains stops at its next item, and unevalValidate fails
// before it sorts the names or items that are left.
func (l *limit) spent() bool { return l != nil && l.err != nil }

// take counts n units of work of the check of vd's value. Once the limit is
// spent, the value fails, and ValidateFirstWithin returns the error of the
// limit in place of the violation.
func (vd *validator) take(n int) bool {
	if vd.limit.take(int64(n)) {
		return true
	}
	vd.addError(&kind.FalseSchema{})
	return false
}

// share gives the units for reading a string (changed for symplegate).
func share(s string) int { return len(s) / BytesPerUnit }

// StepsPerUnit is the number of steps of a pattern match that count as one
// unit of work (changed for symplegate, see CountedRegexp). A step took 2.2
// to 4.4 ns in the NFA of Go's matcher and up to 8 ns in its onepass
// machine (spec 010, Memory).
const StepsPerUnit = 8

// Charge counts the steps of a match of a CountedRegexp, StepsPerUnit for
// a unit, and keeps the rest for the next charge, so that the steps of the
// check count the same however its matches split them. It looks at ctx
// each time, so that a match ends at the time limit too, and reports
// whether the match may go on (changed for symplegate).
func (l *limit) Charge(steps int) bool {
	if l.err != nil {
		return false
	}
	l.steps += int64(steps)
	n := l.steps / StepsPerUnit
	l.steps -= n * StepsPerUnit
	if l.left -= n; l.left < 0 {
		l.err = ErrTooManySchemas
		return false
	}
	l.look = lookEvery
	l.err = l.ctx.Err()
	return l.err == nil
}

// match reports whether s matches re (changed for symplegate). A
// CountedRegexp charges the steps of its match to the limit as they come,
// and stops once it is spent. Any other Regexp counts the share of the
// bytes of s before its match begins, because that match cannot be
// stopped. Once the limit is spent, the value fails, and ok is false.
func (vd *validator) match(re Regexp, s string) (matched, ok bool) {
	if vd.limit == nil {
		return re.MatchString(s), true
	}
	if counted, isCounted := re.(CountedRegexp); isCounted && !vd.limit.spent() {
		matched, ok = counted.MatchStringCounted(s, vd.limit)
	} else if ok = vd.limit.take(int64(share(s))); ok {
		matched = re.MatchString(s)
	}
	if !ok {
		vd.addError(&kind.FalseSchema{})
	}
	return matched, ok
}

// HashBytesPerUnit is the part of a string or a name that counts as one
// unit of work when a keyword hashes or compares it, which is much faster
// than a pattern reads it (changed for symplegate, see ValidateFirstWithin).
const HashBytesPerUnit = 256

// hashShare gives the units for hashing or comparing a string (changed for
// symplegate).
func hashShare(s string) int { return len(s) / HashBytesPerUnit }

// lookups gives the units of looking up names in an object for required or
// dependentRequired: one for each name, and the share of the bytes of each
// that the lookup hashes (changed for symplegate). A lookup in a map of
// 690,000 names took about as long as a unit (spec 010, Memory).
func lookups(names []string) int {
	n := len(names)
	for _, name := range names {
		n += hashShare(name)
	}
	return n
}

// The weights of the costly kinds of work (changed for symplegate, see
// ValidateFirstWithin): each counts as many units as it takes the time of
// one, so that a unit takes about the same time whatever its kind (spec
// 010, Memory).
const (
	// sameValueUnits are the units of a schema that checks the same value
	// as the schema it belongs to, through $ref, allOf, anyOf, oneOf,
	// not, if, then, else or dependentSchemas (validateSelf): it took two
	// to three times as long as a schema met on an item. The scopes that
	// its check of cycles walks count apart (scopesPerUnit).
	sameValueUnits = 2
	// errorUnits are the units of an error that the check builds, also
	// one that only says that a member does not apply.
	errorUnits = 3
	// largeCopyUnits are the units of a name or an index that the check
	// copies for unevaluatedProperties or unevaluatedItems (unevalFrom)
	// into a map of more than largeCopy: such a map no longer fits the
	// caches of the CPU. A name took 25 to 70 ns to copy into a map of up
	// to 262,144 names, and 79 to 128 ns into one of 400,000 to 690,000
	// (spec 010, Memory).
	largeCopyUnits = 3
	largeCopy      = 1 << 18
	// exactUnits are the units of a number that the check reads exactly,
	// as a big.Rat built from its decimal form, and of a multipleOf on that
	// path, each with more for the size of the number (exponentUnits) and
	// of the divisor.
	exactUnits = 4
	// comparesPerUnit is the number of compares of a sort that count as
	// one unit.
	comparesPerUnit = 4
	// scopesPerUnit is the number of scopes that checkCycle walks for one
	// unit. It walks every scope above the schema that validates the same
	// value, so the k-th schema of a chain of $ref or allOf on one value
	// walks k: a step took about 1.5 ns (spec 010, Memory).
	scopesPerUnit = 16
)

// sortUnits gives the units of the compares that putting n names or
// indexes in order takes, about n·log₂(n), beyond the walk of them
// (changed for symplegate).
func sortUnits(n int) int {
	if n < 2 {
		return 0
	}
	return n * (bits.Len(uint(n)) - 1) / comparesPerUnit
}

// orderUnits gives sortUnits(n) where ordered sorts, with sorted, and 0
// where it does not (changed for symplegate).
func orderUnits(n int, sorted bool) int {
	if !sorted {
		return 0
	}
	return sortUnits(n)
}

// width gives the units of walking the names of an object (nameUnits) or
// the items of an array, and 0 for any other value (changed for
// symplegate).
func width(v any) int {
	switch v := v.(type) {
	case map[string]any:
		return nameUnits(v)
	case []any:
		return len(v)
	}
	return 0
}

// nameUnits gives the units of walking the names of m: one for each name,
// and the share of its bytes that each lookup or copy of the name hashes
// (changed for symplegate).
func nameUnits[V any](m map[string]V) int {
	n := len(m)
	for k := range m {
		n += hashShare(k)
	}
	return n
}

// Changed for symplegate: the parameters firstOnly and limit.
func (sch *Schema) validate(v any, regexpEngine RegexpEngine, meta *Schema, resources map[jsonPointer]*resource, assertVocabs bool, vocabularies map[string]*Vocabulary, firstOnly bool, limit *limit) error {
	vd := validator{
		v:            v,
		vloc:         make([]string, 0, 8),
		sch:          sch,
		scp:          &scope{sch, "", 0, nil, 0},
		uneval:       unevalFrom(v, sch, false),
		errors:       nil,
		boolResult:   false,
		firstOnly:    firstOnly,
		limit:        limit,
		regexpEngine: regexpEngine,
		meta:         meta,
		resources:    resources,
		assertVocabs: assertVocabs,
		vocabularies: vocabularies,
	}
	if _, err := vd.validate(); err != nil {
		verr := err.(*ValidationError)
		var causes []*ValidationError
		if _, ok := verr.ErrorKind.(*kind.Group); ok {
			causes = verr.Causes
		} else {
			causes = []*ValidationError{verr}
		}
		return &ValidationError{
			SchemaURL:        sch.Location,
			InstanceLocation: nil,
			ErrorKind:        &kind.Schema{Location: sch.Location},
			Causes:           causes,
		}
	}

	return nil
}

type validator struct {
	v            any
	vloc         []string
	sch          *Schema
	scp          *scope
	uneval       *uneval
	errors       []*ValidationError
	boolResult   bool   // is interested to know valid or not (but not actuall error)
	firstOnly    bool   // changed for symplegate: stops at the first error, see ValidateFirst
	limit        *limit // changed for symplegate: see ValidateFirstWithin
	regexpEngine RegexpEngine

	// meta validation
	meta         *Schema                   // set only when validating with metaschema
	resources    map[jsonPointer]*resource // resources which should be validated with their dialect
	assertVocabs bool
	vocabularies map[string]*Vocabulary
}

func (vd *validator) validate() (*uneval, error) {
	s := vd.sch
	v := vd.v

	// Changed for symplegate: the limit of ValidateFirstWithin, one unit for
	// the schema, one for each name and item that unevalFrom has copied
	// for it, largeCopyUnits each in a map of more than largeCopy, and one
	// for each scopesPerUnit scopes that checkCycle walks below. The error
	// stands for ErrTooManySchemas or the end of the context, which
	// ValidateFirstWithin returns in its place.
	copied := int64(nameUnits(vd.uneval.props) + len(vd.uneval.items))
	if len(vd.uneval.props)+len(vd.uneval.items) > largeCopy {
		copied *= largeCopyUnits
	}
	if !vd.limit.take(1 + copied + int64(vd.scp.same/scopesPerUnit)) {
		return nil, vd.error(&kind.FalseSchema{})
	}

	// boolean --
	if s.Bool != nil {
		if *s.Bool {
			return vd.uneval, nil
		} else {
			return nil, vd.error(&kind.FalseSchema{})
		}
	}

	// check cycle --
	if scp := vd.scp.checkCycle(); scp != nil {
		return nil, vd.error(&kind.RefCycle{
			URL:              s.Location,
			KeywordLocation1: vd.scp.kwLoc(),
			KeywordLocation2: scp.kwLoc(),
		})
	}

	t := typeOf(v)
	if t == invalidType {
		return nil, vd.error(&kind.InvalidJsonValue{Value: v})
	}

	// type --
	if s.Types != nil && !s.Types.IsEmpty() {
		matched := s.Types.contains(t) || (s.Types.contains(integerType) && t == numberType && isInteger(v))
		if !matched {
			return nil, vd.error(&kind.Type{Got: t.String(), Want: s.Types.ToStrings()})
		}
	}

	// const --
	if s.Const != nil {
		// Changed for symplegate: as an enum of one member, see inEnum.
		var ok bool
		var k ErrorKind
		if s.constEnum != nil {
			ok, k = vd.inEnum(s.constEnum, v)
		} else {
			ok, k = equals(v, *s.Const)
		}
		if k != nil {
			return nil, vd.error(k)
		} else if !ok {
			return nil, vd.error(&kind.Const{Got: v, Want: *s.Const})
		}
	}

	// enum --
	if s.Enum != nil {
		matched := s.Enum.types.contains(typeOf(v))
		if matched {
			// Changed for symplegate: see inEnum.
			ok, k := vd.inEnum(s.Enum, v)
			if k != nil {
				return nil, vd.error(k)
			}
			matched = ok
		}
		if !matched {
			return nil, vd.error(&kind.Enum{Got: v, Want: s.Enum.Values})
		}
	}

	// format --
	if s.Format != nil {
		// Changed for symplegate: the format reads the string.
		if str, ok := v.(string); ok && !vd.limit.take(int64(share(str))) {
			return nil, vd.error(&kind.FalseSchema{})
		}
		var err error
		if s.Format.Name == "regex" && vd.regexpEngine != nil {
			err = vd.regexpEngine.validate(v)
		} else {
			err = s.Format.Validate(v)
		}
		if err != nil {
			return nil, vd.error(&kind.Format{Got: v, Want: s.Format.Name, Err: err})
		}
	}

	// $ref --
	if s.Ref != nil {
		err := vd.validateRef(s.Ref, "$ref")
		if s.DraftVersion < 2019 {
			return vd.uneval, err
		}
		if err != nil {
			vd.addErr(err)
		}
	}

	// type specific validations --
	// Changed for symplegate: skipped once an error stops the check.
	if !vd.stop() {
		switch v := v.(type) {
		case map[string]any:
			vd.objValidate(v)
		case []any:
			vd.arrValidate(v)
		case string:
			vd.strValidate(v)
		case json.Number, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			vd.numValidate(v)
		}
	}

	// Changed for symplegate: firstOnly stops here as boolResult does.
	if len(vd.errors) == 0 || !(vd.boolResult || vd.firstOnly) {
		if s.DraftVersion >= 2019 {
			vd.validateRefs()
		}
		vd.condValidate()

		// Changed for symplegate: with firstOnly the extensions run only if
		// no keyword before them failed, so that the first failure is the
		// one reported. Each may walk the names or items of the value, so
		// each counts them in the limit.
		for _, ext := range s.Extensions {
			if vd.stop() || !vd.take(width(v)) {
				break
			}
			ext.Validate(&ValidatorContext{vd}, v)
		}

		if s.DraftVersion >= 2019 {
			vd.unevalValidate()
		}
	}

	switch len(vd.errors) {
	case 0:
		return vd.uneval, nil
	case 1:
		return nil, vd.errors[0]
	default:
		verr := vd.error(&kind.Group{})
		verr.Causes = vd.errors
		return nil, verr
	}
}

func (vd *validator) objValidate(obj map[string]any) {
	s := vd.sch

	// minProperties --
	if s.MinProperties != nil {
		if len(obj) < *s.MinProperties {
			vd.addError(&kind.MinProperties{Got: len(obj), Want: *s.MinProperties})
		}
	}

	// maxProperties --
	if s.MaxProperties != nil {
		if len(obj) > *s.MaxProperties {
			vd.addError(&kind.MaxProperties{Got: len(obj), Want: *s.MaxProperties})
		}
	}

	// required --
	if len(s.Required) > 0 {
		// Changed for symplegate: the lookups count in the limit.
		if !vd.take(lookups(s.Required)) {
			return
		}
		if missing := vd.findMissing(obj, s.Required); missing != nil {
			vd.addError(&kind.Required{Missing: missing})
		}
	}

	// Changed for symplegate: stop() instead of boolResult alone.
	if vd.stop() {
		return
	}

	// dependencies --
	for pname, dep := range s.Dependencies {
		if _, ok := obj[pname]; ok {
			switch dep := dep.(type) {
			case []string:
				if missing := vd.findMissing(obj, dep); missing != nil {
					vd.addError(&kind.Dependency{Prop: pname, Missing: missing})
				}
			case *Schema:
				vd.addErr(vd.validateSelf(dep, "", false))
			}
		}
	}

	var additionalPros []string
	// Changed for symplegate: with firstOnly the names are visited in a
	// fixed order, so that the same value gives the same error and does the
	// same work each time, and stop() instead of boolResult alone. A schema
	// whose names meet only properties looks them up (walkDeclared); the
	// others walk the names of the object in the order of their bytes. The
	// names are walked only where one of these keywords is, because the walk
	// does nothing without them, and the walk counts in the limit, with the
	// share of the bytes of each name, and for each pattern of
	// patternProperties that a name is matched against, one more unit and
	// the work of the match (match).
	walk := len(s.Properties) > 0 || len(s.PatternProperties) > 0 || s.AdditionalProperties != nil
	if walk && vd.firstOnly && declaredOnly(s) {
		var ok bool
		if additionalPros, ok = vd.walkDeclared(obj); !ok {
			return
		}
		walk = false
	}
	if walk && !vd.take(nameUnits(obj)+orderUnits(len(obj), vd.firstOnly)) {
		return
	}
	walked := obj
	if !walk {
		walked = nil
	}
	names := ordered(obj, vd.firstOnly && walk)
	for pname, pvalue := range walked {
		if names != nil {
			pname, pvalue, names = names[0], obj[names[0]], names[1:]
		}
		if vd.stop() {
			return
		}
		evaluated := false

		// properties --
		if sch, ok := s.Properties[pname]; ok {
			evaluated = true
			vd.addErr(vd.validateVal(sch, pvalue, pname))
		}

		// patternProperties --
		if len(s.PatternProperties) > 0 && !vd.take(len(s.PatternProperties)) {
			return
		}
		for regex, sch := range s.PatternProperties {
			matched, ok := vd.match(regex, pname)
			if !ok {
				return
			}
			if matched {
				evaluated = true
				vd.addErr(vd.validateVal(sch, pvalue, pname))
			}
		}

		if !evaluated && s.AdditionalProperties != nil {
			evaluated = true
			switch additional := s.AdditionalProperties.(type) {
			case bool:
				if !additional {
					additionalPros = append(additionalPros, pname)
				}
			case *Schema:
				vd.addErr(vd.validateVal(additional, pvalue, pname))
			}
		}

		if evaluated {
			delete(vd.uneval.props, pname)
		}
	}
	// Changed for symplegate: the keywords after the names wait for them, so
	// that an error at a name comes first also when it is the last name.
	if vd.stop() {
		return
	}
	if len(additionalPros) > 0 {
		vd.addError(&kind.AdditionalProperties{Properties: additionalPros})
	}

	if s.DraftVersion == 4 {
		return
	}

	// propertyNames --
	if s.PropertyNames != nil {
		// Changed for symplegate: with firstOnly the names are visited in
		// order, the check stops at the first error, and the name is
		// checked with firstOnly as well. The walk and its sort count in
		// the limit.
		if !vd.take(nameUnits(obj) + orderUnits(len(obj), vd.firstOnly)) {
			return
		}
		names := ordered(obj, vd.firstOnly)
		for pname := range obj {
			if names != nil {
				pname, names = names[0], names[1:]
			}
			if vd.stop() {
				return
			}
			sch, meta, resources := s.PropertyNames, vd.meta, vd.resources
			res := vd.metaResource(sch)
			if res != nil {
				meta = res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
				sch = meta
			}
			if err := sch.validate(pname, vd.regexpEngine, meta, resources, vd.assertVocabs, vd.vocabularies, vd.firstOnly, vd.limit); err != nil {
				verr := err.(*ValidationError)
				// Changed for symplegate: a copy, as vd.error makes one, so
				// that validating later properties cannot overwrite it.
				verr.InstanceLocation = slices.Clone(vd.vloc)
				verr.SchemaURL = s.PropertyNames.Location
				verr.ErrorKind = &kind.PropertyNames{Property: pname}
				vd.addErr(verr)
			}
		}
	}

	if s.DraftVersion == 6 {
		return
	}

	// Changed for symplegate: as before additionalProperties.
	if vd.stop() {
		return
	}

	// dependentSchemas --
	for pname, sch := range s.DependentSchemas {
		if _, ok := obj[pname]; ok {
			vd.addErr(vd.validateSelf(sch, "", false))
		}
	}

	// Changed for symplegate: as before additionalProperties.
	if vd.stop() {
		return
	}

	// dependentRequired --
	// Changed for symplegate: the lookups of its names and of the names
	// that an entry requires count in the limit, as for required.
	if len(s.DependentRequired) > 0 && !vd.take(len(s.DependentRequired)) {
		return
	}
	for pname, reqd := range s.DependentRequired {
		if u := hashShare(pname); u > 0 && !vd.take(u) {
			return
		}
		if _, ok := obj[pname]; ok {
			if !vd.take(lookups(reqd)) {
				return
			}
			if missing := vd.findMissing(obj, reqd); missing != nil {
				vd.addError(&kind.DependentRequired{Prop: pname, Missing: missing})
			}
		}
	}
}

func (vd *validator) arrValidate(arr []any) {
	s := vd.sch

	// minItems --
	if s.MinItems != nil {
		if len(arr) < *s.MinItems {
			vd.addError(&kind.MinItems{Got: len(arr), Want: *s.MinItems})
		}
	}

	// maxItems --
	if s.MaxItems != nil {
		if len(arr) > *s.MaxItems {
			vd.addError(&kind.MaxItems{Got: len(arr), Want: *s.MaxItems})
		}
	}

	// uniqueItems --
	// Changed for symplegate: the values that it hashes and compares count
	// in the limit. Once the limit is spent, the result is of no use, but
	// ValidateFirstWithin returns the error of the limit in its place.
	if s.UniqueItems && len(arr) > 1 {
		i, j, k := duplicatesWithin(arr, vd.limit)
		if k != nil {
			vd.addError(k)
		} else if i != -1 {
			vd.addError(&kind.UniqueItems{Duplicates: [2]int{i, j}})
		}
	}

	if s.DraftVersion < 2020 {
		evaluated := 0

		// items --
		// Changed for symplegate: the loops end at stop(), and each walk of
		// the items counts in the limit, here and below.
		switch items := s.Items.(type) {
		case *Schema:
			if !vd.take(len(arr)) {
				return
			}
			for i, item := range arr {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(items, item, strconv.Itoa(i)))
			}
			evaluated = len(arr)
		case []*Schema:
			min := minInt(len(arr), len(items))
			if !vd.take(min) {
				return
			}
			for i, item := range arr[:min] {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(items[i], item, strconv.Itoa(i)))
			}
			evaluated = min
		}

		// additionalItems --
		if s.AdditionalItems != nil {
			switch additional := s.AdditionalItems.(type) {
			case bool:
				if !additional && evaluated != len(arr) {
					vd.addError(&kind.AdditionalItems{Count: len(arr) - evaluated})
				}
			case *Schema:
				if !vd.take(len(arr) - evaluated) { // changed for symplegate
					return
				}
				for i, item := range arr[evaluated:] {
					if vd.stop() { // changed for symplegate
						return
					}
					vd.addErr(vd.validateVal(additional, item, strconv.Itoa(evaluated+i)))
				}
			}
		}
	} else {
		evaluated := minInt(len(s.PrefixItems), len(arr))

		// prefixItems --
		// Changed for symplegate: this loop and the next end at stop(), and
		// each walk of the items counts in the limit.
		if !vd.take(evaluated) {
			return
		}
		for i, item := range arr[:evaluated] {
			if vd.stop() {
				return
			}
			vd.addErr(vd.validateVal(s.PrefixItems[i], item, strconv.Itoa(i)))
		}

		// items2020 --
		if s.Items2020 != nil {
			if !vd.take(len(arr) - evaluated) {
				return
			}
			for i, item := range arr[evaluated:] {
				if vd.stop() {
					return
				}
				vd.addErr(vd.validateVal(s.Items2020, item, strconv.Itoa(evaluated+i)))
			}
		}
	}

	// Changed for symplegate: contains waits for the items, so that an error
	// at an item comes first also when it is the last item.
	if vd.stop() {
		return
	}

	// contains --
	if s.Contains != nil {
		var errors []*ValidationError
		var matched []int

		// Changed for symplegate: with firstOnly the items are checked as
		// with boolResult and their errors are dropped. The violation is
		// contains at the array, and the items that fail it may be many.
		// The walk counts in the limit.
		if !vd.take(len(arr)) {
			return
		}
		boolResult := vd.boolResult
		vd.boolResult = boolResult || vd.firstOnly
		for i, item := range arr {
			// Changed for symplegate: see spent.
			if vd.limit.spent() {
				break
			}
			if err := vd.validateVal(s.Contains, item, strconv.Itoa(i)); err != nil {
				if !vd.firstOnly {
					errors = append(errors, err.(*ValidationError))
				}
			} else {
				matched = append(matched, i)
				if s.DraftVersion >= 2020 {
					delete(vd.uneval.items, i)
				}
			}
		}
		vd.boolResult = boolResult

		// minContains --
		if s.MinContains != nil {
			if len(matched) < *s.MinContains {
				vd.addErrors(errors, &kind.MinContains{Got: matched, Want: *s.MinContains})
			}
		} else if len(matched) == 0 {
			vd.addErrors(errors, &kind.Contains{})
		}

		// maxContains --
		if s.MaxContains != nil {
			if len(matched) > *s.MaxContains {
				vd.addError(&kind.MaxContains{Got: matched, Want: *s.MaxContains})
			}
		}
	}
}

func (vd *validator) strValidate(str string) {
	s := vd.sch

	// Changed for symplegate: each keyword that reads the string counts its
	// share in the limit, and a pattern the work of its match, below.
	reads := 0
	for _, read := range []bool{s.MinLength != nil || s.MaxLength != nil, s.ContentEncoding != nil || s.ContentMediaType != nil} {
		if read {
			reads++
		}
	}
	if reads > 0 && !vd.take(reads*share(str)) {
		return
	}

	// Changed for symplegate: counted in the string, without a copy.
	strLen := -1
	if s.MinLength != nil || s.MaxLength != nil {
		strLen = utf8.RuneCountInString(str)
	}

	// minLength --
	if s.MinLength != nil {
		if strLen < *s.MinLength {
			vd.addError(&kind.MinLength{Got: strLen, Want: *s.MinLength})
		}
	}

	// maxLength --
	if s.MaxLength != nil {
		if strLen > *s.MaxLength {
			vd.addError(&kind.MaxLength{Got: strLen, Want: *s.MaxLength})
		}
	}

	// pattern --
	// Changed for symplegate: with firstOnly, pattern does not run once
	// minLength or maxLength has failed. The length keyword comes first by
	// name, so it is the one reported, and the match costs nothing then.
	// The match counts its work in the limit (match).
	if s.Pattern != nil && !(vd.firstOnly && len(vd.errors) > 0) {
		matched, ok := vd.match(s.Pattern, str)
		if !ok {
			return
		}
		if !matched {
			vd.addError(&kind.Pattern{Got: str, Want: s.Pattern.String()})
		}
	}

	if s.DraftVersion == 6 {
		return
	}

	var err error

	// contentEncoding --
	// Changed for symplegate: the bytes of the string are copied only for
	// contentMediaType, the one keyword that reads them. The release copied
	// every string, so a long one took twice its size.
	var decoded []byte
	if s.ContentEncoding == nil && s.ContentMediaType != nil {
		decoded = []byte(str)
	}
	if s.ContentEncoding != nil {
		decoded, err = s.ContentEncoding.Decode(str)
		if err != nil {
			decoded = nil
			vd.addError(&kind.ContentEncoding{Want: s.ContentEncoding.Name, Err: err})
		}
	}

	var deserialized *any
	if decoded != nil && s.ContentMediaType != nil {
		if s.ContentSchema == nil {
			err = s.ContentMediaType.Validate(decoded)
		} else {
			var value any
			value, err = s.ContentMediaType.UnmarshalJSON(decoded)
			if err == nil {
				deserialized = &value
			}
		}
		if err != nil {
			vd.addError(&kind.ContentMediaType{
				Got:  decoded,
				Want: s.ContentMediaType.Name,
				Err:  err,
			})
		}
	}

	if deserialized != nil && s.ContentSchema != nil {
		sch, meta, resources := s.ContentSchema, vd.meta, vd.resources
		res := vd.metaResource(sch)
		if res != nil {
			meta = res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
			sch = meta
		}
		// Changed for symplegate: the arguments vd.firstOnly and vd.limit.
		if err = sch.validate(*deserialized, vd.regexpEngine, meta, resources, vd.assertVocabs, vd.vocabularies, vd.firstOnly, vd.limit); err != nil {
			verr := err.(*ValidationError)
			// Changed for symplegate: a copy, as for propertyNames.
			verr.InstanceLocation = slices.Clone(vd.vloc)
			verr.SchemaURL = s.Location
			verr.ErrorKind = &kind.ContentSchema{}
			vd.addErr(verr)
		}
	}
}

// numFloats holds the bounds of a schema as float64, for the fast paths of
// numValidate (changed for symplegate).
type numFloats struct {
	minimum, maximum, exclusiveMinimum, exclusiveMaximum numBound
	// multipleOf is the divisor if it is an integer below 2^53, else 0.
	multipleOf float64
	// divisorUnits is the share of the digits of the divisor, see
	// exactUnits.
	divisorUnits int64
}

// numBound is a bound rounded to the nearest float64.
type numBound struct {
	rounded float64
	// shortest reports whether the bound is the shortest decimal form of
	// rounded. A float64 equal to rounded then equals the bound, because
	// the check compares the shortest decimal form of the float64 with it.
	// Such are 0, an integer below 2^53, 0.5 and 0.01.
	shortest bool
}

// floatsOf rounds the bounds of a schema to the nearest float64 (changed
// for symplegate).
func floatsOf(s *Schema) numFloats {
	var f numFloats
	for _, b := range []struct {
		r  *big.Rat
		to *numBound
	}{{s.Minimum, &f.minimum}, {s.Maximum, &f.maximum}, {s.ExclusiveMinimum, &f.exclusiveMinimum}, {s.ExclusiveMaximum, &f.exclusiveMaximum}} {
		if b.r != nil {
			b.to.rounded, _ = b.r.Float64()
			d, ok := new(big.Rat).SetString(strconv.FormatFloat(b.to.rounded, 'g', -1, 64))
			b.to.shortest = ok && d.Cmp(b.r) == 0
		}
	}
	if m := s.MultipleOf; m != nil {
		f.divisorUnits = int64(len(m.Num().String())+len(m.Denom().String())) / digitsPerUnit
		if m.IsInt() && m.Num().IsInt64() {
			if n := m.Num().Int64(); n > 0 && n < 1<<53 {
				f.multipleOf = float64(n)
			}
		}
	}
	return f
}

// digitsPerUnit is the part of the exponent or of the digits of a number
// read exactly that counts as one more unit, see exactUnits (changed for
// symplegate).
const digitsPerUnit = 16

// exponentUnits gives the units for the exponent of a number that the check
// reads exactly, beyond exactUnits: one for each digitsPerUnit of its
// decimal exponent, and for a number that is no float64 of its digits too
// (changed for symplegate). A big.Rat of 17 digits took 160 ns to read with
// an exponent near 0, 410 ns near -30 and 690 ns near -300.
func exponentUnits(v any) int64 {
	var text string
	switch v := v.(type) {
	case float64:
		_, e := math.Frexp(v)
		return int64(abs(e)) * 30103 / 100000 / digitsPerUnit // log10(2) of the binary exponent
	case json.Number:
		text = string(v)
	default:
		text = fmt.Sprint(v)
	}
	n := int64(len(text))
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		e, _ := strconv.ParseInt(strings.TrimPrefix(text[i+1:], "+"), 10, 64)
		n += int64(abs(e))
	}
	return n / digitsPerUnit
}

func abs[T int | int64](x T) T {
	if x < 0 {
		return -x
	}
	return x
}

func (vd *validator) numValidate(v any) {
	s := vd.sch

	// Changed for symplegate: the exact number counts in the limit, see
	// exactUnits. Once the limit is spent, it is not built: the check
	// fails anyway, and a json.Number of a large exponent took long.
	var numVal *big.Rat
	num := func() *big.Rat {
		if numVal == nil {
			if vd.limit.take(exactUnits + exponentUnits(v)) {
				numVal, _ = new(big.Rat).SetString(fmt.Sprintf("%v", v))
			}
			if numVal == nil {
				numVal = new(big.Rat)
			}
		}
		return numVal
	}

	// changed for symplegate: a float64 is compared with the bound rounded
	// to float64 first. Rounding never reverses an order, so a float64
	// below or above the rounded bound has its decimal form below or above
	// the bound itself. A float64 equal to the rounded bound equals the
	// bound if the bound is the shortest decimal form of the float64; only
	// otherwise does it need the exact comparison, as in the release.
	f, isFloat := v.(float64)
	cmp := func(bound *big.Rat, rounded numBound) int {
		switch {
		case isFloat && f < rounded.rounded:
			return -1
		case isFloat && f > rounded.rounded:
			return 1
		case isFloat && rounded.shortest:
			return 0
		}
		return num().Cmp(bound)
	}

	// minimum --
	if s.Minimum != nil && cmp(s.Minimum, s.floats.minimum) < 0 {
		vd.addError(&kind.Minimum{Got: num(), Want: s.Minimum})
	}

	// maximum --
	if s.Maximum != nil && cmp(s.Maximum, s.floats.maximum) > 0 {
		vd.addError(&kind.Maximum{Got: num(), Want: s.Maximum})
	}

	// exclusiveMinimum
	if s.ExclusiveMinimum != nil && cmp(s.ExclusiveMinimum, s.floats.exclusiveMinimum) <= 0 {
		vd.addError(&kind.ExclusiveMinimum{Got: num(), Want: s.ExclusiveMinimum})
	}

	// exclusiveMaximum
	if s.ExclusiveMaximum != nil && cmp(s.ExclusiveMaximum, s.floats.exclusiveMaximum) >= 0 {
		vd.addError(&kind.ExclusiveMaximum{Got: num(), Want: s.ExclusiveMaximum})
	}

	// multipleOf
	if s.MultipleOf != nil {
		// changed for symplegate: math.Mod is exact, and below 2^53 a
		// float64 has a fraction exactly when its decimal form has one, so
		// an integer divisor divides both alike. The quotient counts
		// exactUnits and half the share of the exponent of the number and
		// of the digits of the divisor: dividing 1.2345678901234567e-300
		// by 1e-316 took 490 ns.
		if d := s.floats.multipleOf; isFloat && d != 0 && math.Abs(f) < 1<<53 {
			if math.Mod(f, d) != 0 {
				vd.addError(&kind.MultipleOf{Got: num(), Want: s.MultipleOf})
			}
		} else if n := num(); !vd.limit.take(exactUnits + (exponentUnits(v)+s.floats.divisorUnits)/2) {
			vd.addError(&kind.FalseSchema{})
		} else if !new(big.Rat).Quo(n, s.MultipleOf).IsInt() {
			vd.addError(&kind.MultipleOf{Got: num(), Want: s.MultipleOf})
		}
	}
}

func (vd *validator) condValidate() {
	s := vd.sch

	// not --
	if s.Not != nil {
		if vd.validateSelf(s.Not, "", true) == nil {
			vd.addError(&kind.Not{})
		}
	}

	// allOf --
	if len(s.AllOf) > 0 {
		var errors []*ValidationError
		for _, sch := range s.AllOf {
			if err := vd.validateSelf(sch, "", false); err != nil {
				errors = append(errors, err.(*ValidationError))
				if vd.boolResult || vd.firstOnly { // changed for symplegate
					break
				}
			}
		}
		if len(errors) != 0 {
			vd.addErrors(errors, &kind.AllOf{})
		}
	}

	// anyOf
	if len(s.AnyOf) > 0 {
		var matched bool
		var errors []*ValidationError
		for _, sch := range s.AnyOf {
			// Changed for symplegate: with firstOnly a member is checked as
			// with boolResult, see walkDeclared: the error is anyOf at the
			// value, and the errors of the members are only its causes.
			if err := vd.validateSelf(sch, "", vd.firstOnly); err != nil {
				errors = append(errors, err.(*ValidationError))
			} else {
				matched = true
				// for uneval, all schemas must be evaluated
				if vd.uneval.isEmpty() {
					break
				}
			}
		}
		if !matched {
			vd.addErrors(errors, &kind.AnyOf{})
		}
	}

	// oneOf
	if len(s.OneOf) > 0 {
		var matched = -1
		var errors []*ValidationError
		for i, sch := range s.OneOf {
			// Changed for symplegate: as for anyOf.
			if err := vd.validateSelf(sch, "", matched != -1 || vd.firstOnly); err != nil {
				if matched == -1 {
					errors = append(errors, err.(*ValidationError))
				}
			} else {
				if matched == -1 {
					matched = i
				} else {
					vd.addError(&kind.OneOf{Subschemas: []int{matched, i}})
					break
				}
			}
		}
		if matched == -1 {
			vd.addErrors(errors, &kind.OneOf{Subschemas: nil})
		}
	}

	// if, then, else --
	if s.If != nil {
		if vd.validateSelf(s.If, "", true) == nil {
			if s.Then != nil {
				vd.addErr(vd.validateSelf(s.Then, "", false))
			}
		} else if s.Else != nil {
			vd.addErr(vd.validateSelf(s.Else, "", false))
		}
	}
}

func (vd *validator) unevalValidate() {
	s := vd.sch

	// Changed for symplegate: see spent. The check comes here after a
	// failure too, and after a not or an if that turned it into a pass, and
	// ordered would sort the names or items that are left.
	if vd.limit.spent() {
		vd.addError(&kind.FalseSchema{})
		return
	}

	// unevaluatedProperties
	// Changed for symplegate: with firstOnly this loop and the next visit the
	// names and indexes in order and end at stop().
	if obj, ok := vd.v.(map[string]any); ok && s.UnevaluatedProperties != nil {
		// Changed for symplegate: the sort counts in the limit; the names
		// counted when unevalFrom copied them.
		if !vd.take(orderUnits(len(vd.uneval.props), vd.firstOnly)) {
			return
		}
		names := ordered(vd.uneval.props, vd.firstOnly)
		for pname := range vd.uneval.props {
			if names != nil {
				pname, names = names[0], names[1:]
			}
			if vd.stop() {
				break
			}
			if pvalue, ok := obj[pname]; ok {
				vd.addErr(vd.validateVal(s.UnevaluatedProperties, pvalue, pname))
			}
		}
		vd.uneval.props = nil
	}

	// unevaluatedItems
	if arr, ok := vd.v.([]any); ok && s.UnevaluatedItems != nil {
		if !vd.take(orderUnits(len(vd.uneval.items), vd.firstOnly)) { // changed for symplegate
			return
		}
		indexes := ordered(vd.uneval.items, vd.firstOnly)
		for i := range vd.uneval.items {
			if indexes != nil {
				i, indexes = indexes[0], indexes[1:]
			}
			if vd.stop() {
				break
			}
			vd.addErr(vd.validateVal(s.UnevaluatedItems, arr[i], strconv.Itoa(i)))
		}
		vd.uneval.items = nil
	}
}

// validation helpers --

func (vd *validator) validateSelf(sch *Schema, refKw string, boolResult bool) error {
	// Changed for symplegate: see spent, and sameValueUnits; validate
	// counts the first unit.
	if vd.limit.spent() || !vd.limit.take(sameValueUnits-1) {
		return vd.error(&kind.FalseSchema{})
	}
	scp := vd.scp.child(sch, refKw, vd.scp.vid)
	uneval := unevalFrom(vd.v, sch, !vd.uneval.isEmpty())
	subvd := validator{
		v:            vd.v,
		vloc:         vd.vloc,
		sch:          sch,
		scp:          scp,
		uneval:       uneval,
		errors:       nil,
		boolResult:   vd.boolResult || boolResult,
		firstOnly:    vd.firstOnly, // changed for symplegate
		limit:        vd.limit,     // changed for symplegate
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	uneval, err := subvd.validate()
	if err == nil {
		vd.uneval.merge(uneval)
	}
	return err
}

func (vd *validator) validateVal(sch *Schema, v any, vtok string) error {
	// Changed for symplegate: see spent.
	if vd.limit.spent() {
		return vd.error(&kind.FalseSchema{})
	}
	vloc := append(vd.vloc, vtok)
	scp := vd.scp.child(sch, "", vd.scp.vid+1)
	uneval := unevalFrom(v, sch, false)
	subvd := validator{
		v:            v,
		vloc:         vloc,
		sch:          sch,
		scp:          scp,
		uneval:       uneval,
		errors:       nil,
		boolResult:   vd.boolResult,
		firstOnly:    vd.firstOnly, // changed for symplegate
		limit:        vd.limit,     // changed for symplegate
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	_, err := subvd.validate()
	return err
}

func (vd *validator) validateValue(sch *Schema, v any, vpath []string) error {
	// Changed for symplegate: see spent.
	if vd.limit.spent() {
		return vd.error(&kind.FalseSchema{})
	}
	vloc := append(vd.vloc, vpath...)
	scp := vd.scp.child(sch, "", vd.scp.vid+1)
	uneval := unevalFrom(v, sch, false)
	subvd := validator{
		v:            v,
		vloc:         vloc,
		sch:          sch,
		scp:          scp,
		uneval:       uneval,
		errors:       nil,
		boolResult:   vd.boolResult,
		firstOnly:    vd.firstOnly, // changed for symplegate
		limit:        vd.limit,     // changed for symplegate
		regexpEngine: vd.regexpEngine,
		meta:         vd.meta,
		resources:    vd.resources,
		assertVocabs: vd.assertVocabs,
		vocabularies: vd.vocabularies,
	}
	subvd.handleMeta()
	_, err := subvd.validate()
	return err
}

func (vd *validator) metaResource(sch *Schema) *resource {
	if sch != vd.meta {
		return nil
	}
	ptr := ""
	for _, tok := range vd.instanceLocation() {
		ptr += "/"
		ptr += escape(tok)
	}
	return vd.resources[jsonPointer(ptr)]
}

func (vd *validator) handleMeta() {
	res := vd.metaResource(vd.sch)
	if res == nil {
		return
	}
	sch := res.dialect.getSchema(vd.assertVocabs, vd.vocabularies)
	vd.meta = sch
	vd.sch = sch
}

// reference validation --

func (vd *validator) validateRef(sch *Schema, kw string) error {
	err := vd.validateSelf(sch, kw, false)
	if err != nil {
		refErr := vd.error(&kind.Reference{Keyword: kw, URL: sch.Location})
		verr := err.(*ValidationError)
		if _, ok := verr.ErrorKind.(*kind.Group); ok {
			refErr.Causes = verr.Causes
		} else {
			refErr.Causes = append(refErr.Causes, verr)
		}
		return refErr
	}
	return nil
}

func (vd *validator) resolveRecursiveAnchor(fallback *Schema) *Schema {
	sch := fallback
	scp := vd.scp
	for scp != nil {
		if scp.sch.resource.RecursiveAnchor {
			sch = scp.sch
		}
		scp = scp.parent
	}
	return sch
}

func (vd *validator) resolveDynamicAnchor(name string, fallback *Schema) *Schema {
	sch := fallback
	scp := vd.scp
	for scp != nil {
		if dsch, ok := scp.sch.resource.dynamicAnchors[name]; ok {
			sch = dsch
		}
		scp = scp.parent
	}
	return sch
}

func (vd *validator) validateRefs() {
	// $recursiveRef --
	if sch := vd.sch.RecursiveRef; sch != nil {
		if sch.RecursiveAnchor {
			sch = vd.resolveRecursiveAnchor(sch)
		}
		vd.addErr(vd.validateRef(sch, "$recursiveRef"))
	}

	// $dynamicRef --
	if dref := vd.sch.DynamicRef; dref != nil {
		sch := dref.Ref // initial target
		if dref.Anchor != "" {
			// $dynamicRef includes anchor
			if sch.DynamicAnchor == dref.Anchor {
				// initial target has matching $dynamicAnchor
				sch = vd.resolveDynamicAnchor(dref.Anchor, sch)
			}
		}
		vd.addErr(vd.validateRef(sch, "$dynamicRef"))
	}
}

// stop reports whether the check of this value ends here: it found an
// error, and it wants only to know whether the value is valid, or only the
// first error.
//
// Changed for symplegate: stop and ordered are new.
func (vd *validator) stop() bool {
	return (vd.boolResult || vd.firstOnly) && len(vd.errors) > 0
}

// ordered gives the keys of m in order if sorted is set and m has more than
// one key, and nil otherwise. A loop over m then takes its keys from the
// result, so that it visits them in order without a second loop body.
func ordered[K cmp.Ordered, V any](m map[K]V, sorted bool) []K {
	if !sorted || len(m) < 2 {
		return nil
	}
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// declaredOnly reports whether the names of an object meet no schema but
// those of properties: s has properties, no patternProperties, and
// additionalProperties false or none (changed for symplegate). The compile
// has put the names of properties in order.
func declaredOnly(s *Schema) bool {
	if len(s.Properties) == 0 || len(s.PatternProperties) > 0 || len(s.propNames) != len(s.Properties) {
		return false
	}
	no, ok := s.AdditionalProperties.(bool)
	return s.AdditionalProperties == nil || (ok && !no)
}

// walkDeclared checks the names of obj against properties for a schema
// with declaredOnly, and gives the names that additionalProperties false
// refuses. ok is false once the check stops.
//
// It visits the declared names that obj has in the order of their bytes,
// which gives the same first error as a walk of all names in that order:
// the other names meet no schema. With boolResult, where no error is
// reported, the names whose schema has a const or an enum come first,
// because they decide most often that a member of a oneOf does not apply.
// The order needs no sort of the object: walkDeclared looks up the
// declared names, which are in order already, and counts each in the
// limit, or walks the names of the object if they are fewer, and counts
// them as the walk of the other schemas does.
//
// Changed for symplegate: new.
func (vd *validator) walkDeclared(obj map[string]any) (additional []string, ok bool) {
	s := vd.sch
	order, lookUp := s.propNames, true
	if len(obj) < len(order) {
		if !vd.take(nameUnits(obj)) {
			return nil, false
		}
		order, lookUp = make([]string, 0, len(obj)), false
		for pname := range obj {
			if _, ok := s.Properties[pname]; ok {
				order = append(order, pname)
			}
		}
		if !vd.take(sortUnits(len(order))) {
			return nil, false
		}
		slices.Sort(order)
	}
	passes := 1
	if vd.boolResult {
		passes = 2 // the names with a const or an enum first
	}
	found := 0
	for pass := 0; pass < passes; pass++ {
		for _, pname := range order {
			sch := s.Properties[pname]
			if passes == 2 && (pass == 0) != tagged(sch) {
				continue
			}
			if lookUp && !vd.take(1+hashShare(pname)) {
				return nil, false
			}
			pvalue, ok := obj[pname]
			if !ok {
				continue
			}
			found++
			vd.addErr(vd.validateVal(sch, pvalue, pname))
			delete(vd.uneval.props, pname)
			if vd.stop() {
				return nil, false
			}
		}
	}
	if s.AdditionalProperties == nil || found == len(obj) {
		return nil, true
	}
	if !vd.take(nameUnits(obj)) {
		return nil, false
	}
	for pname := range obj {
		if _, ok := s.Properties[pname]; !ok {
			additional = append(additional, pname)
		}
	}
	return additional, true
}

// tagged reports whether a schema has a const or an enum, itself or
// through its $ref (changed for symplegate).
func tagged(s *Schema) bool {
	return s.Const != nil || s.Enum != nil || (s.Ref != nil && (s.Ref.Const != nil || s.Ref.Enum != nil))
}

// inEnum reports whether v equals a member of e, as equals finds, and
// counts the work in the limit (changed for symplegate). The release
// compared v with each member through equals, which builds a big.Rat from
// the decimal form of both sides of each pair of numbers. A string is
// looked up by its bytes, which count their share, and a float64 among the
// numbers that a float64 can equal, without a cost of its own. Any other
// value is compared with the members of its kind, and counts the values
// that a comparison reads, at most those of the widest member, for each.
func (vd *validator) inEnum(e *Enum, v any) (bool, ErrorKind) {
	members, n := e.others, int64(0)
	switch x := v.(type) {
	case string:
		if !vd.limit.take(int64(hashShare(x))) {
			return false, &kind.FalseSchema{}
		}
		return e.strings[x], nil
	case float64:
		if !math.IsInf(x, 0) && !math.IsNaN(x) {
			return e.floats[x], nil
		}
		members, n = e.numbers, int64(len(e.numbers))
	case map[string]any, []any:
		n = int64(len(members))*valuesUpTo(v, e.widest) + exactUnits*e.inexact
	default:
		if typeOf(v) == numberType {
			members = e.numbers
		}
		n = int64(len(members))
	}
	if !vd.limit.take(n) {
		return false, &kind.FalseSchema{}
	}
	for _, m := range members {
		if ok, k := equals(v, m); ok || k != nil {
			return ok, k
		}
	}
	return false, nil
}

// error helpers --

func (vd *validator) instanceLocation() []string {
	return slices.Clone(vd.vloc)
}

func (vd *validator) error(kind ErrorKind) *ValidationError {
	// Changed for symplegate: the error counts in the limit, see
	// errorUnits. Once the limit is spent, ValidateFirstWithin returns its
	// error in place of this one.
	vd.limit.take(errorUnits)
	if vd.boolResult {
		return &ValidationError{}
	}
	return &ValidationError{
		SchemaURL:        vd.sch.Location,
		InstanceLocation: vd.instanceLocation(),
		ErrorKind:        kind,
		Causes:           nil,
	}
}

func (vd *validator) addErr(err error) {
	if err != nil {
		vd.errors = append(vd.errors, err.(*ValidationError))
	}
}

func (vd *validator) addError(kind ErrorKind) {
	vd.errors = append(vd.errors, vd.error(kind))
}

func (vd *validator) addErrors(errors []*ValidationError, kind ErrorKind) {
	err := vd.error(kind)
	err.Causes = errors
	vd.errors = append(vd.errors, err)
}

func (vd *validator) findMissing(obj map[string]any, reqd []string) []string {
	var missing []string
	for _, pname := range reqd {
		if _, ok := obj[pname]; !ok {
			if vd.boolResult {
				return []string{} // non-nil
			}
			missing = append(missing, pname)
		}
	}
	return missing
}

// --

type scope struct {
	sch *Schema

	// if empty, compute from self.sch and self.parent.sch.
	// not empty, only when there is a jump i.e, $ref, $XXXRef
	refKeyword string

	// unique id of value being validated
	// if two scopes validate same value, they will have
	// same vid
	vid int

	parent *scope

	// Changed for symplegate: the scopes in a row above this one that
	// validate the same value, which checkCycle walks.
	same int
}

func (sc *scope) child(sch *Schema, refKeyword string, vid int) *scope {
	// Changed for symplegate: same.
	same := 0
	if sc.vid == vid {
		same = sc.same + 1
	}
	return &scope{sch, refKeyword, vid, sc, same}
}

func (sc *scope) checkCycle() *scope {
	scp := sc.parent
	for scp != nil {
		if scp.vid != sc.vid {
			break
		}
		if scp.sch == sc.sch {
			return scp
		}
		scp = scp.parent
	}
	return nil
}

func (sc *scope) kwLoc() string {
	var loc string
	for sc.parent != nil {
		if sc.refKeyword != "" {
			loc = fmt.Sprintf("/%s%s", escape(sc.refKeyword), loc)
		} else {
			cur := sc.sch.Location
			parent := sc.parent.sch.Location
			loc = fmt.Sprintf("%s%s", cur[len(parent):], loc)
		}
		sc = sc.parent
	}
	return loc
}

// --

type uneval struct {
	props map[string]struct{}
	items map[int]struct{}
}

func unevalFrom(v any, sch *Schema, callerNeeds bool) *uneval {
	uneval := &uneval{}
	switch v := v.(type) {
	case map[string]any:
		if !sch.allPropsEvaluated && (callerNeeds || sch.UnevaluatedProperties != nil) {
			uneval.props = map[string]struct{}{}
			for k := range v {
				uneval.props[k] = struct{}{}
			}
		}
	case []any:
		if !sch.allItemsEvaluated && (callerNeeds || sch.UnevaluatedItems != nil) && sch.numItemsEvaluated < len(v) {
			uneval.items = map[int]struct{}{}
			for i := sch.numItemsEvaluated; i < len(v); i++ {
				uneval.items[i] = struct{}{}
			}
		}
	}
	return uneval
}

func (ue *uneval) merge(other *uneval) {
	for k := range ue.props {
		if _, ok := other.props[k]; !ok {
			delete(ue.props, k)
		}
	}
	for i := range ue.items {
		if _, ok := other.items[i]; !ok {
			delete(ue.items, i)
		}
	}
}

func (ue *uneval) isEmpty() bool {
	return len(ue.props) == 0 && len(ue.items) == 0
}

// --

type ValidationError struct {
	// absolute, dereferenced schema location.
	SchemaURL string

	// location of the JSON value within the instance being validated.
	InstanceLocation []string

	// kind of error
	ErrorKind ErrorKind

	// holds nested errors
	Causes []*ValidationError
}

type ErrorKind interface {
	KeywordPath() []string
	LocalizedString(*message.Printer) string
}
