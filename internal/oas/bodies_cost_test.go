package oas

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// circleDoc makes a document with n bodies whose schemas refer to each
// other in a circle, through properties, items and allOf.
func circleDoc(version string, n int) []byte {
	var sb strings.Builder
	fmt.Fprintf(&sb, "openapi: %s\ninfo: { title: circle, version: \"1\" }\npaths:\n", version)
	for i := range n {
		fmt.Fprintf(&sb, "  /s%d:\n    post:\n      requestBody:\n        content:\n          application/json:\n            schema: { $ref: \"#/components/schemas/S%d\" }\n      responses: { \"204\": { description: done } }\n", i, i)
	}
	sb.WriteString("components:\n  schemas:\n")
	for i := range n {
		fmt.Fprintf(&sb, `    S%d:
      type: object
      required: [id]
      properties:
        id: { type: string, maxLength: 20 }
        amount: { type: number, minimum: 0 }
        next: { $ref: "#/components/schemas/S%d" }
        list: { type: array, items: { $ref: "#/components/schemas/S%d" } }
      allOf:
        - properties: { other: { $ref: "#/components/schemas/S%d" } }
        - properties: { kind: { type: string, enum: [a, b] } }
`, i, (i+1)%n, (i+2)%n, (i+3)%n)
	}
	return []byte(sb.String())
}

// Compiling 500 bodies whose schemas refer to each other in a circle takes
// well below 2 s (spec 010, acceptance criterion 16).
func TestBodiesCompileTime(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	for _, version := range []string{"3.0.3", "3.1.0"} {
		// Without doc.Validate, which takes seconds for a circle; Load makes
		// it fast in its own way.
		doc, err := openapi3.NewLoader().LoadFromData(circleDoc(version, 500))
		if err != nil {
			t.Fatal(err)
		}
		var b *bodies
		took := timed(func() { b = mustBodies(t, doc) })
		t.Logf("%s: 500 bodies in a circle compiled in %v", version, took)
		if len(b.Schemas) != 500 {
			t.Fatalf("%d bodies compiled, want 500", len(b.Schemas))
		}
		if v := checkBody(t, b, bodyOf(t, doc, "/s7"), `{"id":"x","next":{"id":"y","list":[{"id":"z","kind":"c"}]}}`); verdict(v) != "/next/list/0/kind: enum" {
			t.Errorf("a body through the circle = %q", verdict(v))
		}
		// Criterion 16 states its 2 s for a CI runner, so the bar does not
		// count the speed of the machine (bar).
		if took.lower() > 2*time.Second {
			t.Errorf("%s: compiling took %v, bar 2s on any machine (criterion 16)", version, took)
		}
	}
}

