package oas

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	counted "github.com/andreaseri/gatewright/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The rules of a form and a multipart body that are not keywords of JSON
// Schema (spec 010, Forms, multipart and text).
const (
	// RulePairs is a form with more than MaxPairs pairs.
	RulePairs = "pairs"
	// RuleCharset is a field whose charset the list of charsets does not
	// let pass, or a field _charset_ that names a charset outside it.
	RuleCharset = "charset"
	// RuleUndeclaredField is a field or a part that the schema does not
	// declare where it is silent, under rules.undeclaredField: reject.
	RuleUndeclaredField = "undeclaredField"
	// RuleSemicolon is a ; in a pair of the query or a form, a rule
	// without a switch (spec 010, rules, Without a switch): Go drops such
	// a pair, and other parsers split there or keep it.
	RuleSemicolon = "semicolon"
)

// MaxPairs is the most pairs that a form may hold (spec 010, Memory).
const MaxPairs = 10_000

// ---- the charset list ----

// charsetKind is what the list of charsets lets a body or a field hold
// (spec 010, Charsets by one list).
type charsetKind uint8

const (
	charsetAny     charsetKind = iota // utf-8 and utf8: valid UTF-8
	charsetASCII                      // us-ascii and the supersets iso-8859-1 and windows-1252: ASCII alone
	charsetRefused                    // every other name
)

// charsetOf judges the name of a charset by the list. The list is closed,
// because ASCII bytes do not read the same in every charset: UTF-7 reads
// +ACI- as a quote.
func charsetOf(name string) charsetKind {
	switch asciiLower(name) {
	case "utf-8", "utf8":
		return charsetAny
	case "us-ascii", "iso-8859-1", "windows-1252":
		return charsetASCII
	}
	return charsetRefused
}

// asciiLower gives s with its ASCII letters in lower case. Unlike
// strings.ToLower and strings.EqualFold, it folds no other letter, such as
// U+017F to s: a backend looks a charset up by the name as it stands.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// isASCII reports whether s holds no byte of 0x80 or more.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// asciiBytes is isASCII for bytes, without a copy of them.
func asciiBytes(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// ---- reading a form ----

// invalidBody is a violation of the reading of a body, at the body.
func invalidBody(code, rule string) *Violation {
	return &Violation{Code: code, Status: 400, In: InBody, Rule: rule}
}

// formReader reads the pairs of a form. It decodes a name or a value with
// an escape or a + into a buffer that the next pair reuses, and gives any
// other as a slice of the body, so that the reading copies no more than
// the longest escaped name and value (spec 010, Memory).
type formReader struct{ name, value []byte }

// readForm reads a form body strictly (spec 010, Forms), as formReader.scan
// does, and counts its pairs as fb counts them (fieldsBody.count): more
// than MaxPairs are request_too_complex with the rule pairs, and a
// deepObject key nested too deep with the rule depth.
//
// With ascii, the charset of the body lets it hold ASCII alone: a byte of
// 0x80 or more, raw or percent-encoded, is 415 with the rule charset
// before any fault of the reading, so the reader looks for one to the end
// of the body first.
func readForm(body []byte, ascii bool, fb *fieldsBody) (pairs int64, v *Violation) {
	return new(formReader).read(body, ascii, fb)
}

// read is readForm with the buffers of fr.
func (fr *formReader) read(body []byte, ascii bool, fb *fieldsBody) (pairs int64, v *Violation) {
	if ascii && !formASCII(body) {
		return 0, otherCharset
	}
	v = fr.scan(body, func(name, value []byte) *Violation {
		n, deep := fb.count(name, value)
		if !deep {
			return invalidBody(CodeTooComplex, RuleDepth)
		}
		if pairs += n; pairs > MaxPairs {
			return invalidBody(CodeTooComplex, RulePairs)
		}
		return nil
	})
	if v != nil {
		return 0, v
	}
	return pairs, nil
}

// scan reads the pairs of a form in their order and calls fn with each,
// which holds a name and a value only during the call. Go's url.ParseQuery
// refuses a ; and an invalid escape: a ; is semicolon, an invalid escape
// syntax, and so is a control character in a name. A + is a space. A name
// or a value that is no valid UTF-8 once decoded is utf8. Empty pieces
// between two & hold no pair, as Go reads them. It stops at the first
// fault, of a pair or of fn.
func (fr *formReader) scan(body []byte, fn func(name, value []byte) *Violation) *Violation {
	for rest := body; len(rest) > 0; {
		var piece []byte
		piece, rest, _ = bytes.Cut(rest, []byte("&"))
		if len(piece) == 0 {
			continue
		}
		if bytes.IndexByte(piece, ';') >= 0 {
			return invalidBody(CodeInvalid, RuleSemicolon)
		}
		rawName, rawValue, _ := bytes.Cut(piece, []byte("="))
		name, okName := unescapeForm(&fr.name, rawName)
		value, okValue := unescapeForm(&fr.value, rawValue)
		switch {
		case !okName || !okValue || bytes.ContainsFunc(name, unicode.IsControl):
			return invalidBody(CodeInvalid, RuleSyntax)
		case !utf8.Valid(name) || !utf8.Valid(value):
			return invalidBody(CodeInvalid, RuleUTF8)
		}
		if v := fn(name, value); v != nil {
			return v
		}
	}
	return nil
}

// each calls fn with each pair of a form that readForm has accepted, in
// their order, until fn returns false.
func (fr *formReader) each(body []byte, fn func(name, value []byte) bool) {
	stop := &Violation{}
	fr.scan(body, func(name, value []byte) *Violation {
		if !fn(name, value) {
			return stop
		}
		return nil
	})
}

// formASCII reports whether a form holds ASCII alone once it is
// percent-decoded: no byte of 0x80 or more, raw or as a valid escape. An
// invalid escape is a fault that the reading reports later.
func formASCII(body []byte) bool {
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c >= utf8.RuneSelf:
			return false
		case c == '%' && i+2 < len(body) && hexByte(body[i+1]) && hexByte(body[i+2]) && body[i+1] >= '8':
			return false
		}
	}
	return true
}

