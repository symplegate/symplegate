package oas

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// rewrite changes the document as the checks need it, before the router and
// the bodies are built; it never changes afterwards.
//   - security is removed: the authentication policies check it, and the
//     library would read the body once more for it;
//   - format: regex is cleared, which 3.1 would check and 3.0 does not;
//   - servers become the paths that a request has (spec 010, Finding the
//     operation).
func (r *reader) rewrite(doc *openapi3.T) []Finding {
	doc.Security = nil
	for _, o := range operations(doc) {
		o.op.Security = nil
		for _, cb := range o.op.Callbacks {
			noSecurity(cb, map[*openapi3.PathItem]bool{})
		}
	}
	for _, s := range r.schemas {
		if s.Format == "regex" {
			s.Format = ""
		}
	}

	var out []Finding
	servers, problems := r.serverPaths(doc.Servers)
	doc.Servers = servers
	out = append(out, problems...)
	paths := doc.Paths.Map()
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if item := paths[p]; item != nil && len(item.Servers) > 0 {
			servers, problems := r.serverPaths(item.Servers)
			item.Servers = servers
			out = append(out, problems...)
		}
	}
	return out
}

// parameterSchemas prepares the schemas of parameters for the library's
// decoder and check. It runs after the bodies are compiled, because a body
// may share these schemas and reads them as the document writes them.
//   - In 3.1, type: [X, "null"] becomes type: X with nullable: true, as 3.0
//     writes it: the decoder knows an array or an object only by a type of
//     its own, so both versions check alike (spec 010, nullable).
//   - A nullable schema whose enum lacks null is no longer nullable: the
//     library lets null pass before it looks at the enum, which still
//     applies. In 3.1, a schema without a type whose enum holds null is
//     nullable, as the 3.0 schema with nullable: true is.
//   - The mapping of a discriminator gets the name of each branch that is a
//     component and that no value of the mapping takes: the library chooses
//     a branch by the mapping only, and without one checks them all, as the
//     body check does not (spec 010, discriminator). A value that names a
//     component outside the branches gets its schema, which the loader
//     leaves out, so that a parameter chooses it as a body does.
//   - Every schema but a boolean one gets AllowEmptyValue, so that
//     Schema.IsEmpty answers false at its first test (spec 010, Memory).
//     The library asks it of each schema that it checks on each value, and
//     it walked every schema below one without a keyword of its own: each
//     level of a chain of allOf walked the levels below it, and schemas
//     without a type that name each other in their properties made the
//     walk grow with the factorial of their number. No check of a value
//     reads AllowEmptyValue of a schema. The library then checks a schema
//     that asserts nothing below it as any other: not: {} refuses every
//     value, as in a body, where IsEmpty let it pass.
func parameterSchemas(doc *openapi3.T) {
	is31 := doc.IsOpenAPI31OrLater()
	seen := map[*openapi3.Schema]bool{}
	for _, p := range parameters(operations(doc)) {
		roots := checkedSchemas(p.p)
		for _, root := range roots {
			eachSchema(root, seen, func(s *openapi3.Schema) {
				if s.Always == nil {
					s.AllowEmptyValue = true
				}
				if t := soleType(s); is31 && t != "" && s.Type.IncludesNull() {
					s.Type, s.Nullable = &openapi3.Types{t}, true
				}
				if len(s.Enum) > 0 {
					allowsNull := s.Nullable || is31 && s.Type == nil
					s.Nullable = allowsNull && slices.Contains(s.Enum, nil)
				}
				if d := s.Discriminator; d != nil && d.PropertyName != "" {
					branches := slices.Concat(s.OneOf, s.AnyOf)
					for value, m := range d.Mapping {
						if m.Value != nil || branchIndex(branches, (*openapi3.SchemaRef)(&m)) >= 0 {
							continue
						}
						if _, target := localComponent(doc, m.Ref); target != nil {
							d.Mapping[value] = openapi3.MappingRef{Ref: m.Ref, Value: target}
						}
					}
					for _, b := range branches {
						name := ""
						if b != nil {
							name = componentName(b.Ref)
						}
						if _, taken := d.Mapping[name]; name == "" || taken {
							continue
						}
						if d.Mapping == nil {
							d.Mapping = map[string]openapi3.MappingRef{}
						}
						d.Mapping[name] = openapi3.MappingRef{Ref: b.Ref, Value: b.Value}
					}
				}
			})
		}
	}
}

