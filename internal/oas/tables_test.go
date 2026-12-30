package oas

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/oasload"
)

// The tables of spec 010, plan, Testing: every directory below testdata/oas
// holds the documents of a case, each in OpenAPI 3.0 and 3.1, and a
// requests.txt. A line "load <name>" loads <name>-3.0.yaml and
// <name>-3.1.yaml; the requests after it run against both, and both must
// give the verdict that the request expects (acceptance criterion 4). A
// line "# want CODE" in a document that loads is the place of a warning of
// gwr validate. A line "refuse <name>" expects both documents to fail at
// load with the findings that their "# want CODE" lines name. A request is
//
//	=== <title>
//	<method> <target>
//	<header>: <value>
//	...
//	(an empty line)
//	<body, any number of lines; none for a request without one>
//	--- <expected>
//
// A request without a body may leave out the empty line.
//
// A title that starts with "kin:" is a case that kin-openapi v0.154.0 let
// pass or refused wrongly (plan, Testing); a comment "# kin:" marks such a
// case before a refuse line. A mark in the title sets a switch of rules in
// the configuration, such as "[rules.alias: allow]" or
// "[rules.undeclaredField: reject]"; a request without one runs with the
// defaults. "[reserve <= n]" bounds the bytes that Cost may reserve. In
// the target, the headers and the body, ${n*text} repeats text n times,
// with %d replaced by the number of the repetition from 1, ${hex:...}
// stands for raw bytes and ${CRLF} for a CR and an LF. The body lines are joined with "\n", or with "\r\n" after a
// line "lines crlf", as MIME needs them, until a line "lines lf".
//
// The expected verdict is "pass", or the code, its status and the detail of
// the answer ("-" for none), each followed by "@ <operation>" if the check
// names one.

// tablesDir holds the tables, at the root of the repository, where the
// end-to-end tests can read them too.
const tablesDir = "../../testdata/oas"

// tableRequest is one request of a requests.txt.
type tableRequest struct {
	title, want string
	line        int
	options     Options
	reserve     int64 // the most that Cost may reserve; -1 for no bound
	req         Request
}

// tableLoad is a document of a requests.txt and what it expects.
type tableLoad struct {
	name     string
	refuse   bool
	line     int
	requests []tableRequest
}

var (
	tableMacro = regexp.MustCompile(`\$\{(\d+)\*([^${}]*)\}|\$\{hex:([0-9A-Fa-f]*)\}`)
	tableMark  = regexp.MustCompile(`\[([A-Za-z.]+)(: | <= )([^\]]+)\]`)
)

// tableExpand replaces the macros of a request text.
func tableExpand(t testing.TB, s string) string {
	t.Helper()
	s = strings.ReplaceAll(s, "${CRLF}", "\r\n")
	for tableMacro.MatchString(s) {
		s = tableMacro.ReplaceAllStringFunc(s, func(m string) string {
			g := tableMacro.FindStringSubmatch(m)
			if strings.HasPrefix(m, "${hex:") {
				b, err := hex.DecodeString(g[3])
				if err != nil {
					t.Fatalf("hex %q: %v", m, err)
				}
				return string(b)
			}
			n, _ := strconv.Atoi(g[1])
			if !strings.Contains(g[2], "%d") {
				return strings.Repeat(g[2], n)
			}
			var b strings.Builder
			for i := 1; i <= n; i++ {
				b.WriteString(strings.ReplaceAll(g[2], "%d", strconv.Itoa(i)))
			}
			return b.String()
		})
	}
	return s
}

// tableSwitches gives, for each switch of rules (spec 010, rules), the
// field of Options that its value other than the default sets.
var tableSwitches = map[string]struct {
	other string // the value other than the default
	set   func(*Options)
}{
	"alias":           {"allow", func(o *Options) { o.AllowAlias = true }},
	"charset":         {"allow", func(o *Options) { o.AllowCharset = true }},
	"charsetMissing":  {"allow", func(o *Options) { o.AllowCharsetMissing = true }},
	"methodOverride":  {"allow", func(o *Options) { o.AllowMethodOverride = true }},
	"nameCase":        {"allow", func(o *Options) { o.AllowNameCase = true }},
	"pathCase":        {"allow", func(o *Options) { o.AllowPathCase = true }},
	"repeated":        {"allow", func(o *Options) { o.AllowRepeated = true }},
	"undeclaredField": {"reject", func(o *Options) { o.RejectUndeclaredField = true }},
}

