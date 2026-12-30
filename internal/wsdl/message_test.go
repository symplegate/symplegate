package wsdl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jacoelho/xsd/pkg/xmlstream"
)

// checkDocument loads a document of testdata/check.
func checkDocument(t testing.TB, dir, name string) *Document {
	t.Helper()
	root, err := os.OpenRoot(filepath.Join("testdata/check", dir))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d, err := Load(root.FS(), name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return d
}

// soapRequest is a POST of an envelope for a version.
func soapRequest(v int, env string, headers ...Header) *Request {
	ct := "text/xml"
	if v == 12 {
		ct = "application/soap+xml"
	}
	return &Request{Method: "POST", Path: "/", Headers: append([]Header{{"content-type", ct}}, headers...), Body: []byte(env)}
}

// soapEnvelope is an envelope of a version with a header and a body.
func soapEnvelope(v int, header, body string) string {
	ns := nsEnvelope11
	if v == 12 {
		ns = nsEnvelope12
	}
	h := ""
	if header != "" {
		h = "<s:Header>" + header + "</s:Header>"
	}
	return `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:shop" xmlns:x="urn:x">` + h + "<s:Body>" + body + "</s:Body></s:Envelope>"
}

// ver is the version of 11 or 12.
func ver(v int) version {
	if v == 12 {
		return soap12
	}
	return soap11
}

const shipmentBody = `<t:getShipment><t:id>A1</t:id></t:getShipment>`

func TestTextBound(t *testing.T) {
	cases := []struct {
		in             string
		longest, start int64
	}{
		{"", 0, 0},
		{"text", 4, 0},
		{"<a>", 3, 1},
		{"<a></a>", 4, 1},
		{"<a>12345</a>", 5, 1},
		{"<a>12<!--c-->34</a>", 12, 1},
		{"<a>12<![CDATA[<b>]]>34</a>", 19, 1},
		{"<a>12<?pi x?>34</a>", 12, 1},
		{`<a x=">>>>>>>>">1</a>`, 16, 1},
		{`<a x='">'>1</a>`, 10, 1},
		{"<a x=\"unclosed>", 15, 1},
		{"<a><b/><c/></a>", 4, 3},
		{"<!DOCTYPE a><a/>", 12, 1},
		{"<!-- unclosed", 13, 0},
		{"<", 1, 0},
		{"</", 2, 0},
		{"<a>&amp;&amp;</a>", 10, 1},
	}
	for _, c := range cases {
		b := textBound([]byte(c.in))
		if b.longestToken != c.longest || b.startTags != c.start {
			t.Errorf("textBound(%q) = %d, %d, want %d, %d", c.in, b.longestToken, b.startTags, c.longest, c.start)
		}
	}
}

func TestAttrSpans(t *testing.T) {
	cases := []struct {
		tag  string
		want []string
	}{
		{"<a>", nil},
		{"<a/>", nil},
		{"<a x='1'>", []string{" x='1'"}},
		{`<p:a  x = "1"	y='>'/>`, []string{`  x = "1"`, "\ty='>'"}},
		{"<a\nx=\"a'b\"\r\ny='a\"b' >", []string{"\nx=\"a'b\"", "\r\ny='a\"b'"}},
		{`<a xmlns:p="urn:p" p:x="1"/>`, []string{` xmlns:p="urn:p"`, ` p:x="1"`}},
	}
	for _, c := range cases {
		var got []string
		for _, s := range attrSpans([]byte(c.tag), nil) {
			got = append(got, c.tag[s[0]:s[1]])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("attrSpans(%q) = %q, want %q", c.tag, got, c.want)
		}
	}
}

func TestPlace(t *testing.T) {
	// "/Envelope/" and long are 1,020 bytes: "/Body" does not fit after it.
	long := strings.Repeat("n", 1010)
	d := &Document{declared: map[string]bool{"Envelope": true, "Body": true, "getShipment": true, "id": true, long: true}}
	cases := []struct {
		path []string
		want string
	}{
		{nil, "/"},
		{[]string{"Envelope"}, "/Envelope"},
		{[]string{"Envelope", "Body", "getShipment", "id"}, "/Envelope/Body/getShipment/id"},
		{[]string{"Envelope", "Body", "secret", "id"}, "/Envelope/Body"},
		{[]string{"Envelope", "", "id"}, "/Envelope"},
		{[]string{"evil"}, "/"},
		{[]string{"Envelope", "Body", "...", "id"}, "/Envelope/Body"},
		{[]string{"Envelope", "<b>"}, "/Envelope"},
		{[]string{"Envelope", long}, "/Envelope/" + long},
		{[]string{"Envelope", long, "Body"}, "/Envelope/" + long},
		{[]string{"Envelope", "Body", long}, "/Envelope/Body"},
	}
	for _, c := range cases {
		if got := d.place(c.path); got != c.want {
			t.Errorf("place(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

// TestRemovalEdits checks the edits of pass 1: the attributes of the
// envelope namespace, WS-Security and the three namespaces of
// WS-Addressing on header blocks, and
// wsu:Id on the element in Body; never a declaration, never an attribute
// deeper down or of another namespace.
func TestRemovalEdits(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	const sec = `xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd" xmlns:w11="http://docs.oasis-open.org/wss/oasis-wss-wssecurity-secext-1.1.xsd" xmlns:a="http://www.w3.org/2005/08/addressing" xmlns:b="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:c="http://schemas.xmlsoap.org/ws/2004/03/addressing" xmlns:o="http://schemas.xmlsoap.org/soap/envelope/"`
	for _, v := range []int{11, 12} {
		other := "o:mustUnderstand"
		env := soapEnvelope(v, `<x:h `+sec+` s:mustUnderstand="1" wsu:Id="h" x:keep="1" wsse:Usage="u" w11:Salt="s" a:IsReferenceParameter="true" b:x="1" c:y="1">`+
			`<x:in s:mustUnderstand="1" wsu:Id="in"/></x:h><x:g xmlns:o="`+nsEnvelope11+`" `+other+`="1"/>`,
			`<t:getShipment wsu:Id="body" `+sec+` s:role="r"><t:id wsu:Id="no">A1</t:id></t:getShipment>`)
		sc, viol, err := d.scan(context.Background(), []byte(env), ver(v), nil, textBound([]byte(env)).longestToken)
		if viol != nil || err != nil {
			t.Fatalf("SOAP %d: %+v %v", v, viol, err)
		}
		var cut []string
		for _, e := range sc.edits {
			cut = append(cut, env[e.start:e.end])
		}
		want := []string{` s:mustUnderstand="1"`, ` wsu:Id="h"`, ` wsse:Usage="u"`, ` w11:Salt="s"`, ` a:IsReferenceParameter="true"`, ` b:x="1"`, ` c:y="1"`, ` wsu:Id="body"`}
		if v == 11 {
			// o is the SOAP 1.1 namespace, the envelope's own.
			want = slices.Insert(want, 7, ` o:mustUnderstand="1"`)
		}
		if !slices.Equal(cut, want) {
			t.Errorf("SOAP %d: cut %q,\nwant %q", v, cut, want)
		}
		stream, err := newStream([]byte(env), sc.edits)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(stream)
		if int64(len(got)) != sc.streamBytes {
			t.Errorf("SOAP %d: the stream has %d bytes, pass 1 says %d", v, len(got), sc.streamBytes)
		}
		if sc.op == nil || sc.op.name != "Shipments/getShipment" {
			t.Errorf("SOAP %d: operation %v", v, sc.op)
		}
	}
}

// TestPathNamesOperation checks the request target as a carrier (decided,
// Andreas, 2026-12-28 and 2026-12-29): every piece of it, cut at "/" and
// "?", that names an operation by its name, by an action or by a message
// must name the operation of the element in Body, also with an empty
// SOAPAction; a piece that names no operation changes nothing. Axis2 takes the piece after the
// service name, up to the next "/" or "?", and finds the operation by name
// or by action; for REST it reads the query as well. So a trailing slash, a
// piece after the operation, one in front of the service, one in the query
// and an action escape a rule that reads only the last segment of the path
// by name.
func TestPathNamesOperation(t *testing.T) {
	svc := doc(`      <xs:element name="getShipment"><xs:complexType/></xs:element>
      <xs:element name="deleteAll"><xs:complexType/></xs:element>
      <xs:element name="ping"><xs:complexType/></xs:element>`, `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="Delete"><part name="body" element="tns:deleteAll"/></message>
  <message name="Ping"><part name="body" element="tns:ping"/></message>
  <portType name="Svc">
    <operation name="getShipment"><input message="tns:Get"/></operation>
    <operation name="deleteAll"><input message="tns:Delete"/></operation>
    <operation name="ping"><input message="tns:Ping"/></operation>
  </portType>
`+bindingOver("B11", "tns:Svc", 11, "document")+`    <operation name="getShipment"><soap:operation soapAction=""/><input><soap:body/></input></operation>
    <operation name="deleteAll"><soap:operation soapAction=""/><input><soap:body/></input></operation>
    <operation name="ping"><soap:operation soapAction=""/><input><soap:body/></input></operation>
  </binding>
`+bindingOver("B12", "tns:Svc", 12, "document")+`    <operation name="getShipment"><soap12:operation soapAction=""/><input><soap12:body/></input></operation>
    <operation name="deleteAll"><soap12:operation soapAction=""/><input><soap12:body/></input></operation>
    <operation name="ping"><soap12:operation soapAction=""/><input><soap12:body/></input></operation>
  </binding>
`)
	d := mustLoad(t, map[string]string{"svc.wsdl": svc}, "svc.wsdl")
	const mismatch, pass = "action_mismatch 400 path: targetAction", "pass @ Svc/getShipment"
	cases := []struct{ path, want string }{
		{"/services/Svc/deleteAll", mismatch},
		{"/services/Svc/deleteAll?x=getShipment", mismatch},
		{"/services/Svc/deleteAll/", mismatch},
		{"/services/Svc/deleteAll/x", mismatch},
		{"/ping/getShipment", mismatch},
		{"/services/Svc.SvcHttpSoap11Endpoint/ping/x", mismatch},
		{"/getShipment/getShipment/ping", mismatch},
		{"/getShipment/" + strings.Repeat("getShipment/", 1000) + "deleteAll", mismatch},
		{"/services/Svc/urn:t:Svc:deleteAll", mismatch},
		{"/services/Svc?x=Svc/deleteAll", mismatch},
		{"/services/Svc?deleteAll", mismatch},
		{"/services/Svc/getShipment?x=/ping/", mismatch},
		{"/getShipment/urn:t:Svc:getShipment/x/Svc/deleteAll", mismatch},
		{"/urn:t:Svc:getShipment/getShipment/" + strings.Repeat("urn:t:Svc:getShipment/", 1000) + "urn:t:Svc:ping", mismatch},
		{"/services/Svc/Ping", mismatch},
		{"/services/Svc/Get/Ping", mismatch},
		{"/services/Svc/getShipment", pass},
		{"/services/Svc/getShipment/", pass},
		{"/getShipment/services/getShipment/x", pass},
		{"/services/Svc/getShipment?op=deleteAll", pass},
		{"/services/Svc/urn:t:Svc:getShipment", pass},
		{"/getShipment/urn:t:Svc:getShipment?getShipment", pass},
		{"/services/Svc/urn:t:Svc:DeleteAll", pass},
		{"/services/Svc/urn%3At%3ASvc%3AdeleteAll", pass},
		{"/services/Svc?x=deleteAll&y=ping", pass},
		{"/services/Svc/ping;jsessionid=1", pass},
		{"/services/Svc/PING/DELETEALL", pass},
		{"/services/Svc/Get", pass},
		{"/services/Svc/%70ing", pass},
		{"/services/Svc", pass},
		{"//", pass},
		{"/", pass},
	}
	for _, v := range []int{11, 12} {
		ns := nsEnvelope11
		if v == 12 {
			ns = nsEnvelope12
		}
		env := `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:t"><s:Body><t:getShipment/></s:Body></s:Envelope>`
		for _, c := range cases {
			r := soapRequest(v, env, Header{"soapaction", `""`})
			r.Path = c.path
			ch := d.Checker(Options{})
			if _, cv := ch.Cost(r); cv != nil {
				t.Fatalf("SOAP %d %s: Cost %+v", v, c.path, cv)
			}
			op, viol, err := ch.Check(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := verdictOf(op, viol); got != c.want {
				t.Errorf("SOAP %d %s: %s, want %s", v, c.path, got, c.want)
			}
		}
	}
	// A request for the WSDL whose target names an operation is 405
	// (decided, Andreas, 2026-12-28 and 2026-12-29): Axis2 knows no key
	// singleWsdl and runs the operation that the path or the query names.
	const refused = "method_not_allowed 405 path: targetAction"
	for path, want := range map[string]string{
		"/Svc.svc?singleWsdl":                     "pass",
		"/services/Svc?wsdl":                      "pass",
		"/services/Svc/ping;jsessionid=1?wsdl":    "pass",
		"/services/Svc?xsd=ping":                  "pass",
		"/services/Svc?xsd=xsd0.xsd":              "pass",
		"/services/Svc/urn:t:Svc:ping?singleWsdl": refused,
		"/services/Svc?wsdl&x=Svc/ping":           refused,
		"/services/Svc?wsdl?deleteAll":            "method_not_allowed 405 -", // its first key is wsdl?deleteAll
		"/services/Svc/ping?singleWsdl":           refused,
		"/services/Svc/deleteAll/?wsdl":           refused,
		"/getShipment/x?xsd=1":                    refused,
	} {
		for _, method := range []string{"GET", "HEAD"} {
			r := &Request{Method: method, Path: path}
			ch := d.Checker(Options{})
			if _, cv := ch.Cost(r); verdictOf("", cv) != want {
				t.Errorf("%s %s: Cost %+v, want %s", method, path, cv, want)
			}
			op, viol, err := ch.Check(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := verdictOf(op, viol); got != want {
				t.Errorf("%s %s: %s, want %s", method, path, got, want)
			}
		}
	}
}

// TestPathNamesUnboundOperation: the names, actions and message names that
// count are those of every operation of any portType of the document
// (decided, Andreas, 2026-12-28 and 2026-12-29), also one that the binding
// leaves out, one that has no input, and one of a portType that only a
// binding over another transport serves or that no binding serves. Axis2
// builds its operations from the portType. An explicit action takes the
// place of the default one, and the soapAction of a binding over another
// transport counts too. The message Get is the input of getShipment and
// the output of notify, so it names both.
func TestPathNamesUnboundOperation(t *testing.T) {
	svc := doc(`      <xs:element name="getShipment"><xs:complexType/></xs:element>
      <xs:element name="deleteAll"><xs:complexType/></xs:element>`, `  <message name="Get"><part name="body" element="tns:getShipment"/></message>
  <message name="Delete"><part name="body" element="tns:deleteAll"/></message>
  <portType name="Svc">
    <operation name="getShipment"><input message="tns:Get"/></operation>
    <operation name="deleteAll"><input message="tns:Delete"/></operation>
    <operation name="notify"><output message="tns:Get"/></operation>
  </portType>
  <portType name="Admin">
    <operation name="purge"><input message="tns:Delete"/></operation>
  </portType>
  <portType name="Unbound">
    <operation name="reset"><input message="tns:Delete" xmlns:wsaw="http://www.w3.org/2006/05/addressing/wsdl" wsaw:Action="urn:reset"/></operation>
    <operation name="wipe"><input message="tns:Delete" xmlns:wsa="http://www.w3.org/2005/08/addressing" wsa:Action="urn:wipe"/></operation>
  </portType>
`+bindingOver("B11", "tns:Svc", 11, "document")+`    <operation name="getShipment"><soap:operation soapAction=""/><input><soap:body/></input></operation>
  </binding>
`+bindingOver("B12", "tns:Svc", 12, "document")+`    <operation name="getShipment"><soap12:operation soapAction=""/><input><soap12:body/></input></operation>
  </binding>
  <binding name="AdminJms" type="tns:Admin">
    <soap:binding transport="http://www.example.org/jms" style="document"/>
    <operation name="purge"><soap:operation soapAction="urn:jms:purge"/><input><soap:body/></input></operation>
  </binding>
`)
	d, err := Load(mapFS(map[string]string{"svc.wsdl": svc}), "svc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ path, want string }{
		{"/services/Svc/deleteAll", "action_mismatch 400 path: targetAction"},
		{"/services/Svc/notify", "action_mismatch 400 path: targetAction"},
		{"/services/Admin/purge", "action_mismatch 400 path: targetAction"},
		{"/services/Unbound/reset", "action_mismatch 400 path: targetAction"},
		{"/services/Svc/urn:t:Svc:deleteAll", "action_mismatch 400 path: targetAction"},
		{"/services/Admin/urn:t:Admin:purge", "action_mismatch 400 path: targetAction"},
		{"/services/Admin/urn:jms:purge", "action_mismatch 400 path: targetAction"},
		{"/services/Unbound/urn:reset", "action_mismatch 400 path: targetAction"},
		{"/services/Unbound/urn:t:Unbound:reset", "pass @ Svc/getShipment"},
		{"/services/Unbound/wipe", "action_mismatch 400 path: targetAction"},
		{"/services/Unbound/urn:wipe", "action_mismatch 400 path: targetAction"},
		{"/services/Unbound/urn:t:Unbound:wipe", "pass @ Svc/getShipment"},
		{"/services/Svc/Delete", "action_mismatch 400 path: targetAction"},
		{"/services/Svc/getShipment", "pass @ Svc/getShipment"},
		{"/services/Svc/Get", "pass @ Svc/getShipment"},
		{"/services/Admin/Svc", "pass @ Svc/getShipment"},
	}
	for _, v := range []int{11, 12} {
		ns := nsEnvelope11
		if v == 12 {
			ns = nsEnvelope12
		}
		env := `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:t"><s:Body><t:getShipment/></s:Body></s:Envelope>`
		for _, c := range cases {
			r := soapRequest(v, env, Header{"soapaction", `""`})
			r.Path = c.path
			op, viol, err := d.Checker(Options{}).Check(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := verdictOf(op, viol); got != c.want {
				t.Errorf("SOAP %d %s: %s, want %s", v, c.path, got, c.want)
			}
		}
	}
}

// TestPathNamesAxis2Alias: in the shape of a service that Axis2 builds
// from code, a piece of the target also names an operation by the name of
// its input or output message, and a piece counts by the text after each
// "." in it as well (decided, Andreas, 2026-12-29). Axis2 maps the message
// names to their operation, and it takes the operation from the text after
// "<service>." (its source). The mismatches are the reproducers of the
// attack, with a getShipment body and an empty SOAPAction. A message that
// several operations share names each of them. A message name counts only
// in the target: as SOAPAction or wsa:Action it is no action.
func TestPathNamesAxis2Alias(t *testing.T) {
	const wsaw = `xmlns:wsaw="http://www.w3.org/2006/05/addressing/wsdl"`
	svc := doc(`      <xs:element name="getShipment"><xs:complexType/></xs:element>
      <xs:element name="deleteShipment"><xs:complexType/></xs:element>
      <xs:element name="done"><xs:complexType/></xs:element>`, `  <message name="getShipmentRequest"><part name="parameters" element="tns:getShipment"/></message>
  <message name="getShipmentResponse"><part name="parameters" element="tns:done"/></message>
  <message name="deleteShipmentRequest"><part name="parameters" element="tns:deleteShipment"/></message>
  <message name="deleteShipmentResponse"><part name="parameters" element="tns:done"/></message>
  <portType name="ShipmentsPortType">
    <operation name="getShipment"><input message="tns:getShipmentRequest" `+wsaw+` wsaw:Action="urn:shop.get"/><output message="tns:getShipmentResponse"/></operation>
    <operation name="deleteShipment"><input message="tns:deleteShipmentRequest" `+wsaw+` wsaw:Action="urn:shop.delete"/><output message="tns:deleteShipmentResponse"/></operation>
    <operation name="shipmentChanged"><output message="tns:getShipmentResponse"/></operation>
  </portType>
`+bindingOver("ShipmentsSoap11Binding", "tns:ShipmentsPortType", 11, "document")+`    <operation name="getShipment"><soap:operation soapAction="urn:getShipment"/><input><soap:body use="literal"/></input></operation>
    <operation name="deleteShipment"><soap:operation soapAction="urn:deleteShipment"/><input><soap:body use="literal"/></input></operation>
  </binding>
`+bindingOver("ShipmentsSoap12Binding", "tns:ShipmentsPortType", 12, "document")+`    <operation name="getShipment"><soap12:operation soapAction="urn:getShipment"/><input><soap12:body use="literal"/></input></operation>
    <operation name="deleteShipment"><soap12:operation soapAction="urn:deleteShipment"/><input><soap12:body use="literal"/></input></operation>
  </binding>
`)
	d := mustLoad(t, map[string]string{"svc.wsdl": svc}, "svc.wsdl")
	const mismatch, pass = "action_mismatch 400 path: targetAction", "pass @ ShipmentsPortType/getShipment"
	const endpoint = "/axis2/services/Shipments.ShipmentsHttpSoap11Endpoint/"
	cases := []struct{ path, action, wsaAction, want string }{
		{"/axis2/services/Shipments/deleteShipmentRequest", `""`, "", mismatch},
		{endpoint + "deleteShipmentResponse", `""`, "", mismatch},
		{endpoint + "Shipments.deleteShipment", `""`, "", mismatch},
		{endpoint + "Shipments.urn:deleteShipment", `""`, "", mismatch},
		{"/axis2/services/Shipments/Shipments.urn:shop.delete", `""`, "", mismatch},
		{"/axis2/services/Shipments/a.b.deleteShipment", `""`, "", mismatch},
		{"/axis2/services/Shipments?x=Shipments.deleteShipmentRequest", `""`, "", mismatch},
		{"/axis2/services/Shipments/getShipmentRequest", `""`, "", pass},
		{endpoint + "getShipmentResponse", `""`, "", pass},
		{endpoint + "Shipments.getShipment", `""`, "", pass},
		{endpoint + "Shipments.urn:getShipment", `""`, "", pass},
		{"/axis2/services/Shipments/urn:shop.get", `""`, "", pass},
		{"/axis2/services/Shipments/Shipments.urn:shop.get", `""`, "", pass},
		{"/axis2/services/Shipments/DeleteShipmentRequest", `""`, "", pass},
		{"/axis2/services/Shipments/deleteShipment.", `""`, "", pass},
		{endpoint, `""`, "", pass},
		{endpoint, `"getShipmentRequest"`, "", "action_mismatch 400 header SOAPAction: action"},
		{endpoint, `""`, "getShipmentRequest", "action_mismatch 400 /Envelope/Header/Action: action"},
	}
	for _, v := range []int{11, 12} {
		ns := nsEnvelope11
		if v == 12 {
			ns = nsEnvelope12
		}
		for _, c := range cases {
			header := ""
			if c.wsaAction != "" {
				header = `<s:Header><a:Action xmlns:a="http://www.w3.org/2005/08/addressing">` + c.wsaAction + `</a:Action></s:Header>`
			}
			env := `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:t">` + header + `<s:Body><t:getShipment/></s:Body></s:Envelope>`
			r := soapRequest(v, env, Header{"soapaction", c.action})
			r.Path = c.path
			op, viol, err := d.Checker(Options{}).Check(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := verdictOf(op, viol); got != c.want {
				t.Errorf("SOAP %d %s %s %s: %s, want %s", v, c.path, c.action, c.wsaAction, got, c.want)
			}
		}
	}
	for path, want := range map[string]string{
		"/axis2/services/Shipments/deleteShipmentRequest?singleWsdl": "method_not_allowed 405 path: targetAction",
		"/axis2/services/Shipments?wsdl&x=Shipments.deleteShipment":  "method_not_allowed 405 path: targetAction",
		"/axis2/services/Shipments?wsdl":                             "pass",
		"/axis2/services/Shipments.ShipmentsHttpSoap11Endpoint?wsdl": "pass",
	} {
		for _, method := range []string{"GET", "HEAD"} {
			r := &Request{Method: method, Path: path}
			c := d.Checker(Options{})
			if _, cv := c.Cost(r); verdictOf("", cv) != want {
				t.Errorf("%s %s: Cost %+v, want %s", method, path, cv, want)
			}
			op, viol, err := c.Check(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := verdictOf(op, viol); got != want {
				t.Errorf("%s %s: %s, want %s", method, path, got, want)
			}
		}
	}
}

// TestPathNameGoesFirst: a piece of the target that is the name of an
// operation names no other operation, also when it is a message name or an
// action of another; the message name or the action counts only when no
// operation has that name (decided, Andreas, 2026-12-29). Such a piece
// names none (decided, Andreas, 2026-12-29), so in the first document
// cancel, cancelRequest and cancelOrder name none. Axis2 looks a piece up
// as a name first when the portType shares the namespace of the service's
// WSDL: with a cancel body it runs cancelRequest for
// /axis2/services/Orders/cancelRequest (tested, Axis2 1.6.4 and 2.0.2). The
// input message of cancel is cancelRequest and its soapAction cancelOrder.
// Only the first document has the operations cancelRequest, whose
// soapAction is cancel, and cancelOrder, in a portType that no binding
// serves.
func TestPathNameGoesFirst(t *testing.T) {
	orders := func(others bool) string {
		elements, messages, ops, adminOps := "", "", "", ""
		bound := map[int]string{}
		for _, v := range []int{11, 12} {
			p := "soap"
			if v == 12 {
				p = "soap12"
			}
			bound[v] = `    <operation name="cancel"><` + p + `:operation soapAction="cancelOrder"/><input><` + p + `:body use="literal"/></input></operation>
`
			if others {
				bound[v] += `    <operation name="cancelRequest"><` + p + `:operation soapAction="cancel"/><input><` + p + `:body use="literal"/></input></operation>
`
			}
		}
		if others {
			elements = `
      <xs:element name="cancelRequest"><xs:complexType/></xs:element>
      <xs:element name="cancelOrder"><xs:complexType/></xs:element>`
			messages = `  <message name="cancelRequestRequest"><part name="parameters" element="tns:cancelRequest"/></message>
  <message name="cancelOrderRequest"><part name="parameters" element="tns:cancelOrder"/></message>
`
			ops = `    <operation name="cancelRequest"><input message="tns:cancelRequestRequest"/></operation>
`
			adminOps = `  <portType name="AdminPortType">
    <operation name="cancelOrder"><input message="tns:cancelOrderRequest"/></operation>
  </portType>
`
		}
		return doc(`      <xs:element name="cancel"><xs:complexType/></xs:element>
      <xs:element name="done"><xs:complexType/></xs:element>`+elements, `  <message name="cancelRequest"><part name="parameters" element="tns:cancel"/></message>
  <message name="cancelResponse"><part name="parameters" element="tns:done"/></message>
`+messages+`  <portType name="OrdersPortType">
    <operation name="cancel"><input message="tns:cancelRequest"/><output message="tns:cancelResponse"/></operation>
`+ops+`  </portType>
`+adminOps+bindingOver("OrdersSoap11Binding", "tns:OrdersPortType", 11, "document")+bound[11]+`  </binding>
`+bindingOver("OrdersSoap12Binding", "tns:OrdersPortType", 12, "document")+bound[12]+`  </binding>
`)
	}
	const mismatch, cancel, cancelRequest = "action_mismatch 400 path: targetAction", "pass @ OrdersPortType/cancel", "pass @ OrdersPortType/cancelRequest"
	const endpoint = "/axis2/services/Orders.OrdersHttpSoap11Endpoint/"
	type row struct{ path, body, want string }
	for _, c := range []struct {
		others bool
		rows   []row
	}{
		{true, []row{
			{"/axis2/services/Orders/cancelRequest", "cancel", mismatch},
			{"/axis2/services/Orders/cancelOrder", "cancel", mismatch},
			{endpoint + "Orders.cancelRequest", "cancel", mismatch},
			{"/axis2/services/Orders?x=/cancelOrder", "cancel", mismatch},
			{"/axis2/services/Orders/cancel", "cancel", mismatch},
			{"/axis2/services/Orders/cancelResponse", "cancel", cancel},
			{"/axis2/services/Orders/cancel", "cancelRequest", mismatch},
			{"/axis2/services/Orders/cancelRequest", "cancelRequest", mismatch},
			{"/axis2/services/Orders/cancelRequestRequest", "cancelRequest", cancelRequest},
		}},
		{false, []row{
			{"/axis2/services/Orders/cancelRequest", "cancel", cancel},
			{"/axis2/services/Orders/cancelOrder", "cancel", cancel},
			{endpoint + "Orders.cancelRequest", "cancel", cancel},
			{"/axis2/services/Orders?x=/cancelOrder", "cancel", cancel},
			{"/axis2/services/Orders/cancel", "cancel", cancel},
			{"/axis2/services/Orders/cancelResponse", "cancel", cancel},
		}},
	} {
		d := mustLoad(t, map[string]string{"orders.wsdl": orders(c.others)}, "orders.wsdl")
		for _, v := range []int{11, 12} {
			ns := nsEnvelope11
			if v == 12 {
				ns = nsEnvelope12
			}
			for _, r := range c.rows {
				env := `<s:Envelope xmlns:s="` + ns + `" xmlns:t="urn:t"><s:Body><t:` + r.body + `/></s:Body></s:Envelope>`
				req := soapRequest(v, env, Header{"soapaction", `""`})
				req.Path = r.path
				op, viol, err := d.Checker(Options{}).Check(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				if got := verdictOf(op, viol); got != r.want {
					t.Errorf("others %v, SOAP %d %s with %s: %s, want %s", c.others, v, r.path, r.body, got, r.want)
				}
			}
		}
		// The GET form: the piece names an operation in either document.
		for path, want := range map[string]string{
			"/axis2/services/Orders/cancelRequest?wsdl":     "method_not_allowed 405 path: targetAction",
			"/axis2/services/Orders/cancelOrder?singleWsdl": "method_not_allowed 405 path: targetAction",
			"/axis2/services/Orders?wsdl":                   "pass",
		} {
			for _, method := range []string{"GET", "HEAD"} {
				r := &Request{Method: method, Path: path}
				ch := d.Checker(Options{})
				if _, cv := ch.Cost(r); verdictOf("", cv) != want {
					t.Errorf("others %v, %s %s: Cost %+v, want %s", c.others, method, path, cv, want)
				}
				op, viol, err := ch.Check(context.Background(), r)
				if err != nil {
					t.Fatal(err)
				}
				if got := verdictOf(op, viol); got != want {
					t.Errorf("others %v, %s %s: %s, want %s", c.others, method, path, got, want)
				}
			}
		}
	}
}

// TestNameAndActionNameNone is the reproducer of round 4g: Orders.wsdl in
// urn:shop:concrete imports the portType from abstract.wsdl in
// urn:shop:abstract, and in both bindings cancelOrder is the soapAction of
// cancel. For such a portType Axis2 tries actions first and runs cancel
// for /axis2/services/Orders/cancelOrder with a cancelOrder body (tested,
// Axis2 1.6.4 and 2.0.2). A piece that is the name of one operation and an
// action of another names neither (decided, Andreas, 2026-12-29), so it is
// action_mismatch for any body, an empty one included, and the GET form is
// 405. In the second document cancel has the soapAction urn:shop:cancel,
// and the piece cancelOrder names cancelOrder; an empty Body there breaks
// targetAction, because cancelOrder has body parts. The soapAction and the input
// message of purge are its own name, so the piece purge names purge.
func TestNameAndActionNameNone(t *testing.T) {
	const abstract = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:xs="http://www.w3.org/2001/XMLSchema"
    xmlns:a="urn:shop:abstract" targetNamespace="urn:shop:abstract">
  <types>
    <xs:schema targetNamespace="urn:shop:abstract" elementFormDefault="qualified">
      <xs:element name="cancel"><xs:complexType/></xs:element>
      <xs:element name="cancelOrder"><xs:complexType/></xs:element>
    </xs:schema>
  </types>
  <message name="CancelIn"><part name="parameters" element="a:cancel"/></message>
  <message name="CancelOrderIn"><part name="parameters" element="a:cancelOrder"/></message>
  <message name="purge"/>
  <portType name="OrdersPortType">
    <operation name="cancel"><input message="a:CancelIn"/></operation>
    <operation name="cancelOrder"><input message="a:CancelOrderIn"/></operation>
    <operation name="purge"><input message="a:purge"/></operation>
  </portType>
</definitions>
`
	orders := func(cancelAction string) string {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/"
    xmlns:soap12="http://schemas.xmlsoap.org/wsdl/soap12/" xmlns:a="urn:shop:abstract" targetNamespace="urn:shop:concrete">
  <import namespace="urn:shop:abstract" location="abstract.wsdl"/>
`)
		for _, v := range []int{11, 12} {
			p, name := "soap", "OrdersSoap11Binding"
			if v == 12 {
				p, name = "soap12", "OrdersSoap12Binding"
			}
			b.WriteString(bindingOver(name, "a:OrdersPortType", v, "document"))
			for _, op := range [][2]string{{"cancel", cancelAction}, {"cancelOrder", "urn:shop:cancelOrder"}, {"purge", "purge"}} {
				b.WriteString(`    <operation name="` + op[0] + `"><` + p + `:operation soapAction="` + op[1] + `"/><input><` + p + `:body use="literal"/></input></operation>
`)
			}
			b.WriteString("  </binding>\n")
		}
		b.WriteString("</definitions>\n")
		return b.String()
	}
	const mismatch, endpoint = "action_mismatch 400 path: targetAction", "/axis2/services/Orders.OrdersHttpSoap11Endpoint/"
	type row struct{ path, body, want string }
	for _, c := range []struct {
		cancelAction string
		rows         []row
	}{
		{"cancelOrder", []row{
			{"/axis2/services/Orders/cancelOrder", "cancelOrder", mismatch},
			{endpoint + "cancelOrder", "cancelOrder", mismatch},
			{endpoint + "Orders.cancelOrder", "cancelOrder", mismatch},
			{"/axis2/services/Orders/cancelOrder", "cancel", mismatch},
			{"/axis2/services/Orders/cancelOrder", "", mismatch},
			{"/axis2/services/Orders/cancel", "cancel", "pass @ OrdersPortType/cancel"},
			{"/axis2/services/Orders/purge", "", "pass @ OrdersPortType/purge"},
		}},
		{"urn:shop:cancel", []row{
			{"/axis2/services/Orders/cancelOrder", "cancelOrder", "pass @ OrdersPortType/cancelOrder"},
			{endpoint + "Orders.cancelOrder", "cancelOrder", "pass @ OrdersPortType/cancelOrder"},
			{"/axis2/services/Orders/cancelOrder", "cancel", mismatch},
			{"/axis2/services/Orders/cancelOrder", "", mismatch},
		}},
	} {
		d := mustLoad(t, map[string]string{"Orders.wsdl": orders(c.cancelAction), "abstract.wsdl": abstract}, "Orders.wsdl")
		for _, v := range []int{11, 12} {
			ns := nsEnvelope11
			if v == 12 {
				ns = nsEnvelope12
			}
			for _, r := range c.rows {
				body := ""
				if r.body != "" {
					body = `<a:` + r.body + `/>`
				}
				env := `<s:Envelope xmlns:s="` + ns + `" xmlns:a="urn:shop:abstract"><s:Body>` + body + `</s:Body></s:Envelope>`
				req := soapRequest(v, env, Header{"soapaction", `""`})
				req.Path = r.path
				op, viol, err := d.Checker(Options{}).Check(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				if got := verdictOf(op, viol); got != r.want {
					t.Errorf("soapAction of cancel %s, SOAP %d %s with %q: %s, want %s", c.cancelAction, v, r.path, r.body, got, r.want)
				}
			}
		}
		for path, want := range map[string]string{
			"/axis2/services/Orders/cancelOrder?wsdl": "method_not_allowed 405 path: targetAction",
			"/axis2/services/Orders?wsdl":             "pass",
		} {
			for _, method := range []string{"GET", "HEAD"} {
				r := &Request{Method: method, Path: path}
				ch := d.Checker(Options{})
				if _, cv := ch.Cost(r); verdictOf("", cv) != want {
					t.Errorf("soapAction of cancel %s, %s %s: Cost %+v, want %s", c.cancelAction, method, path, cv, want)
				}
				op, viol, err := ch.Check(context.Background(), r)
				if err != nil {
					t.Fatal(err)
				}
				if got := verdictOf(op, viol); got != want {
					t.Errorf("soapAction of cancel %s, %s %s: %s, want %s", c.cancelAction, method, path, got, want)
				}
			}
		}
	}
}

// TestTokenAboveTheBound is row O40: a token above the bound that pass 1
// reads with is request_too_complex size. textBound's bound is never below
// a token, so the test passes a smaller one.
func TestTokenAboveTheBound(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	for _, v := range []int{11, 12} {
		for _, body := range []string{
			`<t:getShipment><t:id>` + strings.Repeat("A", tokenFloor+1) + `</t:id></t:getShipment>`,
			`<t:getShipment x="` + strings.Repeat("A", tokenFloor+1) + `"><t:id>A1</t:id></t:getShipment>`,
		} {
			env := []byte(soapEnvelope(v, "", body))
			_, viol, err := d.scan(context.Background(), env, ver(v), nil, tokenFloor)
			if err != nil || viol == nil || *viol != *tooComplexAt("", "size") {
				t.Errorf("SOAP %d: %+v %v", v, viol, err)
			}
			if _, viol, err = d.scan(context.Background(), env, ver(v), nil, textBound(env).longestToken); viol != nil && viol.Rule == "size" || err != nil {
				t.Errorf("SOAP %d with the bound: %+v %v", v, viol, err)
			}
		}
	}
}

// recorder records the limits that Check passes to pass 2, and the bytes
// of the stream.
type recorder struct {
	inner  Schemas
	limits []Limits
	stream []byte
}

func (r *recorder) Validate(ctx context.Context, in io.Reader, lim Limits) (*SchemaError, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	r.limits = append(r.limits, lim)
	r.stream = data
	return r.inner.Validate(ctx, bytes.NewReader(data), lim)
}

// TestCheckUsesCostsBound checks that Check runs both passes with the bound
// Cost reserved for (design 4.3): the identity entries of the reservation,
// a longest token within the reserved one, and the stream length.
func TestCheckUsesCostsBound(t *testing.T) {
	items := func(n int) string { return `<o:item id="i1" refs="i1"/>` + strings.Repeat(`<o:item/>`, n-1) }
	orders := func(v, n int, text string) string {
		return soapEnvelope(v, `<x:h s:mustUnderstand="1">`+text+`</x:h>`, `<o:order xmlns:o="urn:orders">`+items(n)+`</o:order>`)
	}
	shipments := func(v, n int, text string) string {
		return soapEnvelope(v, `<x:h s:mustUnderstand="1">`+text+strings.Repeat("<x:e/>", n)+`</x:h>`, shipmentBody)
	}
	type boundCase struct {
		dir, name string
		env       func(v, n int, text string) string
		n         int
		text      string
		identity  bool
	}
	cases := []boundCase{
		{"identity", "few elements", orders, 3, "x", true},
		{"identity", "2,000 elements", orders, 2000, "x", true},
		{"identity", "200,000 elements", orders, 200_000, "x", true},
		{"identity", "a text of 100 KiB", orders, 3, strings.Repeat("y", 100<<10), true},
		{"shipments", "few elements", shipments, 3, "x", false},
		{"shipments", "5,000 elements and a text of 200 KiB", shipments, 5000, strings.Repeat("y", 200<<10), false},
	}
	if testing.Short() {
		cases = slices.DeleteFunc(cases, func(c boundCase) bool { return c.n > 10_000 })
	}
	docs := map[string]*Document{}
	for _, c := range cases {
		if docs[c.dir] == nil {
			docs[c.dir] = checkDocument(t, c.dir, "svc.wsdl")
		}
		real := docs[c.dir]
		if real.identity != c.identity {
			t.Fatalf("%s: identity %v", c.dir, real.identity)
		}
		rec := &recorder{inner: real.schemas}
		d := *real
		d.schemas = rec
		for _, v := range []int{11, 12} {
			r := soapRequest(v, c.env(v, c.n, c.text))
			ch := d.Checker(Options{})
			cost, cv := ch.Cost(r)
			_, viol, err := ch.Check(context.Background(), r)
			if cv != nil || viol != nil || err != nil {
				t.Fatalf("%s %s, SOAP %d: %+v %+v %v", c.dir, c.name, v, cv, viol, err)
			}
			b := textBound(r.Body)
			entries := int64(noIdentityEntries)
			want := checkBase + longFactor*b.longestToken
			if c.identity {
				entries = min(max(b.startTags, minIdentityEntries), maxIdentityEntries)
				// 5 quarters of the message per constraint.
				want += identityBytes*entries + int64(d.identityK)*int64(len(r.Body))*5/4
			}
			if cost != want {
				t.Errorf("%s %s, SOAP %d: Cost %d, want %d", c.dir, c.name, v, cost, want)
			}
			lim := rec.limits[len(rec.limits)-1]
			if int64(lim.IdentityEntries) != entries {
				t.Errorf("%s %s, SOAP %d: %d identity entries, Cost reserved %d", c.dir, c.name, v, lim.IdentityEntries, entries)
			}
			if lim.LongestToken > b.longestToken || lim.LongestToken < int64(len(c.text)) {
				t.Errorf("%s %s, SOAP %d: longest token %d, reserved %d, text %d", c.dir, c.name, v, lim.LongestToken, b.longestToken, len(c.text))
			}
			if lim.StreamBytes != int64(len(rec.stream)) || lim.StreamBytes != int64(len(r.Body)-len(` s:mustUnderstand="1"`)) {
				t.Errorf("%s %s, SOAP %d: stream bytes %d, the stream has %d", c.dir, c.name, v, lim.StreamBytes, len(rec.stream))
			}
		}
	}
}

// TestCheckSteps checks the steps Check writes for the log.
func TestCheckSteps(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	var steps []string
	var data []map[string]any
	step := func(name string, v any) {
		steps = append(steps, name)
		data = append(data, v.(map[string]any))
	}
	r := soapRequest(12, soapEnvelope(12, `<x:h s:mustUnderstand="1"/>`, shipmentBody))
	r.Step = step
	if _, v, err := d.Checker(Options{}).Check(context.Background(), r); v != nil || err != nil {
		t.Fatal(v, err)
	}
	if !slices.Equal(steps, []string{"read the message", "checked the schemas"}) {
		t.Fatalf("steps %q", steps)
	}
	read := data[0]
	if read["version"] != "1.2" || read["mtom"] != false || read["parts"] != 0 || read["edits"] != 1 || read["longestToken"] == nil || read["ms"] == nil || data[1]["ms"] == nil {
		t.Errorf("steps %v", data)
	}
	steps, data = nil, nil
	g := &Request{Method: "GET", Path: "/s?wsdl", Step: step}
	if op, v, err := d.Checker(Options{}).Check(context.Background(), g); op != "" || v != nil || err != nil || !slices.Equal(steps, []string{"wsdl request"}) {
		t.Errorf("GET ?wsdl: %q %+v %v %q", op, v, err, steps)
	}
	if cost, v := d.Checker(Options{}).Cost(g); cost != 0 || v != nil {
		t.Errorf("GET ?wsdl: Cost %d %+v", cost, v)
	}
	// A request without Step writes nothing and does not fail.
	if _, v, err := d.Checker(Options{}).Check(context.Background(), soapRequest(11, soapEnvelope(11, "", shipmentBody))); v != nil || err != nil {
		t.Error(v, err)
	}
}

// TestCostSteps checks the steps Cost writes for the log: the media type as
// the validator spells it, also before a 415 of its parameters, and the
// elements of the envelope. Check, which finds the same, writes neither.
func TestCostSteps(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	post := func(contentType, env string) *Request {
		return &Request{Method: "POST", Path: "/", Headers: []Header{{"content-type", contentType}}, Body: []byte(env)}
	}
	for _, c := range []struct {
		name string
		r    *Request
		want []string
	}{
		{"SOAP 1.1", soapRequest(11, soapEnvelope(11, "", shipmentBody)), []string{"matched the media type map[mediaType:text/xml]", "counted the elements map[elements:4]"}},
		{"SOAP 1.2 in another case", post("Application/SOAP+XML", soapEnvelope(12, `<x:h/>`, shipmentBody)),
			[]string{"matched the media type map[mediaType:application/soap+xml]", "counted the elements map[elements:6]"}},
		{"a 415 of a charset", post("text/xml; charset=latin1", soapEnvelope(11, "", shipmentBody)), []string{"matched the media type map[mediaType:text/xml]"}},
		{"a 415 of the media type", post("text/plain", soapEnvelope(11, "", shipmentBody)), nil},
		{"a GET for the WSDL", &Request{Method: "GET", Path: "/s?wsdl"}, nil},
	} {
		var steps []string
		c.r.Step = func(message string, data any) { steps = append(steps, fmt.Sprintf("%s %v", message, data)) }
		ch := d.Checker(Options{})
		ch.Cost(c.r)
		if !slices.Equal(steps, c.want) {
			t.Errorf("%s: Cost wrote %q, want %q", c.name, steps, c.want)
		}
		steps = nil
		if _, _, err := ch.Check(context.Background(), c.r); err != nil {
			t.Fatal(err)
		}
		for _, s := range steps {
			if strings.HasPrefix(s, "matched the media type") || strings.HasPrefix(s, "counted the elements") {
				t.Errorf("%s: Check wrote %q", c.name, s)
			}
		}
	}
}

// TestAfterBodySubstitution pins the known limits of afterBody (spec 010,
// Pass 2): an element in the substitution group of Header passes pass 2 in
// place of Header, but pass 1 follows Envelope by its own content model, so
// an element after Body keeps the rule element. So does a message whose
// Envelope carries xsi:type, which can name a type that extends Envelope
// by elements after Body: pass 2 then refuses a later child, which may be
// an element without a namespace or a second Body.
func TestAfterBodySubstitution(t *testing.T) {
	d := mustLoad(t, map[string]string{"p.wsdl": `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/"
 xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:tns="urn:p" targetNamespace="urn:p">
 <types>
  <xs:schema targetNamespace="urn:p" elementFormDefault="qualified" xmlns:env="http://schemas.xmlsoap.org/soap/envelope/">
   <xs:import namespace="http://schemas.xmlsoap.org/soap/envelope/"/>
   <xs:element name="H" substitutionGroup="env:Header" type="env:Header"/>
   <xs:element name="op"><xs:complexType/></xs:element>
   <xs:element name="x"><xs:complexType/></xs:element>
   <xs:complexType name="Ext"><xs:complexContent><xs:extension base="env:Envelope"><xs:sequence><xs:element ref="tns:x"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>
  </xs:schema>
 </types>
 <message name="M"><part name="b" element="tns:op"/></message>
 <portType name="P"><operation name="op"><input message="tns:M"/></operation></portType>
 <binding name="B" type="tns:P"><soap:binding transport="http://schemas.xmlsoap.org/soap/http"/>
  <operation name="op"><soap:operation soapAction=""/><input><soap:body use="literal"/></input></operation></binding>
</definitions>`}, "p.wsdl")
	const env = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="urn:p">`
	const typed = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="urn:p" xmlns:i="http://www.w3.org/2001/XMLSchema-instance" i:type="t:Ext">`
	for body, want := range map[string]string{
		env + `<t:H/><s:Body><t:op/></s:Body></s:Envelope>`:            "pass @ P/op",
		env + `<t:H/><s:Body><t:op/></s:Body><t:x/></s:Envelope>`:      "request_invalid 400 /Envelope: element @ P/op",
		env + `<s:Header/><s:Body><t:op/></s:Body><t:x/></s:Envelope>`: "request_invalid 400 /Envelope: afterBody @ P/op",
		typed + `<s:Body><t:op/></s:Body><t:x/></s:Envelope>`:          "pass @ P/op",
		typed + `<s:Body><t:op/></s:Body><t:x/><y/></s:Envelope>`:      "request_invalid 400 /Envelope: element @ P/op",
		typed + `<s:Body><t:op/></s:Body><t:x/><s:Body/></s:Envelope>`: "request_invalid 400 /Envelope: element @ P/op",
		typed + `<s:Body><t:op/></s:Body><t:z/></s:Envelope>`:          "request_invalid 400 /Envelope: element @ P/op",
		// An attribute type of another namespace is no xsi:type.
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="urn:p" t:type="t:Ext"><s:Body><t:op/></s:Body><t:z/></s:Envelope>`: "request_invalid 400 /Envelope: afterBody @ P/op",
	} {
		op, v, err := d.Checker(Options{}).Check(context.Background(), soapRequest(11, body))
		if err != nil {
			t.Fatal(err)
		}
		if got := verdictOf(op, v); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
		}
	}
}

// TestCheckContext: a check whose context is done ends with its error, in
// pass 1 or in pass 2.
func TestCheckContext(t *testing.T) {
	d := checkDocument(t, "shipments", "svc.wsdl")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, v := range []int{11, 12} {
		op, viol, err := d.Checker(Options{}).Check(ctx, soapRequest(v, soapEnvelope(v, "", shipmentBody)))
		if !errors.Is(err, context.Canceled) || viol != nil || op != "" {
			t.Errorf("SOAP %d: %q %+v %v", v, op, viol, err)
		}
	}
	// Pass 2 alone sees the context done.
	rec := &cancelSchemas{inner: d.schemas, cancel: cancel}
	ctx, cancel = context.WithCancel(context.Background())
	rec.cancel = cancel
	dd := *d
	dd.schemas = rec
	op, viol, err := dd.Checker(Options{}).Check(ctx, soapRequest(11, soapEnvelope(11, "", shipmentBody)))
	if !errors.Is(err, context.Canceled) || viol != nil || op != "Shipments/getShipment" {
		t.Errorf("pass 2: %q %+v %v", op, viol, err)
	}
}

// cancelSchemas cancels the context of the check before pass 2.
type cancelSchemas struct {
	inner  Schemas
	cancel context.CancelFunc
}

func (c *cancelSchemas) Validate(ctx context.Context, r io.Reader, lim Limits) (*SchemaError, error) {
	c.cancel()
	return c.inner.Validate(ctx, r, lim)
}

// seedEnvelopes adds the bodies of the shipments table to a fuzz target.
func seedEnvelopes(f *testing.F, add func(body []byte, v12 bool)) {
	_, byLoad := readRequests(f, "testdata/check/shipments/requests.txt")
	for _, r := range byLoad["svc.wsdl"] {
		if len(r.req.Body) > 0 && len(r.req.Body) < 4096 && r.req.Method == "POST" {
			add(r.req.Body, strings.HasSuffix(r.title, "(SOAP 12)"))
		}
	}
}

// FuzzScan runs pass 1 (design 7.3): no panic; the edits are sorted and
// disjoint; and for a message it accepts, the stream parses, streamBytes is
// its length and pass 2 hits no limit of the reader with the measures.
func FuzzScan(f *testing.F) {
	d := checkDocument(f, "shipments", "svc.wsdl")
	seedEnvelopes(f, func(b []byte, v12 bool) { f.Add(b, v12) })
	f.Fuzz(func(t *testing.T, env []byte, v12 bool) {
		v := soap11
		if v12 {
			v = soap12
		}
		// The switches of pass 1 let more envelopes reach pass 2.
		for _, o := range []Options{{}, otherSwitches} {
			fuzzScan(t, d, o, env, v)
		}
	})
}

// fuzzScan checks one envelope of FuzzScan with the switches of o.
func fuzzScan(t *testing.T, d *Document, o Options, env []byte, v version) {
	b := textBound(env)
	sc, viol, err := d.scanParts(context.Background(), o, env, v, nil, b.longestToken, nil)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	at := 0
	for _, e := range sc.edits {
		if e.start < at || e.end <= e.start || e.end > len(env) {
			t.Fatalf("edits %v", sc.edits)
		}
		at = e.end
	}
	if viol != nil {
		if viol.Rule == "size" {
			t.Fatalf("a token above textBound's %d", b.longestToken)
		}
		return
	}
	if sc.longestToken > b.longestToken {
		t.Fatalf("longest token %d above the bound %d", sc.longestToken, b.longestToken)
	}
	stream, err := newStream(env, sc.edits)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(stream)
	if int64(len(data)) != sc.streamBytes {
		t.Fatalf("the stream has %d bytes, pass 1 says %d", len(data), sc.streamBytes)
	}
	var r xmlstream.Reader
	if err := r.Reset(bytes.NewReader(data), messageReader(int64(len(data)), b.longestToken)); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := r.Next(); err != nil {
			if !xmlstream.IsEOF(err) {
				t.Fatalf("the edited stream does not parse: %v", err)
			}
			break
		}
	}
	se, err := d.schemas.Validate(context.Background(), bytes.NewReader(data), Limits{StreamBytes: sc.streamBytes, LongestToken: sc.longestToken, IdentityEntries: noIdentityEntries})
	if err != nil {
		t.Fatal(err)
	}
	if se != nil && (se.Kind == Malformed || se.Kind == TooComplex && se.Rule != "limit") {
		t.Fatalf("pass 2 after pass 1 accepted: %+v", se)
	}
}

// FuzzAttrSpans checks the attribute spans of every start tag (design 7.3):
// one per attribute of the reader, and cutting one that is no namespace
// declaration leaves a start tag with the other attributes.
func FuzzAttrSpans(f *testing.F) {
	for _, s := range []string{
		`<a x="1" y='2'/>`, `<p:a xmlns:p="urn:p" p:x = '>' p:y	=	"a'b"	/>`, "<a\r\nx=\"1\"\n\ty='\"'>t</a>",
		`<a xmlns="urn:d" xmlns:q="urn:q" q:a="&amp;&lt;" b="&#x3e;"/>`, `<a b="1" b="2"/>`, `<a b="1"c="2"/>`,
	} {
		f.Add([]byte(s))
	}
	seedEnvelopes(f, func(b []byte, _ bool) { f.Add(b) })
	f.Fuzz(func(t *testing.T, doc []byte) {
		var r xmlstream.Reader
		cfg := xmlstream.Config{Limits: xmlstream.Limits{MaxInputBytes: int64(len(doc)), MaxDepth: 20, MaxAttrs: 64}}
		if r.Reset(bytes.NewReader(doc), cfg) != nil {
			return
		}
		for range 50 {
			tok, err := r.Next()
			if err != nil {
				return
			}
			if tok.Kind != xmlstream.KindStart {
				continue
			}
			names := attrNames(&r, tok)
			s, e := tok.StartOffset, tok.EndOffset
			spans := attrSpans(doc[s:e], nil)
			if len(spans) != len(names) {
				t.Fatalf("%q: %d spans, %d attributes", doc[s:e], len(spans), len(names))
			}
			for i, sp := range spans {
				if xmlstream.IsExpandedNamespaceName(tok.Start.Attr[i].Name) {
					continue
				}
				cut := slices.Concat(doc[:int(s)+sp[0]], doc[int(s)+sp[1]:])
				got, ok := startAt(cut, s)
				if !ok || !slices.Equal(got, slices.Delete(slices.Clone(names), i, i+1)) {
					t.Fatalf("%q without %q: %v %v", doc[s:e], doc[int(s)+sp[0]:int(s)+sp[1]], got, ok)
				}
			}
		}
	})
}

func attrNames(r *xmlstream.Reader, tok *xmlstream.Token) []string {
	var out []string
	for i := range tok.Start.Attr {
		a := &tok.Start.Attr[i]
		v, err := r.AttrValue(a)
		if err != nil {
			v = "(" + err.Error() + ")"
		}
		out = append(out, a.Name.Space+" "+a.Name.Local+"="+v)
	}
	return out
}

// startAt reads doc up to the start tag at offset and returns its
// attributes.
func startAt(doc []byte, offset int64) ([]string, bool) {
	var r xmlstream.Reader
	cfg := xmlstream.Config{Limits: xmlstream.Limits{MaxInputBytes: int64(len(doc)), MaxDepth: 20, MaxAttrs: 64}}
	if r.Reset(bytes.NewReader(doc), cfg) != nil {
		return nil, false
	}
	for {
		tok, err := r.Next()
		if err != nil || tok.StartOffset > offset {
			return nil, false
		}
		if tok.Kind == xmlstream.KindStart && tok.StartOffset == offset {
			return attrNames(&r, tok), true
		}
	}
}

// FuzzTextBound checks textBound against the XML reader (design 7.2; R1):
// for a well-formed input, pass 1's measure is never above the bound, and
// reading with the bound as the token limit never hits it. The reader also
// charges about 176 bytes per attribute of a tag to that limit, which the
// token floor of 64 KiB covers for 256 attributes; the test allows for it.
func FuzzTextBound(f *testing.F) {
	for _, s := range []string{
		"<a>12<!--c-->34</a>", "<a>12<![CDATA[<b>]]>34</a>", `<a x=">>">1</a>`, "<?xml version='1.0'?><a>&amp;&#x41;</a>",
		"<a>\r\n</a>", "<!DOCTYPE a [<!ENTITY x 'y'>]><a/>", "<a></a   >", "<a><?p x?></a>", "  <a/>  ",
	} {
		f.Add([]byte(s))
	}
	seedEnvelopes(f, func(b []byte, _ bool) { f.Add(b) })
	f.Fuzz(func(t *testing.T, env []byte) {
		b := textBound(env)
		// read returns pass 1's measure and the most attributes of a tag.
		read := func(limit int64) (longest int64, attrs int, err error) {
			var r xmlstream.Reader
			cfg := xmlstream.Config{EmitCommentPI: true, Limits: xmlstream.Limits{MaxInputBytes: int64(len(env)) + 1, MaxTokenBytes: limit, MaxDepth: 1 << 20, MaxAttrs: 1 << 20}}
			if err := r.Reset(bytes.NewReader(env), cfg); err != nil {
				return 0, 0, err
			}
			var run int64
			for {
				tok, err := r.Next()
				if err != nil {
					return max(longest, run), attrs, err
				}
				switch tok.Kind {
				case xmlstream.KindCharData:
					run += int64(len(tok.Data))
				case xmlstream.KindStart, xmlstream.KindEnd:
					longest, run = max(longest, run), 0
					if tok.Kind == xmlstream.KindStart {
						longest = max(longest, tok.EndOffset-tok.StartOffset)
						attrs = max(attrs, len(tok.Start.Attr))
					}
				}
			}
		}
		longest, attrs, err := read(int64(len(env))*200 + 1<<20)
		if !xmlstream.IsEOF(err) {
			// In a tag that it refuses, the reader can charge more than
			// its bytes; pass 1 then refuses the message for its size.
			return
		}
		if longest > b.longestToken {
			t.Fatalf("pass 1 measures %d, textBound %d", longest, b.longestToken)
		}
		_, _, err = read(max(b.longestToken, 1, 180*int64(attrs)))
		if l, ok := xmlstream.LimitOf(err); ok && l == xmlstream.LimitTokenBytes {
			t.Fatalf("the reader hit the token limit with textBound's %d", b.longestToken)
		}
	})
}

// FuzzReaders compares pass 1's verdict on well-formedness with pass 2's
// on the unedited bytes (design 7.2): both read with the XML reader of the
// library, and what one refuses the other must refuse with the same rule.
func FuzzReaders(f *testing.F) {
	d := checkDocument(f, "shipments", "svc.wsdl")
	for _, s := range []string{
		"<a/>", "<a>", "<a/><b/>", "<a>&x;</a>", "<!DOCTYPE a><a/>", "<?xml version='1.1'?><a/>",
		"<?xml version='1.0' encoding='latin1'?><a/>", "\xff\xfe<\x00a\x00/\x00>\x00", "<a>\xff</a>", "<a b='1' b='2'/>", "<p:a/>",
	} {
		f.Add([]byte(s))
	}
	seedEnvelopes(f, func(b []byte, _ bool) { f.Add(b) })
	f.Fuzz(func(t *testing.T, env []byte) {
		bound := textBound(env).longestToken
		var r xmlstream.Reader
		var ours *Violation
		err := r.Reset(bytes.NewReader(env), messageReader(int64(len(env)), bound))
		for err == nil {
			_, err = r.Next()
		}
		if !xmlstream.IsEOF(err) {
			v, e := readerViolation(context.Background(), err)
			if e != nil {
				t.Fatalf("pass 1: %v", e)
			}
			ours = v
		}
		se, e := d.schemas.Validate(context.Background(), bytes.NewReader(env), Limits{StreamBytes: int64(len(env)), LongestToken: bound, IdentityEntries: noIdentityEntries})
		if e != nil {
			t.Fatalf("pass 2: %v", e)
		}
		if ours != nil && ours.Code == CodeTooComplex || se != nil && se.Kind == TooComplex {
			return
		}
		theirs := ""
		if se != nil && se.Kind == Malformed {
			theirs = se.Rule
		}
		mine := ""
		if ours != nil {
			mine = ours.Rule
		}
		if mine != theirs {
			t.Fatalf("pass 1 reads %q, pass 2 %q", mine, theirs)
		}
	})
}
