package index

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
)

const header = "apiVersion: symplegate.org/v1alpha1\n"

func environment(name string) string {
	return header + "kind: Environment\nmetadata:\n  name: " + name + "\nspec:\n  secretStore: { type: env }\n"
}

func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		p := filepath.FromSlash(rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// buildFindings builds the inputs, by default platform/ and groups/, and
// returns the findings sorted.
func buildFindings(t *testing.T, inputs ...load.Input) (*Built, []finding.Finding) {
	t.Helper()
	if inputs == nil {
		inputs = []load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}}
	}
	b, fs, err := Build(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return b, finding.Sort(fs)
}

func build(t *testing.T, inputs ...load.Input) (*Built, []string) {
	t.Helper()
	b, fs := buildFindings(t, inputs...)
	var out []string
	for _, f := range fs {
		out = append(out, fmt.Sprintf("%s:%d:%d %s %s", f.File, f.Line, f.Column, f.Code, f.Message))
	}
	return b, out
}

func variant(t *testing.T, b *Built, env string) *Index {
	t.Helper()
	for _, ix := range b.Variants() {
		if ix.Env == env {
			return ix
		}
	}
	t.Fatalf("no variant %q", env)
	return nil
}

// A merged value reports the file, line and column of the override.
func TestMergedValuesKeepTheirFile(t *testing.T) {
	t.Chdir("../../testdata/validate/valid-examples/repo")
	b, fs := build(t)
	if len(fs) > 0 {
		t.Fatalf("findings: %v", fs)
	}
	var envs []string
	for _, ix := range b.Environments {
		envs = append(envs, ix.Env)
	}
	if !slices.Equal(envs, []string{"prod", "test"}) {
		t.Fatalf("environments %v", envs)
	}
	for _, c := range []struct {
		env, file string
		line, col int
		value     string
	}{
		{"", "groups/billing/group.yaml", 19, 17, "https://invoices.internal"},
		{"test", "groups/billing/group.yaml", 19, 17, "https://invoices.internal"},
		{"prod", "groups/billing/group.prod.yaml", 9, 17, "https://invoices.prod.internal"},
	} {
		up := variant(t, b, c.env).Groups["billing"].APIs.V["invoices"].Upstream
		if !up.Set() || up.V != c.value || up.Node.File != c.file || up.Node.Line != c.line || up.Node.Column != c.col {
			t.Errorf("%q: upstream %q at %s:%d:%d, want %q at %s:%d:%d", c.env, up.V, up.Node.File, up.Node.Line, up.Node.Column, c.value, c.file, c.line, c.col)
		}
	}
	gold := variant(t, b, "prod").Groups["billing"].APIs.V["invoices"].Plans.V["gold"].RateLimit
	if rl, _ := gold.V.(map[string]any); rl["requests"] != int64(200) || rl["per"] != "1s" {
		t.Errorf("merged rateLimit %v", gold.V)
	}
	if n := gold.Node.Get("requests"); n.File != "groups/billing/group.prod.yaml" || n.Line != 11 {
		t.Errorf("requests at %s:%d", n.File, n.Line)
	}
	if b.Base.Groups["billing"].APIs.V["invoices"].Plans.V["gold"].RateLimit.V.(map[string]any)["requests"] != int64(100) {
		t.Error("the merge changed the base")
	}
}

