package oas

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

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

// Every row of DOCUMENT_UNSUPPORTED gives a finding at its line, all of
// them in one load, and only for what a request reaches (spec 010,
// acceptance criterion 15).
func TestLoadUnsupported(t *testing.T) {
	for _, name := range []string{"unsupported-3.0.yaml", "unsupported-3.1.yaml"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "load", name))
			if err != nil {
				t.Fatal(err)
			}
			findings := loadFindings(t, files(name, string(data)), name)
			got, want := places(findings), wanted(t, name, string(data))
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
				for _, f := range findings {
					t.Logf("%+v", f)
				}
			}
			for _, f := range findings {
				if f.Message == "" || strings.Count(f.Message, ". ") > 0 || !strings.HasSuffix(f.Message, ".") {
					t.Errorf("message %q is not one sentence", f.Message)
				}
			}
		})
	}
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

// The count of a schema does not depend on the order in which the load
// meets it (spec 010, DOCUMENT_UNSUPPORTED). S refers to itself through the
// property p and S2, and reaches a diamond D0 of 8,191 schemas through d.
// R0 is a diamond of 11 levels above S2, so each of its 2,048 paths meets
// D0: a body {"d":0} took 3.3 s. The count of S2 must not lose D0 when the
// load meets S2 first below S, through P, nor depend on the order of a map.
func TestLoadExpansionOrder(t *testing.T) {
	schemas := func(prefix string) string {
		var sb strings.Builder
		fmt.Fprintf(&sb, "    %sS: { type: object, properties: { p: { $ref: \"#/components/schemas/%sS2\" }, d: { $ref: \"#/components/schemas/D0\" } } }\n", prefix, prefix)
		fmt.Fprintf(&sb, "    %sS2: { allOf: [ { $ref: \"#/components/schemas/%sS\" } ] }\n", prefix, prefix)
		for i := range 10 {
			fmt.Fprintf(&sb, "    %sR%d: { allOf: [ { $ref: \"#/components/schemas/%sR%d\" }, { $ref: \"#/components/schemas/%sR%d\" } ] }\n", prefix, i, prefix, i+1, prefix, i+1)
		}
		fmt.Fprintf(&sb, "    %sR10: { allOf: [ { $ref: \"#/components/schemas/%sS2\" }, { $ref: \"#/components/schemas/%sS2\" } ] }\n", prefix, prefix, prefix)
		return sb.String()
	}
	body := func(path, schema string) string {
		return fmt.Sprintf("  %s:\n    post:\n      requestBody: { content: { application/json: { schema: %s } } }\n      responses: { \"204\": { description: done } }\n", path, schema)
	}
	// D0 to D12, a diamond of 12 levels above an integer.
	d0 := strings.ReplaceAll(strings.SplitN(diamondDoc("", "", allOfLevel, "{ type: integer }", 12), "  schemas:\n", 2)[1], "L", "D")
	for _, version := range []string{"3.0.3", "3.1.0"} {
		head := "openapi: " + version + "\ninfo: { title: t, version: \"1\" }\npaths:\n"
		defs := d0 + schemas("") + `    P: { allOf: [ { $ref: "#/components/schemas/S" } ] }
    T: { type: object, properties: { x: { $ref: "#/components/schemas/AS" }, y: { $ref: "#/components/schemas/AR0" } } }
` + schemas("A")
		p, r0 := `{ $ref: "#/components/schemas/P" }`, `{ $ref: "#/components/schemas/R0" }`
		for _, c := range []struct{ name, paths string }{
			{"P first", body("/a", p) + body("/b", r0)},
			{"R0 first", body("/a", r0) + body("/b", p)},
		} {
			doc := head + c.paths + "components:\n  schemas:\n" + defs
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			var bodies []string
			for _, f := range findings {
				if strings.Contains(f.Message, "meets more than 10000 schemas") {
					bodies = append(bodies, f.Message)
				}
			}
			if len(bodies) != 1 || !strings.Contains(bodies[0], "POST "+map[bool]string{true: "/b", false: "/a"}[c.name == "P first"]) {
				t.Errorf("%s, %s: %q, want the body of R0 only", version, c.name, bodies)
			}
		}
		// The properties of T come from a map: every load meets them in
		// another order, and every load refuses T for AR0.
		doc := head + body("/t", `{ $ref: "#/components/schemas/T" }`) + "components:\n  schemas:\n" + defs
		for i := range 20 {
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			if !slices.ContainsFunc(findings, func(f Finding) bool { return strings.Contains(f.Message, "meets more than 10000 schemas") }) {
				t.Fatalf("%s, load %d of T: %+v, want the expansion", version, i, findings)
			}
		}
	}
}

