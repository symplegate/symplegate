package wsdl

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/jacoelho/xsd/pkg/xmlstream"
)

// readerConfig reads WSDL and schema files with the library's limits for
// compiling (MaxSchemaDepth, MaxSchemaAttributes and MaxSchemaTokenBytes in
// docs/RESOURCE_LIMITS.md of v0.7.8), so that the loader refuses no file the
// library would read.
var readerConfig = xmlstream.Config{Limits: xmlstream.Limits{MaxDepth: 256, MaxAttrs: 256, MaxTokenBytes: 4 << 20}}

// version is a version of SOAP.
type version uint8

const (
	soap11 version = iota + 1
	soap12
)

// soapVersion returns the version of a namespace of SOAP bindings, or 0.
func soapVersion(namespace string) version {
	switch namespace {
	case nsSOAPBinding:
		return soap11
	case nsSOAP12:
		return soap12
	}
	return 0
}

// rootKind is what the root element of a file says it is.
type rootKind uint8

const (
	rootUnread    rootKind = iota // the reader refused the file before its root element
	rootWSDL                      // wsdl:definitions
	rootWSDL20                    // the description of WSDL 2.0
	rootSchema                    // xs:schema
	rootOldSchema                 // schema in a namespace of XML Schema before 2001
	rootOther
)

func rootKindOf(n xml.Name) rootKind {
	switch {
	case n == xml.Name{Space: nsWSDL, Local: "definitions"}:
		return rootWSDL
	case n == xml.Name{Space: nsWSDL20, Local: "description"}:
		return rootWSDL20
	case n == xml.Name{Space: nsXSD, Local: "schema"}:
		return rootSchema
	case n.Local == "schema" && slices.Contains(oldXSDNamespaces, n.Space):
		return rootOldSchema
	}
	return rootOther
}

// wsdlFile is one WSDL file of the document as the reader saw it. Its
// imports and inline schemas are in the loader.
type wsdlFile struct {
	path            string
	targetNamespace string
	messages        []*message
	portTypes       []*portType
	bindings        []*binding
	// encryptedBody and encryptedHeader hold the lines of every sp:Body and
	// every sp:Header in an sp:EncryptedParts of WS-SecurityPolicy: such a
	// policy encrypts the body or a header block. encryptedElements and
	// encryptedContent hold those of every sp:EncryptedElements and
	// sp:ContentEncryptedElements, which encrypt elements or their content.
	encryptedBody, encryptedHeader      []int
	encryptedElements, encryptedContent []int
}

type message struct {
	name   xml.Name
	line   int
	parts  []*messagePart
	byName map[string]*messagePart // built by part
}

type messagePart struct {
	name         string
	element, typ xml.Name // the zero Name if absent
	line         int
}

type portType struct {
	name       xml.Name
	line       int
	operations []*portTypeOperation
	byName     map[string][]*portTypeOperation // built by portTypeOperation
}

type portTypeOperation struct {
	name   string
	line   int
	input  *portTypeInput // nil without an input
	output bool
	// outMessage is the local name of the message of wsdl:output, "" if
	// it has none.
	outMessage string
}

type portTypeInput struct {
	name    string // "" if absent
	message xml.Name
	// actions are the Action attributes of WS-Addressing (wsam, wsaw,
	// WS-Addressing 1.0 and the submission of 2004, in this order), as
	// written.
	actions []string
	line    int
}

type binding struct {
	name, portType xml.Name
	line           int
	soap           *soapBinding // nil without soap:binding or soap12:binding
	operations     []*bindingOperation
}

type soapBinding struct {
	version   version
	style     string // "" if absent
	transport string
	line      int
}

type bindingOperation struct {
	name  string
	line  int
	soap  *soapOperation // nil without soap:operation or soap12:operation
	input *bindingInput  // nil without an input
}

type soapOperation struct {
	version   version
	action    string // soapAction as written
	hasAction bool
	style     string // "" if absent
	line      int
}

type bindingInput struct {
	name      string // "" if absent
	line      int
	body      *soapBody // nil without soap:body
	headers   []*soapHeader
	multipart int // the line of mime:multipartRelated, 0 without one
}