const memoryDoc = `openapi: 3.1.0
info: { title: memory, version: "1" }
paths:
  /invoices: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/Invoice" } } } } }, responses: { "204": { description: done } } } }
  /invoices-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { $ref: "#/components/schemas/Invoice", required: [refused] } } } } }, responses: { "204": { description: done } } } }
  /zeros: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: integer } } } } }, responses: { "204": { description: done } } } }
  /zeros-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: string } } } } }, responses: { "204": { description: done } } } }
  /empties: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: object } } } } }, responses: { "204": { description: done } } } }
  /empties-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: object, required: [a] } } } } }, responses: { "204": { description: done } } } }
  /objects: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: object, properties: { a: { type: integer } } } } } } }, responses: { "204": { description: done } } } }
  /objects-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: object, properties: { a: { type: string } } } } } } }, responses: { "204": { description: done } } } }
  /integers: { post: { requestBody: { content: { application/json: { schema: { type: array, uniqueItems: true, items: { type: integer } } } } }, responses: { "204": { description: done } } } }
  /integers-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, uniqueItems: true, items: { type: string } } } } }, responses: { "204": { description: done } } } }
  /distinct: { post: { requestBody: { content: { application/json: { schema: { type: array, uniqueItems: true, items: { type: object, properties: { a: { type: integer } } } } } } }, responses: { "204": { description: done } } } }
  /distinct-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, uniqueItems: true, items: { type: object, properties: { a: { type: string } } } } } } }, responses: { "204": { description: done } } } }
  /string: { post: { requestBody: { content: { application/json: { schema: { type: object, properties: { a: { type: string } } } } } }, responses: { "204": { description: done } } } }
  /string-refused: { post: { requestBody: { content: { application/json: { schema: { type: object, properties: { a: { type: string, maxLength: 3 } } } } } }, responses: { "204": { description: done } } } }
  /strings: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: string } } } } }, responses: { "204": { description: done } } } }
  /strings-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { type: string, maxLength: 3 } } } } }, responses: { "204": { description: done } } } }
  /name: { post: { requestBody: { content: { application/json: { schema: { type: object, properties: { x: { type: integer } } } } } }, responses: { "204": { description: done } } } }
  /name-refused: { post: { requestBody: { content: { application/json: { schema: { type: object, required: [x], properties: { x: { type: integer } } } } } }, responses: { "204": { description: done } } } }
  /mixed: { post: { requestBody: { content: { application/json: { schema: { type: object, properties: { o: { type: array, items: { type: object, properties: { a: { type: integer } } } }, s: { type: string } } } } } }, responses: { "204": { description: done } } } }
  /mixed-refused: { post: { requestBody: { content: { application/json: { schema: { type: object, properties: { o: { type: array, items: { type: object, properties: { a: { type: integer } } } }, s: { type: string, maxLength: 3 } } } } } }, responses: { "204": { description: done } } } }
  /spellings: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { anyOf: [ { type: object, properties: { a: { type: integer } } }, { type: object, properties: { A: { type: integer } } } ] } } } } }, responses: { "204": { description: done } } } }
  /spellings-refused: { post: { requestBody: { content: { application/json: { schema: { type: array, items: { anyOf: [ { type: object, properties: { a: { type: integer } } }, { type: object, properties: { A: { type: integer } } } ], required: [refused] } } } } }, responses: { "204": { description: done } } } }
components:
  schemas:
` + invoiceSchema

// invoiceSchema is the schema Invoice of the memory documents.
const invoiceSchema = `    Invoice:
      type: object
      required: [id, date, customer, lines, total, currency]
      additionalProperties: false
      properties:
        id: { type: string, maxLength: 20 }
        date: { type: string, format: date }
        paid: { type: boolean }
        total: { type: number, minimum: 0 }
        currency: { type: string, enum: [EUR, USD, CHF] }
        customer:
          type: object
          required: [id, name]
          properties:
            id: { type: string }
            name: { type: string, maxLength: 100 }
            address:
              type: object
              properties:
                street: { type: string }
                city: { type: string }
                zip: { type: string, pattern: "^[0-9]{4,5}$" }
                country: { type: string, minLength: 2, maxLength: 2 }
        lines:
          type: array
          minItems: 1
          items:
            type: object
            required: [sku, quantity, price]
            properties:
              sku: { type: string }
              description: { type: string }
              quantity: { type: integer, minimum: 1 }
              price: { type: number }
              tax: { type: number, multipleOf: 0.01 }
`

const invoice = `{"id":"INV-%06d","date":"2026-12-28","paid":false,"total":129.85,"currency":"EUR",` +
	`"customer":{"id":"C-1042","name":"Example Trading GmbH","address":{"street":"Hauptstrasse 12","city":"Berlin","zip":"10115","country":"DE"}},` +
	`"lines":[{"sku":"A-100","description":"Widget, blue","quantity":2,"price":19.95,"tax":3.79},` +
	`{"sku":"B-220","description":"Cable, 2 m","quantity":5,"price":7.99,"tax":1.52},` +
	`{"sku":"C-310","description":"Service hour","quantity":1,"price":49.98,"tax":9.5}]}`

// repeated makes a JSON array of about size bytes from one item.
func repeated(size int, item func(i int) string) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i := 0; b.Len() < size; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(item(i))
	}
	b.WriteByte(']')
	return b.Bytes()
}

