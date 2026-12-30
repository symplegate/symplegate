package oasload

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// operation is an operation of the document with its place.
type operation struct {
	path, method string
	item         *openapi3.PathItem
	op           *openapi3.Operation
}

// operations gives the operations of the paths in a fixed order. Callbacks
// and webhooks are requests of others, not to the API.
func operations(doc *openapi3.T) []operation {
	var out []operation
	paths := doc.Paths.Map()
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		item := paths[p]
		if item == nil {
			continue
		}
		ops := item.Operations()
		for _, method := range slices.Sorted(maps.Keys(ops)) {
			out = append(out, operation{path: p, method: method, item: item, op: ops[method]})
		}
	}
	return out
}

// parameter is a parameter that a request meets, with the first operation
// that has it.
type parameter struct {
	p    *openapi3.Parameter
	used string // "GET /invoices"
}

// parameters gives the parameters of every operation, those of its path
// first, each once.
func parameters(ops []operation) []parameter {
	seen := map[*openapi3.Parameter]bool{}
	var out []parameter
	for _, o := range ops {
		for _, list := range []openapi3.Parameters{o.item.Parameters, o.op.Parameters} {
			for _, pr := range list {
				if pr == nil || pr.Value == nil || seen[pr.Value] {
					continue
				}
				seen[pr.Value] = true
				out = append(out, parameter{p: pr.Value, used: o.method + " " + o.path})
			}
		}
	}
	return out
}

// checkedKey reports whether the validator checks a body of a media type key
// against its schema (spec 010, Media types): one of its media ranges is
// JSON, a wildcard that a JSON request can meet, a form, multipart or
// text/plain.
func checkedKey(key string) bool {
	return len(uncheckedRanges(key)) < len(MediaRanges(key))
}

// uncheckedRanges gives the media ranges of a key whose bodies the validator
// checks only for their media type.
func uncheckedRanges(key string) []string {
	var out []string
	for _, r := range MediaRanges(key) {
		switch {
		case JSONRange(r):
		case r == FormType, r == MultipartType, r == TextType:
		default:
			out = append(out, r)
		}
	}
	return out
}

// assertsNothing reports whether a schema would check nothing in a body that
// is not JSON: it asserts nothing but type string, with format binary or
// byte or none (spec 010, Media types). Annotations assert nothing.
func assertsNothing(sr *openapi3.SchemaRef) bool {
	if sr == nil || sr.Value == nil {
		return true
	}
	s := *sr.Value
	if s.Always != nil {
		return *s.Always
	}
	if s.Type.Is(openapi3.TypeString) {
		s.Type = nil
	}
	switch s.Format {
	case "binary", "byte":
		s.Format = ""
	}
	s.Nullable, s.ReadOnly, s.WriteOnly, s.AllowEmptyValue = false, false, false, false
	s.Examples, s.Comment, s.ContentMediaType, s.ContentEncoding, s.Defs = nil, "", "", "", nil
	return s.IsEmpty()
}

// finding makes a finding at a location of the document, if known.
func (r *reader) finding(code string, loc *openapi3.Location, message string) Finding {
	f := Finding{Code: code, Message: message}
	if loc != nil {
		f.File, f.Line = r.relative(loc.File), loc.Line
	}
	return f
}

// refLocation gives the place where a schema is written: the reference if
// it is one, else the schema.
func refLocation(sr *openapi3.SchemaRef) *openapi3.Location {
	if sr == nil {
		return nil
	}
	if sr.Ref != "" && sr.Origin != nil && sr.Origin.Key != nil {
		return sr.Origin.Key
	}
	if sr.Value != nil {
		return locationOf(sr.Value.Origin, "")
	}
	return nil
}

// unsupported finds what the validator cannot check (spec 010, The same
// check in the pipeline, DOCUMENT_UNSUPPORTED). Each finding is at its line.
// A pattern that Go cannot compile is cleared, so that the compile of the
// bodies reports the rest of the document and not the same pattern again.
func (r *reader) unsupported(doc *openapi3.T) []Finding {
	var out []Finding
	is31 := doc.IsOpenAPI31OrLater()
	if is31 {
		out = append(out, r.dialects(doc)...)
	}
	ops := operations(doc)
	params := parameters(ops)

	var roots []*openapi3.SchemaRef
	for _, p := range params {
		roots = append(roots, checkedSchemas(p.p)...)
	}
	for _, o := range ops {
		if o.op.RequestBody == nil || o.op.RequestBody.Value == nil {
			continue
		}
		content := o.op.RequestBody.Value.Content
		for _, key := range slices.Sorted(maps.Keys(content)) {
			if mt := content[key]; mt != nil && checkedKey(key) {
				roots = append(roots, mt.Schema)
			}
		}
	}
	out = append(out, r.patterns(roots)...)
	out = append(out, r.unreadable(ops)...)

	out = append(out, r.parameterCycles(doc, params)...)

	seen, listed := map[*openapi3.Schema]bool{}, map[*openapi3.Schema]bool{}
	out = append(out, r.expansions(doc, ops, params)...)
	for _, p := range params {
		out = append(out, r.decodable(p)...)
		if is31 {
			out = append(out, r.keywords31(p, seen)...)
			out = append(out, r.typeLists(p, listed)...)
		}
	}
	for _, o := range ops {
		if o.op.Servers == nil || len(*o.op.Servers) == 0 {
			continue
		}
		loc := locationOf(o.op.Origin, "servers")
		if s := (*o.op.Servers)[0]; s != nil && s.Origin != nil && s.Origin.Key != nil {
			loc = s.Origin.Key
		}
		out = append(out, r.finding(CodeDocumentUnsupported, loc, fmt.Sprintf(
			"The operation %s %s has servers of its own, which the library ignores: move them to the path.", o.method, o.path)))
	}
	return out
}