// unescapeForm decodes src as url.QueryUnescape decodes it: a + is a
// space, %XY the byte XY. Without either it gives src itself; else it
// decodes into buf, grown to the bytes it needs. It reports false for an
// invalid escape.
func unescapeForm(buf *[]byte, src []byte) ([]byte, bool) {
	if bytes.IndexByte(src, '%') < 0 && bytes.IndexByte(src, '+') < 0 {
		return src, true
	}
	dst := slices.Grow((*buf)[:0], max(0, len(src)-2*bytes.Count(src, []byte("%"))))
	defer func() { *buf = dst }()
	for i := 0; i < len(src); i++ {
		switch c := src[i]; c {
		case '+':
			dst = append(dst, ' ')
		case '%':
			if i+2 >= len(src) || !hexByte(src[i+1]) || !hexByte(src[i+2]) {
				return dst, false
			}
			dst = append(dst, unhex(src[i+1])<<4|unhex(src[i+2]))
			i += 2
		default:
			dst = append(dst, c)
		}
	}
	return dst, true
}

// count gives how many pairs one pair of a form counts (spec 010, Forms,
// Limit): once for each item or name in its value of an array or an object
// property, three times for each token of a deepObject key, and at least
// once. Each becomes a value of the object, and a token can open an object
// of its own, which holds about three values of memory. deep is false for
// a deepObject key that nests deeper than MaxDepth, as JSON counts it: the
// body, the property and an object for each token but the last.
func (fb *fieldsBody) count(name, value []byte) (n int64, deep bool) {
	if p := fb.props[string(name)]; p != nil {
		switch {
		case p.shape == openapi3.TypeArray && !p.sm.Explode:
			return int64(bytes.Count(value, []byte(p.delimiter())) + 1), true
		case p.shape == openapi3.TypeObject && !p.deep():
			return int64(bytes.Count(value, []byte(","))/2 + 1), true
		}
		return 1, true
	}
	if i := bytes.IndexByte(name, '['); i >= 0 {
		if p := fb.props[string(name[:i])]; p != nil && p.deep() {
			tokens := bytes.Count(name[i:], []byte("["))
			return 3 * int64(tokens), tokens+1 <= MaxDepth
		}
	}
	return 1, true
}

// ---- the names of a form or a multipart body ----

// nameOf is what the check of the names knows about one name of a body.
type nameOf struct {
	// prop is the property that the document declares for the name: the
	// name itself, or the property of a deepObject key; "" for none.
	prop string
	// alias is, for a name that the document does not declare, a declared
	// property that a backend may read it as (declaredKey).
	alias string
	// covered reports whether a schema covers the name: properties,
	// patternProperties, or additionalProperties or unevaluatedProperties
	// of a schema on the value of the body. pattern reports the second.
	covered, pattern bool
	// many reports whether the name may come more than once: its property
	// is an array whose items come in fields of their own.
	many bool
	// read is how a value of the name is read (reading).
	read reading
	// takes is what a part of a multipart body for the name takes: a
	// field, a file or either (takesOf).
	takes takes
}

// at gives the place of a name: its property where the document declares
// it, else the body (spec 010, Errors: no foreign names).
func (info nameOf) at() string {
	if info.prop == "" {
		return ""
	}
	return "/" + escapeToken(info.prop)
}

// fieldCheck checks the names of one form or multipart body before its
// schema (spec 010, Own checks before the schema), and builds its object.
// It reads the fields in passes over the body and keeps only the object
// and what each declared property was sent, so that the check holds about
// the memory of the object (spec 010, Memory).
type fieldCheck struct {
	fb      *fieldsBody
	options Options
	post    bool          // the request is a POST, which a field _method may override
	work    *schemaBudget // the work bound of the body; the names spend it on patterns
	// sent holds the declared properties sent under a name of their own:
	// an alias next to one is repeated.
	sent  map[string]bool
	ascii bool // a field _charset_ lets the fields hold ASCII alone
	// folds is the longest name, up to its first index or with it
	// (partsOf), that may fold to a declared property or to _method:
	// folding makes a letter at most three times shorter, so a longer one
	// is no alias.
	folds int
	// obj is the object of the body. A name whose value is absent, such as
	// qty= of an integer, holds absentValue until the object is done, so
	// that a second one is repeated.
	obj   map[string]any
	props map[string]*propState // of the declared properties sent
	order []*propState          // in the order of their first field
	keys  map[string]bool       // the keys of deepObject properties sent
	// failed reports a JSON part that does not decode, a failure of the
	// check itself (errPartDecode).
	failed bool
	// Under rules.repeated: allow, the check builds an object for each
	// value of a name sent more than once (build). counts holds the fields
	// of each name that may come once, from the first reading, most the
	// most of them, and taken the fields of each name that the build of a
	// later object has met. key is the value of a name twice in an object
	// value with style form and explode false that the object takes, and
	// inner the most times a name comes in such a value.
	most, key, inner int
	counts, taken    map[string]int
	keyPlaces
}

// keyPlaces is what the reading of the keys of a deepObject and of the names
// of an object with style form and explode false holds while it walks the
// schemas of a place inside the value (level): the types of each schema it
// has read, the generation of each walk and list in which it has met a
// schema, and the lists of one level and of the place, which the next
// level reuses. It holds no schemas of a place once a key is read, so its
// memory grows with the schemas of the document, not with the keys.
type keyPlaces struct {
	types  map[*openapi3.Schema]scalarTypes
	walked map[*openapi3.Schema]uint32
	listed [3]map[*openapi3.Schema]uint32
	gen    uint32
	lists  [3][]*openapi3.SchemaRef // items, children and additionalProperties of one level
	path   [2][]*openapi3.SchemaRef // the schemas of the place, in turns
}

