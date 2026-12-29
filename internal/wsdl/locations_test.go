package wsdl

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// rootFS writes files to a temporary directory and returns it through
// os.Root, the file system of gwr validate.
func rootFS(t *testing.T, files map[string]string) fs.FS {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root.FS()
}

// fileSystems are the two file systems a package test can use. extproc's
// restricted one is reached through the service tests.
var fileSystems = []struct {
	name string
	make func(t *testing.T, files map[string]string) fs.FS
}{
	{"MapFS", func(_ *testing.T, files map[string]string) fs.FS { return mapFS(files) }},
	{"os.Root", rootFS},
}

// TestLocationsOutOfTheDirectory checks every way out of the directory of
// the document (acceptance criterion 23, WSDL part; design 3.4 and U5).
// Nothing outside it is read: the files a location could reach exist next
// to it.
func TestLocationsOutOfTheDirectory(t *testing.T) {
	tests := []struct{ location, refusal string }{
		{"../outside.xsd", "leaves the directory of the document"},
		{"sub/../../outside.xsd", "leaves the directory of the document"},
		{"/outside.xsd", "is an absolute path"},
		{"///outside.xsd", "is an absolute path"},
		{`\outside.xsd`, "holds a backslash"},
		{`sub\a.xsd`, "holds a backslash"},
		{`C:\outside.xsd`, "holds a backslash"},
		{"c:/outside.xsd", "has a scheme"},
		{"file:///outside.xsd", "has a scheme"},
		{"file:outside.xsd", "has a scheme"},
		{"http://example.com/a.xsd", "has a scheme"},
		{"https://example.com/a.xsd", "has a scheme"},
		{"urn:x:a.xsd", "has a scheme"},
		{"//example.com/a.xsd", "names a host"},
		{"//user@example.com/a.xsd", "names a host"},
		{"a.xsd?v=1", "has a query"},
		{"a.xsd?", "has a query"},
		{"a.xsd#part", "has a fragment"},
		{"a.xsd#", "has a fragment"},
		{"%2e%2e/outside.xsd", "leaves the directory of the document"},
		{"a%00.xsd", "is no valid URI reference"},
		{"a%zz.xsd", "is no valid URI reference"},
		{"a%23b.xsd", refusalReserved},
		{"gwr%3Aenvelope11.xsd", refusalReserved},
		{"sub%5Ca.xsd", "holds a backslash"},
		{"x%5C..%5Coutside.xsd", "holds a backslash"},
	}
	for _, sys := range fileSystems {
		t.Run(sys.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.location, func(t *testing.T) {
					files := map[string]string{
						"svc.wsdl":             including(tt.location),
						"a.xsd":                xsdFile("urn:t", ""),
						"sub/a.xsd":            xsdFile("urn:t", ""),
						"a#b.xsd":              xsdFile("urn:t", ""),
						"gwr:envelope11.xsd":   xsdFile("urn:t", ""),
						"a.xsd#part":           xsdFile("urn:t", ""),
						"outside.xsd":          xsdFile("urn:t", ""),
						"example.com/a.xsd":    xsdFile("urn:t", ""),
						"c:/outside.xsd":       xsdFile("urn:t", ""),
						`sub\a.xsd`:            xsdFile("urn:t", ""),
						"file:/outside.xsd":    xsdFile("urn:t", ""),
						"a.xsd?v=1":            xsdFile("urn:t", ""),
						"urn:x:a.xsd":          xsdFile("urn:t", ""),
						"file:outside.xsd":     xsdFile("urn:t", ""),
						"..outside.xsd":        xsdFile("urn:t", ""),
						"user@example.com.xsd": xsdFile("urn:t", ""),
					}
					got := findingsOf(t, sys.make(t, files), "svc.wsdl")
					match(t, files, got, []at{{unsupported, "svc.wsdl", "<xs:include", 0,
						fmt.Sprintf("the xs:include location %q %s", tt.location, tt.refusal)}})
				})
			}
			t.Run("case", func(t *testing.T) {
				files := map[string]string{"svc.wsdl": including("A.xsd"), "a.xsd": xsdFile("urn:t", "")}
				match(t, files, findingsOf(t, sys.make(t, files), "svc.wsdl"),
					[]at{{invalid, "svc.wsdl", "<xs:include", 0, `the xs:include location "A.xsd" differs in case from the file "a.xsd"`}})
			})
			// A location that names the directory of the document itself is
			// no file there, not a way out.
			t.Run("the directory itself", func(t *testing.T) {
				for _, loc := range []string{"./", ".", "sub/.."} {
					files := map[string]string{"svc.wsdl": including(loc), "sub/a.xsd": xsdFile("urn:t", "")}
					match(t, files, findingsOf(t, sys.make(t, files), "svc.wsdl"),
						[]at{{invalid, "svc.wsdl", "<xs:include", 0, fmt.Sprintf(`the xs:include location %q names the directory of the document, which is not a regular file`, loc)}})
				}
			})
			t.Run("up and inside", func(t *testing.T) {
				files := map[string]string{
					"wsdl/svc.wsdl": including("../xsd/a.xsd", "../wsdl/../xsd/b.xsd", "./c.xsd"),
					"xsd/a.xsd":     xsdFile("urn:t", ""),
					"xsd/b.xsd":     xsdFile("urn:t", ""),
					"wsdl/c.xsd":    xsdFile("urn:t", ""),
				}
				match(t, files, findingsOf(t, sys.make(t, files), "wsdl/svc.wsdl"), nil)
			})
		})
	}
}

