package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
)

func TestFindingsOfSeveralVariants(t *testing.T) {
	var code = finding.Code("TEST_VARIANTS")
	f := func(line int, message, unit string) finding.Finding {
		return finding.Finding{Code: code, Severity: finding.Error, Position: finding.Position{File: "g.yaml", Line: line, Column: 1}, Message: message, Units: []finding.Unit{{Kind: finding.UnitGroup, Key: unit}}}
	}
	// what each variant finds, by environment
	found := map[string][]finding.Finding{
		"base": {f(1, "everywhere", "a"), f(2, "only base", "a")},
		"prod": {f(1, "everywhere", "b"), f(3, "prod and test", "a"), f(4, "only prod", "a")},
		"test": {f(1, "everywhere", "a"), f(3, "prod and test", "a")},
		"zeta": {f(1, "everywhere", "a"), f(3, "prod and test", "a")},
		// an environment named "" (LOAD_NAME) is not the base
		"": {f(1, "everywhere", "a"), f(7, "in the empty one", "a")},
	}
	every := func(ix *index.Index, _ *index.RuleContext) []finding.Finding {
		if ix.Base {
			return found["base"]
		}
		return found[ix.Env]
	}
	onceOnly := func(ix *index.Index, _ *index.RuleContext) []finding.Finding {
		return []finding.Finding{f(5, fmt.Sprintf("once, base %t", ix.Base), "a")}
	}
	perEnv := func(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
		if ctx.Environment != ix.Env {
			t.Errorf("context %q in variant %q", ctx.Environment, ix.Env)
		}
		return []finding.Finding{f(6, "per environment", "a")}
	}
	ixs := []*index.Index{{Base: true}, {Env: ""}, {Env: "prod"}, {Env: "test"}, {Env: "zeta"}}
	got := finding.Sort(runRules(ixs, []rule{{everyVariant, every}, {once, onceOnly}, {perEnvironment, perEnv}}, time.Time{}))
	var lines []string
	for _, f := range got {
		lines = append(lines, fmt.Sprintf("%d %s %v", f.Line, f.Message, f.Units))
	}
	want := []string{
		"1 everywhere [{1 a} {1 b}]",
		"2 only base [{1 a}]",
		"3 prod and test (in prod, test, zeta) [{1 a}]",
		"4 only prod (in prod) [{1 a}]",
		"5 once, base true [{1 a}]",
		"6 per environment (in , prod, test, zeta) [{1 a}]",
		"7 in the empty one (in ) [{1 a}]",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("got\n%q\nwant\n%q", lines, want)
	}
}

func writeRepo(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for rel, text := range files {
		p := filepath.FromSlash(rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const header = "apiVersion: gatewright.org/v1alpha1\n"

// CONTRACT_PLAN is reported with the unit of the contract, and skipped when
// the API cannot be found: it does not exist, its group is left out, or the
// reference is malformed.
func TestContractPlan(t *testing.T) {
	contract := func(api string) string {
		return header + "kind: Contract\nspec: { client: billing:app, api: \"" + api + "\", plan: platinum }\n"
	}
	writeRepo(t, map[string]string{
		"groups/billing/group.yaml":    header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n  clients: { app: {} }\n  apis: { invoices: { host: i.example.com, upstream: https://i, plans: { gold: {} } } }\n",
		"groups/billing/plan.yaml":     contract("billing:invoices"),
		"groups/billing/missing.yaml":  contract("billing:receipts"),
		"groups/billing/no-group.yaml": contract("nowhere:invoices"),
		"groups/billing/left.yaml":     contract("left:invoices"),
		"groups/billing/bad.yaml":      contract("billing:invoices:x"),
		"platform/prod.yaml":           header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"other/left/group.yaml":        header + "kind: Group\nmetadata: { name: left }\nspec: { owner: o@example.com, apis: { invoices: { host: l.example.com, upstream: https://l } } }\n",
	})
	built, _, err := index.Build([]load.Input{
		{Value: "platform", Path: "platform", Platform: true},
		{Value: "groups", Path: "groups"},
		{Value: "x=other", Path: "other", Group: "x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{everyVariant, contractPlan}}, time.Time{})) {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %s %v", f.File, f.Line, f.Column, f.Code, f.Message, f.Units))
	}
	want := []string{`groups/billing/plan.yaml:3:61 CONTRACT_PLAN plan "platinum" does not exist in api invoices [{2 billing:app>billing:invoices}]`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}
