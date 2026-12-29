package wsdl

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestReferenceFindings checks the references of the schemas against the
// index (design 3.6, 3.10: I10, U6, U19, U20).
func TestReferenceFindings(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  []at
	}{
		// I10: the kinds the library compiles without an error.
		{"silent kinds in the own namespace", map[string]string{"svc.wsdl": doc(shipment+`
      <xs:element name="a" type="tns:NoType"/>
      <xs:element name="b" substitutionGroup="tns:noHead"/>
      <xs:simpleType name="L"><xs:list itemType="tns:NoItem"/></xs:simpleType>
      <xs:simpleType name="U"><xs:union memberTypes="xs:int tns:NoMember"/></xs:simpleType>
      <xs:attribute name="c" type="tns:NoAttrType"/>
      <xs:element name="d" type="xs:nosuch"/>`, components)}, []at{
			{invalid, "svc.wsdl", `tns:NoType`, 0, `the type "{urn:t}NoType" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:noHead`, 0, `the element "{urn:t}noHead" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:NoItem`, 0, `the type "{urn:t}NoItem" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:NoMember`, 0, `the type "{urn:t}NoMember" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `tns:NoAttrType`, 0, `the type "{urn:t}NoAttrType" is declared in no schema of the document`},
			{invalid, "svc.wsdl", `xs:nosuch`, 0, `the type "{http://www.w3.org/2001/XMLSchema}nosuch" is declared in no schema of the document`},
		}},
		{"silent kinds in an imported namespace", map[string]string{
			"svc.wsdl":   doc(`      <xs:import namespace="urn:c" schemaLocation="c.xsd"/>`+shipment+"\n      <xs:element name=\"a\" type=\"c:Missing\" xmlns:c=\"urn:c\"/>", components),
			"c.xsd":      xsdFile("urn:c", `<xs:include schemaLocation="c-more.xsd"/><xs:simpleType name="Present"><xs:restriction base="xs:string"/></xs:simpleType>`),
			"c-more.xsd": xsdFile("urn:c", `<xs:element name="e" type="Unprefixed"/>`),
		}, []at{
			{invalid, "svc.wsdl", `c:Missing`, 0, `the type "{urn:c}Missing" is declared in no schema of the document`},
			// An unprefixed name without a default namespace has no namespace.
			{unsupported, "c-more.xsd", `Unprefixed`, 0, `the type "Unprefixed" is in a namespace for which the document holds no schema`},
		}},
		// U6 (Q5 (a)): every kind, at the reference; an import that nothing
		// uses gives no finding.
		{"a namespace without a schema", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="urn:none"/>
      <xs:import namespace="http://schemas.xmlsoap.org/soap/encoding/"/>
      <xs:import namespace="http://www.w3.org/XML/1998/namespace"/>`+shipment+`
      <xs:element name="a" type="n:T" xmlns:n="urn:none"/>
      <xs:complexType name="B"><xs:complexContent><xs:extension base="n:Base" xmlns:n="urn:none"/></xs:complexContent></xs:complexType>
      <xs:complexType name="C"><xs:sequence><xs:element ref="n:E" xmlns:n="urn:none"/></xs:sequence><xs:attribute ref="xml:lang"/></xs:complexType>`, components)}, []at{
			{unsupported, "svc.wsdl", `n:T`, 0, `the type "{urn:none}T" is in a namespace for which the document holds no schema: copy the schema next to the WSDL and refer to it with a relative location`},
			{unsupported, "svc.wsdl", `n:Base`, 0, `the type "{urn:none}Base" is in a namespace for which the document holds no schema`},
			{unsupported, "svc.wsdl", `n:E`, 0, `the element "{urn:none}E" is in a namespace for which the document holds no schema`},
			{unsupported, "svc.wsdl", `n:E`, 0, `the attribute "{http://www.w3.org/XML/1998/namespace}lang" is in a namespace for which the document holds no schema: copy xml.xsd next to the WSDL`},
		}},
		// U19
		{"a component the envelope copy leaves out", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="http://www.w3.org/2003/05/soap-envelope"/>`+shipment+`
      <xs:element name="f" type="e:Fault" xmlns:e="http://www.w3.org/2003/05/soap-envelope"/>
      <xs:complexType name="F"><xs:sequence><xs:element ref="e:Fault" xmlns:e="http://www.w3.org/2003/05/soap-envelope"/></xs:sequence></xs:complexType>
      <xs:element name="h" type="e:Header" xmlns:e="http://www.w3.org/2003/05/soap-envelope"/>`, components+
			`  <message name="Fault"><part name="f" element="e:Fault" xmlns:e="http://www.w3.org/2003/05/soap-envelope"/></message>
  <portType name="Faults"><operation name="fault"><input message="tns:Fault"/></operation></portType>
`)}, []at{
			{unsupported, "svc.wsdl", `name="f" type="e:Fault"`, 0, `the type "{http://www.w3.org/2003/05/soap-envelope}Fault" is left out of the validator's schema of its namespace`},
			{unsupported, "svc.wsdl", `<xs:complexType name="F">`, 0, `the element "{http://www.w3.org/2003/05/soap-envelope}Fault" is left out`},
			{unsupported, "svc.wsdl", `<message name="Fault">`, 0, `the element "{http://www.w3.org/2003/05/soap-envelope}Fault" is left out`},
		}},
		// U20: the type itself, a derivation, a list item and a member.
		{"ENTITY and ENTITIES", map[string]string{"svc.wsdl": doc(shipment+`
      <xs:element name="a" type="xs:ENTITY"/>
      <xs:attribute name="b" type="xs:ENTITIES"/>
      <xs:simpleType name="C"><xs:restriction base="xs:ENTITY"/></xs:simpleType>
      <xs:simpleType name="D"><xs:list itemType="xs:ENTITY"/></xs:simpleType>
      <xs:simpleType name="E"><xs:union memberTypes="xs:int xs:ENTITIES"/></xs:simpleType>
      <xs:element name="f" type="tns:C"/>`, components)}, []at{
			{unsupported, "svc.wsdl", `name="a" type="xs:ENTITY"`, 0, `the type "xs:ENTITY" needs a DTD, which the validator does not support, so every value would be refused: use xs:NCName or a list of it`},
			{unsupported, "svc.wsdl", `name="b" type="xs:ENTITIES"`, 0, `the type "xs:ENTITIES" needs a DTD`},
			{unsupported, "svc.wsdl", `base="xs:ENTITY"`, 0, `the type "xs:ENTITY" needs a DTD`},
			{unsupported, "svc.wsdl", `itemType="xs:ENTITY"`, 0, `the type "xs:ENTITY" needs a DTD`},
			{unsupported, "svc.wsdl", `xs:int xs:ENTITIES`, 0, `the type "xs:ENTITIES" needs a DTD`},
		}},
		// A chameleon include takes the namespace of its includer, and so
		// do its names without a namespace.
		{"chameleon include", map[string]string{
			"svc.wsdl": doc(`      <xs:include schemaLocation="common.xsd"/>`+shipment+`
      <xs:complexType name="Base"><xs:sequence><xs:element name="x" type="xs:string"/></xs:sequence></xs:complexType>
      <xs:element name="c" type="tns:Derived"/>`, components),
			"common.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:complexType name="Derived"><xs:complexContent><xs:extension base="Base"/></xs:complexContent></xs:complexType>
  <xs:element name="d" type="Derived"/>
  <xs:element name="e" type="Missing"/>
</xs:schema>
`,
		}, []at{{invalid, "common.xsd", `type="Missing"`, 0, `the type "{urn:t}Missing" is declared in no schema of the document`}}},
		// Names that resolve: embedded schemas, built-in types, the stub,
		// every symbol space.
		{"names that resolve", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="http://www.w3.org/2005/05/xmlmime"/>
      <xs:import namespace="http://www.w3.org/2000/09/xmldsig#"/>`+shipment+`
      <xs:element name="file" type="xmime:base64Binary" xmlns:xmime="http://www.w3.org/2005/05/xmlmime"/>
      <xs:element name="sig"><xs:complexType><xs:sequence><xs:element ref="ds:Signature" xmlns:ds="http://www.w3.org/2000/09/xmldsig#"/></xs:sequence></xs:complexType></xs:element>
      <xs:element name="DataSet"><xs:complexType><xs:sequence><xs:element ref="xs:schema"/><xs:any/></xs:sequence></xs:complexType></xs:element>
      <xs:group name="G"><xs:sequence><xs:element name="g" type="xs:anyType"/></xs:sequence></xs:group>
      <xs:attributeGroup name="AG"><xs:attribute name="ag" type="xs:anySimpleType"/></xs:attributeGroup>
      <xs:attribute name="at" type="xs:dateTime"/>
      <xs:element name="h" substitutionGroup="tns:getShipment"/>
      <xs:complexType name="T"><xs:group ref="tns:G"/><xs:attributeGroup ref="tns:AG"/><xs:attribute ref="tns:at"/></xs:complexType>`, components)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match(t, tt.files, findingsOf(t, mapFS(tt.files), "svc.wsdl"), tt.want)
		})
	}
}

