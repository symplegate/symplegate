package oasload

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	counted "github.com/symplegate/symplegate/third_party/regexp"
)

// The media types of a form, a multipart and a text body, which the
// validator reads against their schema besides JSON (spec 010, Forms,
// multipart and text).
const (
	FormType      = "application/x-www-form-urlencoded"
	MultipartType = "multipart/form-data"
	TextType      = "text/plain"
)

// BodyKind is a type of body that the validator reads against a schema.
type BodyKind uint8

const (
	KindJSON BodyKind = iota
	KindForm
	KindMultipart
	KindText
)

// KeyKinds gives the kinds of body that a key of a content map checks, in
// the order of BodyKind: JSON if one of its media ranges is JSON or a
// wildcard that a JSON request can meet, and each of the three types that
// it names. A wildcard checks only JSON (spec 010, Media types).
func KeyKinds(key string) []BodyKind {
	ranges := MediaRanges(key)
	var out []BodyKind
	if slices.ContainsFunc(ranges, JSONRange) {
		out = append(out, KindJSON)
	}
	for _, k := range []struct {
		kind BodyKind
		typ  string
	}{{KindForm, FormType}, {KindMultipart, MultipartType}, {KindText, TextType}} {
		if slices.Contains(ranges, k.typ) {
			out = append(out, k.kind)
		}
	}
	return out
}

// FieldsBody is what the check of a form or a multipart body takes from
// its media type, read once at the load (spec 010, Forms, multipart and
// text). A key without a schema has one too, with no schema and no names:
// its body is read all the same.
type FieldsBody struct {
	// Schema is compiled with the changes of the top of a form or a
	// multipart body (converter.top); nil for a key without a schema.
	Schema *jsonschema.Schema
	// On holds the schemas on the value of the body (bodyValue).
	On []*openapi3.Schema
	// Fields holds the names that properties declares in a schema of on,
	// each with whether it takes a field, a file or either, which matters
	// in a multipart body only (takesOf, in internal/oas).
	Fields map[string]Takes
	// Patterns are the keys of patternProperties in the schemas of on, in
	// their order and the order of the keys.
	Patterns []NamePattern
	// Other is what a name that neither covers takes (otherTakes).
	Other Takes
	// Decides reports whether a schema of on sets additionalProperties or
	// unevaluatedProperties: rules.undeclaredField: reject then leaves the
	// names that the schema does not declare to it (spec 010, A switch can
	// refuse them). Such a schema covers every name that neither properties nor
	// patternProperties covers, and OtherRead is how its values are read.
	Decides   bool
	OtherRead Reading
	// Props holds each name that properties declares, with its schemas.
	Props map[string]*FieldProp
	// Aliases gives, for a declared name folded as a query name is
	// (DeclaredKey), the declared name, the first in sort order of those
	// with this key; DeepAliases does so for the declared objects with
	// style deepObject, whose keys a backend reads by the name before the
	// first [ (spec 010, A name in another spelling).
	Aliases, DeepAliases map[string]string
	// Folds is the bytes of the longest key of aliases.
	Folds int
}

// NamePattern is a key of patternProperties, compiled with the copy of
// Go's matcher whose match counts its steps, what its schema takes, and how
// a value of a name that it covers is read.
type NamePattern struct {
	Regexp *counted.Regexp
	Takes  Takes
	Read   Reading
}