// parameterCycles finds a schema of a parameter that contains itself on the
// same value: through $ref, allOf, anyOf, oneOf, not, if, then, else or
// dependentSchemas, with no property or item between (spec 010,
// DOCUMENT_UNSUPPORTED). The library fails the check of every request that
// meets one, or skips it. A schema that a body reaches whose schema is
// compiled is left to the compile of the bodies, which reports it once.
func (r *reader) parameterCycles(doc *openapi3.T, params []parameter) []Finding {
	bodies := map[*openapi3.Schema]bool{}
	for _, o := range operations(doc) {
		if o.op.RequestBody == nil || o.op.RequestBody.Value == nil {
			continue
		}
		for key, mt := range o.op.RequestBody.Value.Content {
			if mt != nil && checkedKey(key) {
				eachSchema(mt.Schema, bodies, func(*openapi3.Schema) {})
			}
		}
	}
	const (
		unseen = iota
		open
		done
	)
	state := map[*openapi3.Schema]int{}
	var out []Finding
	for _, p := range params {
		roots := checkedSchemas(p.p)
		var visit func(s *openapi3.Schema)
		visit = func(s *openapi3.Schema) {
			state[s] = open
			for _, m := range sameValue(s) {
				switch state[m.Value] {
				case open:
					if !bodies[m.Value] {
						out = append(out, r.finding(CodeDocumentUnsupported, refLocation(m), fmt.Sprintf(
							"The schema of the parameter %s of %s contains itself on the same value, with no property or item between, and JSON Schema leaves its check undefined: remove the cycle.",
							Quote(p.p.Name), p.used)))
					}
					state[m.Value] = done // reported once
				case unseen:
					visit(m.Value)
				}
			}
			if state[s] == open {
				state[s] = done
			}
		}
		for _, root := range roots {
			// Every schema below the root starts a walk, also one in a
			// property or an item.
			eachSchema(root, map[*openapi3.Schema]bool{}, func(s *openapi3.Schema) {
				if state[s] == unseen {
					visit(s)
				}
			})
		}
	}
	return out
}

// sameValue gives the schemas that check the value of s itself.
func sameValue(s *openapi3.Schema) []*openapi3.SchemaRef {
	var out []*openapi3.SchemaRef
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf, {s.Not, s.If, s.Then, s.Else}} {
		for _, m := range list {
			if m != nil && m.Value != nil {
				out = append(out, m)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.DependentSchemas)) {
		if m := s.DependentSchemas[name]; m != nil && m.Value != nil {
			out = append(out, m)
		}
	}
	return out
}

// The dialect that the validator checks, and the dialects of OpenAPI 3.1
// that build on it.
const dialect2020 = "https://json-schema.org/draft/2020-12/schema"

var dialects = map[string]bool{
	"": true, dialect2020: true, dialect2020 + "#": true,
	"https://spec.openapis.org/oas/3.1/dialect/base":       true,
	"https://spec.openapis.org/oas/3.1/dialect/2024-11-10": true,
}

// dialects finds, in every schema of a 3.1 document, the keywords that make
// the library read files outside the document or ignore parts of a schema.
func (r *reader) dialects(doc *openapi3.T) []Finding {
	var out []Finding
	if !dialects[doc.JSONSchemaDialect] {
		out = append(out, r.finding(CodeDocumentUnsupported, locationOf(doc.Origin, "jsonSchemaDialect"), fmt.Sprintf(
			"The jsonSchemaDialect %s is not supported: remove it, and the schemas are JSON Schema 2020-12 as OpenAPI 3.1 defines.", Quote(doc.JSONSchemaDialect))))
	}
	const hint = "which can make the check read files outside the document or ignore parts of a schema: refer to other schemas with $ref"
	for _, s := range r.schemas {
		for _, kw := range []struct {
			name, value string
		}{{"$id", s.SchemaID}, {"$dynamicRef", s.DynamicRef}, {"$dynamicAnchor", s.DynamicAnchor}} {
			if kw.value != "" {
				out = append(out, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, kw.name), fmt.Sprintf(
					"The keyword %s is not supported, %s.", kw.name, hint)))
			}
		}
		if s.SchemaDialect != "" && s.SchemaDialect != dialect2020 && s.SchemaDialect != dialect2020+"#" {
			out = append(out, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "$schema"), fmt.Sprintf(
				"The $schema %s is not supported, %s or remove it.", Quote(s.SchemaDialect), hint)))
		}
	}
	return out
}

