package wsdl

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jacoelho/xsd/pkg/xmlstream"
)

// schemaDoc is one schema source of the document: a schema file, or an
// inline schema of a WSDL file with the declarations it inherits.
type schemaDoc struct {
	name string // the Source Name: the path of a file, "<path>#<n>" for an inline schema
	file string // the file that holds it
	line int    // the line of its xs:schema element in file
	data []byte
	refs map[string]string // Source.Refs

	targetNamespace string // "" without one

	// includes are the documents it includes or redefines. imported says
	// that the document stands on its own: an inline schema, or a file that
	// a wsdl:import or an xs:import reaches. A document without a target
	// namespace that is only included takes the namespace of its includers
	// (chameleon include); one that stands on its own has no namespace.
	includes []*schemaDoc
	imported bool

	// What the scan of design 3.6 collects.
	globals    []component // global components, in the namespace of the document
	references []schemaRef // the qualified names that refer to components
	identity   int         // xs:key, xs:unique and xs:keyref
	elements   []string    // the names of xs:element, global and local
	shapes     []*shape    // complex types, model groups and attribute groups
	annotation int64       // the bytes of xs:documentation and xs:appinfo, which the library drops
	// substitutions are the global elements with a substitutionGroup.
	substitutions []substitution

	// emptyImports are the start tags of the xs:import elements with an
	// empty or blank schemaLocation, as offsets in data.
	emptyImports [][2]int64
}

// fileLine maps a line of the data to the line in the file. No line break is
// inserted into an inline schema, so the lines keep their distance.
func (s *schemaDoc) fileLine(line int64) int { return s.line + int(max(line, 1)) - 1 }

// refAttr is an attribute of a schema that refers to a component.
type refAttr uint8

const (
	refType         refAttr = iota + 1 // type of xs:element or xs:attribute
	refSubstitution                    // substitutionGroup
	refItemType                        // itemType of xs:list
	refMemberTypes                     // memberTypes of xs:union
	refRef                             // ref of xs:element, xs:attribute, xs:group, xs:attributeGroup
	refBase                            // base of xs:restriction and xs:extension
)

// silent reports whether the library compiles a schema whose reference of
// this kind resolves to nothing (R0 "Two cases pass", R2 "Silent at
// compile time"). The library refuses the others itself, with a line.
func (a refAttr) silent() bool {
	return a == refType || a == refSubstitution || a == refItemType || a == refMemberTypes
}

// derives reports whether the attribute names a type a value takes or
// derives from.
func (a refAttr) derives() bool {
	return a == refType || a == refBase || a == refItemType || a == refMemberTypes
}

// schemaRef is a qualified name in a schema that refers to a component. A
// name without a namespace is the namespace of the includer in a chameleon
// include.
type schemaRef struct {
	attr refAttr
	kind componentKind
	name xml.Name
	line int // in the file
}

// shape is what a complex type, a model group or an attribute group holds
// for the estimates of Bytes and of the peak (design 3.6, 3.11): its own
// particles and attribute uses, the groups it refers to, and its base.
type shape struct {
	kind        componentKind // kindType, kindGroup or kindAttributeGroup
	name        string        // "" for an anonymous complex type
	particles   int64         // xs:element and xs:any
	attributes  int64         // xs:attribute and xs:anyAttribute
	groups      []groupUse    // xs:group ref
	attrGroups  []xml.Name    // xs:attributeGroup ref
	elementRefs []xml.Name    // xs:element ref, whose substitution groups the library expands
	base        xml.Name      // of xs:extension or xs:restriction
	extension   bool          // the base is extended, not restricted
	depth       int           // of its element, while the scan is in it
	// content holds the leaves of a model group by the repeats around
	// them, and expanded the product units that the library builds for
	// the leaves of a complex type's own content model.
	content  leaves
	expanded float64
	models   []model // the model groups the scan is in
}

// substitution is a global element and the head of its substitution group.
type substitution struct {
	member string
	head   xml.Name
}

// addInline adds an inline schema of a WSDL file, which the walk has
// counted already, and scans it.
func (l *loader) addInline(s *schemaDoc) {
	l.schemas = append(l.schemas, s)
	l.scan(s)
	l.scanned(s)
}

// scanFile adds a schema file as a source and scans it, once. via is the
// reference that reached it first. It reports whether the file is a source.
func (l *loader) scanFile(f *file, via *reference) bool {
	if f.schema != nil {
		return true
	}
	s := &schemaDoc{name: f.path, file: f.path, line: 1, data: f.data}
	if !l.addSource(s, via.file, via.line) {
		return false
	}
	f.schema = s
	l.scan(s)
	l.scanned(s)
	return true
}