// TestEmbeddedJoin checks which embedded schemas join a compile (design
// 3.5): the stub only on a reference to {XSD}schema, XML Signature on an
// import of its namespace or a part in it, XML Encryption with XML
// Signature.
func TestEmbeddedJoin(t *testing.T) {
	always := []string{nameEnvelope11, nameEnvelope12, nameXMLMime}
	tests := []struct {
		name   string
		schema string
		parts  string
		want   []string
	}{
		{"none", shipment, "", always},
		{"an import of the XSD namespace", `<xs:import namespace="http://www.w3.org/2001/XMLSchema"/>` + shipment, "", always},
		{"a reference to {XSD}schema", shipment + `<xs:element name="ds"><xs:complexType><xs:sequence><xs:element ref="xs:schema"/></xs:sequence></xs:complexType></xs:element>`, "",
			append(slices.Clone(always), nameXSDStub)},
		{"an import of XML Signature", `<xs:import namespace="http://www.w3.org/2000/09/xmldsig#"/>` + shipment, "", append(slices.Clone(always), nameXMLDSig, nameExcC14N)},
		{"an import of XML Encryption", `<xs:import namespace="http://www.w3.org/2001/04/xmlenc#" schemaLocation="http://www.w3.org/TR/xmlenc-core/xenc-schema.xsd"/>` + shipment, "",
			append(slices.Clone(always), nameXMLDSig, nameExcC14N, nameXMLEnc)},
		{"a part in XML Signature", shipment, `  <message name="Sig"><part name="s" element="ds:Signature" xmlns:ds="http://www.w3.org/2000/09/xmldsig#"/></message>
`, append(slices.Clone(always), nameXMLDSig, nameExcC14N)},
		{"an import of exclusive canonicalization alone", `<xs:import namespace="http://www.w3.org/2001/10/xml-exc-c14n#"/>` + shipment, "", append(slices.Clone(always), nameExcC14N)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLoader(mapFS(map[string]string{"svc.wsdl": doc(tt.schema, components+tt.parts)}), "svc.wsdl")
			l.walk()
			x := l.newSchemaIndex(l.partNamespaces())
			var got []string
			for _, w := range x.embedded {
				got = append(got, w.name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			d, err := Load(mapFS(map[string]string{"svc.wsdl": doc(tt.schema, components+tt.parts)}), "svc.wsdl")
			if err != nil {
				t.Fatal(err)
			}
			if d.schemas == nil {
				t.Fatal("no schemas")
			}
		})
	}
}

// TestIdentity checks the identity count of design 3.6: the identity
// constraints, plus 1 if the schemas use ID, IDREF or IDREFS, directly or
// through a type that derives from one.
func TestIdentity(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		want   int
	}{
		{"none", shipment, 0},
		{"an ID attribute", shipment + `<xs:complexType name="T"><xs:attribute name="id" type="xs:ID"/></xs:complexType>`, 1},
		{"IDREFS through a list", shipment + `<xs:simpleType name="R"><xs:list itemType="xs:IDREF"/></xs:simpleType>`, 1},
		{"IDREFS in a union", shipment + `<xs:simpleType name="R"><xs:union memberTypes="xs:int xs:IDREFS"/></xs:simpleType>`, 1},
		{"a simple content based on ID", shipment + `<xs:complexType name="T"><xs:simpleContent><xs:extension base="xs:ID"/></xs:simpleContent></xs:complexType>`, 1},
		{"key, unique and keyref", `      <xs:element name="getShipment"><xs:complexType><xs:sequence><xs:element name="id" type="xs:string" maxOccurs="unbounded"/></xs:sequence></xs:complexType>
        <xs:key name="k"><xs:selector xpath="tns:id"/><xs:field xpath="."/></xs:key>
        <xs:unique name="u"><xs:selector xpath="tns:id"/><xs:field xpath="."/></xs:unique>
        <xs:keyref name="r" refer="tns:k"><xs:selector xpath="tns:id"/><xs:field xpath="."/></xs:keyref>
      </xs:element>`, 3},
		{"XML Signature joins", `<xs:import namespace="http://www.w3.org/2000/09/xmldsig#"/>` + shipment, 1},
		{"ID in an annotation counts nothing", shipment + `<xs:annotation><xs:appinfo><xs:attribute name="x" type="xs:ID"/></xs:appinfo></xs:annotation>`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := mustLoad(t, map[string]string{"svc.wsdl": doc(tt.schema, components)}, "svc.wsdl")
			if d.identityK != tt.want || d.identity != (tt.want > 0) {
				t.Errorf("identity %v %d, want %d", d.identity, d.identityK, tt.want)
			}
		})
	}
}

