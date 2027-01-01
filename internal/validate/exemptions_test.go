package validate

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/resolve"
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

// Which exemptions have an effect follows from the errors that the rules of
// spec 001 report in them: every one that has none of these errors, except
// those that spec 002 (Exemptions with an error) excepts. The test compares
// both in every variant of every golden case.
func TestExemptionEffectFollowsTheRules(t *testing.T) {
	excepted := []finding.Code{"EXEMPTION_EXPIRES_MISSING", "EXEMPTION_TOO_LONG", codePolicyNameReserved}
	root, err := filepath.Abs(filepath.Join("..", "..", "testdata", "validate"))
	if err != nil {
		t.Fatal(err)
	}
	cases, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	var with, without int
	for _, c := range cases {
		repo := filepath.Join(root, c.Name(), "repo")
		var inputs []load.Input
		for _, dir := range []string{"platform", "groups"} {
			if _, err := os.Stat(filepath.Join(repo, dir)); err == nil {
				inputs = append(inputs, load.Input{Value: dir + "/", Path: dir, Platform: dir == "platform"})
			}
		}
		if len(inputs) == 0 {
			continue
		}
		t.Chdir(repo)
		built, fs, err := index.Build(inputs)
		if err != nil {
			continue // a file that cannot be read
		}
		files, err := collectFiles(built)
		if err != nil {
			t.Fatal(err)
		}
		for _, ix := range built.Variants() {
			xs := resolve.Exemptions(ix)
			if len(xs) == 0 {
				continue
			}
			found := slices.Clone(fs)
			ctx := index.RuleContext{Now: now}
			for _, r := range append(slices.Clone(rules), files.rules()...) {
				// A rule that runs once looks at resources that are the same in
				// every variant; one on a gateway sees no exemption.
				if r.on != perEnvironment && r.on != everyGateway {
					found = append(found, r.check(ix, &ctx)...)
				}
			}
			for _, x := range xs {
				var in []finding.Position
				for _, p := range append(positions(x.Node), pos(x.Key)) {
					if x.Replacement.Set() && x.Replacement.V.Config.Node != nil && slices.Contains(positions(x.Replacement.V.Config.Node), p) && !x.Replacement.V.Unknown {
						continue
					}
					if x.Environments.Node == nil || !slices.Contains(positions(x.Environments.Node), p) {
						in = append(in, p)
					}
				}
				var errs []string
				for _, f := range found {
					if f.Severity == finding.Error && slices.Contains(in, f.Position) && !slices.Contains(excepted, f.Code) {
						errs = append(errs, string(f.Code))
					}
				}
				if x.Replacement.Set() && len(errs) == 0 {
					// The error may lie in the policy or the definition it names.
					if t, ok := resolve.TargetOf(ix, x.Group, x.Replacement.V); !ok || !ix.InterfaceKnown(t.Definition) {
						errs = append(errs, "of the replacement's target")
					}
				}
				if x.Effect != (len(errs) == 0) {
					t.Errorf("%s, variant %q: exemption %s has effect %t, with the errors %v", c.Name(), ix.Env, x.FullName(), x.Effect, errs)
				}
				if x.Effect {
					with++
				} else {
					without++
				}
			}
		}
	}
	if with < 50 || without < 50 {
		t.Errorf("compared %d exemptions with and %d without effect, want more", with, without)
	}
}

