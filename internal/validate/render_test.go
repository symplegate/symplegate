package validate

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/load"
)

// renderRepo is a repository with two gateways and three groups: external
// serves billing in its bundle finance and sales in its bundle trade, and
// internal, which has no bundles, serves ops.
func renderRepo(t *testing.T) map[string]string {
	t.Helper()
	definitions, err := filepath.Glob("../../testdata/render/chain-example/repo/platform/policy-definitions/*/*.yaml")
	if err != nil || len(definitions) == 0 {
		t.Fatal(definitions, err)
	}
	files := map[string]string{}
	for i, name := range definitions {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[fmt.Sprintf("platform/definitions/%d.yaml", i)] = string(text)
	}
	for _, env := range []string{"prod", "test"} {
		files["platform/"+env+".yaml"] = header + "kind: Environment\nmetadata: { name: " + env + " }\nspec: { secretStore: { type: env } }\n"
	}
	files["platform/exposure.yaml"] = header + "kind: LabelDefinition\nmetadata: { name: exposure }\nspec: { description: Who calls the API, values: [partner, internal] }\n"
	gateway := func(name, label, groups, rest string) {
		digest := `digest: "sha256:` + strings.Repeat("a", 64) + `"`
		files["platform/"+name+".yaml"] = header + "kind: Gateway\nmetadata: { name: " + name + " }\nspec:\n" +
			"  apis: { selector: { exposure: " + label + " }, groups: [" + groups + "] }\n" +
			"  bundle: { repository: registry.example.com/" + name + " }\n" +
			"  envoy: { image: \"envoyproxy/envoy:v1.40.2\", " + digest + " }\n" +
			"  agent: { image: \"registry.example.com/agent:0.1.0\", " + digest + " }\n" + rest
	}
	gateway("external", "partner", "billing, sales", "  bundles:\n    finance: { groups: [billing] }\n    trade: { groups: [sales] }\n")
	gateway("internal", "internal", "ops", "")
	for i, g := range []string{"billing", "sales", "ops"} {
		label := "partner"
		if g == "ops" {
			label = "internal"
		}
		files["groups/"+g+"/group.yaml"] = groupText(g, fmt.Sprintf("http://10.0.0.%d", i+1), label)
	}
	return files
}

func groupText(name, upstream, label string) string {
	short := name[strings.LastIndex(name, "/")+1:]
	return header + "kind: Group\nmetadata: { name: " + name + " }\nspec:\n  owner: " + short + "@example.com\n" +
		"  clients: { " + short + "-app: {} }\n  apis:\n    main:\n      host: " + short + ".example.com\n      upstream: " + upstream + "\n" +
		"      labels: { exposure: " + label + " }\n      policies: [{ ref: spg-ip-allow-list@1, config: { allow: [10.0.0.0/8] } }]\n"
}

var oneSource = []string{"groups"}
var sourcePerGroup = []string{"billing=groups/billing", "sales=groups/sales", "ops=groups/ops"}

func renderOptions(t *testing.T, sources []string) Options {
	t.Helper()
	platform, err := load.ParsePlatform("platform")
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Inputs: []load.Input{platform}, Envs: []string{"prod"}, Now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)}
	for _, text := range sources {
		in, err := load.ParseSource(text)
		if err != nil {
			t.Fatal(err)
		}
		o.Inputs = append(o.Inputs, in)
	}
	return o
}

// rendered runs Render and returns the APIs that it renders, or the error
// that it ends with, and then the findings, one per line.
func rendered(o Options, gateway, bundle string) string {
	r, err := Render(o, Target{Gateway: gateway, Bundle: bundle})
	if err != nil {
		return "exit 2: " + err.Error()
	}
	var lines []string
	if r.Slices != nil {
		names := []string{}
		for _, a := range r.Slices[0].APIs {
			names = append(names, a.Group.Path+":"+a.API.Name)
		}
		lines = append(lines, "renders "+strings.Join(names, " "))
	}
	for _, f := range r.Findings {
		lines = append(lines, fmt.Sprintf("%s:%d:%d %s", f.File, f.Line, f.Column, f.Code))
	}
	return strings.Join(lines, "\n")
}

func change(t *testing.T, files map[string]string, name, old, text string) {
	t.Helper()
	if strings.Count(files[name], old) != 1 {
		t.Fatalf("%s does not hold %q exactly once", name, old)
	}
	files[name] = strings.Replace(files[name], old, text, 1)
}

