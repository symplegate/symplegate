package model

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/source"
)

func TestLeftOut(t *testing.T) {
	for _, c := range []struct {
		kind     Kind
		location string
		want     string
	}{
		{KindGroup, "spec.apis.inv.host", "spec.apis.inv"},
		{KindGroup, "spec.apis.inv", "spec.apis.inv"},
		{KindGroup, "spec.apis", "spec.apis"},
		{KindGroup, "spec.apis.inv.routes.1.path", "spec.apis.inv.routes.1"},
		{KindGroup, "spec.apis.inv.routes.1.policies.0.config.x", "spec.apis.inv.routes.1.policies.0"},
		{KindGroup, "spec.apis.inv.policies.0.config.x", "spec.apis.inv.policies.0"},
		{KindGroup, "spec.policies.audit.config", "spec.policies.audit"},
		{KindGroup, "spec.rulesets.r.selector.x", "spec.rulesets.r"},
		{KindGroup, "spec.clients.a.credential.version", "spec.clients.a"},
		{KindGroup, "spec.apis.inv.plans.gold.rateLimit", "spec.apis.inv.plans.gold"},
		{KindGroup, "spec.apis.inv.labels.Team", "spec.apis.inv"},
		{KindGroup, "spec.policyBindings.b.require.2.ref", "spec.policyBindings.b.require.2"},
		{KindGroup, "spec.policyBindings.b.place.0.ref", "spec.policyBindings.b"},
		{KindGroup, "spec.exemptions.e.replacement.config", "spec.exemptions.e.replacement"},
		{KindGroup, "spec.exemptions.e.scope.api", "spec.exemptions.e"},
		{KindGroup, "spec.rulesets.r.rules.x.check", "spec.rulesets.r.rules.x"},
		{KindGroup, "spec.owner", "spec.owner"},
		{KindGroup, "metadata.labels.x", "metadata.labels.x"},
		{KindGroupOverride, "spec.clients.a.credential.version", "spec.clients.a"},
		{KindContract, "spec.expires", "spec.expires"},
		{KindEnvironment, "spec.trust.signers.1.keyless.issuer", "spec.trust.signers.1"},
		{KindEnvironment, "spec.secretStore.auth.role", "spec.secretStore.auth.role"},
		{KindPolicy, "spec.config.x", "spec"},
		{KindPolicyBinding, "spec.require.0.phase", "spec.require.0"},
		{KindPolicyBinding, "spec.selector.x", "spec"},
		{KindExemption, "spec.replacement.ref", "spec.replacement"},
		{KindExemption, "spec.scope.api", "spec"},
		{KindRuleset, "spec.selector.x", "spec"},
		{KindPolicy, "spec", "spec"},
		{KindRuleset, "spec.rules.x.message", "spec.rules.x"},
		{KindPolicyDefinition, "spec.interface.configSchema", "spec.interface.configSchema"},
		{KindGroup, "", ""},
	} {
		var loc []string
		if c.location != "" {
			loc = strings.Split(c.location, ".")
		}
		if got := strings.Join(LeftOut(c.kind, loc), "."); got != c.want {
			t.Errorf("LeftOut(%s, %s) = %s, want %s", c.kind, c.location, got, c.want)
		}
	}
	unknown := Unknown([][]string{{"spec", "apis", "inv"}})
	for loc, want := range map[string]bool{"spec.apis.inv": true, "spec.apis.inv.host": true, "spec.apis": false, "spec.apis.invoices": false} {
		if unknown(strings.Split(loc, ".")) != want {
			t.Errorf("unknown(%s) != %t", loc, want)
		}
	}
}

