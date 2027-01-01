package oas

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/oasload"
)

// opsDoc makes a document of the version with the servers and the
// operations, each "METHOD path". Each variable is a path parameter of type
// string, or of the type that types gives for its name.
func opsDoc(version string, servers []string, types map[string]string, ops ...string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "openapi: %s\ninfo: { title: t, version: \"1\" }\n", version)
	if len(servers) > 0 {
		sb.WriteString("servers:\n")
		for _, s := range servers {
			fmt.Fprintf(&sb, "  - url: %q\n", s)
		}
	}
	sb.WriteString("paths:\n")
	byPath := map[string][]string{}
	var order []string
	for _, op := range ops {
		method, path, _ := strings.Cut(op, " ")
		if _, ok := byPath[path]; !ok {
			order = append(order, path)
		}
		if method != "-" {
			byPath[path] = append(byPath[path], strings.ToLower(method))
		} else {
			byPath[path] = byPath[path][:0:0]
		}
	}
	for _, path := range order {
		fmt.Fprintf(&sb, "  %q:\n", path)
		var params []string
		for _, m := range oasload.VariableRE.FindAllStringSubmatch(path, -1) {
			typ := types[m[1]]
			if typ == "" {
				typ = "string"
			}
			params = append(params, fmt.Sprintf("{ name: %q, in: path, required: true, schema: { type: %s } }", m[1], typ))
		}
		if len(params) > 0 {
			fmt.Fprintf(&sb, "    parameters: [%s]\n", strings.Join(params, ", "))
		}
		for _, method := range byPath[path] {
			fmt.Fprintf(&sb, "    %s: { responses: { \"204\": { description: done } } }\n", method)
		}
	}
	return sb.String()
}

// renamed gives the operations with other names of their variables, which
// sort the other way.
func renamed(ops []string) []string {
	var out []string
	for i, op := range ops {
		out = append(out, oasload.VariableRE.ReplaceAllStringFunc(op, func(v string) string {
			return "{" + strings.Repeat("z", len(ops)-i) + v[1:]
		}))
	}
	return out
}

type orderCase struct {
	ops    []string
	types  map[string]string
	method string
	path   string
	want   string // the verdict, as describe writes it
	op     string // the operation, as the document writes it, for a pass
	head   string // the verdict of the router before, for the record
}