// What spg render reports, and what stops it, for the bundle finance, the
// bundle trade and the gateway internal (spec 003, Command, Checks).
func TestRenderScope(t *testing.T) {
	const (
		finance  = "renders billing:main"
		trade    = "renders sales:main"
		internal = "renders ops:main"
		external = "platform/external.yaml"
		billing  = "groups/billing/group.yaml"
		sales    = "groups/sales/group.yaml"
		// Without spg-client-contract in the chain, plans have no effect.
		unenforced = "groups/sales/group.yaml:11:7 RESOLVE_CONTRACTS_UNENFORCED"
	)
	contract := func(text string) string { return header + "kind: Contract\nspec: { " + text + " }\n" }
	override := func(metadata, spec string) string {
		return header + "kind: GatewayOverride\nmetadata: { " + metadata + " }\nspec: { " + spec + " }\n"
	}
	for _, c := range []struct {
		name    string
		sources []string // oneSource if nil
		edit    func(t *testing.T, files map[string]string)
		want    [3]string
	}{
		{"no error", nil, func(*testing.T, map[string]string) {}, [3]string{finance, trade, internal}},
		{"a contract of another group", nil, func(t *testing.T, files map[string]string) {
			files["groups/sales/c.yaml"] = contract("client: billing:billing-app, api: sales:main, plan: gold")
		}, [3]string{finance, "groups/sales/c.yaml:3:61 CONTRACT_PLAN", internal}},
		{"a contract that lies in another group", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/c.yaml"] = contract("client: sales:sales-app, api: billing:main, plan: gold")
			files["groups/sales/c.yaml"] = contract("client: sales:sales-app, api: billing:main, plan: gold")
		}, [3]string{"groups/billing/c.yaml:3:59 CONTRACT_PLAN\ngroups/sales/c.yaml:3:39 LOAD_DUPLICATE", trade, internal}},
		{"a contract for a group that does not exist", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/c.yaml"] = contract("client: ops:ops-app, api: biling:main, plan: gold")
		}, [3]string{finance, trade, internal}},
		{"a contract without the group of its API", sourcePerGroup, func(t *testing.T, files map[string]string) {
			files["groups/billing/c.yaml"] = contract("client: sales:sales-app, api: main, plan: gold")
		}, [3]string{"groups/billing/c.yaml:3:39 REF_FORM", trade, internal}},
		{"the client of a contract outside the bundle", nil, func(t *testing.T, files map[string]string) {
			change(t, files, billing, "billing-app: {}", "billing-app: { clientId: 7 }")
			change(t, files, sales, "      labels:", "      plans: { gold: { rateLimit: { requests: 1, per: 1s } } }\n      labels:")
			files["groups/sales/c.yaml"] = contract("client: billing:billing-app, api: sales:main, plan: gold")
		}, [3]string{"groups/billing/group.yaml:6:39 SCHEMA", "groups/billing/group.yaml:6:39 SCHEMA\n" + unenforced, internal}},
		{"a label hides an API", nil, func(t *testing.T, files map[string]string) {
			change(t, files, billing, "exposure: partner", "exposure: partnr")
		}, [3]string{"groups/billing/group.yaml:11:27 LABEL_VALUE", trade, internal}},
		{"an API is not resolved", nil, func(t *testing.T, files map[string]string) {
			change(t, files, billing, "host: billing.example.com", "host: 5")
		}, [3]string{"groups/billing/group.yaml:9:13 SCHEMA", trade, internal}},
		{"an API of another gateway in a group of this one", nil, func(t *testing.T, files map[string]string) {
			files[billing] += "    other: { host: 5, upstream: http://10.0.0.9, labels: { exposure: internal } }\n"
		}, [3]string{"groups/billing/group.yaml:13:20 SCHEMA", trade, "groups/billing/group.yaml:13:20 SCHEMA"}},
		{"an API that an override hands to another gateway", nil, func(t *testing.T, files map[string]string) {
			change(t, files, sales, "host: sales.example.com", "host: 5")
			for _, env := range []string{"prod", "test"} {
				label := map[string]string{"prod": "internal", "test": "partner"}[env]
				files["groups/sales/"+env+".yaml"] = header + "kind: GroupOverride\nmetadata: { group: sales, environment: " + env + " }\nspec: { apis: { main: { labels: { exposure: " + label + " } } } }\n"
			}
		}, [3]string{finance, "groups/sales/group.yaml:9:13 SCHEMA", "groups/sales/group.yaml:9:13 SCHEMA"}},
		{"a file that is no YAML", nil, func(t *testing.T, files map[string]string) {
			files[sales] += "  - x: [\n"
		}, [3]string{
			"groups/sales/group.yaml:13:3 LOAD_YAML\nplatform/external.yaml:5:62 REF_NOT_FOUND\nplatform/external.yaml:11:23 REF_NOT_FOUND",
			"groups/sales/group.yaml:13:3 LOAD_YAML\nplatform/external.yaml:5:62 REF_NOT_FOUND\nplatform/external.yaml:11:23 REF_NOT_FOUND",
			"groups/sales/group.yaml:13:3 LOAD_YAML",
		}},
		{"a file that is no YAML, one source per group", sourcePerGroup, func(t *testing.T, files map[string]string) {
			files["groups/sales/x.yaml"] = "x: [\n"
		}, [3]string{finance, "groups/sales/x.yaml:2:1 LOAD_YAML", internal}},
		{"a file of the platform that is no YAML", sourcePerGroup, func(t *testing.T, files map[string]string) {
			files["platform/x.yaml"] = "x: [\n"
		}, [3]string{"platform/x.yaml:2:1 LOAD_YAML", "platform/x.yaml:2:1 LOAD_YAML", "platform/x.yaml:2:1 LOAD_YAML"}},
		{"an override for an unknown bundle", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, bundle: finanze", "listener: { trustedProxies: 2 }")
		}, [3]string{"platform/o.yaml:3:40 REF_NOT_FOUND", "platform/o.yaml:3:40 REF_NOT_FOUND", internal}},
		{"an override for an unknown gateway", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: externl, environment: prod", "listener: { trustedProxies: 2 }")
		}, [3]string{"platform/o.yaml:3:22 REF_NOT_FOUND", "platform/o.yaml:3:22 REF_NOT_FOUND", "platform/o.yaml:3:22 REF_NOT_FOUND"}},
		{"an override for an unknown environment", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, environment: prdo", "listener: { trustedProxies: 2 }")
		}, [3]string{"platform/o.yaml:3:45 OVERRIDE_ENVIRONMENT", "platform/o.yaml:3:45 OVERRIDE_ENVIRONMENT", internal}},
		{"an override for another bundle", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, bundle: trade", "listener: { port: 80 }")
		}, [3]string{finance, "platform/o.yaml:4:27 SCHEMA", internal}},
		{"an override for another environment", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, environment: test", "listener: { port: 80 }")
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: billing, environment: test }\nspec: { apis: { main: { host: 5 } } }\n"
		}, [3]string{finance, trade, internal}},
		{"overrides of a group", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: billing, environment: prdo }\nspec: { apis: { main: { host: a.example.com } } }\n"
			files["groups/sales/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: sales, environment: prod }\nspec: { apis: { main: { host: 5 } } }\n"
		}, [3]string{"groups/billing/o.yaml:3:42 OVERRIDE_ENVIRONMENT", "groups/sales/o.yaml:4:31 SCHEMA", internal}},
		{"an override of an unknown group", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: biling, environment: prod }\nspec: { apis: { main: { host: a.example.com } } }\n"
		}, [3]string{"groups/billing/o.yaml:3:20 GROUP_MISSING", "groups/billing/o.yaml:3:20 GROUP_MISSING", "groups/billing/o.yaml:3:20 GROUP_MISSING"}},
		{"an override of an unknown group, one source per group", sourcePerGroup, func(t *testing.T, files map[string]string) {
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: biling, environment: prod }\nspec: { apis: { main: { host: a.example.com } } }\n"
		}, [3]string{"groups/billing/o.yaml:3:20 SOURCE_GROUP", trade, internal}},
		{"an override of an unknown group for another environment", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: biling, environment: test }\nspec: { apis: { main: { host: a.example.com } } }\n"
		}, [3]string{finance, trade, internal}},
		{"an override with a misspelt environment", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, enviroment: prod", "listener: { trustedProxies: 2 }")
		}, [3]string{"platform/o.yaml:3:1 SCHEMA\nplatform/o.yaml:3:32 SCHEMA", "platform/o.yaml:3:1 SCHEMA\nplatform/o.yaml:3:32 SCHEMA", internal}},
		{"an override whose environment is no name", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gateway: external, bundle: trade, environment: 5", "listener: { trustedProxies: 2 }")
		}, [3]string{finance, "platform/o.yaml:3:60 SCHEMA", internal}},
		{"overrides without a name for another environment", nil, func(t *testing.T, files map[string]string) {
			files["platform/o.yaml"] = override("gatway: external, environment: test", "listener: { trustedProxies: 2 }")
			files["groups/billing/o.yaml"] = header + "kind: GroupOverride\nmetadata: { grup: billing, environment: test }\nspec: {}\n"
		}, [3]string{finance, trade, internal}},
		{"a port that a service of another bundle takes", nil, func(t *testing.T, files map[string]string) {
			for _, name := range []string{"spg-wsdl-validation", "spg-oas-validation"} {
				text, err := os.ReadFile("../../testdata/validate/gateway-service-missing-overlap/repo/platform/policy-definitions/" + name + "/1.0.0.yaml")
				if err != nil {
					t.Fatal(err)
				}
				files["platform/"+name+".yaml"] = string(text)
			}
			files[external] += "  policyContainers: []\n"
			files["platform/o.yaml"] = override("gateway: external, bundle: trade", "policyContainers: [spg-wsdl-validation, spg-oas-validation]")
			files["platform/p.yaml"] = override("gateway: external, environment: prod", "listener: { port: 8092 }")
		}, [3]string{finance, "platform/p.yaml:4:27 GATEWAY_PORT", internal}},
		{"another environment", nil, func(t *testing.T, files map[string]string) {
			change(t, files, "platform/test.yaml", "type: env", "type: envv")
		}, [3]string{finance, trade, internal}},
		{"a group without its parent", nil, func(t *testing.T, files map[string]string) {
			files["groups/orders/group.yaml"] = strings.Replace(groupText("slaes/orders", "http://10.0.0.9", "partner"), "  owner: orders@example.com\n", "", 1)
		}, [3]string{finance, trade, internal}},
		{"a group above has an error", nil, func(t *testing.T, files map[string]string) {
			files["groups/orders/group.yaml"] = strings.Replace(groupText("sales/orders", "http://10.0.0.9", "partner"), "  owner: orders@example.com\n", "", 1)
			change(t, files, external, "groups: [billing, sales]", "groups: [billing, sales/orders]")
			change(t, files, external, "trade: { groups: [sales] }", "trade: { groups: [sales/orders] }")
			at := strings.Index(files[sales], "  apis:\n")
			files[sales] = files[sales][:at] + "  apis: 5\n"
		}, [3]string{finance, "groups/sales/group.yaml:7:9 SCHEMA", internal}},
		{"one repository for two gateways", nil, func(t *testing.T, files map[string]string) {
			change(t, files, "platform/internal.yaml", "example.com/internal", "example.com/external")
		}, [3]string{"platform/internal.yaml:6:25 GATEWAY_REPOSITORY_DUPLICATE", "platform/internal.yaml:6:25 GATEWAY_REPOSITORY_DUPLICATE", "platform/internal.yaml:6:25 GATEWAY_REPOSITORY_DUPLICATE"}},
		{"one host for two APIs", nil, func(t *testing.T, files map[string]string) {
			change(t, files, sales, "host: sales.example.com", "host: billing.example.com")
			change(t, files, sales, "owner: sales@example.com", "owner: nobody")
		}, [3]string{"groups/sales/group.yaml:9:13 API_HOST_DUPLICATE", "groups/sales/group.yaml:5:10 GROUP_OWNER\ngroups/sales/group.yaml:9:13 API_HOST_DUPLICATE", internal}},
		{"a group that apis.groups does not list", nil, func(t *testing.T, files map[string]string) {
			change(t, files, external, "groups: [billing, sales]", "groups: [billing]")
		}, [3]string{finance, "platform/external.yaml:5:44 GATEWAY_GROUP_NOT_LISTED", internal}},
		{"another gateway", nil, func(t *testing.T, files map[string]string) {
			change(t, files, "platform/internal.yaml", "groups: [ops]", "groups: [opps]")
		}, [3]string{finance, trade, "platform/internal.yaml:5:54 REF_NOT_FOUND"}},
		{"bundles that lack or repeat a group", nil, func(t *testing.T, files map[string]string) {
			change(t, files, external, "trade: { groups: [sales] }", "trade: { groups: [billing] }")
		}, [3]string{finance, finance, internal}},
		{"an API that no gateway serves", nil, func(t *testing.T, files map[string]string) {
			change(t, files, "groups/ops/group.yaml", "exposure: internal", "exposure: partner")
			change(t, files, "platform/internal.yaml", "groups: [ops]", "groups: [ops, billing]")
			change(t, files, billing, "exposure: partner", "exposure: internal")
			files[billing] += "    other: { host: other.example.com, upstream: http://10.0.0.9, environments: [prod] }\n"
		}, [3]string{"renders ", trade, "renders billing:main"}},
		{"rulesets", nil, func(t *testing.T, files map[string]string) {
			files["platform/r.yaml"] = header + "kind: Ruleset\nmetadata: { name: r }\nspec: { selectr: {} }\n"
			files[billing] += "  rulesets: { r: { selectr: {} } }\n"
		}, [3]string{finance, trade, internal}},
		{"rulesets without a value", nil, func(t *testing.T, files map[string]string) {
			files[billing] += "  rulesets:\n"
		}, [3]string{finance, trade, internal}},
		{"exemptions", nil, func(t *testing.T, files map[string]string) {
			files["platform/a.yaml"] = header + "kind: Exemption\nmetadata: { name: a }\nspec: { rule: naming, scope: { api: billing:main }, reason: 5, expires: 2027-07-01 }\n"
			files["platform/b.yaml"] = header + "kind: Exemption\nmetadata: { name: b }\nspec: { ref: spg-ip-allow-list@1.0.0, mode: skip, scope: { api: ops:main }, reason: 5, expires: 2027-07-01 }\n"
		}, [3]string{"platform/b.yaml:4:85 SCHEMA", "platform/b.yaml:4:85 SCHEMA", "platform/b.yaml:4:85 SCHEMA"}},
		{"a gateway in a source", nil, func(t *testing.T, files map[string]string) {
			files["groups/sales/gw.yaml"] = files[external]
			delete(files, external)
		}, [3]string{"groups/sales/gw.yaml:2:7 SOURCE_KIND", "groups/sales/gw.yaml:2:7 SOURCE_KIND", internal}},
		{"bundles is no map", nil, func(t *testing.T, files map[string]string) {
			at := strings.Index(files[external], "  bundles:\n")
			files[external] = files[external][:at] + "  bundles: 5\n"
		}, [3]string{"platform/external.yaml:9:12 SCHEMA", "platform/external.yaml:9:12 SCHEMA", internal}},
		{"bundles is empty", nil, func(t *testing.T, files map[string]string) {
			at := strings.Index(files[external], "  bundles:\n")
			files[external] = files[external][:at] + "  bundles: {}\n"
		}, [3]string{"platform/external.yaml:9:12 SCHEMA", "platform/external.yaml:9:12 SCHEMA", internal}},
		{"a bundle without a value", nil, func(t *testing.T, files map[string]string) {
			change(t, files, external, "finance: { groups: [billing] }", "finance:")
		}, [3]string{"platform/external.yaml:10:13 SCHEMA", "platform/external.yaml:10:13 SCHEMA", internal}},
		{"files that nothing names", nil, func(t *testing.T, files map[string]string) {
			files["groups/billing/x.yaml"], files["groups/sales/x.yaml"] = "x: 1\n", "x: 1\n"
		}, [3]string{
			finance + "\ngroups/billing/x.yaml:1:1 FILE_UNUSED\ngroups/sales/x.yaml:1:1 FILE_UNUSED",
			trade + "\ngroups/billing/x.yaml:1:1 FILE_UNUSED\ngroups/sales/x.yaml:1:1 FILE_UNUSED",
			internal + "\ngroups/billing/x.yaml:1:1 FILE_UNUSED\ngroups/sales/x.yaml:1:1 FILE_UNUSED",
		}},
		{"files that nothing names, one source per group", sourcePerGroup, func(t *testing.T, files map[string]string) {
			files["groups/billing/x.yaml"], files["groups/sales/x.yaml"] = "x: 1\n", "x: 1\n"
		}, [3]string{finance + "\ngroups/billing/x.yaml:1:1 FILE_UNUSED", trade + "\ngroups/sales/x.yaml:1:1 FILE_UNUSED", internal}},
		{"the route chain of another API", nil, func(t *testing.T, files map[string]string) {
			files[billing] += "    other:\n      host: other.example.com\n      upstream: http://10.0.0.9\n      labels: { exposure: internal }\n      routes: [{ path: /x, drop: [waf] }]\n"
			change(t, files, "platform/internal.yaml", "groups: [ops]", "groups: [ops, billing]")
			change(t, files, sales, "      labels:", "      routes: [{ path: /x, drop: [waf] }]\n      labels:")
		}, [3]string{finance, "groups/sales/group.yaml:11:35 RESOLVE_DROP_UNKNOWN", "groups/billing/group.yaml:17:35 RESOLVE_DROP_UNKNOWN"}},
		{"a plan of another API", nil, func(t *testing.T, files map[string]string) {
			files[billing] += "    other: { host: other.example.com, upstream: http://10.0.0.9, plans: { gold: { rateLimit: { requests: 0, per: 1s } } } }\n"
		}, [3]string{"groups/billing/group.yaml:13:106 PLAN_RATE_LIMIT", trade, internal}},
		{"bindings that contradict each other", nil, func(t *testing.T, files map[string]string) {
			for _, name := range []string{"a", "b"} {
				files["platform/"+name+".yaml"] = header + "kind: PolicyBinding\nmetadata: { name: " + name + " }\nspec:\n  selector: { exposure: internal }\n  reason: An example\n" +
					"  require: [{ ref: spg-rate-limit@1, config: { requests: 5, per: " + map[string]string{"a": "1s", "b": "1m"}[name] + " } }]\n"
			}
		}, [3]string{finance, trade, "platform/b.yaml:7:66 RESOLVE_CONFLICT"}},
		{"a category in a binding of the platform", nil, func(t *testing.T, files map[string]string) {
			files["platform/a.yaml"] = header + "kind: PolicyBinding\nmetadata: { name: a }\nspec: { selector: { exposure: internal }, reason: x, require: [{ category: authentication, oneOf: [spg-ip-allow-list@1] }] }\n"
		}, [3]string{"platform/a.yaml:4:100 BINDING_ONEOF_CATEGORY", "platform/a.yaml:4:100 BINDING_ONEOF_CATEGORY", "platform/a.yaml:4:100 BINDING_ONEOF_CATEGORY"}},
		{"a category in a binding of a group above", nil, func(t *testing.T, files map[string]string) {
			files["groups/orders/group.yaml"] = strings.Replace(groupText("sales/orders", "http://10.0.0.9", "partner"), "  owner: orders@example.com\n", "", 1)
			change(t, files, external, "trade: { groups: [sales] }", "trade: { groups: [sales/orders] }")
			files[sales] += "  policyBindings: { a: { selector: {}, reason: x, require: [{ category: authentication, oneOf: [spg-ip-allow-list@1] }] } }\n"
		}, [3]string{finance, "groups/sales/group.yaml:13:97 BINDING_ONEOF_CATEGORY", internal}},
		{"a contract that ends soon", nil, func(t *testing.T, files map[string]string) {
			change(t, files, sales, "      labels:", "      plans: { gold: { rateLimit: { requests: 1, per: 1s } } }\n      labels:")
			files["groups/sales/c.yaml"] = contract("client: billing:billing-app, api: sales:main, plan: gold, expires: 2027-06-20")
		}, [3]string{finance, trade + "\ngroups/sales/c.yaml:3:76 CONTRACT_EXPIRING\n" + unenforced, internal}},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := renderRepo(t)
			c.edit(t, files)
			writeRepo(t, files)
			sources := c.sources
			if sources == nil {
				sources = oneSource
			}
			o := renderOptions(t, sources)
			for i, target := range []Target{{"external", "finance"}, {"external", "trade"}, {"internal", ""}} {
				if got := rendered(o, target.Gateway, target.Bundle); got != c.want[i] {
					t.Errorf("%v:\ngot\n%s\nwant\n%s", target, got, c.want[i])
				}
			}
		})
	}
}

