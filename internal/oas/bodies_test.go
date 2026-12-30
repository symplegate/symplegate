package oas

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// loadDoc loads a document without references to other files, as Load
// would, and validates it.
func loadDoc(t testing.TB, data []byte) *openapi3.T {
	t.Helper()
	l := openapi3.NewLoader()
	doc, err := l.LoadFromData(data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("validate: %v", err)
	}
	return doc
}

func loadFile(t testing.TB, name string) *openapi3.T {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return loadDoc(t, data)
}

func mustBodies(t testing.TB, doc *openapi3.T) *bodies {
	t.Helper()
	b, findings, err := newBodies(doc, 0)
	if err != nil || len(findings) > 0 {
		t.Fatalf("newBodies: %v %+v", err, findings)
	}
	return b
}

// bodyOf gives the one media type of the request body of POST path.
func bodyOf(t testing.TB, doc *openapi3.T, path string) *openapi3.MediaType {
	t.Helper()
	item := doc.Paths.Value(path)
	if item == nil || item.Post == nil || item.Post.RequestBody == nil {
		t.Fatalf("no POST %s with a body", path)
	}
	content := item.Post.RequestBody.Value.Content
	if len(content) != 1 {
		t.Fatalf("POST %s has %d media types", path, len(content))
	}
	for _, mt := range content {
		return mt
	}
	return nil
}

// checkBody runs the scan and the check, as Cost and Check do.
func checkBody(t testing.TB, b *bodies, mt *openapi3.MediaType, body string) *Violation {
	t.Helper()
	if _, v := ScanJSON([]byte(body)); v != nil {
		t.Fatalf("ScanJSON(%s) = %+v", body, v)
	}
	v, err := b.check(context.Background(), mt, []byte(body))
	if err != nil {
		t.Fatalf("check(%s): %v", body, err)
	}
	if v != nil && (v.Code != CodeInvalid || v.Status != 400 || v.In != InBody) {
		t.Fatalf("check(%s) = %+v, want request_invalid 400 in body", body, v)
	}
	return v
}

// verdict is the place and rule of a violation, or "pass".
func verdict(v *Violation) string {
	if v == nil {
		return "pass"
	}
	return v.At + ": " + v.Rule
}

