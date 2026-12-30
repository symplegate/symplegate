package oas

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	counted "github.com/andreaseri/gatewright/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// A key names the kinds of body that it checks: JSON for a JSON range or a
// wildcard, and each of the three types that it names (spec 010, Forms,
// multipart and text).
func TestKeyKinds(t *testing.T) {
	for key, want := range map[string][]bodyKind{
		"application/json":                  {kindJSON},
		"*/*":                               {kindJSON},
		"text/*":                            {kindJSON},
		"application/x-www-form-urlencoded": {kindForm},
		"Multipart/Form-Data; boundary=x":   {kindMultipart},
		"text/plain; charset=utf-8":         {kindText},
		"application/json, text/plain":      {kindJSON, kindText},
		"text/plain, multipart/form-data, application/x-www-form-urlencoded": {kindForm, kindMultipart, kindText},
		"multipart/mixed": nil,
		"application/xml": nil,
	} {
		if got := keyKinds(key); !slices.Equal(got, want) {
			t.Errorf("keyKinds(%q) = %v, want %v", key, got, want)
		}
	}
}

// checkSchema checks a JSON value against a compiled schema, as the check
// of a JSON body does.
func checkSchema(t *testing.T, b *bodies, sch *jsonschema.Schema, body string) string {
	t.Helper()
	if sch == nil {
		t.Fatal("no compiled schema")
	}
	mt := &openapi3.MediaType{Schema: &openapi3.SchemaRef{Value: &openapi3.Schema{}}}
	one := *b
	one.schemas = map[*openapi3.MediaType]*jsonschema.Schema{mt: sch}
	return verdict(checkBody(t, &one, mt, body))
}

// contentOf gives the content map of the request body of POST path.
func contentOf(doc *openapi3.T, path string) openapi3.Content {
	return doc.Paths.Value(path).Post.RequestBody.Value.Content
}