// Without bundles, a gateway contains the groups that apis.groups lists, or
// every one.
func TestRenderScopeWithoutBundles(t *testing.T) {
	files := renderRepo(t)
	external := files["platform/external.yaml"]
	files["platform/external.yaml"] = external[:strings.Index(external, "  bundles:\n")]
	files["groups/orders/group.yaml"] = strings.Replace(groupText("slaes/orders", "http://10.0.0.9", "partner"), "  owner: orders@example.com\n", "", 1)
	writeRepo(t, files)
	o := renderOptions(t, oneSource)
	if got, want := rendered(o, "external", ""), "groups/orders/group.yaml:3:19 GROUP_MISSING"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A source bound to a group above those that a run renders can hold a part of
// one of them, so a file in it that is no YAML counts.
func TestRenderScopeOfBoundSource(t *testing.T) {
	const broken = "groups/sales/orders/returns/group.yaml:2:1 LOAD_YAML"
	for _, c := range []struct {
		name            string
		groups, bundles string // of the gateway external
		selected        []string
		bundle, want    string
	}{
		{"by a bundle", "", "{ groups: [sales/orders] }", nil, "orders", broken},
		{"by apis.groups", ", groups: [sales/orders]", "", nil, "", broken},
		{"by --group", "", "", []string{"sales/orders"}, "", broken},
		{"not at all", ", groups: [ops]", "", nil, "", "renders "},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := renderRepo(t)
			external := files["platform/external.yaml"]
			files["platform/external.yaml"] = external[:strings.Index(external, "  bundles:\n")]
			change(t, files, "platform/external.yaml", ", groups: [billing, sales]", c.groups)
			if c.bundles != "" {
				files["platform/external.yaml"] += "  bundles: { orders: " + c.bundles + ", rest: { groups: [billing] } }\n"
			}
			change(t, files, "groups/billing/group.yaml", "exposure: partner", "exposure: internal")
			files["groups/sales/group.yaml"] = header + "kind: Group\nmetadata: { name: sales }\nspec: { owner: sales@example.com }\n"
			files["groups/sales/orders/group.yaml"] = header + "kind: Group\nmetadata: { name: sales/orders }\nspec: {}\n"
			files["groups/sales/orders/returns/group.yaml"] = "x: [\n"
			writeRepo(t, files)
			o := renderOptions(t, sourcePerGroup)
			o.Groups = c.selected
			if got := rendered(o, "external", c.bundle); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// A finding about a gateway counts for that gateway and that bundle only,
// also where two of them serve the same API.
func TestRenderScopeOfTwoBundles(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/validate/gateway-service-missing-overlap/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	text := header + "kind: GatewayOverride\nmetadata: { gateway: main, bundle: finance }\nspec: { policyContainers: [spg-oas-validation] }\n"
	if err := os.WriteFile("platform/gateways/main.finance.yaml", []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	o := renderOptions(t, oneSource)
	for bundle, want := range map[string]string{
		"finance": "renders billing:invoices",
		"more":    "groups/billing/group.yaml:8:132 GATEWAY_SERVICE_MISSING",
	} {
		if got := rendered(o, "main", bundle); got != want {
			t.Errorf("%s: got %s, want %s", bundle, got, want)
		}
	}
}

func TestRenderScopeOfTwoGateways(t *testing.T) {
	t.Chdir("../../testdata/validate/gateway-service-missing-gateways/repo")
	o := renderOptions(t, oneSource)
	for gateway, want := range map[string]string{
		"main": "groups/billing/group.prod.yaml:4:49 GATEWAY_SERVICE_MISSING",
		"b":    "groups/billing/group.yaml:8:132 GATEWAY_SERVICE_MISSING",
	} {
		if got := rendered(o, gateway, ""); got != want {
			t.Errorf("%s: got %s, want %s", gateway, got, want)
		}
	}
}

// What a preview renders and reports (spec 003, Command, Preview).
func TestRenderPreview(t *testing.T) {
	files := renderRepo(t)
	change(t, files, "platform/external.yaml", "groups: [billing, sales]", "groups: [billing]")
	files["groups/sales/orders/group.yaml"] = strings.Replace(groupText("sales/orders", "http://10.0.0.9", "internal"), "  owner: orders@example.com\n", "", 1)
	change(t, files, "platform/internal.yaml", "groups: [ops]", "groups: [ops, sales]")
	files["groups/ops/c.yaml"] = header + "kind: Contract\nspec: { client: sales/orders:orders-app, api: ops:main, plan: gold }\n"
	change(t, files, "groups/ops/group.yaml", "      labels:", "      plans: { gold: { rateLimit: { requests: 1, per: 1s } } }\n      labels:")
	files["groups/ops/o.yaml"] = header + "kind: GroupOverride\nmetadata: { group: ops, environment: test }\nspec: { apis: { main: { host: ops-test.example.com } } }\n"
	files["pipe/b.yaml"] = header + "kind: PolicyBinding\nmetadata: { name: b }\nspec: { selector: {}, reason: x, require: [{ ref: spg-size-limit@1, config: { maxRequestBytes: 100 } }] }\n"
	writeRepo(t, files)
	unenforced := "\ngroups/ops/group.yaml:11:7 RESOLVE_CONTRACTS_UNENFORCED"
	all, ops := "renders ops:main sales/orders:main"+unenforced, "renders ops:main"+unenforced
	notListed := "platform/external.yaml:5:44 GATEWAY_GROUP_NOT_LISTED"
	for _, c := range []struct {
		name            string
		gateway, bundle string
		edit            func(*Options)
		want            string
		full            bool
	}{
		{"everything", "internal", "", func(*Options) {}, all, true},
		{"a group", "internal", "", func(o *Options) { o.Groups = []string{"sales"} }, "renders sales/orders:main", false},
		{"every group", "internal", "", func(o *Options) { o.Groups = []string{"sales", "ops", "billing"} }, all, false},
		{"a group of another gateway", "internal", "", func(o *Options) { o.Groups = []string{"billing"} }, "renders ", false},
		{"the whole bundle trade", "external", "trade", func(*Options) {}, notListed, true},
		{"a group that is not listed", "external", "trade", func(o *Options) { o.Groups = []string{"sales"} }, notListed, false},
		{"a group next to it", "external", "trade", func(o *Options) { o.Groups = []string{"billing"} }, "renders ", false},
		{"a piped binding", "internal", "", func(o *Options) { o.Piped = []string{"pipe/b.yaml"} }, all, false},
		{"only the platform as context", "external", "finance", func(o *Options) { o.Platform = true }, "renders billing:main\ngroups/billing/group.yaml:6:14 SCOPE_UNCHECKED\ngroups/billing/group.yaml:9:13 SCOPE_UNCHECKED", false},
		{"no changed file", "internal", "", changedTo(""), "renders ", false},
		{"a changed group", "internal", "", changedTo("groups/ops/group.yaml"), ops, false},
		{"a changed group with a client", "internal", "", changedTo("groups/sales/orders/group.yaml"), all, false},
		{"a changed contract", "internal", "", changedTo("groups/ops/c.yaml"), ops, false},
		{"a changed override for another environment", "internal", "", changedTo("groups/ops/o.yaml"), "renders ", false},
		{"a changed environment", "internal", "", changedTo("platform/prod.yaml"), all, false},
		{"another changed environment", "internal", "", changedTo("platform/test.yaml"), "renders ", false},
		{"a changed gateway", "internal", "", changedTo("platform/external.yaml"), all, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := renderOptions(t, oneSource)
			c.edit(&o)
			if got := rendered(o, c.gateway, c.bundle); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			c.edit(&o) // the list of changed files is read once
			if r, err := Render(o, Target{c.gateway, c.bundle}); err != nil || r.Partial == c.full {
				t.Errorf("partial %t, error %v", r.Partial, err)
			}
		})
	}
}

// An error in a group that a preview does not select does not stop it.
func TestRenderPreviewOfOneGroup(t *testing.T) {
	files := renderRepo(t)
	change(t, files, "platform/internal.yaml", "{ selector: { exposure: internal }, groups: [ops] }", "{ selector: {} }")
	change(t, files, "groups/sales/group.yaml", "host: sales.example.com", "host: 5")
	writeRepo(t, files)
	for group, want := range map[string]string{"ops": "renders ops:main", "sales": "groups/sales/group.yaml:9:13 SCHEMA"} {
		o := renderOptions(t, oneSource)
		o.Groups = []string{group}
		if got := rendered(o, "internal", ""); got != want {
			t.Errorf("--group %s: got %s, want %s", group, got, want)
		}
	}
}

func changedTo(lines string) func(*Options) {
	return func(o *Options) { o.Changed, o.HasChanged, o.Stdin = "-", true, strings.NewReader(lines) }
}

// Which gateway and bundle a run takes, and what it says otherwise (spec
// 003, Command, Gateway and bundle).
func TestRenderTarget(t *testing.T) {
	full := renderRepo(t)
	edited := func(edit func(files map[string]string)) map[string]string {
		files := maps.Clone(full)
		edit(files)
		return files
	}
	external, internal := "platform/external.yaml", "platform/internal.yaml"
	noMap := full[external][:strings.Index(full[external], "  bundles:\n")]
	for _, c := range []struct {
		name            string
		files           map[string]string
		gateway, bundle string
		want            string
	}{
		{"none given", full, "", "", "exit 2: --gateway is required: the inputs hold the gateways external, internal"},
		{"unknown gateway", full, "mian", "", `exit 2: unknown value "mian" for --gateway: the inputs hold the gateways external, internal`},
		{"no bundle given", full, "external", "", "exit 2: --bundle is required: gateway external has the bundles finance, trade"},
		{"unknown bundle", full, "external", "finanze", `exit 2: unknown value "finanze" for --bundle: gateway external has the bundles finance, trade`},
		{"no bundles", full, "internal", "finance", `exit 2: unknown value "finance" for --bundle: gateway internal has no bundles`},
		{"both unknown", full, "mian", "finanze", `exit 2: unknown value "mian" for --gateway: the inputs hold the gateways external, internal`},
		{"no gateway", edited(func(files map[string]string) { delete(files, external); delete(files, internal) }), "", "", "exit 2: no Gateway is among the inputs, so there is nothing to render"},
		{"one gateway", edited(func(files map[string]string) { delete(files, external) }), "", "", "renders ops:main"},
		{"one gateway, unknown", edited(func(files map[string]string) { delete(files, external) }), "x", "", `exit 2: unknown value "x" for --gateway: the inputs hold the gateway internal`},
		{"a gateway without a name", edited(func(files map[string]string) {
			delete(files, external)
			files["platform/x.yaml"] = strings.Replace(full[internal], "{ name: internal }", "{}", 1)
		}), "", "", "platform/x.yaml:3:1 SCHEMA"},
		{"one bundle", edited(func(files map[string]string) {
			change(t, files, external, "    trade: { groups: [sales] }\n", "")
			delete(files, internal)
			change(t, files, external, "groups: [billing, sales]", "groups: [billing]")
		}), "", "", "renders billing:main"},
		{"one bundle, unknown", edited(func(files map[string]string) { change(t, files, external, "    trade: { groups: [sales] }\n", "") }), "external", "trade", `exit 2: unknown value "trade" for --bundle: gateway external has the bundle finance`},
		{"bundles is no map", edited(func(files map[string]string) { files[external] = noMap + "  bundles: 5\n" }), "external", "", "platform/external.yaml:9:12 SCHEMA"},
		{"bundles is no map, one given", edited(func(files map[string]string) { files[external] = noMap + "  bundles: 5\n" }), "external", "finance", "platform/external.yaml:9:12 SCHEMA"},
		{"one of two bundles without a value", edited(func(files map[string]string) {
			change(t, files, external, "finance: { groups: [billing] }", "finance:")
		}), "external", "", "exit 2: --bundle is required: gateway external has the bundles finance, trade"},
		{"bundles is empty", edited(func(files map[string]string) { files[external] = noMap + "  bundles: {}\n" }), "external", "", "platform/external.yaml:9:12 SCHEMA"},
		{"spec is no map", edited(func(files map[string]string) {
			files[external] = header + "kind: Gateway\nmetadata: { name: external }\nspec: 5\n"
		}), "external", "finance", "platform/external.yaml:4:7 SCHEMA"},
		{"an environment with an error", edited(func(files map[string]string) {
			change(t, files, "platform/prod.yaml", "symplegate.org/v1alpha1", "symplegate.org/v1")
		}), "internal", "", "platform/prod.yaml:1:13 SCHEMA"},
		{"two documents of one name", edited(func(files map[string]string) {
			files["platform/x.yaml"] = files[internal]
		}), "internal", "", "platform/x.yaml:3:19 LOAD_DUPLICATE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			writeRepo(t, c.files)
			if got := rendered(renderOptions(t, oneSource), c.gateway, c.bundle); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// A Gateway that -f replaces counts as piped, and its old bundles are gone.
func TestRenderTargetReplaced(t *testing.T) {
	files := renderRepo(t)
	external := files["platform/external.yaml"]
	files["pipe/external.yaml"] = external[:strings.Index(external, "  bundles:\n")]
	writeRepo(t, files)
	o := renderOptions(t, oneSource)
	o.Piped = []string{"pipe/external.yaml"}
	if got, want := rendered(o, "external", ""), "renders billing:main sales:main"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A file that cannot be parsed counts if it can hold a rendered group.
func TestRenderFilesUnparsable(t *testing.T) {
	files := renderRepo(t)
	files["groups/billing/x.yaml"], files["groups/sales/x.yaml"] = "x: [\n", "x: [\n"
	writeRepo(t, files)
	r, err := Render(renderOptions(t, sourcePerGroup), Target{"external", "finance"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Files, "groups/billing/x.yaml") || slices.Contains(r.Files, "groups/sales/x.yaml") {
		t.Errorf("got %q", r.Files)
	}
}

// What a run counts as its files, and what it says it renders.
func TestRenderFiles(t *testing.T) {
	files := renderRepo(t)
	files["groups/billing/x.yaml"] = header + "kind: GroupOverride\nmetadata: { group: billing, environment: test }\nspec: {}\n"
	files["platform/r.yaml"] = header + "kind: Ruleset\nmetadata: { name: r }\nspec: { selectr: {} }\n"
	files["pipe.yaml"] = files["groups/sales/group.yaml"]
	writeRepo(t, files)
	o := renderOptions(t, oneSource)
	o.Piped = []string{"pipe.yaml"}
	r, err := Render(o, Target{"external", "finance"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"groups/billing/group.yaml", "pipe.yaml", "platform/definitions/0.yaml", "platform/definitions/1.yaml", "platform/definitions/2.yaml", "platform/exposure.yaml", "platform/external.yaml", "platform/prod.yaml"}
	if !slices.Equal(r.Files, want) {
		t.Errorf("got %q, want %q", r.Files, want)
	}
	if r.Gateway != "external" || r.Bundle != "finance" || r.Environment != "prod" || !r.Partial {
		t.Errorf("got %+v", r)
	}
}

// What a gateway does not take of a finished bundle, with the names, the
// position and the suffix of each message.
func TestLimits(t *testing.T) {
	files := renderRepo(t)
	files["platform/external.yaml"] = strings.Replace(files["platform/external.yaml"], "  envoy: { ", "  envoy: { maxSubscriptions: 60, ", 1)
	files["platform/internal.prod.yaml"] = header + "kind: GatewayOverride\nmetadata: { gateway: internal, environment: prod }\nspec: { agent: { image: \"registry.example.com/agent:0.4.0-rc.2\", digest: \"sha256:" + strings.Repeat("b", 64) + "\" } }\n"
	writeRepo(t, files)
	format := bundle.Feature{Name: "formatVersion 1", Since: "0.1.0"}
	for _, c := range []struct {
		name, gateway, bundle string
		b                     Finished
		want                  string
	}{
		{"all at their limit", "external", "finance", Finished{Files: 10000, Bytes: 67108864, Watched: 60, Needs: format, Version: "0.1.0"}, ""},
		{"no version", "internal", "", Finished{Needs: format}, ""},
		{"bytes", "external", "finance", Finished{Bytes: 67108865, Needs: format},
			"platform/external.yaml:10:5 error BUNDLE_SIZE bundles.finance: the files of the bundle have 67108865 bytes, the agent accepts 67108864 (in prod/finance)"},
		{"files", "internal", "", Finished{Files: 10001, Needs: format},
			"platform/internal.yaml:5:3 error BUNDLE_SIZE apis: the bundle has 10001 files, the agent accepts 10000 (in prod)"},
		{"both", "internal", "", Finished{Files: 10001, Bytes: 67108865, Needs: format},
			"platform/internal.yaml:5:3 error BUNDLE_SIZE apis: the bundle has 10001 files, the agent accepts 10000 (in prod)\n" +
				"platform/internal.yaml:5:3 error BUNDLE_SIZE apis: the files of the bundle have 67108865 bytes, the agent accepts 67108864 (in prod)"},
		{"watched files", "external", "finance", Finished{Watched: 61, Needs: format},
			"platform/external.yaml:7:30 error RENDER_SUBSCRIPTIONS envoy.maxSubscriptions: too low for the 61 xDS files that Envoy reads (in prod/finance)"},
		{"watched files by default", "internal", "", Finished{Watched: 61, Needs: format},
			"platform/internal.yaml:7:3 error RENDER_SUBSCRIPTIONS envoy: the default of maxSubscriptions is too low for the 61 xDS files that Envoy reads (in prod)"},
		{"a later feature", "external", "trade", Finished{Needs: bundle.Feature{Name: "x", Since: "0.10.0"}, Version: "0.10.0"},
			"platform/external.yaml:8:19 error BUNDLE_AGENT_VERSION agent.image: agent 0.1.0 is too old, x needs at least 0.10.0 (in prod/trade)"},
		{"a later spg", "external", "trade", Finished{Needs: format, Version: "0.3.0"},
			"platform/external.yaml:8:19 warning BUNDLE_AGENT_BEHIND agent.image: agent 0.1.0 is older than spg 0.3.0, upgrade the agents first (in prod/trade)"},
		{"a candidate of a later spg", "internal", "", Finished{Needs: format, Version: "0.4.0-rc.10"},
			"platform/internal.prod.yaml:4:25 warning BUNDLE_AGENT_BEHIND agent.image: agent 0.4.0-rc.2 is older than spg 0.4.0-rc.10, upgrade the agents first (in prod)"},
		{"the release after the candidate", "internal", "", Finished{Needs: bundle.Feature{Name: "x", Since: "0.4.0"}, Version: "0.4.0"},
			"platform/internal.prod.yaml:4:25 warning BUNDLE_AGENT_BEHIND agent.image: agent 0.4.0-rc.2 is older than spg 0.4.0, upgrade the agents first (in prod)"},
		{"the spg of the candidate", "internal", "", Finished{Needs: bundle.Feature{Name: "x", Since: "0.4.0"}, Version: "0.4.0-rc.2"}, ""},
		{"a feature after the candidate", "internal", "", Finished{Needs: bundle.Feature{Name: "x", Since: "0.4.0-rc.3"}, Version: "0.4.0"},
			"platform/internal.prod.yaml:4:25 error BUNDLE_AGENT_VERSION agent.image: agent 0.4.0-rc.2 is too old, x needs at least 0.4.0-rc.3 (in prod)"},
		{"an earlier spg", "internal", "", Finished{Needs: format, Version: "0.3.0"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, err := Render(renderOptions(t, []string{"groups"}), Target{Gateway: c.gateway, Bundle: c.bundle})
			if err != nil || len(r.Slices) == 0 {
				t.Fatal(err, r)
			}
			var got []string
			for _, f := range r.Limits(c.b) {
				got = append(got, fmt.Sprintf("%s:%d:%d %s %s %s", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message))
			}
			if s := strings.Join(got, "\n"); s != c.want {
				t.Errorf("got\n%s\nwant\n%s", s, c.want)
			}
		})
	}
}
