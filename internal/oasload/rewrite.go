package oasload

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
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

// VariableRE finds a template variable of a path, {name}, with its name.
var VariableRE = regexp.MustCompile(`\{([^{}]*)\}`)

// serverPaths replaces servers by the paths of their URLs: scheme and host
// are ignored, because the gateway has chosen the API by its host. A
// variable takes each value of its enum, or else its default; a variable in
// the host takes its default only. A relative URL counts from /, the
// slashes at its end are dropped, and each path comes once. More than
// maxServerPaths paths in all are a finding at the server that passes the
// limit.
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
			p, err := ServerPath(raw)
			if err != nil {
				findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(s.Origin, "url"), fmt.Sprintf(
					"The server %s is not a valid URL.", Quote(raw))))
				continue
			}
			if run := braceRun(p); run != "" {
				findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "url"), fmt.Sprintf(
					"The server %s holds %d %s in a row, which the router takes for a brace: shorten the run.", Quote(raw), braceRunLength, run)))
				continue
			}
			if hostOrScheme(p) {
				findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "url"), fmt.Sprintf(
					"The server %s gives the base path %s, which the router reads as a host or a scheme: remove the empty segment or the ://.", Quote(raw), Quote(p))))
				continue
			}
			if why := unreachable(p); why != "" {
				findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(s.Origin, "url"), fmt.Sprintf(
					"The server %s gives the base path %s, which holds %s.", Quote(raw), Quote(p), why)))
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
		n += int64(extra) * (bytesPerRoute + bytesPerVariable*routeVariables(p))
	}
	return n
}

// braceRunLength is the length of the runs of hyphens and underscores that
// the router of kin-openapi puts in place of the braces of a server URL
// while it parses the URL (gorillamux, bEncode). It reads such a run in a
// base path as a brace, and a brace that does not pair with another fails
// its build (spec 010, DOCUMENT_UNSUPPORTED).
const braceRunLength = 50

// braceRun names the characters of a run in a base path that the router
// reads as a brace, "" if there is none.
func braceRun(p string) string {
	switch {
	case strings.Contains(p, strings.Repeat("-", braceRunLength)):
		return "hyphens"
	case strings.Contains(p, strings.Repeat("_", braceRunLength)):
		return "underscores"
	}
	return ""
}

// hostOrScheme reports whether the router reads a part of a base path as a
// host or a scheme. gorillamux parses each base path again as a URL, so the
// text after a leading // becomes a host, and the text before :// a
// scheme, which no request has. Its build fails on a host that is no valid
// host, and otherwise the routes of the base path match no request. The
// folded router of internal/oas decodes %2F first (spec 010,
// DOCUMENT_UNSUPPORTED).
func hostOrScheme(p string) bool {
	q := strings.ReplaceAll(p, "%2F", "/")
	return strings.HasPrefix(q, "//") || strings.Contains(q, "://")
}

// unreachable tells what keeps every request from a route or a base path
// and how to write it instead, "" if nothing does (spec 010,
// DOCUMENT_UNSUPPORTED). The check looks a request up by its decoded path,
// in which %2F is a slash, and refuses a segment . or .. there before the
// lookup (Finding the operation). p is in the form of the routes, which
// writes an encoded slash as %2F and an encoded dot as a dot. The names of
// template variables do not count, because the router matches a value
// there.
func unreachable(p string) string {
	text := VariableRE.ReplaceAllString(p, "{}")
	if strings.Contains(text, "%2F") {
		return "%2F, and the check looks up the decoded path of a request, so no request reaches it: write the path as the client sends it, decoded"
	}
	for s := range strings.SplitSeq(text, "/") {
		if s == "." || s == ".." {
			return fmt.Sprintf("the segment %s, and the check refuses such a segment in a request, so no request reaches it: write the path as the client sends it, with its dot segments resolved", Quote(s))
		}
	}
	return ""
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
	for _, m := range VariableRE.FindAllStringSubmatchIndex(s.URL, -1) {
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
		urls = append(urls, VariableRE.ReplaceAllStringFunc(s.URL, func(m string) string {
			return c[m[1:len(m)-1]]
		}))
	}
	return urls, nil
}

// ServerPath gives the path of a server URL in the form of the routes,
// without the slashes at its end: the router routes /a// as /a.
func ServerPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	p := (&url.URL{Path: "/"}).ResolveReference(u).EscapedPath()
	p = strings.TrimRight(CanonicalPath(p), "/")
	if p == "" {
		p = "/"
	}
	return p, nil
}

// CanonicalPath writes an escaped path in the form of the routes: an escape
// %XX becomes its byte, except %2F, which stays a slash inside a segment.
// It gives the operation of the path as sent, and the routes of the paths
// of the document and of the servers, whether they are written encoded or
// not.
func CanonicalPath(escaped string) string {
	var sb strings.Builder
	for i := 0; i < len(escaped); i++ {
		c := escaped[i]
		if c == '%' && i+2 < len(escaped) && HexByte(escaped[i+1]) && HexByte(escaped[i+2]) {
			c = Unhex(escaped[i+1])<<4 | Unhex(escaped[i+2])
			i += 2
			if c == '/' {
				sb.WriteString("%2F")
				continue
			}
		}
		WritePathByte(&sb, c)
	}
	return sb.String()
}

// WritePathByte writes one byte of a path in the form of the routes: as it
// is where a path may hold it, else as %XX.
func WritePathByte(sb *strings.Builder, c byte) {
	const hex = "0123456789ABCDEF"
	if pathByte(c) {
		sb.WriteByte(c)
		return
	}
	sb.WriteByte('%')
	sb.WriteByte(hex[c>>4])
	sb.WriteByte(hex[c&15])
}

