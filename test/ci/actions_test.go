//go:build unix

package ci_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestActionsPinned finds actions that are not pinned by commit: whoever controls the
// repository of an action can move its tag. Dependabot reads the version behind the
// commit (spec 013, Repository settings).
func TestActionsPinned(t *testing.T) {
	uses := regexp.MustCompile(`(?m)^[\s-]*uses:\s*(.+)$`)
	pinned := regexp.MustCompile(`^(\./\S+|[\w./-]+@[0-9a-f]{40} # v\d+\.\d+\.\d+)$`)
	found := 0
	if err := filepath.WalkDir("../../.github", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range uses.FindAllStringSubmatch(string(data), -1) {
			found++
			if !pinned.MatchString(strings.TrimSpace(m[1])) {
				t.Errorf("%s: %s is not pinned by commit, with its version as a comment", path, m[1])
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Error("it finds no action")
	}
}
