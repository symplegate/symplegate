package schema

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/source"
)

// The configSchema of a policy definition (spec 001, PolicyDefinition): a
// JSON Schema of draft 2020-12 with the extensions x-merge, x-type and
// x-from, against which every entry's config is checked without required.
//
// A configSchema is checked in two parts before it is compiled, because the
// library reports its compile errors one at a time, in an order that
// changes from run to run, and at the target of a reference instead of the
// reference: it is validated as a document against the metaschema of draft
// 2020-12 together with the extensions, and gwr checks its $schema, $id,
// anchors and references itself. Only a configSchema that passes both is
// compiled, so nothing is ever loaded.

const (
	// draft2020 is the only $schema a configSchema may name.
	draft2020 = "https://json-schema.org/draft/2020-12/schema"
	// configURL is the URL under which a configSchema is compiled.
	configURL = "https://gwr.invalid/config.json"
	// extensionsURL is the URL of the schema of the extensions' values.
	extensionsURL = "https://gwr.invalid/meta/extensions"
	// vocabularyURL is the URL of the schema of the extension vocabulary.
	vocabularyURL = "https://gwr.invalid/meta/vocabulary"
	// metaURL is the URL of the metaschema a configSchema is validated
	// against: draft 2020-12 with the extensions in every subschema.
	metaURL = "https://gwr.invalid/meta/config"
)

// extensionsSchema checks the values of the extensions of one subschema;
// that x-from needs x-type: file is checked by precheck, at x-from.
const extensionsSchema = `{
  "properties": {
    "x-merge": {"enum": ["intersect", "min", "max", "override"]},
    "x-type": {"enum": ["credential", "file", "duration", "cidr"]},
    "x-from": {"enum": ["api.openapi", "api.wsdl"]}
  }
}`

// vocabularySchema is the schema of the extension vocabulary, with which the
// compiled schema checks durations and networks. It refers to the meta-data,
// format-annotation and content vocabularies, because an active vocabulary
// otherwise narrows the compiler's own metaschema check; that check is
// narrower still, which the full check of metaSchema makes up for.
const vocabularySchema = `{
  "allOf": [
    {"$ref": "https://json-schema.org/draft/2020-12/meta/meta-data"},
    {"$ref": "https://json-schema.org/draft/2020-12/meta/format-annotation"},
    {"$ref": "https://json-schema.org/draft/2020-12/meta/content"},
    {"$ref": "https://gwr.invalid/meta/extensions"}
  ]
}`

