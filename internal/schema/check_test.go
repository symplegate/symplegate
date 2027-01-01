package schema

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/load"
)

// checkDoc loads one resource file and returns the findings of Check as
// "line:column message".
func checkDoc(t *testing.T, doc string) []string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "r.yaml")
	if err := os.WriteFile(file, []byte(strings.TrimLeft(doc, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := load.ParsePlatform(file)
	if err != nil {
		t.Fatal(err)
	}
	res, err := load.Load([]load.Input{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) > 0 {
		t.Fatalf("load findings: %v", res.Findings)
	}
	var vs []Violation
	for _, r := range res.Resources {
		v, err := Check(r)
		if err != nil {
			t.Fatal(err)
		}
		vs = append(vs, v...)
	}
	slices.SortStableFunc(vs, func(a, b Violation) int {
		return cmp.Or(cmp.Compare(a.Position.Line, b.Position.Line), cmp.Compare(a.Position.Column, b.Position.Column), cmp.Compare(a.Message, b.Message))
	})
	var got []string
	for _, v := range vs {
		got = append(got, fmt.Sprintf("%d:%d %s", v.Position.Line, v.Position.Column, v.Message))
	}
	return got
}

const envelope = `
apiVersion: symplegate.org/v1alpha1
`

// group is a valid Group a, as the first document of a file.
const group = `
apiVersion: symplegate.org/v1alpha1
kind: Group
metadata: {name: a}
spec: {owner: a@example.com}
---`

// Parts of the documents of TestCheckPositionsAndMessages.
const (
	api = "kind: Group\nmetadata: {name: a}\nspec:\n  owner: a@example.com\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n"
	def = "kind: PolicyDefinition\nmetadata: {name: d, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [], configSchema: {}}\n"
	ov  = group + envelope + "kind: GroupOverride\nmetadata: {group: a, environment: prod}\nspec:\n"
)

var (
	n63  = strings.Repeat("a", 63)
	n64  = strings.Repeat("a", 64)
	host = n63 + "." + n63 + "." + n63 + "." + n63[:58] + ".com" // 254 characters
)

func TestCheckPositionsAndMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  string
		want []string
	}{
		{"envelope: no map", "- a\n", []string{"1:1 the document must be a map with apiVersion, kind, metadata and spec"}},
		{"envelope: apiVersion missing", "kind: Group\nmetadata: {name: a}\nspec: {}\n", []string{"1:1 apiVersion is missing"}},
		{"envelope: apiVersion wrong", "apiVersion: v1\nkind: Group\nmetadata: {name: a}\nspec: {}\n", []string{"1:13 apiVersion: must be symplegate.org/v1alpha1"}},
		{"envelope: kind missing", envelope + "metadata: {name: a}\nspec: {}\n", []string{"1:1 kind is missing"}},
		{"envelope: kind unknown", envelope + "kind: Widget\nmetadata: {name: a}\nspec: {}\n", []string{"2:7 kind: must be one of Contract, Environment, Exemption, Gateway, GatewayOverride, Group, GroupOverride, LabelDefinition, Policy, PolicyBinding, PolicyDefinition, Ruleset"}},
		{"metadata missing", envelope + "kind: Group\nspec: {}\n", []string{"1:1 metadata is missing"}},
		{"unknown fields", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  zeta: 1\n  alpha: 2\n", []string{"5:3 zeta: unknown field", "6:3 alpha: unknown field"}},
		{"type", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  owner: 5\n", []string{"5:10 owner: must be a string"}},
		{"null in a group", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    a:\n", []string{"6:7 clients.a: must be a map"}},
		{"api missing host", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      upstream: https://x.internal\n", []string{"6:5 apis.x: host is missing"}},
		{"host form and label key", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: X.example.com\n      upstream: ftp://x\n      labels: {Team: a, tier: 1}\n", []string{"7:13 apis.x.host: must be a lower-case DNS name without port, at most 253 characters", "8:17 apis.x.upstream: must be an http or https URL with a host of at most 253 characters, an optional port and an optional path", "9:16 apis.x.labels: key \"Team\" must be a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix symplegate.org/", "9:31 apis.x.labels.tier: must be a string"}},
		{"route", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      routes:\n        - methods: [get, GET, GET]\n        - path: x\n", []string{"10:11 apis.x.routes[0]: path is missing", "10:21 apis.x.routes[0].methods[0]: must be an HTTP method that Envoy accepts, in upper case", "10:31 apis.x.routes[0].methods[2]: the same as apis.x.routes[0].methods[1]", "11:17 apis.x.routes[1].path: must be a path that starts with /"}},
		{"openapi and wsdl", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      openapi: a.yaml\n      wsdl: a.wsdl\n      wsdlVersion: 1.0.0\n", []string{"10:7 apis.x.wsdl: not allowed with openapi"}},
		{"wsdlVersion without wsdl", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      wsdlVersion: 1.0.0\n", []string{"9:20 apis.x: wsdl is required with wsdlVersion"}},
		{"dates", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      lifecycle: {deprecated: 2027-02-30, sunset: \"2027-4-1\"}\n", []string{"9:31 apis.x.lifecycle.deprecated: must be a date in the form YYYY-MM-DD that exists in the calendar", "9:51 apis.x.lifecycle.sunset: must be a date in the form YYYY-MM-DD that exists in the calendar"}},
		{"lifecycle without deprecated", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      lifecycle:\n        sunset: 2027-04-01\n", []string{"9:7 apis.x.lifecycle: deprecated is missing"}},
		{"policy entry", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      policies:\n        - ref: jwt@01\n          category: traffic\n          config: 5\n", []string{"10:16 apis.x.policies[0].ref: must be a definition reference name, name@MAJOR or name@MAJOR.MINOR.PATCH: a name of lower-case letters, digits and hyphens, at most 63 characters, and a version without leading zeros", "11:11 apis.x.policies[0].category: unknown field", "12:19 apis.x.policies[0].config: must be a map"}},
		{"named policy without ref", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  policies:\n    p:\n      config: {}\n", []string{"6:5 policies.p: ref is missing"}},
		{"integer", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    a:\n      credential: {version: 1.0}\n    b:\n      credential: {version: 1.5}\n    c:\n      credential: {version: 99999999999999999999}\n", []string{"9:29 clients.b.credential.version: must be an integer", "11:29 clients.c.credential.version: the value cannot be represented in JSON"}},
		{"not JSON", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x\n      plans:\n        p: {rateLimit: {requests: .inf}}\n", []string{"10:35 apis.x.plans.p.rateLimit.requests: the value cannot be represented in JSON"}},
		{"override forbidden keys and null", group + envelope + "kind: GroupOverride\nmetadata: {group: a, environment: prod}\nspec:\n  policyBindings:\n    b: {}\n  apis:\n    x:\n      plans:\n        p: {rateLimit: {requests: null}}\n      routes:\n        - methods: [GET]\n", []string{"10:3 policyBindings: not allowed in a GroupOverride", "15:35 apis.x.plans.p.rateLimit.requests: must not be null", "17:11 apis.x.routes[0]: path is missing"}},
		{"override null value", group + envelope + "kind: GroupOverride\nmetadata: {group: a, environment: prod}\nspec:\n  owner: null\n", []string{"10:10 owner: must be a string"}},
		{"contract", envelope + "kind: Contract\nmetadata: {name: x}\nspec:\n  client: a:b\n  api: c:d\n  suspended: yes\n  expires: 2027-12-31T00:00:00Z\n", []string{"3:12 metadata.name: unknown field", "4:1 spec: plan is missing", "7:14 suspended: must be true or false", "8:12 expires: must be a date in the form YYYY-MM-DD that exists in the calendar"}},
		{"vault without address", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore:\n    type: vault\n    pathPrefix: kv\n", []string{"6:11 secretStore: address is required with this type", "6:11 secretStore: auth is required with this type"}},
		{"env with fields", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore:\n    type: env\n    pathPrefix: kv\n    address: http://v:99999\n", []string{"7:5 secretStore.pathPrefix: not allowed with this type", "8:5 secretStore.address: not allowed with this type"}},
		{"trust", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore: {type: env}\n  trust:\n    signers:\n      - name: Bad_Name\n        keyless: {issuer: http://x}\n    verify:\n      bundel: {signers: [a]}\n      wasm: {mode: strict}\n", []string{"8:15 trust.signers[0].name: must be a name of lower-case letters, digits and hyphens, at most 63 characters", "9:9 trust.signers[0].keyless: trustedRoot is missing", "9:27 trust.signers[0].keyless.issuer: must be an https URL with a host, an optional port and an optional path", "11:7 trust.verify.bundel: unknown field", "12:20 trust.verify.wasm.mode: must be one of enforce, warn, off"}},
		{"definition", envelope + "kind: PolicyDefinition\nmetadata: {name: d, version: 01.0.0}\nspec:\n  interface:\n    category: security\n    directions: []\n    capabilities: [can-reject, {when: x}, 5, nope]\n    configSchema: {}\n  implementation:\n    type: envoy\n    onFailure: deny\n    local: {image: x}\n", []string{"3:30 metadata.version: must be a version MAJOR.MINOR.PATCH of digits without leading zeros", "6:15 interface.category: must be one of authentication, authorization, validation, traffic, transformation, logging", "7:17 interface.directions: must not be empty", "8:33 interface.capabilities[1]: name is missing", "8:39 interface.capabilities[1].when: must be config. followed by the name of a property", "8:43 interface.capabilities[2]: must be a string or a map", "8:46 interface.capabilities[3]: must be one of reads-body, modifies-headers, modifies-body, logs-metadata, logs-headers, logs-body, reads-secrets, calls-external, can-reject", "11:11 implementation: filter is required with this type", "12:5 implementation.onFailure: not allowed with this type", "13:5 implementation.local: not allowed with this type"}},
		{"wasm and extProc", envelope + "kind: PolicyDefinition\nmetadata: {name: d, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [], configSchema: {}}\n  implementation:\n    type: extProc\n    service: Oas\n    timeout: 1.5s\n    local:\n      image: Registry/x@sha256:abc\n      resources: {cpu: -1, memory: 256MB}\n", []string{"7:11 implementation: onFailure is required with this type", "8:14 implementation.service: must be a name of lower-case letters, digits and hyphens, at most 63 characters", "9:14 implementation.timeout: must be a whole number of ms, s or m, such as 200ms, greater than 0 and shorter than 5m", "10:5 implementation.local: digest is missing", "11:14 implementation.local.image: must be an OCI image reference without digest, such as registry.example.com/team/image:1.0.0", "12:24 implementation.local.resources.cpu: must be greater than 0", "12:36 implementation.local.resources.memory: must be a Kubernetes quantity greater than 0 of at most 64 characters, such as 500m or 256Mi"}},
		{"local without digest", envelope + "kind: PolicyDefinition\nmetadata: {name: d, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [], configSchema: {}}\n  implementation:\n    type: extProc\n    service: oas\n    timeout: 200ms\n    onFailure: deny\n    local:\n      image: registry.internal/oas:1.0.0\n", []string{"11:5 implementation.local: digest is missing"}},
		{"exemption", envelope + "kind: Exemption\nmetadata: {name: e}\nspec:\n  ref: jwt\n  reason: r\n  scope: {api: a:b, client: c:d}\n", []string{"5:8 spec: mode is required with ref", "7:3 scope: api is not allowed with client", "7:3 spec: rule is required with scope.client"}},
		{"exemption without scope target", envelope + "kind: Exemption\nmetadata: {name: e}\nspec:\n  rule: a/b\n  reason: r\n  scope:\n    routes: []\n", []string{"7:3 scope: needs client or api"}},
		{"exemption client without rule", envelope + "kind: Exemption\nmetadata: {name: e}\nspec:\n  ref: jwt\n  mode: skip\n  reason: r\n  scope:\n    client: a:b\n", []string{"8:3 spec: rule is required with scope.client"}},
		{"binding", envelope + "kind: PolicyBinding\nmetadata: {name: b}\nspec:\n  selector: {Exposure: partner, tier: 2}\n  require:\n    - category: auth\n  forbid: {capabilities: [x], other: 1}\n  place:\n    - ref: jwt\n", []string{"4:1 spec: reason is missing", "5:14 selector: key \"Exposure\" must be a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix symplegate.org/", "5:39 selector.tier: must be a string", "7:17 require[0].category: must be one of authentication, authorization, validation, traffic, transformation, logging", "8:27 forbid.capabilities[0]: must be one of reads-body, modifies-headers, modifies-body, logs-metadata, logs-headers, logs-body, reads-secrets, calls-external, can-reject", "8:31 forbid.other: unknown field", "10:7 place[0]: phase is missing"}},
		{"label definition", envelope + "kind: LabelDefinition\nmetadata: {name: exposure}\nspec:\n  values: [a, a, B]\n", []string{"4:1 spec: description is missing", "5:15 values[1]: the same as values[0]", "5:18 values[2]: must be a name of lower-case letters, digits and hyphens, at most 63 characters"}},
		{"ruleset", envelope + "kind: Ruleset\nmetadata: {name: r}\nspec:\n  description: d\n  selector: {}\n  enforce: always\n  rules:\n    a: {check: x, openapi: y.yaml}\n    b: {openapi: y.yaml, target: api}\n    c: {target: api}\n    d: {builtin: openapi-breaking}\n    e: {check: x}\n", []string{"7:12 enforce: must be one of warn, new, all", "9:16 rules.a: message is required with check", "9:19 rules.a.openapi: not allowed with check", "10:26 rules.b.target: not allowed with openapi", "11:5 rules.c: needs check, openapi or builtin", "12:18 rules.d: message is required with builtin", "13:16 rules.e: message is required with check"}},
		{"ruleset without rules", envelope + "kind: Ruleset\nmetadata: {name: r}\nspec:\n  description: d\n  selector: {}\n  enforce: all\n  docs: http://x\n  rules: {}\n", []string{"8:9 docs: must be an https URL with a host", "9:10 rules: must not be empty"}},
		{"metadata name", envelope + "kind: Policy\nmetadata: {labels: {a: b}}\nspec: {ref: jwt@1}\n", []string{"3:1 metadata: name is missing"}},
		{"metadata version", envelope + "kind: PolicyDefinition\nmetadata: {name: d}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [], configSchema: {}}\n  implementation: {type: envoy, filter: f}\n", []string{"3:1 metadata: version is missing"}},
		{"metadata environment", group + envelope + "kind: GroupOverride\nmetadata: {group: a}\nspec: {}\n", []string{"8:1 metadata: environment is missing"}},
		{"override metadata name", group + envelope + "kind: GroupOverride\nmetadata: {name: a, environment: prod}\nspec: {}\n", []string{"8:1 metadata: group is missing", "8:12 metadata.name: not allowed in a GroupOverride"}},
		{"override metadata group", group + envelope + "kind: GroupOverride\nmetadata: {group: 5, environment: prod}\nspec: {}\n", []string{"8:19 metadata.group: must be a string"}},
		{"metadata group of a group", envelope + "kind: Group\nmetadata: {name: a, group: a}\nspec: {owner: a@example.com}\n", []string{"3:21 metadata.group: unknown field"}},
		{"configSchema type", envelope + "kind: PolicyDefinition\nmetadata: {name: d, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [], configSchema: x}\n  implementation: {type: envoy, filter: f}\n", []string{"5:89 interface.configSchema: must be true or false or a map"}},
		{"digest", envelope + def + "  implementation:\n    type: wasm\n    image: registry.internal/x:1.0.0\n    digest: sha256:ABC\n", []string{"9:13 implementation.digest: must be sha256: followed by 64 lower-case hexadecimal digits"}},
		{"wasm without image", envelope + def + "  implementation:\n    type: wasm\n", []string{"7:11 implementation: digest is required with this type", "7:11 implementation: image is required with this type"}},
		{"extProc with filter", envelope + def + "  implementation:\n    type: extProc\n    service: s\n    timeout: 1s\n    onFailure: deny\n    filter: f\n    image: registry.internal/x:1.0.0\n    digest: sha256:" + strings.Repeat("a", 64) + "\n", []string{"11:5 implementation.filter: not allowed with this type", "12:5 implementation.image: not allowed with this type", "13:5 implementation.digest: not allowed with this type"}},
		{"capability directions", envelope + "kind: PolicyDefinition\nmetadata: {name: d, version: 1.0.0}\nspec:\n  interface: {category: traffic, directions: [request], capabilities: [{name: can-reject, directions: []}, {name: can-reject, directions: [request]}], configSchema: {}}\n  implementation: {type: envoy, filter: f}\n", []string{"5:103 interface.capabilities[0].directions: must not be empty"}},
		{"file store", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore:\n    type: file\n    address: https://v\n    auth: {method: kubernetes, role: r}\n", []string{"6:11 secretStore: pathPrefix is required with this type", "7:5 secretStore.address: not allowed with this type", "8:5 secretStore.auth: not allowed with this type"}},
		{"signer name", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore: {type: env}\n  trust:\n    signers:\n      - publicKey: k\n", []string{"8:9 trust.signers[0]: name is missing"}},
		{"policy spec id", envelope + "kind: Policy\nmetadata: {name: p}\nspec:\n  ref: jwt@1\n  id: x\n  phase: authn\n", []string{"6:3 id: unknown field", "7:3 phase: unknown field"}},
		{"group prefix accepted", envelope + "kind: Policy\nmetadata: {name: p}\nspec: {ref: 'sales/orders:jwt@1.0.0'}\n---\n" + envelope + "kind: Exemption\nmetadata: {name: e}\nspec: {ref: 'billing:jwt', mode: skip, reason: r, scope: {api: 'billing:invoices'}, expires: 2027-09-30}\n", nil},
		{"label value", envelope + api + "      labels: {tier: Gold}\n", []string{"10:22 apis.x.labels.tier: must be a name of lower-case letters, digits and hyphens, at most 63 characters"}},
		{"builtin target", envelope + "kind: Ruleset\nmetadata: {name: r}\nspec:\n  description: d\n  selector: {}\n  enforce: all\n  rules:\n    a: {builtin: openapi-breaking, message: m, target: api}\n", []string{"9:48 rules.a.target: not allowed with builtin"}},
		{"clientCertificate", envelope + api + "      upstreamTls:\n        clientCertificate: {version: 1}\n", []string{"11:9 apis.x.upstreamTls.clientCertificate: credential is missing"}},
		{"ov colour null", ov + "  colour: null\n  apis:\n    x:\n      upstrem:\n        url: null\n      lifecycle: {afterSunset: null}\n      policies:\n        - {ref: jwt@1, directions: [null]}\n", []string{"10:3 colour: unknown field", "13:7 apis.x.upstrem: unknown field", "15:32 apis.x.lifecycle.afterSunset: must not be null", "17:37 apis.x.policies[0].directions[0]: must not be null"}},
		{"ov exemptions nan", ov + "  exemptions: .nan\n", []string{"10:3 exemptions: not allowed in a GroupOverride"}},
		{"bad below unknown", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  owner: [.inf]\n  extra: {nested: .inf}\n  more: .nan\n  clients:\n    c: {clientId: {x: .nan}}\n", []string{"5:10 owner: must be a string", "6:3 extra: unknown field", "7:3 more: unknown field", "9:19 clients.c.clientId: must be a string"}},
		{"bad unique", envelope + api + "      routes:\n        - path: /a\n          methods: [.inf, -.inf, GET, GET]\n", []string{"12:21 apis.x.routes[0].methods[0]: the value cannot be represented in JSON", "12:27 apis.x.routes[0].methods[1]: the value cannot be represented in JSON", "12:39 apis.x.routes[0].methods[3]: the same as apis.x.routes[0].methods[2]"}},
		{"bad false", envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore: {type: env, address: .inf}\n---\n" + envelope + api + "      openapi: a.yaml\n      wsdl: .inf\n", []string{"5:28 secretStore.address: not allowed with this type", "18:7 apis.x.wsdl: not allowed with openapi"}},
		{"int64", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    a: {credential: {version: 1e20}}\n    b: {credential: {version: -1.0e19}}\n", []string{"6:31 clients.a.credential.version: the value cannot be represented in JSON", "7:31 clients.b.credential.version: the value cannot be represented in JSON"}},
		{"host long", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  apis:\n    x: {host: " + host + ", upstream: 'http://[::1]:8080'}\n    y: {host: " + strings.ToUpper(host) + ", upstream: 'http://[.]'}\n", []string{"6:15 apis.x.host: must be a lower-case DNS name without port, at most 253 characters", "7:15 apis.y.host: must be a lower-case DNS name without port, at most 253 characters", "7:281 apis.y.upstream: must be an http or https URL with a host of at most 253 characters, an optional port and an optional path"}},
		{"positions map list", envelope + "kind: Exemption\nmetadata: {name: e}\nspec:\n  ref:\n    name: jwt\n  reason: r\n  scope: {api: a}\n---\n" + envelope + "kind: Ruleset\nmetadata: {name: r}\nspec:\n  description: d\n  selector: {}\n  enforce: all\n  rules:\n    a:\n      check:\n        - x\n", []string{"5:3 spec: mode is required with ref", "6:5 ref: must be a string", "21:9 rules.a.check: must be a string", "21:9 rules.a: message is required with check"}},
		{"date form", envelope + "kind: Contract\nspec: {client: a:b, api: c:d, plan: p, expires: tomorrow}\n", []string{"3:49 expires: must be a date in the form YYYY-MM-DD that exists in the calendar"}},
		{"require entry forms are POLICY_ENTRY_FORM", envelope + "kind: PolicyBinding\nmetadata: {name: b}\nspec:\n  selector: {}\n  reason: r\n  require:\n    - category: authentication\n    - {ref: jwt@1, oneOf: [jwt@1]}\n", nil},
		{"duplicates among invalid items", envelope + "kind: LabelDefinition\nmetadata: {name: l}\nspec:\n  description: d\n  values: [Partner, Partner, internal, internal, gold, internal]\n---\n" + envelope + api + "      routes:\n        - path: /a\n          methods: [[GET], [GET], GET, GET, 1, 1.0]\n", []string{"6:12 values[0]: must be a name of lower-case letters, digits and hyphens, at most 63 characters", "6:21 values[1]: must be a name of lower-case letters, digits and hyphens, at most 63 characters", "6:40 values[3]: the same as values[2]", "6:56 values[5]: the same as values[2]", "20:21 apis.x.routes[0].methods[0]: must be a string", "20:28 apis.x.routes[0].methods[1]: must be a string", "20:40 apis.x.routes[0].methods[3]: the same as apis.x.routes[0].methods[2]", "20:45 apis.x.routes[0].methods[4]: must be a string", "20:48 apis.x.routes[0].methods[5]: must be a string"}},
		{"placeholder key", envelope + api + "      routes:\n        - path: /a\n          methods: [.inf, {\"\\0spg-bad\": 0}, {\"\\xffspg-bad\": 0}, GET]\n", []string{"12:21 apis.x.routes[0].methods[0]: the value cannot be represented in JSON", "12:27 apis.x.routes[0].methods[1]: must be a string", "12:45 apis.x.routes[0].methods[2]: must be a string"}},
		{"not rules out the field", envelope + "kind: Exemption\nmetadata: {name: e}\nspec:\n  rule: a/b\n  reason: r\n  scope:\n    client: c\n    api: [a]\n---\n" + envelope + "kind: Exemption\nmetadata: {name: f}\nspec:\n  rule: a/b\n  reason: r\n  scope: {client: c, api: .inf}\n", []string{"7:3 scope: api is not allowed with client", "18:3 scope: api is not allowed with client"}},
		{"int64 maximum as float", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    a: {credential: {version: 9223372036854775807.0}}\n", nil},
		{"name lengths", envelope + api + "      labels: {" + n63 + ": " + n63 + ", symplegate.org/" + n63 + ": b, " + n64 + ": c, d: " + n64 + "}\n---\n" + envelope + "kind: Environment\nmetadata: {name: prod}\nspec:\n  secretStore: {type: env}\n  trust:\n    signers:\n      - {name: " + n63 + ", publicKey: k}\n      - {name: " + n64 + ", publicKey: k}\n", []string{"10:229 apis.x.labels: key \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\" must be a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix symplegate.org/", "10:301 apis.x.labels.d: must be a name of lower-case letters, digits and hyphens, at most 63 characters", "21:16 trust.signers[1].name: must be a name of lower-case letters, digits and hyphens, at most 63 characters"}},
		{"short digest", envelope + def + "  implementation:\n    type: wasm\n    image: registry.internal/x:1.0.0\n    digest: sha256:4b1e\n", []string{"9:13 implementation.digest: must be sha256: followed by 64 lower-case hexadecimal digits"}},
		{"fractions that float64 rounds to integers", envelope + "kind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    a: {credential: {version: 9223372036854775807.5}}\n    b: {credential: {version: 100000000000000000000.5}}\n    c: {credential: {version: -9223372036854775808.5}}\n    d: {credential: {version: 9007199254740993.5}}\n    e: {credential: {version: 9223372036854775807.0}}\n---\n" + envelope + def + "  implementation:\n    type: extProc\n    service: s\n    timeout: 1s\n    onFailure: deny\n    local: {image: registry.internal/x:1.0.0, digest: sha256:" + strings.Repeat("a", 64) + ", resources: {cpu: 9223372036854775807.4}}\n", []string{"6:31 clients.a.credential.version: must be an integer", "7:31 clients.b.credential.version: must be an integer", "8:31 clients.c.credential.version: must be an integer", "9:31 clients.d.credential.version: must be an integer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkDoc(t, tc.doc)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(tc.want, "\n\t"))
			}
		})
	}
}

// Locations are compared token by token: a key that holds NUL does not
// stand for two tokens. The loader reports the key as LOAD_NAME and keeps
// the resource.
func TestCheckKeysWithNUL(t *testing.T) {
	file := filepath.Join(t.TempDir(), "r.yaml")
	doc := "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: {name: a}\nspec:\n  clients:\n    \"a\\0clientId\": 5\n    a: {clientId: 5}\n"
	if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := load.ParsePlatform(file)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		res, err := load.Load([]load.Input{in})
		if err != nil {
			t.Fatal(err)
		}
		vs, err := Check(res.Resources[0])
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range vs {
			got = append(got, fmt.Sprintf("%d:%d %s", v.Position.Line, v.Position.Column, v.Message))
		}
		slices.Sort(got)
		want := []string{"6:20 clients.a\x00clientId: must be a map", "7:19 clients.a.clientId: must be a string"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
