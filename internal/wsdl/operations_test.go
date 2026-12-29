package wsdl

import (
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// tableText writes the operation tables of a document, one line per
// candidate: the version, the first element in Body or "-" for no parts,
// the operation and its sorted actions. Lines of one key keep the order of
// the candidates; the keys are sorted.
func tableText(d *Document) string {
	var b strings.Builder
	for _, v := range []version{soap11, soap12} {
		t := d.tables[v]
		name := "soap11"
		if v == soap12 {
			name = "soap12"
		}
		if !t.bound {
			continue
		}
		fmt.Fprintf(&b, "%s bound\n", name)
		keys := slices.SortedFunc(maps.Keys(t.byBody), func(a, c xml.Name) int { return strings.Compare(expanded(a), expanded(c)) })
		for _, k := range keys {
			for _, op := range t.byBody[k] {
				fmt.Fprintf(&b, "%s %s %s %s\n", name, expanded(k), op.name, strings.Join(slices.Sorted(maps.Keys(op.actions)), " "))
			}
		}
		for _, op := range t.noParts {
			fmt.Fprintf(&b, "%s - %s %s\n", name, op.name, strings.Join(slices.Sorted(maps.Keys(op.actions)), " "))
		}
	}
	return b.String()
}

// mustLoad loads a document that has no error findings.
func mustLoad(t *testing.T, files map[string]string, name string) *Document {
	t.Helper()
	d, err := Load(mapFS(files), name)
	if err != nil {
		if le, ok := err.(*LoadError); ok {
			for _, f := range le.Findings {
				t.Logf("%s %s:%d %s", f.Code, f.File, f.Line, f.Message)
			}
		}
		t.Fatalf("Load: %v", err)
	}
	return d
}

// service is a WSDL file of urn:t with an inline schema, messages, port
// types and bindings.
func service(schema, wsdl string) string {
	return doc(schema, wsdl)
}

// bindingOver starts a SOAP binding over HTTP of version 11 or 12.
func bindingOver(name, portType string, v int, style string) string {
	p := "soap"
	if v == 12 {
		p = "soap12"
	}
	s := ""
	if style != "" {
		s = fmt.Sprintf(` style="%s"`, style)
	}
	return fmt.Sprintf("  <binding name=\"%s\" type=\"%s\">\n    <%s:binding transport=\"http://schemas.xmlsoap.org/soap/http\"%s/>\n", name, portType, p, s)
}

// TestOperationTables checks the tables of operations per version (design
// 3.7, 7.1): document and rpc, parts=, header parts, two bindings of one
// portType, both versions, operations without parts, shared input elements
// and the actions, white space trimmed.
func TestOperationTables(t *testing.T) {
	elements := `      <xs:element name="getShipment"><xs:complexType/></xs:element>
      <xs:element name="list"><xs:complexType/></xs:element>
      <xs:element name="auth" type="xs:string"/>
      <xs:element name="extra" type="xs:string"/>`
	tests := []struct {
		name  string
		wsdl  string
		table string
	}{
		{"one document operation", components, `soap11 bound
soap11 {urn:t}getShipment Shipments/getShipment urn:t/getShipment urn:t:Shipments:getShipment
`},
		{"two bindings of one portType, both versions", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="Shipments"><operation name="getShipment"><input message="tns:Get"/><output message="tns:Get"/></operation></portType>
` + bindingOver("Http", "tns:Shipments", 11, "") + `    <operation name="getShipment"><soap:operation soapAction="urn:a"/><input><soap:body/></input></operation>
  </binding>
` + bindingOver("Https", "tns:Shipments", 11, "") + `    <operation name="getShipment"><soap:operation soapAction=" urn:b "/><input><soap:body/></input></operation>
  </binding>
` + bindingOver("Soap12", "tns:Shipments", 12, "document") + `    <operation name="getShipment"><soap12:operation soapAction="urn:c"/><input><soap12:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment Shipments/getShipment urn:a urn:b urn:c urn:t:Shipments:getShipment urn:t:Shipments:getShipmentRequest
soap12 bound
soap12 {urn:t}getShipment Shipments/getShipment urn:a urn:b urn:c urn:t:Shipments:getShipment urn:t:Shipments:getShipmentRequest
`},
		// CXF builds the default action of an input without a name
		// without "Request": both count. A named input and a one-way
		// operation have one default action.
		{"the default action of CXF", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="List"><part name="body" element="tns:list"/></message>
  <portType name="P">
    <operation name="get"><input message="tns:Get"/><output message="tns:Get"/></operation>
    <operation name="list"><input name="All" message="tns:List"/><output message="tns:List"/></operation>
    <operation name="put"><input message="tns:Get"/></operation>
  </portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:body/></input></operation>
    <operation name="list"><input name="All"><soap:body/></input></operation>
    <operation name="put"><input><soap:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment P/get urn:t:P:get urn:t:P:getRequest
soap11 {urn:t}getShipment P/put urn:t:P:put
soap11 {urn:t}list P/list urn:t:P:All
`},
		{"parts=, header parts and no parts", `  <message name="Get"><part name="auth" element="tns:auth"/><part name="body" element="tns:getShipment"/></message>
  <message name="Header"><part name="extra" element="tns:extra"/></message>
  <message name="Empty"/>
  <message name="OnlyHeader"><part name="auth" element="tns:auth"/></message>
  <portType name="Shipments">
    <operation name="byParts"><input message="tns:Get" wsam:Action="&#9; urn:explicit&#10;" xmlns:wsam="http://www.w3.org/2007/05/addressing/metadata"/></operation>
    <operation name="byHeader"><input message="tns:Get" name="In"/></operation>
    <operation name="ping"><input message="tns:Empty"/></operation>
    <operation name="headerOnly"><input message="tns:OnlyHeader"/></operation>
    <operation name="notification"><output message="tns:Empty"/></operation>
  </portType>
` + bindingOver("B", "tns:Shipments", 11, "") + `    <operation name="byParts"><input><soap:body parts="body"/></input></operation>
    <operation name="byHeader"><input><soap:header message="tns:Get" part="auth"/><soap:header message="tns:Header" part="extra"/><soap:body/></input></operation>
    <operation name="ping"><soap:operation soapAction=""/><input><soap:body/></input></operation>
    <operation name="headerOnly"><input><soap:header message="tns:OnlyHeader" part="auth"/><soap:body/></input></operation>
    <operation name="notification"><output><soap:body/></output></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment Shipments/byParts urn:explicit
soap11 {urn:t}getShipment Shipments/byHeader urn:t:Shipments:In
soap11 - Shipments/ping urn:t:Shipments:ping
soap11 - Shipments/headerOnly urn:t:Shipments:headerOnly
`},
		// The attribute Action counts in the four namespaces that Axis2
		// reads as wsaw:Action, and it takes the place of the default
		// action. An Action in another namespace is no action.
		{"the namespaces of Action", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="List"><part name="body" element="tns:list"/></message>
  <portType name="P" xmlns:wsam="http://www.w3.org/2007/05/addressing/metadata" xmlns:wsaw="http://www.w3.org/2006/05/addressing/wsdl" xmlns:wsa="http://www.w3.org/2005/08/addressing" xmlns:sub="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:old="http://schemas.xmlsoap.org/ws/2004/03/addressing">
    <operation name="byWSAM"><input message="tns:Get" wsam:Action="urn:wsam"/></operation>
    <operation name="byWSAW"><input message="tns:Get" wsaw:Action="urn:wsaw"/></operation>
    <operation name="byWSA10"><input message="tns:Get" wsa:Action="urn:wsa10"/></operation>
    <operation name="by2004"><input message="tns:Get" sub:Action="urn:2004"/></operation>
    <operation name="byOther"><input message="tns:List" old:Action="urn:other"/></operation>
  </portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="byWSAM"><input><soap:body/></input></operation>
    <operation name="byWSAW"><input><soap:body/></input></operation>
    <operation name="byWSA10"><input><soap:body/></input></operation>
    <operation name="by2004"><input><soap:body/></input></operation>
    <operation name="byOther"><input><soap:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment P/byWSAM urn:wsam
soap11 {urn:t}getShipment P/byWSAW urn:wsaw
soap11 {urn:t}getShipment P/byWSA10 urn:wsa10
soap11 {urn:t}getShipment P/by2004 urn:2004
soap11 {urn:t}list P/byOther urn:t:P:byOther
`},
		{"rpc", `  <message name="Add"><part name="a" type="xs:int"/><part name="b" type="tns:Money"/></message>
  <message name="None"/>
  <portType name="Calc"><operation name="add"><input message="tns:Add"/></operation><operation name="now"><input message="tns:None"/></operation></portType>
` + bindingOver("B", "tns:Calc", 11, "rpc") + `    <operation name="add"><input><soap:body namespace="urn:calc"/></input></operation>
    <operation name="now"><input><soap:body namespace="urn:calc"/></input></operation>
  </binding>
` + bindingOver("B12", "tns:Calc", 12, "") + `    <operation name="add"><soap12:operation style="rpc"/><input><soap12:body namespace="urn:calc"/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:calc}add Calc/add urn:t:Calc:add
soap11 {urn:calc}now Calc/now urn:t:Calc:now
soap12 bound
soap12 {urn:calc}add Calc/add urn:t:Calc:add
`},
		// Q6 (a): operations may share an input element; the action
		// chooses, and the first in document order names it.
		{"one element for two operations", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="A"><operation name="get"><input message="tns:Get"/></operation></portType>
  <portType name="B"><operation name="fetch"><input message="tns:Get"/></operation></portType>
` + bindingOver("BA", "tns:A", 11, "") + `    <operation name="get"><soap:operation soapAction="urn:get"/><input><soap:body/></input></operation>
  </binding>
` + bindingOver("BB", "tns:B", 11, "") + `    <operation name="fetch"><soap:operation soapAction="urn:fetch"/><input><soap:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment A/get urn:get urn:t:A:get
soap11 {urn:t}getShipment B/fetch urn:fetch urn:t:B:fetch
`},
		// An overloaded operation that the binding tells apart by the name
		// of its input.
		{"overloaded, told apart", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="List"><part name="body" element="tns:list"/></message>
  <portType name="P">
    <operation name="get"><input name="One" message="tns:Get"/></operation>
    <operation name="get"><input name="All" message="tns:List"/></operation>
  </portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input name="All"><soap:body/></input></operation>
    <operation name="get"><input name="One"><soap:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment P/get urn:t:P:One
soap11 {urn:t}list P/get urn:t:P:All
`},
		// The transport of the SOAP 1.2 binding counts for both versions.
		{"the transports", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
  <binding name="B11" type="tns:P"><soap:binding transport="http://www.w3.org/2003/05/soap/bindings/HTTP/"/>
    <operation name="get"><input><soap:body/></input></operation>
  </binding>
  <binding name="B12" type="tns:P"><soap12:binding transport="http://www.w3.org/2003/05/soap/bindings/HTTP/"/>
    <operation name="get"><input><soap12:body/></input></operation>
  </binding>
`, `soap11 bound
soap11 {urn:t}getShipment P/get urn:t:P:get
soap12 bound
soap12 {urn:t}getShipment P/get urn:t:P:get
`},
		// A binding without wsdl:input or soap:body takes the defaults.
		{"no soap:body", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation><operation name="list"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 12, "") + `    <operation name="get"><input/></operation>
    <operation name="list"/>
  </binding>
`, `soap12 bound
soap12 {urn:t}getShipment P/get urn:t:P:get
soap12 {urn:t}getShipment P/list urn:t:P:list
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema := elements + "\n      <xs:simpleType name=\"Money\"><xs:restriction base=\"xs:decimal\"/></xs:simpleType>"
			d := mustLoad(t, map[string]string{"svc.wsdl": service(schema, tt.wsdl)}, "svc.wsdl")
			if got := tableText(d); got != tt.table {
				t.Errorf("table:\n%s\nwant:\n%s", got, tt.table)
			}
		})
	}
}

// TestDefaultAction checks the default action of WS-Addressing 1.0
// Metadata 4.4.4 (Q1 (a)).
func TestDefaultAction(t *testing.T) {
	tests := []struct {
		tns, portType, op, input string
		output                   bool
		want                     string
	}{
		{"http://example.com/hr", "HR", "Holiday", "", true, "http://example.com/hr/HR/HolidayRequest"},
		{"http://example.com/hr/", "HR", "Holiday", "", true, "http://example.com/hr/HR/HolidayRequest"},
		{"http://example.com/hr", "HR", "Holiday", "", false, "http://example.com/hr/HR/Holiday"},
		{"http://example.com/hr", "HR", "Holiday", "HolidayIn", true, "http://example.com/hr/HR/HolidayIn"},
		{"urn:example:hr", "HR", "Holiday", "", true, "urn:example:hr:HR:HolidayRequest"},
		{"URN:example:hr", "HR", "Holiday", "", false, "URN:example:hr:HR:Holiday"},
		{"urn:example:hr:", "HR", "Holiday", "", false, "urn:example:hr:HR:Holiday"},
		{"", "HR", "Holiday", "", false, "/HR/Holiday"},
	}
	for _, tt := range tests {
		po := &portTypeOperation{name: tt.op, input: &portTypeInput{name: tt.input}, output: tt.output}
		if got := defaultAction(xml.Name{Space: tt.tns, Local: tt.portType}, po); got != tt.want {
			t.Errorf("%s %s %s: got %q, want %q", tt.tns, tt.portType, tt.op, got, tt.want)
		}
	}
}

// TestOperationFindings checks the findings about bindings and operations
// at their lines (design 3.10: I6, I8, U10 to U12, U14 to U16, W1 to W4).
func TestOperationFindings(t *testing.T) {
	schema := shipment + `
      <xs:element name="other" type="xs:string"/>
      <xs:element name="add" type="xs:string"/>`
	tests := []struct {
		name string
		wsdl string
		want []at
	}{
		// I8
		{"a binding operation without a portType operation", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:body/></input></operation>
    <operation name="missing"><input><soap:body/></input></operation>
  </binding>
`, []at{{invalid, "svc.wsdl", `<operation name="missing">`, 0, `the binding operation "missing" has no operation of that name in the portType "P"`}}},
		// I6
		{"unresolved WSDL names", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="WithHeader"><part name="h" element="tns:other"/></message>
  <portType name="P">
    <operation name="get"><input message="tns:NoMessage"/></operation>
    <operation name="put"><input message="tns:Get"/></operation>
  </portType>
` + bindingOver("NoPortType", "tns:NoSuch", 11, "") + `  </binding>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="put"><input>
      <soap:header message="tns:NoHeader" part="h"/>
      <soap:header message="tns:WithHeader" part="nope"/>
      <soap:body parts="body missingPart"/>
    </input></operation>
  </binding>
  <message name="Parts"><part name="e" element="tns:noElement"/><part name="t" type="tns:NoType"/><part name="x" type="xs:noBuiltin"/></message>
  <message name="Reply"><part name="e" element="tns:noReply"/></message>
  <message name="Unused"><part name="e" element="tns:noUse"/></message>
  <portType name="Q"><operation name="parts"><input message="tns:Parts"/><output message="tns:Reply"/></operation></portType>
`, []at{
			{invalid, "svc.wsdl", `tns:NoMessage`, 0, `the wsdl:input of the operation "get" refers to the message "{urn:t}NoMessage", which the document does not declare`},
			{invalid, "svc.wsdl", `"NoPortType"`, 0, `the binding "NoPortType" refers to the portType "{urn:t}NoSuch", which the document does not declare`},
			{invalid, "svc.wsdl", `tns:NoHeader`, 0, `the soap:header refers to the message "{urn:t}NoHeader", which the document does not declare`},
			{invalid, "svc.wsdl", `part="nope"`, 0, `the soap:header refers to the part "nope", which the message "{urn:t}WithHeader" does not have`},
			{invalid, "svc.wsdl", `missingPart`, 0, `soap:body names the part "missingPart", which the message "{urn:t}Get" does not have`},
			{invalid, "svc.wsdl", `tns:noElement`, 0, `the element "{urn:t}noElement" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:noElement`, 0, `the type "{urn:t}NoType" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:noElement`, 0, `the type "{http://www.w3.org/2001/XMLSchema}noBuiltin" is declared in no schema of the document`},
		}},
		// U6 through a part
		{"a part in a namespace without a schema", `  <message name="Get"><part name="body" element="o:x" xmlns:o="urn:other"/></message>
  <message name="Reply"><part name="body" element="o:y" xmlns:o="urn:other"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/><output message="tns:Reply"/></operation></portType>
` + components, []at{{unsupported, "svc.wsdl", `o:x`, 0, `the element "{urn:other}x" is in a namespace for which the document holds no schema: copy the schema next to the WSDL`}}},
		// The message of a soap:header of an input counts, even if no
		// portType names it.
		{"a header part in a namespace without a schema", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="Head"><part name="h" element="o:h" xmlns:o="urn:other"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:header message="tns:Head" part="h"/><soap:body/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `o:h`, 0, `the element "{urn:other}h" is in a namespace for which the document holds no schema: copy the schema next to the WSDL`}}},
		// U10
		{"rpc without a namespace", rpcCase(`<soap:body/>`, `type="xs:int"`), []at{{unsupported, "svc.wsdl", `<operation name="add"><input>`, 0,
			`the rpc operation "add" has no soap:body/@namespace, which the WS-I Basic Profile requires (R2717)`}}},
		{"rpc with an element part", rpcCase(`<soap:body namespace="urn:calc"/>`, `element="tns:other"`), []at{{unsupported, "svc.wsdl", `<operation name="add"><input>`, 0,
			`the rpc operation "add" has the part "a" with element=, which the WS-I Basic Profile forbids (R2203)`}}},
		{"rpc wrapper with two part lists", `  <message name="Add"><part name="a" type="xs:int"/></message>
  <message name="Add2"><part name="a" type="xs:long"/></message>
  <portType name="P"><operation name="add"><input message="tns:Add"/></operation></portType>
  <portType name="Q"><operation name="add"><input message="tns:Add2"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "rpc") + `    <operation name="add"><input><soap:body namespace="urn:calc"/></input></operation>
  </binding>
` + bindingOver("C", "tns:Q", 11, "rpc") + `    <operation name="add" ><input><soap:body namespace="urn:calc"/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<operation name="add" >`, 0, `the rpc operation "add" in the namespace "urn:calc" has other parts than in svc.wsdl at line 18`}}},
		{"rpc wrapper the document declares", rpcCase(`<soap:body namespace="urn:t"/>`, `type="xs:int"`), []at{{unsupported, "svc.wsdl", `<operation name="add"><input>`, 0,
			`the schemas declare the element "{urn:t}add", the wrapper of this rpc operation`}}},
		// U11
		{"document with a type part", `  <message name="Get"><part name="body" type="xs:string"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "document") + `    <operation name="get"><input><soap:body/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<operation name="get"><input><soap:body/>`, 0, `the document operation "get" has the body part "body" with type=, which the WS-I Basic Profile forbids (R2204): wrap the body parts in one element`}}},
		{"document with two body parts", `  <message name="Get"><part name="a" element="tns:getShipment"/><part name="b" element="tns:other"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:body/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<operation name="get"><input><soap:body/>`, 0, `the document operation "get" has 2 body parts, which the WS-I Basic Profile forbids (R2201): wrap the body parts in one element`}}},
		// U12
		{"a header part with type=", `  <message name="Get"><part name="body" element="tns:getShipment"/><part name="h" type="xs:string"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:header message="tns:Get" part="h"/><soap:body parts="body"/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<soap:header`, 0, `the soap:header binds the part "h" with type=, which the WS-I Basic Profile forbids (R2205)`}}},
		// U14
		{"an overloaded operation", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P">
    <operation name="get"><input message="tns:Get"/></operation>
    <operation name="get"><input name="Two" message="tns:Get"/></operation>
  </portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><soap:body/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<operation name="get"><input><soap:body/>`, 0, `the operation "get" is overloaded, and the binding cannot tell its operations apart, which the WS-I Basic Profile forbids (R2304)`}}},
		// U15
		{"SOAP with Attachments", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "") + `    <operation name="get"><input><mime:multipartRelated xmlns:mime="http://schemas.xmlsoap.org/wsdl/mime/"/></input></operation>
  </binding>
`, []at{{unsupported, "svc.wsdl", `<mime:multipartRelated`, 0, "mime:multipartRelated is SOAP with Attachments without XOP, which the validator does not support: use MTOM"}}},
		// U16, W1, W2
		{"no SOAP binding over HTTP", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
  <binding name="Get" type="tns:P"><http:binding verb="GET" xmlns:http="http://schemas.xmlsoap.org/wsdl/http/"/></binding>
  <binding name="Jms" type="tns:P"><soap:binding transport="http://www.example.org/2006/soap/jms"/></binding>
  <binding name="Twice" type="tns:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http//"/></binding>
`, []at{
			{unsupported, "svc.wsdl", "<definitions", 0, "the document has no SOAP 1.1 or 1.2 binding over HTTP: the validator checks SOAP 1.1 and 1.2 over HTTP only"},
			{CodeDocumentUnchecked, "svc.wsdl", `<binding name="Get"`, 0, `the binding "Get" is not a SOAP binding: the validator refuses requests for operations that only it binds`},
			{CodeDocumentUnchecked, "svc.wsdl", `<binding name="Jms"`, 0, `the SOAP binding "Jms" has the transport "http://www.example.org/2006/soap/jms", not HTTP: the validator ignores it`},
			{CodeDocumentUnchecked, "svc.wsdl", `<binding name="Twice"`, 0, `the SOAP binding "Twice" has the transport "http://schemas.xmlsoap.org/soap/http//", not HTTP`},
		}},
		// Both transports count with or without the last slash, for both
		// versions.
		{"transports with and without the last slash", `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <portType name="P"><operation name="get"><input message="tns:Get"/></operation></portType>
  <binding name="Slash" type="tns:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http/"/>
    <operation name="get"><input><soap:body/></input></operation>
  </binding>
  <binding name="Soap12" type="tns:P"><soap12:binding transport="http://www.w3.org/2003/05/soap/bindings/HTTP"/>
    <operation name="get"><input><soap12:body/></input></operation>
  </binding>
  <binding name="Soap12Slash" type="tns:P"><soap12:binding transport="http://www.w3.org/2003/05/soap/bindings/HTTP/"/>
    <operation name="get"><input><soap12:body/></input></operation>
  </binding>
`, nil},
		// W3, W4
		{"warnings", `  <wsp:Policy xmlns:wsp="http://www.w3.org/ns/ws-policy" xmlns:sp="http://docs.oasis-open.org/ws-sx/ws-securitypolicy/200702">
    <sp:EncryptedParts><sp:Body/></sp:EncryptedParts>
    <sp:SignedParts><sp:Body/></sp:SignedParts>
  </wsp:Policy>
` + components, []at{{CodeDocumentUnchecked, "svc.wsdl", `<sp:EncryptedParts><sp:Body/>`, 0, "the policy encrypts the body: the validator refuses every request whose body is encrypted"}}},
		// A policy that encrypts a header block, in both namespaces of
		// WS-SecurityPolicy: CXF through WSS4J and WCF send the block as
		// wsse11:EncryptedHeader, which the validator refuses (decided,
		// Andreas, 2026-12-28). An sp:Header outside sp:EncryptedParts, or
		// in an sp:EncryptedParts of the other namespace, encrypts nothing.
		{"a policy that encrypts a header block", `  <wsp:Policy xmlns:wsp="http://www.w3.org/ns/ws-policy" xmlns:sp="http://docs.oasis-open.org/ws-sx/ws-securitypolicy/200702" xmlns:sp05="http://schemas.xmlsoap.org/ws/2005/07/securitypolicy">
    <sp:EncryptedParts><sp:Header Name="ctx" Namespace="urn:shop"/></sp:EncryptedParts>
    <sp05:EncryptedParts>
      <sp05:Header Namespace="urn:shop"/>
      <sp:Header Name="other" Namespace="urn:shop"/>
    </sp05:EncryptedParts>
    <sp:SignedParts><sp:Header Name="signed" Namespace="urn:shop"/></sp:SignedParts>
  </wsp:Policy>
` + components, []at{
			{CodeDocumentUnchecked, "svc.wsdl", `<sp:EncryptedParts><sp:Header`, 0, "the policy encrypts a header block: the validator refuses every request with an encrypted header block"},
			{CodeDocumentUnchecked, "svc.wsdl", `<sp05:Header`, 0, "the policy encrypts a header block: the validator refuses every request with an encrypted header block"},
		}},
		// A policy that encrypts elements or their content, in both
		// namespaces: a client that follows it puts xenc:EncryptedData in
		// the place of a declared element or of its content, which pass 2
		// refuses. sp:SignedElements encrypts nothing.
		{"a policy that encrypts elements", `  <wsp:Policy xmlns:wsp="http://www.w3.org/ns/ws-policy" xmlns:sp="http://docs.oasis-open.org/ws-sx/ws-securitypolicy/200702" xmlns:sp05="http://schemas.xmlsoap.org/ws/2005/07/securitypolicy">
    <sp:EncryptedElements><sp:XPath>//tns:id</sp:XPath></sp:EncryptedElements>
    <sp05:EncryptedElements><sp05:XPath>//tns:id</sp05:XPath></sp05:EncryptedElements>
    <sp:ContentEncryptedElements><sp:XPath>//tns:getShipment</sp:XPath></sp:ContentEncryptedElements>
    <sp:SignedElements><sp:XPath>//tns:id</sp:XPath></sp:SignedElements>
  </wsp:Policy>
` + components, []at{
			{CodeDocumentUnchecked, "svc.wsdl", `<sp:EncryptedElements>`, 0, "the policy encrypts elements: the validator refuses every request with encrypted data in the place of an element that the schemas declare"},
			{CodeDocumentUnchecked, "svc.wsdl", `<sp05:EncryptedElements>`, 0, "the policy encrypts elements: the validator refuses every request with encrypted data in the place of an element that the schemas declare"},
			{CodeDocumentUnchecked, "svc.wsdl", `<sp:ContentEncryptedElements>`, 0, "the policy encrypts the content of elements: the validator refuses every request with encrypted data in the place of content that the schemas declare"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"svc.wsdl": service(schema, tt.wsdl)}
			match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), tt.want)
		})
	}
}

// TestManyOperations checks operations above the audit's size: 100,000
// operations on one element take a map by name per portType and per table,
// not a scan per operation.
func TestManyOperations(t *testing.T) {
	files := manyOperations(100000, false)
	start := time.Now()
	d := mustLoad(t, files, "svc.wsdl")
	took := time.Since(start)
	if n := len(d.tables[soap11].byBody[xml.Name{Space: "urn:t", Local: "getShipment"}]); n != 100000 {
		t.Errorf("%d operations on getShipment, want 100,000", n)
	}
	t.Logf("%v", took.Round(time.Millisecond))
	if !raceEnabled && took > time.Second {
		t.Errorf("took %v", took)
	}
}

// manyOperations is a WSDL file with n operations on the element
// getShipment, each with an action of its own, and with outputs a message
// of its own for the output of each.
func manyOperations(n int, outputs bool) map[string]string {
	var msgs, ops, binds strings.Builder
	for i := range n {
		out, bout := "", ""
		if outputs {
			fmt.Fprintf(&msgs, "  <message name=\"R%d\"><part name=\"body\" element=\"tns:getShipment\"/></message>\n", i)
			out, bout = fmt.Sprintf(`<output message="tns:R%d"/>`, i), "<output><soap:body/></output>"
		}
		fmt.Fprintf(&ops, "    <operation name=\"op%d\"><input message=\"tns:M\"/>%s</operation>\n", i, out)
		fmt.Fprintf(&binds, "    <operation name=\"op%d\"><soap:operation soapAction=\"urn:a%d\"/><input><soap:body/></input>%s</operation>\n", i, i, bout)
	}
	return map[string]string{"svc.wsdl": service(shipment, `  <message name="M"><part name="body" element="tns:getShipment"/></message>
`+msgs.String()+`  <portType name="P">
`+ops.String()+`  </portType>
`+bindingOver("B", "tns:P", 11, "")+binds.String()+`  </binding>
`)}
}

// rpcCase is a WSDL with one rpc operation add of one part a.
func rpcCase(body, part string) string {
	return `  <message name="Add"><part name="a" ` + part + `/></message>
  <portType name="P"><operation name="add"><input message="tns:Add"/></operation></portType>
` + bindingOver("B", "tns:P", 11, "rpc") + `    <operation name="add"><input>` + body + `</input></operation>
  </binding>
`
}

// TestReplacedSchemas checks that the document's own copy of a schema that
// the validator embeds is not read or compiled (design 3.5, W3): an import
// with another location, and an inline schema of the namespace.
func TestReplacedSchemas(t *testing.T) {
	files := map[string]string{
		"svc.wsdl": strings.Replace(doc(`      <xs:import namespace="http://schemas.xmlsoap.org/soap/envelope/" schemaLocation="soapenv.xsd"/>`+shipment, components),
			"  </types>", `    <xs:schema targetNamespace="http://www.w3.org/2003/05/soap-envelope"><xs:element name="Envelope"/><xs:element name="Fault"/></xs:schema>
  </types>`, 1),
		"soapenv.xsd": xsdFile(nsEnvelope11, `<xs:element name="Envelope"/><xs:element name="Body"><xs:complexType><xs:sequence><xs:any processContents="lax"/></xs:sequence></xs:complexType></xs:element>`),
	}
	fsys := &recordingFS{fs: mapFS(files)}
	d, err := Load(fsys, "svc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	match(t, files, d.Warnings(), []at{
		{CodeDocumentUnchecked, "svc.wsdl", "<xs:import", 0, `the xs:import location "soapenv.xsd" is not read: the validator uses its own schema of the namespace "http://schemas.xmlsoap.org/soap/envelope/"`},
		{CodeDocumentUnchecked, "svc.wsdl", "soap-envelope", 0, `the schema of the namespace "http://www.w3.org/2003/05/soap-envelope" is replaced by the validator's own`},
	})
	if got := fsys.opened(); !slices.Equal(got, []string{"svc.wsdl"}) {
		t.Errorf("read %v", got)
	}
	// The embedded Body is strict: an undeclared element in it is refused.
	msg := envelope(11, "", `<x:unknown xmlns:x="urn:x"/>`)
	if e := check(t, d.schemas, msg); verdict(e) != "invalid element /Envelope/Body" {
		t.Errorf("an undeclared element in Body: %s", verdict(e))
	}
}

