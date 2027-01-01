package resolve

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/source"
)

// noRules knows of no finding of the rules: a path names the file of that
// name next to the resource, and no value is a credential of another
// version.
type noRules struct{}

func (noRules) File(n *source.Node) (string, bool) {
	text, _ := n.Text()
	return filepath.Join(filepath.Dir(n.File), text), true
}

func (noRules) Credential(*source.Node) bool { return false }

// resolver writes the files, "<path>:" and the content of each after a line
// "--- ", and returns the resolver for an environment.
func resolver(t *testing.T, env string, text string) *Resolver {
	t.Helper()
	r, fs := resolverWith(t, env, text)
	for _, f := range fs {
		t.Errorf("%s:%d:%d %s %s", f.File, f.Line, f.Column, f.Code, f.Message)
	}
	return r
}

// resolverWith is resolver for files with findings, which it returns.
func resolverWith(t *testing.T, env string, text string) (*Resolver, []finding.Finding) {
	t.Helper()
	t.Chdir(t.TempDir())
	files := map[string]string{"platform/environments/prod.yaml": environment("prod"), "platform/environments/test.yaml": environment("test"), "groups/.keep": ""}
	for _, f := range strings.Split(text, "--- ")[1:] {
		name, content, _ := strings.Cut(f, "\n")
		files[strings.TrimSpace(name)] = content
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, fs, err := index.Build([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, ix := range b.Environments {
		if ix.Env == env {
			return New(ix, noRules{}, NewCache(), nil), fs
		}
	}
	t.Fatalf("no environment %s", env)
	return nil, nil
}

// date is the validation date of the tests.
var date = time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)

const header = "apiVersion: symplegate.org/v1alpha1\n"

func environment(name string) string {
	return header + "kind: Environment\nmetadata: { name: " + name + " }\nspec: { secretStore: { type: env } }\n"
}

// definitionFile is the file of a definition with this interface; the version
// is 1.0.0 unless the name holds one.
func definitionFile(name, spec string) string {
	name, version, ok := strings.Cut(name, "@")
	if !ok {
		version = "1.0.0"
	}
	return "--- platform/definitions/" + name + "-" + version + ".yaml\n" + header + "kind: PolicyDefinition\nmetadata: { name: " + name + ", version: " + version +
		" }\nspec:\n  implementation: { type: wasm, image: registry.internal/policy:1.0.0, digest: sha256:0000000000000000000000000000000000000000000000000000000000000000 }\n  interface:\n    category: traffic\n" + spec
}

func bindingFile(name, spec string) string {
	return "--- platform/bindings/" + name + ".yaml\n" + header + "kind: PolicyBinding\nmetadata: { name: " + name + " }\nspec:\n  reason: test\n  selector: {}\n" + spec
}

func groupFile(path, spec string) string {
	return "--- groups/" + path + "/group.yaml\n" + header + "kind: Group\nmetadata: { name: " + path + " }\nspec:\n  owner: a@example.com\n" + spec
}

// short names where a value or an entry comes from: the binding, api or
// route.
func (e *Entry) short() string {
	switch {
	case e.Binding != nil:
		return e.Binding.FullName()
	case e.Exemption != nil:
		return "exemption " + e.Exemption.FullName()
	}
	return string(e.Level)
}

// write writes a config with the origin of each value behind "@".
func write(v *Value) string {
	switch {
	case v == nil:
		return "unknown"
	case v.isMap():
		var parts []string
		for _, name := range slices.Sorted(maps.Keys(v.Props)) {
			parts = append(parts, name+": "+write(v.Props[name]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case v.isList():
		var parts []string
		for _, item := range v.Items {
			parts = append(parts, write(item))
		}
		return "[" + strings.Join(parts, ", ") + "]@" + from(v)
	}
	return v.Node.Resolved().Value + "@" + from(v)
}

func from(v *Value) string {
	switch v.Origin {
	case FromAPI:
		return "field"
	case FromDefault:
		return "default"
	}
	return v.Entry.short()
}

// writeProblem writes a problem with each of its places.
func writeProblem(p *Problem, a *API) string {
	var places []string
	for _, pl := range p.Places {
		places = append(places, fmt.Sprintf("%s:%d:%d %s", strings.TrimSuffix(filepath.Base(pl.Node.File), ".yaml"), pl.Node.Line, pl.Node.Column, pl.Text))
	}
	if last, ok := p.At(a.Group, a.API); ok {
		places = append(places, last.Text)
	}
	return string(p.Code) + " " + strings.Join(places, " | ")
}

// chainOf resolves the API a of the group g and writes the chain of the
// route, "default" for the default route: one line per instance.
func chainOf(t *testing.T, r *Resolver, name, route string) (instances, problems []string, chain *Chain) {
	t.Helper()
	path, name, _ := strings.Cut(name, ":")
	g := r.ix.Groups[path]
	a := r.API(g, g.APIs.V[name], date)
	for _, c := range a.Chains {
		if c.Name() != route {
			continue
		}
		for _, i := range c.Instances {
			var sources []string
			for _, e := range i.Entries {
				sources = append(sources, e.short())
			}
			instances = append(instances, fmt.Sprintf("%s %s %s %s", i.ID, versionOf(i.Definition), strings.Join(sources, "+"), write(i.Config)))
		}
		for _, p := range c.Problems {
			problems = append(problems, writeProblem(p, a))
		}
		return instances, problems, c
	}
	t.Fatalf("no route %s", route)
	return nil, nil, nil
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s\n got:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// Merging one property over the levels: platform bindings a and b, the
// binding e with environments, the group binding g, the API and the route.
func TestMerge(t *testing.T) {
	const (
		numbers = `{ properties: { n: { type: number, x-merge: min } } }`
		most    = `{ properties: { n: { type: number, x-merge: max } } }`
		locked  = `{ properties: { n: {} } }`
		free    = `{ properties: { n: { x-merge: override } } }`
		times   = `{ properties: { n: { type: string, x-type: duration, x-merge: min } } }`
		modes   = `{ properties: { n: { enum: [report, reject], x-merge: max } } }`
		lists   = `{ properties: { n: { type: array, x-merge: intersect } } }`
		nets    = `{ properties: { n: { type: array, items: { type: string, x-type: cidr }, x-merge: intersect } } }`
		files   = `{ properties: { n: { type: string, x-type: file } } }`
		objects = `{ properties: { n: { type: object, properties: { x: { type: integer, x-merge: min }, y: {} } } } }`
	)
	for _, tt := range []struct {
		name, schema string
		// configs are "<source>: <value of n>", or "<source>! <config>".
		configs  []string
		want     string
		problems []string
	}{
		{"locked", locked, []string{"a: 1", "api: 1.0"}, "{n: 1@a}", nil},
		{"locked, another value", locked, []string{"a: 1", "api: 2", "route: 1"}, "{n: 1@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, unset above", locked, []string{"a! {}", "api: 2", "route: 2"}, "{n: 2@api}", nil},
		{"locked, null is a value", locked, []string{"a: null", "api: 2"}, "{n: null@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, null does not unset", locked, []string{"a: 1", "api: null"}, "{n: 1@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, large integers", locked, []string{"a: 9007199254740993", "api: 9007199254740992"}, "{n: 9007199254740993@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, text and number", locked, []string{"a: '1'", "api: 1"}, "{n: 1@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, lists in another order", locked, []string{"a: [1, 2]", "api: [2, 1]"}, "{n: [1@a, 2@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, equal lists", locked, []string{"a: [1, {x: 2, y: 3}]", "api: [1.0, {y: 3, x: 2}]"}, "{n: [1@a, {x: 2@a, y: 3@a}]@a}", nil},
		{"locked, same level", locked, []string{"a: 1", "b: 2", "api: 3"}, "{n: 1@a}", []string{"RESOLVE_CONFLICT b"}},
		{"locked, both conflict with the first", locked, []string{"a: 1", "b: 2", "g: 7", "g2: 8"}, "{n: 1@a}", []string{"RESOLVE_CONFLICT b"}},
		{"min, e is above the bindings of the root group", numbers, []string{"e: 5", "g: 10"}, "{n: 5@e}", []string{"RESOLVE_LOOSENED billing:g"}},
		{"locked, e is a level of its own", locked, []string{"a: 1", "e: 2"}, "{n: 1@a}", []string{"RESOLVE_LOCKED e"}},
		{"override", free, []string{"a: 1", "api: x", "route: {}"}, "{n: {}}", nil},
		{"override, same level", free, []string{"a: 1", "g: 2", "g2: 3", "g3: 2", "api: 4"}, "{n: 2@billing:g}", []string{"RESOLVE_CONFLICT billing:g2"}},
		{"override, the inherited value counts on the level", free, []string{"a: 1", "g: 1", "g2: 3"}, "{n: 1@a}", []string{"RESOLVE_CONFLICT billing:g2"}},
		{"override, an equal value stays", free, []string{"a: 1", "api: 1.0"}, "{n: 1@a}", nil},
		{"override replaces a map", free, []string{"a: {x: 1}", "api: {}", "route: {y: 2}"}, "{n: {y: 2@route}}", nil},
		{"override, a map against an empty one on one level", free, []string{"a: {x: 1}", "b: {}"}, "{n: {x: 1@a}}", []string{"RESOLVE_CONFLICT b"}},
		{"min", numbers, []string{"a: 10", "b: 8", "g: 9", "api: 5", "route: 5.0"}, "{n: 5@api}", []string{"RESOLVE_LOOSENED billing:g"}},
		{"min, left out also next to a stricter one", numbers, []string{"a: 10", "g: 20", "g2: 5"}, "{n: 5@billing:g2}", []string{"RESOLVE_LOOSENED billing:g"}},
		{"min, the first of two equal ones", numbers, []string{"a: 5", "b: 5.0"}, "{n: 5@a}", nil},
		{"min, compared with what stays", numbers, []string{"a: 5", "api: 9", "route: 7"}, "{n: 5@a}", []string{"RESOLVE_LOOSENED api", "RESOLVE_LOOSENED route"}},
		{"max", most, []string{"a: 1", "b: 3", "api: 2", "route: 4"}, "{n: 4@route}", []string{"RESOLVE_LOOSENED api"}},
		{"durations", times, []string{"a: 1m", "g: 60s", "api: 61s", "route: 500ms"}, "{n: 500ms@route}", []string{"RESOLVE_LOOSENED api"}},
		{"an enum", modes, []string{"a: report", "api: reject", "route: report"}, "{n: reject@api}", []string{"RESOLVE_LOOSENED route"}},
		{"a subset", lists, []string{"a: [1, 2, 3]", "api: [3, 1, 3]"}, "{n: [3@api, 1@api, 3@api]@api}", nil},
		{"the same elements", lists, []string{"a: [1, 2]", "api: [2, 1]"}, "{n: [1@a, 2@a]@a}", nil},
		{"not a subset", lists, []string{"a: [1, 2]", "api: [1, 4, 5]", "route: [2]"}, "{n: [2@route]@route}", []string{"RESOLVE_LOOSENED api[1]", "RESOLVE_LOOSENED api[2]"}},
		{"an empty list below one", lists, []string{"a: [1]", "api: []"}, "{n: [1@a]@a}", []string{"RESOLVE_LOOSENED api"}},
		{"an empty list below an empty one", lists, []string{"a: []", "api: []"}, "{n: []@a}", nil},
		{"an element below an empty list", lists, []string{"a: []", "api: [1]"}, "{n: []@a}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"intersection on a level", lists, []string{"a: [1, 2, 3]", "b: [4, 3, 2]"}, "{n: [2@a, 3@a]@b}", nil},
		{"no common element", lists, []string{"a: [1]", "b: [2]", "e: [3]"}, "{n: [1@a]@a}", []string{"RESOLVE_CONFLICT b"}},
		{"an empty list next to one", lists, []string{"a: []", "b: [2]"}, "{n: []@a}", []string{"RESOLVE_CONFLICT b"}},
		{"networks", nets, []string{"a: [10.0.0.0/8, '2001:db8::/32']", "api: [10.20.0.0/16, '2001:DB8:1::/48']", "route: [10.0.0.0/8]"},
			"{n: [10.20.0.0/16@api, 2001:DB8:1::/48@api]@api}", []string{"RESOLVE_LOOSENED route[0]"}},
		{"networks on a level", nets, []string{"a: [10.0.0.0/8, 192.168.0.0/16]", "b: [10.20.0.0/16, 192.168.0.0/16, 172.16.0.0/12]"}, "{n: [10.20.0.0/16@b, 192.168.0.0/16@a]@b}", nil},
		{"networks, no doubles", nets, []string{"a: [10.0.0.0/8, 10.1.0.0/16, 9.0.0.0/8]", "b: [10.1.0.0/16, 10.0.0.0/9, 8.0.0.0/8]"}, "{n: [10.0.0.0/9@b]@b}", nil},
		{"IPv4 is not in IPv6", nets, []string{"a: ['::/0']", "api: [10.0.0.0/8]"}, "{n: [::/0@a]@a}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"files", files, []string{"a: x.json", "b: ./x.json", "api: x.json"}, "{n: x.json@a}", []string{"RESOLVE_LOCKED api"}},
		{"maps", objects, []string{"a: {x: 5}", "api: {x: 4, y: 1}", "route: {y: 2, z: 3}"}, "{n: {x: 4@api, y: 1@api, z: 3@route}}", []string{"RESOLVE_LOCKED route"}},
		{"maps on one level", objects, []string{"a: {x: 5, y: 1}", "b: {x: 4, y: 2}", "api: {y: 3, z: 1}"}, "{n: {x: 4@b, y: 1@a, z: 1@api}}", []string{"RESOLVE_CONFLICT b"}},
		{"an empty map changes nothing", objects, []string{"a: {x: 5}", "api: {}"}, "{n: {x: 5@a}}", nil},
		{"a map and another value", locked, []string{"a: {x: 5}", "api: 5"}, "{n: {x: 5@a}}", []string{"RESOLVE_LOCKED api"}},
		{"another value and a map", locked, []string{"a: 5", "api: {x: 5}"}, "{n: 5@a}", []string{"RESOLVE_LOCKED api"}},
		{"a map and another value on one level", locked, []string{"a: {x: 5}", "b: 5", "api: {x: 6}"}, "{n: {x: 5@a}}", []string{"RESOLVE_CONFLICT b"}},
		{"locked, booleans", locked, []string{"a: true", "api: true", "route: false"}, "{n: true@a}", []string{"RESOLVE_LOCKED route"}},
		{"locked, a number and a boolean", locked, []string{"a: 1", "api: true"}, "{n: 1@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, a text and a list", locked, []string{"a: x", "api: [x]"}, "{n: x@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, a list and a map", locked, []string{"a: [1]", "api: {x: 1}"}, "{n: [1@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, equal lists of lists", locked, []string{"a: [[1], null]", "api: [[1.0], null]"}, "{n: [[1@a]@a, null@a]@a}", nil},
		{"locked, a list in a list", locked, []string{"a: [[1]]", "api: [1]"}, "{n: [[1@a]@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, a map in a list", locked, []string{"a: [1]", "api: [{x: 1}]"}, "{n: [1@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, a text in a list", locked, []string{"a: [1]", "api: ['1']"}, "{n: [1@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, networks", `{ properties: { n: { type: string, x-type: cidr } } }`, []string{"a: '2001:DB8::/32'", "api: '2001:db8::/32'", "route: '2001:db8::/33'"}, "{n: 2001:DB8::/32@a}", []string{"RESOLVE_LOCKED route"}},
		{"intersection, two empty lists", lists, []string{"a: []", "b: []"}, "{n: []@a}", nil},
		{"intersection, the first is a subset", lists, []string{"a: [1]", "b: [2, 1]"}, "{n: [1@a]@a}", nil},
		{"intersection, the second is a subset", lists, []string{"a: [1, 2]", "b: [2]"}, "{n: [2@b]@b}", nil},
		{"networks without the mark", lists, []string{"a: [10.0.0.0/8]", "api: [10.1.0.0/16]"}, "{n: [10.0.0.0/8@a]@a}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"networks, an element that prefixItems describes", `{ properties: { n: { type: array, prefixItems: [{ type: string }], items: { type: string, x-type: cidr }, x-merge: intersect } } }`,
			[]string{"a: [x, 10.0.0.0/8]", "api: [10.1.0.0/16]", "route: [10.0.0.0/8]"}, "{n: [10.0.0.0/8@route]@route}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"a path and a text", `{ properties: { n: { type: string }, k: {} }, if: { required: [k] }, then: { properties: { n: { x-type: file } } } }`,
			[]string{"a: x.json", "api! { n: x.json, k: 1 }"}, "{k: 1@api, n: x.json@a}", []string{"RESOLVE_LOCKED api"}},
		{"networks, only one of the elements is described by prefixItems", `{ properties: { n: { type: array, prefixItems: [{ type: string }], items: { type: string, x-type: cidr }, x-merge: intersect } } }`,
			[]string{"a: [10.0.0.0/8, 192.168.0.0/16]", "api: [192.168.0.0/16, 10.1.0.0/16]"}, "{n: [10.0.0.0/8@a, 192.168.0.0/16@a]@a}", []string{"RESOLVE_LOOSENED api[1]"}},
		{"an element that prefixItems describes, against one with marks below it", `{ properties: { n: { type: array, prefixItems: [{}], items: { properties: { d: { type: string, x-type: duration } } }, x-merge: intersect } } }`,
			[]string{"a: [{ d: 60s }]", "api: [{ d: 60s }, { d: 1m }]"}, "{n: [{d: 60s@a}]@a}", []string{"RESOLVE_LOOSENED api[1]"}},
		{"such an element below one with marks", `{ properties: { n: { type: array, prefixItems: [{}], items: { properties: { d: { type: string, x-type: duration } } }, x-merge: intersect } } }`,
			[]string{"a: [{ d: 5s }, { d: 60s }]", "api: [{ d: 1m }]"}, "{n: [{d: 5s@a}, {d: 60s@a}]@a}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"marks of another subschema for every element", `{ properties: { n: { type: array, prefixItems: [{}], x-merge: intersect, allOf: [{ items: { type: string, x-type: duration } }] } } }`,
			[]string{"a: [60s]", "api: [60s, 1m]"}, "{n: [60s@a]@a}", nil},
		{"networks, the common ones keep the marks of their entries", `{ properties: { n: { type: array, prefixItems: [{ type: string }], items: { type: string, x-type: cidr }, x-merge: intersect } } }`,
			[]string{"a: [192.168.0.0/16, 10.20.0.0/16, 10.0.0.0/8]", "b: [172.16.0.0/12, 10.20.0.0/16, 10.0.0.0/8]", "api: [x, 10.1.0.0/16]"}, "{n: [10.0.0.0/8@a]@b}", []string{"RESOLVE_LOOSENED api[0]"}},
		{"three lists on a level", lists, []string{"a: [1, 2, 3]", "b: [1, 2, 3, 4]", "g: [2, 3]", "g2: [3, 1]", "g3: [2]"}, "{n: [3@billing:g]@billing:g2}", []string{"RESOLVE_CONFLICT billing:g3"}},
		{"numbers beyond the precision of a float", numbers, []string{"a: 0.1", "api: 0.10000000000000000001"}, "{n: 0.1@a}", []string{"RESOLVE_LOOSENED api"}},
		{"locked, such numbers", locked, []string{"a: [0.1]", "api: [0.10000000000000000001]"}, "{n: [0.1@a]@a}", []string{"RESOLVE_LOCKED api"}},
		{"locked, such integers", locked, []string{"a: 9007199254740993", "api: 9007199254740992", "route: 9007199254740993.0"}, "{n: 9007199254740993@a}", []string{"RESOLVE_LOCKED api"}},
		{"intersection, empty below a list", lists, []string{"a: [1]", "api: []"}, "{n: [1@a]@a}", []string{"RESOLVE_LOOSENED api"}},
		{"a file in a branch that lacks a property", `{ properties: { n: {}, k: {} }, anyOf: [{ required: [k], properties: { n: { x-type: file } } }] }`,
			[]string{"api! { n: ./x.json }", "route! { n: x.json, k: 1 }"}, "{k: 1@route, n: ./x.json@api}", nil},
		{"no options in the schema", "true", []string{"a: 1", "api! {n: 2, m: 3}"}, "{m: 3@api, n: 1@a}", []string{"RESOLVE_LOCKED api"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := definitionFile("p", "    directions: [request]\n    capabilities: []\n    configSchema: "+tt.schema+"\n")
			var bindings, api, route string
			for _, c := range tt.configs {
				source, config, ok := strings.Cut(c, "! ")
				if !ok {
					source, config, _ = strings.Cut(c, ": ")
					config = "{ n: " + config + " }"
				}
				entry := "[{ ref: p@1, config: " + config + " }]"
				switch {
				case source == "a" || source == "b":
					text += bindingFile(source, "  require: "+entry+"\n")
				case source == "e":
					text += bindingFile(source, "  environments: [prod]\n  require: "+entry+"\n")
				case source[0] == 'g':
					bindings += "    " + source + ": { reason: test, selector: {}, require: " + entry + " }\n"
				case source == "api":
					api = "      policies: " + entry + "\n"
				case source == "route":
					route = "      routes: [{ path: /, policies: " + entry + " }]\n"
				}
			}
			if bindings != "" {
				bindings = "  policyBindings:\n" + bindings
			}
			name := "default"
			if route != "" {
				name = "/"
			}
			text += groupFile("billing", bindings+"  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"+api+route)
			got, problems, _ := chainOf(t, resolver(t, "prod", text), "billing:x", name)
			if len(got) != 1 || !strings.HasSuffix(got[0], " "+tt.want) {
				t.Errorf("got %q, want %s", got, tt.want)
			}
			var short []string
			for _, p := range problems {
				short = append(short, shortProblem(p))
			}
			same(t, "problems", short, tt.problems)
		})
	}
}

// shortProblem keeps the code and where the first place lies: the source
// of the entry and the index of an element of n.
func shortProblem(p string) string {
	code, rest, _ := strings.Cut(p, " ")
	file, rest, _ := strings.Cut(rest, ":")
	_, rest, _ = strings.Cut(rest, " ")
	path, _, _ := strings.Cut(rest, ": ")
	at := file
	switch {
	case strings.HasPrefix(path, "policyBindings."):
		at = "billing:" + strings.Split(path, ".")[1]
	case strings.Contains(path, ".routes["):
		at = "route"
	case strings.HasPrefix(path, "apis."):
		at = "api"
	}
	if i := strings.LastIndex(path, ".n["); i >= 0 {
		at += path[i+2:]
	}
	return code + " " + at
}

// one is a repository with the definition p, one platform binding a and the
// API billing:x with the fields below api.
func one(interfaceOf, require, api string) string {
	text := definitionFile("p", interfaceOf)
	if require != "" {
		text += bindingFile("a", "  require: "+require+"\n")
	}
	return text + groupFile("billing", "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"+api)
}

// Filling in the merged config and checking it as a whole (spec 002, Filling
// in, Completeness and Violations).
func TestConfig(t *testing.T) {
	const directions = "    directions: [request]\n    capabilities: []\n"
	for _, tt := range []struct {
		name, schema, require, api string
		want                       string
		problems                   []string
	}{
		{"defaults", `{ properties: { a: { default: 1 }, b: { default: { c: 2 }, properties: { c: {}, d: { default: 3 } } }, e: { properties: { f: { default: 4 } } } } }`,
			"[{ ref: p@1 }]", "", "{a: 1@default, b: {c: 2@default, d: 3@default}}", nil},
		{"defaults inside a map that is set", `{ properties: { e: { default: { g: 1 }, properties: { f: { default: 4 } } } } }`,
			"[{ ref: p@1, config: { e: {} } }]", "", "{e: {f: 4@default}}", nil},
		{"defaults in lists and maps with free keys", `{ properties: { l: { items: { properties: { f: { default: 4 } } } }, m: { additionalProperties: { default: 9, properties: { f: { default: 5 } } } } } }`,
			"[{ ref: p@1, config: { l: [{}, { f: 1 }], m: { k: {} } } }]", "", "{l: [{f: 4@default}, {f: 1@a}]@a, m: {k: {f: 5@default}}}", nil},
		{"defaults in a map that is one value", `{ properties: { e: { x-merge: override, properties: { f: { default: 4 } } } } }`,
			"[{ ref: p@1, config: { e: { g: 1 } } }]", "", "{e: {f: 4@default, g: 1@a}}", nil},
		{"no default below a combination", `{ allOf: [{ properties: { a: { default: 1 } } }], anyOf: [{ properties: { b: { default: 1 } } }], default: { c: 1 } }`,
			"[{ ref: p@1 }]", "", "{a: 1@default}", nil},
		{"a default inside itself", `{ $defs: { n: { properties: { child: { $ref: "#/$defs/n", default: {} }, v: { default: 1 } } } }, $ref: "#/$defs/n" }`,
			"[{ ref: p@1, config: { child: { child: {} } } }]", "", "{child: {child: {child: {v: 1@default}, v: 1@default}, v: 1@default}, v: 1@default}", nil},
		{"a level may go beyond a default", `{ properties: { n: { type: integer, x-merge: min, default: 5 } } }`,
			"[{ ref: p@1 }]", "      policies: [{ ref: p@1, config: { n: 9 } }]\n", "{n: 9@api}", nil},
		{"a field of the API", `{ properties: { spec: { type: string, x-type: file, x-from: api.openapi }, wsdl: { type: string, x-type: file, x-from: api.wsdl, default: w } } }`,
			"[{ ref: p@1 }]", "      openapi: api.yaml\n", "{spec: api.yaml@field, wsdl: w@default}", nil},
		{"a level goes before the field of the API", `{ properties: { spec: { type: string, x-type: file, x-from: api.openapi, x-merge: override } } }`,
			"[{ ref: p@1 }]", "      openapi: api.yaml\n      policies: [{ ref: p@1, config: { spec: b.yaml } }]\n", "{spec: b.yaml@api}", nil},
		{"the API lacks the field", `{ required: [spec], properties: { spec: { type: string, x-type: file, x-from: api.openapi } } }`,
			"[{ ref: p@1 }]", "", "{}", []string{"RESOLVE_CONFIG group:7:5 apis.x: policy p of binding a needs openapi | a:7:20 require[0].ref: policy p needs openapi of the API"}},
		{"a missing property, at the last config", `{ required: [n, m], properties: { n: {}, m: {} } }`,
			"[{ ref: p@1, config: { n: 1 } }]", "      policies: [{ ref: p@1, config: {} }]\n", "{n: 1@a}",
			[]string{"RESOLVE_CONFIG group:10:30 apis.x.policies[0].config: m is missing | group:10:25 apis.x.policies[0].ref: policy p: config: m is missing | apis.x: policy p: config: m is missing"}},
		{"a missing property, without a config", `{ required: [n], properties: { n: {} } }`,
			"[{ ref: p@1 }]", "", "{}",
			[]string{"RESOLVE_CONFIG a:7:15 require[0].config: n is missing | a:7:20 require[0].ref: policy p: config: n is missing | apis.x: policy p: config: n is missing"}},
		{"a missing property inside, at the last entry with the map", `{ properties: { e: { required: [f], properties: { f: {}, g: {} } } } }`,
			"[{ ref: p@1, config: { e: { g: 1 } } }]", "      policies: [{ ref: p@1, config: {} }]\n", "{e: {g: 1@a}}",
			[]string{"RESOLVE_CONFIG a:7:35 require[0].config.e: f is missing | group:10:25 apis.x.policies[0].ref: policy p: config.e: f is missing | apis.x: policy p: config.e: f is missing"}},
		{"a missing property in a default", `{ properties: { e: { default: { g: 1 }, required: [f], properties: { f: {}, g: {} } } } }`,
			"[{ ref: p@1, config: {} }]", "", "{e: {g: 1@default}}",
			[]string{"RESOLVE_CONFIG a:7:25 require[0].config.e: f is missing | a:7:20 require[0].ref: policy p: config.e: f is missing | apis.x: policy p: config.e: f is missing"}},
		{"a default that violates the schema", `{ properties: { n: { type: integer, default: x } } }`,
			"[{ ref: p@1 }]", "", "{n: x@default}",
			[]string{"RESOLVE_CONFIG p-1.0.0:10:64 interface.configSchema.properties.n.default: must be an integer | a:7:20 require[0].ref: policy p: config.n: must be an integer | apis.x: policy p: config.n: must be an integer"}},
		{"a value only wrong after merging", `{ properties: { n: {}, m: {} }, if: { required: [m] }, then: { properties: { n: { maximum: 5 } } } }`,
			"[{ ref: p@1, config: { n: 9 } }]", "      policies: [{ ref: p@1, config: { m: 1 } }]\n", "{m: 1@api, n: 9@a}",
			[]string{"RESOLVE_CONFIG a:7:38 require[0].config.n: must be at most 5 | group:10:25 apis.x.policies[0].ref: policy p: config.n: must be at most 5 | apis.x: policy p: config.n: must be at most 5"}},
		{"required with another property", `{ properties: { n: {}, m: {} }, dependentRequired: { n: [m] } }`,
			"[{ ref: p@1, config: { n: 9 } }]", "      policies: [{ ref: p@1, config: {} }]\n", "{n: 9@a}",
			[]string{"RESOLVE_CONFIG a:7:38 require[0].config: m is required with n | group:10:25 apis.x.policies[0].ref: policy p: config: m is required with n | apis.x: policy p: config: m is required with n"}},
		{"a policy takes no options", `false`, "[{ ref: p@1 }]", "", "{}", nil},
		{"a default below allOf that violates the schema", `{ allOf: [{ properties: { n: { default: x } } }], properties: { n: { type: integer } } }`,
			"[{ ref: p@1 }]", "", "{n: x@default}",
			[]string{"RESOLVE_CONFIG p-1.0.0:10:59 interface.configSchema.allOf[0].properties.n.default: must be an integer | a:7:20 require[0].ref: policy p: config.n: must be an integer | apis.x: policy p: config.n: must be an integer"}},
		{"a property only unknown after merging", `{ properties: { n: {}, m: {} }, if: { required: [m] }, then: { properties: { m: {} }, additionalProperties: false } }`,
			"[{ ref: p@1, config: { n: 9 } }]", "      policies: [{ ref: p@1, config: { m: 1 } }]\n", "{m: 1@api, n: 9@a}",
			[]string{
				"RESOLVE_CONFIG a:7:35 require[0].config.n: unknown field | group:10:25 apis.x.policies[0].ref: policy p: config.n: unknown field | apis.x: policy p: config.n: unknown field",
			}},
		{"an element only doubled after merging", `{ properties: { e: { properties: { n: {} } }, m: {} }, if: { required: [m] }, then: { properties: { e: { properties: { n: { uniqueItems: true } } } } } }`,
			"[{ ref: p@1, config: { e: { n: [1, 2, 1] } } }]", "      policies: [{ ref: p@1, config: { m: 1 } }]\n", "{e: {n: [1@a, 2@a, 1@a]@a}, m: 1@api}",
			[]string{
				"RESOLVE_CONFIG a:7:50 require[0].config.e.n[2]: the same as require[0].config.e.n[0] | group:10:25 apis.x.policies[0].ref: policy p: config.e.n[2]: the same as config.e.n[0] | apis.x: policy p: config.e.n[2]: the same as config.e.n[0]",
			}},
		{"nothing is filled in into a credential", `{ properties: { c: { x-type: credential, properties: { x: { default: 1 } } }, d: { anyOf: [{ x-type: credential }], properties: { x: { default: 1 } } }, e: { x-type: credential, default: { credential: s/e }, properties: { x: { default: 1 } } } } }`,
			"[{ ref: p@1, config: { c: { credential: s/c }, d: { credential: s/d } } }]", "", "{c: {credential: s/c@a}, d: {credential: s/d@a}, e: {credential: s/e@default}}", nil},
		{"a credential that only a branch marks is one value", `{ properties: { c: { anyOf: [{ x-type: credential }] } } }`,
			"[{ ref: p@1, config: { c: { credential: s/a } } }]", "      policies: [{ ref: p@1, config: { c: { credential: s/b } } }]\n", "{c: {credential: s/a@a}}",
			[]string{
				"RESOLVE_LOCKED group:10:40 apis.x.policies[0].config.c: must not change the value that binding a sets | a:7:35 require[0].config.c: an API sets a value that is not allowed below it | apis.x: policy p: apis.x.policies[0] sets config.c to a value that is not allowed below binding a",
			}},
		{"two entries of one binding", `{ properties: { n: {} } }`, "[{ ref: p@1, id: i, config: { n: 1 } }, { ref: p@1, id: i, config: { n: 2 } }]", "", "{n: 1@a}",
			[]string{
				"RESOLVE_CONFLICT a:7:84 require[1].config.n: sets another value than require[0] on the same level | a:7:45 require[0].config.n: require[1] sets another value on the same level | apis.x: policy i: two entries of binding a conflict in config.n",
			}},
		{"a group binding and an API of the group", `{ properties: { n: {} } }`, "[{ ref: p@1 }]", "      policies: [{ ref: p@1, config: { n: 2 } }]\n  policyBindings:\n    g: { selector: {}, reason: test, require: [{ ref: p@1, config: { n: 1 } }] }\n", "{n: 1@billing:g}",
			[]string{
				"RESOLVE_LOCKED group:10:43 apis.x.policies[0].config.n: must not change the value that policyBindings.g.require[0] sets | group:12:73 policyBindings.g.require[0].config.n: an API sets a value that is not allowed below it | apis.x: policy p: apis.x.policies[0] sets config.n to a value that is not allowed below policyBindings.g.require[0]",
			}},
		{"a map whose property a lower level replaced", `{ properties: { n: { properties: { x: { x-merge: override } } } } }`,
			"[{ ref: p@1, config: { n: { x: 1, y: 1 } } }]", "      policies: [{ ref: p@1, config: { n: { x: 2 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, config: { n: 5 } }] }]\n", "{n: {x: 2@api, y: 1@a}}",
			[]string{
				"RESOLVE_LOCKED group:11:63 apis.x.routes[0].policies[0].config.n: must not change the value that apis.x.policies[0] sets | group:10:40 apis.x.policies[0].config.n: apis.x.routes[0].policies[0] sets a value that is not allowed below it | apis.x: policy p: apis.x.routes[0].policies[0] sets config.n to a value that is not allowed below apis.x.policies[0]",
			}},
		{"a map that keeps its last change", `{ properties: { n: {} } }`,
			"[{ ref: p@1, config: { n: { x: 1 } } }]", "      policies: [{ ref: p@1, config: { n: { y: 1 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, config: { n: { x: 1, y: 2 } } }] }]\n", "{n: {x: 1@a, y: 1@api}}",
			[]string{
				"RESOLVE_LOCKED group:11:74 apis.x.routes[0].policies[0].config.n.y: must not change the value that apis.x.policies[0] sets | group:10:48 apis.x.policies[0].config.n.y: apis.x.routes[0].policies[0] sets a value that is not allowed below it | apis.x: policy p: apis.x.routes[0].policies[0] sets config.n.y to a value that is not allowed below apis.x.policies[0]",
			}},
		{"a wrong value of a property that can come from the API", `{ properties: { spec: { type: string, x-type: file, x-from: api.openapi }, m: {} }, if: { required: [m] }, then: { properties: { spec: { maxLength: 1 } } } }`,
			"[{ ref: p@1, config: { spec: api.yaml } }]", "      policies: [{ ref: p@1, config: { m: 1 } }]\n", "{m: 1@api, spec: api.yaml@a}",
			[]string{
				"RESOLVE_CONFIG a:7:41 require[0].config.spec: must have at most 1 characters | group:10:25 apis.x.policies[0].ref: policy p: config.spec: must have at most 1 characters | apis.x: policy p: config.spec: must have at most 1 characters",
			}},
		{"the direction of max", `{ properties: { n: { type: integer, x-merge: max } } }`,
			"[{ ref: p@1, config: { n: 2 } }]", "      policies: [{ ref: p@1, config: { n: 1 } }]\n", "{n: 2@a}",
			[]string{
				"RESOLVE_LOOSENED group:10:43 apis.x.policies[0].config.n: must be greater than or equal to the value that binding a sets | a:7:38 require[0].config.n: an API sets a value that is not allowed below it | apis.x: policy p: apis.x.policies[0] sets config.n to a value that is not allowed below binding a",
			}},
		{"a map that a lower level changed", `{ properties: { n: {} } }`,
			"[{ ref: p@1, config: { n: { x: 1, y: 1 } } }]", "      policies: [{ ref: p@1, config: { n: { x: 1, z: 1 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, config: { n: 5 } }] }]\n", "{n: {x: 1@a, y: 1@a, z: 1@api}}",
			[]string{
				"RESOLVE_LOCKED group:11:63 apis.x.routes[0].policies[0].config.n: must not change the value that apis.x.policies[0] sets | group:10:40 apis.x.policies[0].config.n: apis.x.routes[0].policies[0] sets a value that is not allowed below it | apis.x: policy p: apis.x.routes[0].policies[0] sets config.n to a value that is not allowed below apis.x.policies[0]",
			}},
		{"a map that a lower level repeats", `{ properties: { n: {} } }`,
			"[{ ref: p@1, config: { n: { x: 1, y: 1 } } }]", "      policies: [{ ref: p@1, config: { n: { x: 1 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, config: { n: 5 } }] }]\n", "{n: {x: 1@a, y: 1@a}}",
			[]string{
				"RESOLVE_LOCKED group:11:63 apis.x.routes[0].policies[0].config.n: must not change the value that binding a sets | a:7:35 require[0].config.n: an API sets a value that is not allowed below it | apis.x: policy p: apis.x.routes[0].policies[0] sets config.n to a value that is not allowed below binding a",
			}},
		{"a map with a conflict below it", `{ properties: { n: { properties: { x: { x-merge: override } } } } }`,
			"[{ ref: p@1, id: i, config: { n: { x: 1 } } }]", "      policies: [{ ref: p@1, id: i, config: { n: { x: 1 } } }, { ref: p@1, id: i, config: { n: { x: 2 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, id: i, config: { n: 5 } }] }]\n", "{n: {x: 1@a}}",
			[]string{
				"RESOLVE_CONFLICT group:10:101 apis.x.policies[1].config.n.x: sets another value than apis.x.policies[0] on the same level | group:10:55 apis.x.policies[0].config.n.x: apis.x.policies[1] sets another value on the same level | apis.x: policy i: apis.x.policies[0] and apis.x.policies[1] conflict in config.n.x",
				"RESOLVE_LOCKED group:11:70 apis.x.routes[0].policies[0].config.n: must not change the value that binding a sets | a:7:42 require[0].config.n: an API sets a value that is not allowed below it | apis.x: policy i: apis.x.routes[0].policies[0] sets config.n to a value that is not allowed below binding a",
			}},
		{"a credential is one value", `{ properties: { c: { x-type: credential, x-merge: override } } }`,
			"[{ ref: p@1, config: { c: { credential: s/a } } }]", "      policies: [{ ref: p@1, config: { c: { credential: s/b } } }]\n", "{c: {credential: s/b@api}}", nil},
		{"a locked credential", `{ properties: { c: { x-type: credential } } }`,
			"[{ ref: p@1, config: { c: { credential: s/a } } }]", "      policies: [{ ref: p@1, config: { c: { credential: s/b } } }]\n", "{c: {credential: s/a@a}}",
			[]string{"RESOLVE_LOCKED group:10:40 apis.x.policies[0].config.c: must not change the value that binding a sets | a:7:35 require[0].config.c: an API sets a value that is not allowed below it | apis.x: policy p: apis.x.policies[0] sets config.c to a value that is not allowed below binding a"}},
		{"a missing property of the config itself, at the last entry without a config", `{ required: [m], properties: { n: {}, m: {} } }`,
			"[{ ref: p@1, config: { n: 1 } }]", "      policies: [{ ref: p@1 }]\n", "{n: 1@a}",
			[]string{"RESOLVE_CONFIG group:10:20 apis.x.policies[0].config: m is missing | group:10:25 apis.x.policies[0].ref: policy p: config: m is missing | apis.x: policy p: config: m is missing"}},
		{"a missing property in a list, at the first key of its element", `{ properties: { l: { items: { required: [f], properties: { a: { default: 1 }, f: {}, g: {} } } } } }`,
			"[{ ref: p@1, config: { l: [{ g: 1, b: 2 }] } }]", "", "{l: [{a: 1@default, b: 2@a, g: 1@a}]@a}",
			[]string{"RESOLVE_CONFIG a:7:41 require[0].config.l[0]: f is missing | a:7:20 require[0].ref: policy p: config.l[0]: f is missing | apis.x: policy p: config.l[0]: f is missing"}},
		{"a map in a list whose form is ruled out", `{ properties: { l: { items: { not: { required: [a, g] }, properties: { a: { default: 1 } } } } } }`,
			"[{ ref: p@1, config: { l: [{ g: 1 }] } }]", "", "{l: [{a: 1@default, g: 1@a}]@a}",
			[]string{"RESOLVE_CONFIG a:7:41 require[0].config.l[0]: has a form that the configSchema rules out | a:7:20 require[0].ref: policy p: config.l[0]: has a form that the configSchema rules out | apis.x: policy p: config.l[0]: has a form that the configSchema rules out"}},
		{"a map whose form is ruled out, at the last entry with it", `{ properties: { e: { not: { required: [x, y] } } } }`,
			"[{ ref: p@1, config: { e: { x: 1 } } }]", "      policies: [{ ref: p@1, config: { e: { y: 1 } } }]\n      routes: [{ path: /, policies: [{ ref: p@1, config: { e: { x: 1 } } }] }]\n", "{e: {x: 1@a, y: 1@api}}",
			[]string{"RESOLVE_CONFIG group:11:60 apis.x.routes[0].policies[0].config.e: has a form that the configSchema rules out | group:11:45 apis.x.routes[0].policies[0].ref: policy p: config.e: has a form that the configSchema rules out | apis.x: policy p: config.e: has a form that the configSchema rules out"}},
		{"a value that is merged as a whole is held by its source", `{ properties: { e: { x-merge: override, required: [f], properties: { f: {}, g: {} } }, l: { items: { required: [f] } } } }`,
			"[{ ref: p@1, config: { e: { g: 1 }, l: [{ g: 1 }] } }]", "      policies: [{ ref: p@1, config: { e: { g: 1 }, l: [{ g: 1 }] } }]\n", "{e: {g: 1@a}, l: [{g: 1@a}]@a}",
			[]string{
				"RESOLVE_CONFIG a:7:35 require[0].config.e: f is missing | group:10:25 apis.x.policies[0].ref: policy p: config.e: f is missing | apis.x: policy p: config.e: f is missing",
				"RESOLVE_CONFIG a:7:54 require[0].config.l[0]: f is missing | group:10:25 apis.x.policies[0].ref: policy p: config.l[0]: f is missing | apis.x: policy p: config.l[0]: f is missing",
			}},
		{"a default that is an unknown property, at its key", `{ properties: { m: {}, n: { default: 1 } }, if: { required: [m] }, then: { properties: { m: {} }, additionalProperties: false } }`,
			"[{ ref: p@1, config: { m: 1 } }]", "", "{m: 1@a, n: 1@default}",
			[]string{"RESOLVE_CONFIG p-1.0.0:10:47 interface.configSchema.properties.n.default: unknown field | a:7:20 require[0].ref: policy p: config.n: unknown field | apis.x: policy p: config.n: unknown field"}},
		{"a map from a default whose form is ruled out", `{ properties: { e: { default: { x: 1, y: 2 }, not: { required: [x, y] } } } }`,
			"[{ ref: p@1, config: {} }]", "", "{e: {x: 1@default, y: 2@default}}",
			[]string{"RESOLVE_CONFIG a:7:25 require[0].config.e: has a form that the configSchema rules out | a:7:20 require[0].ref: policy p: config.e: has a form that the configSchema rules out | apis.x: policy p: config.e: has a form that the configSchema rules out"}},
		{"nothing is filled in into a credential that a branch marks in a default", `{ properties: { e: { anyOf: [{ x-type: credential }], default: { credential: s/e }, properties: { x: { default: 1 } } }, o: { default: { e: { credential: s/e }, l: [{ credential: s/l }] }, oneOf: [{ properties: { e: { x-type: credential }, l: { items: { x-type: credential } } } }], properties: { e: { properties: { x: { default: 1 } } }, l: { items: { properties: { x: { default: 1 } } } } } } } }`,
			"[{ ref: p@1 }]", "", "{e: {credential: s/e@default}, o: {e: {credential: s/e@default}, l: [{credential: s/l@default}]@default}}", nil},
		{"nothing is filled in into a credential that a branch marks in a list", `{ properties: { l: { items: { oneOf: [{ properties: { e: { x-type: credential } } }], properties: { e: { default: { credential: s/e }, properties: { x: { default: 1 } } } } } } } }`,
			"[{ ref: p@1, config: { l: [{}, {}] } }]", "", "{l: [{e: {credential: s/e@default}}, {e: {credential: s/e@default}}]@a}", nil},
		{"a default in a list of an entry that takes part", `{ properties: { l: { items: { properties: { mode: { default: x }, f: {} }, if: { properties: { mode: { const: x } }, required: [mode] }, then: { required: [f] } } } } }`,
			"[{ ref: p@1, config: { l: [{}] } }]", "", "{l: [{mode: x@default}]@a}",
			[]string{"RESOLVE_CONFIG p-1.0.0:10:80 interface.configSchema.properties.l.items.properties.mode.default: f is required with this mode | a:7:20 require[0].ref: policy p: config.l[0]: f is required with this mode | apis.x: policy p: config.l[0]: f is required with this mode"}},
		{"a wrong default in a list of an entry", `{ properties: { l: { items: { properties: { n: { type: integer, default: x }, e: { default: [], minItems: 1 }, p: { default: { q: [{ r: 1 }] }, properties: { q: { items: { properties: { r: { maximum: 0 } } } } } } } } } } }`,
			"[{ ref: p@1, config: { l: [{}] } }]", "", "{l: [{e: []@default, n: x@default, p: {q: [{r: 1@default}]@default}}]@a}",
			[]string{
				"RESOLVE_CONFIG p-1.0.0:10:111 interface.configSchema.properties.l.items.properties.e.default: must not be empty | a:7:20 require[0].ref: policy p: config.l[0].e: must not be empty | apis.x: policy p: config.l[0].e: must not be empty",
				"RESOLVE_CONFIG p-1.0.0:10:92 interface.configSchema.properties.l.items.properties.n.default: must be an integer | a:7:20 require[0].ref: policy p: config.l[0].n: must be an integer | apis.x: policy p: config.l[0].n: must be an integer",
				"RESOLVE_CONFIG p-1.0.0:10:155 interface.configSchema.properties.l.items.properties.p.default.q[0].r: must be at most 0 | a:7:20 require[0].ref: policy p: config.l[0].p.q[0].r: must be at most 0 | apis.x: policy p: config.l[0].p.q[0].r: must be at most 0",
			}},
		{"a property with the name of the field it comes from", `{ properties: { openapi: { type: string, x-type: file, x-from: api.openapi }, m: {} }, dependentRequired: { openapi: [m] } }`,
			"[{ ref: p@1 }]", "      openapi: api.yaml\n", "{openapi: api.yaml@field}",
			[]string{"RESOLVE_CONFIG group:10:16 apis.x.openapi: m is required with openapi | a:7:20 require[0].ref: policy p: config: m is required with openapi | apis.x: policy p: config: m is required with openapi"}},
		{"a property called default", `{ properties: { default: { default: 1 }, m: {} }, dependentRequired: { default: [m] } }`,
			"[{ ref: p@1 }]", "", "{default: 1@default}",
			[]string{"RESOLVE_CONFIG p-1.0.0:10:55 interface.configSchema.properties.default.default: m is required with default | a:7:20 require[0].ref: policy p: config: m is required with default | apis.x: policy p: config: m is required with default"}},
		{"a missing property of a map from a default in a map with free keys", `{ properties: { m: { additionalProperties: { properties: { e: { default: {}, required: [f] } } } } } }`,
			"[{ ref: p@1, config: { m: { k: {} } } }]", "      policies: [{ ref: p@1 }]\n", "{m: {k: {e: {}}}}",
			[]string{"RESOLVE_CONFIG group:10:20 apis.x.policies[0].config.m.k.e: f is missing | group:10:25 apis.x.policies[0].ref: policy p: config.m.k.e: f is missing | apis.x: policy p: config.m.k.e: f is missing"}},
		{"a missing credential", `{ required: [c], properties: { c: { x-type: credential } } }`, "[{ ref: p@1 }]", "", "{}",
			[]string{"RESOLVE_CONFIG a:7:15 require[0].config: c is missing | a:7:20 require[0].ref: policy p: config: c is missing | apis.x: policy p: config: c is missing"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := resolver(t, "prod", one(directions+"    configSchema: "+tt.schema+"\n", tt.require, tt.api))
			route := "default"
			if strings.Contains(tt.api, "routes:") {
				route = "/"
			}
			got, problems, _ := chainOf(t, r, "billing:x", route)
			if len(got) == 0 || !strings.HasSuffix(got[0], " "+tt.want) {
				t.Errorf("got %q, want %s", got, tt.want)
			}
			same(t, "problems", problems, tt.problems)
		})
	}
}

// An element of a list that two entries of one level gave has another index
// in the merged config than in its entry.
func TestElementAfterIntersect(t *testing.T) {
	text := one("    directions: [request]\n    capabilities: []\n    configSchema: { properties: { l: { type: array, x-merge: intersect }, m: {} }, if: { required: [m] }, then: { properties: { l: { items: { maximum: 2 } } } } }\n",
		"[{ ref: p@1, config: { l: [1, 3] } }]", "      policies: [{ ref: p@1, config: { m: 1 } }]\n") +
		bindingFile("b", "  require: [{ ref: p@1, config: { l: [7, 3, 8] } }]\n")
	got, problems, _ := chainOf(t, resolver(t, "prod", text), "billing:x", "default")
	same(t, "instances", got, []string{"p p@1.0.0 a+b+api {l: [3@a]@b, m: 1@api}"})
	same(t, "problems", problems, []string{"RESOLVE_CONFIG a:7:42 require[0].config.l[1]: must be at most 2 | group:10:25 apis.x.policies[0].ref: policy p: config.l[0]: must be at most 2 | apis.x: policy p: config.l[0]: must be at most 2"})
}

// The message about an equal element names it by its path in the resource
// that holds the later one, or by the entry that holds it. The elements are
// equal only once they are filled in.
func TestEqualElementAfterIntersect(t *testing.T) {
	const schema = "    directions: [request]\n    capabilities: []\n    configSchema: { properties: { l: { type: array, x-merge: intersect, uniqueItems: true, items: { properties: { n: { type: string }, m: { default: 2 } } } } } }\n"
	for _, tt := range []struct{ name, a, b, want string }{
		{"of the same entry", "[{ n: x }, { m: 1 }, { m: 1, n: y }, {}, { m: 2 }]", "[{ n: z }, {}, { m: 2 }]",
			"RESOLVE_CONFIG a:7:81 require[0].config.l[4]: the same as require[0].config.l[3] | b:7:20 require[0].ref: policy p: config.l[1]: the same as config.l[0] | apis.x: policy p: config.l[1]: the same as config.l[0]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := one(schema, "[{ ref: p@1, config: { l: "+tt.a+" } }]", "") + bindingFile("b", "  require: [{ ref: p@1, config: { l: "+tt.b+" } }]\n")
			_, problems, _ := chainOf(t, resolver(t, "prod", text), "billing:x", "default")
			same(t, "problems", problems, []string{tt.want})
		})
	}
}

// Forming the instances of a route chain (spec 002, Building instances, Ids
// and Dropping a policy on a route).
func TestInstances(t *testing.T) {
	plain := "    directions: [request]\n    capabilities: []\n    configSchema: true\n"
	defs := definitionFile("p", plain) + definitionFile("p@1.2.0", plain) + definitionFile("p@2.0.0", plain) + definitionFile("q", plain)
	policies := func(name, ref string) string {
		return "--- platform/policies/" + name + ".yaml\n" + header + "kind: Policy\nmetadata: { name: " + name + " }\nspec: { ref: " + ref + " }\n"
	}
	for _, tt := range []struct {
		name string
		// require is that of the binding a, api the policies of the API,
		// route and drop those fields of its route.
		require, api, route, drop string
		want                      []string
		problems                  []string
	}{
		{name: "one instance over all levels", require: "[{ ref: p@1 }, { ref: q@1 }]", api: "[{ ref: q@1 }, { ref: p@1.2.0 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 a+api+route {}", "q q@1.0.0 a+api {}"}},
		{name: "an id has an instance of its own", require: "[{ ref: p@1 }]", api: "[{ ref: p@2, id: mine }]", route: "[{ ref: p@2, id: mine }, { ref: p@1 }]",
			want: []string{"p p@1.2.0 a+route {}", "mine p@2.0.0 api+route {}"}},
		{name: "another version", require: "[{ ref: p@1 }]", api: "[{ ref: p@1.0.0 }]", route: "[{ ref: p@2 }]",
			want: []string{"p p@1.2.0 a {}"},
			problems: []string{
				"RESOLVE_VERSION_CONFLICT group:10:25 apis.x.policies[0].ref: resolves to p@1.0.0, but binding a to p@1.2.0 | a:7:20 require[0].ref: resolves to p@1.2.0, but an API to p@1.0.0 | apis.x: policy p: apis.x.policies[0] resolves to p@1.0.0, but binding a to p@1.2.0",
				"RESOLVE_VERSION_CONFLICT group:13:27 apis.x.routes[0].policies[0].ref: resolves to p@2.0.0, but binding a to p@1.2.0 | a:7:20 require[0].ref: resolves to p@1.2.0, but an API to p@2.0.0 | apis.x: policy p: apis.x.routes[0].policies[0] resolves to p@2.0.0, but binding a to p@1.2.0",
			}},
		{name: "an id for two definitions", api: "[{ ref: p@1, id: one }, { ref: q@1, id: one }]",
			want: []string{"one p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_VERSION_CONFLICT group:10:48 apis.x.policies[1].ref: resolves to q@1.0.0, but apis.x.policies[0] to p@1.2.0 | group:10:25 apis.x.policies[0].ref: resolves to p@1.2.0, but apis.x.policies[1] to q@1.0.0 | apis.x: policy one: apis.x.policies[1] resolves to q@1.0.0, but apis.x.policies[0] to p@1.2.0",
			}},
		{name: "two entries of one binding with one id", require: "[{ ref: p@1, id: one }, { ref: p@2, id: one }]",
			want: []string{"one p@1.2.0 a {}"},
			problems: []string{
				"RESOLVE_VERSION_CONFLICT a:7:43 require[1].ref: resolves to p@2.0.0, but require[0] to p@1.2.0 | a:7:20 require[0].ref: resolves to p@1.2.0, but require[1] to p@2.0.0 | apis.x: policy one: two entries of binding a resolve to p@1.2.0 and p@2.0.0",
			}},
		{name: "two entries of one binding with one id, the second by its name", require: "[{ ref: q@1, id: p }, { ref: p@1 }]",
			want: []string{"p q@1.0.0 a {}", "p#2 p@1.2.0 a {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS a:7:41 require[1].ref: gives its instance the same id as require[0]; another name or id solves this | a:7:29 require[0].id: require[1] cannot be told apart from this entry | apis.x: policy p: two entries of binding a cannot be told apart",
			}},
		{name: "a named policy", require: "[{ policy: std }]", api: "[{ policy: std }, { ref: p@1 }]",
			want: []string{"std p@1.2.0 a+api {}", "p p@1.2.0 api {}"}},
		{name: "twice in one list", api: "[{ ref: p@1 }, { ref: p@2 }, { ref: p@1 }]",
			want: []string{"p p@1.2.0 api {}", "p#2 p@2.0.0 api {}", "p#3 p@1.2.0 api {}"}},
		{name: "twice in the first list", require: "[{ ref: p@1 }, { ref: p@1 }]", api: "[{ ref: p@1 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 a {}", "p#2 p@1.2.0 a {}", "p#3 p@1.2.0 api {}", "p#4 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:25 apis.x.policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[0] cannot be told apart from binding a",
				"RESOLVE_AMBIGUOUS group:13:27 apis.x.routes[0].policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[0] cannot be told apart from binding a",
			}},
		{name: "twice in a later list", require: "[{ ref: p@1 }]", api: "[{ ref: p@1 }, { ref: p@1 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 a+api+route {}", "p#2 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:39 apis.x.policies[1].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[1] cannot be told apart from binding a",
			}},
		{name: "twice in a later list, the first with an error", require: "[{ ref: p@1 }]", api: "[{ ref: p@9 }, { ref: p@1 }]",
			want: []string{"p p@1.2.0 a {}", "p#2 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:39 apis.x.policies[1].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[1] cannot be told apart from binding a",
			}},
		{name: "twice in a later list, the second with an error", require: "[{ ref: p@1 }]", api: "[{ ref: p@1 }, { ref: p@9 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 a+api+route {}"}},
		{name: "twice in the first list, one with an error", api: "[{ ref: p@1 }, { ref: p@9 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 api {}", "p#3 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:13:27 apis.x.routes[0].policies[0].ref: could belong to several instances of its definition, see apis.x.policies[0]; an id solves this | group:10:25 apis.x.policies[0].ref: apis.x.routes[0].policies[0] cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[0] cannot be told apart from apis.x.policies[0]",
			}},
		{name: "a doubled list after a list with an error only", require: "[{ ref: p@9 }]", api: "[{ ref: p@1 }, { ref: p@9 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 api+route {}"}},
		{name: "a list with errors only that is doubled", require: "[{ ref: p@9 }, { ref: p@9 }]", api: "[{ ref: p@1 }]", route: "[{ ref: p@1 }]",
			want: []string{"p#3 p@1.2.0 api {}", "p#4 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:25 apis.x.policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[0] cannot be told apart from binding a",
				"RESOLVE_AMBIGUOUS group:13:27 apis.x.routes[0].policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[0] cannot be told apart from binding a",
			}},
		{name: "a doubled list after one entry with an error", require: "[{ ref: p@9 }]", api: "[{ ref: p@1 }, { ref: p@1 }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 api+route {}", "p#2 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:39 apis.x.policies[1].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[1] cannot be told apart from binding a",
			}},
		{name: "a route drops an entry with an error after a required one", require: "[{ ref: p@1 }]", api: "[{ ref: p@9 }, { ref: p@9 }, { ref: p@1 }]", drop: "['p#3']",
			want: []string{"p p@1.2.0 a {}"}},
		{name: "a route drops an entry with an error of a doubled list", require: "[{ ref: p@1 }, { ref: p@9 }]", api: "[{ ref: p@1 }]", drop: "['p#2']",
			want: []string{"p p@1.2.0 a {}", "p#3 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:25 apis.x.policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[0] cannot be told apart from binding a",
			}},
		{name: "a doubled entry and one with its id", require: "[{ ref: p@1 }, { ref: p@1 }]", api: "[{ ref: q@1, id: p }]", route: "[{ ref: p@1 }]",
			want: []string{"p p@1.2.0 a {}", "p#2 p@1.2.0 a {}", "p#3 q@1.0.0 api {}", "p#4 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:13:27 apis.x.routes[0].policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[0] cannot be told apart from binding a",
				"RESOLVE_AMBIGUOUS group:10:34 apis.x.policies[0].id: gives its instance the same id as binding a; another name or id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[0] cannot be told apart from binding a",
			}},
		{name: "one id of an entry with an error and of another definition", api: "[{ ref: p@9 }, { ref: p@1, id: q }, { ref: q@1 }]", route: "[{ ref: q@1 }]",
			want: []string{"q p@1.2.0 api {}", "q#2 q@1.0.0 api+route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:60 apis.x.policies[2].ref: gives its instance the same id as apis.x.policies[1]; another name or id solves this | group:10:48 apis.x.policies[1].id: apis.x.policies[2] cannot be told apart from this entry | apis.x: policy q: apis.x.policies[2] cannot be told apart from apis.x.policies[1]",
			}},
		{name: "an instance whose first entry has an error", require: "[{ ref: p@9 }, { ref: q@1 }]", api: "[{ ref: p@1 }]",
			want: []string{"q q@1.0.0 a {}", "p p@1.2.0 api {}"}},
		{name: "one id, the first entry of an instance has an error", require: "[{ ref: p@9 }]", api: "[{ ref: q@1, id: p }, { ref: p@1 }]",
			want: []string{"p#2 q@1.0.0 api {}", "p p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:34 apis.x.policies[0].id: gives its instance the same id as apis.x.policies[1]; another name or id solves this | group:10:46 apis.x.policies[1].ref: apis.x.policies[0] cannot be told apart from this entry | apis.x: policy p: apis.x.policies[0] cannot be told apart from apis.x.policies[1]",
			}},
		{name: "a route drops a required policy that also an entry with an error has", require: "[{ ref: p@1 }]", api: "[{ ref: p@9 }, { ref: p@1 }]", drop: "[p]",
			want: []string{"p p@1.2.0 a {}", "p#2 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_DROP_REQUIRED group:13:16 apis.x.routes[0].drop[0]: binding a requires the policy \"p\"; leaving it out needs an exemption | a:7:20 require[0].ref: a route drops the required policy p | apis.x: a route drops the policy p, which binding a requires",
				"RESOLVE_AMBIGUOUS group:10:39 apis.x.policies[1].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:20 require[0].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.policies[1] cannot be told apart from binding a",
			}},
		{name: "a route has an entry with an error first", api: "[{ ref: p@1 }]", route: "[{ ref: p@9 }, { ref: p@1 }]",
			want: []string{"p p@1.2.0 api {}", "p#2 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:13:41 apis.x.routes[0].policies[1].ref: could belong to several instances of its definition, see apis.x.policies[0]; an id solves this | group:10:25 apis.x.policies[0].ref: apis.x.routes[0].policies[1] cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[1] cannot be told apart from apis.x.policies[0]",
			}},
		{name: "an entry with an error and one with an id", api: "[{ ref: p@9 }, { ref: q@9 }, { ref: p@1, id: mine }]", route: "[{ ref: p@1, id: mine }]",
			want: []string{"mine p@1.2.0 api+route {}"}},
		{name: "a route drops an entry with an error", require: "[{ ref: q@1 }]", api: "[{ ref: p@9 }, { ref: p@1 }]", drop: "[p]", route: "[{ ref: p@1 }]",
			want: []string{"q q@1.0.0 a {}", "p#2 p@1.2.0 api+route {}"}},
		{name: "a route drops no entry with an error of a binding", require: "[{ ref: p@9 }, { ref: p@1 }]", drop: "[p]", route: "[{ ref: p@1 }]",
			want: []string{"p#2 p@1.2.0 a {}", "p#3 p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:13:27 apis.x.routes[0].policies[0].ref: could belong to several instances of its definition, see binding a; an id solves this | a:7:34 require[1].ref: an API cannot be told apart from this entry | apis.x: policy p: apis.x.routes[0].policies[0] cannot be told apart from binding a",
			}},
		{name: "a route drops the entry after one with an error", require: "[{ ref: p@1 }]", api: "[{ ref: p@9 }, { ref: p@1 }]", drop: "['p#2']",
			want: []string{"p p@1.2.0 a {}"}},
		{name: "two instances with one id", require: "[{ policy: q }]", api: "[{ ref: q@1 }, { ref: p@1, id: q }]",
			want: []string{"q q@1.0.0 a {}", "q#2 q@1.0.0 api {}", "q#3 p@1.2.0 api {}"},
			problems: []string{
				"RESOLVE_AMBIGUOUS group:10:25 apis.x.policies[0].ref: gives its instance the same id as binding a; another name or id solves this | a:7:23 require[0].policy: an API cannot be told apart from this entry | apis.x: policy q: apis.x.policies[0] cannot be told apart from binding a",
				"RESOLVE_AMBIGUOUS group:10:48 apis.x.policies[1].id: gives its instance the same id as binding a; another name or id solves this | a:7:23 require[0].policy: an API cannot be told apart from this entry | apis.x: policy q: apis.x.policies[1] cannot be told apart from binding a",
			}},
		{name: "a route drops a policy of the API", require: "[{ ref: q@1 }]", api: "[{ ref: p@1 }, { ref: p@2, id: mine }]", drop: "[p, mine]", route: "[{ ref: p@2 }]",
			want: []string{"q q@1.0.0 a {}", "p p@2.0.0 route {}"}},
		{name: "a route drops one of two", api: "[{ ref: p@1 }, { ref: p@2 }]", drop: "[p]", route: "[{ ref: p@2 }]",
			want: []string{"p#2 p@2.0.0 api+route {}"}},
		{name: "a route drops the second of two", api: "[{ ref: p@1 }, { ref: p@2 }]", drop: "['p#2']",
			want: []string{"p p@1.2.0 api {}"}},
		{name: "a route drops a required policy", require: "[{ ref: p@1 }]", api: "[{ ref: p@1 }]", drop: "[p, p]",
			want: []string{"p p@1.2.0 a+api {}"},
			problems: []string{
				"RESOLVE_DROP_REQUIRED group:13:16 apis.x.routes[0].drop[0]: binding a requires the policy \"p\"; leaving it out needs an exemption | a:7:20 require[0].ref: a route drops the required policy p | apis.x: a route drops the policy p, which binding a requires",
				"RESOLVE_DROP_REQUIRED group:13:19 apis.x.routes[0].drop[1]: binding a requires the policy \"p\"; leaving it out needs an exemption | a:7:20 require[0].ref: a route drops the required policy p | apis.x: a route drops the policy p, which binding a requires",
			}},
		{name: "a route drops an unknown policy", route: "[{ ref: p@1 }]", drop: "[p]",
			want: []string{"p p@1.2.0 route {}"},
			problems: []string{
				"RESOLVE_DROP_UNKNOWN group:12:16 apis.x.routes[0].drop[0]: neither the API nor a binding has the policy \"p\" | apis.x: a route drops the policy \"p\", which neither the API nor a binding has",
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := defs + policies("std", "p@1") + policies("q", "q@1")
			if tt.require != "" {
				text += bindingFile("a", "  require: "+tt.require+"\n")
			}
			api := "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"
			if tt.api != "" {
				api += "      policies: " + tt.api + "\n"
			}
			api += "      routes:\n      - path: /\n"
			if tt.drop != "" {
				api += "        drop: " + tt.drop + "\n"
			}
			if tt.route != "" {
				api += "        policies: " + tt.route + "\n"
			}
			got, problems, _ := chainOf(t, resolver(t, "prod", text+groupFile("billing", api)), "billing:x", "/")
			same(t, "instances", got, tt.want)
			same(t, "problems", problems, tt.problems)
		})
	}
}

