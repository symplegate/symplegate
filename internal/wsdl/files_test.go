package wsdl

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

// TestIrregularFiles checks that a location naming a file that is not
// regular is refused before it is read (design 3.1 step 1, I4).
func TestIrregularFiles(t *testing.T) {
	tests := []struct {
		name, location string
		entry          *fstest.MapFile
		what           string
	}{
		{"a symbolic link", "link.xsd", &fstest.MapFile{Data: []byte("a.xsd"), Mode: fs.ModeSymlink}, "a symbolic link"},
		{"a link to a directory", "linked/a.xsd", &fstest.MapFile{Data: []byte("xsd"), Mode: fs.ModeSymlink}, "a symbolic link"},
		{"a named pipe", "pipe.xsd", &fstest.MapFile{Mode: fs.ModeNamedPipe}, "a named pipe"},
		{"a device", "device.xsd", &fstest.MapFile{Mode: fs.ModeDevice}, "a special file"},
		{"a directory", "xsd", nil, "a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"svc.wsdl": including(tt.location), "a.xsd": xsdFile("urn:t", ""), "xsd/a.xsd": xsdFile("urn:t", "")}
			fsys := mapFS(files)
			last := strings.Split(tt.location, "/")[0]
			if tt.entry != nil {
				fsys[last] = tt.entry
			}
			match(t, files, findingsOf(t, fsys, "svc.wsdl"), []at{{invalid, "svc.wsdl", "<xs:include", 0,
				fmt.Sprintf("the xs:include location %q names %s, which is not a regular file", tt.location, tt.what)}})
		})
	}
}

