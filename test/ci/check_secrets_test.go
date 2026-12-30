//go:build unix

package ci_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckSecrets runs the check for secrets with a program in place of gitleaks,
// which ends with success also if git has failed (spec 013, criterion 5).
func TestCheckSecrets(t *testing.T) {
	script := script(t, "check-secrets.sh")
	run := newRepository(t)
	run("git", "commit", "-q", "--allow-empty", "-m", "one")
	run("git", "commit", "-q", "--allow-empty", "-m", "two")
	dir := t.TempDir()
	gitleaks, arguments := filepath.Join(dir, "gitleaks"), filepath.Join(dir, "arguments")
	t.Setenv("GITLEAKS", gitleaks)
	for _, tt := range []struct {
		name, program string
		commits       []string
		passes        bool
		out, log      string
	}{
		{"nothing found", "", nil, true, "no secret in 2 commits", "--remerge-diff --text --no-color HEAD"},
		{"a range", "", []string{"HEAD^..HEAD"}, true, "no secret in 1 commits", "--remerge-diff --text --no-color HEAD^..HEAD"},
		{"a secret", "echo Finding; exit 1", nil, false, "Finding", "--remerge-diff --text --no-color HEAD"},
		{"git has failed", "echo 'unknown revision' >&2", nil, false, "unknown revision", "--remerge-diff --text --no-color HEAD"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(gitleaks, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >"+arguments+"\n"+tt.program+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, ok := command("sh", append([]string{script}, tt.commits...)...)
			if ok != tt.passes || !strings.Contains(out, tt.out) {
				t.Errorf("passes: %v, want %q\n%s", ok, tt.out, out)
			}
			data, err := os.ReadFile(arguments)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{tt.log, "--redact", "--ignore-gitleaks-allow"} {
				if !strings.Contains(string(data), want+"\n") {
					t.Errorf("gitleaks runs without %q:\n%s", want, data)
				}
			}
		})
	}
	if err := os.WriteFile(".gitleaksignore", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := command("sh", script); ok || !strings.Contains(out, "not in .gitleaksignore") {
		t.Errorf("with a second list of exceptions: passes: %v\n%s", ok, out)
	}
}
