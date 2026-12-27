package site_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// pageCount is the number of pages besides the section pages (spec 012,
// Pages).
const pageCount = 98

// page is a content file and the file that Hugo builds from it.
type page struct {
	content string // the path below content/
	out     string // the path below the build
	draft   bool
}

// pages returns the Markdown files below content/.
func pages(t *testing.T) []page {
	t.Helper()
	content := filepath.Join(siteDir, "content")
	var out []page
	err := filepath.WalkDir(content, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(file) != ".md" {
			return err
		}
		rel, err := filepath.Rel(content, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		draft, err := isDraft(data)
		if err != nil {
			return fmt.Errorf("content/%s: %w", rel, err)
		}
		out = append(out, page{rel, output(rel), draft})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("no pages below %s", content)
	}
	return out
}

// output returns the page that Hugo builds from a content file:
// a/b.md gives a/b/index.html, a/_index.md and a/index.md give a/index.html.
func output(content string) string {
	dir, name := path.Split(content)
	if name == "_index.md" || name == "index.md" {
		return dir + "index.html"
	}
	return dir + strings.TrimSuffix(name, ".md") + "/index.html"
}

// isDraft reports whether the front matter of a page sets draft. Every page
// has YAML front matter, so that no draft goes unseen.
func isDraft(data []byte) (bool, error) {
	text, ok := strings.CutPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "---\n")
	if !ok {
		return false, errors.New("the page has no YAML front matter")
	}
	head, _, ok := strings.Cut(text, "\n---")
	if !ok {
		return false, errors.New("the front matter has no end")
	}
	var front struct {
		Draft bool `yaml:"draft"`
	}
	if err := yaml.Unmarshal([]byte(head), &front); err != nil {
		return false, err
	}
	return front.Draft, nil
}

// TestNoDrafts checks that the published site has a page for every content
// file but the drafts (spec 012, What is published).
func TestNoDrafts(t *testing.T) {
	public := built(t, published)
	for _, p := range pages(t) {
		_, err := os.Stat(filepath.Join(public, p.out))
		switch {
		case p.draft && err == nil:
			t.Errorf("content/%s is a draft, but %s was built", p.content, p.out)
		case !p.draft && err != nil:
			t.Errorf("content/%s is no draft, but %s was not built", p.content, p.out)
		}
	}
}

// TestDraftsBuild checks that a build with drafts has a page for every
// content file, and that the site has all its pages.
func TestDraftsBuild(t *testing.T) {
	all := built(t, withDrafts)
	n := 0
	for _, p := range pages(t) {
		if _, err := os.Stat(filepath.Join(all, p.out)); err != nil {
			t.Errorf("content/%s: %s was not built with drafts", p.content, p.out)
		}
		if path.Base(p.content) != "_index.md" {
			n++
		}
	}
	if n != pageCount {
		t.Errorf("the site has %d pages besides the section pages, want %d", n, pageCount)
	}
}