// The same schemas in OpenAPI 3.0 and 3.1 give the same violations (spec
// 010, What counts as a violation; acceptance criterion 4 for bodies).
func TestBodiesVersions(t *testing.T) {
	cases := []struct{ path, body, want string }{
		{"/nullable", `{"note":null}`, "pass"},
		{"/nullable", `{"note":"x"}`, "pass"},
		{"/nullable", `{"note":5}`, "/note: type"},
		{"/nullable", `{"color":null}`, "/color: enum"}, // nullable keeps enum (OpenAPI 3.0.4)
		{"/nullable", `{"color":"red"}`, "pass"},
		{"/nullable", `{"color":"blue"}`, "/color: enum"},
		{"/nullable", `{"shade":null}`, "pass"},
		{"/nullable-more", `{"bird":null}`, "pass"}, // nullable without a type next to it
		{"/nullable-more", `{"bird":{"wings":2}}`, "pass"},
		{"/nullable-more", `{"bird":{"wings":"two"}}`, "/bird/wings: type"}, // the rest of the schema names its violation
		{"/nullable-more", `{"bird":{}}`, "/bird/wings: required"},
		{"/nullable-more", `{"bird":5}`, "/bird: type"},
		{"/nullable-more", `{"nest":null}`, "pass"}, // null passes the allOf next to type and nullable
		{"/nullable-more", `{"nest":{"wings":1}}`, "/nest/a: required"},
		{"/nullable-more", `{"nest":"x"}`, "/nest: type"},
		{"/nullable-more", `{"pick":null}`, "/pick: enum"}, // the enum still applies
		{"/nullable-more", `{"pick":"x"}`, "pass"},
		{"/nullable-more", `{"pick":"z"}`, "/pick: enum"},
		{"/nullable-more", `{"pickNull":null}`, "pass"},
		{"/nullable-more", `{"list":null}`, "pass"},
		{"/nullable-more", `{"list":[1,"x"]}`, "/list/1: type"},
		{"/exclusive", `{"amount":0}`, "/amount: exclusiveMinimum"},
		{"/exclusive", `{"amount":0.5}`, "pass"},
		{"/exclusive", `{"amount":99.99}`, "pass"},
		{"/exclusive", `{"amount":100}`, "/amount: exclusiveMaximum"},
		{"/exclusive", `{"count":0}`, "pass"},
		{"/exclusive", `{"count":-1}`, "/count: minimum"},
		{"/pets", `{"petType":"cat","name":"Tom"}`, "pass"},
		{"/pets", `{"petType":"cat","name":"Tom","bark":true}`, "pass"}, // fits Dog too: a plain oneOf would fail
		{"/pets", `{"petType":"dog","name":"Rex"}`, "/bark: required"},
		{"/pets", `{"petType":"dog","bark":"loud"}`, "/bark: type"},
		{"/pets", `{"petType":"Cat","name":"Tom"}`, "pass"}, // the component name, besides the mapping
		{"/pets", `{"petType":"bird"}`, "/petType: discriminator"},
		{"/pets", `{"petType":5}`, "/petType: discriminator"},
		{"/pets", `{"name":"Tom"}`, "/petType: required"},
		{"/pets", `[]`, ": type"},
		{"/pets-implicit", `{"petType":"Cat","name":"Tom","bark":true}`, "pass"},
		{"/pets-implicit", `{"petType":"Dog","name":"Rex"}`, "/bark: required"},
		{"/pets-implicit", `{"petType":"cat","name":"Tom"}`, "/petType: discriminator"},
		{"/pets-any", `{"petType":"Dog","bark":true,"name":"Rex"}`, "pass"},
		{"/pets-any", `{"petType":"Dog","name":"Rex"}`, "/bark: required"},
		{"/pets-any", `{"petType":"dog"}`, "/petType: discriminator"},
		{"/pets-more", `{"petType":"bird","wings":2}`, "pass"}, // a mapping to a schema outside oneOf
		{"/pets-more", `{"petType":"bird","wings":"two"}`, "/wings: type"},
		{"/pets-more", `{"petType":"Cat","name":"Tom"}`, "pass"},
		{"/pets-more", `{"petType":"Bird","wings":2}`, "/petType: discriminator"},
		{"/animals", `{"petType":"anything"}`, "pass"}, // a discriminator without oneOf or anyOf checks nothing
		{"/animals", `{}`, "/petType: required"},
		{"/dogs", `{"petType":"x","bark":true}`, "pass"},
		{"/dogs", `{"petType":"x"}`, "/bark: required"},
		{"/choices", `{"name":"x"}`, "pass"}, // id is readOnly in anyOf too
		{"/choices", `{"name":"x","code":"c"}`, "pass"},
		{"/choices", `{"code":"c"}`, "/name: required"},
		{"/accounts", `{"name":"x"}`, "pass"}, // id is required and readOnly
		{"/accounts", `{"id":"1","name":"x"}`, "pass"},
		{"/accounts", `{}`, "/name: required"},
		{"/premium-accounts", `{"name":"x","level":1}`, "pass"}, // readOnly through allOf
		{"/premium-accounts", `{"name":"x"}`, "/level: required"},
		{"/based", `{"one":{"name":"x"}}`, "pass"}, // readOnly next to a $ref that requires it
		{"/based", `{"one":{"id":"1"}}`, "/one/name: required"},
		{"/based", `{"one":{"id":1,"name":"x"}}`, "/one/id: type"},
		{"/based", `{"two":{"name":"x"}}`, "pass"},
		{"/based", `{"three":{"name":"x"}}`, "pass"},
		{"/based", `{"three":{}}`, "/three: anyOf"},
		{"/based", `{"four":{"name":"x"}}`, "pass"},
		{"/based", `{"four":{"code":"x"}}`, "pass"},
		{"/based", `{"four":{}}`, "/four: anyOf"},
		{"/based", `{"plain":{"name":"x"}}`, "/plain/id: required"},
		{"/based", `{"other":{"name":"x"}}`, "/other/id: required"},
		{"/based", `{"one":{"name":"x"},"plain":{"id":"1","name":"x"}}`, "pass"},
		{"/integers", `{"small":2147483647,"big":-9223372036854775808}`, "pass"},
		{"/integers", `{"small":-2147483649}`, "/small: format"},
		{"/integers", `{"small":2147483648}`, "/small: format"},
		{"/integers", `{"small":1.0}`, "pass"},
		{"/integers", `{"big":9223372036854775807}`, "pass"}, // read as float64, it is 2^63
		{"/integers", `{"big":9223372036854775808}`, "pass"},
		{"/integers", `{"big":9223372036854777856}`, "/big: format"}, // the next float64
		{"/integers", `{"big":1e300}`, "/big: format"},
		{"/integers", `{"big":1e300}`, "/big: format"},
		{"/integers", `{"big":1.5}`, "/big: type"},
		{"/integers", `{"ratio":3000000000.5}`, "pass"}, // int32 on a number is dropped
		{"/formats", `{"day":"2024-02-29","at":"2024-01-01T10:00:00Z","data":"aGVsbG8="}`, "pass"},
		{"/formats", `{"day":"2023-02-29"}`, "/day: format"},
		{"/formats", `{"at":"2024-01-01 10:00"}`, "/at: format"},
		{"/formats", `{"at":"2024-01-01t10:00:00.5+01:00"}`, "pass"},
		{"/formats", `{"data":"aGVsbG8"}`, "/data: format"},
		{"/formats", `{"data":"aGVs\nbG8="}`, "/data: format"},
		{"/formats", `{"data":"aGVs-G8="}`, "/data: format"},
		{"/formats", `{"data":""}`, "pass"},
		{"/formats", `{"mail":"not an address","id":"no uuid"}`, "pass"}, // formats spec 010 does not check
		{"/unique", `[1,2,3]`, "pass"},
		{"/unique", `[1,2,1]`, ": uniqueItems"},
		{"/unique", `[1,1.0]`, ": uniqueItems"},
		{"/closed", `{"a":"x","labels":{"x":1}}`, "pass"},
		{"/closed", `{"a":"x","secret":1}`, ": additionalProperties"},
		{"/closed", `{"a/b~c":"x"}`, "/a~1b~0c: type"},
		{"/closed", `{"labels":{"secret":"x"}}`, "/labels: additionalProperties"},
		{"/closed", `{"labels":{"a":"x"}}`, "/labels/a: type"}, // a name the document declares
		{"/closed", `{"groups":{"secret":{"size":"x"}}}`, "/groups: additionalProperties"},
		{"/deep", `{"a":{"b":[{"c":{"d":"abc"}},{"c":{"d":"abcd"}}]}}`, "/a/b/1/c/d: maxLength"},
		{"/tree", `{"value":1,"children":[{"value":2,"children":[{"value":"x"}]}]}`, "/children/0/children/0/value: type"},
		{"/tree", `{"value":1,"children":[{"value":2,"children":[{"value":3,"children":[]}]}]}`, "pass"},
		{"/strings", `{"code":"A12"}`, "pass"},
		{"/strings", `{"code":"B12"}`, "/code: pattern"},
		{"/strings", `{"code":"A"}`, "/code: minLength"},
		{"/strings", `{"code":"A12345"}`, "/code: maxLength"},
		{"/strings", `{}`, "/code: required"},
		{"/strings", `{"code":"A1","tag":"\\u0041"}`, "pass"}, // an escaped backslash stays
		{"/strings", `{"code":"A1","tag":"A"}`, "/tag: pattern"},
		// A name that matches a declared property of its object only
		// under Unicode case folding breaks nameCase at the object
		// (decided, Andreas, 2026-12-28).
		{"/nullable", `{"Note":"x"}`, ": nameCase"},
		{"/nullable", `{"\u017fhade":"red"}`, ": nameCase"}, // U+017F folds to s
		{"/nullable", `{"note":"x","notes":"x"}`, "pass"},
		{"/formats", `{"\u0130d":"x"}`, ": nameCase"}, // Jackson in a Turkish JVM reads it as id
		{"/formats", `{"\u0131d":"x"}`, ": nameCase"},
		{"/nullable-more", `{"bird":{"WINGS":2}}`, "/bird/wings: required"}, // required comes first
		{"/tree", `{"value":1,"children":[{"VALUE":"x"}]}`, "/children/0: nameCase"},
		{"/closed", `{"A":"x"}`, ": additionalProperties"}, // additionalProperties: false comes first
		{"/closed", `{"a":"x","labels":{"A":1}}`, "pass"},  // labels declares no property
		{"/deep", `{"a":{"B":[]}}`, "/a: nameCase"},
		{"/pets", `{"petType":"dog","bark":true,"Name":"x"}`, "pass"},
		{"/pets", `{"petType":"cat","name":"Tom","Bark":true}`, "pass"}, // only the chosen schema counts
		// A name that only a member of a oneOf, anyOf or not declares counts
		// as declared on its object: the member's failure would swallow it.
		{"/swallowed", `{"pay":{"card":"1234"}}`, "pass"},
		{"/swallowed", `{"pay":{"iban":"x","CARD":"12345678"}}`, "/pay: nameCase"},
		{"/swallowed", `{"strict":{"iban":"x","card":"12345678"}}`, "/strict: oneOf"},
		{"/swallowed", `{"strict":{"iban":"x","CARD":"12345678"}}`, "/strict: nameCase"},
		{"/swallowed", `{"strict":{"iban":"x"}}`, "pass"},
		{"/swallowed", `{"flag":{"admin":true}}`, "/flag: not"},
		{"/swallowed", `{"flag":{"ADMIN":true}}`, "/flag: nameCase"},
		{"/swallowed", `{"flag":{"admin":false}}`, "pass"},
		{"/swallowed", `{"any":{"b":1,"A":5}}`, "/any: nameCase"},
		{"/swallowed", `{"any":{"b":1}}`, "pass"},
		{"/pets-more", `{"petType":"Cat","name":"x","WINGS":1}`, "pass"}, // Bird is a branch that Cat does not choose
		{"/pets-more", `{"petType":"bird","WINGS":1}`, "/wings: required"},
	}
	for _, file := range []string{"bodies-3.0.yaml", "bodies-3.1.yaml"} {
		t.Run(file, func(t *testing.T) {
			doc := loadFile(t, file)
			b := mustBodies(t, doc)
			for _, c := range cases {
				if got := verdict(checkBody(t, b, bodyOf(t, doc, c.path), c.body)); got != c.want {
					t.Errorf("POST %s %s = %q, want %q", c.path, c.body, got, c.want)
				}
			}
		})
	}
}

