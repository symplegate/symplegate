package index

import (
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

func definition(apiVersion, name, version string) string {
	return "apiVersion: " + apiVersion + "\nkind: PolicyDefinition\nmetadata: { name: " + name + ", version: \"" + version + `" }
spec:
  interface: { category: traffic, directions: [request], capabilities: [], configSchema: { type: object } }
  implementation: { type: envoy, filter: envoy.filters.http.x }
`
}

const v1 = "gatewright.org/v1alpha1"

// Definition references find active definitions and those the load stage
// left out; a version of another form counts for its name.
func TestDefinitionLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/prod.yaml":       environment("prod"),
		"platform/jwt-1.0.0.yaml":  definition(v1, "jwt", "1.0.0"),
		"platform/jwt-1.2.0.yaml":  definition(v1, "jwt", "1.2.0"),
		"platform/jwt-1.5.0.yaml":  definition("gatewright.org/v1", "jwt", "1.5.0"),
		"platform/jwt-2.0.0.yaml":  definition(v1, "jwt", "2.0.0"),
		"platform/jwt-3.0.0.yaml":  definition("gatewright.org/v1", "jwt", "3.0.0"),
		"platform/left-1.0.0.yaml": definition("gatewright.org/v1", "left", "1.0.0"),
		"platform/oas-1.0.yaml":    definition(v1, "oas", "1.0"),
		"platform/mix-1.0.0.yaml":  definition(v1, "mix", "1.0.0"),
		"platform/mix-2.0.yaml":    definition(v1, "mix", "2.0"),
		"platform/two-1.0.0.yaml":  definition(v1, "two", "1.0.0"),
		"platform/two-1.3.0.yaml":  definition(v1, "two", "1.3.0"),
		"platform/lo-1.0.0.yaml":   definition(v1, "lo", "1.0.0"),
		"platform/lo-2.0.yaml":     definition("gatewright.org/v1", "lo", "2.0"),
		"platform/lm-1.1.0.yaml":   definition("gatewright.org/v1", "lm", "1.1.0"),
		"platform/lm-1.2.0.yaml":   definition(v1, "lm", "1.2.0"),
		"platform/lm-1.3.0.yaml":   definition("gatewright.org/v1", "lm", "1.3.0"),
		"groups/g.yaml":            header + "kind: Group\nmetadata: { name: g }\nspec: { owner: o@example.com }\n",
	})
	b, _ := build(t)
	for _, c := range []struct {
		ref     string
		want    Status
		version string
	}{
		{"jwt", Found, "2.0.0"},
		{"jwt@1", Unknown, ""}, // 1.5.0 is left out
		{"jwt@1.0.0", Found, "1.0.0"},
		{"jwt@1.2.0", Found, "1.2.0"},
		{"jwt@1.1.0", NoVersion, ""},
		{"jwt@1.5.0", Unknown, ""},
		{"jwt@2", Found, "2.0.0"},
		{"jwt@2.0.0", Found, "2.0.0"},
		{"jwt@3", Unknown, ""},
		{"jwt@4", NoVersion, ""},
		{"jwt@0", NoVersion, ""},
		{"cors", NotFound, ""},
		{"cors@1", NotFound, ""},
		{"left", Unknown, ""},
		{"left@1", Unknown, ""},
		{"left@2", NoVersion, ""},
		{"oas", Found, "1.0"},
		{"oas@1", Unknown, ""},
		{"oas@1.0.0", Unknown, ""},
		{"mix@1", Found, "1.0.0"},
		{"mix@1.0.0", Found, "1.0.0"},
		{"mix@2", Unknown, ""},
		{"mix@3.0.0", Unknown, ""},
		{"two@1", Found, "1.3.0"},
		{"lo@1", Found, "1.0.0"},
		{"lo@2", Unknown, ""}, // a left-out version of another form counts for its name
		{"lm@1", Unknown, ""}, // the highest of two left-out matches is above the active one
		{"lm@1.2.0", Found, "1.2.0"},
	} {
		r, ok := model.ParseDefinitionRef(c.ref)
		if !ok {
			t.Fatalf("%q does not parse", c.ref)
		}
		d, got := b.Base.Definition(r)
		version := ""
		if d != nil {
			version = d.ID.Version
		}
		if got != c.want || version != c.version {
			t.Errorf("Definition(%q) = %s, %d; want %s, %d", c.ref, version, got, c.version, c.want)
		}
	}
}

