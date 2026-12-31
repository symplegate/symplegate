package oasload

import (
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
)

// The router of the validator (spec 010, Finding the operation). A route is
// a base path and a path of the document, both in the form of the routes,
// split into segments at each / outside a template variable. A segment is
// fixed text, fixed text with variables (complex), or a variable alone. A
// variable takes one or more whole units of the form of the routes, a byte
// or an escape %XX, never a /. Of the routes that match a request, those
// whose kinds rank first, segment by segment from the left, win: fixed text
// before complex before a lone variable. The names of variables never
// count. A lookup then looks at every route that matches the request for
// one that Spring, Jakarta REST or find-my-way could run instead.
//
// The routes of one base path are fixed text in front of the paths, so the
// order among them is the order of the paths alone. A class is the base
// paths that hold the same paths; the load checks the order once per
// class, and only base paths of which one is a segment prefix of another
// meet.

// The kinds of a segment, from the most specific.
const (
	kindLiteral = iota
	kindComplex
	kindLone
)

// RouteEntry is one route: a path of the document under one base path.
type RouteEntry struct {
	Key    string             // the path in the form of the routes, the key of Routes
	Item   *openapi3.PathItem // of the document
	Server *openapi3.Server   // whose URL is the base path; nil for none

	fold               string    // Key folded by case, its variables unnamed
	pre, segs          []segment // of the base path and of the path, shared by the routes
	vars, chars, bytes int
	cls                *class
	base, idx          int // of the base path in cls, -1 for none, and of the path
}

// Route gives the base path, without the slash at its end, and the path, as
// the router reads them: folded by case in a folded router.
func (e *RouteEntry) Route() string {
	var sb strings.Builder
	for i := range e.nsegs() {
		sb.WriteByte('/')
		sb.WriteString(e.seg(i).raw)
	}
	return sb.String()
}

func (e *RouteEntry) nsegs() int { return len(e.pre) + len(e.segs) }

func (e *RouteEntry) seg(i int) *segment {
	if i < len(e.pre) {
		return &e.pre[i]
	}
	return &e.segs[i-len(e.pre)]
}

type segment struct {
	kind  int
	raw   string // as the route writes it
	text  string // fixed text; for a complex segment its text with the variables unnamed
	pat   pattern
	names []string
}

// pattern is a complex segment: lits holds the fixed text before, between
// and after its variables, one more than it has variables. Only the first
// and the last may be empty. flits holds them folded by case as ASP.NET
// Core compares them (foldUnits); cased is whether a text of lits holds a
// letter that has another case.
type pattern struct {
	lits, flits []string
	cased       bool
	min         int // bytes that a match needs at least
}

type node struct {
	literal map[string]*node
	maxLit  int
	complex []*complexEdge // sorted by text
	lone    *node
	routes  []*RouteEntry
}

type complexEdge struct {
	pat  pattern
	text string
	next *node
}

// class is the base paths that hold the same paths of the document.
type class struct {
	bases   []string           // in the form of the routes, "" for /
	servers []*openapi3.Server // of each base path, nil for none
	keys    []string           // sorted
	folds   []string           // of each path: folded by case, its variables unnamed
	items   []*openapi3.PathItem
	paths   []parsed // of each path
}

// Router finds the route of a path in the form of the routes.
type Router struct {
	root    *node
	entries []*RouteEntry
	classes []*class
	folded  bool
	// Nodes, Maps (the nodes with fixed text after them) and Segments
	// measure the router, for the estimate of its memory.
	Nodes, Maps, Segments int
}

// Meter counts the work of the lookups of one request, or of the checks of
// a load.
type Meter struct{ Left int64 }

// ErrRouteWork is a lookup that the meter ended.
var ErrRouteWork = errors.New("oasload: the lookup of the path did too much work")

// ErrPathOrder is a path that backends could lead to another operation
// than the order of the router: several routes rank alike and none has more
// fixed text without more variables than the others, or Spring, Jakarta
// REST or find-my-way could run another route with the method.
var ErrPathOrder = errors.New("oasload: backends rank the paths of this request otherwise")

