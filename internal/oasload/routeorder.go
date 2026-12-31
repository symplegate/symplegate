package oasload

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// The order of the paths at the load (spec 010, Finding the operation;
// DOCUMENT_UNSUPPORTED): the load looks up one request for each operation
// under each base path, and refuses an operation that no request reaches.

// maxOrderSteps bounds the work of the checks of the order: the units of
// the lookups of the requests that the load builds, and of the searches
// for the routes that meet across base paths.
const maxOrderSteps = 4_000_000

// maxRouteWork is the bound of the lookups of one request (spec 010,
// Memory, Finding the operation).
const maxRouteWork = 1 << 20

// MaxRouteWork gives the bound of the lookups of one request.
func MaxRouteWork() int64 { return maxRouteWork }

// basePair is two base paths of which the first is a segment prefix of the
// second.
type basePair struct {
	pc, qc *class
	pb, qb int
}

// prefixPairs gives the pairs of base paths of which one is a segment
// prefix of the other, also once folded by case: the routes of other base
// paths never meet, because a base path is fixed text.
func prefixPairs(classes []*class, folded bool) []basePair {
	type at struct {
		c *class
		b int
	}
	byPath := map[string][]at{}
	var all []string
	for _, c := range classes {
		for b, base := range c.bases {
			p := base
			if folded {
				p = foldPath(base)
			}
			if _, ok := byPath[p]; !ok {
				all = append(all, p)
			}
			byPath[p] = append(byPath[p], at{c, b})
		}
	}
	slices.Sort(all)
	var out []basePair
	for _, p := range all {
		here := byPath[p]
		// Distinct base paths that fold to the same.
		for i := range here {
			for j := i + 1; j < len(here); j++ {
				out = append(out, basePair{here[i].c, here[j].c, here[i].b, here[j].b})
			}
		}
		for prefix := range segmentPrefixes(p) {
			for _, x := range byPath[prefix] {
				for _, y := range here {
					out = append(out, basePair{x.c, y.c, x.b, y.b})
				}
			}
		}
	}
	return out
}

// segmentPrefixes gives the proper segment prefixes of a base path: "" and
// each path that ends before one of its slashes.
func segmentPrefixes(p string) func(func(string) bool) {
	return func(yield func(string) bool) {
		if p == "" {
			return
		}
		for i := 0; i < len(p); i++ {
			if p[i] == '/' && !yield(p[:i]) {
				return
			}
		}
	}
}

// ---- the routers of a document ----

// plan holds the classes of the base paths of a document and the trees of
// their paths.
type plan struct {
	classes []*class
	keys    []*Router // of each class
}

func newPlan(doc *openapi3.T, routes map[string]*openapi3.PathItem, base *openapi3.Server) *plan {
	p := &plan{classes: classesOf(routes, basesOf(doc, routes, base))}
	for _, c := range p.classes {
		p.keys = append(p.keys, keyRouter(c, false))
	}
	return p
}

// NewRouters builds the routers of the paths of a document under the base
// paths of their servers, or under base alone. routes are the paths in the
// form of the routes (Document.Routes).
func NewRouters(doc *openapi3.T, routes map[string]*openapi3.PathItem, base *openapi3.Server) Routers {
	classes := classesOf(routes, basesOf(doc, routes, base))
	return Routers{Main: fullRouter(classes, false, nil), Folded: fullRouter(classes, true, nil)}
}

// ---- the check of the order ----

// witnessUnits are the values that a witness tries for its variables, in
// this order.
var witnessUnits = func() []string {
	var out []string
	for _, c := range "0123456789abcdefghijklmnopqrstuvwxyz_~-" {
		out = append(out, string(c))
	}
	for b := range 0x20 {
		out = append(out, fmt.Sprintf("%%%02X", b))
	}
	return out
}()

// addUnits adds the units of a text in the form of the routes to a set, and
// those of the text folded by case.
func addUnits(held map[string]bool, text string) {
	add := func(t string) {
		for i := 0; i < len(t); {
			n := 1
			if t[i] == '%' && i+2 < len(t) {
				n = 3
			}
			held[t[i:i+n]] = true
			i += n
		}
	}
	add(text)
	add(foldPath(text))
}

