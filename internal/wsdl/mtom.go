package wsdl

import (
	"bytes"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/mimeparts"
)

// MTOM (spec 010, MTOM): the body is a multipart/related package whose first
// part is the envelope, and every xop:Include in it names another part by
// its Content-ID. The splitter of internal/mimeparts reads MIME by one strict
// grammar, so that no backend can read another package from the same bytes
// (decided, Andreas, 2026-12-28). mime/multipart accepts more (FuzzSplit
// compares the two).

// The fixed limits of MTOM (spec 010, Memory): 100 parts with the envelope,
// and 16 KiB of headers per part.
const (
	maxParts           = mimeparts.MaxParts
	maxPartHeaderBytes = mimeparts.MaxHeaderBytes
)

// mimePart is one part of an MTOM body, as offsets into the body: its
// header block, with the empty line that ends it, runs from start to data,
// its data from data to end. The CRLF after the data belongs to the next
// delimiter.
type mimePart struct {
	start, data, end int
	// The headers the package rules read, as views of the body, and the
	// number of lines of each. Check fills them; Cost reads no header.
	id, contentType, encoding    []byte
	ids, contentTypes, encodings int
}

// bytes returns the data of a part. The capacity ends with it, so that no
// append can write the body.
func (p *mimePart) bytes(body []byte) []byte { return body[p.data:p.end:p.end] }

// validBoundary reports whether a boundary has 1 to 70 characters of RFC
// 2046 and does not end with a space.
func validBoundary(b string) bool { return mimeparts.ValidBoundary(b) }

// splitParts splits an MTOM body with the grammar of mimeparts.Split, which
// allows only CRLF before the first delimiter and after the closing one.
// each gets every part in order. A fault of the grammar is
// attachment_invalid, a limit request_too_complex; both name the part, the
// limit of 100 parts none. splitParts allocates nothing but its violation
// (TestMTOMCostAllocations).
func splitParts(body []byte, boundary string, each func(mimePart)) *Violation {
	f := mimeparts.Split(body, boundary, mimeparts.OnlyCRLF, func(p mimeparts.Part) {
		each(mimePart{start: p.Start, data: p.Data, end: p.End})
	})
	switch {
	case f == nil:
		return nil
	case f.Rule == mimeparts.Syntax:
		return partSyntax(f.Part)
	case f.Part > 0:
		return &Violation{Code: CodeTooComplex, Status: 400, In: InPart, At: strconv.Itoa(f.Part), Rule: f.Rule.String()}
	}
	return &Violation{Code: CodeTooComplex, Status: 400, In: InPart, Rule: f.Rule.String()}
}

// eachHeader calls f with the name and the value of every line of a header
// block that splitParts accepted, the value without the spaces and tabs
// around it, as net/textproto reads it.
func eachHeader(block []byte, f func(name, value []byte)) { mimeparts.EachHeader(block, f) }

// readHeaders reads the headers of a part that the package rules use.
func (p *mimePart) readHeaders(body []byte) {
	eachHeader(body[p.start:p.data], func(name, value []byte) {
		switch {
		case asciiEqualFoldBytes(name, "content-id"):
			p.ids++
			p.id = value
		case asciiEqualFoldBytes(name, "content-type"):
			p.contentTypes++
			p.contentType = value
		case asciiEqualFoldBytes(name, "content-transfer-encoding"):
			p.encodings++
			p.encoding = value
		}
	})
}

// contentID returns a Content-ID without the white space and the one pair
// of angle brackets around it.
func contentID(v []byte) []byte {
	v = bytes.Trim(v, " \t")
	if len(v) >= 2 && v[0] == '<' && v[len(v)-1] == '>' {
		v = v[1 : len(v)-1]
	}
	return v
}

// validContentID reports whether a Content-ID without its brackets holds
// only characters that parsers read alike: no space, no control character,
// nothing outside ASCII and none of "%(),;<>[\] (decided, Andreas,
// 2026-12-28). Quotes, comments, brackets and escapes are read differently.
// Nor may it start with "cid:" in any case: CXF and Metro strip only a
// lower-case "cid:" from an href, and CXF also from a Content-ID, so an href
// could name another part there than here.
func validContentID(id []byte) bool {
	if len(id) == 0 || len(id) >= len("cid:") && asciiEqualFoldBytes(id[:len("cid:")], "cid:") {
		return false
	}
	for _, c := range id {
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"%(),;<>[\]`, c) >= 0 {
			return false
		}
	}
	return true
}

