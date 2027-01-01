package wsdl

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The codes of a load, as in internal/oas (spec 010, spg validate).
const (
	CodeDocumentInvalid     = "API_DOCUMENT_INVALID"
	CodeDocumentUnsupported = "DOCUMENT_UNSUPPORTED"
	CodeDocumentUnchecked   = "DOCUMENT_UNCHECKED"
)

// Finding is what a load found in the document.
type Finding struct {
	Code    string
	File    string // relative to the directory of the document
	Line    int    // 0 if unknown
	Message string // one sentence with its hint; may quote the document, never a request
}

// LoadError holds every error finding of a load in the order of file and
// line, then the warnings.
type LoadError struct{ Findings []Finding }

// Error returns the message of the first finding.
func (e *LoadError) Error() string {
	if len(e.Findings) == 0 {
		return "the document cannot be loaded"
	}
	return e.Findings[0].Message
}

// Position returns the place of the first finding.
func (e *LoadError) Position() (file string, line int) {
	if len(e.Findings) == 0 {
		return "", 0
	}
	return e.Findings[0].File, e.Findings[0].Line
}

// Document is a loaded WSDL document. It keeps no bytes of the sources:
// the library copies them when it compiles.
type Document struct {
	schemas Schemas
	tables  [3]table // by version: soap11, soap12
	// declared holds the element names of the schemas, for the cut of the
	// place (design 4.8).
	declared map[string]bool
	// identity says that the schemas use ID, IDREF, IDREFS or identity
	// constraints; identityK counts them for Cost (design 3.6, 4.3).
	identity  bool
	identityK int
	// named holds the names, the actions and the message names of the
	// operations in every portType of the document: a piece of the request
	// target that is one of them names an operation, or none if it has both
	// marks (decided, Andreas, 2026-12-28 and 2026-12-29). It maps each to
	// its marks. longestName is the length of the longest.
	named       map[string]pieceMark
	longestName int
	bytes       int64
	warnings    []Finding
}

// Version is always empty: a WSDL document has no version, so the library
// names the digest of its directory.
func (d *Document) Version() string { return "" }

// Bytes estimates the memory that the document holds.
func (d *Document) Bytes() int64 { return d.bytes }

// Warnings returns the DOCUMENT_UNCHECKED findings, for spg validate.
func (d *Document) Warnings() []Finding { return slices.Clone(d.warnings) }

// The limits of a load. A file and a schema source may hold 64 MiB, and all
// of them together 256 MiB: the library's MaxSchemaSourceBytes and
// MaxSchemaTotalBytes. They are variables for the tests.
var (
	maxFileBytes  int64 = 64 << 20
	maxTotalBytes int64 = 256 << 20
)

// The walk counts the schema sources, the embedded ones included, so that
// the library's MaxSchemaSources of the same value never fires without a
// line.
const (
	maxSchemaSources = 4096
	isPeek           = 64 << 10 // what Is reads at most
)