// A finding names what Go lacks.
func TestRegexProblem(t *testing.T) {
	for p, want := range map[string]string{
		"^[a-z]+$":     "",
		`^caf\x{e9}$`:  "",
		"(?=a)":        "a look-ahead",
		"a(?!b)":       "a look-ahead",
		"(?<=a)b":      "a look-behind",
		"(?<!a)b":      "a look-behind",
		`(a)\1`:        "a back-reference",
		`(?<n>a)\k<n>`: "a back-reference",
		"(?>a+)":       "a construct such as an atomic group or \\Z",
		`a\Z`:          "a construct such as an atomic group or \\Z",
		"a++":          "a construct such as an atomic group or \\Z",
	} {
		if got := regexProblem(p); got != want {
			t.Errorf("regexProblem(%q) = %q, want %q", p, got, want)
		}
	}
}

// A body that two operations share gives one warning.
func TestLoadUncheckedShared(t *testing.T) {
	doc := `openapi: 3.0.3
info: { title: t, version: "1.0.0" }
paths:
  /a:
    post:
      requestBody: { $ref: "#/components/requestBodies/Xml" }
      responses: { "204": { description: done } }
    put:
      requestBody: { $ref: "#/components/requestBodies/Xml" }
      responses: { "204": { description: done } }
components:
  requestBodies:
    Xml:
      content:
        application/xml:
          schema: { type: string, maxLength: 9 }
        "application/json, text/csv":
          schema: { type: object }
`
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	got := d.Warnings()
	if len(got) != 2 {
		t.Fatalf("Warnings() = %+v", got)
	}
	slices.SortFunc(got, func(a, b Finding) int { return a.Line - b.Line })
	if got[0].Line != 16 || !strings.Contains(got[0].Message, "POST /a") || got[1].Line != 18 || !strings.Contains(got[1].Message, "text/csv") {
		t.Errorf("Warnings() = %+v", got)
	}
}

// A pattern that Go compiles is written as Go writes it, so that the
// library's check of parameters compiles it too; one in a schema that no
// request reaches stays as it is.
func TestLoadPatterns(t *testing.T) {
	d := mustLoad(t, files("openapi.yaml", `openapi: 3.0.3
info: { title: t, version: "1.0.0" }
paths:
  /a:
    get:
      parameters:
        - { name: q, in: query, schema: { type: string, pattern: "^caf\\u00e9$" } }
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: { type: string, pattern: "(?=never)" }
`), "openapi.yaml")
	q := d.doc.Paths.Value("/a").Get.Parameters[0].Value.Schema.Value
	if q.Pattern != `^caf\x{00e9}$` {
		t.Errorf("pattern = %q", q.Pattern)
	}
	if err := q.VisitJSON("café"); err != nil {
		t.Errorf("the library refuses a value that matches: %v", err)
	}
	resp := d.doc.Paths.Value("/a").Get.Responses.Value("200").Value.Content["application/json"].Schema.Value
	if resp.Pattern != "(?=never)" {
		t.Errorf("the pattern of a response changed to %q", resp.Pattern)
	}
}

// Each version row: Swagger 2.0 and versions other than 3.0.x and 3.1.x are
// DOCUMENT_UNSUPPORTED at the line of their field.
func TestLoadVersions(t *testing.T) {
	for _, c := range []struct {
		name, doc, code string
		line            int
	}{
		{"swagger", "swagger: \"2.0\"\ninfo: { title: t, version: \"1\" }\npaths: {}\n", CodeDocumentUnsupported, 1},
		{"swagger json", `{"info": {"title": "t", "version": "1"}, "swagger": "2.0", "paths": {}}`, CodeDocumentUnsupported, 1},
		{"3.2", "info: { title: t, version: \"1\" }\nopenapi: 3.2.0\npaths: {}\n", CodeDocumentUnsupported, 2},
		{"4.0", "openapi: 4.0.0\ninfo: { title: t, version: \"1\" }\npaths: {}\n", CodeDocumentUnsupported, 1},
		{"short", "openapi: \"3.1\"\ninfo: { title: t, version: \"1\" }\npaths: {}\n", CodeDocumentUnsupported, 1},
		{"number", "openapi: 3.1\ninfo: { title: t, version: \"1\" }\npaths: {}\n", CodeDocumentInvalid, 1},
		{"none", "info: { title: t, version: \"1\" }\npaths: {}\n", CodeDocumentInvalid, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			findings := loadFindings(t, files("openapi.yaml", c.doc), "openapi.yaml")
			if len(findings) != 1 || findings[0].Code != c.code || findings[0].Line != c.line || findings[0].File != "openapi.yaml" {
				t.Errorf("findings = %+v, want %s at line %d", findings, c.code, c.line)
			}
		})
	}
}

