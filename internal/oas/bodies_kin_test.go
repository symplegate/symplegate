package oas

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// schemaGen makes random OpenAPI 3.0 schemas and JSON values for them. It
// leaves out what spec 010 checks differently from kin-openapi's own 3.0
// check: null and nullable, formats, discriminator, readOnly, writeOnly and
// a multipleOf with a fraction.
type schemaGen struct {
	r      *rand.Rand
	comps  int
	marker string // put into every string and every undeclared name, if set
}

var genNames = []string{"a", "b", "c", "d"}

func (g *schemaGen) schema(depth int) map[string]any {
	n := 9
	if depth <= 0 {
		n = 4 // scalars only
	}
	switch k := g.r.IntN(n); {
	case k == 0:
		s := map[string]any{"type": "integer"}
		g.bounds(s)
		if g.r.IntN(3) == 0 {
			s["multipleOf"] = 2 + g.r.IntN(2)
		}
		if g.r.IntN(4) == 0 {
			s["enum"] = []any{0, 1, 3}
		}
		return s
	case k == 1:
		s := map[string]any{"type": "number"}
		g.bounds(s)
		return s
	case k == 2:
		s := map[string]any{"type": "string"}
		if g.r.IntN(2) == 0 {
			s["minLength"] = g.r.IntN(3)
		}
		if g.r.IntN(2) == 0 {
			s["maxLength"] = 1 + g.r.IntN(4)
		}
		if g.r.IntN(3) == 0 {
			s["pattern"] = []string{"^a", "b$", "^[a-c]*$", "x"}[g.r.IntN(4)]
		}
		if g.r.IntN(4) == 0 {
			s["enum"] = []any{"a", "ab", "x"}
		}
		return s
	case k == 3:
		return map[string]any{"type": "boolean"}
	case k == 4:
		s := map[string]any{"type": "array", "items": g.schema(depth - 1)}
		if g.r.IntN(2) == 0 {
			s["minItems"] = g.r.IntN(3)
		}
		if g.r.IntN(2) == 0 {
			s["maxItems"] = 1 + g.r.IntN(3)
		}
		if g.r.IntN(3) == 0 {
			s["uniqueItems"] = true
		}
		return s
	case k == 5 || k == 6:
		s := map[string]any{"type": "object"}
		props := map[string]any{}
		for _, name := range genNames[:g.r.IntN(4)] {
			props[name] = g.schema(depth - 1)
		}
		if len(props) > 0 {
			s["properties"] = props
		}
		var required []any
		for name := range props {
			if g.r.IntN(2) == 0 {
				required = append(required, name)
			}
		}
		if len(required) > 0 {
			slices.SortFunc(required, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
			s["required"] = required
		}
		switch g.r.IntN(3) {
		case 0:
			s["additionalProperties"] = false
		case 1:
			s["additionalProperties"] = g.schema(depth - 1)
		}
		if g.r.IntN(4) == 0 {
			s["minProperties"] = 1
		}
		if g.r.IntN(4) == 0 {
			s["maxProperties"] = 2
		}
		return s
	case k == 7:
		if g.comps > 0 && g.r.IntN(2) == 0 {
			return map[string]any{"$ref": fmt.Sprintf("#/components/schemas/C%d", g.r.IntN(g.comps))}
		}
		return map[string]any{"not": g.schema(depth - 1)}
	default:
		of := []string{"allOf", "anyOf", "oneOf"}[g.r.IntN(3)]
		list := make([]any, 1+g.r.IntN(3))
		for i := range list {
			list[i] = g.schema(depth - 1)
		}
		return map[string]any{of: list}
	}
}

func (g *schemaGen) bounds(s map[string]any) {
	if g.r.IntN(2) == 0 {
		s["minimum"] = g.r.IntN(5) - 2
		s["exclusiveMinimum"] = g.r.IntN(2) == 0
	}
	if g.r.IntN(2) == 0 {
		s["maximum"] = g.r.IntN(5) - 2
		s["exclusiveMaximum"] = g.r.IntN(2) == 0
	}
}

// value makes a value that often fits s and often does not.
func (g *schemaGen) value(s map[string]any, comps map[string]any, depth int) any {
	if ref, ok := s["$ref"].(string); ok {
		s = comps[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
	}
	for _, of := range []string{"allOf", "anyOf", "oneOf"} {
		if list, ok := s[of].([]any); ok {
			return g.value(list[g.r.IntN(len(list))].(map[string]any), comps, depth)
		}
	}
	t, _ := s["type"].(string)
	if g.r.IntN(8) == 0 || t == "" {
		t = []string{"integer", "number", "string", "boolean", "array", "object"}[g.r.IntN(6)]
	}
	if depth <= 0 && (t == "array" || t == "object") {
		t = "integer"
	}
	switch t {
	case "integer":
		return float64(g.r.IntN(7) - 3)
	case "number":
		return float64(g.r.IntN(13)-6) / 2
	case "string":
		var sb strings.Builder
		for range g.r.IntN(5) {
			sb.WriteByte("abcx"[g.r.IntN(4)])
		}
		if g.marker != "" && g.r.IntN(2) == 0 {
			sb.WriteString(g.marker)
		}
		return sb.String()
	case "boolean":
		return g.r.IntN(2) == 0
	case "array":
		items, _ := s["items"].(map[string]any)
		if items == nil {
			items = map[string]any{}
		}
		out := make([]any, g.r.IntN(4))
		for i := range out {
			out[i] = g.value(items, comps, depth-1)
		}
		if len(out) > 1 && g.r.IntN(4) == 0 {
			out[1] = out[0]
		}
		return out
	default:
		out := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		for name, p := range props {
			if g.r.IntN(4) != 0 {
				out[name] = g.value(p.(map[string]any), comps, depth-1)
			}
		}
		if g.r.IntN(4) == 0 {
			name := "e"
			if g.marker != "" {
				name = "e" + g.marker
			}
			extra, _ := s["additionalProperties"].(map[string]any)
			if extra == nil {
				extra = map[string]any{}
			}
			out[name] = g.value(extra, comps, depth-1)
		}
		return out
	}
}

// genDocument makes a 3.0 document with n bodies and their values.
func genDocument(t *testing.T, seed uint64, n, values int, marker string) (*openapi3.T, map[string][]string) {
	g := &schemaGen{r: rand.New(rand.NewPCG(seed, 1)), marker: marker}
	comps := map[string]any{}
	for i := range 6 {
		comps[fmt.Sprintf("C%d", i)] = g.schema(2)
		g.comps = i + 1
	}
	paths := map[string]any{}
	bodies := map[string][]string{}
	for i := range n {
		s := g.schema(3)
		path := fmt.Sprintf("/b%d", i)
		paths[path] = map[string]any{"post": map[string]any{
			"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": s}}},
			"responses":   map[string]any{"204": map[string]any{"description": "done"}},
		}}
		for range values {
			raw, err := json.Marshal(g.value(s, comps, 4))
			if err != nil {
				t.Fatal(err)
			}
			bodies[path] = append(bodies[path], string(raw))
		}
	}
	raw, err := json.Marshal(map[string]any{
		"openapi":    "3.0.3",
		"info":       map[string]any{"title": "generated", "version": "1"},
		"paths":      paths,
		"components": map[string]any{"schemas": comps},
	})
	if err != nil {
		t.Fatal(err)
	}
	return loadDoc(t, raw), bodies
}

