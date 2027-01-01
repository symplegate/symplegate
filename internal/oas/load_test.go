package oas

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
)

// files makes a directory of documents.
func files(kv ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = &fstest.MapFile{Data: []byte(kv[i+1])}
	}
	return m
}

func mustLoad(t testing.TB, dir fs.FS, name string) *Document {
	t.Helper()
	d, err := Load(dir, name)
	if err != nil {
		var le *LoadError
		if errors.As(err, &le) {
			for _, f := range le.Findings {
				t.Logf("finding: %+v", f)
			}
		}
		t.Fatalf("Load: %v", err)
	}
	return d
}

// loadFindings loads a document that must fail and gives its findings.
func loadFindings(t testing.TB, dir fs.FS, name string) []Finding {
	t.Helper()
	d, err := Load(dir, name)
	var le *LoadError
	if !errors.As(err, &le) {
		t.Fatalf("Load gave %v, %v; want a *LoadError", d, err)
	}
	if len(le.Findings) == 0 {
		t.Fatal("a LoadError without findings")
	}
	if le.Error() != le.Findings[0].Message {
		t.Errorf("Error() = %q, want the first message", le.Error())
	}
	if file, line := le.Position(); file != le.Findings[0].File || line != le.Findings[0].Line {
		t.Errorf("Position() = %s:%d, want the first finding", file, line)
	}
	return le.Findings
}

const minimal = `openapi: %s
info: { title: t, version: "1.0.0" }
paths:
  /invoices:
    post:
      requestBody:
        content:
          application/json:
            schema: { $ref: "#/components/schemas/Invoice" }
      responses: { "201": { description: created } }
components:
  schemas:
    Invoice:
      type: object
      required: [amount]
      properties:
        amount: { type: number }
`

// The markers of a fixture: a line with "# want CODE" is the place of a
// finding with that code.
func wanted(t *testing.T, name, data string) []string {
	t.Helper()
	var out []string
	for i, line := range strings.Split(data, "\n") {
		if _, code, ok := strings.Cut(line, "# want "); ok {
			out = append(out, fmt.Sprintf("%s:%d %s", name, i+1, strings.TrimSpace(code)))
		}
	}
	return out
}

func places(findings []Finding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Code))
	}
	return out
}

// diamondDoc makes a document whose operation refers to L0, with n levels
// of a schema that refers to the next level twice, and the schema below the
// last level.
func diamondDoc(version, operation, level, last string, n int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "openapi: %s\ninfo: { title: t, version: \"1\" }\npaths:\n%scomponents:\n  schemas:\n", version, operation)
	for i := range n {
		fmt.Fprintf(&sb, "    L%d: "+level+"\n", i, i+1)
	}
	fmt.Fprintf(&sb, "    L%d: %s\n", n, last)
	return sb.String()
}

// The operations and levels of diamondDoc.
const (
	bodyL0 = `  /b:
    post:
      requestBody: { content: { application/json: { schema: { $ref: "#/components/schemas/L0" } } } }
      responses: { "204": { description: done } }
`
	deepL0 = `  /q:
    get:
      parameters: [ { name: f, in: query, style: deepObject, schema: { $ref: "#/components/schemas/L0" } } ]
      responses: { "204": { description: done } }
`
	contentL0 = `  /q:
    get:
      parameters: [ { name: f, in: query, content: { application/json: { schema: { $ref: "#/components/schemas/L0" } } } } ]
      responses: { "204": { description: done } }
`
	queryL0 = `  /q:
    get:
      parameters: [ { name: x, in: query, schema: { $ref: "#/components/schemas/L0" } } ]
      responses: { "204": { description: done } }
`
	idsL0 = `  /q:
    get:
      parameters: [ { name: ids, in: query, style: form, explode: false, schema: { $ref: "#/components/schemas/L0" } } ]
      responses: { "204": { description: done } }
`
	anyOfLevel    = `{ anyOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] }`
	oneOfLink     = `{ oneOf: [ { $ref: "#/components/schemas/L%[2]d" } ] }`
	anyOfLink     = `{ anyOf: [ { $ref: "#/components/schemas/L%[2]d" } ] }`
	arrayLink     = `{ type: array, items: { type: integer }, oneOf: [ { $ref: "#/components/schemas/L%[2]d" } ] }`
	allOfLevel    = `{ allOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] }`
	propertyLevel = `{ type: object, properties: { a: { anyOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] } } }`
	withProperty  = `{ type: object, properties: { a: { type: integer } } }`
	withoutOne    = `{ type: object, required: [a] }`
)

