// Package oas checks requests against an OpenAPI 3.0 or 3.1 document (spec
// 010, Checking OpenAPI requests). It knows nothing about ext_proc:
// cmd/gwr-oas-validation wires it into internal/extproc. It loads a
// document with internal/oasload, which gwr validate links alone, and adds
// the router of its servers.
package oas

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
)

// The codes of the OpenAPI validator (spec 010, Errors).
const (
	CodeNotFound   = "operation_not_found"    // 404
	CodeMethod     = "method_not_allowed"     // 405
	CodeMediaType  = "media_type_unsupported" // 415
	CodeInvalid    = "request_invalid"        // 400
	CodeTooComplex = "request_too_complex"    // 400
)

// The parts of a request that a violation can be in.
const (
	InPath   = "path"
	InQuery  = "query"
	InHeader = "header"
	InCookie = "cookie"
	InBody   = "body"
)

// The rules of a body that are not keywords of JSON Schema: a body that the
// operation does not declare, and one that it requires and the request
// lacks.
const (
	RuleUndeclared = "undeclared"
	RuleRequired   = "required"
)

// RulePathCase is a path that leads to another operation once folded by
// case (spec 010, Finding the operation).
const RulePathCase = "pathCase"

// The rules of a path that a backend could read as another, which lie
// beyond the document and have no switch (spec 010, rules, Without a
// switch). Each is a 404.
const (
	// RuleDotSegment is a segment . or .. once decoded, or once cut at
	// each ;.
	RuleDotSegment = "dotSegment"
	// RuleEncodedSlash is a path whose %2F leads to another operation
	// than its decoded form, or to none.
	RuleEncodedSlash = "encodedSlash"
	// RulePathSemicolon is a path that leads to another operation once
	// cut at each ;.
	RulePathSemicolon = "pathSemicolon"
)

// Violation is what a check found: the code and status of the answer, and
// the place and rule for its detail. In is the part of the request, At a
// JSON pointer into the body or the name of a parameter. Neither holds a
// value of the request or a name that the document does not declare, but
// for the fixed names of a method override (RuleMethodOverride).
type Violation struct {
	Code   string
	Status int
	In, At string
	Rule   string
}

// Request is a complete request as the client sent it.
type Request struct {
	Method, Path string // :method, and :path with the query
	// Headers have lower-case names in the order of the request, as
	// ext_proc gives them; pseudo headers such as :authority are ignored.
	Headers []Header
	Body    []byte // nil for none; an empty body counts as none
	// Step writes a step of the check at the level debug, nil none (spec
	// 010, Logs and metrics): the base path and the media type of the
	// document, never a value of the request.
	Step func(message string, data any)
}

// Header is one line of a header.
type Header struct{ Name, Value string }

// step writes a step if the request takes them.
func (r *Request) step(message string, data any) {
	if r.Step != nil {
		r.Step(message, data)
	}
}

// basePathOf gives the base path of the server that a route came from, in
// the form of the routes, which the load made of its URL; / for a
// document without servers (spec 010, Finding the operation).
func basePathOf(route *routers.Route) string {
	if route.Server == nil {
		return "/"
	}
	return route.Server.URL
}

// Reserve is what the check of a body will hold (spec 010, Memory): the
// values that the reading of the body counts, as its work bound counts
// them, and the bytes to reserve for the check. Both are 0 for a body that
// is not parsed.
type Reserve struct{ Values, Bytes int64 }

// reservePerValue and reservePerByte are what the check of a body holds live
// per value that its reading counts and per byte that it reads (spec 010,
// Memory): the decoded body and the check together. Both apply at once,
// because a body can hold many values and a long string. A long string
// with an escape costs two copies of its bytes while it is decoded, and
// the third byte leaves room for the collector next to many values. The
// soft memory limit covers the rest of the garbage.
const (
	reservePerValue = 128
	reservePerByte  = 3
)