// fixedTexts gives the fixed text of the paths and base paths of a
// document, segment by segment.
func fixedTexts(classes []*class) []string {
	var out []string
	for _, c := range classes {
		out = append(out, c.bases...)
		for _, p := range c.paths {
			for _, s := range p.segs {
				switch s.kind {
				case kindLiteral:
					out = append(out, s.text)
				case kindComplex:
					out = append(out, s.pat.lits...)
				}
			}
		}
	}
	return out
}

// witnessUnit gives the value of every variable of the requests that the
// load builds: the first unit of witnessUnits that no fixed text of the
// paths and base paths holds, also once folded by case. Fixed text then
// never meets the value, so each route that matches the request of an
// operation matches every request for it (spec 010, DOCUMENT_UNSUPPORTED).
// If every unit is held, it gives "" and each variable takes the unit that
// the fewest segments hold.
func witnessUnit(texts []string) (unit string, held map[string]int) {
	seen := map[string]bool{}
	for _, t := range texts {
		addUnits(seen, t)
	}
	for _, u := range witnessUnits {
		if !seen[u] && !seen[foldPath(u)] {
			return u, nil
		}
	}
	held = map[string]int{}
	for _, t := range texts {
		one := map[string]bool{}
		addUnits(one, t)
		for u := range one {
			held[u]++
		}
	}
	return "", held
}

// Witness gives the request that the load looks up for each route of a
// router (witness), for tests.
func (r *Router) Witness() func(e *RouteEntry) (decoded, sent string) {
	unit, held := witnessUnit(fixedTexts(r.classes))
	return func(e *RouteEntry) (string, string) { return witness(e, unit, held) }
}

// witness builds the request of a route: its base path and path with each
// variable as unit, decoded, and as sent, with each ; written %3B, so that
// the cut at a ; does not apply.
func witness(e *RouteEntry, unit string, held map[string]int) (decoded, sent string) {
	if unit == "" {
		best := -1
		for _, u := range witnessUnits {
			if best < 0 || held[u] < best {
				unit, best = u, held[u]
			}
		}
	}
	var sb strings.Builder
	for i := range e.nsegs() {
		seg := e.seg(i)
		sb.WriteByte('/')
		switch seg.kind {
		case kindLiteral:
			sb.WriteString(seg.text)
		default:
			sb.WriteString(strings.Join(seg.pat.lits, unit))
			if seg.kind == kindLone {
				sb.WriteString(unit)
			}
		}
	}
	sent = strings.ReplaceAll(sb.String(), ";", "%3B")
	d, err := url.PathUnescape(sent)
	if err != nil {
		d = sent
	}
	return d, sent
}

// overlapMessage is the finding of a document whose paths overlap in too
// many ways to check.
const overlapMessage = "The paths of the document overlap so much that the load would need more than 4 million steps to look up a request for each operation: give fewer paths that one request can match."

// orderCheck looks up the request of each route and reports the
// operations that no request reaches.
type orderCheck struct {
	r     *reader
	m     *Meter
	unit  string
	held  map[string]int
	names map[string]string
}

// miss is an operation that the request of a route does not reach: its
// method, the route, the request as sent, with its base path, and what the
// lookups found.
type miss struct {
	method string
	e      *RouteEntry
	sent   string
	f      Found
}

// look looks up the request of a route for each of its methods and gives
// those that it does not reach. prefix is the base path in front of a route
// of the tree of the paths of a class. ok is false once the steps run out.
func (o *orderCheck) look(rs Routers, e *RouteEntry, prefix string) (misses []miss, ok bool) {
	decoded, sent := witness(e, o.unit, o.held)
	for _, method := range slices.Sorted(maps.Keys(e.Item.Operations())) {
		lm := &Meter{Left: maxRouteWork}
		f := Find(rs, method, decoded, sent, false, lm)
		if !o.m.take(maxRouteWork - lm.Left) {
			return nil, false
		}
		if f.Verdict != Pass || f.Entry.Key != e.Key {
			misses = append(misses, miss{method, e, prefix + sent, f})
		}
	}
	return misses, true
}

