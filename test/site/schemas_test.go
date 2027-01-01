package site_test

import (
	"bytes"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// TestSchemas checks that the site serves the JSON Schemas as spg schema
// export writes them, file for file (spec 012, Generated pages).
func TestSchemas(t *testing.T) {
	public := built(t, published)
	tmp := t.TempDir()
	spg, export := filepath.Join(tmp, "spg"), filepath.Join(tmp, "export")
	cmd := exec.Command("go", "build", "-o", spg, "./cmd/spg")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	if out, err := exec.Command(spg, "schema", "export", "-o", export).CombinedOutput(); err != nil {
		t.Fatalf("spg schema export: %v\n%s", err, out)
	}
	want, got := readDir(t, export), readDir(t, filepath.Join(public, "schemas", "v1alpha1"))
	for _, name := range slices.Sorted(maps.Keys(want)) {
		switch data, ok := got[name]; {
		case !ok:
			t.Errorf("the site has no schemas/v1alpha1/%s", name)
		case !bytes.Equal(data, want[name]):
			t.Errorf("schemas/v1alpha1/%s differs from what spg schema export writes", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[name]; !ok {
			t.Errorf("the site has schemas/v1alpha1/%s, which spg schema export does not write", name)
		}
	}
}