// absentValue stands in the object for a value that is absent.
type absentValue struct{}

// propState is what a body sent for one declared property.
type propState struct {
	p     *fieldProp
	named int    // the fields under the name of the property
	keys  int    // the fields of keys of a deepObject
	items []any  // the items of an array whose items come in fields of their own
	raw   string // the value of any other property of a form
	// pairs are the items of raw for an object with style form and explode
	// false, and under rules.repeated: allow counts tells how often each of
	// its names comes and most the most of them, which every check of the
	// value reads again (formValue).
	pairs  []string
	counts map[string]int
	most   int
	root   *deepNode
	fault  string // the first fault of the keys of a deepObject
	// decoded reports whether value is the value of the property, which a
	// part of a multipart body gives as it stands; present reports
	// whether it counts.
	decoded, present bool
	value            any
}

// newFieldCheck gives the check of the names of a body with the work bound
// of the whole body.
func (c *Checker) newFieldCheck(fb *fieldsBody, method string, work int64) *fieldCheck {
	return &fieldCheck{
		fb: fb, options: c.options, post: method == http.MethodPost,
		work:  &schemaBudget{left: work},
		folds: maxFoldShrink * max(fb.folds, len(foldedMethod)),
		sent:  map[string]bool{}, obj: map[string]any{}, props: map[string]*propState{}, keys: map[string]bool{},
		most: 1, inner: 1, counts: map[string]int{}, taken: map[string]int{},
	}
}

// charsetField is the field that names the charset of the other fields
// (RFC 7578, section 4.6).
const charsetField = "_charset_"

// foldedMethod is the field _method as a backend may read it.
var foldedMethod = foldQuery("_method")

// eachField gives the fields of a body in the order of the body, each name
// and value only for the call of fn, with the part of a multipart body
// that holds them, nil for a form, until fn returns false.
type eachField func(fn func(name, value []byte, p *formPart) bool)

// fields reads the fields of a body through each (spec 010, Own checks
// before the schema): first the properties sent under a name of their
// own, for alias; then the fields _charset_, which come before every other
// name; then every other field. Each field passes the rules of its name
// and goes into the object. A key without a schema builds no object.
func (fc *fieldCheck) fields(each eachField) *Violation {
	if !(fc.options.AllowAlias && fc.options.AllowRepeated) && len(fc.fb.props) > 0 {
		each(func(name, _ []byte, _ *formPart) bool {
			// As declared does, without a copy of the name.
			if p := fc.fb.props[string(name)]; p != nil {
				fc.sent[p.name] = true
			} else if i := bytes.IndexByte(name, '['); i >= 0 {
				if p := fc.fb.props[string(name[:i])]; p != nil && p.deep() {
					fc.sent[p.name] = true
				}
			}
			return true
		})
	}
	var v *Violation
	for _, first := range []bool{true, false} {
		each(func(name, value []byte, p *formPart) bool {
			if (string(name) == charsetField) == first {
				v = fc.field(name, value, p)
			}
			return v == nil
		})
		if v != nil {
			return v
		}
	}
	return nil
}

// declared gives the property that the document declares for a name: a
// property of its own, or a deepObject property whose key it is.
func (fc *fieldCheck) declared(name string) *fieldProp {
	if p := fc.fb.props[name]; p != nil {
		return p
	}
	if base, _, ok := strings.Cut(name, "["); ok {
		if p := fc.fb.props[base]; p != nil && p.deep() {
			return p
		}
	}
	return nil
}

// name gives what the check knows about a name of the body. A name that
// the document does not declare is matched with the keys of
// patternProperties, each of which counts one unit of the work bound and
// the steps of its match, for each field of the name.
func (fc *fieldCheck) name(n string) nameOf {
	if p := fc.declared(n); p != nil {
		if len(n) == len(p.name) {
			return nameOf{prop: p.name, covered: true, read: p.read, many: p.shape == openapi3.TypeArray && p.sm.Explode, takes: fc.fb.fields[p.name]}
		}
		return nameOf{prop: p.name, covered: true}
	}
	var info nameOf
	fb := fc.fb
	if !(fc.options.AllowAlias && fc.options.AllowRepeated) {
		if folded, indexed, ok := fc.fold(n); ok {
			if indexed != "" {
				info.alias = fb.aliases[indexed]
			}
			if info.alias == "" {
				info.alias = fb.aliases[folded]
			}
		}
		if base, _, ok := strings.Cut(n, "["); ok && info.alias == "" {
			if folded, _, ok := fc.fold(base); ok {
				info.alias = fb.deepAliases[folded]
			}
		}
	}
	for _, np := range fb.patterns {
		if fc.match(np.re, n) {
			info.covered, info.pattern = true, true
			info.read = info.read.or(np.read)
			info.takes = info.takes.and(np.takes)
		}
	}
	if !info.covered {
		info.takes = fb.other
		if fb.decides {
			info.covered, info.read = true, fb.otherRead
		}
	}
	info.many = info.read.array
	return info
}

// fold gives a name as a backend may read it, folded up to its first
// index and with that index, "" for a name without one (nameParts.keys).
// It reports false for a name too long to fold to a declared property or
// to _method; a name whose index is too long gives no folded index.
func (fc *fieldCheck) fold(n string) (folded, indexed string, ok bool) {
	p := partsOf(n)
	if len(p.base) > fc.folds {
		return "", "", false
	}
	if len(p.base)+len(p.index)+2 > fc.folds {
		p.indexed = false
	}
	folded, indexed = p.keys()
	return folded, indexed, true
}

