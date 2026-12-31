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
	"go.yaml.in/yaml/v4"
)

// TestCompleteness checks that every kind, every command and every policy
// of the catalog has its page (spec 012, Checks), and that a published one
// shows the tables of its own kind, command or policy: fields on a resource
// page, synopsis and options on a command page, badges, summary, settings
// and versions on a policy page. Every published policy page belongs to a
// policy of the catalog. The page Findings is published and shows the codes of the
// registry. It reads the sources, not a build; TestFindings checks the row
// of each code in the build.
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
	codes := findingCodes(t)
	if len(codes) == 0 {
		t.Fatal("data/findings/codes.yaml holds no code")
	}
	const findings = "reference/findings.md"
	if data, err := os.ReadFile(filepath.Join(siteDir, "content", findings)); err == nil {
		if draft, err := isDraft(data); err != nil || draft {
			t.Errorf("content/%s is a draft, but the registry holds every code: %v", findings, err)
		}
		// The page says in its own words which codes have a lower severity.
		for _, c := range codes {
			if c.Lower != "" && !strings.Contains(string(data), "`"+c.Code+"`") {
				t.Errorf("content/%s does not name %s, which has the lower severity %s %s", findings, c.Code, c.Lower, c.When)
			}
		}
	}
	hasPage(t, "the finding codes", findings, map[string]string{"findings": ""})

	policies, _ := filepath.Glob(filepath.Join(siteDir, "data", "policies", "*.yaml"))
	if len(policies) == 0 {
		t.Fatal("the site has no data/policies/*.yaml: make site-data writes them")
	}
	known := map[string]bool{}
	for _, p := range policies {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		known[name] = true
		hasPage(t, "policy "+name, "policies/"+name+".md", map[string]string{"policy-badges": name, "policy-summary": name, "settings": name, "versions": name})
	}
	// The outline of a page may come before its definition, not the page.
	pages, _ := filepath.Glob(filepath.Join(siteDir, "content", "policies", "*.md"))
	for _, p := range pages {
		name := strings.TrimSuffix(filepath.Base(p), ".md")
		if name == "_index" || known[name] {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if draft, err := isDraft(data); err != nil || !draft {
			t.Errorf("content/policies/%s.md is published, but the catalog has no such policy: data/policies/%s.yaml is missing (%v)", name, name, err)
		}
	}
}

// findingCode is a row of data/findings/codes.yaml.
type findingCode struct {
	Code  string `yaml:"code"`
	Lower string `yaml:"lower"`
	When  string `yaml:"when"`
}

// findingCodes returns the rows of data/findings/codes.yaml, which make
// site-data writes from the registry of codes.
func findingCodes(t *testing.T) []findingCode {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(siteDir, "data", "findings", "codes.yaml"))
	if err != nil {
		t.Fatal("the site has no data/findings/codes.yaml: make site-data writes it")
	}
	var rows []findingCode
	if err := yaml.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestFindings checks that the built page Findings has one row for each
// code, with the code as its id, so that a link such as #CONTRACT_PLAN leads
// to it.
func TestFindings(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(built(t, published), "reference", "findings", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`<tr id="?([A-Z][A-Z0-9_]*)"?>`).FindAllStringSubmatch(string(data), -1)
	var got []string
	for _, m := range rows {
		got = append(got, m[1])
	}
	var want []string
	for _, c := range findingCodes(t) {
		want = append(want, c.Code)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the page Findings has the rows\n%v\nwant one per code, in order:\n%v", got, want)
	}
}

// tableShortcode finds a shortcode that shows a generated table, with its
// delimiter, its name and its argument, which is empty for findings. A call
// with another form of argument, unquoted or more than one, has the empty
// argument too, so that hasPage reports it instead of missing it.
var tableShortcode = regexp.MustCompile(`\{\{([<%])\s*(fields|synopsis|options|findings|policy-badges|policy-summary|settings|versions)(?:\s+"([^"]*)"\s*[>%]\}\}|[\s>%])`)

// tableDelimiter is the delimiter that each table shortcode needs. fields
// and settings return Markdown, which Hugo renders only from {{% %}}; with
// {{< >}} the page shows it as text. The others return HTML.
var tableDelimiter = map[string]string{"fields": "%", "settings": "%", "synopsis": "<", "options": "<", "findings": "<", "policy-badges": "<", "policy-summary": "<", "versions": "<"}

// tableCall writes the call of a table shortcode as a page needs it.
// findings takes no argument.
func tableCall(name, arg string) string {
	if name == "findings" {
		return "{{< findings >}}"
	}
	if tableDelimiter[name] == "%" {
		return fmt.Sprintf("{{%% %s %q %%}}", name, arg)
	}
	return fmt.Sprintf("{{< %s %q >}}", name, arg)
}

// TestTableShortcode checks that the pattern sees every call of a table
// shortcode, also one that writes its argument without quotes.
func TestTableShortcode(t *testing.T) {
	for call, want := range map[string]string{
		`{{% settings "gwr-cors" %}}`:    "% settings gwr-cors",
		`{{< versions "gwr-jwt" >}}`:     "< versions gwr-jwt",
		`{{< findings >}}`:               "< findings ",
		`{{<findings>}}`:                 "< findings ",
		`{{% settings gwr-jwt %}}`:       "% settings ",
		"{{< versions `gwr-jwt` >}}":     "< versions ",
		`{{% fields groupoverride %}}`:   "% fields ",
		`{{% settings "a" "b" %}}`:       "% settings ",
		`{{< settings-other "a" >}}`:     "",
		`{{< policy-summary "gwr-x" >}}`: "< policy-summary gwr-x",
	} {
		got := ""
		if m := tableShortcode.FindStringSubmatch(call); m != nil {
			got = m[1] + " " + m[2] + " " + m[3]
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", call, got, want)
		}
	}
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
