package wsdl

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/tabletest"
)

// The tables of design 7.1: every directory below testdata/check holds a
// document and a requests.txt in the format that internal/tabletest reads.
// A line "load <file>" loads a document; the requests after it run against
// it. The title names the row of design section 5. A request runs for SOAP
// 1.1 and 1.2 unless its title holds "[11]" or "[12]". A mark in the title
// sets a switch of rules, such as "[rules.targetAction: allow]" or
// "[rules.wsdlRequests: reject]"; a request without one runs with the
// defaults.
//
// The expected verdict is "pass", or a code, its status and the detail of
// the answer ("-" for none), each followed by "@ <operation>" if the check
// names one.

// tableRequest is one request of a requests.txt for one version.
type tableRequest struct {
	title, want string
	line        int
	opts        Options
	req         Request
}

// mark is a mark of a title: a version, or a switch with its value.
var mark = regexp.MustCompile(`^(?:(11|12)|rules\.([A-Za-z]+): ([a-z]+))$`)

// tableSwitches gives, for each switch of rules (spec 010, rules), the
// value other than its default and the field of Options that this value
// sets.
var tableSwitches = map[string]struct {
	other string
	set   func(*Options)
}{
	"charsetMissing":  {"allow", func(o *Options) { o.AllowCharsetMissing = true }},
	"encryptedHeader": {"allow", func(o *Options) { o.AllowEncryptedHeader = true }},
	"schemaLocation":  {"allow", func(o *Options) { o.AllowSchemaLocation = true }},
	"targetAction":    {"allow", func(o *Options) { o.AllowTargetAction = true }},
	"wsdlRequests":    {"reject", func(o *Options) { o.RejectWSDLRequests = true }},
}

// otherSwitches sets every switch to the value other than its default.
var otherSwitches = Options{AllowCharsetMissing: true, AllowEncryptedHeader: true, AllowSchemaLocation: true, AllowTargetAction: true, RejectWSDLRequests: true}

// titleMarks reads the marks of a title: the versions it runs for and the
// switches it sets, by name. It fails on a mark it does not know.
func titleMarks(t testing.TB, where, title string) (versions []int, opts Options, rules map[string]string) {
	t.Helper()
	versions, rules = []int{11, 12}, map[string]string{}
	for _, text := range tabletest.Marks(title) {
		m := mark.FindStringSubmatch(text)
		switch {
		case m == nil:
			t.Fatalf("%s: the mark %q", where, "["+text+"]")
		case m[1] != "":
			n, _ := strconv.Atoi(m[1])
			versions = []int{n}
		default:
			sw, known := tableSwitches[m[2]]
			if !known || m[3] != "allow" && m[3] != "reject" || rules[m[2]] != "" {
				t.Fatalf("%s: the mark %q", where, "["+text+"]")
			}
			rules[m[2]] = m[3]
			if m[3] == sw.other {
				sw.set(&opts)
			}
		}
	}
	return versions, opts, rules
}

// readRequests parses a requests.txt into documents and their requests,
// one for each version that a row runs for.
func readRequests(t testing.TB, path string) (loads []string, byLoad map[string][]tableRequest) {
	t.Helper()
	byLoad = map[string][]tableRequest{}
	for _, l := range tabletest.Read(t, path) {
		if l.Refuse {
			t.Fatalf("%s:%d: refuse %s", path, l.Line, l.Name)
		}
		loads = append(loads, l.Name)
		for _, row := range l.Rows {
			versions, opts, _ := titleMarks(t, fmt.Sprintf("%s:%d", path, row.Line), row.Title)
			for _, v := range versions {
				r := tableRequest{title: fmt.Sprintf("%s (SOAP %d)", row.Title, v), want: row.Want, line: row.Line, opts: opts}
				req := row.Request(t, tabletest.Version(v))
				r.req = Request{Method: req.Method, Path: req.Target, Body: req.Body}
				for _, h := range req.Headers {
					r.req.Headers = append(r.req.Headers, Header{Name: h.Name, Value: h.Value})
				}
				byLoad[l.Name] = append(byLoad[l.Name], r)
			}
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
	c := d.Checker(r.opts)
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

// TestTablesCoverTheSwitches checks criterion 25 for the tables: each
// switch of rules has a row with allow and a row with reject for the same
// request, each with this one mark, whose verdicts differ, in SOAP 1.1 and
// 1.2.
func TestTablesCoverTheSwitches(t *testing.T) {
	var all []tableRequest
	paths, _ := filepath.Glob("testdata/check/*/requests.txt")
	for _, p := range paths {
		_, byLoad := readRequests(t, p)
		for _, rs := range byLoad {
			all = append(all, rs...)
		}
	}
	for name := range tableSwitches {
		for _, v := range []string{"(SOAP 11)", "(SOAP 12)"} {
			found := false
			for _, a := range all {
				for _, b := range all {
					found = found || strings.HasSuffix(a.title, v) && strings.HasSuffix(b.title, v) &&
						strings.Contains(a.title, "[rules."+name+": allow]") && strings.Contains(b.title, "[rules."+name+": reject]") &&
						len(tabletest.Marks(a.title)) == 1 && len(tabletest.Marks(b.title)) == 1 &&
						reflect.DeepEqual(a.req, b.req) && a.want != b.want
				}
			}
			if !found {
				t.Errorf("no request with both values of rules.%s %s", name, v)
			}
		}
	}
}

// TestTablesCoverTheFixedRules checks criterion 27 for the tables: each
// WSDL rule of the table Without a switch in spec 010, rules, has a row
// whose detail names it, in SOAP 1.1 and 1.2, and each rule that an MTOM
// message can break has one in the table of MTOM. afterBody stands only
// in SOAP 1.1, whose grammar alone allows an element after Body.
func TestTablesCoverTheFixedRules(t *testing.T) {
	var all, mtom []tableRequest
	paths, _ := filepath.Glob("testdata/check/*/requests.txt")
	for _, p := range paths {
		_, byLoad := readRequests(t, p)
		for _, rs := range byLoad {
			all = append(all, rs...)
			if filepath.Base(filepath.Dir(p)) == "mtom" {
				mtom = append(mtom, rs...)
			}
		}
	}
	// ruleOf is the rule of an expected verdict, "" for a pass or a
	// verdict without a detail.
	ruleOf := func(want string) string {
		want, _, _ = strings.Cut(want, " @ ")
		if i := strings.LastIndex(want, ": "); i >= 0 {
			return want[i+2:]
		}
		return ""
	}
	rules := []string{
		ruleActionInValue, ruleAfterBody, ruleBoundaryCase, ruleBoundaryInValue, ruleCharsetCase, ruleCharsetInValue,
		ruleEncoded, "processingInstruction", ruleRepeatedAction, ruleRepeatedParameter, ruleRestType, ruleSingleWSDL,
		ruleUnknownParameter, "unreferenced", ruleWSDLBody,
	}
	for _, table := range []struct {
		name string
		rows []tableRequest
	}{{"", all}, {"mtom", mtom}} {
		for _, rule := range rules {
			// A request for the WSDL carries no message.
			if table.name == "mtom" && (rule == ruleWSDLBody || rule == ruleSingleWSDL) {
				continue
			}
			for _, v := range []string{"(SOAP 11)", "(SOAP 12)"} {
				found := false
				for _, r := range table.rows {
					found = found || strings.HasSuffix(r.title, v) && ruleOf(r.want) == rule
				}
				if found != (rule != ruleAfterBody || v == "(SOAP 11)") {
					t.Errorf("rows %s with the rule %s %s: %v", table.name, rule, v, found)
				}
			}
		}
	}
}