// TestNamedFile checks the findings about the file that Load names.
func TestNamedFile(t *testing.T) {
	fsys := mapFS(map[string]string{"svc.wsdl": valid, "dir/a.xsd": ""})
	fsys["link.wsdl"] = &fstest.MapFile{Data: []byte("svc.wsdl"), Mode: fs.ModeSymlink}
	tests := []struct {
		name string
		want Finding
	}{
		{"missing.wsdl", Finding{invalid, "missing.wsdl", 0, "the file does not exist"}},
		{"SVC.wsdl", Finding{invalid, "SVC.wsdl", 0, "the file does not exist"}},
		{"dir", Finding{invalid, "dir", 0, "the file is a directory, not a regular file"}},
		{"link.wsdl", Finding{invalid, "link.wsdl", 0, "the file is a symbolic link, not a regular file"}},
		{"../svc.wsdl", Finding{invalid, "../svc.wsdl", 0, `the name "../svc.wsdl" is no path of a file`}},
		{".", Finding{invalid, ".", 0, `the name "." is no path of a file`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findingsOf(t, fsys, tt.name); !slices.Equal(got, []Finding{tt.want}) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// countingFS counts the bytes read from its files.
type countingFS struct {
	fstest.MapFS
	read atomic.Int64
}

func (c *countingFS) Open(name string) (fs.File, error) {
	f, err := c.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return &countingFile{File: f, n: &c.read}, nil
}

type countingFile struct {
	fs.File
	n *atomic.Int64
}

func (c *countingFile) Read(p []byte) (int, error) {
	n, err := c.File.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// TestIs checks the test of the preload (design 3.13).
func TestIs(t *testing.T) {
	big := strings.Replace(valid, "</definitions>", "<documentation>"+strings.Repeat("x", 5<<20)+"</documentation></definitions>", 1)
	tests := []struct {
		name, data string
		want       bool
	}{
		{"WSDL 1.1", valid, true},
		{"with a BOM", "\ufeff" + valid, true},
		{"without a declaration", strings.TrimPrefix(valid, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"), true},
		{"after comments and white space", "<?xml version=\"1.0\"?>\n<!-- a -->\n\n  <!-- b -->" + strings.TrimPrefix(valid, `<?xml version="1.0" encoding="UTF-8"?>`), true},
		{"a malformed document after its root", head + "<message></definitions>", true},
		{"a DOCTYPE", strings.Replace(valid, "<definitions ", "<!DOCTYPE definitions>\n<definitions ", 1), false},
		{"WSDL 2.0", `<description xmlns="http://www.w3.org/ns/wsdl"/>`, false},
		{"a schema", xsdFile("urn:t", ""), false},
		{"definitions in another namespace", `<definitions xmlns="urn:other"/>`, false},
		{"ISO-8859-1", strings.Replace(valid, "UTF-8", "ISO-8859-1", 1), false},
		{"empty", "", false},
		{"not XML", "openapi: 3.1.0\n", false},
		{"a root beyond 64 KiB", "<!--" + strings.Repeat("x", 64<<10) + "-->" + valid[strings.Index(valid, "<definitions"):], false},
		{"5 MB", big, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := &countingFS{MapFS: fstest.MapFS{"svc.wsdl": {Data: []byte(tt.data)}}}
			if got := Is(fsys, "svc.wsdl"); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if n := fsys.read.Load(); n > isPeek {
				t.Errorf("read %d bytes, more than %d", n, isPeek)
			}
		})
	}
	fsys := fstest.MapFS{"svc.wsdl": {Data: []byte(valid)}, "link.wsdl": {Data: []byte("svc.wsdl"), Mode: fs.ModeSymlink}, "dir/x": {}}
	for _, name := range []string{"link.wsdl", "dir", "missing.wsdl"} {
		if Is(fsys, name) {
			t.Errorf("Is(%s) is true", name)
		}
	}
}

// sizedFS reports other sizes than its files have, as a file that grows
// after Lstat would.
type sizedFS struct {
	fstest.MapFS
	sizes  map[string]int64
	opened []string
	read   atomic.Int64 // the bytes read from its files
}

type sizedInfo struct {
	fs.FileInfo
	size int64
}

func (s sizedInfo) Size() int64 { return s.size }

func (s *sizedFS) Lstat(name string) (fs.FileInfo, error) {
	info, err := s.MapFS.Lstat(name)
	if size, ok := s.sizes[name]; ok && err == nil {
		return sizedInfo{info, size}, nil
	}
	return info, err
}

func (s *sizedFS) Open(name string) (fs.File, error) {
	s.opened = append(s.opened, name)
	f, err := s.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return &countingFile{File: f, n: &s.read}, nil
}

// setLimits lowers the byte limits for one test.
func setLimits(t *testing.T, file, total int64) {
	oldFile, oldTotal := maxFileBytes, maxTotalBytes
	maxFileBytes, maxTotalBytes = file, total
	t.Cleanup(func() { maxFileBytes, maxTotalBytes = oldFile, oldTotal })
}

// padded is a schema file of n bytes.
func padded(n int) string {
	s := xsdFile("urn:t", "<!---->")
	return strings.Replace(s, "<!---->", "<!--"+strings.Repeat("x", n-len(s))+"-->", 1)
}

// TestSizeLimits checks the limits of 64 MiB per file and 256 MiB together
// (design 3.1 step 3, U4): each finding sits at the element that refers to
// the file crossing the limit, or at line 1 of the named file.
func TestSizeLimits(t *testing.T) {
	t.Run("a file above 64 MiB by its size", func(t *testing.T) {
		files := map[string]string{"svc.wsdl": including("a.xsd", "big.xsd"), "a.xsd": xsdFile("urn:t", ""), "big.xsd": xsdFile("urn:t", "")}
		fsys := &sizedFS{MapFS: mapFS(files), sizes: map[string]int64{"big.xsd": 64<<20 + 1}}
		match(t, files, findingsOf(t, fsys, "svc.wsdl"), []at{{unsupported, "svc.wsdl", `"big.xsd"`, 0, `"big.xsd" has more than 64 MiB, a limit of the validator`}})
		if slices.Contains(fsys.opened, "big.xsd") {
			t.Error("the file above the limit was opened")
		}
	})
	t.Run("a file of 64 MiB", func(t *testing.T) {
		files := map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": xsdFile("urn:t", "")}
		fsys := &sizedFS{MapFS: mapFS(files), sizes: map[string]int64{"a.xsd": 64 << 20}}
		match(t, files, findingsOf(t, fsys, "svc.wsdl"), nil)
	})
	t.Run("the named file above 64 MiB", func(t *testing.T) {
		fsys := &sizedFS{MapFS: mapFS(map[string]string{"svc.wsdl": valid}), sizes: map[string]int64{"svc.wsdl": 64<<20 + 1}}
		got := findingsOf(t, fsys, "svc.wsdl")
		if want := []Finding{{unsupported, "svc.wsdl", 1, `"svc.wsdl" has more than 64 MiB, a limit of the validator`}}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("a file that grows after Lstat", func(t *testing.T) {
		setLimits(t, 100_000, 256<<20)
		files := map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": padded(1_000_000)}
		fsys := &sizedFS{MapFS: mapFS(files), sizes: map[string]int64{"a.xsd": 100}}
		match(t, files, findingsOf(t, fsys, "svc.wsdl"), []at{{unsupported, "svc.wsdl", `"a.xsd"`, 0, `"a.xsd" has more than 64 MiB`}})
		// The read stops one byte past the limit.
		if n, most := fsys.read.Load(), int64(len(files["svc.wsdl"])+100_001); n > most {
			t.Errorf("read %d bytes, more than %d", n, most)
		}
	})
	t.Run("files above 256 MiB", func(t *testing.T) {
		setLimits(t, 100_000, 200_000)
		files := map[string]string{"svc.wsdl": including("a.xsd", "b.xsd", "c.xsd", "d.xsd"),
			"a.xsd": padded(70_000), "b.xsd": padded(70_000), "c.xsd": padded(70_000), "d.xsd": xsdFile("urn:t", "")}
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", `"c.xsd"`, 0,
			`with "c.xsd" the files of the document have more than 256 MiB, a limit of the validator`}})
	})
	t.Run("schemas above 256 MiB with the embedded ones", func(t *testing.T) {
		// The files hold 141 KB; with the embedded schemas the sources
		// hold 182 KB.
		setLimits(t, 100_000, 160_000)
		files := map[string]string{"svc.wsdl": including("a.xsd", "b.xsd"), "a.xsd": padded(70_000), "b.xsd": padded(70_000)}
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", `"b.xsd"`, 0,
			"with this schema the schemas of the document have more than 256 MiB, a limit of the validator"}})
	})
	t.Run("an inline schema above 64 MiB with its declarations", func(t *testing.T) {
		// A quote in a namespace name declared in single quotes takes six
		// bytes in the extract: &quot;.
		setLimits(t, 100_000, 256<<20)
		data := strings.Replace(valid, `xmlns:tns="urn:t"`, `xmlns:tns="urn:t" xmlns:q='urn:`+strings.Repeat(`"`, 17_000)+`'`, 1)
		if len(data) > 100_000 {
			t.Fatalf("the file has %d bytes", len(data))
		}
		files := map[string]string{"svc.wsdl": data}
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", "<xs:schema", 0,
			"the schema has more than 64 MiB with the namespace declarations it inherits, a limit of the validator"}})
	})
}

