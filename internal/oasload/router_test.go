package oasload

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// routersOf builds the routers of paths with a GET each, under the servers
// given, in the form of the routes.
func routersOf(t testing.TB, servers []string, paths ...string) Routers {
	t.Helper()
	doc := &openapi3.T{Paths: openapi3.NewPaths()}
	for _, s := range servers {
		doc.Servers = append(doc.Servers, &openapi3.Server{URL: s})
	}
	routes := map[string]*openapi3.PathItem{}
	for _, p := range paths {
		method := "GET"
		if m, rest, ok := strings.Cut(p, " "); ok {
			method, p = m, rest
		}
		item := routes[p]
		if item == nil {
			item = &openapi3.PathItem{}
			routes[p] = item
		}
		item.SetOperation(method, &openapi3.Operation{})
	}
	return NewRouters(doc, routes, nil)
}

// lookupKey looks a path up and gives the path of its route, "405" for a
// path without the method, "404" for none and "order" for ErrPathOrder.
func lookupKey(r *Router, method, path string) string {
	e, _, err := r.Lookup(path, method, nil)
	switch {
	case errors.Is(err, ErrPathOrder):
		return "order"
	case err != nil:
		return err.Error()
	case e == nil:
		return "404"
	case !HasMethod(e.Item, method):
		return "405"
	}
	return e.Key
}

