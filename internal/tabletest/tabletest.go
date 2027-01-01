// Package tabletest reads the request tables of spec 010 (plan, Testing):
// the requests.txt files below testdata/oas and internal/wsdl/testdata/check.
// The unit tests of the validators and the end-to-end tests read them through
// this package, so that one row means the same request everywhere.
//
// A table holds lines "load <name>" and "refuse <name>", each followed by the
// rows that run against that document. A row is
//
//	=== <title>
//	<method> <target>
//	<header>: <value>
//	...
//	(an empty line)
//	<body, any number of lines; none for a request without one>
//	--- <expected>
//
// A row without a body may leave out the empty line. The body lines are
// joined with "\n", or with "\r\n" after a line "lines crlf", until a line
// "lines lf". In the target, the headers and the body, ${n*text} repeats text
// n times, with %d replaced by the number of the repetition from 1,
// ${hex:...} stands for raw bytes and ${CRLF} for a CR and an LF. For SOAP,
// $NS stands for the envelope namespace of the version, $OTHERNS for the
// other one, $CT for the media type of the version and $OTHERCT for the
// other one. Lines that start with "#" are comments.
//
// The marks of a title, such as "[rules.alias: allow]" or "[11]", mean what
// the tests of each validator make of them.
package tabletest

import (
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The envelope namespaces of SOAP 1.1 and 1.2.
const (
	Envelope11 = "http://schemas.xmlsoap.org/soap/envelope/"
	Envelope12 = "http://www.w3.org/2003/05/soap-envelope"
)

// Version names what the macros of a row stand for: OpenAPI, or a version
// of SOAP.
type Version int

const (
	OpenAPI Version = 0
	SOAP11  Version = 11
	SOAP12  Version = 12
)

// Load is a line "load <name>" or "refuse <name>" and the rows after it.
type Load struct {
	Name   string
	Refuse bool
	Line   int
	Rows   []Row
}

// Row is one request of a table as it is written, before its macros are
// replaced.
type Row struct {
	Title  string
	Line   int // of the line "=== "
	Method string
	Target string
	// Headers have their names in lower case and their values without the
	// blanks after the colon.
	Headers []Header
	// Body holds the body lines joined, and HasBody whether there are any.
	Body    string
	HasBody bool
	// Want is the expected verdict, the text after "--- ".
	Want string
}

// Header is a header of a row.
type Header struct{ Name, Value string }

// Request is a row with its macros replaced for one version.
type Request struct {
	Method, Target string
	Headers        []Header
	Body           []byte // nil for a row without body lines
}

var (
	macro = regexp.MustCompile(`\$\{(\d+)\*([^${}]*)\}|\$\{hex:([0-9A-Fa-f]*)\}`)
	mark  = regexp.MustCompile(`\[([^\]]*)\]`)
)

// Read parses a table. It fails on any line that it does not know, and on a
// row that no line "load" comes before.
func Read(t testing.TB, path string) []*Load {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var loads []*Load
	lines := strings.Split(string(data), "\n")
	sep := "\n"
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		where := fmt.Sprintf("%s:%d", path, i+1)
		if name, ok := strings.CutPrefix(line, "load "); ok {
			loads = append(loads, &Load{Name: name, Line: i + 1})
			continue
		}
		if name, ok := strings.CutPrefix(line, "refuse "); ok {
			loads = append(loads, &Load{Name: name, Refuse: true, Line: i + 1})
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
		if len(loads) == 0 || loads[len(loads)-1].Refuse {
			t.Fatalf("%s: a request without a document that loads", where)
		}
		r := Row{Title: title, Line: i + 1}
		i++
		if i == len(lines) {
			t.Fatalf("%s: no request line", where)
		}
		if r.Method, r.Target, ok = strings.Cut(lines[i], " "); !ok {
			t.Fatalf("%s:%d: no request line", path, i+1)
		}
		for i++; i < len(lines) && lines[i] != "" && !strings.HasPrefix(lines[i], "--- "); i++ {
			name, value, ok := strings.Cut(lines[i], ":")
			if !ok {
				t.Fatalf("%s:%d: a header without a colon", path, i+1)
			}
			r.Headers = append(r.Headers, Header{Name: strings.ToLower(name), Value: strings.TrimLeft(value, " ")})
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
		r.Want = strings.TrimPrefix(lines[i], "--- ")
		r.Body, r.HasBody = strings.Join(body, sep), len(body) > 0
		l := loads[len(loads)-1]
		l.Rows = append(l.Rows, r)
	}
	return loads
}

// Request replaces the macros of a row for a version.
func (r Row) Request(t testing.TB, v Version) Request {
	t.Helper()
	out := Request{Method: r.Method, Target: Expand(t, r.Target, v)}
	for _, h := range r.Headers {
		out.Headers = append(out.Headers, Header{Name: h.Name, Value: Expand(t, h.Value, v)})
	}
	if r.HasBody {
		out.Body = []byte(Expand(t, r.Body, v))
	}
	return out
}

// Marks returns the text inside each pair of brackets of a title, in order.
func Marks(title string) []string {
	var out []string
	for _, m := range mark.FindAllStringSubmatch(title, -1) {
		out = append(out, m[1])
	}
	return out
}

// Expand replaces the macros of a text for a version: first those of SOAP
// and ${CRLF}, then the repetitions and raw bytes until none is left.
func Expand(t testing.TB, s string, v Version) string {
	t.Helper()
	switch v {
	case SOAP11:
		s = strings.NewReplacer("$OTHERNS", Envelope12, "$NS", Envelope11, "$OTHERCT", "application/soap+xml", "$CT", "text/xml").Replace(s)
	case SOAP12:
		s = strings.NewReplacer("$OTHERNS", Envelope11, "$NS", Envelope12, "$OTHERCT", "text/xml", "$CT", "application/soap+xml").Replace(s)
	}
	s = strings.ReplaceAll(s, "${CRLF}", "\r\n")
	for macro.MatchString(s) {
		s = macro.ReplaceAllStringFunc(s, func(m string) string {
			g := macro.FindStringSubmatch(m)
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