// HexByte reports whether c is a hexadecimal digit.
func HexByte(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// Unhex gives the value of a hexadecimal digit.
func Unhex(c byte) byte {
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
	for _, m := range VariableRE.FindAllStringIndex(key, -1) {
		sb.WriteString(CanonicalPath(key[last:m[0]]))
		sb.WriteString(key[m[0]:m[1]])
		last = m[1]
	}
	sb.WriteString(CanonicalPath(key[last:]))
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
		if v, colon := misreadVariable(p); v != "" {
			message := "The path %s holds the template variable %s, whose name the library and the router read differently: name the parameter without a brace or a final asterisk."
			if colon {
				message = "The path %s holds the template variable %s with a colon, which the router reads as the start of a pattern: name the parameter without a colon, and give its schema a pattern instead."
			}
			findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(item.Origin, ""), fmt.Sprintf(message, Quote(p), Quote(v))))
			continue
		}
		if emptyVariable(p) {
			findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(item.Origin, ""), fmt.Sprintf(
				"The path %s holds a template variable without a name, and the router cannot build its route: name the variable.", Quote(p))))
			continue
		}
		if v := repeatedVariable(p); v != "" {
			findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(item.Origin, ""), fmt.Sprintf(
				"The path %s names the template variable %s twice, and the router keeps only its last value: give each a name of its own.", Quote(p), Quote(v))))
			continue
		}
		key := routeKey(p)
		if why := unreachable(key); why != "" {
			findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(item.Origin, ""), fmt.Sprintf(
				"The path %s holds %s.", Quote(p), why)))
			continue
		}
		unnamed := VariableRE.ReplaceAllString(key, "{}")
		if first, taken := same[unnamed]; taken {
			findings = append(findings, r.finding(CodeDocumentInvalid, locationOf(item.Origin, ""), fmt.Sprintf(
				"The paths %s and %s are the same path of a URL.", Quote(first), Quote(p))))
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

// misreadVariable gives the first template variable of a path that the
// library and the router of internal/oas read differently, "" if there is
// none (spec 010, API_DOCUMENT_INVALID). The library reads a variable from
// its brace to the next closing one and drops from its name a final
// asterisk and everything from a colon on; the router reads the innermost
// pair of braces, and gorilla/mux reads what follows a colon as a pattern.
// So the two disagree on a variable that holds a colon or a brace, or whose
// name ends in an asterisk. colon tells the first case.
func misreadVariable(p string) (variable string, colon bool) {
	start := -1
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '{':
			if start < 0 {
				start = i
				continue
			}
			end := strings.IndexByte(p[i:], '}')
			if end < 0 {
				return "", false // neither reads a variable without its end
			}
			return p[start : i+end+1], false
		case '}':
			if start < 0 {
				continue
			}
			v := p[start : i+1]
			name := v[1 : len(v)-1]
			switch {
			case strings.Contains(name, ":"):
				return v, true
			case strings.HasSuffix(name, "*"):
				return v, false
			}
			start = -1
		}
	}
	return "", false
}

// repeatedVariable gives the first template variable that a path names
// twice, "" if there is none (spec 010, API_DOCUMENT_INVALID). OpenAPI 3.2
// forbids it, and the router keeps the value of the last place only, so the
// check would leave the others out.
func repeatedVariable(p string) string {
	seen := map[string]bool{}
	for _, v := range VariableRE.FindAllString(p, -1) {
		if seen[v] {
			return v
		}
		seen[v] = true
	}
	return ""
}

// emptyVariable reports whether a path holds a template variable without a
// name, {}, on whose route the build of gorilla/mux fails (spec 010,
// API_DOCUMENT_INVALID). kin-openapi refuses it only in a path with
// operations, whose parameters it checks against the variables.
func emptyVariable(p string) bool {
	return strings.Contains(p, "{}")
}

// foldedRoutes is the estimate of the folded router: a route per path and
// server, as the router of the document's own servers holds.
func foldedRoutes(doc *openapi3.T) int64 {
	var n int64
	for p := range doc.Paths.Map() {
		n += bytesPerRoute + bytesPerVariable*routeVariables(p)
	}
	return n + extraRoutes(doc)
}

// escapeRoutes estimates the patterns of whole escapes in the first route
// of each path of the router of the document's own servers. The terms of
// estimate hold that route, but were fitted to routes without the pattern.
func escapeRoutes(doc *openapi3.T) int64 {
	var n int64
	for p, item := range doc.Paths.Map() {
		if item != nil {
			n += bytesPerVariable * escapeVariables(p)
		}
	}
	return n
}

// routeVariables counts the template variables of a path for the estimate
// of a route, those of escapeVariables twice.
func routeVariables(p string) int64 {
	return int64(len(VariableRE.FindAllStringIndex(p, -1))) + escapeVariables(p)
}

// escapeVariables counts the template variables of a path that a
// hexadecimal digit or another variable follows in the form of the routes.
// The router gives each the pattern of whole escapes, which held about 2 KB
// more per route (spec 010, Finding the operation; third_party/README.md,
// kin-openapi).
func escapeVariables(p string) int64 {
	key := routeKey(p)
	var n int64
	for _, m := range VariableRE.FindAllStringIndex(key, -1) {
		if m[1] < len(key) && (HexByte(key[m[1]]) || key[m[1]] == '{') {
			n++
		}
	}
	return n
}