// The order of the paths and the path before the method, whatever the
// names, under both settings of rules.pathCase (spec 010, Finding the
// operation). head notes what the router before gave.
func TestCheckRouteOrder(t *testing.T) {
	order404 := CodeNotFound + " path: pathOrder"
	complex404 := CodeNotFound + " path: complexSegment"
	for _, c := range []orderCase{
		{[]string{"GET /reports/{reportId}", "GET /reports/{id}.pdf"}, map[string]string{"reportId": "integer"}, "GET", "/reports/7.pdf", "pass", "GET /reports/{id}.pdf", CodeInvalid + " path reportId: type"},
		{[]string{"GET /reports/{reportId}", "GET /reports/{id}.pdf"}, map[string]string{"reportId": "integer"}, "GET", "/reports/7", "pass", "GET /reports/{reportId}", "pass"},
		{[]string{"GET /names/{path}", "POST /names/{name}.json"}, nil, "POST", "/names/x.json", "pass", "POST /names/{name}.json", CodeMethod},
		{[]string{"GET /names/{path}", "POST /names/{name}.json"}, nil, "GET", "/names/x.json", CodeMethod, "", "pass"},
		{[]string{"GET /x/{id}", "POST /x/{from}-{to}"}, nil, "POST", "/x/1-2", "pass", "POST /x/{from}-{to}", CodeMethod},
		{[]string{"GET /x/{id}", "POST /x/{from}-{to}"}, nil, "GET", "/x/1-2", CodeMethod, "", "pass"},
		{[]string{"- /invoices/{x00}", "GET /invoices/{id}0"}, nil, "GET", "/invoices/10", "pass", "GET /invoices/{id}0", CodeMethod},
		{[]string{"GET /invoices/latest", "DELETE /invoices/{id}"}, nil, "DELETE", "/invoices/latest", CodeMethod, "", CodeMethod},
		{[]string{"GET /users/{id}/profile", "GET /users/me/{section}"}, nil, "GET", "/users/me/profile", order404, "", "pass"},
		{[]string{"GET /users/{id}/profile", "GET /users/me/{section}"}, nil, "GET", "/users/me/settings", "pass", "GET /users/me/{section}", "pass"},
		{[]string{"GET /users/{id}/profile", "GET /users/me/{section}"}, nil, "GET", "/users/7/profile", "pass", "GET /users/{id}/profile", "pass"},
		{[]string{"POST /users/{id}/profile", "GET /users/me/{section}"}, nil, "GET", "/users/me/profile", "pass", "GET /users/me/{section}", "pass"},
		{[]string{"GET /f/{x}", "GET /f/v{version}"}, nil, "GET", "/f/vv2", complex404, "", "pass"},
		// ASP.NET Core chooses among the paths with the method, and none
		// matches, so it runs no operation.
		{[]string{"GET /f/{x}", "POST /f/v{version}"}, nil, "POST", "/f/vv2", "pass", "POST /f/v{version}", "pass"},
		{[]string{"GET /f/{x}", "GET /f/v{version}"}, nil, "GET", "/f/v2", "pass", "GET /f/v{version}", "pass"},
		{[]string{"GET /f/{a}.{b}", "GET /f/{c}.json"}, nil, "GET", "/f/x.json", "pass", "GET /f/{c}.json", "pass"},
		{[]string{"GET /f/{a}-x", "GET /f/x-{b}"}, nil, "GET", "/f/x-x", order404, "", "pass"},
		{[]string{"GET /f/{a}-x", "GET /f/x-{b}"}, nil, "GET", "/f/1-x", "pass", "GET /f/{a}-x", "pass"},
		{[]string{"GET /a/{x}b", "GET /A/{y}"}, nil, "GET", "/a/1b", "pass", "GET /a/{x}b", pathCase404},
		{[]string{"GET /a/{x}b", "POST /A/{y}"}, nil, "POST", "/A/1b", "pass", "POST /A/{y}", "pass"},
		// ASP.NET Core compares fixed text without regard to case.
		{[]string{"GET /f/{x}", "GET /f/v{version}"}, map[string]string{"x": "integer"}, "GET", "/f/vV2", complex404, "", "pass"},
		{[]string{"GET /v/A{p}", "GET /v/{p}a{q}"}, nil, "GET", "/v/AAa", complex404, "", "pass"},
		{[]string{"GET /g/{a}x{b}"}, map[string]string{"a": "string, maxLength: 1"}, "GET", "/g/1x2X3", CodeInvalid + " path a: maxLength", "", "pass"},
		{[]string{"GET /g/{a}x{b}"}, map[string]string{"a": "string, maxLength: 1"}, "GET", "/g/1x2x3", CodeInvalid + " path a: maxLength", "", CodeInvalid + " path a: maxLength"},
		// ASP.NET Core chooses among the paths with the method.
		{[]string{"GET /a/{x}/{z}", "GET /A/{y}/c", "POST /A/b/c"}, map[string]string{"y": "integer"}, "GET", "/a/b/c", pathCase404, "", "pass"},
		{[]string{"GET /A/xb", "POST /A/{z}b", "POST /a/{x}"}, map[string]string{"z": "integer"}, "POST", "/a/xb", pathCase404, "", "pass"},
		// find-my-way tries fixed text first.
		{[]string{"GET /f/v{version}", "GET /f/{name}.json"}, nil, "GET", "/f/vx.json", order404, "", "pass"},
		{[]string{"GET /v{x}/{y}", "GET /{z}.json/c"}, nil, "GET", "/vq.json/c", order404, "", "pass"},
		// Spring and find-my-way let a variable of a complex segment take
		// nothing.
		{[]string{"GET /f/{name}.json", "GET /f/{x}"}, nil, "GET", "/f/.json", order404, "", "pass"},
	} {
		for _, version := range []string{"3.0.3", "3.1.0"} {
			for _, names := range []bool{false, true} {
				ops, want := c.ops, c.op
				types := c.types
				if names {
					ops = renamed(c.ops)
					if want != "" {
						want = ops[slices.Index(c.ops, want)]
					}
					types = map[string]string{}
					for k, v := range c.types {
						for i, op := range c.ops {
							if strings.Contains(op, "{"+k+"}") {
								types[strings.Repeat("z", len(c.ops)-i)+k] = v
							}
						}
					}
				}
				checker := checkerOf(t, opsDoc(version, nil, types, ops...), "")
				for _, allow := range []bool{false, true} {
					wantVerdict := c.want
					if names {
						// A violation names the variable as renamed.
						for i, op := range c.ops {
							for _, m := range oasload.VariableRE.FindAllStringSubmatch(op, -1) {
								wantVerdict = strings.Replace(wantVerdict, " path "+m[1]+":", " path "+strings.Repeat("z", len(c.ops)-i)+m[1]+":", 1)
							}
						}
					}
					if allow && wantVerdict == pathCase404 {
						wantVerdict = "pass"
					}
					op, got := outcome(t, checker.With(Options{AllowPathCase: allow}), send(c.method, c.path, "", ""))
					if got != wantVerdict || wantVerdict == "pass" && want != "" && op != want {
						t.Errorf("%s %v, pathCase allow %v: %s %s = %s %q, want %s %q (before: %s)", version, ops, allow, c.method, c.path, op, got, wantVerdict, want, c.head)
					}
				}
			}
		}
	}
}

