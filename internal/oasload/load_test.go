package oasload

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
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

// allOfLevel is a level of diamondDoc whose allOf names the next level
// twice.
const allOfLevel = `{ allOf: [ { $ref: "#/components/schemas/L%[2]d" }, { $ref: "#/components/schemas/L%[2]d" } ] }`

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
				!strings.Contains(f.Message, "a file that the bundle does not carry") {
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
  - url: /{stage}/x/{stage}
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
	if want := []string{"/v1", "/v2", "/api", "/r%C3%A4ume", "/y", "/a/x/a", "/b/x/b", "/z1", "/z2"}; !slices.Equal(servers, want) {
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

// The router of kin-openapi takes a run of 50 hyphens or underscores in a
// base path for a brace, and the text before the first :// of a server URL
// for its scheme. The public listener merges // into /, so no request has
// an empty segment, also not after a scheme, and the check looks up the
// decoded path, so none has %2F. Such a server is unsupported, at the
// server (spec 010, DOCUMENT_UNSUPPORTED).
func TestLoadServerMisread(t *testing.T) {
	const (
		run    = "which the router of kin-openapi takes for a brace: shorten the run."
		scheme = "the router of kin-openapi takes the text before it for the scheme, so it routes no request there: remove the ://."
		empty  = "so no request reaches it: remove the empty segment."
		slash  = "so no request reaches it: write the path as the client sends it, decoded."
		loads  = ""
		prefix = "https://api.example.com/{basePath}"
	)
	dashes, underscores := strings.Repeat("-", braceRunLength), strings.Repeat("_", braceRunLength)
	for _, c := range []struct {
		url, variables string
		want           string // the end of the message, loads for none
	}{
		{"/a" + dashes + "b", "", run},
		{"/a" + underscores, "", run},
		{"/" + dashes + "x" + underscores, "", run},
		{"https://example.com/v1/" + dashes + dashes, "", run},
		{"/a%2D" + dashes[1:], "", run},
		{"/a" + dashes[1:] + "x" + underscores[1:], "", loads},
		{"https://" + dashes + ".example.com/v1", "", loads},
		{"https://example.com//api:v1/x", "", empty},
		{"https://example.com//v1", "", empty},
		{"https://example.com//a%20b/v1", "", empty},
		{"https://example.com//[x/v1", "", empty},
		{"https://example.com///v1", "", empty},
		{"/%2Fapi:x/v1", "", slash},
		{"/%2fv1", "", slash},
		{"/proxy/http://backend/v1", "", scheme},
		{"https://example.com/proxy/http://backend/v1", "", empty},
		{"/a://b", "", scheme},
		{"/a%3A//b", "", empty},
		{"/a:%2F/b", "", slash},
		{prefix, "{ basePath: { default: /v2 } }", empty},
		{prefix, "{ basePath: { default: v2, enum: [v2, /v3] } }", empty},
		{"https://{host}#", "{ host: { default: \"//a:b\" } }", empty},
		{"https://{host}/v1", "{ host: { default: \"/a:b\" } }", loads},
		{"//cdn.example.com/v1", "", loads},
		{"https://example.com/a//b", "", empty},
		{prefix + "/b", "{ basePath: { default: v2, enum: [v2, \"v3/\"] } }", empty},
		{"https://example.com/a//", "", loads},
		{"https://example.com//", "", loads},
		{"https://example.com/a:b/v1", "", loads},
		{"/a%7Bb%7D", "", loads},
		{prefix, "{ basePath: { default: v2 } }", loads},
	} {
		server := fmt.Sprintf("url: %q", c.url)
		if c.variables != "" {
			server += ", variables: " + c.variables
		}
		doc := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "paths:", fmt.Sprintf("servers:\n  - { %s }\npaths:", server), 1)
		path := strings.Replace(fmt.Sprintf(minimal, "3.0.3"), "    post:", fmt.Sprintf("    servers:\n      - { %s }\n    post:", server), 1)
		for i, data := range []string{doc, path} {
			_, err := Load(files("openapi.yaml", data), "openapi.yaml")
			if c.want == loads {
				if err != nil {
					t.Errorf("server %q %s (of a path: %v): %v", c.url, c.variables, i == 1, err)
				}
				continue
			}
			findings := loadFindings(t, files("openapi.yaml", data), "openapi.yaml")
			if want := []string{fmt.Sprintf("openapi.yaml:%d DOCUMENT_UNSUPPORTED", 4+2*i)}; !slices.Equal(places(findings), want) {
				t.Errorf("server %q %s (of a path: %v): findings %v, want %v", c.url, c.variables, i == 1, places(findings), want)
			} else if m := findings[0].Message; !strings.HasSuffix(m, c.want) || strings.Count(m, ". ") > 0 {
				t.Errorf("server %q %s: message %q", c.url, c.variables, m)
			}
		}
	}
}

// No request reaches a path or a base path that holds %2F, or a segment .
// or .., also where a dot is written %2E: the check looks a request up by
// its decoded path and refuses such a segment there. Such a path is
// unsupported at its line, such a base path at the server that gives it
// (spec 010, DOCUMENT_UNSUPPORTED). A dot written %2E in another segment,
// a segment such as ..;v, which a request reaches with %3B, and the name of
// a template variable load. So do . and .. written plainly in a server URL,
// which resolves them.
func TestLoadUnreachable(t *testing.T) {
	const (
		slash = "%2F, and the check looks up the decoded path of a request, so no request reaches it: write the path as the client sends it, decoded."
		loads = ""
	)
	dot := func(s string) string {
		return "the segment " + Quote(s) + ", and the check refuses such a segment in a request, so no request reaches it: write the path as the client sends it, with its dot segments resolved."
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			path, want string // want is the message after "holds ", loads for none
		}{
			{"/a%2Fb/{id}", slash},
			{"/a%2fb", slash},
			{"/files/{name}%2F{ext}", slash},
			{"/a/%2E%2E%2Fb", slash},
			{"/a/./b", dot(".")},
			{"/a/../b", dot("..")},
			{"/a/%2E%2E/b", dot("..")},
			{"/a/%2e/b", dot(".")},
			{"/a/.%2e/{id}", dot("..")},
			{"/a/.", dot(".")},
			{"/..", dot("..")},
			{"/{id}/..", dot("..")},
			{"/files/a%2Ejson", loads},
			{"/a/.%2E.", loads},
			{"/a/..b/b.", loads},
			{"/.well-known/x", loads},
			{"/a/..;v/b", loads},
			{"/a/.;v/b", loads},
			{"/a/{x%2Fy}", loads},
			{"/a%252Fb", loads},
		} {
			var params []string
			for _, m := range VariableRE.FindAllStringSubmatch(c.path, -1) {
				params = append(params, fmt.Sprintf("{ name: %q, in: path, required: true, schema: { type: string } }", m[1]))
			}
			doc := fmt.Sprintf("openapi: %s\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  %q:\n    get:\n      parameters: [%s]\n      responses: { \"204\": { description: done } }\n", version, c.path, strings.Join(params, ", "))
			if c.want == loads {
				mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
				continue
			}
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:4 DOCUMENT_UNSUPPORTED"}) {
				t.Errorf("%s %s: findings %v", version, c.path, got)
			} else if m, want := findings[0].Message, "The path "+Quote(c.path)+" holds "+c.want; m != want {
				t.Errorf("%s %s: message %q, want %q", version, c.path, m, want)
			}
		}
		for _, c := range []struct {
			url, variables, base, want string // want as above
		}{
			{"/a%2Fb", "", "/a%2Fb", slash},
			{"https://example.com/a%2fb/v1", "", "/a%2Fb/v1", slash},
			{"/a/%2E%2E/v1", "", "/a/../v1", dot("..")},
			{"https://example.com/a/%2e/v1", "", "/a/./v1", dot(".")},
			{"/v1/%2E", "", "/v1/.", dot(".")},
			{"/{v}", `{ v: { default: v1, enum: [v1, "a%2Fb"] } }`, "/a%2Fb", slash},
			{"/{v}/x", `{ v: { default: "%2E%2E" } }`, "/../x", dot("..")},
			{"/a/../v1", "", "", loads},
			{"https://example.com/a/./v1", "", "", loads},
			{"../v1", "", "", loads},
			{"/{v}/x", `{ v: { default: ".." } }`, "", loads},
			{"/v1%2Ejson", "", "", loads},
			{"/v1/..;x", "", "", loads},
			{"/a%252Fb", "", "", loads},
		} {
			server := fmt.Sprintf("url: %q", c.url)
			if c.variables != "" {
				server += ", variables: " + c.variables
			}
			doc := strings.Replace(fmt.Sprintf(minimal, version), "paths:", fmt.Sprintf("servers:\n  - { %s }\npaths:", server), 1)
			path := strings.Replace(fmt.Sprintf(minimal, version), "    post:", fmt.Sprintf("    servers:\n      - { %s }\n    post:", server), 1)
			for i, data := range []string{doc, path} {
				if c.want == loads {
					mustLoad(t, files("openapi.yaml", data), "openapi.yaml")
					continue
				}
				findings := loadFindings(t, files("openapi.yaml", data), "openapi.yaml")
				if want := []string{fmt.Sprintf("openapi.yaml:%d DOCUMENT_UNSUPPORTED", 4+2*i)}; !slices.Equal(places(findings), want) {
					t.Errorf("%s server %q %s (of a path: %v): findings %v, want %v", version, c.url, c.variables, i == 1, places(findings), want)
				} else if m := findings[0].Message; !strings.Contains(m, " gives the base path "+Quote(c.base)+", which holds "+c.want) {
					t.Errorf("%s server %q %s: message %q", version, c.url, c.variables, m)
				}
			}
		}
	}
}

