package oasload

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// A key names the kinds of body that it checks: JSON for a JSON range or a
// wildcard, and each of the three types that it names (spec 010, Forms,
// multipart and text).
func TestKeyKinds(t *testing.T) {
	for key, want := range map[string][]BodyKind{
		"application/json":                  {KindJSON},
		"*/*":                               {KindJSON},
		"text/*":                            {KindJSON},
		"application/x-www-form-urlencoded": {KindForm},
		"Multipart/Form-Data; boundary=x":   {KindMultipart},
		"text/plain; charset=utf-8":         {KindText},
		"application/json, text/plain":      {KindJSON, KindText},
		"text/plain, multipart/form-data, application/x-www-form-urlencoded": {KindForm, KindMultipart, KindText},
		"multipart/mixed": nil,
		"application/xml": nil,
	} {
		if got := KeyKinds(key); !slices.Equal(got, want) {
			t.Errorf("keyKinds(%q) = %v, want %v", key, got, want)
		}
	}
}

// The copies for the top of a form or a multipart body count toward Bytes,
// once for each schema that they convert again.
func TestBodiesFieldsAdded(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
%s
      responses: { "204": { description: done } }
components:
  schemas:
    F: { type: object, properties: { a: { $ref: "#/components/schemas/A" } } }
    A: { type: string }
`
	json := `          application/json: { schema: { $ref: "#/components/schemas/F" } }`
	form := `          application/x-www-form-urlencoded: { schema: { $ref: "#/components/schemas/F" } }`
	for _, c := range []struct {
		content string
		added   int
	}{
		{json, 0},
		{form, 0},
		{json + "\n" + form, 1},
		{json + "\n" + form + "\n" + strings.ReplaceAll(form, "application/x-www-form-urlencoded", "multipart/form-data"), 2},
	} {
		b := mustBodies(t, loadDoc(t, fmt.Appendf(nil, doc, c.content)))
		if b.added != c.added {
			t.Errorf("%s: added = %d, want %d", c.content, b.added, c.added)
		}
	}
}

// versionsOf gives the versions that can hold a schema: 3.0 lacks the
// keywords of 3.1, and its load refuses them.
func versionsOf(schema string) []string {
	for _, kw := range []string{"patternProperties", "unevaluatedProperties", "contentMediaType", "if:", "dependentSchemas"} {
		if strings.Contains(schema, kw) {
			return []string{"3.1.0"}
		}
	}
	return []string{"3.0.3", "3.1.0"}
}

// multipartBody loads a document whose multipart body has a schema, and
// gives what the load took from it.
func multipartBody(t *testing.T, version, schema string) *FieldsBody {
	t.Helper()
	d := loadDoc(t, fmt.Appendf(nil, `openapi: %s
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: %s
      responses: { "204": { description: done } }
components:
  schemas:
    File: { type: string, format: binary }
`, version, schema))
	b := mustBodies(t, d)
	return b.Parts[bodyOf(t, d, "/x")]
}

// The load keeps the names that properties declares on the value of the
// body, and whether a schema there decides on the others (spec 010, A
// switch can refuse them).
func TestFieldsDeclared(t *testing.T) {
	for _, c := range []struct {
		schema  string
		fields  []string
		decides bool
	}{
		{`{ type: object }`, nil, false},
		{`{ properties: { a: {} }, patternProperties: { "^x": {} } }`, []string{"a"}, false},
		{`{ properties: { a: {} }, allOf: [ { properties: { b: {} } } ], anyOf: [ { properties: { c: {} } } ] }`, []string{"a", "b", "c"}, false},
		{`{ not: { properties: { a: {} } }, if: { properties: { b: {} } }, then: { properties: { c: {} } }, else: { properties: { d: {} } } }`, []string{"a", "b", "c", "d"}, false},
		{`{ dependentSchemas: { a: { properties: { b: {} } } }, properties: { c: { properties: { d: {} } } } }`, []string{"b", "c"}, false},
		{`{ discriminator: { propertyName: k }, oneOf: [ { $ref: "#/components/schemas/File" }, { properties: { k: {}, b: {} } } ] }`, []string{"b", "k"}, false},
		{`{ additionalProperties: false }`, nil, true},
		{`{ allOf: [ { additionalProperties: true } ] }`, nil, true},
		{`{ allOf: [ { unevaluatedProperties: false } ] }`, nil, true},
	} {
		for _, version := range versionsOf(c.schema) {
			f := multipartBody(t, version, c.schema)
			if got := slices.Sorted(maps.Keys(f.Fields)); !slices.Equal(got, c.fields) || f.Decides != c.decides {
				t.Errorf("%s, %s: fields %v, decides %v; want %v, %v", version, c.schema, got, f.Decides, c.fields, c.decides)
			}
		}
	}
}

// A schema can take an object, or a string, unless its type, its allOf,
// its oneOf or its anyOf leave the type out (spec 010, DOCUMENT_UNSUPPORTED).
func TestAdmits(t *testing.T) {
	no, yes := false, true
	str := &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString}}}
	obj := &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeObject}}}
	loop := &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeObject}}
	loop.AllOf = openapi3.SchemaRefs{{Value: loop}}
	for _, c := range []struct {
		name        string
		s           *openapi3.SchemaRef
		object, str bool
	}{
		{"nil", nil, true, true},
		{"empty", &openapi3.SchemaRef{Value: &openapi3.Schema{}}, true, true},
		{"true", &openapi3.SchemaRef{Value: &openapi3.Schema{Always: &yes}}, true, true},
		{"false", &openapi3.SchemaRef{Value: &openapi3.Schema{Always: &no}}, false, false},
		{"object", obj, true, false},
		{"string", str, false, true},
		{"two types", &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString, openapi3.TypeObject}}}, true, true},
		{"allOf", &openapi3.SchemaRef{Value: &openapi3.Schema{AllOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{}}, str}}}, false, true},
		{"oneOf", &openapi3.SchemaRef{Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{str, obj}}}, true, true},
		{"oneOf of strings", &openapi3.SchemaRef{Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{str}}}, false, true},
		{"anyOf of strings", &openapi3.SchemaRef{Value: &openapi3.Schema{AnyOf: openapi3.SchemaRefs{str}}}, false, true},
		{"anyOf and oneOf", &openapi3.SchemaRef{Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{str, obj}, AnyOf: openapi3.SchemaRefs{obj}}}, true, false},
		{"a member's allOf", &openapi3.SchemaRef{Value: &openapi3.Schema{OneOf: openapi3.SchemaRefs{{Value: &openapi3.Schema{AllOf: openapi3.SchemaRefs{str}}}}}}, false, true},
		{"a cycle", &openapi3.SchemaRef{Value: loop}, true, false},
	} {
		if got := admits(c.s, openapi3.TypeObject); got != c.object {
			t.Errorf("%s: object %v, want %v", c.name, got, c.object)
		}
		if got := admits(c.s, openapi3.TypeString); got != c.str {
			t.Errorf("%s: string %v, want %v", c.name, got, c.str)
		}
	}
}

// What the check of a multipart body leaves out gives a warning at its line
// (spec 010, DOCUMENT_UNCHECKED): a file schema that asserts more than type
// string with format binary, uniqueItems on an array of files, the headers
// of an encoding that assert something, also by $ref, and an
// encoding.contentType of a field that names a type that the validator does
// not read.
func TestLoadUncheckedParts(t *testing.T) {
	const doc = `openapi: %s
info: { title: t, version: "1" }
paths:
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              properties:
                plain: { type: string, format: binary, description: a file }
                sized: { type: string, format: binary, maxLength: 9 }
                shared: { $ref: "#/components/schemas/Image" }
                files:
                  type: array
                  items: { type: string, format: binary }
                  uniqueItems: true
                  maxItems: 3
                listed: { type: array, items: { type: string, format: binary, minLength: 1 } }
                note: { type: string }
                data: { type: string }
                doc: { type: string }
                json: { type: object }
                pic: { type: string, format: binary }
                odd: { type: string, format: binary, uniqueItems: true }
              patternProperties:
                "^x-": { type: string, format: binary, pattern: "^a" }
              additionalProperties: { type: string, format: binary, enum: [a] }
            encoding:
              plain:
                headers:
                  X-Plain: { schema: { type: string } }
              sized:
                headers:
                  X-Count: { schema: { type: integer } }
              files:
                headers:
                  X-Needed: { required: true, schema: { type: string } }
              listed:
                headers:
                  X-Shared: { $ref: "#/components/headers/Shared" }
              note:
                headers:
                  X-Content: { content: { text/plain: { schema: { type: string, maxLength: 2 } } } }
                contentType: text/plain
              data: { contentType: "application/xml, text/plain" }
              doc: { contentType: text/csv }
              json: { contentType: application/vnd.api+json }
              pic: { contentType: image/png }
      responses: { "204": { description: done } }
  /shared:
    put:
      requestBody: { $ref: "#/components/requestBodies/Upload" }
      responses: { "204": { description: done } }
    patch:
      requestBody: { $ref: "#/components/requestBodies/Upload" }
      responses: { "204": { description: done } }
  /again:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, properties: { shared: { $ref: "#/components/schemas/Image" } } }
          multipart/form-data; v=2: {}
          application/x-www-form-urlencoded:
            schema: { type: object, properties: { sized: { type: string, format: binary, maxLength: 9 } } }
            encoding:
              sized: { contentType: text/csv, headers: { X-Count: { schema: { type: integer } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    Image: { type: string, format: binary, maxLength: 99 }
  headers:
    Shared: { schema: { type: string } }
  requestBodies:
    Upload:
      content:
        multipart/form-data:
          schema: { type: object, properties: { a: { type: string } } }
          encoding:
            a: { headers: { X-Count: { schema: { type: integer } } } }
            ghost: { contentType: text/csv }
`
	want := []string{
		`13 The file schema of the property "sized" in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`18 The array of files of the property "files" in a multipart body has uniqueItems, which never fails, because the validator does not read the content of a file.`,
		`20 The file schema of the property "listed" in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`26 The file schema of the property "odd" in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`28 The file schema of the key "^x-" of patternProperties in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`29 The file schema of additionalProperties in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`35 The headers of the encoding of "sized" of the multipart body of POST /upload for "multipart/form-data" assert something, and the validator does not check the headers of a part.`,
		`38 The headers of the encoding of "files" of the multipart body of POST /upload for "multipart/form-data" assert something, and the validator does not check the headers of a part.`,
		`41 The headers of the encoding of "listed" of the multipart body of POST /upload for "multipart/form-data" assert something, and the validator does not check the headers of a part.`,
		`44 The headers of the encoding of "note" of the multipart body of POST /upload for "multipart/form-data" assert something, and the validator does not check the headers of a part.`,
		`47 The encoding of the field "data" of the multipart body of POST /upload for "multipart/form-data" names application/xml, so the validator checks its parts only for their presence and their Content-Type.`,
		`48 The encoding of the field "doc" of the multipart body of POST /upload for "multipart/form-data" names text/csv, so the validator checks its parts only for their presence and their Content-Type.`,
		`64 The file schema of the property "shared" in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`82 The headers of the encoding of "a" of the multipart body of PATCH /shared for "multipart/form-data" assert something, and the validator does not check the headers of a part.`,
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		data, want := fmt.Sprintf(doc, version), want
		if version == "3.0.3" { // the same lines without patternProperties
			data = strings.Replace(data, `              patternProperties:
                "^x-": { type: string, format: binary, pattern: "^a" }
`, `              minProperties: 1
              maxProperties: 99
`, 1)
			want = slices.DeleteFunc(slices.Clone(want), func(w string) bool { return strings.HasPrefix(w, "28 ") })
		}
		d := mustLoad(t, files("openapi.yaml", data), "openapi.yaml")
		var got []string
		for _, w := range d.Warnings() {
			if w.Code != CodeDocumentUnchecked || w.File != "openapi.yaml" {
				t.Errorf("%s: warning %+v", version, w)
			}
			got = append(got, fmt.Sprintf("%2d %s", w.Line, w.Message))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: Warnings() =\n%s\nwant\n%s", version, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// The binary keyword of 3.1, contentMediaType, makes a file schema too, and
// asserts nothing beyond it; so does unevaluatedProperties.
func TestLoadUncheckedParts31(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              properties:
                png: { type: string, contentMediaType: image/png }
                sized: { contentMediaType: image/png, maxLength: 9 }
                coded: { type: string, contentMediaType: image/png, contentEncoding: base64, maxLength: 9 }
              unevaluatedProperties: { contentMediaType: image/png, minLength: 1 }
      responses: { "204": { description: done } }
`
	want := []string{
		`13 The file schema of the property "sized" in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
		`15 The file schema of unevaluatedProperties in a multipart body asserts more than type string with format binary, and the validator checks a file only for its presence, its number and its Content-Type.`,
	}
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	var got []string
	for _, w := range d.Warnings() {
		got = append(got, fmt.Sprintf("%2d %s", w.Line, w.Message))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("Warnings() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
