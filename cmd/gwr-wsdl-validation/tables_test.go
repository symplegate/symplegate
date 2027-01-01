package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/tabletest"
)

// The tables of internal/wsdl: every directory below tables holds a document
// and a requests.txt, which internal/tabletest reads and check_test.go of
// internal/wsdl describes. The service runs them again, so that every row of
// design section 5 is answered through the library for SOAP 1.1 and 1.2 as
// the package answers it (criteria 6 to 10 and 19).
const tables = "../../internal/wsdl/testdata/check"

// The envelope namespaces, as in the tables.
const (
	nsEnvelope11 = tabletest.Envelope11
	nsEnvelope12 = tabletest.Envelope12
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

// mark is a mark of a title: a version, or a switch with its value.
var mark = regexp.MustCompile(`^(?:(11|12)|rules\.([A-Za-z]+): (allow|reject))$`)

// marks reads the marks of a title: the versions it runs for and the
// switches it sets, as a JSON object. It fails on a mark it does not know;
// configure refuses an unknown switch.
func marks(t testing.TB, where, title string) (versions []int, rules string) {
	t.Helper()
	versions = []int{11, 12}
	set := map[string]string{}
	for _, text := range tabletest.Marks(title) {
		m := mark.FindStringSubmatch(text)
		switch {
		case m != nil && m[1] != "":
			n, _ := strconv.Atoi(m[1])
			versions = []int{n}
		case m != nil && set[m[2]] == "":
			set[m[2]] = m[3]
		default:
			t.Fatalf("%s: the mark %q", where, "["+text+"]")
		}
	}
	b, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return versions, string(b)
}

// readRequests parses a requests.txt into documents and their requests, one
// for each version that a row runs for.
func readRequests(t testing.TB, path string) (loads []string, byLoad map[string][]tableRequest) {
	t.Helper()
	byLoad = map[string][]tableRequest{}
	for _, l := range tabletest.Read(t, path) {
		if l.Refuse {
			t.Fatalf("%s:%d: refuse %s", path, l.Line, l.Name)
		}
		loads = append(loads, l.Name)
		for _, row := range l.Rows {
			versions, rules := marks(t, fmt.Sprintf("%s:%d", path, row.Line), row.Title)
			for _, v := range versions {
				req := row.Request(t, tabletest.Version(v))
				r := tableRequest{
					title: fmt.Sprintf("%s (SOAP %d)", row.Title, v), want: row.Want, line: row.Line, rules: rules,
					method: req.Method, path: req.Target, body: req.Body,
				}
				for _, h := range req.Headers {
					r.headers = append(r.headers, extproc.Header{Name: h.Name, Value: h.Value})
				}
				byLoad[l.Name] = append(byLoad[l.Name], r)
			}
		}
	}
	return loads, byLoad
}