// The levels of the cascade and the order in each direction (spec 002,
// Cascade, and Phases and order).
func TestOrder(t *testing.T) {
	def := func(name, directions, phases string) string {
		return definitionFile(name, "    directions: "+directions+"\n    capabilities: []\n    configSchema: true\n"+phases)
	}
	both := "[request, response]"
	text := def("early", "[request]", "    defaultPhase: { request: pre-auth }\n") + def("auth", "[request]", "    defaultPhase: { request: auth }\n") +
		def("x", both, "") + def("y", both, "    defaultPhase: { response: pre-client }\n") + def("z", both, "") +
		bindingFile("b", "  require: [{ ref: x@1, id: b1 }, { ref: x@1, id: b2 }]\n") +
		bindingFile("c", "  environments: [prod]\n  require: [{ ref: x@1, id: c1 }]\n") +
		bindingFile("a", "  environments: [prod, test]\n  require: [{ ref: x@1, id: a1 }]\n") +
		bindingFile("t", "  environments: [test]\n  require: [{ ref: x@1, id: never }]\n") +
		bindingFile("n", "  environments: []\n  require: [{ ref: x@1, id: never }]\n") +
		bindingFile("d", "  require: [{ ref: z@1, phase: { request: pre-upstream, response: post-upstream } }]\n") +
		groupFile("sales", "  policyBindings:\n    b: { reason: r, selector: {}, environments: [prod], require: [{ ref: x@1, id: sb }] }\n    c: { reason: r, selector: {}, require: [{ ref: x@1, id: sc }] }\n") +
		groupFile("sales/orders", "  policyBindings:\n    a: { reason: r, selector: {}, require: [{ ref: x@1, id: oa }] }\n    m: { reason: r, selector: { team: m }, require: [{ ref: x@1, id: never }] }\n"+
			"  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies: [{ ref: x@1, id: p1 }, { ref: auth@1 }, { ref: y@1 }, { ref: early@1, id: e }]\n"+
			"      routes: [{ path: /, policies: [{ ref: x@1, id: r1 }, { ref: x@1, id: r2, directions: [response] }] }]\n") +
		groupFile("salesforce", "  policyBindings:\n    b: { reason: r, selector: {}, require: [{ ref: x@1, id: never }] }\n")
	r := resolver(t, "prod", text)
	_, problems, c := chainOf(t, r, "sales/orders:x", "/")
	same(t, "problems", problems, nil)
	ids := func(is []*Instance) []string {
		var out []string
		for _, i := range is {
			out = append(out, i.ID)
		}
		return out
	}
	same(t, "cascade", ids(c.Instances), []string{"b1", "b2", "z", "a1", "c1", "sc", "sb", "oa", "p1", "auth", "y", "e", "r1", "r2"})
	same(t, "request", ids(c.Request), []string{"e", "auth", "b1", "b2", "a1", "c1", "sc", "sb", "oa", "p1", "y", "r1", "z"})
	same(t, "response", ids(c.Response), []string{"z", "r2", "r1", "p1", "oa", "sb", "sc", "c1", "a1", "b2", "b1", "y"})
}