// newFieldsBody reads the names of a form or a multipart body from the
// schema of its media type; sch is that schema compiled, or nil.
func newFieldsBody(mt *openapi3.MediaType, sch *jsonschema.Schema, kind BodyKind) *FieldsBody {
	f := &FieldsBody{
		Schema: sch, On: bodyValue(mt.Schema), Fields: map[string]Takes{},
		Props: map[string]*FieldProp{}, Aliases: map[string]string{}, DeepAliases: map[string]string{},
	}
	for _, s := range f.On {
		for _, key := range slices.Sorted(maps.Keys(s.PatternProperties)) {
			// The load has refused a key that Go cannot compile.
			if re, err := counted.Compile(goPattern(key)); err == nil {
				sr := s.PatternProperties[key]
				f.Patterns = append(f.Patterns, NamePattern{Regexp: re, Takes: schemaTakes(sr), Read: readingOf([]*openapi3.SchemaRef{sr})})
			}
		}
		f.Decides = f.Decides || setsOther(s.AdditionalProperties) || setsOther(s.UnevaluatedProperties)
	}
	f.Other = otherTakes(f.On)
	f.OtherRead = readingOf(otherSchemas(f.On))
	f.declare(mt, kind)
	// A declared name takes what every schema of properties and every key
	// of patternProperties that covers it takes.
	for _, s := range f.On {
		for name, p := range s.Properties {
			t, ok := f.Fields[name]
			if !ok {
				for _, np := range f.Patterns {
					if np.Regexp.MatchString(name) {
						t = t.And(np.Takes)
					}
				}
			}
			f.Fields[name] = t.And(schemaTakes(p))
		}
	}
	return f
}

// declare reads the properties of the schemas on the value: for each name,
// its schemas, its shape and its encoding, and how its values are read,
// by its schemas and the keys of patternProperties that cover it. The
// style and explode of an encoding do not apply to a multipart body, whose
// parts are each one value (spec 010, Fields).
func (f *FieldsBody) declare(mt *openapi3.MediaType, kind BodyKind) {
	for _, s := range f.On {
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			if sr := s.Properties[name]; sr != nil && sr.Value != nil {
				p := f.Props[name]
				if p == nil {
					e := mt.Encoding[name]
					p = &FieldProp{Name: name, Serialization: e.SerializationMethod()}
					if kind == KindMultipart {
						p.Serialization = (*openapi3.Encoding)(nil).SerializationMethod()
					}
					if e != nil {
						p.Ranges = MediaRanges(e.ContentType)
					}
					f.Props[name] = p
				}
				p.Schemas = append(p.Schemas, sr)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Props)) {
		p := f.Props[name]
		for _, sr := range p.Schemas {
			if p.Shape = ShapeOf(sr); p.Shape != "" {
				break
			}
		}
		p.Read = readingOf(p.Schemas)
		for _, np := range f.Patterns {
			if np.Regexp.MatchString(name) {
				p.Read = p.Read.Or(np.Read)
			}
		}
		// A name and its spelling of a query name may differ, as qty and
		// QTY; the first declared name of a spelling counts.
		key := DeclaredKey(name)
		if _, ok := f.Aliases[key]; !ok {
			f.Aliases[key] = name
			f.Folds = max(f.Folds, len(key))
		}
		if _, ok := f.DeepAliases[key]; !ok && p.Deep() {
			f.DeepAliases[key] = name
		}
	}
}

// otherSchemas gives the schemas that cover a name that neither properties
// nor patternProperties covers: those of additionalProperties in the
// schemas of on, or where none sets it, those of unevaluatedProperties.
// A boolean has none.
func otherSchemas(on []*openapi3.Schema) []*openapi3.SchemaRef {
	for _, of := range []func(*openapi3.Schema) openapi3.BoolSchema{
		func(s *openapi3.Schema) openapi3.BoolSchema { return s.AdditionalProperties },
		func(s *openapi3.Schema) openapi3.BoolSchema { return s.UnevaluatedProperties },
	} {
		set := false
		var out []*openapi3.SchemaRef
		for _, s := range on {
			if b := of(s); setsOther(b) {
				set = true
				if b.Schema != nil {
					out = append(out, b.Schema)
				}
			}
		}
		if set {
			return out
		}
	}
	return nil
}

// Takes is what a name of a multipart body takes: a field, a file, or
// either (spec 010, Field or file).
type Takes uint8

const (
	TakesEither Takes = iota
	TakesFile
	TakesField
)

// And gives what a name takes that two schemas cover: a schema that takes
// either does not count, and a field wins over a file, because a name is
// binary only if every schema that counts is binary.
func (t Takes) And(o Takes) Takes { return max(t, o) }

