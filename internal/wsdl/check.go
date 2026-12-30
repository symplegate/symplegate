package wsdl

import (
	"context"
	"strings"
	"time"
)

// The reservation of a check (spec 010, Memory; design 4.3):
//
//	checkBase + longFactor × max(longest token, bytes of all attachments)
//	          + identityBytes × entries + identity constraints × 5/4 × envelope bytes
//
// the last line only if the schemas use ID, IDREF or identity constraints.
// With MTOM the envelope is the first part, and the attachments are the
// others. TestCostCovers checks it against the rows of the memory table of
// design 7.4, each in a process of its own at GOGC=1 with collections that
// stop the world, so that the heap stays at its live set. The figures below
// are its peaks (tested, 2026-12-28).
const (
	// checkBase is five times the token floor of 64 KiB, which every check
	// may use however short its message. It also holds what grows with the
	// structure of a message rather than with its longest token: 106,677
	// elements in 3 MB took 0.13 MB, 1,024 removed attributes 0.15 MB, 100
	// parts with 16 KiB of headers each 0.05 MB, and each refusal by a fixed
	// limit at most 0.38 MB.
	checkBase int64 = 5 * tokenFloor
	// longFactor: 5 bytes per byte of the longest text or start tag, or of
	// all attachments (decided, Andreas, 2026-12-28). One base64 text of 4
	// or 30 MiB took 3.0 times its bytes, a list of 4 MiB 4.0 times, five
	// texts of 10 MiB 4.2 times the longest and 25 of 2 MiB 4.1 times; one
	// attachment of 10 or 40 MiB 4.1 to 4.2 times its bytes, five of 10 MiB
	// 1.1 times their sum.
	longFactor int64 = 5
	// identityBytes per element, for the entry of an ID, IDREF, key or
	// unique value: 10,000 IDs of 16 bytes took 0.95 MB, and 100,000 entries
	// of xs:unique in six nested scopes 9.75 MB, 97 bytes each.
	identityBytes int64 = 120
	// identityQuarters: each constraint holds values from at most all of
	// the message, and Go rounds the memory of each value up to its size
	// class, by up to 18.5 % below the 4 KiB that a value may hold
	// (MaxIdentityTupleBytes). 10,000 IDs of 3,457 bytes, a message of 34.7
	// MB, took 41.7 MB. So a constraint reserves 5 quarters of the message.
	identityQuarters int64 = 5
)

// The identity entries a message may hold in pass 2: one per start tag, at
// least 1,024 and at most the library's default of 100,000. A message whose
// schemas use neither ID nor identity constraints may still bring values of
// type ID with xsi:type, so it gets 16 (decided, Andreas, 2026-12-28): 1,000
// such values of 4,000 bytes held 4.13 MB under a cap of 1,024, and with 16
// the check took 0.19 MB (tested).
const (
	minIdentityEntries = 1024
	maxIdentityEntries = 100_000
	noIdentityEntries  = 16
)

// Checker checks the requests of one configuration against a document. It
// derives nothing from the document, so it is cheap to build per request.
type Checker struct {
	doc *Document
	o   Options
}

// Checker returns the checker of a configuration.
func (d *Document) Checker(o Options) *Checker { return &Checker{doc: d, o: o} }

// Cost runs the HTTP stage and the raw scan of the envelope and returns the
// bytes to reserve, or the first violation of the HTTP stage. It parses no
// XML and allocates nothing that grows with the body, and nothing at all
// without Step. It writes the steps of the media type and of the elements;
// Check finds the same and writes neither.
func (c *Checker) Cost(r *Request) (int64, *Violation) {
	st, v := c.httpStage(r, nil)
	if v != nil || st.wsdl {
		return 0, v
	}
	b := textBound(st.env)
	if r.Step != nil {
		r.Step("counted the elements", map[string]int64{"elements": b.startTags})
	}
	return c.reservation(b, len(st.env), st.attached), nil
}