// The schemas of a form, a multipart and a text body are compiled, each
// for itself (spec 010, Forms, multipart and text): the top of a form or a
// multipart body gets no nameCase, a multipart body takes anything for a
// file, and a key without a schema has an entry all the same.
func TestBodiesFields(t *testing.T) {
	const doc = `openapi: %s
info: { title: t, version: "1" }
paths:
  /fields:
    post:
      requestBody:
        content:
          application/json: { schema: { $ref: "#/components/schemas/Fields" } }
          application/x-www-form-urlencoded: { schema: { $ref: "#/components/schemas/Fields" } }
          multipart/form-data: { schema: { $ref: "#/components/schemas/Fields" } }
      responses: { "204": { description: done } }
  /plain:
    post:
      requestBody:
        content:
          "application/json, text/plain": { schema: { type: string, maxLength: 3 } }
          text/plain; v=1: { schema: { type: string, minLength: 2 } }
          text/plain; v=2: {}
          application/x-www-form-urlencoded; v=2: {}
          multipart/form-data; v=2: {}
          "multipart/form-data; v=3, application/x-www-form-urlencoded; v=3":
            schema:
              type: object
              properties:
                file: { type: string, format: binary }
                Mixed: { type: string }
      responses: { "204": { description: done } }
components:
  schemas:
    Fields:
      type: object
      allOf: [ { $ref: "#/components/schemas/Base" } ]
      properties:
        name: { type: string }
        file: { type: string, format: binary, maxLength: 1 }
        files: { type: array, items: { type: string, format: binary, maxLength: 1 }, maxItems: 2 }
        meta: { type: object, properties: { lang: { type: string } } }
      patternProperties:
        "^x-": { type: string, format: binary, maxLength: 1 }
      additionalProperties: { type: string, format: binary, maxLength: 1 }
    Base:
      properties:
        team: { type: string }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		data, pattern := fmt.Sprintf(doc, version), ": patternProperties"
		if version == "3.0.3" { // additionalProperties covers x-a alike
			data = strings.Replace(data, `      patternProperties:
        "^x-": { type: string, format: binary, maxLength: 1 }
`, "", 1)
			pattern = ": additionalProperties"
		}
		d := loadDoc(t, []byte(data))
		b := mustBodies(t, d)
		fields, plain := contentOf(d, "/fields"), contentOf(d, "/plain")
		json := b.schemas[fields["application/json"]]
		form := b.forms[fields["application/x-www-form-urlencoded"]]
		parts := b.parts[fields["multipart/form-data"]]
		if form == nil || parts == nil || form.schema == nil || parts.schema == nil {
			t.Fatalf("%s: form %+v, multipart %+v", version, form, parts)
		}
		for _, c := range []struct {
			body                  string
			json, form, multipart string
		}{
			{`{"name":"x","team":"y"}`, "pass", "pass", "pass"},
			// Only JSON checks the case of the names on the top value.
			{`{"Name":"x"}`, ": nameCase", "pass", "pass"},
			{`{"Team":"x"}`, ": nameCase", "pass", "pass"},
			// A JSON part keeps it.
			{`{"meta":{"Lang":"x"}}`, "/meta: nameCase", "/meta: nameCase", "/meta: nameCase"},
			// A file of a multipart body is a placeholder that its schema
			// does not judge; a form has no files.
			{`{"file":5}`, "/file: type", "/file: type", "pass"},
			{`{"files":[5,6]}`, "/files/0: type", "/files/0: type", "pass"},
			{`{"files":[5,6,7]}`, "/files: maxItems", "/files: maxItems", "/files: maxItems"},
			{`{"x-a":5}`, pattern, pattern, "pass"},
			{`{"other":5}`, ": additionalProperties", ": additionalProperties", "pass"},
			{`{"name":5}`, "/name: type", "/name: type", "/name: type"},
		} {
			for _, x := range []struct {
				kind string
				sch  *jsonschema.Schema
				want string
			}{
				{"JSON", json, c.json},
				{"form", form.schema, c.form},
				{"multipart", parts.schema, c.multipart},
			} {
				if got := checkSchema(t, b, x.sch, c.body); got != x.want {
					t.Errorf("%s, %s, %s: %s, want %s", version, x.kind, c.body, got, x.want)
				}
			}
		}

		// A key that names JSON and text/plain compiles one schema for both.
		both := plain["application/json, text/plain"]
		if b.texts[both] == nil || b.texts[both] != b.schemas[both] {
			t.Errorf("%s: text %p, JSON %p", version, b.texts[both], b.schemas[both])
		}
		if got := checkSchema(t, b, b.texts[plain["text/plain; v=1"]], `"a"`); got != ": minLength" {
			t.Errorf("%s: text/plain: %s", version, got)
		}
		// A key without a schema has an entry without one.
		if sch, ok := b.texts[plain["text/plain; v=2"]]; !ok || sch != nil {
			t.Errorf("%s: text/plain without a schema: %v, %v", version, sch, ok)
		}
		for name, f := range map[string]*fieldsBody{
			"form":      b.forms[plain["application/x-www-form-urlencoded; v=2"]],
			"multipart": b.parts[plain["multipart/form-data; v=2"]],
		} {
			if f == nil || f.schema != nil || len(f.fields) != 0 {
				t.Errorf("%s: %s without a schema: %+v", version, name, f)
			}
		}
		// A key that names a form and multipart compiles each for itself.
		mixed := plain["multipart/form-data; v=3, application/x-www-form-urlencoded; v=3"]
		if f, p := b.forms[mixed], b.parts[mixed]; f == nil || p == nil || f.schema == p.schema {
			t.Fatalf("%s: one key for both: %+v, %+v", version, f, p)
		}
		if got := checkSchema(t, b, b.forms[mixed].schema, `{"file":5}`); got != "/file: type" {
			t.Errorf("%s: a file in a form: %s", version, got)
		}
		if got := checkSchema(t, b, b.parts[mixed].schema, `{"file":5,"mixed":"x"}`); got != "pass" {
			t.Errorf("%s: a file in a multipart body: %s", version, got)
		}
		if b.schemas[mixed] != nil || b.texts[mixed] != nil {
			t.Errorf("%s: the key of a form and multipart has a JSON or a text schema", version)
		}
		if !b.declared["Mixed"] || !b.declared["team"] {
			t.Errorf("%s: declared = %v", version, slices.Sorted(maps.Keys(b.declared)))
		}
	}
}

// A file schema of unevaluatedProperties becomes true too; 3.0 lacks the
// keyword (spec 010, Field or file).
func TestBodiesFieldsUnevaluated(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, unevaluatedProperties: { type: string, format: binary } }
          application/x-www-form-urlencoded:
            schema: { type: object, unevaluatedProperties: { type: string, format: binary } }
      responses: { "204": { description: done } }
`
	d := loadDoc(t, []byte(doc))
	b := mustBodies(t, d)
	content := contentOf(d, "/x")
	if got := checkSchema(t, b, b.parts[content["multipart/form-data"]].schema, `{"a":5}`); got != "pass" {
		t.Errorf("multipart: %s, want pass", got)
	}
	if got := checkSchema(t, b, b.forms[content["application/x-www-form-urlencoded"]].schema, `{"a":5}`); got != ": unevaluatedProperties" {
		t.Errorf("form: %s, want : unevaluatedProperties", got)
	}
}

