package oas

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/symplegate/symplegate/internal/mimeparts"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The rules of a part of a multipart body that are not keywords of JSON
// Schema (spec 010, Errors).
const (
	// RuleFilename is a file for a name that takes a field, or a field
	// for one that takes a file.
	RuleFilename = "filename"
	// RuleContentType is a part of a type that its property does not
	// take, or a file whose type does not meet encoding.contentType.
	RuleContentType = "contentType"
)

// The rules of a Content-Type and of the headers of a part that lie beyond
// the document and have no switch (spec 010, rules, Without a switch): the
// grammar of the header allows them, but backends read them in different
// ways.
const (
	// RuleEncodedParameter is an encoded parameter of RFC 2231, such as
	// charset* or name*0.
	RuleEncodedParameter = "encodedParameter"
	// RuleQuotedPair is a backslash in a quoted string.
	RuleQuotedPair = "quotedPair"
	// RuleRepeatedParameter is a parameter name twice, in any case.
	RuleRepeatedParameter = "repeatedParameter"
	// RuleApostrophe is a ' in a token of the headers of a part.
	RuleApostrophe = "apostrophe"
	// RulePHPBoundary is a Content-Type in which PHP finds another
	// boundary than the check.
	RulePHPBoundary = "phpBoundary"
	// RuleEncodedWord is =? in the name or the filename of a part.
	RuleEncodedWord = "encodedWord"
	// RuleEmptyFilename is an empty filename in a part that is not empty.
	RuleEmptyFilename = "emptyFilename"
	// RuleTransferEncoding is a Content-Transfer-Encoding of a part other
	// than 7bit, 8bit and binary.
	RuleTransferEncoding = "transferEncoding"
	// RuleMixedPart is a part of multipart/mixed.
	RuleMixedPart = "mixedPart"
	// RuleNameWhiteSpace is white space at either end of the name of a
	// part.
	RuleNameWhiteSpace = "nameWhiteSpace"
)

// ---- the parameters of a header ----

// eachParam reads the parameters of a header value after its media type or
// disposition type: each a ; then a name of token characters, = and a
// token or a quoted string, with spaces and tabs around the ;, and at most
// one ; at the end (spec 010, The headers of a part). It calls f with each
// name and value as slices of v, a quoted string without its quotes, and
// gives the rule of the first fault in the order of the parameters, ""
// for none; f may give one too, which ends the reading. A name that
// encodedName reports is RuleEncodedParameter before the form of its
// value counts: an encoded value of RFC 2231 holds a ' after its
// charset. A quoted string holds no backslash, RuleQuotedPair: backends
// read an escape in different ways, Go's mime package as the character
// after it, Commons FileUpload as both, so a name or a boundary would
// differ. In the headers of a part, a token holds no ', RuleApostrophe:
// PHP reads it as a quote, so it would read other parameters
// (main/rfc1867.c, php_ap_getword). Any other fault of the form is
// RuleSyntax, also a control character but the tab in a quoted string.
// Once every parameter reads, no name may come twice, in any case,
// RuleRepeatedParameter: Go's mime package refuses a header with two
// values of one name, so a backend on Go would read no name of such a
// part. names is a buffer for that test, which the caller may reuse.
func eachParam(v []byte, names *[][]byte, part bool, encodedName func(name []byte) bool, f func(name, value []byte) string) string {
	*names = (*names)[:0]
	for {
		v = trimOWS(v)
		if len(v) == 0 {
			return distinctNames(*names)
		}
		if v[0] != ';' {
			return RuleSyntax
		}
		if v = trimOWS(v[1:]); len(v) == 0 {
			return distinctNames(*names)
		}
		n := tokenLen(v)
		switch {
		case n == 0 || n == len(v) || v[n] != '=':
			return RuleSyntax
		case part && bytes.IndexByte(v[:n], '\'') >= 0:
			return RuleApostrophe
		case encodedName(v[:n]):
			return RuleEncodedParameter
		}
		name := v[:n]
		v = v[n+1:]
		var value []byte
		if len(v) > 0 && v[0] == '"' {
			end := 1
			for ; end < len(v) && v[end] != '"'; end++ {
				switch c := v[end]; {
				case c == '\\':
					return RuleQuotedPair
				case c < ' ' && c != '\t' || c == 0x7f:
					return RuleSyntax
				}
			}
			if end == len(v) {
				return RuleSyntax
			}
			value, v = v[1:end], v[end+1:]
		} else {
			n := tokenLen(v)
			switch {
			case n == 0:
				return RuleSyntax
			case part && bytes.IndexByte(v[:n], '\'') >= 0:
				return RuleApostrophe
			}
			value, v = v[:n], v[n:]
		}
		*names = append(*names, name)
		if rule := f(name, value); rule != "" {
			return rule
		}
	}
}

