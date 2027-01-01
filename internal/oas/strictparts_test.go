package oas

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"runtime"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/symplegate/symplegate/internal/mimeparts"
)

// The boundary of a multipart body (spec 010, The boundary): exactly one,
// its name in any case, of 1 to 70 characters of RFC 2046, as a token or a
// quoted string without a backslash, no encoded parameter, and the
// boundary that PHP finds after the first "boundary" of the header.
func TestBoundaryOf(t *testing.T) {
	long := strings.Repeat("b", mimeparts.MaxBoundary)
	for _, c := range []struct {
		contentType, want string
		rule              string // of a 415, "" for none
	}{
		{"multipart/form-data; boundary=b", "b", ""},
		{"multipart/form-data;boundary=b", "b", ""},
		{"multipart/form-data; BOUNDARY=b", "b", ""},
		{"multipart/form-data; boundary=\"b c\"", "b c", ""},
		{"multipart/form-data; boundary=" + long, long, ""},
		{"multipart/form-data; charset=utf-8; boundary=b;", "b", ""},
		{"multipart/form-data \t; boundary=b \t", "b", ""},
		{"multipart/form-data", "", RuleSyntax},
		{"multipart/form-data;", "", RuleSyntax},
		{"multipart/form-data; charset=utf-8", "", RuleSyntax},
		{"multipart/form-data; boundary=", "", RuleSyntax},
		{"multipart/form-data; boundary=\"\"", "", RuleSyntax},
		{"multipart/form-data; boundary=" + long + "b", "", RuleSyntax},
		{"multipart/form-data; boundary=\"b \"", "", RuleSyntax},
		{"multipart/form-data; boundary=b{", "", RuleSyntax},
		{"multipart/form-data; boundary=\"b\\c\"", "", RuleQuotedPair},
		{"multipart/form-data; boundary=\"b\\(\"", "", RuleQuotedPair},
		{"multipart/form-data; boundary=\"b", "", RuleSyntax},
		{"multipart/form-data; boundary=b; boundary=b", "", RuleRepeatedParameter},
		{"multipart/form-data; boundary=b; Boundary=c", "", RuleRepeatedParameter},
		{"multipart/form-data; boundary=b; x=1; X=1", "", RuleRepeatedParameter},
		{"multipart/form-data; boundary*=utf-8''b", "", RuleEncodedParameter},
		{"multipart/form-data; boundary*0=b", "", RuleEncodedParameter},
		{"multipart/form-data; boundary=b; charset*=utf-8''utf-8", "", RuleEncodedParameter},
		{"multipart/form-data; boundary = b", "", RuleSyntax},
		{"multipart/form-data; boundary=b c", "", RuleSyntax},
		{"multipart/form-data; ; boundary=b", "", RuleSyntax},
		{"multipart/form-data; =b; boundary=b", "", RuleSyntax},
		{"multipart/form-data; boundary:b", "", RuleSyntax},
		{"multipart/form-data; boundary", "", RuleSyntax},
		{"multipart/form-data; boundary=b;;", "", RuleSyntax},
		{"multipart/form-data; boundary=\"b\x01\"", "", RuleSyntax},
		{"multipart/form-data; boundary=----WebKitFormBoundary7MA4YWxkTrZu0gW", "----WebKitFormBoundary7MA4YWxkTrZu0gW", ""},
		{"multipart/form-data; boundary=b; x=\"boundary=c\"", "b", ""},
		{"multipart/form-data; boundary=b; xboundary=c", "b", ""},
		{"multipart/form-data; BOUNDARY=b; charset=utf-8", "b", ""},
		{"multipart/form-data; xboundary=evil; boundary=b", "", RulePHPBoundary},
		{"multipart/form-data; x=\"boundary=evil\"; boundary=b", "", RulePHPBoundary},
		{"multipart/form-data; Boundary=b; x=boundary", "", RulePHPBoundary},
		{"multipart/form-data; Xboundary=evil; Boundary=b", "", RulePHPBoundary},
		{"multipart/form-data; boundary=b \t; x=1", "", RulePHPBoundary},
		{"multipart/form-data; boundary='b'", "'b'", ""},
	} {
		got, rule := boundaryOf(c.contentType)
		if got != c.want || rule != c.rule {
			t.Errorf("%q: %q, %q; want %q, %q", c.contentType, got, rule, c.want, c.rule)
		}
	}
}

// The Content-Disposition of a part (spec 010, The headers of a part):
// form-data with exactly one name and at most one filename, in any case,
// no encoded form of either, neither of them with =?, and parameters that
// every backend reads alike, without ' in a token.
func TestDisposition(t *testing.T) {
	for _, c := range []struct {
		value string
		name  string
		file  bool
		rule  string // "" for none
	}{
		{`form-data; name="qty"`, "qty", false, ""},
		{`form-data; name=qty`, "qty", false, ""},
		{`Form-Data; NAME="qty"`, "qty", false, ""},
		{`form-data; name="qty"; filename="a.png"`, "qty", true, ""},
		{`form-data; filename=""; name="qty"`, "qty", true, ""},
		{`form-data; name=""`, "", false, ""},
		{`form-data; name="caf` + "\u00e9" + `"`, "caf\u00e9", false, ""},
		{`form-data; name="a;b=c"`, "a;b=c", false, ""},
		{`form-data; name="qty"; size=3`, "qty", false, ""},
		{`form-data; name="qty"; size=3; size=4`, "", false, RuleRepeatedParameter},
		{`form-data; name="qty"; size=3; SIZE=3`, "", false, RuleRepeatedParameter},
		{`form-data; name="qty"; x*=a; x*=b`, "", false, RuleRepeatedParameter},
		{`form-data; name="qty"; a=1; b=2; c=3; A=4`, "", false, RuleRepeatedParameter},
		{`form-data; name="qty"; a=1; b=2; c=3; ab=4; a1=5; a-=6`, "qty", false, ""},
		{`form-data; name="qty"; namex=1`, "qty", false, ""},
		{`form-data; name="qty"; other*=x`, "qty", false, ""},
		{`form-data; name="qty"; other*=utf-8''x`, "", false, RuleApostrophe},
		{`attachment; name="qty"`, "", false, RuleSyntax},
		{`form-data`, "", false, RuleSyntax},
		{`form-data; filename="a"`, "", false, RuleSyntax},
		{`form-data; name="a"; name="b"`, "", false, RuleRepeatedParameter},
		{`form-data; name="a"; Name="a"`, "", false, RuleRepeatedParameter},
		{`form-data; name="a"; filename="x"; filename="y"`, "", false, RuleRepeatedParameter},
		{`form-data; name*=utf-8''qty`, "", false, RuleEncodedParameter},
		{`form-data; name="qty"; name*=utf-8''role`, "", false, RuleEncodedParameter},
		{`form-data; name="qty"; name*0="role"`, "", false, RuleEncodedParameter},
		{`form-data; name="qty"; filename*=utf-8''a.png`, "", false, RuleEncodedParameter},
		{`form-data; name="qty"; FILENAME*0*=x`, "", false, RuleEncodedParameter},
		{`form-data; name="a\"b"`, "", false, RuleQuotedPair},
		{`form-data; name="a\\b"`, "", false, RuleQuotedPair},
		{`form-data; name="qty"; filename="C:\dir\a.png"`, "", false, RuleQuotedPair},
		{`form-data; name="qty`, "", false, RuleSyntax},
		{`form-data; name=qty x`, "", false, RuleSyntax},
		{`form-data; name =qty`, "", false, RuleSyntax},
		{`form-data name=qty`, "", false, RuleSyntax},
		{`form-data; name={qty}`, "", false, RuleSyntax},
		{`form-data; name=`, "", false, RuleSyntax},
		{"form-data; name=\"a\x01b\"", "", false, RuleSyntax},
		{"form-data; name=\"a\x7fb\"", "", false, RuleSyntax},
		{"form-data; name=\"a\tb\"", "a\tb", false, ""},
		// Tomcat and ASP.NET Core decode an encoded word of RFC 2047.
		{`form-data; name="=?utf-8?B?cXR5?="`, "", false, RuleEncodedWord},
		{`form-data; name="=?utf-8?Q?qty?="`, "", false, RuleEncodedWord},
		{`form-data; name=a=?b`, "", false, RuleSyntax},
		{`form-data; name="qty"; filename="=?utf-8?B??="`, "", false, RuleEncodedWord},
		{`form-data; name="qty"; title="=?utf-8?B?cXR5?="`, "qty", false, ""},
		{`form-data; name="a=b?"`, "a=b?", false, ""},
		// PHP reads ' as a quote.
		{`form-data;a=x';name=note;b="';name=qty;c='"`, "", false, RuleApostrophe},
		{`form-data; name='qty'`, "", false, RuleApostrophe},
		{`form-data; name="qty"; x'=1`, "", false, RuleApostrophe},
		{`form-data; name="O'Brien"; filename="John's.pdf"`, "O'Brien", true, ""},
	} {
		name, _, file, rule := disposition([]byte(c.value), new([][]byte))
		if rule != c.rule || rule == "" && (string(name) != c.name || file != c.file) {
			t.Errorf("%s: %q, %v, %q; want %q, %v, %q", c.value, name, file, rule, c.name, c.file, c.rule)
		}
	}
}

