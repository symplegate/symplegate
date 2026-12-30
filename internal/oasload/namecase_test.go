package oasload

import (
	"encoding/json"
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
// folded name it declares (MaxFoldShrink).
func TestFoldShrinks(t *testing.T) {
	most := 0.0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(r)
		f := appendFold(nil, s)
		if len(s) > MaxFoldShrink*len(f) {
			t.Fatalf("%U folds from %d to %d bytes", r, len(s), len(f))
		}
		most = max(most, float64(len(s))/float64(len(f)))
	}
	if most != MaxFoldShrink {
		t.Errorf("folding shrinks a letter at most %v times, want %d", most, MaxFoldShrink)
	}
	// A byte that is no UTF-8 folds to U+FFFD, which is longer.
	if f := appendFold(nil, "\xff"); len(f) < 1 {
		t.Errorf("an invalid byte folds to %q", f)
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
		// The same with a b at the top and at the object above the last.
		branched := `{"b":{"QTY":1},"a":` + strings.Repeat(`{"a":`, depth-2) + `{"a":{"QTY":1},"b":{"QTY":1}}` + strings.Repeat("}", depth-1)
		var v any
		if err := json.Unmarshal([]byte(branched), &v); err != nil {
			t.Fatal(err)
		}
		top := []*openapi3.Schema{mt.Schema.Value}
		path := func(toks ...string) []string { return append(slices.Repeat([]string{"a"}, depth-len(toks)), toks...) }
		cc := &CaseCheck{Top: top, Value: v, Declared: b.Declared}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		units := 0
		take := func(n int) bool { units += n; return true }
		for _, loc := range [][]string{path(), path("b"), path()[:depth-1], {"b"}, path(), path("b")} {
			on, ok := cc.on(loc, take)
			fresh := &CaseCheck{Top: top, Value: v, Declared: b.Declared}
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
	}
}