// TestHints checks what the walk does with a location it cannot use: an
// import of a namespace that a schema of the document holds takes the
// namespace from there, and every other one is a finding (Q5 (a)).
func TestHints(t *testing.T) {
	imports := func(namespace, location string) string {
		return doc(shipment+fmt.Sprintf("\n      <xs:import namespace=\"%s\" schemaLocation=\"%s\"/>", xmlText(namespace), xmlText(location)), components)
	}
	tests := []struct {
		name  string
		files map[string]string
		want  []at
		refs  map[string]string // of svc.wsdl#1
	}{
		{"a URL of a namespace held inline", map[string]string{
			"svc.wsdl": strings.Replace(imports("urn:u", "http://example.com/u.xsd"), "  </types>",
				"    <xs:schema targetNamespace=\"urn:u\"/>\n  </types>", 1),
		}, nil, map[string]string{"http://example.com/u.xsd": ByNamespace}},
		{"no file for a namespace held by a file", map[string]string{
			"svc.wsdl":  strings.Replace(imports("urn:u", "u.xsd"), "<xs:import", `<xs:include schemaLocation="other.xsd"/><xs:import`, 1),
			"other.xsd": xsdFile("urn:t", `<xs:import namespace="urn:u" schemaLocation="xsd/u.xsd"/>`),
			"xsd/u.xsd": xsdFile("urn:u", ""),
		}, nil, map[string]string{"other.xsd": "other.xsd", "u.xsd": ByNamespace}},
		{"a URL of a namespace held by nothing", map[string]string{
			"svc.wsdl": imports("urn:u", "http://example.com/u.xsd"),
		}, []at{{unsupported, "svc.wsdl", "<xs:import", 0, `the xs:import location "http://example.com/u.xsd" has a scheme: copy the schema next to the WSDL and refer to it with a relative location`}}, nil},
		{"no file for a namespace held by nothing", map[string]string{
			"svc.wsdl": imports("urn:u", "u.xsd"),
		}, []at{{invalid, "svc.wsdl", "<xs:import", 0, `the xs:import location "u.xsd" names no file, and no schema of the document holds the namespace "urn:u"`}}, nil},
		{"case for a namespace held by nothing", map[string]string{
			"svc.wsdl": imports("urn:u", "U.xsd"), "u.xsd": xsdFile("urn:u", ""),
		}, []at{{invalid, "svc.wsdl", "<xs:import", 0, `differs in case from the file "u.xsd", and no schema of the document holds the namespace "urn:u"`}}, nil},
		{"the XML namespace", map[string]string{
			"svc.wsdl": imports(nsXML, "http://www.w3.org/2001/xml.xsd"),
		}, []at{{unsupported, "svc.wsdl", "<xs:import", 0, "has a scheme: copy xml.xsd next to the WSDL and refer to it with a relative location"}}, nil},
		{"a copy of xml.xsd", map[string]string{
			"svc.wsdl": imports(nsXML, "xml.xsd"), "xml.xsd": xsdFile(nsXML, ""),
		}, nil, map[string]string{"xml.xsd": "xml.xsd"}},
		{"an include is no hint", map[string]string{
			"svc.wsdl": strings.Replace(including("http://example.com/t.xsd"), "  </types>", "    <xs:schema targetNamespace=\"urn:t\"/>\n  </types>", 1),
		}, []at{{unsupported, "svc.wsdl", "<xs:include", 0, "has a scheme"}}, nil},
		// A schema without a namespace holds "", the namespace an include
		// has in its reference: it must not count.
		{"an include is no hint, beside a schema without a namespace", map[string]string{
			"svc.wsdl": strings.Replace(including("http://example.com/t.xsd"), "  </types>", "    <xs:schema/>\n  </types>", 1),
		}, []at{{unsupported, "svc.wsdl", "<xs:include", 0, "has a scheme"}}, nil},
		{"a missing include is no hint, beside a schema without a namespace", map[string]string{
			"svc.wsdl": strings.Replace(including("t.xsd"), "  </types>", "    <xs:schema/>\n  </types>", 1),
		}, []at{{invalid, "svc.wsdl", "<xs:include", 0, `the xs:include location "t.xsd" names no file`}}, nil},
		{"a wsdl:import is no hint", map[string]string{
			"svc.wsdl": doc(shipment, "  <import namespace=\"urn:t\" location=\"http://example.com/more.wsdl\"/>\n"+components),
		}, []at{{unsupported, "svc.wsdl", "<import ", 0, "has a scheme: copy the file next to the WSDL and refer to it with a relative location"}}, nil},
		{"a link is no hint", map[string]string{
			"svc.wsdl": strings.Replace(imports("urn:u", "link.xsd"), "  </types>", "    <xs:schema targetNamespace=\"urn:u\"/>\n  </types>", 1),
		}, []at{{invalid, "svc.wsdl", "<xs:import", 0, "names a symbolic link, which is not a regular file"}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := mapFS(tt.files)
			fsys["link.xsd"] = &fstest.MapFile{Data: []byte("u.xsd"), Mode: fs.ModeSymlink}
			l := newLoader(fsys, "svc.wsdl")
			l.walk()
			if l.failure != nil {
				t.Fatal(l.failure)
			}
			match(t, tt.files, sortFindings(l.findings), tt.want)
			if tt.refs != nil {
				if got := sourceNamed(t, l, "svc.wsdl#1").refs; !maps.Equal(got, tt.refs) {
					t.Errorf("refs: got %v, want %v", got, tt.refs)
				}
			}
		})
	}
}