// The Content-Type of a part: a type and a subtype, in lower case, and at
// most one charset, without encoded parameters.
func TestPartType(t *testing.T) {
	for _, c := range []struct {
		value, typ, charset string
		rule                string // "" for none
	}{
		{"text/plain", "text/plain", "", ""},
		{"Text/Plain; Charset=UTF-8", "text/plain", "UTF-8", ""},
		{`application/json; charset="utf-8"; v=1`, "application/json", "utf-8", ""},
		{"application/vnd.api+json", "application/vnd.api+json", "", ""},
		{"text/plain;", "text/plain", "", ""},
		{"text", "", "", RuleSyntax},
		{"text/", "", "", RuleSyntax},
		{"/plain", "", "", RuleSyntax},
		{"text/plain x", "", "", RuleSyntax},
		{"text plain", "", "", RuleSyntax},
		{"text/plain; v=\"a\tb\"", "text/plain", "", ""},
		{"text/plain; charset=utf-8; charset=utf-8", "", "", RuleRepeatedParameter},
		{"text/plain; charset='utf-8'", "", "", RuleApostrophe},
		{"text/plain; charset=\"'utf-8'\"", "text/plain", "'utf-8'", ""},
		{"text/plain; charset*=utf-8''utf-8", "", "", RuleEncodedParameter},
		{"text/plain; x*=y", "", "", RuleEncodedParameter},
		{"text/plain; v=1; V=2", "", "", RuleRepeatedParameter},
		{"text/plain; v=1; w=2", "text/plain", "", ""},
		{`text/plain; v="a\b"`, "", "", RuleQuotedPair},
	} {
		typ, charset, rule := partType([]byte(c.value), new([][]byte))
		if rule != c.rule || rule == "" && (typ != c.typ || string(charset) != c.charset) {
			t.Errorf("%s: %q, %q, %q; want %q, %q, %q", c.value, typ, charset, rule, c.typ, c.charset, c.rule)
		}
	}
}

// mpPart gives a part of a multipart body: its header lines and its data.
func mpPart(data string, headers ...string) string {
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + data
}

// mpField gives a part of a field: a Content-Disposition with the name,
// further header lines and the data.
func mpField(name, data string, headers ...string) string {
	return mpPart(data, append([]string{`Content-Disposition: form-data; name="` + name + `"`}, headers...)...)
}

// mpFile gives a part of a file, with a filename.
func mpFile(name, data string, headers ...string) string {
	return mpPart(data, append([]string{`Content-Disposition: form-data; name="` + name + `"; filename="f"`}, headers...)...)
}

// mpBody joins parts into a multipart body with the boundary b.
func mpBody(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("--b\r\n" + p + "\r\n")
	}
	b.WriteString("--b--\r\n")
	return b.String()
}

// mpPost is a POST of a multipart body with the boundary b, with more
// parameters of its Content-Type.
func mpPost(target string, body string, params ...string) Request {
	return send("POST", target, strings.Join(append([]string{oasload.MultipartType, "boundary=b"}, params...), "; "), body)
}

const jsonPart = "Content-Type: application/json"

