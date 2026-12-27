package sitedata

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCheckAndWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cli")
	files := map[string][]byte{"a.yaml": []byte("a\n"), "b.yaml": []byte("b\n")}

	diffs, err := Check(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.yaml is missing", "b.yaml is missing"}; !slices.Equal(diffs, want) {
		t.Errorf("without the directory: got %q, want %q", diffs, want)
	}

	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	if diffs, err := Check(dir, files); err != nil || len(diffs) > 0 {
		t.Errorf("after Write: got %q, %v", diffs, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.yaml"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffs, err = Check(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.yaml differs", "old.yaml is not generated"}; !slices.Equal(diffs, want) {
		t.Errorf("after changes: got %q, want %q", diffs, want)
	}

	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	if diffs, err := Check(dir, files); err != nil || len(diffs) > 0 {
		t.Errorf("after the second Write: got %q, %v", diffs, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.yaml")); !os.IsNotExist(err) {
		t.Errorf("Write left old.yaml: %v", err)
	}

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir, files); err == nil {
		t.Error("Check accepted a directory in the data directory")
	}
}