type soapBody struct {
	version   version
	use       string // "" if absent: literal (WS-I BP R2707)
	parts     []string
	hasParts  bool
	namespace string
	line      int
}

type soapHeader struct {
	version version
	message xml.Name
	part    string
	use     string
	line    int
}

// isDefinitions reports whether the root element of in is wsdl:definitions.
func isDefinitions(in io.Reader) bool {
	var r xmlstream.Reader
	defer r.Detach()
	root, err := start(&r, in)
	return err == nil && rootKindOf(root.Start.Name) == rootWSDL
}

// start resets r on in and reads up to the root element.
func start(r *xmlstream.Reader, in io.Reader) (*xmlstream.Token, error) {
	if err := r.Reset(in, readerConfig); err != nil {
		return nil, err
	}
	for {
		tok, err := r.Next()
		if err != nil {
			return nil, err
		}
		if tok.Kind == xmlstream.KindStart {
			return tok, nil
		}
	}
}

// readRoot reads the root element of a file.
func (l *loader) readRoot(f *file) {
	var r xmlstream.Reader
	defer r.Detach()
	root, err := start(&r, bytes.NewReader(f.data))
	if err != nil {
		l.readerError(f.path, 1, &r, err)
		return
	}
	f.root, f.rootName, f.rootLine = rootKindOf(root.Start.Name), expanded(root.Start.Name), int(root.Line)
	tns, _ := l.attr(&r, root, xml.Name{Local: "targetNamespace"})
	f.tns = collapse(tns)
}

// readerError reports an error of the reader in a file. first is the line
// of the file where the data that r reads starts.
func (l *loader) readerError(file string, first int, r *xmlstream.Reader, err error) {
	if xmlstream.IsMisuse(err) || xmlstream.IsInputFailure(err) {
		l.fail(fmt.Errorf("read %s: %w", file, err))
		return
	}
	line, _ := r.ErrorPos(err)
	at := first + int(max(line, 1)) - 1
	l.incomplete = true
	if feature, ok := xmlstream.UnsupportedFeatureOf(err); ok {
		switch feature {
		case xmlstream.UnsupportedNonUTF8:
			l.add(CodeDocumentUnsupported, file, at, "the file is not in UTF-8: convert the file to UTF-8")
		case xmlstream.UnsupportedDTD:
			l.add(CodeDocumentUnsupported, file, at, "the file has a DOCTYPE, which the validator does not support: remove the DOCTYPE")
		case xmlstream.UnsupportedXMLVersion:
			l.add(CodeDocumentUnsupported, file, at, "the file is not XML 1.0: use XML 1.0")
		case xmlstream.UnsupportedEntityReference:
			l.add(CodeDocumentUnsupported, file, at, "the file refers to an entity that no DTD declares: replace the entity by its character")
		default:
			l.add(CodeDocumentUnsupported, file, at, "the file uses a feature of XML that the validator does not support")
		}
		return
	}
	if limit, ok := xmlstream.LimitOf(err); ok {
		switch limit {
		case xmlstream.LimitDepth:
			l.add(CodeDocumentUnsupported, file, at, "the file nests elements deeper than %d levels, a limit of the validator", readerConfig.Limits.MaxDepth)
		case xmlstream.LimitAttrs:
			l.add(CodeDocumentUnsupported, file, at, "an element has more than %d attributes, a limit of the validator", readerConfig.Limits.MaxAttrs)
		default:
			l.add(CodeDocumentUnsupported, file, at, "a name, value or text has more than 4 MiB, a limit of the validator")
		}
		return
	}
	l.add(CodeDocumentInvalid, file, at, "the file is not well-formed XML: %s", err.Error())
}

// attr returns the value of an attribute of a start token.
func (l *loader) attr(r *xmlstream.Reader, tok *xmlstream.Token, name xml.Name) (string, bool) {
	for i := range tok.Start.Attr {
		a := &tok.Start.Attr[i]
		if a.Name != name {
			continue
		}
		v, err := r.AttrValue(a)
		if err != nil {
			l.fail(err)
			return "", false
		}
		return v, true
	}
	return "", false
}

