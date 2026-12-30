package oas

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// schemasDoc has a body and parameters of every shape whose schemas meet
// one schema for each value and one for the array or object.
func schemasDoc(version string) string {
	return `openapi: ` + version + `
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: integer } } } } }
      responses: { "204": { description: done } }
  /s:
    post:
      requestBody: { content: { application/json: { schema: { type: string, maxLength: 100000 } } } }
      responses: { "204": { description: done } }
  /n:
    post:
      requestBody: { content: { application/json: { schema: { type: object, properties: { a: { type: integer } } } } } }
      responses: { "204": { description: done } }
  /q:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { type: integer } } }
        - { name: csv, in: query, explode: false, schema: { type: array, items: { type: integer } } }
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { type: integer } } } } }
        - { name: d, in: query, style: deepObject, schema: { type: object, additionalProperties: { type: object, additionalProperties: { type: integer } } } }
        - { name: X-Ids, in: header, schema: { type: array, items: { type: integer } } }
      responses: { "204": { description: done } }
  /o:
    get:
      parameters:
        - { name: o, in: query, schema: { type: object, additionalProperties: { type: integer } } }
      responses: { "204": { description: done } }
  /f:
    post:
      requestBody: { content: { application/x-www-form-urlencoded: { schema: { type: object, properties: { qty: { type: integer, minimum: 0 } } } } } }
      responses: { "204": { description: done } }
  /r:
    get:
      parameters:
        - { name: n, in: query, schema: { type: integer, allOf: [` + strings.TrimSuffix(strings.Repeat("{ type: integer, minimum: 0 }, ", 20), ", ") + `] } }
        - { name: c, in: cookie, schema: { type: string, maxLength: 4 } }
      responses: { "204": { description: done } }
`
}

// zeros gives n zeros joined by sep.
func zeros(n int, sep string) string { return strings.TrimSuffix(strings.Repeat("0"+sep, n), sep) }

// fill gives a JSON array of item, as many as fit into size bytes.
func fill(item string, size int) string {
	var sb strings.Builder
	sb.WriteString("[" + item)
	for sb.Len()+len(item)+2 <= size {
		sb.WriteString("," + item)
	}
	sb.WriteByte(']')
	return sb.String()
}

// ipv6 is a common pattern for an IPv6 address, of 967 instructions, and
// ipv6YAML the same in a double-quoted YAML string.
const ipv6 = `^(([0-9a-fA-F]{1,4}:){7,7}[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,7}:|([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}|([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}|([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}|([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:((:[0-9a-fA-F]{1,4}){1,6})|:((:[0-9a-fA-F]{1,4}){1,7}|:)|fe80:(:[0-9a-fA-F]{0,4}){0,4}%[0-9a-zA-Z]{1,}|::(ffff(:0{1,4}){0,1}:){0,1}((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])|([0-9a-fA-F]{1,4}:){1,4}:((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9]))$`

