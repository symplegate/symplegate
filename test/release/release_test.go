//go:build unix

// Package release_test runs the scripts that build a release (spec 015). It
// builds every program several times, so make release-test runs it and go test
// skips it.
package release_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("GWR_RELEASE_TEST") == "" {
		os.Exit(0)
	}
	// Git sets GIT_DIR for a hook, and a clone would then be this repository.
	local, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		panic(err)
	}
	for name := range strings.FieldsSeq(string(local)) {
		os.Unsetenv(name)
	}
	os.Exit(m.Run())
}

// date is that of every commit, so that two clones of one state have the same.
const date = "2027-06-01T12:00:00Z"

// repository is a clone of this repository.
type repository struct {
	*testing.T
	dir string
	env []string
}

// clone clones the state of the working tree, with the changes and the new
// files that are no commit yet, into a new directory.
func clone(t *testing.T) *repository {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	r := &repository{t, root, nil}
	commit := r.git("rev-parse", "HEAD")
	index, err := os.ReadFile(r.git("rev-parse", "--path-format=absolute", "--git-path", "index"))
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "index")
	if err := os.WriteFile(copied, index, 0o600); err != nil {
		t.Fatal(err)
	}
	r.env = []string{"GIT_INDEX_FILE=" + copied}
	r.git("add", "--all")
	if tree := r.git("write-tree"); tree != r.git("rev-parse", "HEAD^{tree}") {
		commit = r.git("commit-tree", tree, "-p", "HEAD", "-m", "the working tree")
	}
	r.env = nil
	dir := filepath.Join(t.TempDir(), "clone")
	r.git("clone", "--quiet", "--no-tags", "--no-checkout", root, dir)
	r.dir = dir
	r.git("fetch", "--quiet", "origin", commit) // a shallow clone brings only what a ref names
	r.git("checkout", "--quiet", "--detach", commit)
	return r
}

// try runs a program in the clone and returns what it prints.
func (r *repository) try(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com", "GIT_COMMITTER_DATE="+date)
	c.Env = append(c.Env, r.env...)
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *repository) run(name string, args ...string) string {
	r.Helper()
	out, err := r.try(name, args...)
	if err != nil {
		r.Fatalf("%s %q: %v\n%s", name, args, err, out)
	}
	return out
}

func (r *repository) git(args ...string) string { r.Helper(); return r.run("git", args...) }

// write changes a file of the clone.
func (r *repository) write(name, text string) {
	r.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o644); err != nil {
		r.Fatal(err)
	}
}

func sum(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// TestReproducible builds one commit from two clones in two directories. Every
// file is the same, whatever else the second clone and its environment hold
// (criterion 3).
func TestReproducible(t *testing.T) {
	const build = `set -eu
tag=$1 out=$2
. scripts/release-source.sh
sh scripts/build.sh "$out/gwr" ./cmd/gwr
sh scripts/build.sh "$out/gwr-agent" ./cmd/gwr-agent
sh scripts/build.sh "$out/gwr-client-contract.wasm" ./wasm/policies/gwr-client-contract`
	files := []string{"gwr", "gwr-agent", "gwr-client-contract.wasm"}

	a, b := clone(t), clone(t)
	b.git("tag", "v0.0.9", "HEAD^")
	b.git("tag", "v0.2.0")
	b.git("tag", "v0.1.0-rc.1")
	b.write("go.mod", "no module\n")
	b.write("new.go", "package main\n")
	settings := t.TempDir()
	goenv, gitconfig := filepath.Join(settings, "goenv"), filepath.Join(settings, "gitconfig")
	for name, text := range map[string]string{
		goenv:     "GOFLAGS=-ldflags=-s\nCGO_ENABLED=1\n",
		gitconfig: "[log]\n\texcludeDecoration = refs/tags/*\n[clone]\n\tdefaultRemoteName = upstream\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.env = []string{"GOENV=" + goenv, "GIT_CONFIG_GLOBAL=" + gitconfig, "GOFLAGS=-ldflags=-s", "GOOS=windows", "GOAMD64=v3", "GOARM64=v8.2", "GOWASM=satconv",
		"GOEXPERIMENT=nojsonv2", "GOFIPS140=latest", "GO_EXTLINK_ENABLED=1", "GOWORK=/nonexistent"}
	built := map[string][2]string{}
	for i, r := range []*repository{a, b} {
		r.git("tag", "v0.1.0")
		out := t.TempDir()
		r.run("sh", "-c", build, "sh", "v0.1.0", out)
		for _, name := range files {
			s := built[name]
			s[i] = sum(t, filepath.Join(out, name))
			built[name] = s
		}
		if about := r.run("go", "version", "-m", filepath.Join(out, "gwr")); !strings.Contains(about, "CGO_ENABLED=0") {
			t.Errorf("gwr is built with cgo:\n%s", about)
		}
		for _, name := range []string{"gwr", "gwr-agent"} {
			r.env = nil
			if got, want := r.run(filepath.Join(out, name), "--version"), name+" v0.1.0"; got != want {
				t.Errorf("--version prints %q, want %q", got, want)
			}
		}
	}
	for _, name := range files {
		if s := built[name]; s[0] != s[1] {
			t.Errorf("%s is not the same file: %s and %s", name, s[0], s[1])
		}
	}

	if out, err := a.try("sh", "-c", build, "sh", "v0.3.0", t.TempDir()); err == nil || !strings.Contains(out, "there is no tag v0.3.0") {
		t.Errorf("without the tag: %v\n%s", err, out)
	}
	a.env = []string{"GOPROXY=off"}
	if out, err := a.try("sh", "-c", build, "sh", "v0.1.0", t.TempDir()); err == nil || !strings.Contains(out, "GOPROXY=off") {
		t.Errorf("with GOPROXY=off: %v\n%s", err, out)
	}
}