// The units of the work of a lookup (spec 010, Memory): a segment that a
// path splits into, a place in the tree where a lookup tries a segment, a
// route that the search for rivals compares, and a segment it compares,
// count one unit each, a complex segment one for each 16 bytes it reads,
// and a lookup or comparison of fixed text one for each 256 bytes.
const (
	routeBytesPerUnit = 16
	routeHashPerUnit  = 256
)

func (m *Meter) take(n int64) bool {
	if m == nil {
		return true
	}
	m.Left -= n
	return m.Left >= 0
}

func (m *Meter) bytes(n, per int) bool { return m.take(int64(1 + n/per)) }

// splitRoute splits a route into its segments, with a / inside a variable
// left alone.
func splitRoute(p string) []string {
	var out []string
	start, depth := 1, 0
	for i := 1; i < len(p); i++ {
		switch p[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
		case '/':
			if depth == 0 {
				out = append(out, p[start:i])
				start = i + 1
			}
		}
	}
	return append(out, p[start:])
}

// parseSegment reads one segment of a route. The form of the routes writes
// a brace outside a variable encoded, so each brace opens or closes one.
func parseSegment(s string) segment {
	var lits, names []string
	var lit strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '{' {
			if end := strings.IndexByte(s[i:], '}'); end > 0 {
				lits = append(lits, lit.String())
				lit.Reset()
				names = append(names, s[i+1:i+end])
				i += end + 1
				continue
			}
		}
		lit.WriteByte(s[i])
		i++
	}
	lits = append(lits, lit.String())
	switch {
	case len(names) == 0:
		return segment{kind: kindLiteral, raw: s, text: s}
	case len(names) == 1 && lits[0] == "" && lits[1] == "":
		return segment{kind: kindLone, raw: s, text: "{}", names: names}
	}
	p := pattern{lits: lits, min: len(names)}
	for _, l := range lits {
		p.min += len(l)
		p.flits = append(p.flits, foldUnits(l))
		p.cased = p.cased || cased(l)
	}
	return segment{kind: kindComplex, raw: s, text: strings.Join(lits, "{}"), pat: p, names: names}
}

// parseRoute reads the segments of a route, nil for "", the base path /.
func parseRoute(p string) []segment {
	if p == "" {
		return nil
	}
	raw := splitRoute(p)
	segs := make([]segment, len(raw))
	for i, s := range raw {
		segs[i] = parseSegment(s)
	}
	return segs
}

// parsed is a route read once for every router that holds it: the
// segments and the counts of a path or a base path.
type parsed struct {
	segs               []segment
	vars, chars, bytes int
}

func parse(p string) parsed {
	x := parsed{segs: parseRoute(p)}
	x.vars, x.chars, x.bytes = counts(x.segs)
	return x
}

// newEntry makes a route of a base path and a path, as the router reads
// them, of the path key of the document.
func newEntry(base, path parsed, key, fold string, item *openapi3.PathItem, server *openapi3.Server) *RouteEntry {
	return &RouteEntry{Key: key, Item: item, Server: server, fold: fold, pre: base.segs, segs: path.segs,
		vars: base.vars + path.vars, chars: base.chars + path.chars, bytes: base.bytes + path.bytes}
}

// counts gives the variables of a route and its fixed text, in decoded
// characters and in bytes of the form of the routes, the slashes included.
func counts(segs []segment) (vars, chars, bytes int) {
	var lit strings.Builder
	for _, s := range segs {
		lit.WriteByte('/')
		switch s.kind {
		case kindLiteral:
			lit.WriteString(s.text)
		case kindComplex:
			for _, l := range s.pat.lits {
				lit.WriteString(l)
			}
		}
		vars += len(s.names)
	}
	raw := lit.String()
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		decoded = raw
	}
	return vars, utf8.RuneCountInString(decoded), len(raw)
}

// before reports whether Spring and Jakarta REST both rank p before q: p
// has no more variables and more fixed text, counted in characters and in
// bytes (spec 010, Finding the operation).
func before(p, q *RouteEntry) bool {
	return p.vars <= q.vars && p.chars > q.chars && p.bytes > q.bytes
}