// match matches a key of patternProperties with a name on the work bound:
// one unit for the name, and the steps of the match.
func (fc *fieldCheck) match(re *counted.Regexp, name string) bool {
	if fc.work.left--; fc.work.left < 0 {
		return false
	}
	matched, ok := re.MatchStringCounted(name, fc.work)
	return matched && ok
}

// field checks one field by the rules of its name, in the order of the
// spec: repeated, alias, for a part of a multipart body filename and
// contentType, charset, methodOverride, undeclaredField. With a key
// without a schema, the rules that judge a name by its property do not
// run: no property covers a name, and the document declares none. Then
// the field goes into the object. The value of a file is never read. Each
// switch turns off only its own rule: an alias next to the declared name
// breaks alias under rules.repeated: allow, and repeated under rules.alias:
// allow, and with both an alias is an undeclared name, as an alias alone
// is under rules.alias: allow.
func (fc *fieldCheck) field(rawName, value []byte, p *formPart) *Violation {
	name := string(rawName)
	info := fc.name(name)
	if fc.work.left < 0 {
		return tooManySchemas(InBody, "")
	}
	if !fc.options.AllowRepeated && fc.twice(name, info) {
		return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: info.at(), Rule: RuleRepeated}
	}
	if info.alias != "" {
		rule := ""
		switch next := fc.sent[info.alias]; {
		case next && !fc.options.AllowRepeated:
			rule = RuleRepeated
		case !fc.options.AllowAlias:
			rule = RuleAlias
		}
		if rule != "" {
			return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: "/" + escapeToken(info.alias), Rule: rule}
		}
	}
	if p != nil {
		if v := fc.part(p, info); v != nil {
			return v
		}
	}
	read := p == nil || !p.file
	if name == charsetField && read && !fc.options.AllowCharset {
		switch charsetOf(string(value)) {
		case charsetRefused:
			return invalidBody(CodeInvalid, RuleCharset)
		case charsetASCII:
			fc.ascii = true
		}
	}
	// A part that names a charset of its own follows it (part). The name of
	// a part stands in its headers, so only that of a form counts.
	if fc.ascii && read && (p == nil || !p.named) && (p == nil && !isASCII(name) || !asciiBytes(value)) {
		return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: info.at(), Rule: RuleCharset}
	}
	if read && fc.overrides(name, value) {
		return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: "/_method", Rule: RuleMethodOverride}
	}
	if fc.options.RejectUndeclaredField && fc.fb.schema != nil && !fc.fb.decides && info.prop == "" && !info.pattern {
		return invalidBody(CodeInvalid, RuleUndeclaredField)
	}
	fc.put(name, value, p, info)
	// A key of a deepObject walks the schemas of its places (insert).
	if fc.work.left < 0 {
		return tooManySchemas(InBody, "")
	}
	return nil
}

// put puts a field into the object of the first check. Under
// rules.repeated: allow, a name that may come once goes in only with its
// first value, and counts its fields for build.
func (fc *fieldCheck) put(name string, value []byte, p *formPart, info nameOf) {
	if fc.fb.schema == nil {
		return
	}
	if fc.options.AllowRepeated && info.covered && !info.many {
		n := fc.counts[name]
		fc.counts[name] = n + 1
		fc.most = max(fc.most, n+1)
		if n > 0 {
			return
		}
	}
	if p != nil {
		fc.addPart(name, p, info)
	} else {
		fc.add(name, string(value), info)
	}
}

// build turns the object of the check before into that of check i, under
// rules.repeated: allow: a name that may come once and comes more than once
// takes its i-th value, or its last where it has fewer (spec 010, A name
// twice). Every other name keeps the value of the first object, so the
// check copies a long value once, and build reads the body once.
func (fc *fieldCheck) build(i int, each eachField) {
	clear(fc.taken)
	each(func(name, value []byte, p *formPart) bool {
		total := fc.counts[string(name)]
		if total < 2 {
			return true
		}
		n := fc.taken[string(name)]
		fc.taken[string(name)] = n + 1
		if n == min(i, total-1) {
			fc.replace(string(name), value, p, fc.name(string(name)))
		}
		return fc.work.left >= 0
	})
}

// replace gives a name that put counted the value of a field, in place of
// the value that the object holds, as put would put it. A key of a
// deepObject changes its leaf; a key whose reading failed has none, and
// the fault of its property stands.
func (fc *fieldCheck) replace(name string, value []byte, p *formPart, info nameOf) {
	var ps *propState
	if info.prop != "" {
		ps = fc.props[info.prop]
	}
	switch {
	case p != nil && ps != nil:
		ps.value, ps.present = fc.partValue(p, info)
	case p != nil:
		v, present := fc.partValue(p, info)
		if !present {
			v = absentValue{}
		}
		fc.obj[name] = v
	case ps == nil:
		v, ok := readScalar(string(value), info.read.types)
		if !ok {
			v = absentValue{}
		}
		fc.obj[name] = v
	case name == info.prop:
		ps.raw, ps.pairs, ps.counts = string(value), nil, nil
	default:
		if tokens, ok := deepTokens(name[len(info.prop):]); ok && ps.fault == "" {
			ps.root.set(tokens, string(value))
		}
	}
}

// checkFields checks a body whose fields have passed their rules against
// its compiled schema: its object, or under rules.repeated: allow one
// object for each value of the name sent most often, each built after the
// one before is checked, so that the check holds one object at a time
// (spec 010, A name twice). For a name twice in an object value with style
// form and explode false, each object is checked once for each value of
// the name sent most often in such a value. All checks count on the work
// bound of the body, and each check after the first counts the units that
// reading the body again takes: one for each pair or part and one for each
// jsonschema.BytesPerUnit bytes, as the bound counts the body.
func (c *Checker) checkFields(ctx context.Context, fc *fieldCheck, each eachField, sch *jsonschema.Schema, reading int64) (*Violation, error) {
	for i := 0; ; i++ {
		fc.inner = 1
		for k := 0; ; k++ {
			if i > 0 || k > 0 {
				if fc.work.left -= reading; fc.work.left < 0 {
					return tooManySchemas(InBody, ""), nil
				}
			}
			if i > 0 && k == 0 {
				fc.build(i, each)
				switch {
				case fc.failed:
					return nil, errPartDecode
				case fc.work.left < 0:
					return tooManySchemas(InBody, ""), nil
				}
			}
			fc.key = k
			obj, v := fc.object()
			if v != nil {
				return v, nil
			}
			if v, err := c.bodies.validate(ctx, sch, fc.fb.on, obj, &fc.work.left); v != nil || err != nil {
				return v, err
			}
			if k+1 >= fc.inner {
				break
			}
		}
		if i+1 >= fc.most {
			return nil, nil
		}
	}
}