// The strict reading of a multipart body (spec 010, Multipart): the faults
// of the headers and of the names, a charset of a part outside the list,
// the content of a field and of a JSON part, in the order of the body, and
// the faults of the splitter after them. A charset of the body that lets
// its fields hold ASCII alone is 415 before any of them.
func TestReadParts(t *testing.T) {
	fb := &oasload.FieldsBody{Props: map[string]*oasload.FieldProp{"meta": {Name: "meta"}, "note": {Name: "note"}}}
	parts := func(n int) string {
		ps := make([]string, n)
		for i := range ps {
			ps[i] = mpField("a", "1")
		}
		return mpBody(ps...)
	}
	for _, c := range []struct {
		name, body string
		ascii      bool
		want       string
	}{
		{"no part", "--b--", false, "pass"},
		{"a field", mpBody(mpField("a", "1")), false, "pass"},
		{"100 parts", parts(mimeparts.MaxParts), false, "pass"},
		{"101 parts", parts(mimeparts.MaxParts + 1), false, "request_too_complex body: parts"},
		{"16 KiB of headers", mpBody(mpField("a", "1", "X: "+strings.Repeat("x", mimeparts.MaxHeaderBytes-len(`Content-Disposition: form-data; name="a"`)-9))), false, "pass"},
		{"more than 16 KiB of headers", mpBody(mpField("a", "1", "X: "+strings.Repeat("x", mimeparts.MaxHeaderBytes))), false, "request_too_complex body: headerSize"},
		{"no closing delimiter", "--b\r\n" + mpField("a", "1") + "\r\n", false, "request_invalid body: syntax"},
		{"a line that ends with LF", strings.ReplaceAll(mpBody(mpField("a", "1")), "\r\n", "\n"), false, "request_invalid body: syntax"},
		{"text before the first delimiter", "x\r\n" + mpBody(mpField("a", "1")), false, "request_invalid body: syntax"},
		{"white space before the first delimiter", " \t\r\n" + mpBody(mpField("a", "1")), false, "pass"},
		{"a second form after the closing delimiter", mpBody(mpField("a", "1")) + mpBody(mpField("a", "2")), false, "request_invalid body: syntax"},
		{"white space after the closing delimiter", mpBody(mpField("a", "1")) + " \t\r\n", false, "pass"},
		{"a folded header line", mpBody(mpField("a", "1", "X: a", " b")), false, "request_invalid body: syntax"},
		// The headers of a part.
		{"no Content-Disposition", mpBody(mpPart("1", "Content-Type: text/plain")), false, "request_invalid body: syntax"},
		{"two Content-Disposition", mpBody(mpField("a", "1", `Content-Disposition: form-data; name="a"`)), false, "request_invalid body: syntax"},
		{"another Content-Disposition", mpBody(mpPart("1", `Content-Disposition: attachment; name="a"`)), false, "request_invalid body: syntax"},
		{"no name", mpBody(mpPart("1", `Content-Disposition: form-data`)), false, "request_invalid body: syntax"},
		{"two names", mpBody(mpPart("1", `Content-Disposition: form-data; name="a"; name="b"`)), false, "request_invalid body: repeatedParameter"},
		{"name*", mpBody(mpPart("1", `Content-Disposition: form-data; name*=utf-8''a`)), false, "request_invalid body: encodedParameter"},
		{"filename*", mpBody(mpPart("1", `Content-Disposition: form-data; name="a"; filename*=utf-8''f`)), false, "request_invalid body: encodedParameter"},
		{"a header name in another case", mpBody(mpPart("1", `content-disposition: form-data; name="a"`, "CONTENT-TYPE: text/plain")), false, "pass"},
		{"two Content-Type", mpBody(mpField("a", "1", "Content-Type: text/plain", "Content-Type: text/plain")), false, "request_invalid body: syntax"},
		{"a Content-Type without a subtype", mpBody(mpField("a", "1", "Content-Type: text")), false, "request_invalid body: syntax"},
		{"an encoded charset", mpBody(mpField("a", "1", "Content-Type: text/plain; charset*=utf-8''utf-8")), false, "request_invalid body: encodedParameter"},
		{"7bit", mpBody(mpField("a", "1", "Content-Transfer-Encoding: 7bit")), false, "pass"},
		{"8bit", mpBody(mpField("a", "1", "Content-Transfer-Encoding: 8bit")), false, "pass"},
		{"BINARY", mpBody(mpField("a", "1", "Content-Transfer-Encoding: BINARY")), false, "pass"},
		{"quoted-printable", mpBody(mpField("a", "=32", "Content-Transfer-Encoding: quoted-printable")), false, "request_invalid body: transferEncoding"},
		{"base64", mpBody(mpFile("a", "MQ==", "Content-Transfer-Encoding: base64")), false, "request_invalid body: transferEncoding"},
		{"two Content-Transfer-Encoding", mpBody(mpField("a", "1", "Content-Transfer-Encoding: 8bit", "Content-Transfer-Encoding: 8bit")), false, "request_invalid body: syntax"},
		{"other header fields", mpBody(mpField("a", "1", "Content-ID: <x>", "X-Any: y")), false, "pass"},
		// The name.
		{"a name beyond ASCII", mpBody(mpField("caf\u00e9", "1")), false, "pass"},
		{"a name that is no UTF-8", mpBody(mpField("caf\xe9", "1")), false, "request_invalid body: utf8"},
		{"a name with a tab", mpBody(mpField("a\tb", "1")), false, "request_invalid body: syntax"},
		{"a name with a control character beyond ASCII", mpBody(mpField("a\u0085", "1")), false, "request_invalid body: syntax"},
		// The charset of a part, before its content.
		{"a charset of a field outside the list", mpBody(mpField("note", "1", "Content-Type: text/plain; charset=utf-7")), false, "request_invalid body /note: charset"},
		{"a charset of an undeclared field outside the list", mpBody(mpField("other", "1", "Content-Type: text/plain; charset=utf-7")), false, "request_invalid body: charset"},
		{"a charset of a file outside the list", mpBody(mpFile("note", "\xff", "Content-Type: text/plain; charset=utf-16")), false, "request_invalid body /note: charset"},
		{"a charset of a JSON part before its content", mpBody(mpField("meta", "{", "Content-Type: application/json; charset=utf-16")), false, "request_invalid body /meta: charset"},
		// The content.
		{"a field that is no UTF-8", mpBody(mpField("note", "\xff")), false, "request_invalid body: utf8"},
		{"a field of iso-8859-1 that is no UTF-8", mpBody(mpField("note", "\xe9", "Content-Type: text/plain; charset=iso-8859-1")), false, "request_invalid body: utf8"},
		{"a file is not read", mpBody(mpFile("note", "\xff\xfe")), false, "pass"},
		{"a part of another type is not read", mpBody(mpField("note", "\xff{", "Content-Type: application/xml")), false, "pass"},
		{"a JSON part", mpBody(mpField("meta", `{"a":1}`, jsonPart)), false, "pass"},
		{"a JSON part that is no JSON", mpBody(mpField("meta", `{"a":`, jsonPart)), false, "request_invalid body /meta: syntax"},
		{"a JSON part with a name twice", mpBody(mpField("meta", `{"a":1,"A":2}`, jsonPart)), false, "request_invalid body /meta: duplicateName"},
		{"a JSON part too deep", mpBody(mpField("meta", strings.Repeat("[", MaxDepth+1), jsonPart)), false, "request_too_complex body /meta: depth"},
		{"an undeclared JSON part that is no JSON", mpBody(mpField("other", `{"a":`, "Content-Type: text/json")), false, "request_invalid body: syntax"},
		{"a +json part", mpBody(mpField("meta", "\ufeff{}", "Content-Type: application/merge-patch+json")), false, "request_invalid body /meta: byteOrderMark"},
		// The order of the body.
		{"the first fault of the parts", mpBody(mpField("note", "\xff"), mpPart("1", "Content-Type: text/plain")), false, "request_invalid body: utf8"},
		{"the first fault of the parts, again", mpBody(mpPart("1", "Content-Type: text/plain"), mpField("note", "\xff")), false, "request_invalid body: syntax"},
		{"a fault of a part before one of the splitter", mpBody(mpField("note", "\xff")) + "x", false, "request_invalid body: utf8"},
		{"the headers of a part before its content", mpBody(mpField("meta", "{", jsonPart, "Content-Transfer-Encoding: base64")), false, "request_invalid body: transferEncoding"},
		// The charset of the body lets the fields hold ASCII alone.
		{"ASCII", mpBody(mpField("note", "abc"), mpFile("f", "\xff")), true, "pass"},
		{"a field beyond ASCII", mpBody(mpField("note", "caf\u00e9")), true, charset415},
		{"a JSON part beyond ASCII", mpBody(mpField("meta", "{\"a\":\"\u00e9\"}", jsonPart)), true, charset415},
		{"a field with a charset of its own beyond ASCII", mpBody(mpField("note", "caf\u00e9", "Content-Type: text/plain; charset=utf-8")), true, charset415},
		{"a part of another type beyond ASCII", mpBody(mpField("x", "\xff", "Content-Type: image/png")), true, charset415},
		{"a file beyond ASCII", mpBody(mpFile("note", "caf\u00e9")), true, "pass"},
		{"a name beyond ASCII", mpBody(mpField("caf\u00e9", "1")), true, "pass"},
		{"415 before a fault of the parts", mpBody(mpField("note", "\xff"), mpField("note", "\u00e9")), true, charset415},
		{"415 for a part whose headers do not read", mpBody(mpPart("\u00e9", "Content-Type: text/plain")), true, charset415},
		{"415 before a fault of the splitter", mpBody(mpField("note", "\u00e9")) + "x", true, charset415},
		{"415 after a fault of a part", mpBody(mpPart("1", "Content-Type: text/plain"), mpField("note", "\u00e9")), true, charset415},
		{"the first fault under an ASCII charset", mpBody(mpPart("1", "Content-Type: text/plain"), mpField("meta", "{", jsonPart)), true, "request_invalid body: syntax"},
		{"no 415 after a fault of the splitter", "--b\r\n" + mpField("a", "1") + "\r\n--b\n" + mpField("note", "\u00e9") + "\r\n--b--", true, "request_invalid body: syntax"},
	} {
		_, v := readParts([]byte(c.body), "b", c.ascii, false, fb)
		if got := describe(t, v); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// readParts gives each part with its name, its data as a slice of the
// body, whether it is a file, its type, its own charset and the values of
// a JSON part.
func TestReadPartsParts(t *testing.T) {
	body := []byte(mpBody(
		mpField("a", "1"),
		mpFile("f", "\x00\x01", "Content-Type: image/png"),
		mpField("m", `{"a":[1,2]}`, "Content-Type: application/json; charset=us-ascii"),
		mpField("x", "<a/>", "Content-Type: Application/XML; charset=UTF-8"),
	))
	parts, v := readParts(body, "b", false, false, &oasload.FieldsBody{})
	if v != nil {
		t.Fatal(describe(t, v))
	}
	want := []formPart{
		{n: 1, name: []byte("a"), data: []byte("1"), typ: oasload.TextType},
		{n: 2, name: []byte("f"), data: []byte("\x00\x01"), file: true, typ: "image/png"},
		{n: 3, name: []byte("m"), data: []byte(`{"a":[1,2]}`), typ: "application/json", named: true, own: charsetASCII, values: 7},
		{n: 4, name: []byte("x"), data: []byte("<a/>"), typ: "application/xml", named: true, own: charsetAny},
	}
	if len(parts) != len(want) {
		t.Fatalf("%d parts, want %d", len(parts), len(want))
	}
	for i, p := range parts {
		w := want[i]
		if p.n != w.n || !bytes.Equal(p.name, w.name) || !bytes.Equal(p.data, w.data) || p.file != w.file || p.typ != w.typ || p.named != w.named || p.own != w.own || p.values != w.values {
			t.Errorf("part %d: %+v, want %+v", i+1, p, w)
		}
		// The name and the data are slices of the body, which no append
		// can write.
		if len(p.data) > 0 && !bytes.Contains(body, p.data) || cap(p.data) != len(p.data) {
			t.Errorf("part %d: the data is no slice of the body that ends with it", i+1)
		}
	}
	values, n := partsWork(parts)
	if values != 1+7+1 || n != 1+len(`{"a":[1,2]}`)+4 {
		t.Errorf("partsWork = %d, %d", values, n)
	}
	// Each part reserves 512 bytes, each byte of the body 3 but those of
	// the file, and the JSON part 128 for each value.
	if got, want := partsReserve(parts, len(body)), (Reserve{1 + 7 + 1, 4*512 + 3*int64(len(body)-2) + 128*7}); got != want {
		t.Errorf("partsReserve = %+v, want %+v", got, want)
	}
}

// Where readParts accepts a body, mime/multipart reads it too, with the
// same names, files, types and data, part by part: the check reads the
// parts that a backend on Go reads. The multipart bodies of the tables are
// seeds too.
func FuzzReadParts(f *testing.F) {
	for _, seed := range []string{
		mpBody(mpField("a", "1"), mpFile("f", "x", "Content-Type: image/png")),
		mpBody(mpField("m", `{"a":1}`, jsonPart), mpField("x", "", "Content-Transfer-Encoding: 8bit")),
		mpBody(mpPart("1", `content-disposition: Form-Data; NAME=a; Filename=""; x=y`, "content-type: Text/Plain; Charset=\"utf-8\"")),
		" \r\n" + mpBody(mpField("caf\u00e9", "\r\n--c\r\n")) + "\r\n \t",
		mpBody(mpField("a", "1")) + "x",
		mpBody(mpPart("1", `Content-Disposition: form-data; name="a\"b"`)),
		"--b--",
	} {
		f.Add([]byte(seed))
	}
	_, table := tableRequests(f, "multipart", oasload.MultipartType)
	for _, r := range table {
		f.Add(r.Body)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		parts, v := readParts(body, "b", false, false, &oasload.FieldsBody{})
		if v != nil {
			return
		}
		r := multipart.NewReader(bytes.NewReader(body), "b")
		for i := 0; ; i++ {
			p, err := r.NextRawPart()
			if err == io.EOF {
				if i != len(parts) {
					t.Fatalf("mime/multipart read %d parts, readParts %d", i, len(parts))
				}
				return
			}
			if err != nil || i >= len(parts) {
				t.Fatalf("part %d: mime/multipart refuses a body that readParts accepts: %v", i+1, err)
			}
			data, err := io.ReadAll(p)
			if err != nil {
				t.Fatalf("part %d: %v", i+1, err)
			}
			_, params, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
			_, file := params["filename"]
			if err != nil || params["name"] != string(parts[i].name) || file != parts[i].file || !bytes.Equal(data, parts[i].data) {
				t.Fatalf("part %d: mime/multipart reads %q, %v, %q (%v); readParts %q, %v, %q", i+1, params["name"], file, data, err, parts[i].name, parts[i].file, parts[i].data)
			}
			if ct := p.Header.Get("Content-Type"); ct != "" {
				typ, params, err := mime.ParseMediaType(ct)
				cs, named := params["charset"]
				if err != nil || typ != parts[i].typ || named != parts[i].named || named && charsetOf(cs) != parts[i].own {
					t.Fatalf("part %d: mime reads the type %q, %q (%v); readParts %q", i+1, typ, cs, err, parts[i].typ)
				}
			}
		}
	})
}

// mpDoc is the document of the multipart tests, for both versions.
const mpDoc = `openapi: "%s.0"
info: { title: t, version: "1" }
paths:
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { $ref: "#/components/schemas/Upload" }
            encoding:
              image: { contentType: "image/png, image/jpeg" }
              picture: { contentType: "image/*" }
              xml: { contentType: application/xml }
              raw: { contentType: application/json }
              note: { contentType: text/plain }
              both: { contentType: "text/plain, application/json" }
              ids: { style: form, explode: false }
              anyType: { contentType: "*/*" }
      responses: { "204": { description: done } }
    put:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, properties: { qty: { type: integer } } }
      responses: { "204": { description: done } }
  /upload2:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { $ref: "#/components/schemas/Upload" }
      responses: { "204": { description: done } }
  /enum:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, enum: [{ a: [x, y] }] }
      responses: { "204": { description: done } }
  /closed:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, additionalProperties: false, properties: { a: { type: integer } } }
      responses: { "204": { description: done } }
  /open:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              properties: { a: { type: integer } }
              additionalProperties: { type: boolean }
      responses: { "204": { description: done } }
  /objects:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              additionalProperties: { type: object, properties: { a: { type: integer } } }
      responses: { "204": { description: done } }
  /files:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              required: [doc]
              properties: { doc: { type: string, format: binary } }
              additionalProperties: { type: string, format: binary }
      responses: { "204": { description: done } }
  /any:
    post:
      requestBody:
        content:
          "*/*": { schema: { type: object, required: [a] } }
      responses: { "204": { description: done } }
  /raw:
    post:
      requestBody:
        content:
          multipart/form-data: {}
      responses: { "204": { description: done } }
  /method:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: { type: object, properties: { _method: { type: string, enum: [a, b] } } }
      responses: { "204": { description: done } }
  /mixed:
    post:
      requestBody:
        content:
          "application/json, multipart/form-data": { schema: { type: object, properties: { a: { type: integer, maximum: 3 } } } }
      responses: { "204": { description: done } }
  /example:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              required: [id, historyMetadata, profileImage]
              properties:
                id: { type: string, format: uuid }
                address: { type: object, properties: {} }
                historyMetadata: { description: metadata in XML format, type: object, properties: {} }
                profileImage: { type: string, format: binary }
            encoding:
              historyMetadata: { contentType: application/xml; charset=utf-8 }
              profileImage: { contentType: "image/png, image/jpeg" }
      responses: { "204": { description: done } }
components:
  schemas:
    Upload:
      type: object
      required: [qty]
      properties:
        qty: { type: integer, maximum: 10 }
        price: { type: number }
        flag: { type: boolean }
        note: { type: string, maxLength: 5 }
        free: {}
        ids: { type: array, items: { type: integer }, maxItems: 3 }
        tags: { type: array, items: { type: string } }
        file: { type: string, format: binary }
        files: { type: array, items: { type: string, format: binary }, maxItems: 2, uniqueItems: true }
        image: { type: string, format: binary }
        picture: { type: string, format: binary }
        meta: { type: object, properties: { lang: { type: string } } }
        lines: { type: array, items: { type: object, properties: { qty: { type: integer } } } }
        xml: { type: object }
        raw: { type: string, maxLength: 5 }
        both: { type: object, properties: { a: { type: integer } } }
        aVeryLongNameOfAProperty: { type: string }
        anyType: { type: string, format: binary }
`

// mpPatterns are the paths of the multipart document for 3.1, whose
// schemas have patternProperties and unevaluatedProperties, which 3.0
// lacks.
const mpPatterns = `  /patterns:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              properties: { a: { type: integer }, "n-0": {} }
              patternProperties: { "^n-": { type: integer, maximum: 5 }, "^x-": { type: string, format: binary }, "^o-": { type: object }, "^l-": { type: array, items: { type: integer } } }
      responses: { "204": { description: done } }
  /unevaluated:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
              properties: { a: { type: integer } }
              unevaluatedProperties: { contentMediaType: image/png }
      responses: { "204": { description: done } }
`

// mpDocument gives the multipart document of a version.
func mpDocument(version string) string {
	doc := fmt.Sprintf(mpDoc, version)
	if version == "3.1" {
		doc = strings.Replace(doc, "components:\n", mpPatterns+"components:\n", 1)
	}
	return doc
}

// mpCheckers loads the multipart document in both versions.
func mpCheckers(t *testing.T) map[string]*Checker {
	t.Helper()
	out := map[string]*Checker{}
	for _, version := range []string{"3.0", "3.1"} {
		out[version] = checkerOf(t, mpDocument(version), "")
	}
	return out
}

// A multipart body is read strictly, then its fields and JSON parts as one
// object against its schema, its files by their presence, their number
// and their Content-Type (spec 010, Forms, multipart and text).
func TestCheckMultipart(t *testing.T) {
	qty := mpField("qty", "1")
	run(t, mpCheckers(t), []checkCase{
		{"a multipart body", mpPost("/upload", mpBody(
			mpField("qty", "2"), mpField("price", "1.5"), mpField("flag", "true"), mpField("note", "abc"),
			mpField("free", "x"), mpField("ids", "1"), mpField("ids", "2"), mpFile("file", "\x00"),
			mpFile("files", "a"), mpFile("files", "b"), mpField("meta", `{"lang":"de"}`, jsonPart),
			mpField("lines", `{"qty":1}`, jsonPart), mpField("lines", `{"qty":2}`, jsonPart),
		)), "pass", "POST /upload"},
		{"no part", mpPost("/upload", "--b--"), "request_invalid body /qty: required", ""},
		{"no body", send("POST", "/upload", oasload.MultipartType+"; boundary=b", ""), "pass", ""},
		// Fields by the types of the schema, as the fields of a form.
		{"maximum", mpPost("/upload", mpBody(mpField("qty", "11"))), "request_invalid body /qty: maximum", ""},
		{"no integer", mpPost("/upload", mpBody(mpField("qty", "x"))), "request_invalid body /qty: type", ""},
		{"no boolean", mpPost("/upload", mpBody(qty, mpField("flag", "1"))), "request_invalid body /flag: type", ""},
		{"an empty integer", mpPost("/upload", mpBody(mpField("qty", ""))), "request_invalid body /qty: required", ""},
		{"an empty string", mpPost("/upload", mpBody(qty, mpField("note", ""))), "pass", ""},
		{"maxLength", mpPost("/upload", mpBody(qty, mpField("note", "abcdef"))), "request_invalid body /note: maxLength", ""},
		{"text/plain with a charset", mpPost("/upload", mpBody(mpField("qty", "2", "Content-Type: text/plain; charset=utf-8"))), "pass", ""},
		{"an item", mpPost("/upload", mpBody(qty, mpField("ids", "1"), mpField("ids", "x"))), "request_invalid body /ids/1: type", ""},
		{"maxItems", mpPost("/upload", mpBody(qty, mpField("ids", "1"), mpField("ids", "2"), mpField("ids", "3"), mpField("ids", "4"))), "request_invalid body /ids: maxItems", ""},
		{"explode false does not apply", mpPost("/upload", mpBody(qty, mpField("ids", "1,2"))), "request_invalid body /ids/0: type", ""},
		{"an array of one empty value", mpPost("/upload", mpBody(qty, mpField("ids", ""))), "pass", ""},
		{"a string item", mpPost("/upload", mpBody(qty, mpField("tags", "a"), mpField("tags", ""))), "pass", ""},
		// The rules of the names.
		{"a name twice", mpPost("/upload", mpBody(mpField("qty", "2"), mpField("qty", "99"))), "request_invalid body /qty: repeated", ""},
		{"an object twice", mpPost("/upload", mpBody(qty, mpField("meta", "{}", jsonPart), mpField("meta", "{}", jsonPart))), "request_invalid body /meta: repeated", ""},
		{"a file twice", mpPost("/upload", mpBody(qty, mpFile("file", "a"), mpFile("file", "b"))), "request_invalid body /file: repeated", ""},
		{"an alias", mpPost("/upload", mpBody(mpField("QTY", "99"))), "request_invalid body /qty: alias", ""},
		{"an alias next to the name", mpPost("/upload", mpBody(mpField("QTY", "99"), qty)), "request_invalid body /qty: repeated", ""},
		{"an alias with brackets", mpPost("/upload", mpBody(qty, mpField("note[]", "a"))), "request_invalid body /note: alias", ""},
		{"an alias with a key next to the name", mpPost("/upload", mpBody(qty, mpField("qty[a]", "999"))), "request_invalid body /qty: repeated", ""},
		{"an alias of a file", mpPost("/upload", mpBody(qty, mpFile("File", "a"))), "request_invalid body /file: alias", ""},
		{"a method override", mpPost("/upload", mpBody(qty, mpField("_method", "DELETE"))), "request_invalid body /_method: methodOverride", ""},
		{"a method override in another spelling", mpPost("/upload", mpBody(qty, mpField("_METHOD", "put"))), "request_invalid body /_method: methodOverride", ""},
		{"a file _method", mpPost("/upload", mpBody(qty, mpFile("_method", "DELETE"))), "pass", ""},
		{"a method override in a PUT", send("PUT", "/upload", oasload.MultipartType+"; boundary=b", mpBody(mpField("_method", "DELETE"))), "pass", "PUT /upload"},
		{"a declared _method", mpPost("/method", mpBody(mpField("_method", "a"))), "pass", ""},
		{"an undeclared part", mpPost("/upload", mpBody(qty, mpField("role", "admin"), mpField("role", "user"))), "pass", ""},
		{"a part without a name in the document", mpPost("/upload", mpBody(qty, mpField("", "x"))), "pass", ""},
		{"additionalProperties false", mpPost("/closed", mpBody(mpField("a", "1"), mpField("role", "admin"))), "request_invalid body: additionalProperties", ""},
		{"additionalProperties", mpPost("/open", mpBody(mpField("a", "1"), mpField("x", "true"))), "pass", ""},
		{"additionalProperties, a value", mpPost("/open", mpBody(mpField("x", "1"))), "request_invalid body: additionalProperties", ""},
		{"additionalProperties, a name twice", mpPost("/open", mpBody(mpField("x", "true"), mpField("x", "true"))), "request_invalid body: repeated", ""},
		{"additionalProperties, an empty value", mpPost("/open", mpBody(mpField("x", ""))), "pass", ""},
		{"an undeclared name twice holds both values, as in a form", mpPost("/enum", mpBody(mpField("a", "x"), mpField("a", "y"))), "pass", "POST /enum"},
		{"an undeclared name twice, other values", mpPost("/enum", mpBody(mpField("a", "x"), mpField("a", "z"))), "request_invalid body: enum", ""},
		// Field or file.
		{"a file for an integer", mpPost("/upload", mpBody(mpFile("qty", "2"))), "request_invalid body /qty: filename", ""},
		{"a field for a file", mpPost("/upload", mpBody(qty, mpField("file", "x"))), "request_invalid body /file: filename", ""},
		{"a field for an array of files", mpPost("/upload", mpBody(qty, mpFile("files", "a"), mpField("files", "b"))), "request_invalid body /files: filename", ""},
		{"an empty schema takes a file", mpPost("/upload", mpBody(qty, mpFile("free", "x"))), "pass", ""},
		{"an undeclared file", mpPost("/upload", mpBody(qty, mpFile("other", "x"))), "pass", ""},
		{"an undeclared file against a schema", mpPost("/open", mpBody(mpFile("x", "true"))), "request_invalid body: filename", ""},
		{"files under additionalProperties", mpPost("/files", mpBody(mpFile("doc", "x"), mpFile("a", "y"), mpFile("b", "z"))), "pass", ""},
		{"a field under additionalProperties", mpPost("/files", mpBody(mpFile("doc", "x"), mpField("a", "y"))), "request_invalid body: filename", ""},
		{"a required file", mpPost("/files", mpBody(mpFile("other", "x"))), "request_invalid body /doc: required", ""},
		{"an empty file", mpPost("/files", mpBody(mpPart("", `Content-Disposition: form-data; name="doc"; filename=""`))), "pass", ""},
		// Go and ASP.NET Core read a part with an empty filename as a field.
		{"an empty filename of a file", mpPost("/files", mpBody(mpPart("x", `Content-Disposition: form-data; name="doc"; filename=""`))), "request_invalid body: emptyFilename", ""},
		{"an empty filename of _method", mpPost("/upload", mpBody(qty, mpPart("DELETE", `Content-Disposition: form-data; name="_method"; filename=""`))), "request_invalid body: emptyFilename", ""},
		{"an empty filename after the content of a field", mpPost("/upload", mpBody(mpPart("2", `Content-Disposition: form-data; name="qty"; filename=""`))), "request_invalid body: emptyFilename", ""},
		// Tomcat and ASP.NET Core decode an encoded word of RFC 2047.
		{"a name of an encoded word", mpPost("/upload", mpBody(mpField("=?utf-8?B?cXR5?=", "999"), qty)), "request_invalid body: encodedWord", ""},
		{"a name of an encoded word of the Q form", mpPost("/upload", mpBody(qty, mpField("=?utf-8?Q?qty?=", "999"))), "request_invalid body: encodedWord", ""},
		{"_method as an encoded word", mpPost("/upload", mpBody(qty, mpField("=?utf-8?B?X21ldGhvZA==?=", "DELETE"))), "request_invalid body: encodedWord", ""},
		{"a filename of an encoded word", mpPost("/files", mpBody(mpPart("x", `Content-Disposition: form-data; name="doc"; filename="=?utf-8?B??="`))), "request_invalid body: encodedWord", ""},
		// Tomcat trims a name, Django strips white space of Unicode.
		{"a name with a space at its end", mpPost("/upload", mpBody(qty, mpField("qty ", "999"))), "request_invalid body: nameWhiteSpace", ""},
		{"a name with U+00A0 at its end", mpPost("/upload", mpBody(qty, mpField("qty\u00a0", "999"))), "request_invalid body: nameWhiteSpace", ""},
		{"a name with U+00A0 in front", mpPost("/upload", mpBody(qty, mpField("\u00a0qty", "999"))), "request_invalid body: nameWhiteSpace", ""},
		{"a name with a space in front", mpPost("/upload", mpBody(qty, mpField(" qty", "999"))), "request_invalid body: nameWhiteSpace", ""},
		{"_method with a space at its end", mpPost("/upload", mpBody(qty, mpField("_method ", "DELETE"))), "request_invalid body: nameWhiteSpace", ""},
		{"a name with a space inside", mpPost("/upload", mpBody(qty, mpField("a b", "1"))), "pass", ""},
		// PHP reads ' as a quote.
		{"a token with '", mpPost("/upload", mpBody(qty, mpPart("999", `Content-Disposition: form-data;a=x';name=note;b="';name=qty;c='"`))), "request_invalid body: apostrophe", ""},
		{"a name in '", mpPost("/upload", mpBody(qty, mpPart("999", `Content-Disposition: form-data; name='qty'`))), "request_invalid body: apostrophe", ""},
		// PHP takes the boundary after the first "boundary" of the header.
		{"a parameter that holds boundary before the boundary", send("POST", "/upload", oasload.MultipartType+"; xboundary=evil; boundary=b", mpBody(qty)), "media_type_unsupported header Content-Type: phpBoundary", ""},
		{"a parameter that holds boundary after the boundary", mpPost("/upload", mpBody(qty), "xboundary=evil"), "pass", ""},
		// The number of files.
		{"maxItems of files", mpPost("/upload", mpBody(qty, mpFile("files", "a"), mpFile("files", "b"), mpFile("files", "c"))), "request_invalid body /files: maxItems", ""},
		{"uniqueItems of files", mpPost("/upload", mpBody(qty, mpFile("files", "a"), mpFile("files", "a"))), "pass", ""},
		// The type of a file.
		{"a file of a listed type", mpPost("/upload", mpBody(qty, mpFile("image", "x", "Content-Type: image/jpeg"))), "pass", ""},
		{"a file of another type", mpPost("/upload", mpBody(qty, mpFile("image", "x", "Content-Type: image/gif"))), "request_invalid body /image: contentType", ""},
		{"a file without a type", mpPost("/upload", mpBody(qty, mpFile("image", "x"))), "request_invalid body /image: contentType", ""},
		{"a file of a range", mpPost("/upload", mpBody(qty, mpFile("picture", "x", "Content-Type: Image/WebP; q=1"))), "pass", ""},
		{"a file outside a range", mpPost("/upload", mpBody(qty, mpFile("picture", "x", "Content-Type: application/pdf"))), "request_invalid body /picture: contentType", ""},
		{"a file without encoding", mpPost("/upload", mpBody(qty, mpFile("file", "x", "Content-Type: application/x-anything"))), "pass", ""},
		{"a file of */*", mpPost("/upload", mpBody(qty, mpFile("anyType", "x", "Content-Type: application/x-anything"))), "pass", ""},
		{"a file of */* without a type", mpPost("/upload", mpBody(qty, mpFile("anyType", "x"))), "pass", ""},
		// Fields of other types.
		{"a JSON part for an integer", mpPost("/upload", mpBody(mpField("qty", "2", jsonPart))), "request_invalid body /qty: contentType", ""},
		{"a part of another type for an integer", mpPost("/upload", mpBody(mpField("qty", "2", "Content-Type: application/xml"))), "request_invalid body /qty: contentType", ""},
		{"an undeclared part of another type", mpPost("/upload", mpBody(qty, mpField("other", "\xff", "Content-Type: image/png"))), "pass", ""},
		{"an undeclared JSON part", mpPost("/upload", mpBody(qty, mpField("other", "[1]", jsonPart), mpField("other", "x"))), "pass", ""},
		{"a covered part of another type", mpPost("/open", mpBody(mpField("x", "true", "Content-Type: application/xml"))), "request_invalid body: contentType", ""},
		{"a JSON part for an object of additionalProperties", mpPost("/objects", mpBody(mpField("x", `{"a":1}`, jsonPart))), "pass", ""},
		{"a JSON part for an object of additionalProperties, a value", mpPost("/objects", mpBody(mpField("x", `{"a":"x"}`, jsonPart))), "request_invalid body: additionalProperties", ""},
		{"a field for an object of additionalProperties", mpPost("/objects", mpBody(mpField("x", `{"a":1}`))), "request_invalid body: contentType", ""},
		{"a field of a type that the encoding names", mpPost("/upload", mpBody(qty, mpField("xml", "<a/>", "Content-Type: application/xml"))), "pass", ""},
		{"the same schema without the encoding", mpPost("/upload2", mpBody(qty, mpField("xml", "[]", jsonPart))), "request_invalid body /xml: type", "POST /upload2"},
		{"the same schema without the encoding, a pass", mpPost("/upload2", mpBody(qty, mpField("xml", "{}", jsonPart))), "pass", ""},
		{"a field of text/plain where the encoding names another type", mpPost("/upload", mpBody(qty, mpField("xml", "<a/>"))), "request_invalid body /xml: contentType", ""},
		{"a field of text/plain that the encoding names", mpPost("/upload", mpBody(qty, mpField("note", "abc", "Content-Type: text/plain; charset=utf-8"))), "pass", ""},
		{"a JSON part where the encoding names text/plain", mpPost("/upload", mpBody(qty, mpField("note", `"abc"`, jsonPart))), "request_invalid body /note: contentType", ""},
		// Tomcat splits a part of multipart/mixed into files of its name.
		{"a nested multipart/mixed part", mpPost("/upload", mpBody(qty, mpField("note", "--c\r\n\r\n--c--", "Content-Type: multipart/mixed; boundary=c"))), "request_invalid body: mixedPart", ""},
		{"a nested multipart/mixed file", mpPost("/upload", mpBody(qty, mpFile("file", strings.ReplaceAll(mpBody(slicesRepeat(mpField("a", "1"), 150)...), "--b", "--c"), "Content-Type: multipart/mixed; boundary=c"))), "request_invalid body: mixedPart", ""},
		{"a nested multipart/mixed file in another case", mpPost("/upload", mpBody(qty, mpFile("files", "x", "Content-Type: Multipart/MIXED; boundary=c"))), "request_invalid body: mixedPart", ""},
		{"a type that begins with multipart/mixed", mpPost("/upload", mpBody(qty, mpFile("files", "x", "Content-Type: multipart/mixedx"))), "request_invalid body: mixedPart", ""},
		{"a nested multipart/related file", mpPost("/upload", mpBody(qty, mpFile("files", "x", "Content-Type: multipart/related; boundary=c"))), "pass", ""},
		// JSON parts.
		{"a JSON part, a value", mpPost("/upload", mpBody(qty, mpField("meta", `{"lang":1}`, jsonPart))), "request_invalid body /meta/lang: type", ""},
		{"a JSON part keeps nameCase", mpPost("/upload", mpBody(qty, mpField("meta", `{"Lang":"de"}`, jsonPart))), "request_invalid body /meta: nameCase", ""},
		{"a JSON part with a name twice", mpPost("/upload", mpBody(qty, mpField("meta", `{"lang":"de","LANG":"en"}`, jsonPart))), "request_invalid body /meta: duplicateName", ""},
		{"a JSON part of text/json", mpPost("/upload", mpBody(qty, mpField("meta", `{}`, "Content-Type: text/json"))), "pass", ""},
		{"a JSON part without Content-Type", mpPost("/upload", mpBody(qty, mpField("meta", `{"lang":"de"}`))), "request_invalid body /meta: contentType", ""},
		{"a JSON part of text/plain", mpPost("/upload", mpBody(qty, mpField("meta", `{}`, "Content-Type: text/plain"))), "request_invalid body /meta: contentType", ""},
		{"an array of objects, an item", mpPost("/upload", mpBody(qty, mpField("lines", `{"qty":1}`, jsonPart), mpField("lines", `{"qty":"x"}`, jsonPart))), "request_invalid body /lines/1/qty: type", ""},
		{"an array of objects in one part", mpPost("/upload", mpBody(qty, mpField("lines", `[{"qty":1}]`, jsonPart))), "request_invalid body /lines/0: type", ""},
		{"a JSON part that the encoding names", mpPost("/upload", mpBody(qty, mpField("raw", `"abc"`, jsonPart))), "pass", ""},
		{"a JSON part that the encoding names, a value", mpPost("/upload", mpBody(qty, mpField("raw", `"abcdef"`, jsonPart))), "request_invalid body /raw: maxLength", ""},
		{"a field where the encoding names JSON", mpPost("/upload", mpBody(qty, mpField("raw", "abc"))), "request_invalid body /raw: contentType", ""},
		{"a JSON part of another JSON type", mpPost("/upload", mpBody(qty, mpField("raw", `"abc"`, "Content-Type: text/json"))), "request_invalid body /raw: contentType", ""},
		{"an encoding of two types, JSON", mpPost("/upload", mpBody(qty, mpField("both", `{"a":"x"}`, jsonPart))), "request_invalid body /both/a: type", ""},
		{"an encoding of two types, text", mpPost("/upload", mpBody(qty, mpField("both", "x"))), "request_invalid body /both: type", ""},
		// Charsets of the parts.
		{"a field of us-ascii", mpPost("/upload", mpBody(qty, mpField("note", "abc", "Content-Type: text/plain; charset=US-ASCII"))), "pass", ""},
		{"a field of us-ascii beyond ASCII", mpPost("/upload", mpBody(qty, mpField("note", "\u00e9", "Content-Type: text/plain; charset=us-ascii"))), "request_invalid body /note: charset", ""},
		{"a field of iso-8859-1 beyond ASCII", mpPost("/upload", mpBody(qty, mpField("note", "\u00e9", "Content-Type: text/plain; charset=iso-8859-1"))), "request_invalid body /note: charset", ""},
		{"an undeclared field of windows-1252 beyond ASCII", mpPost("/upload", mpBody(qty, mpField("other", "\u00e9", "Content-Type: text/plain; charset=windows-1252"))), "request_invalid body: charset", ""},
		{"a field of utf-7", mpPost("/upload", mpBody(qty, mpField("note", "a", "Content-Type: text/plain; charset=utf-7"))), "request_invalid body /note: charset", ""},
		{"a JSON part of utf-16", mpPost("/upload", mpBody(qty, mpField("meta", `{`, "Content-Type: application/json; charset=utf-16"))), "request_invalid body /meta: charset", ""},
		{"a JSON part of us-ascii beyond ASCII", mpPost("/upload", mpBody(qty, mpField("meta", "{\"lang\":\"\u00e9\"}", "Content-Type: application/json; charset=us-ascii"))), "request_invalid body /meta: charset", ""},
		{"a JSON part of us-ascii with an escape", mpPost("/upload", mpBody(qty, mpField("meta", `{"lang":"\u00e9"}`, "Content-Type: application/json; charset=us-ascii"))), "pass", ""},
		{"a file of us-ascii beyond ASCII", mpPost("/upload", mpBody(qty, mpFile("file", "\u00e9", "Content-Type: text/plain; charset=us-ascii"))), "pass", ""},
		{"a file of utf-7", mpPost("/upload", mpBody(qty, mpFile("file", "a", "Content-Type: text/plain; charset=utf-7"))), "request_invalid body /file: charset", ""},
		{"a field that is no UTF-8", mpPost("/upload", mpBody(qty, mpField("note", "\xff\xfe"))), "request_invalid body: utf8", ""},
		// The charset of the body.
		{"utf-8", mpPost("/upload", mpBody(qty, mpField("note", "caf\u00e9")), "charset=UTF-8"), "pass", ""},
		{"utf-7", mpPost("/upload", mpBody(qty), "charset=utf-7"), charset415, ""},
		{"an encoded charset", mpPost("/upload", mpBody(qty, mpField("note", "caf\u00e9")), "charset=utf-16", "charset*=utf-8''utf-8"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"us-ascii", mpPost("/upload", mpBody(qty, mpFile("file", "\u00e9")), "charset=us-ascii"), "pass", ""},
		{"us-ascii beyond ASCII", mpPost("/upload", mpBody(qty, mpField("note", "\u00e9")), "charset=us-ascii"), charset415, ""},
		{"iso-8859-1 beyond ASCII in a JSON part", mpPost("/upload", mpBody(qty, mpField("meta", "{\"lang\":\"\u00e9\"}", jsonPart)), "charset=iso-8859-1"), charset415, ""},
		{"415 before every fault of the body", mpPost("/upload", mpBody(mpField("qty", "2"), mpField("qty", "\xe9")), "charset=us-ascii"), charset415, ""},
		// A field _charset_.
		{"_charset_", mpPost("/upload", mpBody(mpField("_charset_", "UTF-8"), qty, mpField("note", "caf\u00e9"))), "pass", ""},
		{"_charset_ outside the list", mpPost("/upload", mpBody(qty, qty, mpField("_charset_", "utf-7"))), "request_invalid body: charset", ""},
		{"_charset_ us-ascii", mpPost("/upload", mpBody(qty, mpField("note", "\u00e9"), mpField("_charset_", "us-ascii"))), "request_invalid body /note: charset", ""},
		{"_charset_ us-ascii, a field with a charset of its own", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), qty, mpField("note", "\u00e9", "Content-Type: text/plain; charset=utf-8"))), "pass", ""},
		{"_charset_ us-ascii, a file", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), qty, mpFile("file", "\u00e9"))), "pass", ""},
		{"_charset_ us-ascii, a name beyond ASCII", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), qty, mpField("caf\u00e9", "1"))), "pass", ""},
		{"_charset_ us-ascii, a JSON part", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), qty, mpField("meta", "{\"lang\":\"\u00e9\"}", jsonPart))), "request_invalid body /meta: charset", ""},
		{"_charset_ us-ascii, an undeclared part of another type", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), qty, mpField("x", "\xff", "Content-Type: image/png"))), "request_invalid body: charset", ""},
		{"a file _charset_", mpPost("/upload", mpBody(mpFile("_charset_", "utf-7"), qty)), "pass", ""},
		// The boundary.
		{"no boundary", send("POST", "/upload", oasload.MultipartType, mpBody(qty)), CodeMediaType, ""},
		{"two boundaries", mpPost("/upload", mpBody(qty), "boundary=c"), "media_type_unsupported header Content-Type: repeatedParameter", ""},
		{"the boundary twice", mpPost("/upload", mpBody(qty), "boundary=b"), "media_type_unsupported header Content-Type: repeatedParameter", ""},
		{"a boundary in upper case", send("POST", "/upload", oasload.MultipartType+"; BOUNDARY=b", mpBody(qty)), "pass", ""},
		{"a quoted boundary", send("POST", "/upload", oasload.MultipartType+`; boundary="b"`, mpBody(qty)), "pass", ""},
		{"an empty boundary", send("POST", "/upload", oasload.MultipartType+`; boundary=""`, "----"), CodeMediaType, ""},
		{"a boundary of 71 characters", send("POST", "/upload", oasload.MultipartType+"; boundary="+strings.Repeat("b", 71), mpBody(qty)), CodeMediaType, ""},
		{"a boundary with a character outside RFC 2046", send("POST", "/upload", oasload.MultipartType+`; boundary="b{"`, mpBody(qty)), CodeMediaType, ""},
		{"boundary*", send("POST", "/upload", oasload.MultipartType+"; boundary*=utf-8''b", mpBody(qty)), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"another encoded parameter", mpPost("/upload", mpBody(qty), "charset*=utf-8''utf-8"), "media_type_unsupported header Content-Type: encodedParameter", ""},
		{"a boundary with a backslash", send("POST", "/upload", oasload.MultipartType+`; boundary="\b"`, mpBody(qty)), "media_type_unsupported header Content-Type: quotedPair", ""},
		{"the boundary before other parameters", mpPost("/upload", mpBody(qty), "x=y"), "pass", ""},
		// The reading and the limits.
		{"a line that ends with LF", mpPost("/upload", strings.ReplaceAll(mpBody(qty), "\r\n", "\n")), "request_invalid body: syntax", ""},
		{"text before the first delimiter", mpPost("/upload", "x\r\n"+mpBody(qty)), "request_invalid body: syntax", ""},
		{"a second form after the closing delimiter", mpPost("/upload", mpBody(qty)+mpBody(mpField("qty", "99"))), "request_invalid body: syntax", ""},
		{"a part without a name", mpPost("/upload", mpBody(qty, mpPart("x", "Content-Disposition: form-data"))), "request_invalid body: syntax", ""},
		{"a part with two names", mpPost("/upload", mpBody(mpPart("2", `Content-Disposition: form-data; name="qty"; name="role"`))), "request_invalid body: repeatedParameter", ""},
		{"quoted-printable", mpPost("/upload", mpBody(mpField("qty", "=32", "Content-Transfer-Encoding: quoted-printable"))), "request_invalid body: transferEncoding", ""},
		{"101 parts", mpPost("/upload", mpBody(slicesRepeat(mpField("role", "x"), 101)...)), "request_too_complex body: parts", ""},
		{"a JSON part that is no JSON", mpPost("/upload", mpBody(qty, mpField("meta", "{", jsonPart))), "request_invalid body /meta: syntax", ""},
		// The order: the reading, the names in the order of the body, the
		// schema.
		{"the reading first", mpPost("/upload", mpBody(qty, qty, mpField("note", "\xff"))), "request_invalid body: utf8", ""},
		{"the names in the order of the body", mpPost("/upload", mpBody(mpFile("qty", "1"), mpField("file", "x"))), "request_invalid body /qty: filename", ""},
		{"repeated before filename", mpPost("/upload", mpBody(qty, mpFile("qty", "1"))), "request_invalid body /qty: repeated", ""},
		{"alias before filename", mpPost("/upload", mpBody(qty, mpFile("Note", "1"))), "request_invalid body /note: alias", ""},
		{"filename before contentType", mpPost("/upload", mpBody(qty, mpField("image", "1", "Content-Type: text/csv"))), "request_invalid body /image: filename", ""},
		{"contentType before charset", mpPost("/upload", mpBody(qty, mpField("meta", "{}", "Content-Type: text/plain; charset=us-ascii"))), "request_invalid body /meta: contentType", ""},
		{"charset before methodOverride", mpPost("/upload", mpBody(mpField("_charset_", "us-ascii"), mpField("_method", "D\u00e9LETE"))), "request_invalid body: charset", ""},
		{"the names before the schema", mpPost("/upload", mpBody(mpField("qty", "11"), mpField("_method", "PUT"))), "request_invalid body /_method: methodOverride", ""},
		// A key without a schema gets the reading, the charsets and
		// methodOverride.
		{"a key without a schema", mpPost("/raw", mpBody(mpField("a", "1"), mpField("a", "2"), mpFile("a", "x"))), "pass", "POST /raw"},
		{"a key without a schema, the reading", mpPost("/raw", mpBody(mpField("a", "\xff"))), "request_invalid body: utf8", ""},
		{"a key without a schema, a charset", mpPost("/raw", mpBody(mpField("a", "1", "Content-Type: text/plain; charset=utf-7"))), "request_invalid body: charset", ""},
		{"a key without a schema, a method override", mpPost("/raw", mpBody(mpField("_method", "DELETE"))), "request_invalid body /_method: methodOverride", ""},
		{"a key without a schema, a boundary", send("POST", "/raw", oasload.MultipartType, "--b--"), CodeMediaType, ""},
		// Keys of other kinds.
		{"a wildcard checks the media type only", mpPost("/any", "no multipart body"), "pass", "POST /any"},
		{"a key of JSON and multipart", mpPost("/mixed", mpBody(mpField("a", "4"))), "request_invalid body /a: maximum", ""},
		{"a query name of a multipart body", mpPost("/upload?note=x", mpBody(qty)), "request_invalid body /note: alias", ""},
		// The example of the Encoding Object of OpenAPI 3.0.3.
		{"the example", mpPost("/example", mpBody(
			mpField("id", "8d7c1f04-35b6-4f5b-9a3d-0c1e2f3a4b5c"),
			mpField("historyMetadata", "<meta/>", "Content-Type: application/xml; charset=utf-8"),
			mpFile("profileImage", "\x89PNG", "Content-Type: image/png"),
		)), "pass", "POST /example"},
		{"the example, no image", mpPost("/example", mpBody(
			mpField("id", "8d7c1f04-35b6-4f5b-9a3d-0c1e2f3a4b5c"),
			mpField("historyMetadata", "<meta/>", "Content-Type: application/xml"),
		)), "request_invalid body /profileImage: required", ""},
		{"the example, an address as JSON", mpPost("/example", mpBody(
			mpField("id", "8d7c1f04-35b6-4f5b-9a3d-0c1e2f3a4b5c"), mpField("address", "[]", jsonPart),
			mpField("historyMetadata", "<meta/>", "Content-Type: application/xml"),
			mpFile("profileImage", "\x89PNG", "Content-Type: image/png"),
		)), "request_invalid body /address: type", ""},
	})
}