// A named policy is looked up in the group, the groups above it, then on
// the platform; a group above that is not among the inputs is passed over.
func TestNamedPolicyLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	group := func(apiVersion, name, spec string) string {
		return "apiVersion: " + apiVersion + "\nkind: Group\nmetadata: { name: " + name + " }\nspec: " + spec + "\n"
	}
	policy := func(apiVersion, name string) string {
		return "apiVersion: " + apiVersion + "\nkind: Policy\nmetadata: { name: " + name + " }\nspec: { ref: jwt@1 }\n"
	}
	binding := func(apiVersion, name string) string {
		return "apiVersion: " + apiVersion + "\nkind: PolicyBinding\nmetadata: { name: " + name + " }\nspec: { selector: {}, reason: r }\n"
	}
	writeFiles(t, map[string]string{
		"platform/prod.yaml":      environment("prod"),
		"platform/staging.yaml":   "apiVersion: gatewright.org/v1\nkind: Environment\nmetadata: { name: staging }\nspec: { secretStore: { type: env } }\n",
		"platform/plat.yaml":      policy(v1, "plat"),
		"platform/gone.yaml":      policy("gatewright.org/v1", "gone"),
		"platform/broken.yaml":    "apiVersion: " + v1 + "\nkind: Policy\nmetadata: { name: broken }\nspec: { ref: 5 }\n",
		"platform/base.yaml":      binding(v1, "base"),
		"platform/gone-base.yaml": binding("gatewright.org/v1", "gone-base"),
		"groups/a.yaml":           group(v1, "a", "{ owner: o@example.com, policies: { p: { ref: jwt@1 }, bad: { ref: 5 } }, policyBindings: { gb: { selector: {}, reason: r } } }"),
		"groups/a-b-c.yaml":       group(v1, "a/b/c", "{}"),
		"groups/x.yaml":           group("gatewright.org/v1", "x", "{ owner: o@example.com }"),
		"groups/x-y.yaml":         group(v1, "x/y", "{}"),
		"groups/u.yaml":           group(v1, "u", "{ owner: o@example.com, policies: 5, policyBindings: 5 }"),
	})
	b, _ := build(t)
	ix := b.Base
	for _, c := range []struct {
		from, name string
		want       Status
		in         string // the group the policy is found in, "" for the platform
	}{
		{"a/b/c", "p", Found, "a"},
		{"a/b/c", "bad", Unknown, ""},
		{"a/b/c", "plat", Found, ""},
		{"a/b/c", "gone", Unknown, ""},
		{"a/b/c", "none", NotFound, ""},
		{"a", "p", Found, "a"},
		{"x/y", "none", Unknown, ""},
		{"u", "plat", Unknown, ""},
		{"", "p", NotFound, ""},
		{"", "plat", Found, ""},
		{"", "gone", Unknown, ""},
		{"", "broken", Unknown, ""},
	} {
		e, g, got := ix.NamedPolicy(c.from, c.name)
		if got != c.want {
			t.Errorf("NamedPolicy(%q, %q) = %d, want %d", c.from, c.name, got, c.want)
		}
		if found := e != nil && e.Ref.V == "jwt@1"; found != (c.want == Found) {
			t.Errorf("NamedPolicy(%q, %q) returned %v, want the named policy only when found", c.from, c.name, e)
		}
		if in := ""; g != nil || c.in != "" {
			if g != nil {
				in = g.Path
			}
			if in != c.in {
				t.Errorf("NamedPolicy(%q, %q) found it in group %q, want %q", c.from, c.name, in, c.in)
			}
		}
	}
	a, u := ix.Groups["a"], ix.Groups["u"]
	for _, c := range []struct {
		g    *model.Group
		name string
		want Status
	}{
		{nil, "base", Found},
		{nil, "gone-base", Unknown},
		{nil, "gb", NotFound},
		{a, "gb", Found},
		{a, "base", NotFound},
		{u, "gb", Unknown},
	} {
		if got := ix.Binding(c.g, c.name); got != c.want {
			t.Errorf("Binding(%v, %q) = %d, want %d", c.g != nil, c.name, got, c.want)
		}
	}
	for name, want := range map[string]Status{"prod": Found, "staging": Unknown, "dev": NotFound} {
		if got := ix.EnvironmentNamed(name); got != want {
			t.Errorf("EnvironmentNamed(%q) = %d, want %d", name, got, want)
		}
	}
	if Client(u, "x") != NotFound || APIIn(u, "x") != NotFound {
		t.Error("a group without clients and APIs")
	}
}

// FromOverride holds the positions of the overrides merged into a
// variant, and nothing for the base.
func TestFromOverride(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFiles(t, map[string]string{
		"platform/prod.yaml": environment("prod"),
		"platform/test.yaml": environment("test"),
		"groups/g.yaml":      header + "kind: Group\nmetadata: { name: g }\nspec:\n  owner: o@example.com\n  clients:\n    app: { clientId: x }\n    other: { clientId: z }\n",
		"groups/g.prod.yaml": header + "kind: GroupOverride\nmetadata: { group: g, environment: prod }\nspec:\n  clients:\n    app: { clientId: y }\n",
	})
	b, fs := build(t)
	if len(fs) > 0 {
		t.Fatalf("findings: %v", fs)
	}
	at := func(n *source.Node) finding.Position {
		return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
	}
	prod, test := variant(t, b, "prod"), variant(t, b, "test")
	app := prod.Groups["g"].Clients.V["app"]
	base := b.Base.Groups["g"].Clients.V["app"]
	if !prod.FromOverride(at(app.ClientID.Node)) || app.ClientID.V != "y" {
		t.Errorf("the merged clientId %v is not from the override", at(app.ClientID.Node))
	}
	for _, c := range []struct {
		ix  *Index
		pos finding.Position
	}{
		{prod, at(base.ClientID.Node)},
		{prod, at(app.Key)},
		{prod, at(prod.Groups["g"].Clients.V["other"].ClientID.Node)},
		{test, at(app.ClientID.Node)},
		{b.Base, at(app.ClientID.Node)},
	} {
		if c.ix.FromOverride(c.pos) {
			t.Errorf("%q: %v is from an override", c.ix.Env, c.pos)
		}
	}
}
