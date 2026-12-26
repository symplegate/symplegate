package gateway

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
)

func TestAPIs(t *testing.T) {
	api := func(host, more string) string {
		return "{ host: " + host + ".example.com, upstream: \"http://" + host + ".internal\"" + more + " }"
	}
	group := func(name, apis string) string {
		return header + "kind: Group\nmetadata: { name: " + name + " }\nspec: { owner: team@example.com, apis: {" + apis + "} }\n"
	}
	files := map[string]string{
		"platform/prod.yaml":  header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env }, trust: { verify: { bundle: { mode: \"off\" } } } }\n",
		"platform/label.yaml": header + "kind: LabelDefinition\nmetadata: { name: exposure }\nspec: { description: Who may call it, values: { external: Everybody, internal: Employees } }\n",
		"groups/b.yaml":       group("b", " z: "+api("z", ", labels: { exposure: external }")+", a: "+api("a", ", labels: { exposure: internal }")+" "),
		"groups/a.yaml":       group("a", " x: "+api("x", "")+", other: "+api("other", ", environments: [test]")+", broken: 5 "),
		"groups/a/b.yaml":     group("a/b", " y: "+api("y", "")+" "),
	}
	for _, tt := range []struct{ name, spec, bundle, want string }{
		{"all", "apis: { selector: {} }", "", "a:x a/b:y b:a b:z"},
		{"by label", "apis: { selector: { exposure: external } }", "", "b:z"},
		{"by group", "apis: { selector: {}, groups: [a/b, b] }", "", "a/b:y b:a b:z"},
		{"no group", "apis: { selector: {}, groups: [] }", "", ""},
		{"a bundle", "apis: { selector: {} }, bundles: { one: { groups: [a, b], except: [a/b] } }", "one", "a:x b:a b:z"},
		{"a bundle and groups", "apis: { selector: {}, groups: [b] }, bundles: { one: { groups: [a, b] } }", "one", "b:a b:z"},
		// A selector that is not known selects nothing: an empty one would
		// select every API.
		{"unknown label", "apis: { selector: { exposed: external } }", "", ""},
		{"no selector", "apis: {}", "", ""},
		{"another type", "apis: { selector: 5 }", "", ""},
		{"an unknown value", "apis: { selector: { exposure: [external] } }", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			files["platform/main.yaml"] = header + "kind: Gateway\nmetadata: { name: main }\nspec: { " + tt.spec + ", bundle: { repository: r.io/b }" +
				", envoy: { image: \"e:v1.40.2\", " + digest + " }, agent: { image: \"a:0.1.0\", " + digest + " } }\n"
			for name, text := range files {
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			b, _, err := index.Build([]load.Input{{Value: "platform/", Path: "platform", Platform: true}, {Value: "groups/", Path: "groups"}})
			if err != nil {
				t.Fatal(err)
			}
			ix := b.Environments[0]
			g := ix.Gateways["main"]
			var bundle *model.Bundle
			if tt.bundle != "" {
				bundle = g.Bundles.V[tt.bundle]
			}
			var got []string
			for _, a := range APIs(ix, g, bundle) {
				got = append(got, a.Group.Path+":"+a.API.Name)
			}
			if want := strings.Fields(tt.want); !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