// TestSourceLimit checks that the walk counts the schema sources with the
// embedded ones and refuses the one that crosses 4,096 at its line, so the
// library's own limit never fires without one (U4).
func TestSourceLimit(t *testing.T) {
	// n inline schemas, the first of them that of the operation.
	inline := func(n int) string {
		var b strings.Builder
		b.WriteString(head + "  <types>\n    <xs:schema targetNamespace=\"urn:t\">" + shipment + "</xs:schema>\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "    <xs:schema targetNamespace=\"urn:s%d\"/>\n", i)
		}
		b.WriteString("  </types>\n" + components + "</definitions>\n")
		return b.String()
	}
	free := maxSchemaSources - len(wellKnownSchemas)
	t.Run("inline at the limit", func(t *testing.T) {
		files := map[string]string{"svc.wsdl": inline(free)}
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), nil)
	})
	t.Run("inline above the limit", func(t *testing.T) {
		files := map[string]string{"svc.wsdl": inline(free + 1)}
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", fmt.Sprintf(`"urn:s%d"`, free), 0,
			"the document has more than 4096 schema documents, the embedded ones included, a limit of the validator"}})
	})
	t.Run("files above the limit", func(t *testing.T) {
		var b strings.Builder
		files := map[string]string{}
		for i := range free {
			fmt.Fprintf(&b, "<xs:include schemaLocation=\"f%d.xsd\"/>\n", i)
			files[fmt.Sprintf("f%d.xsd", i)] = xsdFile("urn:t", "")
		}
		files["svc.wsdl"] = doc(b.String(), "")
		// The inline schema is one source, so the last file crosses.
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", fmt.Sprintf(`"f%d.xsd"`, free-1), 0,
			"more than 4096 schema documents"}})
	})
	// The import comes first and its file is missing. The walk stops before
	// it has read every schema, so it cannot tell whether one holds the
	// namespace, and the hint has no finding.
	t.Run("a hint on a stopped walk", func(t *testing.T) {
		b := strings.Builder{}
		b.WriteString(`<xs:import namespace="urn:none" schemaLocation="missing.xsd"/>` + "\n")
		files := map[string]string{}
		for i := range free {
			fmt.Fprintf(&b, "<xs:include schemaLocation=\"f%d.xsd\"/>\n", i)
			files[fmt.Sprintf("f%d.xsd", i)] = xsdFile("urn:t", "")
		}
		files["svc.wsdl"] = doc(b.String(), "")
		match(t, files, findingsOf(t, mapFS(files), "svc.wsdl"), []at{{unsupported, "svc.wsdl", fmt.Sprintf(`"f%d.xsd"`, free-1), 0,
			"more than 4096 schema documents"}})
	})
}

