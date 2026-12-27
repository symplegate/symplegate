package site_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/andreaseri/gatewright/internal/schema"
)

// TestCompleteness checks that every kind and every command has its
// reference page (spec 012, Checks), and that a published one shows the
// tables of its own kind or command: fields on a resource page, synopsis
// and options on a command page. It reads the sources, not a build.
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
		hasPage(t, "kind "+doc.Title, "reference/resources/"+kebab(doc.Title)+".md", map[string]string{"fields": strings.TrimSuffix(name, ".json")})
	}
	commands, _ := filepath.Glob(filepath.Join(siteDir, "data", "cli", "*.yaml"))
	if len(commands) == 0 {
		t.Fatal("the site has no data/cli/*.yaml: make site-data writes them")
	}
	for _, c := range commands {
		name := strings.TrimSuffix(filepath.Base(c), ".yaml")
		hasPage(t, "command "+name, "reference/cli/"+name+".md", map[string]string{"synopsis": name, "options": name})
	}
}

// tableShortcode finds a shortcode that shows a generated table, with its
// name and argument.
var tableShortcode = regexp.MustCompile(`\{\{[<%]\s*(fields|synopsis|options)\s+"([^"]*)"`)

// hasPage checks that a page exists and, unless it is a draft, shows each of
// the tables and only them: shortcode name to argument.
func hasPage(t *testing.T, what, page string, tables map[string]string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(siteDir, "content", page))
	if err != nil {
		t.Errorf("%s has no page content/%s", what, page)
		return
	}
	if draft, err := isDraft(data); err != nil {
		t.Errorf("content/%s: %v", page, err)
		return
	} else if draft {
		return
	}
	shown := map[string]bool{}
	for _, m := range tableShortcode.FindAllStringSubmatch(string(data), -1) {
		want, ok := tables[m[1]]
		if !ok || m[2] != want {
			t.Errorf("content/%s shows %s %q, but it is the page of %s", page, m[1], m[2], what)
			continue
		}
		shown[m[1]] = true
	}
	for _, sc := range slices.Sorted(maps.Keys(tables)) {
		if !shown[sc] {
			call := fmt.Sprintf("{{< %s %q >}}", sc, tables[sc])
			if sc == "fields" {
				call = fmt.Sprintf("{{%% %s %q %%}}", sc, tables[sc])
			}
			t.Errorf("content/%s does not show the %s of %s: %s", page, sc, what, call)
		}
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