func sourceNamed(t *testing.T, l *loader, name string) *schemaDoc {
	t.Helper()
	i := slices.IndexFunc(l.schemas, func(s *schemaDoc) bool { return s.name == name })
	if i < 0 {
		t.Fatalf("no source %s", name)
	}
	return l.schemas[i]
}

// TestWellKnownLocations checks that an import of a namespace the validator
// embeds maps to its schema, whatever the location, and reads nothing (design
// 3.4 step 2 and 3, 3.5; SEC V5).
func TestWellKnownLocations(t *testing.T) {
	type mapped struct{ namespace, location, name string }
	var cases []mapped
	for _, w := range wellKnownSchemas {
		if w.namespace == nsXSD {
			continue
		}
		for _, loc := range w.locations {
			cases = append(cases, mapped{w.namespace, loc, w.name})
		}
		cases = append(cases, mapped{w.namespace, "copies/" + strings.TrimPrefix(w.name, "gwr:"), w.name})
	}
	cases = append(cases,
		mapped{nsXSD, "http://www.w3.org/2001/XMLSchema.xsd", ByNamespace},
		mapped{nsXSD, "XMLSchema.xsd", ByNamespace},
		mapped{nsXSD, "../../outside.xsd", ByNamespace})
	var b strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&b, "      <xs:import namespace=\"%s\" schemaLocation=\"%s\"/>\n", xmlText(c.namespace), xmlText(c.location))
	}
	b.WriteString("      <xs:import namespace=\"http://schemas.xmlsoap.org/soap/envelope/\"/>\n")
	files := map[string]string{"svc.wsdl": doc(b.String()+shipment, components)}
	fsys := &recordingFS{fs: mapFS(files)}
	l := newLoader(fsys, "svc.wsdl")
	l.walk()
	if l.failure != nil {
		t.Fatal(l.failure)
	}
	match(t, files, sortFindings(l.findings), nil)
	refs := sourceNamed(t, l, "svc.wsdl#1").refs
	for _, c := range cases {
		if refs[c.location] != c.name {
			t.Errorf("%s: got %q, want %q", c.location, refs[c.location], c.name)
		}
	}
	if len(refs) != len(cases) {
		t.Errorf("refs hold %d locations, want %d", len(refs), len(cases))
	}
	if got := fsys.opened(); !slices.Equal(got, []string{"svc.wsdl"}) {
		t.Errorf("read %v, want only svc.wsdl", got)
	}
	for _, ns := range []string{nsEnvelope11, nsEnvelope12, nsXMLMime, nsXMLDSig, nsExcC14N, nsXMLEnc} {
		if !l.imported[ns] {
			t.Errorf("%s is not recorded as imported", ns)
		}
	}
	if l.imported[nsXSD] {
		t.Error("an import of the XSD namespace is recorded; the stub joins only on a reference (K3)")
	}
	var replaced []string
	for _, r := range l.replaced {
		replaced = append(replaced, r.location)
	}
	if want := []string{"copies/envelope11.xsd", "copies/envelope12.xsd", "copies/xmlmime.xsd", "copies/xmldsig-core-schema.xsd", "copies/exc-c14n.xsd", "copies/xenc-schema.xsd"}; !slices.Equal(replaced, want) {
		t.Errorf("replaced: got %v, want %v", replaced, want)
	}
}