var ipv6YAML = strings.ReplaceAll(ipv6, `\`, `\\`)

// chainDoc makes a document whose operation refers to L0, with n levels of
// a schema whose allOf refers to the next level once, and the schema below
// the last level: a chain of 2n+1 schemas on one value.
func chainDoc(version, operation, last string, n int) string {
	return diamondDoc(version, operation, `{ allOf: [ { $ref: "#/components/schemas/L%[2]d" } ] }`, last, n)
}

// A request whose check would meet more schemas than the bound is
// request_too_complex with the rule schemas: the parameters by what the keys
// and items that the request sends can meet, before the library checks them
// (spec 010, Memory). The test lowers the bound to ten. The body has a bound
// of its own (TestCheckBodyWork).
func TestCheckSchemas(t *testing.T) {
	defer func(p int64) { maxParameterSchemas = p }(maxParameterSchemas)
	maxParameterSchemas = 10
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "")
		names := func(n int) string {
			var q []string
			for i := range n {
				q = append(q, fmt.Sprintf("n%d=0", i))
			}
			return strings.Join(q, "&")
		}
		deep := func(n int) string {
			var q []string
			for i := range n {
				q = append(q, fmt.Sprintf("d[a][b%d]=0", i))
			}
			return strings.Join(q, "&")
		}
		for _, cc := range []struct {
			name string
			r    Request
			want string
		}{
			{"nine query items", get("/q?ids=" + zeros(9, "&ids=")), "pass"},
			{"ten query items", get("/q?ids=" + zeros(10, "&ids=")), "request_too_complex query ids: schemas"},
			{"nine items in one value", get("/q?csv=" + zeros(9, ",")), "pass"},
			{"ten items in one value", get("/q?csv=" + zeros(10, ",")), "request_too_complex query csv: schemas"},
			{"nine items of a content parameter", get("/q?f=" + url.QueryEscape("["+zeros(9, ",")+"]")), "pass"},
			{"ten items of a content parameter", get("/q?f=" + url.QueryEscape("["+zeros(10, ",")+"]")), "request_too_complex query f: schemas"},
			// The object, its key a and the keys below it, and each name
			// of an object once more for the schema of the object, whose
			// check sorts the names.
			{"three keys of a deepObject", get("/q?" + deep(3)), "pass"},
			{"four keys of a deepObject", get("/q?" + deep(4)), "request_too_complex query d: schemas"},
			{"nine header items", get("/q", "x-ids", zeros(9, ",")), "pass"},
			{"ten header items", get("/q", "x-ids", zeros(10, ",")), "request_too_complex header X-Ids: schemas"},
			{"four names of an exploded object", get("/o?" + names(4)), "pass"},
			{"five names of an exploded object", get("/o?" + names(5)), "request_too_complex query o: schemas"},
			// The parameters of a request share the bound.
			{"two parameters", get("/q?ids=" + zeros(5, "&ids=") + "&csv=" + zeros(3, ",")), "pass"},
			{"two parameters above the bound", get("/q?ids=" + zeros(5, "&ids=") + "&csv=" + zeros(4, ",")), "request_too_complex query csv: schemas"},
		} {
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
	}
}

// Under rules.repeated: allow, each check of a parameter sent more than
// once counts on the one schema budget of the request, and each check
// after the first counts one unit more for each name of the query (spec
// 010, Parameters). The schema of n meets 21 schemas for each value, so
// one value passes and 5,000 values together pass the budget.
func TestCheckSchemasRepeated(t *testing.T) {
	defer func(p int64) { maxParameterSchemas = p }(maxParameterSchemas)
	n := func(k int) Request { return get("/r?n=" + zeros(k, "&n=")) }
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "").With(Options{AllowRepeated: true})
		// The schemas that one check meets.
		var one int64
		for maxParameterSchemas = 1; one == 0; maxParameterSchemas++ {
			switch _, got := outcome(t, c, n(1)); {
			case got == "pass":
				one = maxParameterSchemas
			case maxParameterSchemas == 1000:
				t.Fatalf("%s, one value: %s", version, got)
			}
		}
		t.Logf("%s: one check meets %d schemas", version, one)
		for _, cc := range []struct {
			name   string
			budget int64
			r      Request
			want   string
		}{
			{"three checks within the budget", 3*one + 2, n(3), "pass"},
			{"three checks one above it", 3*one + 1, n(3), "request_too_complex query n: schemas"},
			{"each check alone within it", one, n(3), "request_too_complex query n: schemas"},
			{"one value", 100_000, n(1), "pass"},
			{"5,000 values", 100_000, n(5000), "request_too_complex query n: schemas"},
		} {
			maxParameterSchemas = cc.budget
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
		// A cookie sent k times among m cookies: each check after the
		// first counts m units, because set writes the Cookie header
		// again from all m cookies. 3,000 cookies of one name would
		// otherwise make 3,000 checks of 3,000 cookies each, 9 million
		// steps, for about 9,000 units.
		cookies := func(k int, others ...string) Request {
			line := strings.TrimSuffix(strings.Repeat("c=a; ", k), "; ")
			for _, o := range others {
				line += "; " + o
			}
			return get("/r", "Cookie", line)
		}
		var oneCookie int64
		for maxParameterSchemas = 1; oneCookie == 0; maxParameterSchemas++ {
			switch _, got := outcome(t, c, cookies(1)); {
			case got == "pass":
				oneCookie = maxParameterSchemas
			case maxParameterSchemas == 1000:
				t.Fatalf("%s, one cookie: %s", version, got)
			}
		}
		for _, cc := range []struct {
			name   string
			budget int64
			r      Request
			want   string
		}{
			{"three checks of five cookies within the budget", 3*oneCookie + 2*5, cookies(3, "x=1", "y=2"), "pass"},
			{"three checks of five cookies one above it", 3*oneCookie + 2*5 - 1, cookies(3, "x=1", "y=2"), "request_too_complex cookie c: schemas"},
			{"3,000 cookies of one name", 100_000, cookies(3000), "request_too_complex cookie c: schemas"},
		} {
			maxParameterSchemas = cc.budget
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
	}
}

// The check of a body may do bodyWorkFloor units of work, and
// bodyWorkPerValue more for each value that the scan counts and for each
// 16 bytes of the body (spec 010, Memory). The test lowers them. [0,…] of n
// items costs 2n+1 units: the array, the walk of its items, and each item.
// A string that maxLength reads costs one unit for each 16 bytes.
func TestCheckBodyWork(t *testing.T) {
	defer func(f, p int64) { bodyWorkFloor, bodyWorkPerValue = f, p }(bodyWorkFloor, bodyWorkPerValue)
	thousand := post("/b", "["+zeros(1000, ",")+"]")        // 2,001 units, 1,002 values, 2,001 bytes
	long := post("/s", `"`+strings.Repeat("a", 16_000)+`"`) // 1,001 units, 1 value, 16,002 bytes
	// 1,006 units: the object, the one name that properties looks up, the
	// 1,000 names that nameCase walks, and the 290 bytes of the 100 names
	// of up to three bytes that it folds, one for each 64.
	var names []string
	for i := range 1000 {
		names = append(names, `"n`+strconv.Itoa(i)+`":1`)
	}
	wide := post("/n", "{"+strings.Join(names, ",")+"}")
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "")
		for _, cc := range []struct {
			name       string
			floor, per int64
			r          Request
			want       string
		}{
			{"nine items within the floor", 20, 0, post("/b", "["+zeros(9, ",")+"]"), "pass"},
			{"ten items above it", 20, 0, post("/b", "["+zeros(10, ",")+"]"), "request_too_complex body: schemas"},
			{"two units for each value", 0, 2, thousand, "pass"},
			{"one unit for each value", 0, 1, thousand, "request_too_complex body: schemas"},
			{"a string, by its bytes", 0, 2, long, "pass"},
			{"a string within the floor", 1001, 0, long, "pass"},
			{"a string above it", 1000, 0, long, "request_too_complex body: schemas"},
			{"an object, by its names", 1006, 0, wide, "pass"},
			{"an object above it", 1005, 0, wide, "request_too_complex body: schemas"},
		} {
			bodyWorkFloor, bodyWorkPerValue = cc.floor, cc.per
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
	}
}

// Under rules.repeated: allow, the objects of a form count on its one work
// bound, and each check after the first counts one unit for each pair and
// each 16 bytes of the body, which its object reads again (spec 010, A
// name twice). This needs the eighth change in third_party/jsonschema.
func TestCheckBodyWorkRepeated(t *testing.T) {
	defer func(f, p int64) { bodyWorkFloor, bodyWorkPerValue = f, p }(bodyWorkFloor, bodyWorkPerValue)
	var others []string
	for i := range 5000 {
		others = append(others, "x"+strconv.Itoa(i)+"=1")
	}
	wide := form("/f", strings.Repeat("qty=1&", 5000)+strings.Join(others, "&"))
	long := form("/f", strings.Repeat("qty=1&", 1000)+"note="+strings.Repeat("a", 7<<20))
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, schemasDoc(version), "").With(Options{AllowRepeated: true})
		bodyWorkPerValue = 0
		// The units of one check.
		var one int64
		for bodyWorkFloor = 1; one == 0; bodyWorkFloor++ {
			switch _, got := outcome(t, c, form("/f", "qty=1")); {
			case got == "pass":
				one = bodyWorkFloor
			case bodyWorkFloor == 1000:
				t.Fatalf("%s, one value: %s", version, got)
			}
		}
		// qty=1&qty=2: two checks, and 2 pairs read again.
		twice := form("/f", "qty=1&qty=2")
		for _, cc := range []struct {
			name       string
			floor, per int64
			r          Request
			want       string
		}{
			{"two checks within the bound", 2*one + 2, 0, twice, "pass"},
			{"two checks one above it", 2*one + 1, 0, twice, "request_too_complex body: schemas"},
			{"each check alone within it", one, 0, twice, "request_too_complex body: schemas"},
			{"one name 5,000 times next to 5,000 other names", 5_000_000, 16, wide, "request_too_complex body: schemas"},
			{"one name 1,000 times next to a value of 7 MB", 5_000_000, 16, long, "request_too_complex body: schemas"},
			{"one name 20 times next to a value of 7 MB", 5_000_000, 16, form("/f", strings.Repeat("qty=1&", 20)+"note="+strings.Repeat("a", 7<<20)), "pass"},
		} {
			bodyWorkFloor, bodyWorkPerValue = cc.floor, cc.per
			if _, got := outcome(t, c, cc.r); got != cc.want {
				t.Errorf("%s, %s: %s, want %s", version, cc.name, got, cc.want)
			}
		}
		// Without the switch, the second qty is repeated.
		bodyWorkFloor, bodyWorkPerValue = 5_000_000, 16
		if _, got := outcome(t, c.With(Options{}), wide); got != "request_invalid body /qty: repeated" {
			t.Errorf("%s, without the switch: %s", version, got)
		}
	}
}

// A oneOf of objects that a property with an enum tells apart, the usual
// tagged union of both versions, stays below the bound for each value up
// to the maximum of the bound: each member that does not apply stops at its
// tag (spec 010, Memory). The body chooses the last of 20 members, so
// the check meets all of them before the match; 3.1 adds
// unevaluatedProperties, which copies the names for each member. The 3.1
// body needs 17.6 units per value, and the bound gives it 19; with 12 units
// per value, it gave 14.
func TestCheckBodyWorkTaggedUnion(t *testing.T) {
	defer func(f int64) { bodyWorkFloor = f }(bodyWorkFloor)
	bodyWorkFloor = 0
	var branches []string
	for k := range 20 {
		branches = append(branches, fmt.Sprintf(`{ type: object, required: [t], properties: { t: { type: string, enum: [k%d] }, a: { type: integer }, b: { type: integer }, c: { type: integer }, d: { type: integer }, e: { type: integer }, f: { type: integer }, g: { type: integer }, h: { type: integer }, i: { type: integer } } }`, k))
	}
	item := `{"t":"k19","a":7,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9}`
	body := post("/b", "["+strings.TrimSuffix(strings.Repeat(item+",", 300), ",")+"]")
	for _, version := range []string{"3.0.3", "3.1.0"} {
		items := "{ oneOf: [ " + strings.Join(branches, ", ") + " ] }"
		if version == "3.1.0" {
			items = "{ oneOf: [ " + strings.Join(branches, ", ") + " ], unevaluatedProperties: false }"
		}
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: `+items+` } } } }
      responses: { "204": { description: done } }
`, "")
		if _, got := outcome(t, c, body); got != "pass" {
			t.Errorf("%s: %s, want pass", version, got)
		}
	}
}

// The bound counts the values of a body as the scan does.
func TestScanValues(t *testing.T) {
	for _, body := range []string{`0`, `"a"`, `[]`, `{}`, `[0,[1,{}],{"a":null}]`, `{"a":{"b":[true,false]},"c":"x"}`} {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		want, _ := ScanJSON([]byte(body))
		if got := scanValues(v); got != want {
			t.Errorf("%s: %d values, ScanJSON counts %d", body, got, want)
		}
	}
}

// timeLimit is the time limit of the example configuration (spec 010,
// timeout: 5s). A check whose bound ends it must end before it.
const timeLimit = 5 * time.Second

// hangGuard ends a check that the bound does not end. It is far beyond
// what any check of the time tests takes, so it never decides a verdict.
const hangGuard = 60 * time.Second

// lateBar is how long any check may run on after its deadline (lateness).
const lateBar = bar(100 * time.Millisecond)

// timeRatio is how many times as long as the million items of the same
// run, the reference (millionItems), a check of TestCheckSchemasTime may
// take (spec 010, Memory). The speed of the runner cancels out of the
// ratio, and a weight that is too low still breaks it. On the wall clock
// the costliest check took 1.3 times the reference natively, 1.3 to 2.0
// times as an amd64 binary under Rosetta on two CPUs next to the tests of
// the other packages, and 3.05 times once under a heavier load (tested,
// 2026-12-30). Four times is about the margin of 1.5 s before the time
// limit that the test had on an Apple M4, where the reference took 0.82 s.
const timeRatio = 4

// paramRatio is how many times as long as the reference a check of
// parameters in TestCheckSchemasTime may take. The slowest, 99 items of a
// content parameter against a chain of 1,000 levels, took 0.05 to 0.12
// times, about 80 ms; before, the bar was 500 ms (tested, 2026-12-30).
const paramRatio = 0.5

