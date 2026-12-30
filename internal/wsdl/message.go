package wsdl

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"

	"github.com/jacoelho/xsd/pkg/xmlstream"
)

// Pass 1 reads the envelope once with the XML reader of the XSD library and
// checks what the schemas cannot: the envelope of the version of the media
// type, the operation of the element in Body, the actions of the request,
// processing instructions, schema hints, the fixed limits for XML and the
// rules of xop:Include (spec 010, Pass 1 and MTOM). It records the edits of
// pass 2 and measures the stream that pass 2 reads.

// rawBound is what the raw scan of Cost finds in an envelope.
type rawBound struct {
	// longestToken is the longest run of raw bytes between two tags, with
	// CDATA sections, comments and processing instructions in it, or the
	// longest raw tag, whichever is longer.
	longestToken int64
	startTags    int64
}

// textBound scans an envelope without parsing it and allocates nothing. Its
// longestToken is never below what pass 1 measures, since raw bytes are
// never fewer than decoded ones (FuzzTextBound). The bound needs no
// validation logic: pass 1 reads with it as its token limit, so a wrong
// bound turns into request_too_complex, never into memory.
func textBound(env []byte) rawBound {
	var b rawBound
	var run int64
	for i := 0; i < len(env); {
		if env[i] != '<' {
			j := bytes.IndexByte(env[i:], '<')
			if j < 0 {
				run += int64(len(env) - i)
				break
			}
			run += int64(j)
			i += j
			continue
		}
		rest := env[i:]
		var n int
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			n = spanTo(rest, 4, "-->")
			run += int64(n)
		case bytes.HasPrefix(rest, []byte("<![CDATA[")):
			n = spanTo(rest, 9, "]]>")
			run += int64(n)
		case bytes.HasPrefix(rest, []byte("<?")):
			n = spanTo(rest, 2, "?>")
			run += int64(n)
		default:
			// A start tag, an end tag, or markup the reader refuses, such
			// as a DOCTYPE.
			if len(rest) > 1 && rest[1] != '/' && rest[1] != '!' {
				b.startTags++
			}
			b.longestToken = max(b.longestToken, run)
			run = 0
			n = tagLen(rest)
			b.longestToken = max(b.longestToken, int64(n))
		}
		i += n
	}
	b.longestToken = max(b.longestToken, run)
	return b
}

// spanTo returns the length of markup that starts at rest[0] and ends with
// end, searched from offset from; all of rest if it does not end.
func spanTo(rest []byte, from int, end string) int {
	if j := bytes.Index(rest[from:], []byte(end)); j >= 0 {
		return from + j + len(end)
	}
	return len(rest)
}

// tagLen returns the length of the tag that starts at t[0]: up to the first
// ">" outside a quoted value, all of t if there is none.
func tagLen(t []byte) int {
	for i := 1; i < len(t); i++ {
		switch t[i] {
		case '>':
			return i + 1
		case '"', '\'':
			j := bytes.IndexByte(t[i+1:], t[i])
			if j < 0 {
				return len(t)
			}
			i += j + 1
		}
	}
	return len(t)
}

func xmlSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// attrSpans appends the span of every attribute of a start tag to dst, in
// the order of the tag: from the white space before its name through its
// closing quote, so that cutting a span leaves a well-formed tag (FuzzAttrSpans).
// The reader keeps no offsets of attributes. tag is a start tag that the
// reader read, so it is well-formed.
func attrSpans(tag []byte, dst [][2]int) [][2]int {
	i := 1
	for i < len(tag) && !xmlSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	for i < len(tag) {
		s := i
		for i < len(tag) && xmlSpace(tag[i]) {
			i++
		}
		if i == len(tag) || tag[i] == '/' || tag[i] == '>' {
			break
		}
		for i < len(tag) && tag[i] != '=' {
			i++
		}
		i++
		for i < len(tag) && xmlSpace(tag[i]) {
			i++
		}
		if i >= len(tag) {
			break
		}
		j := bytes.IndexByte(tag[i+1:], tag[i])
		if j < 0 {
			break
		}
		i += j + 2
		dst = append(dst, [2]int{s, i})
	}
	return dst
}

