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

// Spec 011, criterion 1: two runs give the same bytes, also without a
// network and with --source naming a group with errors. gwr opens no
// connection: the proxies name a port that refuses, so a request would fail.
func TestWorkloadTwiceWithoutNetwork(t *testing.T) {
	workloadCase(t, "example")
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, "http://127.0.0.1:9")
	}
	t.Setenv("NO_PROXY", "")
	for _, format := range workload.Formats {
		args := []string{"--source", "groups", "--env", "prod", "--format", format}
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
		for _, format := range workload.Formats {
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