// span is the time that a run took, on the wall clock and in the CPU
// time of the test process. CPU time does not count the time the process
// waits for a CPU, but it counts the collector on every CPU.
type span struct{ wall, cpu time.Duration }

// timed runs f and gives the span it took. Where either read of the CPU
// time gives 0, the span has a CPU time of 0, and the wall clock decides.
func timed(f func()) span {
	cpu, start := cpuTime(), time.Now()
	f()
	wall, end := time.Since(start), cpuTime()
	if cpu == 0 || end == 0 {
		return span{wall, 0}
	}
	return span{wall, end - cpu}
}

// ratio gives how many times as long as ref s took: the lower ratio of
// the wall clock and of CPU time. A load that comes and goes raises only
// the first, and a weight that is too low raises both.
func (s span) ratio(ref span) float64 {
	r := float64(s.wall) / float64(max(ref.wall, 1))
	if s.cpu > 0 && ref.cpu > 0 {
		r = min(r, float64(s.cpu)/float64(ref.cpu))
	}
	return r
}

// lower gives what a bar on time counts: the lower of the wall clock and
// CPU time. A CPU time of 0, unread or below its resolution, leaves the
// wall clock.
func (s span) lower() time.Duration {
	if s.cpu <= 0 {
		return s.wall
	}
	return min(s.wall, s.cpu)
}

// String gives the span for the log.
func (s span) String() string {
	return fmt.Sprintf("%v (CPU %v)", s.wall.Round(time.Millisecond), s.cpu.Round(time.Millisecond))
}

// checkTimed checks r within the hang guard, and gives the verdict and the
// span it took.
func checkTimed(t *testing.T, c *Checker, r Request) (string, span) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	var got string
	took := timed(func() { _, got = outcomeIn(t, ctx, c, r) })
	return got, took
}

// bestRatio checks r within the hang guard and gives the verdict and how
// many times as long as the reference it took. A check above most runs up
// to twice more, each time right after a new run of the reference, so
// that a load that comes and goes meets both, and the best ratio counts,
// as the memory tests keep the lowest peak. Each try must give the same
// verdict.
func bestRatio(t *testing.T, c *Checker, r Request, ref *reference, most float64) (string, float64) {
	t.Helper()
	got, took := checkTimed(t, c, r)
	best := took.ratio(ref.last)
	for try := 1; try < 3 && best > most; try++ {
		ref.run()
		again, d := checkTimed(t, c, r)
		if again != got {
			t.Errorf("%s %s: %s, then %s", r.Method, r.Path, got, again)
		}
		best = min(best, d.ratio(ref.last))
	}
	return got, best
}

// reference is the reference of the time tests: a body of a million items
// against 12 levels of allOf, which the maximum of the bound ends
// (TestCheckBodyWorkMax pins the maximum), and the span of its last run.
type reference struct {
	t       *testing.T
	version string
	c       *Checker
	r       Request
	last    span
}

// millionItems builds the reference of version and runs it once.
func millionItems(t *testing.T, version string) *reference {
	t.Helper()
	items := strings.Replace(bodyL0, `schema: { $ref: "#/components/schemas/L0" }`, `schema: { type: array, items: { $ref: "#/components/schemas/L0" } }`, 1)
	ref := &reference{t: t, version: version, c: checkerOf(t, diamondDoc(version, items, allOfLevel, "{ type: integer }", 12), ""), r: post("/b", "["+zeros(1_000_000, ",")+"]")}
	ref.run()
	return ref
}

// run checks the million items again and keeps the span.
func (ref *reference) run() {
	ref.t.Helper()
	got, took := checkTimed(ref.t, ref.c, ref.r)
	if got != "request_too_complex body: schemas" {
		ref.t.Fatalf("%s, a body of a million items: %s, want request_too_complex body: schemas", ref.version, got)
	}
	ref.t.Logf("%s, a body of a million items, the reference: %v", ref.version, took)
	ref.last = took
}

// lateBy gives the verdict of a check against the deadline of ctx, and how
// long it ran on after the deadline, on the wall clock and in CPU time. A
// check that ends before the deadline is not late. Where either read of
// the CPU time gives 0, the CPU time counts as the wall clock.
func lateBy(t *testing.T, ctx context.Context, c *Checker, r Request) (string, span) {
	t.Helper()
	deadline, _ := ctx.Deadline()
	cpuAtDeadline := make(chan time.Duration, 1)
	go func() {
		<-ctx.Done()
		cpuAtDeadline <- cpuTime()
	}()
	_, got := outcomeIn(t, ctx, c, r)
	end, cpu := time.Now(), cpuTime()
	if ctx.Err() == nil {
		return got, span{}
	}
	late := span{wall: max(end.Sub(deadline), 0)}
	if at := <-cpuAtDeadline; cpu == 0 || at == 0 {
		late.cpu = late.wall
	} else {
		late.cpu = max(cpu-at, 0)
	}
	return got, late
}

// lateness is how long a check may run on after its deadline: 0.1 s on the
// Apple M4 (lateBar), or an eighth of the reference where that is longer,
// on the wall clock or in CPU time (spec 010, Memory).
func lateness(late, ref span) bool {
	if late.wall <= ref.wall/8 || ref.cpu > 0 && late.cpu <= ref.cpu/8 {
		return true
	}
	least := late.wall
	if ref.cpu > 0 {
		least = min(least, late.cpu)
	}
	return lateBar.allows(least)
}

