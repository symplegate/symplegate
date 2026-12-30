package oas

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"go.yaml.in/yaml/v4"
)

// The codes of a finding about a document (spec 010, The same check in the
// pipeline).
const (
	CodeDocumentInvalid     = "API_DOCUMENT_INVALID"
	CodeDocumentUnsupported = "DOCUMENT_UNSUPPORTED"
	CodeDocumentUnchecked   = "DOCUMENT_UNCHECKED"
)

// Finding is a problem of a document, for gwr validate and for the line of a
// load that failed.
type Finding struct {
	Code    string // API_DOCUMENT_INVALID, DOCUMENT_UNSUPPORTED, DOCUMENT_UNCHECKED
	File    string // relative to dir
	Line    int    // 0 if unknown
	Message string // never more than one sentence; may quote the document, never a request
}

// LoadError is a document that cannot be used. Findings holds every error
// that the load found, then its warnings.
type LoadError struct{ Findings []Finding }

// Error gives the message of the first finding.
func (e *LoadError) Error() string {
	if len(e.Findings) == 0 {
		return "the document cannot be used"
	}
	return e.Findings[0].Message
}

// Position gives the place of the first finding, for the line of a document
// that failed (internal/extproc).
func (e *LoadError) Position() (file string, line int) {
	if len(e.Findings) == 0 {
		return "", 0
	}
	return e.Findings[0].File, e.Findings[0].Line
}

// Document is a loaded OpenAPI document with its compiled bodies. It never
// changes after Load and is safe for concurrent use.
type Document struct {
	doc      *openapi3.T
	bodies   *bodies
	patterns patterns                      // of the parameters
	routes   map[string]*openapi3.PathItem // the paths in the form a URL has
	names    map[string]string             // the path as the document writes it, where it differs from its route
	version  string
	size     int64
	warnings []Finding

	// The directory is kept for the lines of the warnings, which Warnings
	// takes from a second load.
	dir   fs.FS
	name  string
	lines sync.Once

	// The checkers by base path. A request reads one without a lock; a
	// build holds up only the requests of its own base path (Checker).
	checkers sync.Map // string to *checkerOnce
}

// checkerOnce is the checker of one base path, built once.
type checkerOnce struct {
	once sync.Once
	c    *Checker
	err  error
}

// buildHook, if set, runs at the start of each build of a checker: a test
// holds a build up with it.
var buildHook func(basePath string)

// maxVersion is the length that Version keeps of info.version; the library
// cuts it again for its lines.
const maxVersion = 256

// Version gives info.version, cut to 256 bytes.
func (d *Document) Version() string { return d.version }

// Bytes estimates the memory that the document holds: the parsed document,
// its compiled bodies and one router.
func (d *Document) Bytes() int64 { return d.size }

// Warnings gives the DOCUMENT_UNCHECKED findings, for gwr validate. The
// first call loads the document again with the lines of its elements, which
// the normal load leaves out to stay lean; without its directory the
// findings have no line.
func (d *Document) Warnings() []Finding {
	d.lines.Do(func() {
		if len(d.warnings) == 0 || d.dir == nil {
			return
		}
		_, lined, err := load(d.dir, d.name, true)
		if err != nil {
			return
		}
		var warnings []Finding
		for _, f := range lined {
			if f.Code == CodeDocumentUnchecked {
				warnings = append(warnings, f)
			}
		}
		if len(warnings) == len(d.warnings) {
			d.warnings = warnings
		}
	})
	return slices.Clone(d.warnings)
}

// Is reports whether a file is an OpenAPI document: a JSON or YAML file whose
// top level has the key openapi. It reads only files named .json, .yaml or
// .yml; Load reads any name.
func Is(dir fs.FS, name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".json", ".yaml", ".yml":
	default:
		return false
	}
	data, err := fs.ReadFile(dir, name)
	if err != nil {
		return false
	}
	top, ok := topLevel(data)
	if !ok {
		return false
	}
	_, ok = top["openapi"]
	return ok
}

