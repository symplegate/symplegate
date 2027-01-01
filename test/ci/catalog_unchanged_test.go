//go:build unix

package ci_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCatalogUnchanged guards the script that keeps the definitions of a
// release as they are (spec 014, The catalog, rule 7).
func TestCatalogUnchanged(t *testing.T) {
	script := script(t, "catalog-unchanged.sh")
	run := newRepository(t)
	const jwt, cors = "catalog/policy-definitions/spg-jwt/1.0.0.yaml", "catalog/policy-definitions/spg-cors/1.0.0.yaml"
	set := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		t.Helper()
		run("git", "add", "-A")
		run("git", "commit", "-q", "--allow-empty", "-m", "x")
	}
	// is runs the script and compares the definitions that it names.
	var arguments []string
	is := func(what string, want ...string) {
		t.Helper()
		out, ok := command("sh", append([]string{script}, arguments...)...)
		if ok != (len(want) == 0) {
			t.Errorf("%s: passes: %v\n%s", what, ok, out)
		}
		var got []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasSuffix(line, ".yaml") {
				got = append(got, line)
			}
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: names %q, want %q", what, got, want)
		}
	}

	set(jwt, "a: 1\nb: 1\nc: 1\n")
	set(cors, "a: 2\n")
	set("catalog/catalog.go", "package catalog\n")
	commit()
	is("before the first release")
	// None of these is a release of spg.
	run("git", "tag", "v1")
	run("git", "tag", "v9.0.0-rc.1")
	run("git", "tag", "validators/spg-oas-validation/v9.0.0")
	set(jwt, "a: 1\nb: 1\nc: 2\n")
	commit()
	is("a change without a release")

	run("git", "tag", "v0.9.0")
	is("the commit of the release")
	set("catalog/policy-definitions/spg-jwt/1.1.0.yaml", "a: 1\nb: 1\nc: 3\n")
	commit()
	is("a new version")
	set("catalog/catalog.go", "package catalog // changed\n")
	commit()
	is("a change next to the definitions")

	set(jwt, "a: 1\nb: 1\nc: 3\n")
	is("a change that is no commit yet")
	commit()
	is("a change", jwt)
	set(cors, "# a comment\na: 2\n")
	commit()
	is("two changes", cors, jwt)
	t.Chdir("catalog")
	is("in another directory", cors, jwt)
	t.Chdir("..")

	// The newest release counts, not the last tag by its text.
	run("git", "tag", "v0.10.0")
	is("the next release")
	arguments = []string{"HEAD", "v0.10.0"}
	is("the tag that is about to be published", cors, jwt)
	arguments = []string{"HEAD~3", "v0.11.0"}
	is("a tag before the newest release", cors, jwt)
	arguments = nil
	if err := os.Remove(cors); err != nil {
		t.Fatal(err)
	}
	commit()
	is("a version that is gone")
	run("git", "mv", jwt, "catalog/policy-definitions/spg-jwt/2.0.0.yaml")
	commit()
	is("a version under another name")
	if err := os.Symlink("2.0.0.yaml", jwt); err != nil {
		t.Fatal(err)
	}
	commit()
	is("a link in place of a version", jwt)

	// A clone that does not know the tags cannot tell.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	run("git", "clone", "-q", "--depth", "1", "--no-tags", "file://"+root, clone)
	t.Chdir(clone)
	if out, ok := command("sh", script); ok || !strings.Contains(out, "a shallow clone does not know the releases") {
		t.Errorf("a shallow clone: passes: %v\n%s", ok, out)
	}
}