// patterns checks the patterns of every schema that a request reaches, and
// the keys of patternProperties, with Go's expressions. It writes the escape
// \uXXXX of ECMA-262 as Go writes it, so that the library's check of
// parameters compiles them too.
func (r *reader) patterns(roots []*openapi3.SchemaRef) []Finding {
	var out []Finding
	seen := map[*openapi3.Schema]bool{}
	for _, root := range roots {
		eachSchema(root, seen, func(s *openapi3.Schema) {
			if s.Pattern != "" {
				p := goPattern(s.Pattern)
				if what := regexProblem(p); what != "" {
					out = append(out, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "pattern"), fmt.Sprintf(
						"The pattern %s uses %s, which Go's regular expressions lack: %s.", Quote(s.Pattern), what, regexHint)))
					p = ""
				}
				s.Pattern = p
			}
			for _, key := range slices.Sorted(maps.Keys(s.PatternProperties)) {
				if what := regexProblem(goPattern(key)); what != "" {
					out = append(out, r.finding(CodeDocumentUnsupported, refLocation(s.PatternProperties[key]), fmt.Sprintf(
						"The key %s of patternProperties uses %s, which Go's regular expressions lack: %s.", Quote(key), what, regexHint)))
					delete(s.PatternProperties, key)
				}
			}
		})
	}
	return out
}

const regexHint = "they take linear time and so cannot run for minutes; write the condition with minLength, allOf, not or a simpler pattern"

// regexProblem names what Go cannot compile in a pattern, or "".
func regexProblem(p string) string {
	_, err := regexp.Compile(p)
	if err == nil {
		return ""
	}
	var se *syntax.Error
	if errors.As(err, &se) {
		switch {
		case se.Code == syntax.ErrInvalidPerlOp && (se.Expr == "(?=" || se.Expr == "(?!"):
			return "a look-ahead"
		case se.Code == syntax.ErrInvalidNamedCapture && (strings.HasPrefix(se.Expr, "(?<=") || strings.HasPrefix(se.Expr, "(?<!")):
			return "a look-behind"
		case se.Code == syntax.ErrInvalidEscape && (se.Expr == `\k` || len(se.Expr) == 2 && '1' <= se.Expr[1] && se.Expr[1] <= '9'):
			return "a back-reference"
		}
	}
	return "a construct such as an atomic group or \\Z"
}

// decodable finds a parameter that the library cannot decode, so that it
// would refuse every request or check another value than sent (spec 010,
// DOCUMENT_UNSUPPORTED).
func (r *reader) decodable(p parameter) []Finding {
	if p.p.Schema == nil || p.p.Schema.Value == nil {
		return nil // a content parameter is decoded as JSON
	}
	var out []Finding
	hint := "give the parameter a simpler schema and check the rest in the backend"
	if sm, err := p.p.SerializationMethod(); err == nil && sm.Style == openapi3.SerializationDeepObject && !isObject(p.p.Schema) {
		out = append(out, r.finding(CodeDocumentUnsupported, locationOf(p.p.Origin, "style"), fmt.Sprintf(
			"The parameter %s of %s has the style deepObject without an object schema, which the library cannot decode: give it a schema of type object.", Quote(p.p.Name), p.used)))
	}
	if sm, err := p.p.SerializationMethod(); err == nil && p.p.In == openapi3.ParameterInCookie && sm.Explode && ShapeOf(p.p.Schema) != "" {
		field := "in" // explode is true by default
		if p.p.Explode != nil {
			field = "explode"
		}
		out = append(out, r.finding(CodeDocumentUnsupported, locationOf(p.p.Origin, field), fmt.Sprintf(
			"The cookie %s of %s is an array or an object with explode true, which the library cannot decode: set explode to false.", Quote(p.p.Name), p.used)))
	}
	if at := notAtTop(p.p.Schema); at != nil {
		out = append(out, r.finding(CodeDocumentUnsupported, refLocation(at.Value.Not), fmt.Sprintf(
			"The schema of the parameter %s of %s has not at its top, which the library cannot decode: %s.", Quote(p.p.Name), p.used, hint)))
	}
	if at, kw := mixedTypes(p.p.Schema); at != nil {
		out = append(out, r.finding(CodeDocumentUnsupported, refLocation(at), fmt.Sprintf(
			"The schema of the parameter %s of %s has %s of different simple types, which the library decodes as the wrong type: %s.", Quote(p.p.Name), p.used, kw, hint)))
	}
	if sm, err := p.p.SerializationMethod(); err == nil && sm.Style == openapi3.SerializationDeepObject {
		if at, kw := membersBelow(p.p.Schema); at != nil {
			out = append(out, r.finding(CodeDocumentUnsupported, refLocation(at), fmt.Sprintf(
				"The schema of the parameter %s of %s has %s below its top, in a property or an item, and the library drops the values there that a member does not decode: flatten the schema of the parameter.",
				Quote(p.p.Name), p.used, kw)))
		}
		if at := notBelow(p.p.Schema); at != nil {
			out = append(out, r.finding(CodeDocumentUnsupported, refLocation(at), fmt.Sprintf(
				"The schema of the parameter %s of %s has not below its top in a schema without a type or an enum, and the library drops the values there unchecked: give that schema a type.",
				Quote(p.p.Name), p.used)))
		}
	}
	return out
}