// The bounds end, well within the time limit, the requests that a document
// which loads can make costly (spec 010, Memory), and a body whose values
// each meet a schema once at most passes. Each check runs within the hang
// guard, so that time never decides its verdict, and must give its verdict
// exactly. It may take at most timeRatio times the million items of its
// version. The costly bodies:
//   - many values that each meet a diamond of 8,191 schemas, which took
//     1.5 s for 1,000 items and would take about 25 minutes for a million;
//   - a schema that meets itself twice below a property, which doubled the
//     time with each level of 30;
//   - a diamond above an object of many names or an array of many items,
//     whose every visit walks or hashes them all: 100,000 names took 14.6 s
//     against 11 levels, and 500,000 items 19.4 s;
//   - an anyOf whose first member meets the bound and whose second passes:
//     if the bound let later schemas pass, 20,000 items took 38.8 s;
//   - a long string against many patterned schemas;
//   - a oneOf or an anyOf of 1,000 members, each of which copies the names
//     or items of a large value for unevaluatedProperties or
//     unevaluatedItems: once the bound was spent, the members after it
//     still copied them, and 400,000 names took 41 s;
//   - a string of 8 MB against maxLength and a pattern, which went on to
//     match the pattern for 18 s after maxLength had failed;
//   - a not that turns the failure of its member into a pass, after which
//     unevaluatedItems sorted 4 million items for 0.27 s after the time
//     limit;
//   - the attacks of the third to the seventh round, which ended at the
//     time limit or up to 1 s after it before the bound had a maximum: 8 MB
//     of [1,...] against an anyOf of ten strings and an integer, 690,000
//     names that required looks up below 12 levels of allOf, and in 3.1 a
//     dependentRequired of 120,000 names in 2.6 million objects, 4 million
//     items against contains, behind a not or an if, 690,000 names behind
//     a not, and 880,000 names against 33 patterns;
//   - the attacks of the eighth round, whose kinds of work counted fewer
//     units than their time: 600 items against a chain of 2,000 levels of
//     allOf, 8 MB of names in Cyrillic against 200 schemas that fold them,
//     and 8 MB of tiny numbers against ten multipleOf, which took 7 s,
//     18 s and 2.5 s.
//
// The parameters are refused by Cost before the library checks them, which
// took 1.2 to 2.4 s for 1,000 ids, or pass as fast near the bound. Only
// two checks run against a deadline, the time limit: one whose bound is
// out of reach, and a match that the bound does not stop. Each must end
// within 0.1 s after it.
func TestCheckSchemasTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	defer func(f, m int64) { bodyWorkFloor, bodyWorkMax = f, m }(bodyWorkFloor, bodyWorkMax)
	arrayOf := func(doc string) string {
		return strings.Replace(doc, `schema: { $ref: "#/components/schemas/L0" }`, `schema: { type: array, items: { $ref: "#/components/schemas/L0" } }`, 1)
	}
	names := func(n int) string {
		var sb strings.Builder
		sb.WriteByte('{')
		for i := range n {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `"k%d":0`, i)
		}
		return sb.String() + "}"
	}
	numbers := func(n int) string {
		var sb strings.Builder
		sb.WriteByte('[')
		for i := range n {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(i))
		}
		return sb.String() + "]"
	}
	var refs []string
	for range 600 {
		refs = append(refs, `{ $ref: "#/components/schemas/U" }`)
	}
	// A pattern counts the steps of its match: the patterns of real
	// documents pass on 8 MB, and a costly match stops once it has spent
	// the bound. a{0,1000}$ took 8.1 s on 1 MiB and 69 to 78 s on 8 MiB,
	// [A-Za-z0-9._-]{1,255}$ 18 s on 8 MiB, before patterns counted.
	letters := strings.Repeat("a", 8<<20)
	record := `{"id":"3fa85f64-5717-4562-b3fc-2c963f66afa6","code":"invoice","email":"jane.doe@example.com",` +
		`"iban":"DE89370400440532013000123456789012","note":"` + strings.Repeat("x", 255) + `","n":"1234567890"}`
	records := fill(record, 8<<20)
	// The attacks of the sixth round, which counted a pattern by its
	// program before the match (spec 010, Memory). A pattern of 2 million
	// instructions near Go's largest held a CPU for 9.4 s with a body of
	// 642 bytes, 40 s with 7.7 MB and 1 min 51 s with 7.8 MB. The zeros
	// and the unread string raise the bound.
	huge := strings.Repeat(`(?:\\pL?){1000}`, 1000) + "y"
	a4 := `{"s":"` + letters[:4_100_000] + `","z":[` + zeros(2_100_000, ",") + `]}`
	unread77 := `{"s":"` + letters[:2_680] + `","f":"` + strings.Repeat("x", 6_000_000) + `","z":[` + zeros(850_000, ",") + `]}`
	unread78 := `{"s":"` + letters[:7_370] + `","z":[` + zeros(3_900_000, ",") + `]}`
	// Bodies of real patterns that the count by program refused from 1 to
	// 4.5 MB.
	notes := fill(`"`+strings.Repeat("x", 255)+`"`, 8<<20)
	comments := fill(`{"id":"3fa85f64-5717-4562-b3fc-2c963f66afa6","comment":"`+strings.Repeat("c", 200)+`"}`, 8<<20)
	texts := fill(`"`+strings.Repeat("t", 350)+`"`, 8<<20)
	// A search for the literal prefix of a pattern reads the string without
	// a step of a machine: before the search counted, each of 2,000 such
	// patterns read 8 MiB for 3.1 ms, 6.2 s in all, past the time limit.
	var literals []string
	for i := range 2000 {
		literals = append(literals, fmt.Sprintf(`{ pattern: "xy%d" }`, i))
	}
	alphabet := strings.Repeat("abcdefghijklmnopqrstuvwxy", (8<<20)/25)
	address := `"2001:0db8:85a3:0000:0000:8a2e:0370:7334"`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		head := "openapi: " + version + "\ninfo: { title: t, version: \"1\" }\npaths:\n"
		items := arrayOf(bodyL0) + `  /q:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { $ref: "#/components/schemas/L0" } } }
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/L0" } } } } }
      responses: { "204": { description: done } }
`
		diamond := checkerOf(t, diamondDoc(version, items, allOfLevel, "{ type: integer }", 12), "")
		twice := checkerOf(t, head+bodyL0+`components:
  schemas:
    L0: { allOf: [ { type: object, properties: { c: { $ref: "#/components/schemas/L0" } } }, { type: object, properties: { c: { $ref: "#/components/schemas/L0" } } } ] }
`, "")
		withX := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: object, properties: { x: { type: integer } } }", 11), "")
		object := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: object }", 12), "")
		patterned := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, `{ type: string, pattern: "^[a-z]+$" }`, 12), "")
		either := checkerOf(t, strings.Replace(diamondDoc(version, bodyL0, allOfLevel, "{ type: integer }", 12), `schema: { $ref: "#/components/schemas/L0" }`,
			`schema: { type: array, items: { anyOf: [ { $ref: "#/components/schemas/L0" }, {} ] } }`, 1), "")
		plain := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: object, properties: { a: { type: integer } } } } } } }
      responses: { "204": { description: done } }
`, "")
		var members []string
		for i := range 100_000 {
			members = append(members, strconv.Itoa(i))
		}
		enum := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: integer, enum: [ `+strings.Join(members, ", ")+` ] } } } } }
      responses: { "204": { description: done } }
`, "")
		uniqueStrings := "{ type: array, items: { type: string }, uniqueItems: true }"
		uniqueDiamond := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, uniqueStrings, 11), "")
		uniqueOnce := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, uniqueStrings, 0), "")
		var similar []string
		for i := range 20 {
			similar = append(similar, `"`+strings.Repeat("a", 400_000)+fmt.Sprintf("%08d", i)+`"`)
		}
		capped := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, maxLength: 255, pattern: "[A-Za-z0-9._-]{1,255}$" } } } }
      responses: { "204": { description: done } }
`, "")
		// objectOf gives a body schema of an object whose property s has
		// the pattern, and itemsOf one of an array of items with the
		// schema.
		objectOf := func(pattern string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, properties: { s: { type: string, pattern: "`+pattern+`" } } } } } }
      responses: { "204": { description: done } }
`, "")
		}
		itemsOf := func(schema string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: `+schema+` } } } }
      responses: { "204": { description: done } }
`, "")
		}
		searches := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, anyOf: [ `+strings.Join(literals, ", ")+` ] } } } }
      responses: { "204": { description: done } }
`, "")
		stringOf := func(pattern string) *Checker {
			return checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: string, pattern: "`+pattern+`" } } } }
      responses: { "204": { description: done } }
`, "")
		}
		real := checkerOf(t, head+`  /b:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items:
                type: object
                properties:
                  id: { type: string, pattern: "^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$" }
                  code: { type: string, pattern: "^[a-z]+$" }
                  email: { type: string, pattern: "^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$" }
                  iban: { type: string, pattern: "^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}$" }
                  note: { type: string, pattern: ".{1,255}" }
                  n: { type: string, pattern: "^\\d{1,10}$" }
      responses: { "204": { description: done } }
`, "")
		// bodyOf gives a checker of a body with the schema, whose $ref L0
		// leads to 12 levels of allOf above leaf.
		bodyOf := func(schema, leaf string) *Checker {
			return checkerOf(t, diamondDoc(version, `  /b:
    post:
      requestBody: { content: { application/json: { schema: `+schema+` } } }
      responses: { "204": { description: done } }