// TestInlineSchemaCost checks the audit's file of 4,000 inline schemas
// under 90 namespace declarations of 40,000 bytes (design 3.3). Each schema
// inherits 3.6 MB of declarations, so a few already need more memory than
// the validator has, and the walk stops there. A copy of an envelope and a
// schema of an old namespace are not extracted, but they count against the
// limits all the same, with what they would inherit.
func TestInlineSchemaCost(t *testing.T) {
	decls := ` xmlns="http://schemas.xmlsoap.org/wsdl/" xmlns:s="http://www.w3.org/2001/XMLSchema"`
	for i := range 90 {
		decls += fmt.Sprintf(` xmlns:n%d="urn:%s"`, i, strings.Repeat("x", 40000))
	}
	// The schemas start at line 4.
	file := func(schema string) map[string]string {
		return map[string]string{"svc.wsdl": `<?xml version="1.0" encoding="UTF-8"?>
<definitions` + decls + `>
  <types>
` + strings.Repeat("    "+schema+"\n", 4000) + "  </types>\n</definitions>\n"}
	}
	// fit is the number of schemas that fit under the limit of the bytes.
	fit := func(schema string) int {
		return int((maxTotalBytes - embeddedBytes()) / int64(len(schema)+len(decls)))
	}
	envelope := `<s:schema targetNamespace="http://schemas.xmlsoap.org/soap/envelope/"/>`
	old := `<o:schema xmlns:o="http://www.w3.org/1999/XMLSchema"/>`
	var replaced, older []at
	for i := range fit(envelope) {
		replaced = append(replaced, at{CodeDocumentUnchecked, "svc.wsdl", "", 4 + i, "is replaced by the validator's own"})
	}
	for i := range fit(old) + 1 {
		older = append(older, at{unsupported, "svc.wsdl", "", 4 + i, "a namespace of XML Schema before the recommendation"})
	}
	limit := func(schema string) at {
		return at{unsupported, "svc.wsdl", "", 4 + fit(schema), "with this schema the schemas of the document have more than 256 MiB"}
	}
	tests := []struct {
		name   string
		schema string
		want   []at
	}{
		{"schemas", `<s:schema/>`, []at{{unsupported, "svc.wsdl", "", 1, "the schemas need more memory than the validator has"}}},
		{"copies of the envelope", envelope, append(replaced, limit(envelope))},
		{"an old namespace", old, append(older, limit(old))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := file(tt.schema)
			var got []Finding
			took := timed(func() { got = findingsOf(t, mapFS(files), "svc.wsdl") })
			match(t, files, got, tt.want)
			t.Logf("%.1f MB: %v", float64(size(files))/1e6, took)
			if b := bar(time.Second); !raceEnabled && took.over(b) {
				t.Errorf("took %v, %v", took, b)
			}
		})
	}
}

