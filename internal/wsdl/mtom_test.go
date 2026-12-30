package wsdl

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/textproto"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

// split runs splitParts and collects the parts.
func split(body []byte, boundary string) ([]mimePart, *Violation) {
	var parts []mimePart
	v := splitParts(body, boundary, func(p mimePart) { parts = append(parts, p) })
	return parts, v
}

// crlfLines joins lines with CRLF.
func crlfLines(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n")) }

func TestSplitParts(t *testing.T) {
	type want struct {
		data []string // the data of each part
		v    string   // the detail of the violation
	}
	header16 := "X: " + strings.Repeat("a", maxPartHeaderBytes-len("X: \r\n\r\n"))
	cases := []struct {
		name string
		body []byte
		want want
	}{
		{"one part", crlfLines("--b", "A: 1", "", "data", "--b--"), want{data: []string{"data"}}},
		{"two parts and CRLFs around", crlfLines("", "", "--b", "", "x", "--b", "A: 1", "B:2", "", "y\r\nz", "--b--", "", ""), want{data: []string{"x", "y\r\nz"}}},
		{"empty data", crlfLines("--b", "A: 1", "", "", "--b--"), want{data: []string{""}}},
		{"data that ends with CR or LF", crlfLines("--b", "", "x\r", "--b", "", "y\n", "--b", "", "\r\n", "--b--"), want{data: []string{"x\r", "y\n", "\r\n"}}},
		{"the delimiter's dashes in the data", crlfLines("--b", "", "--\r\n-- b\r\n--c", "--b--"), want{data: []string{"--\r\n-- b\r\n--c"}}},
		{"no parts", []byte("--b--"), want{}},
		{"no parts after CRLFs", crlfLines("", "--b--", ""), want{}},
		{"a header block of 16 KiB", crlfLines("--b", header16, "", "x", "--b--"), want{data: []string{"x"}}},
		{"a header block of 16 KiB and a byte", crlfLines("--b", header16+"a", "", "x", "--b--"), want{v: "part 1: headerSize"}},
		{"a header block without end above 16 KiB", crlfLines("--b", header16+"aaaaa"), want{v: "part 1: headerSize"}},
		{"a header block without end", crlfLines("--b", "A: 1"), want{v: "part 1: syntax"}},
		{"content in the preamble", crlfLines("x", "--b", "", "x", "--b--"), want{v: "part: syntax"}},
		{"a space before the first delimiter", crlfLines(" --b", "", "x", "--b--"), want{v: "part: syntax"}},
		{"an empty body", nil, want{v: "part: syntax"}},
		{"a bare CR", []byte("\r--b\r\n\r\nx\r\n--b--"), want{v: "part: syntax"}},
		{"a bare LF after the delimiter", []byte("--b\n\r\nx\r\n--b--"), want{v: "part 1: syntax"}},
		{"a bare LF in the headers", []byte("--b\r\nA: 1\nB: 2\r\n\r\nx\r\n--b--"), want{v: "part 1: syntax"}},
		{"a bare CR in the headers", []byte("--b\r\nA: 1\rB: 2\r\n\r\nx\r\n--b--"), want{v: "part 1: syntax"}},
		{"a bare LF ends the headers", []byte("--b\r\nA: 1\r\n\nx\r\n--b--"), want{v: "part 1: syntax"}},
		{"a bare LF before a delimiter", []byte("--b\r\n\r\nx\n--b--"), want{v: "part 1: syntax"}},
		{"the delimiter right after the headers", []byte("--b\r\nA: 1\r\n\r\n--b--"), want{v: "part 1: syntax"}},
		{"padding after the first delimiter", crlfLines("--b ", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a tab after a delimiter", crlfLines("--b", "", "x", "--b\t", "", "y", "--b--"), want{v: "part 2: syntax"}},
		{"padding after the last delimiter", crlfLines("--b", "", "x", "--b-- "), want{v: "part: syntax"}},
		{"content in the epilogue", crlfLines("--b", "", "x", "--b--", "", "x"), want{v: "part: syntax"}},
		{"a CR alone in the epilogue", []byte("--b\r\n\r\nx\r\n--b--\r"), want{v: "part: syntax"}},
		{"a folded header", crlfLines("--b", "A: 1", " 2", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a folded header with a tab", crlfLines("--b", "A: 1", "\t2", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a header without colon", crlfLines("--b", "A", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a header without name", crlfLines("--b", ": 1", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a space in the name", crlfLines("--b", "A B: 1", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"a control character in the value", crlfLines("--b", "A: 1\x002", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"DEL in the value", crlfLines("--b", "A: 1\x7f", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"the delimiter in a header", crlfLines("--b", "A: --b", "", "x", "--b--"), want{v: "part 1: syntax"}},
		{"the delimiter in the data", crlfLines("--b", "", "x--b", "--b--"), want{v: "part 1: syntax"}},
		{"the delimiter in later data", crlfLines("--b", "", "x", "--b", "", "y --b z", "--b--"), want{v: "part 2: syntax"}},
		{"a longer boundary in the data", crlfLines("--b", "", "x", "--bb", "--b--"), want{v: "part 2: syntax"}},
		{"a delimiter with one dash after it", crlfLines("--b", "", "x", "--b-"), want{v: "part 2: syntax"}},
		{"no closing delimiter", crlfLines("--b", "", "x"), want{v: "part 1: syntax"}},
		{"no closing delimiter after a part", crlfLines("--b", "", "x", "--b"), want{v: "part 2: syntax"}},
	}
	for _, c := range cases {
		before := bytes.Clone(c.body)
		parts, v := split(c.body, "b")
		got := want{}
		if v != nil {
			got.v = verdictOf("", v)
		}
		for _, p := range parts {
			got.data = append(got.data, string(p.bytes(c.body)))
		}
		w := c.want
		if w.v != "" {
			w.v = "attachment_invalid 400 " + w.v
			if strings.Contains(w.v, "headerSize") {
				w.v = strings.Replace(w.v, "attachment_invalid", "request_too_complex", 1)
			}
			got.data = nil
		}
		if got.v != w.v || !slices.Equal(got.data, w.data) {
			t.Errorf("%s: got %q %q, want %q %q", c.name, got.v, got.data, w.v, w.data)
		}
		if !bytes.Equal(before, c.body) {
			t.Errorf("%s: the body changed", c.name)
		}
	}
}

// TestSplitPartsCount: 100 parts pass, the 101st is request_too_complex
// before its headers are read.
func TestSplitPartsCount(t *testing.T) {
	body := func(n int, tail string) []byte {
		return []byte(strings.Repeat("--b\r\n\r\nx\r\n", n) + tail)
	}
	if parts, v := split(body(100, "--b--"), "b"); v != nil || len(parts) != 100 {
		t.Errorf("100 parts: %d %+v", len(parts), v)
	}
	if _, v := split(body(100, "--b\r\nA\r\n"), "b"); v == nil || *v != (Violation{Code: CodeTooComplex, Status: 400, In: InPart, Rule: "parts"}) {
		t.Errorf("101 parts: %+v", v)
	}
}

func TestValidBoundary(t *testing.T) {
	for b, ok := range map[string]bool{
		"b": true, strings.Repeat("a", 70): true, strings.Repeat("a", 71): false, "": false,
		"a b": true, "a ": false, " a": true, "uuid:5f1a+id=1": true, "MIMEBoundary_0123'()+_,-./:=?": true,
		"a@b": false, `a"b`: false, "a;b": false, "a\tb": false, "aé": false, "a\x00": false,
	} {
		if validBoundary(b) != ok {
			t.Errorf("%q: %v", b, !ok)
		}
	}
}

func TestContentIDs(t *testing.T) {
	for in, want := range map[string]string{
		"<a@b>": "a@b", " <a@b> ": "a@b", "a@b": "a@b", "<<a>>": "<a>", "<a": "<a", "<>": "", "": "",
		"<a> (c)": "<a> (c)",
	} {
		if got := string(contentID([]byte(in))); got != want {
			t.Errorf("contentID(%q) = %q, want %q", in, got, want)
		}
	}
	for id, ok := range map[string]bool{
		"a@b": true, "http://tempuri.org/1/639": true, "rootpart*1234@example.jaxws.sun.com": true,
		"0.urn:uuid:5f1a@apache.org": true, "!#$&'*+-./:=?@^_`{|}~": true,
		"": false, "a b": false, "a\tb": false, "a\x7fb": false, "aé": false,
		`a"b`: false, "a%41": false, "a(b)": false, "a,b": false, "a;b": false, "a<b": false, "a>b": false,
		"a[b]": false, `a\b`: false,
		"cid:x": false, "CID:x": false, "Cid:a@b": false, "cid:": false, "a.cid:x": true, "cidx": true, "cid": true,
	} {
		if validContentID([]byte(id)) != ok {
			t.Errorf("validContentID(%q): %v", id, !ok)
		}
	}
	for href, want := range map[string]string{
		"cid:a@b": "a@b", "CID:a@b": "a@b", "Cid:a%40b": "a@b", "cid:http%3A%2F%2Ftempuri.org%2F1": "http://tempuri.org/1",
		"cid:a+b": "a+b", "cid:%3Ca%3E": "<a>",
		"cid:": "", "cid:%zz": "", "cid:a%": "", "http://x/a": "", "cid": "", " cid:a": "", "mid:a": "",
	} {
		got, ok := cidOf(href)
		if got != want || ok != (want != "") {
			t.Errorf("cidOf(%q) = %q %v, want %q", href, got, ok, want)
		}
	}
}

// TestPartHeaders: the headers the package rules read, in any case, and
// how often each one occurs.
func TestPartHeaders(t *testing.T) {
	body := crlfLines("--b", "content-id: <a>", "X-Other: 1", "CONTENT-TYPE:  text/plain ", "Content-Transfer-Encoding:binary", "Content-ID: <b>", "", "x", "--b--")
	parts, v := split(body, "b")
	if v != nil || len(parts) != 1 {
		t.Fatal(v, parts)
	}
	p := parts[0]
	p.readHeaders(body)
	if p.ids != 2 || string(p.id) != "<b>" || p.contentTypes != 1 || string(p.contentType) != "text/plain" || p.encodings != 1 || string(p.encoding) != "binary" {
		t.Errorf("%+v", p)
	}
}

// FuzzSplit compares the splitter with mime/multipart (design 7.2): every
// body that splitParts accepts gives the same parts, data and headers
// through NextRawPart; the data alias the body, and nothing writes it.
func FuzzSplit(f *testing.F) {
	_, byLoad := readRequests(f, filepath.Join("testdata/check/mtom/requests.txt"))
	for _, r := range byLoad["svc.wsdl"] {
		for _, h := range r.req.Headers {
			if h.Name != "content-type" {
				continue
			}
			if m, ok := parseMediaType(h.Value); ok {
				if b, ok := m.param("boundary"); ok && len(r.req.Body) < 8192 {
					f.Add(r.req.Body, b.text())
				}
			}
		}
	}
	f.Add([]byte("--b\r\n\r\n\r\n--b--"), "b")
	f.Add([]byte("--b\r\nA: 1\r\n\r\n--b--"), "b")
	f.Add([]byte("--b--\n--b\n\n"), "b")
	f.Fuzz(func(t *testing.T, body []byte, boundary string) {
		if !validBoundary(boundary) {
			return
		}
		before := bytes.Clone(body)
		parts, v := split(body, boundary)
		if !bytes.Equal(body, before) {
			t.Fatal("splitParts wrote the body")
		}
		if v != nil {
			return
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		for i := 0; ; i++ {
			p, err := mr.NextRawPart()
			if err == io.EOF {
				if i != len(parts) {
					t.Fatalf("mime/multipart reads %d parts, splitParts %d", i, len(parts))
				}
				break
			}
			if err != nil {
				t.Fatalf("part %d: splitParts accepts it, mime/multipart: %v", i+1, err)
			}
			if i >= len(parts) {
				t.Fatalf("mime/multipart reads more than %d parts", len(parts))
			}
			data, err := io.ReadAll(p)
			if err != nil {
				t.Fatalf("part %d: %v", i+1, err)
			}
			ours := parts[i].bytes(body)
			if !bytes.Equal(data, ours) {
				t.Fatalf("part %d: data %q, splitParts %q", i+1, data, ours)
			}
			if len(ours) > 0 && (&ours[0] != &body[parts[i].data] || cap(ours) != len(ours)) {
				t.Fatalf("part %d: the data do not alias the body", i+1)
			}
			header := textproto.MIMEHeader{}
			eachHeader(body[parts[i].start:parts[i].data], func(name, value []byte) {
				header.Add(string(name), string(value))
			})
			if fmt.Sprint(header) != fmt.Sprint(p.Header) {
				t.Fatalf("part %d: headers %q, splitParts %q", i+1, p.Header, header)
			}
		}
	})
}

// mtomMessage is an MTOM request of a version for the mtom document, with
// the envelope as its root and the parts after it, named p1, p2, ...
func mtomMessage(v int, env string, parts ...[]byte) *Request {
	ct := "text/xml"
	if v == 12 {
		ct = "application/soap+xml"
	}
	var b bytes.Buffer
	b.WriteString("--" + mtomBoundary + "\r\nContent-Type: application/xop+xml; charset=UTF-8; type=\"" + ct + "\"\r\nContent-ID: <root@x>\r\n\r\n" + env)
	for i, p := range parts {
		fmt.Fprintf(&b, "\r\n--%s\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <p%d@x>\r\n\r\n", mtomBoundary, i+1)
		b.Write(p)
	}
	b.WriteString("\r\n--" + mtomBoundary + "--\r\n")
	return &Request{Method: "POST", Path: "/up", Headers: []Header{
		{"content-type", `multipart/related; type="application/xop+xml"; boundary="` + mtomBoundary + `"; start="<root@x>"; start-info="` + ct + `"`},
		{"soapaction", `"urn:up/upload"`},
	}, Body: b.Bytes()}
}

const mtomBoundary = "MIMEBoundary_7d1f0c9e3b2a"

// uploadEnvelope is an upload of the mtom document with the given children
// after its name.
func uploadEnvelope(v int, children string) string {
	return soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:xop="http://www.w3.org/2004/08/xop/include"`, "", `<t:upload><t:name>a</t:name>`+children+`</t:upload>`)
}

// soapEnvelopeNS is soapEnvelope with other declarations.
func soapEnvelopeNS(v int, decls, header, body string) string {
	ns := nsEnvelope11
	if v == 12 {
		ns = nsEnvelope12
	}
	h := ""
	if header != "" {
		h = "<s:Header>" + header + "</s:Header>"
	}
	return `<s:Envelope xmlns:s="` + ns + `" ` + decls + `>` + h + "<s:Body>" + body + "</s:Body></s:Envelope>"
}

func include(n int) string { return fmt.Sprintf(`<xop:Include href="cid:p%d@x"/>`, n) }

// randomPart returns n random bytes without the boundary in them.
func randomPart(rng *rand.Rand, n int) []byte {
	for {
		p := make([]byte, n)
		for i := range p {
			p[i] = byte(rng.Uint32())
		}
		if !bytes.Contains(p, []byte(mtomBoundary)) {
			return p
		}
	}
}

// TestInlineAgainstMTOM sends the same content inline and as MTOM (design
// 7.2): the verdicts and operations are the same, for 9, 10 and 11 bytes
// around maxLength 10 and random sizes, in every element type of the
// document, and with several attachments.
func TestInlineAgainstMTOM(t *testing.T) {
	d := checkDocument(t, "mtom", "svc.wsdl")
	rng := rand.New(rand.NewPCG(7, 8))
	sizes := []int{0, 1, 2, 3, 4, 9, 10, 11, 12, 100}
	for range 6 {
		sizes = append(sizes, rng.IntN(200_000))
	}
	run := func(r *Request) string {
		c := d.Checker(Options{})
		if _, v := c.Cost(r); v != nil {
			return verdictOf("", v)
		}
		op, v, err := c.Check(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return verdictOf(op, v)
	}
	verdicts := map[string]int{}
	for _, v := range []int{11, 12} {
		for _, size := range sizes {
			for _, element := range []string{"data", "blob", "note", "count"} {
				part := randomPart(rng, size)
				open, end := "<t:"+element+">", "</t:"+element+">"
				inline := soapRequest(v, uploadEnvelope(v, open+base64.StdEncoding.EncodeToString(part)+end))
				inline.Headers = append(inline.Headers, Header{"soapaction", `"urn:up/upload"`})
				mtom := mtomMessage(v, uploadEnvelope(v, open+include(1)+end), part)
				a, b := run(inline), run(mtom)
				if a != b {
					t.Errorf("SOAP %d, %d bytes in %s: inline %s, MTOM %s", v, size, element, a, b)
				}
				verdicts[a]++
				if element == "data" && (size == 10 || size == 11) {
					want := map[int]string{10: "pass @ Uploads/upload", 11: "request_invalid 400 /Envelope/Body/upload/data: facet @ Uploads/upload"}[size]
					if b != want {
						t.Errorf("SOAP %d, %d bytes for maxLength 10: %s", v, size, b)
					}
				}
			}
		}
		// Several attachments in one message.
		var parts [][]byte
		children, inline := "", ""
		for i := range 5 {
			p := randomPart(rng, rng.IntN(50_000))
			parts = append(parts, p)
			children += "<t:blob>" + include(i+1) + "</t:blob>"
			inline += "<t:blob>" + base64.StdEncoding.EncodeToString(p) + "</t:blob>"
		}
		r := soapRequest(v, uploadEnvelope(v, inline))
		r.Headers = append(r.Headers, Header{"soapaction", `"urn:up/upload"`})
		if a, b := run(r), run(mtomMessage(v, uploadEnvelope(v, children), parts...)); a != b || a != "pass @ Uploads/upload" {
			t.Errorf("SOAP %d, five attachments: inline %s, MTOM %s", v, a, b)
		}
	}
	if len(verdicts) < 3 {
		t.Errorf("the sizes give too few verdicts: %v", verdicts)
	}
}

// TestMTOMBound: Cost reserves 5 bytes per byte of all attachments or of
// the longest token of the envelope, whichever is more; pass 2 reads the
// envelope with the base64 text of each part in place of its Include, its
// length exact, and the longest token is the longest base64 text (design
// 4.3 and 4.5).
func TestMTOMBound(t *testing.T) {
	real := checkDocument(t, "mtom", "svc.wsdl")
	rec := &recorder{inner: real.schemas}
	d := *real
	d.schemas = rec
	rng := rand.New(rand.NewPCG(1, 2))
	for _, v := range []int{11, 12} {
		for _, sizes := range [][]int{{3}, {200_000}, {10, 300_000, 70_000}, {0, 0}} {
			var parts [][]byte
			children, inline := "", ""
			longest, sum := int64(0), int64(0)
			for i, n := range sizes {
				p := randomPart(rng, n)
				parts = append(parts, p)
				children += "<t:blob>" + include(i+1) + "</t:blob>"
				inline += "<t:blob>" + base64.StdEncoding.EncodeToString(p) + "</t:blob>"
				longest = max(longest, int64(base64.StdEncoding.EncodedLen(n)))
				sum += int64(n)
			}
			env := uploadEnvelope(v, children)
			r := mtomMessage(v, env, parts...)
			c := d.Checker(Options{})
			cost, cv := c.Cost(r)
			op, viol, err := c.Check(context.Background(), r)
			if cv != nil || viol != nil || err != nil || op != "Uploads/upload" {
				t.Fatalf("SOAP %d %v: %+v %+v %v", v, sizes, cv, viol, err)
			}
			if want := checkBase + longFactor*max(textBound([]byte(env)).longestToken, sum); cost != want {
				t.Errorf("SOAP %d %v: Cost %d, want %d", v, sizes, cost, want)
			}
			lim := rec.limits[len(rec.limits)-1]
			if want := uploadEnvelope(v, inline); string(rec.stream) != want {
				t.Errorf("SOAP %d %v: pass 2 reads another envelope than the inline one", v, sizes)
			}
			if lim.StreamBytes != int64(len(rec.stream)) {
				t.Errorf("SOAP %d %v: stream bytes %d, the stream has %d", v, sizes, lim.StreamBytes, len(rec.stream))
			}
			if want := max(longest, textBound([]byte(env)).longestToken); lim.LongestToken != want {
				t.Errorf("SOAP %d %v: longest token %d, want %d", v, sizes, lim.LongestToken, want)
			}
			if lim.IdentityEntries != noIdentityEntries {
				t.Errorf("SOAP %d %v: %d identity entries", v, sizes, lim.IdentityEntries)
			}
		}
	}
}

// slowReader hands pass 2 the stream through a reader of iotest.
type slowReader struct {
	inner Schemas
	wrap  func(io.Reader) io.Reader
}

func (s slowReader) Validate(ctx context.Context, in io.Reader, lim Limits) (*SchemaError, error) {
	return s.inner.Validate(ctx, s.wrap(in), lim)
}

// TestMTOMByteByByte is criterion 8 at unit level: pass 2 reads the
// stream with the attachment one byte at a time, or half a read at a time,
// and still passes 10 bytes for maxLength 10 and refuses 11.
func TestMTOMByteByByte(t *testing.T) {
	real := checkDocument(t, "mtom", "svc.wsdl")
	for _, wrap := range []func(io.Reader) io.Reader{iotest.OneByteReader, iotest.HalfReader} {
		d := *real
		d.schemas = slowReader{real.schemas, wrap}
		for _, v := range []int{11, 12} {
			for size, want := range map[int]string{
				10: "pass @ Uploads/upload",
				11: "request_invalid 400 /Envelope/Body/upload/data: facet @ Uploads/upload",
				7:  "pass @ Uploads/upload",
			} {
				r := mtomMessage(v, uploadEnvelope(v, "<t:data>"+include(1)+"</t:data><t:blob>"+include(2)+"</t:blob>"), bytes.Repeat([]byte{0xfb}, size), bytes.Repeat([]byte{0xff, 0}, 50_000))
				op, viol, err := d.Checker(Options{}).Check(context.Background(), r)
				if err != nil {
					t.Fatal(err)
				}
				if got := verdictOf(op, viol); got != want {
					t.Errorf("SOAP %d, %d bytes: %s, want %s", v, size, got, want)
				}
			}
		}
	}
}

// TestMTOMCostAllocations: Cost splits an MTOM body without allocating
// (design 7.4).
func TestMTOMCostAllocations(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates")
	}
	d := checkDocument(t, "mtom", "svc.wsdl")
	c := d.Checker(Options{})
	r := mtomMessage(12, uploadEnvelope(12, "<t:blob>"+include(1)+"</t:blob><t:blob>"+include(2)+"</t:blob>"), []byte("abc"), bytes.Repeat([]byte("x"), 100_000))
	if cost, v := c.Cost(r); v != nil || cost <= checkBase {
		t.Fatal(cost, v)
	}
	if n := testing.AllocsPerRun(100, func() { c.Cost(r) }); n != 0 {
		t.Errorf("Cost allocates %v times", n)
	}
}

// TestMTOMSteps: the step of pass 1 names MTOM and the number of parts.
func TestMTOMSteps(t *testing.T) {
	d := checkDocument(t, "mtom", "svc.wsdl")
	var data []map[string]any
	r := mtomMessage(11, uploadEnvelope(11, "<t:blob>"+include(1)+"</t:blob>"), []byte("abc"))
	r.Step = func(_ string, v any) { data = append(data, v.(map[string]any)) }
	if _, v, err := d.Checker(Options{}).Check(context.Background(), r); v != nil || err != nil {
		t.Fatal(v, err)
	}
	if read := data[0]; read["mtom"] != true || read["parts"] != 2 || read["edits"] != 1 || read["version"] != "1.1" {
		t.Errorf("steps %v", data)
	}
}

// FuzzScanParts runs pass 1 over an envelope with three parts (design 7.3):
// no panic; the edits are sorted and disjoint; for a message it accepts,
// every part after the first is replaced once, the stream parses, its
// length is streamBytes, and pass 2 hits no limit of the reader with the
// measures.
func FuzzScanParts(f *testing.F) {
	d := checkDocument(f, "mtom", "svc.wsdl")
	_, byLoad := readRequests(f, "testdata/check/mtom/requests.txt")
	for _, r := range byLoad["svc.wsdl"] {
		if i := bytes.Index(r.req.Body, []byte("<s:Envelope")); i >= 0 && len(r.req.Body) < 8192 {
			env := r.req.Body[i:]
			if j := bytes.Index(env, []byte("</s:Envelope>")); j >= 0 {
				f.Add(env[:j+len("</s:Envelope>")], strings.HasSuffix(r.title, "(SOAP 12)"))
			}
		}
	}
	f.Fuzz(func(t *testing.T, env []byte, v12 bool) {
		v := soap11
		if v12 {
			v = soap12
		}
		body := slices.Concat([]byte("root"), []byte("abc"), []byte("0123456789A"))
		att := &attachments{body: body, parts: []mimePart{
			{data: 0, end: 4, id: []byte("root@x")},
			{data: 4, end: 7, id: []byte("p1")},
			{data: 7, end: 18, id: []byte("p1@x")},
		}, byID: []int{0, 1, 2}, used: make([]bool, 3)}
		if v := att.sortIDs(); v != nil {
			t.Fatal(v)
		}
		b := textBound(env)
		sc, viol, err := d.scanParts(context.Background(), Options{}, env, v, nil, b.longestToken, att)
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		at, inserts := 0, 0
		for _, e := range sc.edits {
			if e.start < at || e.end <= e.start || e.end > len(env) {
				t.Fatalf("edits %v", sc.edits)
			}
			at = e.end
			if e.insert {
				inserts++
			}
		}
		if viol != nil {
			return
		}
		if inserts != 2 || !att.used[1] || !att.used[2] {
			t.Fatalf("%d parts replaced, %v used", inserts, att.used)
		}
		stream, err := newStream(env, sc.edits)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(stream)
		if int64(len(data)) != sc.streamBytes {
			t.Fatalf("the stream has %d bytes, pass 1 says %d", len(data), sc.streamBytes)
		}
		se, err := d.schemas.Validate(context.Background(), bytes.NewReader(data), Limits{StreamBytes: sc.streamBytes, LongestToken: sc.longestToken, IdentityEntries: noIdentityEntries})
		if err != nil {
			t.Fatal(err)
		}
		if se != nil && (se.Kind == Malformed || se.Kind == TooComplex && se.Rule != "limit") {
			t.Fatalf("pass 2 after pass 1 accepted: %+v", se)
		}
	})
}

// marker is the marker of the test of criterion 12 (design 7.6): a valid
// XML name, a token and a Content-ID at once.
const marker = "MARKERx7f3a"

// TestMarker puts a marker into every place of a request that the design
// lists (7.6) and checks that no violation, operation, error or step of
// the package holds it.
func TestMarker(t *testing.T) {
	d := checkDocument(t, "mtom", "svc.wsdl")
	const m = marker
	envs := map[string]string{
		"text":                          `<t:name>` + m + `</t:name>`,
		"CDATA":                         `<t:name><![CDATA[` + m + `]]></t:name>`,
		"comment":                       `<t:name><!--` + m + `--></t:name>`,
		"PI target":                     `<t:name><?` + m + ` x?></t:name>`,
		"undeclared nested element":     `<t:name>a</t:name><t:` + m + `/>`,
		"element in another namespace":  `<t:name>a</t:name><x:` + m + ` xmlns:x="urn:` + m + `"/>`,
		"attribute name":                `<t:name ` + m + `="1">a</t:name>`,
		"qualified attribute name":      `<t:name t:` + m + `="1">a</t:name>`,
		"attribute value":               `<t:name t:a="` + m + `">a</t:name>`,
		"prefix":                        `<t:name xmlns:` + m + `="urn:up"><` + m + `:x/></t:name>`,
		"xsi:type":                      `<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="t:` + m + `">a</t:name>`,
		"xsi:type of another namespace": `<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:q="urn:` + m + `" xsi:type="q:x">a</t:name>`,
		"schema hint":                   `<t:name xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:up ` + m + `.xsd">a</t:name>`,
		"href":                          `<t:name>a</t:name><t:data><xop:Include href="cid:` + m + `"/></t:data>`,
		"href with an escape":           `<t:name>a</t:name><t:data><xop:Include href="cid:%` + m + `"/></t:data>`,
		"href of another scheme":        `<t:name>a</t:name><t:data><xop:Include href="` + m + `:x"/></t:data>`,
		"element in an Include":         `<t:name>a</t:name><t:data><xop:Include href="cid:p1@x"><x:` + m + ` xmlns:x="urn:x"/></xop:Include></t:data>`,
		"element of XOP":                `<t:name><xop:` + m + `/></t:name>`,
		"text next to an Include":       `<t:name>a</t:name><t:data>` + m + `<xop:Include href="cid:p1@x"/></t:data>`,
		"long text":                     `<t:name>a</t:name><t:count>` + strings.Repeat(m, 1000) + `</t:count>`,
	}
	var requests []*Request
	add := func(r *Request) { requests = append(requests, r) }
	for _, v := range []int{11, 12} {
		for _, children := range envs {
			env := soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:xop="http://www.w3.org/2004/08/xop/include"`, "", `<t:upload>`+children+`</t:upload>`)
			add(soapRequest(v, env, Header{"soapaction", `"urn:up/upload"`}))
			add(mtomMessage(v, env, []byte("0123456789")))
		}
		for _, env := range []string{
			`<!DOCTYPE ` + m + `>` + uploadEnvelope(v, ""),
			`<?` + m + `?>` + uploadEnvelope(v, ""),
			soapEnvelopeNS(v, `xmlns:t="urn:up"`, "", `<t:`+m+`/>`),
			soapEnvelopeNS(v, `xmlns:t="urn:`+m+`"`, "", `<t:upload/>`),
			soapEnvelopeNS(v, `xmlns:t="urn:up"`, "", `<xenc:EncryptedData xmlns:xenc="http://www.w3.org/2001/04/xmlenc#">`+m+`</xenc:EncryptedData>`),
			soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:x="urn:x"`, `<x:`+m+` s:mustUnderstand="1" x:`+m+`="`+m+`">`+m+`</x:`+m+`>`, `<t:upload><t:name>a</t:name></t:upload>`),
			soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:a="http://www.w3.org/2005/08/addressing"`, `<a:Action>`+m+`</a:Action>`, `<t:upload><t:name>a</t:name></t:upload>`),
			soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:a="http://www.w3.org/2005/08/addressing"`, `<a:Action>urn:up/upload<a:`+m+`/></a:Action>`, `<t:upload><t:name>a</t:name></t:upload>`),
			`<` + m + ` xmlns="` + nsEnvelope11 + `"/>`,
			`<s:Envelope xmlns:s="urn:` + m + `"/>`,
			soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:a="http://schemas.xmlsoap.org/ws/2004/03/addressing"`, `<a:Action>`+m+`</a:Action>`, `<t:upload><t:name>a</t:name></t:upload>`),
			soapEnvelopeNS(v, `xmlns:t="urn:up" xmlns:h="`+nsWSSE11+`"`, `<h:EncryptedHeader h:`+m+`="1">`+m+`</h:EncryptedHeader>`, `<t:upload><t:name>a</t:name></t:upload>`),
		} {
			add(soapRequest(v, env))
			add(mtomMessage(v, env))
		}
		// A body beyond ASCII without a charset, inline and in the root
		// part.
		beyond := soapEnvelopeNS(v, `xmlns:t="urn:up"`, "", `<t:upload><t:name>`+m+"\u00e4</t:name></t:upload>")
		add(soapRequest(v, beyond))
		r := mtomMessage(v, beyond)
		r.Body = bytes.Replace(r.Body, []byte("; charset=UTF-8"), nil, 1)
		add(r)
		// A charset name in upper case, and charset= in a value.
		r = soapRequest(v, uploadEnvelope(v, ""))
		r.Headers[0].Value += "; CHARSET=" + m
		add(r)
		r = soapRequest(v, uploadEnvelope(v, ""))
		r.Headers[0].Value += `; action="urn:up/upload;charset=` + m + `"; charset=utf-8`
		add(r)
	}
	applied := map[string]bool{}
	for _, v := range []int{11, 12} {
		// The headers of the request.
		for _, edit := range []func(r *Request){
			func(r *Request) { r.Method = m },
			func(r *Request) { r.Path = "/" + m + "?" + m + "=" + m },
			func(r *Request) { r.Path = "/" + m + "/scan?" + m },
			func(r *Request) { r.Path = "/" + m + "/upload" },
			func(r *Request) { r.Path = "/" + m + "/scan/" + m + "/upload" },
			func(r *Request) { r.Path = "/" + m + "/urn:up:Uploads:scan" },
			func(r *Request) { r.Path = "/" + m + "?" + m + "=/scan?" + m },
			func(r *Request) {
				r.Method, r.Path, r.Body = "GET", "/"+m+"?wsdl&"+m+"=/urn:up:Uploads:scan", nil
			},
			func(r *Request) { r.Method, r.Path, r.Body = "GET", "/up?"+m, nil },
			func(r *Request) { r.Method, r.Path, r.Body = "GET", "/"+m+"/scan?wsdl&"+m, nil },
			func(r *Request) { r.Headers = append(r.Headers, Header{"content-encoding", m}) },
			func(r *Request) { r.Headers[1].Value = `"` + m + `"` },
			func(r *Request) { r.Headers[1].Value = m },
			func(r *Request) { r.Headers = append(r.Headers, Header{"soapaction", m}) },
			func(r *Request) { r.Headers = append(r.Headers, Header{"content-type", m}) },
			func(r *Request) { r.Headers[0].Value = m },
			func(r *Request) { r.Headers[0].Value = m + "/" + m },
			func(r *Request) { r.Headers[0].Value += "; action=" + m },
			func(r *Request) { r.Headers[0].Value += "; charset=" + m },
			func(r *Request) { r.Headers[0].Value += "; " + m + "=1" },
			func(r *Request) { r.Headers[0].Value += "; " + m + "*=1" },
			func(r *Request) { r.Headers[0].Value += `; x="action=` + m + `"` },
			func(r *Request) { r.Headers[0].Value += `; action="urn:up/upload;charset=` + m + `"` },
			func(r *Request) { r.Headers[0].Value += `; action="multipart/form-data;` + m + `"` },
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, mtomBoundary, "application/xml"+m, 1)
			},
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, "<root@x>", "charset="+m, 1)
			},
			func(r *Request) { r.Headers[0].Value = strings.Replace(r.Headers[0].Value, mtomBoundary, m, 1) },
			func(r *Request) { r.Headers[0].Value = strings.Replace(r.Headers[0].Value, mtomBoundary, m+"@", 1) },
			func(r *Request) { r.Headers[0].Value = strings.Replace(r.Headers[0].Value, "<root@x>", "<"+m+">", 1) },
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, `start-info="text/xml"`, `start-info="`+m+`/x"`, 1)
			},
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, `start-info="`, `start-info="`+m+`/x; action=\"`+m+`\"; `, 1)
			},
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, `start-info="text/xml"`, `start-info="text/xml; action=`+m+`"`, 1)
			},
			func(r *Request) {
				r.Headers[0].Value = strings.Replace(r.Headers[0].Value, `type="application/xop+xml"`, `type="`+m+`"`, 1)
			},
		} {
			r := mtomMessage(v, uploadEnvelope(v, "<t:data>"+include(1)+"</t:data>"), []byte("0123456789"))
			edit(r)
			add(r)
		}
		// The parts.
		for _, edit := range [][2]string{
			{"--" + mtomBoundary + "\r\n", m + "\r\n--" + mtomBoundary + "\r\n"},
			{"--\r\n", "--\r\n" + m},
			{"--\r\n", "--" + m},
			{"Content-ID: <root@x>", "Content-ID: <" + m + ">"},
			{"Content-ID: <root@x>", "Content-ID: <" + m + "(" + m + ")>"},
			{"Content-ID: <p1@x>", "Content-ID: <" + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <" + m + " " + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\nContent-ID: <" + m + ">"},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\nX-" + m + ": " + m},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\n" + m},
			{"Content-ID: <p1@x>", "Content-ID: <p1@x>\r\n " + m},
			{"Content-Transfer-Encoding: binary", "Content-Transfer-Encoding: " + m},
			{"Content-Type: application/octet-stream", "Content-Type: " + m + "/" + m + "; " + m + "=" + m},
			{"Content-Type: application/octet-stream", "Content-Type: " + m + "/x; " + m + "*=1"},
			{"Content-Type: application/octet-stream", "Content-Type: " + m},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; charset=UTF-8; action=\"application/x-www-form-urlencoded;" + m + "\""},
			{"Content-Type: application/xop+xml", "Content-Type: " + m + "/" + m},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; charset=" + m},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; action=" + m + "; " + m + "=1"},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; action=" + m + "; " + m + "*=1"},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; CHARSET=" + m},
			{"Content-Type: application/xop+xml; charset=UTF-8", "Content-Type: application/xop+xml; charset=UTF-8; action=\"charset=" + m + "\""},
			{`type="text/xml"`, `type="` + m + `/x"`},
			{`type="text/xml"`, `type="text/xml; action=` + m + `"`},
			{`type="text/xml"`, `type="text/xml; action=\"` + m + `\""`},
			{`type="application/soap+xml"`, `type="application/soap+xml; action=\"` + m + `\""`},
			{`type="application/soap+xml"`, `type="application/soap+xml; ` + m + `=1"`},
			{"0123456789", m},
			{"0123456789", strings.Repeat(m, 10)},
			{"0123456789", m + "\r\n--" + mtomBoundary + m},
		} {
			r := mtomMessage(v, uploadEnvelope(v, "<t:data>"+include(1)+"</t:data>"), []byte("0123456789"))
			if !bytes.Contains(r.Body, []byte(edit[0])) {
				continue // a type of the other version
			}
			applied[edit[0]+edit[1]] = true
			r.Body = bytes.Replace(r.Body, []byte(edit[0]), []byte(edit[1]), 1)
			add(r)
		}
	}
	if len(applied) != 30 {
		t.Fatalf("%d edits of the parts apply", len(applied))
	}
	verdicts := map[string]bool{}
	for _, r := range requests {
		var steps strings.Builder
		r.Step = func(message string, data any) { fmt.Fprintf(&steps, "%s %v\n", message, data) }
		for _, o := range []Options{{}, {RejectWSDLRequests: true}, otherSwitches} {
			c := d.Checker(o)
			cost, cv := c.Cost(r)
			op, v, err := c.Check(context.Background(), r)
			out := fmt.Sprintf("%d %+v %q %+v %v %s", cost, cv, op, v, err, steps.String())
			if strings.Contains(out, "MARKER") {
				t.Errorf("a check holds the marker:\n%s\nrequest %s %s %q\n%q", out, r.Method, r.Path, r.Headers, r.Body)
			}
			verdicts[verdictOf(op, v)] = true
		}
	}
	if len(verdicts) < 25 {
		t.Errorf("the requests give only %d verdicts", len(verdicts))
	}
	t.Logf("%d requests, %d verdicts", len(requests), len(verdicts))
}