`, allOfLevel, leaf, 12), "")
		}
		// Each schema of a chain on one value walks the scopes above it
		// for its check of cycles: 600 items against 2,000 levels passed
		// after 7 s.
		chain := checkerOf(t, chainDoc(version, arrayOf(bodyL0), "{ type: integer }", 2000), "")
		// nameCase folds each name of up to three times the longest name
		// that it declares, a letter of Cyrillic through the tables of
		// Unicode: 8 MB of such names against 200 members passed after 18 s.
		var declare []string
		for range 200 {
			declare = append(declare, `{ properties: { "`+strings.Repeat("Ж", 100)+`": {} } }`)
		}
		folded := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, allOf: [ `+strings.Join(declare, ", ")+` ] } } } }
      responses: { "204": { description: done } }
`, "")
		var cyrillic strings.Builder
		cyrillic.WriteByte('{')
		for i := range 13_979 {
			if i > 0 {
				cyrillic.WriteByte(',')
			}
			fmt.Fprintf(&cyrillic, `"%s%07d":0`, strings.Repeat("ж", 296), i)
		}
		cyrillic.WriteByte('}')
		// An enum compares the numbers of an array with those of its
		// members: 8 MB of 1e-300 passed after 9.4 s.
		var arrays []string
		for i := range 10 {
			arrays = append(arrays, "["+strings.Repeat("1e-300, ", 100)+strconv.Itoa(2*i)+"]")
		}
		var tenStrings, required []string
		for range 10 {
			tenStrings = append(tenStrings, "{ type: string }")
		}
		for i := range 690_000 {
			required = append(required, "k"+strconv.Itoa(i))
		}
		ones := "[" + strings.Repeat("1,", 3_999_999) + "1]"
		zeros4 := "[" + zeros(4_000_000, ",") + "]"
		const tooComplex = "request_too_complex body: schemas"
		cases := []struct {
			name string
			c    *Checker
			r    Request
			want string
		}{
			{"a body of one item", diamond, post("/b", "[0]"), "pass"},
			{"a body nested 30 levels", twice, post("/b", strings.Repeat(`{"c":`, 30)+"{}"+strings.Repeat("}", 30)), tooComplex},
			{"100,000 names against 11 levels above a property", withX, post("/b", names(100_000)), tooComplex},
			{"400,000 names against 11 levels above a property", withX, post("/b", names(400_000)), tooComplex},
			{"100,000 names against 12 levels above an object", object, post("/b", names(100_000)), "pass"},
			{"a string of 1 MB against 4,096 patterns", patterned, post("/b", `"`+strings.Repeat("a", 1<<20)+`"`), tooComplex},
			{"20,000 items against anyOf of the bound and a pass", either, post("/b", "["+zeros(20_000, ",")+"]"), tooComplex},
			{"8 MB of a million small objects", plain, post("/b", "["+strings.TrimSuffix(strings.Repeat(`{"a":1},`, 1<<20), ",")+"]"), "pass"},
			// An enum looks a number up: comparing each with 100,000
			// members took 31 s for 1,100 numbers.
			{"300 numbers against an enum of 100,000", enum, post("/b", "["+strings.TrimSuffix(strings.Repeat("99999,", 300), ",")+"]"), "pass"},
			// A name counts its bytes where a keyword hashes it; nameCase
			// folded an 8 MB name at each schema.
			{"a name of 8 MB against 11 levels above a property", withX, post("/b", `{"`+strings.Repeat("a", 8<<20)+`":0}`), tooComplex},
			// uniqueItems counts the bytes of the strings it compares.
			{"20 strings of 400 KB against 11 levels of uniqueItems", uniqueDiamond, post("/b", "["+strings.Join(similar, ",")+"]"), tooComplex},
			{"20 strings of 400 KB against uniqueItems", uniqueOnce, post("/b", "["+strings.Join(similar, ",")+"]"), "pass"},
			// A pattern does not run once maxLength has failed.
			{"a string of 8 MB against maxLength and a pattern", capped, post("/b", `"`+letters+`"`), "request_invalid body: maxLength"},
			{"8 MB of records against the patterns of real documents", real, post("/b", records), "pass"},
			{"a string of 8 MB against ^[a-z]+$", stringOf("^[a-z]+$"), post("/b", `"`+letters[2:]+`"`), "pass"},
			{"a string of 1 MiB against a{0,1000}$", stringOf("a{0,1000}$"), post("/b", `"`+letters[:1<<20]+`"`), tooComplex},
			{"a string of 8 MiB against a{0,1000}$", stringOf("a{0,1000}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against [A-Za-z0-9._-]{1,255}$", stringOf("[A-Za-z0-9._-]{1,255}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 640 bytes against 2 million instructions", stringOf(huge), post("/b", `"`+letters[:640]+`"`), tooComplex},
			{"a{0,1000}$ on 4.1 MB next to 2.1 million zeros", objectOf("a{0,1000}$"), post("/b", a4), tooComplex},
			{"2,680 bytes against 2 million instructions in 7.7 MB", objectOf(huge), post("/b", unread77), tooComplex},
			{"7,370 bytes against 2 million instructions in 7.8 MB", objectOf(huge), post("/b", unread78), tooComplex},
			{"a string of 8 MiB against [a-z]{1,171}$", stringOf("[a-z]{1,171}$"), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against [\\p{L} .'-]{1,171}$", stringOf(`[\\p{L} .'-]{1,171}$`), post("/b", `"`+letters+`"`), tooComplex},
			{"a string of 8 MiB against anyOf of 2,000 literal patterns", searches, post("/b", `"`+alphabet+`"`), tooComplex},
			{"8 MB of 255 characters against .{1,255}", itemsOf(`{ type: string, pattern: ".{1,255}" }`), post("/b", notes), "pass"},
			{"8 MB of comments of 200 characters against ^.{0,1000}$", itemsOf(`{ type: object, properties: { id: { type: string, format: uuid }, comment: { type: string, pattern: "^.{0,1000}$" } } }`), post("/b", comments), "pass"},
			{"8 MB of texts of 350 characters against ^.{1,350}$", itemsOf(`{ type: string, pattern: "^.{1,350}$" }`), post("/b", texts), "pass"},
			{"2 MB of IPv6 addresses", itemsOf(`{ type: string, pattern: "` + ipv6YAML + `" }`), post("/b", fill(address, 2<<20)), "pass"},
			// An address takes 1,000 steps, 125 units, and the bound
			// gives it about 59: from 3.05 MB, the addresses are refused.
			{"8 MB of IPv6 addresses", itemsOf(`{ type: string, pattern: "` + ipv6YAML + `" }`), post("/b", fill(address, 8<<20)), tooComplex},
			// Each member builds an error for an item; the check ended at
			// the time limit before the bound had a maximum.
			{"8 MB of [1,...] against an anyOf of ten strings and an integer", itemsOf(`{ anyOf: [ ` + strings.Join(tenStrings, ", ") + `, { type: integer } ] }`), post("/b", ones), tooComplex},
			{"690,000 names against 12 levels above required", bodyOf(`{ $ref: "#/components/schemas/L0" }`, `{ type: object, required: [ `+strings.Join(required, ", ")+` ] }`), post("/b", names(690_000)), tooComplex},
			{"600 items against a chain of 2,000 levels of allOf", chain, post("/b", "["+zeros(600, ",")+"]"), tooComplex},
			{"8 MB of names in Cyrillic against 200 schemas that fold them", folded, post("/b", cyrillic.String()), tooComplex},
			{"8 MB of arrays of 1e-300 against an enum of such arrays", itemsOf(`{ enum: [ ` + strings.Join(arrays, ", ") + ` ] }`), post("/b", fill("["+strings.Repeat("1e-300,", 100)+"18]", 8<<20)), "pass"},
			// A number read exactly counts by the size of its exponent:
			// these took 2.5 s with four units for each read.
			{"8 MB of 1.2345678901234567e-300 against 10 multipleOf of 1e-316", itemsOf(`{ allOf: [ ` + strings.TrimSuffix(strings.Repeat("{ multipleOf: 1e-316 }, ", 10), ", ") + ` ] }`), post("/b", fill("1.2345678901234567e-300", 8<<20)), tooComplex},
			// A bound that is the shortest decimal form of its float64
			// needs no exact read of an equal number.
			{"8 MB of [0,...] against minimum 0", itemsOf(`{ type: integer, minimum: 0 }`), post("/b", "["+zeros(4_000_000, ",")+"]"), "pass"},
		}
		// In 3.0 an array needs items, and 3.0 has no patternProperties.
		if version == "3.1.0" {
			var patterns []string
			for i := range 1000 {
				patterns = append(patterns, fmt.Sprintf(`"^x%d$": { type: integer }`, i))
			}
			patternNames := checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, patternProperties: { `+strings.Join(patterns, ", ")+` } } } } }
      responses: { "204": { description: done } }
`, "")
			var short strings.Builder
			short.WriteByte('{')
			for i := range 100_000 {
				if i > 0 {
					short.WriteByte(',')
				}
				fmt.Fprintf(&short, `"%s":0`, strconv.FormatInt(int64(i), 26))
			}
			short.WriteByte('}')
			unique := checkerOf(t, diamondDoc(version, bodyL0, allOfLevel, "{ type: array, uniqueItems: true }", 11), "")
			shared := checkerOf(t, head+"  /b:\n    post:\n      requestBody: { content: { application/json: { schema: { allOf: [ "+strings.Join(refs, ", ")+` ] } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    U: { type: array, uniqueItems: true }
`, "")
			// members gives a body schema whose keyword has 1,000 members,
			// with the unevaluated keyword next to it.
			members := func(keyword, member, unevaluated string) *Checker {
				var all []string
				for i := range 1000 {
					all = append(all, fmt.Sprintf(member, i))
				}
				return checkerOf(t, head+"  /b:\n    post:\n      requestBody: { content: { application/json: { schema: { "+keyword+": [ "+strings.Join(all, ", ")+" ], "+unevaluated+` } } } }
      responses: { "204": { description: done } }
`, "")
			}
			tagged := `{ type: object, required: [t], properties: { t: { const: k%d } } }`
			oneOfNames := members("oneOf", tagged, "unevaluatedProperties: { type: integer }")
			anyOfNames := members("anyOf", tagged, "unevaluatedProperties: { type: integer }")
			oneOfItems := members("oneOf", `{ type: array, prefixItems: [ { const: %d } ] }`, "unevaluatedItems: { type: integer }")
			var dependent []string
			for i := range 120_000 {
				dependent = append(dependent, fmt.Sprintf(`"m%d": [x]`, i))
			}
			cases = append(cases, []struct {
				name string
				c    *Checker
				r    Request
				want string
			}{
				{"100,000 items against 11 levels of uniqueItems", unique, post("/b", numbers(100_000)), tooComplex},
				{"500,000 items against 11 levels of uniqueItems", unique, post("/b", numbers(500_000)), tooComplex},
				{"100,000 items against 600 references to uniqueItems", shared, post("/b", numbers(100_000)), tooComplex},
				// Each pattern counts for each name, also a short one: the
				// walk counted nothing and passed after 2.3 s.
				{"100,000 short names against 1,000 patterns", patternNames, post("/b", short.String()), tooComplex},
				// Once the bound was spent, each member still copied the
				// names or items before its count failed: 400,000 names
				// took 41 s, 400,000 items 13 s.
				{"400,000 names against oneOf of 1,000 members", oneOfNames, post("/b", `{"t":"zz",`+names(400_000)[1:]), tooComplex},
				{"400,000 names against anyOf of 1,000 members", anyOfNames, post("/b", `{"t":"zz",`+names(400_000)[1:]), tooComplex},
				{"400,000 items against oneOf of 1,000 members", oneOfItems, post("/b", "[-1,"+numbers(399_999)[1:]), tooComplex},
				{"2.6 million objects against dependentRequired of 120,000 names", itemsOf(`{ type: object, dependentRequired: { ` + strings.Join(dependent, ", ") + ` } }`), post("/b", "["+strings.Repeat("{},", 2_599_999)+"{}]"), tooComplex},
				{"4 million items against contains of 12 levels", bodyOf(`{ type: array, contains: { $ref: "#/components/schemas/L0" } }`, "{ type: string }"), post("/b", zeros4), tooComplex},
				{"4 million items behind a not", bodyOf(`{ type: array, not: { items: { $ref: "#/components/schemas/L0" } }, unevaluatedItems: { type: integer } }`, "{ type: integer }"), post("/b", zeros4), tooComplex},
				{"4 million items behind an if", bodyOf(`{ type: array, if: { items: { $ref: "#/components/schemas/L0" } }, unevaluatedItems: { type: integer } }`, "{ type: integer }"), post("/b", zeros4), tooComplex},
				{"690,000 names behind a not of additionalProperties", bodyOf(`{ type: object, not: { additionalProperties: { $ref: "#/components/schemas/L0" } }, unevaluatedProperties: { type: integer } }`, "{ type: integer }"), post("/b", names(690_000)), tooComplex},
				{"4 million items behind a not of an anyOf of 30 strings", bodyOf(`{ type: array, not: { items: { anyOf: [ `+strings.Repeat("{ type: string }, ", 30)+`{ type: integer } ] } }, unevaluatedItems: { type: integer } }`, "{ type: integer }"), post("/b", ones), tooComplex},
				{"880,000 names against 33 patterns", checkerOf(t, head+`  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, patternProperties: { `+strings.Join(patterns[:33], ", ")+` } } } } }
      responses: { "204": { description: done } }
`, ""), post("/b", names(880_000)), tooComplex},
			}...)
		}
		ref := millionItems(t, version)
		for _, c := range cases {
			got, ratio := bestRatio(t, c.c, c.r, ref, timeRatio)
			t.Logf("%s, %s: %s, %.2f times the reference", version, c.name, got, ratio)
			// A check that the bound ends late is too costly.
			if got != c.want {
				t.Errorf("%s, %s: %s, want %s", version, c.name, got, c.want)
			}
			if ratio > timeRatio {
				t.Errorf("%s, %s: %.2f times the reference; want at most %d times", version, c.name, ratio, timeRatio)
			}
		}
		// A check that the bound does not end ends at the time limit, and
		// soon after it (spec 010, Memory, and lateness); the test puts the
		// bound and its maximum out of reach. In 3.1 a not turns the failure of its member into a
		// pass, and unevaluatedItems sorted the items that were left after
		// the end.
		if version == "3.1.0" {
			behindNot := checkerOf(t, diamondDoc(version, strings.Replace(bodyL0, `schema: { $ref: "#/components/schemas/L0" }`,
				`schema: { type: array, not: { items: { $ref: "#/components/schemas/L0" } }, unevaluatedItems: { type: integer } }`, 1), allOfLevel, "{ type: integer }", 12), "")
			floor, most := bodyWorkFloor, bodyWorkMax
			bodyWorkFloor, bodyWorkMax = 1<<50, 1<<50
			ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
			got, late := lateBy(t, ctx, behindNot, post("/b", zeros4))
			cancel()
			bodyWorkFloor, bodyWorkMax = floor, most
			t.Logf("%s, 4 million items behind a not: %s, %v after the time limit", version, got, late)
			if !strings.Contains(got, "time limit") || !lateness(late, ref.last) {
				t.Errorf("%s, 4 million items behind a not: %s, %v after the time limit, want the time limit and at most the %v or an eighth of the reference, %v", version, got, late, lateBar, ref.last)
			}
		}
		// A match that the bound does not stop ends at the time limit too,
		// and soon after it: each charge of its steps looks at the context.
		// The match would take about 10 s.
		{
			slow := stringOf(huge)
			floor, most := bodyWorkFloor, bodyWorkMax
			bodyWorkFloor, bodyWorkMax = 1<<50, 1<<50
			const limit = time.Second
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			got, late := lateBy(t, ctx, slow, post("/b", `"`+letters[:640]+`"`))
			cancel()
			bodyWorkFloor, bodyWorkMax = floor, most
			t.Logf("%s, a match beyond the time limit: %s, %v after it", version, got, late)
			if !strings.Contains(got, "time limit") || !lateness(late, ref.last) {
				t.Errorf("%s, a match beyond the time limit: %s, %v after it, want the time limit and at most the %v or an eighth of the reference, %v", version, got, late, lateBar, ref.last)
			}
		}
		// The parameters end in Cost, well before the library would take
		// more than a second, or pass as fast: within half the reference
		// (paramRatio). The library asks each schema
		// whether it is empty, which walked the levels of a chain below it:
		// 99 items against 1,000 levels took 8.3 s. At an object it sorts
		// the declared names and the names of the object, and at each
		// member of a oneOf it copies the value.
		params := checkerOf(t, chainDoc(version, items, "{ type: integer }", 1000), "")
		var declared, sent []string
		for i := range 2000 {
			declared = append(declared, fmt.Sprintf("%s%08d: { type: integer }", strings.Repeat("p", 42), i))
		}
		for i := range 5000 {
			sent = append(sent, fmt.Sprintf(`"n%d":0`, i))
		}
		objects := checkerOf(t, head+`  /q:
    get:
      parameters:
        - { name: F, in: query, content: { application/json: { schema: { type: array, items: { type: object, properties: { `+strings.Join(declared, ", ")+` } } } } } }
        - { name: G, in: query, content: { application/json: { schema: { allOf: [ `+strings.TrimSuffix(strings.Repeat(`{ $ref: "#/components/schemas/A" }, `, 1000), ", ")+` ] } } } }
        - { name: H, in: query, content: { application/json: { schema: { oneOf: [ `+strings.TrimSuffix(strings.Repeat(`{ $ref: "#/components/schemas/A" }, `, 1000), ", ")+` ] } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    A: { type: object, properties: { a: { type: integer } } }
`, "")
		// Schemas without a type that name each other in their properties
		// made the walk of the question grow with the factorial of their
		// number: {} took 42 ms against 9 of them and 4.1 s against 11.
		var circle strings.Builder
		circle.WriteString(head + `  /q:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: { $ref: "#/components/schemas/S0" } } } }
      responses: { "204": { description: done } }
components:
  schemas:
`)
		for i := range 11 {
			var props []string
			for j := range 11 {
				props = append(props, fmt.Sprintf(`p%d: { $ref: "#/components/schemas/S%d" }`, j, j))
			}
			fmt.Fprintf(&circle, "    S%d: { properties: { %s } }\n", i, strings.Join(props, ", "))
		}
		// The library checks the member of a oneOf or an anyOf that matched
		// a second time: 12 levels over an array took 1.9 s on 2,000 items.
		// It compares a value with each member of an enum, and writes the
		// enum as JSON on a failure: 20,000 items against 100,000 members
		// took 15 s. The check of names in another case folds the declared
		// names at each object: 6,000 empty objects against a name of
		// 15,000 Cyrillic letters took 4.1 s. A failed oneOf wrote the
		// schema and the value of each member into its error: a string of
		// 40 KB against 98 oneOfs of 100 members took 1.4 s and 3 GB.
		oneOfChain := checkerOf(t, diamondDoc(version, queryL0, oneOfLink, "{ type: integer }", 12), "")
		anyOfChain := checkerOf(t, diamondDoc(version, queryL0, anyOfLink, "{ type: integer }", 12), "")
		arrayChain := checkerOf(t, diamondDoc(version, idsL0, arrayLink, "{ type: array, items: { type: integer, minimum: 0 } }", 11), "")
		var enumMembers, inner, outer []string
		for i := range 10_000 {
			enumMembers = append(enumMembers, strconv.Itoa(i+1))
		}
		bigEnum := "[ " + strings.Join(append(enumMembers, "0"), ", ") + " ]"
		for range 100 {
			inner = append(inner, "{ type: integer }")
		}
		for range 24 {
			outer = append(outer, "{ oneOf: [ "+strings.Join(inner, ", ")+" ] }")
		}
		// The library compares an array with each array of an enum item by
		// item, as far as their lengths match: an array of 200 items
		// against 900 arrays of 200 items counts 113,000 units, 22,600 of
		// them for the compares.
		var arrays700, arrays900 []string
		for i := range 900 {
			member := "[" + strings.Repeat("0, ", 199) + strconv.Itoa(i+1) + "]"
			arrays900 = append(arrays900, member)
			if i < 700 {
				arrays700 = append(arrays700, member)
			}
		}
		arrayEnums := checkerOf(t, head+`  /q:
    get:
      parameters:
        - { name: c7, in: query, content: { application/json: { schema: { enum: [ `+strings.Join(arrays700, ", ")+` ] } } } }
        - { name: c9, in: query, content: { application/json: { schema: { enum: [ `+strings.Join(arrays900, ", ")+` ] } } } }
      responses: { "204": { description: done } }
`, "")
		library := checkerOf(t, head+`  /q:
    get:
      parameters:
        - { name: ids, in: query, style: form, explode: false, schema: { type: array, items: { type: integer, enum: `+bigEnum+` } } }
        - { name: e, in: query, content: { application/json: { schema: { type: array, items: { anyOf: [ { enum: `+bigEnum+` }, { type: integer } ] } } } } }
        - { name: F, in: query, content: { application/json: { schema: { type: array, items: { type: object, properties: { "`+strings.Repeat("Ж", 15_000)+`0": { type: integer } } } } } } }
        - { name: o, in: query, content: { application/json: { schema: { oneOf: [ `+strings.Join(outer, ", ")+` ] } } } }
      responses: { "204": { description: done } }
`, "")
		empty := func(n int) string {
			return url.QueryEscape("[" + strings.TrimSuffix(strings.Repeat("{},", n), ",") + "]")
		}
		negative := func(n int) string {
			return url.QueryEscape("[" + strings.TrimSuffix(strings.Repeat("-1,", n), ",") + "]")
		}
		// Each case allocates at most most bytes, 96 MiB unless it says
		// otherwise.
		for _, c := range []struct {
			name   string
			c      *Checker
			target string
			want   string
			most   uint64
		}{
			{"a query value against 12 levels of a oneOf of one member", oneOfChain, "/q?x=0", "pass", 0},
			{"a query value against 12 levels of an anyOf of one member", anyOfChain, "/q?x=0", "pass", 0},
			{"2,000 query items against 11 levels of a oneOf over an array", arrayChain, "/q?ids=" + zeros(2000, ","), "request_too_complex query ids: schemas", 0},
			{"one query item against 11 levels of a oneOf over an array", arrayChain, "/q?ids=0", "pass", 0},
			{"20,000 query items against an enum of 10,001 members", library, "/q?ids=" + zeros(20_000, ","), "request_too_complex query ids: schemas", 0},
			{"15 query items against an enum of 10,001 members", library, "/q?ids=" + zeros(15, ","), "pass", 0},
			{"20 items that fail an enum of 10,001 members in an anyOf", library, "/q?e=" + negative(20), "request_too_complex query e: schemas", 0},
			{"5 items that fail an enum of 10,001 members in an anyOf", library, "/q?e=" + negative(5), "pass", 0},
			{"6,000 empty objects against a name of 15,000 Cyrillic letters", library, "/q?F=" + empty(6000), "request_too_complex query F: schemas", 0},
			{"12 empty objects against a name of 15,000 Cyrillic letters", library, "/q?F=" + empty(12), "pass", 0},
			{"an array of 200 items against an enum of 900 such arrays", arrayEnums, "/q?c9=" + url.QueryEscape("["+zeros(199, ",")+",900]"), "request_too_complex query c9: schemas", 0},
			{"an array of 200 items against an enum of 700 such arrays", arrayEnums, "/q?c7=" + url.QueryEscape("["+zeros(199, ",")+",700]"), "pass", 0},
			{"a string of 40 KB against 24 oneOfs of 100 members", library, "/q?o=" + url.QueryEscape(`"`+strings.Repeat("a", 40_000)+`"`), "request_invalid query o: oneOf", 16 << 20},
			{"1,000 query items", diamond, "/q?ids=" + zeros(1000, "&ids="), "request_too_complex query ids: schemas", 0},
			{"1,000 items of a content parameter", diamond, "/q?f=" + url.QueryEscape("["+zeros(1000, ",")+"]"), "request_too_complex query f: schemas", 0},
			{"99 query items against a chain of 1,000 levels", params, "/q?ids=" + zeros(99, "&ids="), "pass", 0},
			{"99 items of a content parameter against a chain of 1,000 levels", params, "/q?f=" + url.QueryEscape("["+zeros(99, ",")+"]"), "pass", 0},
			{"6,000 empty objects against 2,000 declared names", objects, "/q?F=" + url.QueryEscape("["+strings.TrimSuffix(strings.Repeat("{},", 6000), ",")+"]"), "request_too_complex query F: schemas", 0},
			{"5,000 names against an allOf of 1,000 objects", objects, "/q?G=" + url.QueryEscape("{"+strings.Join(sent, ",")+"}"), "request_too_complex query G: schemas", 0},
			{"6,000 items against a oneOf of 1,000 members", objects, "/q?H=" + url.QueryEscape("["+zeros(6000, ",")+"]"), "request_too_complex query H: schemas", 0},
			{"{} against 11 schemas that name each other", checkerOf(t, circle.String(), ""), "/q?f=" + url.QueryEscape("{}"), "pass", 0},
		} {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, got := outcome(t, c.c, get(c.target))
			runtime.ReadMemStats(&after)
			allocated := after.TotalAlloc - before.TotalAlloc
			again, ratio := bestRatio(t, c.c, get(c.target), ref, paramRatio)
			t.Logf("%s, %s: %s, %.3f times the reference, allocated %.2f MiB", version, c.name, got, ratio, float64(allocated)/(1<<20))
			if got != c.want || again != got || ratio > paramRatio {
				t.Errorf("%s, %s: %s, %.3f times the reference, want %s within %v times", version, c.name, got, ratio, c.want, paramRatio)
			}
			// The texts of the library's errors are short: the string of
			// 40 KB allocated 5.1 MiB in all, and 3 GB before. The amount
			// does not depend on the machine.
			if most := cmp.Or(c.most, 96<<20); allocated > most {
				t.Errorf("%s, %s allocated %.1f MiB, want %d MiB at most", version, c.name, float64(allocated)/(1<<20), most>>20)
			}
		}
	}
}

