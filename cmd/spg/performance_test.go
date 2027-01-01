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

// enterLargeRepo writes inputs with 50 groups, 200 clients, 100 APIs and 500
// contracts, of which 50 expire on different days at most, and makes their
// directory the current one. It skips the test with -short and under the race
// detector, which slows every run down.
func enterLargeRepo(t *testing.T, expiring int) {
	t.Helper()
	if testing.Short() || raceEnabled {
		t.Skip("timing is meaningless with -short or the race detector")
	}
	platform := os.DirFS(filepath.Join("..", "..", "testdata", "validate", "valid-examples", "repo", "platform"))
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "platform"), platform); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	write := func(rel, content string) { write(t, rel, content) }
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
		fmt.Fprintf(&b, "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: %s\nspec:\n", path)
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
			b.WriteString("      policies:\n        - ref: spg-jwt@1\n          config: { issuer: https://login.example.com, audiences: [x], jwksUri: https://login.example.com/jwks }\n")
			b.WriteString("      routes:\n        - path: /items\n          methods: [GET, POST]\n          policies:\n            - ref: spg-rate-limit@1\n              config: { requests: 5, per: 1s }\n")
			for k := range contracts {
				client := (g + 1 + k) % len(paths)
				expires := ""
				if a == 0 && k == 0 && g < expiring { // none within 30 days
					expires = "  expires: " + day(2*g) + "\n"
				}
				write(fmt.Sprintf("groups/%s/contracts/g%02d-c%d.a%d.yaml", path, client, k%clients, a),
					fmt.Sprintf("apiVersion: symplegate.org/v1alpha1\nkind: Contract\nspec:\n  client: %s:g%02d-c%d\n  api: %s:a%d\n  plan: basic\n%s", paths[client], client, k%clients, path, a, expires))
			}
		}
		if g%5 < 2 {
			fmt.Fprintf(&b, "  policyBindings:\n    limits:\n      selector: {}\n      require:\n        - ref: networks@1\n          config: { allow: [10.%d.0.0/16], mode: reject }\n        - ref: spg-rate-limit@1\n          config: { requests: %d }\n      reason: An example\n", g/5, 50-g%5)
		}
		write("groups/"+path+"/group.yaml", b.String())
		write("groups/"+path+"/group.prod.yaml", fmt.Sprintf("apiVersion: symplegate.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: %s\n  environment: prod\nspec:\n  apis:\n    a0:\n      upstream: https://a0-g%02d.prod.internal\n", path, g))
	}
	if len(paths) != 50 {
		t.Fatalf("%d groups, want 50", len(paths))
	}
	// A third environment, 10 platform bindings, 5 exemptions and, above, 20
	// bindings in groups and 50 contracts that expire on different days
	// (spec 002, criterion 25).
	write("platform/environments/stage.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: stage }\nspec: { secretStore: { type: env } }\n")
	write("platform/policy-definitions/networks/1.0.0.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: PolicyDefinition\nmetadata: { name: networks, version: 1.0.0 }\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n"+
		"    configSchema: { type: object, required: [allow], properties: { allow: { type: array, items: { type: string, x-type: cidr }, x-merge: intersect }, mode: { enum: [report, reject], x-merge: max, default: report } } }\n  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }\n")
	for i := range 10 {
		write(fmt.Sprintf("platform/policy-bindings/b%d.yaml", i), fmt.Sprintf("apiVersion: symplegate.org/v1alpha1\nkind: PolicyBinding\nmetadata: { name: b%d }\nspec:\n  selector: { symplegate.org/group: \"Under [t%d, t%d, t%d]\" }\n  require:\n    - ref: networks@1\n      config: { allow: [10.0.0.0/8, 192.168.0.0/16] }\n    - ref: spg-rate-limit@1\n      config: { requests: %d, per: 1s }\n  reason: An example\n", i, i, (i+1)%10, (i+2)%10, 100+i))
	}
	for i := range 5 {
		write(fmt.Sprintf("platform/exemptions/e%d.yaml", i), fmt.Sprintf("apiVersion: symplegate.org/v1alpha1\nkind: Exemption\nmetadata: { name: e%d }\nspec:\n  ref: networks\n  mode: skip\n  scope: { api: t%d/s0:a0 }\n  expires: %s\n  reason: An example\n", i, 2*i, day(20*i+1)))
	}
	// A gateway with a bundle per top group, an override per environment and
	// one per bundle.
	var bundles strings.Builder
	for i := range 10 {
		fmt.Fprintf(&bundles, "    b%d: { groups: [t%d] }\n", i, i)
		write(fmt.Sprintf("platform/gateways/main.b%d.yaml", i), fmt.Sprintf("apiVersion: symplegate.org/v1alpha1\nkind: GatewayOverride\nmetadata: { gateway: main, bundle: b%d }\nspec: { replicas: 3 }\n", i))
	}
	digest := ", digest: \"sha256:" + strings.Repeat("a", 64) + "\" }"
	write("platform/gateways/main.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Gateway\nmetadata: { name: main }\nspec:\n  apis: { selector: {} }\n  bundle: { repository: registry.example.com/bundles, allowedSources: [registry.internal] }\n  envoy: { image: envoyproxy/envoy:v1.40.2"+digest+"\n  agent: { image: registry.example.com/agent:1.0.0"+digest+"\n  bundles:\n"+bundles.String())
	for _, env := range []string{"prod", "stage", "test"} {
		write("platform/gateways/main."+env+".yaml", "apiVersion: symplegate.org/v1alpha1\nkind: GatewayOverride\nmetadata: { gateway: main, environment: "+env+" }\nspec: { resources: { envoy: { memory: 2Gi } } }\n")
	}
}

