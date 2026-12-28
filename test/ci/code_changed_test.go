//go:build unix

// Package ci_test checks the scripts that decide what CI runs.
package ci_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodeChanged guards the script that can switch off every other check
// (spec 001, plan, CI).
func TestCodeChanged(t *testing.T) {
	script, err := filepath.Abs("../../scripts/code-changed.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Chdir(t.TempDir())
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %q: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(paths ...string) string {
		t.Helper()
		for _, path := range paths {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("x\n"); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		run("git", "add", "-A")
		run("git", "commit", "-q", "--allow-empty", "-m", "x")
		return run("git", "rev-parse", "HEAD")
	}
	is := func(what, want string, args ...string) {
		t.Helper()
		if got := run("sh", append([]string{script}, args...)...); got != "code="+want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}

	run("git", "init", "-q")
	commit("cmd/a.txt", "specs/a.md")
	is("the first commit", "true")
	for _, c := range []struct {
		want  string
		paths []string
	}{
		{"false", []string{"specs/a.md"}},
		{"false", []string{"specs/001/plan.md", "docs/concept.md", "site/data/a.yaml", ".claude/skills/a", "README.md"}},
		{"true", nil},
		{"true", []string{"cmd/a.txt"}},
		{"true", []string{"specs/a.md", "cmd/a.txt"}},
		{"true", []string{"Makefile"}},
		{"true", []string{".github/workflows/ci.yml"}},
		{"true", []string{"internal/README.md"}},
		{"true", []string{"site.txt"}},
		{"true", []string{"testdata/specs/a.md"}},
		{"true", []string{"README.md.sh"}},
		{"true", []string{"docs/a.go"}},
		{"true", []string{"docs/\"a.md"}},
		{"true", []string{"\"a.md"}},
	} {
		commit(c.paths...)
		is(strings.Join(c.paths, " "), c.want)
	}

	run("git", "mv", "cmd/a.txt", "docs/a.txt")
	commit()
	is("a file moved to the documents", "true")

	// A push names the commit before it.
	before := commit("cmd/b.txt")
	is("a push of one commit", "false", commit("docs/a.md"), before)
	is("a push of two commits", "true", commit("docs/a.md"), before)
	is("a new branch", "true", "HEAD", strings.Repeat("0", 40))

	// CI tests the merge of a pull request, whatever main has got since.
	run("git", "checkout", "-q", "-b", "documents")
	commit("docs/a.md")
	run("git", "checkout", "-q", "-b", "code", "HEAD^")
	commit("cmd/b.txt")
	run("git", "merge", "-q", "--no-ff", "-m", "x", "documents")
	is("documents merged into code", "false")
	run("git", "checkout", "-q", "documents")
	run("git", "merge", "-q", "--no-ff", "-m", "x", "code~1")
	is("code merged into documents", "true")
}