func decode(t *testing.T, kind Kind, text string, leftOut ...string) any {
	t.Helper()
	docs, problems := source.Parse("r.yaml", []byte("apiVersion: gatewright.org/v1alpha1\nkind: "+string(kind)+"\n"+text))
	if len(problems) > 0 || len(docs) != 1 {
		t.Fatalf("%v", problems)
	}
	var out [][]string
	for _, l := range leftOut {
		out = append(out, LeftOut(kind, strings.Split(l, ".")))
	}
	return Decode(Source{Kind: kind, ID: Identity{Kind: kind, Name: "billing"}, Root: docs[0].Root, Unknown: Unknown(out)})
}

func TestDecodeGroup(t *testing.T) {
	g := decode(t, KindGroup, `metadata: { name: billing, labels: { team: b } }
spec:
  owner: o@example.com
  clients:
    a: {}
    b: { clientId: b-2024, credential: { path: kv/b, version: 2.0 } }
  apis:
    inv:
      host: inv.example.com
      upstream: https://inv
      environments: [test]
      plans:
        gold: { rateLimit: { requests: 100, per: 1s } }
      routes:
        - path: /a
          methods: [GET, POST]
          drop: [x]
      policies:
        - { ref: jwt@1, config: { issuer: https://login } }
    broken:
      host: 5
`, "spec.apis.broken.host").(*Group)
	if g.Path != "billing" || g.Owner.V != "o@example.com" || g.Labels.V["team"].V != "b" || g.Name.V != "billing" {
		t.Errorf("header %+v", g.Header)
	}
	a, b := g.Clients.V["a"], g.Clients.V["b"]
	if a.EffectiveID() != "a" || b.EffectiveID() != "b-2024" || a.Name != "a" || a.Key.Line != 7 {
		t.Errorf("clients %+v %+v", a, b)
	}
	if v := b.Credential.V.Version; !v.Set() || v.V != 2 || v.Path != "clients.b.credential.version" {
		t.Errorf("credential.version %+v", v)
	}
	if a.Credential.Node != nil || a.Credential.V == nil || a.Credential.V.Version.Set() {
		t.Error("a client without credential")
	}
	inv := g.APIs.V["inv"]
	if inv.Unknown || inv.Host.V != "inv.example.com" || !inv.In("test") || inv.In("prod") {
		t.Errorf("api %+v", inv)
	}
	r := inv.Routes.V[0]
	if r.RoutePath.V != "/a" || r.Path != "apis.inv.routes[0]" || len(r.Methods.V) != 2 || r.Methods.V[1].Path != "apis.inv.routes[0].methods[1]" || r.Drop.V[0].V != "x" {
		t.Errorf("route %+v", r)
	}
	if rl, _ := inv.Plans.V["gold"].RateLimit.V.(map[string]any); rl["requests"] != int64(100) {
		t.Errorf("rateLimit %v", inv.Plans.V["gold"].RateLimit.V)
	}
	if e := inv.Policies.V[0]; e.Ref.V != "jwt@1" || e.Config.V.(map[string]any)["issuer"] != "https://login" {
		t.Errorf("entry %+v", e)
	}
	broken := g.APIs.V["broken"]
	if !broken.Unknown || !broken.Host.Unknown || broken.Host.Set() {
		t.Errorf("an API with a SCHEMA finding is not unknown: %+v", broken)
	}
	if g.APIs.Unknown || g.Clients.Unknown {
		t.Error("the maps around it are unknown")
	}
}

// The keys of the overrides that hold what a finding leaves out, at any depth.
func TestDecodeOverridesOut(t *testing.T) {
	c := decode(t, KindContract, `spec: {overrides: {a: 1, b: x, c: {d: {e: 1}}, f: [1, {g: 1}], h: [1]}}`,
		"spec.overrides.b", "spec.overrides.c.d.e", "spec.overrides.f.1.g").(*Contract)
	if want := map[string]bool{"b": true, "c": false, "f": false}; !maps.Equal(c.OverridesOut, want) {
		t.Errorf("got %v, want %v", c.OverridesOut, want)
	}
	if c := decode(t, KindContract, `spec: {overrides: [1]}`).(*Contract); len(c.OverridesOut) > 0 {
		t.Errorf("a list has %v", c.OverridesOut)
	}
}