// The schemas on the value of the top keep its changes, also those of 3.1:
// dependentSchemas, if, then and else (spec 010, Forms, multipart and
// text). Below them, a value is no longer the top.
func TestBodiesFieldsSameValue(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              dependentSchemas:
                a: { properties: { f: { type: string, format: binary } } }
              if: { required: [i] }
              then: { properties: { t: { type: string, format: binary } } }
              else: { properties: { e: { type: string, format: binary } } }
              properties:
                meta:
                  type: object
                  properties: { g: { type: string, format: binary } }
      responses: { "204": { description: done } }
`
	d := loadDoc(t, []byte(doc))
	b := mustBodies(t, d)
	sch := b.parts[bodyOf(t, d, "/x")].schema
	for body, want := range map[string]string{
		`{"a":1,"f":5}`:     "pass",
		`{"i":1,"t":5}`:     "pass",
		`{"e":5}`:           "pass",
		`{"a":1,"F":""}`:    "pass",
		`{"meta":{"g":5}}`:  "/meta/g: type",
		`{"meta":{"G":""}}`: "/meta: nameCase",
	} {
		if got := checkSchema(t, b, sch, body); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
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
func multipartBody(t *testing.T, version, schema string) *fieldsBody {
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
	return b.parts[bodyOf(t, d, "/x")]
}

// A name takes a file only if every schema of properties and
// patternProperties that covers it is binary, or, where neither covers it,
// if additionalProperties is binary, in 3.1 also unevaluatedProperties; an
// empty schema, true and false do not count, and a name that only they
// cover, or that no schema covers, takes either (spec 010, Field or file).
func TestFieldsTakes(t *testing.T) {
	match := func(re *counted.Regexp, name string) bool { return re.MatchString(name) }
	const either, field, file = takesEither, takesField, takesFile
	for _, c := range []struct {
		schema string
		takes  map[string]takes
	}{
		{`{ properties: { f: { type: string, format: binary } } }`, map[string]takes{"f": file, "g": either}},
		{`{ properties: { f: { $ref: "#/components/schemas/File" } } }`, map[string]takes{"f": file}},
		{`{ properties: { f: { type: array, items: { format: binary } } } }`, map[string]takes{"f": file}},
		{`{ properties: { f: { type: array, items: { type: array, items: { format: binary } } } } }`, map[string]takes{"f": field}},
		{`{ properties: { f: { format: byte } } }`, map[string]takes{"f": field}},
		{`{ properties: { f: { type: string, contentMediaType: image/png } } }`, map[string]takes{"f": file}},
		{`{ properties: { f: { type: string, contentMediaType: image/png, contentEncoding: base64 } } }`, map[string]takes{"f": field}},
		// An empty schema takes either.
		{`{ properties: { f: {} } }`, map[string]takes{"f": either}},
		{`{ properties: { f: { description: d, readOnly: true, example: 1 } } }`, map[string]takes{"f": either}},
		{`{ properties: { f: { not: {} } } }`, map[string]takes{"f": field}},
		{`{ properties: { f: { discriminator: { propertyName: k } } } }`, map[string]takes{"f": field}},
		{`{ properties: { f: true, g: false }, patternProperties: { "^f": { format: binary }, "^g": { type: string } } }`, map[string]takes{"f": file, "g": field}},
		// Every schema that covers the name, but an empty one.
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": { type: string } } }`, map[string]takes{"f": field, "fx": field}},
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": { format: binary } } }`, map[string]takes{"f": file, "fx": file}},
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": {} } }`, map[string]takes{"f": file, "fx": either}},
		{`{ properties: { f: { format: binary } }, allOf: [ { properties: { f: { type: string } } } ] }`, map[string]takes{"f": field}},
		{`{ properties: { f: { type: string } }, allOf: [ { properties: { f: { format: binary } } } ] }`, map[string]takes{"f": field}},
		{`{ properties: { f: { format: binary } }, allOf: [ { properties: { f: {} } } ] }`, map[string]takes{"f": file}},
		{`{ properties: { f: {} }, allOf: [ { properties: { f: { type: integer } } } ] }`, map[string]takes{"f": field}},
		{`{ patternProperties: { "^f": { format: binary }, "x$": { type: string } } }`, map[string]takes{"f": file, "fx": field, "x": field}},
		{`{ patternProperties: { "^f": { type: string }, "x$": { format: binary } } }`, map[string]takes{"f": field, "fx": field, "x": file}},
		// The schemas on the value of the body.
		{`{ if: { properties: { f: { format: binary } } } }`, map[string]takes{"f": file}},
		{`{ not: { properties: { f: { format: binary } } } }`, map[string]takes{"f": file}},
		{`{ dependentSchemas: { a: { properties: { f: { format: binary } } } } }`, map[string]takes{"f": file}},
		{`{ type: object, allOf: [ { oneOf: [ { properties: { f: { format: binary } } } ] } ] }`, map[string]takes{"f": file}},
		// A name that neither covers.
		{`{ additionalProperties: { format: binary } }`, map[string]takes{"g": file}},
		{`{ additionalProperties: { type: array, items: { format: binary } } }`, map[string]takes{"g": file}},
		{`{ additionalProperties: { format: binary }, allOf: [ { additionalProperties: true } ] }`, map[string]takes{"g": file}},
		{`{ additionalProperties: true, allOf: [ { additionalProperties: { format: binary } } ] }`, map[string]takes{"g": file}},
		{`{ additionalProperties: { format: binary }, allOf: [ { additionalProperties: { type: string } } ] }`, map[string]takes{"g": field}},
		{`{ additionalProperties: { format: binary }, properties: { f: { type: string } } }`, map[string]takes{"f": field, "g": file}},
		{`{ additionalProperties: true }`, map[string]takes{"g": either}},
		{`{ additionalProperties: false }`, map[string]takes{"g": either}},
		{`{ additionalProperties: {} }`, map[string]takes{"g": either}},
		{`{ additionalProperties: { type: integer } }`, map[string]takes{"g": field}},
		{`{ unevaluatedProperties: { format: binary } }`, map[string]takes{"g": file}},
		{`{ allOf: [ { unevaluatedProperties: { format: binary } } ] }`, map[string]takes{"g": file}},
		{`{ additionalProperties: { type: string }, unevaluatedProperties: { format: binary } }`, map[string]takes{"g": field}},
		{`{ unevaluatedProperties: false }`, map[string]takes{"g": either}},
	} {
		for _, version := range versionsOf(c.schema) {
			f := multipartBody(t, version, c.schema)
			for name, want := range c.takes {
				if got := f.takesOf(name, match); got != want {
					t.Errorf("%s, %s: %s takes %v, want %v", version, c.schema, name, got, want)
				}
			}
		}
	}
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
			if got := slices.Sorted(maps.Keys(f.fields)); !slices.Equal(got, c.fields) || f.decides != c.decides {
				t.Errorf("%s, %s: fields %v, decides %v; want %v, %v", version, c.schema, got, f.decides, c.fields, c.decides)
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
