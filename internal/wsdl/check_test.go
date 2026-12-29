package wsdl

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
)

// The tables of design 7.1: every directory below testdata/check holds a
// document and a requests.txt. A line "load <file>" loads a document; the
// requests after it run against it. A request is
//
//	=== <title>
//	<method> <path>
//	<header>: <value>
//	...
//	(an empty line)
//	<body, any number of lines; none for a request without one>
//	--- <expected>
//
// The title names the row of design section 5. A request runs for SOAP 1.1
// and 1.2 unless its title holds "[11]" or "[12]"; "[reject]" sets
// wsdlRequests: reject. In the headers and the body, $NS stands for the
// envelope namespace of the version, $OTHERNS for the other one, $CT for
// the media type of the version, $OTHERCT for the other one. ${n*text}
// repeats text n times, with %d replaced by the number of the repetition
// from 1, and ${hex:...} stands for raw bytes. The body lines are joined
// with "\n", or with "\r\n" after a line "lines crlf", as MIME needs them,
// until a line "lines lf".
//
// The expected verdict is "pass", or a code, its status and the detail of
// the answer ("-" for none), each followed by "@ <operation>" if the check
// names one.

// tableRequest is one request of a requests.txt for one version.
type tableRequest struct {
	title, want string
	line        int
	reject      bool
	req         Request
}

var macro = regexp.MustCompile(`\$\{(\d+)\*([^${}]*)\}|\$\{hex:([0-9A-Fa-f]*)\}`)

// expand replaces the macros of a request text for a version.
func expand(t testing.TB, s string, v int) string {
	t.Helper()
	ns, other, ct, otherCT := nsEnvelope11, nsEnvelope12, "text/xml", "application/soap+xml"
	if v == 12 {
		ns, other, ct, otherCT = nsEnvelope12, nsEnvelope11, otherCT, ct
	}
	s = strings.NewReplacer("$OTHERNS", other, "$NS", ns, "$OTHERCT", otherCT, "$CT", ct).Replace(s)
	for macro.MatchString(s) {
		s = macro.ReplaceAllStringFunc(s, func(m string) string {
			g := macro.FindStringSubmatch(m)
			if g[3] != "" || strings.HasPrefix(m, "${hex:") {
				b, err := hex.DecodeString(g[3])
				if err != nil {
					t.Fatalf("hex %q: %v", m, err)
				}
				return string(b)
			}
			n, _ := strconv.Atoi(g[1])
			var b strings.Builder
			for i := 1; i <= n; i++ {
				b.WriteString(strings.ReplaceAll(g[2], "%d", strconv.Itoa(i)))
			}
			return b.String()
		})
	}
	return s
}

// readRequests parses a requests.txt into documents and their requests.
func readRequests(t testing.TB, path string) (loads []string, byLoad map[string][]tableRequest) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	byLoad = map[string][]tableRequest{}
	lines := strings.Split(string(data), "\n")
	load, sep := "", "\n"
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if name, ok := strings.CutPrefix(line, "load "); ok {
			load = name
			loads = append(loads, name)
			continue
		}
		if ends, ok := strings.CutPrefix(line, "lines "); ok {
			sep = map[string]string{"lf": "\n", "crlf": "\r\n"}[ends]
			if sep == "" {
				t.Fatalf("%s:%d: lines %q", path, i+1, ends)
			}
			continue
		}
		title, ok := strings.CutPrefix(line, "=== ")
		if !ok {
			if line != "" && !strings.HasPrefix(line, "#") {
				t.Fatalf("%s:%d: a line outside a request: %q", path, i+1, line)
			}
			continue
		}
		start := i + 1
		i++
		method, target, ok := strings.Cut(lines[i], " ")
		if !ok {
			t.Fatalf("%s:%d: no request line", path, i+1)
		}
		var headers []Header
		for i++; lines[i] != ""; i++ {
			name, value, ok := strings.Cut(lines[i], ":")
			if !ok {
				t.Fatalf("%s:%d: a header without a colon", path, i+1)
			}
			headers = append(headers, Header{Name: strings.ToLower(name), Value: strings.TrimLeft(value, " ")})
		}
		var body []string
		for i++; !strings.HasPrefix(lines[i], "--- "); i++ {
			body = append(body, lines[i])
		}
		want := strings.TrimPrefix(lines[i], "--- ")
		versions := []int{11, 12}
		switch {
		case strings.Contains(title, "[11]"):
			versions = []int{11}
		case strings.Contains(title, "[12]"):
			versions = []int{12}
		}
		for _, v := range versions {
			r := tableRequest{title: fmt.Sprintf("%s (SOAP %d)", title, v), want: want, line: start, reject: strings.Contains(title, "[reject]")}
			r.req = Request{Method: method, Path: expand(t, target, v)}
			for _, h := range headers {
				r.req.Headers = append(r.req.Headers, Header{Name: h.Name, Value: expand(t, h.Value, v)})
			}
			if len(body) > 0 {
				r.req.Body = []byte(expand(t, strings.Join(body, sep), v))
			}
			byLoad[load] = append(byLoad[load], r)
		}
	}
	return loads, byLoad
}

