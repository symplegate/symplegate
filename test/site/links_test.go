package site_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/html"
)

// reference is an address that a file of the built site names.
type reference struct {
	in    string // the file, below the build
	where string // how the file names it, such as <a href> or url()
	url   string
	link  bool // TestLinks follows it
	load  bool // a browser loads it to show the page
}

// scan is what the files of the published site name.
type scan struct {
	refs []reference
	// texts are the addresses of the site in the text of a page, outside a
	// link, such as those that the shortcode site-url prints into a code
	// block. A reader copies them, for example into the settings of an
	// editor.
	texts []reference
	// siteText finds an address of the site in a text.
	siteText *regexp.Regexp
	// ids holds, per HTML file, the ids of its elements and the names of its
	// anchors: what a fragment can name.
	ids map[string]map[string]bool
	// twice lists an id or anchor name that a file holds more than once, as
	// "<file>: <id>". A fragment then leads to the first, which may be the
	// wrong one.
	twice []string
}

var scanned = sync.OnceValues(func() (*scan, error) {
	public, err := published()
	if err != nil {
		return nil, err
	}
	base, err := readBaseURL()
	if err != nil {
		return nil, err
	}
	s := &scan{ids: map[string]map[string]bool{}, siteText: regexp.MustCompile(regexp.QuoteMeta(base.String()) + `[^\s"'<>]*`)}
	err = filepath.WalkDir(public, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(public, file)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := s.add(filepath.ToSlash(rel), data); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		return nil
	})
	return s, err
})

// scannedSite returns the published site and its scan. Without Hugo it skips
// the test.
func scannedSite(t *testing.T) (string, *scan) {
	t.Helper()
	public := built(t, published)
	s, err := scanned()
	if err != nil {
		t.Fatal(err)
	}
	return public, s
}