// addSource counts a source against the limits of a compile. A finding
// about a limit goes to file and line.
func (l *loader) addSource(s *schemaDoc, file string, line int) bool {
	if !l.count(int64(len(s.data)), file, line) {
		return false
	}
	l.schemas = append(l.schemas, s)
	return true
}

// count adds one source of n bytes to the totals of a compile, or reports
// that it crosses a limit.
func (l *loader) count(n int64, file string, line int) bool {
	if l.stopped {
		return false
	}
	if l.sources+1 > maxSchemaSources {
		l.stopped = true
		l.unusable(CodeDocumentUnsupported, file, line, "the document has more than %d schema documents, the embedded ones included, a limit of the validator", maxSchemaSources)
		return false
	}
	if l.sourceBytes+n > maxTotalBytes {
		l.stopped = true
		l.unusable(CodeDocumentUnsupported, file, line, "with this schema the schemas of the document have more than 256 MiB, a limit of the validator")
		return false
	}
	l.sources++
	l.sourceBytes += n
	return true
}

// scan reads a schema document (design 3.6): its target namespace, its
// imports, includes and redefines, and xml:base, which the loader refuses;
// its global components, its references, its identity constraints, its
// element names and the shapes of its complex types. The content of
// xs:documentation and xs:appinfo is no schema, so nothing there counts.
func (l *loader) scan(s *schemaDoc) {
	var r xmlstream.Reader
	defer r.Detach()
	root, err := start(&r, bytes.NewReader(s.data))
	if err != nil {
		l.readerError(s.file, s.line, &r, err)
		return
	}
	tns, _ := l.attr(&r, root, xml.Name{Local: "targetNamespace"})
	s.targetNamespace = collapse(tns)
	defer s.blankEmptyLocations()
	l.schemaBase(s, root)
	sc := &schemaScan{l: l, s: s, r: &r, names: []string{root.Start.Name.Local}}
	depth, skip := 1, 0 // skip is the depth of an xs:documentation or xs:appinfo
	var skipStart int64
	for l.failure == nil {
		tok, err := r.Next()
		if err != nil {
			if !xmlstream.IsEOF(err) {
				l.readerError(s.file, s.line, &r, err)
			}
			return
		}
		switch tok.Kind {
		case xmlstream.KindStart:
			depth++
			if skip != 0 {
				continue
			}
			name := tok.Start.Name
			if name.Space == nsXSD && (name.Local == "documentation" || name.Local == "appinfo") {
				skip, skipStart = depth, tok.StartOffset
				continue
			}
			l.schemaBase(s, tok)
			if depth == 2 && name.Space == nsXSD {
				l.schemaReference(s, &r, tok)
			}
			sc.start(tok, depth)
		case xmlstream.KindEnd:
			switch {
			case depth == skip:
				skip = 0
				s.annotation += tok.EndOffset - skipStart
			case skip == 0:
				sc.end(depth)
			}
			depth--
		}
	}
}

// schemaScan collects the content of one schema document.
type schemaScan struct {
	l     *loader
	s     *schemaDoc
	r     *xmlstream.Reader
	names []string // the local names of the open elements of XML Schema; "" for others
	open  []*shape // the shapes being read, innermost last
}

