package oas

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
)

// Folding makes no letter more than three times shorter: the Kelvin sign
// of 3 bytes becomes K, and no letter of 4 bytes folds to one of 1. So
// nameCase can skip a name more than three times as long as the longest
// folded name it declares (maxFoldShrink).
func TestFoldShrinks(t *testing.T) {
	most := 0.0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(r)
		f := appendFold(nil, s)
		if len(s) > maxFoldShrink*len(f) {
			t.Fatalf("%U folds from %d to %d bytes", r, len(s), len(f))
		}
		most = max(most, float64(len(s))/float64(len(f)))
	}
	if most != maxFoldShrink {
		t.Errorf("folding shrinks a letter at most %v times, want %d", most, maxFoldShrink)
	}
	// A byte that is no UTF-8 folds to U+FFFD, which is longer.
	if f := appendFold(nil, "\xff"); len(f) < 1 {
		t.Errorf("an invalid byte folds to %q", f)
	}
}

// nameCase finds a name that folds to a declared one also at three times
// its length, and neither hashes nor folds a longer name: a body of one
// long name costs no copy of it (spec 010, Memory).
func TestNameCaseLongNames(t *testing.T) {
	e := newNameCase(1)
	e.declare("k")
	for _, c := range []struct {
		name string
		want bool
	}{
		{"k", false},
		{"K", true},
		{"\u212a", true}, // the Kelvin sign, 3 bytes
		{"kk", false},
		{strings.Repeat("\u212a", 2), false},
	} {
		if got := e.clash(map[string]any{c.name: 0.0}); got != c.want {
			t.Errorf("%q against k: %v, want %v", c.name, got, c.want)
		}
	}
	long := map[string]any{strings.Repeat("a", 1<<16): 0.0}
	if n := testing.AllocsPerRun(10, func() { e.clash(long) }); n != 0 {
		t.Errorf("a name of 64 KiB: %v allocations, want none", n)
	}
}

// caseDoc has schemas where the keyword nameCase stands below a not, a
// member of oneOf, anyOf or allOf, an if, and a name that the document
// does not declare; the if only in 3.1.
const caseDoc = `openapi: "%s.0"
info: { title: t, version: "1" }
paths:
  /c:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                not: { type: object, properties: { a: { type: object } }, not: { properties: { a: { type: object, properties: { qty: { type: integer } } } } } }
                one:
                  oneOf:
                    - { type: object, properties: { qty: { type: integer, maximum: 10 } } }
                    - { type: object, properties: { sku: { type: string } } }
                any:
                  anyOf:
                    - { type: object, properties: { qty: { type: integer } } }
                    - { type: object, properties: { QTY: { type: integer } } }
                deep:
                  anyOf:
                    - { type: object, properties: { a: { type: object, properties: { qty: { type: integer } } } } }
                    - { type: object, properties: { a: { type: object, properties: { QTY: { type: integer } } } } }
%s                all: { allOf: [ { type: object, properties: { qty: { type: integer } } }, { required: [qty] } ] }
                extra: { type: object, additionalProperties: { type: object, properties: { qty: { type: integer } } } }
                spelled:
                  anyOf:
                    - { type: object, additionalProperties: { type: object, properties: { qty: { type: integer } } } }
                    - { type: object, additionalProperties: { type: object, properties: { QTY: { type: integer } } } }
                items: { type: array, items: { anyOf: [ { type: object, properties: { qty: { type: integer } } }, { type: object, properties: { QTY: { type: integer } } } ] } }
      responses: { "204": { description: done } }
`

