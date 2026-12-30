package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/workload"
)

// envStore is an environment for Docker Compose.
const envStore = "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: local }\nspec: { secretStore: { type: env } }\n"

// kubernetesFormats are all formats but compose.
var kubernetesFormats = slices.DeleteFunc(slices.Clone(workload.Formats), func(f string) bool { return f == workload.Compose })

// Spec 011, criterion 1: two runs give the same bytes, also without a
// network and with --source naming a group with errors. gwr opens no
// connection: the proxies name a port that refuses, so a request would fail.
func TestWorkloadTwiceWithoutNetwork(t *testing.T) {
	workloadCase(t, "example")
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, "http://127.0.0.1:9")
	}
	t.Setenv("NO_PROXY", "")
	write(t, "platform/environments/local.yaml", envStore)
	for _, format := range workload.Formats {
		env := "prod"
		if format == workload.Compose {
			env = "local" // it has no login to Vault
		}
		args := []string{"--source", "groups", "--env", env, "--format", format}
		exit, first, errs := gwrWorkload(t, args...)
		if exit != exitOK {
			t.Fatalf("%s: exit code %d: %s", format, exit, errs)
		}
		if _, again, _ := gwrWorkload(t, args...); again != first {
			t.Errorf("%s: two runs differ", format)
		}
	}
}

// Spec 011, criterion 14: the output names Secrets and paths but holds no
// value of a secret store, neither from the environment of gwr nor from a
// file below the path of a file store.
func TestWorkloadNoSecretValues(t *testing.T) {
	workloadCase(t, "example")
	const value = "value-of-the-secret-store"
	t.Setenv("VAULT_TOKEN", value)
	store, err := filepath.Abs("store")
	if err != nil {
		t.Fatal(err)
	}
	write(t, "store/tls/billing", value)
	write(t, "platform/environments/files.yaml", `apiVersion: gatewright.org/v1alpha1
kind: Environment
metadata: { name: files }
spec:
  secretStore: { type: file, pathPrefix: `+store+` }
`)
	edit(t, "platform/gateways/main.yaml", "    registrySecret: gatewright-registry\n",
		"    registrySecret: gatewright-registry\n    credentialsVolume: { secret: { secretName: gateway-credentials } }\n")
	for _, env := range []string{"prod", "files"} {
		for _, format := range kubernetesFormats {
			exit, out, errs := gwrWorkload(t, "--env", env, "--format", format)
			if exit != exitOK {
				t.Fatalf("%s, %s: exit code %d: %s", env, format, exit, errs)
			}
			if strings.Contains(out, value) {
				t.Errorf("%s, %s: the output holds a value of the store", env, format)
			}
			if env == "files" && (!strings.Contains(out, "gateway-credentials") || !strings.Contains(out, store)) {
				t.Errorf("%s, %s: the output does not name the Secret and its path", env, format)
			}
		}
	}
}

// Spec 016, criterion 16: gwr passes the paths of the block compose on and
// reads none of them, so the output holds nothing of what lies there, and
// the paths need not exist.
func TestWorkloadComposeNoSecretValues(t *testing.T) {
	workloadCase(t, "compose")
	const value = "value-of-the-secret-store"
	t.Setenv("GWR_CREDENTIAL_CONTRACTS_SHOP", value)
	formats := func() (string, string) {
		t.Helper()
		var out [2]string
		for i, env := range []string{"local", "files"} {
			exit, text, errs := gwrWorkload(t, "--gateway", "main", "--env", env, "--format", "compose")
			if exit != exitOK {
				t.Fatalf("%s: exit code %d: %s", env, exit, errs)
			}
			if strings.Contains(text, value) {
				t.Errorf("%s: the output holds a secret", env)
			}
			out[i] = text
		}
		return out[0], out[1]
	}
	local, files := formats()
	for _, name := range []string{"credentials.env", "platform/credentials.env", "bundles/main/index.json", "~/.docker/config.json"} {
		write(t, name, value)
	}
	if l, f := formats(); l != local || f != files {
		t.Error("the output changes with the files that the block compose names")
	}
	if !strings.Contains(local, "path: credentials.env\n") || !strings.Contains(files, "source: ~/.docker/config.json\n") {
		t.Error("the output does not name the files")
	}
}