// A template variable that the library and the router read differently
// makes the document invalid, at the line of its path (spec 010,
// API_DOCUMENT_INVALID): a colon, which Spring, Jakarta REST and ASP.NET
// Core read as the start of a pattern or a constraint, a brace inside the
// variable, and a final asterisk, which the library drops from the name of
// the parameter.
func TestLoadMisreadVariables(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			path, param string
			colon       bool // the message names the colon
		}{
			{"/orders/{id:[0-9]+}", "id", true},
			{"/orders/{id:(}", "id", true},
			{"/orders/{id:}", "id", true},
			{"/orders/{id:(a)}", "id", true},
			{"/orders/{id:[0-9]+}/items/{item}", "id", true},
			{"/files/{path*}", "path", false},
			{"/files/{path:.*}", "path", true},
			{"/orders/{a{id}b}", "a{id", false},
			{"/orders/{a/{id}", "a/{id", false},
		} {
			params := fmt.Sprintf("{ name: %q, in: path, required: true, schema: { type: string } }", c.param)
			if strings.Contains(c.path, "{item}") {
				params += ", { name: item, in: path, required: true, schema: { type: string } }"
			}
			doc := fmt.Sprintf("openapi: %s\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  %q:\n    get:\n      parameters: [%s]\n      responses: { \"204\": { description: done } }\n", version, c.path, params)
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:4 API_DOCUMENT_INVALID"}) {
				t.Errorf("%s %s: findings %v", version, c.path, got)
				continue
			}
			if m := findings[0].Message; strings.Contains(m, "colon") != c.colon || !strings.HasPrefix(m, "The path "+Quote(c.path)) || strings.Count(m, ". ") > 0 {
				t.Errorf("%s %s: message %q", version, c.path, m)
			}
		}
	}
	// Braces that both read alike load: a closing brace after a variable,
	// and braces that open no variable, which the routes write encoded.
	for path, params := range map[string]string{
		"/orders/{id}}": "[{ name: id, in: path, required: true, schema: { type: string } }]",
		"/orders/{":     "[]",
		"/orders/}":     "[]",
		"/orders/{id":   "[]",
		"/{a*b}":        "[{ name: \"a*b\", in: path, required: true, schema: { type: string } }]",
	} {
		doc := fmt.Sprintf("openapi: 3.0.3\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  %q:\n    get:\n      parameters: %s\n      responses: { \"204\": { description: done } }\n", path, params)
		mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
	}
}

