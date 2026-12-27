package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Criterion 12 of spec 001: inputs with 50 groups, 200 clients, 100 APIs
// and 500 contracts validate in under 2 seconds. The run is in process, as
// the binary runs it, without building it. It is skipped with -short and
// under the race detector, which slows every run down.
func TestPerformance(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing is meaningless with -short or the race detector")
	}
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	platform := filepath.Join("..", "..", "testdata", "validate", "valid-examples", "repo", "platform")
	if err := os.CopyFS(filepath.Join(dir, "platform"), os.DirFS(platform)); err != nil {
		t.Fatal(err)
	}
	day := func(n int) string {
		return time.Date(2027, time.July, 10+n, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	// 10 groups at the top, each with two subgroups, each of those with
	// one: 50 groups in three levels, 4 clients and 2 APIs each, 5
	// contracts per API from clients of other groups.
	var paths []string
	for i := range 10 {
		top := fmt.Sprintf("t%d", i)
		paths = append(paths, top)
		for j := range 2 {
			sub := fmt.Sprintf("%s/s%d", top, j)
			paths = append(paths, sub, sub+"/u0")
		}
	}
	const clients, apis, contracts = 4, 2, 5
	for g, path := range paths {
		var b strings.Builder
		fmt.Fprintf(&b, "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: %s\nspec:\n", path)
		if !strings.Contains(path, "/") {
			fmt.Fprintf(&b, "  owner: team-%s@example.com\n", path)
		}
		b.WriteString("  clients:\n")
		for c := range clients {
			fmt.Fprintf(&b, "    g%02d-c%d: {}\n", g, c)
		}
		b.WriteString("  apis:\n")
		for a := range apis {
			fmt.Fprintf(&b, "    a%d:\n      host: a%d-g%02d.example.com\n      upstream: https://a%d-g%02d.internal\n", a, a, g, a, g)
			b.WriteString("      plans:\n        basic: { rateLimit: { requests: 10, per: 1s } }\n")
			b.WriteString("      policies:\n        - ref: gwr-jwt@1\n          config: { issuer: https://login.example.com, audiences: [x], jwksUri: https://login.example.com/jwks }\n")
			b.WriteString("      routes:\n        - path: /items\n          methods: [GET, POST]\n          policies:\n            - ref: gwr-rate-limit@1\n              config: { requests: 5, per: 1s }\n")
			for k := range contracts {
				client := (g + 1 + k) % len(paths)
				expires := ""
				if a == 0 && k == 0 { // 50 dates, none within 30 days
					expires = "  expires: " + day(2*g) + "\n"
				}
				write(fmt.Sprintf("groups/%s/contracts/g%02d-c%d.a%d.yaml", path, client, k%clients, a),
					fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: %s:g%02d-c%d\n  api: %s:a%d\n  plan: basic\n%s", paths[client], client, k%clients, path, a, expires))
			}
		}
		if g%5 < 2 {
			fmt.Fprintf(&b, "  policyBindings:\n    limits:\n      selector: {}\n      require:\n        - ref: networks@1\n          config: { allow: [10.%d.0.0/16], mode: reject }\n        - ref: gwr-rate-limit@1\n          config: { requests: %d }\n      reason: An example\n", g/5, 50-g%5)
		}
		write("groups/"+path+"/group.yaml", b.String())
		write("groups/"+path+"/group.prod.yaml", fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: %s\n  environment: prod\nspec:\n  apis:\n    a0:\n      upstream: https://a0-g%02d.prod.internal\n", path, g))
	}
	if len(paths) != 50 {
		t.Fatalf("%d groups, want 50", len(paths))
	}
	// A third environment, 10 platform bindings, 5 exemptions and, above, 20
	// bindings in groups and 50 contracts that expire on different days
	// (spec 002, criterion 25).
	write("platform/environments/stage.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: stage }\nspec: { secretStore: { type: env } }\n")
	write("platform/policy-definitions/networks/1.0.0.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: PolicyDefinition\nmetadata: { name: networks, version: 1.0.0 }\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n"+
		"    configSchema: { type: object, required: [allow], properties: { allow: { type: array, items: { type: string, x-type: cidr }, x-merge: intersect }, mode: { enum: [report, reject], x-merge: max, default: report } } }\n  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }\n")
	for i := range 10 {
		write(fmt.Sprintf("platform/policy-bindings/b%d.yaml", i), fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: PolicyBinding\nmetadata: { name: b%d }\nspec:\n  selector: { gatewright.org/group: \"Under [t%d, t%d, t%d]\" }\n  require:\n    - ref: networks@1\n      config: { allow: [10.0.0.0/8, 192.168.0.0/16] }\n    - ref: gwr-rate-limit@1\n      config: { requests: %d, per: 1s }\n  reason: An example\n", i, i, (i+1)%10, (i+2)%10, 100+i))
	}
	for i := range 5 {
		write(fmt.Sprintf("platform/exemptions/e%d.yaml", i), fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: Exemption\nmetadata: { name: e%d }\nspec:\n  ref: networks\n  mode: skip\n  scope: { api: t%d/s0:a0 }\n  expires: %s\n  reason: An example\n", i, 2*i, day(20*i+1)))
	}
	// A gateway with a bundle per top group, an override per environment and
	// one per bundle.
	var bundles strings.Builder
	for i := range 10 {
		fmt.Fprintf(&bundles, "    b%d: { groups: [t%d] }\n", i, i)
		write(fmt.Sprintf("platform/gateways/main.b%d.yaml", i), fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: GatewayOverride\nmetadata: { gateway: main, bundle: b%d }\nspec: { replicas: 3 }\n", i))
	}
	digest := ", digest: \"sha256:" + strings.Repeat("a", 64) + "\" }"
	write("platform/gateways/main.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Gateway\nmetadata: { name: main }\nspec:\n  apis: { selector: {} }\n  bundle: { repository: registry.example.com/bundles, allowedSources: [registry.internal] }\n  envoy: { image: envoyproxy/envoy:v1.40.2"+digest+"\n  agent: { image: registry.example.com/agent:1.0.0"+digest+"\n  bundles:\n"+bundles.String())
	for _, env := range []string{"prod", "stage", "test"} {
		write("platform/gateways/main."+env+".yaml", "apiVersion: gatewright.org/v1alpha1\nkind: GatewayOverride\nmetadata: { gateway: main, environment: "+env+" }\nspec: { resources: { envoy: { memory: 2Gi } } }\n")
	}
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	start := time.Now()
	exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "--now", goldenNow}, strings.NewReader(""), &stdout, &stderr)
	elapsed := time.Since(start)
	if exit != 0 {
		t.Fatalf("exit %d, want 0\n%s%s", exit, stdout.String(), stderr.String())
	}
	if want := "0 errors, 0 warnings in 638 files\n"; stdout.String() != want {
		t.Errorf("got %q, want %q", stdout.String(), want)
	}
	t.Logf("validated in %v", elapsed)
	if elapsed > 2*time.Second {
		t.Errorf("validated in %v, want under 2s", elapsed)
	}
}