// Cost finds the operation, checks the parameters and the media type, and
// reads the body: it scans a JSON body and reads a form, a multipart or a
// text body. It returns the operation as Check names it, and what the
// check of the body will hold, by the Memory table of the spec:
//
//   - JSON: reservePerValue for each value of the scan, and reservePerByte for
//     each byte of the body;
//   - a form: two values for each pair as readForm counts it, a name and a
//     value as a member of a JSON object has, and reservePerByte for each
//     byte of the body;
//   - multipart: reservePerPart for each part, reservePerByte for each
//     byte of the body but the bytes of its files, and reservePerValue for
//     each value of a JSON part (partsReserve);
//   - text/plain: reservePerByte for each byte.
//
// A body that is not parsed, also one of a key without a schema, reserves
// nothing beyond its reading. Or Cost returns the first violation. A
// failure of the check itself gives no reserve and no violation; Check
// meets it again and reports it.
func (c *Checker) Cost(r *Request) (operation string, reserve Reserve, v *Violation) {
	f, v, err := c.prepare(r)
	switch {
	case v != nil || err != nil:
		return f.operation, Reserve{}, v
	case f.form != nil:
		pairs, v := readForm(r.Body, f.ascii, f.form)
		if v != nil || f.form.Schema == nil {
			return f.operation, Reserve{}, v // a key without a schema reserves nothing beyond the reading
		}
		return f.operation, Reserve{Values: pairs, Bytes: 2*reservePerValue*pairs + reservePerByte*int64(len(r.Body))}, nil
	case f.parts != nil:
		parts, v := readParts(r.Body, f.boundary, f.ascii, c.options.AllowCharset, f.parts)
		if v != nil || f.parts.Schema == nil {
			return f.operation, Reserve{}, v
		}
		return f.operation, partsReserve(parts, len(r.Body)), nil
	case f.text:
		if v := readText(r.Body, f.beyond); v != nil || c.bodies.Texts[f.mt] == nil {
			return f.operation, Reserve{}, v
		}
		return f.operation, Reserve{Values: 1, Bytes: reservePerByte * int64(len(r.Body))}, nil
	case !f.json:
		return f.operation, Reserve{}, nil
	}
	n, v := ScanJSON(r.Body)
	if v != nil || !c.bodies.compiled(f.mt) {
		return f.operation, Reserve{}, v // a media type without a schema: the body is not parsed
	}
	return f.operation, Reserve{Values: n, Bytes: reservePerValue*n + reservePerByte*int64(len(r.Body))}, nil
}

// Check does everything Cost does except the scan of a JSON body, then
// checks the body. It expects a request that Cost has accepted: it does
// not scan a JSON body again. Both are stateless and deterministic, so
// Check finds the same operation as Cost. The groups stop at the first
// violation in the order of the spec: operation, parameters, media type,
// body. The check of the body stops when ctx ends, with an error.
//
// operation is the method and the path as the document writes it, e.g.
// "POST /invoices"; "" if no operation was found. err is a failure of the
// check itself, never a violation; its text holds no value of the request.
func (c *Checker) Check(ctx context.Context, r *Request) (operation string, v *Violation, err error) {
	if c.options.AllowNameCase {
		ctx = allowNameCase(ctx)
	}
	f, v, err := c.prepare(r)
	switch {
	case v != nil || err != nil:
	case f.form != nil:
		v, err = c.checkForm(ctx, f, r.Body)
	case f.parts != nil:
		v, err = c.checkParts(ctx, f, r.Body)
	case f.text:
		v, err = c.checkText(ctx, f, r.Body)
	case f.json:
		v, err = c.bodies.check(ctx, f.mt, r.Body)
	}
	return f.operation, v, err
}

// found is what the steps before the body found.
type found struct {
	operation string
	method    string              // of the operation
	mt        *openapi3.MediaType // of the body, nil for none
	json      bool                // the body is JSON and is checked
	form      *oasload.FieldsBody // of a form body that meets a key of the form type, nil otherwise
	parts     *oasload.FieldsBody // of a multipart body that meets a key of the multipart type, nil otherwise
	text      bool                // a text/plain body meets a key of the text type
	boundary  string              // of a multipart body
	// ascii reports that the charset of a form, a multipart or a text body
	// lets its fields, or the text, hold ASCII alone, and beyond is then
	// the 415 of a byte of 0x80 or more: of charset, or for a text body
	// without a charset of charsetMissing.
	ascii  bool
	beyond *Violation
}