func TestMisreadVariable(t *testing.T) {
	for p, want := range map[string]struct {
		variable string
		colon    bool
	}{
		"/orders/{id}":           {},
		"/orders/{id}/{x}":       {},
		"/a/{x}}":                {},
		"/a/{x":                  {},
		"/a/{x{y":                {},
		"/a/}{x}":                {},
		"/{a*b}":                 {},
		"/a/{x:[0-9]+}":          {"{x:[0-9]+}", true},
		"/a/{x}/{y:z}":           {"{y:z}", true},
		"/a/{x*}":                {"{x*}", false},
		"/a/{x{y}z}":             {"{x{y}", false},
		"/a/{x{y:z}}":            {"{x{y:z}", false},
		"/a/{:}":                 {"{:}", true},
		"/a/{x*}/{y:z}":          {"{x*}", false},
		"/a/{y:z}/{x*}":          {"{y:z}", true},
		"/r%C3%A4ume/{id:[a-z]}": {"{id:[a-z]}", true},
	} {
		if v, colon := misreadVariable(p); v != want.variable || colon != want.colon {
			t.Errorf("misreadVariable(%q) = %q, %v; want %q, %v", p, v, colon, want.variable, want.colon)
		}
	}
}

// A path that names a template variable twice is invalid, at the line of
// the path: OpenAPI 3.2 forbids it, and the router keeps only the last
// value, so the check would leave the first out (spec 010,
// API_DOCUMENT_INVALID).
func TestLoadRepeatedVariable(t *testing.T) {
	param := func(name string) string {
		return fmt.Sprintf("{ name: %s, in: path, required: true, schema: { type: integer } }", name)
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			path, params, variable string
		}{
			{"/a/{id}/{id}", param("id"), "{id}"},
			{"/a/{id}-{id}", param("id"), "{id}"},
			{"/a/{x}/{id}/b/{id}", param("x") + ", " + param("id"), "{id}"},
			{"/a/{id}/{ID}", param("id") + ", " + param("ID"), ""},
			{"/a/{id}/{x}", param("id") + ", " + param("x"), ""},
		} {
			doc := fmt.Sprintf("openapi: %s\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  %q:\n    get:\n      parameters: [%s]\n      responses: { \"204\": { description: done } }\n", version, c.path, c.params)
			if c.variable == "" {
				mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
				continue
			}
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:4 API_DOCUMENT_INVALID"}) {
				t.Errorf("%s %s: findings %v", version, c.path, got)
			} else if m := findings[0].Message; !strings.HasPrefix(m, "The path "+Quote(c.path)+" names the template variable "+Quote(c.variable)+" twice") || strings.Count(m, ". ") > 0 {
				t.Errorf("%s %s: message %q", version, c.path, m)
			}
		}
	}
}

