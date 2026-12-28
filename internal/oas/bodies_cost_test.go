package oas

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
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
		start := time.Now()
		b := mustBodies(t, doc)
		took := time.Since(start)
		t.Logf("%s: 500 bodies in a circle compiled in %v", version, took)
		if len(b.schemas) != 500 {
			t.Fatalf("%d bodies compiled, want 500", len(b.schemas))
		}
		if v := checkBody(t, b, bodyOf(t, doc, "/s7"), `{"id":"x","next":{"id":"y","list":[{"id":"z","kind":"c"}]}}`); verdict(v) != "/next/list/0/kind: enum" {
			t.Errorf("a body through the circle = %q", verdict(v))
		}
		if took > 2*time.Second {
			t.Errorf("%s: compiling took %v, want well below 2 s", version, took)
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
components:
  schemas:
    Invoice:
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
// an escape. Spec
// 010 reserves 128 bytes per value plus 3 per byte of the body for what the
// check holds live, which GOGC 10 comes near.
// The peak must stay a tenth below it. A busy machine can run the collector
// late, so the check measures up to three times and keeps the lowest peak.
// The numbers are logged; run with -v to see them.
func TestBodiesMemory(t *testing.T) {
	const (
		reservePerValue = 128 // bytesPerValue of cmd/gwr-oas-validation
		reservePerByte  = 3   // bytesPerByte of cmd/gwr-oas-validation
	)
	if testing.Short() || raceEnabled {
		t.Skip("measures memory")
	}
	const size = 8 << 20
	doc := loadDoc(t, []byte(memoryDoc))
	b := mustBodies(t, doc)
	shapes := []struct {
		name string
		body []byte
	}{
		{"invoices", repeated(size, func(i int) string { return fmt.Sprintf(invoice, i) })},
		{"zeros", repeated(size, func(int) string { return "0" })},
		{"empties", repeated(size, func(int) string { return "{}" })},
		{"objects", repeated(size, func(int) string { return `{"a":1}` })},
		{"integers", repeated(size, strconv.Itoa)},
		{"distinct", repeated(size, func(i int) string { return `{"a":` + strconv.Itoa(i) + `}` })},
		{"string", []byte(`{"a":"` + strings.Repeat("a", size) + `"}`)},
		{"strings", repeated(size, func(int) string { return `"` + strings.Repeat("a", 8<<10) + `"` })},
		{"name", []byte(`{"` + strings.Repeat("a", size) + `":0}`)},
		{"mixed", []byte(`{"o":[` + strings.Repeat(`{"a":1},`, 1<<15-1) + `{"a":1}],"s":"\n` + strings.Repeat("a", size) + `"}`)},
	}
	// GOGC 10 keeps the heap near what is live; 100 is Go's default.
	defer debug.SetGCPercent(debug.SetGCPercent(100))
	for _, shape := range shapes {
		values, v := ScanJSON(shape.body)
		if v != nil {
			t.Fatalf("%s: %+v", shape.name, v)
		}
		for _, path := range []string{"/" + shape.name, "/" + shape.name + "-refused"} {
			mt := bodyOf(t, doc, path)
			reserve := values*reservePerValue + reservePerByte*int64(len(shape.body))
			for _, gogc := range []int{10, 100} {
				debug.SetGCPercent(gogc)
				var peak, allocated uint64
				var took time.Duration
				for try := 0; try < 3; try++ {
					var got *Violation
					var err error
					start := time.Now()
					p, a := heapPeak(func() { got, err = b.check(context.Background(), mt, shape.body) })
					if err != nil || (got == nil) != (path == "/"+shape.name) {
						t.Fatalf("POST %s: %q, %v", path, verdict(got), err)
					}
					if try == 0 || p < peak {
						peak, allocated, took = p, a, time.Since(start)
					}
					if gogc != 10 || int64(peak) <= reserve*9/10 {
						break
					}
				}
				perValue := float64(peak) / float64(values)
				t.Logf("%-17s GOGC %3d: %8d values, peak %6.1f MB, %5.1f B/value, allocated %5.1f B/value, reserved %6.1f MB, %v",
					path, gogc, values, float64(peak)/1e6, perValue, float64(allocated)/float64(values), float64(reserve)/1e6, took.Round(time.Millisecond))
				if gogc == 10 && int64(peak) > reserve*9/10 {
					t.Errorf("POST %s needed %.1f MB at its peak, %.0f bytes per value; it reserves %.1f MB, of which it may use nine tenths", path, float64(peak)/1e6, perValue, float64(reserve)/1e6)
				}
			}
		}
	}
}
