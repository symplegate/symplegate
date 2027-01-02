package site_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// pageCount is the number of pages besides the section pages (spec 012,
// Pages).
const pageCount = 109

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
	var front struct {
		Draft bool `yaml:"draft"`
	}
	err := frontMatter(data, &front)
	return front.Draft, err
}

// frontMatter reads the YAML front matter of a page into v.
func frontMatter(data []byte, v any) error {
	text, ok := strings.CutPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "---\n")
	if !ok {
		return errors.New("the page has no YAML front matter")
	}
	head, _, ok := strings.Cut(text, "\n---")
	if !ok {
		return errors.New("the front matter has no end")
	}
	return yaml.Unmarshal([]byte(head), v)
}

// TestSiteDescription checks that params.description in hugo.yaml is the
// description of the home page. llms.txt shows the first, the home page the
// second, and a page without a description falls back to the first.
func TestSiteDescription(t *testing.T) {
	config, err := os.ReadFile(filepath.Join(siteDir, "hugo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var site struct {
		Params struct {
			Description string `yaml:"description"`
		} `yaml:"params"`
	}
	if err := yaml.Unmarshal(config, &site); err != nil {
		t.Fatalf("hugo.yaml: %v", err)
	}
	home, err := os.ReadFile(filepath.Join(siteDir, "content", "_index.md"))
	if err != nil {
		t.Fatal(err)
	}
	var front struct {
		Description string `yaml:"description"`
	}
	if err := frontMatter(home, &front); err != nil {
		t.Fatalf("content/_index.md: %v", err)
	}
	if site.Params.Description != front.Description {
		t.Errorf("params.description in hugo.yaml differs from the description of content/_index.md: write the same text in both\nhugo.yaml:         %q\ncontent/_index.md: %q",
			site.Params.Description, front.Description)
	}
}

// TestModuleDigest runs the line of the tutorial Run a gateway locally that
// reads the digest of the Wasm module from the definition of the reader, in
// the example of the page (spec 012, Checks). TestCatalogTutorials in cmd/spg
// checks the command that copies the module.
func TestModuleDigest(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(siteDir, "content/docs/get-started/local-gateway.md"))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^digest=.*$`).Find(text)
	if line == nil {
		t.Fatal("the page has no line digest=...")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(siteDir, "examples/local-gateway"))); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "platform/policy-definitions/spg-client-contract/*.yaml"))
	if err != nil || len(files) != 1 {
		t.Fatalf("definitions of spg-client-contract: %v, %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var definition struct {
		Spec struct {
			Implementation struct {
				Digest string `yaml:"digest"`
			} `yaml:"implementation"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &definition); err != nil {
		t.Fatal(err)
	}
	want := definition.Spec.Implementation.Digest
	if want == "" {
		t.Fatal("spg-client-contract names no digest")
	}
	cmd := exec.Command("sh", "-c", string(line)+"\nprintf %s \"$digest\"")
	cmd.Dir = dir
	if got, err := cmd.CombinedOutput(); err != nil || string(got) != want {
		t.Errorf("%s\ngot %q, %v, want %q", line, got, err, want)
	}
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
