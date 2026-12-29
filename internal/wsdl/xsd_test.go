package wsdl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jacoelho/xsd"
	"github.com/jacoelho/xsd/xsderrors"
)

// testSchema declares the elements of the tests below in urn:t.
const testSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t" targetNamespace="urn:t">
  <xs:element name="getShipment" type="t:GetShipment"/>
  <xs:complexType name="GetShipment">
    <xs:sequence><xs:element name="id" type="t:Id"/></xs:sequence>
  </xs:complexType>
  <xs:simpleType name="Id">
    <xs:restriction base="xs:string"><xs:maxLength value="10"/></xs:restriction>
  </xs:simpleType>
  <xs:element name="ctx">
    <xs:complexType><xs:sequence><xs:element name="user" type="xs:string"/></xs:sequence></xs:complexType>
  </xs:element>
  <xs:element name="n">
    <xs:complexType><xs:sequence><xs:element ref="t:n" minOccurs="0"/></xs:sequence></xs:complexType>
  </xs:element>
  <xs:element name="text" type="xs:string"/>
  <xs:element name="list">
    <xs:complexType><xs:sequence>
      <xs:element name="item" maxOccurs="unbounded">
        <xs:complexType><xs:attribute name="id" type="xs:ID"/></xs:complexType>
      </xs:element>
    </xs:sequence></xs:complexType>
  </xs:element>
  <xs:element name="unique">
    <xs:complexType><xs:sequence><xs:element name="v" type="xs:string" maxOccurs="unbounded"/></xs:sequence></xs:complexType>
    <xs:unique name="values"><xs:selector xpath="v"/><xs:field xpath="."/></xs:unique>
  </xs:element>
</xs:schema>`

// alwaysEmbedded returns the embedded schemas that every compile holds.
func alwaysEmbedded() []Source {
	var out []Source
	for _, w := range wellKnownSchemas {
		if w.join == joinAlways {
			out = append(out, w.source())
		}
	}
	return out
}

func embeddedNamed(t *testing.T, name string) Source {
	t.Helper()
	for _, w := range wellKnownSchemas {
		if w.name == name {
			return w.source()
		}
	}
	t.Fatalf("no embedded schema %s", name)
	return Source{}
}

func mustCompile(t testing.TB, sources ...Source) Schemas {
	t.Helper()
	s, err := CompileSchemas(sources)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return s
}

// testSchemas compiles the embedded schemas with testSchema.
var testSchemas = sync.OnceValues(func() (Schemas, error) {
	return CompileSchemas(append(alwaysEmbedded(), Source{Name: "t.xsd", Data: []byte(testSchema)}))
})

func compiledTestSchemas(t testing.TB) Schemas {
	t.Helper()
	s, err := testSchemas()
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return s
}

// envelope writes a SOAP envelope of version 11 or 12 around header and
// body; a header of "-" leaves the Header element out.
func envelope(version int, header, body string) string {
	ns := nsEnvelope11
	if version == 12 {
		ns = nsEnvelope12
	}
	h := ""
	if header != "-" {
		h = "<s:Header>" + header + "</s:Header>"
	}
	return `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:t" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
		h + "<s:Body>" + body + "</s:Body></s:Envelope>"
}

// check runs one message with limits that fit it.
func check(t testing.TB, s Schemas, msg string) *SchemaError {
	t.Helper()
	got, err := s.Validate(context.Background(), strings.NewReader(msg), Limits{
		StreamBytes:     int64(len(msg)),
		LongestToken:    int64(len(msg)),
		IdentityEntries: 1024,
	})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	return got
}

// verdict writes a result as "kind rule /path", "valid" for none.
func verdict(e *SchemaError) string {
	if e == nil {
		return "valid"
	}
	kind := map[ErrorKind]string{Invalid: "invalid", Malformed: "malformed", TooComplex: "tooComplex"}[e.Kind]
	return kind + " " + e.Rule + " /" + strings.Join(e.Path, "/")
}

const getShipment = `<t:getShipment><id>A1</id></t:getShipment>`