// A schema whose check meets more than 10,000 schemas for one value and the
// values below it is DOCUMENT_UNSUPPORTED, for a request body as for a
// parameter, through the members on the value and through properties,
// items and the keywords of 3.1 below it (spec 010, DOCUMENT_UNSUPPORTED).
// Each level of the diamonds of m3a-s6 doubles the paths, which the library
// follows one by one: 23 levels cost a body of 9 bytes 8.3 s, and a
// deepObject key of 75 bytes 15.7 s. The load refuses them at once, at the
// line of L0. Below the bound, a document loads and the check of one value
// stays fast: 12 levels on the value meet 8,191 schemas, a property below
// them 4,096 more. Many values are bounded when they are checked
// (TestCheckSchemasTime). The library checks the member of a oneOf or an
// anyOf of a parameter that matched a second time, so each level of a
// chain of one member doubles its work: 24 levels cost a query of 6 bytes
// 5 s, 22 levels of anyOf 1.1 s, and 12 levels over an array 1.9 s on
// 2,000 items. For a parameter, each member counts twice, so these no
// longer load; for a body, which is checked once, it counts once.
func TestLoadExpansion(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			name, operation, level, last string
			n                            int
		}{
			{"a body with anyOf", bodyL0, anyOfLevel, withProperty, 23},
			{"a body with allOf", bodyL0, allOfLevel, withProperty, 23},
			{"a body through a property", bodyL0, propertyLevel, withProperty, 23},
			{"a deepObject through a property", deepL0, propertyLevel, withProperty, 23},
			{"a content parameter through a property", contentL0, propertyLevel, withProperty, 23},
			{"a body with anyOf above a property", bodyL0, anyOfLevel, withProperty, 12},
			{"a content parameter through a property, 12 levels", contentL0, propertyLevel, withProperty, 12},
			{"a body through additionalProperties", bodyL0, `{ type: object, additionalProperties: { anyOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] } }`, withProperty, 23},
			{"a body through items", bodyL0, `{ type: array, items: { allOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] } }`, withProperty, 23},
			{"a query parameter through oneOf", queryL0, oneOfLink, "{ type: integer }", 24},
			{"a query parameter through oneOf, 13 levels", queryL0, oneOfLink, "{ type: integer }", 13},
			{"a query parameter through anyOf", queryL0, anyOfLink, "{ type: integer }", 22},
			{"a query array through oneOf", idsL0, arrayLink, "{ type: array, items: { type: integer, minimum: 0 } }", 12},
		} {
			doc := diamondDoc(version, c.operation, c.level, c.last, c.n)
			var findings []Finding
			took := timed(func() { findings = loadFindings(t, files("openapi.yaml", doc), "openapi.yaml") })
			line := slices.Index(strings.Split(doc, "\n"), "    L0: "+fmt.Sprintf(c.level, 0, 1)) + 1
			if !slices.ContainsFunc(findings, func(f Finding) bool {
				return f.Code == CodeDocumentUnsupported && f.Line == line && strings.Contains(f.Message, "meets more than 10000 schemas")
			}) {
				t.Errorf("%s, %s, %d levels: %+v, want the expansion at line %d", version, c.name, c.n, findings, line)
			}
			if b := bar(time.Second); took.over(b) {
				t.Errorf("%s, %s, %d levels: the load took %v, %v", version, c.name, c.n, took, b)
			}
		}
		// The schemas on one value add up below it: a name that one of them
		// declares meets the additionalProperties of the others. D0 meets
		// 6,143 schemas, so a name that meets it twice meets too many.
		d0 := diamondDoc(version, bodyL0, anyOfLevel, withProperty, 11)
		for _, c := range []struct{ name, root string }{
			{"a property and the additionalProperties of a member", `{ type: object, properties: { a: { $ref: "#/components/schemas/L0" } }, allOf: [ { additionalProperties: { $ref: "#/components/schemas/L0" } } ] }`},
			{"the additionalProperties and a property of a member", `{ type: object, additionalProperties: { $ref: "#/components/schemas/L0" }, allOf: [ { properties: { a: { $ref: "#/components/schemas/L0" } } } ] }`},
			{"a property of two members", `{ allOf: [ { properties: { a: { $ref: "#/components/schemas/L0" } } }, { properties: { a: { $ref: "#/components/schemas/L0" } } } ] }`},
			{"items of two members", `{ allOf: [ { items: { $ref: "#/components/schemas/L0" } }, { items: { $ref: "#/components/schemas/L0" } } ] }`},
		} {
			doc := strings.Replace(d0, `schema: { $ref: "#/components/schemas/L0" }`, "schema: "+c.root, 1)
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			if !slices.ContainsFunc(findings, func(f Finding) bool { return strings.Contains(f.Message, "meets more than 10000 schemas") }) {
				t.Errorf("%s, %s: %+v, want the expansion", version, c.name, findings)
			}
		}
		// A body meets each member once.
		mustLoad(t, files("openapi.yaml", diamondDoc(version, bodyL0, oneOfLink, "{ type: integer }", 24)), "openapi.yaml")
		mustLoad(t, files("openapi.yaml", diamondDoc(version, queryL0, oneOfLink, "{ type: integer }", 12)), "openapi.yaml")
		for _, root := range []string{
			`{ type: object, properties: { a: { $ref: "#/components/schemas/L0" }, b: { $ref: "#/components/schemas/L0" } } }`,
			`{ type: object, properties: { a: { $ref: "#/components/schemas/L0" } }, allOf: [ { properties: { b: { $ref: "#/components/schemas/L0" } }, additionalProperties: true } ] }`,
		} {
			mustLoad(t, files("openapi.yaml", strings.Replace(d0, `schema: { $ref: "#/components/schemas/L0" }`, "schema: "+root, 1)), "openapi.yaml")
		}
		for _, c := range []struct {
			name, operation, level, last string
			n                            int
			r                            Request
			want                         string
		}{
			{"anyOf above a property", bodyL0, anyOfLevel, withProperty, 11, post("/b", `{"a":"x"}`), "fail"},
			{"allOf above a property", bodyL0, allOfLevel, withProperty, 11, post("/b", `{"a":1}`), "pass"},
			{"anyOf", bodyL0, anyOfLevel, withoutOne, 12, post("/b", `{}`), "fail"},
			{"allOf", bodyL0, allOfLevel, withoutOne, 12, post("/b", `{"a":1}`), "pass"},
			{"a property", bodyL0, propertyLevel, withProperty, 10, post("/b", strings.Repeat(`{"a":`, 11)+`"x"`+strings.Repeat("}", 11)), "fail"},
		} {
			c2 := checkerOf(t, diamondDoc(version, c.operation, c.level, c.last, c.n), "")
			var got string
			took := timed(func() { _, got = outcome(t, c2, c.r) })
			if (got == "pass") != (c.want == "pass") {
				t.Errorf("%s, %s, %d levels: %s, want %s", version, c.name, c.n, got, c.want)
			}
			if b := bar(time.Second); took.over(b) {
				t.Errorf("%s, %s, %d levels: the check took %v, %v", version, c.name, c.n, took, b)
			}
		}
	}
	// The keywords of 3.1 that the check of a body follows count too: if,
	// then, else and dependentSchemas on the value; patternProperties,
	// prefixItems, contains, unevaluatedItems, unevaluatedProperties and
	// propertyNames below it. At 22 levels each of these took the check of a
	// few bytes 1.5 to 4.4 s. Each level doubles only through the keyword
	// that its name gives first.
	ref := `{ $ref: "#/components/schemas/L%[2]d" }`
	for _, c := range []struct{ name, level string }{
		{"if and then", `{ if: ` + ref + `, then: ` + ref + ` }`},
		{"else and if", `{ if: ` + ref + `, else: ` + ref + ` }`},
		{"dependentSchemas", `{ dependentSchemas: { a: ` + ref + `, b: ` + ref + ` } }`},
		{"two patternProperties", `{ type: object, patternProperties: { "a": ` + ref + `, "^a": ` + ref + ` } }`},
		{"prefixItems, items and contains", `{ type: array, prefixItems: [ ` + ref + ` ], items: ` + ref + `, contains: ` + ref + ` }`},
		{"prefixItems and contains", `{ type: array, prefixItems: [ ` + ref + ` ], contains: ` + ref + ` }`},
		{"unevaluatedItems and contains", `{ type: array, unevaluatedItems: ` + ref + `, contains: ` + ref + ` }`},
		{"unevaluatedProperties and a property", `{ type: object, unevaluatedProperties: ` + ref + `, properties: { a: ` + ref + ` } }`},
		{"propertyNames", `{ type: object, propertyNames: { allOf: [ ` + ref + `, ` + ref + ` ] } }`},
	} {
		doc := diamondDoc("3.1.0", bodyL0, c.level, withProperty, 22)
		line := slices.Index(strings.Split(doc, "\n"), "    L0: "+fmt.Sprintf(c.level, 0, 1)) + 1
		findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
		if !slices.ContainsFunc(findings, func(f Finding) bool {
			return f.Code == CodeDocumentUnsupported && f.Line == line && strings.Contains(f.Message, "meets more than 10000 schemas")
		}) {
			t.Errorf("3.1.0, %s: %+v, want the expansion at line %d", c.name, findings, line)
		}
	}
	// A discriminator checks the schema that its mapping names also when
	// that schema is no branch, so the count follows it. Each level meets
	// the next through allOf and through the mapping: at 25 levels {"k":"a"}
	// took 2.3 to 2.6 s and ended with request_too_complex.
	mapped := `{ allOf: [ ` + ref + ` ], oneOf: [ { $ref: "#/components/schemas/X" } ], discriminator: { propertyName: k, mapping: { a: "#/components/schemas/L%[2]d" } } }`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		doc := diamondDoc(version, bodyL0, mapped, withProperty, 25) + "    X: { type: object }\n"
		line := slices.Index(strings.Split(doc, "\n"), "    L0: "+fmt.Sprintf(mapped, 0, 1)) + 1
		findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
		if !slices.ContainsFunc(findings, func(f Finding) bool {
			return f.Code == CodeDocumentUnsupported && f.Line == line && strings.Contains(f.Message, "meets more than 10000 schemas")
		}) {
			t.Errorf("%s, a mapping outside the branches: %+v, want the expansion at line %d", version, findings, line)
		}
		// One path through the mapping and one branch: the document loads,
		// and the mapping chooses.
		doc = diamondDoc(version, bodyL0, strings.Replace(mapped, "allOf: [ "+ref+" ], ", "", 1), withProperty, 25) + "    X: { type: object }\n"
		c := checkerOf(t, doc, "")
		for body, want := range map[string]string{`{"k":"a","a":1}`: "pass", `{"k":"a","a":"x"}`: "fail", `{"k":"X"}`: "pass"} {
			if _, got := outcome(t, c, post("/b", body)); (got == "pass") != (want == "pass") {
				t.Errorf("%s, %s: %s, want %s", version, body, got, want)
			}
		}
	}
}