// Spec 016, criterion 17: the block compose changes only the format compose,
// and what only a cluster needs does not change it.
func TestWorkloadBlocksOfOtherFormats(t *testing.T) {
	workloadCase(t, "example")
	write(t, "platform/environments/local.yaml", envStore)
	const main = "platform/gateways/main.yaml"
	outputs := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, format := range workload.Formats {
			env := "prod"
			if format == workload.Compose {
				env = "local"
			}
			exit, text, errs := gwrWorkload(t, "--env", env, "--format", format)
			if exit != exitOK {
				t.Fatalf("%s: exit code %d: %s", format, exit, errs)
			}
			out[format] = text
		}
		return out
	}
	before := outputs()
	edit(t, main, "  kubernetes:\n", "  compose: { layout: bundles/main, credentialsEnvFile: a.env, credentialsDirectory: b, registryAuthFile: c.json }\n  kubernetes:\n")
	after := outputs()
	for _, format := range kubernetesFormats {
		if after[format] != before[format] {
			t.Errorf("%s changes with the block compose", format)
		}
	}
	if after["compose"] == before["compose"] {
		t.Error("compose does not change with its block")
	}
	edit(t, main, "    registrySecret: gatewright-registry\n    monitoringNamespaces: [monitoring]\n", "    serviceAccount: other\n    credentialsVolume: { secret: { secretName: x } }\n")
	edit(t, main, "  replicas: 2\n", "  replicas: 7\n")
	edit(t, "platform/gateways/main.prod.yaml", "  replicas: 4\n", "  replicas: 5\n")
	last := outputs()
	if last["compose"] != after["compose"] {
		t.Error("compose changes with kubernetes or replicas")
	}
	for _, format := range kubernetesFormats {
		if last[format] == after[format] {
			t.Errorf("%s does not change with kubernetes and replicas", format)
		}
	}
}

// Spec 016, criterion 15: which secret stores a format takes. The place of
// the finding is the type of the store, or the block of the format, or spec
// without it.
func TestWorkloadSecretStores(t *testing.T) {
	workloadCase(t, "secret-store")
	const main = "platform/gateways/main.yaml"
	write(t, "platform/environments/vault.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: vault }\nspec: { secretStore: { type: vault, address: \"https://v\", auth: { method: kubernetes, role: r }, pathPrefix: kv/x } }\n")
	check := func(env string, wants map[string]string) {
		t.Helper()
		for _, format := range workload.Formats {
			want := wants["kubernetes"]
			if format == workload.Compose {
				want = wants["compose"]
			}
			exit, _, errs := gwrWorkload(t, "--env", env, "--format", format)
			passed := exit == exitOK && strings.HasPrefix(errs, "0 errors, 0 warnings")
			found := exit == exitFindings && strings.HasPrefix(errs, want) && strings.Contains(errs, "\n1 error, 0 warnings")
			if want == "" && !passed || want != "" && !found {
				t.Errorf("%s, %s: exit code %d, want %q, got\n%s", env, format, exit, want, errs)
			}
		}
	}
	check("vault", map[string]string{"compose": "platform/environments/vault.yaml:4:30: error WORKLOAD_SECRET_STORE secretStore.type: the agent logs in to Vault only from a pod"})
	check("local", map[string]string{"kubernetes": "platform/environments/local.yaml:7:11: error WORKLOAD_SECRET_STORE secretStore.type: a store of type env is for local runs"})
	check("files", map[string]string{
		"kubernetes": "platform/gateways/main.yaml:5:1: error WORKLOAD_SECRET_STORE spec: environment files keeps its secrets in files, so gateway main needs kubernetes.credentialsVolume",
		"compose":    "platform/gateways/main.yaml:5:1: error WORKLOAD_SECRET_STORE spec: environment files keeps its secrets in files, so gateway main needs compose.credentialsDirectory",
	})
	edit(t, main, "  listener:\n", "  kubernetes: { credentialsVolume: { secret: { secretName: x } } }\n  compose: { credentialsEnvFile: a.env }\n  listener:\n")
	check("files", map[string]string{"compose": "platform/gateways/main.yaml:9:3: error WORKLOAD_SECRET_STORE compose: environment files keeps"})
	edit(t, main, "{ credentialsEnvFile: a.env }", "{ credentialsDirectory: a }")
	check("files", nil)
	edit(t, main, "{ credentialsDirectory: a }", "{ layout: [a] }")
	if exit, _, errs := gwrWorkload(t, "--env", "local", "--format", "compose"); exit != exitFindings || !strings.Contains(errs, "error SCHEMA compose.layout: must be a string") {
		t.Errorf("layout: [a]: exit code %d, %s", exit, errs)
	}
}