func (sc *schemaScan) start(tok *xmlstream.Token, depth int) {
	name := tok.Start.Name
	if name.Space != nsXSD {
		sc.names = append(sc.names, "")
		return
	}
	parent := sc.names[len(sc.names)-1]
	sc.names = append(sc.names, name.Local)
	line := sc.s.fileLine(tok.Line)
	var in *shape
	if len(sc.open) > 0 {
		in = sc.open[len(sc.open)-1]
	}
	global := depth == 2
	switch name.Local {
	case "element":
		if n, ok := sc.value(tok, "name"); ok {
			sc.s.elements = append(sc.s.elements, n)
			if global {
				sc.s.globals = append(sc.s.globals, component{kindElement, n})
			}
		}
		sc.ref(tok, "type", refType, kindType, line)
		ref, isRef := sc.ref(tok, "ref", refRef, kindElement, line)
		if head, ok := sc.ref(tok, "substitutionGroup", refSubstitution, kindElement, line); ok && global {
			if n, ok := sc.value(tok, "name"); ok {
				sc.s.substitutions = append(sc.s.substitutions, substitution{n, head})
			}
		}
		if in != nil {
			in.particles++
			if isRef {
				in.elementRefs = append(in.elementRefs, ref)
			}
			sc.particle(in, particle{link: link{leafParticle, sc.occursOf(tok)}, content: leaves{none: 1}, uses: len(in.groups)})
		}
	case "attribute":
		if n, ok := sc.value(tok, "name"); ok && global {
			sc.s.globals = append(sc.s.globals, component{kindAttribute, n})
		}
		sc.ref(tok, "type", refType, kindType, line)
		sc.ref(tok, "ref", refRef, kindAttribute, line)
		if in != nil {
			in.attributes++
		}
	case "any":
		if in != nil {
			in.particles++
			sc.particle(in, particle{link: link{leafParticle, sc.occursOf(tok)}, content: leaves{none: 1}, uses: len(in.groups)})
		}
	case "sequence":
		if in != nil && in.kind != kindAttributeGroup {
			sc.startModel(in, sequenceGroup, tok, depth)
		}
	case "choice":
		if in != nil && in.kind != kindAttributeGroup {
			sc.startModel(in, choiceGroup, tok, depth)
		}
	case "all":
		if in != nil && in.kind != kindAttributeGroup {
			sc.startModel(in, allGroup, tok, depth)
		}
	case "anyAttribute":
		if in != nil {
			in.attributes++
		}
	case "complexType":
		sh := &shape{kind: kindType, depth: depth}
		if n, ok := sc.value(tok, "name"); ok && global {
			sc.s.globals = append(sc.s.globals, component{kindType, n})
			sh.name = n
		}
		sc.s.shapes = append(sc.s.shapes, sh)
		sc.open = append(sc.open, sh)
	case "simpleType":
		if n, ok := sc.value(tok, "name"); ok && global {
			sc.s.globals = append(sc.s.globals, component{kindType, n})
		}
	case "group":
		if n, ok := sc.value(tok, "name"); ok && global {
			sc.s.globals = append(sc.s.globals, component{kindGroup, n})
			sh := &shape{kind: kindGroup, name: n, depth: depth}
			sc.s.shapes = append(sc.s.shapes, sh)
			sc.open = append(sc.open, sh)
			return
		}
		if q, ok := sc.ref(tok, "ref", refRef, kindGroup, line); ok && in != nil {
			in.groups = append(in.groups, groupUse{name: q})
			p := particle{link: link{groupParticle, sc.occursOf(tok)}, uses: len(in.groups) - 1}
			if len(in.models) == 0 {
				in.groups[p.uses].under(p.occ) // the content model is this reference
			}
			sc.particle(in, p)
		}
	case "attributeGroup":
		if n, ok := sc.value(tok, "name"); ok && global {
			sc.s.globals = append(sc.s.globals, component{kindAttributeGroup, n})
			sh := &shape{kind: kindAttributeGroup, name: n, depth: depth}
			sc.s.shapes = append(sc.s.shapes, sh)
			sc.open = append(sc.open, sh)
			return
		}
		if q, ok := sc.ref(tok, "ref", refRef, kindAttributeGroup, line); ok && in != nil {
			in.attrGroups = append(in.attrGroups, q)
		}
	case "restriction", "extension":
		q, ok := sc.ref(tok, "base", refBase, kindType, line)
		// The base of the type itself, not of a simple type in it.
		if ok && in != nil && in.kind == kindType && (parent == "complexContent" || parent == "simpleContent") && depth == in.depth+2 {
			in.base, in.extension = q, name.Local == "extension"
		}
	case "list":
		sc.ref(tok, "itemType", refItemType, kindType, line)
	case "union":
		sc.refs(tok, "memberTypes", refMemberTypes, kindType, line)
	case "key", "unique", "keyref":
		sc.s.identity++
	}
}

func (sc *schemaScan) end(depth int) {
	sc.names = sc.names[:len(sc.names)-1]
	n := len(sc.open)
	if n == 0 {
		return
	}
	in := sc.open[n-1]
	if m := len(in.models); m > 0 && in.models[m-1].depth == depth {
		sc.endModel(in)
	}
	if in.depth == depth {
		in.models = nil
		sc.open = sc.open[:n-1]
	}
}

// occursOf reads minOccurs and maxOccurs. A value that does not parse is
// the library's to refuse; it counts as 1.
func (sc *schemaScan) occursOf(tok *xmlstream.Token) occurs {
	o := once
	if v, ok := sc.value(tok, "minOccurs"); ok {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			o.min = n
		}
	}
	if v, ok := sc.value(tok, "maxOccurs"); ok {
		if v == "unbounded" {
			o.max, o.unbounded = 0, true
		} else if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			o.max = n
		}
	}
	return o
}