// soleType gives the one type of a schema besides null, or "" if it has
// none or more.
func soleType(s *openapi3.Schema) string {
	if s.Type == nil {
		return ""
	}
	sole := ""
	for _, t := range s.Type.Slice() {
		switch {
		case t == openapi3.TypeNull:
		case sole != "":
			return ""
		default:
			sole = t
		}
	}
	return sole
}

func noSecurity(cb *openapi3.CallbackRef, seen map[*openapi3.PathItem]bool) {
	if cb == nil || cb.Value == nil {
		return
	}
	for _, item := range cb.Value.Map() {
		if item == nil || seen[item] {
			continue
		}
		seen[item] = true
		for _, op := range item.Operations() {
			op.Security = nil
			for _, next := range op.Callbacks {
				noSecurity(next, seen)
			}
		}
	}
}

// maxServerPaths bounds the base paths of a list of servers: those of the
// document, or those of a path. Each is a route for every path that the
// list applies to, so a path has at most this many routes.
const maxServerPaths = 256

var variableRE = regexp.MustCompile(`\{([^{}]*)\}`)

// serverPaths replaces servers by the paths of their URLs: scheme and host
// are ignored, because the gateway has chosen the API by its host. A
// variable takes each value of its enum, or else its default; a variable in
// the host takes its default only. A relative URL counts from /, a trailing
// slash is dropped, and each path comes once. More than maxServerPaths
// paths in all are a finding at the server that passes the limit.
func (r *reader) serverPaths(servers openapi3.Servers) (openapi3.Servers, []Finding) {
	var out openapi3.Servers
	var findings []Finding
	seen := map[string]bool{}
	tooMany := func(s *openapi3.Server) {
		findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "url"), fmt.Sprintf(
			"The servers give more than %d base paths with the values of their variables, and each is a route for every path: give fewer servers or values.", maxServerPaths)))
	}
	for _, s := range servers {
		if s == nil {
			continue
		}
		urls, err := expand(s)
		if err != nil {
			tooMany(s)
			return out, findings
		}
		for _, raw := range urls {
			p, err := serverPath(raw)
			if err != nil {
				findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(s.Origin, "url"), fmt.Sprintf(
					"The server %s is not a valid URL.", quote(raw))))
				continue
			}
			if seen[p] {
				continue
			}
			if len(out) == maxServerPaths {
				tooMany(s)
				return out, findings
			}
			seen[p] = true
			out = append(out, &openapi3.Server{URL: p})
		}
	}
	return out, findings
}

// extraRoutes estimates the memory of the routes beyond one per path: a
// path has a route for each base path of its servers, or else of the
// document's.
func extraRoutes(doc *openapi3.T) int64 {
	var n int64
	for p, item := range doc.Paths.Map() {
		extra := 0
		switch {
		case item == nil:
		case len(item.Servers) > 0:
			extra = len(item.Servers) - 1
		case len(doc.Servers) > 0:
			extra = len(doc.Servers) - 1
		}
		n += int64(extra) * (bytesPerRoute + bytesPerVariable*int64(len(variableRE.FindAllStringIndex(p, -1))))
	}
	return n
}

var errTooManyPaths = errors.New("too many server paths")

// authorityRE finds the // before the host of a URL, after its scheme if it
// has one.
var authorityRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*:)?//`)

// expand gives the URLs of a server with every value of the variables in its
// path, and the default of the others. A variable that the URL names twice
// has the same value at both places.
func expand(s *openapi3.Server) ([]string, error) {
	// The host ends at the first / after the // that starts it.
	host := 0
	if m := authorityRE.FindStringIndex(s.URL); m != nil {
		host = m[1] + strings.IndexByte(s.URL[m[1]:]+"/", '/')
	}
	var names []string
	values := map[string][]string{}
	for _, m := range variableRE.FindAllStringSubmatchIndex(s.URL, -1) {
		name := s.URL[m[2]:m[3]]
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		v := s.Variables[name]
		switch {
		case v == nil:
			values[name] = []string{""}
		case len(v.Enum) > 0 && m[0] >= host:
			values[name] = v.Enum // the host comes first, so the path wins
		default:
			values[name] = []string{v.Default}
		}
	}
	choices := []map[string]string{{}}
	for _, name := range names {
		if len(choices)*len(values[name]) > maxServerPaths {
			return nil, errTooManyPaths
		}
		next := make([]map[string]string, 0, len(choices)*len(values[name]))
		for _, c := range choices {
			for _, v := range values[name] {
				d := maps.Clone(c)
				d[name] = v
				next = append(next, d)
			}
		}
		choices = next
	}
	urls := make([]string, 0, len(choices))
	for _, c := range choices {
		urls = append(urls, variableRE.ReplaceAllStringFunc(s.URL, func(m string) string {
			return c[m[1:len(m)-1]]
		}))
	}
	return urls, nil
}