// distinctNames gives RuleRepeatedParameter if two names are the same in
// any case, "" if not. It sorts them, so that a header of many parameters
// costs n·log n compares, not n².
func distinctNames(names [][]byte) string {
	slices.SortFunc(names, foldCompare)
	for i := 1; i < len(names); i++ {
		if foldCompare(names[i-1], names[i]) == 0 {
			return RuleRepeatedParameter
		}
	}
	return ""
}

// foldCompare orders two names of token characters, which are ASCII, as
// their lower case does.
func foldCompare(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if x, y := asciiLowerByte(a[i]), asciiLowerByte(b[i]); x != y {
			return int(x) - int(y)
		}
	}
	return len(a) - len(b)
}

// asciiLowerByte lowers an ASCII letter and leaves any other byte.
func asciiLowerByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// trimOWS gives v without the spaces and tabs at its start.
func trimOWS(v []byte) []byte {
	for len(v) > 0 && (v[0] == ' ' || v[0] == '\t') {
		v = v[1:]
	}
	return v
}

// tokenLen gives the length of the token at the start of v (RFC 9110,
// section 5.6.2).
func tokenLen(v []byte) int {
	for i, c := range v {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return i
		}
	}
	return len(v)
}

// encoded reports whether a parameter name is an encoded parameter of RFC
// 2231, such as boundary* or name*0, which Go's mime package decodes into
// the plain name and other backends do not.
func encoded(name []byte) bool { return bytes.IndexByte(name, '*') >= 0 }

// boundaryOf gives the boundary of a multipart body from its Content-Type
// (spec 010, The boundary): exactly one parameter boundary, its name in any
// case, of 1 to 70 characters that RFC 2046 allows, no encoded parameter,
// and the boundary that PHP finds (phpBoundary). For any other
// Content-Type, which is 415, rule gives why: a rule of eachParam,
// RulePHPBoundary, or RuleSyntax for a boundary that is missing or that
// RFC 2046 does not allow.
func boundaryOf(contentType string) (boundary, rule string) {
	i := strings.IndexByte(contentType, ';')
	if i < 0 {
		return "", RuleSyntax
	}
	var b []byte // nil without a boundary, which ValidBoundary refuses
	var names [][]byte
	if rule := eachParam([]byte(contentType[i:]), &names, false, encoded, func(name, value []byte) string {
		if bytes.EqualFold(name, []byte("boundary")) {
			b = value
		}
		return ""
	}); rule != "" {
		return "", rule
	}
	if !mimeparts.ValidBoundary(string(b)) {
		return "", RuleSyntax
	}
	if php, ok := phpBoundary(contentType); !ok || php != string(b) {
		return "", RulePHPBoundary
	}
	return string(b), ""
}

// phpBoundary gives the boundary that PHP finds in a Content-Type
// (main/rfc1867.c): it seeks the first "boundary", as it stands and then in
// any case, takes what follows the next =, and reads there a quoted string
// or the text up to a , or a ;. Another parameter whose name or value holds
// "boundary" can make it find another one, and the content of a file then
// becomes fields in PHP. The Content-Type is taken without the white space
// at its ends, which an HTTP server drops.
func phpBoundary(contentType string) (string, bool) {
	ct := strings.Trim(contentType, " \t")
	i := strings.Index(ct, "boundary")
	if i < 0 {
		i = strings.Index(asciiLower(ct), "boundary")
	}
	if i < 0 {
		return "", false
	}
	eq := strings.IndexByte(ct[i:], '=')
	if eq < 0 {
		return "", false
	}
	b := ct[i+eq+1:]
	if quoted, ok := strings.CutPrefix(b, `"`); ok {
		end := strings.IndexByte(quoted, '"')
		if end < 0 {
			return "", false
		}
		return quoted[:end], true
	}
	if end := strings.IndexAny(b, ",;"); end >= 0 {
		b = b[:end]
	}
	return b, true
}