// maxPlace is the length of a place in bytes. The detail of an answer is
// shorter still: extproc leaves out one above 512 characters.
const maxPlace = 1024

// place writes the path of an element from the root, "/Envelope/Body/op",
// up to the first name that the schemas do not declare, so that it holds no
// name of the request alone (spec 010, Errors). It is "/" for none.
func (d *Document) place(path []string) string {
	var b strings.Builder
	for _, name := range path {
		if name == "" || !d.declared[name] || b.Len()+1+len(name) > maxPlace {
			break
		}
		b.WriteByte('/')
		b.WriteString(name)
	}
	if b.Len() == 0 {
		return "/"
	}
	return b.String()
}

// The fixed limits of pass 1 (decided, Andreas, 2026-12-28): the element
// names and namespace declarations of the open elements, which the reader
// holds while they are open (250 declarations on each of 100 levels held
// 2.53 MB, 99 nested names of 100 KB held 16.2 MB, tested), and the
// attributes removed from header blocks, each an edit.
const (
	maxScope       = 64 << 10
	maxHeaderEdits = 1024
)

// edit cuts env[start:end] from the stream of pass 2 and, if insert is
// set, puts the base64 text of part in its place.
type edit struct {
	start, end int
	part       []byte
	insert     bool
}

// carrier is an action of the request, with the place a detail names. A
// carrier byName is a piece of the request target, which names an
// operation by its name, by an action or by the name of a message; mark
// holds its marks. A target carrier holds the whole target and stands for
// each such piece of it.
type carrier struct {
	value, in, at  string
	byName, target bool
	mark           pieceMark
}

// names reports whether a carrier names an operation. A piece that is the
// name of an operation names only the operations of that name (decided,
// Andreas, 2026-12-29). If it is also an action or a message name of an
// operation of another name, it names none (decided, Andreas, 2026-12-29):
// Axis2 looks a piece up as a name first, but as an action first if the
// portType comes from an imported WSDL of another namespace (tested, Axis2
// 1.6.4 and 2.0.2).
func (c *carrier) names(op *operation) bool {
	switch {
	case c.mark == markName|markAlias:
		return false
	case c.mark == markName:
		return op.key.name == c.value
	case c.byName && (op.inMessage == c.value || op.outMessage == c.value):
		return true
	}
	return op.actions[c.value]
}

// scanned is what pass 1 hands to pass 2.
type scanned struct {
	op    *operation // the operation, also with a violation once it is known
	edits []edit     // sorted and disjoint
	// streamBytes is what the edited stream yields; longestToken its
	// longest decoded text run, with CDATA sections and comments in it,
	// or its longest raw start tag.
	streamBytes, longestToken int64
	// afterBody is set if the first child of Envelope that its content
	// model refuses is an element of another namespace after Body in SOAP
	// 1.1, which SOAP 1.1 allows and WS-I forbids (R1011). The edits change
	// no child of Envelope, so pass 2 refuses the same child.
	afterBody bool
}

// removedAttribute reports whether an attribute of a header block is left
// out of pass 2: those of the envelope namespace of the message, of
// WS-Security and of WS-Addressing (spec 010, Pass 2).
func removedAttribute(n xml.Name, envNS string) bool {
	switch n.Space {
	case envNS, nsWSU, nsWSSE, nsWSSE11:
		return true
	}
	return addressing(n.Space)
}

// addressing reports whether a namespace is one of WS-Addressing.
func addressing(ns string) bool { return ns == nsWSA10 || ns == nsWSA04 || ns == nsWSA0403 }