const doc31 = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                fixed: { const: 1 }
                pair: { type: array, prefixItems: [{ type: string }, { type: integer }], items: false }
                list: { type: array, contains: { type: integer, minimum: 10 } }
                many: { type: array, contains: { type: integer }, minContains: 2, maxContains: 3 }
                headers:
                  type: object
                  patternProperties: { "^x-": { type: string } }
                  additionalProperties: false
                names: { type: object, propertyNames: { maxLength: 3 } }
                range: { type: object, properties: { min: { type: integer } }, dependentRequired: { min: [max] } }
                kind: { type: string }
                closed:
                  type: object
                  allOf: [{ properties: { a: { type: string } } }]
                  unevaluatedProperties: false
                choice:
                  if: { properties: { kind: { const: big } }, required: [kind] }
                  then: { required: [size] }
                  else: { properties: { size: { maximum: 10 } } }
                nothing: false
                ref: { $ref: "#/components/schemas/Name", maxLength: 3 }
                counted: { type: object, properties: { qty: { type: integer } }, unevaluatedProperties: false }
      responses: { "204": { description: done } }
components:
  schemas:
    Name: { type: string, minLength: 2 }
`

// The keywords of 3.1 that 3.0 lacks.
func TestBodies31(t *testing.T) {
	doc := loadDoc(t, []byte(doc31))
	b := mustBodies(t, doc)
	mt := bodyOf(t, doc, "/x")
	for _, c := range []struct{ body, want string }{
		{`{"fixed":1}`, "pass"},
		{`{"fixed":2}`, "/fixed: const"},
		{`{"pair":["a",1]}`, "pass"},
		{`{"pair":[1,1]}`, "/pair/0: type"},
		{`{"pair":["a",1,true]}`, "/pair/2: false"},
		{`{"list":[1,2,30]}`, "pass"},
		{`{"list":[1,2,3]}`, "/list: contains"},
		{`{"many":["a",1]}`, "/many: minContains"},
		{`{"many":[1,2,3,4]}`, "/many: maxContains"},
		{`{"headers":{"x-a":"1"}}`, "pass"},
		{`{"headers":{"x-a":1}}`, "/headers: patternProperties"},
		{`{"headers":{"secret":"1"}}`, "/headers: additionalProperties"},
		{`{"names":{"abc":1}}`, "pass"},
		{`{"names":{"abcd":1}}`, "/names: propertyNames"},
		{`{"range":{"min":1}}`, "/range: dependentRequired"},
		{`{"closed":{"a":"x"}}`, "pass"},
		{`{"closed":{"a":"x","secret":1}}`, "/closed: unevaluatedProperties"},
		{`{"choice":{"kind":"big"}}`, "/choice/size: required"},
		{`{"choice":{"kind":"small","size":11}}`, "/choice/size: maximum"},
		{`{"choice":{"kind":"small","size":5}}`, "pass"},
		{`{"choice":{"KIND":"big"}}`, "/choice: nameCase"}, // the if declares kind
		{`{"counted":{"QTY":1}}`, "/counted: nameCase"},    // nameCase before unevaluatedProperties
		{`{"counted":{"zzz":1}}`, "/counted: unevaluatedProperties"},
		{`{"nothing":1}`, "/nothing: false"},
		{`{"ref":"ab"}`, "pass"},
		{`{"ref":"a"}`, "/ref: minLength"},
		{`{"ref":"abcd"}`, "/ref: maxLength"}, // a keyword next to a $ref applies in 3.1
	} {
		if got := verdict(checkBody(t, b, mt, c.body)); got != c.want {
			t.Errorf("%s = %q, want %q", c.body, got, c.want)
		}
	}
}

// A keyword next to a $ref does not apply in 3.0.
func TestBodies30RefSiblings(t *testing.T) {
	doc := loadDoc(t, []byte(strings.NewReplacer("3.1.0", "3.0.3").Replace(`openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                ref: { $ref: "#/components/schemas/Name", maxLength: 3 }
      responses: { "204": { description: done } }