// serverPath gives the path of a server URL in the form of the routes.
func serverPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	p := (&url.URL{Path: "/"}).ResolveReference(u).EscapedPath()
	p = strings.TrimSuffix(canonicalPath(p), "/")
	if p == "" {
		p = "/"
	}
	return p, nil
}

// The routes hold their paths in one form: every byte outside the
// characters that a path may hold unescaped (RFC 3986, section 3.3, and
// [ ], which Go leaves alone too) is %XX with upper-case digits, every other
// byte is itself. Unlike url.URL.EscapedPath, the form of one byte does not
// depend on the others, so a route, a base path and a request agree. The
// check looks a request up with this form set as the RawPath of its URL.

// routePath writes a decoded path in the form of the routes: the operation
// of the decoded path (spec 010, Finding the operation).
func routePath(decoded string) string {
	var sb strings.Builder
	for i := 0; i < len(decoded); i++ {
		writePathByte(&sb, decoded[i])
	}
	return sb.String()
}

// canonicalPath writes an escaped path in the form of the routes: an escape
// %XX becomes its byte, except %2F, which stays a slash inside a segment.
// It gives the operation of the path as sent, and the routes of the paths
// of the document and of the servers, whether they are written encoded or
// not.
func canonicalPath(escaped string) string {
	var sb strings.Builder
	for i := 0; i < len(escaped); i++ {
		c := escaped[i]
		if c == '%' && i+2 < len(escaped) && hexByte(escaped[i+1]) && hexByte(escaped[i+2]) {
			c = unhex(escaped[i+1])<<4 | unhex(escaped[i+2])
			i += 2
			if c == '/' {
				sb.WriteString("%2F")
				continue
			}
		}
		writePathByte(&sb, c)
	}
	return sb.String()
}

func writePathByte(sb *strings.Builder, c byte) {
	const hex = "0123456789ABCDEF"
	if pathByte(c) {
		sb.WriteByte(c)
		return
	}
	sb.WriteByte('%')
	sb.WriteByte(hex[c>>4])
	sb.WriteByte(hex[c&15])
}

func hexByte(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

func pathByte(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("-._~!$&'()*+,;=:@/[]", c) >= 0
}

// routeKey writes a path of the document in the form of the routes: its
// template variables stay, the text between them is written canonically. A
// path that the document writes encoded, such as /r%C3%A4ume, and one it
// writes plainly, /räume, give the same route.
func routeKey(key string) string {
	var sb strings.Builder
	last := 0
	for _, m := range variableRE.FindAllStringIndex(key, -1) {
		sb.WriteString(canonicalPath(key[last:m[0]]))
		sb.WriteString(key[m[0]:m[1]])
		last = m[1]
	}
	sb.WriteString(canonicalPath(key[last:]))
	return sb.String()
}

// routePaths gives the paths of the document by their route, and the path
// as the document writes it where the two differ.
func (r *reader) routePaths(doc *openapi3.T) (map[string]*openapi3.PathItem, map[string]string, []Finding) {
	routes := map[string]*openapi3.PathItem{}
	names := map[string]string{}
	same := map[string]string{} // the first path of each route, its variables unnamed
	var findings []Finding
	paths := doc.Paths.Map()
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		item := paths[p]
		if item == nil {
			continue
		}
		key := routeKey(p)
		unnamed := variableRE.ReplaceAllString(key, "{}")
		if first, taken := same[unnamed]; taken {
			findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(item.Origin, ""), fmt.Sprintf(
				"The paths %s and %s are the same path of a URL.", quote(first), quote(p))))
			continue
		}
		same[unnamed] = p
		routes[key] = item
		if key != p {
			names[key] = p
		}
	}
	return routes, names, findings
}

