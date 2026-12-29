package wsdl

import (
	"errors"
	"strings"
	"testing"
)

// FuzzLoad loads a WSDL file and one schema file (design 7.2): no panic,
// and every error is a *LoadError whose findings lie inside the two files.
func FuzzLoad(f *testing.F) {
	f.Add(doc(`      <xs:include schemaLocation="types.xsd"/>`+shipment, components), xsdFile("urn:t", `<xs:complexType name="T"><xs:sequence><xs:element name="a" type="xs:string"/></xs:sequence></xs:complexType>`))
	f.Add(doc(`      <xs:import namespace="urn:c" schemaLocation="types.xsd"/>`+shipment+`<xs:element name="c" type="c:T" xmlns:c="urn:c"/>`, components), xsdFile("urn:c", `<xs:simpleType name="T"><xs:restriction base="xs:int"/></xs:simpleType>`))
	f.Add(doc(`      <xs:include schemaLocation="types.xsd"/>`+shipment, components), `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:complexType name="C"><xs:complexContent><xs:extension base="Base"/></xs:complexContent></xs:complexType><xs:complexType name="Base"/></xs:schema>`)
	f.Add(doc(shipment, rpcCase(`<soap:body namespace="urn:calc"/>`, `type="xs:int"`)), "")
	f.Add(doc(`      <xs:redefine schemaLocation="types.xsd"/>`+shipment, components), xsdFile("urn:t", `<xs:element name="x" type="xs:ENTITY"/>`))
	f.Add(`<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import namespace="urn:x" location="types.xsd"/></definitions>`, `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"/>`)
	f.Add(" \r", "0") // a lone CR ends a line (audit, bug 7)
	f.Add(doc(`      <xs:import namespace="urn:c" schemaLocation=" "/><xs:include schemaLocation=""/>`+shipment, components), "")
	f.Fuzz(func(t *testing.T, wsdl, xsd string) {
		files := map[string]string{"svc.wsdl": wsdl, "types.xsd": xsd}
		d, err := Load(mapFS(files), "svc.wsdl")
		if err == nil {
			if d == nil {
				t.Fatal("neither a document nor an error")
			}
			d.Bytes()
			return
		}
		le, ok := errors.AsType[*LoadError](err)
		if !ok {
			t.Fatalf("a loader failure: %v", err)
		}
		if len(le.Findings) == 0 {
			t.Fatal("a LoadError without findings")
		}
		for _, f := range le.Findings {
			text, ok := files[f.File]
			if !ok {
				t.Fatalf("a finding in %q: %v", f.File, f)
			}
			if n := lines(text); f.Line < 0 || f.Line > n {
				t.Fatalf("a finding at line %d of %d: %v", f.Line, n, f)
			}
		}
	})
}

// lines counts the lines of a text as XML does (XML 1.0, 2.11): CR LF, a
// lone CR and LF each end a line.
func lines(text string) int {
	return strings.Count(strings.ReplaceAll(text, "\r\n", "\n"), "\n") + strings.Count(strings.ReplaceAll(text, "\r\n", ""), "\r") + 1
}

func TestLines(t *testing.T) {
	for text, want := range map[string]int{"": 1, "a": 1, "a\n": 2, "a\r\nb": 2, " \r": 2, "\r\r\n\n": 4} {
		if got := lines(text); got != want {
			t.Errorf("%q: %d lines, want %d", text, got, want)
		}
	}
}