// The phases and directions of an instance (spec 002, Building instances,
// steps 5 and 6).
func TestPhases(t *testing.T) {
	const (
		two = "    directions: [request, response]\n    capabilities: []\n    configSchema: true\n"
		api = "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies: "
	)
	for _, tt := range []struct {
		name     string
		bindings []string // a, b, c
		api      string
		want     string
		problems []string
		fault    bool
	}{
		{name: "the default", api: "[{ ref: p@1 }]", want: "request custom, response pre-client"},
		{name: "directions of one entry", api: "[{ ref: p@1, directions: [response] }]", want: "response pre-client"},
		{name: "directions are the union", bindings: []string{"require: [{ ref: p@1, directions: [response] }]"}, api: "[{ ref: p@1, directions: [request] }]", want: "request custom, response pre-client"},
		{name: "empty directions are all", api: "[{ ref: p@1, directions: [] }]", want: "request custom, response pre-client"},
		{name: "place", bindings: []string{"place: [{ ref: p, phase: { request: auth } }]"}, api: "[{ ref: p@1 }]", want: "request auth, response pre-client"},
		{name: "place for another major", bindings: []string{"place: [{ ref: p@2, phase: { request: auth } }]"}, api: "[{ ref: p@1 }]", want: "request custom, response pre-client"},
		{name: "a map counts for a direction another entry adds", bindings: []string{"require: [{ ref: p@1, directions: [response], phase: { request: auth, response: custom } }]"}, api: "[{ ref: p@1 }]", want: "request auth, response custom"},
		{name: "a phase for a direction it does not run in", bindings: []string{"place: [{ ref: p, phase: { request: auth } }]", "place: [{ ref: p, phase: { request: pre-auth } }]"}, api: "[{ ref: p@1, directions: [response] }]", want: "response pre-client"},
		{name: "equal phases agree", bindings: []string{"require: [{ ref: p@1, phase: custom }]", "place: [{ ref: p, phase: { response: custom } }]"}, want: "request custom, response custom"},
		{name: "different phases", bindings: []string{"place: [{ ref: p, phase: { request: auth } }]", "require: [{ ref: p@1, phase: { request: pre-auth } }]", "place: [{ ref: p@1, phase: { request: post-auth } }]"},
			want: "request auth, response pre-client", fault: true,
			problems: []string{
				"RESOLVE_CONFLICT b:7:43 require[0].phase.request: policy p has another phase in binding a | a:7:39 place[0].phase.request: policy p has another phase in binding b | apis.x: policy p: binding a and binding b set different phases",
				"RESOLVE_CONFLICT c:7:41 place[0].phase.request: policy p has another phase in binding a | a:7:39 place[0].phase.request: policy p has another phase in binding c | apis.x: policy p: binding a and binding c set different phases",
			}},
		{name: "one binding, require before place", bindings: []string{"place: [{ ref: p, phase: { request: auth, response: post-upstream } }]\n  require: [{ ref: p@1, phase: custom }]"},
			want: "request custom, response custom", fault: true,
			problems: []string{
				"RESOLVE_CONFLICT a:7:39 place[0].phase.request: policy p has another phase in require[0].phase | a:8:32 require[0].phase: policy p has another phase in place[0].phase.request | apis.x: policy p: binding a sets different phases",
				"RESOLVE_CONFLICT a:7:55 place[0].phase.response: policy p has another phase in require[0].phase | a:8:32 require[0].phase: policy p has another phase in place[0].phase.response | apis.x: policy p: binding a sets different phases",
			}},
		{name: "one finding for one phase", bindings: []string{"place: [{ ref: p, phase: { request: auth, response: pre-client } }]", "place: [{ ref: p, phase: custom }]"}, api: "[{ ref: p@1 }]",
			want: "request auth, response pre-client", fault: true,
			problems: []string{
				"RESOLVE_CONFLICT b:7:28 place[0].phase: policy p has another phase in binding a | a:7:39 place[0].phase.request: policy p has another phase in binding b | apis.x: policy p: binding a and binding b set different phases",
			}},
		{name: "one phase against two bindings", bindings: []string{"place: [{ ref: p, phase: { request: auth } }]", "place: [{ ref: p, phase: { response: pre-client } }]", "place: [{ ref: p, phase: custom }]"}, api: "[{ ref: p@1 }]",
			want: "request auth, response pre-client", fault: true,
			problems: []string{
				"RESOLVE_CONFLICT c:7:28 place[0].phase: policy p has another phase in binding a | a:7:39 place[0].phase.request: policy p has another phase in binding c | apis.x: policy p: binding a and binding c set different phases",
				"RESOLVE_CONFLICT c:7:28 place[0].phase: policy p has another phase in binding b | b:7:40 place[0].phase.response: policy p has another phase in binding c | apis.x: policy p: binding b and binding c set different phases",
			}},
		{name: "platform before environment", bindings: []string{"environments: [prod]\n  place: [{ ref: p, phase: { request: auth } }]", "place: [{ ref: p, phase: { request: pre-auth } }]"}, api: "[{ ref: p@1 }]",
			want: "request pre-auth, response pre-client", fault: true,
			problems: []string{
				"RESOLVE_CONFLICT a:8:39 place[0].phase.request: policy p has another phase in binding b | b:7:39 place[0].phase.request: policy p has another phase in binding a | apis.x: policy p: binding b and binding a set different phases",
			}},
		{name: "place in a group binding has no effect", bindings: []string{}, api: "[{ ref: p@1 }]\n  policyBindings:\n    g: { selector: {}, reason: test, place: [{ ref: p, phase: custom }], require: [{ ref: p@1, phase: custom }] }", want: "request custom, response pre-client", fault: true},
		{name: "a default phase with an error", api: "[{ ref: p@2 }]", want: "request custom, response custom", fault: true},
		{name: "a phase with an error", bindings: []string{"require: [{ ref: p@1, phase: { request: nope } }]"}, want: "request custom, response pre-client", fault: true},
		{name: "a phase in a group", api: "[{ ref: p@1, phase: auth }]", want: "request custom, response pre-client", fault: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := definitionFile("p", two+"    defaultPhase: { response: pre-client }\n") + definitionFile("p@2.0.0", two+"    defaultPhase: { request: pre-client }\n")
			for i, b := range tt.bindings {
				text += bindingFile(string(rune('a'+i)), "  "+b+"\n")
			}
			if tt.api == "" {
				tt.api = "[]"
			}
			_, problems, c := chainOf(t, resolver(t, "prod", text+groupFile("billing", api+tt.api+"\n")), "billing:x", "default")
			var got []string
			for _, d := range c.Instances[0].Directions {
				got = append(got, d+" "+c.Instances[0].Phases[d])
			}
			if s := strings.Join(got, ", "); s != tt.want {
				t.Errorf("got %s, want %s", s, tt.want)
			}
			if i := c.Instances[0]; (i.phaseFault || i.phaseConflict) != tt.fault {
				t.Errorf("phaseFault is %t", !tt.fault)
			}
			same(t, "problems", problems, tt.problems)
		})
	}
}