// add notes what a file of the build names.
func (s *scan) add(rel string, data []byte) error {
	switch path.Ext(rel) {
	case ".html":
		return s.html(rel, data)
	case ".css":
		s.css(rel, string(data), true)
	case ".js":
		s.js(rel, string(data))
	case ".webmanifest":
		var m struct {
			StartURL string `json:"start_url"`
			Icons    []struct {
				Src string `json:"src"`
			} `json:"icons"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		s.refs = append(s.refs, reference{rel, "start_url", m.StartURL, true, false})
		for _, i := range m.Icons {
			s.refs = append(s.refs, reference{rel, "icons src", i.Src, true, true})
		}
	}
	return nil
}

// urlAttrs are the attributes that name an address.
var urlAttrs = map[string]bool{
	"action": true, "data": true, "formaction": true, "href": true, "imagesrcset": true,
	"poster": true, "src": true, "srcset": true, "xlink:href": true,
}

// navigational are the types of a link element that do not make the browser
// load what it names.
var navigational = map[string]bool{
	"alternate": true, "author": true, "canonical": true, "help": true,
	"license": true, "me": true, "next": true, "prev": true,
}

// refresh finds the address in the content of <meta http-equiv=refresh>.
var refresh = regexp.MustCompile(`(?i)url\s*=\s*['"]?([^'"]+)`)

func (s *scan) html(rel string, data []byte) error {
	s.ids[rel] = map[string]bool{}
	return s.tokens(rel, data, s.ids[rel])
}

func (s *scan) tokens(rel string, data []byte, ids map[string]bool) error {
	z := html.NewTokenizer(bytes.NewReader(data))
	var element string // the element whose text follows
	for {
		switch z.Next() {
		case html.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				return nil
			}
			return z.Err()
		case html.TextToken:
			switch element {
			case "style":
				s.css(rel, string(z.Text()), true)
			case "script":
				s.js(rel, string(z.Text()))
			case "noscript": // the tokenizer gives its elements as text
				if err := s.tokens(rel, z.Text(), ids); err != nil {
					return err
				}
			default:
				for _, u := range s.siteText.FindAllString(string(z.Text()), -1) {
					// A sentence may end right after the address.
					s.texts = append(s.texts, reference{rel, "text", strings.TrimRight(u, ".,;:!?)"), true, false})
				}
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			element = tok.Data
			s.element(rel, tok, ids)
		default:
			element = ""
		}
	}
}

// element notes what the attributes of an element name.
func (s *scan) element(rel string, tok html.Token, ids map[string]bool) {
	attr := func(key string) string {
		for _, a := range tok.Attr {
			if a.Key == key {
				return a.Val
			}
		}
		return ""
	}
	if tok.Data == "meta" && strings.EqualFold(attr("http-equiv"), "refresh") {
		if m := refresh.FindStringSubmatch(attr("content")); m != nil {
			s.refs = append(s.refs, reference{rel, "<meta http-equiv=refresh>", strings.TrimSpace(m[1]), true, false})
		}
	}
	for _, a := range tok.Attr {
		switch {
		case a.Key == "id" || (a.Key == "name" && tok.Data == "a"):
			if ids[a.Val] {
				s.twice = append(s.twice, rel+": "+a.Val)
			}
			ids[a.Val] = true
		case a.Key == "style":
			s.css(rel, a.Val, true)
		case urlAttrs[a.Key] && (a.Key != "data" || tok.Data == "object"):
			where := "<" + tok.Data + " " + a.Key + ">"
			if tok.Data == "link" {
				where = "<link rel=" + attr("rel") + " " + a.Key + ">"
			}
			load := loads(tok.Data, a.Key, strings.Fields(strings.ToLower(attr("rel"))))
			for _, u := range addresses(a.Key, a.Val) {
				s.refs = append(s.refs, reference{rel, where, u, true, load})
			}
		}
	}
}

// loads reports whether a browser loads what an attribute names to show the
// page, rather than going there when the reader follows it.
func loads(element, key string, rel []string) bool {
	switch {
	case key == "action" || key == "formaction" || element == "a" || element == "area":
		return false
	case element == "link":
		return slices.ContainsFunc(rel, func(r string) bool { return !navigational[r] })
	}
	return true
}

// addresses returns the addresses in the value of an attribute: one, or the
// candidates of a srcset.
func addresses(key, val string) []string {
	if key != "srcset" && key != "imagesrcset" {
		return []string{val}
	}
	var out []string
	for c := range strings.SplitSeq(val, ",") {
		if f := strings.Fields(c); len(f) > 0 {
			out = append(out, f[0])
		}
	}
	return out
}

// The addresses that style sheets and scripts load: url() and @import in CSS,
// import, from and importScripts in JavaScript.
var (
	cssURL    = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)`)
	cssImport = regexp.MustCompile(`(?i)@import\s*(?:"([^"]*)"|'([^']*)')`)
	jsImport  = regexp.MustCompile("\\b(?:import|from|importScripts)\\s*\\(?\\s*(?:\"([^\"]*)\"|'([^']*)'|`([^`]*)`)")
)

// css notes what a style sheet loads. link says whether TestLinks follows it.
func (s *scan) css(rel, text string, link bool) {
	for _, m := range cssURL.FindAllStringSubmatch(text, -1) {
		s.refs = append(s.refs, reference{rel, "url()", strings.Join(m[1:], ""), link, true})
	}
	for _, m := range cssImport.FindAllStringSubmatch(text, -1) {
		s.refs = append(s.refs, reference{rel, "@import", strings.Join(m[1:], ""), link, true})
	}
}

// js notes what a script loads. Its matches may be pieces of code rather
// than addresses, so TestLinks does not follow them.
func (s *scan) js(rel, text string) {
	s.css(rel, text, false)
	for _, m := range jsImport.FindAllStringSubmatch(text, -1) {
		s.refs = append(s.refs, reference{rel, "import", strings.Join(m[1:], ""), false, true})
	}
}

// resolve returns the absolute address that a reference names, or nil for
// one that no browser goes to, such as data: and mailto:.
func (r reference) resolve(base *url.URL) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(r.url))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return nil, nil
	}
	return base.ResolveReference(&url.URL{Path: r.in}).ResolveReference(u), nil
}