// fastest runs f until a run takes at most bar, three times at most, and
// returns the fastest time. The other packages of go test ./... share the
// machine, so one slow run can measure their load; three in a row do not.
func fastest(t *testing.T, bar time.Duration, f func() time.Duration) time.Duration {
	t.Helper()
	best := f()
	t.Logf("took %v", best)
	for i := 1; i < 3 && best > bar; i++ {
		took := f()
		t.Logf("took %v", took)
		best = min(best, took)
	}
	return best
}

// Criterion 12 of spec 001: validation takes less than 2 seconds. The run is
// in process, as the binary runs it, without building it.
func TestPerformance(t *testing.T) {
	enterLargeRepo(t, 50)
	elapsed := fastest(t, 2*time.Second, func() time.Duration {
		var stdout, stderr bytes.Buffer
		start := time.Now()
		exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "--now", goldenNow}, strings.NewReader(""), &stdout, &stderr)
		elapsed := time.Since(start)
		if exit != 0 {
			t.Fatalf("exit %d, want 0\n%s%s", exit, stdout.String(), stderr.String())
		}
		if want := "0 errors, 0 warnings in 639 files\n"; stdout.String() != want {
			t.Errorf("got %q, want %q", stdout.String(), want)
		}
		return elapsed
	})
	if elapsed > 2*time.Second {
		t.Errorf("validated in %v, want under 2s", elapsed)
	}
}

// Criterion 19 of spec 003: a gateway with all 100 APIs and three slices is
// rendered in less than 5 seconds, with the check files.
func TestRenderPerformance(t *testing.T) {
	enterLargeRepo(t, 2)
	const contract = "platform/policy-definitions/spg-client-contract/1.3.0.yaml"
	text, err := os.ReadFile(contract)
	if err != nil {
		t.Fatal(err)
	}
	// Without the contracts in its document, no slice would differ.
	write(t, contract, string(text)+"    needs: [contracts, credentialHashes]\n")
	const gateway = "platform/gateways/main.yaml"
	if text, err = os.ReadFile(gateway); err != nil {
		t.Fatal(err)
	}
	whole, _, _ := strings.Cut(string(text), "  bundles:\n")
	write(t, gateway, whole)
	others, err := filepath.Glob("platform/gateways/main.b*.yaml")
	if err != nil || len(others) != 10 {
		t.Fatal(others, err)
	}
	for _, name := range others {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll("platform/exemptions"); err != nil { // they expire as well
		t.Fatal(err)
	}
	elapsed := fastest(t, 5*time.Second, func() time.Duration {
		for _, dir := range []string{"out", "check"} {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		exit, got := spgRun(t, "", "render", "--platform", "platform", "--source", "groups", "--now", goldenNow, "--env", "prod", "-o", "out", "--validation-dir", "check")
		elapsed := time.Since(start)
		if want := "0 errors, 0 warnings in 620 files (gateway: main; environment: prod)\n"; exit != exitOK || got != want {
			t.Fatalf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
		}
		return elapsed
	})
	m := manifestOf(t, readDir(t, "out"))
	if len(m.Schedule) != 2 || len(m.Schedule[0].Files) != 1 || len(m.Schedule[1].Files) != 1 || len(readDir(t, "check")) != 3 {
		t.Errorf("another schedule: %+v", m.Schedule)
	}
	if elapsed > 5*time.Second {
		t.Errorf("rendered in %v, want under 5s", elapsed)
	}
}
