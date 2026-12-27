package schema

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// Every schema in schemas/adapters belongs to an adapter and the other way
// round, and a definition can start from a copy of it.
func TestAdapterSchemas(t *testing.T) {
	files, err := AdapterFiles()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		names = append(names, strings.TrimSuffix(name, ".json"))
	}
	if got := Filters(); !slices.Equal(got, names) {
		t.Fatalf("adapters %v, schemas %v", got, names)
	}
	for _, name := range names {
		text := string(files[name+".json"])
		if strings.Contains(text, `"x-merge"`) || strings.Contains(text, `"$id"`) || !strings.Contains(text, `"title": "`+name+`"`) {
			t.Errorf("%s has an x-merge, an $id or another title", name)
		}
		a, n := AdapterOf(model.TypeEnvoy, name), configNode(t, text)
		cs, problems, err := CompileConfig(n, n, "s", nil, CodeDefSchemaInvalid)
		if err != nil || cs == nil {
			t.Fatalf("%s: %v %v", name, problems, err)
		}
		if vs := append(cs.MergeProblems(n, n, "s", nil, finding.Code("DEF_MERGE")), a.Misfits(cs, n, n, "s", nil)...); len(vs) > 0 {
			t.Errorf("%s does not fit itself: %v", name, lines(vs))
		}
	}
}

// Which configurations an adapter accepts (spec 003, Built-in adapters in
// detail).
func TestAdapterConfigs(t *testing.T) {
	data, err := os.ReadFile("testdata/adapters.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]map[string][]json.RawMessage
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for kind, all := range cases {
		if got := slices.Sorted(maps.Keys(all)); !slices.Equal(got, Filters()) {
			t.Errorf("%s: cases for %v, want %v", kind, got, Filters())
		}
		for name, configs := range all {
			for _, config := range configs {
				docs, bad := source.Parse("c", config)
				if len(bad) > 0 {
					t.Fatal(name, string(config), bad)
				}
				n := docs[0].Root
				vs, err := AdapterOf(model.TypeEnvoy, name).Config.CheckConfig(n, n, "config", nil, ConfigCheck{Config: "C", Credential: "C", Required: true})
				if err != nil {
					t.Fatal(err)
				}
				if (len(vs) == 0) != (kind == "good") {
					t.Errorf("%s: %s is %s, got %v", name, config, kind, lines(vs))
				}
			}
		}
	}
}

func TestAdapterOf(t *testing.T) {
	for _, c := range []struct {
		typ, filter string
		want        bool
	}{
		{"envoy", "gwr.route", true}, {"envoy", "envoy.filters.http.waf", false}, {"envoy", "wasm", false}, {"envoy", "", false},
		{"wasm", "", true}, {"extProc", "", true}, {"extAuthz", "", false}, {"gwr.route", "", false}, {"", "", false},
	} {
		if a := AdapterOf(c.typ, c.filter); (a != nil) != c.want {
			t.Errorf("AdapterOf(%q, %q) = %v", c.typ, c.filter, a)
		}
	}
}