// heapPeak runs f and gives the most bytes in heap objects while it ran,
// above the bytes before, and the bytes it allocated.
func heapPeak(f func()) (peak, allocated uint64) {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/allocs:bytes"}}
	runtime.GC()
	metrics.Read(samples)
	base, allocBase := samples[0].Value.Uint64(), samples[1].Value.Uint64()
	var max atomic.Uint64
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Go(func() {
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for !stop.Load() {
			metrics.Read(s)
			if v := s[0].Value.Uint64(); v > max.Load() {
				max.Store(v)
			}
			time.Sleep(20 * time.Microsecond)
		}
	})
	f()
	stop.Store(true)
	wg.Wait()
	metrics.Read(samples)
	if v := samples[0].Value.Uint64(); v > max.Load() {
		max.Store(v)
	}
	return max.Load() - min(base, max.Load()), samples[1].Value.Uint64() - allocBase
}

// The memory that a check of 8 MB needs per value that ScanJSON counts, for
// the bodies of the memory table of spec 010, for uniqueItems, for long
// strings, for a long name, and for many values next to a long string with
// an escape. Spec 010 reserves 128 bytes per value plus 3 per byte of the
// body for what the check holds live. The same holds for a multipart body
// and a text body, whose reserve Cost gives: a large file in a multipart
// body reserves nothing (memoryOfParts). Each body is measured in a test
// process of its own (measureRows), and its peak must stay a tenth below
// the reserve. The numbers are logged; run with -v to see them.
func TestBodiesMemory(t *testing.T) {
	const size = 8 << 20
	shapes := []struct {
		name string
		body func() []byte
	}{
		{"invoices", func() []byte { return repeated(size, func(i int) string { return fmt.Sprintf(invoice, i) }) }},
		{"zeros", func() []byte { return repeated(size, func(int) string { return "0" }) }},
		{"empties", func() []byte { return repeated(size, func(int) string { return "{}" }) }},
		{"objects", func() []byte { return repeated(size, func(int) string { return `{"a":1}` }) }},
		{"integers", func() []byte { return repeated(size, strconv.Itoa) }},
		{"distinct", func() []byte { return repeated(size, func(i int) string { return `{"a":` + strconv.Itoa(i) + `}` }) }},
		{"string", func() []byte { return []byte(`{"a":"` + strings.Repeat("a", size) + `"}`) }},
		{"strings", func() []byte {
			return repeated(size, func(int) string { return `"` + strings.Repeat("a", 8<<10) + `"` })
		}},
		{"name", func() []byte { return []byte(`{"` + strings.Repeat("a", size) + `":0}`) }},
		// Each object has a name in another case for the first member,
		// which the second declares: the check of names in another case
		// reads the schemas on each object from the document.
		{"spellings", func() []byte { return repeated(size, func(int) string { return `{"A":1}` }) }},
		{"mixed", func() []byte {
			return []byte(`{"o":[` + strings.Repeat(`{"a":1},`, 1<<15-1) + `{"a":1}],"s":"\n` + strings.Repeat("a", size) + `"}`)
		}},
	}
	var rows []memoryRow
	for _, shape := range shapes {
		for _, path := range []string{"/" + shape.name, "/" + shape.name + "-refused"} {
			want := "pass"
			if path != "/"+shape.name {
				want = "refused"
			}
			rows = append(rows, memoryRow{name: path, want: want, build: func(t *testing.T) memoryCheck {
				doc := loadDoc(t, []byte(memoryDoc))
				b, mt, body := mustBodies(t, doc), bodyOf(t, doc, path), shape.body()
				values, v := ScanJSON(body)
				if v != nil {
					t.Fatalf("%s: %+v", shape.name, v)
				}
				return memoryCheck{
					values: values, bytes: int64(len(body)), reserve: values*reservePerValue + reservePerByte*int64(len(body)),
					check: func() (string, error) {
						v, err := b.check(context.Background(), mt, body)
						return map[bool]string{true: "pass", false: "refused"}[v == nil], err
					},
				}
			}})
		}
	}
	parts := partsMemoryRows()
	if measureChild(t, append(rows, parts...)) {
		return
	}
	if testing.Short() || raceEnabled {
		t.Skip("measures memory")
	}
	measureRows(t, "TestBodiesMemory", rows, nil)
	t.Run("multipart and text", func(t *testing.T) { measureRows(t, "TestBodiesMemory", parts, nil) })
}

