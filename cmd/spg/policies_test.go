package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The example policies of spec 019 with the configuration that uses all five
// (criterion 14). Without the repository of the modules in bundle.allowedSources, each
// Wasm policy gives one GATEWAY_SOURCE.
func TestExamplePolicies(t *testing.T) {
	const examples = "../../examples/policies"
	definitions, err := filepath.Glob(examples + "/*/definition")
	if err != nil || len(definitions) != 5 {
		t.Fatalf("%d definitions: %v", len(definitions), err)
	}
	platform := t.TempDir()
	if err := os.CopyFS(platform, os.DirFS(examples+"/configuration/platform")); err != nil {
		t.Fatal(err)
	}
	args := []string{"validate", "--platform", platform, "--source", examples + "/configuration/groups"}
	for _, d := range definitions {
		args = append(args, "--platform", d)
	}
	if exit, out := spgRun(t, "", args...); exit != 0 || !strings.HasPrefix(out, "0 errors, 0 warnings in ") {
		t.Errorf("exit code %d\n%s", exit, out)
	}

	gateway := filepath.Join(platform, "gateways/main.yaml")
	data, err := os.ReadFile(gateway)
	if err != nil {
		t.Fatal(err)
	}
	const sources = "    allowedSources: [registry.example.com/gateway/policies/]\n"
	if strings.Count(string(data), sources) != 1 {
		t.Fatalf("no %q in %s", sources, gateway)
	}
	write(t, gateway, strings.Replace(string(data), sources, "", 1))
	exit, out := spgRun(t, "", args...)
	if exit != 1 || strings.Count(out, "GATEWAY_SOURCE") != 2 || !strings.Contains(out, "2 errors, 0 warnings in ") {
		t.Errorf("without the allowed source: exit code %d\n%s", exit, out)
	}
	for _, name := range []string{"country-allow-list", "response-stamp"} {
		if !strings.Contains(out, "the module of definition "+name+"@1.0.0 ") {
			t.Errorf("no finding about %s", name)
		}
	}
}