components:
  schemas:
    Name: { type: string, minLength: 2 }
`)))
	b := mustBodies(t, doc)
	mt := bodyOf(t, doc, "/x")
	for body, want := range map[string]string{`{"ref":"abcd"}`: "pass", `{"ref":"a"}`: "/ref: minLength"} {
		if got := verdict(checkBody(t, b, mt, body)); got != want {
			t.Errorf("%s = %q, want %q", body, got, want)
		}
	}
}

// Which media types get a compiled schema, and that a media type without
// one passes and one that should have one fails.
func TestBodiesMediaTypes(t *testing.T) {
	doc := loadDoc(t, []byte(`openapi: 3.0.3
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json; charset=utf-8: { schema: { type: integer } }
          application/problem+json: { schema: { type: integer } }
          "application/*": { schema: { type: integer } }
          "text/*": { schema: { type: integer } }
          "image/*": { schema: { type: integer } }
          "text/plain, application/json": { schema: { type: integer } }
          application/xml: { schema: { type: integer } }
          application/pdf: {}
          application/x-www-form-urlencoded: { schema: { type: object } }
      responses: { "204": { description: done } }
`))
	b := mustBodies(t, doc)
	content := doc.Paths.Value("/x").Post.RequestBody.Value.Content
	for key, want := range map[string]bool{
		"application/json; charset=utf-8":   true,
		"application/problem+json":          true,
		"application/*":                     true,
		"text/*":                            true,
		"image/*":                           false,
		"text/plain, application/json":      true,
		"application/xml":                   false,
		"application/pdf":                   false,
		"application/x-www-form-urlencoded": false,
	} {
		if got := b.schemas[content[key]] != nil; got != want {
			t.Errorf("%s compiled = %v, want %v", key, got, want)
		}
	}
	if v, err := b.check(context.Background(), content["application/pdf"], []byte(`"x"`)); v != nil || err != nil {
		t.Errorf("check without a schema = %+v, %v; want a pass", v, err)
	}
	if _, err := b.check(context.Background(), content["application/xml"], []byte(`"x"`)); err == nil {
		t.Error("check of a media type with an uncompiled schema passed; want an error")
	}
}

// A $ref gets a copy for the readOnly names next to it only if its schema
// requires one of them, and one copy per schema and names.
func TestBodiesReadOnlyCopies(t *testing.T) {
	const doc = `openapi: 3.1.0