// particle adds a particle to the model group that the scan is in, if any.
func (sc *schemaScan) particle(in *shape, p particle) {
	if n := len(in.models); n > 0 {
		in.models[n-1].add(p, in.groups)
	}
}

// startModel opens a model group of a complex type or a model group.
func (sc *schemaScan) startModel(in *shape, kind particleKind, tok *xmlstream.Token, depth int) {
	in.models = append(in.models, model{link: link{kind, sc.occursOf(tok)}, depth: depth, uses: len(in.groups), direct: direct{leaves: true}})
}

// endModel closes a model group: it joins the one around it, or ends the
// content model of the shape.
func (sc *schemaScan) endModel(in *shape) {
	n := len(in.models)
	p := in.models[n-1].end()
	in.models = in.models[:n-1]
	if n > 1 {
		in.models[n-2].add(p, in.groups)
		return
	}
	for i := p.uses; i < len(in.groups); i++ {
		in.groups[i].under(p.occ)
	}
	switch in.kind {
	case kindType:
		in.expanded += rootUnits(&p)
	case kindGroup:
		in.content = in.content.plus(p.content.under(p.occ))
	}
}

// value returns an attribute without a namespace, white space collapsed;
// false if it is absent or empty.
func (sc *schemaScan) value(tok *xmlstream.Token, local string) (string, bool) {
	v, ok := sc.l.attr(sc.r, tok, xml.Name{Local: local})
	v = collapse(v)
	return v, ok && v != ""
}

// ref records an attribute whose value is one qualified name.
func (sc *schemaScan) ref(tok *xmlstream.Token, local string, attr refAttr, kind componentKind, line int) (xml.Name, bool) {
	v, ok := sc.value(tok, local)
	if !ok {
		return xml.Name{}, false
	}
	return sc.add(v, attr, kind, line)
}

// refs records an attribute whose value is a list of qualified names.
func (sc *schemaScan) refs(tok *xmlstream.Token, local string, attr refAttr, kind componentKind, line int) {
	v, ok := sc.value(tok, local)
	if !ok {
		return
	}
	for _, q := range xmlFields(v) {
		sc.add(q, attr, kind, line)
	}
}

// add resolves a qualified name in the declarations in scope. A name that
// does not resolve is the library's to refuse, with its line.
func (sc *schemaScan) add(v string, attr refAttr, kind componentKind, line int) (xml.Name, bool) {
	q, ok := resolveQName(sc.r, v)
	if !ok {
		return xml.Name{}, false
	}
	sc.s.references = append(sc.s.references, schemaRef{attr: attr, kind: kind, name: q, line: line})
	return q, true
}

// resolveQName resolves a qualified name in the declarations in scope of the
// current start token.
func resolveQName(r *xmlstream.Reader, v string) (xml.Name, bool) {
	prefix, local, prefixed := cutQName(v)
	if local == "" || prefixed && prefix == "" {
		return xml.Name{}, false
	}
	ns, ok := r.Lookup(prefix)
	if !ok {
		return xml.Name{}, false
	}
	return xml.Name{Space: ns, Local: local}, true
}

// cutQName splits a qualified name at its colon. A second colon makes the
// local name empty.
func cutQName(v string) (prefix, local string, prefixed bool) {
	prefix, local, prefixed = strings.Cut(v, ":")
	if !prefixed {
		return "", v, false
	}
	if strings.ContainsRune(local, ':') {
		return prefix, "", true
	}
	return prefix, local, true
}

// schemaReference reads an xs:import, xs:include or xs:redefine and queues
// it.
func (l *loader) schemaReference(s *schemaDoc, r *xmlstream.Reader, tok *xmlstream.Token) {
	ref := &reference{file: s.file, line: s.fileLine(tok.Line), from: s}
	switch tok.Start.Name.Local {
	case "import":
		ref.kind = refImport
		ns, ok := l.attr(r, tok, xml.Name{Local: "namespace"})
		ref.namespace, ref.hasNamespace = collapse(ns), ok
	case "include":
		ref.kind = refInclude
	case "redefine":
		ref.kind = refRedefine
	default:
		return
	}
	loc, ok := l.attr(r, tok, xml.Name{Local: "schemaLocation"})
	ref.location = collapse(loc)
	if ref.kind == refImport && ok && ref.location == "" {
		s.emptyImports = append(s.emptyImports, [2]int64{tok.StartOffset, tok.EndOffset})
	}
	l.queue = append(l.queue, ref)
}

