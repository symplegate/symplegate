package load

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// load writes files into a temporary directory and loads it with inputs
// given as option values: "p:<path>" for --platform, otherwise --source.
func load(t *testing.T, files map[string]string, options ...string) *Result {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, files)
	t.Chdir(dir)
	var inputs []Input
	for _, o := range options {
		if p, ok := strings.CutPrefix(o, "p:"); ok {
			inputs = append(inputs, Input{Value: p, Path: p, Platform: true})
			continue
		}
		in, err := ParseSource(o)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, in)
	}
	r, err := Load(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func groupDoc(name, body string) string {
	return fmt.Sprintf("apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: %s\nspec:\n%s", name, body)
}

func codes(r *Result) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, fmt.Sprintf("%s %s:%d:%d", f.Code, f.File, f.Line, f.Column))
	}
	slices.Sort(out)
	return out
}

func TestLoadNameClauses(t *testing.T) {
	ruleset := "apiVersion: gatewright.org/v1alpha1\nkind: Ruleset\nmetadata:\n  name: style\nspec:\n  rules:\n    Bad_Rule: {}\n"
	tests := []struct {
		name string
		body string
		want string
	}{
		{"clients", "  clients:\n    Bad: {}\n", "clients"},
		{"apis", "  apis:\n    Bad: {}\n", "apis"},
		{"plans", "  apis:\n    invoices:\n      plans:\n        Bad: {}\n", "apis.invoices.plans"},
		{"policies", "  policies:\n    Bad: {}\n", "policies"},
		{"policyBindings", "  policyBindings:\n    Bad: {}\n", "policyBindings"},
		{"exemptions", "  exemptions:\n    Bad: {}\n", "exemptions"},
		{"rulesets", "  rulesets:\n    Bad: {}\n", "rulesets"},
		{"rules of a group ruleset", "  rulesets:\n    style:\n      rules:\n        Bad: {}\n", "rulesets.style.rules"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := load(t, map[string]string{"p/env.yaml": env, "g/billing.yaml": groupDoc("billing", tt.body)}, "p:p", "g")
			if len(r.Findings) != 1 || r.Findings[0].Code != CodeLoadName || !strings.HasPrefix(r.Findings[0].Message, tt.want+": key ") {
				t.Errorf("got %v, want one LOAD_NAME for %s", r.Findings, tt.want)
			}
		})
	}
	t.Run("rules of a platform ruleset", func(t *testing.T) {
		r := load(t, map[string]string{"p/env.yaml": env, "p/style.yaml": ruleset}, "p:p")
		if len(r.Findings) != 1 || !strings.HasPrefix(r.Findings[0].Message, "rules: key ") {
			t.Errorf("got %v", r.Findings)
		}
	})
	t.Run("keys of an override", func(t *testing.T) {
		override := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: billing\n  environment: prod\nspec:\n  clients:\n    Bad: {}\n"
		r := load(t, map[string]string{"p/env.yaml": env, "g/billing.yaml": groupDoc("billing", "  clients: {}\n"), "g/billing.prod.yaml": override}, "p:p", "g")
		if len(r.Findings) != 0 {
			t.Errorf("got %v, want no LOAD_NAME for the keys of an override", r.Findings)
		}
	})
	t.Run("name of an override", func(t *testing.T) {
		override := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  name: Billing\n  group: billing\n  environment: prod\nspec: {}\n"
		r := load(t, map[string]string{"p/env.yaml": env, "g/billing.yaml": groupDoc("billing", "  clients: {}\n"), "g/billing.prod.yaml": override}, "p:p", "g")
		if len(r.Findings) != 0 {
			t.Errorf("got %v, want no LOAD_NAME for metadata.name of an override, which is SCHEMA only", r.Findings)
		}
	})
	t.Run("segment of an override", func(t *testing.T) {
		override := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: Billing\n  environment: prod\nspec: {}\n"
		r := load(t, map[string]string{"p/env.yaml": env, "g/billing.yaml": groupDoc("Billing", "  clients: {}\n"), "g/billing.prod.yaml": override}, "p:p", "g")
		if got := codes(r); !slices.Equal(got, []string{"LOAD_NAME g/billing.prod.yaml:4:10", "LOAD_NAME g/billing.yaml:4:9"}) {
			t.Errorf("got %v", got)
		}
		want := `metadata.group: segment "Billing" is not a valid name (lower-case letters, digits and "-", at most 63 characters)`
		for _, f := range r.Findings {
			if f.File == "g/billing.prod.yaml" && f.Message != want {
				t.Errorf("message %q, want %q", f.Message, want)
			}
		}
	})
}