// Load reads a document and the files it refers to from dir, which is the
// @<digest> directory and nothing else. A document that cannot be used gives
// a *LoadError.
//
// The load leaves out the lines of the elements, which take time and memory.
// A document with errors is loaded once more with them, for the findings.
func Load(dir fs.FS, name string) (*Document, error) {
	d, findings, err := load(dir, name, false)
	if err != nil {
		return nil, err
	}
	if hasErrors(findings) {
		if _, lined, err := load(dir, name, true); err == nil && hasErrors(lined) {
			findings = lined
		}
		return nil, &LoadError{Findings: findings}
	}
	d.dir, d.name = dir, name
	return d, nil
}

func hasErrors(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Code != CodeDocumentUnchecked })
}

// load reads, checks and prepares a document. The findings come errors
// first; with an error among them the document is nil. err is a failure of
// load itself.
func load(dir fs.FS, name string, origins bool) (*Document, []Finding, error) {
	data, err := fs.ReadFile(dir, name)
	if err != nil {
		return nil, []Finding{{Code: CodeDocumentInvalid, File: name, Message: fmt.Sprintf("The file %s cannot be read.", name)}}, nil
	}
	r := newReader(dir, name)
	r.read(name, data)
	var f findings
	data, ok := r.version(&f, data)
	if !ok {
		return nil, f.sorted(), nil
	}
	r.data = data

	// The library reads const: null as no const; only the lines of the
	// elements keep a trace of it (constNull). A 3.1 document whose files
	// may hold one is read with them.
	if !origins && r.minor == "1" && r.constNull {
		origins = true
	}
	l := r.loader(origins)
	doc, err := l.LoadFromURI(r.rootURL)
	if err != nil {
		f.add(r.loadFinding(err))
		return nil, f.sorted(), nil
	}
	if !origins && r.minor == "1" && r.constNull { // found in another file
		return load(dir, name, true)
	}

	// The other checks need a valid document.
	if f.errors = r.validate(doc); len(f.errors) > 0 {
		return nil, f.sorted(), nil
	}
	f.errors = r.unsupported(doc)
	f.warnings = r.unchecked(doc)
	f.errors = append(f.errors, r.rewrite(doc)...)
	routes, names, problems := r.routePaths(doc)
	f.errors = append(f.errors, problems...)
	// newBodies runs even after findings, so that one load reports them
	// all; unsupported has cleared the patterns that it reported.
	b, bodyFindings, err := newBodies(doc, len(r.schemas))
	if err != nil {
		return nil, nil, err
	}
	for _, bf := range bodyFindings {
		bf.File = r.relative(bf.File)
		f.add(bf)
	}
	if len(f.errors) > 0 {
		return nil, f.sorted(), nil
	}
	parameterSchemas(doc)

	d := &Document{
		doc:      doc,
		bodies:   b,
		patterns: parameterPatterns(doc),
		routes:   routes,
		names:    names,
		warnings: f.warnings,
	}
	if doc.Info != nil {
		d.version = cut(doc.Info.Version, maxVersion)
	}
	// The router for the servers of the document is built now: most
	// configurations use it, and its errors belong to the load.
	if _, err := d.Checker(""); err != nil {
		f.add(Finding{Code: CodeDocumentInvalid, File: name, Message: sentence("The paths of the document cannot be routed: " + err.Error())})
		return nil, f.sorted(), nil
	}
	d.size = estimate(r.bytes, len(r.schemas)+b.added)
	if origins {
		d.size = d.size * originsPercent / 100
	}
	d.size += extraRoutes(doc) + foldedRoutes(doc)
	return d, f.sorted(), nil
}

// findings collects the findings of one load: errors and warnings apart, in
// the order found, each once.
type findings struct {
	errors, warnings []Finding
}

func (f *findings) add(x Finding) {
	if x.Code == CodeDocumentUnchecked {
		f.warnings = append(f.warnings, x)
	} else {
		f.errors = append(f.errors, x)
	}
}

