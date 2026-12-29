package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Criterion 19 of spec 001: gwr validate works without Git installed and in
// a directory that is not a Git repository. The search path holds no git,
// the examples are copied to a directory with no .git above it, and the
// run gives the result of the golden case. That gwr never starts a program,
// also by an absolute path, is checked by make guard-imports
// (scripts/guard-imports.sh) for linux, darwin and windows on amd64 and
// arm64 and for the binary of make build, and by the trace of the
// test-offline job in CI. The same holds for gwr explain (spec 002,
// criterion 24) and gwr catalog import (spec 014, criterion 12).
func TestWithoutGit(t *testing.T) {
	dir := t.TempDir()
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			t.Skipf("the temporary directory lies in a Git repository at %s", d)
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "testdata", "validate", "valid-examples", "repo"))); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("git is still on the search path")
	}
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "--now", goldenNow}, strings.NewReader(""), &stdout, &stderr)
	if want := "0 errors, 0 warnings in 13 files\n"; exit != 0 || stdout.String() != want || stderr.Len() > 0 {
		t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q, nothing", exit, stdout.String(), stderr.String(), want)
	}
	stdout.Reset()
	exit = run([]string{"explain", "--binding", "client-contract", "--platform", "platform/", "--source", "groups/"}, strings.NewReader(""), &stdout, &stderr)
	if want := "prod: 2 APIs\n  billing:invoices\n  sales/orders:orders\n"; exit != 0 || !strings.Contains(stdout.String(), want) || stderr.Len() > 0 {
		t.Errorf("explain: exit %d, stdout %q, stderr %q; want 0, a text with %q, nothing", exit, stdout.String(), stderr.String(), want)
	}
	stdout.Reset()
	exit = run([]string{"catalog", "import", "--platform", "platform/", "--source", "groups/", "--to", "platform/catalog", "--policy", "gwr-soap-fault"}, strings.NewReader(""), &stdout, &stderr)
	if want := "added platform/catalog/gwr-soap-fault/1.0.0.yaml\n"; exit != 0 || !strings.HasPrefix(stdout.String(), want) || stderr.Len() > 0 {
		t.Errorf("catalog import: exit %d, stdout %q, stderr %q; want 0, a text that starts with %q, nothing", exit, stdout.String(), stderr.String(), want)
	}
}