// newChecker builds the router for a base path. It reads a copy of the
// document whose paths are in the form of the routes; with a base path, the
// copy has it as its only server and no servers of paths. The paths and
// operations are those of the document, so a route leads to them.
func (d *Document) newChecker(basePath string) (*Checker, error) {
	cp := *d.doc
	if basePath != "" {
		u, err := url.Parse(basePath)
		if err != nil || !strings.HasPrefix(basePath, "/") || strings.HasPrefix(basePath, "//") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("oas: the base path %s is no path", quote(basePath))
		}
		p, err := serverPath(basePath)
		if err != nil {
			return nil, err
		}
		cp.Servers = openapi3.Servers{{URL: p}}
	}
	paths := openapi3.NewPaths()
	for key, item := range d.routes {
		if basePath != "" {
			copied := *item
			copied.Servers = nil
			item = &copied
		}
		paths.Set(key, item)
	}
	cp.Paths = paths
	router, err := gorillamux.NewRouterWithLiteralPrefixPriority(&cp)
	if err != nil {
		return nil, err
	}
	folded, foldOf, err := foldedRouter(&cp)
	if err != nil {
		return nil, err
	}
	return &Checker{doc: &cp, router: router, folded: folded, foldOf: foldOf, bodies: d.bodies, patterns: d.patterns, names: d.names}, nil
}

// foldedRouter builds a router of the routes with their text folded by
// case, for the second lookup of a path (spec 010, Finding the operation).
// Routes that fold to the same, their variables unnamed, become one; of
// each method the route first in order wins. foldOf gives the folded route
// of each route, its variables unnamed.
func foldedRouter(cp *openapi3.T) (routers.Router, map[string]string, error) {
	fp := *cp
	fp.Servers = foldServers(cp.Servers)
	paths := openapi3.NewPaths()
	foldOf := map[string]string{}
	keyOf := map[string]string{} // the folded route that holds each unnamed one
	for _, key := range slices.Sorted(maps.Keys(cp.Paths.Map())) {
		item := cp.Paths.Value(key)
		folded := foldKey(key)
		unnamed := variableRE.ReplaceAllString(folded, "{}")
		foldOf[key] = unnamed
		if have, ok := keyOf[unnamed]; ok {
			merged := *paths.Value(have)
			for method, op := range item.Operations() {
				if merged.GetOperation(method) == nil {
					merged.SetOperation(method, op)
				}
			}
			paths.Set(have, &merged)
			continue
		}
		keyOf[unnamed] = folded
		copied := *item
		copied.Servers = foldServers(item.Servers)
		paths.Set(folded, &copied)
	}
	fp.Paths = paths
	router, err := gorillamux.NewRouterWithLiteralPrefixPriority(&fp)
	return router, foldOf, err
}

// foldKey folds the text of a route between its variables by case, as
// foldPath folds a request.
func foldKey(key string) string {
	var sb strings.Builder
	last := 0
	for _, m := range variableRE.FindAllStringIndex(key, -1) {
		sb.WriteString(foldPath(key[last:m[0]]))
		sb.WriteString(key[m[0]:m[1]])
		last = m[1]
	}
	sb.WriteString(foldPath(key[last:]))
	return sb.String()
}

// foldPath folds a path in the form of the routes by case and writes it in
// that form again. An encoded slash becomes a slash, as in a decoded path.
func foldPath(route string) string {
	decoded, err := url.PathUnescape(route)
	if err != nil {
		return route // the form of the routes has valid escapes only
	}
	return routePath(foldCase(decoded))
}

// foldServers gives the servers with their paths folded by case.
func foldServers(servers openapi3.Servers) openapi3.Servers {
	if len(servers) == 0 {
		return nil
	}
	out := make(openapi3.Servers, len(servers))
	for i, s := range servers {
		cp := *s
		cp.URL = foldPath(s.URL)
		out[i] = &cp
	}
	return out
}

// foldedRoutes is the estimate of the folded router: a route per path and
// server, as the router of the document's own servers holds.
func foldedRoutes(doc *openapi3.T) int64 {
	var n int64
	for p := range doc.Paths.Map() {
		n += bytesPerRoute + bytesPerVariable*int64(len(variableRE.FindAllStringIndex(p, -1)))
	}
	return n + extraRoutes(doc)
}
