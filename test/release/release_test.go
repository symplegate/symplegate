//go:build unix

// Package release_test runs the scripts that build a release (spec 015). It
// needs a registry, oras, Helm 3 and Helm 4 and builds every program several
// times, so scripts/release-test.sh runs it and go test skips it.
package release_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("GWR_RELEASE_REGISTRY") == "" {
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
	out, err := r.command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// output runs a program in the clone and returns what it prints on standard
// output. The error has what it prints on standard error.
func (r *repository) output(name string, args ...string) (string, error) {
	c := r.command(name, args...)
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		err = fmt.Errorf("%w\n%s", err, stderr.String())
	}
	return strings.TrimSpace(string(out)), err
}

func (r *repository) command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com", "GIT_COMMITTER_DATE="+date)
	c.Env = append(c.Env, r.env...)
	return c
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

// committed is the time of the commit, in UTC.
func (r *repository) committed() time.Time {
	r.Helper()
	seconds, err := strconv.ParseInt(r.git("log", "-1", "--format=%ct"), 10, 64)
	if err != nil {
		r.Fatal(err)
	}
	return time.Unix(seconds, 0).UTC()
}

// read returns a file of the clone, or one that an absolute path names.
func (r *repository) read(name string) string {
	r.Helper()
	if !filepath.IsAbs(name) {
		name = filepath.Join(r.dir, name)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		r.Fatal(err)
	}
	return string(data)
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
// artifact is the same, whatever else the second clone and its environment hold
// (criterion 3).
func TestReproducible(t *testing.T) {
	const build = `set -eu
tag=$1 out=$2
sh scripts/release-gwr.sh "$tag" "$out/gwr"
. scripts/release-source.sh
sh scripts/release-module.sh gwr-client-contract 1.0.0 "$out/layout"
sh scripts/release-image.sh ./cmd/gwr-agent 0.1.0 "$out/layout"
sh scripts/release-chart.sh 0.1.0 "$out/charts"
"$ORAS" resolve --oci-layout "$out/layout:1.0.0" >"$out/module"
"$ORAS" resolve --oci-layout "$out/charts:0.1.0" >"$out/chart"
"$ORAS" resolve --oci-layout "$out/layout:0.1.0" >"$out/image"`
	files := []string{"gwr/checksums.txt", "module", "image", "chart"} // the last three hold a digest

	a, b := clone(t), clone(t)
	b.git("tag", "v0.0.9", "HEAD^")
	b.git("tag", "v0.2.0")
	b.git("tag", "v0.1.0-rc.1")
	b.write("go.mod", "no module\n")
	b.write("new.go", "package main\n")
	settings := t.TempDir()
	goenv, gitconfig := filepath.Join(settings, "goenv"), filepath.Join(settings, "gitconfig")
	if err := os.Mkdir(filepath.Join(settings, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		goenv:     "GOFLAGS=-ldflags=-s\nCGO_ENABLED=1\n",
		gitconfig: "[log]\n\texcludeDecoration = refs/tags/*\n[clone]\n\tdefaultRemoteName = upstream\n",
		filepath.Join(settings, "git", "attributes"): "README.md export-ignore\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.env = []string{"GOENV=" + goenv, "GIT_CONFIG_GLOBAL=" + gitconfig, "GOFLAGS=-ldflags=-s", "GOOS=windows", "GOAMD64=v3", "GOARM64=v8.2", "GOWASM=satconv",
		"GOEXPERIMENT=nojsonv2", "GOFIPS140=latest", "GO_EXTLINK_ENABLED=1", "GOWORK=/nonexistent",
		"TZ=Asia/Tokyo", "SOURCE_DATE_EPOCH=0", "XDG_CONFIG_HOME=" + settings}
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
		if i == 0 {
			t.Run("archives", func(t *testing.T) { archives(t, r, filepath.Join(out, "gwr")) })
		}
	}
	for _, name := range files {
		if s := built[name]; s[0] != s[1] {
			t.Errorf("%s is not the same: %s and %s", name, s[0], s[1])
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
