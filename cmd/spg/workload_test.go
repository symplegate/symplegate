package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// workloadCase enters a copy of a repository of testdata/workload.
func workloadCase(t *testing.T, name string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(workloadRoot+"/"+name+"/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

// spgWorkload runs spg workload render on the platform inputs and returns
// its exit code, standard output and standard error.
func spgWorkload(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args = slices.Concat([]string{"workload", "render", "--platform", "platform"}, args)
	exit := run(args, strings.NewReader(""), &stdout, &stderr)
	if exit == exitUsage && (stdout.Len() > 0 || strings.Count(stderr.String(), "\n") != 1) {
		t.Errorf("spg %q: stdout %q, stderr %q, want one line on stderr", args, stdout.String(), stderr.String())
	}
	if toStdout := !slices.ContainsFunc(args, func(a string) bool { return a == "-o" || strings.HasPrefix(a, "--output") }); toStdout && (exit == exitOK) != (stdout.Len() > 0) {
		t.Errorf("spg %q: exit code %d with %d bytes on standard output", args, exit, stdout.Len())
	}
	return exit, stdout.String(), stderr.String()
}

func edit(t *testing.T, name, old, text string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || strings.Count(string(data), old) != 1 {
		t.Fatalf("%s: %q: %v", name, old, err)
	}
	write(t, name, strings.Replace(string(data), old, text, 1))
}

// The cases of exit code 2 in the order of spec 011, Overview: with two
// mistakes in a row, the first one is named.
func TestWorkloadExitCode2(t *testing.T) {
	workloadCase(t, "bundles")
	write(t, "dir/x", "")
	ok := []string{"--env", "prod", "--bundle", "finance", "--format", "containers", "-o", "out"}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a positional argument", append(ok, "x"), `spg: unexpected argument "x": name the inputs with --platform and --source`},
		{"no scope options", append(ok, "--group", "x"), "spg: unknown flag: --group"},
		{"no --context", append(ok, "--context", "platform"), "spg: unknown flag: --context"},
		{"no -f", append(ok, "-f", "x"), "spg: unknown shorthand flag: 'f' in -f"},
		{"--findings", append(ok, "--findings", "xml", "--format", "yaml"), `spg: invalid value "xml" for --findings: want text, json or junit`},
		{"no --format", []string{"--env", "prod", "--platform", "nope"}, "spg: --format is required: name the output format, containers, helm-values, kustomize-patch, kubernetes, compose"},
		{"--format", append(ok, "--format", "yaml", "--platform", "nope"), `spg: invalid value "yaml" for --format: want containers, helm-values, kustomize-patch, kubernetes, compose`},
		{"--platform", append(ok, "--platform", "", "--source", ""), `spg: invalid value "" for --platform: want a path`},
		{"--source", append(ok, "--source", "", "--env", ""), `spg: invalid value "" for --source: want a path`},
		{"no --env", []string{"--format", "containers", "--gateway="}, "spg: --env is required: name the environment to render"},
		{"an empty --env", append(ok, "--env", "", "--gateway="), `spg: invalid value "" for --env: an item is empty`},
		{"two environments", []string{"--format", "containers", "--env", "prod,test", "--gateway="}, "spg: --env names several environments: workload render works on exactly one"},
		{"--gateway", append(ok, "--gateway=", "--bundle="), `spg: invalid value "" for --gateway: want the name of a Gateway`},
		{"--bundle", append(ok, "--bundle=", "-o", ""), `spg: invalid value "" for --bundle: want the name of a bundle`},
		{"an empty -o", append(ok, "--output="), `spg: invalid value "" for -o: want a file`},
		{"an input before -o", append(ok, "--platform", "nope", "-o", "dir"), "spg: cannot read --platform nope: no such file or directory"},
		{"-o is a directory", append(ok, "-o", "dir", "--bundle", "nope"), "spg: cannot write -o dir: it is a directory"},
		{"an unknown environment", []string{"--format", "containers", "--env", "nope", "--gateway", "nope"}, `spg: unknown value "nope" for --env: no Environment of that name is among the inputs`},
		{"an unknown gateway", append(ok, "--gateway", "nope", "--bundle", "nope"), `spg: unknown value "nope" for --gateway: the inputs hold the gateway main`},
		{"an unknown bundle", append(ok, "--bundle", "finanze"), `spg: unknown value "finanze" for --bundle: gateway main has the bundles finance, sales`},
		{"no --bundle", []string{"--env", "prod", "--format", "containers"}, "spg: --bundle is required: gateway main has the bundles finance, sales"},
	} {
		t.Run(c.name, func(t *testing.T) {
			exit, _, got := spgWorkload(t, c.args...)
			if exit != exitUsage || got != c.want+"\n" {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
			if exists("out") {
				t.Error("out exists")
			}
		})
	}
	var stderr bytes.Buffer
	if exit := run([]string{"workload", "render", "--env", "prod", "--format", "containers"}, strings.NewReader(""), &bytes.Buffer{}, &stderr); exit != exitUsage || stderr.String() != "spg: --platform is required\n" {
		t.Errorf("without inputs: exit code %d, %s", exit, stderr.String())
	}
}

// -o replaces a file as a whole and creates the directories above it; with
// an error, or a report that cannot be written, it is left as it was or
// removed.
func TestWorkloadOutput(t *testing.T) {
	workloadCase(t, "bundles")
	args := []string{"--env", "prod", "--bundle", "finance", "--format", "kubernetes"}
	_, want, _ := spgWorkload(t, args...)
	if exit, stdout, stderr := spgWorkload(t, append(args, "-o", "a/b/out.yaml")...); exit != exitOK || stdout != "" || !strings.HasPrefix(stderr, "0 errors") {
		t.Fatalf("exit code %d, stdout %q, stderr %q", exit, stdout, stderr)
	}
	if got, err := os.ReadFile("a/b/out.yaml"); err != nil || string(got) != want {
		t.Errorf("-o holds %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("a/b/out.yaml", "link"); err != nil {
			t.Fatal(err)
		}
		write(t, "a/b/out.yaml", "old\n")
		if exit, _, _ := spgWorkload(t, append(args, "-o", "link")...); exit != exitOK {
			t.Fatalf("exit code %d", exit)
		}
		if got, err := os.ReadFile("a/b/out.yaml"); err != nil || string(got) != want {
			t.Errorf("the target of the link holds %q, %v", got, err)
		}
		if info, err := os.Lstat("link"); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("link is no link any more: %v", err)
		}
	}

	write(t, "old.yaml", "old\n")
	edit(t, "platform/gateways/main.yaml", "    port: 8080\n", "    port: 8081\n")
	if exit, stdout, stderr := spgWorkload(t, append(args, "-o", "old.yaml")...); exit != exitFindings || stdout != "" || !strings.Contains(stderr, "GATEWAY_PORT") {
		t.Fatalf("exit code %d, stdout %q, stderr %q", exit, stdout, stderr)
	}
	if got, err := os.ReadFile("old.yaml"); err != nil || string(got) != "old\n" {
		t.Errorf("after an error -o holds %q, %v", got, err)
	}
	edit(t, "platform/gateways/main.yaml", "    port: 8081\n", "    port: 8080\n")

	// A report that cannot be written leaves -o as it was: an old file, the
	// target of a link, no new file and no new directory.
	write(t, "keep.yaml", "old\n")
	for _, path := range []string{"keep.yaml", "c/d/new.yaml", "link"} {
		cli := slices.Concat([]string{"workload", "render", "--platform", "platform"}, args, []string{"-o", path})
		if exit := run(cli, strings.NewReader(""), &bytes.Buffer{}, fullWriter{}); exit != exitUsage {
			t.Errorf("%s: a report that cannot be written gives exit code %d", path, exit)
		}
	}
	if got, err := os.ReadFile("keep.yaml"); err != nil || string(got) != "old\n" {
		t.Errorf("keep.yaml holds %q, %v", got, err)
	}
	if exists("c") {
		t.Error("the directory c is left")
	}
	if runtime.GOOS != "windows" {
		if got, err := os.ReadFile("a/b/out.yaml"); err != nil || string(got) != want {
			t.Errorf("the target of the link holds %q, %v", got, err)
		}
		if _, err := os.Lstat("link"); err != nil {
			t.Errorf("the link is gone: %v", err)
		}
	}
	for _, dir := range []string{".", "a/b"} {
		if left, _ := filepath.Glob(dir + "/.*.yaml.*"); len(left) > 0 {
			t.Errorf("%q are left", left)
		}
	}
}

// A gateway whose merged values are not known has an error that counts:
// an override that the load stage leaves out, an override without its
// spec, or an override for a bundle while bundles is unknown.
func TestWorkloadUnsure(t *testing.T) {
	for _, c := range []struct {
		name, file, old, text, want string
	}{
		{"an override left out", "platform/gateways/main.prod.yaml", "symplegate.org/v1alpha1", "symplegate.org/v1alpha9", "platform/gateways/main.prod.yaml:1:13: error SCHEMA"},
		{"no spec", "platform/gateways/main.prod.yaml", "spec:\n  replicas: 2\n", "spec: 2\n", "platform/gateways/main.prod.yaml:4:7: error SCHEMA"},
		{"unknown bundles", "platform/gateways/main.yaml", "  bundles:\n    finance: { groups: [billing, accounting] }\n    sales: { groups: [sales] }\n", "  bundles: 5\n", "platform/gateways/main.yaml:8:12: error SCHEMA bundles: must be a map"},
	} {
		t.Run(c.name, func(t *testing.T) {
			workloadCase(t, "bundles")
			edit(t, c.file, c.old, c.text)
			exit, _, stderr := spgWorkload(t, "--env", "prod", "--bundle", "finance", "--format", "containers")
			if exit != exitFindings || !strings.Contains(stderr, c.want) {
				t.Errorf("exit code %d, want 1 and %q in\n%s", exit, c.want, stderr)
			}
		})
	}
}

// The groups are never read: one with errors, one that does not exist, or a
// new API, contract or policy leave the output as it is (spec 011,
// criteria 1 and 15).
func TestWorkloadIgnoresGroups(t *testing.T) {
	workloadCase(t, "example")
	args := []string{"--env", "prod", "--format", "kubernetes"}
	_, want, _ := spgWorkload(t, args...)
	for name, more := range map[string][]string{
		"a group with errors":  {"--source", "groups"},
		"no such directory":    {"--source", "nope"},
		"a source of a group":  {"--source", "billing=groups/billing"},
		"the platform twice":   {"--source", "platform"},
		"a file and no folder": {"--source", "groups/billing/group.yaml"},
	} {
		if exit, got, _ := spgWorkload(t, slices.Concat(args, more)...); exit != exitOK || got != want {
			t.Errorf("%s: exit code %d, the output differs", name, exit)
		}
	}
	write(t, "groups/sales/group.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: sales
spec:
  owner: team-sales@example.com
  clients:
    sales-app: {}
  apis:
    orders:
      host: orders.example.com
      upstream: https://orders.internal
      policies:
        - ref: spg-oas-validation@1
  policies:
    audit: { ref: spg-oas-validation@1 }
`)
	write(t, "groups/sales/contracts/sales/sales-app.orders.yaml", `apiVersion: symplegate.org/v1alpha1
kind: Contract
metadata: { client: sales-app, api: orders }
spec: { plan: basic }
`)
	if exit, got, _ := spgWorkload(t, slices.Concat(args, []string{"--source", "groups"})...); exit != exitOK || got != want {
		t.Errorf("with a new API, contract and policy: exit code %d, the output differs", exit)
	}
}

// With one Gateway, --gateway can be left out; with two, it names both
// (spec 011, criterion 24).
func TestWorkloadOnlyOne(t *testing.T) {
	workloadCase(t, "example")
	args := []string{"--env", "prod", "--format", "containers"}
	_, want, _ := spgWorkload(t, args...)
	if exit, got, _ := spgWorkload(t, append(args, "--gateway", "main")...); exit != exitOK || got != want {
		t.Errorf("with --gateway main: exit code %d, the output differs", exit)
	}
	data, err := os.ReadFile("platform/gateways/main.yaml")
	if err != nil {
		t.Fatal(err)
	}
	other := strings.NewReplacer("name: main", "name: other", "bundles/main", "bundles/other").Replace(string(data))
	write(t, "platform/gateways/other.yaml", other)
	for _, more := range [][]string{nil, {"--gateway", "nope"}} {
		exit, _, got := spgWorkload(t, append(args, more...)...)
		if exit != exitUsage || !strings.Contains(got, "the inputs hold the gateways main, other") {
			t.Errorf("%q: exit code %d, %s", more, exit, got)
		}
	}
}

// logging changes nothing that the pod gets, but its references are checked
// (spec 011, criterion 23).
func TestWorkloadLogging(t *testing.T) {
	workloadCase(t, "example")
	args := []string{"--env", "prod", "--format", "kubernetes"}
	_, want, _ := spgWorkload(t, args...)
	edit(t, "platform/gateways/main.yaml", "  drainTime: 30s\n", "  drainTime: 30s\n  logging:\n    level: debug\n    policies: { spg-oas-validation: error }\n")
	if exit, got, stderr := spgWorkload(t, args...); exit != exitOK || got != want {
		t.Errorf("with logging: exit code %d, the output differs: %s", exit, stderr)
	}
	edit(t, "platform/gateways/main.yaml", "{ spg-oas-validation: error }", "{ spg-nope: error }")
	if exit, _, stderr := spgWorkload(t, args...); exit != exitFindings || !strings.Contains(stderr, `error REF_NOT_FOUND logging.policies: definition "spg-nope" does not exist`) {
		t.Errorf("an unknown definition: exit code %d, %s", exit, stderr)
	}
}

// Every format holds the same containers and volumes (spec 011, Output
// formats); the tools of criterion 2 are tried in the cluster job.
func TestWorkloadFormatsAgree(t *testing.T) {
	workloadCase(t, "example")
	outputs := map[string]string{}
	for _, f := range []string{"containers", "helm-values", "kustomize-patch", "kubernetes"} {
		_, out, _ := spgWorkload(t, "--env", "prod", "--format", f)
		outputs[f] = out
	}
	for f, out := range outputs {
		if !strings.Contains(out, "- name: gateway-agent\n") || !strings.Contains(out, "- name: spg-vault-token\n") {
			t.Errorf("%s lacks the agent or its volume", f)
		}
	}
	if !strings.HasPrefix(outputs["helm-values"], "symplegate:\n") {
		t.Errorf("helm-values does not start with symplegate:")
	}
	indented := "  " + strings.ReplaceAll(strings.TrimSuffix(outputs["containers"], "\n"), "\n", "\n  ") + "\n"
	if outputs["helm-values"] != "symplegate:\n"+indented {
		t.Error("helm-values is not containers below symplegate")
	}

	// What a chart needs around the pod is that of the format kubernetes
	// (spec 016, Four more keys).
	var got struct {
		Name          string
		Labels        map[string]string
		Service       struct{ Port int }
		NetworkPolicy struct{ Ingress any } `yaml:"networkPolicy"`
		Replicas      int
	}
	if err := yaml.Unmarshal([]byte(outputs["containers"]), &got); err != nil {
		t.Fatal(err)
	}
	type spec struct {
		Replicas int
		Ports    []struct{ Port int }
		Ingress  any
	}
	docs := map[string]spec{}
	for _, text := range strings.Split(outputs["kubernetes"], "\n---\n") {
		var doc struct {
			Kind     string
			Metadata struct {
				Name   string
				Labels map[string]string
			}
			Spec spec
		}
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatal(err)
		}
		docs[doc.Kind] = doc.Spec
		if doc.Metadata.Name != got.Name || !maps.Equal(doc.Metadata.Labels, got.Labels) {
			t.Errorf("%s is called %q with the labels %v, containers has %q and %v", doc.Kind, doc.Metadata.Name, doc.Metadata.Labels, got.Name, got.Labels)
		}
	}
	if len(docs) != 4 || len(got.Labels) != 2 {
		t.Fatalf("%d resources and the labels %v", len(docs), got.Labels)
	}
	if ports := docs["Service"].Ports; len(ports) != 1 || ports[0].Port != got.Service.Port {
		t.Errorf("the ports of the Service are %v, containers has %d", ports, got.Service.Port)
	}
	if rules := docs["NetworkPolicy"].Ingress; rules == nil || !reflect.DeepEqual(rules, got.NetworkPolicy.Ingress) {
		t.Errorf("the rules of the NetworkPolicy are %v, containers has %v", rules, got.NetworkPolicy.Ingress)
	}
	if n := docs["Deployment"].Replicas; n == 0 || n != got.Replicas {
		t.Errorf("the Deployment has %d replicas, containers %d", n, got.Replicas)
	}
}
