package catalogimport

import (
	"slices"
	"strings"
	"testing"
)

// The table of spec 014, What the import copies, and the cases next to it.
func TestChoose(t *testing.T) {
	for _, c := range []struct{ catalog, held, want string }{
		{"1.0.0 1.1.0", "", "1.1.0"},
		{"1.0.0 1.1.0", "1.0.0", "1.1.0"},
		{"1.0.0 1.1.0", "1.1.0", ""},
		{"1.1.0", "1.2.0", ""},
		{"1.1.0 2.0.0", "1.0.0", "1.1.0 2.0.0"},
		{"1.1.0 2.0.0", "2.0.0", ""},

		{"1.0.0 1.1.0 1.2.0", "1.0.0", "1.2.0"},
		{"1.1.0 2.0.0", "", "2.0.0"},
		{"1.1.0 2.0.0", "1.0.0 2.0.0", "1.1.0"},
		{"1.1.0 2.1.0", "1.0.0 2.0.0", "1.1.0 2.1.0"},
		{"1.1.0 2.0.0", "3.0.0", ""},
		{"1.1.0 2.0.0", "1.0.0 3.0.0", "1.1.0"},
		{"1.1.0 2.0.0 3.0.0", "1.1.0", "3.0.0"},
		{"1.1.0", "1.0.0 1.2.0", ""},
		{"1.10.0", "1.9.0", "1.10.0"},
		{"2.0.0", "10.0.0", ""},
		{"10.0.0", "9.0.0", "10.0.0"},
		{"1.1.0 10.0.0", "1.0.0", "1.1.0 10.0.0"},
	} {
		var all Catalog
		for _, name := range []string{"spg-a", "spg-b"} {
			for _, v := range strings.Fields(c.catalog) {
				all = append(all, Definition{Name: name, Version: v})
			}
		}
		// The platform holds the versions of spg-a. Those of spg-b do not
		// count for it, and spg-b is not asked for.
		held := map[string][]string{"spg-a": strings.Fields(c.held), "spg-b": {"99.0.0"}}
		for _, policies := range [][]string{nil, {"spg-a"}} {
			var got []string
			for _, d := range all.choose(held, policies) {
				got = append(got, d.Version)
				if d.Name != "spg-a" {
					t.Errorf("catalog %s, platform %q: adds %s", c.catalog, c.held, d.Name)
				}
			}
			if want := strings.Fields(c.want); !slices.Equal(got, want) {
				t.Errorf("catalog %s, platform %q, --policy %q: adds %q, want %q", c.catalog, c.held, policies, got, want)
			}
		}
	}
}