// TestManyMissingFiles checks the hint for a name that differs in case
// with the audit's sizes: 100,000 missing includes next to 9,998 files take
// one index of the directory, not a scan of it per name. The findings stop
// at 1,000, the last of which counts the rest.
func TestManyMissingFiles(t *testing.T) {
	files := map[string]string{}
	for i := range 9998 {
		files[fmt.Sprintf("F%d.xsd", i)] = ""
	}
	var b strings.Builder
	for i := range 100000 {
		fmt.Fprintf(&b, "<xs:include schemaLocation=\"f%d.xsd\"/>\n", i)
	}
	files["svc.wsdl"] = doc(b.String()+shipment, components)
	var got []Finding
	took := timed(func() { got = findingsOf(t, mapFS(files), "svc.wsdl") })
	if len(got) != maxFindings {
		t.Fatalf("%d findings, want %d", len(got), maxFindings)
	}
	if f := got[0]; f.Line != 7 || f.Message != `the xs:include location "f0.xsd" differs in case from the file "F0.xsd"` {
		t.Errorf("first: %v", f)
	}
	if f := got[len(got)-1]; f != (Finding{invalid, "svc.wsdl", 0, "99001 more findings are left out: correct the other findings and load the document again"}) {
		t.Errorf("last: %v", f)
	}
	t.Logf("%v", took)
	if b := bar(time.Second); !raceEnabled && took.over(b) {
		t.Errorf("took %v, %v", took, b)
	}
}

// TestFindingsCap checks the bound of 1,000 findings: an error takes the
// place of a warning, a finding that repeats counts once, and the last
// finding counts what was left out, with the code of an error if one was.
func TestFindingsCap(t *testing.T) {
	warn := func(l *loader, n int) {
		for i := range n {
			l.warn("svc.wsdl", i+1, "w")
		}
	}
	tests := []struct {
		name     string
		record   func(l *loader)
		errors   int
		warnings int
		last     Finding
	}{
		{"below the cap", func(l *loader) { warn(l, maxFindings-1) }, 0, maxFindings - 1, Finding{CodeDocumentUnchecked, "svc.wsdl", maxFindings - 1, "w"}},
		{"warnings above the cap", func(l *loader) { warn(l, maxFindings+5) }, 0, maxFindings - 1,
			Finding{CodeDocumentUnchecked, "svc.wsdl", 0, "6 more findings are left out: correct the other findings and load the document again"}},
		{"an error after the cap", func(l *loader) {
			warn(l, maxFindings-1)
			l.add(invalid, "svc.wsdl", 5000, "e")
		}, 1, maxFindings - 2, Finding{CodeDocumentUnchecked, "svc.wsdl", 0, "1 more finding is left out: correct the other findings and load the document again"}},
		{"errors past every warning", func(l *loader) {
			warn(l, 2)
			for i := range maxFindings {
				l.add(invalid, "svc.wsdl", 5000+i, "e")
			}
		}, maxFindings - 1, 0, Finding{invalid, "svc.wsdl", 0, "3 more findings are left out: correct the other findings and load the document again"}},
		{"repeats", func(l *loader) {
			for range 3 * maxFindings {
				l.add(invalid, "svc.wsdl", 1, "e")
			}
		}, 1, 0, Finding{invalid, "svc.wsdl", 1, "e"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLoader(mapFS(nil), "svc.wsdl")
			tt.record(l)
			got := sortFindings(l.findings)
			if l.dropped > 0 {
				got = append(got, l.leftOut())
			}
			errs, warns := 0, 0
			for _, f := range got[:len(got)-min(l.dropped, 1)] {
				if f.Code == CodeDocumentUnchecked {
					warns++
				} else {
					errs++
				}
			}
			if errs != tt.errors || warns != tt.warnings {
				t.Errorf("%d errors and %d warnings, want %d and %d", errs, warns, tt.errors, tt.warnings)
			}
			if len(got) > maxFindings {
				t.Errorf("%d findings", len(got))
			}
			if last := got[len(got)-1]; last != tt.last {
				t.Errorf("last: %v, want %v", last, tt.last)
			}
		})
	}
}