// disposition reads the Content-Disposition of a part (spec 010, The
// headers of a part): the type form-data, in any case, with exactly one
// name and at most one filename, in any case, and no encoded form of
// either, name* or filename* with or without a number,
// RuleEncodedParameter. A name or a filename holds no =?, RuleEncodedWord:
// Tomcat and ASP.NET Core decode it as an encoded word of RFC 2047, so
// they would read another name, or an empty filename. Other parameters are
// ignored. name and filename are slices of v; names is the buffer of
// eachParam. rule is the first fault, as eachParam gives it, "" for none.
func disposition(v []byte, names *[][]byte) (name, filename []byte, file bool, rule string) {
	n := tokenLen(v)
	if !bytes.EqualFold(v[:n], []byte("form-data")) {
		return nil, nil, false, RuleSyntax
	}
	named := false
	rule = eachParam(v[n:], names, true, encodedName, func(k, value []byte) string {
		isName, isFile := bytes.EqualFold(k, []byte("name")), bytes.EqualFold(k, []byte("filename"))
		switch {
		case (isName || isFile) && bytes.Contains(value, []byte("=?")):
			return RuleEncodedWord
		case isName:
			named, name = true, value
		case isFile:
			file, filename = true, value
		}
		return ""
	})
	if rule == "" && !named {
		rule = RuleSyntax
	}
	if rule != "" {
		return nil, nil, false, rule
	}
	return name, filename, file, ""
}

// encodedName reports whether a parameter of a Content-Disposition is an
// encoded form of name or filename, with or without a number.
func encodedName(k []byte) bool {
	base, _, star := bytes.Cut(k, []byte("*"))
	return star && (bytes.EqualFold(base, []byte("name")) || bytes.EqualFold(base, []byte("filename")))
}

// partType reads the Content-Type of a part: a type and a subtype of token
// characters, in lower case, and at most one charset, without encoded
// parameters. charset is a slice of v, nil without one; names is the
// buffer of eachParam. rule is the first fault, as eachParam gives it, or
// RuleSyntax without a type and a subtype; "" for none.
func partType(v []byte, names *[][]byte) (typ string, charset []byte, rule string) {
	t := tokenLen(v)
	if t == 0 || t == len(v) || v[t] != '/' {
		return "", nil, RuleSyntax
	}
	sub := tokenLen(v[t+1:])
	if sub == 0 {
		return "", nil, RuleSyntax
	}
	end := t + 1 + sub
	if rule := eachParam(v[end:], names, true, encoded, func(name, value []byte) string {
		if bytes.EqualFold(name, []byte("charset")) {
			charset = value
		}
		return ""
	}); rule != "" {
		return "", nil, rule
	}
	return asciiLower(string(v[:end])), charset, ""
}

// plainEncoding reports whether a Content-Transfer-Encoding leaves a part
// as it is: 7bit, 8bit or binary, in any case (spec 010, The headers of a
// part). The check never decodes a part.
func plainEncoding(v []byte) bool {
	for _, e := range []string{"7bit", "8bit", "binary"} {
		if bytes.EqualFold(v, []byte(e)) {
			return true
		}
	}
	return false
}

// ---- reading a multipart body ----

// formPart is a part of a multipart body as the check reads it. Its name
// and its data are slices of the body, so a file costs nothing.
type formPart struct {
	n     int    // the number of the part, from 1
	name  []byte // the name of its Content-Disposition
	data  []byte
	file  bool   // it has a filename
	typ   string // its media type, in lower case; text/plain without a Content-Type (RFC 7578, section 4.4)
	named bool   // it names a charset of its own
	own   charsetKind
	// values are the values that the scan of a JSON part counts, 0 for
	// any other part.
	values int64
	// json is the decoded value of a JSON part once decoded is true, which
	// every object of the body takes (fieldCheck.build).
	json    any
	decoded bool
}