// schemaTakes gives what a schema takes. A binary schema, or an array of
// binary items, takes a file (fileSchema). An empty schema, true and false
// take either: a file fits the first two as well as a field does, and
// neither fits false. Every other schema takes a field.
func schemaTakes(sr *openapi3.SchemaRef) Takes {
	switch {
	case fileSchema(sr):
		return TakesFile
	case sr == nil || sr.Value == nil || sr.Value.Always != nil || emptySchema(sr.Value):
		return TakesEither
	}
	return TakesField
}

// emptySchema reports whether a schema asserts nothing: it has no keyword
// but annotations.
func emptySchema(s *openapi3.Schema) bool {
	c := *s
	c.ReadOnly, c.WriteOnly, c.Examples, c.Comment, c.Defs = false, false, nil, "", nil
	return c.Not == nil && c.Discriminator == nil && c.IsEmpty()
}

func setsOther(b openapi3.BoolSchema) bool { return b.Has != nil || b.Schema != nil }

// bodyValue gives the schemas on the value of a body, each once: the schema
// and every schema of its allOf, anyOf, oneOf, not, if, then, else and
// dependentSchemas, through $ref and at any depth (spec 010, A switch can
// refuse them). Every member of a oneOf or an anyOf counts, also with a
// discriminator. The load refuses a schema whose value meets more than
// maxExpansion schemas, and the walk stops there.
func bodyValue(sr *openapi3.SchemaRef) []*openapi3.Schema {
	if sr == nil || sr.Value == nil {
		return nil
	}
	out := []*openapi3.Schema{sr.Value}
	seen := map[*openapi3.Schema]bool{sr.Value: true}
	for i := 0; i < len(out) && len(out) < maxSameValue; i++ {
		for _, m := range sameValue(out[i]) {
			if !seen[m.Value] {
				seen[m.Value] = true
				out = append(out, m.Value)
			}
		}
	}
	return out
}

// topOf gives the schemas at the top of a body schema: the schema and every
// schema that its allOf reaches, through $ref, each once.
func topOf(sr *openapi3.SchemaRef) []*openapi3.Schema {
	if sr == nil || sr.Value == nil {
		return nil
	}
	out := []*openapi3.Schema{sr.Value}
	seen := map[*openapi3.Schema]bool{sr.Value: true}
	for i := 0; i < len(out); i++ {
		for _, m := range out[i].AllOf {
			if m != nil && m.Value != nil && !seen[m.Value] {
				seen[m.Value] = true
				out = append(out, m.Value)
			}
		}
	}
	return out
}

// binarySchema reports whether a schema is binary itself: it has format:
// binary, or contentMediaType without contentEncoding (spec 010, Field or
// file). The load refuses contentMediaType in 3.0, as every keyword of
// 3.1 (API_DOCUMENT_INVALID).
func binarySchema(s *openapi3.Schema) bool {
	return s.Format == "binary" || s.ContentMediaType != "" && s.ContentEncoding == ""
}

// binaryItems reports whether a schema is an array of binary items.
func binaryItems(s *openapi3.Schema) bool {
	return s.Items != nil && s.Items.Value != nil && binarySchema(s.Items.Value)
}

// fileSchema reports whether the schema of a name is binary: binary itself,
// or an array of binary items.
func fileSchema(sr *openapi3.SchemaRef) bool {
	return sr != nil && sr.Value != nil && (binarySchema(sr.Value) || binaryItems(sr.Value))
}

// otherTakes gives what a name that neither properties nor
// patternProperties covers takes: what every additionalProperties in the
// schemas of on takes, or where none sets it, every unevaluatedProperties,
// which 3.0 lacks. A boolean takes either, and so does a name that no
// schema covers.
func otherTakes(on []*openapi3.Schema) Takes {
	for _, of := range []func(*openapi3.Schema) openapi3.BoolSchema{
		func(s *openapi3.Schema) openapi3.BoolSchema { return s.AdditionalProperties },
		func(s *openapi3.Schema) openapi3.BoolSchema { return s.UnevaluatedProperties },
	} {
		set, t := false, TakesEither
		for _, s := range on {
			if b := of(s); setsOther(b) {
				set, t = true, t.And(schemaTakes(b.Schema))
			}
		}
		if set {
			return t
		}
	}
	return TakesEither
}