// verdictOf writes the answer to a request as requests.txt expects it.
func verdictOf(op string, v *Violation) string {
	out := "pass"
	if v != nil {
		d := extproc.Violation{Code: v.Code, Status: v.Status, In: v.In, At: v.At, Rule: v.Rule}.Detail()
		if d == "" {
			d = "-"
		}
		out = fmt.Sprintf("%s %d %s", v.Code, v.Status, d)
	}
	if op != "" {
		out += " @ " + op
	}
	return out
}

// TestRequests runs every requests.txt below testdata/check through Cost
// and Check (design section 5, rows O1 to O69; criteria 6 to 10 at the
// level of the package).
func TestRequests(t *testing.T) {
	dirs, err := filepath.Glob("testdata/check/*")
	if err != nil || len(dirs) < 4 {
		t.Fatalf("tables: %v %v", dirs, err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			loads, byLoad := readRequests(t, filepath.Join(dir, "requests.txt"))
			for _, name := range loads {
				root, err := os.OpenRoot(dir)
				if err != nil {
					t.Fatal(err)
				}
				fsys := &watchFS{FS: root.FS(), t: t}
				d, err := Load(fsys, name)
				if err != nil {
					t.Fatalf("load %s: %v", name, err)
				}
				fsys.loaded.Store(true)
				for _, r := range byLoad[name] {
					if got := runRequest(t, d, r); got != r.want {
						t.Errorf("requests.txt:%d %s:\n got %s\nwant %s", r.line, r.title, got, r.want)
					}
				}
				root.Close()
			}
		})
	}
}

// watchFS fails a test that opens a file after Load: a check reads no
// file, whatever the message names (criterion 9).
type watchFS struct {
	fs.FS
	t      *testing.T
	loaded atomic.Bool
}

func (w *watchFS) Open(name string) (fs.File, error) {
	if w.loaded.Load() {
		w.t.Errorf("a check opened %q", name)
	}
	return w.FS.Open(name)
}

// runRequest runs Cost and then Check, as the library does, and checks
// what holds for every request: Cost and Check agree on the HTTP stage,
// Check never writes the body, and Cost covers what Check passes to pass 2.
func runRequest(t *testing.T, d *Document, r tableRequest) string {
	t.Helper()
	c := d.Checker(Options{AllowWSDLRequests: !r.reject})
	before := bytes.Clone(r.req.Body)
	cost, cv := c.Cost(&r.req)
	op, v, err := c.Check(context.Background(), &r.req)
	if err != nil {
		t.Fatalf("%s: Check: %v", r.title, err)
	}
	if !bytes.Equal(before, r.req.Body) {
		t.Errorf("%s: the body changed", r.title)
	}
	if cv != nil {
		if v == nil || *v != *cv || op != "" {
			t.Errorf("%s: Cost found %+v, Check %+v at %q", r.title, cv, v, op)
		}
		if cost != 0 {
			t.Errorf("%s: Cost %d with a violation", r.title, cost)
		}
	}
	if cv == nil && cost < 0 {
		t.Errorf("%s: Cost %d", r.title, cost)
	}
	return verdictOf(op, v)
}

// TestTablesCoverTheRows checks that the tables hold every row of design
// section 5 that the package gives.
func TestTablesCoverTheRows(t *testing.T) {
	var all strings.Builder
	dirs, _ := filepath.Glob("testdata/check/*/requests.txt")
	for _, p := range dirs {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(data)
	}
	var rows []int
	for n := 1; n <= 69; n++ {
		rows = append(rows, n)
	}
	// O40 is a token above the bound of Cost, which no message reaches:
	// TestTokenAboveTheBound checks it.
	rows = slices.DeleteFunc(rows, func(n int) bool { return n == 40 })
	for _, n := range rows {
		if !regexp.MustCompile(`(?m)^=== .*\bO` + strconv.Itoa(n) + `\b`).MatchString(all.String()) {
			t.Errorf("no request for row O%d", n)
		}
	}
}