// What is left out because of an error makes a chain incomplete, and then no
// finding says that something is missing (spec 002, What is left out and
// Incomplete chains). The route drops a policy that nothing has, and the
// config lacks a required property.
func TestIncomplete(t *testing.T) {
	const schema = "    directions: [request]\n    capabilities: []\n    configSchema: "
	defs := definitionFile("p", schema+"{ required: [n], properties: { n: {} } }\n") + definitionFile("q", schema+"true\n") +
		definitionFile("bad", "    directions: request\n    capabilities: []\n    configSchema: true\n") + definitionFile("invalid", schema+"{ type: 5 }\n") +
		strings.Replace(definitionFile("category", schema+"{ required: [n] }\n"), "category: traffic", "category: 5", 1) + definitionFile("schema", schema+"5\n")
	complete := []string{"RESOLVE_DROP_UNKNOWN", "RESOLVE_CONFIG"}
	for _, tt := range []struct {
		name string
		// binding is the spec of the platform binding a, group the fields of
		// billing, policies further entries of the API and of the route.
		binding, group, policies, route, more string
		want                                  []string
		instances                             int
	}{
		{name: "complete", want: complete, instances: 1},
		{name: "a binding that does not match", binding: "  selector: { team: x }\n  require: [{ ref: nope@1 }]\n", want: complete, instances: 1},
		{name: "a binding for another environment", binding: "  selector: {}\n  environments: [test]\n  require: [{ ref: nope@1 }]\n", want: complete, instances: 1},
		{name: "an unknown reference in a binding", binding: "  selector: {}\n  require: [{ ref: nope@1 }, { ref: q@1 }]\n", instances: 2},
		{name: "an unknown reference in place", binding: "  selector: {}\n  place: [{ ref: 'a:nope', phase: auth }]\n", instances: 1},
		{name: "an entry with an unknown field in a binding", binding: "  selector: {}\n  require: [{ ref: q@1, nope: 1 }]\n", instances: 1},
		{name: "an entry without a form in a binding", binding: "  selector: {}\n  require: [{ directions: [request] }]\n", instances: 1},
		{name: "a requirement by category with a policy", binding: "  selector: {}\n  require: [{ category: traffic, oneOf: [q@1], policy: x }]\n", instances: 1},
		{name: "a later binding for another environment", binding: "  selector: {}\n  require: [{ ref: nope@1 }]\n", more: bindingFile("b", "  environments: [test]\n  require: [{ ref: q@1 }]\n"), instances: 1},
		{name: "a later binding with an error for another environment", binding: "  selector: {}\n  require: [{ ref: nope@1 }]\n",
			more: strings.Replace(bindingFile("b", "  environments: [test]\n  require: [{ ref: q@1 }]\n"), "selector: {}", "selector: { team: 'In [' }", 1), instances: 1},
		{name: "a requirement by category with a ref", binding: "  selector: {}\n  require: [{ category: traffic, oneOf: [q@1], ref: q@1 }]\n", instances: 1},
		{name: "a place", binding: "  selector: {}\n  place: [{ ref: q, phase: auth }]\n", want: complete, instances: 1},
		{name: "a place with a SCHEMA finding", binding: "  selector: {}\n  place: 5\n  require: [{ ref: q@1 }]\n", instances: 1},
		{name: "a binding whose environments are unknown", binding: "  selector: {}\n  environments: test\n  require: [{ ref: q@1 }]\n", instances: 1},
		{name: "a binding with an unknown environment in its list", binding: "  selector: {}\n  environments: [test, 5]\n  require: [{ ref: q@1 }]\n", instances: 1},
		{name: "a requirement by category that is left out", binding: "  selector: {}\n  require: [{ category: traffic, oneOf: [nope@1] }]\n", want: complete, instances: 1},
		{name: "a binding with an error in its selector", binding: "  selector: { team: 'In [' }\n  require: [{ ref: q@1 }]\n", instances: 1},
		{name: "a binding with such an error for another environment", binding: "  selector: { team: 'In [' }\n  environments: [test]\n  require: [{ ref: q@1 }]\n", want: complete, instances: 1},
		{name: "a binding with a SCHEMA finding", binding: "  selector: {}\n  require: q@1\n", instances: 1},
		{name: "a binding for an unknown environment", binding: "  selector: {}\n  environments: [test, prdo]\n  require: [{ ref: q@1 }]\n", instances: 1},
		{name: "a binding for an unknown environment that does not match", binding: "  selector: { team: x }\n  environments: [prdo]\n  require: [{ ref: q@1 }]\n", want: complete, instances: 1},
		{name: "a binding for this and an unknown environment", binding: "  selector: {}\n  environments: [prod, prdo]\n  require: [{ ref: q@1 }]\n", want: complete, instances: 2},
		{name: "a binding that the load stage leaves out", more: strings.Replace(bindingFile("l", "  require: [{ ref: q@1 }]\n"), "v1alpha1", "v1", 1), instances: 1},
		{name: "a copy that the load stage leaves out", binding: "  selector: {}\n  require: [{ ref: q@1 }]\n", more: strings.Replace(bindingFile("a", "  require: [{ ref: q@1 }]\n"), "bindings/a", "bindings/z", 1), want: complete, instances: 2},
		{name: "the bindings of the group", group: "  policyBindings: []\n", instances: 1},
		{name: "the named policies of the group", group: "  policies: []\n", instances: 1},
		{name: "the exemptions of the group", group: "  exemptions: []\n", instances: 1},
		{name: "the rulesets of the group", group: "  rulesets: []\n", want: complete, instances: 1},
		{name: "an entry of the API", policies: ", { ref: nope@1 }", instances: 1},
		{name: "an entry with two forms", policies: ", { ref: q@1, policy: x }", instances: 1},
		{name: "a place for an unknown definition", binding: "  selector: {}\n  place: [{ ref: nope, phase: auth }]\n", instances: 1},
		{name: "a place for an unknown version", binding: "  selector: {}\n  place: [{ ref: q@2, phase: auth }]\n", instances: 1},
		{name: "an entry by category in an API", policies: ", { category: traffic, oneOf: [q@1] }", instances: 1},
		{name: "a definition with an error in its interface", policies: ", { ref: category@1 }", instances: 1},
		{name: "a definition with an unknown configSchema", policies: ", { ref: schema@1 }", want: complete, instances: 2},
		{name: "an entry with a SCHEMA finding", policies: ", q@1", instances: 1},
		{name: "a definition with an unknown interface", policies: ", { ref: bad@1 }", instances: 1},
		{name: "a definition with an invalid configSchema", policies: ", { ref: invalid@1 }", want: complete, instances: 2},
		{name: "an unknown named policy", policies: ", { policy: nope }", instances: 1},
		{name: "an entry with another version", policies: ", { ref: p@1, id: x }, { ref: q@1, id: x }", want: append(slices.Clone(complete), "RESOLVE_VERSION_CONFLICT"), instances: 2},
		{name: "an entry with the id of another", policies: ", { ref: q@1 }, { ref: p@1, id: q }", want: []string{"RESOLVE_DROP_UNKNOWN", "RESOLVE_AMBIGUOUS", "RESOLVE_CONFIG"}, instances: 3},
		{name: "an entry of the route", route: "        policies: [{ ref: nope@1 }]\n", instances: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := defs + tt.more
			if tt.binding != "" {
				text += strings.Replace(bindingFile("a", tt.binding), "  selector: {}\n", "", 1)
			}
			text += groupFile("billing", tt.group+"  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies: [{ ref: p@1 }"+tt.policies+"]\n"+
				"      routes:\n      - path: /\n        drop: [nothing]\n"+tt.route)
			r, _ := resolverWith(t, "prod", text)
			got, problems, _ := chainOf(t, r, "billing:x", "/")
			for i, p := range problems {
				problems[i], _, _ = strings.Cut(p, " ")
			}
			same(t, "problems", problems, tt.want)
			if len(got) != tt.instances {
				t.Errorf("got %q, want %d instances", got, tt.instances)
			}
		})
	}
}