// TestRefs checks the map from locations to sources that the resolver of
// the compile uses: relative to the file, white space collapsed as the
// library passes it.
func TestRefs(t *testing.T) {
	files := map[string]string{
		"wsdl/svc.wsdl": doc(`      <xs:include schemaLocation="../xsd/a.xsd"/>
      <xs:import namespace="urn:b" schemaLocation="  ../xsd/sub/
         b c.xsd "/>
      <xs:import namespace="urn:c"/>
`+shipment, components),
		"xsd/a.xsd":        xsdFile("urn:t", `<xs:include schemaLocation="sub/../a2.xsd"/><xs:redefine schemaLocation="a3.xsd"/>`),
		"xsd/a2.xsd":       xsdFile("urn:t", ""),
		"xsd/a3.xsd":       xsdFile("urn:t", ""),
		"xsd/sub/ b c.xsd": xsdFile("urn:b", `<xs:import namespace="urn:t" schemaLocation="../a.xsd"/>`),
	}
	l := newLoader(mapFS(files), "wsdl/svc.wsdl")
	l.walk()
	match(t, files, sortFindings(l.findings), nil)
	want := map[string]map[string]string{
		"wsdl/svc.wsdl#1":  {"../xsd/a.xsd": "xsd/a.xsd", "../xsd/sub/ b c.xsd": "xsd/sub/ b c.xsd"},
		"xsd/a.xsd":        {"sub/../a2.xsd": "xsd/a2.xsd", "a3.xsd": "xsd/a3.xsd"},
		"xsd/a2.xsd":       nil,
		"xsd/a3.xsd":       nil,
		"xsd/sub/ b c.xsd": {"../a.xsd": "xsd/a.xsd"},
	}
	got := map[string]map[string]string{}
	for _, s := range l.schemas {
		got[s.name] = s.refs
	}
	if !maps.EqualFunc(got, want, maps.Equal) {
		t.Errorf("refs:\n got  %v\n want %v", got, want)
	}
	if s := sourceNamed(t, l, "xsd/sub/ b c.xsd"); s.targetNamespace != "urn:b" || s.file != s.name || s.line != 1 {
		t.Errorf("source %+v", s)
	}
}

