package load

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWritten(t *testing.T) {
	tests := []struct{ input, below, want string }{
		{"groups/", "billing/group.yaml", "groups/billing/group.yaml"},
		{"./groups", "billing/group.yaml", "groups/billing/group.yaml"},
		{"groups//sales/./", "orders.yaml", "groups/sales/orders.yaml"},
		{"cfg/../groups", "a.yaml", "cfg/../groups/a.yaml"},
		{"/abs/groups", "a.yaml", "/abs/groups/a.yaml"},
		{"group.yaml", "", "group.yaml"},
		{".", "a.yaml", "a.yaml"},
		{"./", "", "."},
	}
	for _, tt := range tests {
		if got := written(tt.input, tt.below); got != tt.want {
			t.Errorf("written(%q, %q) = %q, want %q", tt.input, tt.below, got, tt.want)
		}
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const env = "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata:\n  name: prod\n"
const billing = "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: billing\n"

func paths(r *Result) map[string]*File {
	m := map[string]*File{}
	for _, f := range r.Files {
		m[f.Path] = f
	}
	return m
}

func TestInventory(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"teams/platform/env.yml":        env,
		"teams/billing/group.yaml":      billing,
		"teams/billing/README.md":       "not read",
		"teams/billing/openapi.yaml":    "openapi: 3.0.3\n",
		"teams/billing/.hidden.yaml":    "a: [",
		"teams/.git/config.yaml":        "a: [",
		"teams/billing/two.yaml":        "---\n# first document is empty\n---\n" + billing,
		"teams/billing/no-version.yaml": "kind: Group\n",
	})
	if err := os.Symlink(filepath.Join(dir, "teams/billing/group.yaml"), filepath.Join(dir, "teams/billing/link.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	r, err := Load([]Input{
		{Value: "teams/platform/", Path: "teams/platform/", Platform: true},
		{Value: "./teams", Path: "./teams"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(r)
	var names []string
	for p := range got {
		names = append(names, p)
	}
	slices.Sort(names)
	want := []string{
		"teams/billing/README.md", "teams/billing/group.yaml", "teams/billing/no-version.yaml",
		"teams/billing/openapi.yaml", "teams/billing/two.yaml", "teams/platform/env.yml",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("inventory %q, want %q (no hidden files, no links)", names, want)
	}
	if f := got["teams/platform/env.yml"]; !f.Input.Platform || !f.Resource {
		t.Errorf("env.yml: %+v; want a resource file of the platform input, the longer path", f)
	}
	for _, p := range []string{"teams/billing/README.md", "teams/billing/openapi.yaml", "teams/billing/no-version.yaml"} {
		if f := got[p]; f.Resource || f.Unparsable {
			t.Errorf("%s: %+v; want a data file", p, f)
		}
	}
	if f := got["teams/billing/two.yaml"]; !f.Resource {
		t.Errorf("two.yaml: want a resource file, classified by its first non-empty document")
	}
	if n := r.ResourceFiles(); n != 3 {
		t.Errorf("ResourceFiles() = %d, want 3", n)
	}
	if len(r.Findings) != 1 || r.Findings[0].Code != CodeLoadDuplicate {
		t.Errorf("findings %v; want only the duplicate Group billing of two.yaml", r.Findings)
	}
}

// A file that an input names is a resource file whatever its name.
func TestNamedFile(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"platform/env.txt": env, "billing.conf": billing})
	t.Chdir(dir)
	r, err := Load([]Input{{Value: "platform/env.txt", Path: "platform/env.txt", Platform: true}, {Value: "billing=billing.conf", Path: "billing.conf", Group: "billing"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := r.ResourceFiles(); n != 2 || len(r.Resources) != 2 || len(r.Findings) != 0 {
		t.Errorf("files %d, resources %d, findings %v; want 2, 2, none", n, len(r.Resources), r.Findings)
	}
}

func TestUnreadableFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"platform/env.yaml": env, "platform/locked.yaml": env, "platform/locked.md": "x"})
	t.Chdir(dir)
	if err := os.Chmod("platform/locked.md", 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Load([]Input{{Value: "platform", Path: "platform", Platform: true}}); err != nil {
		t.Errorf("an unreadable file that is not YAML is not read: %v", err)
	}
	if err := os.Chmod("platform/locked.yaml", 0o000); err != nil {
		t.Fatal(err)
	}
	_, err := Load([]Input{{Value: "platform", Path: "platform", Platform: true}})
	if err == nil || err.Error() != "cannot read platform/locked.yaml: permission denied" {
		t.Errorf("got %v, want exit code 2 for an unreadable YAML file", err)
	}
	if err := os.Mkdir("platform/locked", 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(dir, "platform/locked"), 0o755) })
	if err := os.Chmod("platform/locked.yaml", 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Load([]Input{{Value: "platform", Path: "platform", Platform: true}})
	if err == nil || !strings.HasPrefix(err.Error(), "cannot read platform/locked: ") {
		t.Errorf("got %v, want exit code 2 for an unreadable directory", err)
	}
}

// A wrong apiVersion leaves a document out before LOAD_DUPLICATE, so a stray
// copy cannot push out the real resource.
func TestLeftOutDocumentsAreNoDuplicates(t *testing.T) {
	dir := t.TempDir()
	stray := strings.Replace(billing, "v1alpha1", "v1", 1)
	writeFiles(t, dir, map[string]string{"platform/env.yaml": env, "groups/a.yaml": stray, "groups/b.yaml": billing})
	t.Chdir(dir)
	r, err := Load([]Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 {
		t.Errorf("findings %v, want none from the load stage", r.Findings)
	}
	for _, res := range r.Resources {
		if res.File.Path == "groups/b.yaml" && res.Left {
			t.Error("the real Group billing was left out")
		}
	}
}
