package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// exampleDocuments holds the document of each example policy, as the pages
// of spec 019 show it (The documentation tests itself, rule 3).
const exampleDocuments = "../../site/examples/external-policies/documents"

// The example policies of spec 019 with the configuration that uses all five
// (criterion 14). Without the repository of the modules in bundle.allowedSources, each
// Wasm policy gives one GATEWAY_SOURCE. The document that spg render writes for each
// policy is compared with documents/<policy>.json; SPG_UPDATE_GOLDEN=1 writes it.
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
	checkExampleDocuments(t, slices.Concat([]string{"render"}, args[1:], []string{"--env", "test", "--now", "2027-01-15", "-o", t.TempDir()}), len(definitions))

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

// checkExampleDocuments renders the example policies with args, whose last is
// the output directory, and compares the document of each policy in the route
// file with its file in exampleDocuments: the JSON as spg writes it, indented
// by two spaces. Each policy has one document, also if it acts in both
// directions.
func checkExampleDocuments(t *testing.T, args []string, policies int) {
	t.Helper()
	if exit, out := spgRun(t, "", args...); exit != 0 {
		t.Fatalf("spg render: exit code %d\n%s", exit, out)
	}
	data, err := os.ReadFile(filepath.Join(args[len(args)-1], "envoy", "rds", "billing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var routes yaml.Node
	if err := yaml.Load(data, &routes); err != nil {
		t.Fatal(err)
	}
	documents := map[string]string{}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		for _, c := range n.Content {
			walk(c)
		}
		var d struct {
			Context struct{ ID string }
		}
		if n.Kind != yaml.ScalarNode || !strings.HasPrefix(n.Value, `{"config":`) || json.Unmarshal([]byte(n.Value), &d) != nil {
			return
		}
		var indented bytes.Buffer
		if err := json.Indent(&indented, []byte(n.Value), "", "  "); err != nil {
			t.Fatal(err)
		}
		text := indented.String() + "\n"
		if was, ok := documents[d.Context.ID]; ok && was != text {
			t.Errorf("%s has two documents:\n%s\n%s", d.Context.ID, was, text)
		}
		documents[d.Context.ID] = text
	}
	walk(&routes)
	if len(documents) != policies {
		t.Fatalf("the route file holds the documents of %q, want %d policies", slices.Sorted(maps.Keys(documents)), policies)
	}
	if updateGolden {
		if err := os.RemoveAll(exampleDocuments); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(exampleDocuments, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(exampleDocuments, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, ok := documents[strings.TrimSuffix(filepath.Base(f), ".json")]; !ok || !strings.HasSuffix(f, ".json") {
			t.Errorf("%s is the document of no example policy", f)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(documents)) {
		file := filepath.Join(exampleDocuments, id+".json")
		if updateGolden {
			write(t, file, documents[id])
			continue
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != documents[id] {
			t.Errorf("%s differs from the document that spg render writes, or is missing; SPG_UPDATE_GOLDEN=1 go test -run TestExamplePolicies ./cmd/spg writes it, and so does make golden-update:\n%s", file, documents[id])
		}
	}
}