func (f *findings) sorted() []Finding {
	var out []Finding
	seen := map[Finding]bool{}
	for _, x := range slices.Concat(f.errors, f.warnings) {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// The terms of estimate, fitted to the heap that TestLoadMemory measured:
// a loaded document with its compiled bodies and one router. The bytes of
// the files alone gave 20 to 96 bytes per byte; the schemas are most of
// it, about 2.8 KB each. The estimate came within 0.77 to 1.29 times the
// measure for generated documents of 0.3 KB to 1.8 MB, YAML and JSON, with
// shared and inline schemas. Bytes counts the router of the document's own
// servers: one route per path is in the terms above, and each further base
// path adds a route per path, of 2.3 KB and 1.7 KB more per variable of the
// path (measured 2.3 KB for /p1, 3.5 to 4.1 KB for /r1/{id}). The router in
// another case (foldedRouter) holds a route per path and server again.
const (
	bytesPerByte     = 6
	bytesPerSchema   = 2800
	bytesPerRoute    = 2300
	bytesPerVariable = 1700
	bytesFixed       = 8 << 10
	// A 3.1 document with const: null keeps the lines of its elements,
	// which took 1.37 to 1.40 times the memory.
	originsPercent = 140
)

// estimate gives the memory that a document holds from the dense bytes of
// its files and the number of its schemas.
func estimate(read int64, schemas int) int64 {
	return bytesFixed + bytesPerByte*read + bytesPerSchema*int64(schemas)
}

// cut shortens s to at most n bytes of valid UTF-8.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// sentence makes one sentence of a text from a library: one line, at most
// 500 bytes, with a full stop.
func sentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = cut(strings.ToValidUTF8(s, "\uFFFD"), 500)
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// quote quotes a value of the document for a message, cut to 100 bytes.
func quote(s string) string {
	if len(s) > 100 {
		return strconv.Quote(cut(s, 100)) + "…"
	}
	return strconv.Quote(s)
}

// ---- reading ----

// vroot is the virtual directory in which the loader sees the document: a
// name that is neither a group nor a digest, so that no reference written
// for the real directory can name it.
const vroot = "/@doc"

// escapeMark is the Opaque of a URL that JoinFunc made for a reference that
// leaves the directory.
const escapeMark = "gwr-escape:"

// reader is the only way the loader reads files (spec 010, Documents): from
// dir, the paths that the root and its relative references give, and
// nothing else. One reader serves one load in one goroutine.
type reader struct {
	dir     fs.FS
	root    string
	rootURL *url.URL
	data    []byte // the root file, its version as the library knows it
	allowed map[string]bool
	escapes []escape
	files   []readFile // in the order read
	bytes   int64
	schemas []*openapi3.Schema           // every schema of the document, from validate
	minor   string                       // of the version: "0" for 3.0, "1" for 3.1
	warned  map[*openapi3.MediaType]bool // the media types that unchecked has seen
	dropped map[*openapi3.Encoding]bool  // the encodings that lost a header with a reference, from validate
	// constNull is set once a file read may hold const: null.
	constNull bool
}

type readFile struct {
	name string
	data []byte
}

// escape is a reference that leaves the directory: the file that holds it
// and the reference as written.
type escape struct{ from, ref string }

func newReader(dir fs.FS, name string) *reader {
	u := &url.URL{Path: vroot + "/" + name}
	return &reader{dir: dir, root: name, rootURL: u, allowed: map[string]bool{u.Path: true}, warned: map[*openapi3.MediaType]bool{}}
}

func (r *reader) read(name string, data []byte) {
	r.files = append(r.files, readFile{name, data})
	r.bytes += dense(data)
	r.constNull = r.constNull || constNullRE.Match(data)
}

// constNullRE finds a key const with a null value, in YAML or JSON, also
// in a file with CRLF line ends: $ matches only before \n. It may find more,
// e.g. a const whose value is on the next lines, which only costs the lines
// of the elements.
var constNullRE = regexp.MustCompile(`(?m)\bconst["']?[ \t]*:[ \t]*(?:null|Null|NULL|~)?[ \t]*(?:$|[\r,}\]#])`)

// dense counts the bytes of a file that carry content: not the white space
// that indents and ends lines, nor the quotes and commas of JSON. The same
// document in YAML and in indented JSON has about as many.
func dense(data []byte) int64 {
	n := int64(len(data))
	for _, c := range data {
		switch c {
		case ' ', '\t', '\n', '\r', '"', ',':
			n--
		}
	}
	return n
}

// loader makes the loader of one load. Its reader refuses before its cache
// answers, so an absolute reference never reaches a file that only a
// relative one may name.
func (r *reader) loader(origins bool) *openapi3.Loader {
	l := openapi3.NewLoader()
	l.IncludeOrigin = origins
	l.JoinFunc = r.join
	cached := openapi3.URIMapCachePerLoader(r.readFS)
	l.ReadFromURIFunc = func(l *openapi3.Loader, u *url.URL) ([]byte, error) {
		if err := r.allow(u); err != nil {
			return nil, err
		}
		return cached(l, u)
	}
	return l
}

// join resolves a relative reference against the file that holds it, as
// the library does, and marks a reference that leaves the directory. The
// library calls it for every relative file reference; absolute ones bypass
// it and are refused unless a relative one named the same file.
func (r *reader) join(base, rel *url.URL) *url.URL {
	if base == nil || !strings.HasPrefix(base.Path, vroot+"/") {
		return r.escaped("", rel)
	}
	dir := path.Dir(base.Path)
	depth := strings.Count(strings.TrimPrefix(dir, vroot), "/")
	for _, seg := range strings.Split(rel.Path, "/") {
		switch seg {
		case "", ".":
		case "..":
			if depth--; depth < 0 {
				return r.escaped(strings.TrimPrefix(base.Path, vroot+"/"), rel)
			}
		default:
			depth++
		}
	}
	out := *base
	out.Path, out.RawPath = path.Join(dir, rel.Path), ""
	r.allowed[out.Path] = true
	return &out
}

func (r *reader) escaped(from string, rel *url.URL) *url.URL {
	ref := *rel
	ref.Fragment, ref.RawFragment = "", ""
	r.escapes = append(r.escapes, escape{from: from, ref: ref.String()})
	return &url.URL{Opaque: escapeMark + strconv.Itoa(len(r.escapes)-1)}
}

// refusedError is a reference that the reader refuses. It holds only what
// the document wrote.
type refusedError struct {
	ref  string // the reference
	from string // the file that holds it, if known
}

func (e *refusedError) Error() string {
	return "the reference " + quote(e.ref) + " leaves the directory of the document"
}

func (r *reader) allow(u *url.URL) error {
	if i, ok := strings.CutPrefix(u.Opaque, escapeMark); ok {
		if n, err := strconv.Atoi(i); err == nil && n < len(r.escapes) {
			return &refusedError{ref: r.escapes[n].ref, from: r.escapes[n].from}
		}
	}
	if u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil || !r.allowed[u.Path] {
		v := *u
		v.Fragment, v.RawFragment = "", ""
		return &refusedError{ref: v.String()}
	}
	return nil
}

func (r *reader) readFS(_ *openapi3.Loader, u *url.URL) ([]byte, error) {
	name := strings.TrimPrefix(u.Path, vroot+"/")
	if name == r.root {
		return r.data, nil
	}
	data, err := fs.ReadFile(r.dir, name)
	if err != nil {
		return nil, err
	}
	r.read(name, data)
	return data, nil
}

// relative gives the file of an Origin relative to the directory.
func (r *reader) relative(file string) string {
	if name, ok := strings.CutPrefix(file, vroot+"/"); ok {
		return name
	}
	return file
}

// last is the file read last: the file of an error of the YAML parser.
func (r *reader) last() string {
	return r.files[len(r.files)-1].name
}

// ---- versions ----

// field is a key at the top level of a file.
type field struct {
	value string
	str   bool // a string scalar
	line  int
	start int // the offset of the value in the file, -1 if unknown
}

// topLevel reads the keys at the top level of a JSON or YAML file, as the
// library reads them: YAML first, JSON for what the YAML parser refuses.
// ok is false for a file that is neither or whose top level is no mapping.
func topLevel(data []byte) (map[string]field, bool) {
	var n yaml.Node
	if err := yaml.Unmarshal(data, &n); err == nil {
		if n.Kind != yaml.DocumentNode || len(n.Content) == 0 || n.Content[0].Kind != yaml.MappingNode {
			return nil, false
		}
		m := n.Content[0]
		out := map[string]field{}
		for i := 0; i+1 < len(m.Content); i += 2 {
			k, v := m.Content[i], m.Content[i+1]
			if k.Kind != yaml.ScalarNode {
				continue
			}
			if _, dup := out[k.Value]; dup {
				continue
			}
			f := field{line: k.Line, start: -1}
			if v.Kind == yaml.ScalarNode {
				f.value, f.str = v.Value, v.ShortTag() == "!!str"
				f.start = offset(data, v.Line, v.Column)
			}
			out[k.Value] = f
		}
		return out, true
	}
	return jsonTopLevel(data)
}

// jsonTopLevel reads the top level of a JSON object.
func jsonTopLevel(data []byte) (map[string]field, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	out := map[string]field{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, _ := t.(string)
		at := int(dec.InputOffset())
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, false
		}
		start := at + bytes.Index(data[at:], raw)
		f := field{line: 1 + bytes.Count(data[:start], []byte("\n")), start: -1}
		if len(raw) > 0 && raw[0] == '"' {
			if json.Unmarshal(raw, &f.value) == nil {
				f.str, f.start = true, start
			}
		}
		if _, dup := out[key]; !dup {
			out[key] = f
		}
	}
	return out, true
}

// offset gives the byte offset of a line and column of the YAML parser,
// which counts columns in characters; -1 if the file is shorter.
func offset(data []byte, line, column int) int {
	i := 0
	for l := 1; l < line; l++ {
		n := bytes.IndexByte(data[i:], '\n')
		if n < 0 {
			return -1
		}
		i += n + 1
	}
	for c := 1; c < column; c++ {
		if i >= len(data) {
			return -1
		}
		_, size := utf8.DecodeRune(data[i:])
		i += size
	}
	return i
}

var versionRE = regexp.MustCompile(`^3\.([01])\.[0-9]+$`)

// latest is the last patch release of each version that the library knows.
var latest = map[string]string{"0": "3.0.4", "1": "3.1.2"}

// version reads the version of the document before the library does: it
// loads Swagger 2.0 and 3.2 without a word and treats a patch release it
// does not know as 3.0. ok is false if the version is a finding. The data
// that the library reads names the last patch release it knows instead.
func (r *reader) version(f *findings, data []byte) ([]byte, bool) {
	top, ok := topLevel(data)
	if !ok {
		return data, true // the library reports the syntax
	}
	if s, ok := top["swagger"]; ok {
		f.add(Finding{Code: CodeDocumentUnsupported, File: r.root, Line: s.line,
			Message: "Swagger 2.0 is not supported: convert the document to OpenAPI 3.0 or 3.1."})
		return nil, false
	}
	v, ok := top["openapi"]
	switch {
	case !ok:
		f.add(Finding{Code: CodeDocumentInvalid, File: r.root, Message: "The document has no field openapi."})
		return nil, false
	case !v.str:
		f.add(Finding{Code: CodeDocumentInvalid, File: r.root, Line: v.line,
			Message: "The field openapi must be a string such as \"3.1.0\"; quote it."})
		return nil, false
	}
	m := versionRE.FindStringSubmatch(v.value)
	if m != nil {
		r.minor = m[1]
	}
	if m == nil {
		f.add(Finding{Code: CodeDocumentUnsupported, File: r.root, Line: v.line,
			Message: fmt.Sprintf("OpenAPI %s is not supported: the validator checks 3.0.x and 3.1.x, so convert the document.", quote(v.value))})
		return nil, false
	}
	if (&openapi3.T{OpenAPI: v.value}).OpenAPIMajorMinor() != "" {
		return data, true
	}
	// A patch release the library does not know yet.
	at := v.start
	if at >= 0 && at < len(data) && (data[at] == '"' || data[at] == '\'') {
		at++
	}
	if at < 0 || !bytes.HasPrefix(data[at:], []byte(v.value)) {
		f.add(Finding{Code: CodeDocumentUnsupported, File: r.root, Line: v.line,
			Message: fmt.Sprintf("Write the field openapi as %s plainly: the validator reads %s as an older patch release, and cannot find it in the file.", quote(v.value), quote(v.value))})
		return nil, false
	}
	out := slices.Concat(data[:at:at], []byte(latest[m[1]]), data[at+len(v.value):])
	return out, true
}

// ---- errors of the library ----

// loadFinding turns an error of the loader into a finding at the line of
// its cause, as far as it can be found.
func (r *reader) loadFinding(err error) Finding {
	var refused *refusedError
	if errors.As(err, &refused) {
		file, line := r.refLine(refused.from, refused.ref)
		return Finding{Code: CodeDocumentInvalid, File: file, Line: line, Message: fmt.Sprintf(
			"The reference %s leaves the directory of the document or names a URL: refer to files next to the document with relative paths.", quote(refused.ref))}
	}
	var le *yaml.LoadError
	if errors.As(err, &le) {
		return Finding{Code: CodeDocumentInvalid, File: r.last(), Line: le.Mark.Line,
			Message: sentence(fmt.Sprintf("The file %s is not valid YAML or JSON: %s", r.last(), le.Message))}
	}
	var les *yaml.LoadErrors
	if errors.As(err, &les) && len(les.Errors) > 0 {
		e := les.Errors[0]
		return Finding{Code: CodeDocumentInvalid, File: r.last(), Line: e.Mark.Line,
			Message: sentence(fmt.Sprintf("The file %s does not have the form of an OpenAPI document: %s", r.last(), e.Message))}
	}
	file, line := r.root, 0
	if ref, ok := missingRef(err); ok {
		file, line = r.refLine("", ref)
	} else if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		file, line = r.refLine("", pe.Path)
	}
	return Finding{Code: CodeDocumentInvalid, File: file, Line: line, Message: sentence("The document cannot be loaded: " + err.Error())}
}

