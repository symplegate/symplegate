// Package oas checks requests against an OpenAPI 3.0 or 3.1 document (spec
// 010, Checking OpenAPI requests). It knows nothing about ext_proc:
// cmd/gwr-oas-validation wires it into internal/extproc, and gwr validate
// uses its loader.
package oas

import (
	"context"
	"errors"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"strings"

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
}

// Header is one line of a header.
type Header struct{ Name, Value string }

// Cost finds the operation, checks the parameters and the media type, and
// scans a JSON body. It returns the operation as Check names it, and the
// number of values to reserve memory for, 0 for a body that is not parsed,
// or the first violation. A failure of the check itself gives 0 and no
// violation; Check meets it again and reports it.
func (c *Checker) Cost(r *Request) (operation string, values int64, v *Violation) {
	f, v, err := c.prepare(r)
	if v != nil || err != nil || !f.json {
		return f.operation, 0, v
	}
	n, v := ScanJSON(r.Body)
	if v != nil {
		return f.operation, 0, v
	}
	if !c.bodies.compiled(f.mt) {
		return f.operation, 0, nil // a media type without a schema: the body is not parsed
	}
	return f.operation, n, nil
}

// Check does everything Cost does except the scan, then checks the body.
// It expects a request that Cost has accepted: it does not scan the body
// again. Both are stateless and deterministic, so Check finds the same
// operation as Cost. The groups stop at the first violation in the order of
// the spec: operation, parameters, media type, body. The check of the body
// stops when ctx ends, with an error.
//
// operation is the method and the path as the document writes it, e.g.
// "POST /invoices"; "" if no operation was found. err is a failure of the
// check itself, never a violation; its text holds no value of the request.
func (c *Checker) Check(ctx context.Context, r *Request) (operation string, v *Violation, err error) {
	f, v, err := c.prepare(r)
	if v != nil || err != nil || !f.json {
		return f.operation, v, err
	}
	v, err = c.bodies.check(ctx, f.mt, r.Body)
	return f.operation, v, err
}

// found is what the steps before the body found.
type found struct {
	operation string
	mt        *openapi3.MediaType // of the body, nil for none
	json      bool                // the body is JSON and is checked
}

// prepare finds the operation and checks the parameters and the media type.
func (c *Checker) prepare(r *Request) (found, *Violation, error) {
	var f found
	u, v := target(r.Path)
	if v != nil {
		return f, v, nil
	}
	route, vars, cut, v, err := c.find(r.Method, u)
	if v != nil || err != nil {
		return f, v, err
	}
	f.operation = route.Method + " " + c.documentPath(route.Path)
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
	f.mt, f.json, v = mediaType(route.Operation, header, r.Body)
	return f, v, nil
}

// ---- the operation ----

// target parses :path. Only the form that a request sends to a server
// counts: an absolute path with an optional query (RFC 9112, section
// 3.2.1).
func target(path string) (*url.URL, *Violation) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") {
		return nil, &Violation{Code: CodeInvalid, Status: 400, In: InPath, Rule: RuleSyntax}
	}
	return u, nil
}

var (
	notFound      = &Violation{Code: CodeNotFound, Status: 404}
	methodMissing = &Violation{Code: CodeMethod, Status: 405}
)