// springFirst reports whether Spring ranks p before q: p has fewer
// variables, or as many and more fixed text (documented,
// PathPattern.SPECIFICITY_COMPARATOR).
func springFirst(p, q *RouteEntry) bool {
	return p.vars < q.vars || p.vars == q.vars && p.chars > q.chars && p.bytes > q.bytes
}

// insert adds a route to the tree below r.root.
func (r *Router) insert(e *RouteEntry) {
	n := r.root
	for i := range e.nsegs() {
		seg := e.seg(i)
		r.Segments++
		switch seg.kind {
		case kindLiteral:
			if n.literal == nil {
				n.literal = map[string]*node{}
				r.Maps++
			}
			c := n.literal[seg.text]
			if c == nil {
				c = &node{}
				r.Nodes++
				n.literal[seg.text] = c
				n.maxLit = max(n.maxLit, len(seg.text))
			}
			n = c
		case kindLone:
			if n.lone == nil {
				n.lone = &node{}
				r.Nodes++
			}
			n = n.lone
		case kindComplex:
			j, found := slices.BinarySearchFunc(n.complex, seg.text, func(c *complexEdge, t string) int { return strings.Compare(c.text, t) })
			if !found {
				n.complex = slices.Insert(n.complex, j, &complexEdge{pat: seg.pat, text: seg.text, next: &node{}})
				r.Nodes++
			}
			n = n.complex[j].next
		}
	}
	n.routes = append(n.routes, e)
	r.entries = append(r.entries, e)
}

// ---- the routes of a document ----

// Routers are the router of the paths of a document and the router of the
// paths folded by case, which the check of a request reads (spec 010,
// Finding the operation).
type Routers struct {
	Main, Folded *Router
}

// basesOf gives the base path of each path: the paths of its servers, or of
// the document's, or / without servers; with base, that alone.
func basesOf(doc *openapi3.T, routes map[string]*openapi3.PathItem, base *openapi3.Server) map[string][]*openapi3.Server {
	out := map[string][]*openapi3.Server{}
	for key, item := range routes {
		servers := item.Servers
		if len(servers) == 0 {
			servers = doc.Servers
		}
		if base != nil {
			servers = openapi3.Servers{base}
		}
		if len(servers) == 0 {
			out[key] = []*openapi3.Server{nil}
			continue
		}
		out[key] = servers
	}
	return out
}

// basePath gives the prefix of the routes of a server: its URL without the
// slash at its end, "" for none.
func basePath(s *openapi3.Server) string {
	if s == nil {
		return ""
	}
	return strings.TrimSuffix(s.URL, "/")
}

// classesOf groups the base paths by the paths they hold, in a fixed order.
func classesOf(routes map[string]*openapi3.PathItem, bases map[string][]*openapi3.Server) []*class {
	keysOf := map[string][]string{}
	serverOf := map[string]*openapi3.Server{}
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		for _, s := range bases[key] {
			b := basePath(s)
			if _, ok := serverOf[b]; !ok {
				serverOf[b] = s
			}
			keysOf[b] = append(keysOf[b], key)
		}
	}
	byKeys := map[string]*class{}
	var out []*class
	for _, b := range slices.Sorted(maps.Keys(keysOf)) {
		id := strings.Join(keysOf[b], "\x00")
		c := byKeys[id]
		if c == nil {
			c = &class{keys: keysOf[b]}
			for _, k := range c.keys {
				c.items = append(c.items, routes[k])
				c.folds = append(c.folds, unnamedFold(k))
				c.paths = append(c.paths, parse(k))
			}
			byKeys[id] = c
			out = append(out, c)
		}
		c.bases = append(c.bases, b)
		c.servers = append(c.servers, serverOf[b])
	}
	return out
}

// keyRouter builds the tree of the paths of a class, under no base path.
// Folded, the paths are folded by case.
func keyRouter(c *class, folded bool) *Router {
	r := &Router{root: &node{}, Nodes: 1, folded: folded, classes: []*class{c}}
	for i, k := range c.keys {
		path := c.paths[i]
		if folded {
			path = parse(foldKey(k))
		}
		e := newEntry(parsed{}, path, k, c.folds[i], c.items[i], nil)
		e.cls, e.base, e.idx = c, -1, i
		r.insert(e)
	}
	return r
}