// hasAttr reports whether a start token has an attribute.
func hasAttr(tok *xmlstream.Token, name xml.Name) bool {
	return slices.ContainsFunc(tok.Start.Attr, func(a xmlstream.Attr) bool { return a.Name == name })
}

// wctx is what an element of a WSDL file is to the reader.
type wctx uint8

const (
	wSkip              wctx = iota // in wsdl:documentation or in an inline schema: nothing below counts
	wOther                         // an element the reader does not use; xml:base and policies below it count
	wDefinitions                   // the root
	wTypes                         // wsdl:types
	wSchema                        // an inline schema; its content is read by the scan of schema documents
	wMessage                       // wsdl:message
	wPortType                      // wsdl:portType
	wPortTypeOperation             // wsdl:operation of a portType
	wBinding                       // wsdl:binding
	wBindingOperation              // wsdl:operation of a binding
	wBindingInput                  // wsdl:input of a binding operation
	wBindingOutput                 // wsdl:output of a binding operation
	wBindingFault                  // wsdl:fault of a binding operation
	wHeader                        // soap:header
	wEncryptedParts                // sp:EncryptedParts
)

// nsDecl is a namespace declaration; prefix "" declares the default.
type nsDecl struct{ prefix, uri string }

// wframe is an open element.
type wframe struct {
	ctx    wctx
	decls  []nsDecl
	schema *pendingSchema // for wSchema
	spNS   string         // for wEncryptedParts: its namespace
	// scope is, for wTypes, what its inline schemas inherit; nil until the
	// first of them.
	scope []scopeDecl
}

// pendingSchema is an inline schema whose end the reader has not reached.
type pendingSchema struct {
	name           string // "" for a schema in an old namespace, which is not extracted
	line           int
	start, nameEnd int64    // offsets in the file: the '<', and the end of the element name
	own            []nsDecl // the declarations of its own element
	// replaced is the embedded schema that takes the place of a schema in
	// its namespace (design 3.5, W3).
	replaced *wellKnown
}

// scopeDecl is a namespace declaration that an inline schema inherits,
// written as it goes into the extract.
type scopeDecl struct {
	prefix  string
	written []byte
}

// wsdlWalk reads one WSDL file.
type wsdlWalk struct {
	l     *loader
	f     *file
	w     *wsdlFile
	r     *xmlstream.Reader
	stack []wframe
	n     int // the inline schemas so far
	// written holds the declarations of wsdl:definitions as an inline schema
	// inherits them, by prefix. They can take megabytes, and a file can hold
	// thousands of inline schemas, so each is written once per file.
	written map[string][]byte

	// The components being read.
	message  *message
	portType *portType
	ptOp     *portTypeOperation
	binding  *binding
	bOp      *bindingOperation
	bIn      *bindingInput
}

// walkWSDL reads a WSDL file (design 3.2), once.
func (l *loader) walkWSDL(f *file) {
	if f.walked {
		return
	}
	f.walked = true
	w := &wsdlWalk{l: l, f: f, w: &wsdlFile{path: f.path, targetNamespace: f.tns}, written: map[string][]byte{}}
	l.wsdlBytes += int64(len(f.data))
	l.wsdl = append(l.wsdl, w.w)
	var r xmlstream.Reader
	defer r.Detach()
	w.r = &r
	root, err := start(&r, bytes.NewReader(f.data))
	if err != nil {
		l.readerError(f.path, 1, &r, err)
		return
	}
	w.stack = append(w.stack, wframe{ctx: wDefinitions, decls: w.declarations(root)})
	w.checkBase(root)
	// Once a limit of the whole document stops the walk, nothing more of
	// the file counts (design 3.3).
	for l.failure == nil && !l.stopped {
		tok, err := r.Next()
		if err != nil {
			if !xmlstream.IsEOF(err) {
				l.readerError(f.path, 1, &r, err)
			}
			return
		}
		switch tok.Kind {
		case xmlstream.KindStart:
			w.start(tok)
		case xmlstream.KindEnd:
			w.end(tok)
		}
	}
}