// prepare finds the operation and checks the parameters and the media type.
func (c *Checker) prepare(r *Request) (found, *Violation, error) {
	var f found
	u, sent, v := target(r.Path)
	if v != nil {
		return f, v, nil
	}
	route, vars, cut, v, err := c.find(r.Method, u, sent)
	if v != nil || err != nil {
		return f, v, err
	}
	f.operation = route.Method + " " + c.documentPath(route.Path)
	f.method = route.Method
	r.step("found the operation", map[string]string{"basePath": basePathOf(route)})
	header := http.Header{}
	for _, h := range r.Headers {
		if !strings.HasPrefix(h.Name, ":") {
			header.Add(h.Name, h.Value) // the library looks headers up by their canonical name
		}
	}
	if v, err := c.parameters(route, vars, u, header, false); v != nil || err != nil {
		return f, v, err
	}
	if cut != nil {
		if v, err := c.parameters(route, cut, u, header, true); v != nil || err != nil {
			return f, v, err
		}
	}
	m, v := mediaType(route.Operation, header, r.Body, c.options.AllowCharset, c.bodies)
	f.mt, f.json = m.mt, m.json
	if m.mt != nil {
		r.step("matched the media type", map[string]string{"mediaType": m.key})
	}
	if v == nil && c.bodies.strict(m.base, f.mt) {
		switch m.base {
		case oasload.FormType:
			f.form = c.bodies.Forms[f.mt]
		case oasload.MultipartType:
			f.parts = c.bodies.Parts[f.mt]
		case oasload.TextType:
			f.text = true
		}
	}
	if f.form == nil && f.parts == nil && !f.text {
		return f, v, nil
	}
	// The parameters and the charset of a form, a multipart or a text
	// body (spec 010, Charsets by one list).
	contentType := header.Get("Content-Type")
	if rule := paramsRule(contentType); rule != "" {
		return f, contentTypeViolation(rule), nil
	}
	if f.parts != nil {
		var rule string
		if f.boundary, rule = boundaryOf(contentType); rule != "" {
			return f, contentTypeViolation(rule), nil
		}
	}
	// A form and a multipart body need no charset: browsers never send
	// one. A text body beyond ASCII needs one that allows such a byte.
	// rules.charset reads every named charset as UTF-8, and
	// rules.charsetMissing a text body without one.
	cs, named := m.params["charset"]
	switch {
	case named && !c.options.AllowCharset:
		switch charsetOf(cs) {
		case charsetRefused:
			return f, otherCharset, nil
		case charsetASCII:
			f.beyond = otherCharset
		}
	case !named && f.text && !c.options.AllowCharsetMissing:
		f.beyond = noCharset
	}
	f.ascii = f.beyond != nil
	return f, nil, nil
}

// ---- the operation ----

// target parses :path. Only the form that a request sends to a server
// counts: an absolute path with an optional query (RFC 9112, section
// 3.2.1). sent is the path as the client sent it, before the query.
// url.URL.EscapedPath writes the path anew from the decoded one if it holds
// a byte that Go escapes, such as | or é, and so drops the %2F and %3B of
// the client.
func target(path string) (u *url.URL, sent string, v *Violation) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") {
		return nil, "", &Violation{Code: CodeInvalid, Status: 400, In: InPath, Rule: RuleSyntax}
	}
	sent, _, _ = strings.Cut(path, "?")
	return u, sent, nil
}

var (
	notFound      = &Violation{Code: CodeNotFound, Status: 404}
	methodMissing = &Violation{Code: CodeMethod, Status: 405}
	// The 404 of rules.pathCase and those of the rules without a switch
	// name their rule, as every violation of a rule beyond the document
	// does (spec 010, rules).
	otherCase    = &Violation{Code: CodeNotFound, Status: 404, In: InPath, Rule: RulePathCase}
	dotPath      = &Violation{Code: CodeNotFound, Status: 404, In: InPath, Rule: RuleDotSegment}
	slashPath    = &Violation{Code: CodeNotFound, Status: 404, In: InPath, Rule: RuleEncodedSlash}
	semicolonCut = &Violation{Code: CodeNotFound, Status: 404, In: InPath, Rule: RulePathSemicolon}
)