// fullRouter builds the tree of the routes of the classes under their base
// paths, of those in only if it is not nil. Folded, the base paths and the
// paths are folded by case.
func fullRouter(classes []*class, folded bool, only map[string]bool) *Router {
	r := &Router{root: &node{}, Nodes: 1, folded: folded, classes: classes}
	for _, c := range classes {
		var paths []parsed
		if folded {
			paths = make([]parsed, len(c.keys))
			for i, k := range c.keys {
				paths[i] = parse(foldKey(k))
			}
		}
		for b, base := range c.bases {
			if only != nil && !only[base] {
				continue
			}
			prefix := parse(base)
			if folded {
				prefix = parse(foldPath(base))
			}
			for i, k := range c.keys {
				path := c.paths[i]
				if folded {
					path = paths[i]
				}
				e := newEntry(prefix, path, k, c.folds[i], c.items[i], c.servers[b])
				e.cls, e.base, e.idx = c, b, i
				r.insert(e)
			}
		}
	}
	return r
}

// ---- the lookup ----

// Lookup gives the route of a path in the form of the routes, nil if none
// matches: of the routes of the best rank, the one with no more variables
// and more fixed text than each other. The caller checks the method; a
// route without it is returned as it is. Routes of the best rank that none
// wins over are ErrPathOrder, with e nil and others those routes; so is
// another route with the method that a backend could run instead (rival),
// with e the route and others that one.
func (r *Router) Lookup(path, method string, m *Meter) (e *RouteEntry, others []*RouteEntry, err error) {
	segs, err := splitPath(path, m)
	if err != nil || segs == nil {
		return nil, nil, err
	}
	best, err := r.search([]*node{r.root}, segs, 0, m, "", false)
	if err != nil || len(best) == 0 {
		return nil, nil, err
	}
	// Each comparison of two routes of the best rank counts a unit.
	var p *RouteEntry
	for _, e := range best {
		wins := true
		for _, f := range best {
			if !m.take(1) {
				return nil, nil, ErrRouteWork
			}
			if f != e && !before(e, f) {
				wins = false
				break
			}
		}
		if wins {
			p = e
			break
		}
	}
	if p == nil {
		return nil, best, ErrPathOrder
	}
	if !HasMethod(p.Item, method) {
		return p, nil, nil
	}
	q, err := r.rival(segs, p, method, m)
	switch {
	case err != nil:
		return nil, nil, err
	case q != nil:
		return p, []*RouteEntry{q}, ErrPathOrder
	}
	return p, nil, nil
}

// rival gives another route than p with the method that matches the
// segments and that a backend could run instead of p, nil if there is none
// (spec 010, Finding the operation). It looks at every route that matches:
// Spring or Jakarta REST may run it unless both rank p first (before), and
// find-my-way where it ranks it first (fmFirst). Spring and find-my-way
// also let a variable of a complex segment take nothing; Jakarta REST and
// ASP.NET Core do not, so a route that matches only so is a rival unless
// Spring ranks p first and find-my-way does not rank it first.
func (r *Router) rival(segs []string, p *RouteEntry, method string, m *Meter) (*RouteEntry, error) {
	ends, err := matchAll([]place{{r.root, false}}, segs, m)
	if err != nil {
		return nil, err
	}
	for _, f := range ends {
		for _, q := range f.n.routes {
			if !m.take(1) {
				return nil, ErrRouteWork
			}
			if q == p || q.Key == p.Key || !HasMethod(q.Item, method) {
				continue
			}
			first, err := fmFirst(q, p, m)
			if err != nil {
				return nil, err
			}
			if first || f.empty && !springFirst(p, q) || !f.empty && !before(p, q) {
				return q, nil
			}
		}
	}
	return nil, nil
}

// fmFirst reports whether find-my-way runs q before p, two routes that
// match one path. It walks the path from the left and tries fixed text
// before a variable, so at the first segment where the two differ, the one
// whose fixed text goes on longer before its first variable comes first
// (documented, find-my-way, Match order). Each segment that it compares
// counts a unit, and one more for each 256 bytes of its text.
func fmFirst(q, p *RouteEntry, m *Meter) (bool, error) {
	for i := range q.nsegs() {
		a, b := q.seg(i), p.seg(i)
		if !m.bytes(len(a.text), routeHashPerUnit) {
			return false, ErrRouteWork
		}
		if a.kind == b.kind && a.text == b.text {
			continue
		}
		return len(lead(a)) > len(lead(b)), nil
	}
	return false, nil
}

