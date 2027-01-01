package wsdl

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// synthetic describes a document for the cost tests (design 3.11,
// 3.12).
type synthetic struct {
	units int // R0's unit: two simple types, a complex type and an element
	ops   int // operations, each on the element of a unit
	files int // 0 puts the schema inline, else it is split into files

	// Extension chains, instead of units: chains of chain types on a base
	// type with baseElements elements and baseAttributes attributes; each
	// further type adds one element and one attribute.
	chains, chain, baseElements, baseAttributes int

	// Wide types, instead of units: complex types with elements elements
	// and attributes attributes each.
	wide, elements, attributes int
}

// schemaBody writes the global components of a document, as a list of chunks
// that each go into one file.
func (s synthetic) schemaBody() []string {
	var chunks []string
	var b strings.Builder
	flush := func(i, n int) {
		if s.files > 0 && (i+1)%max(1, n/s.files) == 0 && len(chunks) < s.files-1 {
			chunks = append(chunks, b.String())
			b.Reset()
		}
	}
	for i := range s.units {
		fmt.Fprintf(&b, `  <xs:simpleType name="Code%d"><xs:restriction base="xs:string"><xs:pattern value="[A-Z]{2}[0-9]{4,8}"/><xs:maxLength value="10"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="Kind%d"><xs:restriction base="xs:string"><xs:enumeration value="alpha"/><xs:enumeration value="beta"/><xs:enumeration value="gamma"/><xs:enumeration value="delta"/></xs:restriction></xs:simpleType>
  <xs:complexType name="Type%d">
    <xs:sequence>
      <xs:element name="code" type="tns:Code%d"/>
      <xs:element name="kind" type="tns:Kind%d" minOccurs="0"/>
      <xs:element name="amount" type="xs:decimal" minOccurs="0"/>
      <xs:element name="created" type="xs:dateTime" minOccurs="0"/>
      <xs:element name="note" type="xs:string" minOccurs="0" maxOccurs="unbounded"/>
      <xs:element name="next" type="tns:Type%d" minOccurs="0"/>
    </xs:sequence>
    <xs:attribute name="id" type="xs:string"/>
    <xs:attribute name="version" type="xs:int"/>
  </xs:complexType>
  <xs:element name="elem%d" type="tns:Type%d"/>
`, i, i, i, i, i, max(0, i-1), i, i)
		flush(i, s.units)
	}
	for c := range s.chains {
		fmt.Fprintf(&b, `  <xs:complexType name="C%d_0"><xs:sequence>`, c)
		for e := range s.baseElements {
			fmt.Fprintf(&b, `<xs:element name="e%d" type="xs:string" minOccurs="0"/>`, e)
		}
		b.WriteString(`</xs:sequence>`)
		for a := range s.baseAttributes {
			fmt.Fprintf(&b, `<xs:attribute name="a%d" type="xs:string"/>`, a)
		}
		b.WriteString("</xs:complexType>\n")
		for k := 1; k < s.chain; k++ {
			fmt.Fprintf(&b, `  <xs:complexType name="C%d_%d"><xs:complexContent><xs:extension base="tns:C%d_%d"><xs:sequence><xs:element name="x%d" type="xs:string" minOccurs="0"/></xs:sequence><xs:attribute name="y%d" type="xs:string"/></xs:extension></xs:complexContent></xs:complexType>
`, c, k, c, k-1, k, k)
		}
		fmt.Fprintf(&b, `  <xs:element name="elem%d" type="tns:C%d_%d"/>
`, c, c, s.chain-1)
		flush(c, s.chains)
	}
	for w := range s.wide {
		fmt.Fprintf(&b, `  <xs:complexType name="W%d"><xs:sequence>`, w)
		for e := range s.elements {
			fmt.Fprintf(&b, `<xs:element name="e%d" type="xs:string" minOccurs="0"/>`, e)
		}
		b.WriteString(`</xs:sequence>`)
		for a := range s.attributes {
			fmt.Fprintf(&b, `<xs:attribute name="a%d" type="xs:string"/>`, a)
		}
		fmt.Fprintf(&b, "</xs:complexType>\n  <xs:element name=\"elem%d\" type=\"tns:W%d\"/>\n", w, w)
		flush(w, s.wide)
	}
	return append(chunks, b.String())
}