// twice reports whether a name comes a second time where only one may
// come (spec 010, A name twice): a property that is no array whose items
// come in fields of their own, a key of a deepObject, or a name that a
// schema covers. A name that no schema covers is never twice.
func (fc *fieldCheck) twice(name string, info nameOf) bool {
	switch {
	case info.many || !info.covered:
		return false
	case info.prop != "" && name != info.prop:
		return fc.keys[name]
	case info.prop != "":
		ps := fc.props[info.prop]
		return ps != nil && ps.named > 0
	}
	_, ok := fc.obj[name]
	return ok
}

// overrides reports whether a field asks the backend to run a POST as
// another method (spec 010, Method override): a field _method, or a name
// that a backend may read as it, that names another method, unless the
// document declares _method.
func (fc *fieldCheck) overrides(name string, value []byte) bool {
	if !fc.post || fc.options.AllowMethodOverride || fc.fb.props["_method"] != nil {
		return false
	}
	if folded, _, ok := fc.fold(name); !ok || folded != foldedMethod {
		return false
	}
	m := bytes.TrimSpace(value)
	return len(m) > 0 && !bytes.EqualFold(m, []byte(http.MethodPost))
}

// add puts a field into the object. A declared property keeps what it was
// sent until the object is done; any other name takes its value now: by
// the schemas that cover it, as one value or, for an array, as an item,
// and a name that no schema covers keeps its value as a string, and its
// values as an array of strings when it comes more than once.
func (fc *fieldCheck) add(name, value string, info nameOf) {
	switch {
	case info.prop != "":
		ps := fc.state(info.prop)
		switch {
		case name != info.prop:
			fc.keys[name] = true
			ps.keys++
			if ps.root == nil {
				ps.root = &deepNode{children: map[string]*deepNode{}}
			}
			if tokens, ok := deepTokens(name[len(info.prop):]); ps.fault == "" && (!ok || !fc.insert(ps.root, ps.p.schemas, tokens, value)) {
				ps.fault = RuleStyle
			}
		case info.many:
			ps.named++
			ps.items = append(ps.items, itemValue(value, ps.p.read.items))
		default:
			ps.named++
			ps.raw = value
		}
	case info.many:
		items, _ := fc.obj[name].([]any)
		fc.obj[name] = append(items, itemValue(value, info.read.items))
	case info.covered:
		v, ok := readScalar(value, info.read.types)
		if !ok {
			v = absentValue{}
		}
		fc.obj[name] = v
	default:
		switch old := fc.obj[name].(type) {
		case nil:
			fc.obj[name] = value
		case string:
			fc.obj[name] = []any{old, value}
		case []any:
			fc.obj[name] = append(old, value)
		}
	}
}

// state gives what the body sent for a declared property, in the order of
// its first field.
func (fc *fieldCheck) state(prop string) *propState {
	ps := fc.props[prop]
	if ps == nil {
		ps = &propState{p: fc.fb.props[prop]}
		fc.props[prop] = ps
		fc.order = append(fc.order, ps)
	}
	return ps
}

// ---- the object of a form ----

// object finishes the object of the body (spec 010, Forms, Arrays and
// objects): each declared property gets its value from what it was sent,
// in the order of its first field, and the first that breaks style, or
// names a key twice in its one value, is the violation, at the property.
// An absent value leaves its name out, and so does an array of one empty
// value. The names of an object with style form and explode false walk the
// schemas of their places on the work bound, and once it is spent the body
// is request_too_complex.
func (fc *fieldCheck) object() (map[string]any, *Violation) {
	for _, ps := range fc.order {
		value, present, rule := fc.propValue(ps)
		if fc.work.left < 0 {
			return nil, tooManySchemas(InBody, "")
		}
		if rule != "" {
			return nil, &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: "/" + escapeToken(ps.p.name), Rule: rule}
		}
		// A check of the same fields again may find the value absent.
		if present {
			fc.obj[ps.p.name] = value
		} else {
			delete(fc.obj, ps.p.name)
		}
	}
	for name, v := range fc.obj {
		switch x := v.(type) {
		case absentValue:
			delete(fc.obj, name)
		case []any:
			if len(x) == 1 && x[0] == "" { // an array of one empty value, as the library decodes a parameter
				delete(fc.obj, name)
			}
		}
	}
	return fc.obj, nil
}

// propValue gives the value of a declared property from what it was sent.
func (fc *fieldCheck) propValue(ps *propState) (value any, present bool, rule string) {
	p := ps.p
	switch {
	case ps.decoded:
		return ps.value, ps.present, ""
	case ps.keys > 0:
		switch {
		case ps.named > 0:
			return nil, false, RuleStyle // f next to keys of f
		case ps.fault != "":
			return nil, false, ps.fault
		}
		value, present, ok := fc.nodeValue(ps.root)
		if !ok {
			return nil, false, RuleStyle
		}
		return value, present, ""
	case p.shape == openapi3.TypeArray && p.sm.Explode:
		return ps.items, true, ""
	case p.shape == openapi3.TypeArray:
		value, present = splitItems(ps.raw, p.delimiter(), p.read.items)
	case p.shape == openapi3.TypeObject && !p.deep():
		return fc.formValue(ps)
	default:
		value, present = readScalar(ps.raw, p.read.types)
	}
	return value, present, ""
}