// lead gives the fixed text of a segment before its first variable.
func lead(s *segment) string {
	switch s.kind {
	case kindLiteral:
		return s.text
	case kindComplex:
		return s.pat.lits[0]
	}
	return ""
}

// HasMethod reports whether a path has an operation for a method, HEAD
// through GET.
func HasMethod(item *openapi3.PathItem, method string) bool {
	return item.GetOperation(method) != nil || method == "HEAD" && item.GetOperation("GET") != nil
}

// Rank gives the routes of the best rank among those with the method that
// match a path in the form of the routes, ranked by their segments alone:
// none, one, or several that rank alike. With aspnet, a complex segment
// matches only as ASP.NET Core reads it. So ASP.NET Core chooses, among the
// routes with the method (documented, ASP.NET Core routing, Route template
// precedence); the folded router answers with it.
func (r *Router) Rank(path, method string, m *Meter, aspnet bool) ([]*RouteEntry, error) {
	segs, err := splitPath(path, m)
	if err != nil || segs == nil {
		return nil, err
	}
	return r.search([]*node{r.root}, segs, 0, m, method, aspnet)
}

// splitPath splits a path in the form of the routes into its segments; the
// split counts one unit and one for each slash.
func splitPath(path string, m *Meter) ([]string, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, nil
	}
	if !m.take(int64(1 + strings.Count(path, "/"))) {
		return nil, ErrRouteWork
	}
	return strings.Split(path[1:], "/"), nil
}

// search walks the tree with the nodes that the segments before i reach,
// fixed text first, then complex segments, then lone variables, and gives
// the routes with the method, any for "", at the end of the first walk that
// reaches any. Each node is in at most one frontier of a lookup, so a
// lookup visits each node once.
func (r *Router) search(frontier []*node, segs []string, i int, m *Meter, method string, aspnet bool) ([]*RouteEntry, error) {
	if !m.take(int64(len(frontier))) {
		return nil, ErrRouteWork
	}
	if i == len(segs) {
		var out []*RouteEntry
		for _, n := range frontier {
			for _, e := range n.routes {
				if method == "" || HasMethod(e.Item, method) {
					out = append(out, e)
				}
			}
		}
		return out, nil
	}
	s := segs[i]
	var next []*node
	for _, n := range frontier {
		if n.literal != nil && len(s) <= n.maxLit {
			if !m.bytes(len(s), routeHashPerUnit) {
				return nil, ErrRouteWork
			}
			if c := n.literal[s]; c != nil {
				next = append(next, c)
			}
		}
	}
	if len(next) > 0 {
		if out, err := r.search(next, segs, i+1, m, method, aspnet); len(out) > 0 || err != nil {
			return out, err
		}
	}
	next = nil
	for _, n := range frontier {
		for _, c := range n.complex {
			// ASP.NET Core matches fixed text without regard to case, so
			// where it has a letter, its reading decides alone.
			cuts, ok, err := c.pat.greedy(s, m)
			if err == nil && aspnet && (ok || c.pat.cased && !r.folded) {
				_, ok, err = c.pat.aspnet(s, cuts, r.folded, m)
			}
			if err != nil {
				return nil, err
			}
			if ok {
				next = append(next, c.next)
			}
		}
	}
	if len(next) > 0 {
		if out, err := r.search(next, segs, i+1, m, method, aspnet); len(out) > 0 || err != nil {
			return out, err
		}
	}
	if s == "" {
		return nil, nil
	}
	next = nil
	for _, n := range frontier {
		if n.lone != nil {
			next = append(next, n.lone)
		}
	}
	if len(next) > 0 {
		return r.search(next, segs, i+1, m, method, aspnet)
	}
	return nil, nil
}

// place is a node that a path reaches, and whether a variable of a complex
// segment took nothing on the way, as Spring and find-my-way allow.
type place struct {
	n     *node
	empty bool
}