// readParts reads a multipart body strictly (spec 010, Multipart): it
// splits it with the strict splitter of internal/mimeparts, reads the
// headers of each part, and scans the content of each field and JSON part.
// The faults of the reading count in the order of the body: a fault of a
// part's headers or of its name, syntax or utf8 at the body; then a charset
// that the part names outside the list, charset at its property, before
// its content is read; then its content: no valid UTF-8 in a field of
// text/plain, utf8 at the body, and every fault of the strict scan of a
// JSON part, at its property. A fault of the splitter comes after the
// parts it gave, syntax, or request_too_complex with the rule parts or
// headerSize. With ascii, the charset of the body lets its fields hold
// ASCII alone: a byte of 0x80 or more in a field or a JSON part that the
// splitter gives is 415 with the rule charset before any fault of the
// reading, so every such part is looked at. A part whose headers do not
// read counts as a field. With allowCharset, the charset that a part names
// does not count, and the part is read as UTF-8 (rules.charset).
func readParts(body []byte, boundary string, ascii, allowCharset bool, fb *oasload.FieldsBody) ([]formPart, *Violation) {
	var parts []formPart
	var names [][]byte
	var first *Violation
	beyond := false
	f := mimeparts.Split(body, boundary, mimeparts.WhiteSpace, func(mp mimeparts.Part) {
		if first != nil && !ascii {
			return
		}
		p, v := readHeaders(body, mp, len(parts)+1, allowCharset, fb, &names)
		if ascii && !p.file && !asciiBytes(p.data) {
			beyond = true
		}
		if first != nil {
			return
		}
		if v == nil {
			v = p.readContent(fb)
		}
		first = v
		parts = append(parts, p)
	})
	switch {
	case beyond:
		return nil, otherCharset
	case first != nil:
		return nil, first
	case f == nil:
		return parts, nil
	case f.Rule == mimeparts.Syntax:
		return nil, invalidBody(CodeInvalid, RuleSyntax)
	}
	return nil, invalidBody(CodeTooComplex, f.Rule.String())
}

// readHeaders reads the headers of a part (spec 010, The headers of a
// part): exactly one Content-Disposition, at most one Content-Type and one
// Content-Transfer-Encoding, each in a form that every backend reads alike,
// and a name of valid UTF-8 without a control character, as a name of a
// form, and without white space at either end, RuleNameWhiteSpace. An
// empty filename is RuleEmptyFilename unless the part is empty too, as a
// browser sends a file input without a file: Go and ASP.NET Core read such
// a part as a field, PHP and Tomcat as a file. A Content-Transfer-Encoding
// that would decode the part is RuleTransferEncoding, and a part of
// multipart/mixed, which Tomcat splits into files of its name,
// RuleMixedPart. Each fault has the place body; the first counts, in the
// order of these checks. A charset that the part names outside the list
// breaks charset. The splitter has refused a folded line. Other header
// fields are ignored (RFC 7578, section 4.8). A part whose headers do not
// read counts as a field, also with a filename (spec 010, Charsets by one
// list); a charset outside the list does not change what a part is. With
// allowCharset, the charset of a part does not count. names is the buffer
// of eachParam.
func readHeaders(body []byte, mp mimeparts.Part, n int, allowCharset bool, fb *oasload.FieldsBody, names *[][]byte) (formPart, *Violation) {
	p := formPart{n: n, data: mp.Bytes(body), typ: oasload.TextType}
	var cd, ct, cte []byte
	cds, cts, ctes := 0, 0, 0
	mimeparts.EachHeader(mp.Headers(body), func(name, value []byte) {
		switch {
		case bytes.EqualFold(name, []byte("Content-Disposition")):
			cds++
			cd = value
		case bytes.EqualFold(name, []byte("Content-Type")):
			cts++
			ct = value
		case bytes.EqualFold(name, []byte("Content-Transfer-Encoding")):
			ctes++
			cte = value
		}
	})
	if cds != 1 || cts > 1 || ctes > 1 {
		return p, invalidBody(CodeInvalid, RuleSyntax)
	}
	name, filename, file, rule := disposition(cd, names)
	switch {
	case rule != "":
		return p, invalidBody(CodeInvalid, rule)
	case file && len(filename) == 0 && len(p.data) > 0:
		return p, invalidBody(CodeInvalid, RuleEmptyFilename)
	case ctes == 1 && !plainEncoding(cte):
		return p, invalidBody(CodeInvalid, RuleTransferEncoding)
	}
	if cts == 1 {
		// Commons FileUpload splits a part whose type begins with
		// multipart/mixed, in any case, into files under its name.
		if len(ct) >= len(mixedType) && bytes.EqualFold(ct[:len(mixedType)], []byte(mixedType)) {
			return p, invalidBody(CodeInvalid, RuleMixedPart)
		}
		typ, charset, rule := partType(ct, names)
		if rule != "" {
			return p, invalidBody(CodeInvalid, rule)
		}
		p.typ = typ
		if charset != nil && !allowCharset {
			p.named, p.own = true, charsetOf(string(charset))
		}
	}
	switch {
	case !utf8.Valid(name):
		return p, invalidBody(CodeInvalid, RuleUTF8)
	case bytes.ContainsFunc(name, unicode.IsControl):
		return p, invalidBody(CodeInvalid, RuleSyntax)
	case spaceAtEnd(name):
		return p, invalidBody(CodeInvalid, RuleNameWhiteSpace)
	}
	// Only now is the part a file, if it has a filename: a part whose
	// headers do not read counts as a field.
	p.name, p.file = name, file
	if p.own == charsetRefused {
		return p, &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: namePlace(fb, name), Rule: RuleCharset}
	}
	return p, nil
}