// metaSchema is draft 2020-12 with the extensions. Its dynamic anchor makes
// the metaschema apply it, not only itself, to every subschema.
const metaSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$dynamicAnchor": "meta",
  "allOf": [
    {"$ref": "https://json-schema.org/draft/2020-12/schema"},
    {"$ref": "https://gwr.invalid/meta/extensions"}
  ]
}`

// meta holds the compiled metaschema and extension vocabulary.
type meta struct {
	schema     *jsonschema.Schema
	vocabulary *jsonschema.Vocabulary
}

// configMeta compiles the metaschema and the vocabulary once. An error
// means the embedded schemas are broken, which the tests rule out.
var configMeta = sync.OnceValues(func() (*meta, error) {
	c := newCompiler()
	c.AssertFormat()
	for url, text := range map[string]string{extensionsURL: extensionsSchema, vocabularyURL: vocabularySchema, metaURL: metaSchema} {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
		if err != nil {
			return nil, err
		}
		if err := c.AddResource(url, doc); err != nil {
			return nil, err
		}
	}
	s, err := c.Compile(metaURL)
	if err != nil {
		return nil, err
	}
	vs, err := c.Compile(vocabularyURL)
	if err != nil {
		return nil, err
	}
	return &meta{schema: s, vocabulary: &jsonschema.Vocabulary{
		URL:    vocabularyURL,
		Schema: vs,
		Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			// Of the extensions, only these two restrict a value (spec 002,
			// Durations and networks); gwr reads the others from the
			// configSchema as written.
			if name, _ := obj["x-type"].(string); valueForms[name].valid != nil {
				return valueForm(name), nil
			}
			return nil, nil
		},
	}}, nil
})

// ConfigSchema is a compiled configSchema.
type ConfigSchema struct {
	s   *jsonschema.Schema
	raw any
	// comp compiled s and compiles the schemas of single properties for
	// CheckProperty, each once.
	comp       *jsonschema.Compiler
	properties map[string]*jsonschema.Schema
	// subs are the compiled subschemas that Files validates branches and
	// conditions against, by location.
	subs map[string]*jsonschema.Schema
	// index is set by marks.
	index *markIndex
	// adapter says for messages that this is the schema of an adapter.
	adapter bool
}

// CompileConfig compiles the configSchema at n, the value of the field
// named path whose key is key. It returns the schema, or nil and the
// problems that make it invalid, reported with code. An error means the
// embedded schemas are broken.
func CompileConfig(n, key *source.Node, path string, units []finding.Unit, code finding.Code) (*ConfigSchema, []Violation, error) {
	value, bad := n.Plain()
	if len(bad) > 0 { // SCHEMA reports it
		return nil, nil, nil
	}
	m, err := configMeta()
	if err != nil {
		return nil, nil, err
	}
	ks, err := compiled()
	if err != nil {
		return nil, nil, err
	}
	loc := locator{root: n, start: key, base: path}
	pre := checker{locator: loc, units: units, code: code}
	p := pre.precheck(value)
	c := checker{locator: loc, units: units, code: code}
	var ve *jsonschema.ValidationError
	if err := m.schema.Validate(value); err != nil && !errors.As(err, &ve) {
		return nil, nil, err
	}
	if ve != nil {
		c.report(ks, value, collapseMeta(ve), nil)
	}
	// Where both report the same keyword, gwr's own message is the more
	// precise one; nothing at or below a key that is not allowed is
	// reported.
	c.out = slices.DeleteFunc(c.out, func(v Violation) bool {
		return slices.ContainsFunc(pre.out, func(p Violation) bool { return slices.Equal(p.Location, v.Location) }) ||
			atOrBelow(v.Location, p.notAllowed)
	})
	if out := append(c.out, pre.out...); len(out) > 0 {
		return nil, out, nil
	}
	comp := newCompiler()
	comp.RegisterVocabulary(m.vocabulary)
	comp.AssertVocabs()
	if err := comp.AddResource(configURL, value); err != nil {
		return nil, nil, err
	}
	s, err := comp.Compile(configURL)
	if err != nil {
		// Both checks passed, so the library finds a problem they do not
		// know; it is reported without the library's text.
		c.add(nil, c.field(nil), "%s: must be a valid JSON Schema of draft 2020-12", c.path(nil))
		return nil, c.out, nil
	}
	return &ConfigSchema{s: s, raw: value, comp: comp, properties: map[string]*jsonschema.Schema{}, index: p.index}, nil, nil
}

// anchorPattern is the form of $anchor and $dynamicAnchor in draft 2020-12.
var anchorPattern = regexp.MustCompile(`^[A-Za-z_][-A-Za-z0-9._]*$`)

// refKeywords are the keywords that refer to another schema.
var refKeywords = []string{"$ref", "$dynamicRef"}

// keywords are the keywords of the vocabularies of draft 2020-12 and the
// extensions. $id is one, but not allowed in a configSchema.
var keywords = map[string]bool{
	"$schema": true, "$id": true, "$ref": true, "$anchor": true, "$dynamicRef": true, "$dynamicAnchor": true, "$vocabulary": true, "$comment": true, "$defs": true,
	"prefixItems": true, "items": true, "contains": true, "additionalProperties": true, "properties": true, "patternProperties": true, "dependentSchemas": true, "propertyNames": true,
	"if": true, "then": true, "else": true, "allOf": true, "anyOf": true, "oneOf": true, "not": true,
	"unevaluatedItems": true, "unevaluatedProperties": true,
	"type": true, "const": true, "enum": true, "multipleOf": true, "maximum": true, "exclusiveMaximum": true, "minimum": true, "exclusiveMinimum": true,
	"maxLength": true, "minLength": true, "pattern": true, "maxItems": true, "minItems": true, "uniqueItems": true, "maxContains": true, "minContains": true,
	"maxProperties": true, "minProperties": true, "required": true, "dependentRequired": true,
	"title": true, "description": true, "default": true, "deprecated": true, "readOnly": true, "writeOnly": true, "examples": true,
	"format": true, "contentEncoding": true, "contentMediaType": true, "contentSchema": true,
	"x-merge": true, "x-type": true, "x-from": true,
}

// replacements name the keyword of draft 2020-12 for one that its
// metaschema keeps for older drafts.
var replacements = map[string]string{
	"definitions":      "$defs",
	"dependencies":     "dependentRequired or dependentSchemas",
	"$recursiveRef":    "$dynamicRef",
	"$recursiveAnchor": "$dynamicAnchor",
}

// schemaAt is a subschema that is a map, its location and, if it lies
// below a keyword whose subschemas describe no value of the config, that
// keyword.
type schemaAt struct {
	loc   []string
	m     map[string]any
	inert string
}

// prechecker holds the locations of the keys that precheck reports as not
// allowed, below which nothing else is reported.
type prechecker struct {
	*checker
	notAllowed [][]string
	index      *markIndex
}

// precheck reports what draft 2020-12 allows but a configSchema must not
// do, and what the library would report only one at a time: a key that is
// no keyword, a $schema other than draft 2020-12, an $id, x-from without
// x-type: file, a credential or file mark where it marks no value, a
// literal as the default or an allowed value of a credential property, a
// string of another form than x-type: duration or x-type: cidr demands, two
// anchors of the same name, a reference that does not begin with # or names
// no schema or anchor in the configSchema, and a cycle of references that
// never descends into the value.
func (c *checker) precheck(value any) *prechecker {
	p := &prechecker{checker: c}
	var objects []schemaAt
	positions := map[string]bool{}
	walkSchema(value, nil, "", func(v any, loc []string, inert string) {
		positions[locKey(loc)] = true
		if m, ok := v.(map[string]any); ok {
			objects = append(objects, schemaAt{loc, m, inert})
		}
	})
	type declaration struct {
		loc []string
		at  finding.Position
	}
	declarations := map[string][]declaration{}
	p.index = indexMarks(value)
	secrets := p.index.secrets()
	view := newMergeView(value)
	for _, o := range objects {
		for _, k := range slices.Sorted(maps.Keys(o.m)) {
			l := child(o.loc, k)
			switch {
			case k == "$id":
				c.add(l, c.key(l), "%s: not allowed in a configSchema", c.path(l))
			case replacements[k] != "":
				c.add(l, c.key(l), "%s: not a keyword of JSON Schema draft 2020-12; use %s", c.path(l), replacements[k])
			case !keywords[k]:
				c.add(l, c.key(l), "%s: not a keyword of JSON Schema draft 2020-12", c.path(l))
			default:
				continue
			}
			p.notAllowed = append(p.notAllowed, l)
		}
		if v, ok := o.m["$schema"]; ok {
			if text, _ := v.(string); text != draft2020 {
				l := child(o.loc, "$schema")
				c.add(l, c.value(l), "%s: must be %s", c.path(l), draft2020)
			}
		}
		xtype, _ := o.m["x-type"].(string)
		if _, ok := o.m["x-from"]; ok && xtype != "file" {
			l := child(o.loc, "x-from")
			c.add(l, c.value(l), "%s: needs x-type: file", c.path(l))
		}
		if (xtype == "credential" || xtype == "file") && o.inert != "" {
			l := child(o.loc, "x-type")
			c.add(l, c.value(l), "%s: marks no value of the config below %s", c.path(l), o.inert)
		}
		p.stringForms(view, o, secrets)
		for _, k := range []string{"$anchor", "$dynamicAnchor"} {
			name, ok := o.m[k].(string)
			if !ok || !anchorPattern.MatchString(name) {
				continue // the metaschema reports it
			}
			l := child(o.loc, k)
			declarations[name] = append(declarations[name], declaration{l, position(c.value(l))})
		}
	}
	p.credentialValues(value, secrets)
	// A name declared twice is one finding at each later declaration in the
	// file, except one in the same subschema, where $anchor and
	// $dynamicAnchor may share it.
	anchors := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(declarations)) {
		ds := declarations[name]
		slices.SortStableFunc(ds, func(a, b declaration) int { return finding.ComparePosition(a.at, b.at) })
		first := ds[0].loc
		anchors[name] = first
		for _, d := range ds[1:] {
			if !slices.Equal(first[:len(first)-1], d.loc[:len(d.loc)-1]) {
				c.add(d.loc, c.value(d.loc), "%s: the same anchor as %s", c.path(d.loc), c.path(first))
			}
		}
	}
	// Anchors declared in the value of a key that is not allowed: a
	// reference to one gets no finding of its own.
	hidden := map[string]bool{}
	for _, l := range p.notAllowed {
		walkAny(valueAt(value, l), func(m map[string]any) {
			for _, k := range []string{"$anchor", "$dynamicAnchor"} {
				if name, ok := m[k].(string); ok {
					hidden[name] = true
				}
			}
		})
	}
	type ref struct {
		from, target []string
		keyword      string
	}
	var refs []ref
	for _, o := range objects {
		for _, k := range refKeywords {
			text, ok := o.m[k].(string)
			if !ok {
				continue // the metaschema reports it
			}
			l := child(o.loc, k)
			target, problem := resolveRef(text, positions, anchors)
			switch {
			case problem != "" && target != nil && atOrBelow(target, p.notAllowed):
				// the key it names into is reported
			case problem != "" && target == nil && hidden[strings.TrimPrefix(text, "#")]:
				// the key whose value declares the anchor is reported
			case problem != "":
				c.add(l, c.value(l), "%s: %s", c.path(l), problem)
			default:
				refs = append(refs, ref{o.loc, target, k})
			}
		}
	}
	// A cycle needs a reference, because every other edge leads deeper
	// into the configSchema. The references that resolve are searched
	// whatever else is reported. One finding per group of subschemas that
	// refer to each other in a cycle, at its first reference in the file.
	edges := map[string][]string{}
	for _, o := range objects {
		for _, next := range inPlace(o) {
			edges[locKey(o.loc)] = append(edges[locKey(o.loc)], locKey(next))
		}
	}
	isMap := func(loc []string) bool { _, ok := valueAt(value, loc).(map[string]any); return ok }
	for _, r := range refs {
		if isMap(r.target) {
			edges[locKey(r.from)] = append(edges[locKey(r.from)], locKey(r.target))
		}
	}
	component := components(objects, edges)
	at := func(r ref) finding.Position { return position(c.value(child(r.from, r.keyword))) }
	first := map[int]ref{}
	for _, r := range refs {
		from := component[locKey(r.from)]
		if !isMap(r.target) || from != component[locKey(r.target)] || !cyclic(from, component, edges) {
			continue
		}
		if f, ok := first[from]; !ok || finding.ComparePosition(at(r), at(f)) < 0 {
			first[from] = r
		}
	}
	for _, id := range slices.Sorted(maps.Keys(first)) {
		r := first[id]
		l := child(r.from, r.keyword)
		c.add(l, c.value(l), "%s: forms a cycle of references that never descends into the value", c.path(l))
	}
	return p
}

// credentialValues reports each credential value that the configSchema names
// and that must be { credential: <path> } but is not: a default, const, or
// item of enum or examples, or a part of one. A part of a reference is not
// reported where any subschema marks the value that is the reference, nor is
// anything below a key that is not allowed. One finding at the key says that
// the credential values cannot be found.
func (p *prechecker) credentialValues(value any, secrets secrets) {
	var certain [][]string
	tooMany := secrets.tooMany
	if !tooMany {
		certain, tooMany = p.index.certain()
	}
	if tooMany {
		p.add([]string{}, p.start, "%s: combines its subschemas in too many ways to find the credential values in it", p.base)
	}
	for _, l := range certain {
		reference := isCredential(valueAt(value, l))
		for n := range l {
			reference = reference || secrets.marked[locKey(l[:n])] && isCredential(valueAt(value, l[:n]))
		}
		if !reference && !atOrBelow(l, p.notAllowed) {
			p.add(l, p.value(l), "%s: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential%s", p.path(l), badPath(valueAt(value, l)))
		}
	}
}

// stringForms reports every string in a default, const, or item of enum or
// examples that has another form than x-type: duration or x-type: cidr
// demands. The value is checked as one of the schema that holds it, and only
// against the marks that merging finds (spec 002, Durations and networks).
// A string at or below a credential value is not checked.
func (p *prechecker) stringForms(view *mergeView, o schemaAt, secrets secrets) {
	var a applied
	eachValue(o, func(l []string, v any) {
		if a == nil {
			a = view.apply(o.loc)
		}
		view.badValues(a, v, l, func(loc []string, form string) {
			if !secrets.covers(loc) {
				p.add(loc, p.value(loc), "%s: must be %s", p.path(loc), formats[form])
			}
		})
	})
}

// eachValue calls f with every value that a schema names, a default, a
// const, or an item of enum or examples, and its location.
func eachValue(o schemaAt, f func(loc []string, v any)) {
	for _, k := range []string{"default", "const"} {
		if v, ok := o.m[k]; ok {
			f(child(o.loc, k), v)
		}
	}
	for _, k := range []string{"enum", "examples"} {
		if l, ok := o.m[k].([]any); ok {
			for i, v := range l {
				f(child(child(o.loc, k), strconv.Itoa(i)), v)
			}
		}
	}
}

// eachAnyValue calls f as eachValue does, and with an enum or examples that
// is no list as one value.
func eachAnyValue(o schemaAt, f func(loc []string, v any)) {
	eachValue(o, f)
	for _, k := range []string{"enum", "examples"} {
		if v, ok := o.m[k]; ok {
			if _, ok := v.([]any); !ok {
				f(child(o.loc, k), v)
			}
		}
	}
}

func position(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}

// resolveRef returns the location a reference names, or why it names none;
// for a JSON pointer that names nothing it returns the pointer as well.
func resolveRef(text string, positions map[string]bool, anchors map[string][]string) ([]string, string) {
	frag, ok := strings.CutPrefix(text, "#")
	switch {
	case !ok:
		return nil, "must refer to a part of the configSchema, with #"
	case frag == "":
		return []string{}, ""
	case strings.HasPrefix(frag, "/"):
		loc, ok := refPointer(frag)
		if !ok {
			return nil, "names no schema in the configSchema"
		}
		if !positions[locKey(loc)] {
			return loc, "names no schema in the configSchema"
		}
		return loc, ""
	}
	a, ok := anchors[frag]
	if !ok {
		return nil, "names no anchor of the configSchema"
	}
	return a[:len(a)-1], ""
}

// refPointer decodes the JSON pointer of a reference, without its #.
func refPointer(frag string) ([]string, bool) {
	decoded, err := url.PathUnescape(frag)
	if err != nil {
		return nil, false
	}
	loc := []string{}
	for _, t := range strings.Split(decoded[1:], "/") {
		loc = append(loc, strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~"))
	}
	return loc, true
}

// inPlace returns the subschemas that a schema applies to the same value.
func inPlace(o schemaAt) [][]string {
	var out [][]string
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		if l, ok := o.m[k].([]any); ok {
			for i := range l {
				out = append(out, child(child(o.loc, k), strconv.Itoa(i)))
			}
		}
	}
	for _, k := range []string{"not", "if", "then", "else"} {
		if _, ok := o.m[k]; ok {
			out = append(out, child(o.loc, k))
		}
	}
	for _, k := range []string{"dependentSchemas"} {
		if m, ok := o.m[k].(map[string]any); ok {
			for _, name := range slices.Sorted(maps.Keys(m)) {
				out = append(out, child(child(o.loc, k), name))
			}
		}
	}
	return out
}

// components numbers the strongly connected components of the graph of
// subschemas (Tarjan), in the order of objects.
func components(objects []schemaAt, edges map[string][]string) map[string]int {
	index, low, comp := map[string]int{}, map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	next, count := 0, 0
	var visit func(v string)
	visit = func(v string) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range edges[v] {
			if _, seen := index[w]; !seen {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp[w] = count
				if w == v {
					break
				}
			}
			count++
		}
	}
	for _, o := range objects {
		if _, seen := index[locKey(o.loc)]; !seen {
			visit(locKey(o.loc))
		}
	}
	return comp
}

// cyclic reports whether a component holds a cycle: more than one schema,
// or one that applies itself.
func cyclic(c int, comp map[string]int, edges map[string][]string) bool {
	var members []string
	for k, v := range comp {
		if v == c {
			members = append(members, k)
		}
	}
	if len(members) > 1 {
		return true
	}
	return slices.Contains(edges[members[0]], members[0])
}

func locKey(loc []string) string {
	var b []byte
	for _, token := range loc {
		b = strconv.AppendInt(b, int64(len(token)), 10)
		b = append(b, ':')
		b = append(b, token...)
	}
	return string(b)
}

// The keywords of draft 2020-12 whose values are schemas: one schema, a map
// of schemas, or a list of schemas.
var (
	schemaKeywords    = []string{"additionalProperties", "contains", "contentSchema", "else", "if", "items", "not", "propertyNames", "then", "unevaluatedItems", "unevaluatedProperties"}
	schemaMapKeywords = []string{"$defs", "dependentSchemas", "patternProperties", "properties"}
	schemaListKeyword = []string{"allOf", "anyOf", "oneOf", "prefixItems"}
)

// inertKeywords are the keywords whose subschemas describe no value of the
// config that a credential or file mark could stand for.
var inertKeywords = []string{"contains", "contentSchema", "if", "not", "propertyNames", "unevaluatedItems", "unevaluatedProperties"}

// walkSchema calls f for every subschema, a map or a boolean, with its
// location and the first keyword of inertKeywords above it, in the order
// of the keys.
func walkSchema(v any, loc []string, inert string, f func(any, []string, string)) {
	switch v.(type) {
	case map[string]any, bool:
	default:
		return
	}
	f(v, loc, inert)
	s, ok := v.(map[string]any)
	if !ok {
		return
	}
	below := func(k string) string {
		if inert == "" && slices.Contains(inertKeywords, k) {
			return k
		}
		return inert
	}
	for _, k := range slices.Sorted(maps.Keys(s)) {
		switch {
		case slices.Contains(schemaKeywords, k):
			walkSchema(s[k], child(loc, k), below(k), f)
		case slices.Contains(schemaMapKeywords, k):
			if m, ok := s[k].(map[string]any); ok {
				for _, name := range slices.Sorted(maps.Keys(m)) {
					walkSchema(m[name], child(child(loc, k), name), inert, f)
				}
			}
		case slices.Contains(schemaListKeyword, k):
			if l, ok := s[k].([]any); ok {
				for i, item := range l {
					walkSchema(item, child(child(loc, k), strconv.Itoa(i)), inert, f)
				}
			}
		}
	}
}

// collapseMeta prepares the errors of the metaschema check: the one anyOf
// of the metaschema, on type, reports the items at fault if the value is a
// list, and otherwise the value as a whole.
func collapseMeta(e *jsonschema.ValidationError) *jsonschema.ValidationError {
	if e == nil {
		return nil
	}
	out := *e
	out.Causes = nil
	if _, ok := e.ErrorKind.(*kind.AnyOf); ok {
		leaves := collect(e, nil, nil)
		for _, leaf := range leaves {
			if len(leaf.InstanceLocation) > len(e.InstanceLocation) {
				out.Causes = append(out.Causes, leaf)
			}
		}
		// A list of type names that repeats one is reported at the item
		// that repeats it, also next to an item at fault.
		for _, leaf := range leaves {
			if _, unique := leaf.ErrorKind.(*kind.UniqueItems); unique {
				out.Causes = append(out.Causes, leaf)
			}
		}
		return &out
	}
	for _, cause := range e.Causes {
		out.Causes = append(out.Causes, collapseMeta(cause))
	}
	return &out
}

// collapse makes every anyOf, oneOf and contains error an innermost one:
// the value fails the keyword as a whole, which is one problem.
func collapse(e *jsonschema.ValidationError) *jsonschema.ValidationError {
	if e == nil {
		return nil
	}
	out := *e
	switch e.ErrorKind.(type) {
	case *kind.AnyOf, *kind.OneOf, *kind.Contains, *kind.MinContains:
		out.Causes = nil
		return &out
	}
	out.Causes = nil
	for _, cause := range e.Causes {
		out.Causes = append(out.Causes, collapse(cause))
	}
	return &out
}

// ConfigCheck says how CheckConfig and CheckProperty check a value.
type ConfigCheck struct {
	// Config is the code for a value that violates the configSchema.
	Config finding.Code
	// Credential is the code for a value of a credential property that is
	// not { credential: <path> }.
	Credential finding.Code
	// Required keeps the errors of required and dependentRequired, which a
	// policy entry's config leaves out and a plan's rateLimit and a
	// contract's overrides do not (spec 001, Plans and contracts).
	Required bool
	// Partial leaves out the errors of minProperties as well, for a config
	// that lacks what an entry with an error may set (spec 002, Incomplete
	// chains).
	Partial bool
}

// CheckConfig checks the config at n, the value of the field named path
// whose key is key, against the configSchema (spec 001, Policy entries):
// unless check.Required, without required, so errors of required and
// dependentRequired are dropped and an anyOf or oneOf counts as matched when
// one of its branches fails only because of them. A value at or below a
// property marked x-type: credential is checked only to be
// { credential: <path> }, so its errors are dropped the same way. A failed
// anyOf, oneOf or contains is one finding at the value.
func (cs *ConfigSchema) CheckConfig(n, key *source.Node, path string, units []finding.Unit, check ConfigCheck) ([]Violation, error) {
	value, bad := n.Plain()
	if len(bad) > 0 { // SCHEMA reports it
		return nil, nil
	}
	return cs.check(cs.s, value, n, key, path, units, check, cs.Credentials(value), nil)
}

// Declared reports whether name is a key of properties at the root of the
// configSchema, as written (spec 001, CONTRACT_OVERRIDE): references, allOf
// and the like are not followed, and a boolean configSchema declares none.
func (cs *ConfigSchema) Declared(name string) bool {
	m, _ := cs.raw.(map[string]any)
	props, _ := m["properties"].(map[string]any)
	_, ok := props[name]
	return ok
}

// CheckProperty checks the value n of the declared property name, as in a
// contract's overrides, whose key is key and whose path in messages is
// path: against the schema of that property only, with required (spec 001,
// CONTRACT_OVERRIDE). Its credential properties are those of marks, the
// credential locations that Credentials finds in the whole map that holds
// the property, and are checked as in CheckConfig; if the map itself is
// marked, no error of the property is reported. A value JSON cannot
// represent is SCHEMA, so the errors at or below it are dropped like those
// of a credential property and nothing else is reported about it. An error
// means the configSchema cannot be compiled after all.
func (cs *ConfigSchema) CheckProperty(name string, n, key *source.Node, path string, units []finding.Unit, check ConfigCheck, marks [][]string) ([]Violation, error) {
	s, ok := cs.properties[name]
	if !ok {
		var err error
		ptr := strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
		if s, err = cs.comp.Compile(configURL + "#/properties/" + url.PathEscape(ptr)); err != nil {
			return nil, err
		}
		cs.properties[name] = s
	}
	value, bad := n.Plain()
	var unknown [][]string
	for _, b := range bad {
		unknown = append(unknown, b.Location)
	}
	var credentials [][]string
	for _, loc := range marks {
		switch {
		case len(loc) == 0:
			// The whole map is marked: the property is below a credential,
			// so its errors are dropped, and only a declared key that is
			// marked itself gets a finding of its own.
			unknown = append(unknown, []string{})
		case loc[0] == name:
			credentials = append(credentials, loc[1:])
		}
	}
	return cs.check(s, value, n, key, path, units, check, credentials, unknown)
}

// check validates value, read from n, against s and reports as CheckConfig
// does. The errors at or below a credential location or an unknown one are
// dropped; a credential location at, above or below an unknown one gets no
// finding of its own.
func (cs *ConfigSchema) check(s *jsonschema.Schema, value any, n, key *source.Node, path string, units []finding.Unit, check ConfigCheck, credentials, unknown [][]string) ([]Violation, error) {
	ks, err := compiled()
	if err != nil {
		return nil, err
	}
	c := checker{locator: locator{root: n, start: key, base: path}, units: units, code: check.Config, config: cs}
	var ve *jsonschema.ValidationError
	if err := s.Validate(value); err != nil && !errors.As(err, &ve) {
		return nil, err
	}
	dropped := slices.Concat(credentials, unknown)
	if top := collapse(prune(ve, dropped, check)); top != nil {
		c.report(ks, value, top, nil)
	}
	if check.Required {
		c.oneMissing()
	}
	// Two equal items of a list are reported at the later one, which may
	// be a credential property itself. A key error at the name of such a
	// property is kept.
	c.out = slices.DeleteFunc(c.out, func(v Violation) bool { return atOrBelow(v.owner(), dropped) })
	c.code = check.Credential
	for _, loc := range credentials {
		if atOrBelow(loc, unknown) || slices.ContainsFunc(unknown, func(u []string) bool { return hasPrefix(u, loc) }) {
			continue
		}
		if !isCredential(valueAt(value, loc)) {
			c.add(loc, c.value(loc), "%s: must be a reference { credential: <path> } to the secret store%s", c.path(loc), badPath(valueAt(value, loc)))
		}
	}
	return c.out, nil
}

// oneMissing keeps one finding per missing property (spec 001, Required
// properties): the one at the key of the map when the map requires it
// anyway, or when two conditions require it at different fields; the first
// when they require it at the same field.
func (c *checker) oneMissing() {
	keep := map[string]int{}
	var out []Violation
	for _, v := range c.out {
		if !v.missing {
			out = append(out, v)
			continue
		}
		i, seen := keep[locKey(v.Location)]
		switch {
		case !seen:
			keep[locKey(v.Location)] = len(out)
			out = append(out, v)
		case out[i].At == nil:
		case !slices.Equal(v.At, out[i].At): // also when v is unconditional
			loc, m := v.Location[:len(v.Location)-1], v.Location[len(v.Location)-1]
			n := c.entry(loc)
			out[i].Position = finding.Position{File: n.File, Line: n.Line, Column: n.Column}
			out[i].Message = fmt.Sprintf("%s%s is missing", c.prefix(loc), m)
			out[i].At, out[i].Where = nil, loc
		}
	}
	c.out = out
}

// isCredential reports whether a value is { credential: <path> }: a map
// with the single key credential whose value has the form of a path in the
// secret store.
func isCredential(v any) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return false
	}
	path, _ := m["credential"].(string)
	return bundle.ValidCredentialPath(path)
}

// badPath says what is wrong with a value that is a reference but for the form
// of its path, "" for any other one.
func badPath(v any) string {
	m, _ := v.(map[string]any)
	if path, _ := m["credential"].(string); path == "" || len(m) != 1 {
		return ""
	}
	return "; the path must be " + forms["group.json#/$defs/credentialPath"]
}

// prune drops from an error tree every error at or below one of the
// dropped locations and, unless check.Required, the errors of required and
// dependentRequired, with check.Partial also those of minProperties. An anyOf or oneOf that fails is dropped as a whole when
// one of its branches fails only because of those. contains, minContains
// and maxContains are kept as the library reports them. A wrapper whose
// causes are all dropped is dropped too. It returns nil if nothing remains.
func prune(e *jsonschema.ValidationError, dropped [][]string, check ConfigCheck) *jsonschema.ValidationError {
	if e == nil {
		return nil
	}
	switch e.ErrorKind.(type) {
	case *kind.Required, *kind.DependentRequired:
		if !check.Required {
			return nil
		}
	case *kind.MinProperties:
		if check.Partial {
			return nil
		}
	}
	if atOrBelow(e.InstanceLocation, dropped) {
		return nil
	}
	switch e.ErrorKind.(type) {
	case *kind.Contains, *kind.MinContains:
		return e
	}
	if len(e.Causes) == 0 {
		return e
	}
	var causes []*jsonschema.ValidationError
	for _, cause := range e.Causes {
		if p := prune(cause, dropped, check); p != nil {
			causes = append(causes, p)
		}
	}
	switch e.ErrorKind.(type) {
	case *kind.AnyOf, *kind.OneOf:
		if len(causes) < len(e.Causes) {
			return nil
		}
	default:
		if len(causes) == 0 {
			return nil
		}
	}
	out := *e
	out.Causes = causes
	return &out
}

// Credentials returns the credential locations in a config, see
// Credentials.
func (cs *ConfigSchema) Credentials(v any) [][]string {
	return cs.marks().find([]string{}, v, "credential")
}

// marks returns the index of the marks in the configSchema, built once.
func (cs *ConfigSchema) marks() *markIndex {
	if cs.index == nil {
		cs.index = indexMarks(cs.raw)
	}
	return cs.index
}

// Credentials returns the locations in the instance v of the properties
// that the configSchema value schema marks x-type: credential, sorted, and
// none below another (spec 001, Policy entries, Credentials). It reads the
// configSchema as written, valid or not, so that masking does not depend
// on it: the schema is applied to the instance through properties,
// patternProperties, additionalProperties, prefixItems, items, and the
// subschemas of markIndex.applied, so it finds too many rather than too
// few. A pattern that is not valid RE2 counts as matching every key, and
// additionalProperties still applies to a key that nothing else matches.
// Nothing below a marked location is walked. A mark below the other keywords is DEF_SCHEMA_INVALID.
func Credentials(schema, v any) [][]string { return marked(schema, []string{}, v, "credential") }

// FileMarks returns the locations in the instance v of the values that the
// subschema at at of the configSchema value schema marks x-type: file, as
// Credentials finds credentials: in every branch, whether or not the value
// matches it, so that a file a config may mean is never reported unused
// (spec 001, Files). Nothing below a credential mark is walked, and the
// caller drops the locations at or below the credentials of every version
// of the definition.
func FileMarks(schema any, at []string, v any) [][]string { return marked(schema, at, v, "file") }

// marked returns the locations in the instance v that mark, a value of
// x-type, marks through the subschema at at of schema.
func marked(schema any, at []string, v any, mark string) [][]string {
	return indexMarks(schema).find(at, v, mark)
}

// find walks the subschema at at and the instance v together and returns the
// locations that mark, a value of x-type, marks.
func (x *markIndex) find(at []string, v any, mark string) [][]string {
	var out [][]string
	seen := map[string]bool{}
	var walk func(at []string, v any, loc []string)
	walk = func(at []string, v any, loc []string) {
		x.steps++
		var s map[string]any
		switch here := valueAt(x.raw, at).(type) {
		case map[string]any:
			s = here
		case []any: // the wrong form, each of its elements counts
			for i := range here {
				walk(child(at, strconv.Itoa(i)), v, loc)
			}
			return
		default:
			return
		}
		key := locKey(at) + "\x00" + locKey(loc)
		if seen[key] {
			return
		}
		seen[key] = true
		switch s["x-type"] {
		case mark:
			out = append(out, slices.Clone(loc))
			return
		case "credential":
			return
		}
		for _, next := range x.applied(at, s) {
			walk(next, v, loc)
		}
		switch inst := v.(type) {
		case map[string]any:
			if _, bad := inst[source.BadKey]; bad && len(inst) == 1 {
				return // a value that JSON cannot represent
			}
			props, _ := s["properties"].(map[string]any)
			pattern, _ := s["patternProperties"].(map[string]any)
			for _, k := range slices.Sorted(maps.Keys(inst)) {
				matched := false
				if _, ok := props[k]; ok {
					walk(child(child(at, "properties"), k), inst[k], child(loc, k))
					matched = true
				}
				for _, p := range slices.Sorted(maps.Keys(pattern)) {
					re := x.pattern(p)
					if re == nil || re.MatchString(k) {
						walk(child(child(at, "patternProperties"), p), inst[k], child(loc, k))
						matched = matched || re != nil
					}
				}
				if !matched {
					walk(child(at, "additionalProperties"), inst[k], child(loc, k))
				}
			}
		case []any:
			prefix, _ := s["prefixItems"].([]any)
			_, each := s["prefixItems"].(map[string]any) // meant for every element
			for i, item := range inst {
				if each {
					walk(child(at, "prefixItems"), item, child(loc, strconv.Itoa(i)))
				}
				if i < len(prefix) {
					walk(child(child(at, "prefixItems"), strconv.Itoa(i)), item, child(loc, strconv.Itoa(i)))
				} else {
					walk(child(at, "items"), item, child(loc, strconv.Itoa(i)))
				}
				if mark == "file" && len(prefix) > 0 { // merging can move an element
					for j := range prefix {
						walk(child(child(at, "prefixItems"), strconv.Itoa(j)), item, child(loc, strconv.Itoa(i)))
					}
					walk(child(at, "items"), item, child(loc, strconv.Itoa(i)))
				}
			}
		}
	}
	walk(at, v, nil)
	if mark == "credential" {
		return outermost(out)
	}
	// A file mark below another one, in another branch, is a path of its
	// own; only a credential covers what lies below it.
	slices.SortFunc(out, slices.Compare)
	return slices.CompactFunc(out, slices.Equal)
}

// outermost sorts locations and leaves out those at or below another one.
func outermost(locs [][]string) [][]string {
	slices.SortFunc(locs, slices.Compare)
	var out [][]string
	for _, l := range locs {
		// Everything below a location follows it in the order.
		if len(out) == 0 || !hasPrefix(l, out[len(out)-1]) {
			out = append(out, l)
		}
	}
	return out
}

// markIndex indexes a configSchema as written for what it marks x-type:
// credential (spec 001, Messages and secrets). Every map and boolean at any
// depth counts as a subschema, also in the value of a key that is not
// allowed, and a reference to an anchor declared more than once leads to
// every declaration, so that marks are found too often rather than too
// rarely, also in a configSchema with DEF_SCHEMA_INVALID. An anchor in a
// value, such as an example, is one only if nothing else declares it.
type markIndex struct {
	raw       any
	positions map[string]bool
	patterns  map[string]*regexp.Regexp
	anchors   map[string][][]string
	// steps counts the steps of find and of the search for credential
	// values, which ends at limit; found is its result.
	steps, limit int
	found        *secrets
}

func indexMarks(schema any) *markIndex {
	x := &markIndex{raw: schema, positions: map[string]bool{}, patterns: map[string]*regexp.Regexp{}, anchors: map[string][][]string{}}
	values := map[string]bool{}
	walkSchema(schema, []string{}, "", func(v any, loc []string, _ string) {
		for _, k := range []string{"default", "const", "enum", "examples"} {
			values[locKey(child(loc, k))] = true
		}
	})
	inValue := map[string][][]string{} // the anchors in a value such as an example
	var walk func(v any, loc []string, anchors map[string][][]string)
	walk = func(v any, loc []string, anchors map[string][][]string) {
		if values[locKey(loc)] {
			anchors = inValue
		}
		switch s := v.(type) {
		case bool:
			x.positions[locKey(loc)] = true
		case map[string]any:
			x.positions[locKey(loc)] = true
			for _, k := range []string{"$anchor", "$dynamicAnchor"} {
				if name, ok := s[k].(string); ok && !slices.ContainsFunc(anchors[name], func(l []string) bool { return slices.Equal(l, loc) }) {
					anchors[name] = append(anchors[name], loc)
				}
			}
			for _, k := range slices.Sorted(maps.Keys(s)) {
				walk(s[k], child(loc, k), anchors)
			}
		case []any:
			x.positions[locKey(loc)] = true // may stand for a subschema
			for i, item := range s {
				walk(item, child(loc, strconv.Itoa(i)), anchors)
			}
		}
	}
	walk(schema, []string{}, x.anchors)
	for name, locs := range inValue {
		if len(x.anchors[name]) == 0 {
			x.anchors[name] = locs
		}
	}
	return x
}

// targets returns the subschemas a reference names.
func (x *markIndex) targets(text string) [][]string {
	frag, ok := strings.CutPrefix(text, "#")
	switch {
	case !ok:
		return nil
	case frag == "":
		return [][]string{{}}
	case strings.HasPrefix(frag, "/"):
		if loc, ok := refPointer(frag); ok && x.positions[locKey(loc)] {
			return [][]string{loc}
		}
		return nil
	}
	return x.anchors[frag]
}

// applied returns the subschemas that the subschema s at at applies to the
// same value and that can mark it: what $ref and $dynamicRef name, every
// branch of allOf, anyOf and oneOf, then, else, and every schema of
// dependentSchemas, whether or not its property is present.
func (x *markIndex) applied(at []string, s map[string]any) [][]string {
	var next [][]string
	for _, k := range refKeywords {
		if text, ok := s[k].(string); ok {
			next = append(next, x.targets(text)...)
		}
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		switch l := s[k].(type) {
		case []any:
			for i := range l {
				next = append(next, child(child(at, k), strconv.Itoa(i)))
			}
		case map[string]any: // meant as the only one
			next = append(next, child(at, k))
		}
	}
	for _, k := range []string{"then", "else"} {
		if _, ok := s[k]; ok {
			next = append(next, child(at, k))
		}
	}
	if deps, ok := s["dependentSchemas"].(map[string]any); ok {
		for _, d := range slices.Sorted(maps.Keys(deps)) {
			next = append(next, child(child(at, "dependentSchemas"), d))
		}
	}
	return next
}

// walkAny calls f for every map in a value, at any depth.
func walkAny(v any, f func(map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		f(x)
		for _, k := range slices.Sorted(maps.Keys(x)) {
			walkAny(x[k], f)
		}
	case []any:
		for _, item := range x {
			walkAny(item, f)
		}
	}
}