// cidOf returns the Content-ID that the href of an xop:Include names: the
// rest of a "cid:" URL, in any case, with its escapes decoded (RFC 2392).
// WCF escapes the Content-IDs it writes, e.g. cid:http%3A%2F%2Ftempuri.org%2F1.
func cidOf(href string) (string, bool) {
	if len(href) < len("cid:") || !asciiEqualFold(href[:len("cid:")], "cid:") {
		return "", false
	}
	id, err := url.PathUnescape(href[len("cid:"):])
	if err != nil || id == "" {
		return "", false
	}
	return id, true
}

// foldCompare compares two strings of bytes in any ASCII case.
func foldCompare(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		x, y := lowerASCII(a[i]), lowerASCII(b[i])
		if x != y {
			return int(x) - int(y)
		}
	}
	return len(a) - len(b)
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// attachments are the parts of an MTOM message that pass 1 replaces.
type attachments struct {
	body  []byte
	parts []mimePart // the first is the envelope
	// byID holds the numbers of the parts with a Content-ID, sorted by it
	// in any case. No two are equal in any case.
	byID []int
	used []bool
}

// lookup returns the number of the part whose Content-ID is id, byte for
// byte, or -1.
func (a *attachments) lookup(id string) int {
	key := []byte(id)
	i, ok := slices.BinarySearchFunc(a.byID, key, func(n int, k []byte) int { return foldCompare(a.parts[n].id, k) })
	if !ok || !bytes.Equal(a.parts[a.byID[i]].id, key) {
		return -1
	}
	return a.byID[i]
}

// readPackage applies the package rules of MTOM (design 4.4) in their
// order, the first violation wins. It sets the version of the message and
// the actions of start-info and of the root part, and returns the parts for
// pass 1.
func (c *Checker) readPackage(st *stage, body []byte, ps []mimePart) (*attachments, *Violation) {
	if len(ps) == 0 {
		return nil, attachmentAt(InPart, "", "required")
	}
	a := &attachments{body: body, parts: ps, used: make([]bool, len(ps))}
	for n := range ps {
		p := &ps[n]
		p.readHeaders(body)
		at := strconv.Itoa(n + 1)
		switch {
		case p.ids > 1 || p.contentTypes > 1 || p.encodings > 1:
			return nil, attachmentAt(InPart, at, "repeated")
		case p.encodings == 1 && !plainEncoding(p.encoding):
			return nil, attachmentAt(InPart, at, "transferEncoding")
		}
		if n > 0 && p.contentTypes == 1 {
			// The root's Content-Type has rules of its own, below. The
			// type of an attachment is free, but it must parse, without
			// an encoded parameter and without a name twice. The header
			// is read where it stands: a copy of it as a string would be
			// up to 16 KiB per part. scanForm compares a name only with
			// the first maxParams, so a type with more would let a name
			// twice pass (spec 010, MTOM).
			var m mediaType
			if !scanMediaType(p.contentType, &m) {
				return nil, attachmentAt(InPart, at, m.parseRule())
			}
			switch {
			case m.more:
				return nil, attachmentAt(InPart, at, ruleUnknownParameter)
			case m.encoded:
				return nil, attachmentAt(InPart, at, ruleEncoded)
			}
		}
		if p.ids == 1 || n > 0 {
			p.id = contentID(p.id)
			if !validContentID(p.id) {
				return nil, attachmentAt(InPart, at, "contentId")
			}
			a.byID = append(a.byID, n)
		}
	}
	if v := a.sortIDs(); v != nil {
		return nil, v
	}
	root := &ps[0]
	if s, ok := st.outer.param("start"); ok && (root.ids == 0 || !bytes.Equal(contentID([]byte(s.text())), root.id)) {
		return nil, attachmentAt(InHeader, "Content-Type", "start")
	}
	t, v := rootType(root)
	if v != nil {
		return nil, v
	}
	if _, ok := t.root.param("charset"); !ok && !c.o.AllowCharsetMissing && !ascii(st.env) {
		// The rule of a body without MTOM holds for the envelope part
		// (decided, Andreas, 2026-12-28).
		return nil, rootMediaType(ruleCharsetMissing)
	}
	for _, name := range multipartNested {
		p, ok := st.outer.param(name)
		if !ok {
			continue
		}
		info, _ := parseMediaType(p.text()) // the HTTP stage parsed it
		if !info.is(t.typ, t.sub) {
			return nil, mediaTypeViolation("Content-Type", "startInfo")
		}
		st.partActions = appendAction(st.partActions, &info, InHeader, "Content-Type")
	}
	st.version = soap11
	if t.is("application", "soap+xml") {
		st.version = soap12
	}
	if !c.doc.tables[st.version].bound {
		return nil, &Violation{Code: CodeMediaType, Status: 415, In: InPart, At: "1", Rule: "binding"}
	}
	st.partActions = appendAction(st.partActions, &t.root, InPart, "1")
	st.partActions = appendAction(st.partActions, &t.mediaType, InPart, "1")
	return a, nil
}

