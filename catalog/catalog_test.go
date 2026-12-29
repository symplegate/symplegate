package catalog_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/catalog"
	names "github.com/andreaseri/gatewright/internal/catalog"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/validate"
)

const definitions = "policy-definitions"

// TestRules checks rules 1 to 6 of the catalog (spec 014, The catalog).
// Rule 7 is checked by scripts/catalog-unchanged.sh.
func TestRules(t *testing.T) {
	got := broken(t, definitions)
	// Nothing provides the fact until the module of gwr-client-contract is
	// published and its definition is here.
	const open = `policy-definitions/gwr-contract-rate-limit/1.0.0.yaml: rule 3: warning DEF_FACT_UNPROVIDED interface.requires[0]: no definition provides the fact "client-identity"`
	if _, err := os.Stat(filepath.Join(definitions, "gwr-client-contract")); err != nil {
		i := slices.Index(got, open)
		if i < 0 {
			t.Fatalf("the catalog lacks gwr-client-contract, but nothing misses its fact: %q", got)
		}
		got = slices.Delete(got, i, i+1)
	}
	for _, problem := range got {
		t.Error(problem)
	}
}

// TestEmbedded checks that gwr carries every file of the directory, byte for
// byte.
func TestEmbedded(t *testing.T) {
	want, got := contents(t, os.DirFS(definitions)), contents(t, catalog.Definitions)
	if len(want) == 0 {
		t.Fatal("the catalog holds no definition")
	}
	for name, data := range want {
		if got[name] != data {
			t.Errorf("gwr carries %s with other content or not at all", name)
		}
	}
	if len(got) != len(want) {
		t.Errorf("gwr carries %d files, the directory holds %d", len(got), len(want))
	}
}

