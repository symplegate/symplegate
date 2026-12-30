package oas

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
)

// nameCase finds a name that folds to a declared one also at three times
// its length, and neither hashes nor folds a longer name: a body of one
// long name costs no copy of it (spec 010, Memory).
func TestNameCaseLongNames(t *testing.T) {
	e := oasload.NewNameCase(1)
	e.Declare("k")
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
		if got := clash(e, map[string]any{c.name: 0.0}); got != c.want {
			t.Errorf("%q against k: %v, want %v", c.name, got, c.want)
		}
	}
	long := map[string]any{strings.Repeat("a", 1<<16): 0.0}
	if n := testing.AllocsPerRun(10, func() { clash(e, long) }); n != 0 {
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
		if v, err := b.validate(ctx, b.Schemas[mt], []*openapi3.Schema{mt.Schema.Value}, v, &work); v != nil || err != nil {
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

// The body of the reading of TestNameCaseReadMemory of internal/oasload,
// which meets 4,900 schemas on each of 98 levels, ends the check at its
// object, under rules.nameCase: reject only.
func TestNameCaseReadMemory(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		const depth = 98
		body := strings.Repeat(`{"a":`, depth) + `{"QTY":1}` + strings.Repeat("}", depth)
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