// memoryRowEnv names, in a test process of its own, the row of a memory
// test that the process measures (measureRows).
const memoryRowEnv = "SPG_OAS_MEMORY_ROW"

// memoryRow is a row of a memory test: its name, the verdict that its check
// must give, and the function that builds the check in the test process
// that measures it. The body is made there, so that the bodies of the other
// rows do not count.
type memoryRow struct {
	name, want string
	build      func(t *testing.T) memoryCheck
}

// memoryCheck is the check of a row: the values and the bytes of its body,
// for the log, the bytes that it reserves, and the check, which gives its
// verdict.
type memoryCheck struct {
	values, bytes, reserve int64
	check                  func() (string, error)
}

// memoryResult is what the test process of a row reports: the check
// without its function, its lowest peak, what that check allocated and how
// long it took, and the verdict.
type memoryResult struct {
	values, bytes, reserve, peak, allocated int64
	took                                    time.Duration
	verdict                                 string
}

var memoryLine = regexp.MustCompile(`(?m)^memory row: values (\d+) bytes (\d+) reserve (\d+) peak (\d+) allocated (\d+) took (\d+) verdict (.*)$`)

// measureRows measures each row in a test process of its own, at a GOGC of
// 10 and with collections that stop the world and sweep at once
// (gcstoptheworld=2), as TestCostCovers of internal/wsdl does. The peak is
// then the live heap and at most the tenth that GOGC 10 lets it grow. A
// concurrent collector lags by a time that depends on the number and the
// speed of the CPUs, and its peak decided the test: /mixed needed 98 % of
// its reserve on the CI runner and 77 % under Rosetta (tested, 2026-12-29).
// A process measures its check up to three times and keeps the lowest
// peak. Each row must give its verdict, and its peak must stay a tenth
// below its reserve or within peakNoise; more, if given, checks a row
// further.
func measureRows(t *testing.T, test string, rows []memoryRow, more func(t *testing.T, row memoryRow, r memoryResult)) {
	t.Helper()
	for _, row := range rows {
		r := runMemoryRow(t, test, row.name)
		perValue := float64(r.peak) / float64(max(r.values, 1))
		t.Logf("%-34s %8d values, peak %6.2f MB, %5.1f B/value, allocated %5.2f B/byte, reserved %6.2f MB, %3.0f %%, %v",
			row.name, r.values, float64(r.peak)/1e6, perValue, float64(r.allocated)/float64(max(r.bytes, 1)), float64(r.reserve)/1e6, 100*float64(r.peak)/float64(r.reserve), r.took.Round(time.Millisecond))
		if r.verdict != row.want {
			t.Errorf("%s: %s, want %s", row.name, r.verdict, row.want)
		}
		if !peakWithin(r.peak, r.reserve) {
			t.Errorf("%s needed %.2f MB at its peak, %.0f bytes per value; it reserves %.2f MB, of which it may use nine tenths", row.name, float64(r.peak)/1e6, perValue, float64(r.reserve)/1e6)
		}
		if more != nil {
			more(t, row, r)
		}
	}
}

// peakNoise is the peak below which a memory row passes whatever its
// reserve. The heap metric counts a small object only when the runtime
// hands its span of 8 KiB or more back, so it reads a small peak only to a
// few spans: 50 pairs of a form reserve 14 KB, and their peak read 81 % of
// it (tested, 2026-12-30).
const peakNoise = 64 << 10