// Where spec 010 does not depart from it, the check gives the verdict of
// kin-openapi's own 3.0 check.
func TestBodiesAgreeWithKin(t *testing.T) {
	doc, bodies := genDocument(t, 1, 400, 25, "")
	b := mustBodies(t, doc)
	var pass, fail int
	for _, path := range slices.Sorted(maps.Keys(bodies)) {
		mt := bodyOf(t, doc, path)
		for _, body := range bodies[path] {
			var v any
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			kin := mt.Schema.Value.VisitJSON(v, openapi3.VisitAsRequest())
			ours := checkBody(t, b, mt, body)
			if (kin == nil) != (ours == nil) {
				schema, _ := json.Marshal(mt.Schema)
				t.Errorf("POST %s %s: kin %v, ours %q\nschema %s", path, body, kin, verdict(ours), schema)
				continue
			}
			if ours == nil {
				pass++
			} else {
				fail++
			}
		}
	}
	t.Logf("%d bodies passed, %d failed", pass, fail)
	if pass < 2000 || fail < 2000 {
		t.Errorf("%d passed and %d failed; the generator should give at least 2000 of each", pass, fail)
	}
}

// A marker in every string and in every undeclared name never appears in a
// violation (spec 010, Errors: no values, no foreign names).
func TestBodiesMarker(t *testing.T) {
	for i, marker := range []string{"MARKER7319", "4111111111111111", "7x9z8y6w"} {
		failed := bodiesMarker(t, marker)
		if i == 0 && failed < 1000 {
			t.Errorf("only %d bodies failed; the test needs violations", failed)
		}
	}
}

// bodiesMarker checks the bodies with a marker and gives the number that
// failed.
func bodiesMarker(t *testing.T, marker string) int {
	doc, generated := genDocument(t, 2, 300, 20, marker)
	b := mustBodies(t, doc)
	extra := loadFile(t, "bodies-3.1.yaml")
	eb := mustBodies(t, extra)
	cases := []struct {
		b    *bodies
		mt   *openapi3.MediaType
		body string
	}{
		{eb, bodyOf(t, extra, "/closed"), `{"` + marker + `":1}`},
		{eb, bodyOf(t, extra, "/closed"), `{"labels":{"` + marker + `":"x"}}`},
		{eb, bodyOf(t, extra, "/closed"), `{"groups":{"` + marker + `":{"size":"x"}}}`},
		{eb, bodyOf(t, extra, "/pets"), `{"petType":"` + marker + `"}`},
		{eb, bodyOf(t, extra, "/nullable"), `{"color":"` + marker + `"}`},
		{eb, bodyOf(t, extra, "/strings"), `{"code":"` + marker + `"}`},
		{eb, bodyOf(t, extra, "/formats"), `{"day":"` + marker + `"}`},
		{eb, bodyOf(t, extra, "/integers"), `{"small":7319e10}`},
		{eb, bodyOf(t, extra, "/closed"), `{"groups":{"` + marker + `":{"` + marker + `":1}}}`},
		{eb, bodyOf(t, extra, "/based"), `{"one":{"` + marker + `":1}}`},
	}
	for path, list := range generated {
		for _, body := range list {
			cases = append(cases, struct {
				b    *bodies
				mt   *openapi3.MediaType
				body string
			}{b, bodyOf(t, doc, path), body})
		}
	}
	var failed int
	for _, c := range cases {
		v := checkBody(t, c.b, c.mt, c.body)
		if v == nil {
			continue
		}
		failed++
		if s := fmt.Sprintf("%#v", *v); strings.Contains(s, marker) || strings.Contains(s, "7319") {
			t.Errorf("%s gave %s", c.body, s)
		}
	}
	return failed
}