info: { title: t, version: "1.0.0" }
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
%s
      responses: { "204": { description: done } }
components:
  schemas:
    Base:
      type: object
      required: [id, name]
      properties:
        id: { type: string }
        name: { type: string }
`
	const required = "                %s: { allOf: [ { $ref: \"#/components/schemas/Base\" }, { properties: { id: { readOnly: true } } } ] }\n"
	const other = "                %s: { allOf: [ { $ref: \"#/components/schemas/Base\" }, { properties: { note: { readOnly: true } } } ] }\n"
	const nested = `                %s: { allOf: [ { $ref: "#/components/schemas/Outer" }, { properties: { id: { readOnly: true } } } ] }
`
	const nestedSchemas = `    Outer:
      type: object
      required: [id, name]
      allOf: [ { $ref: "#/components/schemas/Audit" } ]
      properties:
        id: { type: string }
        name: { type: string }
    Audit:
      type: object
      required: [id, createdAt]
      properties:
        createdAt: { type: string }
`
	for props, want := range map[string]int{
		fmt.Sprintf(other, "a"):                                 0,
		fmt.Sprintf(required, "a"):                              3, // Base, id and name once more
		fmt.Sprintf(required, "a") + fmt.Sprintf(required, "b"): 3,
		fmt.Sprintf(required, "a") + fmt.Sprintf(other, "b"):    3,
		fmt.Sprintf(nested, "a"):                                5, // Outer, id, name; Audit, createdAt
	} {
		b := mustBodies(t, loadDoc(t, []byte(fmt.Sprintf(doc, props)+nestedSchemas)))
		if b.added != want {
			t.Errorf("%s: %d schemas added, want %d", props, b.added, want)
		}
	}
}

// The readOnly copies inside copies multiply with each level of nesting.
// They may add as many schemas as the document has, and at least
// minCopies: beyond that the document is DOCUMENT_UNSUPPORTED, found in
// milliseconds instead of a load of seconds or hours (spec 010).
func TestBodiesReadOnlyCopiesBound(t *testing.T) {
	const k = 12 // about 2^k copies; without the bound a load took 3.7 s at 12 and 33 s at 14
	for _, version := range []string{"3.0.3", "3.1.0"} {
		var sb strings.Builder
		fmt.Fprintf(&sb, `openapi: %s
info: { title: t, version: "1.0.0" }
paths:
  /a:
    post:
      requestBody: { content: { application/json: { schema: { $ref: "#/components/schemas/X0" } } } }
      responses: { "204": { description: done } }
components:
  schemas:
