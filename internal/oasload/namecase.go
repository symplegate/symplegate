package oasload

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// RuleNameCase is a name of a body or of the JSON value of a parameter that
// matches a property declared on its object only under Unicode case folding
// (spec 010, Names in another case).
const RuleNameCase = "nameCase"

// nameCaseVocabulary adds the check of RuleNameCase to every converted
// schema with the keyword nameCase, which lists the names that the schema
// and the schemas on its value declare (SchemasOnValue). It is a vocabulary of
// the library, so the compiler hands it each schema. ASP.NET Core and
// Jackson can bind such a name to the declared property, whose check the
// body would then pass by.
var nameCaseVocabulary = &jsonschema.Vocabulary{
	URL: "https://bodies.symplegate.invalid/vocab/name-case",
	Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
		names, _ := obj[RuleNameCase].([]any)
		if len(names) == 0 {
			return nil, nil
		}
		e := NewNameCase(len(names))
		for _, n := range names {
			name, _ := n.(string)
			e.Declare(name)
		}
		return e, nil
	},
}

// NameCase checks the names of an object against the names declared on it.
type NameCase struct {
	declared map[string]bool // the names of the properties
	folded   map[string]bool // the same, folded
	longest  int             // the bytes of the longest name that can fold to one of folded
}

// NewNameCase gives a NameCase for about n names.
func NewNameCase(n int) *NameCase {
	return &NameCase{declared: make(map[string]bool, n), folded: make(map[string]bool, n)}
}

// Declare adds a declared name. Folding makes a letter at most three times
// shorter, as the Kelvin sign of 3 bytes becomes K (TestFoldShrinks), so a
// name more than three times as long as the longest folded name folds to
// none of them.
func (e *NameCase) Declare(name string) {
	f := FoldCase(name)
	e.declared[name] = true
	e.folded[f] = true
	e.longest = max(e.longest, MaxFoldShrink*len(f))
}

// MaxFoldShrink is the most that appendFold shortens a letter: from 3
// bytes to 1.
const MaxFoldShrink = 3

// CaseCheckKey is the key of the CaseCheck in the context of the check of
// a body under rules.nameCase: reject.
type CaseCheckKey struct{}

// CaseCheck finds a name in another case outside the result of the
// keyword: a name that Validate finds ends the whole check, so that no
// not, oneOf, anyOf or if can turn it into a pass, and rules.nameCase:
// allow only takes refusals away (spec 010, Names in another case).
type CaseCheck struct {
	Top      []*openapi3.Schema // the schemas on the value of the body
	Value    any                // the body
	Declared map[string]bool    // every property name that a body schema declares
	At       []string           // the object of the name, once Validate found one
	// path is the last place that on read. sets and values hold the
	// schemas on the value and the value at the places on the way to it
	// from the level lo down, so that on reads only below the part that
	// two places share. They hold the deepest places whose schemas held
	// counts up to maxSameValue, so a small body against many schemas on
	// each level holds no more than one level may (spec 010, Memory); a
	// place that leaves the path above lo is read from the top again. The
	// check visits the names of an object in a fixed order, so the work
	// that on counts is the same for the same body.
	path   []string
	lo     int
	sets   [][]*openapi3.Schema
	values []any
	held   int
}

// Validate finds a name in another case and ends the check there, under
// rules.nameCase: reject. It adds no error, so the schema that holds the
// keyword passes or fails by its other keywords: it spends the work bound
// instead, and the check then reports the CaseCheck. Under rules.nameCase:
// allow it returns before it counts its units, and such a name is
// undeclared, which additionalProperties and unevaluatedProperties judge.
//
// The names of this schema are only those of the schemas on its value. A
// name that no body schema declares is in another case wherever it
// stands. For a name that the document declares, the schemas on the value
// at this place decide, read from the document (CaseCheck.on): a member of
// an anyOf above that the check never reaches may declare it.
func (e *NameCase) Validate(ctx *jsonschema.ValidatorContext, v any) {
	obj, ok := v.(map[string]any)
	if !ok {
		return
	}
	cc, _ := ctx.Context().Value(CaseCheckKey{}).(*CaseCheck)
	if cc == nil || cc.At != nil || !ctx.Take(e.foldUnits(obj)) {
		return
	}
	var declared []string
	found := false
	e.Clashes(obj, func(name string) bool {
		if !cc.Declared[name] {
			found = true
			return false
		}
		declared = append(declared, name)
		return true
	})
	if !found && len(declared) > 0 {
		on, ok := cc.on(ctx.ValueLocation(), ctx.Take)
		if !ok || !ctx.Take(len(declared)*len(on)) {
			return
		}
		found = slices.ContainsFunc(declared, func(name string) bool { return !declaresName(on, name) })
	}
	if found {
		cc.At = slices.Clone(ctx.ValueLocation())
		ctx.Take(math.MaxInt)
	}
}