// tableOptions reads the marks of a title.
func tableOptions(t testing.TB, where, title string) (Options, int64) {
	t.Helper()
	var o Options
	reserve := int64(-1)
	for _, m := range tableMark.FindAllStringSubmatch(title, -1) {
		if name, ok := strings.CutPrefix(m[1], "rules."); ok && m[2] == ": " {
			sw, known := tableSwitches[name]
			switch {
			case !known || m[3] != "allow" && m[3] != "reject":
				t.Fatalf("%s: the mark %q", where, m[0])
			case m[3] == sw.other:
				sw.set(&o)
			}
			continue
		}
		n, err := strconv.ParseInt(m[3], 10, 64)
		if m[1] != "reserve" || m[2] != " <= " || err != nil {
			t.Fatalf("%s: the mark %q", where, m[0])
		}
		reserve = n
	}
	return o, reserve
}

// readTable parses a requests.txt.
func readTable(t testing.TB, path string) []*tableLoad {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var loads []*tableLoad
	lines := strings.Split(string(data), "\n")
	sep := "\n"
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		where := fmt.Sprintf("%s:%d", path, i+1)
		if name, ok := strings.CutPrefix(line, "load "); ok {
			loads = append(loads, &tableLoad{name: name, line: i + 1})
			continue
		}
		if name, ok := strings.CutPrefix(line, "refuse "); ok {
			loads = append(loads, &tableLoad{name: name, refuse: true, line: i + 1})
			continue
		}
		if ends, ok := strings.CutPrefix(line, "lines "); ok {
			sep = map[string]string{"lf": "\n", "crlf": "\r\n"}[ends]
			if sep == "" {
				t.Fatalf("%s: lines %q", where, ends)
			}
			continue
		}
		title, ok := strings.CutPrefix(line, "=== ")
		if !ok {
			if line != "" && !strings.HasPrefix(line, "#") {
				t.Fatalf("%s: a line outside a request: %q", where, line)
			}
			continue
		}
		if len(loads) == 0 || loads[len(loads)-1].refuse {
			t.Fatalf("%s: a request without a document that loads", where)
		}
		start := i + 1
		i++
		method, target, ok := strings.Cut(lines[i], " ")
		if !ok {
			t.Fatalf("%s:%d: no request line", path, i+1)
		}
		r := tableRequest{title: title, line: start}
		r.options, r.reserve = tableOptions(t, where, title)
		r.req = Request{Method: method, Path: tableExpand(t, target)}
		for i++; i < len(lines) && lines[i] != "" && !strings.HasPrefix(lines[i], "--- "); i++ {
			name, value, ok := strings.Cut(lines[i], ":")
			if !ok {
				t.Fatalf("%s:%d: a header without a colon", path, i+1)
			}
			r.req.Headers = append(r.req.Headers, Header{Name: strings.ToLower(name), Value: tableExpand(t, strings.TrimLeft(value, " "))})
		}
		var body []string
		if i < len(lines) && lines[i] == "" {
			for i++; i < len(lines) && !strings.HasPrefix(lines[i], "--- "); i++ {
				body = append(body, lines[i])
			}
		}
		if i == len(lines) {
			t.Fatalf("%s: a request without a verdict", where)
		}
		r.want = strings.TrimPrefix(lines[i], "--- ")
		if len(body) > 0 {
			r.req.Body = []byte(tableExpand(t, strings.Join(body, sep)))
		}
		l := loads[len(loads)-1]
		l.requests = append(l.requests, r)
	}
	return loads
}

// tableVersions are the versions of every document of the tables.
var tableVersions = []string{"3.0", "3.1"}