// missingRefRE finds the reference in the error of a reference whose target
// is missing (openapi3/loader.go, failedToResolveRefFragmentPart).
var missingRefRE = regexp.MustCompile(`in fragment in URI: ("(?:[^"\\]|\\.)*")`)

func missingRef(err error) (string, bool) {
	m := missingRefRE.FindStringSubmatch(err.Error())
	if m == nil {
		return "", false
	}
	ref, uerr := strconv.Unquote(m[1])
	return ref, uerr == nil
}

// refLine finds the line of a $ref that names ref: in from if known, else
// in the files in the order read.
func (r *reader) refLine(from, ref string) (string, int) {
	if ref == "" {
		return r.root, 0
	}
	for _, f := range r.files {
		if from != "" && f.name != from {
			continue
		}
		for i, line := range bytes.Split(f.data, []byte("\n")) {
			if bytes.Contains(line, []byte("$ref")) && bytes.Contains(line, []byte(ref)) {
				return f.name, i + 1
			}
		}
	}
	if from != "" {
		return from, 0
	}
	return r.root, 0
}

// validate runs the library's check of the document. That check walks every
// schema anew from every place that refers to it, which takes seconds for
// schemas that refer to each other. It runs with every schema reference cut
// to an empty schema, so each schema is checked where it is written; the
// targets in other files, which no component holds, are checked on their
// own. The schemas are put back after.
func (r *reader) validate(doc *openapi3.T) []Finding {
	opts := []openapi3.ValidationOption{
		openapi3.EnableMultiError(),
		// Patterns are checked by unsupported, for the schemas that a
		// request reaches only.
		openapi3.DisableSchemaPatternValidation(),
		// Examples and defaults have no effect on a check; the library
		// would check them against the empty schemas, and in 3.1 compile
		// them with a loader that reads files.
		openapi3.DisableExamplesValidation(),
		openapi3.DisableSchemaDefaultsValidation(),
	}
	cut := cutRefs(doc)
	defer cut.restore()
	r.schemas, r.dropped = cut.order, cut.dropped
	var out []Finding
	if err := doc.Validate(context.Background(), opts...); err != nil {
		out = append(out, r.validateFindings(err)...)
	}
	if doc.IsOpenAPI31OrLater() {
		opts = append(opts, openapi3.IsOpenAPI31OrLater())
	}
	for _, s := range cut.targets() {
		if err := s.Validate(context.Background(), opts...); err != nil {
			out = append(out, r.validateFindings(err)...)
		}
	}
	return out
}