// What an incomplete chain has does not depend on what may be missing (spec
// 002, Incomplete chains): the config is checked without required and
// minProperties there. A binding and the API have an entry with a config
// each, and the API one with an error or not.
func TestConfigInIncompleteChain(t *testing.T) {
	const (
		forms  = "matches none of the forms that the configSchema allows here"
		strict = "{ if: { required: [m] }, then: { properties: "
	)
	for _, tt := range []struct {
		name, schema, binding, api string
		complete, incomplete       []string
	}{
		{"anyOf that lacks a property", "{ anyOf: [{ required: [a] }, { required: [b] }] }", "{}", "{}", []string{"config: " + forms}, nil},
		{"anyOf that no property helps", strict + "{ n: { anyOf: [{ maximum: 5 }, { minimum: 9 }] } } } }", "{ n: 7 }", "{ m: 1 }", []string{"config.n: " + forms}, []string{"config.n: " + forms}},
		{"too few properties", strict + "{ e: { minProperties: 2 } } } }", "{ e: { x: 1 } }", "{ m: 1 }", []string{"config.e: must have at least 2 entries"}, nil},
		{"dependentRequired", "{ dependentRequired: { n: [k] } }", "{ n: 7 }", "{}", []string{"config: k is required with n"}, nil},
		{"a wrong default next to a missing property", "{ required: [m], properties: { n: { type: integer, default: x } } }", "{}", "{}", []string{"config: m is missing", "config.n: must be an integer"}, []string{"config.n: must be an integer"}},
		{"a map with two faults has one finding, there the other one", strict + "{ e: { allOf: [{ minProperties: 3 }, { maxProperties: 1 }] } } } }", "{ e: { x: 1, y: 1 } }", "{ m: 1 }",
			[]string{"config.e: must have at least 3 entries"}, []string{"config.e: must have only one entry"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, more := range []string{"", ", { ref: nope@1 }"} {
				want := tt.complete
				if more != "" {
					want = tt.incomplete
				}
				r, _ := resolverWith(t, "prod", one("    directions: [request]\n    capabilities: []\n    configSchema: "+tt.schema+"\n",
					"[{ ref: p@1, config: "+tt.binding+" }]", "      policies: [{ ref: p@1, config: "+tt.api+" }"+more+"]\n"))
				_, problems, _ := chainOf(t, r, "billing:x", "default")
				for i, p := range problems {
					problems[i] = p[strings.LastIndex(p, "policy p: ")+len("policy p: "):]
				}
				same(t, "problems with "+more, problems, want)
			}
		})
	}
}

