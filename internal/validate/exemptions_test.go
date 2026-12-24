package validate

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
)

// An exemption without ref, with rule or with neither ref nor rule, gets
// EXEMPTION_EXPIRES_MISSING, the expiry codes and EXEMPTION_WILDCARD only:
// its mode and replacement are left to spec 008 (spec 001, Exemptions). No
// golden case holds an exemption with neither ref nor rule, because spec
// 008's EXEMPTION_FORM will report it. The golden case
// policy-credential-literal-exemption-without-ref shows that the
// replacement of such an exemption is checked for POLICY_CREDENTIAL_LITERAL
// only.
func TestExemptionsWithoutRef(t *testing.T) {
	writeRepo(t, map[string]string{
		"platform/prod.yaml": header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"groups/billing.yaml": header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n" +
			"  apis:\n    invoices: { host: i.example.com, upstream: https://i }\n" +
			"  exemptions:\n" +
			"    by-rule: { rule: style, mode: replace, scope: { api: invoices }, reason: r, expires: 2027-09-30 }\n" +
			"    skip-with: { rule: style, mode: skip, replacement: { policy: p }, scope: { api: invoices }, reason: r, expires: 2027-09-30 }\n" +
			"    neither: { mode: replace, scope: { api: \"*\" }, reason: r }\n",
	})
	built, fs, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) > 0 {
		t.Fatalf("the inputs are not valid: %v", fs)
	}
	now := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	var got []string
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{everyVariant, groupExemptions}, {everyVariant, groupEntries}}, now, nil)) {
		got = append(got, fmt.Sprintf("%d:%d %s %s", f.Line, f.Column, f.Code, f.Message))
	}
	want := []string{
		"11:5 EXEMPTION_EXPIRES_MISSING exemptions.neither: expires is missing",
		"11:45 EXEMPTION_WILDCARD exemptions.neither.scope.api: no wildcard; an exemption names one api",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// The expiry bands of spec 001, Expiry and validation date, around the
// validation date, also across a leap day.
func TestExpiryOf(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tests := []struct {
		now, date string
		want      expiry
		tooLong   bool
	}{
		{"2027-06-01", "2027-05-31", expired, false},
		{"2027-06-01", "2027-06-01", expiresSoon, false},
		{"2027-06-01", "2027-07-01", expiresSoon, false},
		{"2027-06-01", "2027-07-02", expiresLater, false},
		{"2027-06-01", "2027-11-28", expiresLater, false},
		{"2027-06-01", "2027-11-29", expiresLater, true},
		{"2028-02-29", "2028-03-30", expiresSoon, false},
		{"2028-02-29", "2028-03-31", expiresLater, false},
		{"2028-02-29", "2028-08-27", expiresLater, false},
		{"2028-02-29", "2028-08-28", expiresLater, true},
	}
	for _, tt := range tests {
		now, date := day(tt.now), day(tt.date)
		if got := expiryOf(date, now); got != tt.want {
			t.Errorf("expiryOf(%s, %s) = %d, want %d", tt.date, tt.now, got, tt.want)
		}
		if got := tooLong(date, now); got != tt.tooLong {
			t.Errorf("%s after %s: too long %v, want %v", tt.date, tt.now, got, tt.tooLong)
		}
	}
}