func TestVariants(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/test.yaml": environment("test"),
		"platform/prod.yaml": environment("prod"),
		"groups/left.yaml":   environment("left"),
		"groups/g.yaml": header + `kind: Group
metadata: { name: g }
spec:
  owner: o@example.com
  apis:
    dev:
      host: dev.example.com
      upstream: https://dev
      environments: [test]
    all:
      host: all.example.com
      upstream: https://all
    bad:
      host: bad.example.com
      upstream: 5
      environments: [test]
`,
		"groups/c1.yaml": header + "kind: Contract\nspec: { client: g:c, api: g:dev, plan: p }\n",
		// the API is left out of group.yaml, so its environments are unknown
		"groups/c4.yaml":      header + "kind: Contract\nspec: { client: g:c, api: g:bad, plan: p }\n",
		"groups/c2.yaml":      header + "kind: Contract\nspec: { client: g:c, api: g:all, plan: p }\n",
		"groups/c3.yaml":      header + "kind: Contract\nspec: { client: g:c, api: g:none, plan: p }\n",
		"groups/staging.yaml": header + "kind: GroupOverride\nmetadata: { group: g, environment: staging }\nspec: {}\n",
		"groups/g.left.yaml":  header + "kind: GroupOverride\nmetadata: { group: g, environment: left }\nspec: {}\n",
		// a SCHEMA finding leaves the API out of the override for prod
		"groups/g.prod.yaml":    header + "kind: GroupOverride\nmetadata: { group: g, environment: prod }\nspec: { apis: { dev: { upstream: 5 } } }\n",
		"groups/g.test.yaml":    header + "kind: GroupOverride\nmetadata: { group: g, environment: test }\nspec: { apis: { all: { docs: https://docs } } }\n",
		"groups/h.yaml":         header + "kind: Group\nmetadata: { name: h }\nspec: { owner: o@example.com }\n",
		"groups/h.staging.yaml": header + "kind: GroupOverride\nmetadata: { group: h, environment: staging }\nspec: {}\n",
	})
	b, raw := buildFindings(t)
	var fs []string
	for _, f := range raw {
		fs = append(fs, fmt.Sprintf("%s:%d:%d %s %s %v", f.File, f.Line, f.Column, f.Code, f.Message, f.Units))
	}
	want := []string{
		"groups/g.prod.yaml:4:34 SCHEMA apis.dev.upstream: must be a string [group g @prod]",
		"groups/g.test.yaml:4:24 OVERRIDE_STRUCTURE apis.all.docs: does not exist in the Group; an override cannot add it [group g @test]",
		"groups/g.yaml:16:17 SCHEMA apis.bad.upstream: must be a string [group g]",
		"groups/h.staging.yaml:3:36 OVERRIDE_ENVIRONMENT metadata.environment: environment \"staging\" does not exist [group h @staging]",
		"groups/left.yaml:2:7 SOURCE_KIND an Environment is a platform resource and is read only from --platform [platform Environment left @left]",
		"groups/staging.yaml:3:36 OVERRIDE_ENVIRONMENT metadata.environment: environment \"staging\" does not exist [group g @staging]",
	}
	if !slices.Equal(fs, want) {
		t.Errorf("findings\n%q\nwant\n%q", fs, want)
	}
	contracts := func(ix *Index) []string {
		var out []string
		for _, c := range ix.Contracts {
			out = append(out, c.API.V)
		}
		return out
	}
	for env, want := range map[string][]string{"": {"g:dev", "g:all", "g:none", "g:bad"}, "test": {"g:dev", "g:all", "g:none", "g:bad"}, "prod": {"g:all", "g:none", "g:bad"}} {
		if got := contracts(variant(t, b, env)); !slices.Equal(got, want) {
			t.Errorf("%q: contracts %v, want %v", env, got, want)
		}
	}
	if len(b.Environments) != 2 {
		t.Errorf("%d environments, the one left out has no variant", len(b.Environments))
	}
	if !b.Base.Base || b.Environments[0].Base {
		t.Error("the base is not marked")
	}
}

// An Environment named "" is left in by LOAD_NAME, so it is merged and
// checked like any other.
func TestEmptyEnvironmentName(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/empty.yaml": environment(`""`),
		"groups/g.yaml":       header + "kind: Group\nmetadata: { name: g }\nspec: { owner: o@example.com }\n",
		"groups/g.empty.yaml": header + "kind: GroupOverride\nmetadata: { group: g, environment: \"\" }\nspec: { clients: { c: {} } }\n",
	})
	b, fs := build(t)
	want := []string{
		`groups/g.empty.yaml:3:36 LOAD_NAME metadata.environment: "" is not a valid name (lower-case letters, digits and "-", at most 63 characters)`,
		"groups/g.empty.yaml:4:9 OVERRIDE_STRUCTURE clients: does not exist in the Group; an override cannot add it",
		`platform/empty.yaml:4:9 LOAD_NAME metadata.name: "" is not a valid name (lower-case letters, digits and "-", at most 63 characters)`,
	}
	if !slices.Equal(fs, want) {
		t.Errorf("findings\n%q\nwant\n%q", fs, want)
	}
	if len(b.Environments) != 1 || b.Environments[0].Env != "" || b.Environments[0].Base {
		t.Errorf("environments %+v", b.Environments)
	}
}

// A resource whose identity cannot be read is neither indexed nor a
// reference target; definitions are sorted by version.
func TestIdentities(t *testing.T) {
	t.Chdir(t.TempDir())
	def := func(name, version string) string {
		return header + "kind: PolicyDefinition\nmetadata: { name: " + name + ", version: " + version + " }\nspec:\n  interface: { category: traffic, directions: [request], capabilities: [], configSchema: true }\n  implementation: { type: envoy, filter: f }\n"
	}
	writeFiles(t, map[string]string{
		"platform/a.yaml": def("rate-limit", "1.10.0"),
		"platform/b.yaml": def("rate-limit", "1.9.0"),
		"platform/c.yaml": def("rate-limit", "x"),
		"platform/d.yaml": def("jwt", "1"),
		"groups/g.yaml":   header + "kind: Group\nmetadata: { name: g }\nspec: { owner: o@example.com, apis: { a: { host: a.example.com, upstream: https://a } } }\n",
		"groups/c.yaml":   header + "kind: Contract\nspec: { client: 5, api: g:a, plan: p }\n",
		"groups/h.yaml":   header + "kind: Group\nmetadata: { name: [h] }\nspec: { owner: o@example.com }\n",
	})
	b, fs := build(t)
	want := []string{
		"groups/c.yaml:3:17 SCHEMA client: must be a string",
		"groups/h.yaml:3:19 SCHEMA metadata.name: must be a string",
		"platform/c.yaml:3:40 SCHEMA metadata.version: must be a version MAJOR.MINOR.PATCH of digits without leading zeros",
		"platform/d.yaml:3:33 SCHEMA metadata.version: must be a string",
	}
	if !slices.Equal(fs, want) {
		t.Errorf("findings\n%q\nwant\n%q", fs, want)
	}
	var versions []string
	for _, d := range b.Base.Definitions["rate-limit"] {
		versions = append(versions, d.Version.V)
	}
	if !slices.Equal(versions, []string{"x", "1.9.0", "1.10.0"}) {
		t.Errorf("versions %v", versions)
	}
	if _, ok := b.Base.Definitions["jwt"]; ok || b.Base.targets[model.Identity{Kind: model.KindPolicyDefinition, Name: "jwt"}] {
		t.Error("a definition without a readable version is indexed")
	}
	if len(b.Base.Contracts) != 0 || len(b.Base.Groups) != 1 {
		t.Errorf("%d contracts, %d groups", len(b.Base.Contracts), len(b.Base.Groups))
	}
}