// namedFiles knows of findings: a name that starts with "none" is that of a
// missing file, one that starts with "/" names none, and "secret" stands at a
// credential of another version.
type namedFiles struct{ noRules }

func (k namedFiles) File(n *source.Node) (string, bool) {
	if k.Credential(n) {
		return "", true
	}
	if text, _ := n.Text(); strings.HasPrefix(text, "/") {
		return "", false
	}
	file, _ := k.noRules.File(n)
	return file, !strings.HasPrefix(filepath.Base(file), "none")
}

func (namedFiles) Credential(n *source.Node) bool {
	text, _ := n.Text()
	return text == "secret"
}

// Which strings are paths is decided once more in the merged and filled in
// config (spec 002, Files).
func TestPaths(t *testing.T) {
	const (
		kind    = "{ properties: { kind: { type: string, default: file }, n: { type: string } }, if: { required: [kind], properties: { kind: { const: file } } }, then: { properties: { n: { x-type: file } } } }"
		own     = "{ properties: { kind: { type: string, default: file }, n: { type: string } }, if: { properties: { kind: { const: file } } }, then: { properties: { n: { x-type: file } } } }"
		missing = ": must name an existing file that may be used here, because the merged configuration makes it a path"
	)
	for _, tt := range []struct {
		name, schema, binding, api string
		want                       map[string]string
		complete, incomplete       []string
	}{
		{"a default makes it one", kind, "{ n: a.json }", "{}", map[string]string{"n": "bindings/a.json"}, nil, nil},
		{"another entry makes it one", strings.Replace(kind, "default: file", "x-merge: override", 1), "{ n: a.json }", "{ kind: file }", map[string]string{"n": "bindings/a.json"}, nil, nil},
		{"it is none any more", own, "{ n: a.json }", "{ kind: text }", map[string]string{"n": ""}, nil, nil},
		{"it stays one", own, "{ n: a.json }", "{}", map[string]string{"n": "bindings/a.json"}, nil, nil},
		{"without a file", kind, "{ n: none.json }", "{}", map[string]string{"n": "bindings/none.json"}, []string{"config.n" + missing}, nil},
		{"without a file, and reported before", own, "{ n: none.json }", "{}", nil, nil, nil},
		{"without a file, next to an error", strings.Replace(kind, "n: {", "m: { type: integer, default: x }, n: {", 1), "{ n: none.json }", "{}", map[string]string{"n": "bindings/none.json"},
			[]string{"config.n" + missing, "config.m: must be an integer"}, []string{"config.m: must be an integer"}},
		{"a credential of another version", kind, "{ n: secret }", "{}", map[string]string{"n": ""}, nil, nil},
		{"a branch that lacks a property", "{ properties: { kind: {}, n: { type: string } }, anyOf: [{ required: [kind], properties: { n: { x-type: file } } }, { properties: { n: { type: string } } }] }", "{ n: a.json }", "{}", map[string]string{"n": ""}, nil, nil},
		{"in a list and a map", "{ properties: { kind: { default: file }, n: { items: { type: string } }, m: {} }, if: { required: [kind] }, then: { properties: { n: { items: { x-type: file } }, m: { additionalProperties: { x-type: file } } } } }",
			"{ n: [a, b], m: { k: c } }", "{}", map[string]string{"n.0": "bindings/a", "n.1": "bindings/b", "m.k": "bindings/c"}, nil, nil},
		{"a default that is one only now", "{ properties: { kind: { default: file }, n: { type: string, default: a.json }, o: { type: string, default: none } }, if: { required: [kind] }, then: { properties: { n: { x-type: file }, o: { x-type: file } } } }",
			"{}", "{}", map[string]string{"n": "definitions/a.json", "o": "definitions/none"}, []string{"config.o" + missing}, nil},
		{"a default that is one, and reported before", "{ properties: { n: { type: string, x-type: file, default: /none } } }", "{}", "{}", map[string]string{"n": ""}, nil, nil},
		{"the field of the API", "{ properties: { n: { type: string, x-type: file, x-from: api.openapi } } }", "{}", "{}", map[string]string{"n": "billing/api.yaml"}, nil, nil},
		{"the field of the API without a file", "{ properties: { n: { type: string, x-type: file, x-from: api.wsdl } } }", "{}", "{}", map[string]string{"n": ""}, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, more := range []string{"", ", { ref: nope@1 }"} {
				problems := tt.complete
				if more != "" {
					problems = tt.incomplete
				}
				fields := "      openapi: api.yaml\n"
				if strings.Contains(tt.schema, "wsdl") {
					fields = "      wsdl: /none.wsdl\n"
				}
				r, _ := resolverWith(t, "prod", one("    directions: [request]\n    capabilities: []\n    configSchema: "+tt.schema+"\n",
					"[{ ref: p@1, config: "+tt.binding+" }]", fields+"      policies: [{ ref: p@1, config: "+tt.api+" }"+more+"]\n"))
				r = New(r.ix, namedFiles{}, NewCache(), nil)
				_, got, chain := chainOf(t, r, "billing:x", "default")
				for i, p := range got {
					got[i] = p[strings.LastIndex(p, "policy p: ")+len("policy p: "):]
				}
				same(t, "problems with "+more, got, problems)
				for at, want := range tt.want {
					v := chain.Instances[0].Config
					for _, step := range strings.Split(at, ".") {
						if i, err := strconv.Atoi(step); err == nil {
							v = v.Items[i]
						} else {
							v = v.Props[step]
						}
					}
					if !strings.HasSuffix(v.File, want) || (v.File == "") != (want == "") {
						t.Errorf("%s%s: names %q, want %q", at, more, v.File, want)
					}
				}
			}
		})
	}
}

