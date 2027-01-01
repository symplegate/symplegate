package wsdl

import (
	"encoding/xml"
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestCompileFindings checks the errors of the compile at their lines in
// the document (design 3.9, 3.10: I11, U8, U17).
func TestCompileFindings(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  []at
	}{
		// I11: one schema file reached under two paths.
		{"one file under two paths", map[string]string{
			"svc.wsdl":       doc(`      <xs:import namespace="urn:c" schemaLocation="a/common.xsd"/>`+shipment, "  <import namespace=\"urn:c\" location=\"b/common.xsd\"/>\n"+components),
			"a/common.xsd":   xsdFile("urn:c", "\n  <xs:element name=\"c\" type=\"xs:string\"/>"),
			"b/common.xsd":   xsdFile("urn:c", "\n  <xs:element name=\"c\" type=\"xs:string\"/>"),
			"unused/foo.xsd": "",
		}, []at{{invalid, "b/common.xsd", `<xs:element name="c"`, 0, `the schema declares a component a second time: duplicate schema component "{urn:c}c"; if one file is reached under two paths, refer to it by one path`}}},
		// I11: an error the library finds, in an inline schema and in a
		// schema file. The library reports the first.
		{"an error of the library in an inline schema", map[string]string{
			"svc.wsdl": doc(shipment+`
      <xs:element name="bad" type="xs:string" minOccurs="2"/>`, components),
		}, []at{{invalid, "svc.wsdl", `name="bad"`, 0, "the schema is not valid: "}}},
		{"an error of the library in a schema file", map[string]string{
			"svc.wsdl":  doc(`      <xs:include schemaLocation="types.xsd"/>`+shipment, components),
			"types.xsd": xsdFile("urn:t", "\n\n  <xs:complexType name=\"T\"><xs:complexContent><xs:extension base=\"tns:Nope\" xmlns:tns=\"urn:t\"/></xs:complexContent></xs:complexType>"),
		}, []at{{invalid, "types.xsd", `<xs:complexType name="T">`, 0, `the schema is not valid: unknown complex type "{urn:t}Nope" (schema.reference)`}}},
		// U8
		{"xs:redefine", map[string]string{
			"svc.wsdl": doc(`      <xs:redefine schemaLocation="base.xsd"/>`+shipment, components),
			"base.xsd": xsdFile("urn:t", ""),
		}, []at{{unsupported, "svc.wsdl", `<xs:redefine`, 0, "the schema uses a feature that the validator does not support: "}}},
		{"XSD 1.1", map[string]string{
			"svc.wsdl": doc(shipment+`
      <xs:complexType name="A"><xs:sequence/><xs:assert test="true()"/></xs:complexType>`, components),
		}, []at{{unsupported, "svc.wsdl", `<xs:assert`, 0, "the schema uses a feature that the validator does not support: XSD 1.1 feature assert is not supported"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match(t, tt.files, findingsOf(t, mapFS(tt.files), "svc.wsdl"), tt.want)
		})
	}
}

// TestCompileLimit checks a compile limit of the library (U17): the
// finding names the limit. The test lowers one limit.
func TestCompileLimit(t *testing.T) {
	old := compileOptions
	compileOptions.MaxSchemaDependencySteps = 10
	t.Cleanup(func() { compileOptions = old })
	files := map[string]string{"svc.wsdl": doc(shipment+`
      <xs:complexType name="A"><xs:sequence><xs:element name="a" type="xs:string"/></xs:sequence></xs:complexType>
      <xs:complexType name="B"><xs:complexContent><xs:extension base="tns:A"><xs:sequence><xs:element name="b" type="xs:string"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>`, components)}
	got := findingsOf(t, mapFS(files), "svc.wsdl")
	if len(got) == 0 || got[0].Code != unsupported || !strings.Contains(got[0].Message, "the schemas exceed a limit of the validator: ") {
		t.Fatalf("got %v", got)
	}
	for _, f := range got {
		if f.Code != unsupported || !strings.Contains(f.Message, "limit") {
			t.Errorf("unexpected %v", f)
		}
	}
}

// TestLoaderFailures checks that the codes that blame the loader, not the
// document, make Load fail with a plain error and no finding (design 3.9):
// a location that the resolver does not hold, and an error of an unknown
// kind.
func TestLoaderFailures(t *testing.T) {
	files := map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": xsdFile("urn:t", "")}
	l := newLoader(mapFS(files), "svc.wsdl")
	l.walk()
	x := l.newSchemaIndex(nil)
	clear(l.schemas[0].refs) // the walk and the library now disagree
	if s, _ := l.compile(x, nil); s != nil {
		t.Fatal("compiled")
	}
	if l.failure == nil || !strings.Contains(l.failure.Error(), "schema.read") || len(l.findings) != 0 {
		t.Errorf("failure %v, findings %v", l.failure, l.findings)
	}
	for _, code := range []string{"schema.read", "schema.option", "schema.no_sources", "internal.invariant"} {
		l := newLoader(nil, "svc.wsdl")
		l.compileFindings(CompileErrors{{Code: "schema.duplicate"}, {Code: code, Failure: true}}, nil, nil)
		if l.failure == nil || len(l.findings) != 0 {
			t.Errorf("%s: failure %v, findings %v", code, l.failure, l.findings)
		}
		if _, ok := errors.AsType[*LoadError](l.failure); ok {
			t.Errorf("%s: a LoadError", code)
		}
	}
}

// TestRPCVerdicts checks the generated schemas of rpc/literal against the
// verdicts of R0 "rpc/literal works", for SOAP 1.1 and 1.2.
func TestRPCVerdicts(t *testing.T) {
	files := map[string]string{"svc.wsdl": doc(shipment+`
      <xs:simpleType name="Money"><xs:restriction base="xs:decimal"><xs:fractionDigits value="2"/></xs:restriction></xs:simpleType>`, `  <message name="Add"><part name="a" type="xs:int"/><part name="b" type="tns:Money"/></message>
  <message name="None"/>
  <portType name="Calc"><operation name="add"><input message="tns:Add"/></operation><operation name="now"><input message="tns:None"/></operation></portType>
`+bindingOver("B", "tns:Calc", 11, "rpc")+`    <operation name="add"><input><soap:body namespace="urn:calc"/></input></operation>
    <operation name="now"><input><soap:body namespace="urn:calc"/></input></operation>
  </binding>
`+bindingOver("B12", "tns:Calc", 12, "rpc")+`    <operation name="add"><input><soap12:body namespace="urn:calc"/></input></operation>
    <operation name="now"><input><soap12:body namespace="urn:calc"/></input></operation>
  </binding>
`)}
	d := mustLoad(t, files, "svc.wsdl")
	tests := []struct{ body, want string }{
		{`<c:add xmlns:c="urn:calc"><a>1</a><b>2.50</b></c:add>`, "valid"},
		{`<c:add xmlns:c="urn:calc"><c:a>1</c:a><c:b>2.50</c:b></c:add>`, "invalid element /Envelope/Body/add"},
		{`<add xmlns="urn:calc"><a>1</a><b>2.50</b></add>`, "invalid element /Envelope/Body/add"},
		{`<c:add xmlns:c="urn:calc"><a>1</a></c:add>`, "invalid content /Envelope/Body/add"},
		{`<c:add xmlns:c="urn:calc"><b>2.50</b><a>1</a></c:add>`, "invalid element /Envelope/Body/add"},
		{`<c:add xmlns:c="urn:calc"><a>1</a><b>2.50</b><c>3</c></c:add>`, "invalid element /Envelope/Body/add"},
		{`<c:add xmlns:c="urn:calc"><a>1</a><b>2.505</b></c:add>`, "invalid facet /Envelope/Body/add/b"},
		{`<c:now xmlns:c="urn:calc"/>`, "valid"},
		{`<c:sub xmlns:c="urn:calc"/>`, "invalid element /Envelope/Body"},
		{`<c:now xmlns:c="urn:calc"/><c:now xmlns:c="urn:calc"/>`, "invalid element /Envelope/Body"},
	}
	for _, v := range []int{11, 12} {
		for _, tt := range tests {
			if got := verdict(check(t, d.schemas, envelope(v, "", tt.body))); got != tt.want {
				t.Errorf("SOAP %d, %s: got %s, want %s", v, tt.body, got, tt.want)
			}
		}
	}
	want := `soap11 bound
soap11 {urn:calc}add Calc/add urn:t:Calc:add
soap11 {urn:calc}now Calc/now urn:t:Calc:now
soap12 bound
soap12 {urn:calc}add Calc/add urn:t:Calc:add
soap12 {urn:calc}now Calc/now urn:t:Calc:now
`
	if got := tableText(d); got != want {
		t.Errorf("table:\n%s", got)
	}
}

// TestRPCSchema checks the generated schema of rpc wrappers (design 3.8):
// one per namespace, sorted, with an import per namespace of the part
// types, none for XML Schema and the own namespace, and an import without
// a namespace for types without one.
func TestRPCSchema(t *testing.T) {
	w := func(ns, op string, line int, parts ...*messagePart) *rpcWrapper {
		return &rpcWrapper{name: xml.Name{Space: ns, Local: op}, parts: parts, file: "svc.wsdl", line: line}
	}
	p := func(name, ns, local string) *messagePart {
		return &messagePart{name: name, typ: xml.Name{Space: ns, Local: local}}
	}
	gen := rpcSources([]*rpcWrapper{
		w("urn:z", "last", 30),
		w("urn:a&b", "add", 10, p("a", nsXSD, "int"), p("b", "urn:types", "Money"), p("c", "", "Plain"), p("d", "urn:a&b", "Own")),
		w("urn:a&b", "now", 20),
	})
	if len(gen) != 2 || gen[0].name != "spg:rpc/1.xsd" || gen[1].name != "spg:rpc/2.xsd" {
		t.Fatalf("got %+v", gen)
	}
	want := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p1="urn:types" xmlns:p2="urn:a&amp;b" targetNamespace="urn:a&amp;b">
<xs:import namespace="urn:types"/>
<xs:import/>
<xs:element name="add"><xs:complexType><xs:sequence>
<xs:element name="a" type="xs:int"/>
<xs:element name="b" type="p1:Money"/>
<xs:element name="c" type="Plain"/>
<xs:element name="d" type="p2:Own"/>
</xs:sequence></xs:complexType></xs:element>
<xs:element name="now"><xs:complexType><xs:sequence>
</xs:sequence></xs:complexType></xs:element>
</xs:schema>
`
	if got := string(gen[0].data); got != want {
		t.Errorf("schema:\n%s\nwant:\n%s", got, want)
	}
	for line, o := range map[int]int{0: 10, 1: 10, 4: 10, 9: 10, 10: 20, 13: 10, 99: 10} {
		if got := gen[0].at(line); got.line != o {
			t.Errorf("line %d stands for line %d, want %d", line, got.line, o)
		}
	}
	if !slices.Equal(gen[0].elements, []string{"add", "a", "b", "c", "d", "now"}) || gen[0].particles != 4 {
		t.Errorf("elements %v, particles %d", gen[0].elements, gen[0].particles)
	}
}

// TestRootSources checks which sources CompileSchemas passes as roots: those
// that no other source names, then the first source of a cycle that no root
// reaches.
func TestRootSources(t *testing.T) {
	src := func(name string, refs ...string) Source {
		s := Source{Name: name, Refs: map[string]string{}}
		for _, r := range refs {
			s.Refs[r+"-location"] = r
		}
		return s
	}
	tests := []struct {
		name    string
		sources []Source
		want    []int
	}{
		{"one", []Source{src("a")}, []int{0}},
		{"an include", []Source{src("a", "b"), src("b")}, []int{0}},
		{"two roots and a shared file", []Source{src("a", "c"), src("b", "c"), src("c")}, []int{0, 1}},
		{"a reference to itself", []Source{src("a", "a")}, []int{0}},
		{"a cycle under a root", []Source{src("a", "b"), src("b", "c"), src("c", "b")}, []int{0}},
		{"a cycle alone", []Source{src("a"), src("b", "c"), src("c", "b")}, []int{0, 1}},
		{"a reference to a name not given", []Source{src("a", "zzz")}, []int{0}},
	}
	for _, tt := range tests {
		if got := rootSources(tt.sources); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestChameleon checks a schema without a namespace that is included from
// two namespaces (design 3.6): it compiles in each, and its components
// take the namespace of the includer.
func TestChameleon(t *testing.T) {
	files := map[string]string{
		"svc.wsdl": doc(`      <xs:include schemaLocation="common.xsd"/>
      <xs:import namespace="urn:o" schemaLocation="other.xsd"/>`+shipment+`
      <xs:complexType name="Base"><xs:sequence><xs:element name="x" type="xs:string"/></xs:sequence></xs:complexType>
      <xs:element name="c" type="tns:Derived"/>`, components+`  <message name="C"><part name="body" element="tns:c"/></message>
  <message name="O"><part name="body" element="o:c" xmlns:o="urn:o"/></message>
  <portType name="More"><operation name="c"><input message="tns:C"/></operation><operation name="o"><input message="tns:O"/></operation></portType>
`+bindingOver("MoreBinding", "tns:More", 11, "")+`    <operation name="c"><input><soap:body/></input></operation>
    <operation name="o"><input><soap:body/></input></operation>
  </binding>
`),
		"other.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:o="urn:o" targetNamespace="urn:o" elementFormDefault="qualified">
  <xs:include schemaLocation="common.xsd"/>
  <xs:complexType name="Base"><xs:sequence><xs:element name="y" type="xs:int"/></xs:sequence></xs:complexType>
  <xs:element name="c" type="o:Derived"/>
</xs:schema>
`,
		"common.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" elementFormDefault="qualified">
  <xs:complexType name="Derived"><xs:complexContent><xs:extension base="Base"/></xs:complexContent></xs:complexType>
</xs:schema>
`,
	}
	d := mustLoad(t, files, "svc.wsdl")
	tests := []struct{ body, want string }{
		{`<t:c xmlns:t="urn:t"><t:x>a</t:x></t:c>`, "valid"},
		{`<o:c xmlns:o="urn:o"><o:y>1</o:y></o:c>`, "valid"},
		{`<o:c xmlns:o="urn:o"><o:y>a</o:y></o:c>`, "invalid facet /Envelope/Body/c/y"},
		{`<o:c xmlns:o="urn:o"><o:x>a</o:x></o:c>`, "invalid element /Envelope/Body/c"},
	}
	for _, tt := range tests {
		if got := verdict(check(t, d.schemas, envelope(11, "", tt.body))); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.body, got, tt.want)
		}
	}
}

// TestExclusiveCanonicalization checks a signature as WSS4J and CXF write
// it, with ec:InclusiveNamespaces in ds:CanonicalizationMethod and in a
// ds:Transform, through Load and pass 2 (decided, Andreas, 2026-12-28).
// The strict wildcard of CanonicalizationMethod needs the schema of
// exclusive canonicalization, which joins with XML Signature.
func TestExclusiveCanonicalization(t *testing.T) {
	d := mustLoad(t, map[string]string{"svc.wsdl": doc(`      <xs:import namespace="http://www.w3.org/2000/09/xmldsig#"/>`+shipment, components)}, "svc.wsdl")
	signed := func(c14n string) string {
		return envelope(11, `<wsse:Security xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" s:mustUnderstand="1">`+
			`<ds:Signature xmlns:ds="http://www.w3.org/2000/09/xmldsig#" Id="SIG-1"><ds:SignedInfo>`+
			`<ds:CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#">`+c14n+`</ds:CanonicalizationMethod>`+
			`<ds:SignatureMethod Algorithm="http://www.w3.org/2000/09/xmldsig#rsa-sha1"/>`+
			`<ds:Reference URI="#id-2"><ds:Transforms><ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#">`+
			`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" PrefixList="soap wsse"/></ds:Transform></ds:Transforms>`+
			`<ds:DigestMethod Algorithm="http://www.w3.org/2000/09/xmldsig#sha1"/><ds:DigestValue>AAAA</ds:DigestValue></ds:Reference>`+
			`</ds:SignedInfo><ds:SignatureValue>AAAA</ds:SignatureValue>`+
			`<ds:KeyInfo Id="KI-1"><wsse:SecurityTokenReference><wsse:Reference URI="#X509-1"/></wsse:SecurityTokenReference></ds:KeyInfo>`+
			`</ds:Signature></wsse:Security>`, `<t:getShipment><t:id>A1</t:id></t:getShipment>`)
	}
	tests := []struct{ c14n, want string }{
		{`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" PrefixList="soap"/>`, "valid"},
		{"", "valid"},
		// WSS4J's form: "#default" names the default namespace (section 3
		// of the Recommendation), and the embedded copy allows it.
		{`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" PrefixList="#default soap"/>`, "valid"},
		{`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" PrefixList="#default"/>`, "valid"},
		{`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" PrefixList="#other soap"/>`, "invalid facet /Envelope/Header/"},
		{`<ec:InclusiveNamespaces xmlns:ec="http://www.w3.org/2001/10/xml-exc-c14n#" Prefixes="soap"/>`, "invalid attribute /Envelope/Header/"},
		{`<x:Other xmlns:x="urn:x"/>`, "invalid element /Envelope/Header/"},
	}
	for _, tt := range tests {
		if got := verdict(check(t, d.schemas, signed(tt.c14n))); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.c14n, got, tt.want)
		}
	}
}