// TestEnvelopeVerdicts repeats the verdicts of the envelope research for
// SOAP 1.1 and 1.2, with both envelopes in one compiled set.
func TestEnvelopeVerdicts(t *testing.T) {
	s := compiledTestSchemas(t)
	const wsse = `<wsse:Security xmlns:wsse="urn:wsse" s:mustUnderstand="1"><x/></wsse:Security>`
	cases := []struct {
		name, header, body string
		raw                func(version int) string // instead of header and body
		v11, v12           string
	}{
		{name: "valid", header: "-", body: getShipment, v11: "valid", v12: "valid"},
		{name: "undeclared header block with mustUnderstand", header: wsse, body: getShipment, v11: "valid", v12: "valid"},
		{name: "undeclared header block with mustUnderstand true",
			header: `<wsse:Security xmlns:wsse="urn:wsse" s:mustUnderstand="true"/>`, body: getShipment,
			v11: "invalid facet /Envelope/Header/", v12: "valid"},
		{name: "declared header block", header: `<t:ctx><user>u</user></t:ctx>`, body: getShipment, v11: "valid", v12: "valid"},
		{name: "declared header block with mustUnderstand",
			header: `<t:ctx s:mustUnderstand="1"><user>u</user></t:ctx>`, body: getShipment,
			v11: "invalid attribute /Envelope/Header/ctx", v12: "invalid attribute /Envelope/Header/ctx"},
		{name: "declared header block with wrong content", header: `<t:ctx><other/></t:ctx>`, body: getShipment,
			v11: "invalid element /Envelope/Header/ctx", v12: "invalid element /Envelope/Header/ctx"},
		{name: "header block in the envelope namespace", header: `<s:Extra/>`, body: getShipment,
			v11: "invalid element /Envelope/Header", v12: "valid"},
		{name: "unqualified header block", header: `<extra/>`, body: getShipment,
			v11: "invalid element /Envelope/Header", v12: "valid"},
		{name: "unknown element in Body", header: "-", body: `<x:unknown xmlns:x="urn:x"/>`,
			v11: "invalid element /Envelope/Body", v12: "invalid element /Envelope/Body"},
		{name: "second element in Body", header: "-", body: getShipment + getShipment,
			v11: "invalid element /Envelope/Body", v12: "invalid element /Envelope/Body"},
		{name: "invalid value", header: "-", body: `<t:getShipment><id>ABCDEFGHIJK</id></t:getShipment>`,
			v11: "invalid facet /Envelope/Body/getShipment/id", v12: "invalid facet /Envelope/Body/getShipment/id"},
		{name: "text in Body", header: "-", body: "text",
			v11: "invalid text /Envelope/Body", v12: "invalid text /Envelope/Body"},
		{name: "empty Body", header: "-", body: "", v11: "valid", v12: "valid"},
		{name: "encrypted Body without the schema of XML Encryption", header: "-",
			body: `<xenc:EncryptedData xmlns:xenc="http://www.w3.org/2001/04/xmlenc#"/>`, v11: "invalid element /Envelope/Body",
			v12: "invalid element /Envelope/Body"},
		{name: "Fault, which only SOAP 1.1 keeps", header: "-",
			body: `<s:Fault><faultcode>s:Client</faultcode><faultstring>x</faultstring></s:Fault>`, v11: "valid",
			v12: "invalid element /Envelope/Body"},
		{name: "nested envelope", header: "-", body: `<s:Envelope><s:Body/></s:Envelope>`, v11: "valid", v12: "valid"},
		{name: "undeclared element with xsi:type", header: "-",
			body: `<x:other xmlns:x="urn:x" xsi:type="t:GetShipment"><id>A1</id></x:other>`, v11: "valid", v12: "valid"},
		{name: "element after Body", raw: func(v int) string {
			return strings.Replace(envelope(v, "-", getShipment), "</s:Body>", `</s:Body><x:after xmlns:x="urn:x"/>`, 1)
		}, v11: "invalid element /Envelope", v12: "invalid element /Envelope"},
		{name: "no Body", raw: func(v int) string {
			return strings.Replace(envelope(v, "", ""), "<s:Body></s:Body>", "", 1)
		}, v11: "invalid content /Envelope", v12: "invalid content /Envelope"},
		{name: "Body attribute in another namespace", raw: func(v int) string {
			return strings.Replace(envelope(v, "-", getShipment), "<s:Body>", `<s:Body xmlns:wsu="urn:wsu" wsu:Id="b">`, 1)
		}, v11: "valid", v12: "valid"},
		{name: "root is an operation", raw: func(int) string { return `<t:getShipment xmlns:t="urn:t"><id>A1</id></t:getShipment>` },
			v11: "valid", v12: "valid"},
		{name: "DOCTYPE", raw: func(v int) string { return `<!DOCTYPE x>` + envelope(v, "-", getShipment) },
			v11: "malformed doctype /", v12: "malformed doctype /"},
		{name: "ISO-8859-1", raw: func(v int) string {
			return `<?xml version="1.0" encoding="ISO-8859-1"?>` + envelope(v, "-", getShipment)
		}, v11: "malformed encoding /", v12: "malformed encoding /"},
	}
	for _, c := range cases {
		for _, v := range []int{11, 12} {
			t.Run(fmt.Sprintf("%s/%d", c.name, v), func(t *testing.T) {
				msg := ""
				if c.raw != nil {
					msg = c.raw(v)
				} else {
					msg = envelope(v, c.header, c.body)
				}
				want := c.v11
				if v == 12 {
					want = c.v12
				}
				if got := verdict(check(t, s, msg)); got != want {
					t.Errorf("got %q, want %q", got, want)
				}
			})
		}
	}
}