// TestDeclaredNames checks the element names for the cut of the place
// (design 3.6, 4.8): global and local names of the document, of the
// embedded schemas and of the rpc wrappers.
func TestDeclaredNames(t *testing.T) {
	files := map[string]string{"svc.wsdl": doc(shipment+`
      <xs:complexType name="T"><xs:sequence><xs:element name="local" type="xs:string"/></xs:sequence></xs:complexType>
      <xs:annotation><xs:appinfo><xs:element name="inAppinfo"/></xs:appinfo></xs:annotation>`, components+rpcCase(`<soap:body namespace="urn:calc"/>`, `type="xs:int"`))}
	d := mustLoad(t, files, "svc.wsdl")
	for _, n := range []string{"getShipment", "id", "local", "Envelope", "Header", "Body", "Fault", "add", "a"} {
		if !d.declared[n] {
			t.Errorf("%s is not declared", n)
		}
	}
	for _, n := range []string{"inAppinfo", "T", "Shipments", "Signature"} {
		if d.declared[n] {
			t.Errorf("%s is declared", n)
		}
	}
}

// TestBuiltinTypes compiles the list of built-in types against the library
// (design 3.6): every name of the list resolves, and no other candidate of
// XML Schema 1.0 or 1.1 does. A library that dropped or added one fails.
func TestBuiltinTypes(t *testing.T) {
	candidates := append(slices.Clone(builtinTypes),
		"anyAtomicType", "dateTimeStamp", "dayTimeDuration", "yearMonthDuration", "error",
		"NoSuch", "schema", "element", "anyAttribute", "string1", "Integer")
	for _, c := range candidates {
		// An attribute takes a simple type, an element any type. NOTATION
		// is abstract for elements, so a restriction names it as its base.
		schema := fmt.Sprintf(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="e" type="xs:%s"/></xs:schema>`, c)
		if c == "NOTATION" {
			schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:notation name="n" public="p"/><xs:simpleType name="N"><xs:restriction base="xs:NOTATION"><xs:enumeration value="n"/></xs:restriction></xs:simpleType></xs:schema>`
		}
		_, err := CompileSchemas(append(alwaysEmbedded(), Source{Name: "t.xsd", Data: []byte(schema)}))
		resolves := true
		if errs, ok := err.(CompileErrors); ok {
			resolves = !slices.ContainsFunc(errs, func(e CompileError) bool { return e.Code == "schema.reference" })
		} else if err != nil {
			t.Fatal(err)
		}
		if want := slices.Contains(builtinTypes, c); resolves != want {
			t.Errorf("xs:%s: resolves %v, in the list %v (%v)", c, resolves, want, err)
		}
	}
}