func TestDecodeKeepsWrongTypesUnknown(t *testing.T) {
	g := decode(t, KindGroup, "metadata: { name: billing }\nspec:\n  owner: [x]\n  clients: 5\n").(*Group)
	if !g.Owner.Unknown || g.Owner.Set() || !g.Clients.Unknown || g.Clients.V != nil {
		t.Errorf("owner %+v clients %+v", g.Owner, g.Clients)
	}
}

func TestDecodePlatformKinds(t *testing.T) {
	p := decode(t, KindPolicy, "metadata: { name: audit }\nspec: { ref: audit-log@1, directions: [response] }\n").(*Policy)
	if p.Spec.Name != "audit" || p.Spec.Ref.V != "audit-log@1" || p.Spec.Path != "spec" || p.Spec.Directions.V[0].Path != "directions[0]" {
		t.Errorf("policy %+v", p.Spec)
	}
	d := decode(t, KindPolicyDefinition, `metadata: { name: rate-limit, version: 1.2.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    capabilities: [can-reject, { name: reads-body, when: config.body }]
    configSchema: true
  implementation: { type: extProc, service: rl, timeout: 1s, onFailure: deny, local: { image: r/rl:1, digest: sha256:x, resources: { cpu: 0.5 } } }
`).(*PolicyDefinition)
	caps := d.Interface.V.Capabilities.V
	if d.Version.V != "1.2.0" || len(caps) != 2 || caps[0].CapabilityName.V != "can-reject" || caps[0].Unknown || caps[1].When.V != "config.body" {
		t.Errorf("definition %+v %+v", d.Interface.V, caps)
	}
	if d.Interface.V.ConfigSchema.V != true || d.Implementation.V.Local.V.Resources.V.CPU.V != 0.5 {
		t.Error("configSchema or resources")
	}
	e := decode(t, KindEnvironment, "metadata: { name: prod }\nspec:\n  secretStore: { type: vault, address: https://v, auth: { method: kubernetes } }\n  trust:\n    signers: [{ name: ci, publicKey: k }, { name: 5 }]\n    verify: { bundle: { signers: [ci] } }\n", "spec.trust.signers.1.name").(*Environment)
	signers := e.Trust.V.Signers.V
	if e.SecretStore.V.Type.V != "vault" || signers[0].SignerName.V != "ci" || signers[0].Unknown || !signers[1].Unknown || e.Trust.V.Verify.V["bundle"].Signers.V[0].V != "ci" {
		t.Errorf("environment %+v", e)
	}
	c := decode(t, KindContract, "spec: { client: a:b, api: c:d, plan: gold, expires: 2027-12-31, suspended: true, overrides: { requests: 5 } }\n").(*Contract)
	if c.Plan.V != "gold" || c.Expires.V != "2027-12-31" || !c.Suspended.V || c.Overrides.V.(map[string]any)["requests"] != int64(5) {
		t.Errorf("contract %+v", c)
	}
	if got := slices.Sorted(func(yield func(string) bool) {
		for k := range decode(t, KindRuleset, "metadata: { name: r }\nspec: { rules: { a: { check: x }, b: { builtin: openapi-breaking } } }\n").(*Ruleset).Spec.Rules.V {
			if !yield(k) {
				return
			}
		}
	}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("rules %v", got)
	}
}

func TestCompareVersions(t *testing.T) {
	vs := []string{"1.10.0", "x", "1.9.0", "2.0.0", "01.0.0", "1.9.10"}
	slices.SortFunc(vs, CompareVersions)
	if want := []string{"01.0.0", "x", "1.9.0", "1.9.10", "1.10.0", "2.0.0"}; !slices.Equal(vs, want) {
		t.Errorf("%v, want %v", vs, want)
	}
}