// A name in another case ends the check with nameCase at its object, as a
// violation of the body, not of the keyword: no not, oneOf, anyOf or if can
// turn it into a pass, so rules.nameCase: allow never refuses a body that
// reject lets pass (spec 010, Names in another case). A name that another
// schema on the same value declares, as the second member of an anyOf
// that the check never reaches, is no such name.
func TestNameCaseOutsideTheKeyword(t *testing.T) {
	for _, version := range []string{"3.0", "3.1"} {
		cond := ""
		if version == "3.1" {
			cond = "                if: { type: object, if: { properties: { qty: { type: integer, minimum: 5 } } }, then: { required: [big] }, else: { required: [small] } }\n"
		}
		reject := checkerOf(t, fmt.Sprintf(caseDoc, version, cond), "")
		allow := reject.With(Options{AllowNameCase: true})
		for _, c := range []struct{ body, reject, allow string }{
			{`{"not":{"a":{"QTY":1}}}`, "request_invalid body /not/a: nameCase", "request_invalid body /not: not"},
			{`{"not":{"a":{"qty":1}}}`, "request_invalid body /not: not", "request_invalid body /not: not"},
			{`{"not":{"a":{"x":1}}}`, "request_invalid body /not: not", "request_invalid body /not: not"},
			{`{"one":{"QTY":99}}`, "request_invalid body /one: nameCase", "request_invalid body /one: oneOf"},
			{`{"one":{"sku":"x"}}`, "request_invalid body /one: oneOf", "request_invalid body /one: oneOf"},
			{`{"one":{"qty":99}}`, "pass", "pass"},
			{`{"any":{"QTY":1}}`, "pass", "pass"},
			{`{"any":{"Qty":1}}`, "request_invalid body /any: nameCase", "pass"},
			{`{"deep":{"a":{"QTY":1}}}`, "pass", "pass"},
			{`{"deep":{"a":{"Qty":1}}}`, "request_invalid body /deep/a: nameCase", "pass"},
			// The second place reads the schemas below the first that the
			// two share, the top.
			{`{"any":{"QTY":1},"deep":{"a":{"QTY":1}}}`, "pass", "pass"},
			{`{"any":{"QTY":1},"deep":{"a":{"Qty":1}}}`, "request_invalid body /deep/a: nameCase", "pass"},
			{`{"if":{"QTY":9,"small":1}}`, "request_invalid body /if: nameCase", "request_invalid body /if/big: required"},
			{`{"if":{"qty":9,"small":1}}`, "request_invalid body /if/big: required", "request_invalid body /if/big: required"},
			{`{"if":{"qty":1,"small":1}}`, "pass", "pass"},
			{`{"all":{"QTY":1}}`, "request_invalid body /all: nameCase", "request_invalid body /all/qty: required"},
			{`{"extra":{"x":{"QTY":1}}}`, "request_invalid body /extra: nameCase", "pass"},
			{`{"spelled":{"x":{"QTY":1}}}`, "pass", "pass"},
			{`{"spelled":{"x":{"Qty":1}}}`, "request_invalid body /spelled: nameCase", "pass"},
			{`{"items":[{"qty":1},{"QTY":1},{"Qty":1}]}`, "request_invalid body /items/2: nameCase", "pass"},
			{`{"items":[{"qty":1},{"QTY":1}]}`, "pass", "pass"},
		} {
			if strings.HasPrefix(c.body, `{"if"`) && cond == "" {
				continue
			}
			r := send("POST", "/c", "application/json", c.body)
			if _, got := outcome(t, reject, r); got != c.reject {
				t.Errorf("%s %s under reject: %s, want %s", version, c.body, got, c.reject)
			}
			if _, got := outcome(t, allow, r); got != c.allow {
				t.Errorf("%s %s under allow: %s, want %s", version, c.body, got, c.allow)
			}
		}
	}
}