func (o *orderCheck) name(key string) string {
	if n, ok := o.names[key]; ok {
		return n
	}
	return key
}

// message tells why the request of an operation does not reach it, and how
// to write the path instead.
func (o *orderCheck) message(x miss, where string) string {
	const hint = "give the path fixed text that the other cannot match, or give the paths other servers"
	e, f, sent := x.e, x.f, Quote(x.sent)
	// The route that the message names: another than e.
	var other *RouteEntry
	for _, r := range append(f.Rivals, f.Entry) {
		if r != nil && r.Key != e.Key {
			other = r
			break
		}
	}
	path := "another path"
	if other != nil {
		path = "the path " + Quote(o.name(other.Key))
	}
	start := fmt.Sprintf("No request reaches %s %s%s", x.method, Quote(o.name(e.Key)), where)
	switch f.Verdict {
	case PathOrder:
		switch {
		case other != nil && unnamedRoute(other) == unnamedRoute(e):
			return fmt.Sprintf("The paths %s and %s give the same route %s under their servers, so no request reaches either there: give them other servers or other paths.",
				Quote(o.name(e.Key)), Quote(o.name(other.Key)), Quote(unnamedRoute(e)))
		case f.Entry == nil:
			return fmt.Sprintf("%s: each request for it, such as %s, also matches %s, which ranks alike, and neither path has more fixed text without more variables, so Spring, Jakarta REST and ASP.NET Core may choose either: %s.",
				start, sent, path, hint)
		case f.Entry.Key != e.Key:
			return fmt.Sprintf("%s: each request for it, such as %s, leads to %s: %s.", start, sent, path, hint)
		}
		return fmt.Sprintf("%s: each request for it, such as %s, also matches %s, which Spring, Jakarta REST or find-my-way may run instead, so the check refuses it: %s.",
			start, sent, path, hint)
	case PathCase:
		return fmt.Sprintf("%s: each request for it, such as %s, leads to %s once folded by case: %s.", start, sent, path, hint)
	case ComplexSegment:
		return fmt.Sprintf("%s: ASP.NET Core leads each request for it, such as %s, to %s: %s.", start, sent, path, hint)
	case Pass, MethodMissing:
		return fmt.Sprintf("%s: each request for it, such as %s, leads to %s: %s.", start, sent, path, hint)
	case RouteWork:
		return fmt.Sprintf("%s: the lookup of a request for it, such as %s, needs more work than the check allows: give fewer paths that one request can match.", start, sent)
	}
	return fmt.Sprintf("%s: the check finds no operation for the request %s: %s.", start, sent, hint)
}

// unnamedRoute gives the base path and the path of a route, its variables
// unnamed.
func unnamedRoute(e *RouteEntry) string {
	return VariableRE.ReplaceAllString(e.Route(), "{}")
}

// at is a route of a class: its base path and its path.
type at struct {
	c      *class
	b, idx int
}

