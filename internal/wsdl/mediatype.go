package wsdl

import (
	"encoding/binary"
	"strings"
)

// The strict Content-Type parser (spec 010, Pass 1; decided, Andreas,
// 2026-12-28). Backends do not parse the header the same way: CXF finds the
// action with indexOf("action=") on the raw header, Spring-WS with a regular
// expression, and Go's mime.ParseMediaType lets an encoded action* replace
// action (tested, 2026-12-28). The parser therefore accepts one grammar,
// RFC 9110's, and the check below accepts only the parameters a SOAP client
// sends, each once, and no "action=" anywhere but as the name of an action
// parameter.

// maxParams is the number of parameters a media type keeps. The largest
// set of names a header may carry has six, so a header with more than 16
// holds one that it may not.
const maxParams = 16

// mediaParam is one parameter of a media type.
type mediaParam struct {
	name string // as written
	// value is the token, or the content of the quoted string as written,
	// escapes included.
	value   string
	escaped bool // the quoted string holds a quoted pair
	// at and nameEnd are the offsets of the name in the parsed text; start
	// and end are those of value.
	at, nameEnd, start, end int
}

// text returns the value without its quoted pairs.
func (p *mediaParam) text() string {
	if !p.escaped {
		return p.value
	}
	b := make([]byte, 0, len(p.value))
	for i := 0; i < len(p.value); i++ {
		if p.value[i] == '\\' {
			i++
		}
		b = append(b, p.value[i])
	}
	return string(b)
}

// mediaType is a parsed media type. It holds substrings of the parsed text,
// so parsing allocates nothing.
type mediaType struct {
	text     string
	typ, sub string // as written
	// typStart, typEnd and subEnd are the offsets of the type and the
	// subtype in the parsed text; the subtype starts after the "/".
	typStart, typEnd, subEnd int
	params                   [maxParams]mediaParam
	n                        int
	more                     bool // more than maxParams parameters
	// encoded is set if a parameter has an encoded name (RFC 2231), also
	// one beyond maxParams.
	encoded bool
	// repeated is set if a parameter name comes twice, in any case, in a
	// header whose grammar holds.
	repeated bool
}

// is reports whether the media type is typ/sub, in any case.
func (m *mediaType) is(typ, sub string) bool {
	return strings.EqualFold(m.typ, typ) && strings.EqualFold(m.sub, sub)
}

// param returns the parameter of a name, in any case.
func (m *mediaType) param(name string) (*mediaParam, bool) {
	for i := range m.n {
		if strings.EqualFold(m.params[i].name, name) {
			return &m.params[i], true
		}
	}
	return nil, false
}

// parseMediaType parses a media type by the grammar of RFC 9110:
//
//	type "/" subtype *( OWS ";" OWS name "=" ( token / quoted-string ) ) [ OWS ";" ] OWS
//
// with white space allowed before the type. A quoted string may hold only
// the quoted pairs \" and \\. A name given twice, in any case, does not
// parse either; parseRule then tells it from a fault of the grammar.
func parseMediaType(s string) (m mediaType, ok bool) {
	m.text = s
	if !scanMediaType(s, &m) {
		return m, false
	}
	m.typ, m.sub = s[m.typStart:m.typEnd], s[m.typEnd+1:m.subEnd]
	for i := range m.n {
		p := &m.params[i]
		p.name, p.value = s[p.at:p.nameEnd], s[p.start:p.end]
	}
	return m, true
}

// headerText is the text of a header: a string, or a view of the body.
type headerText interface{ ~string | ~[]byte }

// scanMediaType is parseMediaType without the substrings: it sets the
// offsets, n, more, encoded and repeated of m. A header that is a view of
// the body parses without a copy, which for the parts of an MTOM message
// would be up to 16 KiB each (TestCostCovers, M16).
func scanMediaType[T headerText](s T, m *mediaType) bool {
	if !scanForm(s, m) {
		// A fault of the grammar comes before a name twice.
		m.repeated = false
		return false
	}
	return !m.repeated
}

// parseRule is the rule of a media type that does not parse:
// repeatedParameter for a name twice in a header of valid form, else
// syntax. The grammar allows a name twice, but CXF and Axis2 search the raw
// header (spec 010, rules, Without a switch).
func (m *mediaType) parseRule() string {
	if m.repeated {
		return ruleRepeatedParameter
	}
	return ruleSyntax
}

