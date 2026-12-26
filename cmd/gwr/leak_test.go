package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// leakMarker is written under properties marked x-type: credential, as a
// value and as a key, in the golden cases that test masking. It must never
// appear in any output (spec 001, Messages and secrets).
const leakMarker = "zx81q"

// TestCredentialValuesNeverAppear runs every golden case whose repository
// or standard input contains the marker in every format and checks that no
// output contains it.
func TestCredentialValuesNeverAppear(t *testing.T) {
	cases := 0
	for _, c := range goldenCases(t) {
		stdin, _ := c.optional(t, "stdin")
		if !strings.Contains(stdin, leakMarker) && !containsMarker(t, filepath.Join(c.dir, "repo")) {
			continue
		}
		cases++
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.workDir())
			for _, format := range []string{"text", "json", "junit"} {
				got, _ := c.run(t, format)
				if strings.Contains(got, leakMarker) {
					t.Errorf("%s output contains a credential value:\n%s", format, got)
				}
			}
		})
	}
	if cases < 6 {
		t.Errorf("%d golden cases contain the marker %s, want at least 6", cases, leakMarker)
	}
}

func containsMarker(t *testing.T, dir string) bool {
	t.Helper()
	found := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || found {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found = strings.Contains(string(data), leakMarker)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return found
}