// meeting gives the routes under two base paths that can meet, where one
// base path is a segment prefix of another, and the base paths that their
// lookups need. With a unit that no fixed text holds, a route under the
// shorter base path meets the request of a route under the longer only
// where it matches that request, and the request of a route under the
// shorter reaches a route under the longer only where that route starts
// with the segments that the longer adds: a variable of the request takes
// the unit, which no base path holds (assessed). Without such a unit, every
// route of base paths that meet, also once folded by case, counts.
func (o *orderCheck) meeting(p *plan) (meets map[at]bool, bases map[string]bool, ok bool) {
	meets, bases = map[at]bool{}, map[string]bool{}
	mark := func(x at, partner string) {
		meets[x] = true
		bases[x.c.bases[x.b]] = true
		bases[partner] = true
	}
	index := map[*class]int{}
	for i, c := range p.classes {
		index[c] = i
	}
	if o.unit == "" {
		for _, pair := range slices.Concat(prefixPairs(p.classes, false), prefixPairs(p.classes, true)) {
			for idx := range pair.pc.keys {
				mark(at{pair.pc, pair.pb, idx}, pair.qc.bases[pair.qb])
			}
			for idx := range pair.qc.keys {
				mark(at{pair.qc, pair.qb, idx}, pair.pc.bases[pair.pb])
			}
		}
		return meets, bases, true
	}
	segsOf := func(e *RouteEntry) []string {
		decoded, _ := witness(e, o.unit, o.held)
		return strings.Split(RoutePath(decoded)[1:], "/")
	}
	for _, pair := range prefixPairs(p.classes, false) {
		short, long := pair.pc.bases[pair.pb], pair.qc.bases[pair.qb]
		var extra []string
		for _, s := range parseRoute(long)[len(parseRoute(short)):] {
			extra = append(extra, s.text)
		}
		pk, qk := p.keys[index[pair.pc]], p.keys[index[pair.qc]]
		// The routes under the shorter that the requests under the longer
		// reach: those below the places that the added segments reach.
		from, err := matchAll([]place{{pk.root, false}}, extra, o.m)
		if err != nil {
			return nil, nil, false
		}
		if len(from) > 0 {
			for _, e := range qk.entries {
				ends, err := matchAll(from, segsOf(e), o.m)
				if err != nil {
					return nil, nil, false
				}
				for _, f := range ends {
					for _, r := range f.n.routes {
						mark(at{pair.pc, pair.pb, r.idx}, long)
						mark(at{pair.qc, pair.qb, e.idx}, short)
					}
				}
			}
		}
		// The routes under the shorter that start with the added segments:
		// their requests under the longer.
		for _, e := range pk.entries {
			if !o.m.take(1) {
				return nil, nil, false
			}
			segs := segsOf(e)
			if len(segs) < len(extra) || !slices.Equal(segs[:len(extra)], extra) {
				continue
			}
			ends, err := matchAll([]place{{qk.root, false}}, segs[len(extra):], o.m)
			if err != nil {
				return nil, nil, false
			}
			for _, f := range ends {
				for _, r := range f.n.routes {
					mark(at{pair.pc, pair.pb, e.idx}, long)
					mark(at{pair.qc, pair.qb, r.idx}, short)
				}
			}
		}
	}
	return meets, bases, true
}