// Check repeats the HTTP stage and the raw scan of Cost, then runs pass 1
// and pass 2 with the bound that Cost reserved for: nothing passes from
// Cost to Check. operation is "<portType local name>/<operation>", "" if
// none was found. err means that the check could not end, because ctx is
// done or the package has a defect; its text holds no value of the request.
func (c *Checker) Check(ctx context.Context, r *Request) (operation string, v *Violation, err error) {
	var parts []mimePart
	st, v := c.httpStage(r, &parts)
	if v != nil {
		return "", v, nil
	}
	if st.wsdl {
		r.step("wsdl request", map[string]any{})
		return "", nil, nil
	}
	start := time.Now()
	var att *attachments
	if st.mtom {
		if att, v = c.readPackage(&st, r.Body, parts); v != nil {
			return "", v, nil
		}
	}
	// Each piece of the target that names an operation is an action
	// carrier (decided, Andreas, 2026-12-28 and 2026-12-29): when
	// SOAPAction is empty, Axis2 dispatches on the piece after the service
	// name, by name or by alias, for REST also in the query (its source),
	// and the validator does not know that name.
	st.target = r.Path
	b := textBound(st.env)
	sc, v, err := c.doc.scanParts(ctx, c.o, st.env, st.version, st.carriers(), b.longestToken, att)
	if sc.op != nil {
		operation = sc.op.name
	}
	if v != nil || err != nil {
		return operation, v, err
	}
	r.step("read the message", map[string]any{
		"version": versionName(st.version), "mtom": st.mtom, "parts": len(parts), "edits": len(sc.edits),
		"longestToken": sc.longestToken, "ms": msSince(start),
	})
	stream, err := newStream(st.env, sc.edits)
	if err != nil {
		return operation, nil, err
	}
	start = time.Now()
	se, err := c.doc.schemas.Validate(ctx, stream, Limits{
		StreamBytes:     sc.streamBytes,
		LongestToken:    sc.longestToken,
		IdentityEntries: c.identityEntries(b),
	})
	r.step("checked the schemas", map[string]any{"ms": msSince(start)})
	if err != nil {
		return operation, nil, err
	}
	if se != nil {
		return operation, c.schemaViolation(se, sc.afterBody), nil
	}
	return operation, nil, nil
}

// reservation is what Cost reserves for an envelope and its attachments.
func (c *Checker) reservation(b rawBound, envBytes int, attached int64) int64 {
	n := checkBase + longFactor*max(b.longestToken, attached)
	if c.doc.identity {
		n += identityBytes*int64(c.identityEntries(b)) + int64(c.doc.identityK)*identityQuarters*int64(envBytes)/4
	}
	return n
}

// identityEntries is MaxIdentityEntries of pass 2.
func (c *Checker) identityEntries(b rawBound) int {
	if !c.doc.identity {
		return noIdentityEntries
	}
	return int(min(max(b.startTags, minIdentityEntries), maxIdentityEntries))
}

// schemaViolation turns a violation of pass 2 into one of the request. A
// violation without a path, of the reader, has no place. afterBody is what
// pass 1 found: pass 2 refuses an element at /Envelope only for the first
// child that the envelope schema refuses, and if that is an element of
// another namespace after Body in SOAP 1.1, its rule is afterBody.
func (c *Checker) schemaViolation(e *SchemaError, afterBody bool) *Violation {
	at := ""
	if len(e.Path) > 0 {
		at = c.doc.place(e.Path)
	}
	if e.Kind == TooComplex {
		return tooComplexAt(at, e.Rule)
	}
	if afterBody && e.Rule == "element" && len(e.Path) == 1 && e.Path[0] == "Envelope" {
		return invalidAt(at, ruleAfterBody)
	}
	return invalidAt(at, e.Rule)
}

// stage is what the HTTP stage found in a request that goes on.
type stage struct {
	wsdl    bool    // a request for the WSDL: it passes unchecked
	version version // of the media type; with MTOM set by readPackage
	mtom    bool
	env     []byte // the body, or with MTOM the data of its first part
	// attached sums the data of the parts after the first.
	attached int64
	// soapAction is the action of the SOAPAction header, "" for none.
	soapAction string
	// ctAction is the action parameter of Content-Type, if hasCTAction.
	ctAction    mediaParam
	hasCTAction bool
	// outer is the Content-Type of an MTOM request; partActions are the
	// actions of its start-info and of its root part, which readPackage
	// sets.
	outer       mediaType
	partActions []carrier
	// target is the request target, which Check sets.
	target string
}

// carriers returns the actions of the headers, and then the target, whose
// pieces that name an operation are carriers, in the order the action rule
// takes them (design 4.5 step 6).
func (st *stage) carriers() []carrier {
	out := make([]carrier, 0, 3+len(st.partActions))
	if st.soapAction != "" {
		out = append(out, carrier{value: st.soapAction, in: InHeader, at: "SOAPAction"})
	}
	if st.hasCTAction {
		out = append(out, carrier{value: st.ctAction.text(), in: InHeader, at: "Content-Type"})
	}
	out = append(out, st.partActions...)
	return append(out, carrier{value: st.target, in: InPath, target: true})
}