// find gives the operation of the decoded path, as the backend reads it
// (spec 010, Finding the operation). The path as sent must lead to the same
// operation; it differs from the decoded one only where the client encoded
// a slash, which a backend may read as either. The path values are decoded.
// cut holds them as Tomcat and Spring bind them, if that differs.
func (c *Checker) find(method string, u *url.URL) (route *routers.Route, values, cut map[string]string, v *Violation, err error) {
	// The public listener has removed the dot segments that the client
	// wrote; one that it encoded, as %2e%2e, Tomcat removes after it decodes
	// the path, while the router reads it as a value.
	if dotSegment(u.Path) {
		return nil, nil, nil, notFound, nil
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
	if sent := canonicalPath(u.EscapedPath()); sent != decoded {
		other, _, err := lookup(c.router, method, u.Path, sent)
		if err != nil || other.Path != route.Path || other.Operation != route.Operation {
			return nil, nil, nil, notFound, nil
		}
	}
	// ASP.NET Core routes without regard to case. A path that leads to
	// another operation in another case is not found.
	if !c.options.AllowPathCase {
		folded := foldCase(u.Path)
		other, _, err := lookup(c.folded, method, folded, routePath(folded))
		if err == nil && variableRE.ReplaceAllString(other.Path, "{}") != c.foldOf[route.Path] {
			return nil, nil, nil, notFound, nil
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
	if escaped := u.EscapedPath(); strings.Contains(escaped, ";") {
		segments := strings.Split(escaped, "/")
		for i, s := range segments {
			segments[i], _, _ = strings.Cut(s, ";")
		}
		if plain, err := url.PathUnescape(strings.Join(segments, "/")); err == nil {
			// Tomcat cuts, decodes and then removes dot segments, so
			// /api/..;/admin reaches /admin there.
			if dotSegment(plain) {
				return nil, nil, nil, notFound, nil
			}
			other, vars, err := lookup(c.router, method, plain, routePath(plain))
			if err == nil && (other.Path != route.Path || other.Operation != route.Operation) {
				return nil, nil, nil, notFound, nil
			}
			if err == nil {
				if cut, v = pathValues(vars); v != nil {
					return nil, nil, nil, v, nil
				}
				if maps.Equal(cut, values) {
					cut = nil
				}
			}
		}
	}
	return route, values, cut, nil, nil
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

// mediaType checks the media type of the body and whether the operation
// declares a body (spec 010, Media types). It gives the media type of the
// document that the body meets, and whether the body is JSON, which the
// check reads against its schema.
func mediaType(op *openapi3.Operation, header http.Header, body []byte) (*openapi3.MediaType, bool, *Violation) {
	var rb *openapi3.RequestBody
	if op.RequestBody != nil {
		rb = op.RequestBody.Value
	}
	if len(body) == 0 {
		if rb != nil && rb.Required {
			return nil, false, &Violation{Code: CodeInvalid, Status: 400, In: InBody, Rule: RuleRequired}
		}
		return nil, false, nil
	}
	// Unpacking could multiply the size of a body, and passing it unchecked
	// would be a way around the policy.
	if !identity(header.Values("Content-Encoding")) {
		return nil, false, unsupportedMediaType
	}
	if rb == nil {
		return nil, false, &Violation{Code: CodeInvalid, Status: 400, In: InBody, Rule: RuleUndeclared}
	}
	// With two, the backend may read another one than the check.
	types := header.Values("Content-Type")
	if len(types) > 1 {
		return nil, false, unsupportedMediaType
	}
	var ct, base string
	var params map[string]string
	if len(types) == 1 {
		ct = types[0]
		var err error
		if base, params, err = mime.ParseMediaType(ct); err != nil {
			return nil, false, unsupportedMediaType // it names no media type, so none that is declared
		}
	}
	mt := lookupContent(rb.Content, ct, base)
	if mt == nil {
		return nil, false, unsupportedMediaType
	}
	switch {
	case jsonType(base):
		// Express, Django REST Framework and Spring decode the body with the
		// charset that the client names, e.g. UTF-7, so the backend would
		// read another JSON than the check (spec 010, Media types).
		if cs, ok := params["charset"]; ok && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "utf8") {
			return nil, false, unsupportedMediaType
		}
		return mt, true, nil
	case ct == "":
		// Only */* takes a body without a Content-Type; its schema, if it
		// has one, is compiled for JSON (spec 010, Media types).
		return mt, mt.Schema != nil, nil
	case base == "application/x-www-form-urlencoded", base == "multipart/form-data", base == "text/plain":
		// Milestone 3b checks these bodies against their schema; until
		// then only their media type is checked.
		return mt, false, nil
	}
	// Every other media type is only declared (spec 010, Media types).
	return mt, false, nil
}

// lookupContent finds the media type of the document that a request's
// Content-Type meets, in the order of the library (openapi3.Content.Get):
// the type with its parameters, the type alone, a key of the same type with
// other parameters, the type's wildcard, */*. A request without a
// Content-Type meets only */*. Of two keys at the same level, the first in
// sort order counts.
func lookupContent(content openapi3.Content, ct, base string) *openapi3.MediaType {
	if ct == "" {
		return lookupRange(content, "*/*", false)
	}
	full := strings.ToLower(strings.TrimSpace(ct))
	typ, _, _ := strings.Cut(base, "/")
	for _, level := range []struct {
		want  string
		alone bool // compare the range without its parameters
	}{{full, false}, {base, false}, {base, true}, {typ + "/*", true}, {"*/*", true}} {
		if mt := lookupRange(content, level.want, level.alone); mt != nil {
			return mt
		}
	}
	return nil
}

// lookupRange finds the first key in sort order that lists a media range,
// with or without its parameters.
func lookupRange(content openapi3.Content, want string, alone bool) *openapi3.MediaType {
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
	return mt
}

// compiled reports whether a JSON body of the media type is checked against
// a schema.
func (b *bodies) compiled(mt *openapi3.MediaType) bool {
	return b != nil && b.schemas[mt] != nil
}

// jsonType reports whether a media type of a request is JSON:
// application/json, text/json, which ASP.NET Core reads as JSON, or a +json
// type.
func jsonType(base string) bool {
	return base == "application/json" || base == "text/json" || strings.HasSuffix(base, "+json") && strings.Contains(base, "/")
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