// pass1 is the state of one pass over an envelope.
type pass1 struct {
	ctx      context.Context
	d        *Document
	o        Options
	env      []byte
	envNS    string
	table    *table
	carriers []carrier
	r        xmlstream.Reader

	names []string // the local names of the open elements, from the root
	scope []int64  // the bytes each open element adds to inScope
	// inScope sums the raw qualified names and namespace declarations of
	// the open elements.
	inScope int64
	spans   [][2]int

	header, body bool // the open element at depth 2 is Header, or the first Body
	bodySeen     bool
	envelope     uint8 // where the children of Envelope stand in its content model
	bodyElement  bool  // the first Body has its element
	actions      int   // wsa:Action blocks seen
	inAction     bool
	actionText   []byte

	s           scanned
	headerEdits int
	run         int64

	// compared counts the comparisons of target pieces with operations
	// since ctx was last read; err is the error of ctx once it is done.
	compared int
	err      error

	// att holds the parts of an MTOM message, nil without MTOM.
	att *attachments
	// kids records for each open element what its content holds so far.
	kids []uint8
	// include is the depth of the open xop:Include, 0 if none; it started
	// at includeStart and names the part includePart.
	include      int
	includeStart int64
	includePart  int
}

// xopInclude is the element of XOP that names a part.
var xopInclude = xml.Name{Space: nsXOP, Local: "Include"}

// Where the children of Envelope stand in its content model, Header? Body,
// which both envelope schemas share (pass1.envelope).
const (
	envelopeStart   uint8 = iota
	envelopeHeader        // after Header
	envelopeBody          // after Body
	envelopeRefused       // a child that the content model refuses
)

// What the content of an open element holds so far (pass1.kids).
const (
	hasContent   uint8 = 1 << iota // a child element, text or a comment
	holdsInclude                   // an xop:Include
)

// scan runs pass 1 over env with the default switches. bound is
// textBound's longest token, which limits every token of the reader. It
// returns a violation or what pass 2 needs; an error says that the check
// could not end, because ctx is done or the package has a defect.
func (d *Document) scan(ctx context.Context, env []byte, v version, carriers []carrier, bound int64) (scanned, *Violation, error) {
	return d.scanParts(ctx, Options{}, env, v, carriers, bound, nil)
}

// scanParts is scan with the switches of o, for an envelope with the parts
// of an MTOM message, or nil without MTOM: then every xop:Include is
// refused.
func (d *Document) scanParts(ctx context.Context, o Options, env []byte, v version, carriers []carrier, bound int64, att *attachments) (scanned, *Violation, error) {
	p := &pass1{ctx: ctx, d: d, o: o, env: env, envNS: envelopeNamespace(v), table: &d.tables[v], carriers: carriers, att: att}
	p.s.streamBytes = int64(len(env))
	err := p.r.Reset(ctxReader{ctx, bytes.NewReader(env)}, messageReader(int64(len(env)), bound))
	for err == nil {
		var tok *xmlstream.Token
		tok, err = p.r.Next()
		if err != nil {
			break
		}
		if v := p.token(tok); v != nil {
			p.r.Detach()
			switch v {
			case errSpans:
				return p.s, nil, errors.New("pass 1 found other attributes in a start tag than the reader")
			case errDone:
				return p.s, nil, p.err
			}
			return p.s, v, nil
		}
	}
	p.r.Detach()
	if !xmlstream.IsEOF(err) {
		v, err := readerViolation(ctx, err)
		return p.s, v, err
	}
	p.s.longestToken = max(p.s.longestToken, p.run)
	if !p.bodySeen {
		return p.s, invalidAt("/Envelope/Body", "required"), nil
	}
	if att != nil {
		for n := 1; n < len(att.used); n++ {
			if !att.used[n] {
				// MTOM allows such a part (4.3.1.1); it would pass
				// unchecked (spec 010, MTOM).
				return p.s, attachmentAt(InPart, strconv.Itoa(n+1), "unreferenced"), nil
			}
		}
	}
	if p.s.op == nil {
		return p.s, nil, errors.New("pass 1 found no operation in a message with a Body")
	}
	return p.s, nil, nil
}