// on gives the schemas on the value at loc, read from the document: from
// the schemas of the body down, at each place those that SchemasOnValue
// gives, and from them at an object those of properties, of
// additionalProperties for a name that properties does not declare, of
// patternProperties and of unevaluatedProperties, and at an array those of
// items, prefixItems, contains and unevaluatedItems. Every member of
// patternProperties and prefixItems counts, whatever the name or the
// index. Each schema that it reads counts one unit of take, and two where
// SchemasOnValue gathers it; ok is false once take refuses. ok is false
// too where SchemasOnValue stops at maxSameValue: a schema that it left
// out may declare the name, so the reading decides nothing there. The load
// counts only the larger of items and a member of prefixItems, so only an
// array can lead there.
func (cc *CaseCheck) on(loc []string, take func(int) bool) (on []*openapi3.Schema, ok bool) {
	n := 0
	for n < len(loc) && n < len(cc.path) && loc[n] == cc.path[n] {
		n++
	}
	if cc.sets == nil || n < cc.lo {
		// The load bounds the schemas on the value of the body
		// (maxExpansion), so none is left out of top.
		obj, _ := cc.Value.(map[string]any)
		top, _ := SchemasOnValue(cc.Top, obj)
		cc.forget()
		if !take(2 * len(top)) {
			return nil, false
		}
		cc.sets, cc.values, cc.held, n = [][]*openapi3.Schema{top}, []any{cc.Value}, len(top), 0
	}
	// slices.Delete clears what it drops, so no set stays behind.
	keep := n - cc.lo + 1
	for _, set := range cc.sets[keep:] {
		cc.held -= len(set)
	}
	cc.path, cc.sets, cc.values = cc.path[:n], slices.Delete(cc.sets, keep, len(cc.sets)), slices.Delete(cc.values, keep, len(cc.values))
	for _, tok := range loc[n:] {
		set, v := cc.sets[len(cc.sets)-1], cc.values[len(cc.values)-1]
		var next []*openapi3.Schema
		add := func(r *openapi3.SchemaRef) {
			if r != nil && r.Value != nil {
				next = append(next, r.Value)
			}
		}
		switch x := v.(type) {
		case map[string]any:
			for _, s := range set {
				if p := s.Properties[tok]; p != nil {
					add(p)
				} else {
					add(s.AdditionalProperties.Schema)
				}
				for _, p := range s.PatternProperties {
					add(p)
				}
				add(s.UnevaluatedProperties.Schema)
			}
			v = x[tok]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(x) {
				v = nil
				break
			}
			for _, s := range set {
				add(s.Items)
				for _, p := range s.PrefixItems {
					add(p)
				}
				add(s.Contains)
				add(s.UnevaluatedItems.Schema)
			}
			v = x[i]
		default:
			v = nil
		}
		obj, _ := v.(map[string]any)
		on, whole := SchemasOnValue(next, obj)
		if !take(len(next) + 2*len(on)) {
			cc.forget()
			return nil, false
		}
		if !whole {
			return nil, false
		}
		cc.path, cc.sets, cc.values, cc.held = append(cc.path, tok), append(cc.sets, on), append(cc.values, v), cc.held+len(on)
		for cc.held > maxSameValue && len(cc.sets) > 1 {
			cc.held -= len(cc.sets[0])
			cc.sets, cc.values, cc.lo = slices.Delete(cc.sets, 0, 1), slices.Delete(cc.values, 0, 1), cc.lo+1
		}
	}
	return cc.sets[len(cc.sets)-1], true
}

// forget empties what on keeps of the places it read.
func (cc *CaseCheck) forget() {
	cc.path, cc.lo, cc.sets, cc.values, cc.held = nil, 0, nil, nil, 0
}

// declaresName reports whether a schema of on declares name as a property
// or as the property of its discriminator.
func declaresName(on []*openapi3.Schema, name string) bool {
	return slices.ContainsFunc(on, func(s *openapi3.Schema) bool {
		return s.Properties[name] != nil || s.Discriminator != nil && s.Discriminator.PropertyName == name
	})
}

// foldUnits gives the units of work of folding the names of an object that
// Clashes may fold, before it folds them, whatever name it stops at (spec
// 010, Memory): one for each FoldBytesPerUnit bytes, where a byte outside
// ASCII counts FoldWeight, because FoldRune looks each such letter up in
// the tables of Unicode. The check counts one unit for each name already.
func (e *NameCase) foldUnits(obj map[string]any) int {
	n := 0
	for name := range obj {
		if len(name) > e.longest {
			continue
		}
		n += len(name)
		for i := range len(name) {
			if name[i] >= utf8.RuneSelf {
				n += FoldWeight - 1
			}
		}
	}
	return n / FoldBytesPerUnit
}