// blankEmptyLocations turns an empty or blank schemaLocation of an xs:import
// into spaces, so that the import has none: the library would take "" for
// the document itself (RFC 3986, 5.2) and refuse the import because the
// namespace differs. Line ends stay, so lines and columns do not move. The
// bytes are the loader's own: a file it read or an extract it built.
func (s *schemaDoc) blankEmptyLocations() {
	if strings.HasPrefix(s.name, "gwr:") {
		return // embedded; their imports all have a location
	}
	for _, span := range s.emptyImports {
		tag := s.data[span[0]:span[1]]
		start, end, ok := attrSpan(tag, "schemaLocation")
		if !ok {
			continue
		}
		for i := start; i < end; i++ {
			if tag[i] != '\n' && tag[i] != '\r' {
				tag[i] = ' '
			}
		}
	}
}

// attrSpan finds an attribute in a start tag that the reader has accepted:
// the offsets of the first byte of its name and of the byte after its
// closing quote.
func attrSpan(tag []byte, name string) (start, end int, ok bool) {
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	i := 1
	for i < len(tag) && !space(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++ // the name of the element
	}
	for {
		for i < len(tag) && space(tag[i]) {
			i++
		}
		start = i
		for i < len(tag) && tag[i] != '=' && !space(tag[i]) && tag[i] != '/' && tag[i] != '>' {
			i++
		}
		n := tag[start:i]
		for i < len(tag) && space(tag[i]) {
			i++
		}
		if i == len(tag) || tag[i] != '=' {
			return 0, 0, false
		}
		i++
		for i < len(tag) && space(tag[i]) {
			i++
		}
		if i == len(tag) || tag[i] != '"' && tag[i] != '\'' {
			return 0, 0, false
		}
		q := bytes.IndexByte(tag[i+1:], tag[i])
		if q < 0 {
			return 0, 0, false
		}
		i += q + 2
		if string(n) == name {
			return start, i, true
		}
	}
}

// schemaBase refuses xml:base on an element of a schema.
func (l *loader) schemaBase(s *schemaDoc, tok *xmlstream.Token) {
	if hasAttr(tok, xml.Name{Space: nsXML, Local: "base"}) {
		l.xmlBase(s.file, s.fileLine(tok.Line))
	}
}

// xmlBase reports xml:base (design 3.6): the library would resolve
// locations against it, and the walk does not.
func (l *loader) xmlBase(file string, line int) {
	l.add(CodeDocumentUnsupported, file, line, "xml:base is not supported: remove it, it changes where relative locations point")
}

// embeddedScans holds the scan of every embedded schema, made once: their
// components, identity, element names and shapes count like those of the
// document when they join a compile.
var embeddedScans = sync.OnceValue(func() map[string]*schemaDoc {
	m := make(map[string]*schemaDoc, len(wellKnownSchemas))
	for _, w := range wellKnownSchemas {
		l := newLoader(nil, "")
		s := &schemaDoc{name: w.name, file: w.name, line: 1, data: w.data, imported: true}
		l.scan(s)
		if l.failure != nil || len(l.findings) > 0 {
			panic("the embedded schema " + w.name + " does not scan")
		}
		m[w.name] = s
	}
	return m
})

// builtinTypes are the types that XML Schema 1.0 builds in, the names the
// library knows in the XML Schema namespace. TestBuiltinTypes compiles the
// list against the library again.
var builtinTypes = []string{
	"anyType", "anySimpleType",
	"string", "boolean", "decimal", "float", "double", "duration", "dateTime", "time", "date",
	"gYearMonth", "gYear", "gMonthDay", "gDay", "gMonth", "hexBinary", "base64Binary", "anyURI",
	"QName", "NOTATION",
	"normalizedString", "token", "language", "NMTOKEN", "NMTOKENS", "Name", "NCName",
	"ID", "IDREF", "IDREFS", "ENTITY", "ENTITIES",
	"integer", "nonPositiveInteger", "negativeInteger", "long", "int", "short", "byte",
	"nonNegativeInteger", "unsignedLong", "unsignedInt", "unsignedShort", "unsignedByte", "positiveInteger",
}

// indexKey names a component in its symbol space.
type indexKey struct {
	kind componentKind
	name xml.Name
}

// schemaIndex holds what the schemas of a compile declare (design 3.6).
type schemaIndex struct {
	docs      []*schemaDoc // of the document, then the embedded ones that join
	embedded  []*wellKnown // the embedded schemas that join, in the order of wellKnownSchemas
	held      map[string]bool
	declared  map[indexKey]bool
	shapes    map[indexKey]placed
	effective map[*schemaDoc][]string // the namespaces each document declares its components in
}

