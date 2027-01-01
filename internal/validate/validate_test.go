package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
)

// runRules collects the findings of the rules over the variants as a run
// without a limited scope reports them: with the environments appended, to
// a finding and to its other occurrence.
func runRules(ixs []*index.Index, rules []rule, now time.Time, mask func(finding.Finding) finding.Finding) []finding.Finding {
	var out []finding.Finding
	for _, x := range collectRules(ixs, rules, index.RuleContext{Now: now}, mask) {
		f := x.suffixed()
		if x.Other != nil {
			o := seen{Finding: *x.Other, base: x.base, envs: x.envs}.suffixed()
			f.Other = &o
		}
		out = append(out, f)
	}
	return out
}

// Codes of the tests below, defined like those of the rules.
var (
	testCodeVariants = finding.Define("TEST_VARIANTS", finding.Error, "A test code.")
	testCodeParts    = finding.Define("TEST_PARTS", finding.Error, "A test code.")
)

func TestFindingsOfSeveralVariants(t *testing.T) {
	code := testCodeVariants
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
	got := finding.Sort(runRules(ixs, []rule{{everyVariant, every}, {once, onceOnly}, {perEnvironment, perEnv}}, time.Time{}, nil))
	var lines []string
	for _, f := range got {
		lines = append(lines, fmt.Sprintf("%d %s %v", f.Line, f.Message, f.Units))
	}
	want := []string{
		"1 everywhere [group a group b]",
		"2 only base [group a]",
		"3 prod and test (in prod, test, zeta) [group a]",
		"4 only prod (in prod) [group a]",
		"5 once, base true [group a]",
		"6 per environment (in , prod, test, zeta) [group a]",
		"7 in the empty one (in ) [group a]",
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

const header = "apiVersion: symplegate.org/v1alpha1\n"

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
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{everyVariant, contractPlan}}, time.Time{}, nil)) {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %s %v", f.File, f.Line, f.Column, f.Code, f.Message, f.Units))
	}
	want := []string{`groups/billing/plan.yaml:3:61 CONTRACT_PLAN plan "platinum" does not exist in api invoices [contract billing:app>billing:invoices of billing]`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// A finding of an environment is compared with the base before it is moved
// (spec 001, Overrides); a finding that involves two resources belongs to
// both and points to the first one if only that one comes from an override.
func TestMovedFindings(t *testing.T) {
	group := func(name, spec string) string {
		return header + "kind: Group\nmetadata: { name: " + name + " }\nspec:\n  owner: o@example.com\n" + spec
	}
	override := func(name, spec string) string {
		return header + "kind: GroupOverride\nmetadata: { group: " + name + ", environment: prod }\nspec:\n" + spec
	}
	writeRepo(t, map[string]string{
		"platform/prod.yaml": header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"groups/a.yaml": group("a", "  clients:\n    batch: { clientId: batch-2024 }\n  apis:\n"+
			"    plain: { host: plain.example.com, upstream: http://plain, upstreamTls: { clientCertificate: { credential: c } } }\n"+
			"    secure: { host: secure.example.com, upstream: https://secure, upstreamTls: { clientCertificate: { credential: c } } }\n"),
		"groups/a.prod.yaml": override("a", "  clients:\n    batch: { clientId: app }\n  apis:\n"+
			"    plain: { upstream: http://plain-prod }\n    secure: { upstream: http://secure-prod }\n"),
		"groups/b.yaml": group("b", "  clients:\n    app: {}\n"),
	})
	built, _, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{everyVariant, clientIDDuplicate}, {everyVariant, upstreamTLS}}, time.Time{}, nil)) {
		line := fmt.Sprintf("%s:%d:%d %s %s %v", f.File, f.Line, f.Column, f.Code, f.Message, f.Units)
		if o := f.Other; o != nil {
			line += fmt.Sprintf("; other %s:%d:%d %s %v", o.File, o.Line, o.Column, o.Message, o.Units)
		}
		got = append(got, line)
	}
	want := []string{
		// the override value sorts first: the finding points to it, belongs
		// to the override as well, and keeps the later occurrence for the
		// scope
		"groups/a.prod.yaml:6:24 CLIENT_ID_DUPLICATE clients.batch.clientId: client b:app has the same clientId (in prod) [group a group a @prod]; " +
			"other groups/b.yaml:7:5 clients.app: its clientId defaults to the name, and client a:batch has the same clientId (in prod) [group b]",
		// moved to the override value that takes part
		"groups/a.prod.yaml:9:25 API_UPSTREAM_TLS apis.secure.upstreamTls: needs an https upstream (in prod) [group a group a @prod]",
		// on the base too: reported once, where the base finds it
		"groups/a.yaml:9:63 API_UPSTREAM_TLS apis.plain.upstreamTls: needs an https upstream [group a]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// References the rules do not look up (spec 001, References): an exemption
// without ref, a group exemption's scope.api outside the group's subtree,
// and a scope.api with * (EXEMPTION_WILDCARD).
func TestReferencesNotLookedUp(t *testing.T) {
	exemption := func(name, body string) string {
		return "    " + name + ":\n" + body + "      reason: r\n      expires: 2027-09-30\n"
	}
	withRef := "      ref: rate-limit\n      binding: baseline\n      mode: skip\n"
	writeRepo(t, map[string]string{
		"platform/prod.yaml":       header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"platform/rate-limit.yaml": header + "kind: PolicyDefinition\nmetadata: { name: rate-limit, version: 1.0.0 }\nspec:\n  interface: { category: traffic, directions: [request], capabilities: [], configSchema: { type: object } }\n  implementation: { type: envoy, filter: envoy.filters.http.local_ratelimit }\n",
		"platform/baseline.yaml":   header + "kind: PolicyBinding\nmetadata: { name: baseline }\nspec: { selector: {}, require: [{ ref: rate-limit@1 }], reason: r }\n",
		"platform/wild.yaml":       header + "kind: Exemption\nmetadata: { name: wild }\nspec: { ref: rate-limit, binding: baseline, mode: skip, scope: { api: \"billing:*\" }, reason: r, expires: 2027-09-30 }\n",
		"platform/star.yaml":       header + "kind: Exemption\nmetadata: { name: star }\nspec: { ref: rate-limit, binding: baseline, mode: skip, scope: { api: \"Billing:inv*\" }, reason: r, expires: 2027-09-30 }\n",
		"groups/billing.yaml": header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n" +
			"  apis:\n    invoices: { host: i.example.com, upstream: https://i }\n" +
			"  policyBindings:\n    baseline: { selector: {}, require: [{ ref: rate-limit@1 }], reason: r }\n" +
			"  exemptions:\n" +
			exemption("by-rule", "      rule: style\n      environments: [staging]\n      scope: { api: receipts }\n") +
			exemption("outside", withRef+"      scope: { api: \"sales:nothing\" }\n") +
			exemption("sibling", withRef+"      scope: { api: \"billing-eu:invoices\" }\n") +
			exemption("wild", withRef+"      scope: { api: \"billing:*\" }\n") +
			exemption("star", withRef+"      scope: { api: \"*\" }\n") +
			exemption("form", withRef+"      scope: { api: \"/billing:inv*\" }\n") +
			exemption("control", withRef+"      scope: { api: receipts }\n"),
	})
	built, fs, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) > 0 {
		t.Fatalf("the inputs are not valid: %v", fs)
	}
	var got []string
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{once, platformReferences}, {everyVariant, groupReferences}}, time.Time{}, nil)) {
		got = append(got, fmt.Sprintf("%s:%d %s %s", f.File, f.Line, f.Code, f.Message))
	}
	want := []string{`groups/billing.yaml:56 REF_NOT_FOUND exemptions.control.scope.api: api "receipts" does not exist in group billing`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// A finding of an environment whose own position lies in group.yaml moves
// to the first of its parts, in sort order, that lies in an override.
func TestMovedToTheFirstPart(t *testing.T) {
	writeRepo(t, map[string]string{
		"platform/prod.yaml": header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"groups/a.yaml": header + "kind: Group\nmetadata: { name: a }\nspec:\n  owner: o@example.com\n  apis:\n" +
			"    one: { host: one.example.com, upstream: https://one }\n    two: { host: two.example.com, upstream: https://two }\n",
		"groups/a.prod.yaml": header + "kind: GroupOverride\nmetadata: { group: a, environment: prod }\nspec:\n  apis:\n" +
			"    one: { upstream: https://one-prod }\n    two: { upstream: https://two-prod }\n",
	})
	built, _, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	code := testCodeParts
	parts := func(ix *index.Index, _ *index.RuleContext) []finding.Finding {
		g := ix.Groups["a"]
		f := at(code, g.Owner.Node, g.Units, "parts")
		// in sort order the upstream of one comes first
		f.Parts = []finding.Position{pos(g.APIs.V["two"].Upstream.Node), pos(g.APIs.V["one"].Upstream.Node), pos(g.Owner.Node)}
		if ix.Base {
			f.Message = "parts on the base"
		}
		return []finding.Finding{f}
	}
	var got []string
	for _, f := range finding.Sort(runRules(built.Variants(), []rule{{everyVariant, parts}}, time.Time{}, nil)) {
		got = append(got, fmt.Sprintf("%s:%d:%d %s", f.File, f.Line, f.Column, f.Message))
	}
	want := []string{"groups/a.prod.yaml:6:22 parts (in prod)", "groups/a.yaml:5:10 parts on the base"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// A reference into a part that is unknown, or to a target the load stage
// left out, produces no finding (spec 001, Follow-up findings).
func TestReferencesToUnknownTargets(t *testing.T) {
	writeRepo(t, map[string]string{
		"platform/prod.yaml":         header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"platform/rate-limit.yaml":   header + "kind: PolicyDefinition\nmetadata: { name: rate-limit, version: 1.0.0 }\nspec:\n  interface: { category: traffic, directions: [request], capabilities: [], configSchema: { type: object } }\n  implementation: { type: envoy, filter: envoy.filters.http.local_ratelimit }\n",
		"platform/gone.yaml":         "apiVersion: symplegate.org/v1\nkind: Policy\nmetadata: { name: gone }\nspec: { ref: rate-limit@1 }\n",
		"platform/gone-binding.yaml": "apiVersion: symplegate.org/v1\nkind: PolicyBinding\nmetadata: { name: gone-binding }\nspec: { selector: {}, reason: r }\n",
		"platform/baseline.yaml":     header + "kind: PolicyBinding\nmetadata: { name: baseline }\nspec: { selector: {}, require: [{ policy: gone }], reason: r }\n",
		"platform/skip.yaml":         header + "kind: Exemption\nmetadata: { name: skip }\nspec: { ref: rate-limit, binding: gone-binding, mode: skip, scope: { api: \"billing:invoices\" }, reason: r, expires: 2027-09-30 }\n",
		"groups/billing.yaml": header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n  apis: 5\n  policyBindings: 5\n" +
			"  exemptions:\n    local: { ref: rate-limit, binding: baseline, mode: skip, scope: { api: invoices }, reason: r, expires: 2027-09-30 }\n",
	})
	built, fs, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	var schema []string
	for _, f := range finding.Sort(fs) {
		schema = append(schema, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Message))
	}
	wantSchema := []string{"groups/billing.yaml:6 apis: must be a map", "groups/billing.yaml:7 policyBindings: must be a map", "platform/gone-binding.yaml:1 apiVersion: must be symplegate.org/v1alpha1", "platform/gone.yaml:1 apiVersion: must be symplegate.org/v1alpha1"}
	if !slices.Equal(schema, wantSchema) {
		t.Fatalf("the inputs:\n%q\nwant\n%q", schema, wantSchema)
	}
	if got := runRules(built.Variants(), []rule{{once, platformReferences}, {everyVariant, groupReferences}}, time.Time{}, nil); len(got) > 0 {
		t.Errorf("findings: %v", got)
	}
}

// Route paths are compared as written.
func TestRoutePathsAsWritten(t *testing.T) {
	writeRepo(t, map[string]string{
		"platform/prod.yaml": header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"groups/billing.yaml": header + "kind: Group\nmetadata: { name: billing }\nspec:\n  owner: o@example.com\n  apis:\n    invoices:\n      host: i.example.com\n      upstream: https://i\n" +
			"      routes: [{ path: /invoices, methods: [GET] }, { path: /invoices/, methods: [GET] }, { path: /Invoices }, { path: //invoices }]\n",
	})
	built, _, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := runRules(built.Variants(), []rule{{everyVariant, apiRouteDuplicate}}, time.Time{}, nil); len(got) > 0 {
		t.Errorf("findings: %v", got)
	}
}
