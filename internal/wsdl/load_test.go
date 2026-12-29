package wsdl

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// head starts the WSDL files of the tests and declares every namespace they
// use.
const head = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/"
    xmlns:soap12="http://schemas.xmlsoap.org/wsdl/soap12/" xmlns:xs="http://www.w3.org/2001/XMLSchema"
    xmlns:tns="urn:t" targetNamespace="urn:t">
`

const shipment = `      <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:string"/></xs:sequence></xs:complexType></xs:element>`

// components are the message, port type and SOAP 1.1 binding of the
// operation getShipment.
const components = `  <message name="GetShipment"><part name="body" element="tns:getShipment"/></message>
  <portType name="Shipments">
    <operation name="getShipment"><input message="tns:GetShipment"/></operation>
  </portType>
  <binding name="ShipmentsSoap" type="tns:Shipments">
    <soap:binding transport="http://schemas.xmlsoap.org/soap/http" style="document"/>
    <operation name="getShipment">
      <soap:operation soapAction="urn:t/getShipment"/>
      <input><soap:body use="literal"/></input>
    </operation>
  </binding>
`

// doc is a WSDL file with one inline schema in urn:t that holds content,
// followed by the WSDL elements of more.
func doc(content, more string) string {
	return head + "  <types>\n    <xs:schema targetNamespace=\"urn:t\" elementFormDefault=\"qualified\">\n" +
		content + "\n    </xs:schema>\n  </types>\n" + more + "</definitions>\n"
}

// including is a WSDL file whose inline schema includes the locations.
func including(locations ...string) string {
	var b strings.Builder
	for _, l := range locations {
		fmt.Fprintf(&b, "      <xs:include schemaLocation=\"%s\"/>\n", xmlText(l))
	}
	return doc(b.String()+shipment, components)
}

// xmlText escapes a value for an attribute in double quotes.
func xmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(s)
}

// xsdFile is a schema file.
func xsdFile(tns, content string) string {
	return "<?xml version=\"1.0\"?>\n<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\" targetNamespace=\"" + tns + "\">\n" +
		content + "\n</xs:schema>\n"
}

var valid = doc(shipment, components)