// mixedType is the type of a part that Commons FileUpload splits.
const mixedType = "multipart/mixed"

// spaceAtEnd reports whether a name of valid UTF-8 begins or ends with
// white space, such as a space or U+00A0: Tomcat trims a name, and Django
// strips the white space of Unicode from it, so qty followed by a space
// would reach them as qty.
func spaceAtEnd(name []byte) bool {
	first, _ := utf8.DecodeRune(name)
	last, _ := utf8.DecodeLastRune(name)
	return len(name) > 0 && (unicode.IsSpace(first) || unicode.IsSpace(last))
}

// readContent reads the content of a field or a JSON part: a JSON part
// with the strict scan, whose fault has the place of its property, and a
// field of text/plain as valid UTF-8. A file and a part of any other type
// are not read.
func (p *formPart) readContent(fb *oasload.FieldsBody) *Violation {
	switch {
	case p.file:
	case oasload.JSONType(p.typ):
		values, v := ScanJSON(p.data)
		if v != nil {
			v.At = namePlace(fb, p.name)
			return v
		}
		p.values = values
	case p.typ == oasload.TextType && !utf8.Valid(p.data):
		return invalidBody(CodeInvalid, RuleUTF8)
	}
	return nil
}

// namePlace gives the place of a name of the body: its property where the
// document declares it, else the body (spec 010, Errors: no foreign
// names).
func namePlace(fb *oasload.FieldsBody, name []byte) string {
	if fb.Props[string(name)] == nil {
		return ""
	}
	return "/" + oasload.EscapeToken(string(name))
}

// partsWork gives the values and the bytes of a multipart body that its
// work bound counts (spec 010, Work per request): a field one value, a
// JSON part the values of its scan, and the bytes of both, never a file.
func partsWork(parts []formPart) (values int64, n int) {
	for _, p := range parts {
		switch {
		case p.file:
			continue
		case p.values > 0:
			values += p.values
		default:
			values++
		}
		n += len(p.data)
	}
	return values, n
}

// reservePerPart is what the check of a multipart body holds for each of
// its parts beyond their bytes (spec 010, Memory): the part as readParts
// reads it, its name and its value in the object, and what the schema
// builds for it. Of 100 parts with the shortest headers, a file needed up
// to 438 bytes, and a JSON part {"a":1} up to 991, of the 1,288 it
// reserves with its bytes and values (TestCheckMultipartMemory).
const reservePerPart = 512

// partsReserve gives what the check of a multipart body of n bytes will
// hold (spec 010, Memory): the values of its work bound (partsWork),
// reservePerPart for each part, reservePerByte for each byte of the body
// but the bytes of its files, and reservePerValue for each value of a JSON
// part, as a JSON body of its values and bytes reserves. The headers count,
// because the check copies a name and a media type out of them. A file
// reserves nothing for its bytes: it is a slice of the body, and its value
// in the object a placeholder.
func partsReserve(parts []formPart, n int) Reserve {
	values, _ := partsWork(parts)
	r := Reserve{Values: values, Bytes: reservePerPart * int64(len(parts))}
	for _, p := range parts {
		if p.file {
			n -= len(p.data)
		}
		r.Bytes += reservePerValue * p.values
	}
	r.Bytes += reservePerByte * int64(n)
	return r
}

// ---- the check of a multipart body ----

// part checks the rules of a part that a field of a form lacks, in the
// order of the spec (spec 010, Field or file, Fields, JSON parts, Files):
// filename, contentType, then charset for a field that names a superset
// of ASCII or us-ascii of its own and holds a byte beyond ASCII.
func (fc *fieldCheck) part(p *formPart, info nameOf) *Violation {
	rule := ""
	switch {
	case p.file && info.takes == oasload.TakesField, !p.file && info.takes == oasload.TakesFile:
		rule = RuleFilename
	case fc.wrongType(p, info):
		rule = RuleContentType
	case !p.file && p.own == charsetASCII && !asciiBytes(p.data):
		rule = RuleCharset
	default:
		return nil
	}
	return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: info.at(), Rule: rule}
}