// The order of the paths: segment by segment, fixed text before fixed text
// with variables before a variable alone, whatever the names (spec 010,
// Finding the operation).
func TestRouteOrder(t *testing.T) {
	for _, c := range []struct {
		paths  []string
		method string
		path   string
		want   string
	}{
		// The kinds of the segments, from the left.
		{[]string{"/reports/{reportId}", "/reports/{id}.pdf"}, "GET", "/reports/7.pdf", "/reports/{id}.pdf"},
		{[]string{"/reports/{id}", "/reports/{reportId}.pdf"}, "GET", "/reports/7.pdf", "/reports/{reportId}.pdf"},
		{[]string{"/reports/{reportId}", "/reports/{id}.pdf"}, "GET", "/reports/7", "/reports/{reportId}"},
		{[]string{"/invoices/{x00}", "/invoices/{id}0"}, "GET", "/invoices/10", "/invoices/{id}0"},
		{[]string{"/invoices/latest", "/invoices/{id}"}, "GET", "/invoices/latest", "/invoices/latest"},
		{[]string{"GET /invoices/latest", "DELETE /invoices/{id}"}, "DELETE", "/invoices/latest", "405"},
		{[]string{"/{entity}/me", "/books/{id}"}, "GET", "/books/me", "/books/{id}"},
		// The path before the method.
		{[]string{"GET /x/{id}", "POST /x/{from}-{to}"}, "GET", "/x/1-2", "405"},
		{[]string{"GET /x/{id}", "POST /x/{from}-{to}"}, "POST", "/x/1-2", "/x/{from}-{to}"},
		{[]string{"GET /names/{path}", "POST /names/{name}.json"}, "POST", "/names/x.json", "/names/{name}.json"},
		// Rivals: Spring and Jakarta REST rank otherwise.
		{[]string{"/users/{id}/profile", "/users/me/{section}"}, "GET", "/users/me/profile", "order"},
		{[]string{"/users/{id}/profile", "/users/me/{section}"}, "GET", "/users/me/x", "/users/me/{section}"},
		{[]string{"/users/{id}/profile", "GET /users/me/{section}", "POST /users/{id}/profile"}, "POST", "/users/me/profile", "405"},
		{[]string{"/a/{x}/c", "/a/b/{y}"}, "GET", "/a/b/c", "order"},
		{[]string{"/a/{x}/cc", "/a/b/{y}"}, "GET", "/a/b/cc", "order"},
		{[]string{"/a/{x}/c", "/a/bb/{y}"}, "GET", "/a/bb/c", "/a/bb/{y}"},
		{[]string{"/x/{id}", "/x/{from}-{to}"}, "GET", "/x/1-2", "order"},
		{[]string{"/x/{id}", "/x/{from}-{to}"}, "GET", "/x/12", "/x/{id}"},
		// Ties: the one with no more variables and more fixed text.
		{[]string{"/f/{a}.{b}", "/f/{c}.json"}, "GET", "/f/x.json", "/f/{c}.json"},
		{[]string{"/f/{a}.{b}.{c}", "/f/{x}.{y}"}, "GET", "/f/1.2.3", "order"},
		{[]string{"/f/{a}.{b}.{c}", "/f/{x}.{y}"}, "GET", "/f/1.2", "/f/{x}.{y}"},
		{[]string{"/f/{a}-x", "/f/x-{b}"}, "GET", "/f/x-x", "order"},
		// find-my-way tries fixed text first, where two paths first differ.
		{[]string{"/f/v{version}", "/f/{name}.json"}, "GET", "/f/vx.json", "order"},
		{[]string{"/f/v{version}", "/f/{name}.json"}, "GET", "/f/x.json", "/f/{name}.json"},
		{[]string{"/f/v{version}", "/f/{name}.json"}, "GET", "/f/v2", "/f/v{version}"},
		{[]string{"/v{x}/{y}", "/{z}.json/c"}, "GET", "/vq.json/c", "order"},
		{[]string{"/v{x}/{y}", "/{z}.json/c"}, "GET", "/q.json/c", "/{z}.json/c"},
		{[]string{"POST /f/v{version}", "GET /f/{name}.json"}, "GET", "/f/vx.json", "/f/{name}.json"},
		// Spring and find-my-way let a variable of a complex segment take
		// nothing, unless Spring ranks the path first.
		{[]string{"/f/{name}.json", "/f/{x}"}, "GET", "/f/.json", "order"},
		{[]string{"/f/{name}.json", "/f/{x}"}, "GET", "/f/a.json", "/f/{name}.json"},
		{[]string{"/f/v{version}", "/f/{x}"}, "GET", "/f/v", "order"},
		{[]string{"/f/{x}.json", "/f/{a}.{b}json"}, "GET", "/f/1.json", "/f/{x}.json"},
		{[]string{"/f/{x}.json", "/f/{a}.{b}json"}, "GET", "/f/1.2json", "/f/{a}.{b}json"},
		// A trailing slash is an empty segment of its own.
		{[]string{"/a/", "/a/{x}"}, "GET", "/a/", "/a/"},
		{[]string{"/a/{x}"}, "GET", "/a/", "404"},
		{[]string{"/a/"}, "GET", "/a", "404"},
		{[]string{"/a/{x}/"}, "GET", "/a/1/", "/a/{x}/"},
		{[]string{"/a/{x}/"}, "GET", "/a/1", "404"},
		// Whole escapes.
		{[]string{"/one/{name}A9"}, "GET", "/one/%C3%A9", "404"},
		{[]string{"/one/{name}A9"}, "GET", "/one/%C3%A9A9", "/one/{name}A9"},
		{[]string{"/one/{name}A9", "/one/{a}"}, "GET", "/one/%C3%A9", "/one/{a}"},
	} {
		r := routersOf(t, nil, c.paths...)
		if got := lookupKey(r.Main, c.method, c.path); got != c.want {
			t.Errorf("%v: %s %s = %s, want %s", c.paths, c.method, c.path, got, c.want)
		}
		// The names never count.
		var swapped []string
		for i, p := range c.paths {
			swapped = append(swapped, VariableRE.ReplaceAllStringFunc(p, func(v string) string {
				return "{" + strings.Repeat("z", 10-i) + v[1:]
			}))
		}
		want := c.want
		if strings.HasPrefix(want, "/") {
			want = swapped[slices.IndexFunc(c.paths, func(p string) bool {
				_, rest, ok := strings.Cut(p, " ")
				return p == c.want || ok && rest == c.want
			})]
			if _, rest, ok := strings.Cut(want, " "); ok {
				want = rest
			}
		}
		if got := lookupKey(routersOf(t, nil, swapped...).Main, c.method, c.path); got != want {
			t.Errorf("%v: %s %s = %s, want %s", swapped, c.method, c.path, got, want)
		}
	}
	// A base path is fixed text in front of each path.
	r := routersOf(t, []string{"/v1", "/v1/a"}, "/a/{x}", "/{y}/b")
	for path, want := range map[string]string{
		"/v1/a/b/b": "/{y}/b",
		"/v1/a/b":   "order",
		"/v1/a/c":   "/a/{x}",
		"/v1/c/b":   "/{y}/b",
		"/v1/a/a/1": "/a/{x}",
	} {
		if got := lookupKey(r.Main, "GET", path); got != want {
			t.Errorf("servers /v1 and /v1/a, GET %s = %s, want %s", path, got, want)
		}
	}
}

// segmentRE gives the expression of a complex segment for the oracle: each
// variable takes whole units of the form of the routes.
func segmentRE(lits []string, lazy bool) *regexp.Regexp {
	unit := `((?:[^/%]|%[0-9A-F]{2})+)`
	if lazy {
		unit = `((?:[^/%]|%[0-9A-F]{2})+?)`
	}
	var sb strings.Builder
	sb.WriteString("^")
	for i, l := range lits {
		sb.WriteString(regexp.QuoteMeta(l))
		if i < len(lits)-1 {
			sb.WriteString(unit)
		}
	}
	sb.WriteString("$")
	return regexp.MustCompile(sb.String())
}