func TestTheFirstDuplicateIsUsed(t *testing.T) {
	r := load(t, map[string]string{"p/env.yaml": env, "g/a.yaml": groupDoc("billing", "  clients: {}\n"), "g/b.yaml": groupDoc("billing", "  clients: {}\n")}, "p:p", "g")
	for _, res := range r.Resources {
		if res.Kind != "Group" {
			continue
		}
		if want := res.File.Path == "g/b.yaml"; res.Left != want {
			t.Errorf("%s: Left = %v, want %v", res.File.Path, res.Left, want)
		}
	}
}

// SOURCE_GROUP and GROUP_MISSING take the group from metadata.name,
// metadata.group or spec.api alone; an api not in the form
// <group-path>:<name> has no group, so REF_FORM reports it instead.
func TestGroupWithoutCompleteIdentity(t *testing.T) {
	contract := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  api: billing:invoices\n"
	badName := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: sales:app\n  api: billing:Invoices\n"
	override := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: billing\nspec: {}\n"
	// An override with metadata.name instead of metadata.group has no group.
	nameOnly := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  name: billing\n  environment: prod\nspec: {}\n"
	r := load(t, map[string]string{"p/env.yaml": env, "s/contract.yaml": contract, "s/bad-name.yaml": badName, "s/override.yaml": override, "s/name-only.yaml": nameOnly}, "p:p", "sales=s")
	if got := codes(r); !slices.Equal(got, []string{"SOURCE_GROUP s/contract.yaml:4:8", "SOURCE_GROUP s/override.yaml:4:10"}) {
		t.Errorf("bound: got %v", got)
	}
	r = load(t, map[string]string{"p/env.yaml": env, "s/override.yaml": override, "s/name-only.yaml": nameOnly}, "p:p", "s")
	if got := codes(r); !slices.Equal(got, []string{"GROUP_MISSING s/override.yaml:4:10"}) {
		t.Errorf("unbound: got %v", got)
	}
}

// An empty group path is a group path: LOAD_NAME reports it, it lies
// outside every bound source, and an override of it and a group below it
// need the Group "" among the inputs. A Group "" has one segment and needs
// no Group above it.
func TestEmptyGroupPath(t *testing.T) {
	group := groupDoc(`""`, "  clients: {}\n")
	below := groupDoc("/orders", "  clients: {}\n")
	override := "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: \"\"\n  environment: prod\nspec: {}\n"
	r := load(t, map[string]string{"p/env.yaml": env, "s/group.yaml": group, "s/override.yaml": override}, "p:p", "sales=s")
	if got := codes(r); !slices.Equal(got, []string{"LOAD_NAME s/group.yaml:4:9", "LOAD_NAME s/override.yaml:4:10", "SOURCE_GROUP s/group.yaml:4:9", "SOURCE_GROUP s/override.yaml:4:10"}) {
		t.Errorf("bound: got %v", got)
	}
	r = load(t, map[string]string{"p/env.yaml": env, "s/override.yaml": override, "s/below.yaml": below}, "p:p", "s")
	if got := codes(r); !slices.Equal(got, []string{"GROUP_MISSING s/below.yaml:4:9", "GROUP_MISSING s/override.yaml:4:10", "LOAD_NAME s/below.yaml:4:9", "LOAD_NAME s/override.yaml:4:10"}) {
		t.Errorf("without the Group: got %v", got)
	}
	r = load(t, map[string]string{"p/env.yaml": env, "s/group.yaml": group, "s/override.yaml": override, "s/below.yaml": below}, "p:p", "s")
	if got := codes(r); !slices.Equal(got, []string{"LOAD_NAME s/below.yaml:4:9", "LOAD_NAME s/group.yaml:4:9", "LOAD_NAME s/override.yaml:4:10"}) {
		t.Errorf("with the Group: got %v", got)
	}
}