// A patch release that the library does not know yet loads as its version:
// 3.1.3 keeps the 3.1 keywords and siblings of $ref, which 3.0 would refuse
// or drop.
func TestLoadPatchReleases(t *testing.T) {
	const doc31 = `openapi: %s
info: { title: t, version: "1.0.0" }
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/A"
              maxProperties: 1
      responses: { "204": { description: done } }
components:
  schemas:
    A:
      type: object
      properties:
        kind: { const: a }
`
	for _, c := range []struct{ name, version, data string }{
		{"yaml", "3.1.3", fmt.Sprintf(doc31, "3.1.3")},
		{"quoted", "3.1.17", fmt.Sprintf(doc31, `"3.1.17"`)},
		{"json", "3.1.3", `{"info": {"title": "caf\u00e9", "version": "1.0.0"}, "openapi": "3.1.3", "paths": {"/a": {"post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/A", "maxProperties": 1}}}}, "responses": {"204": {"description": "done"}}}}}, "components": {"schemas": {"A": {"type": "object", "properties": {"kind": {"const": "a"}}}}}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := mustLoad(t, files("openapi.yaml", c.data), "openapi.yaml")
			if !d.OpenAPI().IsOpenAPI31OrLater() {
				t.Fatalf("loaded as %s", d.OpenAPI().OpenAPI)
			}
			mt := d.OpenAPI().Paths.Value("/a").Post.RequestBody.Value.Content["application/json"]
			for body, want := range map[string]bool{`{"kind":"a"}`: true, `{"kind":"b"}`: false, `{"kind":"a","x":1}`: false} {
				v, err := (&bodies{d.Bodies()}).check(context.Background(), mt, []byte(body))
				if err != nil || (v == nil) != want {
					t.Errorf("%s: %+v %v, want pass %v", body, v, err, want)
				}
			}
		})
	}
	// 3.0.5 is 3.0: a 3.1 keyword is refused.
	findings := loadFindings(t, files("openapi.yaml", fmt.Sprintf(doc31, "3.0.5")), "openapi.yaml")
	if findings[0].Code != CodeDocumentInvalid {
		t.Errorf("3.0.5 with const: %+v", findings)
	}
}

// The library reads const: null as no const. In a 3.1 document it still
// applies, in the root file and in another, written in YAML or JSON; the
// load then keeps the lines of the elements, and Bytes counts them.
func TestLoadConstNull(t *testing.T) {
	const root = `openapi: 3.1.0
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
                gone: { const: null }
                tilde:
                  const: ~
                empty: { const: }
                text: { const: "null" }
                other: { $ref: "other.json#/Other" }
      responses: { "204": { description: done } }
`
	const other = `{"Other": {"type": "object", "properties": {"gone": {"const":null}, "kept": {"const": 1}}}}`
	for name, dir := range map[string]fstest.MapFS{
		"root":       files("openapi.yaml", root, "other.json", strings.ReplaceAll(other, `"const":null`, `"const":true`)),
		"other file": files("openapi.yaml", strings.NewReplacer("null }", "true }", "~", "true", "const: }", "const: true }").Replace(root), "other.json", other),
		"both":       files("openapi.yaml", root, "other.json", other),
	} {
		d := mustLoad(t, dir, "openapi.yaml")
		c, err := d.Checker("")
		if err != nil {
			t.Fatal(err)
		}
		cases := map[string]string{
			`{"text":"null"}`:                         "pass",
			`{"text":null}`:                           "request_invalid body /text: const",
			`{"other":{"kept":1}}`:                    "pass",
			`{"other":{"kept":2}}`:                    "request_invalid body /other/kept: const",
			`{"other":{"gone":true}}`:                 "request_invalid body /other/gone: const",
			`{"gone":true}`:                           "request_invalid body /gone: const",
			`{"tilde":true}`:                          "request_invalid body /tilde: const",
			`{"empty":true}`:                          "request_invalid body /empty: const",
			`{"gone":null,"tilde":null,"empty":null}`: "pass",
		}
		if name != "both" {
			// The other file holds const: true where the root holds null, and the other way round.
			for body := range cases {
				delete(cases, body)
			}
			if name == "root" {
				cases[`{"gone":true}`] = "request_invalid body /gone: const"
				cases[`{"other":{"gone":null}}`] = "request_invalid body /other/gone: const"
			} else {
				cases[`{"gone":null}`] = "request_invalid body /gone: const"
				cases[`{"other":{"gone":true}}`] = "request_invalid body /other/gone: const"
				cases[`{"other":{"gone":null}}`] = "pass"
			}
		}
		for body, want := range cases {
			if _, got := outcome(t, c, post("/a", body)); got != want {
				t.Errorf("%s, %s: %s, want %s", name, body, got, want)
			}
		}
	}
	// A root file with const: null is read with its lines at once: the
	// other file is read once.
	counted := countingFS{files("openapi.yaml", root, "other.json", other), map[string]int{}}
	mustLoad(t, counted, "openapi.yaml")
	if n := counted.opens["other.json"]; n != 1 {
		t.Errorf("other.json read %d times, want once", n)
	}
	// The same document with const: true in each place of null keeps no lines.
	lined := mustLoad(t, files("openapi.yaml", root, "other.json", other), "openapi.yaml")
	plain := mustLoad(t, files("openapi.yaml", strings.NewReplacer("null }", "true }", "~", "true", "const: }", "const: true }").Replace(root), "other.json", strings.ReplaceAll(other, `"const":null`, `"const":true`)), "openapi.yaml")
	if lined.Bytes() == plain.Bytes() || lined.Bytes()*100/plain.Bytes() < 135 {
		t.Errorf("Bytes() = %d with lines, %d without", lined.Bytes(), plain.Bytes())
	}
}

// A file with CRLF line ends holds const: null as one with LF does.
func TestLoadConstNullCRLF(t *testing.T) {
	const body = `openapi: 3.1.0
info: { title: t, version: "1.0.0" }
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema: { type: object, properties: { x: { const: null } } }
      responses: { "204": { description: done } }
`
	c := checkerOf(t, strings.ReplaceAll(body, "\n", "\r\n"), "")
	if _, got := outcome(t, c, post("/x", `{"x":5}`)); got != "request_invalid body /x: const" {
		t.Errorf("a body against const: null in CRLF: %s", got)
	}
	param := strings.Replace(body, `requestBody:
        content:
          application/json:
            schema: { type: object, properties: { x: { const: null } } }`, `parameters:
        - name: n
          in: query
          schema:
            const: null`, 1)
	findings := loadFindings(t, files("openapi.yaml", strings.ReplaceAll(param, "\n", "\r\n")), "openapi.yaml")
	if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:10 DOCUMENT_UNSUPPORTED"}) {
		t.Errorf("a parameter with const: null in CRLF: %v", got)
	}
}

// countingFS counts the files opened.
type countingFS struct {
	fs.FS
	opens map[string]int
}

func (c countingFS) Open(name string) (fs.File, error) {
	c.opens[name]++
	return c.FS.Open(name)
}

// route finds the operation of a request as the check does: by its decoded
// path in the form of the routes.
func route(t *testing.T, c *Checker, method, target string) (string, error) {
	t.Helper()
	u, err := url.ParseRequestURI(target)
	if err != nil {
		t.Fatal(err)
	}
	return lookupIn(c, method, u, oasload.RoutePath(u.Path))
}

// routeSent finds the operation of the path as sent.
func routeSent(t *testing.T, c *Checker, method, target string) (string, error) {
	t.Helper()
	u, err := url.ParseRequestURI(target)
	if err != nil {
		t.Fatal(err)
	}
	sent, _, _ := strings.Cut(target, "?")
	return lookupIn(c, method, u, oasload.CanonicalPath(sent))
}

// lookupIn looks a path in the form of the routes up in the router of the
// checker, without the other lookups of the check. Its errors are those of
// the router of the library, for the tests that it ran before.
func lookupIn(c *Checker, method string, _ *url.URL, raw string) (string, error) {
	e, _, err := c.routers.Main.Lookup(raw, method, nil)
	switch {
	case err != nil:
		return "", err
	case e == nil:
		return "", routers.ErrPathNotFound
	case !oasload.HasMethod(e.Item, method):
		return "", routers.ErrMethodNotAllowed
	}
	if method == http.MethodHead && e.Item.GetOperation(method) == nil {
		method = http.MethodGet
	}
	return method + " " + c.documentPath(e.Key), nil
}

// Spec 010, acceptance criterion 5: the path of the servers counts, and a
// base path replaces it.
func TestCheckerServers(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		doc := strings.Replace(fmt.Sprintf(minimal, version), "paths:", "servers: [ { url: https://other.example.com/v1 } ]\npaths:", 1)
		d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
		for _, c := range []struct {
			basePath, path string
			err            error
		}{
			{"", "/v1/invoices", nil},
			{"", "/invoices", routers.ErrPathNotFound},
			{"/", "/invoices", nil},
			{"/", "/v1/invoices", routers.ErrPathNotFound},
			{"/api/", "/api/invoices", nil},
			{"/api/", "/invoices", routers.ErrPathNotFound},
		} {
			c1, err := d.Checker(c.basePath)
			if err != nil {
				t.Fatal(err)
			}
			if c2, _ := d.Checker(c.basePath); c2 != c1 {
				t.Error("Checker builds a second router for a base path")
			}
			op, err := route(t, c1, http.MethodPost, c.path)
			if !errors.Is(err, c.err) || (err == nil && op != "POST /invoices") {
				t.Errorf("%s: base path %q, POST %s: %q %v, want %v", version, c.basePath, c.path, op, err, c.err)
			}
		}
		for _, bad := range []string{"api", "//host/api", "//"} {
			if _, err := d.Checker(bad); err == nil {
				t.Errorf("the base path %q is accepted", bad)
			}
		}
	}
}

// A request takes no lock once its checker is built, and the build of a
// checker holds up only the calls for its own base path; every call for a
// base path gets the same checker (plan 010, Router per base path).
func TestCheckerBuildHoldsUpNoOther(t *testing.T) {
	d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(minimal, "3.0.3")), "openapi.yaml")
	known, err := d.Checker("")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	buildHook = func(basePath string) {
		if basePath == "/slow" {
			close(started)
			<-release
		}
	}
	defer func() { buildHook = nil }()

	slow := make(chan *Checker, 2)
	go func() { c, _ := d.Checker("/slow"); slow <- c }()
	<-started
	go func() { c, _ := d.Checker("/slow"); slow <- c }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := range 50 {
			wg.Go(func() {
				base := []string{"", "/other"}[i%2]
				c, err := d.Checker(base)
				if err != nil || c == nil || base == "" && c != known {
					t.Errorf("Checker(%q) = %p, %v", base, c, err)
				}
			})
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the build for one base path holds up the others")
	}
	select {
	case <-slow:
		t.Fatal("a call for a base path in its build returned before the build")
	default:
	}
	close(release)
	a, b := <-slow, <-slow
	if a == nil || a != b {
		t.Errorf("the calls for /slow got %p and %p", a, b)
	}
	if c, _ := d.Checker("/other"); c == known {
		t.Error("two base paths share a checker")
	}
}

// The servers of a path apply to it, and a base path replaces them too.
func TestCheckerPathServers(t *testing.T) {
	doc := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "  /invoices:\n", "  /invoices:\n    servers: [ { url: https://files.example.com/files } ]\n", 1)
	doc = strings.Replace(doc, "paths:", "servers: [ { url: /v1 } ]\npaths:", 1)
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	c, _ := d.Checker("")
	if _, err := route(t, c, http.MethodPost, "/files/invoices"); err != nil {
		t.Error(err)
	}
	if _, err := route(t, c, http.MethodPost, "/v1/invoices"); !errors.Is(err, routers.ErrPathNotFound) {
		t.Errorf("the servers of the document apply to a path with its own: %v", err)
	}
	c, _ = d.Checker("/")
	if _, err := route(t, c, http.MethodPost, "/invoices"); err != nil {
		t.Error(err)
	}
	if len(d.OpenAPI().Paths.Value("/invoices").Servers) != 1 {
		t.Error("a base path changed the shared path item")
	}
}

// A path with characters that a URL encodes matches in its encoded form,
// whether the document writes it encoded or not; the operation keeps the
// path as the document writes it.
func TestCheckerEncodedPaths(t *testing.T) {
	doc := `openapi: 3.1.0
info: { title: t, version: "1.0.0" }
paths:
  /räume/{id}:
    parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /items(1)/a b:
    get: { responses: { "204": { description: done } } }
  /caf%C3%A9:
    get: { responses: { "204": { description: done } } }
  /plain/{id}:
    parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /a/b:
    get: { responses: { "204": { description: done } } }
`
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	c, _ := d.Checker("")
	for target, want := range map[string]string{
		"/r%C3%A4ume/7":     "GET /räume/{id}",
		"/r%c3%a4ume/7":     "GET /räume/{id}",
		"/items(1)/a%20b":   "GET /items(1)/a b",
		"/items%281%29/a b": "GET /items(1)/a b",
		"/caf%C3%A9":        "GET /caf%C3%A9",
		"/caf%c3%a9":        "GET /caf%C3%A9",
		"/caf%25C3%25A9":    "",
		"/plain/r%C3%A4ume": "GET /plain/{id}",
		"/plain/a%2Fb":      "",
		"/a%2Fb":            "GET /a/b",
		"/%61/b":            "GET /a/b",
	} {
		op, err := route(t, c, http.MethodGet, target)
		if want == "" && !errors.Is(err, routers.ErrPathNotFound) || want != "" && (err != nil || op != want) {
			t.Errorf("GET %s: %q %v, want %q", target, op, err, want)
		}
	}
	// As sent, an encoded slash stays inside its segment, so /a%2Fb is no
	// /a/b.
	for target, want := range map[string]string{
		"/plain/a%2Fb":  "GET /plain/{id}",
		"/a%2Fb":        "",
		"/r%c3%a4ume/7": "GET /räume/{id}",
	} {
		if op, err := routeSent(t, c, http.MethodGet, target); want == "" && !errors.Is(err, routers.ErrPathNotFound) || want != "" && (err != nil || op != want) {
			t.Errorf("GET %s as sent: %q %v, want %q", target, op, err, want)
		}
	}
	if _, err := route(t, c, http.MethodPost, "/plain/1"); !errors.Is(err, routers.ErrMethodNotAllowed) {
		t.Errorf("POST /plain/1: %v", err)
	}
	// Two paths that are the same path of a URL are a finding.
	doc += "  /r%C3%A4ume/{key}:\n    parameters: [ { name: key, in: path, required: true, schema: { type: string } } ]\n    get: { responses: { \"204\": { description: done } } }\n"
	findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
	if findings[0].Code != CodeDocumentInvalid || !strings.Contains(findings[0].Message, "same path") {
		t.Errorf("findings = %+v", findings)
	}
}

func TestRoutePath(t *testing.T) {
	for in, want := range map[string]string{
		"/räume":        "/r%C3%A4ume",
		"/%41":          "/%2541",
		"/a b?#":        "/a%20b%3F%23",
		"/(1)!*';=:@[]": "/(1)!*';=:@[]",
	} {
		if got := oasload.RoutePath(in); got != want {
			t.Errorf("RoutePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// Fixed paths win over paths with parameters, also for a method that only
// the path with parameters has, and a trailing slash is significant (spec
// 010, Finding the operation). Of /a/{x}/c and /a/b/{y}, the second ranks
// first, but both have as much fixed text, so Spring and Jakarta REST could
// choose the first.
func TestCheckerFixedPaths(t *testing.T) {
	doc := `openapi: 3.0.3
info: { title: t, version: "1.0.0" }
paths:
  /invoices/{id}:
    parameters: [ { name: id, in: path, required: true, schema: { type: string } } ]
    delete: { responses: { "204": { description: done } } }
    get: { responses: { "204": { description: done } } }
  /invoices/latest:
    get: { responses: { "204": { description: done } } }
  /a/{x}/c:
    parameters: [ { name: x, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /a/b/{y}:
    parameters: [ { name: y, in: path, required: true, schema: { type: string } } ]
    get: { responses: { "204": { description: done } } }
  /invoices:
    get: { responses: { "204": { description: done } } }
`
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	c, _ := d.Checker("")
	for _, x := range []struct {
		method, path, want string
		err                error
	}{
		{"GET", "/invoices/latest", "GET /invoices/latest", nil},
		{"GET", "/invoices/7", "GET /invoices/{id}", nil},
		{"DELETE", "/invoices/7", "DELETE /invoices/{id}", nil},
		{"DELETE", "/invoices/latest", "", routers.ErrMethodNotAllowed},
		{"GET", "/a/b/c", "", oasload.ErrPathOrder},
		{"GET", "/a/b/d", "GET /a/b/{y}", nil},
		{"GET", "/a/z/c", "GET /a/{x}/c", nil},
		{"GET", "/invoices/", "", routers.ErrPathNotFound},
	} {
		op, err := route(t, c, x.method, x.path)
		if !errors.Is(err, x.err) || op != x.want {
			t.Errorf("%s %s: %q %v, want %q %v", x.method, x.path, op, err, x.want, x.err)
		}
	}
}

// Checkers are built once per base path, also under concurrent calls.
func TestCheckerConcurrent(t *testing.T) {
	d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(minimal, "3.0.3")), "openapi.yaml")
	var wg sync.WaitGroup
	got := make([]*Checker, 16)
	for i := range got {
		wg.Go(func() {
			c, err := d.Checker([]string{"/", "/v1"}[i%2])
			if err != nil {
				t.Error(err)
			}
			if _, err := route(t, c, http.MethodPost, []string{"/invoices", "/v1/invoices"}[i%2]); err != nil {
				t.Error(err)
			}
			got[i] = c
		})
	}
	wg.Wait()
	for i := range got {
		if got[i] != got[i%2] {
			t.Fatal("two checkers for one base path")
		}
	}
}

var _ = openapi3.T{}
