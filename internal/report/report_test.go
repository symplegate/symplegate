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

// The examples of spec 001, section Output.
func TestWriteTextMatchesTheSpec(t *testing.T) {
	var b bytes.Buffer
	if err := WriteText(&b, example, NewSummary(example, 5)); err != nil {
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
	if err := WriteJSON(&b, example, NewSummary(example, 5)); err != nil {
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
	if err := WriteText(&b, fs, NewSummary(fs, 1)); err != nil {
		t.Fatal(err)
	}
	want := "f:1:1: warning A w\nf:2:1: info B i\n0 errors, 1 warning in 1 file\n"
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