func (w *wsdlWalk) start(tok *xmlstream.Token) {
	parent := w.stack[len(w.stack)-1]
	if parent.ctx == wSkip || parent.ctx == wSchema {
		w.stack = append(w.stack, wframe{ctx: wSkip})
		return
	}
	fr := wframe{decls: w.declarations(tok)}
	if tok.Start.Name == (xml.Name{Space: nsWSDL, Local: "documentation"}) {
		fr.ctx = wSkip // it may hold HTML
	} else {
		fr.ctx = w.element(parent, tok, &fr)
		if fr.ctx != wSchema {
			w.checkBase(tok) // the scan of the schema checks its own elements
		}
	}
	w.stack = append(w.stack, fr)
}

func (w *wsdlWalk) end(tok *xmlstream.Token) {
	fr := w.stack[len(w.stack)-1]
	w.stack = w.stack[:len(w.stack)-1]
	if fr.ctx == wSchema {
		w.endSchema(fr.schema, tok.EndOffset)
	}
}

// element reads an element and says what it is.
func (w *wsdlWalk) element(parent wframe, tok *xmlstream.Token, fr *wframe) wctx {
	name := tok.Start.Name
	// WS-SecurityPolicy may sit in any extension element.
	if name.Space == nsSP2005 || name.Space == nsSP200702 {
		switch {
		case name.Local == "EncryptedParts":
			fr.spNS = name.Space
			return wEncryptedParts
		case name.Local == "Body" && parent.ctx == wEncryptedParts && parent.spNS == name.Space:
			w.w.encryptedBody = append(w.w.encryptedBody, int(tok.Line))
			return wOther
		case name.Local == "Header" && parent.ctx == wEncryptedParts && parent.spNS == name.Space:
			w.w.encryptedHeader = append(w.w.encryptedHeader, int(tok.Line))
			return wOther
		case name.Local == "EncryptedElements":
			w.w.encryptedElements = append(w.w.encryptedElements, int(tok.Line))
			return wOther
		case name.Local == "ContentEncryptedElements":
			w.w.encryptedContent = append(w.w.encryptedContent, int(tok.Line))
			return wOther
		}
	}
	isWSDL := func(local string) bool { return name == xml.Name{Space: nsWSDL, Local: local} }
	v := soapVersion(name.Space)
	switch parent.ctx {
	case wDefinitions:
		switch {
		case isWSDL("import"):
			w.wsdlImport(tok)
		case isWSDL("types"):
			return wTypes
		case isWSDL("message"):
			w.readMessage(tok)
			return wMessage
		case isWSDL("portType"):
			w.readPortType(tok)
			return wPortType
		case isWSDL("binding"):
			w.readBinding(tok)
			return wBinding
		}
	case wTypes:
		switch rootKindOf(name) {
		case rootSchema:
			w.beginSchema(tok, fr)
			return wSchema
		case rootOldSchema:
			w.l.oldSchema(w.f.path, int(tok.Line))
			w.beginOldSchema(tok, fr)
			return wSchema
		}
	case wMessage:
		if isWSDL("part") {
			w.readPart(tok)
		}
	case wPortType:
		if isWSDL("operation") {
			w.readPortTypeOperation(tok)
			return wPortTypeOperation
		}
	case wPortTypeOperation:
		switch {
		case isWSDL("input"):
			w.readPortTypeInput(tok)
		case isWSDL("output"):
			w.ptOp.output = true
			if m, ok := w.attr(tok, xml.Name{Local: "message"}); ok {
				_, w.ptOp.outMessage, _ = cutQName(collapse(m))
			}
		}
	case wBinding:
		switch {
		case v != 0 && name.Local == "binding":
			w.readSOAPBinding(tok, v)
		case isWSDL("operation"):
			w.readBindingOperation(tok)
			return wBindingOperation
		}
	case wBindingOperation:
		switch {
		case v != 0 && name.Local == "operation":
			w.readSOAPOperation(tok, v)
		case isWSDL("input"):
			w.readBindingInput(tok)
			return wBindingInput
		case isWSDL("output"):
			return wBindingOutput
		case isWSDL("fault"):
			return wBindingFault
		}
	case wBindingInput, wBindingOutput:
		input := parent.ctx == wBindingInput
		switch {
		case v != 0 && name.Local == "body":
			w.readSOAPBody(tok, v, input)
		case v != 0 && name.Local == "header":
			w.readSOAPHeader(tok, v, input)
			return wHeader
		case input && name == xml.Name{Space: nsMIME, Local: "multipartRelated"}:
			w.bIn.multipart = int(tok.Line)
		}
	case wHeader:
		if v != 0 && name.Local == "headerfault" {
			w.use(tok, v, "headerfault")
		}
	case wBindingFault:
		if v != 0 && name.Local == "fault" {
			w.use(tok, v, "fault")
		}
	}
	return wOther
}

