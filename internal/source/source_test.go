package source

import (
	"strings"
	"testing"
)

func TestParseDocumentsAndPositions(t *testing.T) {
	in := "apiVersion: gatewright.org/v1alpha1\n" +
		"kind: Group\n" +
		"metadata:\n" +
		"  name: billing\n" +
		"---\n" +
		"---\n" +
		"kind: Contract\n" +
		"spec:\n" +
		"  plan: gold\n" +
		"---\n"
	docs, problems := Parse("groups/billing.yaml", []byte(in))
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if len(docs) != 2 {
		t.Fatalf("got %d documents, want 2 (empty ones skipped)", len(docs))
	}
	name := docs[0].Root.Get("metadata").Get("name")
	if v, ok := name.Text(); !ok || v != "billing" || name.Line != 4 || name.Column != 9 || name.File != "groups/billing.yaml" {
		t.Errorf("metadata.name: %+v", name)
	}
	if docs[1].Line != 6 {
		t.Errorf("second document starts at line %d, want 6", docs[1].Line)
	}
	plan := docs[1].Root.Get("spec").Get("plan")
	if plan.Line != 9 || plan.Column != 9 {
		t.Errorf("plan at %d:%d, want 9:9", plan.Line, plan.Column)
	}
	if k, v := docs[0].Root.Entry("kind"); k == nil || k.Line != 2 || k.Column != 1 || v.Value != "Group" {
		t.Errorf("kind entry: %+v %+v", k, v)
	}
	if docs[0].Root.Get("missing") != nil || docs[0].Root.Get("kind").Get("x") != nil {
		t.Error("Get of a missing key or on a scalar returned a node")
	}
}

func TestParseScalars(t *testing.T) {
	docs, _ := Parse("f", []byte("d: 2027-12-31\nn: 8\nb: true\nz: ~\ns: off\n"))
	root := docs[0].Root
	for key, tag := range map[string]string{"d": "!!timestamp", "n": "!!int", "b": "!!bool", "z": "!!null", "s": "!!str"} {
		if got := root.Get(key).Tag; got != tag {
			t.Errorf("%s: tag %s, want %s", key, got, tag)
		}
	}
	if _, ok := root.Get("n").Text(); ok {
		t.Error("an integer is not text")
	}
	if v := root.Get("d").Value; v != "2027-12-31" {
		t.Errorf("date text %q", v)
	}
}

func TestParseEmptyInputs(t *testing.T) {
	for _, in := range []string{"", "# a comment\n", "---\n", "---\n---\n"} {
		docs, problems := Parse("f", []byte(in))
		if len(docs) != 0 || len(problems) != 0 {
			t.Errorf("%q: %d documents, problems %v; want none", in, len(docs), problems)
		}
	}
}

func TestParseProblems(t *testing.T) {
	tests := []struct {
		name, in string
		line     int
		column   int
		message  string
	}{
		{name: "syntax error", in: "a: b: c\n", line: 1, column: 5, message: "the file is not valid YAML"},
		{name: "unknown anchor", in: "a: *x\n", line: 1, column: 4, message: "the file is not valid YAML"},
		{name: "duplicate key", in: "a: 1\nb: 2\na: 3\n", line: 3, column: 1, message: "duplicate key; the first is at line 1, column 1"},
		{name: "non-scalar key", in: "? [a]\n: 1\n", line: 1, column: 3, message: "a map key must be a scalar"},
		{name: "anchor", in: "a: &x 1\n", line: 1, column: 4, message: "anchors are not allowed"},
		{name: "merge key", in: "<<: {a: 1}\n", line: 1, column: 1, message: "merge keys are not allowed"},
		{name: "explicit tag", in: "a: !!str 5\n", line: 1, column: 4, message: "explicit tags are not allowed"},
		{name: "custom tag", in: "a: !x 5\n", line: 1, column: 4, message: "explicit tags are not allowed"},
		{name: "non-specific tag", in: "a: ! 5\n", line: 1, column: 4, message: "explicit tags are not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, problems := Parse("f", []byte(tt.in))
			if len(problems) == 0 {
				t.Fatal("no problem")
			}
			p := problems[0]
			if p.Line != tt.line || p.Column != tt.column || p.Message != tt.message {
				t.Errorf("got %+v, want %d:%d %q", p, tt.line, tt.column, tt.message)
			}
		})
	}
}