// scanForm reads the grammar of a media type and marks a name twice.
func scanForm[T headerText](s T, m *mediaType) bool {
	i := skipOWS(s, 0)
	j := skipToken(s, i)
	if j == i || j == len(s) || s[j] != '/' {
		return false
	}
	k := skipToken(s, j+1)
	if k == j+1 {
		return false
	}
	m.typStart, m.typEnd, m.subEnd = i, j, k
	i = k
	for {
		i = skipOWS(s, i)
		if i == len(s) {
			return true
		}
		if s[i] != ';' {
			return false
		}
		i = skipOWS(s, i+1)
		if i == len(s) {
			return true // one ";" at the end
		}
		e := skipToken(s, i)
		if e == i || e == len(s) || s[e] != '=' {
			return false
		}
		p := mediaParam{at: i, nameEnd: e}
		v := e + 1
		if v < len(s) && s[v] == '"' {
			q := v + 1
			for q < len(s) && s[q] != '"' {
				c := s[q]
				if c == '\\' {
					if q+1 < len(s) && (s[q+1] == '"' || s[q+1] == '\\') {
						p.escaped = true
						q += 2
						continue
					}
					return false
				}
				if !qdtext(c) {
					return false
				}
				q++
			}
			if q == len(s) {
				return false
			}
			p.start, p.end = v+1, q
			i = q + 1
		} else {
			ve := skipToken(s, v)
			if ve == v {
				return false
			}
			p.start, p.end = v, ve
			i = ve
		}
		for n := range m.n {
			if asciiEqualFold(s[m.params[n].at:m.params[n].nameEnd], s[p.at:p.nameEnd]) {
				m.repeated = true
			}
		}
		for x := p.at; x < p.nameEnd; x++ {
			if s[x] == '*' {
				m.encoded = true
			}
		}
		if m.n == maxParams {
			m.more = true
			continue
		}
		m.params[m.n] = p
		m.n++
	}
}