// matchAll gives the places that the segments reach from the frontier,
// along every route that matches them, also where a variable of a complex
// segment takes nothing. Each place where it tries a segment counts a
// unit, and so does each place it reaches.
func matchAll(frontier []place, segs []string, m *Meter) ([]place, error) {
	for _, s := range segs {
		if !m.take(int64(len(frontier))) {
			return nil, ErrRouteWork
		}
		var next []place
		for _, f := range frontier {
			n := f.n
			if n.literal != nil && len(s) <= n.maxLit {
				if !m.bytes(len(s), routeHashPerUnit) {
					return nil, ErrRouteWork
				}
				if c := n.literal[s]; c != nil {
					next = append(next, place{c, f.empty})
				}
			}
			for _, c := range n.complex {
				ok, err := c.pat.fits(s, m)
				if err == nil && ok {
					var full bool
					_, full, err = c.pat.greedy(s, m)
					if err == nil {
						next = append(next, place{c.next, f.empty || !full})
					}
				}
				if err != nil {
					return nil, err
				}
			}
			if n.lone != nil && s != "" {
				next = append(next, place{n.lone, f.empty})
			}
		}
		if len(next) == 0 {
			return nil, nil
		}
		frontier = next
	}
	if !m.take(int64(len(frontier))) {
		return nil, ErrRouteWork
	}
	return frontier, nil
}

// ---- complex segments ----

// inEscape reports whether position i of a segment in the form of the
// routes lies inside an escape. The form writes % only at the start of one.
func inEscape(s string, i int) bool {
	return i >= 1 && s[i-1] == '%' || i >= 2 && s[i-2] == '%'
}

// greedy gives the start of each fixed text after the first: each variable
// takes as much as it can while the rest still matches, as a greedy regular
// expression does. That puts each fixed text at its rightmost place, so it
// scans from the right and takes the rightmost occurrence of each that
// leaves the next variable a unit and starts outside an escape.
func (p *pattern) greedy(s string, m *Meter) (cuts []int, ok bool, err error) {
	if len(s) < p.min {
		return nil, false, nil
	}
	k := len(p.lits) - 1
	first, last := p.lits[0], p.lits[k]
	if !m.bytes(len(first)+len(last), routeBytesPerUnit) {
		return nil, false, ErrRouteWork
	}
	if !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return nil, false, nil
	}
	end := len(s) - len(last)
	if inEscape(s, end) {
		return nil, false, nil
	}
	cuts = make([]int, k+1)
	cuts[k] = end
	for j := k - 1; j >= 1; j-- {
		lit := p.lits[j]
		limit := end - 1
		for {
			if limit < len(first)+1+len(lit) {
				return nil, false, nil
			}
			q := strings.LastIndex(s[:limit], lit)
			read := limit
			if q >= 0 {
				read = limit - q
			}
			if !m.bytes(read, routeBytesPerUnit) {
				return nil, false, ErrRouteWork
			}
			if q < 0 || q < len(first)+1 {
				return nil, false, nil
			}
			if !inEscape(s, q) {
				end = q
				cuts[j] = q
				break
			}
			limit = q + len(lit) - 1
		}
	}
	if end <= len(first) {
		return nil, false, nil
	}
	return cuts, true, nil
}

// lazy gives the starts of a match in which each variable takes as little
// as it can, as Jakarta REST's ([^/]+?) does: each fixed text at its
// leftmost place. It reads a segment that greedy matched.
func (p *pattern) lazy(s string, m *Meter) (cuts []int, ok bool, err error) {
	k := len(p.lits) - 1
	end := len(s) - len(p.lits[k])
	cuts = make([]int, k+1)
	cuts[k] = end
	start := len(p.lits[0])
	for j := 1; j < k; j++ {
		lit := p.lits[j]
		from := start + 1
		for {
			if from+len(lit) > end-1 {
				return nil, false, nil
			}
			q := strings.Index(s[from:end-1], lit)
			read := end - 1 - from
			if q >= 0 {
				read = q + len(lit)
			}
			if !m.bytes(read, routeBytesPerUnit) {
				return nil, false, ErrRouteWork
			}
			if q < 0 {
				return nil, false, nil
			}
			if !inEscape(s, from+q) {
				cuts[j] = from + q
				start = from + q + len(lit)
				break
			}
			from += q + 1
		}
	}
	return cuts, start < end, nil
}