// An override that the load stage leaves out is not merged.
func TestLeftOutOverrides(t *testing.T) {
	t.Chdir(t.TempDir())
	add := func(name, key string) string {
		return header + "kind: GroupOverride\nmetadata: { group: " + name + ", environment: prod }\nspec: { apis: { a: { " + key + ": https://docs } } }\n"
	}
	writeFiles(t, map[string]string{
		"platform/prod.yaml":   environment("prod"),
		"groups/g/group.yaml":  header + "kind: Group\nmetadata: { name: g }\nspec: { owner: o@example.com, apis: { a: { host: a.example.com, upstream: https://a } } }\n",
		"groups/g/a.prod.yaml": add("g", "docs"),
		"groups/g/b.prod.yaml": add("g", "description"),
		"groups/h/group.yaml":  header + "kind: Group\nmetadata: { name: h }\nspec: { owner: o@example.com }\n",
		"groups/h/g.prod.yaml": add("g", "openapi"),
	})
	_, fs := build(t,
		load.Input{Value: "platform", Path: "platform", Platform: true},
		load.Input{Value: "g=groups/g", Path: "groups/g", Group: "g"},
		load.Input{Value: "h=groups/h", Path: "groups/h", Group: "h"},
	)
	want := []string{
		"groups/g/a.prod.yaml:4:22 OVERRIDE_STRUCTURE apis.a.docs: does not exist in the Group; an override cannot add it",
		"groups/g/b.prod.yaml:3:20 LOAD_DUPLICATE GroupOverride g for prod is already defined at groups/g/a.prod.yaml:3:20",
		"groups/h/g.prod.yaml:3:20 SOURCE_GROUP group g lies outside --source h=groups/h",
	}
	if !slices.Equal(fs, want) {
		t.Errorf("findings\n%q\nwant\n%q", fs, want)
	}
}

func TestLookups(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/prod.yaml": environment("prod"),
		"groups/g.yaml": header + `kind: Group
metadata: { name: g }
spec:
  owner: o@example.com
  apis:
    bad:
      host: bad.example.com
      upstream: https://bad
      timeout: 5s
    good:
      host: good.example.com
      upstream: https://good
`,
		"groups/g.prod.yaml": header + `kind: GroupOverride
metadata: { group: g, environment: prod }
spec:
  apis:
    good:
      upstream: 5
`,
		"other/h.yaml":  header + "kind: Group\nmetadata: { name: h }\nspec: { owner: o@example.com }\n",
		"groups/k.yaml": header + "kind: Group\nmetadata: { name: k }\nspec: { owner: o@example.com, apis: 5 }\n",
	})
	b, _ := build(t,
		load.Input{Value: "platform", Path: "platform", Platform: true},
		load.Input{Value: "groups", Path: "groups"},
		load.Input{Value: "x=other", Path: "other", Group: "x"},
	)
	for _, c := range []struct {
		env, ref string
		want     Status
	}{
		{"", "g:good", Found},
		{"", "g:bad", Unknown},
		{"", "g:none", NotFound},
		{"", "g/invalid", Unknown},
		{"", "nowhere:x", NotFound},
		{"", "h:x", Unknown},
		{"", "k:x", Unknown},
		{"prod", "g:good", Unknown},
		{"prod", "g:bad", Unknown},
	} {
		if _, got := variant(t, b, c.env).API(c.ref); got != c.want {
			t.Errorf("%q: API(%q) = %d, want %d", c.env, c.ref, got, c.want)
		}
	}
	if g := b.Base.Groups["g"]; g.APIs.V["good"].Upstream.Unknown || !g.APIs.V["bad"].Unknown || !g.APIs.V["bad"].Host.Unknown {
		t.Error("unknown parts of the base")
	}
	if _, st := b.Base.Group("h"); st != Unknown {
		t.Errorf("a Group left out by SOURCE_GROUP: %d", st)
	}
	if model.KindGroup != b.Base.Groups["g"].Kind {
		t.Error("kind")
	}
}