// TestSchemaInTheXSDNamespace checks that an inline schema in the namespace
// of XML Schema is the document's own and compiles: the validator embeds no
// schema that would take its place, only the stub for the element schema.
func TestSchemaInTheXSDNamespace(t *testing.T) {
	files := map[string]string{"svc.wsdl": strings.Replace(doc(shipment, `  <message name="Foo"><part name="body" element="xs:foo"/></message>
  <portType name="P"><operation name="foo"><input message="tns:Foo"/></operation></portType>
`+bindingOver("B", "tns:P", 11, "")+`    <operation name="foo"><input><soap:body/></input></operation>
  </binding>
`), "  </types>", `    <xs:schema targetNamespace="http://www.w3.org/2001/XMLSchema"><xs:element name="foo" type="xs:int"/></xs:schema>
  </types>`, 1)}
	d := mustLoad(t, files, "svc.wsdl")
	if w := d.Warnings(); len(w) > 0 {
		t.Errorf("warnings: %v", w)
	}
	for body, want := range map[string]string{
		`<xs:foo xmlns:xs="http://www.w3.org/2001/XMLSchema">1</xs:foo>`: "valid",
		`<xs:foo xmlns:xs="http://www.w3.org/2001/XMLSchema">a</xs:foo>`: "invalid facet /Envelope/Body/foo",
	} {
		if got := verdict(check(t, d.schemas, envelope(11, "", body))); got != want {
			t.Errorf("%s: got %s, want %s", body, got, want)
		}
	}
}