// fits reports whether a segment matches a complex segment where each
// variable may take nothing, as Spring and find-my-way read it: each fixed
// text at its leftmost place.
func (p *pattern) fits(s string, m *Meter) (bool, error) {
	k := len(p.lits) - 1
	first, last := p.lits[0], p.lits[k]
	if !m.bytes(len(first)+len(last), routeBytesPerUnit) {
		return false, ErrRouteWork
	}
	if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return false, nil
	}
	end := len(s) - len(last)
	if inEscape(s, end) {
		return false, nil
	}
	start := len(first)
	for j := 1; j < k; j++ {
		lit := p.lits[j]
		from := start
		for {
			if from+len(lit) > end {
				return false, nil
			}
			q := strings.Index(s[from:end], lit)
			read := end - from
			if q >= 0 {
				read = q + len(lit)
			}
			if !m.bytes(read, routeBytesPerUnit) {
				return false, ErrRouteWork
			}
			if q < 0 {
				return false, nil
			}
			if !inEscape(s, from+q) {
				start = from + q + len(lit)
				break
			}
			from += q + 1
		}
	}
	return start <= end, nil
}

// aspnet gives the starts of the fixed texts as ASP.NET Core reads a
// complex segment that the greedy reading matched with cuts, and ok false
// if ASP.NET Core does not match it (documented, ASP.NET Core routing,
// Complex segments; RoutePatternMatcher.MatchComplexSegmentCore). It
// compares the fixed text without regard to case and puts each at its
// rightmost place from the right, as greedy does on the segment and the
// texts folded by case, and it fails a segment whose leading text comes
// again in its first value. folded is a segment of the folded router,
// whose texts are folded already.
func (p *pattern) aspnet(s string, cuts []int, folded bool, m *Meter) ([]int, bool, error) {
	lits := p.lits
	if p.cased && !folded {
		if !m.bytes(len(s), routeBytesPerUnit) {
			return nil, false, ErrRouteWork
		}
		s, lits = foldUnits(s), p.flits
		fp := pattern{lits: lits, min: p.min}
		var ok bool
		var err error
		if cuts, ok, err = fp.greedy(s, m); err != nil || !ok {
			return nil, false, err
		}
	}
	first := lits[0]
	if first == "" {
		return cuts, true, nil
	}
	limit := cuts[1] - 1
	for limit > len(first) {
		q := strings.LastIndex(s[:limit], first)
		read := limit
		if q >= 0 {
			read = limit - q
		}
		if !m.bytes(read, routeBytesPerUnit) {
			return nil, false, ErrRouteWork
		}
		if q <= 0 {
			return cuts, true, nil
		}
		if !inEscape(s, q) {
			return nil, false, nil
		}
		limit = q + len(first) - 1
	}
	return cuts, true, nil
}

// foldUnits folds a text in the form of the routes by case where that
// keeps its length, so that each position stays the same: each ASCII
// letter, and each other character whose folded form (FoldRune) has as
// many bytes. ASP.NET Core compares fixed text so, by upper case; a
// character whose folded form is longer or shorter, such as U+212A, keeps
// its case (assessed).
func foldUnits(s string) string {
	const hex = "0123456789ABCDEF"
	b := []byte(s)
	for i := 0; i < len(b); {
		if b[i] != '%' {
			if 'a' <= b[i] && b[i] <= 'z' {
				b[i] -= 'a' - 'A'
			}
			i++
			continue
		}
		var raw []byte
		for j := i; len(raw) < utf8.UTFMax && j+2 < len(b) && b[j] == '%'; j += 3 {
			raw = append(raw, Unhex(b[j+1])<<4|Unhex(b[j+2]))
		}
		r, n := utf8.DecodeRune(raw)
		if r == utf8.RuneError && n <= 1 {
			i += 3
			continue
		}
		if f := FoldRune(r); f != r && utf8.RuneLen(f) == n {
			var enc [utf8.UTFMax]byte
			utf8.EncodeRune(enc[:], f)
			for k := range n {
				b[i+3*k+1], b[i+3*k+2] = hex[enc[k]>>4], hex[enc[k]&15]
			}
		}
		i += 3 * n
	}
	return string(b)
}

