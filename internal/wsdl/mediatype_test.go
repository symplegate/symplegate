package wsdl

import (
	"fmt"
	"mime"
	"slices"
	"strings"
	"testing"
)

// mediaTypeString writes a parsed media type for a test: the type, then
// each parameter as name=value with its quoted pairs removed.
func mediaTypeString(m mediaType) string {
	var b strings.Builder
	b.WriteString(m.typ + "/" + m.sub)
	for i := range m.n {
		fmt.Fprintf(&b, ";%s=%s", m.params[i].name, m.params[i].text())
	}
	if m.more {
		b.WriteString(";...")
	}
	return b.String()
}

// manyParams is n parameters a1=1 to an=1.
func manyParams(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "; a%d=1", i)
	}
	return b.String()
}

func TestParseMediaType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"text/xml", "text/xml"},
		{"  Text/XML  ", "Text/XML"},
		{"text/xml;charset=utf-8", "text/xml;charset=utf-8"},
		{"text/xml ;\tcharset=utf-8 ; action=\"urn:a\" ", "text/xml;charset=utf-8;action=urn:a"},
		{"text/xml; charset=utf-8;", "text/xml;charset=utf-8"},
		{"text/xml;", "text/xml"},
		{`text/xml; action="a \"b\" \\ c"`, `text/xml;action=a "b" \ c`},
		{`text/xml; action=""`, "text/xml;action="},
		{"text/xml; action=\"caf\xc3\xa9\"", "text/xml;action=caf\xc3\xa9"},
		{"text/xml; action*=utf-8''x", "text/xml;action*=utf-8''x"},

		{"", ""},
		{"text", ""},
		{"text/", ""},
		{"/xml", ""},
		{"text/xml/x", ""},
		{"text /xml", ""},
		{"text/xml charset=utf-8", ""},
		{"text/xml;;", ""},
		{"text/xml; ;", ""},
		{"text/xml; charset", ""},
		{"text/xml; charset=", ""},
		{"text/xml; charset =utf-8", ""},
		{"text/xml; charset= utf-8", ""},
		{"text/xml; action=urn:a", ""},
		{"text/xml; action=\"urn:a", ""},
		{`text/xml; action="\a"`, ""},
		{`text/xml; action="a\`, ""},
		{"text/xml; action=\"a\x01\"", ""},
		{"text/xml; action=\"a\x7f\"", ""},
		{"text/xml; action=a, text/xml", ""},
		{"text/xml; action=a; ACTION=b", ""},
		{"text/{xml}", ""},
		{"text/xml\n", ""},
		{"\u00a0text/xml", ""},
	}
	for _, c := range cases {
		m, ok := parseMediaType(c.in)
		got := ""
		if ok {
			got = mediaTypeString(m)
		}
		if got != c.want {
			t.Errorf("parseMediaType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	m, ok := parseMediaType("multipart/related" + manyParams(17))
	if !ok || !m.more || m.n != maxParams || m.paramRule(multipartParams, multipartNested) != ruleUnknownParameter {
		t.Errorf("17 parameters: ok %v, more %v, n %d", ok, m.more, m.n)
	}
}

// TestParseRule: a name twice in a header of valid form is
// repeatedParameter, and every other header that does not parse is
// syntax, also one with a name twice and a fault of the grammar after it.
func TestParseRule(t *testing.T) {
	cases := []struct{ in, want string }{
		{"text/xml; action=a; ACTION=b", ruleRepeatedParameter},
		{"text/xml; charset=utf-8; charset=utf-8", ruleRepeatedParameter},
		{"text/xml; a=1; b=2; A=3; b=4", ruleRepeatedParameter},
		{"text/xml; a=1; a=1;", ruleRepeatedParameter},
		{"text/xml; a=1; a=1; b", ruleSyntax},
		// A later name is compared with the first maxParams only.
		{"text/xml; z=1" + manyParams(15) + "; Z=2", ruleRepeatedParameter},
		{"text/xml; a=1; a=1; b=\"x", ruleSyntax},
		{"text/xml; a=1; A=1, text/xml", ruleSyntax},
		{"text/xml; a", ruleSyntax},
		{"text", ruleSyntax},
	}
	for _, c := range cases {
		m, ok := parseMediaType(c.in)
		if ok || m.parseRule() != c.want {
			t.Errorf("parseMediaType(%q): ok %v, rule %q, want %q", c.in, ok, m.parseRule(), c.want)
		}
		var view mediaType
		if scanMediaType([]byte(c.in), &view) || view.parseRule() != c.want {
			t.Errorf("scanMediaType(%q): rule %q, want %q", c.in, view.parseRule(), c.want)
		}
	}
	if m, ok := parseMediaType("text/xml; a=1; b=1"); !ok || m.repeated {
		t.Errorf("two names: ok %v, repeated %v", ok, m.repeated)
	}
}

// The rules of design 4.2 on media types that parse.
func TestParamRule(t *testing.T) {
	soap := []struct{ in, want string }{
		{"text/xml", ""},
		{"text/xml; charset=UTF-8; action=\"urn:a\"", ""},
		{"text/xml; charset=\"Utf-8\"; Action=\"urn:a\"", ""},
		// The name charset in lower case, and every charset= of the raw
		// text utf-8, also in a value (decided, Andreas, 2026-12-28).
		{"text/xml; Charset=\"utf-8\"; Action=\"urn:a\"", ruleCharsetCase},
		{"text/xml; CHARSET=utf-8", ruleCharsetCase},
		{"text/xml; CHARSET=latin1", ruleCharsetCase},
		{"text/xml; action=\"urn:a;charset=JIS\"; Charset=utf-8", ruleCharsetCase},
		{"text/xml; action=\"urn:a;charset=JIS\"; charset=latin1", ruleCharset},
		{"text/xml; action=\"urn:a;charset=JIS\"; charset=utf-8", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;CharSet=JIS\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:xcharset=JIS\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;charset=\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;charset= utf-8\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;charset=utf-8x\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;charset=utf-8:x\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;charset=utf-16\"", ruleCharsetInValue},
		{"text/xml; action=\"urn:a;CHARSET=UTF-8\"; charset=utf-8", ""},
		{"text/xml; action=\"urn:a;charset=utf-8 x\"", ""},
		{"text/xml; action=\"urn:charset=utf-8\"", ""},
		{"text/xml; charset=utf-8; action=\"urn:charset=utf-8;x\"", ""},
		{"text/xml; action=\"urn:a;action=b\"", ruleActionInValue},
		{"text/xml; action=\"action=b\"", ruleActionInValue},
		{"text/xml; charset=\"utf-8 action =b\"", ruleActionInValue},
		{"text/xml; charset=\"utf-8 ACTION\t=b\"", ruleActionInValue},
		{"text/xml; xaction=b", ruleUnknownParameter},
		{"text/xml; actionx=b", ruleUnknownParameter},
		{"text/xml; xaction=b; action=\"action=b\"", ruleUnknownParameter},
		{"text/xml; action=\"actionx\"", ""},
		{"text/xml; action=\"action\"", ""},
		{"text/xml; action=\"urn:action-x\"", ""},
		{"text/xml; boundary=b", ruleUnknownParameter},
		{"text/xml; type=b", ruleUnknownParameter},
		{"text/xml; action*=utf-8''x", ruleEncoded},
		{"text/xml; action*0=x", ruleEncoded},
		{"text/xml; other=1; action*=utf-8''x", ruleEncoded},
		{"text/xml; charset=iso-8859-1", ruleCharset},
		{"text/xml; charset=utf8", ruleCharset},
		{"text/xml; charset=\"utf\\\\-8\"", ruleCharset},
		{"text/xml; charset=utf-8" + manyParams(16), ruleUnknownParameter},
		{"text/xml; charset*=x" + manyParams(16), ruleUnknownParameter},
		{"text/xml" + manyParams(16) + "; z=1; z=2", ruleUnknownParameter},
	}
	for _, c := range soap {
		m, ok := parseMediaType(c.in)
		if !ok {
			t.Errorf("%q does not parse", c.in)
			continue
		}
		if got := m.paramRule(soapParams, nil); got != c.want {
			t.Errorf("SOAP %q: rule %q, want %q", c.in, got, c.want)
		}
	}
	const mp = "multipart/related; type=\"application/xop+xml\"; boundary=b"
	multipart := []struct{ in, want string }{
		{mp, ""},
		{mp + "; start=\"<root>\"; start-info=\"application/soap+xml; action=\\\"urn:a\\\"\"; action=\"urn:a\"", ""},
		{mp + "; startinfo=\"text/xml\"", ""},
		{mp + "; start-info=\"application/soap+xml; charset=utf-8\"", ""},
		{mp + "; start-info=\"application/soap+xml; charset=utf-16\"", ruleCharset},
		{mp + "; start-info=\"application/soap+xml; CHARSET=utf-8\"", ruleCharsetCase},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"UTF-8\\\"\"", ""},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"utf-16\\\"\"", ruleCharset},
		{mp + "; start-info=\"application/soap+xml; action=\\\"a;charset=x\\\"\"", ruleCharsetInValue},
		{mp + "; start=\"charset=JIS_X0201\"", ruleCharsetInValue},
		{mp + "; start=\"<charset=utf-8>\"", ruleCharsetInValue},
		{mp + "; start=\"<root>\"; action=\"urn:a;Charset=JIS\"", ruleCharsetInValue},
		{"multipart/related; type=\"application/xop+xml\"; boundary=\"charset=JIS_X0201\"", ruleCharsetInValue},
		{"multipart/related; type=\"application/xop+xml\"; boundary=\"charset=utf-8\"", ""},
		{mp + "; start-info=\"application/soap+xml; xaction=\\\"urn:a\\\"\"", ruleUnknownParameter},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"action=x\\\"\"", ruleActionInValue},
		{mp + "; start-info=\"application/soap+xml; boundary=x\"", ruleUnknownParameter},
		{mp + "; start-info=\"application/soap+xml; action*=x\"", ruleEncoded},
		{mp + "; start-info=\"application\"", ruleSyntax},
		{mp + "; start-info=\"application/soap+xml; action=urn:a\"", ruleSyntax},
		{mp + "; start-info=\"application/soap+xml; action=a; Action=b\"", ruleRepeatedParameter},
		{mp + "; start-info=\"application/soap+xml; action=a; Action=b; c\"", ruleSyntax},
		{mp + "; start=\"action=x\"", ruleActionInValue},
		{mp + "; charset=utf-8", ruleUnknownParameter},
		{mp + "; start*=x", ruleEncoded},
	}
	for _, c := range multipart {
		m, ok := parseMediaType(c.in)
		if !ok {
			t.Errorf("%q does not parse", c.in)
			continue
		}
		if got := m.paramRule(multipartParams, multipartNested); got != c.want {
			t.Errorf("multipart %q: rule %q, want %q", c.in, got, c.want)
		}
	}
	// The root part of MTOM: a nested media type counts before the
	// charset of its own level.
	root := []struct{ in, want string }{
		{"application/xop+xml; charset=utf-8; type=\"text/xml\"", ""},
		{"application/xop+xml; CHARSET=utf-8; type=\"text/xml\"", ruleCharsetCase},
		{"application/xop+xml; CHARSET=utf-8; type=\"text/xml; charset=latin1\"", ruleCharset},
		{"application/xop+xml; charset=latin1; type=\"text/xml; Charset=utf-8\"", ruleCharsetCase},
	}
	for _, c := range root {
		m, ok := parseMediaType(c.in)
		if !ok {
			t.Errorf("%q does not parse", c.in)
			continue
		}
		if got := m.paramRule(rootParams, rootNested); got != c.want {
			t.Errorf("root %q: rule %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSOAPActionValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{`"urn:a"`, "urn:a"},
		{`urn:a`, "urn:a"},
		{` "urn:a"` + "\t", "urn:a"},
		{`""`, ""},
		{``, ""},
		{`"`, `"`},
		{`"urn:a`, `"urn:a`},
		{`'urn:a'`, `'urn:a'`},
		{`""urn:a""`, `"urn:a"`},
		{`"a","b"`, `a","b`},
	}
	for _, c := range cases {
		if got := soapActionValue(c.in); got != c.want {
			t.Errorf("soapActionValue(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWSDLQuery(t *testing.T) {
	// A first key singleWsdl with a value or a key after it asks for
	// nothing and is singleWsdl.
	single := []string{"/a/b.svc?singlewsdl=x=y", "/s?singleWsdl=", "/s?singleWsdl&x", "/s?singleWsdl&", "/s?singleWsdl=/axis2/services/Admin/deleteAll", "/s?SINGLEWSDL=1&wsdl"}
	yes := []string{"/s?wsdl", "/s?WSDL", "/s?Wsdl=", "/s?wsdl=wsdl0", "/s?singleWsdl", "/a/b.svc?singlewsdl", "/s?SINGLEWSDL", "/s?xsd=1", "/s?XSD=schema1.xsd", "/s?wsdl&x", "/s?wsdl=a;b",
		"/s?wsdl&singleWsdl=x"}
	// Axis2 splits a query only at "&", so for it the first key of
	// "?wsdl;x" is "wsdl;x", and it runs the operation of the path.
	// singleWsdl counts only as the whole query (decided, Andreas,
	// 2026-12-29).
	no := []string{"/s", "/s?", "/s?x&wsdl", "/s?%77sdl", "/s?wsdlx", "/s?w%73dl", "/s?wsd", "/s?wſdl", "/s?xſd", "/s?wsdl0", "/wsdl", "/s?=wsdl", "/s? wsdl",
		"/s?wsdl;x", "/s?wsdl;", "/s?xsd;=1", "/s?wsdl;x&confirm=true", "/s?;wsdl",
		"/a/b.svc?singlewsdl=x=y", "/s?singleWsdl=", "/s?singleWsdl&x", "/s?singleWsdl&", "/s?singleWsdl=/axis2/services/Admin/deleteAll", "/s?SINGLEWSDL=1&wsdl", "/s?singleWsdl?x", "/s?singleWsdl;x", "/s?singleWsdl#x", "/s?x&singleWsdl", "/s?ſinglewsdl"}
	for _, p := range yes {
		if asks, s := wsdlQuery(p); !asks || s {
			t.Errorf("%q is no WSDL request", p)
		}
	}
	for _, p := range no {
		if asks, s := wsdlQuery(p); asks || s != slices.Contains(single, p) {
			t.Errorf("%q: asks %v, singleWsdl %v", p, asks, s)
		}
	}
	for _, p := range single {
		if !slices.Contains(no, p) {
			t.Errorf("%q is not among the paths that ask for no WSDL", p)
		}
	}
}

func TestAsciiEqualFold(t *testing.T) {
	if !asciiEqualFold("Content-Type", "content-type") || asciiEqualFold("ſoapaction", "soapaction") || asciiEqualFold("\u212a", "k") || asciiEqualFold("a", "ab") {
		t.Error("asciiEqualFold")
	}
	// The header is a list: each coding counts, and an empty one names none.
	if !identityEncoding(" Identity\t") || !identityEncoding("identity, IDENTITY") || !identityEncoding("identity,,") || !identityEncoding("") ||
		identityEncoding("identity, gzip") || identityEncoding("gzip,identity") || identityEncoding("ıdentity") {
		t.Error("identityEncoding")
	}
}

// FuzzMediaType compares the parser with mime.ParseMediaType (design 4.2):
// every media type ours accepts without an encoded parameter has the same
// type and parameters there. Go is the more lenient: it accepts what ours
// refuses, never the other way.
func FuzzMediaType(f *testing.F) {
	for _, s := range []string{
		"text/xml", "text/xml; charset=utf-8", `application/soap+xml; action="urn:a \"b\""; charset=UTF-8;`,
		`multipart/related; type="application/xop+xml"; boundary="uuid:1"; start="<root>"; start-info="application/soap+xml"`,
		"text/xml; action*=utf-8''x", "  text/xml ; a=b ; ", "text/xml;a=\"\xff\"", "text/xml; A=1; a=2",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		m, ok := parseMediaType(s)
		// The scan of a view of the body reads as the parser does.
		var view mediaType
		if scanMediaType([]byte(s), &view) != ok || view.repeated != m.repeated || ok && (view.n != m.n || view.more != m.more || view.encoded != m.encoded) {
			t.Fatalf("%q: the scan of the bytes differs from the parser", s)
		}
		if !ok || m.more {
			return
		}
		for i := range m.n {
			if strings.IndexByte(m.params[i].name, '*') >= 0 {
				return
			}
		}
		typ, params, err := mime.ParseMediaType(s)
		if err != nil {
			t.Fatalf("ours accepts %q, Go refuses it: %v", s, err)
		}
		if want := strings.ToLower(m.typ + "/" + m.sub); typ != want {
			t.Fatalf("%q: Go reads the type %q, ours %q", s, typ, want)
		}
		if len(params) != m.n {
			t.Fatalf("%q: Go reads %d parameters, ours %d", s, len(params), m.n)
		}
		for i := range m.n {
			p := m.params[i]
			if got, ok := params[strings.ToLower(p.name)]; !ok || got != p.text() {
				t.Fatalf("%q: Go reads %s=%q, ours %q", s, p.name, got, p.text())
			}
		}
	})
}

// TestASCII checks the scan for a byte of 0x80 or more, which makes the
// charset parameter required: at every place of bodies up to 17 bytes, in
// the words of eight bytes and in the rest.
func TestASCII(t *testing.T) {
	for n := range 18 {
		b := []byte(strings.Repeat("a", n))
		if !ascii(b) {
			t.Errorf("%d bytes of ASCII", n)
		}
		for i := range n {
			for _, c := range []byte{0x80, 0xc3, 0xff} {
				b[i] = c
				if ascii(b) {
					t.Errorf("%d bytes with %#x at %d", n, c, i)
				}
			}
			b[i] = 0x7f
			if !ascii(b) {
				t.Errorf("%d bytes with DEL at %d", n, i)
			}
			b[i] = 'a'
		}
	}
}