// tableDirs gives the directories of the tables.
func tableDirs(t testing.TB) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(tablesDir, "*"))
	if err != nil || len(dirs) < 4 {
		t.Fatalf("tables: %v %v", dirs, err)
	}
	return dirs
}

// tableVerdict writes a verdict as requests.txt expects it, from the
// operation and the verdict that outcome gives.
func tableVerdict(op, got string) string {
	out := got
	if got != "pass" {
		code, detail, _ := strings.Cut(got, " ")
		if detail == "" {
			detail = "-"
		}
		out = fmt.Sprintf("%s %d %s", code, statuses[code], detail)
	}
	if op != "" {
		out += " @ " + op
	}
	return out
}

// TestTables runs every requests.txt below testdata/oas through Cost and
// Check, in both versions of each document.
func TestTables(t *testing.T) {
	for _, dir := range tableDirs(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			fsys := os.DirFS(dir)
			for _, l := range readTable(t, filepath.Join(dir, "requests.txt")) {
				for _, version := range tableVersions {
					name := l.name + "-" + version + ".yaml"
					data, err := os.ReadFile(filepath.Join(dir, name))
					if err != nil {
						t.Fatal(err)
					}
					want := wanted(t, name, string(data))
					slices.Sort(want)
					if l.refuse {
						got := places(loadFindings(t, fsys, name))
						slices.Sort(got)
						if !slices.Equal(got, want) {
							t.Errorf("requests.txt:%d: refuse %s:\n got %v\nwant %v", l.line, name, got, want)
						}
						continue
					}
					d := mustLoad(t, fsys, name)
					got := places(d.Warnings())
					slices.Sort(got)
					if !slices.Equal(got, want) {
						t.Errorf("requests.txt:%d: the warnings of %s:\n got %v\nwant %v", l.line, name, got, want)
					}
					c, err := d.Checker("")
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range l.requests {
						runTableRequest(t, c, version, r)
					}
				}
			}
		})
	}
}

// runTableRequest runs one request, as the service does, and checks what
// holds for every request: Cost and Check agree, Check never writes the
// body, and Cost stays within the bound of the request.
func runTableRequest(t *testing.T, c *Checker, version string, r tableRequest) {
	t.Helper()
	c = c.With(r.options)
	req := r.req
	before := bytes.Clone(req.Body)
	op, got := outcome(t, c, req)
	if got := tableVerdict(op, got); got != r.want {
		t.Errorf("requests.txt:%d %s (%s):\n got %s\nwant %s", r.line, r.title, version, got, r.want)
	}
	if !bytes.Equal(before, req.Body) {
		t.Errorf("requests.txt:%d %s (%s): the body changed", r.line, r.title, version)
	}
	if r.reserve >= 0 {
		if _, reserve, _ := c.Cost(&req); reserve.Bytes > r.reserve {
			t.Errorf("requests.txt:%d %s (%s): Cost reserves %d bytes, want at most %d", r.line, r.title, version, reserve.Bytes, r.reserve)
		}
	}
}

// tableText gives the requests.txt of a table, and its verdicts.
func tableText(t *testing.T, name string) (string, []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(tablesDir, name, "requests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var verdicts []string
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "--- "); ok {
			verdicts = append(verdicts, v)
		}
	}
	return string(data), verdicts
}