// TestValidationCodes runs a message for every code of the library that a
// message can bring, and checks the rule and the path.
func TestValidationCodes(t *testing.T) {
	s := compiledTestSchemas(t)
	body := func(b string) string { return envelope(11, "-", b) }
	cases := []struct{ name, msg, want string }{
		{"root", `<x:unknown xmlns:x="urn:x"/>`, "invalid root /"},
		{"element", body(`<t:getShipment><id>A1</id><more/></t:getShipment>`), "invalid element /Envelope/Body/getShipment"},
		{"attribute", body(`<t:getShipment other="1"><id>A1</id></t:getShipment>`), "invalid attribute /Envelope/Body/getShipment"},
		{"text", body(`<t:getShipment>text<id>A1</id></t:getShipment>`), "invalid text /Envelope/Body/getShipment"},
		{"type", body(`<t:getShipment xsi:type="t:NoSuch"><id>A1</id></t:getShipment>`), "invalid type /Envelope/Body/getShipment"},
		{"facet", body(`<t:getShipment><id>ABCDEFGHIJK</id></t:getShipment>`), "invalid facet /Envelope/Body/getShipment/id"},
		{"content", body(`<t:getShipment/>`), "invalid content /Envelope/Body/getShipment"},
		{"nil", body(`<t:getShipment><id xsi:nil="true"/></t:getShipment>`), "invalid nil /Envelope/Body/getShipment/id"},
		{"duplicate ID", body(`<t:list><item id="a"/><item id="a"/></t:list>`), "invalid type /Envelope/Body/list/item"},
		{"identity", body(`<t:unique><v>a</v><v>a</v></t:unique>`), "invalid identity /Envelope/Body/unique/v"},
		{"syntax", body(`<t:getShipment><id>A1</id></t:getShipmentX>`), "malformed syntax /"},
		{"doctype", `<!DOCTYPE s:Envelope>` + body(getShipment), "malformed doctype /"},
		{"entity", body(`<t:getShipment><id>&undeclared;</id></t:getShipment>`), "malformed entity /"},
		{"encoding", `<?xml version="1.0" encoding="UTF-16"?>` + body(getShipment), "malformed encoding /"},
		{"xmlVersion", `<?xml version="1.1"?>` + body(getShipment), "malformed xmlVersion /"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := verdict(check(t, s, c.msg)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// TestValidationResult maps every code of the library's catalog.
func TestValidationResult(t *testing.T) {
	cause := errors.New("a cause")
	cases := []struct {
		code xsderrors.Code
		want string // a verdict, or "error"
	}{
		{xsderrors.CodeValidationRoot, "invalid root /a/b"},
		{xsderrors.CodeValidationElement, "invalid element /a/b"},
		{xsderrors.CodeValidationAttribute, "invalid attribute /a/b"},
		{xsderrors.CodeValidationText, "invalid text /a/b"},
		{xsderrors.CodeValidationType, "invalid type /a/b"},
		{xsderrors.CodeValidationFacet, "invalid facet /a/b"},
		{xsderrors.CodeValidationContent, "invalid content /a/b"},
		{xsderrors.CodeValidationNil, "invalid nil /a/b"},
		{xsderrors.CodeValidationIdentity, "invalid identity /a/b"},
		{xsderrors.CodeUnsupportedEntity, "invalid type /a/b"},
		{xsderrors.CodeValidationXML, "malformed syntax /"},
		{xsderrors.CodeUnsupportedDTD, "malformed doctype /"},
		{xsderrors.CodeUnsupportedExternalEntity, "malformed entity /"},
		{xsderrors.CodeUnsupportedNonUTF8, "malformed encoding /"},
		{xsderrors.CodeUnsupportedXMLVersion, "malformed xmlVersion /"},
		{xsderrors.CodeUnsupportedRedefine, "malformed syntax /"},
		{xsderrors.CodeUnsupportedXSD11, "malformed syntax /"},
		{xsderrors.CodeValidationLimit, "tooComplex limit /a/b"},
		{xsderrors.CodeValidationRead, "error"},
		{xsderrors.CodeValidationOption, "error"},
		{xsderrors.CodeValidationSession, "error"},
		{xsderrors.CodeInternalInvariant, "error"},
		{xsderrors.CodeSchemaRead, "error"},
	}
	for _, c := range cases {
		t.Run(string(c.code), func(t *testing.T) {
			err := xsderrors.WithLocation("/a/b", 1, 1, xsderrors.New(c.code, "MARKER value", cause))
			got, gotErr := validationResult(err)
			if c.want == "error" {
				if got != nil || gotErr == nil {
					t.Fatalf("got %v, %v; want an error", got, gotErr)
				}
				if strings.Contains(gotErr.Error(), "MARKER") {
					t.Errorf("the error holds the library's message: %v", gotErr)
				}
				return
			}
			if gotErr != nil {
				t.Fatalf("error: %v", gotErr)
			}
			if v := verdict(got); v != c.want {
				t.Errorf("got %q, want %q", v, c.want)
			}
		})
	}
	t.Run("read keeps its cause", func(t *testing.T) {
		_, err := validationResult(xsderrors.New(xsderrors.CodeValidationRead, "read", context.DeadlineExceeded))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("an error of another type", func(t *testing.T) {
		if got, err := validationResult(errors.New("MARKER")); got != nil || err == nil || strings.Contains(err.Error(), "MARKER") {
			t.Errorf("got %v, %v", got, err)
		}
	})
	t.Run("several diagnostics: the first counts", func(t *testing.T) {
		err := xsderrors.NewErrors(
			xsderrors.WithLocation("/a", 1, 1, xsderrors.New(xsderrors.CodeValidationFacet, "x", nil)),
			xsderrors.WithLocation("/b", 2, 1, xsderrors.New(xsderrors.CodeValidationElement, "y", nil)),
		)
		got, gotErr := validationResult(err)
		if gotErr != nil || verdict(got) != "invalid facet /a" {
			t.Errorf("got %v, %v", verdict(got), gotErr)
		}
	})
}

// TestSplitPath blanks the names the library writes with their namespace.
func TestSplitPath(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{"/", nil},
		{"", nil},
		{"/Envelope/Body/getShipment/id", []string{"Envelope", "Body", "getShipment", "id"}},
		{"/Envelope/Header/{urn:MARKERf}MARKER/ctx", []string{"Envelope", "Header", ""}},
		{"/Envelope/Body/{http://example.com/a}/b}x/y", []string{"Envelope", "Body", ""}},
		{"/{urn:a&b<c}x", []string{""}},
		{"/Envelope/.../deep", []string{"Envelope", "...", "deep"}},
	}
	for _, c := range cases {
		if got := splitPath(c.path); !slices.Equal(got, c.want) {
			t.Errorf("splitPath(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

// TestPathHoldsNoUndeclaredNamespace checks the blanking with a message:
// the library names the undeclared header block with its namespace.
func TestPathHoldsNoUndeclaredNamespace(t *testing.T) {
	s := compiledTestSchemas(t)
	msg := envelope(11, `<m:MARKER1 xmlns:m="urn:MARKERns"><t:ctx><other/></t:ctx></m:MARKER1>`, getShipment)
	got := check(t, s, msg)
	if v := verdict(got); v != "invalid element /Envelope/Header/" {
		t.Errorf("got %q", v)
	}
	for _, segment := range got.Path {
		if strings.Contains(segment, "MARKER") {
			t.Errorf("the path holds %q", segment)
		}
	}
}

func nested(levels int) string {
	return strings.Repeat("<t:n>", levels) + strings.Repeat("</t:n>", levels)
}

// TestLimitsAtTheirEdges checks each bound of pass 2 at its edge.
func TestLimitsAtTheirEdges(t *testing.T) {
	s := compiledTestSchemas(t)
	run := func(t *testing.T, msg string, lim Limits) string {
		t.Helper()
		got, err := s.Validate(context.Background(), strings.NewReader(msg), lim)
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
		return verdict(got)
	}
	fits := func(msg string) Limits {
		return Limits{StreamBytes: int64(len(msg)), LongestToken: int64(len(msg)), IdentityEntries: 16}
	}
	t.Run("depth", func(t *testing.T) {
		// Envelope is level 1 and Body level 2.
		if got := run(t, envelope(11, "-", nested(98)), fits(envelope(11, "-", nested(98)))); got != "valid" {
			t.Errorf("100 levels: %s", got)
		}
		if got := run(t, envelope(11, "-", nested(99)), fits(envelope(11, "-", nested(99)))); got != "tooComplex depth /" {
			t.Errorf("101 levels: %s", got)
		}
	})
	t.Run("namespace declarations under the token floor", func(t *testing.T) {
		// 17 declarations make a tag of about 700 bytes. With the length of
		// the message as the token limit the reader would refuse it.
		var decl strings.Builder
		for i := range 17 {
			fmt.Fprintf(&decl, ` xmlns:p%d="urn:p%d"`, i, i)
		}
		msg := strings.Replace(envelope(11, "-", getShipment), "<s:Envelope", "<s:Envelope"+decl.String(), 1)
		lim := fits(msg)
		lim.LongestToken = int64(len(decl.String()))
		if got := run(t, msg, lim); got != "valid" {
			t.Errorf("got %s", got)
		}
	})
	t.Run("attributes", func(t *testing.T) {
		attrs := func(n int) string {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, ` xmlns:p%d="urn:p"`, i)
			}
			return strings.Replace(envelope(11, "-", getShipment), "<s:Envelope", "<s:Envelope"+b.String(), 1)
		}
		// The envelope declares s, t and xsi itself.
		if got := run(t, attrs(253), fits(attrs(253))); got != "valid" {
			t.Errorf("256 attributes: %s", got)
		}
		if got := run(t, attrs(254), fits(attrs(254))); got != "tooComplex attributes /" {
			t.Errorf("257 attributes: %s", got)
		}
	})
	t.Run("token", func(t *testing.T) {
		long := strings.Repeat("x", 100_000)
		msg := envelope(11, "-", "<t:text>"+long+"</t:text>")
		lim := fits(msg)
		lim.LongestToken = int64(len(long))
		if got := run(t, msg, lim); got != "valid" {
			t.Errorf("at the limit: %s", got)
		}
		lim.LongestToken--
		if got := run(t, msg, lim); got != "tooComplex size /" {
			t.Errorf("one byte above: %s", got)
		}
	})
	t.Run("text in several tokens", func(t *testing.T) {
		// Two CDATA sections of 40,000 bytes are two tokens under the
		// floor of 64 KiB and one value above it.
		part := strings.Repeat("x", 40_000)
		msg := envelope(11, "-", "<t:text><![CDATA["+part+"]]><![CDATA["+part+"]]></t:text>")
		lim := fits(msg)
		lim.LongestToken = 0
		if got := run(t, msg, lim); got != "tooComplex limit /Envelope/Body/text" {
			t.Errorf("got %s", got)
		}
		lim.LongestToken = 80_000
		if got := run(t, msg, lim); got != "valid" {
			t.Errorf("with the text as the longest token: %s", got)
		}
	})
	t.Run("stream bytes", func(t *testing.T) {
		msg := envelope(11, "-", getShipment)
		if got := run(t, msg, fits(msg)); got != "valid" {
			t.Errorf("at the limit: %s", got)
		}
		lim := fits(msg)
		lim.StreamBytes--
		if got := run(t, msg, lim); got != "tooComplex size /" {
			t.Errorf("one byte short: %s", got)
		}
	})
}

// TestIdentityEntriesWithoutIdentity: a document whose schemas use no ID
// still meets ID values, through xsi:type on a lax header block. The limit
// of 16 refuses the 17th.
func TestIdentityEntriesWithoutIdentity(t *testing.T) {
	s := mustCompile(t, append(alwaysEmbedded(), Source{Name: "t.xsd", Data: []byte(
		`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">
		   <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:string"/></xs:sequence></xs:complexType></xs:element>
		 </xs:schema>`)})...)
	blocks := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `<x:h xmlns:x="urn:x" xmlns:xs="http://www.w3.org/2001/XMLSchema" xsi:type="xs:ID">v%d</x:h>`, i)
		}
		return envelope(11, b.String(), getShipment)
	}
	for _, c := range []struct {
		blocks int
		want   string
	}{{16, "valid"}, {17, "tooComplex limit /Envelope/Header/"}} {
		msg := blocks(c.blocks)
		got, err := s.Validate(context.Background(), strings.NewReader(msg), Limits{
			StreamBytes: int64(len(msg)), LongestToken: int64(len(msg)), IdentityEntries: 16,
		})
		if err != nil {
			t.Fatal(err)
		}
		if v := verdict(got); v != c.want {
			t.Errorf("%d blocks: got %q, want %q", c.blocks, v, c.want)
		}
	}
}

// TestEntityType: a value of type xs:ENTITY needs a DTD. The library
// refuses every value as unsupported, which maps to the rule type.
func TestEntityType(t *testing.T) {
	s := mustCompile(t, append(alwaysEmbedded(), Source{Name: "t.xsd", Data: []byte(
		`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t" targetNamespace="urn:t">
		   <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:ENTITY"/></xs:sequence></xs:complexType></xs:element>
		 </xs:schema>`)})...)
	if got := verdict(check(t, s, envelope(11, "-", getShipment))); got != "invalid type /Envelope/Body/getShipment/id" {
		t.Errorf("got %q", got)
	}
}

// TestValidateContext: a done context ends the check with its error, and
// so does one that ends while the message is read.
func TestValidateContext(t *testing.T) {
	s := compiledTestSchemas(t)
	msg := envelope(11, "-", "<t:text>"+strings.Repeat("x", 300_000)+"</t:text>")
	lim := Limits{StreamBytes: int64(len(msg)), LongestToken: int64(len(msg)), IdentityEntries: 16}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := s.Validate(ctx, strings.NewReader(msg), lim)
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before: got %v, %v", got, err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 0)
	defer cancel()
	got, err = s.Validate(ctx, strings.NewReader(msg), lim)
	if got != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: got %v, %v", got, err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	r := &cancelAfterFirstRead{r: strings.NewReader(msg), cancel: cancel}
	got, err = s.Validate(ctx, r, lim)
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled while reading: got %v, %v", got, err)
	}
	if r.reads != 1 {
		t.Errorf("%d reads, want 1", r.reads)
	}
}

type cancelAfterFirstRead struct {
	r      *strings.Reader
	cancel context.CancelFunc
	reads  int
}

func (c *cancelAfterFirstRead) Read(p []byte) (int, error) {
	c.reads++
	c.cancel()
	return c.r.Read(p)
}

// TestValidateConcurrently runs 100 goroutines with 50 checks each on one
// compiled set, with mixed messages, and compares every verdict with the
// one of a single check.
func TestValidateConcurrently(t *testing.T) {
	s := compiledTestSchemas(t)
	msgs := []string{
		envelope(11, "-", getShipment),
		envelope(12, `<t:ctx><user>u</user></t:ctx>`, getShipment),
		envelope(11, "-", `<t:getShipment><id>ABCDEFGHIJK</id></t:getShipment>`),
		envelope(12, "-", `<x:unknown xmlns:x="urn:x"/>`),
		envelope(11, "-", nested(99)),
		envelope(12, "-", `<t:list><item id="a"/><item id="a"/></t:list>`),
	}
	want := make([]string, len(msgs))
	for i, m := range msgs {
		want[i] = verdict(check(t, s, m))
	}
	var wg sync.WaitGroup
	errs := make(chan string, 100)
	for g := range 100 {
		wg.Go(func() {
			for i := range 50 {
				k := (g + i) % len(msgs)
				got, err := s.Validate(context.Background(), strings.NewReader(msgs[k]), Limits{
					StreamBytes: int64(len(msgs[k])), LongestToken: int64(len(msgs[k])), IdentityEntries: 1024,
				})
				if err != nil || verdict(got) != want[k] {
					errs <- fmt.Sprintf("message %d: got %q, %v; want %q", k, verdict(got), err, want[k])
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestImportOfTheXSDNamespace: an import of the namespace of XML Schema
// with a location maps to ByNamespace, so the library takes its built-in
// types. Without the mapping the location is one the loader does not hold,
// and the compile fails.
func TestImportOfTheXSDNamespace(t *testing.T) {
	const doc = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">
	  <xs:import namespace="http://www.w3.org/2001/XMLSchema" schemaLocation="http://www.w3.org/2001/XMLSchema.xsd"/>
	  <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:int"/></xs:sequence></xs:complexType></xs:element>
	</xs:schema>`
	src := Source{Name: "t.xsd", Data: []byte(doc), Refs: map[string]string{"http://www.w3.org/2001/XMLSchema.xsd": ByNamespace}}
	s := mustCompile(t, append(alwaysEmbedded(), src)...)
	if got := verdict(check(t, s, envelope(11, "-", `<t:getShipment><id>12</id></t:getShipment>`))); got != "valid" {
		t.Errorf("valid int: %s", got)
	}
	if got := verdict(check(t, s, envelope(11, "-", getShipment))); got != "invalid facet /Envelope/Body/getShipment/id" {
		t.Errorf("not an int: %s", got)
	}

	src.Refs = nil
	_, err := CompileSchemas(append(alwaysEmbedded(), src))
	if codes := compileCodes(err); !slices.Equal(codes, []string{"schema.read"}) {
		t.Errorf("without ByNamespace: %v", err)
	}
}

func compileCodes(err error) []string {
	var errs CompileErrors
	if !errors.As(err, &errs) {
		return []string{fmt.Sprintf("not CompileErrors: %v", err)}
	}
	var out []string
	for _, e := range errs {
		out = append(out, e.Code)
	}
	return out
}

// dataSet is how ASMX describes a .NET DataSet.
const dataSet = `<s:schema xmlns:s="http://www.w3.org/2001/XMLSchema" xmlns:tns="urn:t" targetNamespace="urn:t" elementFormDefault="qualified">
  <s:import namespace="http://www.w3.org/2001/XMLSchema"/>
  <s:element name="getShipment">
    <s:complexType><s:sequence>
      <s:element name="data" minOccurs="0"><s:complexType><s:sequence><s:element ref="s:schema"/><s:any/></s:sequence></s:complexType></s:element>
      <s:element name="id" type="s:string"/>
    </s:sequence></s:complexType>
  </s:element>
</s:schema>`

// TestDataSetStub: a reference to {XSD}schema does not compile without the
// stub, with or without an import of the namespace. With the stub it
// compiles, the built-in types stay, and a request with a DataSet is still
// refused.
func TestDataSetStub(t *testing.T) {
	withoutImport := strings.Replace(dataSet, `<s:import namespace="http://www.w3.org/2001/XMLSchema"/>`, "", 1)
	for name, doc := range map[string]string{"with import": dataSet, "without import": withoutImport} {
		_, err := CompileSchemas(append(alwaysEmbedded(), Source{Name: "t.xsd", Data: []byte(doc)}))
		if codes := compileCodes(err); !slices.Equal(codes, []string{"schema.reference"}) {
			t.Errorf("%s, without the stub: %v", name, err)
		}
	}
	s := mustCompile(t, append(alwaysEmbedded(), embeddedNamed(t, nameXSDStub), Source{Name: "t.xsd", Data: []byte(dataSet)})...)
	cases := []struct{ name, body, want string }{
		{"no DataSet", `<t:getShipment xmlns:t="urn:t"><t:id>A1</t:id></t:getShipment>`, "valid"},
		{"an element in a string", `<t:getShipment xmlns:t="urn:t"><t:id><x/></t:id></t:getShipment>`,
			"invalid content /Envelope/Body/getShipment/id"},
		{"a DataSet", `<t:getShipment xmlns:t="urn:t"><t:data>` +
			`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" id="NewDataSet"><xs:element name="Table"/></xs:schema>` +
			`<diffgr:diffgram xmlns:diffgr="urn:schemas-microsoft-com:xml-diffgram-v1"/>` +
			`</t:data><t:id>A1</t:id></t:getShipment>`, "invalid element /Envelope/Body/getShipment/data"},
	}
	for _, c := range cases {
		if got := verdict(check(t, s, envelope(11, "-", c.body))); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestResolver: the resolver answers only the locations of Refs.
func TestResolver(t *testing.T) {
	importing := func(location string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:env="http://schemas.xmlsoap.org/soap/envelope/" targetNamespace="urn:t">
		  <xs:import namespace="http://schemas.xmlsoap.org/soap/envelope/" schemaLocation="` + location + `"/>
		  <xs:element name="fault" type="env:Fault"/>
		</xs:schema>`
	}
	t.Run("an official location maps to the embedded schema", func(t *testing.T) {
		for _, loc := range wellKnownFor(nsEnvelope11).locations {
			src := Source{Name: "t.xsd", Data: []byte(importing(loc)), Refs: map[string]string{loc: nameEnvelope11}}
			if _, err := CompileSchemas(append(alwaysEmbedded(), src)); err != nil {
				t.Errorf("%s: %v", loc, err)
			}
		}
	})
	t.Run("a location the loader did not resolve", func(t *testing.T) {
		src := Source{Name: "t.xsd", Data: []byte(importing("http://schemas.xmlsoap.org/soap/envelope/"))}
		_, err := CompileSchemas(append(alwaysEmbedded(), src))
		if codes := compileCodes(err); !slices.Equal(codes, []string{"schema.read"}) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("a missing include fails", func(t *testing.T) {
		src := Source{Name: "t.xsd", Data: []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="b.xsd"/></xs:schema>`)}
		_, err := CompileSchemas([]Source{src})
		if codes := compileCodes(err); !slices.Equal(codes, []string{"schema.read"}) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("Refs names no source", func(t *testing.T) {
		src := Source{Name: "t.xsd", Data: []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="b.xsd"/></xs:schema>`),
			Refs: map[string]string{"b.xsd": "b.xsd"}}
		_, err := CompileSchemas([]Source{src})
		if codes := compileCodes(err); !slices.Equal(codes, []string{"schema.read"}) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("an include through Refs", func(t *testing.T) {
		a := Source{Name: "dir/a.xsd", Data: []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">
		  <xs:include schemaLocation="../b.xsd"/></xs:schema>`), Refs: map[string]string{"../b.xsd": "b.xsd"}}
		b := Source{Name: "b.xsd", Data: []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">
		  <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:int"/></xs:sequence></xs:complexType></xs:element></xs:schema>`)}
		s := mustCompile(t, append(alwaysEmbedded(), a, b)...)
		if got := verdict(check(t, s, envelope(11, "-", getShipment))); got != "invalid facet /Envelope/Body/getShipment/id" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("two sources of one name", func(t *testing.T) {
		src := Source{Name: "t.xsd", Data: []byte(testSchema)}
		_, err := CompileSchemas([]Source{src, src})
		var errs CompileErrors
		if err == nil || errors.As(err, &errs) {
			t.Errorf("got %v, want a plain error", err)
		}
	})
}

// TestCompileErrors reports the library's errors with their source, line
// and class.
func TestCompileErrors(t *testing.T) {
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t">` + "\n"
	compile := func(t *testing.T, sources ...Source) CompileErrors {
		t.Helper()
		_, err := CompileSchemas(sources)
		var errs CompileErrors
		if !errors.As(err, &errs) {
			t.Fatalf("got %v", err)
		}
		return errs
	}
	t.Run("unsupported", func(t *testing.T) {
		errs := compile(t, Source{Name: "a.xsd", Data: []byte(head + `<xs:redefine schemaLocation="b.xsd"/></xs:schema>`),
			Refs: map[string]string{"b.xsd": "b.xsd"}}, Source{Name: "b.xsd", Data: []byte(head + `</xs:schema>`)})
		if e := errs[0]; e.Source != "a.xsd" || e.Line != 2 || e.Code != "unsupported.xs_redefine" || !e.Unsupported || e.Limit {
			t.Errorf("got %+v", e)
		}
	})
	t.Run("one schema under two names", func(t *testing.T) {
		data := []byte(head + `<xs:element name="e"/></xs:schema>`)
		errs := compile(t, Source{Name: "a/c.xsd", Data: data}, Source{Name: "b/c.xsd", Data: data})
		if e := errs[0]; e.Source != "b/c.xsd" || e.Line != 2 || e.Code != "schema.duplicate" || e.Unsupported || e.Limit {
			t.Errorf("got %+v", e)
		}
	})
	t.Run("a reference to nothing", func(t *testing.T) {
		errs := compile(t, Source{Name: "a.xsd", Data: []byte(head + "\n" + `<xs:element name="e" xmlns:t="urn:t"><xs:complexType><xs:sequence><xs:element ref="t:none"/></xs:sequence></xs:complexType></xs:element></xs:schema>`)})
		if e := errs[0]; e.Source != "a.xsd" || e.Line != 3 || e.Code != "schema.reference" || e.Message == "" {
			t.Errorf("got %+v", e)
		}
		if errs.Error() == "" {
			t.Error("no text")
		}
	})
	t.Run("a limit", func(t *testing.T) {
		errs := compileErrors(xsderrors.WithLocation("a.xsd", 7, 1, xsderrors.New(xsderrors.CodeSchemaLimit, "MaxSchemaDependencySteps", nil)))
		if e := errs[0]; e.Source != "a.xsd" || e.Line != 7 || !e.Limit || e.Unsupported {
			t.Errorf("got %+v", e)
		}
	})
	t.Run("an error of another type", func(t *testing.T) {
		errs := compileErrors(errors.New("MARKER"))
		if len(errs) != 1 || errs[0].Code != "internal.invariant" || strings.Contains(errs[0].Message, "MARKER") {
			t.Errorf("got %+v", errs)
		}
	})
}

// inheritance writes chains of extensions on a base type with baseElements
// elements and baseAttributes attributes, and a global element per chain.
func inheritance(chains, length, baseElements, baseAttributes int) string {
	var b strings.Builder
	b.WriteString(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t" targetNamespace="urn:t">`)
	b.WriteString(`<xs:complexType name="Base"><xs:sequence>`)
	for i := range baseElements {
		fmt.Fprintf(&b, `<xs:element name="b%d" type="xs:string" minOccurs="0"/>`, i)
	}
	b.WriteString(`</xs:sequence>`)
	for i := range baseAttributes {
		fmt.Fprintf(&b, `<xs:attribute name="a%d" type="xs:string"/>`, i)
	}
	b.WriteString(`</xs:complexType>`)
	for c := range chains {
		base := "t:Base"
		for l := range length {
			fmt.Fprintf(&b, `<xs:complexType name="T%d_%d"><xs:complexContent><xs:extension base="%s"><xs:sequence>`+
				`<xs:element name="e%d_%d" type="xs:string" minOccurs="0"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>`,
				c, l, base, c, l)
			base = fmt.Sprintf("t:T%d_%d", c, l)
		}
		fmt.Fprintf(&b, `<xs:element name="E%d" type="%s"/>`, c, base)
	}
	b.WriteString(`</xs:schema>`)
	return b.String()
}

// TestCompileLimitsRaised: 150 chains of 20 extensions on a base with 100
// elements and 30 attributes (0.66 MB) exceed the library's default of
// dependency steps. The raised limits compile them, in 0.17 s on an Apple
// M4 (2026-12-28).
func TestCompileLimitsRaised(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("compiles 0.66 MB of schemas twice")
	}
	doc := []byte(inheritance(150, 20, 100, 30))
	_, err := xsd.Compile(xsd.Bytes("a.xsd", doc))
	if codes := compileCodes(compileErrors(err)); !slices.Equal(codes, []string{"schema.limit"}) {
		t.Fatalf("with the defaults: %v", err)
	}
	if _, err := CompileSchemas([]Source{{Name: "a.xsd", Data: doc}}); err != nil {
		t.Errorf("with the raised limits: %v", err)
	}
}