func mapFS(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, data := range files {
		m[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return m
}

// at is a finding as a test expects it. Its line is the line of mark in the
// file, or line if mark is empty.
type at struct {
	code, file, mark string
	line             int
	msg              string // a part of the message
}

const (
	invalid     = CodeDocumentInvalid
	unsupported = CodeDocumentUnsupported
)

// findingsOf loads a document and returns its findings.
func findingsOf(t *testing.T, fsys fs.FS, name string) []Finding {
	t.Helper()
	d, err := Load(fsys, name)
	return findingsFrom(t, d, err)
}

// findingsFrom returns the findings of what Load returned.
func findingsFrom(t *testing.T, d *Document, err error) []Finding {
	t.Helper()
	if err == nil {
		if d == nil {
			t.Fatal("Load returned neither a document nor an error")
		}
		return d.Warnings()
	}
	le, ok := errors.AsType[*LoadError](err)
	if !ok {
		t.Fatalf("Load failed: %v", err)
	}
	return le.Findings
}

// lineOf returns the line of mark, which must appear once in text.
func lineOf(t *testing.T, text, mark string) int {
	t.Helper()
	if n := strings.Count(text, mark); n != 1 {
		t.Fatalf("the mark %q appears %d times", mark, n)
	}
	return strings.Count(text[:strings.Index(text, mark)], "\n") + 1
}

// match checks that the findings are exactly the expected ones.
func match(t *testing.T, files map[string]string, got []Finding, want []at) {
	t.Helper()
	used := make([]bool, len(got))
	for _, w := range want {
		line := w.line
		if w.mark != "" {
			line = lineOf(t, files[w.file], w.mark)
		}
		i := slices.IndexFunc(got, func(f Finding) bool {
			return f.Code == w.code && f.File == w.file && f.Line == line && strings.Contains(f.Message, w.msg)
		})
		if i < 0 || used[i] {
			t.Errorf("missing %s %s:%d %q", w.code, w.file, line, w.msg)
			continue
		}
		used[i] = true
	}
	for i, f := range got {
		if !used[i] {
			t.Errorf("unexpected %s %s:%d %q", f.Code, f.File, f.Line, f.Message)
		}
	}
}

// TestLoadFindings checks the findings of the walk at their lines (design
// 3.10: I1 to I5, I7, I9, I12, U1 to U4, U7, U9 and U18).
func TestLoadFindings(t *testing.T) {
	deep := strings.Repeat("<a>", 260) + strings.Repeat("</a>", 260)
	var attrs strings.Builder
	for i := range 257 {
		fmt.Fprintf(&attrs, ` a%d="x"`, i)
	}
	// An inline schema with targetNamespace, elementFormDefault and n more
	// attributes, and the 5 declarations it inherits from head. The
	// attributes are a declaration and foreign ones, which a schema may
	// carry.
	schemaWith := func(n int) string {
		var b strings.Builder
		b.WriteString(` xmlns:f="urn:f"`)
		for i := range n - 1 {
			fmt.Fprintf(&b, ` f:a%d="x"`, i)
		}
		return strings.Replace(valid, `<xs:schema targetNamespace="urn:t"`, `<xs:schema targetNamespace="urn:t"`+b.String(), 1)
	}
	tests := []struct {
		name  string
		files map[string]string
		want  []at
	}{
		{"valid", map[string]string{"svc.wsdl": valid}, nil},
		// I1
		{"malformed WSDL", map[string]string{
			"svc.wsdl": doc(shipment, components+"  <message name=\"Bad\"><part name=\"p\" element=\"tns:getShipment\"></message>\n"),
		}, []at{{invalid, "svc.wsdl", `<message name="Bad">`, 0, "not well-formed XML"}}},
		{"malformed inline schema", map[string]string{
			"svc.wsdl": doc(shipment+"\n      <xs:element name=\"open\">", components),
		}, []at{{invalid, "svc.wsdl", "</xs:schema>", 0, "not well-formed XML"}}},
		{"malformed schema file", map[string]string{
			"svc.wsdl": including("a.xsd"),
			"a.xsd":    xsdFile("urn:t", `  <xs:element name="a">`),
		}, []at{{invalid, "a.xsd", "</xs:schema>", 0, "not well-formed XML"}}},
		// I2
		{"root is a schema", map[string]string{"svc.wsdl": xsdFile("urn:t", "")},
			[]at{{invalid, "svc.wsdl", "<xs:schema", 0, `the root element is "{http://www.w3.org/2001/XMLSchema}schema", not wsdl:definitions`}}},
		{"root is another element", map[string]string{"svc.wsdl": "<?xml version=\"1.0\"?>\n\n<other/>\n"},
			[]at{{invalid, "svc.wsdl", "<other/>", 0, `the root element is "other"`}}},
		// I3
		{"root of a wsdl:import", map[string]string{
			"svc.wsdl":  doc(shipment, "  <import namespace=\"urn:o\" location=\"other.xml\"/>\n"+components),
			"other.xml": `<other xmlns="urn:o"/>`,
		}, []at{{invalid, "svc.wsdl", "<import ", 0, "neither wsdl:definitions nor xs:schema"}}},
		{"root of an xs:include", map[string]string{
			"svc.wsdl":  including("more.wsdl"),
			"more.wsdl": head + "</definitions>\n",
		}, []at{{invalid, "svc.wsdl", "<xs:include", 0, `names a file whose root element is "{http://schemas.xmlsoap.org/wsdl/}definitions", not xs:schema`}}},
		// I4
		{"no file", map[string]string{"svc.wsdl": including("missing.xsd")},
			[]at{{invalid, "svc.wsdl", "<xs:include", 0, `the xs:include location "missing.xsd" names no file`}}},
		{"case of a file", map[string]string{"svc.wsdl": including("Common.xsd"), "common.xsd": xsdFile("urn:t", "")},
			[]at{{invalid, "svc.wsdl", "<xs:include", 0, `differs in case from the file "common.xsd"`}}},
		{"case of a directory", map[string]string{"svc.wsdl": including("XSD/common.xsd"), "xsd/common.xsd": xsdFile("urn:t", "")},
			[]at{{invalid, "svc.wsdl", "<xs:include", 0, `differs in case from the file "xsd"`}}},
		{"normalization of a name", map[string]string{"svc.wsdl": including("caf\u00e9.xsd"), "cafe\u0301.xsd": xsdFile("urn:t", "")},
			[]at{{invalid, "svc.wsdl", "<xs:include", 0, "names no file"}}},
		{"a file as a directory", map[string]string{"svc.wsdl": including("common.xsd/a.xsd"), "common.xsd": xsdFile("urn:t", "")},
			[]at{{invalid, "svc.wsdl", "<xs:include", 0, "names no file"}}},
		{"wsdl:import of no file", map[string]string{"svc.wsdl": doc(shipment, "  <import namespace=\"urn:t\" location=\"more.wsdl\"/>\n"+components)},
			[]at{{invalid, "svc.wsdl", "<import ", 0, `the wsdl:import location "more.wsdl" names no file`}}},
		// I5
		{"required attributes", map[string]string{
			"svc.wsdl": doc(shipment, components+`  <message><part name="body" element="tns:getShipment"/></message>
  <message name="NoPartName"><part element="tns:getShipment"/></message>
  <message name="Neither"><part name="p"/></message>
  <message name="Both"><part name="p" element="tns:getShipment" type="xs:string"/></message>
  <message name="EmptyName" ><part name="" element="tns:getShipment"/></message>
  <portType><operation><input/></operation></portType>
  <binding name="NoType"><soap:binding/></binding>
  <binding type="tns:Shipments"/>
  <binding name="Headers" type="tns:Shipments"><operation name="getShipment"><input><soap:header use="literal"/></input></operation></binding>
  <binding name="OutHeaders" type="tns:Shipments"><operation name="getShipment"><output><soap12:header/></output></operation></binding>
  <import location="x.wsdl"/>
  <import namespace="urn:x"/>
`),
			"x.wsdl": strings.Replace(head, "urn:t", "urn:x", 2) + "</definitions>\n",
		}, []at{
			{invalid, "svc.wsdl", `<message><part`, 0, "wsdl:message has no attribute name"},
			{invalid, "svc.wsdl", `"NoPartName"`, 0, "wsdl:part has no attribute name"},
			{invalid, "svc.wsdl", `"Neither"`, 0, `the wsdl:part "p" has neither the attribute element nor type`},
			{invalid, "svc.wsdl", `"Both"`, 0, `the wsdl:part "p" has both the attribute element and type`},
			{invalid, "svc.wsdl", `"EmptyName"`, 0, "wsdl:part has no attribute name"},
			{invalid, "svc.wsdl", "<portType><operation>", 0, "wsdl:portType has no attribute name"},
			{invalid, "svc.wsdl", "<portType><operation>", 0, "wsdl:operation has no attribute name"},
			{invalid, "svc.wsdl", "<portType><operation>", 0, "wsdl:input has no attribute message"},
			{invalid, "svc.wsdl", `"NoType"`, 0, "wsdl:binding has no attribute type"},
			{invalid, "svc.wsdl", `<binding type=`, 0, "wsdl:binding has no attribute name"},
			{invalid, "svc.wsdl", `"Headers"`, 0, "soap:header has no attribute message"},
			{invalid, "svc.wsdl", `"Headers"`, 0, "soap:header has no attribute part"},
			{invalid, "svc.wsdl", `"OutHeaders"`, 0, "soap12:header has no attribute message"},
			{invalid, "svc.wsdl", `"OutHeaders"`, 0, "soap12:header has no attribute part"},
			{invalid, "svc.wsdl", `<import location=`, 0, "wsdl:import has no attribute namespace"},
			{invalid, "svc.wsdl", `<import namespace="urn:x"/>`, 0, "wsdl:import has no attribute location"},
			// The bindings without SOAP or HTTP are warnings (W1, W2).
			{CodeDocumentUnchecked, "svc.wsdl", `"NoType"`, 0, `the SOAP binding "NoType" has the transport "", not HTTP`},
			{CodeDocumentUnchecked, "svc.wsdl", `<binding type=`, 0, "is not a SOAP binding"},
			{CodeDocumentUnchecked, "svc.wsdl", `"Headers"`, 0, `the binding "Headers" is not a SOAP binding`},
			{CodeDocumentUnchecked, "svc.wsdl", `"OutHeaders"`, 0, `the binding "OutHeaders" is not a SOAP binding`},
		}},
		{"qualified names", map[string]string{
			"svc.wsdl": doc(shipment, components+`  <message name="Unbound"><part name="p" element="nope:e"/></message>
  <message name="NoName"><part name="p" type=":x"/></message>
  <message name="TwoColons"><part name="p" type="a:b:c"/></message>
`),
		}, []at{
			{invalid, "svc.wsdl", `"Unbound"`, 0, `the prefix "nope" of the attribute element of wsdl:part is not declared`},
			{invalid, "svc.wsdl", `"NoName"`, 0, `the attribute type of wsdl:part is no qualified name: ":x"`},
			{invalid, "svc.wsdl", `"TwoColons"`, 0, `the attribute type of wsdl:part is no qualified name: "a:b:c"`},
		}},
		{"extension elements twice", map[string]string{
			"svc.wsdl": doc(shipment, `  <message name="GetShipment"><part name="body" element="tns:getShipment"/></message>
  <portType name="Shipments"><operation name="getShipment"><input message="tns:GetShipment"/><input message="tns:GetShipment" name="again"/></operation></portType>
  <binding name="ShipmentsSoap" type="tns:Shipments">
    <soap:binding style="document" transport="http://schemas.xmlsoap.org/soap/http"/>
    <soap12:binding style="document"/>
    <operation name="getShipment">
      <soap:operation soapAction="a"/>
      <soap:operation soapAction="b"/>
      <input><soap:body/><soap:body parts="x"/></input>
      <input name="second"/>
    </operation>
  </binding>
`),
		}, []at{
			{invalid, "svc.wsdl", `name="again"`, 0, `the wsdl:operation "getShipment" has a second wsdl:input`},
			{invalid, "svc.wsdl", `<soap12:binding`, 0, `the wsdl:binding "ShipmentsSoap" has a second SOAP binding element`},
			{invalid, "svc.wsdl", `soapAction="b"`, 0, `the wsdl:operation "getShipment" has a second SOAP operation element`},
			{invalid, "svc.wsdl", `parts="x"`, 0, "the wsdl:input has a second soap:body"},
			{invalid, "svc.wsdl", `<input name="second"/>`, 0, `the wsdl:operation "getShipment" has a second wsdl:input`},
		}},
		// I7
		{"a message twice in one file", map[string]string{
			"svc.wsdl": doc(shipment, components+"  <message name=\"GetShipment\"><part name=\"other\" element=\"tns:getShipment\"/></message>\n"),
		}, []at{{invalid, "svc.wsdl", `name="other"`, 0, `the message "{urn:t}GetShipment" is declared a second time; the first is in svc.wsdl at line 10`}}},
		{"components twice in two files", map[string]string{
			"svc.wsdl": doc(shipment, "  <import namespace=\"urn:t\" location=\"more.wsdl\"/>\n"+components),
			"more.wsdl": head + `  <portType name="Shipments"/>
  <binding name="ShipmentsSoap" type="tns:Shipments"/>
  <message name="Other"/>
</definitions>
`,
		}, []at{
			{invalid, "more.wsdl", `<portType name="Shipments"/>`, 0, `the portType "{urn:t}Shipments" is declared a second time; the first is in svc.wsdl at line 12`},
			{invalid, "more.wsdl", `<binding name="ShipmentsSoap"`, 0, `the binding "{urn:t}ShipmentsSoap" is declared a second time; the first is in svc.wsdl`},
			{CodeDocumentUnchecked, "more.wsdl", `<binding name="ShipmentsSoap"`, 0, "is not a SOAP binding"},
		}},
		{"one name in two namespaces", map[string]string{
			"svc.wsdl": doc(shipment, "  <import namespace=\"urn:x\" location=\"x.wsdl\"/>\n"+components),
			"x.wsdl":   strings.Replace(head, `targetNamespace="urn:t"`, `targetNamespace="urn:x"`, 1) + "  <message name=\"GetShipment\"/>\n</definitions>\n",
		}, nil},
		// I9
		{"wsdl:import of another namespace", map[string]string{
			"svc.wsdl":  doc(shipment, "  <import namespace=\"urn:wrong\" location=\"more.wsdl\"/>\n"+components),
			"more.wsdl": head + "</definitions>\n",
		}, []at{{invalid, "svc.wsdl", "<import ", 0, `the wsdl:import names the namespace "urn:wrong", but "more.wsdl" has the target namespace "urn:t"`}}},
		{"wsdl:import of a schema of another namespace", map[string]string{
			"svc.wsdl":  doc(shipment, "  <import namespace=\"urn:x\" location=\"types.xsd\"/>\n"+components),
			"types.xsd": xsdFile("urn:y", ""),
		}, []at{{invalid, "svc.wsdl", "<import ", 0, `but "types.xsd" has the target namespace "urn:y"`}}},
		{"wsdl:import of a schema", map[string]string{
			"svc.wsdl":  doc(shipment, "  <import namespace=\"urn:x\" location=\"types.xsd\"/>\n"+components),
			"types.xsd": xsdFile("urn:x", ""),
		}, nil},
		{"wsdl:import in a cycle", map[string]string{
			"svc.wsdl":  doc(shipment, "  <import namespace=\"urn:t\" location=\"more.wsdl\"/>\n"+components),
			"more.wsdl": head + "  <import namespace=\"urn:t\" location=\"svc.wsdl\"/>\n</definitions>\n",
		}, nil},
		// I12
		{"style and use", map[string]string{
			"svc.wsdl": doc(shipment, `  <message name="GetShipment"><part name="body" element="tns:getShipment"/></message>
  <portType name="Shipments"><operation name="getShipment"><input message="tns:GetShipment"/></operation></portType>
  <binding name="ShipmentsSoap" type="tns:Shipments">
    <soap:binding style="doc" transport="http://schemas.xmlsoap.org/soap/http"/>
    <operation name="getShipment">
      <soap:operation style="RPC"/>
      <input><soap:body use="lit"/></input>
    </operation>
  </binding>
`),
		}, []at{
			{invalid, "svc.wsdl", `style="doc"`, 0, `the style "doc" is neither document nor rpc`},
			{invalid, "svc.wsdl", `style="RPC"`, 0, `the style "RPC" is neither document nor rpc`},
			{invalid, "svc.wsdl", `use="lit"`, 0, `the use "lit" of soap:body is neither literal nor encoded`},
		}},
		// U1
		{"WSDL 2.0", map[string]string{"svc.wsdl": "<?xml version=\"1.0\"?>\n<description xmlns=\"http://www.w3.org/ns/wsdl\"/>\n"},
			[]at{{unsupported, "svc.wsdl", "<description", 0, "WSDL 2.0"}}},
		{"wsdl:import of WSDL 2.0", map[string]string{
			"svc.wsdl": doc(shipment, "  <import namespace=\"urn:v2\" location=\"v2.wsdl\"/>\n"+components),
			"v2.wsdl":  "<?xml version=\"1.0\"?>\n<!-- WSDL 2.0 -->\n<description xmlns=\"http://www.w3.org/ns/wsdl\" targetNamespace=\"urn:v2\"/>\n",
		}, []at{{unsupported, "v2.wsdl", "<description", 0, "convert the document to WSDL 1.1"}}},
		// U2
		{"WSDL in ISO-8859-1", map[string]string{"svc.wsdl": strings.Replace(valid, `encoding="UTF-8"`, `encoding="ISO-8859-1"`, 1)},
			[]at{{unsupported, "svc.wsdl", "", 1, "convert the file to UTF-8"}}},
		{"schema in UTF-16", map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": "\xfe\xff\x00<\x00a\x00/\x00>"},
			[]at{{unsupported, "a.xsd", "", 1, "convert the file to UTF-8"}}},
		// U3
		{"DOCTYPE in WSDL", map[string]string{"svc.wsdl": strings.Replace(valid, "<definitions ", "<!DOCTYPE definitions>\n<definitions ", 1)},
			[]at{{unsupported, "svc.wsdl", "", 2, "remove the DOCTYPE"}}},
		{"DOCTYPE in a schema file", map[string]string{
			"svc.wsdl": including("a.xsd"),
			"a.xsd":    "<?xml version=\"1.0\"?>\n<!DOCTYPE xs:schema [<!ENTITY e \"x\">]>\n<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"/>\n",
		}, []at{{unsupported, "a.xsd", "", 2, "remove the DOCTYPE"}}},
		{"XML 1.1", map[string]string{"svc.wsdl": strings.Replace(valid, `version="1.0"`, `version="1.1"`, 1)},
			[]at{{unsupported, "svc.wsdl", "", 1, "use XML 1.0"}}},
		{"an entity", map[string]string{"svc.wsdl": doc(shipment, components+"  <documentation>a&nbsp;b</documentation>\n")},
			[]at{{unsupported, "svc.wsdl", "&nbsp;", 0, "replace the entity by its character"}}},
		// U4: the reader's limits, those of the library's compile
		{"depth", map[string]string{
			"svc.wsdl": including("a.xsd"),
			"a.xsd":    xsdFile("urn:t", "  <xs:annotation><xs:appinfo>"+deep+"</xs:appinfo></xs:annotation>"),
		}, []at{{unsupported, "a.xsd", "<xs:annotation>", 0, "the file nests elements deeper than 256 levels, a limit of the validator"}}},
		{"attributes", map[string]string{
			"svc.wsdl": doc(shipment+"\n      <xs:element name=\"many\""+attrs.String()+"/>", components),
		}, []at{{unsupported, "svc.wsdl", `name="many"`, 0, "an element has more than 256 attributes, a limit of the validator"}}},
		// The library reads the extracted xs:schema with the declarations
		// it inherits: 252 attributes and 5 declarations are 257.
		{"attributes with the inherited declarations", map[string]string{"svc.wsdl": schemaWith(250)},
			[]at{{unsupported, "svc.wsdl", "<xs:schema", 0, "an element has more than 256 attributes"}}},
		{"attributes with the inherited declarations at the limit", map[string]string{"svc.wsdl": schemaWith(249)}, nil},
		{"token", map[string]string{
			"svc.wsdl": including("a.xsd"),
			"a.xsd":    xsdFile("urn:t", `  <xs:element name="big" fixed="`+strings.Repeat("x", 4<<20+1)+`"/>`),
		}, []at{{unsupported, "a.xsd", `name="big"`, 0, "a name, value or text has more than 4 MiB, a limit of the validator"}}},
		// U7
		{"xml:base", map[string]string{
			"svc.wsdl": strings.Replace(doc(shipment+`
      <xs:element name="based" xml:base="sub/"/>
      <xs:annotation><xs:documentation><p xml:base="docs/">text</p></xs:documentation><xs:appinfo><x xml:base="a/"/></xs:appinfo></xs:annotation>`,
				components+`  <message name="Based" xml:base="m/"/>
  <documentation><p xml:base="docs/"/></documentation>
`), `<xs:schema targetNamespace="urn:t"`, `<xs:schema xml:base="schema/" targetNamespace="urn:t"`, 1),
		}, []at{
			{unsupported, "svc.wsdl", `xml:base="schema/"`, 0, "xml:base is not supported: remove it, it changes where relative locations point"},
			{unsupported, "svc.wsdl", `xml:base="sub/"`, 0, "xml:base is not supported"},
			{unsupported, "svc.wsdl", `xml:base="m/"`, 0, "xml:base is not supported"},
		}},
		{"xml:base on the root and in a schema file", map[string]string{
			"svc.wsdl": strings.Replace(including("a.xsd"), `targetNamespace="urn:t">`, `targetNamespace="urn:t" xml:base="x/">`, 1),
			"a.xsd":    xsdFile("urn:t", "\n\n  <xs:element name=\"a\" xml:base=\"y/\"/>"),
		}, []at{
			{unsupported, "svc.wsdl", "<definitions ", 0, "xml:base"}, // the line where its element starts
			{unsupported, "a.xsd", `xml:base="y/"`, 0, "xml:base"},
		}},
		// U9
		{"encoded", map[string]string{
			"svc.wsdl": doc(shipment, `  <message name="GetShipment"><part name="body" element="tns:getShipment"/></message>
  <portType name="Shipments"><operation name="getShipment"><input message="tns:GetShipment"/></operation></portType>
  <binding name="ShipmentsSoap" type="tns:Shipments">
    <soap:binding style="rpc" transport="http://schemas.xmlsoap.org/soap/http"/>
    <operation name="getShipment">
      <input>
        <soap:body use="encoded" namespace="urn:t" encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"/>
        <soap:header message="tns:GetShipment" part="body" use="encoded">
          <soap:headerfault message="tns:GetShipment" part="body" use="encoded" />
        </soap:header>
      </input>
      <output><soap:body use="encoded" /></output>
      <fault name="f"><soap:fault name="f" use="encoded"/></fault>
    </operation>
  </binding>
  <binding name="Soap12" type="tns:Shipments">
    <soap12:binding style="rpc" transport="http://schemas.xmlsoap.org/soap/http"/>
    <operation name="getShipment"><input><soap12:body use=" encoded "/></input></operation>
  </binding>
`),
		}, []at{
			{unsupported, "svc.wsdl", `<soap:body use="encoded" namespace`, 0, `soap:body has use="encoded": the validator does not support SOAP encoding`},
			{unsupported, "svc.wsdl", `<soap:header message`, 0, `soap:header has use="encoded"`},
			{unsupported, "svc.wsdl", `<soap:headerfault`, 0, `soap:headerfault has use="encoded"`},
			{unsupported, "svc.wsdl", `<soap:body use="encoded" />`, 0, `soap:body has use="encoded"`},
			{unsupported, "svc.wsdl", `<soap:fault`, 0, `soap:fault has use="encoded"`},
			{unsupported, "svc.wsdl", `<soap12:body`, 0, `soap12:body has use="encoded"`},
		}},
		// U18
		{"inline schema of 2000", map[string]string{
			"svc.wsdl": strings.Replace(valid, "  </types>", `    <old:schema xmlns:old="http://www.w3.org/2000/10/XMLSchema" targetNamespace="urn:old"><old:element name="x" xml:base="ignored/"/></old:schema>
  </types>`, 1),
		}, []at{{unsupported, "svc.wsdl", "<old:schema", 0, "convert it to XML Schema 1.0"}}},
		{"schema file of 1999", map[string]string{
			"svc.wsdl": including("old.xsd"),
			"old.xsd":  "<?xml version=\"1.0\"?>\n<xsd:schema xmlns:xsd=\"http://www.w3.org/1999/XMLSchema\"/>\n",
		}, []at{{unsupported, "old.xsd", "<xsd:schema", 0, "convert it to XML Schema 1.0"}}},
		// The library maps a location of a schema to one source.
		{"one location for two sources", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="http://schemas.xmlsoap.org/soap/envelope/" schemaLocation="t.xsd"/>
      <xs:include schemaLocation="t.xsd"/>`+shipment, components),
			"t.xsd": xsdFile("urn:t", ""),
		}, []at{
			{invalid, "svc.wsdl", "<xs:include", 0, `the location "t.xsd" stands for two schema documents in one schema`},
			{CodeDocumentUnchecked, "svc.wsdl", "<xs:import", 0, `the xs:import location "t.xsd" is not read: the validator uses its own schema of the namespace`},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match(t, tt.files, findingsOf(t, mapFS(tt.files), "svc.wsdl"), tt.want)
		})
	}
}