// messageReader is the configuration of the reader of pass 1 (design 4.5):
// the limits of pass 2, and a token limit of the bound or 64 KiB, whichever
// is more, so that a start tag with 256 attributes fits.
func messageReader(input, bound int64) xmlstream.Config {
	return xmlstream.Config{
		EmitCommentPI: true,
		Limits: xmlstream.Limits{
			MaxInputBytes: input,
			MaxTokenBytes: max(bound, tokenFloor),
			MaxAttrs:      maxAttributes,
			MaxDepth:      maxDepth,
		},
	}
}

// readerViolation maps an error of the reader by its class; its text can
// hold values of the message and is never read. What the reader refuses has
// no place.
func readerViolation(ctx context.Context, err error) (*Violation, error) {
	switch {
	case xmlstream.IsInputFailure(err):
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		return nil, errors.New("pass 1 could not read the message")
	case xmlstream.IsMisuse(err):
		return nil, errors.New("pass 1 misused the XML reader")
	}
	if l, ok := xmlstream.LimitOf(err); ok {
		return tooComplexAt("", readerLimitRule(l)), nil
	}
	if f, ok := xmlstream.UnsupportedFeatureOf(err); ok {
		switch f {
		case xmlstream.UnsupportedDTD:
			return invalidAt("", "doctype"), nil
		case xmlstream.UnsupportedNonUTF8:
			return invalidAt("", "encoding"), nil
		case xmlstream.UnsupportedXMLVersion:
			return invalidAt("", "xmlVersion"), nil
		case xmlstream.UnsupportedEntityReference:
			return invalidAt("", "entity"), nil
		}
	}
	return invalidAt("", "syntax"), nil
}

// token checks one token in the order of the document; the first
// violation wins.
func (p *pass1) token(tok *xmlstream.Token) *Violation {
	switch tok.Kind {
	case xmlstream.KindPI:
		return invalidAt(p.d.place(p.names), "processingInstruction")
	case xmlstream.KindComment:
		return p.content(false)
	case xmlstream.KindCharData:
		p.run += int64(len(tok.Data))
		if p.inAction && len(p.names) == 3 {
			p.actionText = append(p.actionText, tok.Data...)
		}
		return p.content(len(bytes.Trim(tok.Data, " \t\r\n")) == 0)
	case xmlstream.KindStart:
		p.endRun()
		p.s.longestToken = max(p.s.longestToken, tok.EndOffset-tok.StartOffset)
		return p.start(tok)
	case xmlstream.KindEnd:
		p.endRun()
		return p.end(tok)
	}
	return nil
}

func (p *pass1) endRun() {
	p.s.longestToken = max(p.s.longestToken, p.run)
	p.run = 0
}

// start checks a start tag.
func (p *pass1) start(tok *xmlstream.Token) *Violation {
	name := tok.Start.Name
	p.names = append(p.names, name.Local)
	p.kids = append(p.kids, 0)
	depth := len(p.names)
	p.spans = p.spans[:0]
	if v := p.addScope(tok); v != nil {
		return v
	}
	if depth == 2 {
		p.envelopeChild(name)
	}
	switch {
	case depth == 1:
		if name.Local != "Envelope" || name.Space != nsEnvelope11 && name.Space != nsEnvelope12 {
			return invalidAt("/", "root")
		}
		if name.Space != p.envNS {
			return &Violation{Code: CodeMediaType, Status: 415, In: InMessage, At: "/Envelope", Rule: "version"}
		}
		if typed(tok) {
			// A type of the document that extends Envelope could let pass
			// 2 take a child after Body and refuse a later one, so the
			// rule stays element (spec 010, Pass 2, Body).
			p.envelope = envelopeRefused
		}
	case depth == 2 && name.Space == p.envNS && name.Local == "Header":
		p.header = true
	case depth == 2 && name.Space == p.envNS && name.Local == "Body" && !p.bodySeen:
		p.body, p.bodySeen = true, true
	case depth == 3 && p.header:
		if v := p.headerBlock(tok); v != nil {
			return v
		}
	case depth == 3 && p.body && !p.bodyElement:
		p.bodyElement = true
		if v := p.bodyStart(tok); v != nil {
			return v
		}
	case depth == 4 && p.inAction:
		return invalidAt("/Envelope/Header/Action", "content")
	}
	if v := p.xopStart(tok); v != nil {
		return v
	}
	if p.o.AllowSchemaLocation {
		// Pass 2 reads a hint as a URI and never uses it to choose a
		// schema (the source of the XSD library).
		return nil
	}
	for i := range tok.Start.Attr {
		n := tok.Start.Attr[i].Name
		if n.Space == nsXSI && (n.Local == "schemaLocation" || n.Local == "noNamespaceSchemaLocation") {
			return invalidAt(p.d.place(p.names), ruleSchemaLocation)
		}
	}
	return nil
}