// TestReferenceDifferential compares the scan of references with the
// library (design 7.2): for generated schemas with missing types, heads,
// items and members, the scan flags exactly the declarations that the
// library compiles open or refuses at runtime.
func TestReferenceDifferential(t *testing.T) {
	type decl struct {
		schema string // a global declaration
		body   string // a message for it
		broken bool   // a reference resolves to nothing
	}
	kinds := []func(present bool, i int) decl{
		func(p bool, i int) decl { // type of an element
			typ := fmt.Sprintf("tns:T%d", i)
			if !p {
				typ = fmt.Sprintf("tns:Missing%d", i)
			}
			return decl{fmt.Sprintf(`<xs:simpleType name="T%d"><xs:restriction base="xs:int"/></xs:simpleType><xs:element name="e%d" type="%s"/>`, i, i, typ),
				fmt.Sprintf(`<t:e%d>1</t:e%d>`, i, i), !p}
		},
		func(p bool, i int) decl { // type of an attribute
			typ := "xs:int"
			if !p {
				typ = fmt.Sprintf("tns:Missing%d", i)
			}
			return decl{fmt.Sprintf(`<xs:element name="e%d"><xs:complexType><xs:attribute name="a" type="%s"/></xs:complexType></xs:element>`, i, typ),
				fmt.Sprintf(`<t:e%d a="1"/>`, i), !p}
		},
		func(p bool, i int) decl { // a substitution group head
			head := fmt.Sprintf(`<xs:element name="h%d" type="xs:int"/>`, i)
			if !p {
				head = ""
			}
			return decl{head + fmt.Sprintf(`<xs:element name="e%d" substitutionGroup="tns:h%d"/>`, i, i), fmt.Sprintf(`<t:e%d>1</t:e%d>`, i, i), !p}
		},
		func(p bool, i int) decl { // an item type
			item := "xs:int"
			if !p {
				item = fmt.Sprintf("tns:Missing%d", i)
			}
			return decl{fmt.Sprintf(`<xs:simpleType name="L%d"><xs:list itemType="%s"/></xs:simpleType><xs:element name="e%d" type="tns:L%d"/>`, i, item, i, i),
				fmt.Sprintf(`<t:e%d>1 2</t:e%d>`, i, i), !p}
		},
		func(p bool, i int) decl { // a member type
			member := "xs:int"
			if !p {
				member = fmt.Sprintf("tns:Missing%d", i)
			}
			return decl{fmt.Sprintf(`<xs:simpleType name="U%d"><xs:union memberTypes="%s"/></xs:simpleType><xs:element name="e%d" type="tns:U%d"/>`, i, member, i, i),
				fmt.Sprintf(`<t:e%d>1</t:e%d>`, i, i), !p}
		},
	}
	for round := range 40 {
		var decls []decl
		var schema strings.Builder
		for i := range 10 {
			d := kinds[(round+i)%len(kinds)]((round*7+i*3)%4 != 0, i)
			decls = append(decls, d)
			schema.WriteString("\n      " + d.schema)
		}
		files := map[string]string{"svc.wsdl": doc(shipment+schema.String(), components)}
		got := findingsOf(t, mapFS(files), "svc.wsdl")
		// What the scan flags, by declaration.
		flagged := map[int]bool{}
		for _, f := range got {
			for i := range decls {
				if strings.Contains(f.Message, fmt.Sprintf("Missing%d\"", i)) || strings.Contains(f.Message, fmt.Sprintf("}h%d\"", i)) {
					flagged[i] = true
				}
			}
		}
		// What the library does with the same schemas: it compiles them,
		// and refuses a valid message for a broken type, or lets anything
		// pass for a member of a missing head.
		l := newLoader(mapFS(files), "svc.wsdl")
		l.walk()
		var sources []Source
		for _, s := range l.schemas {
			sources = append(sources, Source{Name: s.name, Data: s.data, Refs: s.refs})
		}
		s, err := CompileSchemas(append(alwaysEmbedded(), sources...))
		if err != nil {
			t.Fatalf("round %d: the library refuses the schemas: %v", round, err)
		}
		for i, d := range decls {
			valid := check(t, s, envelope(11, "", wrapT(d.body))) == nil
			anything := check(t, s, envelope(11, "", wrapT(strings.Replace(d.body, ">1<", "><anything/>text<", 1)))) == nil
			open := !valid || strings.Contains(d.schema, "substitutionGroup") && anything
			if open != d.broken || flagged[i] != d.broken {
				t.Errorf("round %d, %s: broken %v, the library open %v, the scan flags %v", round, d.schema, d.broken, open, flagged[i])
			}
		}
	}
}

// wrapT declares the prefix t on the first element of a body.
func wrapT(body string) string {
	i := strings.IndexAny(body[1:], " />") + 1
	return body[:i] + ` xmlns:t="urn:t"` + body[i:]
}
