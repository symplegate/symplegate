package tabletest

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// tables are the request tables of both validators.
func tables(t *testing.T) []string {
	t.Helper()
	oas, _ := filepath.Glob("../../testdata/oas/*/requests.txt")
	wsdl, _ := filepath.Glob("../wsdl/testdata/check/*/requests.txt")
	if len(oas) < 5 || len(wsdl) < 6 {
		t.Fatalf("tables: %v %v", oas, wsdl)
	}
	return append(oas, wsdl...)
}

// TestRead checks that each line "=== " of every table gives exactly one row,
// and that the titles of a table differ: the end-to-end tests name a row by
// its table and its title.
func TestRead(t *testing.T) {
	for _, path := range tables(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		for line := range strings.Lines(string(data)) {
			if strings.HasPrefix(line, "=== ") {
				want++
			}
		}
		got, titles := 0, map[string]int{}
		for _, l := range Read(t, path) {
			if l.Refuse && len(l.Rows) > 0 {
				t.Errorf("%s:%d: refuse %s has rows", path, l.Line, l.Name)
			}
			for _, r := range l.Rows {
				got++
				if r.Method == "" || r.Target == "" || r.Want == "" {
					t.Errorf("%s:%d: %+v", path, r.Line, r)
				}
				if at, ok := titles[r.Title]; ok {
					t.Errorf("%s:%d: the title of line %d", path, r.Line, at)
				}
				titles[r.Title] = r.Line
			}
		}
		if got != want {
			t.Errorf("%s: %d rows, want %d", path, got, want)
		}
	}
}

// TestRow reads every part of a row: a header up to "--- ", a body up to
// "--- " in both line ends, and the marks of the title.
func TestRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.txt")
	text := "# a comment\nload a\n=== one [rules.alias: allow] [11]\nGET /x?${3*a}\nX-A:  ${2*b%d}\n--- pass\n" +
		"lines crlf\n=== two\nPOST /y\ncontent-type: $CT\n\n<e xmlns=\"$NS\"/>\n${hex:00ff}${CRLF}\n--- code 400 - @ op\nlines lf\nrefuse b\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	loads := Read(t, path)
	if len(loads) != 2 || loads[0].Name != "a" || loads[0].Line != 2 || !loads[1].Refuse || loads[1].Name != "b" || len(loads[0].Rows) != 2 {
		t.Fatalf("loads = %+v", loads)
	}
	one, two := loads[0].Rows[0], loads[0].Rows[1]
	if got := Marks(one.Title); !reflect.DeepEqual(got, []string{"rules.alias: allow", "11"}) {
		t.Errorf("marks = %q", got)
	}
	if got := one.Request(t, OpenAPI); !reflect.DeepEqual(got, Request{Method: "GET", Target: "/x?aaa", Headers: []Header{{"x-a", "b1b2"}}}) || one.Line != 3 || one.Want != "pass" {
		t.Errorf("one = %+v, %+v", one, got)
	}
	want := Request{Method: "POST", Target: "/y", Headers: []Header{{"content-type", "application/soap+xml"}},
		Body: []byte("<e xmlns=\"" + Envelope12 + "\"/>\r\n\x00\xff\r\n")}
	if got := two.Request(t, SOAP12); !reflect.DeepEqual(got, want) || two.Want != "code 400 - @ op" {
		t.Errorf("two = %+v, want %+v", got, want)
	}
	if got := Expand(t, "$OTHERNS $OTHERCT", SOAP11); got != Envelope12+" application/soap+xml" {
		t.Errorf("SOAP 1.1: %q", got)
	}
	if got := Expand(t, "$NS", OpenAPI); got != "$NS" {
		t.Errorf("OpenAPI: %q", got)
	}
}
