//go:build unix

package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWrite(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.yaml")
	check := func(want string, mode fs.FileMode) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Errorf("got %q, %v, want %q", data, err, want)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("mode %v, %v, want %v", info.Mode(), err, mode)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("files %v", entries)
		}
	}
	if err := Write(path, []byte("one"), Mode); err != nil {
		t.Fatal(err)
	}
	check("one", 0o640)

	// A reader keeps the file that it has opened, and what a crash left behind,
	// with rights of its own, is replaced.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := os.WriteFile(filepath.Join(dir, temporary), []byte("a longer rest"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("two", 0o644)
	b := make([]byte, 10)
	if n, _ := reader.Read(b); string(b[:n]) != "one" {
		t.Errorf("the reader has %q", b[:n])
	}
}

func TestMakeDir(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MakeDir(filepath.Join(root, "a/b/c")); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]fs.FileMode{"": 0o700, "a": 0o750, "a/b": 0o750, "a/b/c": 0o750} {
		if info, err := os.Stat(filepath.Join(root, path)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want %v", path, info.Mode(), err, want)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MakeDir(filepath.Join(root, "file/a/b")); err == nil {
		t.Error("made below a file")
	}
}

// A write that fails leaves the old file and nothing else.
func TestWriteFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.yaml")
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("one"), Mode); err == nil {
		t.Error("a directory was replaced")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("files %v", entries)
	}
	if err := Write(filepath.Join(dir, "none", "a.yaml"), nil, Mode); err == nil {
		t.Error("written into a directory that does not exist")
	}
}