func contents(t *testing.T, fsys fs.FS) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, name)
		out[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRulesFindMistakes checks that TestRules fails for each kind of mistake
// (spec 014, acceptance criterion 15).
func TestRulesFindMistakes(t *testing.T) {
	const file = "gwr-size-limit/1.0.0.yaml"
	data, err := os.ReadFile(filepath.Join(definitions, file))
	if err != nil {
		t.Fatal(err)
	}
	valid := string(data)
	const image = "    image: " + catalog.ImagePrefix + "/policies/x:1.0.0\n"
	const digest = "    digest: sha256:4b1e0000000000000000000000000000000000000000000000000000000000aa\n"
	wasm := func(image string) string {
		return replace(t, valid, "    type: envoy\n    filter: envoy.filters.http.buffer\n", "    type: wasm\n"+image+digest)
	}
	local := func(image string) string {
		return replace(t, valid, "    type: envoy\n    filter: envoy.filters.http.buffer\n",
			"    type: extProc\n    service: x\n    timeout: 1s\n    onFailure: deny\n    needs: [requestHeaders]\n    local:\n"+
				regexp.MustCompile("(?m)^").ReplaceAllString(strings.TrimSuffix(image+digest, "\n"), "  ")+"\n")
	}
	// A Wasm module takes every property, the filter of valid only its own.
	property := func(text string) string {
		return replace(t, wasm(image), "      properties:\n", "      properties:\n        extra: "+text+"\n")
	}
	for _, c := range []struct {
		name, file, text string
		// want holds a part of each problem that is expected.
		want []string
	}{
		{"valid", file, valid, nil},
		{"another directory", "gwr-cors/1.0.0.yaml", valid, []string{"rule 1: metadata.name"}},
		{"another file name", "gwr-size-limit/1.0.1.yaml", valid, []string{"rule 1: metadata.version"}},
		{"another ending", "gwr-size-limit/1.0.0.yml", valid, []string{"rule 1: want the form"}},
		{"no directory", "1.0.0.yaml", valid, []string{"rule 1: want the form"}},
		{"too deep", "gwr-size-limit/old/1.0.0.yaml", valid, []string{"rule 1: want the form"}},
		{"a dot file", "gwr-size-limit/.1.0.0.yaml", valid, []string{"rule 1: want the form"}},
		{"two documents", file, valid + "---\n" + replace(t, valid, "version: 1.0.0", "version: 1.1.0"), []string{"rule 1: holds 2 documents"}},
		{"another kind", file, "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: gwr-size-limit }\nspec: { secretStore: { type: env } }\n", []string{"rule 1: kind"}},
		{"no standard policy", "gwr-geo/1.0.0.yaml", replace(t, valid, "name: gwr-size-limit", "name: gwr-geo"), []string{"rule 2: ", "POLICY_NAME_RESERVED"}},
		{"no prefix", "size-limit/1.0.0.yaml", replace(t, valid, "name: gwr-size-limit", "name: size-limit"), []string{"rule 2: "}},
		{"a finding", file, replace(t, valid, "envoy.filters.http.buffer", "envoy.filters.http.none"), []string{"DEF_ADAPTER_UNKNOWN"}},
		{"a module from the release", file, wasm(image), nil},
		{"a module from elsewhere", file, wasm(replace(t, image, "ghcr.io", "registry.internal")), []string{"rule 5: implementation.image"}},
		{"a module next to the release", file, wasm(replace(t, image, "gatewright/", "gatewright-x/")), []string{"rule 5: implementation.image"}},
		{"a service from the release", file, local(image), nil},
		{"a service from elsewhere", file, local(replace(t, image, "ghcr.io", "registry.internal")), []string{"rule 5: implementation.local.image"}},
		{"no description", file, replace(t, wasm(image), "        maxRequestBytes:\n          description:", "        maxRequestBytes:\n          title:"), []string{"rule 6: configSchema.properties.maxRequestBytes"}},
		{"an empty description", file, property("{ description: ' ' }"), []string{"rule 6: configSchema.properties.extra"}},
		{"a property that is a boolean schema", file, property("true"), []string{"rule 6: configSchema.properties.extra"}},
		{"a property that is not offered", file, property("false"), nil},
		{"no description inside a property", file, property("{ description: x, type: array, items: { type: object, properties: { properties: {} } } }"),
			[]string{"rule 6: configSchema.properties.extra.items.properties.properties"}},
		{"no description in a branch", file, property("{ description: x, anyOf: [{ properties: { a: {} } }] }"),
			[]string{"rule 6: configSchema.properties.extra.anyOf.0.properties.a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, c.file), c.text)
			got := broken(t, dir)
			if !slices.EqualFunc(got, c.want, strings.Contains) {
				t.Errorf("%q, want one problem with each of %q", got, c.want)
			}
		})
	}

	// A default that names a file: the file is a mistake of its own.
	t.Run("a data file", func(t *testing.T) {
		dir := t.TempDir()
		text := replace(t, local(image), "      properties:\n",
			"      properties:\n        extra: { description: x, type: array, items: { type: string, x-type: file }, default: [rules.txt] }\n")
		write(t, filepath.Join(dir, file), text)
		write(t, filepath.Join(dir, "gwr-size-limit", "rules.txt"), "x")
		got := broken(t, dir)
		if want := []string{"rule 4: configSchema.properties.extra.default.0", "rule 1: want the form"}; !slices.EqualFunc(got, want, strings.Contains) {
			t.Errorf("%q, want one problem with each of %q", got, want)
		}
	})
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func replace(t *testing.T, text, old, new string) string {
	t.Helper()
	if strings.Count(text, old) != 1 {
		t.Fatalf("%q occurs %d times, want once", old, strings.Count(text, old))
	}
	return strings.Replace(text, old, new, 1)
}

// broken returns what in the catalog at dir breaks one of the rules 1 to 6.
// Rules 2 and 4 to 6 are skipped for a file that is not one PolicyDefinition
// at a path of the right form, and rule 2 also if the path does not match.
func broken(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		problems, err := brokenFile(name, filepath.ToSlash(rel), d)
		for _, p := range problems {
			out = append(out, filepath.ToSlash(name)+": "+p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := validate.Run(validate.Options{
		Inputs: []load.Input{{Value: dir, Path: dir, Platform: true}},
		Now:    time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Findings {
		out = append(out, fmt.Sprintf("%s: rule 3: %s %s %s", f.File, f.Severity, f.Code, f.Message))
	}
	return out
}

var form = regexp.MustCompile(`^([^/.][^/]*)/([^/.][^/]*\.[^/.]+\.[^/.]+)\.yaml$`)

func brokenFile(name, rel string, d fs.DirEntry) ([]string, error) {
	m := form.FindStringSubmatch(rel)
	if m == nil || !d.Type().IsRegular() {
		return []string{"rule 1: want the form <name>/<version>.yaml"}, nil
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	docs, problems := source.Parse(rel, data)
	if len(problems) > 0 {
		return nil, nil // LOAD_YAML of rule 3
	}
	if len(docs) != 1 {
		return []string{fmt.Sprintf("rule 1: holds %d documents, want one", len(docs))}, nil
	}
	root := docs[0].Root
	if kind := text(root, "kind"); kind != string(model.KindPolicyDefinition) {
		return []string{fmt.Sprintf("rule 1: kind is %q", kind)}, nil
	}
	var out []string
	if got := text(root, "metadata", "name"); got != m[1] {
		out = append(out, fmt.Sprintf("rule 1: metadata.name is %q", got))
	}
	if got := text(root, "metadata", "version"); got != m[2] {
		out = append(out, fmt.Sprintf("rule 1: metadata.version is %q", got))
	}
	if len(out) == 0 && !names.Standard(m[1]) {
		out = append(out, fmt.Sprintf("rule 2: %q is no standard policy", m[1]))
	}
	for _, path := range [][]string{{"implementation", "image"}, {"implementation", "local", "image"}} {
		image := text(root, append([]string{"spec"}, path...)...)
		if image != "" && !strings.HasPrefix(image, catalog.ImagePrefix+"/") {
			out = append(out, fmt.Sprintf("rule 5: %s is %q, want it below %s", strings.Join(path, "."), image, catalog.ImagePrefix))
		}
	}
	if config := at(root, "spec", "interface", "configSchema"); config != nil {
		plain, _ := config.Plain()
		for _, loc := range schema.DefaultFileMarks(plain) {
			out = append(out, "rule 4: configSchema."+strings.Join(loc, ".")+" names a file")
		}
		for _, path := range undescribed(plain, "configSchema") {
			out = append(out, "rule 6: "+path+" has no description")
		}
	}
	return out, nil
}

func at(n *source.Node, path ...string) *source.Node {
	for _, key := range path {
		if n = n.Get(key); n == nil {
			return nil
		}
	}
	return n
}

func text(n *source.Node, path ...string) string {
	s, _ := at(n, path...).Text()
	return s
}

// undescribed returns the paths of the properties of a schema, at any depth,
// that have no description. A property with the schema false is not offered.
func undescribed(s any, path string) []string {
	m, ok := s.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	for _, key := range slices.Sorted(maps.Keys(m)) {
		at := path + "." + key
		switch key {
		case "properties", "patternProperties", "$defs", "dependentSchemas":
			below, _ := m[key].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(below)) {
				if key == "properties" && below[name] != false {
					p, _ := below[name].(map[string]any)
					if d, _ := p["description"].(string); strings.TrimSpace(d) == "" {
						out = append(out, at+"."+name)
					}
				}
				out = append(out, undescribed(below[name], at+"."+name)...)
			}
		case "allOf", "anyOf", "oneOf", "prefixItems":
			list, _ := m[key].([]any)
			for i, item := range list {
				out = append(out, undescribed(item, fmt.Sprintf("%s.%d", at, i))...)
			}
		case "items", "contains", "additionalProperties", "propertyNames", "unevaluatedItems", "unevaluatedProperties",
			"contentSchema", "not", "if", "then", "else":
			out = append(out, undescribed(m[key], at)...)
		}
	}
	return out
}