// A value of the merged config knows the x-from of its property, whether the
// field of the API fills it in or an entry sets it (spec 010, The same check
// in the pipeline).
func TestFrom(t *testing.T) {
	const schema = "{ properties: { spec: { type: string, x-type: file, x-from: api.openapi }, other: { type: string, x-type: file }, nested: { properties: { doc: { type: string, x-type: file, x-from: api.wsdl } } } } }"
	for _, tt := range []struct {
		name, config string
		want         map[string]string
	}{
		{"the field of the API", "{}", map[string]string{"spec": "api.openapi"}},
		{"an entry", "{ spec: other.yaml, other: b.yaml, nested: { doc: c.wsdl } }", map[string]string{"spec": "api.openapi", "other": "", "nested": "", "nested.doc": "api.wsdl"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := resolver(t, "prod", one("    directions: [request]\n    capabilities: []\n    configSchema: "+schema+"\n",
				"", "      openapi: api.yaml\n      policies: [{ ref: p@1, config: "+tt.config+" }]\n"))
			_, _, chain := chainOf(t, r, "billing:x", "default")
			config := chain.Instances[0].Config
			if got := config.From(); got != "" {
				t.Errorf("the config: x-from %q, want none", got)
			}
			for at, want := range tt.want {
				v := config
				for _, step := range strings.Split(at, ".") {
					v = v.Props[step]
				}
				if got := v.From(); got != want {
					t.Errorf("%s: x-from %q, want %q", at, got, want)
				}
			}
		})
	}
}