// Spec 011, criterion 20: an error in sales does not stop the bundle
// finance, and a third bundle for sales/orders leaves the bundle sales
// unchanged until sales leaves these APIs out with except, while validate
// reports the overlap.
func TestRenderThirdBundle(t *testing.T) {
	exampleCase(t)
	sales := renderInto(t, "sales", "--gateway", "teams", "--bundle", "sales")
	orders := slices.ContainsFunc(slices.Collect(maps.Keys(sales)), func(path string) bool { return strings.HasPrefix(path, "envoy/rds/sales") })
	if !orders {
		t.Fatalf("the bundle sales has no routes of sales: %q", slices.Sorted(maps.Keys(sales)))
	}

	// An API of sales names a definition that does not exist.
	const group = "groups/sales/group.yaml"
	text, err := os.ReadFile(group)
	if err != nil {
		t.Fatal(err)
	}
	write(t, group, string(text)+"  apis:\n    broken: { host: broken.example.com, upstream: https://broken.internal, policies: [ { ref: gwr-nope@1 } ] }\n")
	if exit, got := gwrRender(t, "", "--gateway", "teams", "--bundle", "sales", "--env", "prod", "-o", "broken"); exit != exitFindings || !strings.Contains(got, "REF_NOT_FOUND") {
		t.Fatalf("the error in sales: exit code %d: %s", exit, got)
	}
	if exit, got := gwrRender(t, "", "--gateway", "teams", "--bundle", "finance", "--env", "prod", "-o", "finance"); exit != exitOK {
		t.Errorf("an error in sales stops finance: %s", got)
	}
	write(t, group, string(text))

	validate := []string{"validate", "--platform", "platform", "--source", "groups", "--now", goldenNow}
	edit(t, "platform/gateways/teams.yaml", "    sales: { groups: [sales] }\n", "    sales: { groups: [sales] }\n    orders: { groups: [sales/orders] }\n")
	if d := differing(sales, renderInto(t, "sales-2", "--gateway", "teams", "--bundle", "sales")); d != nil {
		t.Errorf("a third bundle changes %q in sales", d)
	}
	if _, got := gwrRun(t, "", validate...); !strings.Contains(got, "GATEWAY_BUNDLE_OVERLAP") {
		t.Errorf("validate with two bundles for sales/orders: %s", got)
	}

	edit(t, "platform/gateways/teams.yaml", "    sales: { groups: [sales] }\n", "    sales: { groups: [sales], except: [sales/orders] }\n")
	if exit, got := gwrRun(t, "", validate...); strings.Contains(got, "GATEWAY_BUNDLE_OVERLAP") {
		t.Errorf("validate with except: exit code %d: %s", exit, got)
	}
	without := renderInto(t, "sales-3", "--gateway", "teams", "--bundle", "sales")
	if slices.ContainsFunc(slices.Collect(maps.Keys(without)), func(path string) bool { return strings.HasPrefix(path, "envoy/rds/sales") }) {
		t.Errorf("with except, the bundle sales still has routes of sales: %q", slices.Sorted(maps.Keys(without)))
	}
}
