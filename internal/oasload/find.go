package oasload

import (
	"errors"
	"maps"
	"net/url"
	"strings"
)

// Verdict is what the lookups of a request found (spec 010, Finding the
// operation).
type Verdict int

// The verdicts of Find. Each but Pass refuses the request.
const (
	Pass           Verdict = iota
	NotFound               // no path matches: 404
	MethodMissing          // the path lacks the method: 405
	PathCase               // rules.pathCase: 404
	DotSegment             // a segment . or ..: 404
	EncodedSlash           // the path as sent leads elsewhere: 404
	PathSemicolon          // the path cut at each ; leads elsewhere: 404
	PathOrder              // backends rank the paths otherwise: 404
	ComplexSegment         // ASP.NET Core reads a segment to another operation: 404
	RouteWork              // the lookups need too much work: 400
	Failed                 // a route did not match its own path: a failure of the router
)

// Found is the operation of a request: its route and method, and the
// values of its variables, decoded. Routes of one path under several base
// paths lead to one operation. Others are the values as other readings of
// the path give them, where they differ: the lazy reading of a segment
// with several variables, ASP.NET Core's reading, and the path cut at each
// ;. Rivals are the routes that led a refusal elsewhere, for the messages
// of the load: of a PathOrder the rival of Entry, or with Entry nil the
// routes that rank alike.
type Found struct {
	Verdict Verdict
	Entry   *RouteEntry
	Method  string // of the operation: GET for a HEAD without one of its own
	Rivals  []*RouteEntry
	Values  map[string]string
	Others  []map[string]string
}

// Find gives the operation of a request, as the backend reads its path
// (spec 010, Finding the operation). decoded is the path decoded, sent the
// path as the client sent it, without the query. The path as sent must
// lead to the same operation, and so must the path folded by case unless
// allowPathCase, the path that ASP.NET Core reads, and the path cut at
// each ;. m counts the work of all lookups.
func Find(r Routers, method, decoded, sent string, allowPathCase bool, m *Meter) Found {
	// The public listener has removed the dot segments that the client
	// wrote; one that it encoded, as %2e%2e, Tomcat removes after it decodes
	// the path, while the router reads it as a value. Tomcat also cuts the
	// path at each ; first, so /api/..;/admin reaches /admin there. Both
	// count before the lookup, whatever the path leads to.
	plain, semicolon := cutPath(sent)
	if dotSegment(decoded) || semicolon && dotSegment(plain) {
		return Found{Verdict: DotSegment}
	}
	path := RoutePath(decoded)
	f := lookup(r.Main, method, path, m)
	if f.Verdict != Pass {
		return f
	}
	e := f.Entry
	if raw := CanonicalPath(sent); raw != path {
		g := lookup(r.Main, method, raw, m)
		switch {
		case g.Verdict == RouteWork || g.Verdict == PathOrder:
			return g
		case g.Verdict != Pass || g.Entry.Key != e.Key:
			return Found{Verdict: EncodedSlash, Rivals: []*RouteEntry{g.Entry}}
		}
	}
	vars, lazy, asp, aspnet, err := e.Bind(path, m)
	if err != nil {
		return failed(err)
	}
	// ASP.NET Core routes without regard to case, reads a complex segment
	// from the right and chooses among the paths with the method. A path
	// that it leads to another operation is not found: pathCase, or
	// complexSegment where it does not match the route of the path at all.
	// Under rules.pathCase allow, only the second counts.
	if !allowPathCase || !aspnet {
		router, p := r.Folded, RoutePath(FoldCase(decoded))
		if allowPathCase {
			router, p = r.Main, path
		}
		best, err := router.Rank(p, method, m, true)
		if err != nil {
			return Found{Verdict: RouteWork}
		}
		var own bool
		var another *RouteEntry
		for _, b := range best {
			if b.fold == e.fold {
				own = true
			} else if another == nil {
				another = b
			}
		}
		if another != nil && !own {
			v := PathCase
			if !aspnet {
				v = ComplexSegment
			}
			return Found{Verdict: v, Rivals: []*RouteEntry{another}}
		}
	}
	f.Values = pathValues(vars)
	for _, vs := range []map[string]string{lazy, asp} {
		if vs != nil {
			f.Others = append(f.Others, pathValues(vs))
		}
	}
	// Tomcat and Spring drop the text from a ; to the end of each segment
	// before they map a request and bind its values. The path without it
	// must not lead to another operation; a path that leads to none keeps
	// its operation, so that a value with a ; still works. If it leads to
	// the same one, its values are checked too, read greedily and lazily.
	if semicolon {
		cut := RoutePath(plain)
		g := lookup(r.Main, method, cut, m)
		switch {
		case g.Verdict == RouteWork || g.Verdict == PathOrder:
			return g
		case g.Verdict == Pass && g.Entry.Key != e.Key:
			return Found{Verdict: PathSemicolon, Rivals: []*RouteEntry{g.Entry}}
		case g.Verdict == Pass:
			vars, lazy, _, _, err := e.Bind(cut, m)
			if err != nil {
				return failed(err)
			}
			for _, vs := range []map[string]string{vars, lazy} {
				if vs == nil {
					continue
				}
				if values := pathValues(vs); !maps.Equal(values, f.Values) {
					f.Others = append(f.Others, values)
				}
			}
		}
	}
	return f
}

// lookup finds the route of a path in the form of the routes and its
// operation. A HEAD request without an operation of its own is checked as
// GET.
func lookup(r *Router, method, path string, m *Meter) Found {
	e, others, err := r.Lookup(path, method, m)
	switch {
	case errors.Is(err, ErrRouteWork):
		return Found{Verdict: RouteWork}
	case errors.Is(err, ErrPathOrder):
		return Found{Verdict: PathOrder, Entry: e, Rivals: others}
	case e == nil:
		return Found{Verdict: NotFound}
	}
	op := method
	if e.Item.GetOperation(op) == nil && method == "HEAD" {
		op = "GET"
	}
	if e.Item.GetOperation(op) == nil {
		return Found{Verdict: MethodMissing, Entry: e}
	}
	return Found{Verdict: Pass, Entry: e, Method: op}
}

// failed is the verdict of a Bind that failed: the meter ran out, or the
// route did not match its own path, which is a failure of the router.
func failed(err error) Found {
	if errors.Is(err, ErrRouteWork) {
		return Found{Verdict: RouteWork}
	}
	return Found{Verdict: Failed}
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

// pathValues decodes the values of the path. Bind gives them in the form
// of the routes and in whole units, so every escape in them is valid.
func pathValues(vars map[string]string) map[string]string {
	values := make(map[string]string, len(vars))
	for name, raw := range vars {
		value, err := url.PathUnescape(raw)
		if err != nil {
			value = raw
		}
		values[name] = value
	}
	return values
}