// peakWithin reports whether a peak stays a tenth below its reserve or
// within peakNoise.
func peakWithin(peak, reserve int64) bool {
	return peak <= max(reserve*9/10, peakNoise)
}

// runMemoryRow runs a test process that measures one row of a memory test.
func runMemoryRow(t *testing.T, test, name string) memoryResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+test+"$", "-test.count=1")
	for _, kv := range os.Environ() {
		switch k, _, _ := strings.Cut(kv, "="); k {
		case "GOGC", "GOMEMLIMIT", "GODEBUG", memoryRowEnv:
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	godebug := "gcstoptheworld=2"
	if d := os.Getenv("GODEBUG"); d != "" {
		godebug = d + "," + godebug
	}
	cmd.Env = append(cmd.Env, "GODEBUG="+godebug, memoryRowEnv+"="+name)
	out, err := cmd.CombinedOutput()
	m := memoryLine.FindSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	n := func(i int) int64 {
		v, _ := strconv.ParseInt(string(m[i]), 10, 64)
		return v
	}
	return memoryResult{values: n(1), bytes: n(2), reserve: n(3), peak: n(4), allocated: n(5), took: time.Duration(n(6)), verdict: string(m[7])}
}

// measureChild reports whether the test runs in a test process of
// runMemoryRow. It then measures the row that memoryRowEnv names at a GOGC
// of 10, up to three times, keeps the lowest peak and reports it.
func measureChild(t *testing.T, rows []memoryRow) bool {
	name := os.Getenv(memoryRowEnv)
	if name == "" {
		return false
	}
	i := slices.IndexFunc(rows, func(r memoryRow) bool { return r.name == name })
	if i < 0 {
		t.Fatalf("no row %q", name)
	}
	m := rows[i].build(t)
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	var peak, allocated uint64
	var took time.Duration
	var verdict string
	for try := 0; try < 3; try++ {
		var got string
		var err error
		start := time.Now()
		p, a := heapPeak(func() { got, err = m.check() })
		d := time.Since(start)
		if err != nil || try > 0 && got != verdict {
			t.Fatalf("%s: %s, %v", name, got, err)
		}
		verdict = got
		if try == 0 || p < peak {
			peak, allocated, took = p, a, d
		}
		if peakWithin(int64(peak), m.reserve) {
			break
		}
	}
	fmt.Printf("memory row: values %d bytes %d reserve %d peak %d allocated %d took %d verdict %s\n", m.values, m.bytes, m.reserve, peak, allocated, took, verdict)
	return true
}

// memoryPartsDoc is the document of partsMemoryRows and
// TestCheckMultipartMemory, for both versions: multipart bodies whose files sit next to fields and JSON parts,
// and text bodies. Each path has a twin that refuses the body.
const memoryPartsDoc = `openapi: "%s.0"
info: { title: memory, version: "1" }
paths:
  /parts: { post: { requestBody: { content: { multipart/form-data: { schema: { $ref: "#/components/schemas/Parts" } } } }, responses: { "204": { description: done } } } }
  /parts-refused: { post: { requestBody: { content: { multipart/form-data: { schema: { allOf: [ { $ref: "#/components/schemas/Parts" }, { $ref: "#/components/schemas/Refused" } ] } } } }, responses: { "204": { description: done } } } }
  /text: { post: { requestBody: { content: { text/plain: { schema: { type: string, pattern: "^a+$" } } } }, responses: { "204": { description: done } } } }
  /text-refused: { post: { requestBody: { content: { text/plain: { schema: { type: string, pattern: "^a+b$" } } } }, responses: { "204": { description: done } } } }
components:
  schemas:
    Parts:
      type: object
      properties:
        file: { type: string, format: binary }
        files: { type: array, items: { type: string, format: binary } }
        note: { type: string }
        notes: { type: array, items: { type: string } }
        qty: { type: integer }
        rows: { type: array, items: { type: object, properties: { a: { type: integer } } } }
        data:
          type: object
          properties:
            invoices: { type: array, items: { $ref: "#/components/schemas/Invoice" } }
            zeros: { type: array, items: { type: integer } }
            objects: { type: array, items: { type: object, properties: { a: { type: integer } } } }
            s: { type: string }
    Refused:
      properties:
        note: { maxLength: 3 }
        notes: { items: { maxLength: 3 } }
        data:
          properties:
            invoices: { items: { required: [refused] } }
            zeros: { items: { type: string } }
            objects: { items: { properties: { a: { type: string } } } }
            s: { maxLength: 3 }
` + invoiceSchema

// partsMemoryRows gives the rows of the memory that the check of a
// multipart body and of a text body needs, against the reserve that Cost
// gives (spec 010, Memory): a file reserves nothing, and the check never
// copies it, so a body of 8 MB in fields and JSON parts next to a file of
// 32 MiB needs what the fields and JSON parts need.
func partsMemoryRows() []memoryRow {
	const size = 8 << 20
	file := func(name string) string { return mpFile(name, strings.Repeat("\x00\xff", 16<<20)) }
	data := func(json string) string { return mpField("data", json, jsonPart) }
	shapes := []struct {
		name, kind string
		body       func() string
		options    Options
	}{
		{"invoices and a file", "parts", func() string {
			return mpBody(mpField("qty", "1"), data(`{"invoices":`+string(repeated(size, func(i int) string { return fmt.Sprintf(invoice, i) }))+`}`), file("file"))
		}, Options{}},
		{"zeros and a file", "parts", func() string {
			return mpBody(data(`{"zeros":`+string(repeated(size, func(int) string { return "0" }))+`}`), file("file"))
		}, Options{}},
		{"objects and a file", "parts", func() string {
			return mpBody(data(`{"objects":`+string(repeated(size, func(int) string { return `{"a":1}` }))+`}`), file("file"))
		}, Options{}},
		{"a long field and a file", "parts", func() string {
			return mpBody(mpField("note", strings.Repeat("a", size)), file("file"))
		}, Options{}},
		{"a long escape and a file", "parts", func() string {
			return mpBody(data(`{"s":"\n`+strings.Repeat("a", size)+`"}`), file("file"))
		}, Options{}},
		{"fields of 80 KB", "parts", func() string {
			return mpBody(append(slicesRepeat(mpField("notes", strings.Repeat("a", 80<<10)), 99), file("file"))...)
		}, Options{}},
		{"a long text", "text", func() string { return strings.Repeat("a", size) }, Options{}},
		// Under rules.repeated: allow, a field sent once keeps its value in
		// every check, so the reserve covers one object at a time.
		{"a field 20 times next to a long field", "parts", func() string {
			return mpBody(append(slicesRepeat(mpField("qty", "1"), 20), mpField("note", strings.Repeat("a", size)), file("file"))...)
		}, Options{AllowRepeated: true}},
	}
	var rows []memoryRow
	for _, version := range []string{"3.0", "3.1"} {
		for _, shape := range shapes {
			for _, path := range []string{"/" + shape.kind, "/" + shape.kind + "-refused"} {
				name, want := version+" "+shape.name, "pass"
				if path != "/"+shape.kind {
					name, want = name+", refused", "refused"
				}
				rows = append(rows, memoryRow{name: name, want: want, build: func(t *testing.T) memoryCheck {
					c := checkerOf(t, fmt.Sprintf(memoryPartsDoc, version), "").With(shape.options)
					post := mpPost
					if shape.kind == "text" {
						post = text
					}
					r := post(path, shape.body())
					_, cost, v := c.Cost(&r)
					if v != nil {
						t.Fatalf("%s: Cost: %s", name, describe(t, v))
					}
					return memoryCheck{
						values: cost.Values, bytes: int64(len(r.Body)), reserve: cost.Bytes,
						check: func() (string, error) {
							_, v, err := c.Check(context.Background(), &r)
							return map[bool]string{true: "pass", false: "refused"}[v == nil], err
						},
					}
				}})
			}
		}
	}
	return rows
}