// slicesRepeat gives n copies of s.
func slicesRepeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

// The names that patternProperties and unevaluatedProperties of 3.1 cover
// are read by their schemas, and take what those take.
func TestCheckMultipartPatterns(t *testing.T) {
	c := checkerOf(t, mpDocument("3.1"), "")
	for _, x := range []struct {
		name string
		r    Request
		want string
	}{
		{"a pattern", mpPost("/patterns", mpBody(mpField("n-1", "5"), mpField("a", "1"))), "pass"},
		{"a pattern, a value", mpPost("/patterns", mpBody(mpField("n-1", "6"))), "request_invalid body: patternProperties"},
		{"a pattern twice", mpPost("/patterns", mpBody(mpField("n-1", "1"), mpField("n-1", "1"))), "request_invalid body: repeated"},
		{"a pattern of an array", mpPost("/patterns", mpBody(mpField("l-1", "1"), mpField("l-1", "2"))), "pass"},
		{"a pattern of an array, an item", mpPost("/patterns", mpBody(mpField("l-1", "1"), mpField("l-1", "x"))), "request_invalid body: patternProperties"},
		{"a file for a pattern", mpPost("/patterns", mpBody(mpFile("x-1", "a"))), "pass"},
		{"a field for a file pattern", mpPost("/patterns", mpBody(mpField("x-1", "a"))), "request_invalid body: filename"},
		{"a file for an integer pattern", mpPost("/patterns", mpBody(mpFile("n-1", "1"))), "request_invalid body: filename"},
		{"a declared name that a pattern covers", mpPost("/patterns", mpBody(mpField("n-0", "6"))), "request_invalid body /n-0: maximum"},
		{"a declared name that a pattern covers takes a field", mpPost("/patterns", mpBody(mpFile("n-0", "1"))), "request_invalid body /n-0: filename"},
		{"a JSON part for an object pattern", mpPost("/patterns", mpBody(mpField("o-1", "{}", jsonPart))), "pass"},
		{"a field for an object pattern", mpPost("/patterns", mpBody(mpField("o-1", "{}"))), "request_invalid body: contentType"},
		{"a JSON part for an integer pattern", mpPost("/patterns", mpBody(mpField("n-1", "1", jsonPart))), "request_invalid body: contentType"},
		{"a file of unevaluatedProperties", mpPost("/unevaluated", mpBody(mpField("a", "1"), mpFile("x", "\x89PNG"))), "pass"},
		{"a field of unevaluatedProperties", mpPost("/unevaluated", mpBody(mpField("x", "1"))), "request_invalid body: filename"},
	} {
		if _, got := outcome(t, c, x.r); got != x.want {
			t.Errorf("%s: %s, want %s", x.name, got, x.want)
		}
	}
}

