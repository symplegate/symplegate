//go:build unix

package load

import (
	"os"
	"path/filepath"
	"testing"
)

// realPath, which identifies a directory where the file system offers no
// file identity, gives a directory the same identity through a link.
func TestRealPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if a, b := realPath(filepath.Join(dir, "link")), realPath(filepath.Join(dir, "real")); a != b {
		t.Errorf("through the link %q, directly %q", a, b)
	}
	if missing := filepath.Join(dir, "missing"); realPath(missing) != missing {
		t.Errorf("realPath(%q) = %q", missing, realPath(missing))
	}
}