// validateFindings gives a finding per error of doc.Validate, at the line of
// the innermost Origin of its chain.
func (r *reader) validateFindings(err error) []Finding {
	var errs []error
	if me, ok := err.(openapi3.MultiError); ok {
		errs = me
	} else {
		errs = []error{err}
	}
	var out []Finding
	for _, e := range errs {
		f := Finding{Code: CodeDocumentInvalid, File: r.root, Message: sentence("The document is not valid OpenAPI: " + e.Error())}
		if loc := originOf(e); loc != nil {
			f.File, f.Line = r.relative(loc.File), loc.Line
		}
		out = append(out, f)
	}
	return out
}

var originType = reflect.TypeFor[*openapi3.Origin]()

// originOf gives the location of the innermost error in the chain of err
// that has an Origin. The library's errors have no common accessor; many
// have a field Origin.
func originOf(err error) *openapi3.Location {
	var found *openapi3.Location
	for depth := 0; err != nil && depth < 100; depth++ {
		v := reflect.ValueOf(err)
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
			if v.IsNil() {
				break
			}
			v = v.Elem()
		}
		if v.Kind() == reflect.Struct {
			if o := v.FieldByName("Origin"); o.IsValid() && o.Type() == originType && !o.IsNil() {
				if loc := locationOf(o.Interface().(*openapi3.Origin), ""); loc != nil {
					found = loc
				}
			}
		}
		switch u := err.(type) {
		case openapi3.MultiError:
			if len(u) == 0 {
				return found
			}
			err = u[0]
		case interface{ Unwrap() []error }:
			if es := u.Unwrap(); len(es) > 0 {
				err = es[0]
			} else {
				err = nil
			}
		default:
			err = errors.Unwrap(err)
		}
	}
	return found
}