// The switches of the configuration (spec 010, Policies): aliasNames,
// methodOverride and undeclaredFields hold for multipart bodies as for
// forms.
func TestCheckMultipartOptions(t *testing.T) {
	cs := mpCheckers(t)
	qty := mpField("qty", "1")
	for _, c := range []struct {
		name string
		o    Options
		r    Request
		want string
	}{
		{"rules.alias: allow", Options{AllowAlias: true}, mpPost("/upload", mpBody(qty, mpField("Note", "abcdefgh"))), "pass"},
		{"rules.alias: allow, a query name", Options{AllowAlias: true}, mpPost("/upload?note=x", mpBody(qty)), "pass"},
		{"rules.methodOverride: allow", Options{AllowMethodOverride: true}, mpPost("/upload", mpBody(qty, mpField("_method", "DELETE"))), "pass"},
		{"rules.charset: reject, the charset of a part", Options{}, mpPost("/upload", mpBody(qty, mpField("note", "abc", "Content-Type: text/plain; charset=utf-7"))), "request_invalid body /note: charset"},
		{"rules.charset: allow, the charset of a part", Options{AllowCharset: true}, mpPost("/upload", mpBody(qty, mpField("note", "abc", "Content-Type: text/plain; charset=utf-7"))), "pass"},
		{"rules.charset: allow, a part beyond ASCII under us-ascii", Options{AllowCharset: true}, mpPost("/upload", mpBody(qty, mpField("note", "\u00e9", "Content-Type: text/plain; charset=us-ascii"))), "pass"},
		{"rules.charset: allow, the charset of the body", Options{AllowCharset: true}, mpPost("/upload", mpBody(qty, mpField("note", "\u00e9")), "charset=us-ascii"), "pass"},
		{"rules.repeated: allow, a part twice", Options{AllowRepeated: true}, mpPost("/upload", mpBody(qty, mpField("qty", "2"))), "pass"},
		{"rules.repeated: allow, a later part", Options{AllowRepeated: true}, mpPost("/upload", mpBody(qty, mpField("qty", "99"))), "request_invalid body /qty: maximum"},
		{"rules.repeated: allow, a later part of additionalProperties", Options{AllowRepeated: true}, mpPost("/open", mpBody(mpField("x", "true"), mpField("x", "1"))), "request_invalid body: additionalProperties"},
		{"rules.repeated: allow, a part sent once keeps its value", Options{AllowRepeated: true}, mpPost("/upload", mpBody(qty, mpField("note", "abc"), mpField("qty", "2"))), "pass"},
		{"rules.undeclaredField: reject, declared", Options{RejectUndeclaredField: true}, mpPost("/upload", mpBody(qty, mpFile("file", "x"), mpField("meta", "{}", jsonPart))), "pass"},
		{"rules.undeclaredField: reject", Options{RejectUndeclaredField: true}, mpPost("/upload", mpBody(qty, mpField("role", "admin"))), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, a file", Options{RejectUndeclaredField: true}, mpPost("/upload", mpBody(qty, mpFile("role", "admin"))), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, before the schema", Options{RejectUndeclaredField: true}, mpPost("/upload", mpBody(mpField("qty", "99"), mpField("role", "admin"))), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, _charset_", Options{RejectUndeclaredField: true}, mpPost("/upload", mpBody(qty, mpField("_charset_", "utf-8"))), "request_invalid body: undeclaredField"},
		{"rules.undeclaredField: reject, additionalProperties decides", Options{RejectUndeclaredField: true}, mpPost("/open", mpBody(mpField("x", "true"))), "pass"},
		{"rules.undeclaredField: reject, no schema", Options{RejectUndeclaredField: true}, mpPost("/raw", mpBody(mpField("role", "admin"))), "pass"},
		{"rules.undeclaredField: allow", Options{}, mpPost("/upload", mpBody(qty, mpField("role", "admin"))), "pass"},
	} {
		for _, version := range []string{"3.0", "3.1"} {
			if _, got := outcome(t, cs[version].With(c.o), c.r); got != c.want {
				t.Errorf("%s (%s): %s, want %s", c.name, version, got, c.want)
			}
		}
	}
}

// Cost reads a multipart body and reserves 512 bytes for each part, 3 for
// each byte of the body but those of its files, and 128 for each value of
// a JSON part; a key without a schema reserves nothing beyond the reading,
// and a fault of the reading gives no reserve.
func TestCheckMultipartCost(t *testing.T) {
	c := checkerOf(t, mpDocument("3.1"), "")
	meta := `{"lang":"de"}`
	file := strings.Repeat("x", 1000)
	for _, x := range []struct {
		r Request
		// parts and files, the bytes of the files, for a body that
		// reserves; json are the values of its JSON parts.
		reserves                   bool
		values, parts, files, json int64
		want                       string
	}{
		{mpPost("/upload", mpBody(mpField("qty", "1"), mpFile("file", file), mpField("meta", meta, jsonPart))), true, 1 + 4, 3, 1000, 4, "pass"},
		{mpPost("/upload", mpBody(mpFile("file", file))), true, 0, 1, 1000, 0, "pass"},
		{mpPost("/upload", mpBody(mpField("qty", "12")), "charset=us-ascii"), true, 1, 1, 0, 0, "pass"},
		{mpPost("/upload", "--b--"), true, 0, 0, 0, 0, "pass"},
		{mpPost("/raw", mpBody(mpField("a", "1"))), false, 0, 0, 0, 0, "pass"},
		{mpPost("/upload", mpBody(mpField("qty", "\xff"))), false, 0, 0, 0, 0, "request_invalid body: utf8"},
		{mpPost("/upload", mpBody(mpField("qty", "\u00e9")), "charset=us-ascii"), false, 0, 0, 0, 0, charset415},
		{send("POST", "/upload", oasload.MultipartType, "--b--"), false, 0, 0, 0, 0, CodeMediaType},
	} {
		want := Reserve{}
		if x.reserves {
			want = Reserve{x.values, 512*x.parts + 3*(int64(len(x.r.Body))-x.files) + 128*x.json}
		}
		_, cost, v := c.Cost(&x.r)
		if got := describe(t, v); cost != want || got != x.want {
			t.Errorf("%q: Cost = %+v, %s; want %+v, %s", x.r.Body, cost, got, want, x.want)
		}
	}
}

// The work bound of a multipart body counts a field as one value, a JSON
// part as the values of its scan, and the bytes of both, never those of a
// file (spec 010, Work per request); the names spend it on the keys of
// patternProperties.
func TestCheckMultipartWork(t *testing.T) {
	floor, perValue := bodyWorkFloor, bodyWorkPerValue
	t.Cleanup(func() { bodyWorkFloor, bodyWorkPerValue = floor, perValue })
	bodyWorkFloor, bodyWorkPerValue = 0, 1
	c := checkerOf(t, mpDocument("3.1"), "")
	// The schemas of /patterns meet a field n-1 for some units: the bound
	// of one field with a short value ends before them, and the units of
	// a file do not lift it.
	small := mpPost("/patterns", mpBody(mpField("n-1", "1")))
	if _, got := outcome(t, c, small); got != "request_too_complex body: schemas" {
		t.Errorf("one field: %s", got)
	}
	withFile := mpPost("/patterns", mpBody(mpField("n-1", "1"), mpFile("x-1", strings.Repeat("x", 1<<16))))
	if _, got := outcome(t, c, withFile); got != "request_too_complex body: schemas" {
		t.Errorf("one field and a file: %s", got)
	}
	members := make([]string, 200)
	for i := range members {
		members[i] = fmt.Sprintf(`"a%d":1`, i)
	}
	withJSON := mpPost("/patterns", mpBody(mpField("n-1", "1"), mpField("o-1", "{"+strings.Join(members, ",")+"}", jsonPart)))
	if _, got := outcome(t, c, withJSON); got != "pass" {
		t.Errorf("one field and a JSON part: %s", got)
	}
}

// A JSON part whose name no schema covers is not decoded: nothing checks
// its value, so it holds a placeholder in the object.
func TestCheckMultipartUncovered(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("counts allocations")
	}
	c := checkerOf(t, mpDocument("3.1"), "")
	r := mpPost("/upload", mpBody(mpField("qty", "1"), mpField("other", "["+strings.Repeat("1,", 9999)+"1]", jsonPart)))
	allocs := testing.AllocsPerRun(5, func() {
		if _, v, err := c.Check(context.Background(), &r); v != nil || err != nil {
			t.Fatal(v, err)
		}
	})
	if allocs > 1000 {
		t.Errorf("%v allocations for a JSON part of 10,000 items that no schema covers", allocs)
	}
}

