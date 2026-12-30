package mimeparts

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"slices"
	"strings"
	"testing"
)

// split runs Split and collects the parts.
func split(body []byte, boundary string, outside Outside) ([]Part, *Fault) {
	var parts []Part
	f := Split(body, boundary, outside, func(p Part) { parts = append(parts, p) })
	return parts, f
}

// outcome is the result of Split as a string: the data of the parts, or the
// rule and the number of the part of the fault.
func outcome(body []byte, boundary string, outside Outside) string {
	parts, f := split(body, boundary, outside)
	if f != nil {
		return fault(f.Rule, f.Part)
	}
	data := []string{}
	for _, p := range parts {
		data = append(data, string(p.Bytes(body)))
	}
	return accepted(data...)
}

func accepted(data ...string) string { return fmt.Sprintf("%q", data) }

func fault(r Rule, part int) string { return fmt.Sprintf("%v %d", r, part) }

// lines joins lines with CRLF.
func lines(ls ...string) []byte { return []byte(strings.Join(ls, "\r\n")) }

// TestSplit: the grammar of Split, with only CRLF and with white space
// outside the parts. Every case but those outside the parts gives the same
// outcome in both.
func TestSplit(t *testing.T) {
	header16 := "X: " + strings.Repeat("a", MaxHeaderBytes-len("X: \r\n\r\n"))
	cases := []struct {
		name string
		body []byte
		want string // with OnlyCRLF
		ws   string // with WhiteSpace, if it differs
	}{
		{"one part", lines("--b", "A: 1", "", "data", "--b--"), accepted("data"), ""},
		{"two parts and CRLFs around", lines("", "", "--b", "", "x", "--b", "A: 1", "B:2", "", "y\r\nz", "--b--", "", ""), accepted("x", "y\r\nz"), ""},
		{"empty data", lines("--b", "A: 1", "", "", "--b--"), accepted(""), ""},
		{"data that ends with CR or LF", lines("--b", "", "x\r", "--b", "", "y\n", "--b", "", "\r\n", "--b--"), accepted("x\r", "y\n", "\r\n"), ""},
		{"the delimiter's dashes in the data", lines("--b", "", "--\r\n-- b\r\n--c", "--b--"), accepted("--\r\n-- b\r\n--c"), ""},
		{"no parts", []byte("--b--"), accepted(), ""},
		{"no parts after CRLFs", lines("", "--b--", ""), accepted(), ""},
		{"a header block of 16 KiB", lines("--b", header16, "", "x", "--b--"), accepted("x"), ""},
		{"a header block of 16 KiB and a byte", lines("--b", header16+"a", "", "x", "--b--"), fault(HeaderSize, 1), ""},
		{"a header block without end above 16 KiB", lines("--b", header16+"aaaaa"), fault(HeaderSize, 1), ""},
		{"a header block without end", lines("--b", "A: 1"), fault(Syntax, 1), ""},
		{"a header block of 16 KiB in the second part", lines("--b", "", "x", "--b", header16+"a", "", "y", "--b--"), fault(HeaderSize, 2), ""},
		{"content in the preamble", lines("x", "--b", "", "x", "--b--"), fault(Syntax, 0), ""},
		{"a space before the first delimiter", lines(" --b", "", "x", "--b--"), fault(Syntax, 0), ""},
		{"a space on the line of the first delimiter", lines("", " --b", "", "x", "--b--"), fault(Syntax, 0), ""},
		{"an empty body", nil, fault(Syntax, 0), ""},
		{"white space alone", []byte(" \r\n"), fault(Syntax, 0), ""},
		{"a bare CR", []byte("\r--b\r\n\r\nx\r\n--b--"), fault(Syntax, 0), ""},
		{"a bare LF in the preamble", []byte(" \n--b\r\n\r\nx\r\n--b--"), fault(Syntax, 0), ""},
		{"a bare CR in the preamble", []byte(" \r--b\r\n\r\nx\r\n--b--"), fault(Syntax, 0), ""},
		{"a vertical tab in the preamble", []byte("\v\r\n--b\r\n\r\nx\r\n--b--"), fault(Syntax, 0), ""},
		{"lines of white space before the first delimiter", lines(" \t", "", "  ", "--b", "", "x", "--b--"), fault(Syntax, 0), accepted("x")},
		{"a bare LF after the delimiter", []byte("--b\n\r\nx\r\n--b--"), fault(Syntax, 1), ""},
		{"a bare LF in the headers", []byte("--b\r\nA: 1\nB: 2\r\n\r\nx\r\n--b--"), fault(Syntax, 1), ""},
		{"a bare CR in the headers", []byte("--b\r\nA: 1\rB: 2\r\n\r\nx\r\n--b--"), fault(Syntax, 1), ""},
		{"a bare LF ends the headers", []byte("--b\r\nA: 1\r\n\nx\r\n--b--"), fault(Syntax, 1), ""},
		{"a bare LF before a delimiter", []byte("--b\r\n\r\nx\n--b--"), fault(Syntax, 1), ""},
		{"the delimiter right after the headers", []byte("--b\r\nA: 1\r\n\r\n--b--"), fault(Syntax, 1), ""},
		{"two CRs before a delimiter", []byte("--b\r\n\r\nx\r\r--b--"), fault(Syntax, 1), ""},
		{"padding after the first delimiter", lines("--b ", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a tab after a delimiter", lines("--b", "", "x", "--b\t", "", "y", "--b--"), fault(Syntax, 2), ""},
		{"padding after the last delimiter", lines("--b", "", "x", "--b-- "), fault(Syntax, 0), accepted("x")},
		{"white space after the closing delimiter", lines("--b", "", "x", "--b-- \t", " ", "\t", ""), fault(Syntax, 0), accepted("x")},
		{"content in the epilogue", lines("--b", "", "x", "--b--", "", "x"), fault(Syntax, 0), ""},
		{"content after white space in the epilogue", lines("--b", "", "x", "--b-- ", " x"), fault(Syntax, 0), ""},
		{"a second form after the closing delimiter", lines("--b", "", "x", "--b--", "--b", "", "y", "--b--"), fault(Syntax, 0), ""},
		{"a CR alone in the epilogue", []byte("--b\r\n\r\nx\r\n--b--\r"), fault(Syntax, 0), ""},
		{"a bare LF in the epilogue", []byte("--b\r\n\r\nx\r\n--b-- \n"), fault(Syntax, 0), ""},
		{"a bare CR after white space in the epilogue", []byte("--b\r\n\r\nx\r\n--b--\t\r"), fault(Syntax, 0), ""},
		{"a folded header", lines("--b", "A: 1", " 2", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a folded header with a tab", lines("--b", "A: 1", "\t2", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a header without colon", lines("--b", "A", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a header without name", lines("--b", ": 1", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a space in the name", lines("--b", "A B: 1", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a space before the colon", lines("--b", "A : 1", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"a byte above ASCII in the name", lines("--b", "Ä: 1", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"every token character in the name", lines("--b", "!#$%&'*+-.^_`|~09azAZ: 1", "", "x", "--b--"), accepted("x"), ""},
		{"a tab, a space and bytes above ASCII in the value", lines("--b", "A:\t1 é", "", "x", "--b--"), accepted("x"), ""},
		{"a control character in the value", lines("--b", "A: 1\x002", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"DEL in the value", lines("--b", "A: 1\x7f", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"the delimiter in a header", lines("--b", "A: --b", "", "x", "--b--"), fault(Syntax, 1), ""},
		{"the delimiter in the data", lines("--b", "", "x--b", "--b--"), fault(Syntax, 1), ""},
		{"the delimiter in later data", lines("--b", "", "x", "--b", "", "y --b z", "--b--"), fault(Syntax, 2), ""},
		{"a longer boundary in the data", lines("--b", "", "x", "--bb", "--b--"), fault(Syntax, 2), ""},
		{"a delimiter with one dash after it", lines("--b", "", "x", "--b-"), fault(Syntax, 2), ""},
		{"no closing delimiter", lines("--b", "", "x"), fault(Syntax, 1), ""},
		{"no closing delimiter after a part", lines("--b", "", "x", "--b"), fault(Syntax, 2), ""},
	}
	for _, c := range cases {
		for _, o := range []Outside{OnlyCRLF, WhiteSpace} {
			want := c.want
			if o == WhiteSpace && c.ws != "" {
				want = c.ws
			}
			before := bytes.Clone(c.body)
			if got := outcome(c.body, "b", o); got != want {
				t.Errorf("%s (%v): got %s, want %s", c.name, o, got, want)
			}
			if !bytes.Equal(before, c.body) {
				t.Errorf("%s (%v): the body changed", c.name, o)
			}
		}
	}
}

func (o Outside) String() string { return [...]string{"OnlyCRLF", "WhiteSpace"}[o] }

// TestSplitCount: 100 parts pass, the 101st is Parts before its headers are
// read, and names no part.
func TestSplitCount(t *testing.T) {
	body := func(n int, tail string) []byte {
		return []byte(strings.Repeat("--b\r\n\r\nx\r\n", n) + tail)
	}
	for _, o := range []Outside{OnlyCRLF, WhiteSpace} {
		if parts, f := split(body(MaxParts, "--b--"), "b", o); f != nil || len(parts) != MaxParts {
			t.Errorf("%v: 100 parts: %d %+v", o, len(parts), f)
		}
		if _, f := split(body(MaxParts, "--b\r\nA\r\n"), "b", o); f == nil || *f != (Fault{Rule: Parts}) {
			t.Errorf("%v: 101 parts: %+v", o, f)
		}
	}
}

// TestSplitBeforeFault: each gets every part that Split reads before its
// first fault, so that a caller can judge them (spec 010, Forms, multipart
// and text, Charsets by one list).
func TestSplitBeforeFault(t *testing.T) {
	body := lines("--b", "", "x", "--b", "", "y", "--b", "A", "", "z", "--b--")
	parts, f := split(body, "b", WhiteSpace)
	if f == nil || *f != (Fault{Rule: Syntax, Part: 3}) || len(parts) != 2 || string(parts[1].Bytes(body)) != "y" {
		t.Errorf("%+v %+v", f, parts)
	}
}

// TestSplitOffsets: a part's offsets frame its header block and its data,
// and both are views of the body that no append can write past.
func TestSplitOffsets(t *testing.T) {
	body := lines(" ", "--b", "A: 1", "", "xy", "--b", "", "", "--b--")
	parts, f := split(body, "b", WhiteSpace)
	if f != nil {
		t.Fatal(f)
	}
	want := []Part{{Start: 8, Data: 16, End: 18}, {Start: 25, Data: 27, End: 27}}
	if !slices.Equal(parts, want) {
		t.Fatalf("parts %+v, want %+v", parts, want)
	}
	for i, p := range parts {
		h, d := p.Headers(body), p.Bytes(body)
		if cap(h) != len(h) || cap(d) != len(d) {
			t.Errorf("part %d: capacities %d %d for %d %d", i+1, cap(h), cap(d), len(h), len(d))
		}
	}
	if h, d := parts[0].Headers(body), parts[0].Bytes(body); string(h) != "A: 1\r\n\r\n" || &h[0] != &body[8] || string(d) != "xy" || &d[0] != &body[16] {
		t.Errorf("part 1: headers %q, data %q", h, d)
	}
	if h := parts[1].Headers(body); string(h) != "\r\n" {
		t.Errorf("part 2: headers %q", h)
	}
}

func TestValidBoundary(t *testing.T) {
	for b, ok := range map[string]bool{
		"b": true, strings.Repeat("a", 70): true, strings.Repeat("a", 71): false, "": false,
		"a b": true, "a ": false, " a": true, "uuid:5f1a+id=1": true, "MIMEBoundary_0123'()+_,-./:=?": true, "----WebKitFormBoundary7MA4YWxkTrZu0gW": true,
		"a@b": false, `a"b`: false, "a;b": false, "a\tb": false, "aé": false, "a\x00": false,
	} {
		if ValidBoundary(b) != ok {
			t.Errorf("%q: %v", b, !ok)
		}
	}
}

// TestEachHeader: every line of a header block, the value without the
// spaces and tabs around it, up to the empty line that ends the block.
func TestEachHeader(t *testing.T) {
	collect := func(block string) []string {
		var got []string
		EachHeader([]byte(block), func(name, value []byte) { got = append(got, string(name)+"="+string(value)) })
		return got
	}
	for block, want := range map[string][]string{
		"content-id: <a>\r\nX-Other:1\r\nCONTENT-TYPE: \t text/plain \t\r\nA:\r\n\r\n": {"content-id=<a>", "X-Other=1", "CONTENT-TYPE=text/plain", "A="},
		"A: 1 : 2\r\n\r\n":         {"A=1 : 2"},
		"\r\n":                     nil,
		"A: 1\r\n\r\nB: 2\r\n\r\n": {"A=1"},
		"A: 1\r\nB\r\n:x\r\n\r\n":  {"A=1"}, // no block that Split accepts
		"A: 1\r\nB: 2":             {"A=1"},
		"":                         nil,
	} {
		if got := collect(block); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", block, got, want)
		}
	}
}

func TestRuleNames(t *testing.T) {
	for r, want := range map[Rule]string{Syntax: "syntax", Parts: "parts", HeaderSize: "headerSize", 0: "", 9: ""} {
		if r.String() != want {
			t.Errorf("%d: %q, want %q", r, r.String(), want)
		}
	}
}

// TestSplitAllocations: Split allocates nothing for a body it accepts, also
// with 100 parts of 16 KiB of headers each.
func TestSplitAllocations(t *testing.T) {
	boundary := strings.Repeat("b", MaxBoundary)
	header := "X: " + strings.Repeat("a", MaxHeaderBytes-len("X: \r\n\r\n")) + "\r\n\r\n"
	body := []byte(" \r\n" + strings.Repeat("--"+boundary+"\r\n"+header+"x\r\n", MaxParts) + "--" + boundary + "-- \r\n")
	for _, o := range []Outside{OnlyCRLF, WhiteSpace} {
		body := body
		if o == OnlyCRLF {
			body = body[3 : len(body)-3]
		}
		n := 0
		if f := Split(body, boundary, o, func(Part) { n++ }); f != nil || n != MaxParts {
			t.Fatalf("%v: %+v, %d parts", o, f, n)
		}
		if a := testing.AllocsPerRun(20, func() { Split(body, boundary, o, func(Part) {}) }); a != 0 {
			t.Errorf("%v: Split allocates %v times", o, a)
		}
	}
}

// FuzzSplit compares the splitter with mime/multipart (spec 010, plan,
// Testing), with only CRLF and with white space outside the parts: every
// body that Split accepts gives the same parts, data and headers through
// NextRawPart. mime/multipart may refuse one line of white space before the
// first delimiter or after the closing one that is longer than its buffer of
// 4 KiB; every other refusal of a body that Split accepts fails. The data
// alias the body, and nothing writes it. WhiteSpace accepts what OnlyCRLF
// accepts, with the same parts, and refuses another body only where OnlyCRLF
// finds a fault outside the parts.
func FuzzSplit(f *testing.F) {
	seeds := []struct {
		body       string
		boundary   string
		whiteSpace bool
	}{
		{"--b\r\n\r\n\r\n--b--", "b", false},
		{"--b\r\nA: 1\r\n\r\n--b--", "b", false},
		{"--b--\n--b\n\n", "b", false},
		{"--MIMEBoundary_7d1f\r\nContent-Type: application/xop+xml; charset=UTF-8; type=\"text/xml\"\r\nContent-ID: <root@x>\r\n\r\n<s:Envelope/>\r\n--MIMEBoundary_7d1f\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <p1@x>\r\n\r\nabc\r\n--MIMEBoundary_7d1f--\r\n", "MIMEBoundary_7d1f", false},
		{"\r\n--X\r\nContent-Disposition: form-data; name=\"qty\"\r\n\r\n2\r\n--X\r\nContent-Disposition: form-data; name=\"meta\"\r\nContent-Type: application/json\r\n\r\n{\"a\":1}\r\n--X\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\n\x89PNG\r\n\x1a\n\r\n--X--\r\n", "X", true},
		{" \t\r\n\r\n--b\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nx\r\n--b-- \t\r\n \r\n", "b", true},
		{" --b\r\n\r\nx\r\n--b\r\nA: 1\r\n\r\ny\r\n--b--", "b", true},
		{"--b\r\n\r\nx\r\n--b--\r\n--b\r\n\r\ny\r\n--b--", "b", true},
		{"--b \r\n\r\nx\r\n--b--", "b", true},
		{"--b\r\nContent-Disposition: form-data; name=\"a\"\n\nx\n--b--\n", "b", true},
		{"--a b\r\n\r\nx\r\n--a b--" + strings.Repeat(" ", 5000), "a b", true},
	}
	for _, s := range seeds {
		f.Add([]byte(s.body), s.boundary, s.whiteSpace)
	}
	f.Fuzz(func(t *testing.T, body []byte, boundary string, whiteSpace bool) {
		if !ValidBoundary(boundary) {
			return
		}
		before := bytes.Clone(body)
		strict, sf := split(body, boundary, OnlyCRLF)
		loose, lf := split(body, boundary, WhiteSpace)
		if !bytes.Equal(body, before) {
			t.Fatal("Split wrote the body")
		}
		switch {
		case sf == nil && (lf != nil || !slices.Equal(strict, loose)):
			t.Fatalf("OnlyCRLF accepts %+v, WhiteSpace %+v %+v", strict, loose, lf)
		case sf != nil && (lf == nil || *lf != *sf) && *sf != (Fault{Rule: Syntax}):
			t.Fatalf("OnlyCRLF %+v, WhiteSpace %+v", *sf, lf)
		}
		parts, refused := strict, sf
		if whiteSpace {
			parts, refused = loose, lf
		}
		if refused != nil {
			return
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		for i := 0; ; i++ {
			p, err := mr.NextRawPart()
			if err == io.EOF {
				if i != len(parts) {
					t.Fatalf("mime/multipart reads %d parts, Split %d", i, len(parts))
				}
				break
			}
			if err != nil {
				if whiteSpace && errors.Is(err, bufio.ErrBufferFull) {
					return // a long line outside the parts
				}
				t.Fatalf("part %d: Split accepts it, mime/multipart: %v", i+1, err)
			}
			if i >= len(parts) {
				t.Fatalf("mime/multipart reads more than %d parts", len(parts))
			}
			data, err := io.ReadAll(p)
			if err != nil {
				t.Fatalf("part %d: %v", i+1, err)
			}
			ours := parts[i].Bytes(body)
			if !bytes.Equal(data, ours) {
				t.Fatalf("part %d: data %q, Split %q", i+1, data, ours)
			}
			if len(ours) > 0 && (&ours[0] != &body[parts[i].Data] || cap(ours) != len(ours)) {
				t.Fatalf("part %d: the data do not alias the body", i+1)
			}
			header := textproto.MIMEHeader{}
			EachHeader(parts[i].Headers(body), func(name, value []byte) {
				header.Add(string(name), string(value))
			})
			if fmt.Sprint(header) != fmt.Sprint(p.Header) {
				t.Fatalf("part %d: headers %q, Split %q", i+1, p.Header, header)
			}
		}
	})
}