// membersBelow gives the first member of an allOf, anyOf or oneOf below the
// top of a deepObject parameter, in a property or an item, whatever its
// type, and the keyword. The library decodes such a value with each member
// and drops the values that a member does not decode (buildFromSchemas in
// openapi3filter), so page_size=abc would pass where a member declares an
// integer. At the top, alternatives checks each member.
func membersBelow(sr *openapi3.SchemaRef) (*openapi3.SchemaRef, string) {
	var at *openapi3.SchemaRef
	var kw string
	eachBelow(sr, func(s *openapi3.Schema) {
		for _, x := range []struct {
			kw      string
			members openapi3.SchemaRefs
		}{{"allOf", s.AllOf}, {"anyOf", s.AnyOf}, {"oneOf", s.OneOf}} {
			if at == nil && len(x.members) > 0 {
				at, kw = x.members[0], x.kw
			}
		}
	})
	return at, kw
}

// notBelow gives the first not below the top of a deepObject parameter in a
// schema without a type or an enum. The library decodes a value there only
// by its type or its enum (buildResObj and parsePrimitive in
// openapi3filter) and drops it otherwise, so the not and every keyword next
// to it go unchecked: with code: {not: {type: string, maxLength: 3}},
// f[code]=abc passed. A not next to a type or an enum is checked.
func notBelow(sr *openapi3.SchemaRef) *openapi3.SchemaRef {
	var at *openapi3.SchemaRef
	eachBelow(sr, func(s *openapi3.Schema) {
		if at == nil && s.Not != nil && len(s.Type.Slice()) == 0 && len(s.Enum) == 0 {
			at = s.Not
		}
	})
	return at
}

// eachBelow calls fn once for each schema below the top of a deepObject
// parameter, in a property or an item, in the order of the document.
func eachBelow(sr *openapi3.SchemaRef, fn func(*openapi3.Schema)) {
	var tops []*openapi3.Schema
	EachMember(sr, func(s *openapi3.Schema) bool {
		tops = append(tops, s)
		return false
	})
	seen := map[*openapi3.Schema]bool{}
	for _, t := range tops {
		children := []*openapi3.SchemaRef{t.Items, t.AdditionalProperties.Schema}
		for _, name := range slices.Sorted(maps.Keys(t.Properties)) {
			children = append(children, t.Properties[name])
		}
		for _, c := range children {
			eachSchema(c, seen, fn)
		}
	}
}

// MaxDecodeDepth bounds the walks that follow the library's decoder through
// allOf, anyOf and oneOf; a document that nests deeper has a cycle there.
const MaxDecodeDepth = 32

// maxExpansion bounds the schemas that the check of one value and of the
// values below it meets, counted once per path (spec 010,
// DOCUMENT_UNSUPPORTED). The library checks every member of a value, also
// the same schema twice, and a request can send one value deep down: a
// schema whose members meet the same schema twice on each of 20 levels cost
// a query of a few bytes more than a second, and a body of 9 bytes 8.3 s at
// 23 levels. The bound holds for one value: a request with many values
// multiplies it, which bodyWork and maxParameterSchemas of internal/oas
// bound.
const maxExpansion = 10_000

// expander counts, for each schema, the schemas that the check of one value
// meets on it and below it. On the value, each path through the schemas of
// sameValue counts on its own. Below the value, the property, the other
// names, the items or the names themselves (propertyNames) that meet the
// most count, summed over the schemas on the value; patternProperties count
// for every name, and for an item the larger of items and prefixItems
// counts, with contains and unevaluatedItems. A schema that refers back to
// itself through a property or an item counts there with the schemas on
// that value only: the schemas of one strongly connected component, which
// such references make, count each other that way, whatever schema the walk
// starts from, so the count does not depend on the order of the document or
// of Go's maps. A cycle on the same value counts once; parameterCycles and
// sameValueCycles report it. The counts stop above maxExpansion. For
// parameters, each member of a oneOf or an anyOf counts twice, as the check
// of the parameters counts it (sameValueSchemas of internal/oas): the
// library checks the member that matched a second time.
type expander struct {
	twice   bool        // the members of oneOf and anyOf count twice
	doc     *openapi3.T // for the local schemas that a mapping names
	onValue map[*openapi3.Schema]int
	below   map[*openapi3.Schema]*belowValue
	total   map[*openapi3.Schema]int
	// component numbers the strongly connected component of each schema.
	component map[*openapi3.Schema]int
	seen      map[*openapi3.Schema]bool // the schemas that a walk of expansion has met
}

// belowValue holds what the schemas on one value meet below it: below a
// property of each name that one of them declares, below a name that none
// declares, below an item, and in the names themselves.
type belowValue struct {
	names               map[string]int
	other, items, pname int
}

func (b *belowValue) most() int {
	n := max(b.other, b.items, b.pname)
	for _, c := range b.names {
		n = max(n, c)
	}
	return n
}

const counting = -1 // the schema is being counted

func plus(a, b int) int { return min(a+b, maxExpansion+1) }

// times gives n counted w times, which stops above maxExpansion as plus.
func times(w int64, n int) int { return int(min(w*int64(n), maxExpansion+1)) }