// A path in another case leads to the same operation where the folded
// paths rank alike: servers / and /a, with /A/a{p} and /a{p}, /a/a1 is
// /a{p} under /a (spec 010, Encoded paths).
func TestCheckPathCaseServers(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, opsDoc(version, []string{"/", "/a"}, nil, "GET /A/a{p}", "GET /a{p}"), "")
		for _, x := range []struct{ path, want, op string }{
			{"/a/a1", "pass", "GET /a{p}"},
			{"/A/a1", "pass", "GET /A/a{p}"},
			{"/a1", "pass", "GET /a{p}"},
			{"/a/A1", CodeNotFound, ""},
		} {
			if op, got := outcome(t, c, get(x.path)); got != x.want || op != x.op {
				t.Errorf("%s, GET %s: %s %s, want %s %s", version, x.path, op, got, x.want, x.op)
			}
		}
	}
}

// routeShape is a document of the shapes of the routing work: its paths,
// each with a GET and its variables, and a request path.
type routeShape struct {
	name   string
	paths  []string
	target string
	want   string // the verdict
	units  int64  // what the lookups of the request count
}

func variables(n int, sep string) string {
	var parts []string
	for i := range n {
		parts = append(parts, fmt.Sprintf("{a%d}", i))
	}
	return strings.Join(parts, sep)
}

// routeShapes are the shapes of review S, finding 4, with paths of 60 KB:
// the router before took 0.1 to 3.5 s on each.
func routeShapes() []routeShape {
	var a500, t1000, d500, j1000, m400, m501 []string
	var all400, all501 strings.Builder
	all400.WriteString("/1")
	all501.WriteString("/l/1")
	for i := range 250 {
		m501 = append(m501, fmt.Sprintf("/l/{a}-%d-{b}", i), fmt.Sprintf("/{z}/{a}-%d-{b}", i))
		fmt.Fprintf(&all501, "-%d-1", i)
	}
	m501 = append(m501, "/l/{a}-winner-{b}")
	all501.WriteString("-winner-1")
	var e300 []string
	escapes := strings.Repeat("%C3%A9", 33)
	for i := range 300 {
		e300 = append(e300, fmt.Sprintf("/s/{a}%sx%d{b}", escapes, i))
	}
	for i := range 500 {
		a500 = append(a500, fmt.Sprintf("/{a}A%d", i))
		d500 = append(d500, fmt.Sprintf("/{a}-%d-{b}x/e%d", i, i))
	}
	for i := range 400 {
		m400 = append(m400, fmt.Sprintf("/{a}-%d-{b}", i))
		fmt.Fprintf(&all400, "-%d-1", i)
	}
	for i := range 1000 {
		t1000 = append(t1000, fmt.Sprintf("/{t}/r%d/{id}", i))
		j1000 = append(j1000, fmt.Sprintf("/r%d/{id}.json", i))
	}
	x := strings.Repeat("x", 60000)
	each := func(n int, sep string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = strings.Repeat("x", (60000-n*len(sep))/n)
		}
		return strings.Join(parts, sep)
	}
	tooComplex := CodeTooComplex + " path: routing"
	return []routeShape{
		{"500 /{a}A<i>", a500, "/" + x, CodeNotFound, 503},
		{"200 variables separated by x", []string{"/s/" + variables(200, "x")}, "/s/" + each(200, "x"), "pass", 5172},
		{"200 variables separated by -", []string{"/s/" + variables(200, "-")}, "/s/" + each(200, "-"), "pass", 22714},
		{"8 variables separated by x", []string{"/s/" + variables(8, "x")}, "/s/" + each(8, "x"), "pass", 3828},
		{"1000 /{t}/r<i>/{id}", t1000, "/" + x, CodeNotFound, 4},
		{"500 /{a}-<i>-{b}x/e<i>", d500, "/" + strings.Repeat("q", 60000) + "x/e0", tooComplex, 0},
		{"1000 /r<i>/{id}.json", j1000, "/" + x, CodeNotFound, 3},
		// The search for rivals: one, 400 paths that rank alike, and 501
		// that match, of which one wins, so that the search reads them all.
		{"a rival", []string{"/users/{id}/profile", "/users/me/{section}"}, "/users/me/profile", CodeNotFound + " path: pathOrder", 24},
		{"400 /{a}-<i>-{b} that match", m400, all400.String(), CodeNotFound + " path: pathOrder", 32079},
		{"501 paths that match", m501, all501.String(), "pass", 72666},
		{"501 paths that match, longer", m501, all501.String() + strings.Repeat("x", 20000), tooComplex, 0},
		// 300 paths with 200 bytes of escapes in a complex segment, which a path
		// of 60 KB of escapes matches nowhere.
		{"300 paths with escapes", e300, "/s/" + strings.Repeat("%C3%A9", 10000), tooComplex, 0},
	}
}