// A region about which something is not known makes the chains of its groups
// incomplete, in the environment it is limited to.
func TestRegion(t *testing.T) {
	for _, tt := range []struct {
		region     Region
		incomplete bool
	}{
		{Region{All: true}, true},
		{Region{Group: "sales"}, true},
		{Region{Group: "sales/orders"}, true},
		{Region{Group: "sales/orders/eu"}, false},
		{Region{Group: "billing"}, false},
		{Region{Group: "sales", Env: "prod", OneEnv: true}, true},
		{Region{Group: "sales", Env: "test", OneEnv: true}, false},
		{Region{All: true, Env: "test", OneEnv: true}, false},
		{Region{All: true, OneEnv: true}, false},
	} {
		r := resolver(t, "prod", definitionFile("p", "    directions: [request]\n    capabilities: []\n    configSchema: { required: [n] }\n")+groupFile("sales", "")+
			groupFile("sales/orders", "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies: [{ ref: p@1 }]\n"))
		r.regions = []Region{tt.region}
		_, problems, _ := chainOf(t, r, "sales/orders:x", "default")
		if got := len(problems) == 0; got != tt.incomplete {
			t.Errorf("%+v: got %t, with %q", tt.region, got, problems)
		}
	}
}

// An API is resolved only if everything above it is known (spec 002, APIs
// that are not resolved).
func TestResolvable(t *testing.T) {
	const api = "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n"
	override := func(env, version, spec string) string {
		return "--- groups/sales/group." + env + ".yaml\napiVersion: symplegate.org/" + version + "\nkind: GroupOverride\nmetadata: { group: sales, environment: " + env + " }\nspec: " + spec + "\n"
	}
	for _, tt := range []struct {
		name, text string
		want       bool
	}{
		{"complete", groupFile("sales", "") + groupFile("sales/orders", api), true},
		{"no group above", groupFile("sales/orders", api), false},
		{"a group above that the load stage leaves out", strings.Replace(groupFile("sales", ""), "v1alpha1", "v1", 1) + groupFile("sales/orders", api), false},
		{"a group above without its APIs", groupFile("sales", "  apis: []\n") + groupFile("sales/orders", api), false},
		{"an API with an error", groupFile("sales", "") + groupFile("sales/orders", "  apis:\n    x: 5\n"), false},
		{"another environment", groupFile("sales", "") + groupFile("sales/orders", api+"      environments: [test]\n"), false},
		{"an override", groupFile("sales", "") + override("prod", "v1alpha1", "{}") + groupFile("sales/orders", api), true},
		{"an override that the load stage leaves out", groupFile("sales", "") + override("prod", "v1", "{}") + groupFile("sales/orders", api), false},
		{"such an override for another environment", groupFile("sales", "") + override("test", "v1", "{}") + groupFile("sales/orders", api), true},
		{"an override without a known spec", groupFile("sales", "") + override("prod", "v1alpha1", "[]") + groupFile("sales/orders", api), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := resolverWith(t, "prod", tt.text)
			g := r.ix.Groups["sales/orders"]
			if got := Resolvable(r.ix, g, g.APIs.V["x"]); got != tt.want {
				t.Errorf("got %t", got)
			}
		})
	}
}

// The names of the files, and thus the order in which spg reads them, never
// change the result, nor does another name of a binding that keeps the order
// by name (spec 002, Cascade, Order of the cascade).
func TestFilesAndOrder(t *testing.T) {
	const both = "    directions: [request, response]\n    capabilities: []\n    configSchema: "
	config := func(id, name, config string) string {
		return bindingFile(name, "  environments: "+id+"\n  require: [{ ref: limit@1, config: "+config+" }, { ref: limit@1, id: "+name+" }]\n")
	}
	text := definitionFile("limit", both+"{ properties: { n: { type: integer, x-merge: min, default: 9 }, l: { type: array, x-merge: intersect }, per: {} } }\n") +
		definitionFile("limit@1.3.0", both+"{ properties: { n: { type: integer, x-merge: min, default: 7 }, l: { type: array, x-merge: intersect }, per: {} } }\n") +
		config("[prod, test]", "ka", "{ l: [1, 2, 3], per: 1s }") + config("[test, prod]", "kb", "{ n: 5, l: [3, 2], per: 1m }") + config("[prod]", "kc", "{ n: 3, l: [2, 4] }") +
		bindingFile("kd", "  place: [{ ref: limit, phase: { request: auth } }]\n") + bindingFile("ke", "  place: [{ ref: limit@1, phase: { request: pre-auth } }]\n") +
		groupFile("sales", "  policyBindings:\n    all: { reason: r, selector: {}, require: [{ ref: limit@1, config: { n: 4, per: 1h } }] }\n") +
		groupFile("sales/orders", "  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies: [{ ref: limit@1, config: { n: 2 } }]\n      routes: [{ path: /, drop: [none] }]\n")
	at := regexp.MustCompile(`\S+:\d+:\d+ `)
	run := func(text string) []string {
		var out []string
		r := resolver(t, "prod", text)
		for _, route := range []string{"/", "default"} {
			instances, problems, c := chainOf(t, r, "sales/orders:x", route)
			for _, is := range [][]*Instance{c.Request, c.Response} {
				for _, i := range is {
					instances = append(instances, i.ID)
				}
			}
			for _, p := range problems {
				instances = append(instances, at.ReplaceAllString(p, ""))
			}
			out = append(out, instances...)
		}
		return out
	}
	want := run(text)
	if len(want) < 20 {
		t.Fatalf("got only %q", want)
	}
	files := strings.Split(text, "--- ")[1:]
	random := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		var b strings.Builder
		for i, n := range random.Perm(len(files)) {
			path, content, _ := strings.Cut(files[i], "\n")
			root, _, _ := strings.Cut(path, "/")
			fmt.Fprintf(&b, "--- %s/%c/%d.yaml\n%s", root, 'a'+rune(random.IntN(4)), n, content)
		}
		same(t, "with other files", run(b.String()), want)
	}
	name := regexp.MustCompile(`\bk([a-e])\b`)
	renamed := run(name.ReplaceAllString(text, "zone-$1-7"))
	for i := range want {
		want[i] = name.ReplaceAllString(want[i], "zone-$1-7")
	}
	same(t, "with other names", renamed, want)
}

// The route chains stand in the order of the resolved model, without the
// routes that a SCHEMA finding leaves out (spec 002, Order).
func TestRoutes(t *testing.T) {
	r, _ := resolverWith(t, "prod", groupFile("billing", `  apis:
    x:
      host: x.example.com
      upstream: https://x.internal
      routes:
      - { path: /b, drop: [5] }
      - { path: /ab, methods: [PUT, PATCH] }
      - { path: 5 }
      - { path: /ab }
      - { path: /ab, methods: 5 }
      - { path: /ab, methods: [POST, GET] }
      - { path: /ab, methods: [5, HEAD] }
      - { path: /aa }
      - 5
      - { path: /ab, methods: [GET, POST] }
`))
	g := r.ix.Groups["billing"]
	var got []string
	for _, c := range r.API(g, g.APIs.V["x"], date).Chains {
		got = append(got, c.Name())
		if len(c.Problems) > 0 {
			t.Errorf("%s: got a %s", c.Name(), c.Problems[0].Code)
		}
	}
	same(t, "routes", got, []string{"/aa", "POST,GET /ab", "GET,POST /ab", "PUT,PATCH /ab", "/ab", "default"})
}
