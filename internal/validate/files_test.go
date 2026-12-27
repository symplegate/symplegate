package validate

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/andreaseri/gatewright/internal/document"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// A document lies below the files of its group with every file that it
// refers to, as far as the input goes that the group stands in.
func TestPacked(t *testing.T) {
	group := func(name, fields string) string {
		return header + "kind: Group\nmetadata: { name: " + name + " }\nspec:\n  owner: o@example.com\n  apis:\n    a: { host: " + name + ".example.com, upstream: https://i, " + fields + " }\n"
	}
	writeRepo(t, map[string]string{
		"platform/prod.yaml":        header + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"groups/one/group.yaml":     group("one", "openapi: api/parts.yaml"),
		"groups/above/group.yaml":   group("above", "openapi: api/above.yaml"),
		"groups/cycle/group.yaml":   group("cycle", "openapi: ../one/api/cycle.yaml"),
		"groups/soap/group.yaml":    group("soap", "wsdl: s.wsdl"),
		"groups/outside/group.yaml": group("outside", "openapi: o.yaml"),
		"groups/none/group.yaml":    group("none", "openapi: none.yaml"),
		"drafts/piped.yaml":         group("piped", "openapi: ../groups/outside/o.yaml"),

		"groups/one/api/parts.yaml":   "paths: { /a: { $ref: 'parts/a.yaml' } }\n",
		"groups/one/api/parts/a.yaml": "get: { $ref: './b.yaml#/get' }\n",
		"groups/one/api/parts/b.yaml": "get: {}\n",
		"groups/one/api/cycle.yaml":   "a: { $ref: 'cycle2.yaml' }\n",
		"groups/one/api/cycle2.yaml":  "a: { $ref: 'cycle.yaml' }\n",
		"groups/above/api/above.yaml": "a: { $ref: '../common/x.yaml' }\n",
		"groups/above/common/x.yaml":  "{}\n",
		"groups/soap/s.wsdl":          `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import location="x/a.xsd"/></definitions>`,
		"groups/soap/x/a.xsd":         `<schema xmlns="http://www.w3.org/2001/XMLSchema"><include schemaLocation="b.xsd"/></schema>`,
		"groups/soap/x/b.xsd":         `<schema xmlns="http://www.w3.org/2001/XMLSchema"/>`,
		"groups/outside/o.yaml":       "a: { $ref: '../../common/p.yaml' }\n",
		"common/p.yaml":               "{}\n",
	})
	loaded, err := load.LoadWith([]load.Input{{Value: "platform", Path: "platform", Platform: true}, {Value: "groups", Path: "groups"}}, []string{"drafts/piped.yaml"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	built, _, err := index.BuildLoaded(loaded, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := collectFiles(built)
	if err != nil {
		t.Fatal(err)
	}
	knows := knowledge{files}
	for name, want := range map[string][]string{
		"one":     {"groups/one/api/parts.yaml", "groups/one/api/parts/a.yaml", "groups/one/api/parts/b.yaml"},
		"above":   {"groups/above/api/above.yaml", "groups/above/common/x.yaml"},
		"cycle":   {"groups/one/api/cycle.yaml", "groups/one/api/cycle2.yaml"},
		"soap":    {"groups/soap/s.wsdl", "groups/soap/x/a.xsd", "groups/soap/x/b.xsd"},
		"outside": {"groups/outside/o.yaml"},
		"piped":   {"groups/outside/o.yaml", "common/p.yaml"},
		"none":    nil,
	} {
		a := built.Base.Groups[name].APIs.V["a"]
		field := a.OpenAPI
		if !field.Set() {
			field = a.WSDL
		}
		v := &resolve.Value{Written: resolve.Written{Node: field.Node}}
		v.File, _ = knows.File(field.Node)
		expected, content, set := "", map[string][]byte(nil), map[string][]byte{}
		for _, rel := range want {
			abs, err := filepath.Abs(rel)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(abs)
			if err != nil {
				t.Fatal(err)
			}
			set[filepath.ToSlash(abs)] = data
		}
		if len(want) > 0 {
			expected, content = document.Pack(filepath.ToSlash(v.File), set)
		}
		for range 2 {
			if got, packed := files.packed(v); got != expected || !maps.EqualFunc(packed, content, bytes.Equal) {
				t.Errorf("%s: got %q with %q, want %q for %v", name, got, packed, expected, want)
			}
		}
	}
}

// Not every file system allows a name that is not UTF-8, so no repository of
// a test holds one.
func TestProblemTextNames(t *testing.T) {
	for written, want := range map[string]string{
		"groups/caf\xe9/api.yaml": `"groups/caf\xe9/api.yaml" goes through a name that is not UTF-8`,
		"groups/a\nb.yaml":        `"groups/a\nb.yaml" goes through a name with a control character or a backslash`,
	} {
		if got := problemText(load.Resolved{Problem: load.PathControl, Written: written}, nil); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