// wrongType reports whether the type of a part breaks contentType. With an
// encoding.contentType, the type must meet it, for a field and a file
// alike. Without one, a file and a field whose name no schema covers have
// any type; a field for a name whose schemas need a JSON part (reading)
// must have a JSON type, and any other field text/plain.
func (fc *fieldCheck) wrongType(p *formPart, info nameOf) bool {
	var ranges []string
	if info.prop != "" {
		ranges = fc.fb.Props[info.prop].Ranges
	}
	switch {
	case len(ranges) > 0:
		return !meets(p.typ, ranges)
	case p.file || !info.covered:
		return false
	case info.read.JSON:
		return !oasload.JSONType(p.typ)
	}
	return p.typ != oasload.TextType
}

// errPartDecode is a JSON part that ScanJSON accepted and that does not
// decode, a failure of the check itself.
var errPartDecode = errors.New("oas: a JSON part that ScanJSON accepted does not decode")

// addPart puts a part into the object, as add puts a field of a form: a
// declared property takes its value as it stands, or as an item of an
// array; a name that a schema covers takes it too, and an empty value that
// its types read as absent is left out; a name that no schema covers keeps
// it as a string.
func (fc *fieldCheck) addPart(name string, p *formPart, info nameOf) {
	value, present := fc.partValue(p, info)
	switch {
	case info.prop != "":
		ps := fc.state(info.prop)
		ps.named++
		if info.many {
			ps.items = append(ps.items, value)
		} else {
			ps.decoded, ps.value, ps.present = true, value, present
		}
	case !info.covered:
		s, _ := value.(string)
		fc.add(name, s, info)
	case info.many:
		items, _ := fc.obj[name].([]any)
		fc.obj[name] = append(items, value)
	default:
		if !present {
			value = absentValue{}
		}
		fc.obj[name] = value
	}
}

// partValue gives the value of a part in the object (spec 010, Fields,
// JSON parts, Files): a field of text/plain read by the types of its
// name, as a field of a form; a JSON part decoded; and a placeholder for
// a file, for a part of a type that the check does not read, and for a
// JSON part whose name no schema covers, whose value nothing checks. Each
// placeholder differs, so that uniqueItems never fails on files.
func (fc *fieldCheck) partValue(p *formPart, info nameOf) (any, bool) {
	switch {
	case p.file || !info.covered && p.typ != oasload.TextType:
	case p.typ == oasload.TextType:
		t := info.read.Types
		if info.many {
			t = info.read.Items
		}
		return readScalar(string(p.data), t)
	case oasload.JSONType(p.typ):
		if !p.decoded {
			v, err := decodeJSON(p.data)
			if err != nil {
				fc.failed = true
				return nil, false
			}
			p.json, p.decoded = v, true
		}
		return p.json, true
	}
	return "part " + strconv.Itoa(p.n), true
}

// checkParts checks a multipart body that meets a key of the multipart
// type (spec 010, Forms, multipart and text): the reading, the names and
// parts, then the object of the parts against the compiled schema. A key
// without a schema gets the reading and the rules of the names that need
// no property. Unlike a JSON body, Check reads the body again, JSON parts
// included, because the parts are its own to read.
func (c *Checker) checkParts(ctx context.Context, f found, body []byte) (*Violation, error) {
	parts, v := readParts(body, f.boundary, f.ascii, c.options.AllowCharset, f.parts)
	if v != nil {
		return v, nil
	}
	values, n := partsWork(parts)
	fc := c.newFieldCheck(f.parts, f.method, workBound(values, n))
	each := func(fn func(name, value []byte, p *formPart) bool) {
		for i := range parts {
			if !fn(parts[i].name, parts[i].data, &parts[i]) {
				return
			}
		}
	}
	if v := fc.fields(each); v != nil || fc.failed {
		if fc.failed {
			return nil, errPartDecode
		}
		return v, nil
	}
	if f.parts.Schema == nil {
		return nil, nil
	}
	return c.checkFields(ctx, fc, each, f.parts.Schema, values+int64(n/jsonschema.BytesPerUnit))
}