// TestTablesCover checks that the tables hold what the plan asks of them:
// a row for each rule of forms, multipart and text, both values of each
// option of their rules, the cases where kin-openapi erred, and the table
// of acceptance criterion 4.
func TestTablesCover(t *testing.T) {
	rules := map[string][]string{
		"forms": {RuleSyntax, RuleUTF8, RulePairs, RuleDepth, RuleRepeated, RuleAlias, RuleMethodOverride, RuleUndeclaredField, RuleCharset,
			RuleStyle, RuleRequired, "additionalProperties", CodeMediaType},
		"multipart": {RuleSyntax, RuleUTF8, "parts", "headerSize", RuleRepeated, RuleAlias, RuleMethodOverride, RuleUndeclaredField, RuleCharset,
			RuleFilename, RuleContentType, RuleDuplicateName, RuleNameCase, RuleRequired, "maxItems", "additionalProperties", CodeMediaType},
		"text": {RuleUTF8, RuleRequired, "maxLength", "pattern", "enum", CodeMediaType},
	}
	// The cases of plan, Testing, where kin-openapi erred.
	kin := map[string]int{"forms": 9, "multipart": 15, "text": 1}
	for name, want := range rules {
		text, verdicts := tableText(t, name)
		all := strings.Join(verdicts, "\n")
		for _, rule := range want {
			if !regexp.MustCompile(`(^|\n)(` + rule + ` |[^\n]*: ` + rule + `( |$|\n))`).MatchString(all) {
				t.Errorf("%s: no request for %s", name, rule)
			}
		}
		if got := len(regexp.MustCompile(`(?m)^(=== |# )kin:`).FindAllString(text, -1)); got < kin[name] {
			t.Errorf("%s: %d cases of kin-openapi, want %d", name, got, kin[name])
		}
		if name == "text" {
			continue
		}
		for _, mark := range []string{"[rules.undeclaredField: reject]", "[rules.alias: allow]", "[rules.methodOverride: allow]"} {
			if !strings.Contains(text, mark) {
				t.Errorf("%s: no request with %s", name, mark)
			}
		}
	}

	// Acceptance criterion 25: each switch has a row for the same request
	// with each value, and the two verdicts differ.
	var switched []tableRequest
	for _, l := range readTable(t, filepath.Join(tablesDir, "rules", "requests.txt")) {
		switched = append(switched, l.requests...)
	}
	for name := range tableSwitches {
		found := false
		for _, a := range switched {
			for _, b := range switched {
				found = found || strings.Contains(a.title, "[rules."+name+": allow]") &&
					strings.Contains(b.title, "[rules."+name+": reject]") &&
					strings.Count(a.title, "[") == 1 && strings.Count(b.title, "[") == 1 &&
					reflect.DeepEqual(a.req, b.req) && a.want != b.want
			}
		}
		if !found {
			t.Errorf("rules: no request with both values of rules.%s", name)
		}
	}

	// Acceptance criterion 4: at least 45 requests, and the 3.1 document
	// writes in its own terms what the 3.0 document writes in its terms.
	text, verdicts := tableText(t, "versions")
	if len(verdicts) < 45 {
		t.Errorf("versions: %d requests, want at least 45", len(verdicts))
	}
	for _, s := range []string{"nullable", "exclusiveMinimum", "discriminator", "deepObject", "application/x-www-form-urlencoded", "multipart/form-data"} {
		if !strings.Contains(text, s) {
			t.Errorf("versions: no request for %s", s)
		}
	}
	docs := map[string]string{}
	for _, version := range tableVersions {
		data, err := os.ReadFile(filepath.Join(tablesDir, "versions", "versions-"+version+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		docs[version] = string(data)
	}
	for _, s := range []string{"discriminator", "deepObject", "application/x-www-form-urlencoded", "multipart/form-data"} {
		if !strings.Contains(docs["3.0"], s) || !strings.Contains(docs["3.1"], s) {
			t.Errorf("versions: a document without %s", s)
		}
	}
	if !strings.Contains(docs["3.0"], "nullable: true") || !strings.Contains(docs["3.0"], "exclusiveMinimum: true") || !strings.Contains(docs["3.0"], "format: binary") {
		t.Error("versions: the 3.0 document lacks nullable, a boolean exclusiveMinimum or a binary format")
	}
	if strings.Contains(docs["3.1"], "nullable") || strings.Contains(docs["3.1"], "exclusiveMinimum: true") || !strings.Contains(docs["3.1"], `"null"]`) || !strings.Contains(docs["3.1"], "contentMediaType") {
		t.Error("versions: the 3.1 document does not write them as 3.1 does")
	}
}

// tableRequests gives the requests of the first document of a table whose
// media type is mediaType and whose body is shorter than 64 KiB, for the
// seeds of a fuzz test.
func tableRequests(t testing.TB, table, mediaType string) (*tableLoad, []Request) {
	t.Helper()
	l := readTable(t, filepath.Join(tablesDir, table, "requests.txt"))[0]
	var requests []Request
	for _, r := range l.requests {
		for _, h := range r.req.Headers {
			if h.Name == "content-type" && strings.HasPrefix(strings.ToLower(h.Value), mediaType) && len(r.req.Body) < 1<<16 {
				requests = append(requests, r.req)
				break
			}
		}
	}
	return l, requests
}

// tableBodies gives the requests of tableRequests with the checkers of
// their document and the names that the document writes.
func tableBodies(t testing.TB, table, mediaType string) (requests []Request, checkers map[string]*Checker, names map[string]bool) {
	t.Helper()
	dir := filepath.Join(tablesDir, table)
	l, requests := tableRequests(t, table, mediaType)
	checkers, names = map[string]*Checker{}, map[string]bool{}
	key := regexp.MustCompile(`([A-Za-z0-9_.\-]+(?:\[[A-Za-z0-9_]*\])*)"?[ \t]*:`)
	for _, version := range tableVersions {
		name := l.name + "-" + version + ".yaml"
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range key.FindAllStringSubmatch(string(data), -1) {
			names[m[1]] = true
		}
		c, err := mustLoad(t, os.DirFS(dir), name).Checker("")
		if err != nil {
			t.Fatal(err)
		}
		checkers[version] = c
	}
	return requests, checkers, names
}

// fuzzTable runs a body of the media type of a table against its first
// document in both versions: the check never fails and never writes the
// body, Cost and Check agree as the service needs them to (outcome), Check
// gives the same verdict twice, and a violation names no name that the
// document does not write, except _method (spec 010, Errors).
func fuzzTable(f *testing.F, table, mediaType string) {
	requests, checkers, names := tableBodies(f, table, mediaType)
	if len(requests) < 10 {
		f.Fatalf("%s: %d requests of %s", table, len(requests), mediaType)
	}
	for i, r := range requests {
		var contentType string
		for _, h := range r.Headers {
			if h.Name == "content-type" {
				contentType = h.Value
			}
		}
		f.Add(uint8(i), contentType, r.Body)
	}
	f.Fuzz(func(t *testing.T, which uint8, contentType string, body []byte) {
		seed := requests[int(which)%len(requests)]
		r := Request{Method: seed.Method, Path: seed.Path, Headers: []Header{{"content-type", contentType}}, Body: body}
		before := bytes.Clone(body)
		for _, version := range tableVersions {
			c := checkers[version]
			for _, o := range []Options{{}, {RejectUndeclaredField: true, AllowAlias: true, AllowMethodOverride: true}, {
				AllowAlias: true, AllowCharset: true, AllowCharsetMissing: true, AllowMethodOverride: true,
				AllowNameCase: true, AllowPathCase: true, AllowRepeated: true, RejectUndeclaredField: true,
			}} {
				c := c.With(o)
				_, got := outcome(t, c, r)
				if strings.HasPrefix(got, "error: ") {
					t.Fatalf("%s %s (%s): %s", r.Method, r.Path, version, got)
				}
				_, v, _ := c.Check(context.Background(), &r)
				_, again, _ := c.Check(context.Background(), &r)
				if describe(t, v) != describe(t, again) {
					t.Fatalf("%s %s (%s): Check gives %s, then %s", r.Method, r.Path, version, describe(t, v), describe(t, again))
				}
				if v != nil && v.In == InBody {
					for _, name := range strings.Split(v.At, "/")[1:] {
						if _, err := strconv.Atoi(name); err != nil && !names[name] && name != "_method" {
							t.Fatalf("%s %s (%s): %s names %q", r.Method, r.Path, version, describe(t, v), name)
						}
					}
				}
			}
		}
		if !bytes.Equal(before, body) {
			t.Fatal("the body changed")
		}
	})
}

// The check of a form body, on the forms of the tables.
func FuzzTableForms(f *testing.F) { fuzzTable(f, "forms", oasload.FormType) }

// The check of a multipart body, on the multipart bodies of the tables.
func FuzzTableMultipart(f *testing.F) { fuzzTable(f, "multipart", oasload.MultipartType) }