// A template variable without a name makes the document invalid, at the
// line of its path, also in a path without operations, which kin-openapi
// accepts: no parameter can name it (spec 010, API_DOCUMENT_INVALID). In a
// path with operations kin-openapi refuses it itself.
func TestLoadEmptyVariable(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			path, item string
		}{
			{"/{}", "{}"},
			{"/{}", ""},
			{"/a/{}x", "{ parameters: [] }"},
			{"/a{}b", "{ summary: s }"},
			{"/a/{}/{}", "{}"},
			{"/a/{x}/{}", "{}"},
			{"/a/}{}", "{}"},
		} {
			doc := fmt.Sprintf("openapi: %s\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  %q: %s\n", version, c.path, c.item)
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			want := "The path " + Quote(c.path) + " holds a template variable without a name, which no parameter can name: name the variable."
			if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:4 API_DOCUMENT_INVALID"}) {
				t.Errorf("%s %s: findings %v", version, c.path, got)
			} else if m := findings[0].Message; m != want {
				t.Errorf("%s %s: message %q, want %q", version, c.path, m, want)
			}
		}
	}
	doc := "openapi: 3.1.0\ninfo: { title: t, version: \"1.0.0\" }\npaths:\n  /{}:\n    get: { responses: { \"204\": { description: done } } }\n"
	findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
	if got := places(findings); !slices.Equal(got, []string{"openapi.yaml:4 API_DOCUMENT_INVALID"}) || !strings.HasPrefix(findings[0].Message, "The document is not valid OpenAPI") {
		t.Errorf("with an operation: findings %v", findings)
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
		if got := CanonicalPath(in); got != want {
			t.Errorf("canonicalPath(%q) = %q, want %q", in, got, want)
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