// The components and what the reader takes from them.

func (w *wsdlWalk) wsdlImport(tok *xmlstream.Token) {
	ns, hasNS := w.required(tok, "namespace", "wsdl:import")
	loc, _ := w.required(tok, "location", "wsdl:import")
	w.l.queue = append(w.l.queue, &reference{
		kind: refWSDLImport, file: w.f.path, line: int(tok.Line),
		namespace: ns, hasNamespace: hasNS, location: loc,
	})
}

func (w *wsdlWalk) readMessage(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:message")
	w.message = &message{name: w.component(name), line: int(tok.Line)}
	w.w.messages = append(w.w.messages, w.message)
}

func (w *wsdlWalk) readPart(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:part")
	p := &messagePart{name: name, line: int(tok.Line)}
	element, hasElement := w.qname(tok, "element", "wsdl:part", false)
	typ, hasType := w.qname(tok, "type", "wsdl:part", false)
	p.element, p.typ = element, typ
	switch {
	case hasElement && hasType:
		w.invalid(tok, "the wsdl:part %s has both the attribute element and type; it needs one of them", quote(name))
	case !hasElement && !hasType && !hasAttr(tok, xml.Name{Local: "element"}) && !hasAttr(tok, xml.Name{Local: "type"}):
		w.invalid(tok, "the wsdl:part %s has neither the attribute element nor type; it needs one of them", quote(name))
	}
	w.message.parts = append(w.message.parts, p)
}

func (w *wsdlWalk) readPortType(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:portType")
	w.portType = &portType{name: w.component(name), line: int(tok.Line)}
	w.w.portTypes = append(w.w.portTypes, w.portType)
}

func (w *wsdlWalk) readPortTypeOperation(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:operation")
	w.ptOp = &portTypeOperation{name: name, line: int(tok.Line)}
	w.portType.operations = append(w.portType.operations, w.ptOp)
}

func (w *wsdlWalk) readPortTypeInput(tok *xmlstream.Token) {
	if w.ptOp.input != nil {
		w.invalid(tok, "the wsdl:operation %s has a second wsdl:input", quote(w.ptOp.name))
		return
	}
	in := &portTypeInput{line: int(tok.Line)}
	if name, ok := w.attr(tok, xml.Name{Local: "name"}); ok {
		in.name = collapse(name)
	}
	in.message, _ = w.qname(tok, "message", "wsdl:input", true)
	for _, ns := range []string{nsWSAM, nsWSAW, nsWSA10, nsWSA2004} {
		if a, ok := w.attr(tok, xml.Name{Space: ns, Local: "Action"}); ok {
			in.actions = append(in.actions, a)
		}
	}
	w.ptOp.input = in
}

func (w *wsdlWalk) readBinding(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:binding")
	w.binding = &binding{name: w.component(name), line: int(tok.Line)}
	w.binding.portType, _ = w.qname(tok, "type", "wsdl:binding", true)
	w.w.bindings = append(w.w.bindings, w.binding)
}

func (w *wsdlWalk) readSOAPBinding(tok *xmlstream.Token, v version) {
	if w.binding.soap != nil {
		w.invalid(tok, "the wsdl:binding %s has a second SOAP binding element", quote(w.binding.name.Local))
		return
	}
	b := &soapBinding{version: v, style: w.style(tok), line: int(tok.Line)}
	if t, ok := w.attr(tok, xml.Name{Local: "transport"}); ok {
		b.transport = collapse(t)
	}
	w.binding.soap = b
}