func skipOWS[T headerText](s T, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func skipToken[T headerText](s T, i int) int {
	for i < len(s) && tchar(s[i]) {
		i++
	}
	return i
}

// tchar reports whether c may stand in a token (RFC 9110, 5.6.2).
func tchar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// qdtext reports whether c may stand in a quoted string without a
// backslash (RFC 9110, 5.6.4).
func qdtext(c byte) bool {
	return c == '\t' || c == ' ' || c == 0x21 || 0x23 <= c && c <= 0x5b || 0x5d <= c && c <= 0x7e || c >= 0x80
}

// The parameters each media type may carry (design 4.2). The values of the
// nested ones are media types themselves, which take charset and action.
var (
	soapParams      = []string{"charset", "action"}
	multipartParams = []string{"type", "boundary", "start", "start-info", "startinfo", "action"}
	multipartNested = []string{"start-info", "startinfo"}
	nestedParams    = soapParams
)

// The rules of a media type that parses, besides those without a switch in
// wsdl.go.
const (
	ruleEncoded = "encodedParameter"
	ruleCharset = "charset"
	ruleSyntax  = "syntax"
)

// paramRule checks the parameters of a media type: no encoded parameter
// (a name with "*", RFC 2231), only the names of allowed, "action=" only as
// the name of an action parameter, a nested value that parses and passes
// the same rules, every charset utf-8 and named in lower case, and every
// "charset=" of the raw text utf-8. It returns the rule broken, "" for
// none.
func (m *mediaType) paramRule(allowed, nested []string) string {
	if rule := m.namesRule(allowed, nested); rule != "" {
		return rule
	}
	for i := range m.n {
		p := &m.params[i]
		if !containsFold(nested, p.name) {
			continue
		}
		inner, ok := parseMediaType(p.text())
		if !ok {
			return inner.parseRule()
		}
		if rule := inner.namesRule(nestedParams, nil); rule != "" {
			return rule
		}
		if rule := inner.charsetRule(); rule != "" {
			return rule
		}
	}
	if rule := m.charsetRule(); rule != "" {
		return rule
	}
	if !charsetsUTF8(m.text) {
		// The charset parameters passed, so this charset= stands in the
		// value of another parameter.
		return ruleCharsetInValue
	}
	return ""
}

// namesRule checks the names of the parameters of one level. More than
// maxParams parameters hold one that the level does not take.
func (m *mediaType) namesRule(allowed, nested []string) string {
	if m.more {
		return ruleUnknownParameter
	}
	if m.encoded {
		return ruleEncoded
	}
	for i := range m.n {
		if !containsFold(allowed, m.params[i].name) {
			return ruleUnknownParameter
		}
	}
	if !m.actionsNamed(nested) {
		return ruleActionInValue
	}
	return ""
}

// charsetRule checks the charset parameters of one level: each named in
// lower case (decided, Andreas, 2026-12-28), and each utf-8 in any case.
// CXF finds the charset of an MTOM root part only by a lower-case
// "charset=" (its source). The name counts before the value.
func (m *mediaType) charsetRule() string {
	for i := range m.n {
		p := &m.params[i]
		switch {
		case !asciiEqualFold(p.name, "charset"):
		case p.name != "charset":
			return ruleCharsetCase
		case !asciiEqualFold(p.text(), "utf-8"):
			return ruleCharset
		}
	}
	return ""
}

// charsetsUTF8 reports whether every "charset=" of a raw header, in any
// case and also inside the value of a parameter, names utf-8 (decided,
// Andreas, 2026-12-28): CXF takes the first "charset=" of the raw header,
// also one inside start or boundary (its source). One names utf-8 if
// "utf-8" follows it, in any case, after at most a quote or an escaped one,
// and the text ends there or goes on with one of ';', '"', '\', a space or
// a tab; CXF reads no other charset from such a value. It allocates
// nothing.
func charsetsUTF8(s string) bool {
	const key, utf8 = "charset=", "utf-8"
	for i := 0; i+len(key) <= len(s); i++ {
		if !asciiEqualFold(s[i:i+len(key)], key) {
			continue
		}
		v := s[i+len(key):]
		switch {
		case strings.HasPrefix(v, `\"`):
			v = v[2:]
		case strings.HasPrefix(v, `"`):
			v = v[1:]
		}
		if len(v) < len(utf8) || !asciiEqualFold(v[:len(utf8)], utf8) {
			return false
		}
		if len(v) > len(utf8) && strings.IndexByte(";\"\\ \t", v[len(utf8)]) < 0 {
			return false
		}
	}
	return true
}

// restTypes are the media types for which Axis2 reads a POST as REST: it
// searches the raw Content-Type for them (its source).
var restTypes = []string{"application/xml", "application/x-www-form-urlencoded", "multipart/form-data"}

// restType reports whether the raw text of the Content-Type of a request
// holds one of restTypes, in any case (decided, Andreas, 2026-12-29). It
// allocates nothing.
func restType(s string) bool {
	for i := range len(s) {
		for _, t := range restTypes {
			if foldPrefixAt(s, i, t) {
				return true
			}
		}
	}
	return false
}

// foldPrefixAt reports whether s holds the lower-case ASCII text p at
// offset i, in any case.
func foldPrefixAt[T headerText](s T, i int, p string) bool {
	if len(s)-i < len(p) {
		return false
	}
	for j := range len(p) {
		if lowerASCII(s[i+j]) != p[j] {
			return false
		}
	}
	return true
}

// actionsNamed reports whether every "action" followed by optional white
// space and "=", in any case, is the name of an action parameter, or lies in
// the value of a nested media type, whose own check covers it.
func (m *mediaType) actionsNamed(nested []string) bool {
	s := m.text
	for i := 0; i+len("action") <= len(s); i++ {
		if !asciiEqualFold(s[i:i+len("action")], "action") {
			continue
		}
		j := skipOWS(s, i+len("action"))
		if j == len(s) || s[j] != '=' {
			continue
		}
		if !m.namedAt(i, nested) {
			return false
		}
	}
	return true
}

// namedAt reports whether offset i starts the name of an action parameter
// or lies in the value of a nested parameter.
func (m *mediaType) namedAt(i int, nested []string) bool {
	for n := range m.n {
		p := &m.params[n]
		if p.at == i && strings.EqualFold(p.name, "action") {
			return true
		}
		if p.start <= i && i < p.end && containsFold(nested, p.name) {
			return true
		}
	}
	return false
}

func containsFold(names []string, name string) bool {
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// asciiEqualFold compares two strings in any ASCII case. Unlike
// strings.EqualFold it does not fold other letters into ASCII ones, such
// as "ſ" into "s".
func asciiEqualFold[A, B headerText](a A, b B) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// ascii reports whether b holds no byte of 0x80 or more. It reads eight
// bytes at a time and allocates nothing.
func ascii(b []byte) bool {
	const high = 0x8080808080808080
	for len(b) >= 8 {
		if binary.LittleEndian.Uint64(b)&high != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// soapActionValue returns the action a SOAPAction header names: its value
// trimmed, without one pair of quotes around it. Empty names no action (SOAP
// 1.1, 6.1.1). A value that a proxy joined, such as "a","b", then names no
// operation and fails the comparison.
func soapActionValue(v string) string {
	v = strings.Trim(v, " \t")
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return v
}

// identityEncoding reports whether a Content-Encoding line names no coding
// but identity. The header is a list, whose lines a proxy may join with
// commas, so each coding counts, as in the OpenAPI validator (spec 010,
// Media types).
func identityEncoding(v string) bool {
	for coding := range strings.SplitSeq(v, ",") {
		if c := strings.Trim(coding, " \t"); c != "" && !asciiEqualFold(c, "identity") {
			return false
		}
	}
	return true
}

// wsdlQuery reports whether the query of a path asks for the WSDL or a
// schema: it is singlewsdl, or its first key, cut at the first "&" and then
// at "=", is wsdl or xsd with any value, each in any case. singlewsdl
// counts only as the whole query (decided, Andreas, 2026-12-29): Axis2
// knows no such key, and for "?singleWsdl=/axis2/services/Admin/deleteAll"
// it runs an operation of another service (tested, Axis2 1.6.4 and 2.0.2).
// single reports such a first key singlewsdl with a value or a key after
// it, which asks for nothing. Nothing is decoded, so "%77sdl" is no such
// key. A ";" ends no key: Axis2 splits a query only at "&", and it runs the
// operation of the path for a GET whose first key is "wsdl;x" (spec 010,
// Requests without a message).
func wsdlQuery(p string) (asks, single bool) {
	_, q, ok := strings.Cut(p, "?")
	if !ok {
		return false, false
	}
	if asciiEqualFold(q, "singlewsdl") {
		return true, false
	}
	if i := strings.IndexByte(q, '&'); i >= 0 {
		q = q[:i]
	}
	key, _, _ := strings.Cut(q, "=")
	return asciiEqualFold(key, "wsdl") || asciiEqualFold(key, "xsd"), asciiEqualFold(key, "singlewsdl")
}