// newExpander counts every schema of doc that the roots reach; with twice,
// a member of a oneOf or an anyOf counts twice.
func newExpander(doc *openapi3.T, roots []*openapi3.SchemaRef, twice bool) *expander {
	e := &expander{
		twice:     twice,
		doc:       doc,
		onValue:   map[*openapi3.Schema]int{},
		below:     map[*openapi3.Schema]*belowValue{},
		total:     map[*openapi3.Schema]int{},
		component: map[*openapi3.Schema]int{},
		seen:      map[*openapi3.Schema]bool{},
	}
	// Tarjan's algorithm gives each component after the components that it
	// reaches, so every count below another component is final.
	index, low := map[*openapi3.Schema]int{}, map[*openapi3.Schema]int{}
	onStack := map[*openapi3.Schema]bool{}
	var stack []*openapi3.Schema
	var connect func(s *openapi3.Schema)
	connect = func(s *openapi3.Schema) {
		index[s], low[s] = len(index), len(index)
		stack = append(stack, s)
		onStack[s] = true
		for _, t := range e.successors(s) {
			if _, ok := index[t]; !ok {
				connect(t)
				low[s] = min(low[s], low[t])
			} else if onStack[t] {
				low[s] = min(low[s], index[t])
			}
		}
		if low[s] != index[s] {
			return
		}
		var members []*openapi3.Schema
		for {
			t := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[t] = false
			e.component[t] = index[s]
			members = append(members, t)
			if t == s {
				break
			}
		}
		for _, t := range members {
			e.belowOf(t)
		}
		for _, t := range members {
			e.total[t] = plus(e.on(t), e.below[t].most())
		}
	}
	for _, root := range roots {
		if root != nil && root.Value != nil {
			if _, ok := index[root.Value]; !ok {
				connect(root.Value)
			}
		}
	}
	return e
}

// successors gives the schemas that check the value of s or a value below
// it.
func (e *expander) successors(s *openapi3.Schema) []*openapi3.Schema {
	out := e.members(s)
	subschemas(s, func(sr *openapi3.SchemaRef) {
		if sr != nil && sr.Value != nil {
			out = append(out, sr.Value)
		}
	}, func(m map[string]openapi3.MappingRef, key string) {
		if v := m[key].Value; v != nil {
			out = append(out, v)
		}
	})
	return out
}

// members gives the schemas that check the value of s itself and that the
// count follows (weighted).
func (e *expander) members(s *openapi3.Schema) []*openapi3.Schema {
	var out []*openapi3.Schema
	for _, m := range e.weighted(s) {
		out = append(out, m.Schema)
	}
	return out
}

// weighted gives the schemas that check the value of s itself and that the
// count follows, each with the times that it counts for s: those of
// sameValue, and each schema that the mapping of a discriminator names
// outside its branches, which the check of a body and of a parameter meets
// on the same value (discriminator, parameterSchemas). With twice, the
// members of a oneOf or an anyOf count twice.
func (e *expander) weighted(s *openapi3.Schema) []Member {
	var out []Member
	for _, m := range sameValue(s) {
		out = append(out, Member{m.Value, 1})
	}
	if e.twice {
		// sameValue gives the members of allOf, then of anyOf and oneOf.
		from := present(s.AllOf)
		for i := from; i < from+present(s.AnyOf)+present(s.OneOf); i++ {
			out[i].Times = 2
		}
	}
	if _, branches := discriminated(s); branches != nil {
		for _, value := range slices.Sorted(maps.Keys(s.Discriminator.Mapping)) {
			m := s.Discriminator.Mapping[value]
			if branchIndex(branches, (*openapi3.SchemaRef)(&m)) >= 0 {
				continue
			}
			target := m.Value
			if target == nil {
				_, target = localComponent(e.doc, m.Ref)
			}
			if target != nil {
				out = append(out, Member{target, 1})
			}
		}
	}
	return out
}

// present counts the schemas of a list that sameValue gives.
func present(list openapi3.SchemaRefs) int {
	n := 0
	for _, m := range list {
		if m != nil && m.Value != nil {
			n++
		}
	}
	return n
}

// count gives the schemas that the check of one value meets on s and below
// it.
func (e *expander) count(s *openapi3.Schema) int { return e.total[s] }

// on gives the schemas on the value of s, s included, counted once per path;
// with twice, a member of a oneOf or an anyOf counts twice.
func (e *expander) on(s *openapi3.Schema) int {
	switch n, ok := e.onValue[s]; {
	case n == counting:
		return 1
	case ok:
		return n
	}
	e.onValue[s] = counting
	n := 1
	for _, m := range e.weighted(s) {
		n = plus(n, times(m.Times, e.on(m.Schema)))
	}
	e.onValue[s] = n
	return n
}

// child gives what a schema below s counts for s: its count, or within the
// component of s only the schemas on its value.
func (e *expander) child(s *openapi3.Schema, sr *openapi3.SchemaRef) int {
	if sr == nil || sr.Value == nil {
		return 0
	}
	if e.component[sr.Value] == e.component[s] {
		return e.on(sr.Value)
	}
	return e.total[sr.Value]
}