// effectiveNamespaces returns the namespaces of a document's components:
// its target namespace; for a document without one, the namespaces of its
// includers (chameleon include), and none of its own unless it stands on
// its own (design 3.6; tested: the library compiles an included document in
// the context of its includer).
func effectiveNamespaces(docs []*schemaDoc) map[*schemaDoc][]string {
	eff := make(map[*schemaDoc][]string, len(docs))
	add := func(s *schemaDoc, ns string) bool {
		if slices.Contains(eff[s], ns) {
			return false
		}
		eff[s] = append(eff[s], ns)
		return true
	}
	var queue []*schemaDoc
	for _, s := range docs {
		switch {
		case s.targetNamespace != "":
			add(s, s.targetNamespace)
		case s.imported:
			add(s, "")
		default:
			continue
		}
		queue = append(queue, s)
	}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		for _, in := range s.includes {
			if in.targetNamespace != "" {
				continue // the library refuses a namespace that differs
			}
			grew := false
			for _, ns := range eff[s] {
				grew = add(in, ns) || grew
			}
			if grew {
				queue = append(queue, in)
			}
		}
	}
	return eff
}

// resolved returns the name a reference of a document stands for in one of
// its namespaces: a chameleon include moves the names without a namespace
// into the namespace of the includer.
func resolved(s *schemaDoc, ns string, n xml.Name) xml.Name {
	if s.targetNamespace == "" && n.Space == "" {
		n.Space = ns
	}
	return n
}

// newSchemaIndex indexes the schemas of the document and the embedded ones
// that join the compile: those that always join, those whose namespace the
// document imports or uses, and the stub for {XSD}schema if a schema refers
// to it (design 3.5).
func (l *loader) newSchemaIndex(uses map[string]bool) *schemaIndex {
	scans := embeddedScans()
	referred := func(n xml.Name) bool {
		for _, s := range l.schemas {
			for _, r := range s.references {
				if r.attr == refRef && r.kind == kindElement && r.name == n {
					return true
				}
			}
		}
		return false
	}
	join := map[string]bool{}
	for _, w := range wellKnownSchemas {
		switch w.join {
		case joinAlways:
			join[w.name] = true
		case joinImport:
			join[w.name] = join[w.name] || l.imported[w.namespace] || uses[w.namespace]
		case joinReference:
			join[w.name] = slices.ContainsFunc(w.components, func(c component) bool {
				return c.kind == kindElement && referred(xml.Name{Space: w.namespace, Local: c.name})
			})
		}
	}
	// What a joining schema requires joins too, also through a chain:
	// XML Encryption brings XML Signature, which brings exclusive
	// canonicalization.
	for grew := true; grew; {
		grew = false
		for _, w := range wellKnownSchemas {
			for _, r := range w.requires {
				if join[w.name] && !join[r] {
					join[r], grew = true, true
				}
			}
		}
	}
	x := &schemaIndex{held: map[string]bool{nsXSD: true}, declared: map[indexKey]bool{}, shapes: map[indexKey]placed{}}
	x.docs = slices.Clone(l.schemas)
	for _, w := range wellKnownSchemas {
		if join[w.name] {
			x.embedded = append(x.embedded, w)
			x.docs = append(x.docs, scans[w.name])
		}
		// A namespace that the validator embeds holds a schema even when it
		// does not join: the library then refuses a reference into it as
		// not imported, and the hint to copy a schema would be wrong.
		x.held[w.namespace] = true
	}
	for _, t := range builtinTypes {
		x.declared[indexKey{kindType, xml.Name{Space: nsXSD, Local: t}}] = true
	}
	x.effective = effectiveNamespaces(x.docs)
	for _, s := range x.docs {
		for _, ns := range x.effective[s] {
			x.held[ns] = true
			for _, c := range s.globals {
				x.declared[indexKey{c.kind, xml.Name{Space: ns, Local: c.name}}] = true
			}
			for _, sh := range s.shapes {
				if sh.name != "" {
					x.shapes[indexKey{sh.kind, xml.Name{Space: ns, Local: sh.name}}] = placed{sh, s, ns}
				}
			}
		}
	}
	return x
}

// componentWords names a symbol space in a message.
func componentWords(k componentKind) string {
	switch k {
	case kindElement:
		return "element"
	case kindType:
		return "type"
	case kindAttribute:
		return "attribute"
	case kindAttributeGroup:
		return "attribute group"
	default:
		return "group"
	}
}

