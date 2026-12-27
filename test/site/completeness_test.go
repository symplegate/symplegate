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
// delimiter, its name and its argument.
var tableShortcode = regexp.MustCompile(`\{\{([<%])\s*(fields|synopsis|options)\s+"([^"]*)"`)

// tableDelimiter is the delimiter that each table shortcode needs. fields
// returns Markdown, which Hugo renders only from {{% %}}; with {{< >}} the
// page shows it as text. synopsis and options return HTML.
var tableDelimiter = map[string]string{"fields": "%", "synopsis": "<", "options": "<"}

// tableCall writes the call of a table shortcode as a page needs it.
func tableCall(name, arg string) string {
	if tableDelimiter[name] == "%" {
		return fmt.Sprintf("{{%% %s %q %%}}", name, arg)
	}
	return fmt.Sprintf("{{< %s %q >}}", name, arg)
}

// TestTableDelimiters checks that every page, not only a reference page,
// calls each table shortcode with the delimiter it needs.
func TestTableDelimiters(t *testing.T) {
	for _, p := range pages(t) {
		data, err := os.ReadFile(filepath.Join(siteDir, "content", p.content))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range tableShortcode.FindAllStringSubmatch(string(data), -1) {
			if m[1] != tableDelimiter[m[2]] {
				t.Errorf("content/%s calls %s with {{%s: write %s", p.content, m[2], m[1], tableCall(m[2], m[3]))
			}
		}
	}
}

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
		want, ok := tables[m[2]]
		if !ok || m[3] != want {
			t.Errorf("content/%s shows %s %q, but it is the page of %s", page, m[2], m[3], what)
			continue
		}
		shown[m[2]] = true
	}
	for _, sc := range slices.Sorted(maps.Keys(tables)) {
		if !shown[sc] {
			t.Errorf("content/%s does not show the %s of %s: %s", page, sc, what, tableCall(sc, tables[sc]))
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