// admits reports whether a schema can take a value of a type, object or
// string (spec 010, Forms, multipart and text): it is not false, neither
// its type nor a schema of its allOf leaves the type out, and its oneOf and
// its anyOf each have a member that takes one. A schema met again on the
// way takes it, so that the others decide.
func admits(sr *openapi3.SchemaRef, typ string) bool {
	memo := map[*openapi3.Schema]bool{}
	var walk func(sr *openapi3.SchemaRef) bool
	walk = func(sr *openapi3.SchemaRef) bool {
		if sr == nil || sr.Value == nil {
			return true
		}
		s := sr.Value
		if ok, done := memo[s]; done {
			return ok
		}
		memo[s] = true
		ok := (s.Always == nil || *s.Always) && (len(s.Type.Slice()) == 0 || s.Type.Permits(typ))
		for _, m := range s.AllOf {
			ok = ok && walk(m)
		}
		for _, list := range []openapi3.SchemaRefs{s.OneOf, s.AnyOf} {
			ok = ok && (len(list) == 0 || slices.ContainsFunc(list, walk))
		}
		memo[s] = ok
		return ok
	}
	return walk(sr)
}

// readsObject reports whether the encoding of a property of a form gives a
// style that the validator reads an object with: deepObject, or form with
// explode false.
func readsObject(e *openapi3.Encoding) bool {
	if e == nil {
		return false
	}
	sm := e.SerializationMethod()
	return sm.Style == openapi3.SerializationDeepObject || sm.Style == openapi3.SerializationForm && !sm.Explode
}

// fieldBody is a media type of a request body that one of the three types
// meets, with the first operation that has it.
type fieldBody struct {
	op   operation
	key  string
	mt   *openapi3.MediaType
	kind BodyKind
}

// String names the body in a finding, such as the form body of POST /a for
// "application/x-www-form-urlencoded".
func (b fieldBody) String() string {
	noun := map[BodyKind]string{KindForm: "form", KindMultipart: "multipart", KindText: "text/plain"}[b.kind]
	return fmt.Sprintf("the %s body of %s %s for %s", noun, b.op.method, b.op.path, Quote(b.key))
}

// fieldBodies gives, in a fixed order, each media type of a request body
// once for each of the three types that its key names.
func fieldBodies(ops []operation) []fieldBody {
	var out []fieldBody
	seen := map[*openapi3.MediaType]bool{}
	for _, o := range ops {
		if o.op.RequestBody == nil || o.op.RequestBody.Value == nil {
			continue
		}
		content := o.op.RequestBody.Value.Content
		for _, key := range slices.Sorted(maps.Keys(content)) {
			mt := content[key]
			if mt == nil || seen[mt] {
				continue
			}
			seen[mt] = true
			for _, k := range KeyKinds(key) {
				if k != KindJSON {
					out = append(out, fieldBody{op: o, key: key, mt: mt, kind: k})
				}
			}
		}
	}
	return out
}

