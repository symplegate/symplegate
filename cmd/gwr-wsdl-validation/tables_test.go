package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
)

// The tables of internal/wsdl: every directory below tables holds a document
// and a requests.txt, whose format check_test.go of internal/wsdl
// describes. The service runs them again, so that every row of design
// section 5 is answered through the library for SOAP 1.1 and 1.2 as the
// package answers it (criteria 6 to 10 and 19).
const tables = "../../internal/wsdl/testdata/check"

// The envelope namespaces, as in the tables.
const (
	nsEnvelope11 = "http://schemas.xmlsoap.org/soap/envelope/"
	nsEnvelope12 = "http://www.w3.org/2003/05/soap-envelope"
)

// tableRequest is one request of a requests.txt for one version. rules
// holds the switches that the marks of its title set, as a JSON object.
type tableRequest struct {
	title, want string
	line        int
	rules       string
	method      string
	path        string
	headers     []extproc.Header
	body        []byte
}

var (
	macro = regexp.MustCompile(`\$\{(\d+)\*([^${}]*)\}|\$\{hex:([0-9A-Fa-f]*)\}`)
	// mark is a mark of a title: a version, or a switch with its value.
	mark = regexp.MustCompile(`\[(?:(11|12)|rules\.([A-Za-z]+): (allow|reject)|[^\]]*)\]`)
)

// marks reads the marks of a title: the versions it runs for and the
// switches it sets, as a JSON object. It fails on a mark it does not know;
// configure refuses an unknown switch.
func marks(t testing.TB, where, title string) (versions []int, rules string) {
	t.Helper()
	versions = []int{11, 12}
	set := map[string]string{}
	for _, m := range mark.FindAllStringSubmatch(title, -1) {
		switch {
		case m[1] != "":
			n, _ := strconv.Atoi(m[1])
			versions = []int{n}
		case m[2] != "" && set[m[2]] == "":
			set[m[2]] = m[3]
		default:
			t.Fatalf("%s: the mark %q", where, m[0])
		}
	}
	b, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return versions, string(b)
}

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
			if strings.HasPrefix(m, "${hex:") {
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

// readRequests parses a requests.txt into documents and their requests. It
// fails on any line it does not know, so that a change of the format shows
// up here.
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
		var headers []extproc.Header
		for i++; lines[i] != ""; i++ {
			name, value, ok := strings.Cut(lines[i], ":")
			if !ok {
				t.Fatalf("%s:%d: a header without a colon", path, i+1)
			}
			headers = append(headers, extproc.Header{Name: strings.ToLower(name), Value: strings.TrimLeft(value, " ")})
		}
		var body []string
		for i++; !strings.HasPrefix(lines[i], "--- "); i++ {
			body = append(body, lines[i])
		}
		want := strings.TrimPrefix(lines[i], "--- ")
		versions, rules := marks(t, fmt.Sprintf("%s:%d", path, start), title)
		for _, v := range versions {
			r := tableRequest{
				title: fmt.Sprintf("%s (SOAP %d)", title, v), want: want, line: start, rules: rules,
				method: method, path: expand(t, target, v),
			}
			for _, h := range headers {
				r.headers = append(r.headers, extproc.Header{Name: h.Name, Value: expand(t, h.Value, v)})
			}
			if len(body) > 0 {
				r.body = []byte(expand(t, strings.Join(body, sep), v))
			}
			byLoad[load] = append(byLoad[load], r)
		}
	}
	return loads, byLoad
}