// LOAD_NAME checks every document whose kind is known, also one that a
// wrong apiVersion, SOURCE_KIND, SOURCE_GROUP or LOAD_DUPLICATE leaves out;
// a document of an unknown kind has no names to check.
func TestNamesOfLeftOutDocuments(t *testing.T) {
	binding := "apiVersion: gatewright.org/v1alpha1\nkind: PolicyBinding\nmetadata:\n  name: Bad\nspec: {}\n"
	unknown := "apiVersion: gatewright.org/v1alpha1\nkind: Gateway\nmetadata:\n  name: Bad\nspec: {}\n"
	files := map[string]string{
		"p/env.yaml":     env,
		"s/binding.yaml": binding,
		"s/unknown.yaml": unknown,
		"s/a.yaml":       groupDoc("Dup", "  clients:\n    Bad: {}\n"),
		"s/b.yaml":       groupDoc("Dup", "  clients:\n    Bad: {}\n"),
		"s/old.yaml":     strings.Replace(groupDoc("Old", "  clients: {}\n"), "v1alpha1", "v1", 1),
		"o/outside.yaml": groupDoc("Out", "  clients: {}\n"),
	}
	r := load(t, files, "p:p", "s", "sales=o")
	want := []string{
		"LOAD_DUPLICATE s/b.yaml:4:9",
		"LOAD_NAME o/outside.yaml:4:9",
		"LOAD_NAME s/a.yaml:4:9", "LOAD_NAME s/a.yaml:7:5",
		"LOAD_NAME s/b.yaml:4:9", "LOAD_NAME s/b.yaml:7:5",
		"LOAD_NAME s/binding.yaml:4:9",
		"LOAD_NAME s/old.yaml:4:9",
		"SOURCE_GROUP o/outside.yaml:4:9",
		"SOURCE_KIND s/binding.yaml:2:7",
	}
	if got := codes(r); !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestDatesAsNames(t *testing.T) {
	r := load(t, map[string]string{"p/env.yaml": env, "g/a.yaml": groupDoc("2027-01-01", "  clients: {}\n"), "g/b.yaml": groupDoc("2027-01-01/x", "  clients: {}\n")}, "p:p", "g")
	if len(r.Findings) != 0 {
		t.Errorf("got %v, want a group whose name looks like a date to count", r.Findings)
	}
}

// A file that two inputs reach through a link is read once and belongs to
// the input with the longer path.
func TestOverlapThroughALink(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"p/env.yaml": env, "groups/sales/group.yaml": groupDoc("sales", "  clients: {}\n")})
	if err := os.Symlink("groups", filepath.Join(dir, "grp")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	sales, err := ParseSource("sales=grp/sales/")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Load([]Input{{Value: "p", Path: "p", Platform: true}, {Value: "groups", Path: "groups"}, sales})
	if err != nil {
		t.Fatal(err)
	}
	var groups []*File
	for _, f := range r.Files {
		if strings.HasSuffix(f.Path, "group.yaml") {
			groups = append(groups, f)
		}
	}
	if len(r.Findings) != 0 || len(groups) != 1 || groups[0].Input.Group != "sales" || groups[0].Path != "grp/sales/group.yaml" {
		t.Errorf("findings %v, files %+v; want one file of the sales source", r.Findings, groups)
	}
}