// checkSegment compares the match and the values of a complex segment with
// Go's regexp, greedy and lazy, and fails with a message where they differ.
func checkSegment(t *testing.T, template, s string) {
	t.Helper()
	seg := parseSegment(template)
	if seg.kind != kindComplex {
		return
	}
	cuts, ok, err := seg.pat.greedy(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := segmentRE(seg.pat.lits, false).FindStringSubmatch(s)
	if ok != (m != nil) {
		t.Fatalf("%s on %q: matches %v, regexp %v", template, s, ok, m != nil)
	}
	if !ok {
		return
	}
	got := map[string]string{}
	put(got, &seg, s, cuts)
	for i, name := range seg.names {
		if got[name] != m[i+1] {
			t.Fatalf("%s on %q: greedy %s = %q, regexp %q", template, s, name, got[name], m[i+1])
		}
	}
	lc, ok, err := seg.pat.lazy(s, nil)
	if err != nil || !ok {
		t.Fatalf("%s on %q: no lazy reading: %v", template, s, err)
	}
	lm := segmentRE(seg.pat.lits, true).FindStringSubmatch(s)
	lazy := map[string]string{}
	put(lazy, &seg, s, lc)
	for i, name := range seg.names {
		if lazy[name] != lm[i+1] {
			t.Fatalf("%s on %q: lazy %s = %q, regexp %q", template, s, name, lazy[name], lm[i+1])
		}
	}
}

// The greedy and the lazy reading of a complex segment are those of a
// regular expression with whole units (spec 010, Finding the operation).
func TestRouterSegments(t *testing.T) {
	templates := []string{"{a}.{b}", "{a}.pdf", "v{a}", "{a}-{b}-{c}", "x{a}y{b}z", "{a}%A9", "%C3{a}", "{a}A9{b}", "{a}aa{b}", "{a}%41{b}", "{a}.{b}.", "{a}--{b}"}
	segments := []string{"a.b", "a.b.c", "..", "...", "a.pdf", ".pdf", "x.pdf.pdf", "vv2", "v", "v1", "1-2-3", "1--2-3", "---", "xayaz", "xyz", "xyyz", "%C3%A9", "%C3%A9%A9", "%A9%A9", "%C3%A9A9", "A9A9", "aaaa", "aaaaa", "x%41y", "%41%41", "a.b.", "a..b.", "a----b", "a---b", "%2E.%2E"}
	for _, tmpl := range templates {
		for _, s := range segments {
			checkSegment(t, tmpl, s)
		}
	}
}

func FuzzRouterSegment(f *testing.F) {
	f.Add("{a}.{b}", "a.b.c")
	f.Add("{a}%A9{b}", "%C2%A9%A9%A9")
	f.Add("x{a}x{b}x", "xxxxx")
	f.Fuzz(func(t *testing.T, template, segment string) {
		if strings.Contains(template, "/") || strings.Contains(segment, "/") || len(template) > 40 || len(segment) > 80 {
			return
		}
		// The form of the routes: whole escapes in upper case and braces
		// only around names.
		segment = CanonicalPath(segment)
		if strings.Contains(segment, "%2F") {
			return
		}
		key := routeKey(template)
		if VariableRE.ReplaceAllString(key, "") != strings.Map(func(r rune) rune {
			if r == '{' || r == '}' {
				return -1
			}
			return r
		}, key) || strings.Contains(key, "{}") {
			return
		}
		if a, _ := adjacentVariables(key); a != "" {
			return
		}
		checkSegment(t, key, segment)
	})
}

// ASP.NET Core matches a complex segment from the right and fails one whose
// leading text comes again in its first value (documented, ASP.NET Core
// routing, Complex segments: /a{b}c{d} matches /abcd, but not /aabcd).
func TestRouterASPNET(t *testing.T) {
	for _, c := range []struct {
		template, segment string
		want              bool
	}{
		{"a{b}c{d}", "abcd", true},
		{"a{b}c{d}", "aabcd", false},
		{"v{version}", "v2", true},
		{"v{version}", "vv2", false},
		{"{a}.{b}", "x.y.z", true},
		{"ab{x}", "abab1", false},
		{"ab{x}", "abb", true},
		// Without regard to case.
		{"v{version}", "vV2", false},
		{"V{version}", "VvV2", false},
		{"ab{x}", "abAB1", false},
		{"ab{x}", "abB", true},
		{"%C3%A9{x}", "%C3%A9%C3%892", false},
		{"%C3%A9{x}", "%C3%A9%C3%A82", true},
	} {
		seg := parseSegment(c.template)
		cuts, ok, _ := seg.pat.greedy(c.segment, nil)
		if !ok {
			t.Fatalf("%s does not match %s", c.template, c.segment)
		}
		if _, got, _ := seg.pat.aspnet(c.segment, cuts, false, nil); got != c.want {
			t.Errorf("ASP.NET Core on %s, %s: %v, want %v", c.template, c.segment, got, c.want)
		}
	}
	r := routersOf(t, nil, "/f/{x}", "/f/v{version}")
	f := Find(r, "GET", "/f/vv2", "/f/vv2", false, nil)
	if f.Verdict != ComplexSegment {
		t.Errorf("GET /f/vv2: %v, want complexSegment", f.Verdict)
	}
	if f := Find(r, "GET", "/f/v2", "/f/v2", false, nil); f.Verdict != Pass || f.Entry.Key != "/f/v{version}" {
		t.Errorf("GET /f/v2: %v", f.Verdict)
	}
	for _, allow := range []bool{false, true} {
		if f := Find(r, "GET", "/f/vV2", "/f/vV2", allow, nil); f.Verdict != ComplexSegment {
			t.Errorf("GET /f/vV2, pathCase allow %v: %v, want complexSegment", allow, f.Verdict)
		}
	}
	// ASP.NET Core puts each fixed text at its rightmost place without
	// regard to case, and its values are checked too.
	r = routersOf(t, nil, "/g/{a}x{b}")
	f = Find(r, "GET", "/g/1x2X3", "/g/1x2X3", false, nil)
	if f.Verdict != Pass || f.Values["a"] != "1" || len(f.Others) != 1 || f.Others[0]["a"] != "1x2" || f.Others[0]["b"] != "3" {
		t.Errorf("GET /g/1x2X3: %v %v %v", f.Verdict, f.Values, f.Others)
	}
}

// The folded lookup reads the paths as ASP.NET Core does: among those with
// the method, with complex segments read as it reads them (spec 010,
// Encoded paths).
func TestRouterFolded(t *testing.T) {
	for _, c := range []struct {
		paths          []string
		method, path   string
		allow, refused Verdict
	}{
		// ASP.NET Core skips POST /A/b/c and runs /A/{y}/c.
		{[]string{"GET /a/{x}/{z}", "GET /A/{y}/c", "POST /A/b/c"}, "GET", "/a/b/c", Pass, PathCase},
		{[]string{"GET /A/xb", "POST /A/{z}b", "POST /a/{x}"}, "POST", "/a/xb", Pass, PathCase},
		{[]string{"GET /A/xb", "GET /A/{z}b", "POST /a/{x}"}, "POST", "/a/xb", Pass, Pass},
		// ASP.NET Core does not match /F/V{v} with /f/Vv2, so it runs /f/{x}.
		{[]string{"GET /f/{x}", "GET /F/V{v}"}, "GET", "/f/Vv2", Pass, Pass},
		{[]string{"GET /f/{x}", "GET /F/V{v}"}, "GET", "/f/V2", Pass, PathCase},
	} {
		r := routersOf(t, nil, c.paths...)
		for _, allow := range []bool{true, false} {
			want := c.refused
			if allow {
				want = c.allow
			}
			if f := Find(r, c.method, c.path, c.path, allow, nil); f.Verdict != want {
				t.Errorf("%v, pathCase allow %v: %s %s gives %v, want %v", c.paths, allow, c.method, c.path, f.Verdict, want)
			}
		}
	}
}

// The request of each operation takes a unit that no fixed text holds, also
// folded by case; if every unit is held, the one that the fewest segments
// hold.
func TestRouteWitness(t *testing.T) {
	for _, c := range []struct {
		texts []string
		want  string
	}{
		{[]string{"/v1", "reports", "pdf"}, "0"},
		{[]string{"/v1", "a0", "2"}, "3"},
		{[]string{"0123456789"}, "a"},
		{[]string{"0123456789", "ABC"}, "d"},
		{[]string{"0123456789abcdefghijklmnopqrstuvwxyz_~"}, "-"},
		{[]string{"0123456789abcdefghijklmnopqrstuvwxyz_~-"}, "%00"},
		{[]string{"0123456789abcdefghijklmnopqrstuvwxyz_~-%00%01"}, "%02"},
	} {
		if got, _ := witnessUnit(c.texts); got != c.want {
			t.Errorf("%v: unit %q, want %q", c.texts, got, c.want)
		}
	}
	all := "0123456789abcdefghijklmnopqrstuvwxyz_~-"
	for b := range 0x20 {
		all += fmt.Sprintf("%%%02X", b)
	}
	unit, held := witnessUnit([]string{all, all + "x", strings.Replace(all, "q", "", 1)})
	if unit != "" || held["q"] != 2 || held["0"] != 3 {
		t.Fatalf("every unit held: unit %q, held %v", unit, held)
	}
	e := newEntry(parse(""), parse("/f/{a}.{b}"), "/f/{a}.{b}", "", &openapi3.PathItem{}, nil)
	if d, s := witness(e, unit, held); d != "/f/q.q" || s != "/f/q.q" {
		t.Errorf("the fallback gives %q, %q", d, s)
	}
	e = newEntry(parse("/v1"), parse("/a;b/{x}"), "/a;b/{x}", "", &openapi3.PathItem{}, nil)
	if d, s := witness(e, "0", nil); d != "/v1/a;b/0" || s != "/v1/a%3Bb/0" {
		t.Errorf("a ; gives %q, %q", d, s)
	}
	// Each route of a router gets its request, which reaches it.
	r := routersOf(t, []string{"/v1"}, "/reports/{reportId}", "/reports/{id}.pdf", "/users/me/{section}", "/users/{id}/profile")
	witnessOf := r.Main.Witness()
	for _, e := range r.Main.Entries() {
		d, s := witnessOf(e)
		if f := Find(r, "GET", d, s, false, nil); f.Verdict != Pass || f.Entry.Key != e.Key {
			t.Errorf("%s: the request %s finds %v %v", e.Key, s, f.Verdict, f.Entry)
		}
	}
}

// The meter counts every unit of a lookup, the search for rivals included,
// and a lookup that the meter ends gives ErrRouteWork.
func TestRouterMeter(t *testing.T) {
	r := routersOf(t, nil, "/a/{x}", "/a/b{y}c", "/{z}/b", "/u/{id}/profile", "/u/me/{s}", "/m/{a}-1-{b}", "/m/{a}-22-{b}", "/{n}/{a}-1-{b}")
	for path, want := range map[string]error{
		"/a/b1c": nil, "/a/1": nil, "/q/b": nil, "/a/" + strings.Repeat("b", 5000) + "c": nil,
		"/u/me/profile": ErrPathOrder, "/m/0-1-0-22-0": nil, "/m/0-1-0": nil,
	} {
		m := &Meter{Left: 1 << 30}
		if _, _, err := r.Main.Lookup(path, "GET", m); err != want {
			t.Fatalf("%s: %v, want %v", path, err, want)
		}
		used := 1<<30 - m.Left
		if _, _, err := r.Main.Lookup(path, "GET", &Meter{Left: used}); err != want {
			t.Errorf("%s: the units it used, %d, do not suffice: %v", path, used, err)
		}
		if _, _, err := r.Main.Lookup(path, "GET", &Meter{Left: used - 1}); !errors.Is(err, ErrRouteWork) {
			t.Errorf("%s: one unit less than %d gives %v", path, used, err)
		}
	}
}

// The base paths that hold the same paths form a class, which the load
// checks once, and base paths of which one is a prefix of the other meet.
func TestRouterClasses(t *testing.T) {
	doc := &openapi3.T{Paths: openapi3.NewPaths()}
	routes := map[string]*openapi3.PathItem{}
	get := func() *openapi3.PathItem {
		item := &openapi3.PathItem{}
		item.SetOperation("GET", &openapi3.Operation{})
		return item
	}
	routes["/users/{id}/profile"] = get()
	routes["/users/me/{section}"] = get()
	routes["/{x}/me/profile"] = get()
	routes["/{x}/me/profile"].Servers = openapi3.Servers{{URL: "/v1/users"}}
	for _, s := range []string{"/v1", "/v2", "/v3"} {
		doc.Servers = append(doc.Servers, &openapi3.Server{URL: s})
	}
	r := NewRouters(doc, routes, nil)
	if n := len(r.Main.classes); n != 2 {
		t.Fatalf("%d classes, want 2", n)
	}
	for path, want := range map[string]string{
		"/v1/users/me/profile":   "order",
		"/v3/users/me/profile":   "order",
		"/v1/users/x/me/profile": "/{x}/me/profile",
		"/v3/users/me/x":         "/users/me/{section}",
	} {
		if got := lookupKey(r.Main, "GET", path); got != want {
			t.Errorf("GET %s = %s, want %s", path, got, want)
		}
	}
}

// Where the fixed text of the paths holds every unit, each variable of the
// request of the load takes the unit that the fewest fixed texts hold.
// That request can meet causes of a refusal that a fresh unit never meets,
// also where another request reaches the operation, such as /f/x for
// /f/{x} next to /f/q (plan 010, Router).
func TestLoadRouteOrderFallback(t *testing.T) {
	const hint = "give the path fixed text that the other cannot match, or give the paths other servers."
	all := "0123456789abcdefghijklmnopqrstuvwxyz_~-"
	for b := range 0x20 {
		all += fmt.Sprintf("%%%02X", b)
	}
	for _, c := range []struct {
		name, unit string
		ops, want  []string
	}{
		{"another path", "q", []string{"GET /f/{x}", "GET /f/q"}, []string{
			`No request reaches GET "/f/{x}": each request for it, such as "/f/q", leads to the path "/f/q": ` + hint}},
		{"405", "q", []string{"GET /f/{x}", "POST /f/q"}, []string{
			`No request reaches GET "/f/{x}": each request for it, such as "/f/q", leads to the path "/f/q": ` + hint}},
		{"case", "q", []string{"GET /f/{x}", "GET /F/Q"}, []string{
			`No request reaches GET "/f/{x}": each request for it, such as "/f/q", leads to the path "/F/Q" once folded by case: ` + hint}},
		// The request /f/v matches /f/v{version} with an empty value, and
		// /f/vv reaches /f/v{version}: ASP.NET Core fails a segment only
		// where the first value goes on after the leading text, so the
		// request of the load, one unit for each variable, never meets
		// complexSegment.
		{"empty value", "v", []string{"GET /f/{x}", "GET /f/v{version}"}, []string{
			`No request reaches GET "/f/{x}": each request for it, such as "/f/v", also matches the path "/f/v{version}", which Spring, Jakarta REST or find-my-way may run instead, so the check refuses it: ` + hint}},
	} {
		// Every unit but the one of the case is held three times.
		rest := strings.Replace(all, c.unit, "", 1)
		ops := append([]string{"GET /h/" + all, "GET /i/" + rest, "GET /j/" + rest}, c.ops...)
		var sb strings.Builder
		sb.WriteString("openapi: 3.1.0\ninfo: { title: t, version: \"1\" }\npaths:\n")
		byPath := map[string][]string{}
		var order []string
		for _, op := range ops {
			method, path, _ := strings.Cut(op, " ")
			if byPath[path] == nil {
				order = append(order, path)
			}
			byPath[path] = append(byPath[path], strings.ToLower(method))
		}
		for _, path := range order {
			fmt.Fprintf(&sb, "  %q:\n", path)
			var params []string
			for _, m := range VariableRE.FindAllStringSubmatch(path, -1) {
				params = append(params, fmt.Sprintf("{ name: %q, in: path, required: true, schema: { type: string } }", m[1]))
			}
			fmt.Fprintf(&sb, "    parameters: [%s]\n", strings.Join(params, ", "))
			for _, m := range byPath[path] {
				fmt.Fprintf(&sb, "    %s: { responses: { \"204\": { description: done } } }\n", m)
			}
		}
		var got []string
		for _, f := range loadFindings(t, files("openapi.yaml", sb.String()), "openapi.yaml") {
			got = append(got, f.Message)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// pathsDoc makes a document of the version with the servers and paths,
// each "path" or "path @server,server", with a GET and a parameter of type
// string for each variable: the path i at line 5 + 3i, or 5 + 4i with
// servers for each path.
func pathsDoc(version, servers string, paths ...string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "openapi: %s\ninfo: { title: t, version: \"1.0.0\" }\nservers: %s\npaths:\n", version, cmpOr(servers, "[]"))
	for _, p := range paths {
		path, servers, _ := strings.Cut(p, " @")
		fmt.Fprintf(&sb, "  %q:\n", path)
		if servers != "" {
			var urls []string
			for _, u := range strings.Split(servers, ",") {
				urls = append(urls, fmt.Sprintf("{ url: %q }", u))
			}
			fmt.Fprintf(&sb, "    servers: [%s]\n", strings.Join(urls, ", "))
		}
		var params []string
		for _, m := range VariableRE.FindAllStringSubmatch(path, -1) {
			params = append(params, fmt.Sprintf("{ name: %q, in: path, required: true, schema: { type: string } }", m[1]))
		}
		fmt.Fprintf(&sb, "    parameters: [%s]\n", strings.Join(params, ", "))
		sb.WriteString("    get: { responses: { \"204\": { description: done } } }\n")
	}
	return sb.String()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// The load refuses an operation that no request reaches, adjacent
// variables, empty segments and paths that overlap in too many ways, at the
// line of the path or server and with the cause (spec 010,
// DOCUMENT_UNSUPPORTED).
func TestLoadRouteOrder(t *testing.T) {
	const hint = "give the path fixed text that the other cannot match, or give the paths other servers."
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, c := range []struct {
			name    string
			servers string
			paths   []string
			want    []string // line and message
		}{
			{"adjacent", "", []string{"/blog/{name}{ext}"}, []string{
				`5 The path "/blog/{name}{ext}" holds the template variables "{name}" and "{ext}" next to each other, and backends split such a segment differently: put fixed text between them.`}},
			{"rival", "", []string{"/x/{id}", "/x/{from}-{to}"}, []string{
				`8 No request reaches GET "/x/{from}-{to}": each request for it, such as "/x/0-0", also matches the path "/x/{id}", which Spring, Jakarta REST or find-my-way may run instead, so the check refuses it: ` + hint}},
			{"rival under a server", "[{ url: /v1 }]", []string{"/x/{id}", "/x/{from}-{to}"}, []string{
				`8 No request reaches GET "/x/{from}-{to}": each request for it, such as "/v1/x/0-0", also matches the path "/x/{id}", which Spring, Jakarta REST or find-my-way may run instead, so the check refuses it: ` + hint}},
			{"tie", "", []string{"/f/{a}.{b}.{c}", "/f/{x}.{y}"}, []string{
				`5 No request reaches GET "/f/{a}.{b}.{c}": each request for it, such as "/f/0.0.0", also matches the path "/f/{x}.{y}", which ranks alike, and neither path has more fixed text without more variables, so Spring, Jakarta REST and ASP.NET Core may choose either: ` + hint}},
			{"same route", "", []string{"/b @/a", "/a/b"}, []string{
				`5 The paths "/b" and "/a/b" give the same route "/a/b" under their servers, so no request reaches either there: give them other servers or other paths.`,
				`9 The paths "/a/b" and "/b" give the same route "/a/b" under their servers, so no request reaches either there: give them other servers or other paths.`}},
			{"under one base path", "[{ url: /v1 }]", []string{"/x/{id} @/v1", "/x/{from}-{to} @/v2"}, []string{
				`9 No request reaches GET "/x/{from}-{to}" under one base path, as a configured basePath gives the paths: each request for it, such as "/x/0-0", also matches the path "/x/{id}", which Spring, Jakarta REST or find-my-way may run instead, so the check refuses it: ` + hint}},
			// /b under /a and /a/b give the same route, but /b is reached under
			// /c and /a/b under /d.
			{"reached under another server", "", []string{"/b @/a,/c", "/a/b @/,/d"}, nil},
			{"empty segment", "", []string{"/a//b"}, []string{
				`5 The path "/a//b" holds an empty segment, and the public listener merges // into / before the validator sees the path, so no request reaches it: remove the empty segment.`}},
			{"empty segment of a server", "[{ url: /a//v1 }]", []string{"/x"}, []string{
				`3 The server "/a//v1" gives the base path "/a//v1", which holds an empty segment, and the public listener merges // into / before the validator sees the path, so no request reaches it: remove the empty segment.`}},
			{"reachable", "[{ url: /v1 }, { url: /v1/x }]", []string{"/x/{id}", "/x/{from}-{to}/a", "/reports/{reportId}", "/reports/{id}.pdf", "/users/{id}/profile", "/users/me/{section}", "/f/{x}", "/f/v{version}", "/{y}/b", "/g/{name}.json", "/g/v{version}", "/h/{name}.json", "/h/{x}"}, nil},
		} {
			doc := pathsDoc(version, c.servers, c.paths...)
			if c.want == nil {
				mustLoad(t, files("openapi.yaml", doc), "openapi.yaml")
				continue
			}
			findings := loadFindings(t, files("openapi.yaml", doc), "openapi.yaml")
			var got []string
			for _, f := range findings {
				if f.Code != CodeDocumentUnsupported || f.File != "openapi.yaml" {
					t.Errorf("%s %s: %+v", version, c.name, f)
				}
				got = append(got, fmt.Sprintf("%d %s", f.Line, f.Message))
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("%s %s:\n got %q\nwant %q", version, c.name, got, c.want)
			}
		}
	}
	// Paths that overlap so much that the requests of the load need more
	// than 4 million steps: the request of each of 2,000 paths /{a}-<i>-{b}
	// reads each of them, 19.7 million steps in all.
	var paths []string
	for i := range 2000 {
		paths = append(paths, fmt.Sprintf("/{a}-%d-{b}", i))
	}
	findings := loadFindings(t, files("openapi.yaml", pathsDoc("3.1.0", "", paths...)), "openapi.yaml")
	if len(findings) != 1 || findings[0].Code != CodeDocumentUnsupported || findings[0].Line != 0 || findings[0].Message != overlapMessage {
		t.Errorf("12 million steps: %+v", findings)
	}
	// 500 of them load, in 1.35 million steps.
	mustLoad(t, files("openapi.yaml", pathsDoc("3.1.0", "", paths[:500]...)), "openapi.yaml")
	// Each of 2,100 paths /{a}/m<i> meets each of 2,100 paths /l<j>/{b},
	// but the request of each meets one other path at most, so they load.
	paths = nil
	for i := range 2100 {
		paths = append(paths, fmt.Sprintf("/{a}/m%d", i), fmt.Sprintf("/l%d/{b}", i))
	}
	mustLoad(t, files("openapi.yaml", pathsDoc("3.1.0", "", paths...)), "openapi.yaml")
}

// The base paths that hold the same paths share the checks of the load:
// 2,000 paths under 256 base paths load, also where / is one of them, and
// each base path still leads to its routes (spec 010, Memory; plan 010,
// Router).
func TestLoadRouteClasses(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("openapi: 3.1.0\ninfo: { title: t, version: \"1.0.0\" }\nservers:\n")
	for i := range 256 {
		fmt.Fprintf(&sb, "  - url: /v%d\n", i)
	}
	sb.WriteString("paths:\n")
	for i := range 2000 {
		fmt.Fprintf(&sb, "  /repos/{o}/{r}/x%d/{id}:\n    parameters: [{ name: o, in: path, required: true, schema: { type: string } }, { name: r, in: path, required: true, schema: { type: string } }, { name: id, in: path, required: true, schema: { type: string } }]\n    get: { responses: { \"204\": { description: done } } }\n", i)
	}
	d := mustLoad(t, files("openapi.yaml", sb.String()), "openapi.yaml")
	rs := NewRouters(d.OpenAPI(), d.Routes(), nil)
	if n := len(rs.Main.classes); n != 1 {
		t.Errorf("%d classes, want 1", n)
	}
	for _, path := range []string{"/v0/repos/a/b/x0/1", "/v255/repos/a/b/x1999/1"} {
		if got := lookupKey(rs.Main, "GET", path); !strings.HasPrefix(got, "/repos/") {
			t.Errorf("GET %s = %s", path, got)
		}
	}
	// Base paths of which one is a segment prefix of the others: the load
	// looks up again only the routes that meet a route under another.
	servers := func(prefix string, n int) string {
		urls := []string{"{ url: / }"}
		for i := 1; i < n; i++ {
			urls = append(urls, fmt.Sprintf("{ url: /%s%d }", prefix, i))
		}
		return "[" + strings.Join(urls, ", ") + "]"
	}
	var paths []string
	for i := range 2000 {
		paths = append(paths, fmt.Sprintf("/r%d/{id}", i))
	}
	d = mustLoad(t, files("openapi.yaml", pathsDoc("3.1.0", servers("v", 256), paths...)), "openapi.yaml")
	rs = NewRouters(d.OpenAPI(), d.Routes(), nil)
	for path, want := range map[string]string{"/r7/1": "/r7/{id}", "/v255/r1999/1": "/r1999/{id}", "/v3/r3": "404"} {
		if got := lookupKey(rs.Main, "GET", path); got != want {
			t.Errorf("GET %s = %s, want %s", path, got, want)
		}
	}
	paths = nil
	for i := range 2000 {
		paths = append(paths, fmt.Sprintf("/{tenant}/res%d", i), fmt.Sprintf("/{tenant}/res%d/{id}", i))
	}
	d = mustLoad(t, files("openapi.yaml", pathsDoc("3.1.0", servers("r", 10), paths...)), "openapi.yaml")
	rs = NewRouters(d.OpenAPI(), d.Routes(), nil)
	for path, want := range map[string]string{
		"/r1/acme/res4/7": "/{tenant}/res4/{id}",
		"/acme/res4/7":    "/{tenant}/res4/{id}",
		"/r1/res4":        "/{tenant}/res4",
		// Jakarta REST ranks the path with more fixed text first.
		"/r1/res1000/res0": "order",
	} {
		if got := lookupKey(rs.Main, "GET", path); got != want {
			t.Errorf("GET %s = %s, want %s", path, got, want)
		}
	}
}