// find gives the operation of the decoded path, as the backend reads it
// (spec 010, Finding the operation). The path as sent must lead to the same
// operation; it differs from the decoded one only where the client encoded
// a slash, which a backend may read as either. sent is the path as sent,
// from target. The path values are decoded. cut holds them as Tomcat and
// Spring bind them, if that differs.
func (c *Checker) find(method string, u *url.URL, sent string) (route *routers.Route, values, cut map[string]string, v *Violation, err error) {
	// The public listener has removed the dot segments that the client
	// wrote; one that it encoded, as %2e%2e, Tomcat removes after it decodes
	// the path, while the router reads it as a value. Tomcat also cuts the
	// path at each ; first, so /api/..;/admin reaches /admin there. Both
	// count before the lookup, whatever the path leads to.
	plain, semicolon := cutPath(sent)
	if dotSegment(u.Path) || semicolon && dotSegment(plain) {
		return nil, nil, nil, dotPath, nil
	}
	decoded := routePath(u.Path)
	route, vars, err := lookup(c.router, method, u.Path, decoded)
	switch {
	case errors.Is(err, routers.ErrPathNotFound):
		return nil, nil, nil, notFound, nil
	case errors.Is(err, routers.ErrMethodNotAllowed):
		return nil, nil, nil, methodMissing, nil
	case err != nil:
		return nil, nil, nil, nil, errors.New("oas: the router failed")
	}
	if raw := oasload.CanonicalPath(sent); raw != decoded {
		other, _, err := lookup(c.router, method, u.Path, raw)
		if err != nil || other.Path != route.Path || other.Operation != route.Operation {
			return nil, nil, nil, slashPath, nil
		}
	}
	// ASP.NET Core routes without regard to case. A path that leads to
	// another operation in another case is not found.
	if !c.options.AllowPathCase {
		folded := oasload.FoldCase(u.Path)
		other, _, err := lookup(c.folded, method, folded, routePath(folded))
		if err == nil && oasload.VariableRE.ReplaceAllString(other.Path, "{}") != c.foldOf[route.Path] {
			return nil, nil, nil, otherCase, nil
		}
	}
	values, v = pathValues(vars)
	if v != nil {
		return nil, nil, nil, v, nil
	}
	// Tomcat and Spring drop the text from a ; to the end of each segment
	// before they map a request and bind its values. The path without it
	// must not lead to another operation; a path that leads to none keeps
	// its operation, so that a value with a ; still works. If it leads to
	// the same one, its values are checked too.
	if semicolon {
		other, vars, err := lookup(c.router, method, plain, routePath(plain))
		if err == nil && (other.Path != route.Path || other.Operation != route.Operation) {
			return nil, nil, nil, semicolonCut, nil
		}
		if err == nil {
			var bound map[string]string
			if bound, v = pathValues(vars); v != nil {
				return nil, nil, nil, v, nil
			}
			if !maps.Equal(bound, values) {
				return route, values, bound, nil, nil
			}
		}
	}
	return route, values, nil, nil, nil
}

// cutPath gives a path as sent without the text from a ; to the end of
// each segment, decoded, as Tomcat and Spring read it; cut is false for a
// path without a ;, or one whose cut form does not decode.
func cutPath(escaped string) (plain string, cut bool) {
	if !strings.Contains(escaped, ";") {
		return "", false
	}
	segments := strings.Split(escaped, "/")
	for i, s := range segments {
		segments[i], _, _ = strings.Cut(s, ";")
	}
	plain, err := url.PathUnescape(strings.Join(segments, "/"))
	return plain, err == nil
}

// dotSegment reports whether a decoded path has a segment . or .. (RFC
// 3986, section 3.3).
func dotSegment(path string) bool {
	for s := range strings.SplitSeq(path, "/") {
		if s == "." || s == ".." {
			return true
		}
	}
	return false
}

