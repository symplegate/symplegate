package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
)

var example = []finding.Finding{{
	Code:     "CONTRACT_PLAN",
	Severity: finding.Error,
	Position: finding.Position{File: "groups/billing/contracts/sales/orders/orders-app.invoices.yaml", Line: 6, Column: 9},
	Message:  `plan "platinum" does not exist in api invoices`,
}}

// files5 are the five files of the examples of spec 001, section Output.
var files5 = []string{"a.yaml", "b.yaml", "c.yaml", "d.yaml", "groups/billing/contracts/sales/orders/orders-app.invoices.yaml"}

// The examples of spec 001, section Output.
func TestWriteTextMatchesTheSpec(t *testing.T) {
	var b bytes.Buffer
	if err := WriteText(&b, example, NewSummary(example, files5, nil)); err != nil {
		t.Fatal(err)
	}
	want := `groups/billing/contracts/sales/orders/orders-app.invoices.yaml:6:9: error CONTRACT_PLAN plan "platinum" does not exist in api invoices
1 error, 0 warnings in 5 files
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestWriteJSONMatchesTheSpec(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSON(&b, example, NewSummary(example, files5, nil)); err != nil {
		t.Fatal(err)
	}
	want := `{
  "findings": [
    {
      "code": "CONTRACT_PLAN",
      "severity": "error",
      "file": "groups/billing/contracts/sales/orders/orders-app.invoices.yaml",
      "line": 6,
      "column": 9,
      "message": "plan \"platinum\" does not exist in api invoices"
    }
  ],
  "summary": {
    "errors": 1,
    "warnings": 0,
    "files": 5
  }
}
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestWriteJSONWithoutFindings(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSON(&b, nil, Summary{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"findings": [],`) {
		t.Errorf("got %s, want an empty findings list", b.String())
	}
}

func TestSummaryCountsNoInfoAndUsesTheSingular(t *testing.T) {
	fs := []finding.Finding{
		{Code: "A", Severity: finding.Warning, Position: finding.Position{File: "f", Line: 1, Column: 1}, Message: "w"},
		{Code: "B", Severity: finding.Info, Position: finding.Position{File: "f", Line: 2, Column: 1}, Message: "i"},
	}
	var b bytes.Buffer
	if err := WriteText(&b, fs, NewSummary(fs, []string{"f"}, nil)); err != nil {
		t.Fatal(err)
	}
	want := "f:1:1: warning A w\nf:2:1: info B i\n0 errors, 1 warning in 1 file\n"
	if b.String() != want {
		t.Errorf("got\n%q\nwant\n%q", b.String(), want)
	}
}

// A finding is one line, whatever the names in it hold.
func TestWriteTextKeepsAFindingOnOneLine(t *testing.T) {
	fs := []finding.Finding{{Code: "SCHEMA", Severity: finding.Error, Position: finding.Position{File: "a\n\xff.yaml", Line: 1, Column: 1}, Message: "x\r\ny\t\x1b[31m\u0085\u2028 ü \\n: unknown field"}}
	var b bytes.Buffer
	if err := WriteText(&b, fs, NewSummary(fs, []string{"a"}, &Scope{Files: []string{"a\n\xff.yaml"}, AllEnvironments: true})); err != nil {
		t.Fatal(err)
	}
	want := `a\n` + "\xff" + `.yaml:1:1: error SCHEMA x\r\ny\t\x1b[31m\u0085\u2028 ü \n: unknown field` + "\n1 error, 0 warnings in 1 file (scope: files a" + `\n` + "\xff.yaml; environments: all)\n"
	if b.String() != want {
		t.Errorf("got\n%q\nwant\n%q", b.String(), want)
	}
}

// encoding/json escapes <, > and & by default, which would print <stdin> as
// \u003cstdin\u003e; WriteJSON turns that off.
func TestJSONEscaping(t *testing.T) {
	plain, err := json.Marshal("<stdin>")
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != `"\u003cstdin\u003e"` {
		t.Errorf("json.Marshal(%q) = %s; the default escaping changed", "<stdin>", plain)
	}
	fs := []finding.Finding{{Code: "A", Severity: finding.Error, Position: finding.Position{File: "<stdin>", Line: 1, Column: 1}, Message: "a & b"}}
	var b bytes.Buffer
	if err := WriteJSON(&b, fs, Summary{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"file": "<stdin>"`) || !strings.Contains(b.String(), `"message": "a & b"`) {
		t.Errorf("got %s, want <stdin> and & unescaped", b.String())
	}
}

// The parenthesis of the summary line (spec 001, Output).
func TestScopeInTheSummary(t *testing.T) {
	for _, tt := range []struct {
		name  string
		scope Scope
		want  string
	}{
		{"example of the spec", Scope{Groups: []string{"sales/orders", "billing"}, Environments: []string{"prod"}}, "(scope: groups billing, sales/orders; environments: prod)"},
		{"groups sorted once", Scope{Groups: []string{"b", "a", "b"}, AllEnvironments: true}, "(scope: groups a, b; environments: all)"},
		{"files in the order given, once", Scope{Files: []string{"z.yaml", "<stdin>", "z.yaml"}, AllEnvironments: true}, "(scope: files z.yaml, <stdin>; environments: all)"},
		{"every part", Scope{Groups: []string{"g"}, Files: []string{"f.yaml"}, Changed: true, Environments: []string{"prod", "test"}}, "(scope: groups g, files f.yaml, changed files; environments: prod, test)"},
		{"only --env", Scope{Environments: []string{"test"}}, "(scope: all; environments: test)"},
		{"nothing checked", Scope{Files: []string{"d.yaml"}}, "(scope: files d.yaml; environments: none)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := WriteText(&b, nil, NewSummary(nil, files5, &tt.scope)); err != nil {
				t.Fatal(err)
			}
			if want := "0 errors, 0 warnings in 5 files " + tt.want + "\n"; b.String() != want {
				t.Errorf("got %q, want %q", b.String(), want)
			}
		})
	}
}

// gwr workload render names the overrides that it merged, in their order,
// in the text and in JSON (spec 011, Overview).
func TestOverridesInTheSummary(t *testing.T) {
	s := NewSummary(nil, files5, nil)
	s.Rendered = &Rendered{Gateway: "main", Bundle: "finance", Environment: "prod", Overrides: []string{"main.prod.yaml", "main.finance.yaml"}}
	var text, js bytes.Buffer
	if err := WriteText(&text, nil, s); err != nil {
		t.Fatal(err)
	}
	if want := "0 errors, 0 warnings in 5 files (gateway: main; bundle: finance; environment: prod; overrides: main.prod.yaml, main.finance.yaml)\n"; text.String() != want {
		t.Errorf("got %q, want %q", text.String(), want)
	}
	if err := WriteJSON(&js, nil, s); err != nil {
		t.Fatal(err)
	}
	want := `  "summary": {
    "errors": 0,
    "warnings": 0,
    "files": 5
  },
  "overrides": [
    "main.prod.yaml",
    "main.finance.yaml"
  ]
}
`
	if !strings.HasSuffix(js.String(), want) {
		t.Errorf("got\n%s\nwant it to end with\n%s", js.String(), want)
	}
	s.Rendered.Overrides = nil
	js.Reset()
	if err := WriteJSON(&js, nil, s); err != nil || strings.Contains(js.String(), "overrides") {
		t.Errorf("without overrides: %s, %v", js.String(), err)
	}
}

// The JUnit form of spec 001, Output: a testcase per counted file and per
// other file with a finding, in path order; a failure per error; warnings
// and info in system-out; values escaped.
func TestWriteJUnit(t *testing.T) {
	fs := []finding.Finding{
		{Code: "FILE_UNUSED", Severity: finding.Warning, Position: finding.Position{File: "groups/billing/files/x.yaml", Line: 1, Column: 1}, Message: "no resource names this file"},
		{Code: "CONTRACT_PLAN", Severity: finding.Error, Position: finding.Position{File: "groups/billing/contracts/x.yaml", Line: 6, Column: 9}, Message: `plan "platinum" & <more>`},
		{Code: "CONTRACT_EXPIRED", Severity: finding.Warning, Position: finding.Position{File: "groups/billing/contracts/x.yaml", Line: 7, Column: 3}, Message: "expired\ttab"},
		{Code: "SCOPE_UNCHECKED", Severity: finding.Info, Position: finding.Position{File: "groups/billing/contracts/x.yaml", Line: 8, Column: 1}, Message: "line\nfeed \x01"},
		{Code: "LOAD_YAML", Severity: finding.Error, Position: finding.Position{File: "<stdin>", Line: 1, Column: 14}, Message: "did not find expected node content"},
	}
	files := []string{"<stdin>", "groups/billing/contracts/x.yaml", "groups/billing/group.yaml"}
	var b bytes.Buffer
	if err := WriteJUnit(&b, "gwr validate", finding.Sort(fs), NewSummary(fs, files, nil)); err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="gwr validate" tests="4" failures="2">
  <testcase name="&lt;stdin&gt;" classname="gwr validate">
    <failure type="LOAD_YAML" message="1:14: did not find expected node content"/>
  </testcase>
  <testcase name="groups/billing/contracts/x.yaml" classname="gwr validate">
    <failure type="CONTRACT_PLAN" message="6:9: plan &#34;platinum&#34; &amp; &lt;more&gt;"/>
    <system-out>7:3: warning CONTRACT_EXPIRED expired&#x9;tab
8:1: info SCOPE_UNCHECKED line&#xA;feed ` + "\uFFFD" + `</system-out>
  </testcase>
  <testcase name="groups/billing/files/x.yaml" classname="gwr validate">
    <system-out>1:1: warning FILE_UNUSED no resource names this file</system-out>
  </testcase>
  <testcase name="groups/billing/group.yaml" classname="gwr validate"/>
</testsuite>
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	if err := WriteJUnit(&b, "gwr render", nil, Summary{}); err != nil {
		t.Fatal(err)
	}
	if want := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<testsuite name=\"gwr render\" tests=\"0\" failures=\"0\"/>\n"; b.String() != want {
		t.Errorf("no files: got %q, want %q", b.String(), want)
	}
}

// Every value of the JUnit document is escaped as spec 001 decides (Output,
// JUnit): a carriage return is a character reference, in an attribute and in
// system-out, and U+0000, U+FFFE, U+FFFF and each byte that is not UTF-8
// become U+FFFD.
func TestWriteJUnitEscapesEveryValue(t *testing.T) {
	file := "a\xffb\xed\xa0\x80.yaml"
	fs := []finding.Finding{
		{Code: "LOAD_YAML", Severity: finding.Error, Position: finding.Position{File: file, Line: 1, Column: 1}, Message: "carriage\rreturn"},
		{Code: "FILE_UNUSED", Severity: finding.Warning, Position: finding.Position{File: file, Line: 2, Column: 1}, Message: "nul\x00 fffe\uFFFE ffff\uFFFF cr\r"},
	}
	var b bytes.Buffer
	if err := WriteJUnit(&b, "gwr render", finding.Sort(fs), NewSummary(fs, nil, nil)); err != nil {
		t.Fatal(err)
	}
	r := "\uFFFD"
	want := `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="gwr render" tests="1" failures="1">
  <testcase name="a` + r + `b` + r + r + r + `.yaml" classname="gwr render">
    <failure type="LOAD_YAML" message="1:1: carriage&#xD;return"/>
    <system-out>2:1: warning FILE_UNUSED nul` + r + ` fffe` + r + ` ffff` + r + ` cr&#xD;</system-out>
  </testcase>
</testsuite>
`
	if b.String() != want {
		t.Errorf("got\n%q\nwant\n%q", b.String(), want)
	}
}