// envelopeChild follows the content model of Envelope over its children
// and sets afterBody at the first child that it refuses. A document whose
// schemas put an element into the substitution group of Header could make
// pass 2 take what this refuses; afterBody is then not set, and the rule
// stays element. An Envelope with xsi:type sets nothing.
func (p *pass1) envelopeChild(name xml.Name) {
	own := name.Space == p.envNS
	switch {
	case p.envelope == envelopeRefused:
	case p.envelope == envelopeStart && own && name.Local == "Header":
		p.envelope = envelopeHeader
	case p.envelope != envelopeBody && own && name.Local == "Body":
		p.envelope = envelopeBody
	default:
		p.s.afterBody = p.envelope == envelopeBody && p.envNS == nsEnvelope11 && name.Space != "" && !own
		p.envelope = envelopeRefused
	}
}

// typed reports whether a start tag carries xsi:type.
func typed(tok *xmlstream.Token) bool {
	for i := range tok.Start.Attr {
		if n := tok.Start.Attr[i].Name; n.Space == nsXSI && n.Local == "type" {
			return true
		}
	}
	return false
}

// addScope adds the raw qualified name and namespace declarations of an
// element to the scope (decided, Andreas, 2026-12-28).
func (p *pass1) addScope(tok *xmlstream.Token) *Violation {
	n := nameEnd(p.env, tok.StartOffset) - tok.StartOffset - 1
	for i := range tok.Start.Attr {
		if !xmlstream.IsExpandedNamespaceName(tok.Start.Attr[i].Name) {
			continue
		}
		spans, ok := p.attrSpans(tok)
		if !ok {
			return errSpans
		}
		n += int64(spans[i][1] - spans[i][0])
	}
	p.scope = append(p.scope, n)
	p.inScope += n
	if p.inScope > maxScope {
		return tooComplexAt(p.d.place(p.names), "scope")
	}
	return nil
}

// errSpans stands for a defect of pass 1: the spans of a tag that the
// reader read do not match its attributes. scan turns it into an error.
var errSpans = &Violation{Code: "internal"}

// errDone stands for a check that ctx ended in pass 1; pass1.err holds the
// error of ctx.
var errDone = &Violation{Code: "internal"}

// attrSpans returns the spans of the attributes of the current start tag,
// computed once per tag, and whether they match its attributes.
func (p *pass1) attrSpans(tok *xmlstream.Token) ([][2]int, bool) {
	if len(p.spans) == 0 {
		p.spans = attrSpans(p.env[tok.StartOffset:tok.EndOffset], p.spans)
	}
	return p.spans, len(p.spans) == len(tok.Start.Attr)
}

