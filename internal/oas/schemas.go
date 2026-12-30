package oas

import (
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// RuleSchemas is a request whose check would do more work than the
// validator allows (spec 010, Memory): request_too_complex.
const RuleSchemas = "schemas"

// The most work that the check of one request may do (spec 010, Memory).
// The load bounds the schemas of one value (maxExpansion); a request with
// many values multiplies them, and a schema that refers to itself twice
// below a property doubles them with each level of the value.
//
// The check of a body counts units of work (ValidateFirstWithin): each
// schema that it meets on a value, for every path that leads to it, each
// name and item that a keyword walks or looks up, each value that
// uniqueItems hashes, each jsonschema.BytesPerUnit bytes of a string that a
// keyword reads, each jsonschema.StepsPerUnit steps of a pattern match, and
// each jsonschema.HashBytesPerUnit bytes of a name or a string that it
// hashes or compares. The costly kinds of work count more units, so that a
// unit takes about the same time whatever its kind. It may do
// bodyWorkFloor units, and bodyWorkPerValue more for each value of the
// body, as ScanJSON counts them, and for each BytesPerUnit bytes of it, but
// never more than bodyWorkMax (bodyWork): the maximum ends the costliest
// check after about 1.1 s on an Apple M4, well before the time limit also
// on a slower machine. Bodies of 8 MB whose values each meet a schema once
// at most needed up to 10 units per value. A discriminator, a oneOf and a
// multipleOf of a fraction reach the maximum from 3 to 8 MB, a multipleOf
// of 1e-300 from 1.5 MB (spec 010, Memory).
//
// The parameters count schemas, the costly work of the library beyond them
// (visits) and the steps of their pattern matches, from their own bound,
// because the library checks them more slowly, and Cost checks them before
// Check does again. Tests lower them.
var (
	bodyWorkFloor       int64 = 5_000_000
	bodyWorkPerValue    int64 = 16
	bodyWorkMax         int64 = 20_000_000
	maxParameterSchemas int64 = 100_000
)

// bodyWork gives the units of work that the check of a decoded body of n
// bytes may do.
func bodyWork(v any, n int) int64 { return workBound(scanValues(v), n) }

// workBound gives the units of work that the check of a body of n bytes
// with this many values may do. In a form, a pair counts as one value
// (spec 010, Work per request).
func workBound(values int64, n int) int64 {
	return min(bodyWorkMax, bodyWorkFloor+bodyWorkPerValue*(values+int64(n/jsonschema.BytesPerUnit)))
}

// scanValues counts the values of a decoded body as ScanJSON does: each
// name, each scalar, and each array and object twice, for its two brackets.
func scanValues(v any) int64 {
	switch x := v.(type) {
	case map[string]any:
		n := int64(2 + len(x))
		for _, c := range x {
			n += scanValues(c)
		}
		return n
	case []any:
		n := int64(2)
		for _, c := range x {
			n += scanValues(c)
		}
		return n
	}
	return 1
}

// tooManySchemas is the violation of a request whose check would meet too
// many schemas, in a parameter or, with At empty, in the body.
func tooManySchemas(in, at string) *Violation {
	return &Violation{Code: CodeTooComplex, Status: 400, In: in, At: at, Rule: RuleSchemas}
}

// schemaBudget counts, before the library checks the parameters of a
// request, the schemas that its check can meet: each schema on a value, for
// every path that leads to it, and below it each property, item and other
// name that the value holds against every schema that can check it. The
// count is an upper bound, which holds whichever member the library
// decodes or chooses. It holds the schemas of a value once, each with the
// number of its paths, so its own work grows with the schemas and not with
// the paths, and it stops as soon as the budget is spent. While the library
// checks, the patterns charge the steps of their matches to it (Charge).
type schemaBudget struct {
	left  int64
	steps int64 // the steps of pattern matches not yet counted as a unit
	// The work at a schema that its keywords fix, counted once per request
	// (schemaWork).
	work map[*openapi3.Schema]schemaWork
}

// schemaWork is the work of the library at one schema that the schema
// alone fixes: the bytes of folding the names it declares, as foldUnits
// weighs them, and the members and values of its enum.
type schemaWork struct {
	folds, members, values int64
	composite              bool // an enum member is an array or an object
}

// workOf gives the work that s fixes, counted once per request.
func (b *schemaBudget) workOf(s *openapi3.Schema) schemaWork {
	if w, ok := b.work[s]; ok {
		return w
	}
	var w schemaWork
	fold := func(name string) {
		w.folds += int64(len(name))
		for i := range len(name) {
			if name[i] >= utf8.RuneSelf {
				w.folds += foldWeight - 1
			}
		}
	}
	for name := range s.Properties {
		fold(name)
	}
	if d := s.Discriminator; d != nil {
		fold(d.PropertyName)
	}
	w.members = int64(len(s.Enum))
	for _, m := range s.Enum {
		switch m.(type) {
		case map[string]any, []any:
			w.composite = true
		}
		w.values += valuesOf(m)
	}
	if b.work == nil {
		b.work = map[*openapi3.Schema]schemaWork{}
	}
	b.work[s] = w
	return w
}

// enumComparesPerUnit is the number of compares of a value with the members
// of an enum that count one unit, and enumValuesPerUnit the number of
// values of an enum that the library's error writes as JSON in one unit: a
// compare took about 7.5 ns, a value written about 67 ns, and a schema
// that the library checks on a value about 120 ns (tested, 2026-12-30).
const (
	enumComparesPerUnit = 8
	enumValuesPerUnit   = 2
)

// Charge counts the steps of a pattern match in the budget, as the check
// of a body does: jsonschema.StepsPerUnit for a unit, the rest kept for the
// next charge. It reports whether the match may go on; once the budget is
// spent, the match stops, and the parameter is request_too_complex.
func (b *schemaBudget) Charge(steps int) bool {
	if b.left < 0 {
		return false
	}
	b.steps += int64(steps)
	n := b.steps / jsonschema.StepsPerUnit
	b.steps -= n * jsonschema.StepsPerUnit
	b.left -= n
	return b.left >= 0
}

// flatItems stands for the items of an array parameter, which are no arrays
// or objects themselves: they cost alike, so the budget counts one of them
// and multiplies.
type flatItems int

// paths holds schemas that check one value, each with the number of paths
// that lead to it.
type paths map[*openapi3.Schema]int64

func (p paths) add(s *openapi3.Schema, n int64) { p[s] = min(p[s]+n, math.MaxInt32) }

// value counts the schemas that the check of v meets, from the schemas
// that reach it, and reports false once the budget is spent. v is a decoded
// JSON value, a map of the keys of an object parameter or of a deepObject,
// flatItems, or nil for a value without names or items.
func (b *schemaBudget) value(reach paths, v any) bool {
	on, ok := b.on(reach)
	if !ok || !b.visits(on, v) {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		children, names := map[string]paths{}, paths{}
		add := func(name string, s *openapi3.Schema, n int64) {
			if children[name] == nil {
				children[name] = paths{}
			}
			children[name].add(s, n)
		}
		var indexes []string
		for name := range x {
			if index(name) {
				indexes = append(indexes, name)
			}
		}
		// Each name of an object counts once at least for each schema
		// that checks every name, so the walk stops before it pairs them
		// when that is above the budget.
		every := 0
		for s := range on {
			if s.AdditionalProperties.Schema != nil || len(s.PatternProperties) > 0 || s.UnevaluatedProperties.Schema != nil {
				every++
			}
		}
		if int64(every)*int64(len(x)) > b.left {
			b.left = -1
			return false
		}
		for s, n := range on {
			if s.AdditionalProperties.Schema != nil || len(s.PatternProperties) > 0 || s.UnevaluatedProperties.Schema != nil {
				for name := range x {
					for _, c := range childSchemas(s, name) {
						add(name, c, n)
					}
				}
			} else {
				for name, p := range s.Properties {
					if _, sent := x[name]; sent && p != nil && p.Value != nil {
						add(name, p.Value, n)
					}
				}
			}
			for _, name := range indexes {
				for _, c := range itemSchemas(s, position(name)) {
					add(name, c, n)
				}
			}
			if s.PropertyNames != nil && s.PropertyNames.Value != nil {
				names.add(s.PropertyNames.Value, n)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(x)) {
			if len(names) > 0 && !b.value(names, nil) {
				return false
			}
			if children[name] != nil && !b.value(children[name], x[name]) {
				return false
			}
		}
	case []any:
		prefix := prefixOf(on)
		rest := itemPaths(on, prefix)
		for i, item := range x {
			reach := rest
			if i < prefix {
				reach = itemPaths(on, i)
			}
			if !b.value(reach, item) {
				return false
			}
		}
	case flatItems:
		prefix := prefixOf(on)
		for i := range min(int(x), prefix) {
			if !b.value(itemPaths(on, i), nil) {
				return false
			}
		}
		if rest := int64(x) - int64(prefix); rest > 0 {
			before := b.left
			if !b.value(itemPaths(on, prefix), nil) {
				return false
			}
			if b.left -= (before - b.left) * (rest - 1); b.left < 0 {
				return false
			}
		}
	}
	return true
}

// visits counts the work that the library does on a value at each schema
// beyond the schema itself, for every path that leads to it, and reports
// false once the budget is spent (spec 010, Memory): at an object it sorts
// the properties that the schema declares and the names of the object, at
// each member of a oneOf or an anyOf it copies the value, and under
// uniqueItems it writes each item as JSON. The check of names in another
// case also folds the declared names of an object. Each declared name,
// name of the object and value copied or written counts one. Before, 6,000
// empty objects against 2,000 declared names took 9 s.
//
// The fold of the declared names counts their bytes as the fold of the
// names of a body does (foldUnits), once for each schema on an object,
// because the check of names folds each name once there. Before, 6,000
// empty objects against one declared name of 15,000 Cyrillic letters took
// 4.1 s. At an enum, the library compares the value with each member, one
// compare for each value inside it where a member is an array or an
// object, and on a failure it writes the whole enum as JSON into its
// error, also inside a oneOf or an anyOf, whose failed members do not end
// the check. Before, 20,000 items against an enum of 100,000 members took
// 15 s.
//
// For each required name that an object lacks, the library looks for a
// readOnly property of that name in the members of allOf, of this schema
// and of every schema on the value above it, and keeps the schemas it has
// seen in a list that it searches at each member. A name counts the
// schemas on the value times these schemas and their allOf members, one
// unit for each readOnlyComparesPerUnit. Before, 20 bytes of 5 empty
// objects against 1,000 required names, each readOnly at the end of a
// chain of 1,000 levels of allOf, took 1.5 s.
func (b *schemaBudget) visits(on paths, v any) bool {
	size := int64(-1) // the values of v, counted once it is needed
	walk := int64(-1) // the compares of a search for a readOnly name
	n := int64(0)
	for s, paths := range on {
		w := int64(0)
		if x, ok := v.(map[string]any); ok && s.Type.Permits(openapi3.TypeObject) {
			w += int64(len(s.Properties) + len(x))
			if missing := missingNames(s, x); missing > 0 {
				if walk < 0 {
					walk = searchCompares(on)
				}
				w += missing * walk / readOnlyComparesPerUnit
			}
		}
		if copies := int64(len(s.OneOf) + len(s.AnyOf)); copies > 0 || s.UniqueItems {
			if size < 0 {
				size = valuesOf(v)
			}
			w += copies * size
			if s.UniqueItems {
				w += size
			}
		}
		sw := b.workOf(s)
		if sw.members > 0 {
			compares := sw.members
			if sw.composite {
				if size < 0 {
					size = valuesOf(v)
				}
				compares *= size
			}
			w += (compares + sw.values*enumComparesPerUnit/enumValuesPerUnit) / enumComparesPerUnit
		}
		if _, ok := v.(map[string]any); ok {
			n += sw.folds / foldBytesPerUnit
		}
		// paths times w can pass the range of int64.
		if w > 0 && paths > (b.left-n)/w {
			b.left = -1
			return false
		}
		if n += paths * w; n > b.left {
			b.left = -1
			return false
		}
	}
	b.left -= n
	return true
}

// readOnlyComparesPerUnit is the number of compares of the library's
// search for a readOnly name that count one unit: a compare took about
// 0.3 ns, a schema that the library checks on a value about 120 ns.
const readOnlyComparesPerUnit = 256

// missingNames counts the required names of s that x lacks.
func missingNames(s *openapi3.Schema, x map[string]any) int64 {
	n := int64(0)
	for _, name := range s.Required {
		if _, ok := x[name]; !ok {
			n++
		}
	}
	return n
}

// searchCompares bounds the compares of one search for a readOnly name on
// a value: the schemas on the value times these schemas and their allOf
// members, at most 2^40.
func searchCompares(on paths) int64 {
	n, members := int64(len(on)), int64(0)
	for s := range on {
		members += int64(len(s.AllOf))
	}
	return min(n*(n+members), 1<<40)
}

// valuesOf counts the values of a value of schemaBudget.value: each name,
// item and scalar, and the value itself.
func valuesOf(v any) int64 {
	switch x := v.(type) {
	case map[string]any:
		n := int64(1)
		for _, c := range x {
			n += 1 + valuesOf(c)
		}
		return n
	case []any:
		n := int64(1)
		for _, c := range x {
			n += valuesOf(c)
		}
		return n
	case flatItems:
		return 1 + int64(x)
	}
	return 1
}

// on gives the schemas on a value, from those that reach it and through
// the schemas that check the same value, each with its paths, and counts
// them. A member that the library checks twice for each check of its
// schema has twice its paths (sameValueSchemas). It follows the members in
// an order in which each schema comes after every schema that has it as a
// member. A cycle on the same value, which the load refuses, is followed
// once.
func (b *schemaBudget) on(reach paths) (paths, bool) {
	var order []*openapi3.Schema
	seen := map[*openapi3.Schema]bool{}
	var visit func(s *openapi3.Schema)
	visit = func(s *openapi3.Schema) {
		seen[s] = true
		for _, m := range sameValueSchemas(s) {
			if !seen[m.s] {
				visit(m.s)
			}
		}
		order = append(order, s)
	}
	for s := range reach {
		if !seen[s] {
			visit(s)
		}
	}
	on := maps.Clone(reach)
	for i := len(order) - 1; i >= 0; i-- {
		s := order[i]
		if b.left -= on[s]; b.left < 0 {
			return nil, false
		}
		for _, m := range sameValueSchemas(s) {
			on.add(m.s, m.times*on[s])
		}
	}
	return on, true
}

// prefixOf gives the most prefixItems of the schemas of on: the items from
// there on meet the same schemas.
func prefixOf(on paths) int {
	prefix := 0
	for s := range on {
		prefix = max(prefix, len(s.PrefixItems))
	}
	return prefix
}

// itemPaths gives the schemas that reach the item at index i of an array
// that the schemas of on check.
func itemPaths(on paths, i int) paths {
	out := paths{}
	for s, n := range on {
		for _, c := range itemSchemas(s, i) {
			out.add(c, n)
		}
	}
	return out
}

// position gives the number that an index of a deepObject key names, or a
// number beyond any prefixItems for one that is too long to read.
func position(name string) int {
	if len(name) > 9 {
		return math.MaxInt32
	}
	i := 0
	for _, c := range name {
		i = 10*i + int(c-'0')
	}
	return i
}

// member is a schema that checks the value of another, with the times that
// the library checks it for each check of the other.
type member struct {
	s     *openapi3.Schema
	times int64
}

// sameValueSchemas gives the schemas that check the value of s itself:
// those of sameValue, and the schemas that a discriminator maps to. Each
// member of a oneOf or an anyOf is checked twice: the library checks the
// member that matched once more, to set its defaults, a oneOf with
// VisitAsRequest and an anyOf always (visitXOFOperations), and the count
// holds whichever member matches. Each other schema is checked once.
func sameValueSchemas(s *openapi3.Schema) []member {
	var out []member
	add := func(list openapi3.SchemaRefs, times int64) {
		for _, m := range list {
			if m != nil && m.Value != nil {
				out = append(out, member{m.Value, times})
			}
		}
	}
	// In the order of sameValue.
	add(s.AllOf, 1)
	add(s.AnyOf, 2)
	add(s.OneOf, 2)
	add(openapi3.SchemaRefs{s.Not, s.If, s.Then, s.Else}, 1)
	for _, name := range slices.Sorted(maps.Keys(s.DependentSchemas)) {
		add(openapi3.SchemaRefs{s.DependentSchemas[name]}, 1)
	}
	if d := s.Discriminator; d != nil {
		for _, key := range slices.Sorted(maps.Keys(d.Mapping)) {
			if m := d.Mapping[key]; m.Value != nil {
				out = append(out, member{m.Value, 1})
			}
		}
	}
	return out
}

// childSchemas gives the schemas of s that can check the value of a name
// of an object, or of a key of a deepObject.
func childSchemas(s *openapi3.Schema, name string) []*openapi3.Schema {
	var out []*openapi3.Schema
	add := func(sr *openapi3.SchemaRef) {
		if sr != nil && sr.Value != nil {
			out = append(out, sr.Value)
		}
	}
	if p := s.Properties[name]; p != nil {
		add(p)
	} else {
		add(s.AdditionalProperties.Schema)
	}
	for _, key := range slices.Sorted(maps.Keys(s.PatternProperties)) {
		add(s.PatternProperties[key])
	}
	add(s.UnevaluatedProperties.Schema)
	return out
}

// itemSchemas gives the schemas of s that can check the item at index i.
func itemSchemas(s *openapi3.Schema, i int) []*openapi3.Schema {
	var out []*openapi3.Schema
	add := func(sr *openapi3.SchemaRef) {
		if sr != nil && sr.Value != nil {
			out = append(out, sr.Value)
		}
	}
	if i < len(s.PrefixItems) {
		add(s.PrefixItems[i])
	} else {
		add(s.Items)
	}
	add(s.Contains)
	add(s.UnevaluatedItems.Schema)
	return out
}

// parameter counts the schemas that the check of a parameter with a schema
// meets, from what the request sends for it: the keys of an object, the
// items of an array, or one value. The value of a content parameter is
// counted when it is decoded (decodeContent). It reports false once the
// budget is spent.
func (b *schemaBudget) parameter(s *sent, p *openapi3.Parameter, params []*openapi3.Parameter) bool {
	sm, err := p.SerializationMethod()
	if err != nil || p.Schema == nil || p.Schema.Value == nil {
		return true
	}
	var v any
	switch shapeOf(p.Schema) {
	case openapi3.TypeObject:
		keys := s.keys(p, sm, params)
		if len(keys) == 0 && !s.present(p) {
			return true
		}
		v = keys
	case openapi3.TypeArray:
		if !s.present(p) {
			return true
		}
		v = flatItems(s.items(p))
	default:
		if !s.present(p) {
			return true
		}
	}
	return b.value(paths{p.Schema.Value: 1}, v)
}

// keys gives the keys that the library reads into an object parameter: for
// a deepObject a tree of the tokens of its keys, for a query object with
// style form and explode true the names of the query that it reads, else
// the keys written in its value.
func (s *sent) keys(p *openapi3.Parameter, sm *openapi3.SerializationMethod, params []*openapi3.Parameter) map[string]any {
	keys := map[string]any{}
	switch {
	case p.In == openapi3.ParameterInQuery && sm.Style == openapi3.SerializationDeepObject:
		for key := range s.query {
			if !strings.HasPrefix(key, p.Name+"[") {
				continue
			}
			at := keys
			for _, m := range deepKey.FindAllStringSubmatch(key, -1) {
				next, _ := at[m[1]].(map[string]any)
				if next == nil {
					next = map[string]any{}
					at[m[1]] = next
				}
				at = next
			}
		}
	case formObject(p):
		for _, key := range s.explodedKeys(p, params) {
			keys[key] = nil
		}
	default:
		names, _ := s.objectKeys(p, sm)
		for _, key := range names {
			keys[key] = nil
		}
	}
	return keys
}

// formObject reports whether a parameter is a query object with style form
// and explode true, whose keys are names of the query.
func formObject(p *openapi3.Parameter) bool {
	sm, err := p.SerializationMethod()
	return err == nil && p.In == openapi3.ParameterInQuery && sm.Style == openapi3.SerializationForm && sm.Explode && shapeOf(p.Schema) == openapi3.TypeObject
}

// items gives at least the number of items that the library reads for an
// array parameter: every value sent, split at every byte that a style can
// split at.
func (s *sent) items(p *openapi3.Parameter) int {
	var raw []string
	switch p.In {
	case openapi3.ParameterInPath:
		raw = []string{s.path[p.Name]}
	case openapi3.ParameterInQuery:
		raw = s.query[p.Name]
	case openapi3.ParameterInHeader:
		raw = s.header.Values(p.Name)
	case openapi3.ParameterInCookie:
		for _, c := range s.cookies {
			if c.Name == p.Name {
				raw = append(raw, c.Value)
			}
		}
	}
	n := 0
	for _, r := range raw {
		n += 1 + strings.Count(r, ",") + strings.Count(r, "|") + strings.Count(r, " ") + strings.Count(r, ".") + strings.Count(r, ";") + strings.Count(r, "=")
	}
	return n
}