// belowOf gives what the schemas on the value of s meet below it. The
// members of s are in its component or below it, so their counts are
// known once the component is.
func (e *expander) belowOf(s *openapi3.Schema) *belowValue {
	if b, ok := e.below[s]; ok {
		if b == nil {
			return &belowValue{} // a cycle on the same value
		}
		return b
	}
	e.below[s] = nil
	b := &belowValue{names: map[string]int{}}
	patterns := 0
	for _, key := range slices.Sorted(maps.Keys(s.PatternProperties)) {
		patterns = plus(patterns, e.child(s, s.PatternProperties[key]))
	}
	patterns = plus(patterns, e.child(s, s.UnevaluatedProperties.Schema))
	b.other = plus(e.child(s, s.AdditionalProperties.Schema), patterns)
	b.items = e.child(s, s.Items)
	for _, p := range s.PrefixItems {
		b.items = max(b.items, e.child(s, p))
	}
	b.items = plus(b.items, plus(e.child(s, s.Contains), e.child(s, s.UnevaluatedItems.Schema)))
	b.pname = e.child(s, s.PropertyNames)
	for name, p := range s.Properties {
		if p != nil && p.Value != nil {
			b.names[name] = plus(e.child(s, p), patterns)
		} else {
			b.names[name] = b.other
		}
	}
	for _, m := range e.weighted(s) {
		mb, w := e.belowOf(m.Schema), m.Times
		// A name that s declares and m does not goes to the
		// additionalProperties of m, and the reverse.
		for name, n := range mb.names {
			if _, ok := b.names[name]; !ok {
				b.names[name] = b.other
			}
			b.names[name] = plus(b.names[name], times(w, n))
		}
		for name := range b.names {
			if _, ok := mb.names[name]; !ok {
				b.names[name] = plus(b.names[name], times(w, mb.other))
			}
		}
		b.other, b.items, b.pname = plus(b.other, times(w, mb.other)), plus(b.items, times(w, mb.items)), plus(b.pname, times(w, mb.pname))
	}
	e.below[s] = b
	return b
}

// expansion finds a root whose check meets more than maxExpansion schemas
// for one value, or else a schema below it that does, the first in the
// order of eachSchema. Every schema below the root is counted on its own,
// also one that the count of the root does not follow, such as one in $defs;
// a schema that an earlier root reaches has been counted then.
func (e *expander) expansion(root *openapi3.SchemaRef) *openapi3.Schema {
	if root == nil || root.Value == nil {
		return nil
	}
	if e.count(root.Value) > maxExpansion {
		return root.Value
	}
	var at *openapi3.Schema
	eachSchema(root, e.seen, func(s *openapi3.Schema) {
		if at == nil && e.count(s) > maxExpansion {
			at = s
		}
	})
	return at
}

// expansions finds the schemas of parameters and of request bodies that
// meet more than maxExpansion schemas, one finding for each parameter and
// body. The library meets each member of a oneOf or an anyOf of a parameter
// twice, the check of a body once, so each has a count of its own.
func (r *reader) expansions(doc *openapi3.T, ops []operation, params []parameter) []Finding {
	var paramRoots, bodyRoots []*openapi3.SchemaRef
	for _, p := range params {
		paramRoots = append(paramRoots, checkedSchemas(p.p)...)
	}
	for _, o := range ops {
		if o.op.RequestBody != nil && o.op.RequestBody.Value != nil {
			content := o.op.RequestBody.Value.Content
			for _, key := range slices.Sorted(maps.Keys(content)) {
				if mt := content[key]; mt != nil && checkedKey(key) {
					bodyRoots = append(bodyRoots, mt.Schema)
				}
			}
		}
	}
	e := newExpander(doc, paramRoots, true)
	var out []Finding
	for _, p := range params {
		for _, root := range checkedSchemas(p.p) {
			if s := e.expansion(root); s != nil {
				out = append(out, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, ""), fmt.Sprintf(
					"The schema of the parameter %s of %s meets more than %d schemas on one value and the values below it, counted once per path and twice for a member of a oneOf or an anyOf, and the library follows every path: refer to each schema once on a value, or give the parameter a simpler schema and check the rest in the backend.",
					Quote(p.p.Name), p.used, maxExpansion)))
				break
			}
		}
	}
	e = newExpander(doc, bodyRoots, false)
	seen := map[*openapi3.MediaType]bool{}
	for _, o := range ops {
		if o.op.RequestBody == nil || o.op.RequestBody.Value == nil {
			continue
		}
		content := o.op.RequestBody.Value.Content
		for _, key := range slices.Sorted(maps.Keys(content)) {
			mt := content[key]
			if mt == nil || seen[mt] || !checkedKey(key) {
				continue
			}
			seen[mt] = true
			if s := e.expansion(mt.Schema); s != nil {
				out = append(out, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, ""), fmt.Sprintf(
					"The schema of the request body of %s %s for %s meets more than %d schemas on one value and the values below it, counted once per path, and the check follows every path: refer to each schema once on a value.",
					o.method, o.path, Quote(key), maxExpansion)))
			}
		}
	}
	return out
}