// The memory that the check of a multipart body of 100 small parts needs
// stays a tenth below what Cost reserves, 512 bytes for each part and 3
// for each byte (spec 010, Memory): what the parts, the names and the object
// hold before the schema, once collected, and all that the schema
// allocates on top. Such a check is too short for the peak of the heap to
// be sampled (heapPeak), so the test keeps what 50 checks build and counts
// what the schema allocates. Run with -v to see the numbers.
func TestCheckMultipartMemory(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures memory")
	}
	// The parts have the fewest bytes of headers, so the bytes reserve
	// least for them.
	many := func(part func(i int) string) string {
		parts := make([]string, mimeparts.MaxParts)
		for i := range parts {
			parts[i] = part(i)
		}
		return mpBody(parts...)
	}
	field := func(name, data string, headers ...string) string {
		return mpPart(data, append([]string{"content-disposition:form-data;name=" + name}, headers...)...)
	}
	file := func(name string) string { return mpPart("x", "content-disposition:form-data;name="+name+";filename=f") }
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	allocated := func() uint64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.TotalAlloc
	}
	const checks = 50
	for _, version := range []string{"3.0", "3.1"} {
		c := checkerOf(t, fmt.Sprintf(memoryPartsDoc, version), "")
		for _, shape := range []struct{ name, body string }{
			{"files", many(func(int) string { return file("files") })},
			{"items", many(func(int) string { return field("notes", "x") })},
			{"JSON items", many(func(int) string { return field("rows", `{"a":1}`, "content-type:application/json") })},
			{"names no schema covers", many(func(i int) string { return field(fmt.Sprintf("o%d", i), "x") })},
			{"files no schema covers", many(func(i int) string { return file(fmt.Sprintf("o%d", i)) })},
		} {
			r := mpPost("/parts", shape.body)
			_, cost, v := c.Cost(&r)
			f, pv, err := c.prepare(&r)
			if v != nil || pv != nil || err != nil {
				t.Fatalf("%s %s: %s, %s, %v", version, shape.name, describe(t, v), describe(t, pv), err)
			}
			// As checkParts does, up to the schema.
			var kept []any
			objects := make([]map[string]any, checks)
			before := heap()
			for i := range checks {
				parts, v := readParts(r.Body, f.boundary, f.ascii, false, f.parts)
				if v != nil {
					t.Fatalf("%s %s: %s", version, shape.name, describe(t, v))
				}
				values, n := partsWork(parts)
				fc := c.newFieldCheck(f.parts, f.method, workBound(values, n))
				if v := fc.fields(func(fn func(name, value []byte, p *formPart) bool) {
					for i := range parts {
						if !fn(parts[i].name, parts[i].data, &parts[i]) {
							return
						}
					}
				}); v != nil {
					t.Fatalf("%s %s: %s", version, shape.name, describe(t, v))
				}
				obj, v := fc.object()
				if v != nil {
					t.Fatalf("%s %s: %s", version, shape.name, describe(t, v))
				}
				kept = append(kept, parts, fc)
				objects[i] = obj
			}
			live := (heap() - before) / checks
			runtime.KeepAlive(kept)
			start := allocated()
			for _, obj := range objects {
				work := int64(1 << 30)
				if v, err := c.bodies.validate(context.Background(), f.parts.Schema, f.parts.On, obj, &work); v != nil || err != nil {
					t.Fatalf("%s %s: %s, %v", version, shape.name, describe(t, v), err)
				}
			}
			schema := (allocated() - start) / checks
			t.Logf("%s %-22s %5d bytes before the schema and %5d by it, %3d per part; reserved %5d, %3.0f %%", version, shape.name, live, schema, (live+schema)/mimeparts.MaxParts, cost.Bytes, 100*float64(live+schema)/float64(cost.Bytes))
			if int64(live+schema) > cost.Bytes*9/10 {
				t.Errorf("%s %s needed %d bytes; it reserves %d, of which it may use nine tenths", version, shape.name, live+schema, cost.Bytes)
			}
		}
	}
}
