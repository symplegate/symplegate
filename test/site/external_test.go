package site_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// externalPages are the pages of spec 019, Documentation, with the examples that its
// column Shows names for each. Their text types no command, file or output: it shows
// them from files (The documentation tests itself, rules 1 and 5).
var externalPages = map[string][]string{
	"docs/guides/custom-policies/choose.md":          nil,
	"docs/guides/custom-policies/wasm.md":            {"country-allow-list"},
	"docs/guides/custom-policies/publish-wasm.md":    {"country-allow-list"},
	"docs/guides/custom-policies/local-service.md":   {"json-depth-limit"},
	"docs/guides/custom-policies/publish-service.md": {"json-depth-limit", "word-filter"},
	"docs/guides/custom-policies/without-sdk.md":     {"response-stamp", "request-tag"},
	"docs/guides/custom-policies/logging.md":         {"country-allow-list", "request-tag"},
	"docs/guides/platform/adopt-a-policy.md":         {"country-allow-list"},
	"docs/guides/platform/run-wasm-policies.md":      {"country-allow-list", "response-stamp"},
	"docs/guides/platform/services-in-the-pod.md":    {"json-depth-limit", "request-tag"},
	"docs/guides/platform/services-of-their-own.md":  {"word-filter", "json-depth-limit"},
	"reference/custom-policy-contract.md":            {"country-allow-list", "json-depth-limit", "request-tag", "response-stamp", "word-filter"},
	"reference/sdk.md":                               nil,
	"reference/resources/environment.md":             {"configuration"},
}

// fence opens or closes a fenced code block, with its language.
var fence = regexp.MustCompile("^ {0,3}(```+|~~~+)\\s*([A-Za-z0-9_-]*)")

// exampleCall is a call of the shortcode example with its path.
var exampleCall = regexp.MustCompile(`\{\{<\s*example\s+"([^"]+)"`)

// TestNoTypedBlock fails for a fenced block on a page of spec 019 that is no diagram:
// a command, a file or an output there comes from a file, through a shortcode.
func TestNoTypedBlock(t *testing.T) {
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range externalPages {
			if !yield(k) {
				return
			}
		}
	}) {
		data, err := os.ReadFile(filepath.Join(siteDir, "content", name))
		if err != nil {
			t.Errorf("content/%s: %v", name, err)
			continue
		}
		open := ""
		for i, line := range strings.Split(string(data), "\n") {
			m := fence.FindStringSubmatch(line)
			switch {
			case m == nil:
			case open != "":
				// A closing fence has no language and is at least as long.
				if m[2] == "" && m[1][0] == open[0] && len(m[1]) >= len(open) && strings.TrimSpace(line[len(m[0]):]) == "" {
					open = ""
				}
			default:
				open = m[1]
				if m[2] != "mermaid" {
					t.Errorf("content/%s:%d: a typed block (%q); show the file with the shortcode example, output or written", name, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}

// TestNothingLeftOver fails for an example policy that no published page shows, and
// for a published page of spec 019 that shows no file of an example that it names. A
// page shows an example with the shortcode example: a path below policies/<example>/,
// or a document or line of the trial below external-policies/.
func TestNothingLeftOver(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(siteDir, "..", "examples", "policies"))
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string][]string{} // example -> published pages that show a file of it
	for _, p := range pages(t) {
		if p.draft {
			continue
		}
		data, err := os.ReadFile(filepath.Join(siteDir, "content", p.content))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range exampleCall.FindAllStringSubmatch(string(data), -1) {
			if example := shownExample(m[1]); example != "" {
				shown[example] = append(shown[example], p.content)
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() && len(shown[e.Name()]) == 0 {
			t.Errorf("no published page shows a file of examples/policies/%s", e.Name())
		}
	}
	for page, examples := range externalPages {
		data, err := os.ReadFile(filepath.Join(siteDir, "content", page))
		if err != nil {
			continue // TestNoTypedBlock reports it
		}
		if draft, err := isDraft(data); err != nil || draft {
			continue
		}
		for _, example := range examples {
			if !slices.Contains(shown[example], page) {
				t.Errorf("content/%s names the example %s in spec 019, but shows none of its files", page, example)
			}
		}
	}
}

// shownExample returns the example policy whose file a path of the shortcode example
// shows, or "".
func shownExample(path string) string {
	if rest, ok := strings.CutPrefix(path, "policies/"); ok {
		example, _, _ := strings.Cut(rest, "/")
		return example
	}
	for _, dir := range []string{"external-policies/documents/", "external-policies/trial/lines/"} {
		if rest, ok := strings.CutPrefix(path, dir); ok {
			return strings.TrimSuffix(rest, ".json")
		}
	}
	return ""
}