// headerBlock refuses an encrypted header block, records the edits of a
// header block and reads a wsa:Action. An xop:Include as a header block
// gets no edit: its own edit replaces it whole, and edits must not overlap.
func (p *pass1) headerBlock(tok *xmlstream.Token) *Violation {
	name := tok.Start.Name
	if !p.o.AllowEncryptedHeader && (name == xml.Name{Space: nsWSSE11, Local: "EncryptedHeader"} || name == xml.Name{Space: nsXMLEnc, Local: "EncryptedData"}) {
		// Encrypted header blocks are refused (decided, Andreas,
		// 2026-12-28): WSS4J puts the decrypted block in its place before
		// the service reads it, and pass 2 never sees that block.
		// Encrypted parts inside wsse:Security stay allowed. Under allow,
		// pass 2 checks such a block where the schemas declare its element.
		return invalidAt("/Envelope/Header", ruleEncryptedHeader)
	}
	for i := range tok.Start.Attr {
		if tok.Start.Name == xopInclude || !removedAttribute(tok.Start.Attr[i].Name, p.envNS) {
			continue
		}
		p.headerEdits++
		if p.headerEdits > maxHeaderEdits {
			return tooComplexAt("/Envelope/Header", "attributes")
		}
		if v := p.remove(tok, i); v != nil {
			return v
		}
	}
	if name.Local == "Action" && addressing(name.Space) {
		p.actions++
		if p.actions > 1 {
			return invalidAt("/Envelope/Header", ruleRepeatedAction)
		}
		p.inAction = true
	}
	return nil
}

// remove records the edit that cuts attribute i of the current start tag.
func (p *pass1) remove(tok *xmlstream.Token, i int) *Violation {
	spans, ok := p.attrSpans(tok)
	if !ok {
		return errSpans
	}
	start, end := int(tok.StartOffset)+spans[i][0], int(tok.StartOffset)+spans[i][1]
	p.s.edits = append(p.s.edits, edit{start: start, end: end})
	p.s.streamBytes -= int64(end - start)
	return nil
}

// bodyStart finds the operation of the first element in Body.
func (p *pass1) bodyStart(tok *xmlstream.Token) *Violation {
	name := tok.Start.Name
	if name.Space == nsXMLEnc && name.Local == "EncryptedData" {
		return invalidAt("/Envelope/Body", "encrypted")
	}
	candidates := p.table.byBody[name]
	if len(candidates) == 0 {
		return notFound()
	}
	candidates, failed := p.choose(candidates)
	switch {
	case p.err != nil:
		return errDone
	case len(candidates) == 0:
		return mismatch(failed)
	}
	p.s.op = candidates[0]
	for i := range tok.Start.Attr {
		if tok.Start.Attr[i].Name == (xml.Name{Space: nsWSU, Local: "Id"}) {
			return p.remove(tok, i)
		}
	}
	return nil
}

// emptyBody chooses among the operations without body parts by the actions
// of the request (design 4.5 step 7). A carrier other than the target that
// names an operation with body parts breaks required at Body; a piece of
// the target breaks targetAction, as it does next to an element in Body.
func (p *pass1) emptyBody() *Violation {
	candidates := p.table.noParts
	if len(candidates) == 0 {
		return invalidAt("/Envelope/Body", "required")
	}
	candidates, failed := p.choose(candidates)
	switch {
	case p.err != nil:
		return errDone
	case len(candidates) == 0 && !failed.byName && p.namesBodyOperation(&failed):
		return invalidAt("/Envelope/Body", "required")
	case len(candidates) == 0:
		return mismatch(failed)
	case len(candidates) > 1:
		return notFound()
	}
	p.s.op = candidates[0]
	return nil
}

// choose narrows the candidates by each carrier, in the order of the action
// rule, and returns those left, or none and the carrier that left none.
// Under AllowTargetAction the target comes after the other carriers and
// leaves at least one: its pieces only choose among what the others leave.
func (p *pass1) choose(candidates []*operation) (next []*operation, failed carrier) {
	var target *carrier
	for i := range p.carriers {
		c := &p.carriers[i]
		if c.target && p.o.AllowTargetAction {
			target = c
			continue
		}
		next, failed = p.narrow(candidates, c)
		if len(next) == 0 || p.err != nil {
			return next, failed
		}
		candidates = next
	}
	if target != nil {
		candidates, failed = p.narrow(candidates, target)
	}
	return candidates, failed
}

