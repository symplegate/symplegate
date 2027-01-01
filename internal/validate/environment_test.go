package validate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
)

// For every Environment of the golden cases, Get reports what a whole run
// reports for it but ENV_SERVICE_UNUSED, and returns it only without an error. If
// a file is no valid YAML, it reports that instead.
func TestEnvironments(t *testing.T) {
	root, err := filepath.Abs("../../testdata/validate")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := filepath.Glob(root + "/*/repo/platform")
	if err != nil {
		t.Fatal(err)
	}
	good, bad, warned := 0, 0, 0
	for _, dir := range cases {
		t.Chdir(filepath.Dir(dir))
		inputs := []load.Input{}
		in, err := load.ParsePlatform("platform/")
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, in)
		envs, err := LoadEnvironments(inputs)
		if err != nil {
			t.Fatal(dir, err)
		}
		loaded, err := load.Load(inputs)
		if err != nil {
			t.Fatal(dir, err)
		}
		a, err := analyse(Options{Inputs: inputs}, loaded, withoutLoads)
		if err != nil {
			t.Fatal(dir, err)
		}
		for name := range loaded.EnvironmentNames() {
			key := (model.Identity{Kind: model.KindEnvironment, Name: name}).String()
			var want []finding.Finding
			for _, s := range a.found {
				if slices.ContainsFunc(s.Units, func(u finding.Unit) bool { return u.Key == key }) && s.Code != codeEnvServiceUnused {
					want = append(want, s.Finding)
				}
			}
			var unread []finding.Finding
			for _, f := range loaded.Findings {
				if f.Code == load.CodeLoadYAML {
					unread = append(unread, f)
				}
			}
			if len(unread) > 0 {
				want = unread
			}
			want = finding.Sort(want)
			env, got, err := envs.Get(name)
			if err != nil {
				t.Errorf("%s: %s: %v", dir, name, err)
			}
			same := func(a, b finding.Finding) bool {
				return a.Code == b.Code && a.Severity == b.Severity && a.Position == b.Position && a.Message == b.Message
			}
			if !slices.EqualFunc(got, want, same) {
				t.Errorf("%s: %s: got\n%v\nwant\n%v", dir, name, got, want)
			}
			failed := finding.Count(want).Errors > 0
			if (env == nil) != failed || env != nil && env.ID.Name != name {
				t.Errorf("%s: %s: Environment %v, errors %t", dir, name, env, failed)
			}
			switch {
			case failed:
				bad++
			case len(want) > 0:
				warned++
			default:
				good++
			}
		}
	}
	if good < 100 || bad < 20 || warned < 2 {
		t.Errorf("%d Environments without a finding, %d with an error, %d with a warning", good, bad, warned)
	}
}

// A file that another resource names is not read, so it cannot stop a rollback.
func TestEnvironmentFiles(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("no permission is missing")
	}
	t.Chdir(t.TempDir())
	env := func(name string) string {
		return "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: " + name + " }\nspec:\n  secretStore: { type: file, pathPrefix: /secrets }\n  trust:\n    signers:\n      - name: ci\n        keyless: { issuer: https://x, subject: y, trustedRoot: " + name + ".json }\n    verify:\n      bundle: { signers: [ci] }\n"
	}
	for name, text := range map[string]string{"a.yaml": env("prod") + "---\n" + env("test"), "prod.json": `{"mediaType":"application/vnd.dev.sigstore.trustedroot+json","certificateAuthorities":[{}]}`, "test.json": "{}"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod("test.json", 0); err != nil {
		t.Fatal(err)
	}
	in, err := load.ParsePlatform(".")
	if err != nil {
		t.Fatal(err)
	}
	envs, err := LoadEnvironments([]load.Input{in})
	if err != nil {
		t.Fatal(err)
	}
	if e, found, err := envs.Get("prod"); e == nil || len(found) > 0 || err != nil {
		t.Errorf("prod: %v, %v, %v", e, found, err)
	}
	if e, _, err := envs.Get("test"); e != nil || err == nil || !strings.Contains(err.Error(), "a.yaml:21:64: permission denied") {
		t.Errorf("test: %v, %v", e, err)
	}
}