// A pattern of a parameter charges the steps of its match to the bound of
// the parameters, in Cost and in Check, and a match that the bound stops
// is request_too_complex, also where an anyOf would turn it into a pass
// (spec 010, Memory). Before, a{0,1000}$ took 0.51 s on a header of
// 60 KiB, about the most that the public listener lets through, and a
// pattern of 2 million instructions 38 s on 4 KiB, in each check.
func TestCheckParameterPatterns(t *testing.T) {
	huge := strings.Repeat(`(?:\\pL?){1000}`, 1000) + "y"
	long := strings.Repeat("a", 60<<10)
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /h:
    get:
      parameters:
        - { name: X-Code, in: header, schema: { type: string, pattern: "^[a-z]{1,8}$" } }
        - { name: X-Text, in: header, schema: { type: string, pattern: "a{0,1000}$" } }
        - { name: X-Any, in: header, schema: { anyOf: [ { type: string, pattern: "a{0,1000}$" }, { type: string, maxLength: 100000 } ] } }
        - { name: X-Huge, in: header, schema: { type: string, pattern: "`+huge+`" } }
        - { name: q, in: query, schema: { type: string, pattern: "^caf\\u00e9$" } }
      responses: { "204": { description: done } }
`, "")
		for _, tc := range []struct {
			name    string
			target  string
			headers []string
			want    string
		}{
			{"a value that matches", "/h", []string{"x-code", "abc", "x-text", "aaa"}, "pass"},
			{"a value that does not match", "/h", []string{"x-code", "ABC"}, "request_invalid header X-Code: pattern"},
			// The load writes \u00e9 as \x{00e9}, as the library does before
			// it compiles.
			{"an escape that matches", "/h?q=caf%C3%A9", nil, "pass"},
			{"an escape that does not match", "/h?q=cafe", nil, "request_invalid query q: pattern"},
			{"60 KiB against a{0,1000}$", "/h", []string{"x-text", long}, "request_too_complex header X-Text: schemas"},
			{"60 KiB against an anyOf of a{0,1000}$ and a pass", "/h", []string{"x-any", long}, "request_too_complex header X-Any: schemas"},
			{"60 KiB against 2 million instructions", "/h", []string{"x-huge", long}, "request_too_complex header X-Huge: schemas"},
		} {
			var got string
			took := timed(func() { _, got = outcome(t, c, get(tc.target, tc.headers...)) })
			t.Logf("%s, %s: %s in %v", version, tc.name, got, took)
			if b := bar(200 * time.Millisecond); got != tc.want || !raceEnabled && took.over(b) {
				t.Errorf("%s, %s: %s after %v, want %s, %v", version, tc.name, got, took, tc.want, b)
			}
		}
	}
}

// A match takes only its own steps, however many threads an earlier match
// left in the pool of machines that every large pattern shares (spec 010,
// Memory). Go's matcher walked them all at the start of each match: after
// the body ["xa"] against a pattern of 2 million instructions, which left
// 2 million threads, 1,000 query items of 6 KB took 10.5 to 11.2 s, not
// counted and past the time limit, and a body of ["xa"] and 1,000 items
// "z", 4 KB, passed after 4.6 s or ended at the time limit.
func TestCheckPatternsAfterFullPool(t *testing.T) {
	if raceEnabled {
		t.Skip("measures time")
	}
	large := "^(?:z|x" + strings.Repeat("(?:a?){1000}", 1000) + ")$"
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { type: string, pattern: "`+large+`" } } } } }
      responses: { "204": { description: done } }
  /p:
    get:
      parameters:
        - { name: ids, in: query, schema: { type: array, items: { type: string, pattern: "`+large+`" } } }
      responses: { "204": { description: done } }
`, "")
		if _, got := outcome(t, c, post("/b", `["xa"]`)); got != "pass" {
			t.Fatalf("%s, the body that fills the pool: %s, want pass", version, got)
		}
		for _, tc := range []struct {
			name string
			r    Request
		}{
			{"1,000 query items", get("/p?ids=" + strings.TrimSuffix(strings.Repeat("z&ids=", 1000), "&ids="))},
			{"a body that fills the pool and 1,000 items", post("/b", `["xa"`+strings.Repeat(`,"z"`, 1000)+`]`)},
		} {
			got, took := checkTimed(t, c, tc.r)
			t.Logf("%s, %s: %s in %v", version, tc.name, got, took)
			if b := bar(500 * time.Millisecond); got != "pass" || took.over(b) {
				t.Errorf("%s, %s: %s after %v, want pass, %v", version, tc.name, got, took, b)
			}
		}
	}
}