// pathValues decodes the values of the path. The router hands them over
// in the form of the routes, in which every escape is valid.
func pathValues(vars map[string]string) (map[string]string, *Violation) {
	values := make(map[string]string, len(vars))
	for name, raw := range vars {
		value, err := url.PathUnescape(raw)
		if err != nil {
			return nil, &Violation{Code: CodeInvalid, Status: 400, In: InPath, At: name, Rule: RuleSyntax}
		}
		values[name] = value
	}
	return values, nil
}

// lookup finds the route of a path in the form of the routes. A HEAD
// request without an operation of its own is checked as GET.
func lookup(router routers.Router, method, path, raw string) (*routers.Route, map[string]string, error) {
	req := &http.Request{Method: method, URL: &url.URL{Path: path, RawPath: raw}, Header: http.Header{}}
	route, vars, err := router.FindRoute(req)
	if method == http.MethodHead && errors.Is(err, routers.ErrMethodNotAllowed) {
		req.Method = http.MethodGet
		route, vars, err = router.FindRoute(req)
	}
	return route, vars, err
}

// ---- the media type ----

var unsupportedMediaType = &Violation{Code: CodeMediaType, Status: 415}

// The 415 of a charset, which names its rule, as every violation of a
// rule with a switch does (spec 010, rules): a charset that the body may
// not name, and a text body beyond ASCII that names none.
var (
	otherCharset = &Violation{Code: CodeMediaType, Status: 415, In: InHeader, At: "Content-Type", Rule: RuleCharset}
	noCharset    = &Violation{Code: CodeMediaType, Status: 415, In: InHeader, At: "Content-Type", Rule: RuleCharsetMissing}
)

// media is the media type of the document that a body meets: its key, as
// the document writes it, whether the body is JSON, which the check reads
// against its schema, and the type and parameters of Content-Type.
type media struct {
	mt     *openapi3.MediaType // nil for a request without a body
	key    string
	json   bool
	base   string
	params map[string]string
}

// mediaType checks the media type of the body and whether the operation
// declares a body (spec 010, Media types), and gives the media type of the
// document that the body meets. A 415 of the parameters of a JSON body
// still gives the key and the media type that it met. The caller decides
// whether the key that the body meets reads a form, a multipart or a text
// body (bodies.strict), which b holds. With allowCharset, a JSON body may
// name any charset and is read as UTF-8 (rules.charset).
func mediaType(op *openapi3.Operation, header http.Header, body []byte, allowCharset bool, b *bodies) (media, *Violation) {
	var rb *openapi3.RequestBody
	if op.RequestBody != nil {
		rb = op.RequestBody.Value
	}
	if len(body) == 0 {
		if rb != nil && rb.Required {
			return media{}, &Violation{Code: CodeInvalid, Status: 400, In: InBody, Rule: RuleRequired}
		}
		return media{}, nil
	}
	// Unpacking could multiply the size of a body, and passing it unchecked
	// would be a way around the policy.
	if !identity(header.Values("Content-Encoding")) {
		return media{}, unsupportedMediaType
	}
	if rb == nil {
		return media{}, &Violation{Code: CodeInvalid, Status: 400, In: InBody, Rule: RuleUndeclared}
	}
	// With two, the backend may read another one than the check.
	types := header.Values("Content-Type")
	if len(types) > 1 {
		return media{}, unsupportedMediaType
	}
	var m media
	var ct string
	if len(types) == 1 {
		ct = types[0]
		var err error
		if m.base, m.params, err = mime.ParseMediaType(ct); err != nil {
			return unreadable(rb.Content, ct, b)
		}
	}
	m.key, m.mt = lookupContent(rb.Content, ct, m.base)
	if m.mt == nil {
		return media{}, unsupportedMediaType
	}
	switch {
	case oasload.JSONType(m.base):
		// Express, Django REST Framework and Spring decode the body with the
		// charset that the client names, e.g. UTF-7, so the backend would
		// read another JSON than the check (spec 010, Media types). Go reads
		// charset* as charset, body-parser the charset beside it.
		met := media{mt: m.mt, key: m.key}
		if rule := paramsRule(ct); rule != "" {
			return met, contentTypeViolation(rule)
		}
		if cs, ok := m.params["charset"]; ok && !allowCharset && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "utf8") {
			return met, otherCharset
		}
		m.json = true
	case ct == "":
		// Only */* takes a body without a Content-Type; its schema, if it
		// has one, is compiled for JSON (spec 010, Media types).
		m.json = m.mt.Schema != nil
	}
	// Every other media type is only declared (spec 010, Media types), but
	// for a form, a multipart and a text body that meet a key of their type
	// (spec 010, Forms, multipart and text).
	return m, nil
}