// httpStage checks the method and the headers (design 4.1), and splits an
// MTOM body into its parts, which it appends to parts unless that is nil.
// Cost and Check both run it; it is deterministic and, for Cost, allocates
// nothing for a request that passes it. Cost, which passes no parts,
// writes the step of the media type.
func (c *Checker) httpStage(r *Request, parts *[]mimePart) (st stage, v *Violation) {
	switch r.Method {
	case "POST":
	case "GET", "HEAD":
		// A request for the WSDL or a schema (spec 010, Requests without a
		// message). With a body, or with a target that names an operation,
		// it is none (decided, Andreas, 2026-12-28 and 2026-12-29): a
		// backend that reads the body whatever the method would run an
		// unchecked message, and Axis2 would run the operation that the path
		// or the query names for a key it does not know, such as singleWsdl.
		// wsdlRequests: reject refuses every such request, whatever its
		// body and target.
		asks, single := wsdlQuery(r.Path)
		switch {
		case single:
			return st, &Violation{Code: CodeMethod, Status: 405, In: InPath, Rule: ruleSingleWSDL}
		case !asks:
			return st, &Violation{Code: CodeMethod, Status: 405}
		case c.o.RejectWSDLRequests:
			return st, &Violation{Code: CodeMethod, Status: 405, In: InPath, Rule: ruleWSDLRequests}
		case len(r.Body) != 0:
			return st, &Violation{Code: CodeMethod, Status: 405, In: InPath, Rule: ruleWSDLBody}
		case !c.o.AllowTargetAction && c.doc.namesOperation(r.Path):
			return st, &Violation{Code: CodeMethod, Status: 405, In: InPath, Rule: ruleTargetAction}
		}
		st.wsdl = true
		return st, nil
	default:
		return st, &Violation{Code: CodeMethod, Status: 405}
	}
	encoded := false
	types, actions := 0, 0
	var contentType string
	for _, h := range r.Headers {
		switch {
		case asciiEqualFold(h.Name, "content-encoding"):
			encoded = encoded || !identityEncoding(h.Value)
		case asciiEqualFold(h.Name, "content-type"):
			types++
			contentType = h.Value
		case asciiEqualFold(h.Name, "soapaction"):
			actions++
			st.soapAction = soapActionValue(h.Value)
		}
	}
	if encoded {
		return st, mediaTypeViolation("Content-Encoding", "unsupported")
	}
	switch types {
	case 0:
		return st, mediaTypeViolation("Content-Type", "required")
	case 1:
	default:
		return st, mediaTypeViolation("Content-Type", "repeated")
	}
	if restType(contentType) {
		// Axis2 reads such a POST as REST and takes the operation from the
		// target (decided, Andreas, 2026-12-29; its source).
		return st, mediaTypeViolation("Content-Type", ruleRestType)
	}
	m, ok := parseMediaType(contentType)
	if !ok {
		return st, mediaTypeViolation("Content-Type", m.parseRule())
	}
	name := ""
	switch {
	case m.is("text", "xml"):
		st.version, name = soap11, "text/xml"
	case m.is("application", "soap+xml"):
		st.version, name = soap12, "application/soap+xml"
	case m.is("multipart", "related"):
		st.mtom, name = true, "multipart/related"
	default:
		return st, mediaTypeViolation("Content-Type", "unsupported")
	}
	if parts == nil && r.Step != nil {
		// The name as the validator spells it, never the text of the
		// request (spec 010, Logs and metrics).
		r.Step("matched the media type", map[string]string{"mediaType": name})
	}
	allowed, nested := soapParams, []string(nil)
	if st.mtom {
		allowed, nested = multipartParams, multipartNested
	}
	if rule := m.paramRule(allowed, nested); rule != "" {
		if rule == ruleEncoded && st.mtom {
			return st, &Violation{Code: CodeAttachment, Status: 400, In: InHeader, At: "Content-Type", Rule: rule}
		}
		return st, mediaTypeViolation("Content-Type", rule)
	}
	if _, ok := m.param("charset"); !ok && !st.mtom && !c.o.AllowCharsetMissing && !ascii(r.Body) {
		// A body beyond ASCII must name its charset (decided, Andreas,
		// 2026-12-28): CXF reads a body without one as ISO-8859-1 (its
		// source).
		return st, mediaTypeViolation("Content-Type", ruleCharsetMissing)
	}
	if p, ok := m.param("action"); ok {
		st.ctAction, st.hasCTAction = *p, true
	}
	if actions > 1 {
		return st, &Violation{Code: CodeInvalid, Status: 400, In: InHeader, At: "SOAPAction", Rule: ruleRepeatedAction}
	}
	st.env = r.Body
	if len(st.env) == 0 {
		return st, invalidAt("/Envelope", "required")
	}
	if st.mtom {
		st.outer = m
		return st, mtomStage(&st, r.Body, parts)
	}
	if !c.doc.tables[st.version].bound {
		return st, mediaTypeViolation("Content-Type", "binding")
	}
	return st, nil
}

