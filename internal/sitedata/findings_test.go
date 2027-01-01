package sitedata

import (
	"testing"

	"github.com/symplegate/symplegate/internal/finding"
)

var (
	testError = finding.Define("TEST_ERROR", finding.Error, "A file holds `x`.")
	testLower = finding.Define("TEST_LOWER", finding.Error, "A bundle has no signature.",
		finding.Lower{Severity: finding.Warning, When: "if `mode` is `warn`"})
)

func TestFindings(t *testing.T) {
	files, err := Findings([]finding.Code{testError, testLower})
	if err != nil {
		t.Fatal(err)
	}
	const want = "- code: TEST_ERROR\n  severity: error\n  meaning: A file holds `x`.\n" +
		"- code: TEST_LOWER\n  severity: error\n  lower: warning\n  when: if `mode` is `warn`\n  meaning: A bundle has no signature.\n"
	if len(files) != 1 || string(files["codes.yaml"]) != want {
		t.Errorf("got %q, want codes.yaml with\n%s", files, want)
	}
}