// The check of a body stops once its context ends: the service answers at
// the time limit, and the check gives back its memory and its CPU (spec
// 010, Library for local services).
func TestCheckEndsWithContext(t *testing.T) {
	c := checkerOf(t, schemasDoc("3.1.0"), "")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	r := post("/b", "["+zeros(2000, ",")+"]")
	if _, v, err := c.Check(ended, &r); err == nil {
		t.Errorf("an ended context: %v, want an error", v)
	}
	if _, v, err := c.Check(context.Background(), &r); v != nil || err != nil {
		t.Errorf("a context that has not ended: %v, %v", v, err)
	}
}

// A discriminator maps a schema to one that has it as a member, the usual
// form of inheritance in 3.0. The count follows the cycle once, so the
// parameter passes.
func TestCheckSchemasDiscriminator(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		c := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /p:
    get:
      parameters:
        - { name: f, in: query, content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/Pet" } } } } }
      responses: { "204": { description: done } }
components:
  schemas:
    Pet:
      type: object
      required: [kind]
      properties: { kind: { type: string } }
      discriminator: { propertyName: kind, mapping: { dog: "#/components/schemas/Dog" } }
    Dog:
      allOf:
        - { $ref: "#/components/schemas/Pet" }
        - { type: object, properties: { bark: { type: boolean } } }
`, "")
		r := get("/p?f=" + url.QueryEscape(`[`+strings.TrimSuffix(strings.Repeat(`{"kind":"dog","bark":true},`, 100), ",")+`]`))
		if _, got := outcome(t, c, r); got != "pass" {
			t.Errorf("%s: %s, want pass", version, got)
		}
	}
}

// The bound of a body has a fixed maximum of 20 million units, whatever the
// size of the body (spec 010, Memory): a body that needs 20,000,000 units
// passes, and one that needs one more is refused. The test puts the bound
// for the values of the body out of reach, so that only the maximum counts.
// It measures the units of an item and of the rest on small bodies, and
// fills the last units with bytes of a string that maxLength reads, one
// unit for each 16.
func TestCheckBodyWorkMax(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("checks 20 million units")
	}
	defer func(f, p int64) { bodyWorkFloor, bodyWorkPerValue = f, p }(bodyWorkFloor, bodyWorkPerValue)
	c := checkerOf(t, diamondDoc("3.1.0", `  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: object, properties: { a: { type: array, items: { $ref: "#/components/schemas/L0" } }, s: { type: string, maxLength: 1000000000 } } } } } }
      responses: { "204": { description: done } }