// checkName checks a reference to a component (design 3.6). A component that
// the validator's copy of an embedded schema leaves out is
// DOCUMENT_UNSUPPORTED (U19); a namespace for which the document holds no
// schema too (U6, Q5 (a)). A missing component of a namespace with a
// schema is API_DOCUMENT_INVALID (I6, I10) if all is true; the library
// refuses the other kinds itself. It reports whether the name resolves.
func (l *loader) checkName(x *schemaIndex, kind componentKind, n xml.Name, all bool, file string, line int) bool {
	if w := wellKnownFor(n.Space); w != nil && slices.Contains(w.omitted, component{kind, n.Local}) {
		l.add(CodeDocumentUnsupported, file, line, "the %s %s is left out of the validator's schema of its namespace, because requests do not carry it: refer to it only where requests do not reach", componentWords(kind), quote(expanded(n)))
		return false
	}
	if !x.held[n.Space] {
		hint := "copy the schema next to the WSDL and refer to it with a relative location"
		if n.Space == nsXML {
			hint = "copy xml.xsd next to the WSDL and refer to it with a relative location"
		}
		l.add(CodeDocumentUnsupported, file, line, "the %s %s is in a namespace for which the document holds no schema: %s", componentWords(kind), quote(expanded(n)), hint)
		return false
	}
	if all && !x.declared[indexKey{kind, n}] {
		l.add(CodeDocumentInvalid, file, line, "the %s %s is declared in no schema of the document", componentWords(kind), quote(expanded(n)))
		return false
	}
	return true
}

// The types that need the identity tables of the XSD check, and those that
// need a DTD.
var (
	identityTypes = []string{"ID", "IDREF", "IDREFS"}
	entityTypes   = []string{"ENTITY", "ENTITIES"}
)

// checkSchemas checks the references of every schema of the document
// against the index, and returns the identity count of design 3.6: the
// identity constraints, plus 1 if a schema uses ID, IDREF or IDREFS. A
// type that derives from one of them names it as its base, item or member
// somewhere, so the direct uses cover every derivation; the same holds for
// ENTITY and ENTITIES (U20).
func (l *loader) checkSchemas(x *schemaIndex) (identityK int) {
	usesID := false
	for _, s := range x.docs {
		identityK += s.identity
		ours := !slices.ContainsFunc(x.embedded, func(w *wellKnown) bool { return w.name == s.name })
		for _, r := range s.references {
			if r.attr.derives() && r.name.Space == nsXSD {
				usesID = usesID || slices.Contains(identityTypes, r.name.Local)
				if ours && slices.Contains(entityTypes, r.name.Local) {
					l.add(CodeDocumentUnsupported, s.file, r.line, "the type %s needs a DTD, which the validator does not support, so every value would be refused: use xs:NCName or a list of it", quote("xs:"+r.name.Local))
				}
			}
			if !ours {
				continue
			}
			for _, ns := range x.effective[s] {
				l.checkName(x, r.kind, resolved(s, ns, r.name), r.attr.silent(), s.file, r.line)
			}
		}
	}
	if usesID {
		identityK++
	}
	return identityK
}

// checkMessages checks the WSDL references to messages, elements and types
// (I6): the message of every input of a portType, and the element or type
// of every part of the messages that requests carry: those of the inputs
// and of their soap:header elements. The validator checks requests only, so
// the parts of other messages may name anything; their schemas still
// compile.
func (l *loader) checkMessages(wx *wsdlIndex, x *schemaIndex) {
	inputs := map[*message]bool{}
	for _, w := range l.wsdl {
		for _, pt := range w.portTypes {
			for _, po := range pt.operations {
				if po.input == nil || po.input.message.Local == "" {
					continue
				}
				m := wx.messages[po.input.message]
				if m == nil {
					l.add(CodeDocumentInvalid, w.path, po.input.line, "the wsdl:input of the operation %s refers to the message %s, which the document does not declare", quote(po.name), quote(expanded(po.input.message)))
					continue
				}
				inputs[m] = true
			}
		}
		for _, b := range w.bindings {
			for _, bo := range b.operations {
				if bo.input == nil {
					continue
				}
				for _, h := range bo.input.headers {
					if m := wx.messages[h.message]; m != nil {
						inputs[m] = true
					}
				}
			}
		}
	}
	for _, w := range l.wsdl {
		for _, m := range w.messages {
			if !inputs[m] {
				continue
			}
			for _, p := range m.parts {
				switch {
				case p.element.Local != "":
					l.checkName(x, kindElement, p.element, true, w.path, p.line)
				case p.typ.Local != "":
					l.checkName(x, kindType, p.typ, true, w.path, p.line)
				}
			}
		}
	}
}

// partNamespaces returns the namespaces that the parts of the messages
// use, so that an embedded schema of such a namespace joins the compile.
func (l *loader) partNamespaces() map[string]bool {
	out := map[string]bool{}
	for _, w := range l.wsdl {
		for _, m := range w.messages {
			for _, p := range m.parts {
				if p.element.Local != "" {
					out[p.element.Space] = true
				}
				if p.typ.Local != "" {
					out[p.typ.Space] = true
				}
			}
		}
	}
	return out
}