func (w *wsdlWalk) readBindingOperation(tok *xmlstream.Token) {
	name, _ := w.required(tok, "name", "wsdl:operation")
	w.bOp = &bindingOperation{name: name, line: int(tok.Line)}
	w.binding.operations = append(w.binding.operations, w.bOp)
}

func (w *wsdlWalk) readSOAPOperation(tok *xmlstream.Token, v version) {
	if w.bOp.soap != nil {
		w.invalid(tok, "the wsdl:operation %s has a second SOAP operation element", quote(w.bOp.name))
		return
	}
	o := &soapOperation{version: v, style: w.style(tok), line: int(tok.Line)}
	o.action, o.hasAction = w.attr(tok, xml.Name{Local: "soapAction"})
	w.bOp.soap = o
}

func (w *wsdlWalk) readBindingInput(tok *xmlstream.Token) {
	in := &bindingInput{line: int(tok.Line)}
	if name, ok := w.attr(tok, xml.Name{Local: "name"}); ok {
		in.name = collapse(name)
	}
	if w.bOp.input != nil {
		w.invalid(tok, "the wsdl:operation %s has a second wsdl:input", quote(w.bOp.name))
	} else {
		w.bOp.input = in
	}
	w.bIn = in // a second input is read for its findings and then dropped
}

func (w *wsdlWalk) readSOAPBody(tok *xmlstream.Token, v version, input bool) {
	use := w.use(tok, v, "body")
	if !input {
		return
	}
	if w.bIn.body != nil {
		w.invalid(tok, "the wsdl:input has a second %sbody", soapPrefix(v))
		return
	}
	b := &soapBody{version: v, use: use, line: int(tok.Line)}
	if parts, ok := w.attr(tok, xml.Name{Local: "parts"}); ok {
		b.parts, b.hasParts = xmlFields(parts), true
	}
	if ns, ok := w.attr(tok, xml.Name{Local: "namespace"}); ok {
		b.namespace = collapse(ns)
	}
	w.bIn.body = b
}

func (w *wsdlWalk) readSOAPHeader(tok *xmlstream.Token, v version, input bool) {
	h := &soapHeader{version: v, use: w.use(tok, v, "header"), line: int(tok.Line)}
	h.message, _ = w.qname(tok, "message", soapPrefix(v)+"header", true)
	h.part, _ = w.required(tok, "part", soapPrefix(v)+"header")
	if input {
		w.bIn.headers = append(w.bIn.headers, h)
	}
}

// style checks the style of soap:binding or soap:operation.
func (w *wsdlWalk) style(tok *xmlstream.Token) string {
	s, ok := w.attr(tok, xml.Name{Local: "style"})
	if !ok {
		return ""
	}
	s = collapse(s)
	if s != "document" && s != "rpc" {
		w.invalid(tok, "the style %s is neither document nor rpc", quote(s))
	}
	return s
}

// use checks the use of soap:body, soap:header, soap:headerfault or
// soap:fault (spec 010: rpc/encoded and document/encoded are out of scope).
func (w *wsdlWalk) use(tok *xmlstream.Token, v version, element string) string {
	u, ok := w.attr(tok, xml.Name{Local: "use"})
	if !ok {
		return ""
	}
	u = collapse(u)
	switch u {
	case "literal":
	case "encoded":
		w.l.add(CodeDocumentUnsupported, w.f.path, int(tok.Line), "%s%s has use=\"encoded\": the validator does not support SOAP encoding", soapPrefix(v), element)
	default:
		w.invalid(tok, "the use %s of %s%s is neither literal nor encoded", quote(u), soapPrefix(v), element)
	}
	return u
}

// soapPrefix is the usual prefix of the binding namespace of a version.
func soapPrefix(v version) string {
	if v == soap12 {
		return "soap12:"
	}
	return "soap:"
}

// Inline schemas (design 3.3).