// TestFindingsSorted checks that a load collects every finding, puts the
// errors first and each in the order of file and line, and that LoadError
// names the first (design 3.10).
func TestFindingsSorted(t *testing.T) {
	files := map[string]string{
		"svc.wsdl": strings.Replace(including("b.xsd", "a.xsd", "missing.xsd"), `<message name="GetShipment">`, `<message name="GetShipment" xml:base="x/">`, 1),
		"a.xsd":    xsdFile("urn:t", `<xs:element name="a" xml:base="y/"/>`),
		"b.xsd":    "<b",
	}
	_, err := Load(mapFS(files), "svc.wsdl")
	le, ok := errors.AsType[*LoadError](err)
	if !ok {
		t.Fatalf("Load: %v", err)
	}
	var places []string
	for _, f := range le.Findings {
		places = append(places, fmt.Sprintf("%s:%d", f.File, f.Line))
	}
	want := []string{"a.xsd:3", "b.xsd:1", "svc.wsdl:9", "svc.wsdl:13"}
	if !slices.Equal(places, want) {
		t.Errorf("got %v, want %v", places, want)
	}
	if file, line := le.Position(); file != "a.xsd" || line != 3 {
		t.Errorf("Position: %s:%d", file, line)
	}
	if le.Error() != le.Findings[0].Message {
		t.Errorf("Error: %q", le.Error())
	}

	unsorted := []Finding{
		{CodeDocumentUnchecked, "a.wsdl", 1, "w"},
		{invalid, "b.wsdl", 2, "x"},
		{unsupported, "b.wsdl", 1, "y"},
		{invalid, "b.wsdl", 2, "x"},
		{invalid, "a.wsdl", 9, "z"},
	}
	got := sortFindings(unsorted)
	sorted := []Finding{
		{invalid, "a.wsdl", 9, "z"},
		{unsupported, "b.wsdl", 1, "y"},
		{invalid, "b.wsdl", 2, "x"},
		{CodeDocumentUnchecked, "a.wsdl", 1, "w"},
	}
	if !slices.Equal(got, sorted) {
		t.Errorf("sorted:\n got  %v\n want %v", got, sorted)
	}
	var empty LoadError
	if file, line := empty.Position(); empty.Error() == "" || file != "" || line != 0 {
		t.Error("an empty LoadError")
	}
}

// TestDocument checks what a load without findings returns.
func TestDocument(t *testing.T) {
	d, err := Load(mapFS(map[string]string{"svc.wsdl": valid}), "svc.wsdl")
	if err != nil {
		t.Fatal(err)
	}
	if d.Version() != "" || d.Bytes() < 64<<10 || len(d.Warnings()) != 0 {
		t.Errorf("version %q, bytes %d, warnings %v", d.Version(), d.Bytes(), d.Warnings())
	}
}