`, version)
		var names []string
		for j := range k {
			fmt.Fprintf(&sb, "    X%d: { anyOf: [ { allOf: [ { $ref: \"#/components/schemas/X%d\" }, { properties: { a%d: { readOnly: true } } } ] }, { $ref: \"#/components/schemas/X%d\" } ] }\n", j, j+1, j, j+1)
			names = append(names, fmt.Sprintf("a%d", j))
		}
		fmt.Fprintf(&sb, "    X%d: { type: object, required: [%s] }\n", k, strings.Join(names, ", "))
		var findings []Finding
		var err error
		took := timed(func() { _, findings, err = newBodies(loadDoc(t, []byte(sb.String())), 0) })
		if b := bar(time.Second); took.over(b) {
			t.Errorf("%s: newBodies took %v, %v", version, took, b)
		}
		if err != nil || len(findings) != 1 || findings[0].Code != CodeDocumentUnsupported || !strings.Contains(findings[0].Message, "readOnly") {
			t.Errorf("%s: %v, %+v", version, err, findings)
		}
	}
}

// A Content-Type meets the key of its type with its parameters, then
// without, then a key of the same type with other parameters, the first in
// sort order, then the wildcards (spec 010, Media types).
func TestLookupContent(t *testing.T) {
	content := openapi3.Content{}
	for _, key := range []string{"application/json; version=2", "application/json; charset=utf-8", "text/plain", "text/*", "*/*", "application/xml, Application/Problem+JSON"} {
		content[key] = &openapi3.MediaType{Extensions: map[string]any{"key": key}}
	}
	for ct, want := range map[string]string{
		"application/json":            "application/json; charset=utf-8",
		"application/json; version=2": "application/json; version=2",
		"application/json;version=2":  "application/json; charset=utf-8",
		"application/json; charset=x": "application/json; charset=utf-8",
		"TEXT/PLAIN; charset=utf-8":   "text/plain",
		"text/csv":                    "text/*",
		"image/png":                   "*/*",
		"":                            "*/*",
		"application/problem+json":    "application/xml, Application/Problem+JSON",
	} {
		base := ""
		if ct != "" {
			var err error
			if base, _, err = mime.ParseMediaType(ct); err != nil {
				t.Fatal(err)
			}
		}
		if key, mt := lookupContent(content, ct, base); mt == nil || mt.Extensions["key"] != want || key != want {
			t.Errorf("lookupContent(%q) = %q, %v, want %s", ct, key, mt, want)
		}
	}
	if key, mt := lookupContent(openapi3.Content{"application/json": &openapi3.MediaType{}}, "text/plain", "text/plain"); mt != nil || key != "" {
		t.Errorf("text/plain meets %q, %v", key, mt)
	}
}

// The else that nullable adds in 3.0 is no place of the document; a
// property named else is.
func TestWithoutElse(t *testing.T) {
	for in, want := range map[string]string{
		"":                          "",
		"else":                      "",
		"else/allOf/0/else/items":   "allOf/0/items",
		"properties/else":           "properties/else",
		"properties/else/else/not":  "properties/else/not",
		"properties/a/else/enum/0":  "properties/a/enum/0",
		"enum/else":                 "enum/else",
		"$defs/else/else/pattern":   "$defs/else/pattern",
		"additionalProperties/else": "additionalProperties",
	} {
		if got := withoutElse(in); got != want {
			t.Errorf("withoutElse(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSONKey(t *testing.T) {
	for key, want := range map[string]bool{
		"application/json": true, "Application/JSON": true, " application/json ; charset=utf-8": true,
		"application/vnd.api+json": true, "*/*": true, "application/*": true, "text/*": true, "image/*": false,
		"text/json": true, "Text/JSON; charset=utf-8": true,
		"text/plain, application/json": true, "text/plain": false, "application/jsonx": false,
		"application/xml": false, "multipart/form-data": false, "": false,
	} {
		if got := jsonKey(key); got != want {
			t.Errorf("jsonKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestGoPattern(t *testing.T) {
	for in, want := range map[string]string{
		`^\u0041$`:        `^\x{0041}$`,
		`\u00e9\u00E9`:    `\x{00e9}\x{00E9}`,
		`\\u0041`:         `\\u0041`,
		`\\\u0041`:        `\\\x{0041}`,
		`[\u0041-\u005A]`: `[\x{0041}-\x{005A}]`,
		`\u004`:           `\u004`,
		`\u00g1`:          `\u00g1`,
		`abc\`:            `abc\`,
		`\d+`:             `\d+`,
	} {
		if got := goPattern(in); got != want {
			t.Errorf("goPattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBodyFormats(t *testing.T) {
	for s, ok := range map[string]bool{
		"": true, "aGVsbG8=": true, "aGVsbA==": true, "aGVs": true, "+/+/": true,
		"aGVsbG8": false, "aGVsbA=": false, "a===": false, "aG=s": false, "aGVs\n": false,
		"aGV-": false, "aGV_": false, "aGVsbG8=aGVs": false,
	} {
		if got := validateByte(s) == nil; got != ok {
			t.Errorf("byte %q = %v, want %v", s, got, ok)
		}
	}
	if validateByte(5) != nil {
		t.Error("byte refuses a number")
	}
	int32f, int64f := bodyFormats[1].Validate, bodyFormats[2].Validate
	for _, c := range []struct {
		f    func(any) error
		v    any
		want bool
	}{
		{int32f, 2147483647.0, true}, {int32f, -2147483648.0, true}, {int32f, 2147483648.0, false},
		{int32f, -2147483649.0, false}, {int32f, 1.5, false}, {int32f, "x", true},
		{int32f, json.Number("12"), true}, {int32f, json.Number("1e10"), false},
		{int64f, -9223372036854775808.0, true}, {int64f, 9223372036854775808.0, true}, {int64f, 9223372036854777856.0, false},
		{int64f, 9223372036854774784.0, true}, {int64f, 1e300, false}, {int64f, 0.5, false},
	} {
		if got := c.f(c.v) == nil; got != c.want {
			t.Errorf("format(%v) = %v, want %v", c.v, got, c.want)
		}
	}
}

// A violation is the same each time, although Go visits maps in random
// order: ValidateFirst visits the properties of a value in the order of
// their names, and firstCause picks among the causes by place and schema.
func TestBodiesDeterministic(t *testing.T) {
	var props, fields, items []string
	for i := range 20 {
		props = append(props, fmt.Sprintf("p%02d: { type: integer }", i))
		fields = append(fields, fmt.Sprintf(`"p%02d":"x"`, i))
		items = append(items, fmt.Sprintf(`"u%02d":%d`, i, i))
	}
	doc := loadDoc(t, []byte(`openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties: { `+strings.Join(props, ", ")+`, abb: {}, open: { type: object, unevaluatedProperties: { type: string } } }
              patternProperties: { "^a": { maxLength: 1 }, "^ab": { minLength: 5 }, "b$": { pattern: "^z" } }
      responses: { "204": { description: done } }