// Anchors, aliases, explicit tags and merge keys are valid YAML, which a data
// file may use; a duplicate or non-scalar key is not.
func TestParseValidProblems(t *testing.T) {
	for in, valid := range map[string]bool{
		"a: &x 1\nb: *x\n":            true,
		"a: !!str 5\n":                true,
		"a: &x {k: 1}\nb: {<<: *x}\n": true,
		"a: 1\na: 2\n":                false,
		"? [a]\n: 1\n":                false,
	} {
		_, problems := Parse("f", []byte(in))
		if len(problems) == 0 {
			t.Errorf("%q: no problem", in)
		}
		for _, p := range problems {
			if p.Valid != valid {
				t.Errorf("%q: %+v, want Valid %v", in, p, valid)
			}
		}
	}
}

func TestParseAliasIsReportedNotFollowed(t *testing.T) {
	_, problems := Parse("f", []byte("a: &x {k: 1}\nb: *x\n"))
	var messages []string
	for _, p := range problems {
		messages = append(messages, p.Message)
	}
	if got := strings.Join(messages, "; "); got != "anchors are not allowed; aliases are not allowed" {
		t.Errorf("got %q", got)
	}
}

// An alias keeps the node it refers to, for the readers of data files.
func TestParseAliasKeepsItsTarget(t *testing.T) {
	docs, _ := Parse("f", []byte("a: &x {k: 1}\nb: *x\nc: &y [*y]\n"))
	root := docs[0].Root
	if b := root.Get("b"); b.Tag != "!!null" || b.Alias != root.Get("a") {
		t.Errorf("b = %+v, want a !!null alias of a", b)
	}
	if c := root.Get("c"); c.Content[0].Alias != c {
		t.Errorf("the alias in c does not refer to c")
	}
	if root.Get("a").Alias != nil {
		t.Errorf("a is no alias")
	}
}

// Text and Plain read an alias of a scalar as that scalar, and an alias of a
// map or a list as empty. Entry compares keys as written, because the load
// stage tells a resource from a data file by its keys.
func TestAliasOfAScalarReadsAsTheScalar(t *testing.T) {
	docs, _ := Parse("f", []byte("k: &k ref\ns: &s vault@1\nm: &m {a: 1}\nr: *s\nn: *m\nx: {*k: 1}\n"))
	root := docs[0].Root
	if s, ok := root.Get("r").Text(); !ok || s != "vault@1" {
		t.Errorf("Text of r = %q, %v", s, ok)
	}
	if _, ok := root.Get("n").Text(); ok {
		t.Errorf("an alias of a map has a text")
	}
	if root.Get("x").Get("ref") != nil {
		t.Errorf("Entry finds a key through an alias")
	}
	v, _ := root.Plain()
	m := v.(map[string]any)
	if m["r"] != "vault@1" || m["n"] != nil || m["x"].(map[string]any)["ref"] == nil {
		t.Errorf("Plain = %v", m)
	}
}

func TestParseDoesNotQuoteTheContentOfSyntaxErrors(t *testing.T) {
	_, problems := Parse("f", []byte("password: \"secret\n"))
	for _, p := range problems {
		if strings.Contains(p.Message, "secret") {
			t.Errorf("message %q quotes the content", p.Message)
		}
	}
}

// An explicit null is a document, which the schema stage reports.
func TestParseExplicitNullIsADocument(t *testing.T) {
	for _, in := range []string{"~\n", "null\n", "a: 1\n---\nnull\n"} {
		docs, _ := Parse("f", []byte(in))
		if n := len(docs); n == 0 || docs[n-1].Root.Kind != Scalar || docs[n-1].Root.Tag != "!!null" {
			t.Errorf("%q: %d documents, want the null one", in, n)
		}
	}
}

func TestParseKeyProblemsAreReportedOnce(t *testing.T) {
	_, problems := Parse("f", []byte("? [a]\n: 1\n\"\": 2\n"))
	if len(problems) != 1 || problems[0].Message != "a map key must be a scalar" {
		t.Errorf("non-scalar key then empty key: %v; want only the non-scalar key", problems)
	}
	_, problems = Parse("f", []byte("a: &n x\n*n : 1\n"))
	var messages []string
	for _, p := range problems {
		messages = append(messages, p.Message)
	}
	if got := strings.Join(messages, "; "); got != "anchors are not allowed; aliases are not allowed" {
		t.Errorf("alias as a key: got %q", got)
	}
}

func TestTextAcceptsDates(t *testing.T) {
	docs, _ := Parse("f", []byte("name: 2027-01-01\n"))
	if v, ok := docs[0].Root.Get("name").Text(); !ok || v != "2027-01-01" {
		t.Errorf("got %q, %v", v, ok)
	}
}