// Is reports whether a file is a WSDL 1.1 document: its root element is
// wsdl:definitions. It reads at most 64 KiB, and any error gives false; a
// DOCTYPE or another encoding then shows up when the document is loaded.
func Is(dir fs.FS, name string) bool {
	info, err := fs.Lstat(dir, name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := dir.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	return isDefinitions(io.LimitReader(f, isPeek))
}

// Load reads a document and every file it refers to from dir and nothing
// else. A document that cannot be used gives a *LoadError with every finding;
// another error is a failure of the loader itself.
func Load(dir fs.FS, name string) (*Document, error) {
	l := newLoader(dir, name)
	l.walk()
	var d *Document
	if l.failure == nil {
		d = l.load()
	}
	if l.failure != nil {
		return nil, l.failure
	}
	findings := sortFindings(l.findings)
	if l.dropped > 0 {
		findings = append(findings, l.leftOut())
	}
	if len(findings) > 0 && findings[0].Code != CodeDocumentUnchecked {
		return nil, &LoadError{Findings: findings}
	}
	d.warnings = findings
	return d, nil
}

// load checks what the walk read and compiles it (design 3.6 to 3.9). It
// returns nil if there are error findings or the loader failed.
func (l *loader) load() *Document {
	l.bindingWarnings()
	l.replacedWarnings()
	if l.stopped || l.incomplete {
		// The references and operations of an incomplete closure would
		// report what is only missing.
		return nil
	}
	wx := l.wsdlIndex()
	x := l.newSchemaIndex(l.partNamespaces())
	identityK := l.checkSchemas(x)
	l.checkMessages(wx, x)
	tables, wrappers := l.operations(wx)
	for _, w := range wrappers {
		if x.declared[indexKey{kindElement, w.name}] {
			l.add(CodeDocumentUnsupported, w.file, w.line, "the schemas declare the element %s, the wrapper of this rpc operation: remove the element or use document style", quote(expanded(w.name)))
		}
	}
	gen := rpcSources(wrappers)
	for _, g := range gen {
		o := g.at(0)
		l.count(int64(len(g.data)), o.file, o.line)
	}
	t := x.shapeTotals()
	var annotation int64
	for _, s := range x.docs {
		annotation += s.annotation
	}
	for _, g := range gen {
		t.particles += g.particles
	}
	operations := operationCount(tables)
	l.peak = estimatePeak(x.sourceBytes(gen), annotation, l.wsdlBytes, t, operations)
	if l.peak > maxLoadPeak {
		l.tooMuchMemory(l.peak)
	}
	if hasErrors(l.findings) {
		return nil
	}
	schemas, b := l.compile(x, gen)
	if schemas == nil {
		return nil
	}
	declared := x.declaredNames()
	for _, g := range gen {
		for _, n := range g.elements {
			declared[n] = true
		}
	}
	named, longest := l.operationNames()
	return &Document{
		schemas:     schemas,
		tables:      tables,
		declared:    declared,
		identity:    identityK > 0,
		identityK:   identityK,
		named:       named,
		longestName: longest,
		bytes:       estimateBytes(b, t, operations),
	}
}

// sourceBytes is the bytes of every source of the compile: the schemas of
// the document, the embedded ones that join and the generated ones.
func (x *schemaIndex) sourceBytes(gen []generated) int64 {
	var b int64
	for _, s := range x.docs {
		b += int64(len(s.data))
	}
	for _, g := range gen {
		b += int64(len(g.data))
	}
	return b
}

// The estimate of the peak heap of a load (decided, Andreas, 2026-12-28).
// The library builds the content model of every complex type with the
// particles and attribute uses it inherits, so deep inheritance costs far
// more than the bytes. The constants fit the live heap of a load at its
// peak, measured with GOGC=10, as a load under the soft memory limit runs
// (Apple M4, go1.27.5, v0.7.8, 2026-12-28):
//
//	shape                                                  files    peak     estimate/peak
//	4,900 units of R0's shape, 500 operations              5.2 MB   66 MB    1.14
//	1,000 units of R0's shape in 200 files                 1.2 MB   15 MB    1.08
//	500 chains of 20 on 100 elements and 30 attributes     6.1 MB   244 MB   1.03
//	1,000 of the same                                      12.0 MB  481 MB   1.04
//	11,000 chains of 3 on 10 elements and 3 attributes     14.6 MB  270 MB   1.00
//	1,000 chains of 10 on 20 elements and 5 attributes     3.9 MB   93 MB    1.03
//	300 chains of 40 on 20 elements and 5 attributes       3.6 MB   134 MB   1.02
//	3,000 chains of 2 on 50 elements and 20 attributes     12.1 MB  202 MB   1.03
//	200 chains of 10 on 50 attributes                      1.0 MB   24 MB    1.03
//	300 types of 60 attributes                             0.9 MB   12 MB    1.14
//	300 types of 60 elements                               1.1 MB   18 MB    0.92
//	3,000 types of 1 element                               0.7 MB   11 MB    0.97
//	5,000 empty types                                      0.8 MB   14 MB    0.92
//	2,000 types of 20 elements and 20 attributes           4.3 MB   64 MB    1.01
//	1,000 types with a group and an attribute group of 40  0.2 MB   11 MB    1.05
//	300 code lists of 200 values                           1.9 MB   21 MB    1.19
//	2,000 types with long documentation                    2.6 MB   18 MB    1.22
//	10,000 operations on one element                       1.8 MB   14 MB    1.01
//	50,000 of them, with an output each                    15.9 MB  87 MB    0.94
//	10,000 of them, with 1,000 bytes of documentation each 12.1 MB  24 MB    1.42
//	2,000 types that refer to a substitution group of 2,000 0.5 MB  62 MB    1.11
//	4,000 types that refer to one of 4,000                 1.0 MB   260 MB   0.99
//	3,000 types of 0..100 × 0..100 × 0..50, which it folds  0.87 MB  14 MB    1.01
//	100 types of 0..30 × 0..30 × 1..15                     0.06 MB  90 MB    1.28
//	50 types of 30 × 30 × 15 below a group of two          0.03 MB  63 MB    0.92
//
// A reference to the head of a substitution group becomes a choice of
// every member, and a leaf under two or more counted repeats about the
// product of their counts: peakPerSubstitute and peakPerExpandedUnit count
// them. Without these terms the estimate was 0.04 times the peak of 6,000
// members, and 0.01 times that of nested counts (tested, 2026-12-28).
//
// Go's default GOGC lets the heap grow to 16 times the sources for R0's
// shape, 25 times for chains of 3 and 53 times for chains of 20, but the
// soft memory limit collects that garbage before the pod runs out. Above
// maxLoadPeak, a quarter of the 1 GiB of spg-wsdl-validation, a document is
// refused before the compile.
const (
	peakPerSourceByte     = 13
	peakPerAnnotationByte = 3 // the library drops documentation, but the loader and the reader hold it
	peakPerParticle       = 120
	peakPerAttribute      = 84
	peakPerComplexType    = 800
	peakPerOperation      = 1000
	peakPerWSDLByte       = 2 // of the WSDL files outside their inline schemas
	peakPerSubstitute     = 15
	peakPerExpandedUnit   = 85
	maxLoadPeak           = 256 << 20
)

func estimatePeak(sourceBytes, annotation, wsdlBytes int64, t totals, operations int) int64 {
	p := peakPerSourceByte*(sourceBytes-annotation) + peakPerAnnotationByte*annotation +
		peakPerParticle*t.particles + peakPerAttribute*t.attributes + peakPerComplexType*t.types +
		peakPerOperation*int64(operations) + peakPerWSDLByte*wsdlBytes
	// The two terms of what the library expands can grow without bound.
	return p + int64(min(peakPerSubstitute*t.substitutes+peakPerExpandedUnit*t.expanded, 1<<40))
}

// scanned adds what a scanned source gives to the peak of the compile on
// its own, without its content models. Once that crosses maxLoadPeak the
// walk stops: the estimate of the whole load can only be higher, and a
// small file must not make the walk build and scan gigabytes of inline
// schemas first (design 3.3).
func (l *loader) scanned(s *schemaDoc) {
	l.peakFloor += peakPerSourceByte*(int64(len(s.data))-s.annotation) + peakPerAnnotationByte*s.annotation
	if l.peakFloor > maxLoadPeak && !l.stopped {
		l.stopped = true
		l.tooMuchMemory(l.peakFloor)
	}
}

// tooMuchMemory refuses a document whose load would need more memory than
// the validator has.
func (l *loader) tooMuchMemory(peak int64) {
	l.unusable(CodeDocumentUnsupported, l.root, 1, "the schemas need more memory than the validator has: loading them takes an estimated %d MiB, above the limit of %d MiB", peak>>20, maxLoadPeak>>20)
}

// The estimate of Bytes (design 3.11): the library keeps about 1.5 times the
// bytes of the sources, plus the content model of every complex type with
// the particles and attribute uses it inherits and the units it expands
// from nested counts; the operation tables and the names that a piece of
// the target is compared with keep about 750 bytes per operation. The
// message names added about 160 bytes to each: of 3,000 operations with a
// message each, every one kept 580 bytes instead of 420 (tested,
// 2026-12-29). TestBytesCalibrated compares the estimate with the heap of
// the whole *Document after runtime.GC() (Apple M4, go1.27.5, v0.7.8,
// 2026-12-29):
//
//	shape                                                 sources  kept     estimate/kept
//	1,000 units of R0's shape, 200 operations             1.1 MB   2.3 MB   0.97
//	the same in 200 files                                 1.1 MB   2.3 MB   0.99
//	4,900 units of R0's shape, 500 operations             5.2 MB   11.0 MB  0.94
//	3,000 types of 1 element, 3,000 operations            1.5 MB   4.6 MB   0.72
//	300 types of 60 attributes                            0.9 MB   1.4 MB   1.40
//	300 types of 60 elements                              1.1 MB   2.3 MB   1.33
//	250 chains of 20 on 100 elements and 30 attributes    3.0 MB   51.6 MB  0.93
//	2,000 chains of 3 on 10 elements and 3 attributes     2.8 MB   10.4 MB  0.93
//	200 chains of 10 on 50 attributes                     1.0 MB   6.8 MB   0.72
//	1,000 types with a group and an attribute group of 40 0.2 MB   5.5 MB   0.78
//	300 code lists of 200 values                          1.9 MB   4.3 MB   0.70
//	2,000 types with long documentation                   2.6 MB   2.3 MB   2.06
//	100 types of 0..30 × 0..30 × 1..15                    0.06 MB  82.0 MB  1.15
//	50 types of 30 × 30 × 15 below a group of two         0.03 MB  57.0 MB  0.83
//
// The library drops documentation, so a schema full of it is overestimated.
// Nested counts keep 61 and 84 bytes per expanded unit: without their term
// the estimate was 0.003 times what they keep. Substitution groups keep
// little of what they expand: 4,000 types that refer to a group of 4,000
// keep 3.4 MB, and the estimate is 0.57 times that.
// The coefficients of the design (2, 100 and 50, no operations) gave 0.90 to
// 2.73 over the same shapes.
const (
	bytesPerSourceByte = 1.5
	bytesPerParticle   = 70
	bytesPerAttribute  = 24
	bytesPerOperation  = 750
	bytesPerExpanded   = 70
	bytesIdleSession   = 64 << 10 // the engine keeps an idle session, about 20 KB typically
)

func estimateBytes(sourceBytes int64, t totals, operations int) int64 {
	return int64(bytesPerSourceByte*float64(sourceBytes)) + bytesPerParticle*t.particles + bytesPerAttribute*t.attributes +
		bytesPerOperation*int64(operations) + int64(min(bytesPerExpanded*t.expanded, 1<<40)) + bytesIdleSession
}

// operationCount counts the entries of the tables.
func operationCount(tables [3]table) int {
	n := 0
	for _, t := range tables {
		n += len(t.noParts)
		for _, ops := range t.byBody {
			n += len(ops)
		}
	}
	return n
}

// operationNames returns the names, the actions and the names of the input
// and output messages of the operations in every portType of the document,
// also those that no binding over HTTP serves or that no binding binds:
// Axis2 builds its operations from the portType and dispatches on such a
// name, action or message name in the target (decided, Andreas, 2026-12-28
// and 2026-12-29). The actions are the soapAction of every SOAP binding,
// whatever its transport, and the WS-Addressing actions of the input. An
// action with a "/" or a "?" is left out: no piece of a target holds
// either. Each maps to its marks. longest is the length of the longest.
func (l *loader) operationNames() (names map[string]pieceMark, longest int) {
	names = map[string]pieceMark{}
	add := func(s string, m pieceMark) {
		if s != "" && !strings.ContainsAny(s, "/?") {
			names[s] |= m
			longest = max(longest, len(s))
		}
	}
	// alias adds an action or a message name of the operation op, marked
	// only if op has another name: such a text names op itself.
	alias := func(op, s string) {
		var m pieceMark
		if s != op {
			m = markAlias
		}
		add(s, m)
	}
	for _, w := range l.wsdl {
		for _, pt := range w.portTypes {
			for _, po := range pt.operations {
				add(po.name, markName)
				alias(po.name, po.outMessage)
				if po.input != nil {
					alias(po.name, po.input.message.Local)
					eachInputAction(pt, po, func(s string) { alias(po.name, s) })
				}
			}
		}
		for _, b := range w.bindings {
			for _, bo := range b.operations {
				if bo.soap != nil {
					alias(bo.name, strings.TrimSpace(bo.soap.action))
				}
			}
		}
	}
	return names, longest
}

// pieceMark says what a text of the document is to a piece of the request
// target that equals it.
type pieceMark uint8

const (
	// markName: the text is the name of an operation.
	markName pieceMark = 1 << iota
	// markAlias: the text is an action or a message name of an operation
	// of another name. A text with both marks names no operation (decided,
	// Andreas, 2026-12-29): Axis2 looks it up as a name first, or as an
	// action first if the portType comes from an imported WSDL of another
	// namespace (tested, Axis2 1.6.4 and 2.0.2).
	markAlias
)

// hasErrors reports whether a finding is an error.
func hasErrors(fs []Finding) bool {
	return slices.ContainsFunc(fs, func(f Finding) bool { return f.Code != CodeDocumentUnchecked })
}

// replacedWarnings reports the imports whose location the validator does not
// read because it embeds the schema of the namespace (W3), and every policy
// that encrypts the body (W4), a header block, elements or their content.
func (l *loader) replacedWarnings() {
	for _, ref := range l.replaced {
		l.warn(ref.file, ref.line, "the %s location %s is not read: the validator uses its own schema of the namespace %s", ref.what(), quote(ref.location), quote(ref.namespace))
	}
	for _, w := range l.wsdl {
		for _, line := range w.encryptedBody {
			l.warn(w.path, line, "the policy encrypts the body: the validator refuses every request whose body is encrypted")
		}
		for _, line := range w.encryptedHeader {
			l.warn(w.path, line, "the policy encrypts a header block: the validator refuses every request with an encrypted header block")
		}
		for _, line := range w.encryptedElements {
			l.warn(w.path, line, "the policy encrypts elements: the validator refuses every request with encrypted data in the place of an element that the schemas declare")
		}
		for _, line := range w.encryptedContent {
			l.warn(w.path, line, "the policy encrypts the content of elements: the validator refuses every request with encrypted data in the place of content that the schemas declare")
		}
	}
}

// compile compiles the schemas of the document with the embedded ones that
// join and the generated rpc schemas (design 3.9). It returns the schemas
// and the bytes of every source, or nil with findings or a failure.
func (l *loader) compile(x *schemaIndex, gen []generated) (Schemas, int64) {
	sources := make([]Source, 0, len(x.embedded)+len(l.schemas)+len(gen))
	var b int64
	for _, w := range x.embedded {
		sources = append(sources, w.source())
		b += int64(len(w.data))
	}
	docs := make(map[string]*schemaDoc, len(l.schemas))
	for _, s := range l.schemas {
		sources = append(sources, Source{Name: s.name, Data: s.data, Refs: s.refs})
		docs[s.name] = s
		b += int64(len(s.data))
	}
	generatedBy := make(map[string]*generated, len(gen))
	for i := range gen {
		g := &gen[i]
		sources = append(sources, Source{Name: g.name, Data: g.data})
		generatedBy[g.name] = g
		b += int64(len(g.data))
	}
	schemas, err := CompileSchemas(sources)
	if err == nil {
		return schemas, b
	}
	errs, ok := errors.AsType[CompileErrors](err)
	if !ok {
		l.fail(fmt.Errorf("compile the schemas: %w", err))
		return nil, 0
	}
	l.compileFindings(errs, docs, generatedBy)
	return nil, 0
}

// compileFindings reports the errors of a compile. An error that blames the
// loader or the library is a failure of the loader, not a finding: the walk
// read every location and filled Refs, so a schema.read means that the
// library and the loader disagree.
func (l *loader) compileFindings(errs CompileErrors, docs map[string]*schemaDoc, gen map[string]*generated) {
	for _, e := range errs {
		if e.Failure {
			l.fail(errors.New("the XSD library failed to compile the schemas: " + e.Code))
			return
		}
	}
	for _, e := range errs {
		l.compileFinding(e, docs, gen)
	}
}

// compileFinding reports an error of the compile at its place in the
// document.
func (l *loader) compileFinding(e CompileError, docs map[string]*schemaDoc, gen map[string]*generated) {
	file, line := l.root, 0
	g := gen[e.Source]
	switch s := docs[e.Source]; {
	case s != nil:
		file = s.file
		if e.Line > 0 {
			line = s.fileLine(int64(e.Line))
		} else if s.name != s.file {
			line = s.line
		}
	case g != nil:
		o := g.at(e.Line)
		file, line = o.file, o.line
	}
	msg := clip(e.Message)
	switch {
	case e.Unsupported:
		l.add(CodeDocumentUnsupported, file, line, "the schema uses a feature that the validator does not support: %s", msg)
	case e.Limit:
		l.add(CodeDocumentUnsupported, file, line, "the schemas exceed a limit of the validator: %s", msg)
	case g != nil:
		l.add(CodeDocumentUnsupported, file, line, "the element that the validator generates for this rpc operation does not compile: %s", msg)
	case e.Code == "schema.duplicate":
		l.add(CodeDocumentInvalid, file, line, "the schema declares a component a second time: %s; if one file is reached under two paths, refer to it by one path", msg)
	default:
		l.add(CodeDocumentInvalid, file, line, "the schema is not valid: %s (%s)", msg, e.Code)
	}
}

// clip cuts a message of the library to 300 bytes.
func clip(s string) string {
	const most = 300
	if len(s) <= most {
		return s
	}
	n := most
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

// embeddedBytes is what the embedded schemas add to the bytes of a compile.
func embeddedBytes() int64 {
	var n int64
	for _, w := range wellKnownSchemas {
		n += int64(len(w.data))
	}
	return n
}

func newLoader(dir fs.FS, name string) *loader {
	return &loader{
		dir:         dir,
		root:        name,
		listings:    map[string]map[string]fs.DirEntry{},
		folded:      map[string]map[string]string{},
		seen:        map[Finding]bool{},
		files:       map[string]*file{},
		imported:    map[string]bool{},
		sources:     len(wellKnownSchemas),
		sourceBytes: embeddedBytes(),
	}
}

// loader is one load. It is not safe for concurrent use; every Load has its
// own.
type loader struct {
	dir      fs.FS
	root     string
	listings map[string]map[string]fs.DirEntry // by directory
	files    map[string]*file                  // by path

	queue    []*reference // references still to follow, in the order found
	deferred []*reference // imports whose location the walk could not use
	wsdl     []*wsdlFile  // the WSDL files, in the order walked
	schemas  []*schemaDoc // the schema sources, in the order found

	// imported holds the namespaces of the embedded schemas that a schema
	// imports. replaced holds the imports of such a namespace whose location
	// names a copy of the document: the embedded schema takes its place.
	imported map[string]bool
	replaced []*reference

	read        int64 // the bytes of the files read
	sourceBytes int64 // the bytes of the schema sources, the embedded ones included
	sources     int   // the schema sources, the embedded ones included
	peakFloor   int64 // the part of estimatePeak that the scanned sources give
	peak        int64 // estimatePeak of the whole load, once load has it
	wsdlBytes   int64 // the bytes of the WSDL files read, without the inline schemas they extract
	stopped     bool  // a limit of the whole document was crossed
	incomplete  bool  // a file or location of the closure cannot be used

	// folded holds, by directory, the names of its entries by their case
	// folded form, for the hint of a name that differs only in case.
	folded map[string]map[string]string

	// findings holds at most maxFindings-1 findings. dropped counts the
	// ones left out, and droppedCode is the code of the first one, an
	// error if any of them is.
	findings    []Finding
	seen        map[Finding]bool
	warnings    int // the warnings in findings
	dropped     int
	droppedCode string
	failure     error // a failure of the loader, not of the document
}

// fileState says what the walk found at a path.
type fileState uint8

const (
	fileRead      fileState = iota + 1 // data holds the file
	fileMissing                        // no file has exactly this name
	fileIrregular                      // a symbolic link, a pipe, a directory or another file that is not regular
	fileTooLarge                       // above maxFileBytes
	fileSkipped                        // not read: the files together crossed maxTotalBytes
)

// file is a path that the walk reached.
type file struct {
	path  string
	state fileState
	// detail is, for fileMissing, a name of the directory that differs only
	// in case, and for fileIrregular what the path names.
	detail string
	data   []byte

	root     rootKind
	rootName string // the root element as {namespace}local
	rootLine int
	tns      string // the targetNamespace of the root element

	walked bool       // walked as a WSDL file
	schema *schemaDoc // the source, once scanned as a schema document
}

// refKind is the element of a reference.
type refKind uint8

const (
	refWSDLImport refKind = iota + 1
	refImport
	refInclude
	refRedefine
)

// reference is a location in the document.
type reference struct {
	kind         refKind
	file         string     // the file that holds it
	line         int        // in file
	from         *schemaDoc // the source whose Refs get the location; nil for wsdl:import
	namespace    string
	hasNamespace bool
	location     string // white space collapsed, as the library passes it
	refusal      string // why the location cannot be read, for an import of 3.4 step 4 or 5
}

// what names the element of a reference in a message.
func (r *reference) what() string {
	switch r.kind {
	case refWSDLImport:
		return "wsdl:import"
	case refImport:
		return "xs:import"
	case refInclude:
		return "xs:include"
	default:
		return "xs:redefine"
	}
}

// walk reads the named file and every file it refers to.
func (l *loader) walk() {
	if !fs.ValidPath(l.root) || l.root == "." {
		l.unusable(CodeDocumentInvalid, l.root, 0, "the name %s is no path of a file", quote(l.root))
		return
	}
	f := l.reach(l.root, nil)
	if f.state != fileRead || f.root == rootUnread {
		return
	}
	switch f.root {
	case rootWSDL:
		l.walkWSDL(f)
	case rootWSDL20:
		l.unusable(CodeDocumentUnsupported, f.path, f.rootLine, "the document is WSDL 2.0, which the validator does not support: convert the document to WSDL 1.1")
	default:
		l.unusable(CodeDocumentInvalid, f.path, f.rootLine, "the root element is %s, not wsdl:definitions", quote(f.rootName))
	}
	for len(l.queue) > 0 && !l.stopped && l.failure == nil {
		ref := l.queue[0]
		l.queue = l.queue[1:]
		l.follow(ref)
	}
	l.finish()
}

// follow resolves a reference and reads what it names (design 3.4).
func (l *loader) follow(ref *reference) {
	if (ref.kind == refInclude || ref.kind == refRedefine) && ref.location == "" {
		// The library would ask the resolver for "", which no file is.
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the %s has no schemaLocation, or an empty one: name the schema file", ref.what())
		return
	}
	// An empty or blank location of an xs:import counts as none: the scan
	// blanks it in the bytes of the compile (blankEmptyLocations).
	if ref.kind != refInclude && ref.kind != refRedefine {
		switch w := wellKnownFor(ref.namespace); {
		case ref.namespace == nsXSD:
			// XML Schema itself: the library knows its types, and the stub
			// for {XSD}schema joins only on a reference to it (SEC V5).
			if ref.kind == refImport && ref.location != "" {
				l.setRef(ref, ByNamespace)
			}
			return
		case w != nil:
			// The embedded schema stands for the namespace, whatever the
			// location: a copy of the document is not read.
			l.imported[w.namespace] = true
			if ref.kind == refImport && ref.location != "" {
				l.setRef(ref, w.name)
			}
			if ref.location != "" && !slices.Contains(w.locations, ref.location) {
				l.replaced = append(l.replaced, ref)
			}
			return
		}
	}
	if ref.location == "" {
		// An import without a location: the library takes the namespace
		// from another source. An include or a redefine without one, and
		// a wsdl:import without one, have a finding of their own.
		return
	}
	p, refusal := resolveLocation(ref.file, ref.location)
	if refusal != "" {
		if ref.kind == refImport {
			ref.refusal = refusal
			l.deferred = append(l.deferred, ref)
			return
		}
		l.refused(ref, refusal)
		return
	}
	f := l.reach(p, ref)
	switch f.state {
	case fileMissing:
		if ref.kind == refImport {
			l.deferred = append(l.deferred, ref)
			return
		}
		l.missing(ref, f, "")
		return
	case fileIrregular:
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the %s location %s names %s, which is not a regular file", ref.what(), quote(ref.location), f.detail)
		return
	case fileTooLarge, fileSkipped:
		return
	}
	if f.root == rootUnread {
		return // the reader refused the file before its root element
	}
	if ref.kind == refWSDLImport {
		l.followWSDLImport(ref, f)
		return
	}
	switch f.root {
	case rootSchema:
		if ref.kind == refImport && ref.namespace != f.tns {
			l.importMismatch(ref, f)
			return
		}
		if l.scanFile(f, ref) {
			l.setRef(ref, f.schema.name)
			if ref.kind == refImport {
				f.schema.imported = true
			} else {
				ref.from.includes = append(ref.from.includes, f.schema)
			}
		}
	case rootOldSchema:
		l.oldSchema(f.path, f.rootLine)
	default:
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the %s location %s names a file whose root element is %s, not xs:schema", ref.what(), quote(ref.location), quote(f.rootName))
	}
}

// followWSDLImport reads the target of a wsdl:import: a WSDL file or a
// schema document whose target namespace is the namespace of the import
// (WS-I BP R2005).
func (l *loader) followWSDLImport(ref *reference, f *file) {
	switch f.root {
	case rootWSDL:
		l.walkWSDL(f)
	case rootSchema:
		if l.scanFile(f, ref) {
			f.schema.imported = true
		}
	case rootWSDL20:
		l.unusable(CodeDocumentUnsupported, f.path, f.rootLine, "the document is WSDL 2.0, which the validator does not support: convert the document to WSDL 1.1")
		return
	case rootOldSchema:
		l.oldSchema(f.path, f.rootLine)
		return
	default:
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the wsdl:import location %s names a file whose root element is %s, neither wsdl:definitions nor xs:schema", quote(ref.location), quote(f.rootName))
		return
	}
	if ref.hasNamespace && ref.namespace != f.tns {
		l.add(CodeDocumentInvalid, ref.file, ref.line, "the wsdl:import names the namespace %s, but %s has the target namespace %s", quote(ref.namespace), quote(f.path), quote(f.tns))
	}
}

// importMismatch reports an xs:import of a file of another target namespace
// (XML Schema 1.0, 4.2.3), as I9 does for wsdl:import.
func (l *loader) importMismatch(ref *reference, f *file) {
	ns := "names no namespace"
	if ref.namespace != "" {
		ns = "names the namespace " + quote(ref.namespace)
	}
	tns := "has no target namespace"
	if f.tns != "" {
		tns = "has the target namespace " + quote(f.tns)
	}
	l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the xs:import %s, but %s %s", ns, quote(f.path), tns)
}

// finish decides about the imports whose location the walk could not use,
// and finds the components declared twice.
func (l *loader) finish() {
	if l.stopped || l.failure != nil {
		return // the walk did not read every file
	}
	// The location of an import is a hint (decided, Andreas, 2026-12-28): if
	// a schema of the document holds the namespace, the library takes it
	// from there. The scan of references refuses every reference that
	// resolves to nothing, so no gap opens.
	held := map[string]bool{}
	for _, s := range l.schemas {
		held[s.targetNamespace] = true
	}
	for _, ref := range l.deferred {
		switch {
		case held[ref.namespace]:
			l.setRef(ref, ByNamespace)
		case ref.refusal != "":
			l.refused(ref, ref.refusal)
		default:
			l.missing(ref, l.files[l.resolved(ref)], ", and no schema of the document holds the namespace "+quote(ref.namespace))
		}
	}
	l.duplicates()
}

// resolved returns the path of a reference whose location the walk read.
func (l *loader) resolved(ref *reference) string {
	p, _ := resolveLocation(ref.file, ref.location)
	return p
}

// refused reports a location that the loader does not read.
func (l *loader) refused(ref *reference, refusal string) {
	hint := "copy the schema next to the WSDL and refer to it with a relative location"
	switch {
	case ref.kind == refWSDLImport:
		hint = "copy the file next to the WSDL and refer to it with a relative location"
	case ref.namespace == nsXML:
		hint = "copy xml.xsd next to the WSDL and refer to it with a relative location"
	case refusal == refusalReserved:
		hint = "rename the file"
	}
	l.unusable(CodeDocumentUnsupported, ref.file, ref.line, "the %s location %s %s: %s", ref.what(), quote(ref.location), refusal, hint)
}

// missing reports a location that names no file.
func (l *loader) missing(ref *reference, f *file, more string) {
	if f != nil && f.detail != "" {
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the %s location %s differs in case from the file %s%s", ref.what(), quote(ref.location), quote(f.detail), more)
		return
	}
	l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the %s location %s names no file%s", ref.what(), quote(ref.location), more)
}

// oldSchema reports a schema in a namespace of XML Schema before 2001.
func (l *loader) oldSchema(file string, line int) {
	l.unusable(CodeDocumentUnsupported, file, line, "the schema uses a namespace of XML Schema before the recommendation: convert it to XML Schema 1.0")
}

// setRef maps the location of a reference to a Source Name in the Refs of
// its source.
func (l *loader) setRef(ref *reference, name string) {
	s := ref.from
	if s == nil {
		return
	}
	if s.refs == nil {
		s.refs = map[string]string{}
	}
	if old, ok := s.refs[ref.location]; ok && old != name {
		l.unusable(CodeDocumentInvalid, ref.file, ref.line, "the location %s stands for two schema documents in one schema", quote(ref.location))
		return
	}
	s.refs[ref.location] = name
}

// duplicates finds messages, port types and bindings that are declared
// twice, and reports the second.
func (l *loader) duplicates() {
	type first struct {
		file string
		line int
	}
	kinds := []struct {
		what string
		seen map[string]first
	}{{"message", map[string]first{}}, {"portType", map[string]first{}}, {"binding", map[string]first{}}}
	check := func(k int, n xml.Name, file string, line int) {
		if n.Local == "" {
			return // a finding of its own
		}
		name := expanded(n)
		if f, ok := kinds[k].seen[name]; ok {
			l.add(CodeDocumentInvalid, file, line, "the %s %s is declared a second time; the first is in %s at line %d", kinds[k].what, quote(name), f.file, f.line)
			return
		}
		kinds[k].seen[name] = first{file, line}
	}
	for _, w := range l.wsdl {
		for _, m := range w.messages {
			check(0, m.name, w.path, m.line)
		}
		for _, p := range w.portTypes {
			check(1, p.name, w.path, p.line)
		}
		for _, b := range w.bindings {
			check(2, b.name, w.path, b.line)
		}
	}
}

// reach returns the file at a path, read once. via is the reference that
// reaches it first, nil for the named file.
func (l *loader) reach(p string, via *reference) *file {
	if f, ok := l.files[p]; ok {
		return f
	}
	f := &file{path: p}
	l.files[p] = f
	if l.stopped {
		f.state = fileSkipped
		return f
	}
	info, err := l.entry(f)
	if err != nil {
		l.fail(fmt.Errorf("read %s: %w", p, err))
		f.state = fileSkipped
		return f
	}
	if f.state == fileMissing || f.state == fileIrregular {
		if via == nil {
			if f.state == fileMissing {
				l.unusable(CodeDocumentInvalid, p, 0, "the file does not exist")
			} else {
				l.unusable(CodeDocumentInvalid, p, 0, "the file is %s, not a regular file", f.detail)
			}
		}
		return f
	}
	where, line := p, 1
	if via != nil {
		where, line = via.file, via.line
	}
	if info.Size() > maxFileBytes {
		f.state = fileTooLarge
		l.unusable(CodeDocumentUnsupported, where, line, "%s has more than 64 MiB, a limit of the validator", quote(p))
		return f
	}
	if l.read+info.Size() > maxTotalBytes {
		f.state = fileSkipped
		l.stopped = true
		l.unusable(CodeDocumentUnsupported, where, line, "with %s the files of the document have more than 256 MiB, a limit of the validator", quote(p))
		return f
	}
	data, err := readFile(l.dir, p, info.Size())
	switch {
	case err != nil:
		l.fail(fmt.Errorf("read %s: %w", p, err))
		f.state = fileSkipped
		return f
	case int64(len(data)) > maxFileBytes:
		f.state = fileTooLarge
		l.unusable(CodeDocumentUnsupported, where, line, "%s has more than 64 MiB, a limit of the validator", quote(p))
		return f
	case l.read+int64(len(data)) > maxTotalBytes:
		f.state = fileSkipped
		l.stopped = true
		l.unusable(CodeDocumentUnsupported, where, line, "with %s the files of the document have more than 256 MiB, a limit of the validator", quote(p))
		return f
	}
	l.read += int64(len(data))
	f.state, f.data = fileRead, data
	l.readRoot(f)
	return f
}

// readFile reads a file, at most one byte more than maxFileBytes.
func readFile(dir fs.FS, p string, size int64) ([]byte, error) {
	f, err := dir.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	b.Grow(int(min(max(size, 0), maxFileBytes) + 1))
	_, err = b.ReadFrom(io.LimitReader(f, maxFileBytes+1))
	return b.Bytes(), err
}

// entry checks that p names a regular file by its exact name (design 3.1).
// Every directory on the way and the file itself must be listed under
// exactly the names of p, and none may be a symbolic link: macOS opens
// Common.xsd for common.xsd, and the pod would not. It sets f.state to
// fileMissing or fileIrregular, or returns what fs.Lstat says.
func (l *loader) entry(f *file) (fs.FileInfo, error) {
	if f.path == "." {
		f.state, f.detail = fileIrregular, "the directory of the document"
		return nil, nil
	}
	dir := "."
	names := strings.Split(f.path, "/")
	for i, name := range names {
		list, err := l.list(dir)
		if errors.Is(err, fs.ErrNotExist) {
			f.state = fileMissing
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		e, ok := list[name]
		if !ok {
			f.state = fileMissing
			f.detail = l.sameButCase(dir, name)
			return nil, nil
		}
		last := i == len(names)-1
		switch t := e.Type(); {
		case !last && t.IsDir():
			dir = path.Join(dir, name)
			continue
		case !last && t&fs.ModeSymlink == 0:
			f.state = fileMissing // a file where a directory should be
			return nil, nil
		case last && t.IsRegular():
		default:
			f.state, f.detail = fileIrregular, kindOf(t)
			return nil, nil
		}
	}
	info, err := fs.Lstat(l.dir, f.path)
	if errors.Is(err, fs.ErrNotExist) {
		f.state = fileMissing
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.state, f.detail = fileIrregular, kindOf(info.Mode().Type())
		return nil, nil
	}
	return info, nil
}

// list returns the entries of a directory by name, read once.
func (l *loader) list(dir string) (map[string]fs.DirEntry, error) {
	if m, ok := l.listings[dir]; ok {
		return m, nil
	}
	entries, err := fs.ReadDir(l.dir, dir)
	if err != nil {
		return nil, err
	}
	m := make(map[string]fs.DirEntry, len(entries))
	for _, e := range entries {
		m[e.Name()] = e
	}
	l.listings[dir] = m
	return m, nil
}

// sameButCase returns the path of an entry of a listed directory whose name
// differs from name only in case, the least of them if there are several,
// or "". The index of folded names is built once per directory, so that
// many missing names cost no scan of the listing each.
func (l *loader) sameButCase(dir, name string) string {
	index, ok := l.folded[dir]
	if !ok {
		index = map[string]string{}
		for n := range l.listings[dir] {
			k := foldCase(n)
			if old, ok := index[k]; !ok || n < old {
				index[k] = n
			}
		}
		l.folded[dir] = index
	}
	n, ok := index[foldCase(name)]
	if !ok {
		return ""
	}
	return path.Join(dir, n)
}

// foldCase maps every rune to the least rune of its case folding orbit, so
// that two strings have the same form exactly if strings.EqualFold holds.
func foldCase(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		b.WriteRune(least)
	}
	return b.String()
}

// kindOf names a file that is not regular.
func kindOf(t fs.FileMode) string {
	switch {
	case t&fs.ModeSymlink != 0:
		return "a symbolic link"
	case t&fs.ModeNamedPipe != 0:
		return "a named pipe"
	case t.IsDir():
		return "a directory"
	default:
		return "a special file"
	}
}

// refusalReserved is the refusal of a path that could stand for a source of
// the validator: "<path>#<n>" names an inline schema and "spg:<name>" an
// embedded or generated one.
const refusalReserved = "names a path with \"#\" or that starts with \"spg:\", which the validator reserves for its own schemas"

// refusalAbove is the refusal of a location above the directory of the
// loader. The loader cannot tell a location that leaves the input from one
// that names a missing file above the files that spg found, so it names
// both.
const refusalAbove = "names a file that the bundle does not carry, such as one outside the input of the resource that names the document, behind a link, in another letter case or missing"

// resolveLocation returns the path that a location names, relative to the
// file that holds it, or why the loader does not read it (design 3.4, steps
// 4 and 5). Nothing above the directory of the loader is read, which holds
// the files that the bundle carries for the document, and nothing from the
// network.
func resolveLocation(file, location string) (p, refusal string) {
	if strings.ContainsRune(location, '\\') {
		return "", "holds a backslash"
	}
	u, err := url.Parse(location)
	switch {
	case err != nil:
		return "", "is no valid URI reference"
	case u.Scheme != "" || u.Opaque != "":
		return "", "has a scheme"
	case u.Host != "" || u.User != nil:
		return "", "names a host"
	case u.RawQuery != "" || u.ForceQuery:
		return "", "has a query"
	case u.Fragment != "" || strings.Contains(location, "#"):
		return "", "has a fragment"
	case strings.HasPrefix(u.Path, "/"):
		return "", "is an absolute path"
	case strings.ContainsFunc(u.Path, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return "", "is no valid URI reference"
	case strings.ContainsRune(u.Path, '\\'):
		return "", "holds a backslash" // percent-encoded as %5C
	}
	p = path.Join(path.Dir(file), u.Path)
	if !fs.ValidPath(p) {
		return "", refusalAbove
	}
	if strings.Contains(p, "#") || strings.HasPrefix(p, "spg:") {
		return "", refusalReserved
	}
	return p, ""
}

// maxFindings bounds the findings of a load, the last of which then says
// how many more were left out. A file of 34 MB can hold two million
// findings, which would keep 281 MB.
const maxFindings = 1000

// leftOut is the last finding of a load that reached maxFindings. It has
// the code of the first finding it stands for, an error if one of them is,
// and line 0: it speaks of the load, not of a line.
func (l *loader) leftOut() Finding {
	msg := "1 more finding is left out"
	if l.dropped > 1 {
		msg = fmt.Sprintf("%d more findings are left out", l.dropped)
	}
	return Finding{Code: l.droppedCode, File: l.root, Message: msg + ": correct the other findings and load the document again"}
}

// add records a finding once. Beyond maxFindings-1 it counts the finding
// instead, but an error still takes the place of a warning, so that a load
// with errors never passes.
func (l *loader) add(code, file string, line int, format string, args ...any) {
	f := Finding{Code: code, File: file, Line: line, Message: fmt.Sprintf(format, args...)}
	if l.seen[f] {
		return
	}
	warning := code == CodeDocumentUnchecked
	if len(l.findings) < maxFindings-1 {
		l.seen[f] = true
		l.findings = append(l.findings, f)
		if warning {
			l.warnings++
		}
		return
	}
	if !warning && l.warnings > 0 {
		i := slices.IndexFunc(l.findings, func(f Finding) bool { return f.Code == CodeDocumentUnchecked })
		delete(l.seen, l.findings[i])
		l.findings[i], f = f, l.findings[i]
		l.seen[l.findings[i]] = true
		l.warnings--
	}
	if l.dropped == 0 || l.droppedCode == CodeDocumentUnchecked && f.Code != CodeDocumentUnchecked {
		l.droppedCode = f.Code
	}
	l.dropped++
}

// unusable records a finding about a file or a location that the walk
// cannot use. The closure is then incomplete, and the checks of references
// and operations would report what is only missing.
func (l *loader) unusable(code, file string, line int, format string, args ...any) {
	l.incomplete = true
	l.add(code, file, line, format, args...)
}

// warn records a DOCUMENT_UNCHECKED finding.
func (l *loader) warn(file string, line int, format string, args ...any) {
	l.add(CodeDocumentUnchecked, file, line, format, args...)
}

// fail records a failure of the loader; the first one counts.
func (l *loader) fail(err error) {
	if l.failure == nil {
		l.failure = err
	}
}

// sortFindings puts the errors first and the warnings after them, each in
// the order of file and line, and drops duplicates. internal/oas keeps the
// order found; this order lets Position name the first line of the first
// file.
func sortFindings(fs []Finding) []Finding {
	warning := func(f Finding) int {
		if f.Code == CodeDocumentUnchecked {
			return 1
		}
		return 0
	}
	out := slices.SortedStableFunc(slices.Values(fs), func(a, b Finding) int {
		return cmp.Or(
			cmp.Compare(warning(a), warning(b)),
			strings.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			strings.Compare(a.Code, b.Code),
			strings.Compare(a.Message, b.Message),
		)
	})
	return slices.Compact(out)
}

// collapse trims XML white space and turns every inner run of it into one
// space, as the library does with the attributes of a schema.
func collapse(s string) string {
	return strings.Join(xmlFields(s), " ")
}

// xmlFields splits s at runs of XML white space: space, tab, line feed and
// carriage return. strings.Fields would split at Unicode spaces too.
func xmlFields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' })
}

// quote quotes a value of the document for a message, cut to 200 bytes.
func quote(s string) string {
	const most = 200
	if len(s) <= most {
		return strconv.Quote(s)
	}
	n := most
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strconv.Quote(s[:n]) + "..."
}

// expanded writes a name as {namespace}local, or local without a namespace.
func expanded(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return "{" + n.Space + "}" + n.Local
}
