package oasload

import (
	"context"
	"encoding/json"
	"fmt"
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

func mustBodies(t testing.TB, doc *openapi3.T) *Bodies {
	t.Helper()
	b, findings, err := NewBodies(doc, 0)
	if err != nil || len(findings) > 0 {
		t.Fatalf("NewBodies: %v %+v", err, findings)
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
		took := timed(func() { _, findings, err = NewBodies(loadDoc(t, []byte(sb.String())), 0) })
		if b := bar(time.Second); took.over(b) {
			t.Errorf("%s: NewBodies took %v, %v", version, took, b)
		}
		if err != nil || len(findings) != 1 || findings[0].Code != CodeDocumentUnsupported || !strings.Contains(findings[0].Message, "readOnly") {
			t.Errorf("%s: %v, %+v", version, err, findings)
		}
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
		if got := ValidateByte(s) == nil; got != ok {
			t.Errorf("byte %q = %v, want %v", s, got, ok)
		}
	}
	if ValidateByte(5) != nil {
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

// loadWithOrigin loads a document with the lines of its schemas. It does not
// validate it: doc.Validate refuses some patterns that Go cannot compile,
// and Load turns those into findings before NewBodies runs.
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
			b, findings, err := NewBodies(loadWithOrigin(t, head+c.schemas), 0)
			if err != nil || b != nil {
				t.Fatalf("NewBodies = %v, %v; want findings", b, err)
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