// The reading of the schemas on an object from the document counts on the
// work bound (spec 010, Work per request): for each item of an array, one
// unit for the schema of the items and two for each of the three schemas
// on the item, then one for the name against each of them.
func TestNameCaseReadCounts(t *testing.T) {
	doc := loadDoc(t, []byte(fmt.Sprintf(caseDoc, "3.1", "")))
	b, mt := mustBodies(t, doc), bodyOf(t, doc, "/c")
	const n = 1000
	v, err := decodeJSON([]byte(`{"items":[` + strings.TrimSuffix(strings.Repeat(`{"QTY":1},`, n), ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	left := func(ctx context.Context) int64 {
		work := int64(1 << 30)
		if v, err := b.validate(ctx, b.schemas[mt], []*openapi3.Schema{mt.Schema.Value}, v, &work); v != nil || err != nil {
			t.Fatalf("%s, %v", describe(t, v), err)
		}
		return work
	}
	if got, want := left(allowNameCase(context.Background()))-left(context.Background()), int64(n*(1+2*3+3)); got < want {
		t.Errorf("the reading counted %d units more than under allow, want at least %d", got, want)
	}
}

// allOfOf gives an allOf of n members, each a schema of its own that
// declares one name.
func allOfOf(prefix string, n int) string {
	var b strings.Builder
	b.WriteString("allOf: [")
	for i := range n {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "{ properties: { %s%d: { type: integer } } }", prefix, i)
	}
	b.WriteString("]")
	return b.String()
}

// cutDoc is a 3.1 document whose items of /l meet the schemas of items and
// of every member of prefixItems in the reading of nameCase. The load
// counts only the larger of them, so with members of 3,400 each the
// reading meets more than maxSameValue schemas at an item. P3 declares QTY
// in its second member; /other declares Qty, so that the reading runs for
// it.
const cutDoc = `openapi: 3.1.0
info: { title: t, version: "1" }
paths:
  /l:
    post:
      requestBody:
        content:
          application/json:
            schema: { type: array, items: { $ref: "#/components/schemas/X" }, prefixItems: [ { $ref: "#/components/schemas/P1" }, { $ref: "#/components/schemas/P2" }, { $ref: "#/components/schemas/P3" } ] }
      responses: { "204": { description: done } }
  /other:
    post:
      requestBody:
        content:
          application/json:
            schema: { type: object, properties: { Qty: { type: integer } } }
      responses: { "204": { description: done } }
components:
  schemas:
    X: { %s }
    P1: { %s }
    P2: { %s }
    P3: { anyOf: [ { type: object, properties: { qty: { type: integer } } }, { type: object, properties: { QTY: { type: integer } } } ] }
`

// The reading of nameCase stops at maxSameValue schemas on one value, as
// the load bounds them. Where it stops, it decides nothing, and the name
// passes as declared: a member that it left out may declare the name, and
// a valid body must not be refused (spec 010, Names in another case).
func TestNameCaseReadCut(t *testing.T) {
	for _, c := range []struct {
		members      int
		upper, mixed string // the verdicts of QTY and of Qty at the third item under reject
	}{
		{30, "pass", "request_invalid body /2: nameCase"},
		// 3 × 3,400 members and their 4 schemas pass maxSameValue.
		{3400, "pass", "pass"},
	} {
		doc := fmt.Sprintf(cutDoc, allOfOf("x", c.members), allOfOf("a", c.members), allOfOf("b", c.members))
		reject := checkerOf(t, doc, "")
		allow := reject.With(Options{AllowNameCase: true})
		for body, want := range map[string]string{`[{},{},{"QTY":1}]`: c.upper, `[{},{},{"Qty":1}]`: c.mixed} {
			r := send("POST", "/l", "application/json", body)
			if _, got := outcome(t, reject, r); got != want {
				t.Errorf("%d members, %s under reject: %s, want %s", c.members, body, got, want)
			}
			if _, got := outcome(t, allow, r); got != "pass" {
				t.Errorf("%d members, %s under allow: %s, want pass", c.members, body, got)
			}
		}
	}
}

// heavyDoc is a document whose object N holds itself under a and meets an
// allOf of 4,900 members on each level. /n2 declares QTY, so that the
// reading runs for it.
const heavyDoc = `openapi: %s
info: { title: t, version: "1" }
paths:
  /n:
    post:
      requestBody:
        content:
          application/json:
            schema: { $ref: "#/components/schemas/N" }
      responses: { "204": { description: done } }
  /n2:
    post:
      requestBody:
        content:
          application/json:
            schema: { type: object, properties: { QTY: { type: integer } } }
      responses: { "204": { description: done } }
components:
  schemas:
    N: { type: object, properties: { a: { $ref: "#/components/schemas/N" }, b: { $ref: "#/components/schemas/N" }, qty: { type: integer } }, %s }
`

// What the reading of nameCase keeps of the places it read stays within
// maxSameValue schemas, the deepest first, so a small body against many
// schemas on each level holds little more than one level does (spec 010,
// Memory). A place above what it keeps is read from the top again, and
// gives the schemas that a reading of its own gives.
func TestNameCaseReadMemory(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		doc := loadDoc(t, []byte(fmt.Sprintf(heavyDoc, version, allOfOf("p", 4900))))
		b, mt := mustBodies(t, doc), bodyOf(t, doc, "/n")
		const depth = 98
		body := strings.Repeat(`{"a":`, depth) + `{"QTY":1}` + strings.Repeat("}", depth)
		// The same with a b at the top and at the object above the last.
		branched := `{"b":{"QTY":1},"a":` + strings.Repeat(`{"a":`, depth-2) + `{"a":{"QTY":1},"b":{"QTY":1}}` + strings.Repeat("}", depth-1)
		v, err := decodeJSON([]byte(branched))
		if err != nil {
			t.Fatal(err)
		}
		top := []*openapi3.Schema{mt.Schema.Value}
		path := func(toks ...string) []string { return append(slices.Repeat([]string{"a"}, depth-len(toks)), toks...) }
		_, cc := withCaseCheck(context.Background(), top, v, b.declared)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		units := 0
		take := func(n int) bool { units += n; return true }
		for _, loc := range [][]string{path(), path("b"), path()[:depth-1], {"b"}, path(), path("b")} {
			on, ok := cc.on(loc, take)
			_, fresh := withCaseCheck(context.Background(), top, v, b.declared)
			want, _ := fresh.on(loc, func(int) bool { return true })
			if !ok || !slices.Equal(on, want) || len(on) != 4901 && len(loc) != depth-1 {
				t.Errorf("%s, %d levels: %d schemas, %v, want the %d of a reading of its own", version, len(loc), len(on), ok, len(want))
			}
			held := 0
			for _, set := range cc.sets[:cap(cc.sets)] {
				held += len(set)
			}
			if held > maxSameValue || held != cc.held {
				t.Errorf("%s, %d levels: the reading keeps %d schemas (%d counted), want at most %d", version, len(loc), held, cc.held, maxSameValue)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		// 10,000 pointers are 80 KB. Before, every level stayed: 4.87 MB.
		grown := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		if grown > 256<<10 {
			t.Errorf("%s: the reading holds %d bytes", version, grown)
		}
		t.Logf("%s: the reading holds %d bytes", version, grown)
		runtime.KeepAlive(cc)
		runtime.KeepAlive(doc)
		runtime.KeepAlive(v)
		runtime.KeepAlive(b)
		t.Logf("%s: %d units", version, units)
		// The check names the object, under reject only.
		reject := checkerOf(t, fmt.Sprintf(heavyDoc, version, allOfOf("p", 4900)), "")
		r := send("POST", "/n", "application/json", body)
		want := "request_invalid body " + strings.Repeat("/a", depth) + ": nameCase"
		if _, got := outcome(t, reject, r); got != want {
			t.Errorf("%s under reject: %s, want %s", version, got, want)
		}
		if _, got := outcome(t, reject.With(Options{AllowNameCase: true}), r); got != "pass" {
			t.Errorf("%s under allow: %s, want pass", version, got)
		}
	}
}