// A byte of ASCII took about 0.6 ns to fold, a byte of Cyrillic 10.7 and
// of Chinese 5, so 64 bytes of ASCII or 4 of Cyrillic take about as long as
// a unit of other work (tested, 2026-12-29).
const (
	FoldBytesPerUnit = 64
	FoldWeight       = 16
)

// Clashes calls fn for each name of an object that is not declared but
// matches a declared one once folded, until fn reports false.
func (e *NameCase) Clashes(obj map[string]any, fn func(name string) bool) {
	var buf [64]byte
	for name := range obj {
		// A longer name is neither declared nor folds to a declared one,
		// and is neither hashed nor folded: a long name costs nothing.
		if len(name) > e.longest || e.declared[name] {
			continue
		}
		// A map lookup with a converted slice copies nothing.
		if e.folded[string(appendFold(buf[:0], name))] && !fn(name) {
			return
		}
	}
}

// maxSameValue bounds the schemas that SchemasOnValue gathers for one
// value; the load refuses a schema whose members expand to more
// (maxExpansion).
const maxSameValue = maxExpansion

// SchemasOnValue gives the schemas that check the value of the schemas in set
// itself, the set included, each once: their allOf, anyOf, oneOf, not, if,
// then, else and dependentSchemas, through every $ref. A property counts
// as declared on an object if one of them declares it (spec 010, Names in
// another case): a member of a oneOf or not that fails would otherwise
// swallow the check. Of the branches that a discriminator chooses from,
// only the one that obj chooses counts, and none for a nil obj: the branch
// that a body chooses checks its own names. It stops at maxSameValue
// schemas; whole is false if it left one out.
func SchemasOnValue(set []*openapi3.Schema, obj map[string]any) (out []*openapi3.Schema, whole bool) {
	seen := make(map[*openapi3.Schema]bool, len(set))
	out = make([]*openapi3.Schema, 0, len(set))
	whole = true
	add := func(s *openapi3.Schema) {
		switch {
		case s == nil || seen[s]:
		case len(out) == maxSameValue:
			whole = false
		default:
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range set {
		add(s)
	}
	for i := 0; i < len(out); i++ {
		s := out[i]
		oneOf, anyOf := s.OneOf, s.AnyOf
		switch keyword, branches := discriminated(s); keyword {
		case "oneOf":
			oneOf = nil
			if m := chosenBranch(s.Discriminator, branches, obj); m != nil {
				add(m.Value)
			}
		case "anyOf":
			anyOf = nil
			if m := chosenBranch(s.Discriminator, branches, obj); m != nil {
				add(m.Value)
			}
		}
		for _, list := range []openapi3.SchemaRefs{s.AllOf, anyOf, oneOf, {s.Not, s.If, s.Then, s.Else}} {
			for _, m := range list {
				if m != nil {
					add(m.Value)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(s.DependentSchemas)) {
			if m := s.DependentSchemas[name]; m != nil {
				add(m.Value)
			}
		}
	}
	return out, whole
}

// discriminated gives the keyword and the branches that the discriminator
// of s chooses from, as the conversion of bodies takes them: the oneOf, or
// else the anyOf, if the mapping or the component name of a branch names
// one. The keyword is "" for none.
func discriminated(s *openapi3.Schema) (string, openapi3.SchemaRefs) {
	d := s.Discriminator
	if d == nil || d.PropertyName == "" {
		return "", nil
	}
	branches, keyword := s.OneOf, "oneOf"
	if len(branches) == 0 {
		branches, keyword = s.AnyOf, "anyOf"
	}
	if len(branches) > 0 && (len(d.Mapping) > 0 || slices.ContainsFunc(branches, func(b *openapi3.SchemaRef) bool { return b != nil && componentName(b.Ref) != "" })) {
		return keyword, branches
	}
	return "", nil
}

// chosenBranch gives the schema that the discriminator property of obj
// chooses through the mapping, which the load fills with the component name
// of each branch (ChosenMember), or nil.
func chosenBranch(d *openapi3.Discriminator, branches openapi3.SchemaRefs, obj map[string]any) *openapi3.SchemaRef {
	value, ok := obj[d.PropertyName].(string)
	if !ok {
		return nil
	}
	return ChosenMember(d, branches, value)
}

// DeclaredOn gives, sorted, the names of the properties that the schemas on
// one value declare, with the property of each discriminator.
func DeclaredOn(on []*openapi3.Schema) []string {
	names := map[string]bool{}
	for _, s := range on {
		for name := range s.Properties {
			names[name] = true
		}
		if d := s.Discriminator; d != nil && d.PropertyName != "" {
			names[d.PropertyName] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}