// splitItems decodes the one value of an array with explode false into
// its items, split at its delimiter (spec 010, Arrays and objects).
func splitItems(raw, delimiter string, t scalarTypes) (any, bool) {
	out := make([]any, 0, strings.Count(raw, delimiter)+1)
	for {
		item, rest, more := strings.Cut(raw, delimiter)
		out = append(out, itemValue(item, t))
		if !more {
			return out, true
		}
		raw = rest
	}
}

// itemValue reads an item of an array by the types of its items. An empty
// item among others is the empty string, which readScalar gives for it.
func itemValue(raw string, t scalarTypes) any {
	v, _ := readScalar(raw, t)
	return v
}

// formValue decodes an object property with style form and explode false,
// whose one value holds its names and values: a=1,b=2 is a,1,b,2. An odd
// number of items, or a name with a control character, breaks style, and
// a name twice is repeated, as for a query parameter. Under
// rules.repeated: allow, the value takes the value of fc.key of a name
// twice, or its last where it has fewer, and fc.inner counts the most
// values of a name. Each name reads its value by the schemas of its place
// (level); once the work bound is spent, the value is absent. The items and
// the counts of the names are made once for each value of the property and
// the maps of a check are as large as its distinct names, because each
// check of the value reads it again: one name 4,999 times in 35 KB made
// 4,999 checks that each made three maps for 5,000 names, 662 MB in all.
func (fc *fieldCheck) formValue(ps *propState) (value any, present bool, rule string) {
	p, raw := ps.p, ps.raw
	if raw == "" {
		v, ok := readScalar(raw, p.read.types)
		return v, ok, ""
	}
	if ps.pairs == nil {
		ps.pairs = strings.Split(raw, ",")
		if len(ps.pairs)%2 == 0 && fc.options.AllowRepeated {
			ps.counts, ps.most = map[string]int{}, 1
			for i := 0; i < len(ps.pairs); i += 2 {
				ps.counts[ps.pairs[i]]++
				ps.most = max(ps.most, ps.counts[ps.pairs[i]])
			}
		}
	}
	items, counts := ps.pairs, ps.counts
	if len(items)%2 != 0 {
		return nil, false, RuleStyle
	}
	size := len(items) / 2
	if counts != nil {
		size = len(counts)
		fc.inner = max(fc.inner, ps.most)
	}
	obj := make(map[string]any, size)
	seen := make(map[string]int, size)
	for i := 0; i < len(items); i += 2 {
		name := items[i]
		switch {
		case control(name):
			return nil, false, RuleStyle
		case seen[name] > 0 && counts == nil:
			return nil, false, RuleRepeated
		}
		n := seen[name]
		seen[name] = n + 1
		if counts != nil && n != min(fc.key, counts[name]-1) {
			continue
		}
		_, set, _, ok := fc.level(p.schemas, name)
		if !ok {
			return nil, false, ""
		}
		t, ok := fc.typesOf(set)
		if !ok {
			return nil, false, ""
		}
		if v, ok := readScalar(items[i+1], t); ok {
			obj[name] = v
		}
	}
	return obj, true, ""
}

// deepNode is a place inside the value of a deepObject property, with the
// schemas that can check it. The keys of a deepObject are read as the
// parameters read them (spec 010, Parameters): a key is the name with its
// tokens in brackets and nothing else, a token of an array is an index in
// its plain form, and the indexes of an array run from 0 without a gap. A
// key that begins another one, such as f[a] next to f[a][b], breaks style
// too. The reading has refused a key with a control character, and the
// check of the names a key sent twice. A leaf holds the types that the
// schemas of its place list, which read its value.
type deepNode struct {
	array    bool // its tokens are indexes of an array
	leaf     bool // a key ends here
	types    scalarTypes
	value    string
	children map[string]*deepNode
}

// deepTokens splits the rest of a deepObject key after the name into its
// tokens: [a][b] gives a and b. A token ends at the first ], so it may hold
// a [ but no ].
func deepTokens(rest string) ([]string, bool) {
	var tokens []string
	for rest != "" {
		if rest[0] != '[' {
			return nil, false
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return nil, false
		}
		tokens = append(tokens, rest[1:end])
		rest = rest[end+1:]
	}
	return tokens, len(tokens) > 0
}

// set gives the leaf that tokens reach a value, if insert made one.
func (n *deepNode) set(tokens []string, value string) {
	for _, tok := range tokens {
		if n = n.children[tok]; n == nil {
			return
		}
	}
	if n.leaf {
		n.value = value
	}
}

// insert puts the value of one key into the tree of a deepObject, whose
// top has the schemas set. A token is an index where the schemas of its
// place have items and declare no property of its name, as the parameters
// read it (deepKeys); the schemas of the next place are those of the
// items, or else of the property, or of additionalProperties (level). Each
// key walks the schemas of its places again, so that the tree holds no
// schemas, and the walks count on the work bound; once it is spent, insert
// reports false.
func (fc *fieldCheck) insert(n *deepNode, set []*openapi3.SchemaRef, tokens []string, value string) bool {
	for i, tok := range tokens {
		if n.leaf {
			return false
		}
		items, children, named, ok := fc.level(set, tok)
		if !ok {
			return false
		}
		array := len(items) > 0 && !named
		if array && !index(tok) || len(n.children) > 0 && n.array != array {
			return false
		}
		n.array = array
		if array {
			children = items
		}
		// The next level reads the schemas of this place while it fills its
		// lists, so they go into a buffer of their own.
		fc.path[i%2] = append(fc.path[i%2][:0], children...)
		set = fc.path[i%2]
		child := n.children[tok]
		if child == nil {
			child = &deepNode{children: map[string]*deepNode{}}
			n.children[tok] = child
		}
		n = child
	}
	if n.leaf || len(n.children) > 0 {
		return false
	}
	t, ok := fc.typesOf(set)
	if !ok {
		return false
	}
	n.leaf, n.value, n.types = true, value, t
	return true
}