// routeOrder refuses an operation that no request reaches (spec 010,
// DOCUMENT_UNSUPPORTED): it looks up one request for each operation under
// each base path of its servers, and, where paths have servers of their
// own, under one base path, as a configured basePath gives them. The
// requests are looked up once for each class of base paths, on the tree of
// its paths alone; only the routes that meet a route under another base
// path are looked up again, in a router of their base paths.
func (r *reader) routeOrder(doc *openapi3.T, routes map[string]*openapi3.PathItem, names map[string]string) (findings []Finding, size int64) {
	if len(routes) == 0 {
		return nil, 0
	}
	o := &orderCheck{r: r, m: &Meter{Left: maxOrderSteps}, names: names}
	over := func() ([]Finding, int64) {
		return append(findings, r.finding(CodeDocumentUnsupported, nil, overlapMessage)), size
	}
	p := newPlan(doc, routes, nil)
	size = p.bytes()
	o.unit, o.held = witnessUnit(fixedTexts(p.classes))

	// The requests of each class on the tree of its paths.
	misses := make([][][]miss, len(p.classes))
	for i, c := range p.classes {
		rs := Routers{Main: p.keys[i], Folded: keyRouter(c, true)}
		misses[i] = make([][]miss, len(c.keys))
		for _, e := range rs.Main.entries {
			ms, ok := o.look(rs, e, "")
			if !ok {
				return over()
			}
			misses[i][e.idx] = ms
		}
	}
	// The routes that meet a route under another base path, in a router of
	// their base paths.
	meets, bases, ok := o.meeting(p)
	if !ok {
		return over()
	}
	met := map[at][]miss{}
	if len(meets) > 0 {
		rs := Routers{Main: fullRouter(p.classes, false, bases), Folded: fullRouter(p.classes, true, bases)}
		for _, e := range rs.Main.entries {
			x := at{e.cls, e.base, e.idx}
			if !meets[x] {
				continue
			}
			ms, ok := o.look(rs, e, "")
			if !ok {
				return over()
			}
			met[x] = ms
		}
	}
	// An operation that no request under any of its base paths reaches.
	reached := map[string]bool{}
	first := map[string]miss{}
	note := func(e *RouteEntry, ms []miss, prefix string) {
		for method := range e.Item.Operations() {
			i := slices.IndexFunc(ms, func(x miss) bool { return x.method == method })
			k := e.Key + " " + method
			if i < 0 {
				reached[k] = true
			} else if _, ok := first[k]; !ok {
				x := ms[i]
				x.sent = prefix + x.sent
				first[k] = x
			}
		}
	}
	for i, c := range p.classes {
		for idx, e := range p.keys[i].entries {
			// The misses of the class hold for each base path whose route
			// meets none under another.
			used := false
			for b := range c.bases {
				if ms, ok := met[at{c, b, idx}]; ok {
					note(e, ms, "")
				} else if !used {
					note(e, misses[i][idx], c.bases[b])
					used = true
				}
				if used && len(met) == 0 {
					break
				}
			}
		}
	}
	reported := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		for _, method := range slices.Sorted(maps.Keys(routes[key].Operations())) {
			x, missed := first[key+" "+method]
			if reached[key+" "+method] || !missed {
				continue
			}
			reported[key] = true
			findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(x.e.Item.Origin, ""), o.message(x, "")))
			break
		}
	}
	// A configured basePath puts every path under it alone.
	if len(p.classes) > 1 {
		one := newPlan(doc, routes, &openapi3.Server{URL: "/"})
		rs := Routers{Main: one.keys[0], Folded: keyRouter(one.classes[0], true)}
		for _, e := range rs.Main.entries {
			if reported[e.Key] {
				continue
			}
			ms, ok := o.look(rs, e, "")
			if !ok {
				return over()
			}
			if len(ms) > 0 {
				findings = append(findings, r.finding(CodeDocumentUnsupported, locationOf(e.Item.Origin, ""),
					o.message(ms[0], " under one base path, as a configured basePath gives the paths")))
			}
		}
	}
	slices.SortStableFunc(findings, func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.File, b.File), a.Line-b.Line)
	})
	return findings, size
}

// The terms of the memory of the routers of a document, the router of the
// paths and the router in another case together, fitted to the heap that
// NewRouters held for eight shapes of paths, 100 and 1,000 paths, and none,
// 4 and 64 servers: the estimate came within 0.82 to 1.14 times the measure
// (tested, 2026-12-31). Each base path holds a route for each path and a
// copy of the tree of the paths; the segments of the paths are shared.
const (
	bytesPerRouteEntry = 700
	bytesPerNode       = 50
	bytesPerMap        = 500 // a node with fixed text after it
	bytesPerSegment    = 350
)

// bytes estimates the memory of the routers that NewRouters builds for the
// base paths of the plan.
func (p *plan) bytes() int64 {
	var n int64
	for i, c := range p.classes {
		k := p.keys[i]
		bases := int64(len(c.bases))
		n += bases*(int64(len(c.keys))*bytesPerRouteEntry+int64(k.Nodes)*bytesPerNode+int64(k.Maps)*bytesPerMap) +
			int64(k.Segments)*bytesPerSegment
	}
	return n
}

// adjacentVariables gives the first two template variables of a path with
// no text between them, "" if there are none (spec 010,
// DOCUMENT_UNSUPPORTED).
func adjacentVariables(p string) (string, string) {
	ms := VariableRE.FindAllStringIndex(p, -1)
	for i := 1; i < len(ms); i++ {
		if ms[i-1][1] == ms[i][0] {
			return p[ms[i-1][0]:ms[i-1][1]], p[ms[i][0]:ms[i][1]]
		}
	}
	return "", ""
}
