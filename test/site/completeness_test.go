package site_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/andreaseri/gatewright/internal/schema"
)

// TestCompleteness checks that every kind and every command has its
// reference page (spec 012, Checks). It reads the sources, not a build.
// Finding codes and policies follow, once they have data to check against.
func TestCompleteness(t *testing.T) {
	files, err := schema.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		var doc struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(files[name], &doc); err != nil || doc.Title == "" {
			t.Errorf("schema %s names no kind in its title: %v", name, err)
			continue
		}
		hasPage(t, "kind "+doc.Title, "reference/resources/"+kebab(doc.Title)+".md")
	}
	commands, _ := filepath.Glob(filepath.Join(siteDir, "data", "cli", "*.yaml"))
	if len(commands) == 0 {
		t.Fatal("the site has no data/cli/*.yaml: make site-data writes them")
	}
	for _, c := range commands {
		name := strings.TrimSuffix(filepath.Base(c), ".yaml")
		hasPage(t, "command "+name, "reference/cli/"+name+".md")
	}
}

func hasPage(t *testing.T, what, page string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(siteDir, "content", page)); err != nil {
		t.Errorf("%s has no page content/%s", what, page)
	}
}

// kebab writes a kind as its address does: GroupOverride as group-override.
func kebab(kind string) string {
	var b strings.Builder
	prev := ' '
	for _, r := range kind {
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			b.WriteByte('-')
		}
		b.WriteRune(unicode.ToLower(r))
		prev = r
	}
	return b.String()
}