func (w *wsdlWalk) beginSchema(tok *xmlstream.Token, fr *wframe) {
	w.n++
	start := tok.StartOffset
	s := &pendingSchema{
		name:    fmt.Sprintf("%s#%d", w.f.path, w.n),
		line:    int(tok.Line),
		start:   start,
		nameEnd: nameEnd(w.f.data, start),
		own:     fr.decls,
	}
	tns, _ := w.attr(tok, xml.Name{Local: "targetNamespace"})
	if e := wellKnownFor(collapse(tns)); e != nil && e.namespace != nsXSD {
		s.replaced = e
	}
	fr.schema = s
}

// beginOldSchema starts a schema in a namespace of XML Schema before 2001.
// It has a finding of its own and is not extracted, but it counts against
// the limits like any other.
func (w *wsdlWalk) beginOldSchema(tok *xmlstream.Token, fr *wframe) {
	fr.schema = &pendingSchema{line: int(tok.Line), start: tok.StartOffset, own: fr.decls}
}

// endSchema extracts an inline schema. It counts the schema against the
// limits before it builds anything, and builds nothing once the walk has
// stopped (design 3.3). The declarations it inherits go right after its
// element name, without a line break, so that a line L of the extract is
// line L-1 below the xs:schema element in the file.
func (w *wsdlWalk) endSchema(s *pendingSchema, end int64) {
	l := w.l
	if l.stopped {
		return
	}
	scope := w.scope()
	own := make(map[string]bool, len(s.own))
	for _, d := range s.own {
		own[d.prefix] = true
	}
	n := end - s.start
	for _, d := range scope {
		if !own[d.prefix] {
			n += int64(len(d.written))
		}
	}
	extract := s.name != "" && s.replaced == nil
	if extract && n > maxFileBytes {
		l.unusable(CodeDocumentUnsupported, w.f.path, s.line, "the schema has more than 64 MiB with the namespace declarations it inherits, a limit of the validator")
		return
	}
	if !l.count(n, w.f.path, s.line) || s.name == "" {
		return
	}
	if s.replaced != nil {
		// The document's own copy of a schema that the validator embeds:
		// the embedded one takes its place, so that a copy whose Body is
		// lax cannot switch the check off (design 3.5, W3).
		l.imported[s.replaced.namespace] = true
		l.warn(w.f.path, s.line, "the schema of the namespace %s is replaced by the validator's own: the validator uses its copy of the schema", quote(s.replaced.namespace))
		return
	}
	l.wsdlBytes -= end - s.start // counted as a schema from now on
	data := make([]byte, 0, n)
	data = append(data, w.f.data[s.start:s.nameEnd]...)
	for _, d := range scope {
		if !own[d.prefix] {
			data = append(data, d.written...)
		}
	}
	data = append(data, w.f.data[s.nameEnd:end]...)
	l.addInline(&schemaDoc{name: s.name, file: w.f.path, line: s.line, data: data, imported: true})
}

// nameEnd returns the offset after the element name of the start tag at
// start.
func nameEnd(data []byte, start int64) int64 {
	i := start + 1
	for i < int64(len(data)) {
		switch data[i] {
		case ' ', '\t', '\n', '\r', '/', '>':
			return i
		}
		i++
	}
	return i
}

// scope returns the namespace declarations in scope of the open wsdl:types,
// sorted by prefix: those of wsdl:definitions and of wsdl:types. An inline
// schema inherits those it does not make itself, since the library would
// find their prefixes unbound (R0, tested). The default namespace counts
// unless it is empty. The scope is built once per wsdl:types, of entries
// written once per file; an element holds at most 256 declarations.
func (w *wsdlWalk) scope() []scopeDecl {
	types := &w.stack[len(w.stack)-1]
	if types.scope != nil {
		return types.scope
	}
	if len(w.written) == 0 {
		for _, d := range w.stack[0].decls {
			w.written[d.prefix] = appendDecl(nil, d)
		}
	}
	in := map[string][]byte{}
	for _, d := range w.stack[0].decls {
		in[d.prefix] = w.written[d.prefix]
	}
	for _, d := range types.decls {
		in[d.prefix] = appendDecl(nil, d)
	}
	delete(in, "xml")
	scope := make([]scopeDecl, 0, len(in))
	for _, prefix := range slices.Sorted(maps.Keys(in)) {
		if prefix == "" && bytes.Equal(in[prefix], []byte(` xmlns=""`)) {
			continue
		}
		scope = append(scope, scopeDecl{prefix, in[prefix]})
	}
	types.scope = scope
	return scope
}