// locationOf gives the location of a field of an element, or of the element
// itself if the field has none.
func locationOf(o *openapi3.Origin, field string) *openapi3.Location {
	if o == nil {
		return nil
	}
	if field != "" {
		if loc, ok := o.Fields.Lookup(field); ok {
			return &loc
		}
	}
	return o.Key
}

// ---- the checker ----

// Checker checks requests against a document with one base path. It is
// safe for concurrent use.
type Checker struct {
	doc      *openapi3.T // the copy that the router reads
	router   routers.Router
	folded   routers.Router    // the routes in the case of foldCase
	foldOf   map[string]string // the folded route of each route, its variables unnamed
	bodies   *bodies
	patterns patterns          // of the parameters, see parameterPatterns
	names    map[string]string // the path as the document writes it, by its route where they differ
	options  Options
}

// Options are the switches of rules in a configuration (spec 010, rules),
// one field for each. The zero value of each is the default of its switch.
type Options struct {
	AllowAlias            bool // rules.alias: allow
	AllowCharset          bool // rules.charset: allow
	AllowCharsetMissing   bool // rules.charsetMissing: allow
	AllowMethodOverride   bool // rules.methodOverride: allow
	AllowNameCase         bool // rules.nameCase: allow
	AllowPathCase         bool // rules.pathCase: allow
	AllowRepeated         bool // rules.repeated: allow
	RejectUndeclaredField bool // rules.undeclaredField: reject
}

// With gives the checker with these options. It shares its routers and
// bodies with c.
func (c *Checker) With(o Options) *Checker {
	cp := *c
	cp.options = o
	return &cp
}

// documentPath gives the path of a route as the document writes it, for the
// name of an operation.
func (c *Checker) documentPath(route string) string {
	if name, ok := c.names[route]; ok {
		return name
	}
	return route
}

// Checker gives the checker for a base path, built once per base path. ""
// means the servers of the document; any other base path replaces them
// (spec 010, Finding the operation). A request takes no lock once its
// checker is built, and a build holds up only the calls for the same base
// path. The result of a build stays, a failure too: the same document
// and base path fail again.
func (d *Document) Checker(basePath string) (*Checker, error) {
	e, ok := d.checkers.Load(basePath)
	if !ok {
		e, _ = d.checkers.LoadOrStore(basePath, &checkerOnce{})
	}
	built := e.(*checkerOnce)
	built.once.Do(func() {
		if buildHook != nil {
			buildHook(basePath)
		}
		built.c, built.err = d.newChecker(basePath)
	})
	return built.c, built.err
}