// mtomStage checks the Content-Type of an MTOM request and splits its body
// (design 4.1 step 6). The package rules, which read the headers of the
// parts, run in Check.
func mtomStage(st *stage, body []byte, parts *[]mimePart) *Violation {
	if p, ok := st.outer.param("type"); !ok || !asciiEqualFold(p.text(), "application/xop+xml") {
		// SOAP with Attachments without XOP, among others.
		return mediaTypeViolation("Content-Type", "unsupported")
	}
	p, ok := st.outer.param("boundary")
	if !ok {
		return mediaTypeViolation("Content-Type", ruleSyntax)
	}
	// CXF takes the first "boundary=" of the raw header, in this case
	// only, and without one a line of the body (spec 010, Pass 1). The name
	// counts first.
	if p.name != "boundary" {
		return mediaTypeViolation("Content-Type", ruleBoundaryCase)
	}
	if strings.Count(st.outer.text, "boundary=") != 1 {
		return mediaTypeViolation("Content-Type", ruleBoundaryInValue)
	}
	if !validBoundary(p.text()) {
		return mediaTypeViolation("Content-Type", ruleSyntax)
	}
	st.env = nil
	n := 0
	return splitParts(body, p.text(), func(part mimePart) {
		if n == 0 {
			st.env = part.bytes(body)
		} else {
			st.attached += int64(part.end - part.data)
		}
		n++
		if parts != nil {
			*parts = append(*parts, part)
		}
	})
}

// eachNamedPiece calls f with every piece of a request target that is a
// name, an action or a message name of an operation of the document, with
// its marks, in their order, until f returns false. The target, query
// included, is cut at every "/" and "?", and each piece counts as it
// stands, undecoded and in its own case, and by the text after each "." in
// it (decided, Andreas, 2026-12-29): Axis2 also takes the operation from
// the text after "<service>." (its source). The name of an operation and
// an alias of it are two pieces that name one operation, so none may be
// left out. A text longer than every name is not looked up, so that a
// piece is not hashed again for each "." in it: 60 KiB of them took 26 ms
// that way, and 0.5 ms this way (tested, 2026-12-29). It allocates nothing.
func (d *Document) eachNamedPiece(target string, f func(piece string, mark pieceMark) bool) {
	for rest, more := target, true; more; {
		var piece string
		piece, rest, more = cutPiece(rest)
		for {
			if len(piece) <= d.longestName {
				if mark, ok := d.named[piece]; ok && !f(piece, mark) {
					return
				}
			}
			i := strings.IndexByte(piece, '.')
			if i < 0 {
				break
			}
			piece = piece[i+1:]
		}
	}
}

// namesOperation reports whether a piece of a request target is a name, an
// action or a message name of an operation, also a piece with both marks,
// which names none (decided, Andreas, 2026-12-29). It allocates nothing.
func (d *Document) namesOperation(target string) bool {
	found := false
	d.eachNamedPiece(target, func(string, pieceMark) bool {
		found = true
		return false
	})
	return found
}

// cutPiece cuts a request target at its first "/" or "?".
func cutPiece(s string) (piece, rest string, found bool) {
	if i := strings.IndexAny(s, "/?"); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

func mediaTypeViolation(header, rule string) *Violation {
	return &Violation{Code: CodeMediaType, Status: 415, In: InHeader, At: header, Rule: rule}
}

func versionName(v version) string {
	if v == soap12 {
		return "1.2"
	}
	return "1.1"
}

func msSince(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