// routeUnits gives what the lookups of a request count, and their verdict.
func routeUnits(c *Checker, method, path string) (oasload.Verdict, int64) {
	u, sent, _ := target(path)
	m := &oasload.Meter{Left: oasload.MaxRouteWork()}
	f := oasload.Find(c.routers, method, u.Path, sent, c.options.AllowPathCase, m)
	return f.Verdict, oasload.MaxRouteWork() - m.Left
}

// Finding the operation counts its work, and above the bound the request
// is request_too_complex with the rule routing; the count depends only on
// the document and the path (spec 010, Memory, Finding the operation).
func TestCheckRoutingWork(t *testing.T) {
	for _, s := range routeShapes() {
		c := checkerOf(t, shapeDoc(s.paths), "")
		for range 2 {
			if _, got := outcome(t, c, get(s.target)); got != s.want {
				t.Errorf("%s: %s, want %s", s.name, got, s.want)
			}
		}
		verdict, units := routeUnits(c, "GET", s.target)
		if s.units == 0 {
			if verdict != oasload.RouteWork {
				t.Errorf("%s: %v after %d units, want the bound", s.name, verdict, units)
			}
			continue
		}
		if units != s.units {
			t.Errorf("%s: %d units, want %d", s.name, units, s.units)
		}
	}
	// Adjacent variables do not load.
	for _, n := range []int{200, 400} {
		findings := loadFindings(t, files("openapi.json", shapeDoc([]string{"/s/" + variables(n, "")})), "openapi.json")
		if len(findings) != 1 || findings[0].Code != "DOCUMENT_UNSUPPORTED" {
			t.Errorf("%d adjacent variables: %+v", n, findings)
		}
	}
}

// Each shape of the routing work takes at most 50 ms, bound included: the
// router before took up to 3.5 s on them.
func TestCheckRoutingTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	const b = bar(50 * time.Millisecond)
	for _, s := range routeShapes() {
		c := checkerOf(t, shapeDoc(s.paths), "")
		r := get(s.target)
		took := timed(func() { _, _, _ = c.Check(context.Background(), &r) })
		if took.over(b) {
			t.Errorf("%s: %v, %v", s.name, took.lower(), b)
		}
	}
}

// shapeDoc makes an OpenAPI 3.1 document of paths with a GET each and a
// parameter of type string for each variable.
func shapeDoc(paths []string) string {
	var sb strings.Builder
	sb.WriteString(`{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{`)
	for i, p := range paths {
		if i > 0 {
			sb.WriteString(",")
		}
		var params []string
		for _, m := range oasload.VariableRE.FindAllStringSubmatch(p, -1) {
			params = append(params, fmt.Sprintf(`{"name":%q,"in":"path","required":true,"schema":{"type":"string"}}`, m[1]))
		}
		fmt.Fprintf(&sb, `%q:{"get":{"parameters":[%s],"responses":{"204":{"description":"done"}}}}`, p, strings.Join(params, ","))
	}
	sb.WriteString("}}")
	return sb.String()
}