`, allOfLevel, "{ type: integer }", 12), "")
	body := func(items, bytes int64) Request {
		return post("/b", `{"a":[`+zeros(int(items), ",")+`],"s":"`+strings.Repeat("x", int(bytes))+`"}`)
	}
	// units gives the least floor within which a small body passes.
	units := func(r Request) int64 {
		bodyWorkPerValue = 0
		lo, hi := int64(0), int64(1<<20)
		for hi-lo > 1 {
			bodyWorkFloor = (lo + hi) / 2
			if _, got := outcome(t, c, r); got == "pass" {
				hi = bodyWorkFloor
			} else {
				lo = bodyWorkFloor
			}
		}
		return hi
	}
	one, two := units(body(1, 0)), units(body(2, 0))
	item, rest := two-one, 2*one-two
	if got := units(body(1, 16)); got != one+1 {
		t.Fatalf("16 bytes of the string: %d units, want %d", got, one+1)
	}
	const most = 20_000_000
	items := (most - rest) / item
	bytes := 16 * (most - rest - items*item)
	bodyWorkFloor, bodyWorkPerValue = 1<<50, 0
	for _, c2 := range []struct {
		units int64
		r     Request
		want  string
	}{
		{most, body(items, bytes), "pass"},
		{most + 1, body(items, bytes+16), "request_too_complex body: schemas"},
	} {
		if _, got := outcome(t, c, c2.r); got != c2.want {
			t.Errorf("a body of %d units: %s, want %s", c2.units, got, c2.want)
		}
	}
}

// The verdict of a body does not depend on the time that its check may
// take (spec 010, Memory): the bound ends a costly check well before the
// time limit, so the body is request_too_complex within the hang guard,
// and the check ends before the time limit of 5 s, on the wall clock or in
// CPU time. The time limit is what the check must beat on the machine that
// runs it, so it does not count the speed of the machine (bar). Before the
// bound had a maximum, the anyOf ended at the time limit after 5.0 to
// 5.1 s, and passed after 8.6 to 16 s without one.
func TestCheckSameVerdictInTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	var tenStrings []string
	for range 10 {
		tenStrings = append(tenStrings, "{ type: string }")
	}
	ones := "[" + strings.Repeat("1,", 3_999_999) + "1]"
	for _, version := range []string{"3.0.3", "3.1.0"} {
		anyOf := checkerOf(t, `openapi: `+version+`
info: { title: t, version: "1" }
paths:
  /b:
    post:
      requestBody: { content: { application/json: { schema: { type: array, items: { anyOf: [ `+strings.Join(tenStrings, ", ")+`, { type: integer } ] } } } } }
      responses: { "204": { description: done } }
`, "")
		// 600 items against a chain of 2,000 levels of allOf ended at the
		// time limit after 5 s, and passed after 7 s without it.
		chain := checkerOf(t, chainDoc(version, strings.Replace(bodyL0, `schema: { $ref: "#/components/schemas/L0" }`,
			`schema: { type: array, items: { $ref: "#/components/schemas/L0" } }`, 1), "{ type: integer }", 2000), "")
		for _, c := range []struct {
			name string
			c    *Checker
			body string
		}{{"an anyOf", anyOf, ones}, {"a chain", chain, "[" + zeros(600, ",") + "]"}} {
			got, took := checkTimed(t, c.c, post("/b", c.body))
			t.Logf("%s, %s: %s in %v", version, c.name, got, took)
			if got != "request_too_complex body: schemas" || took.lower() >= timeLimit {
				t.Errorf("%s, %s: %s after %v, want request_too_complex body: schemas within the time limit of %v on any machine", version, c.name, got, took, timeLimit)
			}
		}
	}
}
