package wsdl

import (
	"fmt"
	"mime"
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
	if !ok || !m.more || m.n != maxParams || m.paramRule(multipartParams, multipartNested) != ruleParameter {
		t.Errorf("17 parameters: ok %v, more %v, n %d", ok, m.more, m.n)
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
		{"text/xml; Charset=\"utf-8\"; Action=\"urn:a\"", ruleCharset},
		{"text/xml; CHARSET=utf-8", ruleCharset},
		{"text/xml; action=\"urn:a;charset=JIS\"; charset=utf-8", ruleCharset},
		{"text/xml; action=\"urn:a;CharSet=JIS\"", ruleCharset},
		{"text/xml; action=\"urn:xcharset=JIS\"", ruleCharset},
		{"text/xml; action=\"urn:a;charset=\"", ruleCharset},
		{"text/xml; action=\"urn:a;charset= utf-8\"", ruleCharset},
		{"text/xml; action=\"urn:a;charset=utf-8x\"", ruleCharset},
		{"text/xml; action=\"urn:a;charset=utf-8:x\"", ruleCharset},
		{"text/xml; action=\"urn:a;charset=utf-16\"", ruleCharset},
		{"text/xml; action=\"urn:a;CHARSET=UTF-8\"; charset=utf-8", ""},
		{"text/xml; action=\"urn:a;charset=utf-8 x\"", ""},
		{"text/xml; action=\"urn:charset=utf-8\"", ""},
		{"text/xml; charset=utf-8; action=\"urn:charset=utf-8;x\"", ""},
		{"text/xml; action=\"urn:a;action=b\"", ruleParameter},
		{"text/xml; action=\"action=b\"", ruleParameter},
		{"text/xml; charset=\"utf-8 action =b\"", ruleParameter},
		{"text/xml; charset=\"utf-8 ACTION\t=b\"", ruleParameter},
		{"text/xml; xaction=b", ruleParameter},
		{"text/xml; actionx=b", ruleParameter},
		{"text/xml; action=\"actionx\"", ""},
		{"text/xml; action=\"action\"", ""},
		{"text/xml; action=\"urn:action-x\"", ""},
		{"text/xml; boundary=b", ruleParameter},
		{"text/xml; type=b", ruleParameter},
		{"text/xml; action*=utf-8''x", ruleEncoded},
		{"text/xml; action*0=x", ruleEncoded},
		{"text/xml; other=1; action*=utf-8''x", ruleEncoded},
		{"text/xml; charset=iso-8859-1", ruleCharset},
		{"text/xml; charset=utf8", ruleCharset},
		{"text/xml; charset=\"utf\\\\-8\"", ruleCharset},
		{"text/xml; charset=utf-8" + manyParams(16), ruleParameter},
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
		{mp + "; start-info=\"application/soap+xml; CHARSET=utf-8\"", ruleCharset},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"UTF-8\\\"\"", ""},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"utf-16\\\"\"", ruleCharset},
		{mp + "; start=\"charset=JIS_X0201\"", ruleCharset},
		{mp + "; start=\"<charset=utf-8>\"", ruleCharset},
		{mp + "; start=\"<root>\"; action=\"urn:a;Charset=JIS\"", ruleCharset},
		{"multipart/related; type=\"application/xop+xml\"; boundary=\"charset=JIS_X0201\"", ruleCharset},
		{"multipart/related; type=\"application/xop+xml\"; boundary=\"charset=utf-8\"", ""},
		{mp + "; start-info=\"application/soap+xml; xaction=\\\"urn:a\\\"\"", ruleParameter},
		{mp + "; start-info=\"application/soap+xml; charset=\\\"action=x\\\"\"", ruleParameter},
		{mp + "; start-info=\"application/soap+xml; boundary=x\"", ruleParameter},
		{mp + "; start-info=\"application/soap+xml; action*=x\"", ruleEncoded},
		{mp + "; start-info=\"application\"", ruleSyntax},
		{mp + "; start-info=\"application/soap+xml; action=urn:a\"", ruleSyntax},
		{mp + "; start=\"action=x\"", ruleParameter},
		{mp + "; charset=utf-8", ruleParameter},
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
	yes := []string{"/s?wsdl", "/s?WSDL", "/s?Wsdl=", "/s?wsdl=wsdl0", "/s?singleWsdl", "/a/b.svc?singlewsdl", "/s?SINGLEWSDL", "/s?xsd=1", "/s?XSD=schema1.xsd", "/s?wsdl&x", "/s?wsdl=a;b",
		"/s?wsdl&singleWsdl=x"}
	// Axis2 splits a query only at "&", so for it the first key of
	// "?wsdl;x" is "wsdl;x", and it runs the operation of the path.
	// singleWsdl counts only as the whole query (decided, Andreas,
	// 2026-12-29).
	no := []string{"/s", "/s?", "/s?x&wsdl", "/s?%77sdl", "/s?wsdlx", "/s?w%73dl", "/s?wsd", "/s?wſdl", "/s?xſd", "/s?wsdl0", "/wsdl", "/s?=wsdl", "/s? wsdl",
		"/s?wsdl;x", "/s?wsdl;", "/s?xsd;=1", "/s?wsdl;x&confirm=true", "/s?;wsdl",
		"/a/b.svc?singlewsdl=x=y", "/s?singleWsdl=", "/s?singleWsdl&x", "/s?singleWsdl&", "/s?singleWsdl=/axis2/services/Admin/deleteAll", "/s?singleWsdl?x", "/s?singleWsdl;x", "/s?singleWsdl#x", "/s?x&singleWsdl", "/s?ſinglewsdl"}
	for _, p := range yes {
		if !wsdlQuery(p) {
			t.Errorf("%q is no WSDL request", p)
		}
	}
	for _, p := range no {
		if wsdlQuery(p) {
			t.Errorf("%q is a WSDL request", p)
		}
	}
}

func TestAsciiEqualFold(t *testing.T) {
	if !asciiEqualFold("Content-Type", "content-type") || asciiEqualFold("ſoapaction", "soapaction") || asciiEqualFold("\u212a", "k") || asciiEqualFold("a", "ab") {
		t.Error("asciiEqualFold")
	}
	if !identityEncoding(" Identity\t") || identityEncoding("identity, identity") || identityEncoding("") {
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
		if scanMediaType([]byte(s), &view) != ok || ok && (view.n != m.n || view.more != m.more || view.encoded != m.encoded) {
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