// TestCompileTheWalk compiles what the walk found: every location the
// library asks the resolver for is in Refs, so the compile meets no
// schema.read (design 3.9).
func TestCompileTheWalk(t *testing.T) {
	files := map[string]string{
		"wsdl/svc.wsdl": strings.Replace(doc(`      <xs:import namespace="urn:common" schemaLocation="../xsd/common.xsd"/>
      <xs:import namespace="urn:second"/>
      <xs:import namespace="http://www.w3.org/2001/XMLSchema" schemaLocation="http://www.w3.org/2001/XMLSchema.xsd"/>
      <xs:import namespace="http://schemas.xmlsoap.org/soap/envelope/" schemaLocation="http://schemas.xmlsoap.org/soap/envelope/"/>
      <xs:import namespace="http://www.w3.org/2005/05/xmlmime" schemaLocation="../copies/xmlmime.xsd"/>
      <xs:element name="getShipment">
        <xs:complexType><xs:sequence>
          <xs:element name="id" type="c:Id"/>
          <xs:element ref="s:second"/>
          <xs:element name="file" type="xmime:base64Binary"/>
        </xs:sequence></xs:complexType>
      </xs:element>`, "  <import namespace=\"urn:more\" location=\"more.wsdl\"/>\n  <import namespace=\"urn:plain\" location=\"../xsd/plain.xsd\"/>\n"+components),
			`<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"`,
			`<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:c="urn:common" xmlns:s="urn:second" xmlns:xmime="http://www.w3.org/2005/05/xmlmime"`, 1),
		"wsdl/more.wsdl": `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:more">
  <types>
    <xs:schema targetNamespace="urn:second" xmlns:c="urn:common">
      <xs:import namespace="urn:common" schemaLocation="http://example.com/common.xsd"/>
      <xs:element name="second" type="c:Id"/>
    </xs:schema>
  </types>
</definitions>
`,
		"xsd/common.xsd": xsdFile("urn:common", `  <xs:include schemaLocation="types/ids.xsd"/>`),
		"xsd/types/ids.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:simpleType name="Id"><xs:restriction base="xs:string"><xs:maxLength value="10"/></xs:restriction></xs:simpleType>
</xs:schema>
`,
		"xsd/plain.xsd": xsdFile("urn:plain", `  <xs:element name="plain" type="xs:int"/>`),
	}
	l := newLoader(mapFS(files), "wsdl/svc.wsdl")
	l.walk()
	if l.failure != nil {
		t.Fatal(l.failure)
	}
	match(t, files, sortFindings(l.findings), nil)
	var names []string
	sources := alwaysEmbedded()
	for _, s := range l.schemas {
		names = append(names, s.name)
		sources = append(sources, Source{Name: s.name, Data: s.data, Refs: s.refs})
	}
	// In the order the walk found them: the queue is first in, first out.
	if want := []string{"wsdl/svc.wsdl#1", "xsd/common.xsd", "wsdl/more.wsdl#1", "xsd/plain.xsd", "xsd/types/ids.xsd"}; !slices.Equal(names, want) {
		t.Errorf("sources: got %v, want %v", names, want)
	}
	s := mustCompile(t, sources...)
	ok := envelope(11, "", `<t:getShipment xmlns:t="urn:t" xmlns:s="urn:second"><t:id>0123456789</t:id><s:second>x</s:second><t:file>QUJD</t:file></t:getShipment>`)
	if e := check(t, s, ok); e != nil {
		t.Errorf("a valid message: %+v", e)
	}
	long := strings.Replace(ok, "0123456789", "0123456789X", 1)
	if e := check(t, s, long); verdict(e) != "invalid facet /Envelope/Body/getShipment/id" {
		t.Errorf("an id of 11 characters: %s", verdict(e))
	}
}

// recordingFS records the files opened for reading. Listings and Lstat do
// not count: they read no content.
type recordingFS struct {
	fs    fstest.MapFS
	files []string
}

func (r *recordingFS) Open(name string) (fs.File, error) {
	if info, err := fs.Stat(r.fs, name); err == nil && !info.IsDir() {
		r.files = append(r.files, name)
	}
	return r.fs.Open(name)
}

func (r *recordingFS) ReadDir(name string) ([]fs.DirEntry, error) { return r.fs.ReadDir(name) }
func (r *recordingFS) Lstat(name string) (fs.FileInfo, error)     { return r.fs.Lstat(name) }
func (r *recordingFS) ReadLink(name string) (string, error)       { return r.fs.ReadLink(name) }

func (r *recordingFS) opened() []string { return slices.Sorted(slices.Values(r.files)) }

// TestReadsTheClosureOnce checks that the walk reads each file of the
// closure once and nothing else.
func TestReadsTheClosureOnce(t *testing.T) {
	files := map[string]string{
		"svc.wsdl":     strings.Replace(including("a.xsd", "b.xsd"), "  <message", "  <import namespace=\"urn:t\" location=\"more.wsdl\"/>\n  <message", 1),
		"more.wsdl":    head + "  <import namespace=\"urn:t\" location=\"svc.wsdl\"/>\n  <types><xs:schema targetNamespace=\"urn:t\"><xs:include schemaLocation=\"a.xsd\"/></xs:schema></types>\n</definitions>\n",
		"a.xsd":        xsdFile("urn:t", `<xs:include schemaLocation="b.xsd"/>`),
		"b.xsd":        xsdFile("urn:t", `<xs:include schemaLocation="a.xsd"/>`),
		"unused.xsd":   xsdFile("urn:t", ""),
		"envelope.xsd": xsdFile(nsEnvelope11, ""),
	}
	fsys := &recordingFS{fs: mapFS(files)}
	match(t, files, findingsOf(t, fsys, "svc.wsdl"), nil)
	if got, want := fsys.opened(), []string{"a.xsd", "b.xsd", "more.wsdl", "svc.wsdl"}; !slices.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
}

// TestInlineSchemas checks the extract of each inline schema: its bytes, the
// declarations it inherits with their escapes, its name and its line
// (design 3.3).
func TestInlineSchemas(t *testing.T) {
	files := map[string]string{"svc.wsdl": `<?xml version="1.0"?>
<w:definitions xmlns:w="http://schemas.xmlsoap.org/wsdl/" xmlns="urn:default" xmlns:q='urn:a"b&amp;c&#9;d&lt;' targetNamespace="urn:t">
  <w:types xmlns:x="urn:x" xmlns:xs="http://www.w3.org/2001/XMLSchema">
    <xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t"
        xmlns:x="urn:own">
      <xs:element name="a" type="q:T"/>
    </xs:schema>
    <xsd:schema xmlns:xsd="http://www.w3.org/2000/10/XMLSchema"/>
    <xs:schema xmlns="" xmlns:xml="http://www.w3.org/XML/1998/namespace"/>
    <xs:schema></xs:schema>
  </w:types>
</w:definitions>
`}
	l := newLoader(mapFS(files), "svc.wsdl")
	l.walk()
	match(t, files, sortFindings(l.findings), []at{{unsupported, "svc.wsdl", "<xsd:schema", 0, "XML Schema"}})
	const (
		q  = ` xmlns:q="urn:a&quot;b&amp;c&#9;d&lt;"`
		w  = ` xmlns:w="http://schemas.xmlsoap.org/wsdl/"`
		xs = ` xmlns:xs="http://www.w3.org/2001/XMLSchema"`
	)
	want := []struct {
		name string
		line int
		data string
	}{
		{"svc.wsdl#1", 4, `<xs:schema xmlns="urn:default"` + q + w + ` xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t"
        xmlns:x="urn:own">
      <xs:element name="a" type="q:T"/>
    </xs:schema>`},
		{"svc.wsdl#2", 9, `<xs:schema` + q + w + ` xmlns:x="urn:x"` + xs + ` xmlns="" xmlns:xml="http://www.w3.org/XML/1998/namespace"/>`},
		{"svc.wsdl#3", 10, `<xs:schema xmlns="urn:default"` + q + w + ` xmlns:x="urn:x"` + xs + `></xs:schema>`},
	}
	if len(l.schemas) != len(want) {
		t.Fatalf("got %d sources, want %d", len(l.schemas), len(want))
	}
	for i, s := range l.schemas {
		if s.name != want[i].name || s.file != "svc.wsdl" || s.line != want[i].line || string(s.data) != want[i].data {
			t.Errorf("source %d: got %s line %d\n%s\nwant %s line %d\n%s", i, s.name, s.line, s.data, want[i].name, want[i].line, want[i].data)
		}
	}
	// The escapes give back the namespace name as the file declares it.
	dec := xml.NewDecoder(bytes.NewReader(l.schemas[0].data))
	tok, err := dec.RawToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range tok.(xml.StartElement).Attr {
		if a.Name.Space == "xmlns" && a.Name.Local == "q" && a.Value != "urn:a\"b&c\td<" {
			t.Errorf("xmlns:q is %q", a.Value)
		}
	}
	// An empty default namespace in scope is no default: the extract
	// declares none.
	files = map[string]string{"svc.wsdl": `<w:definitions xmlns:w="http://schemas.xmlsoap.org/wsdl/" xmlns="urn:default" targetNamespace="urn:t">
  <w:types xmlns="">
    <xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>
  </w:types>
</w:definitions>
`}
	l2 := newLoader(mapFS(files), "svc.wsdl")
	l2.walk()
	match(t, files, sortFindings(l2.findings), nil)
	if len(l2.schemas) != 1 {
		t.Fatalf("with an empty default: %d sources", len(l2.schemas))
	}
	if got := string(l2.schemas[0].data); got != `<xs:schema`+w+` xmlns:xs="http://www.w3.org/2001/XMLSchema"/>` {
		t.Errorf("with an empty default: %s", got)
	}
	if got := l.schemas[0].fileLine(3); got != 6 {
		t.Errorf("line 3 of the extract is line %d of the file, want 6", got)
	}
}

// TestEmptyLocations checks an empty or blank schemaLocation, which the
// library would pass to the resolver as "" (audit, bug 3). An import with
// one resolves by namespace, the XSD namespace and the embedded ones
// included; an include or a redefine with one, or without one, is
// API_DOCUMENT_INVALID at its line. No form reaches the compile as a
// failure of the loader.
func TestEmptyLocations(t *testing.T) {
	// two is a WSDL file with an inline schema in urn:t that holds content
	// and one in urn:o that declares the element o.
	two := func(content string) string {
		return head + "  <types>\n    <xs:schema targetNamespace=\"urn:t\" elementFormDefault=\"qualified\">\n" + content + shipment +
			"\n    </xs:schema>\n    <xs:schema targetNamespace=\"urn:o\"><xs:element name=\"o\" type=\"xs:string\"/></xs:schema>\n  </types>\n" + components + "</definitions>\n"
	}
	useO := `<xs:element name="useO"><xs:complexType><xs:sequence><xs:element ref="o:o" xmlns:o="urn:o"/></xs:sequence></xs:complexType></xs:element>`
	noFile := "has no schemaLocation, or an empty one: name the schema file"
	tests := []struct {
		name  string
		files map[string]string
		want  []at
	}{
		{"an include with an empty location", map[string]string{"svc.wsdl": doc(`      <xs:include schemaLocation=""/>`+shipment, components)},
			[]at{{invalid, "svc.wsdl", `<xs:include`, 0, "the xs:include " + noFile}}},
		{"an include with a blank location", map[string]string{"svc.wsdl": doc("      <xs:include schemaLocation=\" \t\"/>"+shipment, components)},
			[]at{{invalid, "svc.wsdl", `<xs:include`, 0, "the xs:include " + noFile}}},
		{"an include without a location", map[string]string{"svc.wsdl": doc(`      <xs:include/>`+shipment, components)},
			[]at{{invalid, "svc.wsdl", `<xs:include`, 0, "the xs:include " + noFile}}},
		{"a redefine with an empty location", map[string]string{"svc.wsdl": doc(`      <xs:redefine schemaLocation=""/>`+shipment, components)},
			[]at{{invalid, "svc.wsdl", `<xs:redefine`, 0, "the xs:redefine " + noFile}}},
		{"an include with an empty location in a file", map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": xsdFile("urn:t", `  <xs:include schemaLocation=""/>`)},
			[]at{{invalid, "a.xsd", `<xs:include`, 0, "the xs:include " + noFile}}},
		{"an import with an empty location", map[string]string{"svc.wsdl": two(`      <xs:import namespace="urn:o" schemaLocation=""/>` + useO)}, nil},
		{"an import with a blank location in a file", map[string]string{
			"svc.wsdl": two(`      <xs:import namespace="urn:a" schemaLocation="a.xsd"/>`),
			"a.xsd":    xsdFile("urn:a", `  <xs:import namespace="urn:o" schemaLocation="  "/>`+useO),
		}, nil},
		{"an import of no namespace with an empty location", map[string]string{"svc.wsdl": strings.Replace(two(`      <xs:import schemaLocation=""/>`+`<xs:element name="useN"><xs:complexType><xs:sequence><xs:element ref="n" xmlns=""/></xs:sequence></xs:complexType></xs:element>`),
			`<xs:schema targetNamespace="urn:o"><xs:element name="o"`, `<xs:schema><xs:element name="n"`, 1)}, nil},
		{"an import of XML Signature with an empty location", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="http://www.w3.org/2000/09/xmldsig#" schemaLocation=""/>`+shipment+
			`<xs:element name="signed"><xs:complexType><xs:sequence><xs:element ref="ds:Signature" xmlns:ds="http://www.w3.org/2000/09/xmldsig#"/></xs:sequence></xs:complexType></xs:element>`, components)}, nil},
		{"an import of the XSD namespace with an empty location", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="http://www.w3.org/2001/XMLSchema" schemaLocation=""/>`+shipment, components)}, nil},
		{"an import of a namespace without a schema", map[string]string{"svc.wsdl": doc(`      <xs:import namespace="urn:none" schemaLocation=""/>`+shipment, components)}, nil},
		// The blanked location spans lines; the error below it keeps its line.
		{"a blank location over lines", map[string]string{
			"svc.wsdl": two(`      <xs:import namespace="urn:a" schemaLocation="a.xsd"/>`),
			"a.xsd":    xsdFile("urn:a", "  <xs:import schemaLocation = '&#10;\n  \n' namespace=\"urn:o\"/>\n  <xs:element name=\"bad\" type=\"xs:string\" minOccurs=\"2\"/>"),
		}, []at{{invalid, "a.xsd", `name="bad"`, 0, "the schema is not valid: "}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match(t, tt.files, findingsOf(t, mapFS(tt.files), "svc.wsdl"), tt.want)
		})
	}
}

// TestAttrSpan checks the span of an attribute in a start tag that the
// reader accepted.
func TestAttrSpan(t *testing.T) {
	tests := []struct{ tag, want string }{
		{`<xs:import schemaLocation=""/>`, `schemaLocation=""`},
		{`<xs:import namespace="schemaLocation=''" schemaLocation=' '>`, `schemaLocation=' '`},
		{"<xs:import\n  x:schemaLocation=\"a\"\tschemaLocation\n=\n\"\n\"/>", "schemaLocation\n=\n\"\n\""},
		{`<xs:import namespace="urn:a"/>`, ""},
		{`<xs:import>`, ""},
	}
	for _, tt := range tests {
		start, end, ok := attrSpan([]byte(tt.tag), "schemaLocation")
		got := ""
		if ok {
			got = tt.tag[start:end]
		}
		if got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.tag, got, tt.want)
		}
	}
}

// TestImportNamespace checks an xs:import whose namespace differs from the
// target namespace of its file (XML Schema 1.0, 4.2.3), as I9 checks a
// wsdl:import: API_DOCUMENT_INVALID at the import, also when a reference
// uses the namespace (audit, bug 5).
func TestImportNamespace(t *testing.T) {
	useA := `<xs:element name="useA" type="b:T" xmlns:b="urn:a"/>`
	tests := []struct {
		name  string
		files map[string]string
		want  []at
	}{
		{"a reference uses it", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="urn:a" schemaLocation="b.xsd"/>`+useA+shipment, components),
			"b.xsd":    xsdFile("urn:b", `<xs:complexType name="T"/>`),
		}, []at{{invalid, "svc.wsdl", `<xs:import`, 0, `the xs:import names the namespace "urn:a", but "b.xsd" has the target namespace "urn:b"`}}},
		{"no reference", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="urn:a" schemaLocation="b.xsd"/>`+shipment, components),
			"b.xsd":    xsdFile("urn:b", ""),
		}, []at{{invalid, "svc.wsdl", `<xs:import`, 0, `the xs:import names the namespace "urn:a", but "b.xsd" has the target namespace "urn:b"`}}},
		{"a file without a namespace", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="urn:a" schemaLocation="b.xsd"/>`+shipment, components),
			"b.xsd":    "<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"/>\n",
		}, []at{{invalid, "svc.wsdl", `<xs:import`, 0, `the xs:import names the namespace "urn:a", but "b.xsd" has no target namespace`}}},
		{"an import without a namespace, in a file", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="urn:a" schemaLocation="a.xsd"/>`+shipment, components),
			"a.xsd":    xsdFile("urn:a", `  <xs:import schemaLocation="b.xsd"/>`),
			"b.xsd":    xsdFile("urn:b", ""),
		}, []at{{invalid, "a.xsd", `<xs:import`, 0, `the xs:import names no namespace, but "b.xsd" has the target namespace "urn:b"`}}},
		{"the right namespace", map[string]string{
			"svc.wsdl": doc(`      <xs:import namespace="urn:a" schemaLocation="b.xsd"/>`+useA+shipment, components),
			"b.xsd":    xsdFile("urn:a", `<xs:complexType name="T"/>`),
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match(t, tt.files, findingsOf(t, mapFS(tt.files), "svc.wsdl"), tt.want)
		})
	}
}