// isObject reports whether the decoder of a deepObject parameter meets only
// object schemas: the schema, or each of its allOf, anyOf or oneOf members.
// A schema met again is an object, or the walk would have ended.
func isObject(sr *openapi3.SchemaRef) bool {
	seen := map[*openapi3.Schema]bool{}
	var object func(sr *openapi3.SchemaRef, depth int) bool
	object = func(sr *openapi3.SchemaRef, depth int) bool {
		if sr == nil || sr.Value == nil || depth > MaxDecodeDepth {
			return false
		}
		s := sr.Value
		if seen[s] {
			return true
		}
		seen[s] = true
		if s.Type != nil {
			return soleType(s) == openapi3.TypeObject // a 3.1 null is nullable (parameterSchemas)
		}
		members := slices.Concat(s.AllOf, s.AnyOf, s.OneOf)
		if len(members) == 0 {
			return false
		}
		for _, m := range members {
			if !object(m, depth+1) {
				return false
			}
		}
		return true
	}
	return object(sr, 0)
}

// throughAllOf calls fn for a schema and the schemas that its allOf reaches,
// as the decoder meets them, each once, until fn returns true.
func throughAllOf(sr *openapi3.SchemaRef, fn func(*openapi3.SchemaRef) bool) {
	seen := map[*openapi3.Schema]bool{}
	var walk func(sr *openapi3.SchemaRef, depth int) bool
	walk = func(sr *openapi3.SchemaRef, depth int) bool {
		if sr == nil || sr.Value == nil || depth > MaxDecodeDepth || seen[sr.Value] {
			return false
		}
		seen[sr.Value] = true
		if len(sr.Value.AllOf) == 0 {
			return fn(sr)
		}
		for _, m := range sr.Value.AllOf {
			if walk(m, depth+1) {
				return true
			}
		}
		return false
	}
	walk(sr, 0)
}

// notAtTop gives the schema with not that the decoder meets: it follows
// allOf, and stops at anyOf, oneOf and not, before it looks at type
// (openapi3filter/req_resp_decoder.go, decodeValueGuarded).
func notAtTop(sr *openapi3.SchemaRef) *openapi3.SchemaRef {
	var at *openapi3.SchemaRef
	throughAllOf(sr, func(m *openapi3.SchemaRef) bool {
		if s := m.Value; len(s.AnyOf) == 0 && len(s.OneOf) == 0 && s.Not != nil {
			at = m
		}
		return at != nil
	})
	return at
}

// mixedTypes gives the first member of a oneOf or anyOf that the decoder
// meets whose members have different simple types: it decodes the value
// with each, keeps one, and the check then sees a string where a number was
// meant, or the reverse.
func mixedTypes(sr *openapi3.SchemaRef) (*openapi3.SchemaRef, string) {
	var at *openapi3.SchemaRef
	var kw string
	throughAllOf(sr, func(m *openapi3.SchemaRef) bool {
		s := m.Value
		for _, x := range []struct {
			kw      string
			members openapi3.SchemaRefs
		}{{"anyOf", s.AnyOf}, {"oneOf", s.OneOf}} {
			if len(x.members) == 0 {
				continue
			}
			kinds := map[string]bool{}
			for _, m := range x.members {
				if m == nil || m.Value == nil || m.Value.Type == nil {
					continue
				}
				for _, t := range m.Value.Type.Slice() {
					switch t {
					case openapi3.TypeString, openapi3.TypeBoolean:
						kinds[t] = true
					case openapi3.TypeNumber, openapi3.TypeInteger:
						kinds[openapi3.TypeNumber] = true
					}
				}
			}
			if len(kinds) > 1 {
				at, kw = x.members[0], x.kw
			}
			return at != nil // the decoder looks at no oneOf next to an anyOf
		}
		return false
	})
	return at, kw
}

// keywords31 finds, in the schema of a parameter of a 3.1 document, the
// keywords of JSON Schema 2020-12 that the library's check of parameters
// ignores (spec 010, DOCUMENT_UNSUPPORTED). A schema is reported once,
// with the first parameter that reaches it.
func (r *reader) keywords31(p parameter, seen map[*openapi3.Schema]bool) []Finding {
	var out []Finding
	for _, root := range checkedSchemas(p.p) {
		eachSchema(root, seen, func(s *openapi3.Schema) {
			for _, kw := range ignored31(s) {
				out = append(out, r.finding(CodeDocumentUnsupported, keywordLocation(s, kw), fmt.Sprintf(
					"The schema of the parameter %s of %s uses %s, which the library's check of parameters ignores: give the parameter a simpler schema and check the rest in the backend.",
					Quote(p.p.Name), p.used, kw)))
			}
		})
	}
	return out
}

// typeLists finds, in the schema of a styled parameter of a 3.1 document, a
// type list that the library's decoder cannot read: one with array or object
// and another type besides null. The decoder knows an array or an object
// only by a type of its own, and parameterSchemas makes [X, "null"] the
// nullable X of 3.0. A schema is reported once.
func (r *reader) typeLists(p parameter, seen map[*openapi3.Schema]bool) []Finding {
	var out []Finding
	eachSchema(p.p.Schema, seen, func(s *openapi3.Schema) {
		if s.Type == nil {
			return
		}
		var types []string
		for _, t := range s.Type.Slice() {
			if t != openapi3.TypeNull {
				types = append(types, t)
			}
		}
		if len(types) > 1 && (slices.Contains(types, openapi3.TypeArray) || slices.Contains(types, openapi3.TypeObject)) {
			out = append(out, r.finding(CodeDocumentUnsupported, keywordLocation(s, "type"), fmt.Sprintf(
				"The schema of the parameter %s of %s has the types %s, and the library decodes an array or an object only by a type of its own: give it one type besides null.",
				Quote(p.p.Name), p.used, strings.Join(types, ", "))))
		}
	})
	return out
}