// unreadable finds the form, multipart and text bodies whose schema the
// validator cannot read them against (spec 010, DOCUMENT_UNSUPPORTED): a
// form or multipart schema that is no object, an object property of a form
// without an encoding that reads one, an array of objects in a form, a
// oneOf or anyOf at the top of a multipart schema, and a text/plain schema
// that is no string.
func (r *reader) unreadable(ops []operation) []Finding {
	var out []Finding
	for _, b := range fieldBodies(ops) {
		// A key without a schema takes any value.
		sr := b.mt.Schema
		where := b.String()
		if b.kind == KindText {
			if !admits(sr, openapi3.TypeString) {
				out = append(out, r.finding(CodeDocumentUnsupported, locationOf(b.mt.Origin, "schema"), fmt.Sprintf(
					"The schema of %s is no string, and the validator reads such a body as one string: give it a string schema.", where)))
			}
			continue
		}
		if !admits(sr, openapi3.TypeObject) {
			out = append(out, r.finding(CodeDocumentUnsupported, locationOf(b.mt.Origin, "schema"), fmt.Sprintf(
				"The schema of %s is no object, and the validator reads a form or a multipart body as one object: give the body an object schema.", where)))
			continue
		}
		if b.kind == KindMultipart {
			out = append(out, r.topAlternatives(sr, where)...)
			continue
		}
		out = append(out, r.formProperties(b.mt, where)...)
	}
	return out
}

// topAlternatives finds the first oneOf or anyOf at the top of the schema
// of a multipart body.
func (r *reader) topAlternatives(sr *openapi3.SchemaRef, where string) []Finding {
	for _, s := range topOf(sr) {
		for _, x := range []struct {
			kw      string
			members openapi3.SchemaRefs
		}{{"oneOf", s.OneOf}, {"anyOf", s.AnyOf}} {
			if len(x.members) > 0 {
				return []Finding{r.finding(CodeDocumentUnsupported, refLocation(x.members[0]), fmt.Sprintf(
					"The schema of %s has %s at its top, which the validator cannot read the parts against: move it into a property.", where, x.kw))}
			}
		}
	}
	return nil
}

// formProperties finds the properties of a form that the validator cannot
// read: an object without an encoding of style deepObject, or form with
// explode false, and an array of objects. Each name is judged once.
func (r *reader) formProperties(mt *openapi3.MediaType, where string) []Finding {
	var out []Finding
	seen := map[string]bool{}
	for _, s := range bodyValue(mt.Schema) {
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			p := s.Properties[name]
			if seen[name] || p == nil || p.Value == nil {
				continue
			}
			switch ShapeOf(p) {
			case openapi3.TypeObject:
				if !readsObject(mt.Encoding[name]) {
					seen[name] = true
					out = append(out, r.finding(CodeDocumentUnsupported, refLocation(p), fmt.Sprintf(
						"The property %s of %s is an object, which the validator reads only with an encoding of style deepObject, or form with explode false: give it such an encoding.", Quote(name), where)))
				}
			case openapi3.TypeArray:
				if slices.ContainsFunc(AllItems(p, nil), func(items *openapi3.SchemaRef) bool { return ShapeOf(items) == openapi3.TypeObject }) {
					seen[name] = true
					out = append(out, r.finding(CodeDocumentUnsupported, refLocation(p), fmt.Sprintf(
						"The property %s of %s is an array of objects, which a form cannot carry: send them in a multipart body, one JSON part for each item.", Quote(name), where)))
				}
			}
		}
	}
	return out
}