// appendDecl writes a namespace declaration for an extract.
func appendDecl(b []byte, d nsDecl) []byte {
	b = append(b, " xmlns"...)
	if d.prefix != "" {
		b = append(b, ':')
		b = append(b, d.prefix...)
	}
	b = append(b, `="`...)
	b = appendEscaped(b, d.uri)
	return append(b, '"')
}

// appendEscaped escapes a namespace name for an attribute value. Tabs and
// line breaks are escaped too: the reader would turn them into spaces.
func appendEscaped(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			b = append(b, "&amp;"...)
		case '<':
			b = append(b, "&lt;"...)
		case '"':
			b = append(b, "&quot;"...)
		case '\t':
			b = append(b, "&#9;"...)
		case '\n':
			b = append(b, "&#10;"...)
		case '\r':
			b = append(b, "&#13;"...)
		default:
			b = append(b, c)
		}
	}
	return b
}

// Helpers.

// declarations returns the namespace declarations of a start token.
func (w *wsdlWalk) declarations(tok *xmlstream.Token) []nsDecl {
	var out []nsDecl
	for i := range tok.Start.Attr {
		a := &tok.Start.Attr[i]
		if !xmlstream.IsExpandedNamespaceName(a.Name) {
			continue
		}
		uri, err := w.r.AttrValue(a)
		if err != nil {
			w.l.fail(err)
			return nil
		}
		prefix := a.Name.Local
		if prefix == "xmlns" {
			prefix = ""
		}
		out = append(out, nsDecl{prefix, uri})
	}
	return out
}

// checkBase refuses xml:base: it changes where relative locations point,
// and the walk would read other files than the library.
func (w *wsdlWalk) checkBase(tok *xmlstream.Token) {
	if hasAttr(tok, xml.Name{Space: nsXML, Local: "base"}) {
		w.l.xmlBase(w.f.path, int(tok.Line))
	}
}

func (w *wsdlWalk) attr(tok *xmlstream.Token, name xml.Name) (string, bool) {
	return w.l.attr(w.r, tok, name)
}

// required returns an attribute that WSDL 1.1 requires, white space
// collapsed. An absent or empty one is API_DOCUMENT_INVALID.
func (w *wsdlWalk) required(tok *xmlstream.Token, local, element string) (string, bool) {
	v, ok := w.attr(tok, xml.Name{Local: local})
	v = collapse(v)
	if !ok || v == "" {
		w.invalid(tok, "%s has no attribute %s", element, local)
		return "", false
	}
	return v, true
}

// qname resolves an attribute whose value is a qualified name, in the
// declarations in scope of its element.
func (w *wsdlWalk) qname(tok *xmlstream.Token, local, element string, required bool) (xml.Name, bool) {
	v, ok := w.attr(tok, xml.Name{Local: local})
	v = collapse(v)
	if !ok || v == "" {
		if required || ok {
			w.invalid(tok, "%s has no attribute %s", element, local)
		}
		return xml.Name{}, false
	}
	prefix, name, prefixed := strings.Cut(v, ":")
	if !prefixed {
		prefix, name = "", v
	}
	if name == "" || prefixed && prefix == "" || strings.ContainsRune(name, ':') {
		w.invalid(tok, "the attribute %s of %s is no qualified name: %s", local, element, quote(v))
		return xml.Name{}, false
	}
	ns, ok := w.r.Lookup(prefix)
	if !ok {
		w.invalid(tok, "the prefix %s of the attribute %s of %s is not declared", quote(prefix), local, element)
		return xml.Name{}, false
	}
	return xml.Name{Space: ns, Local: name}, true
}

// component names a component of the file: its target namespace and name.
func (w *wsdlWalk) component(name string) xml.Name {
	return xml.Name{Space: w.w.targetNamespace, Local: name}
}

func (w *wsdlWalk) invalid(tok *xmlstream.Token, format string, args ...any) {
	w.l.add(CodeDocumentInvalid, w.f.path, int(tok.Line), format, args...)
}