// TestLinks checks that every link of the published site leads to a file of
// the site, and that a fragment names an element of its page (spec 012,
// Checks). An address of the site in the text of a page counts as a link,
// but one that ends in / and has no fragment may name a directory without a
// page. Links to other hosts are left to TestNoOtherHost.
func TestLinks(t *testing.T) {
	public, s := scannedSite(t)
	base := baseURL(t)
	n := 0
	for _, r := range slices.Concat(s.refs, s.texts) {
		if !r.link {
			continue
		}
		at, err := r.resolve(base)
		if err != nil {
			t.Errorf("%s: %s %q: %v", r.in, r.where, r.url, err)
			continue
		}
		if at == nil || at.Host != base.Host {
			continue
		}
		n++
		if r.where == "text" && strings.HasSuffix(at.Path, "/") && at.Fragment == "" {
			rel, _ := strings.CutPrefix(at.Path, base.Path)
			if info, err := os.Stat(filepath.Join(public, filepath.FromSlash(rel))); err != nil || !info.IsDir() {
				t.Errorf("%s: %s %q names no directory of the site", r.in, r.where, r.url)
			}
			continue
		}
		if problem := s.follow(public, base, at); problem != "" {
			t.Errorf("%s: %s %q %s", r.in, r.where, r.url, problem)
		}
	}
	t.Logf("%d links within the site, %d of them in text", n, len(s.texts))
}

// TestNoExamples checks that the published site holds no file of
// site/examples. The shortcodes example, output, written and change show
// such a file in a page. The examples are assets, so a link to /examples/... would publish
// the file: Hextra's hook for links asks for its address.
func TestNoExamples(t *testing.T) {
	public, s := scannedSite(t)
	base := baseURL(t)
	examples := filepath.Join(public, "examples")
	if _, err := os.Stat(examples); errors.Is(err, fs.ErrNotExist) {
		return
	}
	err := filepath.WalkDir(examples, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(public, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		var from []string
		for _, r := range s.refs {
			if at, err := r.resolve(base); err == nil && at != nil && at.Host == base.Host && at.Path == base.Path+rel {
				from = append(from, r.in)
			}
		}
		slices.Sort(from)
		t.Errorf("%s is published, linked from %s: show the file with the shortcode example instead", rel, strings.Join(slices.Compact(from), ", "))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// follow returns what is wrong with a link to an address of the site's host,
// or "".
func (s *scan) follow(public string, base, at *url.URL) string {
	rel, ok := strings.CutPrefix(at.Path, base.Path)
	if !ok {
		return "leads outside the site, which lies below " + base.Path
	}
	if info, err := os.Stat(filepath.Join(public, filepath.FromSlash(rel))); err == nil && info.IsDir() {
		rel = path.Join(rel, "index.html")
	}
	if info, err := os.Stat(filepath.Join(public, filepath.FromSlash(rel))); err != nil || info.IsDir() {
		return "leads to no file"
	}
	if at.Fragment != "" && path.Ext(rel) == ".html" && !s.ids[rel][at.Fragment] {
		return "names no element of " + rel
	}
	return ""
}

// TestUniqueIDs checks that no page of the published site holds an id twice,
// such as a heading of a page with the id of a level of a fields table, so
// that every fragment leads to one element.
func TestUniqueIDs(t *testing.T) {
	_, s := scannedSite(t)
	for _, d := range s.twice {
		t.Errorf("%s: the id is not unique", d)
	}
}

// TestNoOtherHost checks that the published site loads every script, style
// sheet, font, image, icon and frame from itself (spec 012, Checks). A link
// that the reader follows may lead elsewhere.
func TestNoOtherHost(t *testing.T) {
	_, s := scannedSite(t)
	base := baseURL(t)
	n := 0
	for _, r := range s.refs {
		if !r.load {
			continue
		}
		n++
		u, err := url.Parse(strings.TrimSpace(r.url))
		if err == nil && u.Host != "" && u.Host != base.Host {
			t.Errorf("%s: %s loads %q from another host", r.in, r.where, r.url)
		}
	}
	t.Logf("%d addresses that a browser loads", n)
}