// level gives what the schemas of a place inside the value of an object
// property hold for one token, as the library reads a key (deepKeys): the
// items of those that may be arrays, whether one declares a property of
// the token, and the schemas of the token as a name, those of its
// properties with the items for an index, or else of additionalProperties
// (allItems, allChildren, allAdditional). Each list holds a schema once.
// The lists are buffers of fc that the next call reuses. ok is false once
// the work bound is spent (walk).
func (fc *fieldCheck) level(set []*openapi3.SchemaRef, tok string) (items, children []*openapi3.SchemaRef, named, ok bool) {
	for i := range fc.lists {
		fc.lists[i] = fc.lists[i][:0]
	}
	gen := fc.next()
	isIndex := index(tok)
	ok = fc.walk(set, func(m *openapi3.Schema) {
		array := m.Items != nil && m.Type != nil && m.Type.Permits(openapi3.TypeArray) && !m.Type.Permits(openapi3.TypeObject)
		if array {
			fc.list(0, gen, m.Items)
		}
		if p := m.Properties[tok]; p != nil {
			named = true
			fc.list(1, gen, p)
		}
		if array && isIndex {
			fc.list(1, gen, m.Items)
		}
		if a := m.AdditionalProperties.Schema; a != nil {
			fc.list(2, gen, a)
		}
	})
	children = fc.lists[1]
	if len(children) == 0 {
		children = fc.lists[2]
	}
	return fc.lists[0], children, named, ok
}

// list adds a schema to one list of level, unless the list holds it. A map
// tells, so that a list of many schemas costs no more than their number.
func (fc *fieldCheck) list(i int, gen uint32, sr *openapi3.SchemaRef) {
	if fc.listed[i] == nil {
		fc.listed[i] = map[*openapi3.Schema]uint32{}
	}
	if fc.listed[i][sr.Value] != gen {
		fc.listed[i][sr.Value] = gen
		fc.lists[i] = append(fc.lists[i], sr)
	}
}

// next gives a generation that no walk and no list has used.
func (fc *fieldCheck) next() uint32 {
	fc.gen++
	return fc.gen
}

// walk calls fn for each schema of set and each schema that their allOf,
// anyOf and oneOf reach, depth first, as eachMember walks one schema, but
// each schema once for the whole set. Each schema it meets counts one unit
// of the work bound (spec 010, Arrays and objects), and it reports false
// once the bound is spent. Before, a form of 30 KB with 3,333 keys of a
// deepObject whose schema is an allOf of 2,000 members took 3.4 s and held
// 105 MB, because each key copied and compared the schemas of its places.
func (fc *fieldCheck) walk(set []*openapi3.SchemaRef, fn func(*openapi3.Schema)) bool {
	if fc.walked == nil {
		fc.walked = map[*openapi3.Schema]uint32{}
	}
	gen := fc.next()
	var visit func(sr *openapi3.SchemaRef, depth int) bool
	visit = func(sr *openapi3.SchemaRef, depth int) bool {
		if sr == nil || sr.Value == nil || depth > maxDecodeDepth || fc.walked[sr.Value] == gen {
			return true
		}
		if fc.work.left--; fc.work.left < 0 {
			return false
		}
		s := sr.Value
		fc.walked[s] = gen
		fn(s)
		for _, list := range [...]openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, m := range list {
				if !visit(m, depth+1) {
					return false
				}
			}
		}
		return true
	}
	for _, sr := range set {
		if !visit(sr, 0) {
			return false
		}
	}
	return true
}

// nodeValue gives the value of a place inside a deepObject: a leaf read by
// the types of its schemas, an array whose indexes run from 0 without a
// gap, or an object. ok is false for a gap.
func (fc *fieldCheck) nodeValue(n *deepNode) (value any, present, ok bool) {
	switch {
	case n.leaf:
		v, present := readScalar(n.value, n.types)
		return v, present, true
	case n.array:
		if len(n.children) == 1 && n.children["0"] != nil && n.children["0"].leaf && n.children["0"].value == "" {
			return nil, false, true // an array of one empty value
		}
		out := make([]any, len(n.children))
		for tok, child := range n.children {
			i, _ := strconv.Atoi(tok)
			if i >= len(out) {
				return nil, false, false
			}
			v, _, ok := fc.nodeValue(child) // an empty item is the empty string
			if !ok {
				return nil, false, false
			}
			out[i] = v
		}
		return out, true, true
	}
	obj := make(map[string]any, len(n.children))
	for _, tok := range slices.Sorted(maps.Keys(n.children)) {
		v, present, ok := fc.nodeValue(n.children[tok])
		if !ok {
			return nil, false, false
		}
		if present {
			obj[tok] = v
		}
	}
	return obj, true, true
}

// typesOf gives the types that the schemas of a place inside a value list,
// through their members (walk), each schema's own types read once per
// request. ok is false once the work bound is spent.
func (fc *fieldCheck) typesOf(set []*openapi3.SchemaRef) (scalarTypes, bool) {
	if fc.types == nil {
		fc.types = map[*openapi3.Schema]scalarTypes{}
	}
	var t scalarTypes
	ok := fc.walk(set, func(s *openapi3.Schema) {
		own, known := fc.types[s]
		if !known {
			own = ownTypes(s)
			fc.types[s] = own
		}
		t |= own
	})
	return t, ok
}

// ---- reading a value by its types ----

// scalarTypes is the set of types that the schemas of a value list.
type scalarTypes uint8