// namesBodyOperation reports whether a carrier names an operation with
// body parts.
func (p *pass1) namesBodyOperation(c *carrier) bool {
	for _, ops := range p.table.byBody {
		for _, op := range ops {
			if c.names(op) {
				return true
			}
		}
	}
	return false
}

// narrow returns the candidates that a carrier names, all of them for a
// carrier without a value. For the target, these are the candidates that
// each piece of it names that names an operation; the pieces are compared
// as they are cut from the target, because a list of them would grow with
// it. Under AllowTargetAction a piece that names none of the candidates
// left is ignored. If none is left, failed is the carrier or the piece that
// named none of them. Each piece is compared with each candidate left, so
// narrow reads ctx after every comparesPerRead comparisons and stops once
// it is done, with p.err set.
func (p *pass1) narrow(candidates []*operation, c *carrier) (next []*operation, failed carrier) {
	switch {
	case c.value == "":
		return candidates, *c
	case !c.target:
		return withAction(candidates, c), *c
	}
	next = candidates
	p.d.eachNamedPiece(c.value, func(piece string, mark pieceMark) bool {
		if p.compared += len(next); p.compared >= comparesPerRead {
			p.compared = 0
			if p.err = p.ctx.Err(); p.err != nil {
				return false
			}
		}
		named := carrier{value: piece, in: c.in, at: c.at, byName: true, mark: mark}
		left := withAction(next, &named)
		if len(left) == 0 && p.o.AllowTargetAction {
			return true
		}
		next, failed = left, named
		return len(next) > 0
	})
	return next, failed
}

// comparesPerRead is how many comparisons of target pieces with operations
// narrow makes between two reads of ctx. A comparison took 1.8 ns, so
// 65,536 take about 0.12 ms. Without a read, 20,000 operations of one input
// message and a target of 60 KiB that names it in each piece held a check
// for 1.1 s (tested, 2026-12-29).
const comparesPerRead = 1 << 16

// withAction returns the operations that a carrier names: ops itself if
// it names each of them, so that a piece of the target that names the
// operation again allocates nothing.
func withAction(ops []*operation, c *carrier) []*operation {
	n := 0
	for _, op := range ops {
		if c.names(op) {
			n++
		}
	}
	if n == len(ops) {
		return ops
	}
	out := make([]*operation, 0, n)
	for _, op := range ops {
		if c.names(op) {
			out = append(out, op)
		}
	}
	return out
}

// end checks an end tag.
func (p *pass1) end(tok *xmlstream.Token) *Violation {
	depth := len(p.names)
	var v *Violation
	switch {
	case depth == p.include:
		p.endInclude(tok)
	case depth == 3 && p.inAction:
		p.inAction = false
		p.carriers = append(p.carriers, carrier{value: strings.Trim(string(p.actionText), " \t\r\n"), in: InMessage, at: "/Envelope/Header/Action"})
		p.actionText = nil
	case depth == 2 && p.body:
		p.body = false
		if !p.bodyElement {
			v = p.emptyBody()
		}
	case depth == 2 && p.header:
		p.header = false
	}
	p.kids = p.kids[:len(p.kids)-1]
	p.inScope -= p.scope[len(p.scope)-1]
	p.scope = p.scope[:len(p.scope)-1]
	p.names = p.names[:len(p.names)-1]
	return v
}

// content checks a comment or text, blank or not, in the open element
// (design 4.5 step 8): next to an xop:Include there is none, and in one
// only white space.
func (p *pass1) content(blank bool) *Violation {
	top := len(p.names) - 1
	switch {
	case top < 0:
		return nil
	case p.include > 0:
		if top+1 == p.include && !blank {
			return p.includeViolation("include")
		}
		return nil
	case p.kids[top]&holdsInclude != 0:
		return attachmentAt(InMessage, p.d.place(p.names[:top+1]), "include")
	}
	p.kids[top] |= hasContent
	return nil
}