// The check reads the values of a segment with several variables both
// greedily and lazily, and a value that breaks its schema in either reading
// is a violation, also beside the values of the path cut at each ; (spec
// 010, Finding the operation).
func TestCheckValueReadings(t *testing.T) {
	doc := `openapi: %s
info: { title: t, version: "1" }
paths:
  /f/{name}.{ext}:
    get:
      parameters:
        - { name: name, in: path, required: true, schema: { type: string } }
        - { name: ext, in: path, required: true, schema: { type: string, enum: [json, "tar.gz"] } }
      responses: { "204": { description: done } }
  /g/{a}.{b}:
    get:
      parameters:
        - { name: a, in: path, required: true, schema: { type: string, maxLength: 3 } }
        - { name: b, in: path, required: true, schema: { type: string, enum: [c, "c;v=1", "c.d;v=1"] } }
      responses: { "204": { description: done } }
`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, fmt.Sprintf(doc, version), "")
		for _, x := range []struct{ path, want string }{
			{"/f/a.json", "pass"},
			{"/f/a.tar.gz", CodeInvalid + " path ext: enum"}, // greedy: a.tar and gz
			{"/f/a.b.json", CodeInvalid + " path ext: enum"}, // lazy: a and b.json
			{"/f/a;v=1.json", "pass"},                        // the cut path /f/a leads nowhere
			{"/g/abc.c", "pass"},
			{"/g/abc.d.c", CodeInvalid + " path a: maxLength"}, // greedy: abc.d and c
			{"/g/a.c;v=1", "pass"},                             // as sent c;v=1, cut c
			{"/g/a.c.d;v=1", CodeInvalid + " path b: enum"},    // greedy: a.c and d;v=1
			{"/g/abc.c.d;v=1", CodeInvalid + " path a: maxLength"},
		} {
			if _, got := outcome(t, c, get(x.path)); got != x.want {
				t.Errorf("%s, GET %s: %s, want %s", version, x.path, got, x.want)
			}
		}
	}
}

// A request reaches every operation of each document that the load
// accepts: the request that the load builds for it under one of its base
// paths at least, through the router of the checker (spec 010, The same
// check in the pipeline). The documents are random paths of few segments,
// kinds and texts, so that they overlap.
func TestRouteReach(t *testing.T) {
	n := 40_000
	if testing.Short() {
		n = 2_000
	}
	rng := rand.New(rand.NewPCG(10, 124))
	texts := []string{"a", "A", "b", "me", "0", "x", "-", ".", "1"}
	segment := func() string {
		switch rng.IntN(4) {
		case 0:
			return "{v}"
		case 1:
			return texts[rng.IntN(len(texts))] + "{v}"
		case 2:
			return "{v}" + texts[rng.IntN(len(texts))] + "{w}"
		}
		return texts[rng.IntN(len(texts))]
	}
	methods := []string{"GET", "POST", "DELETE"}
	accepted, checks := 0, 0
	for i := range n {
		var ops []string
		paths := map[string]bool{}
		for range 2 + rng.IntN(3) {
			var sb strings.Builder
			k := 0
			for range 1 + rng.IntN(3) {
				s := segment()
				s = strings.ReplaceAll(s, "{v}", fmt.Sprintf("{v%d}", k))
				s = strings.ReplaceAll(s, "{w}", fmt.Sprintf("{w%d}", k))
				k++
				sb.WriteString("/" + s)
			}
			if rng.IntN(5) == 0 {
				sb.WriteString("/")
			}
			p := sb.String()
			if paths[p] {
				continue
			}
			paths[p] = true
			for _, m := range methods {
				if rng.IntN(2) == 0 {
					ops = append(ops, m+" "+p)
				}
			}
		}
		var servers []string
		if rng.IntN(4) == 0 {
			servers = []string{"/", "/" + texts[rng.IntN(len(texts))]}
		}
		doc := opsDoc("3.1.0", servers, nil, ops...)
		d, err := Load(files("openapi.yaml", doc), "openapi.yaml")
		if err != nil {
			continue
		}
		accepted++
		for _, allow := range []bool{false, true} {
			c, err := d.Checker("")
			if err != nil {
				t.Fatal(err)
			}
			c = c.With(Options{AllowPathCase: allow})
			// Each operation is reached under one of its base paths at least.
			witness := c.routers.Main.Witness()
			reached, tried := map[string]bool{}, map[string]string{}
			for _, e := range c.routers.Main.Entries() {
				_, target := witness(e)
				for _, method := range slices.Sorted(maps.Keys(e.Item.Operations())) {
					checks++
					want := method + " " + c.documentPath(e.Key)
					got, v, err := c.Check(context.Background(), &Request{Method: method, Path: target})
					if err != nil {
						t.Fatal(err)
					}
					if got == want {
						reached[want] = true
					} else if _, ok := tried[want]; !ok {
						tried[want] = fmt.Sprintf("%s %s finds %q, %+v", method, target, got, v)
					}
				}
			}
			for _, op := range slices.Sorted(maps.Keys(tried)) {
				if !reached[op] {
					t.Fatalf("document %d, pathCase allow %v: no request reaches %s: %s\n%s", i, allow, op, tried[op], doc)
				}
			}
		}
	}
	t.Logf("%d documents, %d accepted, %d checks", n, accepted, checks)
	if accepted < n/4 {
		t.Errorf("only %d of %d documents load", accepted, n)
	}
}