// The dialects of OpenAPI 3.1 and of JSON Schema 2020-12 load; any other
// jsonSchemaDialect is DOCUMENT_UNSUPPORTED (spec 010).
func TestLoadDialects(t *testing.T) {
	for dialect, ok := range map[string]bool{
		"https://json-schema.org/draft/2020-12/schema":         true,
		"https://json-schema.org/draft/2020-12/schema#":        true,
		"https://spec.openapis.org/oas/3.1/dialect/base":       true,
		"https://spec.openapis.org/oas/3.1/dialect/2024-11-10": true,
		"https://spec.openapis.org/oas/3.1/dialect/2024-11-11": false,
		"https://json-schema.org/draft/2019-09/schema":         false,
	} {
		doc := strings.Replace(fmt.Sprintf(minimal, "3.1.0"), "paths:", "jsonSchemaDialect: "+dialect+"\npaths:", 1)
		_, err := Load(files("openapi.yaml", doc), "openapi.yaml")
		if ok && err != nil {
			t.Errorf("%s: %v", dialect, err)
		}
		if !ok {
			if got := places(loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")); !slices.Equal(got, []string{"openapi.yaml:3 DOCUMENT_UNSUPPORTED"}) {
				t.Errorf("%s: %v", dialect, got)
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
			if !d.doc.IsOpenAPI31OrLater() {
				t.Fatalf("loaded as %s", d.doc.OpenAPI)
			}
			mt := d.doc.Paths.Value("/a").Post.RequestBody.Value.Content["application/json"]
			for body, want := range map[string]bool{`{"kind":"a"}`: true, `{"kind":"b"}`: false, `{"kind":"a","x":1}`: false} {
				v, err := d.bodies.check(context.Background(), mt, []byte(body))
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

// References stay inside the directory: a document in a subdirectory may
// refer to ../common.yaml, which is inside, but no reference leaves the
// directory, and none names a URL (spec 010, Documents).
func TestLoadReferences(t *testing.T) {
	const api = `openapi: 3.0.3
info: { title: t, version: "1.0.0" }
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: { $ref: "%s" }
      responses: { "204": { description: done } }
`
	common := "components:\n  schemas:\n    Money: { type: number }\n"
	t.Run("inside", func(t *testing.T) {
		dir := files("api/openapi.yaml", fmt.Sprintf(api, "../common.yaml#/components/schemas/Money"),
			"common.yaml", common, "api/sub/next.yaml", "Next: { $ref: '../../common.yaml#/components/schemas/Money' }\n")
		mustLoad(t, dir, "api/openapi.yaml")
		dir["api/openapi.yaml"] = &fstest.MapFile{Data: fmt.Appendf(nil, api, "sub/next.yaml#/Next")}
		mustLoad(t, dir, "api/openapi.yaml")
	})
	for _, ref := range []string{
		"../common.yaml#/components/schemas/Money",
		"../@doc/common.yaml#/components/schemas/Money",
		"sub/out.yaml#/Out",
		"sub%2F..%2F..%2Fcommon.yaml#/components/schemas/Money",
		"/@doc/common.yaml#/components/schemas/Money",
		"/common.yaml#/components/schemas/Money",
		"/etc/passwd",
		"file:///@doc/common.yaml#/components/schemas/Money",
		"file:common.yaml#/components/schemas/Money",
		"http://example.com/common.yaml#/components/schemas/Money",
		"https://example.com/common.yaml#/components/schemas/Money",
		"//example.com/common.yaml#/components/schemas/Money",
	} {
		t.Run(ref, func(t *testing.T) {
			// The comment holds the reference of sub/out.yaml, which is
			// inside the directory as written here.
			dir := files("openapi.yaml", fmt.Sprintf(api, ref)+"# $ref ../../common.yaml#/components/schemas/Money\n", "common.yaml", common,
				"sub/out.yaml", "Out: { $ref: '../../common.yaml#/components/schemas/Money' }\n")
			findings := loadFindings(t, dir, "openapi.yaml")
			f := findings[0]
			want := "openapi.yaml"
			if strings.HasPrefix(ref, "sub/") {
				want = "sub/out.yaml"
			}
			if len(findings) != 1 || f.Code != CodeDocumentInvalid || f.File != want || f.Line == 0 ||
				!strings.Contains(f.Message, "leaves the directory") {
				t.Errorf("findings = %+v, want one at the line of the reference in %s", findings, want)
			}
		})
	}
}

// The loader reads only through the directory it gets: a symbolic link that
// leaves it fails when the directory refuses it, as os.Root does.
func TestLoadSymlink(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "money.yaml"), []byte("Money: { type: number }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inside := t.TempDir()
	doc := fmt.Sprintf(minimal, "3.0.3")
	doc = strings.Replace(doc, "amount: { type: number }", "amount: { $ref: 'link.yaml#/Money' }", 1)
	if err := os.WriteFile(filepath.Join(inside, "openapi.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "money.yaml"), filepath.Join(inside, "link.yaml")); err != nil {
		t.Skip("no symbolic links:", err)
	}
	root, err := os.OpenRoot(inside)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	findings := loadFindings(t, root.FS(), "openapi.yaml")
	if findings[0].Code != CodeDocumentInvalid || findings[0].File != "openapi.yaml" || findings[0].Line != 17 {
		t.Errorf("findings = %+v", findings)
	}
}

// Errors of the document are API_DOCUMENT_INVALID at their line: the
// library's check, a missing target of a reference, and the syntax of a
// file that a reference names.
func TestLoadInvalid(t *testing.T) {
	for _, c := range []struct {
		name string
		dir  fstest.MapFS
		file string
		line int
	}{
		{"type", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "{ type: number }", "{ type: numbr }", 1)), "openapi.yaml", 17},
		{"type 3.1", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.1.0"), "{ type: number }", "{ type: numbr }", 1)), "openapi.yaml", 17},
		{"missing target", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "schemas/Invoice", "schemas/Bill", 1)), "openapi.yaml", 9},
		{"missing file", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "#/components/schemas/Invoice", "money.yaml#/Money", 1)), "openapi.yaml", 9},
		{"syntax", files("openapi.yaml", fmt.Sprintf(minimal, "3.0.3")+"    Broken: [\n"), "openapi.yaml", 19},
		{"syntax elsewhere", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "#/components/schemas/Invoice", "money.yaml#/Money", 1),
			"money.yaml", "Money:\n  type: number\n  - wrong\n"), "money.yaml", 3},
		{"invalid elsewhere", files("openapi.yaml", strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "#/components/schemas/Invoice", "money.yaml#/Money", 1),
			"money.yaml", "Money:\n  type: object\n  properties:\n    x: { type: integr }\n"), "money.yaml", 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			findings := loadFindings(t, c.dir, "openapi.yaml")
			f := findings[0]
			if f.Code != CodeDocumentInvalid || f.File != c.file || f.Line != c.line {
				t.Errorf("findings = %+v, want %s:%d", findings, c.file, c.line)
			}
		})
	}
}