const (
	typeBoolean scalarTypes = 1 << iota
	typeInteger
	typeNumber
	typeString
	typeOther // array, object or null, which a value of a form never is
)

// typesOf gives the types that schemas list, through $ref, allOf, anyOf and
// oneOf (eachMember), and for a schema without type those of its enum and
// its const, as the library reads such a parameter.
func typesOf(schemas []*openapi3.SchemaRef) scalarTypes {
	var t scalarTypes
	for _, sr := range schemas {
		eachMember(sr, func(s *openapi3.Schema) bool {
			t |= ownTypes(s)
			return false
		})
	}
	return t
}

// ownTypes gives the types that one schema lists, and for a schema without
// type those of its enum and its const.
func ownTypes(s *openapi3.Schema) scalarTypes {
	var t scalarTypes
	list := s.Type.Slice()
	for _, typ := range list {
		t |= typeNamed(typ)
	}
	if len(list) == 0 {
		for _, v := range s.Enum {
			t |= typeOfValue(v)
		}
		if s.Const != nil {
			t |= typeOfValue(s.Const)
		}
	}
	return t
}

func typeNamed(typ string) scalarTypes {
	switch typ {
	case openapi3.TypeBoolean:
		return typeBoolean
	case openapi3.TypeInteger:
		return typeInteger
	case openapi3.TypeNumber:
		return typeNumber
	case openapi3.TypeString:
		return typeString
	}
	return typeOther
}

func typeOfValue(v any) scalarTypes {
	switch v.(type) {
	case bool:
		return typeBoolean
	case string:
		return typeString
	case float64, float32, int, int64, int32, uint64, json.Number:
		return typeNumber
	}
	return typeOther
}

// readScalar reads one value by its types (spec 010, An empty value). An
// empty value is the empty string, present if the types allow a string or
// name none, else absent. Any other value is the first of boolean, integer
// and number that reads it, as the library reads a parameter, and
// otherwise the string. A schema without a type takes the string.
func readScalar(raw string, t scalarTypes) (any, bool) {
	if raw == "" {
		return "", t == 0 || t&typeString != 0
	}
	if t&typeBoolean != 0 && (raw == "true" || raw == "false") {
		return raw == "true", true
	}
	if t&typeInteger != 0 {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return float64(n), true
		}
	}
	if t&typeNumber != 0 && !strings.ContainsFunc(raw, func(r rune) bool { return !strings.ContainsRune("+-.0123456789eE", r) }) {
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			return f, true
		}
	}
	return raw, true
}

// reading is how the values of a name are read: the types of a value, and
// whether the name is an array, as the library decodes a parameter
// (shapeOf), with the types of its items. json reports whether a part of a
// multipart body for the name must be JSON: one of its schemas is an
// object or an array of objects (spec 010, JSON parts).
type reading struct {
	types, items scalarTypes
	array, json  bool
}

func (r reading) or(o reading) reading {
	return reading{types: r.types | o.types, items: r.items | o.items, array: r.array || o.array, json: r.json || o.json}
}

// readingOf gives the reading of the schemas that cover a name.
func readingOf(schemas []*openapi3.SchemaRef) reading {
	r := reading{types: typesOf(schemas)}
	var items []*openapi3.SchemaRef
	for _, sr := range schemas {
		switch shapeOf(sr) {
		case openapi3.TypeArray:
			r.array = true
			r.json = r.json || slices.ContainsFunc(allItems(sr, nil), func(items *openapi3.SchemaRef) bool { return shapeOf(items) == openapi3.TypeObject })
		case openapi3.TypeObject:
			r.json = true
		}
		items = allItems(sr, items)
	}
	r.items = typesOf(items)
	return r
}

// fieldProp is a property that the schemas on the value of a form or a
// multipart body declare.
type fieldProp struct {
	name string
	// schemas are those of properties in the schemas on the value that
	// declare the name, in their order.
	schemas []*openapi3.SchemaRef
	// read is how its values are read: by these schemas and by those of
	// the keys of patternProperties that cover the name.
	read reading
	// shape is the type that the library decodes it as: array, object or
	// "" (shapeOf of the first of schemas that has one).
	shape string
	sm    *openapi3.SerializationMethod // of its encoding, form with explode true without one
	// ranges are the media ranges of the encoding.contentType of a part of
	// a multipart body for the name, nil without one.
	ranges []string
}

// deep reports whether the property is an object with style deepObject.
func (p *fieldProp) deep() bool {
	return p.shape == openapi3.TypeObject && p.sm.Style == openapi3.SerializationDeepObject
}

// delimiter gives the delimiter of the items of an array with explode
// false: a space for spaceDelimited, | for pipeDelimited, else a comma.
func (p *fieldProp) delimiter() string {
	switch p.sm.Style {
	case openapi3.SerializationSpaceDelimited:
		return " "
	case openapi3.SerializationPipeDelimited:
		return "|"
	}
	return ","
}

// ---- the check of a form ----

// checkForm checks a form body that meets a key of the form type (spec
// 010, Forms, multipart and text): the reading, the names, then the
// object of the fields against the compiled schema. A key without a schema
// gets the reading and the rules of the names that need no property.
func (c *Checker) checkForm(ctx context.Context, f found, body []byte) (*Violation, error) {
	var fr formReader
	pairs, v := fr.read(body, f.ascii, f.form)
	if v != nil {
		return v, nil
	}
	fc := c.newFieldCheck(f.form, f.method, workBound(pairs, len(body)))
	each := func(fn func(name, value []byte, p *formPart) bool) {
		fr.each(body, func(name, value []byte) bool { return fn(name, value, nil) })
	}
	if v := fc.fields(each); v != nil {
		return v, nil
	}
	if f.form.schema == nil {
		return nil, nil
	}
	return c.checkFields(ctx, fc, each, f.form.schema, pairs+int64(len(body)/jsonschema.BytesPerUnit))
}