// uncheckedParts finds what the check of a multipart body leaves out
// (spec 010, DOCUMENT_UNCHECKED): a file schema that asserts more than
// type string with format binary, uniqueItems on an array of files, the
// headers of an encoding that assert something, and an encoding.contentType
// of a field that names a type that the validator does not read.
func (r *reader) uncheckedParts(ops []operation) []Finding {
	var out []Finding
	files := map[*openapi3.Schema]bool{} // each warned once
	for _, b := range fieldBodies(ops) {
		if b.kind != KindMultipart {
			continue
		}
		where := b.String()
		for _, s := range bodyValue(b.mt.Schema) {
			for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
				out = append(out, r.uncheckedFile(s.Properties[name], "the property "+Quote(name), files)...)
			}
			for _, key := range slices.Sorted(maps.Keys(s.PatternProperties)) {
				out = append(out, r.uncheckedFile(s.PatternProperties[key], "the key "+Quote(key)+" of patternProperties", files)...)
			}
			out = append(out, r.uncheckedFile(s.AdditionalProperties.Schema, "additionalProperties", files)...)
			out = append(out, r.uncheckedFile(s.UnevaluatedProperties.Schema, "unevaluatedProperties", files)...)
		}
		f := newFieldsBody(b.mt, nil, KindMultipart)
		for _, name := range slices.Sorted(maps.Keys(b.mt.Encoding)) {
			e := b.mt.Encoding[name]
			if e == nil {
				continue
			}
			// A header given by $ref, which the load has dropped, counts as
			// one that asserts something.
			if r.dropped[e] || slices.ContainsFunc(slices.Collect(maps.Values(e.Headers)), assertingHeader) {
				out = append(out, r.finding(CodeDocumentUnchecked, locationOf(e.Origin, "headers"), fmt.Sprintf(
					"The headers of the encoding of %s of %s assert something, and the validator does not check the headers of a part.", Quote(name), where)))
			}
			if t, declared := f.Fields[name]; !declared || t == TakesFile {
				continue
			}
			if unread := unreadRanges(e.ContentType); len(unread) > 0 {
				out = append(out, r.finding(CodeDocumentUnchecked, locationOf(e.Origin, "contentType"), fmt.Sprintf(
					"The encoding of the field %s of %s names %s, so the validator checks its parts only for their presence and their Content-Type.", Quote(name), where, strings.Join(unread, ", "))))
			}
		}
	}
	return out
}

// uncheckedFile finds what the check leaves out of a binary schema that
// the load replaces with true: what it asserts beyond type string with
// format binary, and of an array of files the schema of its items and
// uniqueItems. A schema that several multipart bodies share gives one
// warning, which names no operation.
func (r *reader) uncheckedFile(sr *openapi3.SchemaRef, what string, seen map[*openapi3.Schema]bool) []Finding {
	if !fileSchema(sr) || seen[sr.Value] {
		return nil
	}
	seen[sr.Value] = true
	file := sr
	if !binarySchema(sr.Value) {
		file = sr.Value.Items
	}
	var out []Finding
	if !assertsNothing(file) {
		out = append(out, r.finding(CodeDocumentUnchecked, refLocation(file), fmt.Sprintf(
			"The file schema of %s in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.", what)))
	}
	if file != sr && sr.Value.UniqueItems {
		out = append(out, r.finding(CodeDocumentUnchecked, keywordLocation(sr.Value, "uniqueItems"), fmt.Sprintf(
			"The array of files of %s in a multipart body has uniqueItems, which never fails, because the validator does not read the content of a file.", what)))
	}
	return out
}

// assertingHeader reports whether a header of an encoding asserts
// something: it is required, or its schema or a schema of its content
// asserts more than type string (assertsNothing).
func assertingHeader(h *openapi3.HeaderRef) bool {
	switch {
	case h == nil || h.Value == nil:
		return false
	case h.Value.Required || !assertsNothing(h.Value.Schema):
		return true
	}
	for _, mt := range h.Value.Content {
		if mt != nil && !assertsNothing(mt.Schema) {
			return true
		}
	}
	return false
}

// unreadRanges gives the media ranges of an encoding.contentType that name
// a type other than text/plain and JSON, wildcards included: the validator
// does not read a part of such a type (spec 010, Fields).
func unreadRanges(contentType string) []string {
	var out []string
	for _, r := range MediaRanges(contentType) {
		if r != TextType && !JSONType(r) {
			out = append(out, r)
		}
	}
	return out
}

// presenceOnly gives the names of a multipart body whose encoding.contentType
// names a type that the validator does not read (unreadRanges). The load
// replaces their schemas with true, as those of files: a part of such a
// name is checked only for its presence and its Content-Type (spec 010,
// Fields).
func presenceOnly(mt *openapi3.MediaType) map[string]bool {
	var out map[string]bool
	for name, e := range mt.Encoding {
		if e != nil && len(unreadRanges(e.ContentType)) > 0 {
			if out == nil {
				out = map[string]bool{}
			}
			out[name] = true
		}
	}
	return out
}
