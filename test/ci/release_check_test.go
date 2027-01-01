//go:build unix

package ci_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gh stands in for the program of GitHub. It answers from the files in $GH_RUNS:
// <commit> holds the runs of ci for a commit, <id> the jobs of a run.
const gh = `#!/bin/sh
set -eu
[ "$1 $3" = "api --jq" ]
case $2 in
"repos/{owner}/{repo}/actions/workflows/ci.yml/runs?head_sha="*"&event=push&branch=main")
	file=${2#*head_sha=}
	file=${file%%&*}
	;;
"repos/{owner}/{repo}/actions/runs/"*"/jobs?per_page=100")
	file=${2#*runs/}
	file=${file%%/*}
	;;
*) exit 1 ;;
esac
[ -e "$GH_RUNS/$file" ] || { echo "HTTP 503" >&2; exit 1; }
jq -r "$4" "$GH_RUNS/$file"
`

// TestReleaseCheck runs the checks before a release on a table of tags (spec 015,
// criteria 4 and 6).
func TestReleaseCheck(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	check, unchanged := script(t, "release-check.sh"), script(t, "catalog-unchanged.sh")
	run := newRepository(t)
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin, runs := t.TempDir(), t.TempDir()
	write(filepath.Join(bin, "gh"), gh)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_RUNS", runs)

	id := 0
	// commit makes a commit with a file and the run of ci for it: its conclusion,
	// and that of its job check. Without a conclusion there is no run.
	commit := func(path, text, conclusion, job string) string {
		t.Helper()
		write(path, text)
		run("git", "add", "-A")
		run("git", "commit", "-q", "-m", "x")
		sha := run("git", "rev-parse", "HEAD")
		if conclusion == "" {
			write(filepath.Join(runs, sha), `{"workflow_runs": []}`)
			return sha
		}
		id++
		status, value := "completed", `"`+conclusion+`"`
		if conclusion == "in_progress" {
			status, value = conclusion, "null"
		}
		write(filepath.Join(runs, sha), fmt.Sprintf(`{"workflow_runs": [{"id": %d, "status": %q, "conclusion": %s}]}`, id, status, value))
		write(filepath.Join(runs, fmt.Sprint(id)), fmt.Sprintf(`{"jobs": [{"name": "smoke", "conclusion": "success"}, {"name": "check", "conclusion": %q}]}`, job))
		return sha
	}
	if err := os.Mkdir("scripts", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unchanged, "scripts/catalog-unchanged.sh"); err != nil {
		t.Fatal(err)
	}
	const definition = "catalog/policy-definitions/gwr-jwt/1.0.0.yaml"
	write("wasm/policies/gwr-client-contract/main.go", "")
	write("cmd/gwr-wsdl-validation/main.go", "")
	write("cmd/gwr/main.go", "")
	write("cmd/gwr-agent/main.go", "")
	write(definition, "a: 1\n")
	docsFirst := commit("README.md", "0", "success", "skipped")
	noBundle := commit("a.go", "1", "success", "success")
	write("deploy/helm/gatewright/Chart.yaml", "")
	write("scripts/release-sdk.sh", "")
	good := commit("testdata/bundles/0.1.0/x", "", "success", "success")
	docs := commit("README.md", "1", "success", "skipped")
	moreDocs := commit("README.md", "2", "success", "skipped")
	redDocs := commit("README.md", "2a", "failure", "skipped")
	docsAfterRedDocs := commit("README.md", "2b", "success", "skipped")
	red := commit("a.go", "2", "failure", "failure")
	docsAfterRed := commit("README.md", "3", "success", "skipped")
	running := commit("a.go", "3", "in_progress", "success")
	noRun := commit("a.go", "4", "", "")
	run("git", "update-ref", "refs/remotes/origin/main", "HEAD")
	beside := commit("a.go", "5", "success", "success")

	const wasm, validator = "wasm/gwr-client-contract/", "validators/gwr-wsdl-validation/"
	for _, tt := range []struct{ name, tag, commit, reason string }{
		{"a release", "v0.1.0", good, ""},
		{"a candidate", "v0.1.0-rc.1", good, ""},
		{"a candidate without a golden bundle", "v0.1.0-rc.1", noBundle, ""},
		{"a module", wasm + "v1.0.0", good, ""},
		{"a candidate of a module", wasm + "v1.0.0-rc.1", noBundle, ""},
		{"a validator", validator + "v1.0.0", good, ""},
		{"the chart", "chart/v0.1.1", good, ""}, // without a golden bundle of its version
		{"a candidate of the chart", "chart/v0.1.0-rc.1", good, ""},
		{"the SDK", "sdk/v0.1.1", good, ""},
		{"a candidate of the SDK", "sdk/v0.1.0-rc.1", good, ""},
		{"a commit that changes only documents", "v0.1.0", docs, ""},
		{"another one after it", "v0.1.0", moreDocs, ""},

		{"two numbers", "v0.1", good, "a tag has the form"},
		{"a leading zero", "v0.01.0", good, "a tag has the form"},
		{"build metadata", "v0.1.0+x", good, "a tag has the form"},
		{"a leading zero in a candidate", "v0.1.0-rc.01", good, "a tag has the form"},
		{"an empty pre-release part", "v0.1.0-", good, "a tag has the form"},
		{"another family", "charts/v0.1.0", good, "a tag has the form"},
		{"a name in the family of the chart", "chart/gatewright/v0.1.0", good, "a tag has the form"},
		{"two numbers for the chart", "chart/v0.1", good, "a tag has the form"},
		{"no chart yet", "chart/v0.1.0", noBundle, "there is no deploy/helm/gatewright"},
		{"a package of the SDK", "sdk/policylog/v0.1.0", good, "a tag has the form"},
		{"no check of the SDK yet", "sdk/v0.1.0", noBundle, "there is no scripts/release-sdk.sh"},
		{"a policy without a version", "wasm/gwr-client-contract", good, "a tag has the form"},
		{"no such tag", "v0.2.0", "", "there is no such tag"},
		{"no such policy", "wasm/nope/v1.0.0", good, "there is no wasm/policies/nope"},
		{"a file of a policy", "wasm/gwr-client-contract/main/v1.0.0", good, "a tag has the form"},
		{"no such validator", "validators/nope/v1.0.0", good, "there is no cmd/nope"},
		{"gwr as a validator", "validators/gwr/v1.0.0", good, "gwr is no validator"},
		{"the agent as a validator", "validators/gwr-agent/v1.0.0", good, "gwr-agent is no validator"},
		{"no golden bundle", "v0.1.0", noBundle, "there is no testdata/bundles/0.1.0"},
		{"the golden bundle of another version", "v0.1.1", good, "there is no testdata/bundles/0.1.1"},
		{"a commit beside main", "v0.1.0", beside, "does not lie on main"},
		{"ci has failed", "v0.1.0", red, "ci has not passed " + red + ": failure"},
		{"ci has failed before a change of documents", "v0.1.0", docsAfterRed, "ci has not passed " + red + ": failure"},
		{"ci has failed for a change of documents", "v0.1.0", redDocs, "ci has not passed " + redDocs + ": failure"},
		{"another change of documents after it", "v0.1.0", docsAfterRedDocs, "ci has not passed " + redDocs + ": failure"},
		{"ci still runs", "v0.1.0", running, "ci has not passed " + running + ": in_progress"},
		{"ci has not run", "v0.1.0", noRun, "ci has not run for " + noRun},
		{"only documents so far", wasm + "v1.0.0", docsFirst, "ci has run every job for no commit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.commit != "" {
				run("git", "tag", "-a", "-m", "x", tt.tag, tt.commit)
				defer run("git", "tag", "-d", tt.tag)
			}
			out, ok := command("sh", check, tt.tag)
			if ok != (tt.reason == "") || !strings.Contains(out, tt.reason) {
				t.Errorf("passes: %v, want %q\n%s", ok, tt.reason, out)
			}
		})
	}

	t.Run("GitHub does not answer", func(t *testing.T) {
		if err := os.Remove(filepath.Join(runs, good)); err != nil {
			t.Fatal(err)
		}
		run("git", "tag", "v0.1.0", good)
		defer run("git", "tag", "-d", "v0.1.0")
		if out, ok := command("sh", check, "v0.1.0"); ok {
			t.Errorf("passes:\n%s", out)
		}
	})

	// Rule 7 of spec 014 (criterion 10).
	run("git", "tag", "v0.1.0", good)
	write(definition, "a: 2\n")
	commit("testdata/bundles/0.2.0/x", "", "success", "success")
	run("git", "update-ref", "refs/remotes/origin/main", "HEAD")
	for _, tag := range []string{"v0.2.0-rc.1", "v0.2.0"} {
		run("git", "tag", tag)
		if out, ok := command("sh", check, tag); ok || !strings.Contains(out, "a released definition has changed") {
			t.Errorf("%s with a changed definition: passes: %v\n%s", tag, ok, out)
		}
	}
	run("git", "tag", "-d", "v0.1.0")
	run("git", "tag", "v0.1.0-rc.1", good)
	if out, ok := command("sh", check, "v0.2.0"); !ok {
		t.Errorf("a definition that changed after a candidate:\n%s", out)
	}
}
