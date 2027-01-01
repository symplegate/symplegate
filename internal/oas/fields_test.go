package oas

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	counted "github.com/symplegate/symplegate/third_party/regexp"
)

// checkSchema checks a JSON value against a compiled schema, as the check
// of a JSON body does.
func checkSchema(t *testing.T, b *bodies, sch *jsonschema.Schema, body string) string {
	t.Helper()
	if sch == nil {
		t.Fatal("no compiled schema")
	}
	mt := &openapi3.MediaType{Schema: &openapi3.SchemaRef{Value: &openapi3.Schema{}}}
	one := *b.Bodies
	one.Schemas = map[*openapi3.MediaType]*jsonschema.Schema{mt: sch}
	return verdict(checkBody(t, &bodies{&one}, mt, body))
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
		json := b.Schemas[fields["application/json"]]
		form := b.Forms[fields["application/x-www-form-urlencoded"]]
		parts := b.Parts[fields["multipart/form-data"]]
		if form == nil || parts == nil || form.Schema == nil || parts.Schema == nil {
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
				{"form", form.Schema, c.form},
				{"multipart", parts.Schema, c.multipart},
			} {
				if got := checkSchema(t, b, x.sch, c.body); got != x.want {
					t.Errorf("%s, %s, %s: %s, want %s", version, x.kind, c.body, got, x.want)
				}
			}
		}

		// A key that names JSON and text/plain compiles one schema for both.
		both := plain["application/json, text/plain"]
		if b.Texts[both] == nil || b.Texts[both] != b.Schemas[both] {
			t.Errorf("%s: text %p, JSON %p", version, b.Texts[both], b.Schemas[both])
		}
		if got := checkSchema(t, b, b.Texts[plain["text/plain; v=1"]], `"a"`); got != ": minLength" {
			t.Errorf("%s: text/plain: %s", version, got)
		}
		// A key without a schema has an entry without one.
		if sch, ok := b.Texts[plain["text/plain; v=2"]]; !ok || sch != nil {
			t.Errorf("%s: text/plain without a schema: %v, %v", version, sch, ok)
		}
		for name, f := range map[string]*oasload.FieldsBody{
			"form":      b.Forms[plain["application/x-www-form-urlencoded; v=2"]],
			"multipart": b.Parts[plain["multipart/form-data; v=2"]],
		} {
			if f == nil || f.Schema != nil || len(f.Fields) != 0 {
				t.Errorf("%s: %s without a schema: %+v", version, name, f)
			}
		}
		// A key that names a form and multipart compiles each for itself.
		mixed := plain["multipart/form-data; v=3, application/x-www-form-urlencoded; v=3"]
		if f, p := b.Forms[mixed], b.Parts[mixed]; f == nil || p == nil || f.Schema == p.Schema {
			t.Fatalf("%s: one key for both: %+v, %+v", version, f, p)
		}
		if got := checkSchema(t, b, b.Forms[mixed].Schema, `{"file":5}`); got != "/file: type" {
			t.Errorf("%s: a file in a form: %s", version, got)
		}
		if got := checkSchema(t, b, b.Parts[mixed].Schema, `{"file":5,"mixed":"x"}`); got != "pass" {
			t.Errorf("%s: a file in a multipart body: %s", version, got)
		}
		if b.Schemas[mixed] != nil || b.Texts[mixed] != nil {
			t.Errorf("%s: the key of a form and multipart has a JSON or a text schema", version)
		}
		if !b.Declared["Mixed"] || !b.Declared["team"] {
			t.Errorf("%s: declared = %v", version, slices.Sorted(maps.Keys(b.Declared)))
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
	if got := checkSchema(t, b, b.Parts[content["multipart/form-data"]].Schema, `{"a":5}`); got != "pass" {
		t.Errorf("multipart: %s, want pass", got)
	}
	if got := checkSchema(t, b, b.Forms[content["application/x-www-form-urlencoded"]].Schema, `{"a":5}`); got != ": unevaluatedProperties" {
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
	sch := b.Parts[bodyOf(t, d, "/x")].Schema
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
func multipartBody(t *testing.T, version, schema string) *oasload.FieldsBody {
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

// A name takes a file only if every schema of properties and
// patternProperties that covers it is binary, or, where neither covers it,
// if additionalProperties is binary, in 3.1 also unevaluatedProperties; an
// empty schema, true and false do not count, and a name that only they
// cover, or that no schema covers, takes either (spec 010, Field or file).
func TestFieldsTakes(t *testing.T) {
	match := func(re *counted.Regexp, name string) bool { return re.MatchString(name) }
	const either, field, file = oasload.TakesEither, oasload.TakesField, oasload.TakesFile
	for _, c := range []struct {
		schema string
		takes  map[string]oasload.Takes
	}{
		{`{ properties: { f: { type: string, format: binary } } }`, map[string]oasload.Takes{"f": file, "g": either}},
		{`{ properties: { f: { $ref: "#/components/schemas/File" } } }`, map[string]oasload.Takes{"f": file}},
		{`{ properties: { f: { type: array, items: { format: binary } } } }`, map[string]oasload.Takes{"f": file}},
		{`{ properties: { f: { type: array, items: { type: array, items: { format: binary } } } } }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: { format: byte } } }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: { type: string, contentMediaType: image/png } } }`, map[string]oasload.Takes{"f": file}},
		{`{ properties: { f: { type: string, contentMediaType: image/png, contentEncoding: base64 } } }`, map[string]oasload.Takes{"f": field}},
		// An empty schema takes either.
		{`{ properties: { f: {} } }`, map[string]oasload.Takes{"f": either}},
		{`{ properties: { f: { description: d, readOnly: true, example: 1 } } }`, map[string]oasload.Takes{"f": either}},
		{`{ properties: { f: { not: {} } } }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: { discriminator: { propertyName: k } } } }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: true, g: false }, patternProperties: { "^f": { format: binary }, "^g": { type: string } } }`, map[string]oasload.Takes{"f": file, "g": field}},
		// Every schema that covers the name, but an empty one.
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": { type: string } } }`, map[string]oasload.Takes{"f": field, "fx": field}},
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": { format: binary } } }`, map[string]oasload.Takes{"f": file, "fx": file}},
		{`{ properties: { f: { format: binary } }, patternProperties: { "^f": {} } }`, map[string]oasload.Takes{"f": file, "fx": either}},
		{`{ properties: { f: { format: binary } }, allOf: [ { properties: { f: { type: string } } } ] }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: { type: string } }, allOf: [ { properties: { f: { format: binary } } } ] }`, map[string]oasload.Takes{"f": field}},
		{`{ properties: { f: { format: binary } }, allOf: [ { properties: { f: {} } } ] }`, map[string]oasload.Takes{"f": file}},
		{`{ properties: { f: {} }, allOf: [ { properties: { f: { type: integer } } } ] }`, map[string]oasload.Takes{"f": field}},
		{`{ patternProperties: { "^f": { format: binary }, "x$": { type: string } } }`, map[string]oasload.Takes{"f": file, "fx": field, "x": field}},
		{`{ patternProperties: { "^f": { type: string }, "x$": { format: binary } } }`, map[string]oasload.Takes{"f": field, "fx": field, "x": file}},
		// The schemas on the value of the body.
		{`{ if: { properties: { f: { format: binary } } } }`, map[string]oasload.Takes{"f": file}},
		{`{ not: { properties: { f: { format: binary } } } }`, map[string]oasload.Takes{"f": file}},
		{`{ dependentSchemas: { a: { properties: { f: { format: binary } } } } }`, map[string]oasload.Takes{"f": file}},
		{`{ type: object, allOf: [ { oneOf: [ { properties: { f: { format: binary } } } ] } ] }`, map[string]oasload.Takes{"f": file}},
		// A name that neither covers.
		{`{ additionalProperties: { format: binary } }`, map[string]oasload.Takes{"g": file}},
		{`{ additionalProperties: { type: array, items: { format: binary } } }`, map[string]oasload.Takes{"g": file}},
		{`{ additionalProperties: { format: binary }, allOf: [ { additionalProperties: true } ] }`, map[string]oasload.Takes{"g": file}},
		{`{ additionalProperties: true, allOf: [ { additionalProperties: { format: binary } } ] }`, map[string]oasload.Takes{"g": file}},
		{`{ additionalProperties: { format: binary }, allOf: [ { additionalProperties: { type: string } } ] }`, map[string]oasload.Takes{"g": field}},
		{`{ additionalProperties: { format: binary }, properties: { f: { type: string } } }`, map[string]oasload.Takes{"f": field, "g": file}},
		{`{ additionalProperties: true }`, map[string]oasload.Takes{"g": either}},
		{`{ additionalProperties: false }`, map[string]oasload.Takes{"g": either}},
		{`{ additionalProperties: {} }`, map[string]oasload.Takes{"g": either}},
		{`{ additionalProperties: { type: integer } }`, map[string]oasload.Takes{"g": field}},
		{`{ unevaluatedProperties: { format: binary } }`, map[string]oasload.Takes{"g": file}},
		{`{ allOf: [ { unevaluatedProperties: { format: binary } } ] }`, map[string]oasload.Takes{"g": file}},
		{`{ additionalProperties: { type: string }, unevaluatedProperties: { format: binary } }`, map[string]oasload.Takes{"g": field}},
		{`{ unevaluatedProperties: false }`, map[string]oasload.Takes{"g": either}},
	} {
		for _, version := range versionsOf(c.schema) {
			f := multipartBody(t, version, c.schema)
			for name, want := range c.takes {
				if got := takesOf(f, name, match); got != want {
					t.Errorf("%s, %s: %s takes %v, want %v", version, c.schema, name, got, want)
				}
			}
		}
	}
}