`))
	b := mustBodies(t, doc)
	mt := bodyOf(t, doc, "/x")
	bodies := map[string]string{
		"{" + strings.Join(fields, ",") + "}":         "/p00: type",
		`{"abb":"xyz"}`:                               "/abb: maxLength",
		`{"open":{` + strings.Join(items, ",") + "}}": "/open: unevaluatedProperties",
	}
	for body, want := range bodies {
		for range 100 {
			if got := verdict(checkBody(t, b, mt, body)); got != want {
				t.Fatalf("%s = %q, want %q each time", body, got, want)
			}
		}
	}
}

// The pointer is cut at the first name the document does not declare, and
// array indexes count only in arrays.
func TestDeclaredPrefix(t *testing.T) {
	b := &bodies{declared: map[string]bool{"a": true, "b": true}}
	value := map[string]any{"a": []any{map[string]any{"b": 1}}, "0": map[string]any{"b": 1}}
	for _, c := range []struct {
		loc  []string
		want int
	}{
		{nil, 0},
		{[]string{"a", "0", "b"}, 3},
		{[]string{"a", "1", "b"}, 1},  // no such item
		{[]string{"a", "00", "b"}, 1}, // no index
		{[]string{"a", "-0"}, 1},
		{[]string{"0", "b"}, 0}, // a digit key is a name
		{[]string{"c"}, 0},
		{[]string{"a", "0", "b", "c"}, 3}, // a scalar has no names
	} {
		if got := b.declaredPrefix(c.loc, value); got != c.want {
			t.Errorf("declaredPrefix(%q) = %d, want %d", c.loc, got, c.want)
		}
	}
	if got := pointer([]string{"a/b", "c~d", ""}); got != "/a~1b/c~0d/" {
		t.Errorf("pointer = %q", got)
	}
	if got := pointer(nil); got != "" {
		t.Errorf("pointer of the whole body = %q", got)
	}
	if got := pointerTokens("https://x.invalid/s.json#/%24defs/a~1b/c~0d"); !slices.Equal(got, []string{"$defs", "a/b", "c~d"}) {
		t.Errorf("pointerTokens = %q", got)
	}
}

// loadWithOrigin loads a document with the lines of its schemas. It does not
// validate it: doc.Validate refuses some patterns that Go cannot compile,
// and Load turns those into findings before newBodies runs.
func loadWithOrigin(t *testing.T, data string) *openapi3.T {
	t.Helper()
	l := openapi3.NewLoader()
	l.IncludeOrigin = true
	doc, err := l.LoadFromData([]byte(data))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return doc
}

// A schema that cannot be compiled or checked gives findings with their
// lines, and no bodies.
func TestBodiesFindings(t *testing.T) {
	const head = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema: { $ref: "#/components/schemas/A" }
      responses: { "204": { description: done } }
components:
  schemas:
`
	for _, c := range []struct {
		name, schemas string
		want          []Finding // without Message
		message       string    // a part of the first message
	}{
		{"pattern", `    A:
      type: object
      properties:
        code:
          type: string
          pattern: "^(?=a)"
`, []Finding{{Code: CodeDocumentUnsupported, Line: 18}}, "the pattern at #/components/schemas/A/properties/code/pattern"},
		{"patternProperties", `    A:
      type: object
      patternProperties:
        "(?<=a)b": { type: string }
`, []Finding{{Code: CodeDocumentUnsupported, Line: 15}}, "a key of patternProperties at #/components/schemas/A"},
		{"two patterns", `    A:
      type: object
      properties:
        a: { type: string, pattern: "\\Z" }
        b: { type: string, pattern: "(a)\\1" }
`, []Finding{{Code: CodeDocumentUnsupported, Line: 16}, {Code: CodeDocumentUnsupported, Line: 17}}, "Go cannot compile"},
		{"circle on the same value", `    A:
      allOf: [{ $ref: "#/components/schemas/B" }]
    B:
      anyOf: [{ type: string }, { $ref: "#/components/schemas/C" }]
    C:
      not: { not: { $ref: "#/components/schemas/A" } }
`, []Finding{{Code: CodeDocumentUnsupported, Line: 13}}, "The schema #/components/schemas/A contains itself on the same value, with no property or item between, and JSON Schema leaves its check undefined: remove the cycle."},
		{"circle of one", `    A:
      type: object
      properties:
        x: { $ref: "#/components/schemas/B" }
    B:
      if: { $ref: "#/components/schemas/B" }
`, []Finding{{Code: CodeDocumentUnsupported, Line: 17}}, "The schema #/components/schemas/B contains itself on the same value"},
		{"circle through dependentSchemas", `    A:
      type: object
      dependentSchemas: { a: { $ref: "#/components/schemas/A" } }
`, []Finding{{Code: CodeDocumentUnsupported, Line: 13}}, "remove the cycle"},
		{"mapping to nothing", `    A:
      oneOf: [{ $ref: "#/components/schemas/B" }]
      discriminator: { propertyName: kind, mapping: { x: "#/components/schemas/Missing" } }
    B: { type: object }
`, []Finding{{Code: CodeDocumentInvalid, Line: 15}}, `The discriminator mapping "#/components/schemas/Missing"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, findings, err := newBodies(loadWithOrigin(t, head+c.schemas), 0)
			if err != nil || b != nil {
				t.Fatalf("newBodies = %v, %v; want findings", b, err)
			}
			if len(findings) != len(c.want) {
				t.Fatalf("findings = %+v, want %d", findings, len(c.want))
			}
			slices.SortFunc(findings, func(a, b Finding) int { return a.Line - b.Line })
			for i, f := range findings {
				if f.Code != c.want[i].Code || f.Line != c.want[i].Line {
					t.Errorf("finding %d = %+v, want %s at line %d", i, f, c.want[i].Code, c.want[i].Line)
				}
				if strings.Count(f.Message, ". ") > 0 || !strings.HasSuffix(f.Message, ".") {
					t.Errorf("message %q is not one sentence", f.Message)
				}
			}
			if !strings.Contains(findings[0].Message, c.message) {
				t.Errorf("message %q does not contain %q", findings[0].Message, c.message)
			}
		})
	}
}

// A circle through a property or an item is no finding: each round checks a
// value one level deeper.
func TestBodiesCircleThroughValues(t *testing.T) {
	doc := loadDoc(t, []byte(`openapi: 3.0.3
info: { title: t, version: "1" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema: { $ref: "#/components/schemas/A" }
      responses: { "204": { description: done } }
components:
  schemas:
    A:
      allOf: [{ $ref: "#/components/schemas/B" }]
    B:
      type: object
      properties:
        a: { $ref: "#/components/schemas/A" }
        list: { type: array, items: { $ref: "#/components/schemas/A" } }
        map: { type: object, additionalProperties: { $ref: "#/components/schemas/B" } }
        n: { type: integer }
`))
	b := mustBodies(t, doc)
	mt := bodyOf(t, doc, "/x")
	if got := verdict(checkBody(t, b, mt, `{"a":{"list":[{"map":{"k":{"n":"x"}}}]}}`)); got != "/a/list/0/map: additionalProperties" {
		t.Errorf("got %q", got)
	}
	if got := verdict(checkBody(t, b, mt, `{"a":{"list":[{"map":{"n":{"n":1.5}}}]}}`)); got != "/a/list/0/map/n/n: type" {
		t.Errorf("got %q", got)
	}
}