// doc.Validate runs with the targets of references cut, and they are back
// after the load.
func TestLoadValidateCutsRefs(t *testing.T) {
	d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(minimal, "3.1.0")), "openapi.yaml")
	sr := d.doc.Paths.Value("/invoices").Post.RequestBody.Value.Content["application/json"].Schema
	if sr.Value != d.doc.Components.Schemas["Invoice"].Value || len(sr.Value.Properties) != 1 {
		t.Errorf("the reference is not restored: %+v", sr.Value)
	}
}

// A body media type that is checked only for being declared loses its
// schema, with a warning at the line of the schema (spec 010, Media types).
func TestLoadUnchecked(t *testing.T) {
	doc := fmt.Sprintf(minimal, "3.0.3")
	doc = strings.Replace(doc, "          application/json:\n", `          application/xml:
            schema: { type: string, maxLength: 9 }
          image/*:
            schema: { type: string, minLength: 1 }
          application/octet-stream:
            schema: { type: string, format: binary }
          image/png:
            schema: { type: string, format: byte, description: raw }
          text/csv:
            schema: { type: string }
          "application/vnd.api+json, application/xml; charset=utf-8, multipart/form-data":
            schema: { type: object }
          application/json:
`, 1)
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	content := d.doc.Paths.Value("/invoices").Post.RequestBody.Value.Content
	for key, kept := range map[string]bool{
		"application/xml": false, "image/*": false, "application/octet-stream": false, "image/png": false, "text/csv": false,
		"application/vnd.api+json, application/xml; charset=utf-8, multipart/form-data": true, "application/json": true,
	} {
		if got := content[key].Schema != nil; got != kept {
			t.Errorf("the schema of %s kept = %v, want %v", key, got, kept)
		}
	}
	var got []string
	for _, w := range d.Warnings() {
		if w.Code != CodeDocumentUnchecked || w.File != "openapi.yaml" {
			t.Errorf("warning %+v", w)
		}
		got = append(got, fmt.Sprintf("%2d %s", w.Line, w.Message))
	}
	slices.Sort(got)
	want := []string{
		" 9 The schema of the request body of POST /invoices has no effect for application/xml: the validator checks only that the media type is declared.",
		"11 The schema of the request body of POST /invoices has no effect for image/*: the validator checks only that the media type is declared.",
		"19 The schema of the request body of POST /invoices has no effect for application/xml: the validator checks only that the media type is declared.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Without the directory there is no second load, and no line.
	d = mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	d.dir = nil
	if got := d.Warnings(); len(got) != 3 || got[0].Line != 0 {
		t.Errorf("Warnings() without the directory = %+v", got)
	}
	// The annotations of 3.1 assert nothing either.
	doc31 := strings.Replace(fmt.Sprintf(minimal, "3.1.0"), "          application/json:\n", `          application/octet-stream:
            schema: { type: string, contentEncoding: base64, contentMediaType: image/png, $comment: raw, examples: [x], $defs: { a: { type: integer } } }
          application/x-tar:
            schema: true
          application/zip:
            schema: false
          application/json:
`, 1)
	if got := mustLoad(t, files("openapi.yaml", doc31), "openapi.yaml").Warnings(); len(got) != 1 || !strings.Contains(got[0].Message, "application/zip") {
		t.Errorf("Warnings() for annotations and booleans = %+v", got)
	}
	// The value of a content parameter is checked only as JSON.
	for _, version := range []string{"3.0.3", "3.1.0"} {
		params := strings.Replace(fmt.Sprintf(minimal, version), "    post:\n", `    post:
      parameters:
        - { name: q, in: query, content: { text/plain: { schema: { type: string, maxLength: 3 } } } }
        - { name: X-Data, in: header, content: { application/xml: { schema: { type: object, required: [a] } } } }
        - { name: raw, in: query, content: { application/octet-stream: { schema: { type: string, format: binary } } } }
        - { name: j, in: query, content: { "application/json; charset=utf-8": { schema: { type: object } } } }
        - { name: p, in: query, content: { application/problem+json: { schema: { type: object } } } }
`, 1)
		d := mustLoad(t, files("openapi.yaml", params), "openapi.yaml")
		var got []string
		for _, w := range d.Warnings() {
			got = append(got, fmt.Sprintf("%d %s", w.Line, w.Message))
		}
		want := []string{
			`7 The schema of the parameter "q" of POST /invoices has no effect for "text/plain": the validator checks the value of a parameter only as JSON.`,
			`8 The schema of the parameter "X-Data" of POST /invoices has no effect for "application/xml": the validator checks the value of a parameter only as JSON.`,
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: Warnings() for content parameters =\n%s\nwant\n%s", version, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// Bytes counts the schemas that the check of bodies adds: nullable of 3.0
// adds two, the if and the then, unless its schema has a type and no allOf,
// anyOf, oneOf or not, which takes null in its type and adds none.
func TestLoadBytesAdded(t *testing.T) {
	doc := fmt.Sprintf(minimal, "3.0.3")
	for schema, added := range map[string]int64{
		"{ type: number, nullable: %s }":                              0,
		"{ type: number, enum: [1, null], nullable: %s }":             0,
		"{ nullable: %s, allOf: [ { type: number } ] }":               2,
		"{ type: number, nullable: %s, not: { enum: [0] } }":          2,
		"{ type: object, nullable: %s, oneOf: [ { type: object } ] }": 2,
	} {
		with := mustLoad(t, files("openapi.yaml", strings.Replace(doc, "amount: { type: number }", "amount: "+fmt.Sprintf(schema, "true"), 1)), "openapi.yaml")
		without := mustLoad(t, files("openapi.yaml", strings.Replace(doc, "amount: { type: number }", "amount: "+fmt.Sprintf(schema, "false"), 1)), "openapi.yaml")
		// false is one byte longer than true.
		if got, want := with.Bytes()-without.Bytes(), added*bytesPerSchema-bytesPerByte; got != want {
			t.Errorf("%s: nullable adds %d bytes, want %d", schema, got, want)
		}
	}
}

// The library resolves no $ref in the headers of an encoding; a valid
// document with one loads, and the headers with one are left out (spec 010,
// API_DOCUMENT_INVALID).
func TestLoadEncodingHeaders(t *testing.T) {
	const doc = `openapi: %s
info: { title: t, version: "1.0.0" }
paths:
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, properties: { file: { type: string, format: binary } } }
            encoding:
              file:
                headers:
                  X-Rate: { schema: { $ref: "#/components/schemas/Rate" } }
                  X-Other: { $ref: "#/components/headers/Other" }
                  X-Deep: { schema: { type: object, properties: { a: { $ref: "#/components/schemas/Rate" } } } }
                  X-Content: { content: { text/plain: { schema: { $ref: "#/components/schemas/Rate" } } } }
                  X-Missing: { $ref: "#/components/headers/Missing" }
                  X-Plain: { schema: { type: integer } }
                  X-Example: { schema: { type: string }, examples: { a: { $ref: "#/components/examples/A" } } }
                  X-Mapped:
                    schema:
                      type: object
                      properties: { kind: { type: string } }
                      discriminator: { propertyName: kind, mapping: { r: "#/components/schemas/Rate" } }
      responses:
        "200":
          description: done
          content:
            multipart/mixed:
              schema: { type: object }
              encoding:
                part: { headers: { X-Other: { $ref: "#/components/headers/Other" } } }
components:
  schemas:
    Rate: { type: integer }
  headers:
    Other: { schema: { type: string } }
  examples:
    A: { value: x }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		d := mustLoad(t, files("openapi.yaml", fmt.Sprintf(doc, version)), "openapi.yaml")
		headers := d.doc.Paths.Value("/upload").Post.RequestBody.Value.Content["multipart/form-data"].Encoding["file"].Headers
		if got := slices.Sorted(maps.Keys(headers)); !slices.Equal(got, []string{"X-Plain"}) {
			t.Errorf("%s: the headers kept are %v, want X-Plain", version, got)
		}
	}
	// A broken $ref elsewhere is still a finding.
	broken := strings.Replace(fmt.Sprintf(doc, "3.0.3"), `schema: { type: object, properties: { file:`, `schema: { $ref: "#/components/schemas/Nowhere", properties: { file:`, 1)
	if f := loadFindings(t, files("openapi.yaml", broken), "openapi.yaml"); f[0].Code != CodeDocumentInvalid {
		t.Errorf("findings = %+v", f)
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

// constNullRE finds const: null in YAML and JSON, and nothing that is no null.
func TestConstNullRE(t *testing.T) {
	for in, want := range map[string]bool{
		"const: null":         true,
		"  const: ~ # none":   true,
		"{ const: }":          true,
		"const:\n  - 1":       true, // a value on the next line costs only the lines
		"const: null\r\n":     true, // CRLF line ends
		"const:\r\n  - 1":     true,
		"const: ~\r":          true,
		`"const":null}`:       true,
		`'const' : NULL,`:     true,
		"const: nullable":     false,
		`const: "null"`:       false,
		"const: 1":            false,
		"constant: null":      false,
		"x-const: null":       true, // a key that ends in const costs only the lines
		"description: const:": true,
	} {
		if got := constNullRE.MatchString(in); got != want {
			t.Errorf("constNullRE on %q = %v, want %v", in, got, want)
		}
	}
}

// One load reports the findings of the compile of the bodies together with
// the others.
func TestLoadAllFindings(t *testing.T) {
	doc := fmt.Sprintf(minimal, "3.0.3") + `    Loop:
      allOf: [ { $ref: "#/components/schemas/Loop" } ]
`
	doc = strings.Replace(doc, "amount: { type: number }", "amount: { type: number }\n        loop: { $ref: '#/components/schemas/Loop' }\n        code: { type: string, pattern: '(?=x)' }", 1)
	findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
	if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:19 DOCUMENT_UNSUPPORTED", "openapi.yaml:20 DOCUMENT_UNSUPPORTED"}) {
		t.Errorf("findings = %v", got)
	}
}

// A cycle in a schema that a body and a parameter share is one finding.
func TestLoadCycleSharedWithBody(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		doc := fmt.Sprintf(minimal, version) + `    Loop:
      allOf: [ { $ref: "#/components/schemas/Loop" } ]
`
		doc = strings.Replace(doc, "amount: { type: number }", "amount: { type: number }\n        loop: { $ref: '#/components/schemas/Loop' }", 1)
		doc = strings.Replace(doc, "    post:\n", "    post:\n      parameters: [ { name: n, in: query, schema: { $ref: '#/components/schemas/Loop' } } ]\n", 1)
		findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
		if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:20 DOCUMENT_UNSUPPORTED"}) {
			t.Errorf("%s: findings = %v", version, got)
		}
	}
}

// The document is rewritten for the checks: no security, no format regex,
// servers as paths.
func TestLoadRewrites(t *testing.T) {
	d := mustLoad(t, files("openapi.yaml", `openapi: 3.0.3
info: { title: t, version: "1.0.0" }
security: [ { key: [] } ]
servers:
  - url: https://{region}.example.com/{version}/
    variables:
      region: { default: eu, enum: [eu, us, ap] }
      version: { default: v1, enum: [v1, v2] }
  - url: https://other.example.com/v1
  - url: api
  - url: "{base}"
    variables:
      base: { default: "https://example.com/r%C3%A4ume" }
  - url: //host/x/../y
  - url: /{stage}//{stage}
    variables:
      stage: { default: a, enum: [a, b] }
  - url: https://{zone}.example.com/{zone}
    variables:
      zone: { default: z1, enum: [z1, z2] }
paths:
  /a:
    servers:
      - url: /special/
    get:
      security: [ { key: [] } ]
      parameters:
        - { name: r, in: query, schema: { type: string, format: regex } }
      responses: { "204": { description: done } }
components:
  securitySchemes:
    key: { type: apiKey, in: header, name: X-Key }
`), "openapi.yaml")
	var servers []string
	for _, s := range d.doc.Servers {
		servers = append(servers, s.URL)
	}
	if want := []string{"/v1", "/v2", "/api", "/r%C3%A4ume", "/y", "/a//a", "/b//b", "/z1", "/z2"}; !slices.Equal(servers, want) {
		t.Errorf("servers = %v, want %v", servers, want)
	}
	item := d.doc.Paths.Value("/a")
	if len(item.Servers) != 1 || item.Servers[0].URL != "/special" {
		t.Errorf("servers of the path = %+v", item.Servers)
	}
	if d.doc.Security != nil || item.Get.Security != nil {
		t.Error("security is kept")
	}
	if f := item.Get.Parameters[0].Value.Schema.Value.Format; f != "" {
		t.Errorf("format = %q", f)
	}
}

// A server with too many paths is a finding, not a router of thousands of
// routes.
func TestLoadServerLimit(t *testing.T) {
	var enum []string
	for i := range 20 {
		enum = append(enum, fmt.Sprintf("v%d", i))
	}
	list := strings.Join(enum, ", ")
	doc := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "paths:", fmt.Sprintf(`servers:
  - url: /{a}/{b}
    variables:
      a: { default: v0, enum: [%s] }
      b: { default: v0, enum: [%s] }
paths:`, list, list), 1)
	findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
	if len(findings) != 1 || findings[0].Code != CodeDocumentUnsupported || findings[0].Line != 4 {
		t.Errorf("findings = %+v", findings)
	}
	if want := fmt.Sprintf("more than %d base paths", maxServerPaths); len(findings) > 0 && (!strings.Contains(findings[0].Message, want) || !strings.HasSuffix(findings[0].Message, ": give fewer servers or values.")) {
		t.Errorf("message %q", findings[0].Message)
	}
	// A variable of the host takes its default, so it adds no paths.
	doc = strings.Replace(doc, "url: /{a}/{b}", "url: https://{a}.example.com/{b}", 1)
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	if len(d.doc.Servers) != 20 {
		t.Errorf("%d servers, want 20", len(d.doc.Servers))
	}
	// The limit holds for all servers of a list together: of the document,
	// and of a path.
	servers := func(n, values int) string {
		var sb strings.Builder
		for i := range n {
			var enum []string
			for j := range values {
				enum = append(enum, fmt.Sprintf("v%d", j))
			}
			fmt.Fprintf(&sb, "  - { url: \"/s%d/{v}\", variables: { v: { default: v0, enum: [%s] } } }\n", i, strings.Join(enum, ", "))
		}
		return sb.String()
	}
	for _, c := range []struct {
		servers string
		line    int // of the finding, 0 for none
	}{
		{servers(5, 60), 8}, {servers(4, 64), 0}, {servers(1, 256), 0},
		{strings.Repeat("  - { url: /same }\n", 300), 0},
		{func() string {
			var sb strings.Builder
			for i := range 300 {
				fmt.Fprintf(&sb, "  - { url: /p%d }\n", i)
			}
			return sb.String()
		}(), 260},
	} {
		doc := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "paths:", "servers:\n"+c.servers+"paths:", 1)
		path := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "    post:", "    servers:\n"+strings.ReplaceAll(c.servers, "  - ", "      - ")+"    post:", 1)
		for i, data := range []string{doc, path} {
			var got, want []string
			if _, err := Load(files("openapi.yaml", data), "openapi.yaml"); err != nil {
				got = places(loadFindings(t, files("openapi.yaml", data), "openapi.yaml"))
			}
			if c.line > 0 {
				want = []string{fmt.Sprintf("openapi.yaml:%d DOCUMENT_UNSUPPORTED", c.line+2*i)}
			}
			if !slices.Equal(got, want) {
				t.Errorf("servers %.40s… (of a path: %v): findings %v, want %v", c.servers, i == 1, got, want)
			}
		}
	}
}

// route finds the operation of a request as the check does: by its decoded
// path in the form of the routes.
func route(t *testing.T, c *Checker, method, target string) (string, error) {
	t.Helper()
	u, err := url.ParseRequestURI(target)
	if err != nil {
		t.Fatal(err)
	}
	return lookupIn(c, method, u, routePath(u.Path))
}

// routeSent finds the operation of the path as sent.
func routeSent(t *testing.T, c *Checker, method, target string) (string, error) {
	t.Helper()
	u, err := url.ParseRequestURI(target)
	if err != nil {
		t.Fatal(err)
	}
	return lookupIn(c, method, u, canonicalPath(u.EscapedPath()))
}

func lookupIn(c *Checker, method string, u *url.URL, raw string) (string, error) {
	u.RawPath = raw
	r, _, err := c.router.FindRoute(&http.Request{Method: method, URL: u, Header: http.Header{}})
	if err != nil {
		return "", err
	}
	return r.Method + " " + c.documentPath(r.Path), nil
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
	if len(d.doc.Paths.Value("/invoices").Servers) != 1 {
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
  /a%2fb:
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
	// As sent, an encoded slash stays inside its segment.
	for target, want := range map[string]string{
		"/plain/a%2Fb":  "GET /plain/{id}",
		"/a%2Fb":        "GET /a%2fb",
		"/r%c3%a4ume/7": "GET /räume/{id}",
	} {
		if op, err := routeSent(t, c, http.MethodGet, target); err != nil || op != want {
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
		if got := routePath(in); got != want {
			t.Errorf("routePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalPath(t *testing.T) {
	for in, want := range map[string]string{
		"/räume":        "/r%C3%A4ume",
		"/r%c3%a4ume":   "/r%C3%A4ume",
		"/r%C3%A4ume":   "/r%C3%A4ume",
		"/a%2fb":        "/a%2Fb",
		"/%41%7e":       "/A~",
		"/100%":         "/100%25",
		"/%zz":          "/%25zz",
		"/a b?#":        "/a%20b%3F%23",
		"/(1)!*';=:@[]": "/(1)!*';=:@[]",
		"/%28":          "/(",
	} {
		if got := canonicalPath(in); got != want {
			t.Errorf("canonicalPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// Fixed paths win over paths with parameters, also for a method that only
// the path with parameters has, and a trailing slash is significant (spec
// 010, Finding the operation).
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
		{"GET", "/a/b/c", "GET /a/b/{y}", nil},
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

func TestIs(t *testing.T) {
	dir := files(
		"a.yaml", "openapi: 3.1.0\n",
		"b.json", `{"openapi": "3.0.3"}`,
		"c.yml", "swagger: \"2.0\"\n",
		"d.yaml", "components: {}\n",
		"e.yaml", "- openapi\n",
		"f.txt", "openapi: 3.1.0\n",
		"g.json", `{"x": "\ud83d\ude00", "openapi": "3.0.3"}`,
		"h.yaml", "openapi: [\n",
	)
	for name, want := range map[string]bool{"a.yaml": true, "b.json": true, "c.yml": false, "d.yaml": false, "e.yaml": false,
		"f.txt": false, "g.json": true, "h.yaml": false, "missing.yaml": false} {
		if got := Is(dir, name); got != want {
			t.Errorf("Is(%s) = %v", name, got)
		}
	}
}

func TestDocumentVersion(t *testing.T) {
	long := strings.Repeat("é", 200)
	doc := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), `version: "1.0.0"`, `version: "`+long+`"`, 1)
	d := mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	if v := d.Version(); len(v) > 256 || !strings.HasPrefix(long, v) || len(v) < 254 {
		t.Errorf("Version() = %d bytes", len(v))
	}
	if d.Bytes() <= int64(len(doc)) {
		t.Errorf("Bytes() = %d", d.Bytes())
	}
}

var _ = openapi3.T{}
