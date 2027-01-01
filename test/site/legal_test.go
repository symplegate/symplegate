package site_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLegalPages checks spec 012, Legal pages: every page links to Impressum
// and Privacy, only a build that gets the name and the address shows them, on
// these two pages alone, and no search finds the two.
func TestLegalPages(t *testing.T) {
	const placeholder = "The published site shows the name and the address here."
	legal := []string{"impressum/index.html", "privacy/index.html"}
	read := func(dir, name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	public := built(t, published)
	for _, p := range pages(t) {
		if p.draft {
			continue
		}
		text := read(public, p.out)
		for _, link := range []string{"<a href=/impressum/>", "<a href=/privacy/>"} {
			if !strings.Contains(text, link) {
				t.Errorf("%s has no %s", p.out, link)
			}
		}
	}
	for _, name := range legal {
		text := read(public, name)
		if !strings.Contains(text, placeholder) {
			t.Errorf("%s has no placeholder", name)
		}
		if !strings.Contains(text, `content="noindex`) {
			t.Errorf("%s has no noindex", name)
		}
	}

	withProvider := built(t, func() (string, error) {
		return build("provider", []string{"HUGO_PARAMS_PROVIDER=Jane <Doe>\nExample Street 1\n12345 Example\n"})
	})
	for name, country := range map[string]string{legal[0]: "Deutschland", legal[1]: "Germany"} {
		text := read(withProvider, name)
		if want := "<p>Jane &lt;Doe><br>Example Street 1<br>12345 Example<br>" + country + "</p>"; !strings.Contains(text, want) {
			t.Errorf("%s does not have %s", name, want)
		}
		if strings.Contains(text, placeholder) {
			t.Errorf("%s has the placeholder besides the address", name)
		}
	}
	err := filepath.WalkDir(withProvider, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(withProvider, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if name == legal[0] || name == legal[1] {
			return nil
		}
		text := read(withProvider, name)
		if strings.Contains(text, "Example Street 1") {
			t.Errorf("%s has the address", name)
		}
		if search := strings.Contains(name, "search-data"); search || name == "llms.txt" || name == "sitemap.xml" {
			if strings.Contains(text, "/impressum/") || strings.Contains(text, "/privacy/") {
				t.Errorf("%s names a legal page", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