// document writes the files of a shape: svc.wsdl, and with files the
// schema files s1.xsd and on, which the inline schema includes.
func (s synthetic) document() map[string]string {
	chunks := s.schemaBody()
	files := map[string]string{}
	var schema strings.Builder
	if s.files == 0 {
		schema.WriteString(chunks[0])
	} else {
		for i, c := range chunks {
			name := fmt.Sprintf("s%d.xsd", i+1)
			fmt.Fprintf(&schema, "  <xs:include schemaLocation=\"%s\"/>\n", name)
			files[name] = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:tns="urn:t" targetNamespace="urn:t" elementFormDefault="qualified">
` + c + "</xs:schema>\n"
		}
	}
	var w strings.Builder
	w.WriteString(`<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:tns="urn:t" targetNamespace="urn:t">
<types>
<xs:schema targetNamespace="urn:t" elementFormDefault="qualified">
`)
	w.WriteString(schema.String())
	w.WriteString("</xs:schema>\n</types>\n")
	for i := range s.ops {
		fmt.Fprintf(&w, "<message name=\"M%d\"><part name=\"body\" element=\"tns:elem%d\"/></message>\n", i, i)
	}
	w.WriteString("<portType name=\"P\">\n")
	for i := range s.ops {
		fmt.Fprintf(&w, "<operation name=\"op%d\"><input message=\"tns:M%d\"/><output message=\"tns:M%d\"/></operation>\n", i, i, i)
	}
	w.WriteString("</portType>\n<binding name=\"B\" type=\"tns:P\"><soap:binding transport=\"http://schemas.xmlsoap.org/soap/http\"/>\n")
	for i := range s.ops {
		fmt.Fprintf(&w, "<operation name=\"op%d\"><soap:operation soapAction=\"urn:op%d\"/><input><soap:body use=\"literal\"/></input><output><soap:body use=\"literal\"/></output></operation>\n", i, i)
	}
	w.WriteString("</binding>\n</definitions>\n")
	files["svc.wsdl"] = w.String()
	return files
}

// size is the bytes of all files of a document.
func size(files map[string]string) int {
	n := 0
	for _, f := range files {
		n += len(f)
	}
	return n
}

// The R0 shape at 5 MB: about 1,070 bytes per unit.
var r0 = synthetic{units: 4900, ops: 500}

// TestLoadTime gates criterion 16 for R0's shape at 5 MB, inline and in 20
// files, and logs time and Bytes for extension chains of 3 and of 20
// (design 3.12).
func TestLoadTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	in20 := r0
	in20.files = 20
	tests := []struct {
		name  string
		shape synthetic
		gate  bool
	}{
		{"R0 inline", r0, true},
		{"R0 in 20 files", in20, true},
		// J2's shapes at about 5.3 MB.
		{"chains of 3", synthetic{chains: 4000, chain: 3, baseElements: 10, baseAttributes: 3, ops: 500}, false},
		{"chains of 20", synthetic{chains: 450, chain: 20, baseElements: 100, baseAttributes: 30, ops: 450}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := tt.shape.document()
			var d *Document
			var err error
			took := timed(func() { d, err = Load(mapFS(files), "svc.wsdl") })
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%.2f MB in %d files: %v, Bytes %.0f MB", float64(size(files))/1e6, len(files), took, float64(d.Bytes())/1e6)
			if tt.gate && size(files) < 5e6 {
				t.Errorf("only %d bytes", size(files))
			}
			// Criterion 16 states its 2 s for a CI runner, so the bar does not
			// count the speed of the machine (bar).
			if tt.gate && took.lower() > 2*time.Second {
				t.Errorf("took %v, bar 2s on any machine (criterion 16)", took)
			}
		})
	}
}

// TestBytesCalibrated compares Bytes with the heap that a loaded document
// keeps (design 3.11): the five shapes of the design and seven more, nested
// counts among them, each within [0.67, 1.5], and documentation, which the
// library drops, within [0.67, 2.5]. The heap is that of the whole *Document after runtime.GC().
// The files stay alive across the measure, and their copy in the MapFS is
// garbage by its end.
func TestBytesCalibrated(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures the heap")
	}
	// The first load scans the embedded schemas once for the process.
	if _, err := Load(mapFS(map[string]string{"svc.wsdl": doc(shipment, components)}), "svc.wsdl"); err != nil {
		t.Fatal(err)
	}
	var lists, docs, groups strings.Builder
	for i := range 300 {
		fmt.Fprintf(&lists, `<xs:simpleType name="L%d"><xs:restriction base="xs:string">`, i)
		for v := range 200 {
			fmt.Fprintf(&lists, `<xs:enumeration value="V%03d"/>`, v)
		}
		fmt.Fprintf(&lists, "</xs:restriction></xs:simpleType><xs:element name=\"elem%d\" type=\"tns:L%d\"/>\n", i, i)
	}
	for i := range 2000 {
		fmt.Fprintf(&docs, `<xs:complexType name="D%d"><xs:annotation><xs:documentation>%s</xs:documentation></xs:annotation><xs:sequence>`, i, strings.Repeat("Dieses Element beschreibt die Daten des Vertrags. ", 8))
		for e := range 5 {
			fmt.Fprintf(&docs, `<xs:element name="e%d" type="xs:string"><xs:annotation><xs:documentation>Feld %d des Typs.</xs:documentation></xs:annotation></xs:element>`, e, e)
		}
		fmt.Fprintf(&docs, "</xs:sequence></xs:complexType><xs:element name=\"elem%d\" type=\"tns:D%d\"/>\n", i, i)
	}
	groups.WriteString(`<xs:attributeGroup name="AG">`)
	for a := range 40 {
		fmt.Fprintf(&groups, `<xs:attribute name="g%d" type="xs:string"/>`, a)
	}
	groups.WriteString(`</xs:attributeGroup><xs:group name="G"><xs:sequence>`)
	for e := range 40 {
		fmt.Fprintf(&groups, `<xs:element name="h%d" type="xs:string" minOccurs="0"/>`, e)
	}
	groups.WriteString("</xs:sequence></xs:group>\n")
	for i := range 1000 {
		fmt.Fprintf(&groups, "<xs:complexType name=\"R%d\"><xs:sequence><xs:group ref=\"tns:G\"/></xs:sequence><xs:attributeGroup ref=\"tns:AG\"/></xs:complexType><xs:element name=\"elem%d\" type=\"tns:R%d\"/>\n", i, i, i)
	}
	tests := []struct {
		name  string
		files map[string]string
		upper float64
	}{
		{"flat", synthetic{units: 1000, ops: 200}.document(), 1.5},
		{"many attributes", synthetic{wide: 300, attributes: 60, elements: 2, ops: 200}.document(), 1.5},
		{"many elements", synthetic{wide: 300, elements: 60, ops: 200}.document(), 1.5},
		{"chains", synthetic{chains: 250, chain: 20, baseElements: 100, baseAttributes: 30, ops: 200}.document(), 1.5},
		{"many files", synthetic{units: 1000, ops: 200, files: 200}.document(), 1.5},
		{"chains of 3", synthetic{chains: 2000, chain: 3, baseElements: 10, baseAttributes: 3, ops: 500}.document(), 1.5},
		{"attribute chains", synthetic{chains: 200, chain: 10, baseAttributes: 50, ops: 200}.document(), 1.5},
		{"many operations", synthetic{wide: 3000, elements: 1, ops: 3000}.document(), 1.5},
		{"code lists", synthetic{ops: 200}.with(lists.String()), 1.5},
		{"groups", synthetic{ops: 200}.with(groups.String()), 1.5},
		{"documentation", synthetic{ops: 200}.with(docs.String()), 2.5},
		{"expanded nested counts", nestedCounts(100, expandedCounts), 1.5},
		{"nested counts below a group", nestedCounts(50, deepCounts), 1.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			d, err := Load(mapFS(tt.files), "svc.wsdl")
			if err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			kept := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			runtime.KeepAlive(d)
			ratio := float64(d.Bytes()) / float64(kept)
			t.Logf("%.2f MB: kept %.1f MB, Bytes %.1f MB, ratio %.2f", float64(size(tt.files))/1e6, float64(kept)/1e6, float64(d.Bytes())/1e6, ratio)
			if ratio < 0.67 || ratio > tt.upper {
				t.Errorf("Bytes is %.2f times the heap kept", ratio)
			}
		})
	}
}

// with writes a document whose inline schema holds body and the elements
// elem0 and on that the operations name.
func (s synthetic) with(body string) map[string]string {
	files := s.document()
	files["svc.wsdl"] = strings.Replace(files["svc.wsdl"], "elementFormDefault=\"qualified\">\n", "elementFormDefault=\"qualified\">\n"+body, 1)
	return files
}

// substitutionGroup is the shape of the audit of milestone 4: an abstract
// head with members, and as many types that each refer to the head. The
// library expands each reference into every member.
func substitutionGroup(members, types int) map[string]string {
	var b strings.Builder
	b.WriteString(`<xs:element name="H" abstract="true" type="xs:string"/>` + "\n")
	for i := range members {
		fmt.Fprintf(&b, `<xs:element name="m%d" substitutionGroup="tns:H" type="xs:string"/>`+"\n", i)
	}
	for i := range types {
		fmt.Fprintf(&b, `<xs:complexType name="T%d"><xs:sequence><xs:element ref="tns:H" maxOccurs="unbounded"/></xs:sequence></xs:complexType><xs:element name="elem%d" type="tns:T%d"/>`+"\n", i, i, i)
	}
	return synthetic{ops: min(types, 200)}.with(b.String())
}

// nestedCounts is a document of types whose content model is model.
func nestedCounts(types int, model string) map[string]string {
	var b strings.Builder
	for i := range types {
		fmt.Fprintf(&b, `<xs:complexType name="N%d">%s</xs:complexType><xs:element name="elem%d" type="tns:N%d"/>`+"\n", i, model, i, i)
	}
	return synthetic{ops: min(types, 200)}.with(b.String())
}

// The content models of nestedCounts. The library folds the first into one
// repeat of an element, 0 to 500,000 times, and expands the others into
// about 13,500 units: the element in the second holds a minimum of 1, and
// the one in the third sits below a group with two particles.
const (
	foldedCounts   = `<xs:sequence minOccurs="0" maxOccurs="100"><xs:choice minOccurs="0" maxOccurs="100"><xs:element name="e" type="xs:string" minOccurs="0" maxOccurs="50"/></xs:choice></xs:sequence>`
	expandedCounts = `<xs:sequence minOccurs="0" maxOccurs="30"><xs:choice minOccurs="0" maxOccurs="30"><xs:element name="e" type="xs:string" minOccurs="1" maxOccurs="15"/></xs:choice></xs:sequence>`
	deepCounts     = `<xs:sequence><xs:sequence minOccurs="0" maxOccurs="30"><xs:element name="y" type="xs:string"/><xs:choice minOccurs="0" maxOccurs="30"><xs:element name="e" type="xs:string" minOccurs="0" maxOccurs="15"/></xs:choice></xs:sequence><xs:element name="z" type="xs:string"/></xs:sequence>`
)

// TestExpandedUnits checks what the scan counts of the content models that
// the library expands (design 3.11): the product units of leaves under two
// or more counted repeats, as far as the library does not fold them, and
// the members of substitution groups at each reference to their head.
func TestExpandedUnits(t *testing.T) {
	const group = `<xs:group name="G"><xs:sequence><xs:element name="g" type="xs:string" maxOccurs="20"/></xs:sequence></xs:group>`
	const heads = `<xs:element name="H" abstract="true" type="xs:string"/>
      <xs:element name="m1" substitutionGroup="tns:H" type="xs:string"/>
      <xs:element name="m2" substitutionGroup="tns:m1" type="xs:string"/>
      <xs:element name="m3" substitutionGroup="tns:H" type="xs:string"/>`
	tests := []struct {
		name                  string
		schema                string
		expanded, substitutes float64
	}{
		{"folded", `<xs:complexType name="T">` + foldedCounts + `</xs:complexType>`, 0, 0},
		{"expanded", `<xs:complexType name="T">` + expandedCounts + `</xs:complexType>`, 13500, 0},
		{"below a group of two", `<xs:complexType name="T">` + deepCounts + `</xs:complexType>`, 13500, 0},
		{"an element with a minimum", `<xs:complexType name="T"><xs:sequence minOccurs="0" maxOccurs="100"><xs:element name="e" type="xs:string" minOccurs="1" maxOccurs="100"/></xs:sequence></xs:complexType>`, 10000, 0},
		{"a minimum without a maximum", `<xs:complexType name="T"><xs:sequence minOccurs="0" maxOccurs="100"><xs:element name="e" type="xs:string" minOccurs="3" maxOccurs="unbounded"/></xs:sequence></xs:complexType>`, 300, 0},
		{"compiled directly", `<xs:complexType name="T"><xs:sequence><xs:element name="a" type="xs:string" maxOccurs="10"/><xs:element name="b" type="xs:string" maxOccurs="5"/></xs:sequence></xs:complexType>`, 0, 0},
		{"a repeated choice of counted elements", `<xs:complexType name="T"><xs:choice maxOccurs="10"><xs:element name="a" type="xs:string" maxOccurs="4"/><xs:element name="b" type="xs:string"/></xs:choice></xs:complexType>`, 40, 0},
		{"a group under a repeat", group + `<xs:complexType name="T"><xs:sequence minOccurs="0" maxOccurs="10"><xs:group ref="tns:G"/><xs:element name="z" type="xs:string"/></xs:sequence></xs:complexType>`, 200, 0},
		{"a repeated group under a repeat", group + `<xs:complexType name="T"><xs:sequence minOccurs="0" maxOccurs="10"><xs:group ref="tns:G" maxOccurs="3"/><xs:element name="z" type="xs:string"/></xs:sequence></xs:complexType>`, 600, 0},
		{"a group of plain elements under two repeats", `<xs:group name="P"><xs:sequence><xs:element name="a" type="xs:string"/><xs:element name="b" type="xs:string"/></xs:sequence></xs:group>
      <xs:complexType name="T"><xs:sequence minOccurs="0" maxOccurs="10"><xs:group ref="tns:P" maxOccurs="3"/><xs:element name="z" type="xs:string"/></xs:sequence></xs:complexType>`, 60, 0},
		// The library lifts both into one repeat of the element.
		{"a fixed count around a counted element", `<xs:complexType name="T"><xs:sequence minOccurs="100" maxOccurs="100"><xs:element name="e" type="xs:string" maxOccurs="1000"/></xs:sequence></xs:complexType>`, 0, 0},
		{"a repeated group around an unbounded element with a minimum", `<xs:complexType name="T"><xs:sequence minOccurs="2" maxOccurs="10"><xs:element name="e" type="xs:string" minOccurs="3" maxOccurs="unbounded"/></xs:sequence></xs:complexType>`, 0, 0},
		{"an extension", `<xs:complexType name="B">` + expandedCounts + `</xs:complexType>
      <xs:complexType name="D"><xs:complexContent><xs:extension base="tns:B"><xs:sequence><xs:element name="x" type="xs:string"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>`, 27000, 0},
		{"a restriction", `<xs:complexType name="B">` + expandedCounts + `</xs:complexType>
      <xs:complexType name="D"><xs:complexContent><xs:restriction base="tns:B"><xs:sequence><xs:element name="e" type="xs:string" maxOccurs="2"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>`, 13500, 0},
		{"substitution groups", heads + `
      <xs:group name="R"><xs:sequence><xs:element ref="tns:m1"/></xs:sequence></xs:group>
      <xs:complexType name="T"><xs:sequence><xs:element ref="tns:H"/><xs:element ref="tns:H" maxOccurs="unbounded"/><xs:group ref="tns:R"/></xs:sequence></xs:complexType>
      <xs:complexType name="U"><xs:choice><xs:group ref="tns:R"/><xs:element ref="tns:m3"/></xs:choice></xs:complexType>`, 0, 3 + 3 + 1 + 1},
		{"substitution groups that an extension inherits", heads + `
      <xs:complexType name="B"><xs:sequence><xs:element ref="tns:H" maxOccurs="unbounded"/></xs:sequence></xs:complexType>
      <xs:complexType name="D"><xs:complexContent><xs:extension base="tns:B"><xs:sequence><xs:element name="x" type="xs:string"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>`, 0, 3 + 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLoader(mapFS(map[string]string{"svc.wsdl": doc(tt.schema+"\n"+shipment, components)}), "svc.wsdl")
			l.walk()
			got := l.newSchemaIndex(nil).shapeTotals()
			if got.expanded != tt.expanded || got.substitutes != tt.substitutes {
				t.Errorf("expanded %v, substitutes %v; want %v, %v", got.expanded, got.substitutes, tt.expanded, tt.substitutes)
			}
		})
	}
}

// TestMemoryGate checks the estimate of the peak of a load (decided,
// Andreas, 2026-12-28): 500 extension chains of 20 load. 1,000 are refused
// before the compile, and 2,000 already by the bytes of their schema, so the
// walk stops. Both at line 1 of the WSDL file, in milliseconds. So are
// substitution groups of 6,000 and 8,000 members that as many types refer
// to, and 400 types of nested counts, which the library expands beyond the
// limit (tested, 2026-12-28: without the gate, peaks of 544 MB and more,
// and 353 MB).
func TestMemoryGate(t *testing.T) {
	if testing.Short() {
		t.Skip("loads 40 MB")
	}
	chains := func(n int) synthetic {
		return synthetic{chains: n, chain: 20, baseElements: 100, baseAttributes: 30, ops: min(n, 500)}
	}
	l := newLoader(mapFS(chains(500).document()), "svc.wsdl")
	l.walk()
	if d := l.load(); d == nil {
		t.Fatalf("500 chains of 20 do not load: %v", sortFindings(l.findings))
	}
	if l.peak < maxLoadPeak*3/4 || l.peak > maxLoadPeak {
		t.Errorf("500 chains of 20: estimate %d MiB, want between 192 and 256", l.peak>>20)
	}
	for _, n := range []int{1000, 2000} {
		files := chains(n).document()
		var l *loader
		took := timed(func() {
			l = newLoader(mapFS(files), "svc.wsdl")
			l.walk()
			if l.load() != nil {
				t.Fatalf("%d chains of 20 load", n)
			}
		})
		if n == 2000 != l.stopped {
			t.Errorf("%d chains of 20: the walk stopped is %v", n, l.stopped)
		}
		match(t, files, sortFindings(l.findings), []at{{unsupported, "svc.wsdl", "", 1, "the schemas need more memory than the validator has: loading them takes an estimated "}})
		t.Logf("%d chains of 20 refused in %v", n, took)
		// The finding proves the refusal. The bound shows that it comes before
		// the compile; it is loose because a busy machine once took over 1 s.
		if b := bar(3 * time.Second); !raceEnabled && took.over(b) {
			t.Errorf("%d chains of 20: the refusal took %v, %v", n, took, b)
		}
	}
	for name, files := range map[string]map[string]string{
		"a substitution group of 6,000": substitutionGroup(6000, 6000),
		"a substitution group of 8,000": substitutionGroup(8000, 8000),
		"400 types of nested counts":    nestedCounts(400, expandedCounts),
	} {
		var l *loader
		took := timed(func() {
			l = newLoader(mapFS(files), "svc.wsdl")
			l.walk()
			if l.load() != nil {
				t.Fatalf("%s loads", name)
			}
		})
		match(t, files, sortFindings(l.findings), []at{{unsupported, "svc.wsdl", "", 1, "the schemas need more memory than the validator has: loading them takes an estimated "}})
		t.Logf("%s refused in %v, estimate %d MiB", name, took, l.peak>>20)
		if b := bar(3 * time.Second); !raceEnabled && took.over(b) {
			t.Errorf("%s: the refusal took %v, %v", name, took, b)
		}
	}
}

// TestPeakCalibrated compares the estimate of the peak of a load with the
// live heap at its peak, sampled while it runs with GOGC=10, as under the
// soft memory limit (design 3.11). The shapes are smaller than those of the
// table at peakPerSourceByte, so that the test takes a few seconds.
func TestPeakCalibrated(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures the heap")
	}
	if _, err := Load(mapFS(map[string]string{"svc.wsdl": doc(shipment, components)}), "svc.wsdl"); err != nil {
		t.Fatal(err)
	}
	var docs strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&docs, `<xs:complexType name="D%d"><xs:annotation><xs:documentation>%s</xs:documentation></xs:annotation><xs:sequence>`, i, strings.Repeat("Dieses Element beschreibt die Daten des Vertrags. ", 8))
		for e := range 5 {
			fmt.Fprintf(&docs, `<xs:element name="e%d" type="xs:string"><xs:annotation><xs:documentation>Feld %d des Typs.</xs:documentation></xs:annotation></xs:element>`, e, e)
		}
		fmt.Fprintf(&docs, "</xs:sequence></xs:complexType><xs:element name=\"elem%d\" type=\"tns:D%d\"/>\n", i, i)
	}
	tests := []struct {
		name  string
		files map[string]string
	}{
		{"flat", synthetic{units: 1000, ops: 200}.document()},
		{"chains of 20", synthetic{chains: 250, chain: 20, baseElements: 100, baseAttributes: 30, ops: 250}.document()},
		{"chains of 3", synthetic{chains: 2000, chain: 3, baseElements: 10, baseAttributes: 3, ops: 500}.document()},
		{"many elements", synthetic{wide: 300, elements: 60, ops: 300}.document()},
		{"empty types", synthetic{wide: 5000, ops: 500}.document()},
		{"attribute chains", synthetic{chains: 200, chain: 10, baseAttributes: 50, ops: 200}.document()},
		{"many operations", manyOperations(10000, true)},
		{"documentation", synthetic{ops: 200}.with(docs.String())},
		{"a substitution group of 2,000", substitutionGroup(2000, 2000)},
		{"a substitution group of 4,000", substitutionGroup(4000, 4000)},
		// 3,000 types, so that the peak is not below a few MB: at 1 MB the
		// noise of the samples and the collector moved the ratio from 0.59
		// to 1.40 with two CPUs (tested, 2026-12-28).
		{"folded nested counts", nestedCounts(3000, foldedCounts)},
		{"expanded nested counts", nestedCounts(100, expandedCounts)},
		{"nested counts below a group", nestedCounts(50, deepCounts)},
	}
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A busy machine leaves garbage in the peak, because the
			// collector lags behind: under a load of 25 to 33 on 10 cores,
			// "many operations" measured 0.69 to 0.82 and fell below the
			// band in 2 of 14 runs; alone it measured 0.78 to 0.83 (tested,
			// 2027-01-01). Garbage only raises the peak, so a ratio below
			// the band is measured again, up to five times, and the lowest
			// peak counts. A pause of a second keeps a run out of the burst
			// that slowed the one before. An estimate that misses a term
			// stays below the band in every run: without the term for
			// attributes, "attribute chains" measured 0.65 alone (tested,
			// 2027-01-01). The heap that the collector marks live holds no
			// garbage, but under load it misses short peaks and would hide
			// such an estimate.
			var estimate, peak int64
			runs := 0
			for runs < 5 {
				if runs > 0 {
					time.Sleep(time.Second)
				}
				runs++
				l := newLoader(mapFS(tt.files), "svc.wsdl")
				p := livePeak(func() {
					l.walk()
					if l.load() == nil {
						t.Fatal(sortFindings(l.findings))
					}
				})
				if peak == 0 || p < peak {
					peak = p
				}
				estimate = l.peak
				if float64(estimate)/float64(peak) >= 0.7 {
					break
				}
			}
			ratio := float64(estimate) / float64(peak)
			t.Logf("%.2f MB: peak %.1f MB, estimate %.1f MB, ratio %.2f, runs %d", float64(size(tt.files))/1e6, float64(peak)/1e6, float64(estimate)/1e6, ratio, runs)
			if ratio < 0.7 || ratio > 1.5 {
				t.Errorf("the estimate is %.2f times the peak", ratio)
			}
		})
	}
}

// livePeak runs f and returns the most heap its objects took above what
// they took before, sampled every 100 µs.
func livePeak(f func()) int64 {
	runtime.GC()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	base := sample[0].Value.Uint64()
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			metrics.Read(s)
			if v := s[0].Value.Uint64(); v > peak.Load() {
				peak.Store(v)
			}
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Microsecond):
			}
		}
	}()
	f()
	close(stop)
	<-done
	return int64(peak.Load()) - int64(base)
}