// sortIDs sorts the parts with a Content-ID by it and finds the first part
// whose Content-ID an earlier part has, in any case (decided, Andreas,
// 2026-12-28).
func (a *attachments) sortIDs() *Violation {
	slices.SortStableFunc(a.byID, func(x, y int) int { return foldCompare(a.parts[x].id, a.parts[y].id) })
	first := -1
	for i := 1; i < len(a.byID); i++ {
		if foldCompare(a.parts[a.byID[i-1]].id, a.parts[a.byID[i]].id) == 0 {
			// The sort is stable, so the later part comes second.
			if n := a.byID[i]; first < 0 || n < first {
				first = n
			}
		}
	}
	if first >= 0 {
		return attachmentAt(InPart, strconv.Itoa(first+1), "duplicateId")
	}
	return nil
}

// soapType is the media type of the root part: application/xop+xml, with
// the SOAP media type of its type parameter.
type soapType struct {
	root      mediaType // application/xop+xml with its parameters
	mediaType           // the value of its type parameter
}

// rootType checks the Content-Type of the root part (design 4.4 step 6):
// application/xop+xml with a type of text/xml or application/soap+xml,
// the parameters charset, type and action, each charset utf-8.
func rootType(root *mimePart) (soapType, *Violation) {
	var t soapType
	if root.contentTypes == 0 {
		return t, rootMediaType("unsupported")
	}
	m, ok := parseMediaType(string(root.contentType))
	if !ok {
		return t, rootMediaType(m.parseRule())
	}
	if !m.is("application", "xop+xml") {
		return t, rootMediaType("unsupported")
	}
	switch rule := m.paramRule(rootParams, rootNested); rule {
	case "":
	case ruleEncoded, ruleUnknownParameter, ruleActionInValue:
		return t, attachmentAt(InPart, "1", rule)
	default: // a nested type that does not parse, a charset
		return t, rootMediaType(rule)
	}
	p, ok := m.param("type")
	if !ok {
		return t, rootMediaType("unsupported")
	}
	t.root = m
	t.mediaType, _ = parseMediaType(p.text()) // paramRule parsed it
	if !t.is("text", "xml") && !t.is("application", "soap+xml") {
		return t, rootMediaType("unsupported")
	}
	return t, nil
}

func rootMediaType(rule string) *Violation {
	return &Violation{Code: CodeMediaType, Status: 415, In: InPart, At: "1", Rule: rule}
}

// The parameters of the root part's application/xop+xml (XOP 1.0, 5).
var (
	rootParams = []string{"charset", "type", "action"}
	rootNested = []string{"type"}
)

// appendAction appends the action parameter of a media type as a carrier.
func appendAction(dst []carrier, m *mediaType, in, at string) []carrier {
	if p, ok := m.param("action"); ok {
		dst = append(dst, carrier{value: p.text(), in: in, at: at})
	}
	return dst
}

// plainEncoding reports whether a Content-Transfer-Encoding leaves the data
// as it is: binary, 8bit or 7bit, in any case.
func plainEncoding(v []byte) bool {
	return asciiEqualFoldBytes(v, "binary") || asciiEqualFoldBytes(v, "8bit") || asciiEqualFoldBytes(v, "7bit")
}

// asciiEqualFoldBytes compares bytes with a string in any ASCII case.
func asciiEqualFoldBytes(a []byte, b string) bool {
	return len(a) == len(b) && foldCompare(a, []byte(b)) == 0
}

func attachmentAt(in, at, rule string) *Violation {
	return &Violation{Code: CodeAttachment, Status: 400, In: in, At: at, Rule: rule}
}

// partSyntax is a violation of the MIME grammar in part n, or in the
// package outside the parts for 0.
func partSyntax(n int) *Violation {
	at := ""
	if n > 0 {
		at = strconv.Itoa(n)
	}
	return attachmentAt(InPart, at, ruleSyntax)
}
