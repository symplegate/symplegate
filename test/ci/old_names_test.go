//go:build unix

package ci_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// oldNames matches the names that the project had until January 2027: the long and
// the short one, and its owner in an address. The brackets keep this file from
// matching itself.
var oldNames = regexp.MustCompile(`(?i:gate[w]right)|g[w]r|G[w]r|G[W]R|andrease[r]i(/|\.github)`)

// TestOldNames checks that no tracked file and no path names the project as it was
// called before (spec 013, acceptance criterion 9). Two places tell the history:
// spec 013, and the open decisions 8 and 29 of the concept.
func TestOldNames(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if _, err := os.Stat("../../.git"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("no Git repository")
	}
	out, err := exec.Command("git", "-C", "../..", "ls-files", "-z").Output()
	if err != nil {
		t.Fatal(err)
	}
	files := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	if len(files) < 1000 {
		t.Fatalf("Git lists only %d files", len(files))
	}
	for _, file := range files {
		if strings.HasPrefix(file, "specs/013-open-source-release/") {
			continue
		}
		if oldNames.MatchString(file) {
			t.Errorf("the path %s holds an old name", file)
		}
		data, err := os.ReadFile(filepath.Join("../..", file))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted, but not yet in a commit
		}
		if err != nil {
			t.Error(err)
			continue
		}
		if !oldNames.Match(data) {
			continue
		}
		for i, line := range bytes.Split(data, []byte("\n")) {
			if file == "docs/concept.md" && (bytes.HasPrefix(line, []byte("8. ")) || bytes.HasPrefix(line, []byte("29. "))) {
				continue
			}
			if m := oldNames.Find(line); m != nil {
				t.Errorf("%s:%d: holds the old name %s", file, i+1, m)
			}
		}
	}
}