// xopStart applies the rules of XOP to a start tag (XOP 1.0, 2.1 and 3.2;
// design 4.5 step 8). An xop:Include is the only child of its element: no
// text, white space, comment or element next to it, since the backend
// rebuilds only such an element. Its one unqualified attribute is href;
// others are qualified and outside XOP's namespace, and so are the
// elements in it. No other element of XOP's namespace occurs.
func (p *pass1) xopStart(tok *xmlstream.Token) *Violation {
	name := tok.Start.Name
	depth := len(p.names)
	if p.include > 0 {
		if name.Space == nsXOP || depth == p.include+1 && name.Space == "" {
			return p.includeViolation("include")
		}
		return nil
	}
	include := name == xopInclude
	parent := depth - 2
	if parent >= 0 {
		k := p.kids[parent]
		if k&holdsInclude != 0 || name.Space == nsXOP && (!include || k&hasContent != 0) {
			return attachmentAt(InMessage, p.d.place(p.names[:parent+1]), "include")
		}
		p.kids[parent] = k | hasContent
	}
	if !include {
		return nil
	}
	if parent >= 0 {
		p.kids[parent] |= holdsInclude
	}
	p.include = depth
	href, ok := "", false
	for i := range tok.Start.Attr {
		a := &tok.Start.Attr[i]
		switch {
		case xmlstream.IsExpandedNamespaceName(a.Name):
		case a.Name == xml.Name{Local: "href"}:
			v, err := p.r.AttrValue(a)
			if err != nil {
				return errSpans
			}
			href, ok = v, true
		case a.Name.Space == "" || a.Name.Space == nsXOP:
			return p.includeViolation("include")
		}
	}
	if !ok {
		return p.includeViolation("include")
	}
	n := -1
	if cid, ok := cidOf(href); ok && p.att != nil {
		n = p.att.lookup(cid)
	}
	if n <= 0 {
		// No cid, a part that does not exist, the envelope part, or a
		// message without MTOM: an http: address could make the backend
		// fetch something.
		return p.includeViolation("href")
	}
	if p.att.used[n] {
		return p.includeViolation("referencedTwice")
	}
	p.att.used[n] = true
	p.includeStart, p.includePart = tok.StartOffset, n
	return nil
}

// endInclude records the edit that replaces an xop:Include by the base64
// text of its part, and measures it for pass 2.
func (p *pass1) endInclude(tok *xmlstream.Token) {
	data := p.att.parts[p.includePart].bytes(p.att.body)
	start, end := int(p.includeStart), int(tok.EndOffset)
	p.s.edits = append(p.s.edits, edit{start: start, end: end, part: data, insert: true})
	text := int64(base64.StdEncoding.EncodedLen(len(data)))
	p.s.streamBytes += text - int64(end-start)
	p.s.longestToken = max(p.s.longestToken, text)
	p.include = 0
}

// includeViolation is a violation of the open xop:Include, at its element.
func (p *pass1) includeViolation(rule string) *Violation {
	return attachmentAt(InMessage, p.d.place(p.names[:p.include-1]), rule)
}

func envelopeNamespace(v version) string {
	if v == soap12 {
		return nsEnvelope12
	}
	return nsEnvelope11
}

func invalidAt(at, rule string) *Violation {
	return &Violation{Code: CodeInvalid, Status: 400, In: InMessage, At: at, Rule: rule}
}

func tooComplexAt(at, rule string) *Violation {
	return &Violation{Code: CodeTooComplex, Status: 400, In: InMessage, At: at, Rule: rule}
}

func notFound() *Violation { return &Violation{Code: CodeNotFound, Status: 400} }

// mismatch is the violation of a carrier that names another operation: a
// piece of the target breaks targetAction, any other carrier action.
func mismatch(c carrier) *Violation {
	rule := "action"
	if c.byName {
		rule = ruleTargetAction
	}
	return &Violation{Code: CodeAction, Status: 400, In: c.in, At: c.at, Rule: rule}
}