// unreadable is the 415 of a Content-Type that Go cannot read (spec 010,
// Media types). It names no media type of the document, unless the type
// before the first ; meets a key whose parameters the check reads
// strictly, as mediaType reads them: then a parameter that breaks a rule
// of its own names it, such as a name twice, which Go refuses where the
// values differ.
func unreadable(content openapi3.Content, ct string, b *bodies) (media, *Violation) {
	// A type that Go cannot read either is "", which is no JSON and no
	// strict key.
	typ, _, _ := strings.Cut(ct, ";")
	base, _, _ := mime.ParseMediaType(typ)
	key, mt := lookupContent(content, ct, base)
	if mt == nil || !oasload.JSONType(base) && !b.strict(base, mt) {
		return media{}, unsupportedMediaType
	}
	return media{mt: mt, key: key}, contentTypeViolation(cmp.Or(paramsRule(ct), RuleSyntax))
}

// strict reports whether a form, a multipart or a text body of a type
// meets a key of its own type, which reads it strictly, with the
// parameters of its Content-Type (spec 010, Forms, multipart and text). A
// body that meets a wildcard key is only declared.
func (b *bodies) strict(base string, mt *openapi3.MediaType) bool {
	if b == nil || mt == nil {
		return false
	}
	switch base {
	case oasload.FormType:
		return b.Forms[mt] != nil
	case oasload.MultipartType:
		return b.Parts[mt] != nil
	case oasload.TextType:
		_, ok := b.Texts[mt]
		return ok
	}
	return false
}

// lookupContent finds the media type of the document that a request's
// Content-Type meets, and its key, in the order of the library
// (openapi3.Content.Get): the type with its parameters, the type alone, a
// key of the same type with other parameters, the type's wildcard, */*. A
// request without a Content-Type meets only */*. Of two keys at the same
// level, the first in sort order counts.
func lookupContent(content openapi3.Content, ct, base string) (string, *openapi3.MediaType) {
	if ct == "" {
		return lookupRange(content, "*/*", false)
	}
	full := strings.ToLower(strings.TrimSpace(ct))
	typ, _, _ := strings.Cut(base, "/")
	for _, level := range []struct {
		want  string
		alone bool // compare the range without its parameters
	}{{full, false}, {base, false}, {base, true}, {typ + "/*", true}, {"*/*", true}} {
		if key, mt := lookupRange(content, level.want, level.alone); mt != nil {
			return key, mt
		}
	}
	return "", nil
}

// lookupRange finds the first key in sort order that lists a media range,
// with or without its parameters.
func lookupRange(content openapi3.Content, want string, alone bool) (string, *openapi3.MediaType) {
	var key string
	var mt *openapi3.MediaType
	for k, v := range content {
		if v == nil || mt != nil && k >= key {
			continue
		}
		for r := range strings.SplitSeq(k, ",") {
			r = strings.ToLower(strings.TrimSpace(r))
			if alone {
				r, _, _ = strings.Cut(r, ";")
				r = strings.TrimSpace(r)
			}
			if r == want {
				key, mt = k, v
				break
			}
		}
	}
	return key, mt
}

// compiled reports whether a JSON body of the media type is checked against
// a schema.
func (b *bodies) compiled(mt *openapi3.MediaType) bool {
	return b != nil && b.Schemas[mt] != nil
}

// identity reports whether the values of Content-Encoding name no coding but
// identity.
func identity(values []string) bool {
	for _, v := range values {
		for coding := range strings.SplitSeq(v, ",") {
			if c := strings.TrimSpace(coding); c != "" && !strings.EqualFold(c, "identity") {
				return false
			}
		}
	}
	return true
}