// declaredNames returns the element names of the schemas, for the cut of the
// place (design 3.6, 4.8): every xs:element/@name, global and local, of the
// document and of the embedded schemas that join.
func (x *schemaIndex) declaredNames() map[string]bool {
	out := map[string]bool{}
	for _, s := range x.docs {
		for _, n := range s.elements {
			out[n] = true
		}
	}
	return out
}

// totals are the effective particles and attribute uses of a shape; for a
// sum of shapes also the number of complex types. substitutes counts the
// members of substitution groups at each reference to their head, and
// expanded the product units of leaves under nested counted repeats; the
// library builds both (design 3.11).
type totals struct {
	particles, attributes, types int64
	substitutes, expanded        float64
	content                      leaves // of a model group
}

// placed is a shape in one namespace of its document: a chameleon include
// resolves its names in the namespace of each includer.
type placed struct {
	sh *shape
	s  *schemaDoc
	ns string
}

// shapeTotals sums the effective particles and attribute uses over every
// complex type of the compile (design 3.6, 3.11). A type that extends
// another holds the content of its base as well; a restriction holds its own
// particles and the attribute uses it inherits. Model and attribute groups
// count where they are used.
func (x *schemaIndex) shapeTotals() totals {
	memo := map[placed]totals{}
	busy := map[placed]bool{}
	var eff func(p placed) totals
	lookup := func(p placed, kind componentKind, n xml.Name) (placed, bool) {
		q, ok := x.shapes[indexKey{kind, resolved(p.s, p.ns, n)}]
		return q, ok
	}
	members := x.substitutionMembers()
	eff = func(p placed) totals {
		if t, ok := memo[p]; ok {
			return t
		}
		if busy[p] {
			return totals{} // a cycle, which the library refuses
		}
		busy[p] = true
		sh := p.sh
		t := totals{particles: sh.particles, attributes: sh.attributes, content: sh.content, expanded: sh.expanded}
		for _, r := range sh.elementRefs {
			t.substitutes += members(resolved(p.s, p.ns, r))
		}
		for _, g := range sh.groups {
			if q, ok := lookup(p, kindGroup, g.name); ok {
				e := eff(q)
				t.particles += e.particles
				t.substitutes += e.substitutes
				at := g.of(e.content)
				t.content = t.content.plus(at)
				t.expanded += at.more
			}
		}
		for _, g := range sh.attrGroups {
			if q, ok := lookup(p, kindAttributeGroup, g); ok {
				t.attributes += eff(q).attributes
			}
		}
		if sh.base.Local != "" {
			if q, ok := lookup(p, kindType, sh.base); ok {
				b := eff(q)
				if sh.extension {
					t.particles += b.particles
					t.attributes += b.attributes
					t.substitutes += b.substitutes
					t.expanded += b.expanded
				} else {
					t.attributes = max(t.attributes, b.attributes)
				}
			}
		}
		delete(busy, p)
		memo[p] = t
		return t
	}
	var sum totals
	for _, s := range x.docs {
		for _, ns := range x.effective[s] {
			for _, sh := range s.shapes {
				if sh.kind == kindType {
					t := eff(placed{sh, s, ns})
					sum.particles += t.particles
					sum.attributes += t.attributes
					sum.substitutes += t.substitutes
					sum.expanded += t.expanded
					sum.types++
				}
			}
		}
	}
	return sum
}

// substitutionMembers returns a function that counts the members of the
// substitution group of a head, members of members included, as the library
// expands a reference to the head.
func (x *schemaIndex) substitutionMembers() func(head xml.Name) float64 {
	direct := map[xml.Name][]xml.Name{}
	for _, s := range x.docs {
		for _, ns := range x.effective[s] {
			for _, m := range s.substitutions {
				h := resolved(s, ns, m.head)
				direct[h] = append(direct[h], xml.Name{Space: ns, Local: m.member})
			}
		}
	}
	memo := map[xml.Name]float64{}
	busy := map[xml.Name]bool{}
	var count func(h xml.Name) float64
	count = func(h xml.Name) float64 {
		if n, ok := memo[h]; ok {
			return n
		}
		if busy[h] {
			return 0 // a cycle, which the library refuses
		}
		busy[h] = true
		var n float64
		for _, m := range direct[h] {
			n += 1 + count(m)
		}
		delete(busy, h)
		memo[h] = n
		return n
	}
	return count
}