// cased reports whether a text in the form of the routes holds a letter
// that has another case.
func cased(s string) bool {
	d, err := url.PathUnescape(s)
	if err != nil {
		return true
	}
	for _, r := range d {
		if unicode.SimpleFold(r) != r {
			return true
		}
	}
	return false
}

// Bind gives the values of the variables of a route that matches path, in
// the form of the routes, as the greedy reading binds them; lazy, the
// values of the lazy reading where they differ, else nil; and asp, those
// that ASP.NET Core binds where they differ, else nil. aspnet is false if
// ASP.NET Core would not match a segment of the route.
func (e *RouteEntry) Bind(path string, m *Meter) (values, lazy, asp map[string]string, aspnet bool, err error) {
	segs, err := splitPath(path, m)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if len(segs) != e.nsegs() {
		return nil, nil, nil, false, errNoMatch
	}
	values = map[string]string{}
	aspnet = true
	for i, s := range segs {
		seg := e.seg(i)
		switch seg.kind {
		case kindLone:
			values[seg.names[0]] = s
		case kindComplex:
			cuts, ok, err := seg.pat.greedy(s, m)
			if err != nil {
				return nil, nil, nil, false, err
			}
			if !ok {
				return nil, nil, nil, false, errNoMatch
			}
			put(values, seg, s, cuts)
			if len(seg.names) > 1 {
				lc, ok, err := seg.pat.lazy(s, m)
				if err != nil {
					return nil, nil, nil, false, err
				}
				if ok && !slices.Equal(lc, cuts) {
					if lazy == nil {
						lazy = map[string]string{}
					}
					put(lazy, seg, s, lc)
				}
			}
			ac, ok, err := seg.pat.aspnet(s, cuts, false, m)
			if err != nil {
				return nil, nil, nil, false, err
			}
			aspnet = aspnet && ok
			if ok && !slices.Equal(ac, cuts) {
				if asp == nil {
					asp = map[string]string{}
				}
				put(asp, seg, s, ac)
			}
		}
	}
	if !aspnet {
		asp = nil
	}
	for _, other := range []map[string]string{lazy, asp} {
		if other == nil {
			continue
		}
		for k, v := range values {
			if _, ok := other[k]; !ok {
				other[k] = v
			}
		}
	}
	return values, lazy, asp, aspnet, nil
}

var errNoMatch = errors.New("oasload: a route does not match the path it was found for")

func put(values map[string]string, seg *segment, s string, cuts []int) {
	start := len(seg.pat.lits[0])
	for j, name := range seg.names {
		values[name] = s[start:cuts[j+1]]
		start = cuts[j+1] + len(seg.pat.lits[j+1])
	}
}

// Kinds gives the kinds of the segments of a route, for tests: 0 fixed
// text, 1 complex, 2 a lone variable.
func (e *RouteEntry) Kinds() []int {
	out := make([]int, e.nsegs())
	for i := range out {
		out[i] = e.seg(i).kind
	}
	return out
}

// Entries gives the routes of a router.
func (r *Router) Entries() []*RouteEntry { return r.entries }

// ---- folding ----

// foldKey folds the text of a path between its variables by case, as a
// request is folded.
func foldKey(key string) string {
	var sb strings.Builder
	last := 0
	for _, m := range VariableRE.FindAllStringIndex(key, -1) {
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
	return RoutePath(FoldCase(decoded))
}

// unnamedFold gives a path folded by case with its variables unnamed: two
// paths that differ only in case count as one in the folded lookup.
func unnamedFold(key string) string {
	return VariableRE.ReplaceAllString(foldKey(key), "{}")
}

// RoutePath writes a decoded path in the form of the routes: the operation
// of the decoded path (spec 010, Finding the operation).
func RoutePath(decoded string) string {
	var sb strings.Builder
	for i := 0; i < len(decoded); i++ {
		WritePathByte(&sb, decoded[i])
	}
	return sb.String()
}