// EXEMPTION_LEVEL and EXEMPTION_UNUSED are judged over all environments of an
// exemption together (spec 002, When a rule runs), and not at all while
// something that it could match is not known.
func TestExemptionUse(t *testing.T) {
	const (
		platform = "platform"
		sales    = "sales"
		orders   = "sales/orders"
	)
	type binding struct{ group, spec string }
	require := "require: [{ ref: a@1 }]"
	forbid := "forbid: { capabilities: [logs-body] }"
	logs := "policies: [{ ref: logs@1, config: { body: true } }]"
	for _, tt := range []struct {
		name     string
		bindings map[string]binding
		// group holds the exemption, of an API of sales/orders with the fields
		// in api, "platform" for one of the platform.
		group, exemption, api string
		run                   func(*Options)
		want                  []string
	}{
		{"required by the platform", map[string]binding{"b": {platform, require}}, orders, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"required by the group above and by the platform", map[string]binding{"b": {platform, "environments: [prod], " + require}, "c": {sales, require}}, orders, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"required by the group below", map[string]binding{"b": {orders, require}}, sales, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding sales/orders:b does; an exemption from it belongs in group sales/orders: test"}},
		{"required by the group itself in one environment", map[string]binding{"b": {platform, require}, "c": {orders, "environments: [test], " + require}}, orders, "mode: skip, ref: a", "", nil, nil},
		{"required by the group itself in an environment that the exemption does not name", map[string]binding{"b": {platform, require}, "c": {orders, "environments: [test], " + require}}, orders, "mode: skip, ref: a, environments: [prod]", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"required by another binding of the group than the one it names", map[string]binding{"b": {platform, require}, "c": {orders, require}, "d": {orders, forbid}}, orders, "mode: skip, ref: a, binding: d", "", nil,
			[]string{"EXEMPTION_UNUSED exemptions.e.ref: the exemption matches nothing in any of its environments"}},
		{"an expired exemption", map[string]binding{"b": {platform, require}}, orders, "mode: skip, ref: a, expires: 2027-05-31", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"an expired exemption that matches nothing", nil, orders, "mode: skip, ref: a, expires: 2027-05-31", "", nil, nil},
		{"on a route that does not exist", map[string]binding{"b": {platform, require}}, orders, "mode: skip, ref: a, scope: { api: orders, routes: [{ path: /none }] }", "", nil,
			[]string{
				"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test",
				"EXEMPTION_ROUTE_NOT_FOUND exemptions.e.scope.routes[0].path: the API has no route /none (in prod, test)",
			}},
		{"unused, but with another finding", nil, orders, "mode: skip, ref: a, scope: { api: orders, routes: [{ path: /none }] }", "", nil,
			[]string{"EXEMPTION_ROUTE_NOT_FOUND exemptions.e.scope.routes[0].path: the API has no route /none (in prod, test)"}},
		{"from a policy that only a group requires", map[string]binding{"c": {sales, require}}, platform, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"in no environment", map[string]binding{"b": {platform, require}}, platform, "mode: skip, ref: a, environments: []", "", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"of an API that exists in none of its environments", map[string]binding{"b": {platform, require}}, platform, "mode: skip, ref: a, environments: [prod]", "environments: [test]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"an environment that does not exist", nil, platform, "mode: skip, ref: a, environments: [prod, stage]", "", nil, nil},
		{"an environment that is not checked", nil, platform, "mode: skip, ref: a", "", func(o *Options) { o.Envs = []string{"prod"} }, nil},
		{"only environments that are checked", nil, platform, "mode: skip, ref: a, environments: [prod]", "", func(o *Options) { o.Envs = []string{"prod"} },
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"with an error that leaves it without effect", nil, platform, "mode: skip, ref: a, binding: none", "", nil, nil},
		{"in an incomplete chain", nil, platform, "mode: skip, ref: a", "policies: [{ ref: none@1 }]", nil, nil},
		{"in an incomplete chain of another route", nil, platform, "mode: skip, ref: a, scope: { api: 'sales/orders:orders', routes: [{ path: /r }] }", "routes: [{ path: /r }, { path: /s, policies: [{ ref: none@1 }] }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"in an incomplete chain of its route", nil, platform, "mode: skip, ref: a, scope: { api: 'sales/orders:orders', routes: [{ path: /r }] }", "routes: [{ path: /r, policies: [{ ref: none@1 }] }]", nil, nil},
		{"next to a route left out", nil, platform, "mode: skip, ref: a", "routes: [{ path: 7 }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"on the only route that is known", nil, platform, "mode: skip, ref: a, scope: { api: 'sales/orders:orders', routes: [{ path: /r }] }", "routes: [{ path: /r }, { path: 7 }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"on a route that may be the one left out", nil, platform, "mode: skip, ref: a, scope: { api: 'sales/orders:orders', routes: [{ path: /s }] }", "routes: [{ path: /r }, { path: 7 }]", nil, nil},
		{"allow, next to a route left out", map[string]binding{"b": {platform, forbid}}, platform, "mode: allow, ref: logs", "routes: [{ path: /r }, { path: 7 }]", nil, nil},
		{"allow, on the only route that is known", map[string]binding{"b": {platform, forbid}}, platform, "mode: allow, ref: logs, scope: { api: 'sales/orders:orders', routes: [{ path: /r }] }", "routes: [{ path: /r }, { path: 7 }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"required by several others in different environments", map[string]binding{"b": {platform, "environments: [test], " + require}, "c": {sales, "environments: [prod], " + require}}, orders, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"of an API that is not resolved", nil, platform, "mode: skip, ref: a", "nope: 1", nil, nil},

		{"required in one environment by a group below, in another by the platform", map[string]binding{"b": {platform, "environments: [test], " + require}, "c": {orders, "environments: [prod], " + require}}, sales, "mode: skip, ref: a", "", nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group requires the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"of an API outside the group, with a binding", map[string]binding{"c": {orders, require}}, orders, "mode: skip, ref: a, binding: c, scope: { api: 'sales:x' }", "", nil,
			[]string{"EXEMPTION_SCOPE exemptions.e.scope.api: API sales:x is not in the subtree of group sales/orders"}},
		{"allow, forbidden by the platform", map[string]binding{"b": {platform, forbid}}, orders, "mode: allow, ref: logs", logs, nil,
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group forbids the policy, but binding b does; an exemption from it belongs on the platform: test"}},
		{"allow, forbidden by the group as well", map[string]binding{"b": {platform, forbid}, "c": {orders, forbid}}, orders, "mode: allow, ref: logs", logs, nil, nil},
		{"allow, forbidden without the property", map[string]binding{"b": {platform, forbid}}, orders, "mode: allow, ref: logs", "policies: [{ ref: logs@1 }]", nil,
			[]string{"EXEMPTION_UNUSED exemptions.e.ref: the exemption matches nothing in any of its environments"}},
		{"allow, without an instance", map[string]binding{"b": {platform, forbid}}, platform, "mode: allow, ref: logs", "", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"allow, with a config that is not known", map[string]binding{"b": {platform, forbid}}, platform, "mode: allow, ref: logs", "policies: [{ ref: logs@1, config: { body: 7 } }]", nil, nil},
		{"allow, with an item of forbid left out", map[string]binding{"b": {platform, "forbid: { definitions: [none] }"}}, platform, "mode: allow, ref: logs", logs, nil, nil},
		{"allow of another policy with a config that is not known", map[string]binding{"b": {platform, forbid}}, platform, "mode: allow, ref: a", "policies: [{ ref: logs@1, config: { body: 7 } }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"allow, for a direction in which the policy does not run", map[string]binding{"b": {platform, "forbid: { capabilities: [modifies-body] }"}}, platform, "mode: allow, ref: logs", "policies: [{ ref: logs@1, directions: [request] }]", nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"allow, forbidden by another binding than the one it names", map[string]binding{"b": {platform, "forbid: { capabilities: [calls-external] }"}, "c": {platform, require}}, platform, "mode: allow, ref: logs, binding: c", logs, nil,
			[]string{"EXEMPTION_UNUSED ref: the exemption matches nothing in any of its environments"}},
		{"allow in the platform context", map[string]binding{"b": {platform, forbid}}, orders, "mode: allow, ref: logs", logs, func(o *Options) { o.Platform = true },
			[]string{"EXEMPTION_LEVEL exemptions.e.ref: no binding of the group forbids the policy, but binding b does; an exemption from it belongs on the platform: test"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			definition := func(name, rest string) string {
				return header + "kind: PolicyDefinition\nmetadata: { name: " + name + ", version: 1.0.0 }\nspec:\n  interface: { category: traffic, directions: [request, response], " + rest + " }\n  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }\n"
			}
			files := map[string]string{
				"platform/a.yaml":    definition("a", "capabilities: [], configSchema: {}"),
				"platform/logs.yaml": definition("logs", "capabilities: [{ name: logs-body, when: config.body }, { name: modifies-body, directions: [response] }, calls-external], configSchema: { properties: { body: { type: boolean } } }"),
			}
			for _, env := range []string{"prod", "test"} {
				files["platform/"+env+".yaml"] = header + "kind: Environment\nmetadata: { name: " + env + " }\nspec: { secretStore: { type: env } }\n"
			}
			groups := map[string]string{sales: "", orders: "  apis: { orders: { host: o.example.com, upstream: https://o, " + tt.api + " } }\n"}
			inGroup := map[string][]string{}
			for name, b := range tt.bindings {
				spec := "{ reason: test, selector: {}, " + b.spec + " }"
				if b.group == platform {
					files["platform/binding-"+name+".yaml"] = header + "kind: PolicyBinding\nmetadata: { name: " + name + " }\nspec: " + spec + "\n"
				} else {
					inGroup[b.group] = append(inGroup[b.group], name+": "+spec)
				}
			}
			for group, bindings := range inGroup {
				groups[group] += "  policyBindings: { " + strings.Join(bindings, ", ") + " }\n"
			}
			spec := "{ reason: test, " + tt.exemption
			if !strings.Contains(spec, "scope:") {
				spec += ", scope: { api: 'sales/orders:orders' }"
			}
			if !strings.Contains(spec, "expires:") {
				spec += ", expires: 2027-10-01"
			}
			if spec += " }"; tt.group == platform {
				files["platform/exemption.yaml"] = header + "kind: Exemption\nmetadata: { name: e }\nspec: " + spec + "\n"
			} else {
				groups[tt.group] += "  exemptions: { e: " + spec + " }\n"
			}
			for name, spec := range groups {
				files["groups/"+strings.ReplaceAll(name, "/", "-")+".yaml"] = header + "kind: Group\nmetadata: { name: " + name + " }\nspec:\n  owner: o@example.com\n" + spec
			}
			writeRepo(t, files)
			o := Options{Now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC), Inputs: []load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}}}
			if tt.run != nil {
				tt.run(&o)
			}
			res, err := Run(o)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range res.Findings {
				if strings.HasPrefix(string(f.Code), "EXEMPTION_") && f.Code != codeExemptionExpired {
					got = append(got, string(f.Code)+" "+f.Message)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got\n%s\nwant\n%s\nof %v", strings.Join(got, "\n"), strings.Join(tt.want, "\n"), res.Findings)
			}
		})
	}
}