// failingFS fails every listing of a directory.
type failingFS struct{ fstest.MapFS }

func (failingFS) ReadDir(string) ([]fs.DirEntry, error) { return nil, fs.ErrPermission }

// TestLoaderFailure checks that a failure of the file system is a failure
// of the loader, a plain error, and no finding.
func TestLoaderFailure(t *testing.T) {
	_, err := Load(failingFS{mapFS(map[string]string{"svc.wsdl": valid})}, "svc.wsdl")
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("got %v", err)
	}
	if _, ok := errors.AsType[*LoadError](err); ok {
		t.Error("a failure of the file system is a LoadError")
	}
}

// TestLoadConcurrently loads one directory from many goroutines.
func TestLoadConcurrently(t *testing.T) {
	files := map[string]string{"svc.wsdl": including("a.xsd"), "a.xsd": xsdFile("urn:t", "")}
	fsys := mapFS(files)
	done := make(chan error)
	for range 20 {
		go func() {
			_, err := Load(fsys, "svc.wsdl")
			done <- err
		}()
	}
	timeout := time.After(10 * time.Second)
	for range 20 {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-timeout:
			t.Fatal("the loads do not end")
		}
	}
}

var _ io.Reader = (*countingFile)(nil)

// serviceOf is a document of n operations, each with its message, element
// and binding operation, and a schema file of n types.
func serviceOf(n int) map[string]string {
	var types, elements, messages, ops, bops strings.Builder
	for i := range n {
		fmt.Fprintf(&types, "  <xs:complexType name=\"T%d\"><xs:sequence><xs:element name=\"id\" type=\"xs:string\"/><xs:element name=\"n\" type=\"xs:int\" minOccurs=\"0\"/></xs:sequence></xs:complexType>\n", i)
		fmt.Fprintf(&elements, "      <xs:element name=\"op%d\" type=\"c:T%d\"/>\n", i, i)
		fmt.Fprintf(&messages, "  <message name=\"M%d\"><part name=\"p\" element=\"tns:op%d\"/></message>\n", i, i)
		fmt.Fprintf(&ops, "    <operation name=\"op%d\"><input message=\"tns:M%d\"/><output message=\"tns:M%d\"/></operation>\n", i, i, i)
		fmt.Fprintf(&bops, "    <operation name=\"op%d\"><soap:operation soapAction=\"urn:op%d\"/><input><soap:body use=\"literal\"/></input><output><soap:body use=\"literal\"/></output></operation>\n", i, i)
	}
	wsdl := strings.Replace(head, `xmlns:tns="urn:t"`, `xmlns:tns="urn:t" xmlns:c="urn:c"`, 1) +
		"  <types>\n    <xs:schema targetNamespace=\"urn:t\" elementFormDefault=\"qualified\">\n      <xs:import namespace=\"urn:c\" schemaLocation=\"xsd/c.xsd\"/>\n" +
		elements.String() + "    </xs:schema>\n  </types>\n" + messages.String() +
		"  <portType name=\"P\">\n" + ops.String() + "  </portType>\n" +
		"  <binding name=\"B\" type=\"tns:P\">\n    <soap:binding style=\"document\" transport=\"http://schemas.xmlsoap.org/soap/http\"/>\n" + bops.String() + "  </binding>\n</definitions>\n"
	return map[string]string{"svc.wsdl": wsdl, "xsd/c.xsd": xsdFile("urn:c", types.String())}
}

func BenchmarkLoad(b *testing.B) {
	for _, n := range []int{100, 10_000} {
		files := serviceOf(n)
		fsys := mapFS(files)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.SetBytes(int64(len(files["svc.wsdl"]) + len(files["xsd/c.xsd"])))
			for b.Loop() {
				if _, err := Load(fsys, "svc.wsdl"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