func TestUnits(t *testing.T) {
	binding := "apiVersion: gatewright.org/v1alpha1\nkind: PolicyBinding\nmetadata:\n  name: b\nspec: {}\n"
	contract := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: sales:app\n  api: sales:invoices\n"
	nogroup := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: sales:app\n  api: invoices\n"
	files := map[string]string{
		"p/env.yaml":           env,
		"b/broken.yaml":        "a: [\n",
		"b/binding.yaml":       binding,
		"b/billing.yaml":       groupDoc("billing", "  clients:\n    Bad: {}\n"),
		"u/broken.yaml":        "a: [\n",
		"u/a.yaml":             contract,
		"u/b.yaml":             contract,
		"u/orphan.yaml":        groupDoc("x/y", "  clients: {}\n"),
		"u/unnamed-group.yaml": "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata: {}\nspec:\n  clients:\n    Bad: {}\n",
		// a contract whose api has no group path belongs to its bound source
		"b/c1.yaml":           nogroup,
		"b/c2.yaml":           nogroup,
		"b/billing.Prod.yaml": "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata: { group: billing, environment: Prod }\nspec: {}\n",
	}
	r := load(t, files, "p:p", "billing=b", "u")
	got := map[string]string{}
	for _, f := range r.Findings {
		var units []string
		for _, u := range f.Units {
			units = append(units, u.String())
		}
		if o := f.Other; o != nil {
			units = append(units, "; other "+o.File)
			for _, u := range o.Units {
				units = append(units, u.String())
			}
		}
		got[fmt.Sprintf("%s %s", f.Code, f.File)] = strings.Join(units, " ")
	}
	want := map[string]string{
		"LOAD_YAML b/broken.yaml":        "file b/broken.yaml of billing",
		"LOAD_YAML u/broken.yaml":        "file u/broken.yaml",
		"SOURCE_KIND b/binding.yaml":     "platform PolicyBinding b",
		"LOAD_NAME b/billing.yaml":       "group billing",
		"LOAD_NAME b/billing.Prod.yaml":  "group billing @Prod",
		"LOAD_DUPLICATE b/c2.yaml":       "contract sales:app>invoices of billing ; other b/c1.yaml contract sales:app>invoices of billing",
		"LOAD_DUPLICATE u/b.yaml":        "contract sales:app>sales:invoices of sales ; other u/a.yaml contract sales:app>sales:invoices of sales",
		"GROUP_MISSING u/orphan.yaml":    "group x/y",
		"LOAD_NAME u/unnamed-group.yaml": "file u/unnamed-group.yaml",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: units %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("findings %v, want exactly %v", got, want)
	}
}

// Hard links are separate files in every arrangement of inputs.
func TestHardLinks(t *testing.T) {
	tests := []struct {
		name    string
		link    [2]string // existing file, new link
		options []string
		want    []string
	}{
		{"one directory", [2]string{"g/a.yaml", "g/b.yaml"}, []string{"g"}, []string{"LOAD_DUPLICATE g/b.yaml:4:9"}},
		{"nested inputs", [2]string{"g/billing/b.yaml", "g/a.yaml"}, []string{"g", "billing=g/billing"}, []string{"LOAD_DUPLICATE g/billing/b.yaml:4:9"}},
		{"nested inputs, other order", [2]string{"g/billing/b.yaml", "g/a.yaml"}, []string{"billing=g/billing", "g"}, []string{"LOAD_DUPLICATE g/billing/b.yaml:4:9"}},
		{"a named file", [2]string{"g/a.yaml", "g/b.yaml"}, []string{"g", "billing=g/b.yaml"}, []string{"LOAD_DUPLICATE g/b.yaml:4:9"}},
		{"two inputs", [2]string{"b/group.yaml", "s/x.yaml"}, []string{"billing=b", "sales=s"}, []string{"SOURCE_GROUP s/x.yaml:4:9"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"p/env.yaml": env, tt.link[0]: groupDoc("billing", "  clients: {}\n")})
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, tt.link[1])), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(dir, tt.link[0]), filepath.Join(dir, tt.link[1])); err != nil {
				t.Skip("no hard links:", err)
			}
			t.Chdir(dir)
			inputs := []Input{{Value: "p", Path: "p", Platform: true}}
			for _, o := range tt.options {
				in, err := ParseSource(o)
				if err != nil {
					t.Fatal(err)
				}
				inputs = append(inputs, in)
			}
			r, err := Load(inputs)
			if err != nil {
				t.Fatal(err)
			}
			if got := codes(r); !slices.Equal(got, tt.want) || len(r.Files) != 3 {
				t.Errorf("got %v and %d files, want %v and 3 files", got, len(r.Files), tt.want)
			}
		})
	}
}

// A named file given in another letter case is the file its directory
// lists, and is read once.
func TestNamedFileInAnotherCase(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"p/env.yaml": env, "g/billing.yaml": groupDoc("billing", "  clients: {}\n")})
	if _, err := os.Stat(filepath.Join(dir, "g/BILLING.yaml")); err != nil {
		t.Skip("the file system tells letter case apart")
	}
	t.Chdir(dir)
	named, err := ParseSource("billing=g/BILLING.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Load([]Input{{Value: "p", Path: "p", Platform: true}, {Value: "g", Path: "g"}, named})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 || len(r.Files) != 2 {
		t.Errorf("findings %v, %d files; want none and 2", r.Findings, len(r.Files))
	}
}
