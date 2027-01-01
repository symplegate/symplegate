//go:build unix

package release_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSDK checks a tag of the SDK that exists only in a clone, as a maintainer does
// before the push (criterion 11, and criterion 6 of spec 019).
func TestSDK(t *testing.T) {
	bin := t.TempDir()
	// It stands in for the program of GitHub: ci has run every job and passed.
	const gh = `#!/bin/sh
case $2 in
*/ci.yml/runs*) echo 1 success ;;
*) echo 0 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := clone(t)
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	// No release has this version, so go cannot find it on GitHub.
	const version = "v0.0.0-test.1"
	for _, tag := range []string{"sdk/" + version, "sdk/v2.0.0", "v0.1.0-rc.1", "wasm/spg-client-contract/v1.0.0-rc.9"} {
		r.git("tag", "-a", "-m", "x", tag)
	}
	r.git("tag", "sdk/v0.0.0-test.2")
	r.git("tag", "-a", "-m", "x", "sdk/v0.0.0-test.3", r.git("commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "beside main"))
	// The version is that of the tag, not that of the working tree or of a proxy.
	r.write("sdk/go.mod", "no module\n")
	r.write("examples/policies/word-filter/main.go", "no Go\n")
	proxy := t.TempDir()
	versions := filepath.Join(proxy, "github.com/symplegate/symplegate/sdk/@v")
	if err := os.MkdirAll(versions, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versions, version+".mod"), []byte("no module\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.env = []string{"GOPROXY=file://" + proxy + "," + r.run("go", "env", "GOPROXY")}

	out := r.run("sh", "scripts/release-sdk.sh", "sdk/"+version)
	if want := "pass their tests, three of them with sdk/" + version; !strings.HasSuffix(out, want) {
		t.Errorf("no %q at the end of\n%s", want, out)
	}
	for tag, want := range map[string]string{
		"sdk/v2.0.0":        "should be v0 or v1, not v2",
		"sdk/v0.0.0-test.2": "has no message",
		"sdk/v0.0.0-test.3": "does not lie on main",
		"v0.1.0-rc.1":       "v0.1.0-rc.1 is no tag of the SDK",
	} {
		if out, err := r.try("sh", "scripts/release-sdk.sh", tag); err == nil || !strings.Contains(out, want) {
			t.Errorf("%s: %v, want %q\n%s", tag, err, want, out)
		}
	}
}