// ignored31 lists the keywords of a schema that 3.0 lacks and that the
// library's check of parameters ignores.
func ignored31(s *openapi3.Schema) []string {
	var out []string
	add := func(kw string, present bool) {
		if present {
			out = append(out, kw)
		}
	}
	add("const", s.Const != nil || constNull(s))
	add("prefixItems", len(s.PrefixItems) > 0)
	add("contains", s.Contains != nil)
	add("patternProperties", len(s.PatternProperties) > 0)
	add("dependentSchemas", len(s.DependentSchemas) > 0)
	add("propertyNames", s.PropertyNames != nil)
	add("unevaluatedItems", s.UnevaluatedItems.Has != nil || s.UnevaluatedItems.Schema != nil)
	add("unevaluatedProperties", s.UnevaluatedProperties.Has != nil || s.UnevaluatedProperties.Schema != nil)
	add("if", s.If != nil)
	add("then", s.Then != nil)
	add("else", s.Else != nil)
	add("dependentRequired", len(s.DependentRequired) > 0)
	add("contentSchema", s.ContentSchema != nil)
	return out
}

// keywordLocation gives the line of a keyword of a schema: its field if it
// has a scalar value, else the schema it holds, else the schema.
func keywordLocation(s *openapi3.Schema, kw string) *openapi3.Location {
	if s.Origin != nil {
		if loc, ok := s.Origin.Fields.Lookup(kw); ok {
			return &loc
		}
	}
	var sub *openapi3.SchemaRef
	switch kw {
	case "contains":
		sub = s.Contains
	case "propertyNames":
		sub = s.PropertyNames
	case "if":
		sub = s.If
	case "then":
		sub = s.Then
	case "else":
		sub = s.Else
	case "contentSchema":
		sub = s.ContentSchema
	case "prefixItems":
		sub = s.PrefixItems[0]
	case "unevaluatedItems":
		sub = s.UnevaluatedItems.Schema
	case "unevaluatedProperties":
		sub = s.UnevaluatedProperties.Schema
	case "patternProperties":
		sub = s.PatternProperties[slices.Min(slices.Collect(maps.Keys(s.PatternProperties)))]
	case "dependentSchemas":
		sub = s.DependentSchemas[slices.Min(slices.Collect(maps.Keys(s.DependentSchemas)))]
	}
	if loc := refLocation(sub); loc != nil {
		return loc
	}
	return locationOf(s.Origin, "")
}

// unchecked finds the request bodies whose media type the validator checks
// only for being declared but whose schema asserts something (spec 010,
// Media types, DOCUMENT_UNCHECKED), the content parameters of a media type
// other than JSON whose schema asserts something, and what the check of a
// multipart body leaves out (uncheckedParts). It drops the schema of a body
// key that names no type that the validator checks: without one, the
// library checks only the media type. A key that also names a type that it
// checks keeps it.
func (r *reader) unchecked(doc *openapi3.T) []Finding {
	out := r.uncheckedParts(operations(doc))
	for _, o := range operations(doc) {
		if o.op.RequestBody == nil || o.op.RequestBody.Value == nil {
			continue
		}
		content := o.op.RequestBody.Value.Content
		for _, key := range slices.Sorted(maps.Keys(content)) {
			// A media type that operations share has lost its schema at
			// the first, or warns once.
			mt := content[key]
			others := uncheckedRanges(key)
			if mt == nil || mt.Schema == nil || len(others) == 0 || r.warned[mt] {
				continue
			}
			r.warned[mt] = true
			if !assertsNothing(mt.Schema) {
				out = append(out, r.finding(CodeDocumentUnchecked, locationOf(mt.Origin, "schema"), fmt.Sprintf(
					"The schema of the request body of %s %s has no effect for %s: the validator checks only that the media type is declared.", o.method, o.path, strings.Join(others, ", "))))
			}
			if !checkedKey(key) {
				mt.Schema, mt.Encoding, mt.Example, mt.Examples = nil, nil, nil, nil
			}
		}
	}
	// The value of a content parameter is checked only as JSON.
	for _, p := range parameters(operations(doc)) {
		key, mt := OnlyEntry(p.p.Content)
		if mt == nil || mt.Schema == nil || JSONContent(key) || r.warned[mt] {
			continue
		}
		r.warned[mt] = true
		if !assertsNothing(mt.Schema) {
			out = append(out, r.finding(CodeDocumentUnchecked, locationOf(mt.Origin, "schema"), fmt.Sprintf(
				"The schema of the parameter %s of %s has no effect for %s: the validator checks the value of a parameter only as JSON.", Quote(p.p.Name), p.used, Quote(key))))
		}
	}
	return out
}
