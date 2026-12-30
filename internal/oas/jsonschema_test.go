package oas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// compileSchema compiles a schema with the engine of the bodies, whose
// patterns count the steps of their matches.
func compileSchema(t *testing.T, schema string) *jsonschema.Schema {
	t.Helper()
	return compileWith(t, schema, countedPattern)
}

// compileWith compiles a schema with a regexp engine, nil for the
// library's own, Go's regexp.
func compileWith(t *testing.T, schema string, engine jsonschema.RegexpEngine) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseRegexpEngine(engine)
	if err := c.AddResource("https://pin.gatewright.invalid/s.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("https://pin.gatewright.invalid/s.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// leaves gives the errors without causes.
func leaves(err error) []*jsonschema.ValidationError {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return nil
	}
	var out []*jsonschema.ValidationError
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			out = append(out, e)
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	return out
}

// ValidateFirst stops at the first violation and still builds it, so that a
// body full of violations costs no more than a valid one; it visits the
// names of an object in order. This is the second change in
// third_party/jsonschema (third_party/README.md). If this test fails, the
// change is missing.
func TestJSONSchemaValidateFirst(t *testing.T) {
	const n = 100_000
	items := make([]any, n)
	for i := range items {
		items[i] = 1.0
	}
	object := map[string]any{}
	for i := range n {
		object[fmt.Sprintf("p%06d", i)] = 1.0
	}
	for _, c := range []struct {
		name, schema string
		value        any
		at           []string // the place of the one leaf
		kind         string
		allocs       float64 // at most; 0: fewer than Validate makes
	}{
		{"items", `{"type":"array","items":{"type":"string"}}`, items, []string{"0"}, "*kind.Type", 100},
		{"prefixItems", `{"type":"array","prefixItems":[{"type":"string"},{"type":"string"}],"items":{"type":"string"}}`, items, []string{"0"}, "*kind.Type", 100},
		// The library builds a map of every item, or every name, that is not
		// evaluated yet; sorting the names of a map costs one more.
		{"unevaluatedItems", `{"type":"array","unevaluatedItems":{"type":"string"}}`, items, []string{"0"}, "*kind.Type", 1000},
		{"properties", `{"type":"object","additionalProperties":{"type":"string"}}`, object, []string{"p000000"}, "*kind.Type", 100},
		{"propertyNames", `{"type":"object","propertyNames":{"maxLength":3}}`, object, nil, "*kind.MaxLength", 100},
		{"unevaluatedProperties", `{"type":"object","unevaluatedProperties":{"type":"string"}}`, object, []string{"p000000"}, "*kind.Type", 1000},
		{"allOf", `{"allOf":[{"type":"string"},{"type":"boolean"}]}`, 1.0, nil, "*kind.Type", 100},
		{"nested", `{"type":"object","properties":{"list":{"type":"array","items":{"type":"string"}}}}`, map[string]any{"list": items}, []string{"list", "0"}, "*kind.Type", 100},
		{"$ref", `{"$ref":"#/$defs/a","$defs":{"a":{"type":"array","items":{"type":"string"}}}}`, items, []string{"0"}, "*kind.Type", 100},
		{"draft-07 items", `{"$schema":"http://json-schema.org/draft-07/schema#","type":"array","items":{"type":"string"}}`, items, []string{"0"}, "*kind.Type", 100},
		{"draft-07 additionalItems", `{"$schema":"http://json-schema.org/draft-07/schema#","type":"array","items":[{"type":"number"}],"additionalItems":{"type":"string"}}`, items, []string{"1"}, "*kind.Type", 100},
		{"draft-07 items list", `{"$schema":"http://json-schema.org/draft-07/schema#","type":"array","items":[{"type":"string"},{"type":"string"}]}`, items, []string{"0"}, "*kind.Type", 100},
		// contains checks every item, but builds no error for one.
		{"contains", `{"type":"array","contains":{"type":"string"}}`, items, nil, "*kind.Contains", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := compileSchema(t, c.schema)
			var err error
			allocs := testing.AllocsPerRun(1, func() { err = s.ValidateFirst(c.value) })
			got := leaves(err)
			if len(got) != 1 {
				t.Fatalf("ValidateFirst gave %d leaves, want 1", len(got))
			}
			if k := fmt.Sprintf("%T", got[0].ErrorKind); k != c.kind || !slices.Equal(got[0].InstanceLocation, c.at) {
				t.Errorf("leaf %s at %q, want %s at %q", k, got[0].InstanceLocation, c.kind, c.at)
			}
			all := testing.AllocsPerRun(1, func() { err = s.Validate(c.value) })
			if n := len(leaves(err)); n <= 1 && c.name != "allOf" {
				t.Errorf("Validate gave %d leaves; the case does not test the stop", n)
			}
			switch {
			case c.allocs > 0 && allocs > c.allocs:
				t.Errorf("ValidateFirst made %.0f allocations, want at most %.0f", allocs, c.allocs)
			case c.allocs == 0 && allocs > all*0.9:
				t.Errorf("ValidateFirst made %.0f allocations and Validate %.0f; want clearly fewer", allocs, all)
			}
		})
	}
}

// ValidateFirst gives a valid value no error, and its first violation is
// the first in the order of the keywords and of the names.
func TestJSONSchemaValidateFirstOrder(t *testing.T) {
	s := compileSchema(t, `{"type":"object","required":["z"],"properties":{"b":{"type":"string"},"a":{"type":"string","minLength":3,"pattern":"^x"}}}`)
	if err := s.ValidateFirst(map[string]any{"z": 1.0, "a": "xyz"}); err != nil {
		t.Fatalf("a valid value gave %v", err)
	}
	for _, c := range []struct {
		value any
		kind  string
		at    string
	}{
		{map[string]any{"a": 1.0, "b": 1.0}, "*kind.Required", ""},
		{map[string]any{"z": 1.0, "b": 1.0, "a": 1.0}, "*kind.Type", "a"},
		{map[string]any{"z": 1.0, "b": 1.0, "a": "y"}, "*kind.MinLength", "a"}, // minLength comes before pattern
	} {
		for range 50 {
			got := leaves(s.ValidateFirst(c.value))
			if len(got) == 0 {
				t.Fatalf("%v gave no error", c.value)
			}
			if k, at := fmt.Sprintf("%T", got[0].ErrorKind), strings.Join(got[0].InstanceLocation, "/"); k != c.kind || at != c.at {
				t.Fatalf("%v gave %s at %q, want %s at %q", c.value, k, at, c.kind, c.at)
			}
		}
	}
	// An object of two names is in order too.
	two := compileSchema(t, `{"properties":{"a":{"type":"string"},"b":{"type":"string"}}}`)
	for range 50 {
		got := leaves(two.ValidateFirst(map[string]any{"a": 1.0, "b": 1.0}))
		if len(got) != 1 || strings.Join(got[0].InstanceLocation, "/") != "a" {
			t.Fatalf("two names gave %v, want a type error at a", got)
		}
	}
	// The order is that of the keywords, not of the places: the names of
	// a schema come before additionalProperties: false, also when the name
	// that fails is the last one, the items of an array before contains,
	// propertyNames before dependentSchemas, which comes before
	// dependentRequired, and
	// keywords of an object before allOf (spec 010, Place and rule of an
	// OpenAPI violation).
	for _, c := range []struct {
		schema   string
		value    any
		kind, at string
	}{
		{`{"properties":{"m":{"type":"integer"},"q":{"type":"integer"}},"additionalProperties":false}`, map[string]any{"a": 1.0, "m": "x", "q": 1.0}, "*kind.Type", "m"},
		// An object with fewer names than properties declares is in order too.
		{`{"properties":{"a":{"type":"string"},"b":{},"c":{"type":"string"},"d":{}}}`, map[string]any{"c": 1.0, "a": 1.0}, "*kind.Type", "a"},
		{`{"properties":{"m":{"type":"integer"},"q":{}},"additionalProperties":false}`, map[string]any{"a": 1.0, "m": "x"}, "*kind.Type", "m"},
		{`{"items":{"type":"integer"},"contains":{"const":5}}`, []any{"x"}, "*kind.Type", "0"},
		{`{"items":{"type":"integer"},"contains":{"const":5}}`, []any{1.0, "x"}, "*kind.Type", "1"},
		{`{"propertyNames":{"maxLength":1},"dependentRequired":{"aa":["b"]}}`, map[string]any{"aa": 1.0}, "*kind.MaxLength", ""},
		{`{"propertyNames":{"maxLength":1},"dependentSchemas":{"aa":{"required":["b"]}}}`, map[string]any{"aa": 1.0}, "*kind.MaxLength", ""},
		{`{"dependentSchemas":{"aa":{"required":["b"]}},"dependentRequired":{"aa":["c"]}}`, map[string]any{"aa": 1.0}, "*kind.Required", ""},
		{`{"properties":{"a":{"type":"string"}},"allOf":[{"minProperties":3}]}`, map[string]any{"a": 1.0}, "*kind.Type", "a"},
		{`{"properties":{"b":{"type":"string"}},"allOf":[{"properties":{"a":{"type":"string"}}}]}`, map[string]any{"a": 1.0, "b": 1.0}, "*kind.Type", "b"},
	} {
		s := compileSchema(t, c.schema)
		for range 50 {
			got := leaves(s.ValidateFirst(c.value))
			if len(got) != 1 {
				t.Fatalf("%s: %v gave %d errors, want 1", c.schema, c.value, len(got))
			}
			if k, at := fmt.Sprintf("%T", got[0].ErrorKind), strings.Join(got[0].InstanceLocation, "/"); k != c.kind || at != c.at {
				t.Fatalf("%s: %v gave %s at %q, want %s at %q", c.schema, c.value, k, at, c.kind, c.at)
			}
		}
	}
	// Once minLength has failed, pattern does not run: minLength comes
	// first by name, and the match would cost for nothing (spec 010,
	// Memory).
	for _, c := range []struct {
		value, kind string
	}{{"yy", "*kind.MinLength"}, {"yyy", "*kind.Pattern"}} {
		if got := leaves(s.ValidateFirst(map[string]any{"z": 1.0, "a": c.value})); len(got) != 1 || fmt.Sprintf("%T", got[0].ErrorKind) != c.kind {
			t.Errorf("%q gave %d leaves, want one %s", c.value, len(got), c.kind)
		}
	}
	// After the first failing group of keywords, nothing else is checked.
	for _, c := range []struct {
		schema string
		value  any
	}{
		{`{"$ref":"#/$defs/a","minimum":5,"$defs":{"a":{"maximum":0}}}`, 1.0},
		{`{"type":"object","required":["a"],"allOf":[{"required":["b"]}]}`, map[string]any{}},
		{`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","required":["a"],"dependencies":{"b":["c"]}}`, map[string]any{"b": 1.0}},
	} {
		s := compileSchema(t, c.schema)
		if n, all := len(leaves(s.ValidateFirst(c.value))), len(leaves(s.Validate(c.value))); n != 1 || all < 2 {
			t.Errorf("%s: ValidateFirst gave %d leaves and Validate %d, want 1 and more", c.schema, n, all)
		}
	}
}

// ValidateFirst sorts the names of an object only where the order can
// decide the violation or the work: in a schema with patternProperties or
// a schema in additionalProperties. A schema whose names meet only
// properties, as in the if and the not below, looks up the declared names,
// which are in order already. A valid object behind a chain of such
// schemas is sorted once; sorting it at each schema made the check of
// 8 MB several times slower.
func TestJSONSchemaValidateFirstSorts(t *testing.T) {
	const keys = 10_000
	obj := make(map[string]any, keys)
	for i := range keys {
		obj["k"+strconv.Itoa(i)] = float64(i)
	}
	for _, link := range []string{
		`"allOf":[{"$ref":"#/$defs/A%[2]d"}],"if":{"required":["x"]},"then":{"$ref":"#/$defs/A%[2]d"}`,
		`"allOf":[{"$ref":"#/$defs/A%[2]d"}],"if":{"properties":{"k1":{"type":"number"}}},"then":{"required":["k1"]}`,
		`"allOf":[{"$ref":"#/$defs/A%[2]d"}],"not":{"properties":{"k1":{"type":"string"}}}`,
	} {
		var defs []string
		for i := range 5 {
			defs = append(defs, fmt.Sprintf(`"A%d":{"type":"object",`+link+`}`, i, i+1))
		}
		defs = append(defs, `"A5":{"type":"object","additionalProperties":{"type":"integer"}}`)
		s := compileSchema(t, `{"$ref":"#/$defs/A0","$defs":{`+strings.Join(defs, ",")+`}}`)
		if err := s.ValidateFirst(obj); err != nil {
			t.Fatal(err)
		}
		var v any = obj
		first := testing.AllocsPerRun(3, func() { _ = s.ValidateFirst(v) })
		all := testing.AllocsPerRun(3, func() { _ = s.Validate(v) })
		if first > all+1 {
			t.Errorf("%s: ValidateFirst made %v allocations, Validate %v: the names are sorted more than once", link, first, all)
		}
	}
}

// A float64 meets the numeric keywords, enum and const as its decimal form
// does, and the fast paths for float64 give the same verdicts as that
// form, which the release checks; they build nothing where they apply. This is the third
// change in third_party/jsonschema (third_party/README.md). If this test
// fails, the change is missing or gives other verdicts than the release.
func TestJSONSchemaFloats(t *testing.T) {
	for _, c := range []struct {
		schema string
		value  float64
		pass   bool
		fast   bool // the check builds no big.Rat
	}{
		// type integer: a float64 without a fraction.
		{`{"type":"integer"}`, 1, true, true},
		{`{"type":"integer"}`, math.Copysign(0, -1), true, true},
		{`{"type":"integer"}`, 1e300, true, true},
		{`{"type":"integer"}`, 9007199254740993, true, true}, // read as 2^53
		{`{"type":"integer"}`, 1.5, false, true},
		{`{"type":"integer"}`, 0.1, false, true},
		// A bound that is no float64 but the shortest decimal form of one:
		// that float64 equals it, and the others lie below or above.
		{`{"maximum":0.1}`, 0.09999999999999999, true, true},
		{`{"maximum":0.1}`, 0.1, true, true},
		{`{"maximum":0.1}`, 0.10000000000000002, false, true},
		{`{"exclusiveMaximum":0.1}`, 0.1, false, false},
		{`{"minimum":0.1}`, 0.1, true, true},
		{`{"exclusiveMinimum":0.1}`, 0.1, false, false},
		// The float64 of 0.1 itself is a bound that its float64 equals but
		// its shortest form, 0.1, lies below: only the exact comparison
		// tells.
		{`{"maximum":0.1000000000000000055511151231257827021181583404541015625}`, 0.1, true, false},
		{`{"minimum":0.1000000000000000055511151231257827021181583404541015625}`, 0.1, false, false},
		// Bounds that round to the float64 of 0.1 or 2^53 but lie beside it.
		{`{"maximum":0.0999999999999999999}`, 0.1, false, false},
		{`{"minimum":0.10000000000000001}`, 0.1, false, false},
		{`{"minimum":9007199254740993}`, 9007199254740992, false, false},
		{`{"maximum":9007199254740993}`, 9007199254740992, true, false},
		// Bounds that are a float64, and bounds beyond float64.
		{`{"exclusiveMinimum":5}`, 5, false, false},
		{`{"exclusiveMinimum":5}`, 5.000000000000001, true, true},
		{`{"type":"number","maximum":1e308}`, 1e308, true, true},
		{`{"minimum":0}`, 0, true, true},
		{`{"minimum":0}`, math.Copysign(0, -1), true, true},
		{`{"maximum":0.5}`, 0.5, true, true},
		{`{"type":"number","maximum":1e308}`, 0, true, true},
		{`{"type":"number","maximum":1e308}`, 1.7976931348623157e308, false, true},
		{`{"maximum":1e400}`, 1.7976931348623157e308, true, true},
		{`{"minimum":-1e400}`, -1.7976931348623157e308, true, true},
		// multipleOf: integers below 2^53 take the fast path.
		{`{"multipleOf":3}`, 9, true, true},
		{`{"multipleOf":3}`, -9, true, true},
		{`{"multipleOf":3}`, 10, false, true},
		{`{"multipleOf":3}`, 7.5, false, true},
		{`{"multipleOf":3}`, 4503599627370495.5, false, true},
		{`{"multipleOf":5}`, 1e23, true, false}, // its float64 is 99999999999999991611392
		// Above 2^53 the float64 is 100000000000000016, which math.Mod finds
		// no multiple of 10; the release reads its decimal form, 1.0000000000000002e+17.
		{`{"multipleOf":10}`, 100000000000000016, true, false},
		{`{"multipleOf":10}`, 9007199254740992, false, false}, // 2^53 itself takes the path of the release
		{`{"multipleOf":0.5}`, 7.5, true, false},
		{`{"multipleOf":0.01}`, 0.07, true, false},
		{`{"multipleOf":0.01}`, 0.015, false, false},
		{`{"multipleOf":9007199254740993}`, 0, true, false},
		// enum and const look a float64 up among the numbers that are the
		// shortest decimal form of a float64; no other number can equal it.
		{`{"enum":[1,2,3]}`, 3, true, true},
		{`{"enum":[1,2,3]}`, 4, false, true},
		{`{"enum":["x",0.1]}`, 0.1, true, true},
		{`{"enum":[1.0,1e2]}`, 100, true, true},
		{`{"enum":[-0]}`, 0, true, true},
		{`{"enum":[0]}`, math.Copysign(0, -1), true, true},
		{`{"enum":[0.10000000000000001]}`, 0.1, false, true},
		{`{"enum":[9007199254740993]}`, 9007199254740992, false, true},
		{`{"enum":[1e400]}`, 1.7976931348623157e308, false, true},
		{`{"enum":[1e-400]}`, 0, false, true},
		{`{"enum":[-0.0e-7]}`, 0, true, true},
		{`{"const":5}`, 5, true, true},
		{`{"const":5}`, 5.5, false, true},
		{`{"const":1e21}`, 1e21, true, true},
		{`{"const":0.10000000000000001}`, 0.1, false, true},
	} {
		s := compileSchema(t, c.schema)
		exact := json.Number(strconv.FormatFloat(c.value, 'g', -1, 64))
		got, release := s.ValidateFirst(c.value), s.ValidateFirst(exact)
		if (got == nil) != c.pass || (release == nil) != c.pass {
			t.Errorf("%s with %v: %v, with its decimal form %v; want pass %v", c.schema, c.value, got, release, c.pass)
		}
		if raceEnabled {
			continue // the race detector drops items of sync.Pool, which changes the counts by one
		}
		var v, e any = c.value, exact
		fast := testing.AllocsPerRun(10, func() { _ = s.ValidateFirst(v) })
		slow := testing.AllocsPerRun(10, func() { _ = s.ValidateFirst(e) })
		if c.pass && (fast < slow) != c.fast {
			t.Errorf("%s with %v: %v allocations, %v with its decimal form; want the fast path %v", c.schema, c.value, fast, slow, c.fast)
		}
	}
}

// uniqueItems compares two float64 with ==, which gives the verdict of
// their decimal forms, and builds no big.Rat for it (third change).
func TestJSONSchemaFloatsCompared(t *testing.T) {
	s := compileSchema(t, `{"uniqueItems":true}`)
	var floats, numbers []any
	for i := range 20 {
		floats = append(floats, float64(i)/4)
		numbers = append(numbers, json.Number(strconv.FormatFloat(float64(i)/4, 'g', -1, 64)))
	}
	for _, c := range []struct {
		items []any
		pass  bool
	}{{floats, true}, {append(slices.Clone(floats[:19]), 0.0), false}, {append(slices.Clone(floats[:19]), math.Copysign(0, -1)), false}} {
		if err := s.ValidateFirst(c.items); (err == nil) != c.pass {
			t.Errorf("%v: %v, want pass %v", c.items, err, c.pass)
		}
	}
	if raceEnabled {
		return
	}
	var f, n any = floats, numbers
	if fast, slow := testing.AllocsPerRun(10, func() { _ = s.ValidateFirst(f) }), testing.AllocsPerRun(10, func() { _ = s.ValidateFirst(n) }); fast*10 > slow {
		t.Errorf("20 float64: %v allocations, %v with their decimal forms", fast, slow)
	}
}

// An enum sorts its numbers without a big.Rat where one would be costly:
// for a number that rounds to 0 or beyond float64, which can have an
// exponent of a million digits' worth. 3,000 such members took about a
// second to parse into big.Rat.
func TestJSONSchemaEnumIndex(t *testing.T) {
	members := strings.TrimSuffix(strings.Repeat("1e-100000,", 3000), ",")
	var s *jsonschema.Schema
	took := timed(func() { s = compileSchema(t, `{"enum":[`+members+`]}`) })
	if b := bar(300 * time.Millisecond); took.over(b) {
		t.Errorf("the compile took %v, %v", took, b)
	}
	if err := s.ValidateFirst(0.0); err == nil {
		t.Error("0 equals 1e-100000")
	}
}

// An enum or a const compares a number of a body with a number of an array
// or an object of its members as equals compares their decimal forms, and
// builds no big.Rat for it (third change): comparing [1e-300, …] of 8 MB
// with ten such members took 9.4 s, about 0.8 µs for each number. A number
// of a body equals one of a member exactly when the member holds its
// shortest decimal form; the decimal form of a member may hold more digits
// or zeros, or be the shortest form of no float64.
func TestJSONSchemaEnumMembers(t *testing.T) {
	texts := []string{"1e-300", "1.0e-300", "1E-300", "10e-301", "1.00000000000000000001e-300", "0.1", "0.10000000000000001",
		"0.1000000000000000055511151231257827021181583404541015625", "100", "1e2", "100.000", "1e400", "1e-400", "0", "-0", "0.0e5",
		"9007199254740993", "9007199254740992", "5e-324", "-2.5", "-2.50E0"}
	floats := []float64{1e-300, 0.1, 100, 0, math.Copysign(0, -1), 9007199254740992, 5e-324, -2.5}
	for _, text := range texts {
		want, _ := new(big.Rat).SetString(text)
		for _, keyword := range []string{"enum", "const"} {
			schema := `{"enum": [[` + text + `], {"a": [` + text + `]}]}`
			if keyword == "const" {
				schema = `{"const": {"a": [` + text + `]}}`
			}
			s := compileSchema(t, schema)
			for _, f := range floats {
				got, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
				equal := got.Cmp(want) == 0
				for _, v := range []any{map[string]any{"a": []any{f}}, map[string]any{"a": []any{json.Number(strconv.FormatFloat(f, 'g', -1, 64))}}} {
					if err := s.ValidateFirst(v); (err == nil) != equal {
						t.Errorf("%s with %v: %v, want pass %v", schema, v, err, equal)
					}
				}
			}
		}
	}
	if raceEnabled {
		return
	}
	numbers := "[" + strings.TrimSuffix(strings.Repeat("1e-300,", 100), ",") + "]"
	s := compileSchema(t, `{"enum": [`+numbers+`, `+strings.Replace(numbers, "1e-300]", "2]", 1)+`]}`)
	items := make([]any, 100)
	for i := range items {
		items[i] = 1e-300
	}
	var v any = items
	if n := testing.AllocsPerRun(10, func() { _ = s.ValidateFirst(v) }); n > 20 {
		t.Errorf("an array of 100 numbers against an enum: %v allocations, want no big.Rat", n)
	}
}

// ValidateFirstWithin, the sixth change in third_party/jsonschema, stops
// once the check has done as much work as it may, or once its context ends
// (spec 010, Memory). A unit is a schema that the check meets on a value, a
// name or an item that a keyword walks or looks up, a name that
// unevaluatedProperties keeps track of, three for each value that
// uniqueItems hashes or compares, 16 bytes of a string for each keyword
// that reads it, once more for each pattern that a name is matched
// against, and 256 bytes of a name or a string that a keyword hashes or
// compares. The costly kinds count more: two units for a schema that
// checks the same value as the schema it belongs to, and one for each 16
// schemas above it on the value, three for an error, four for a number
// read exactly and more for its exponent, four for a number of an enum
// that is no float64, three for each name or item copied into a map of
// more than 262,144, and one for every four compares of a sort. A schema without a keyword for the names of an object does not
// walk them, and one whose names meet only properties looks up the
// declared names, or walks the names of the object if they are fewer. An
// enum looks a string or a float64 up. A failure that a not turns into a
// pass does not let the check go on.
func TestJSONSchemaValidateFirstWithin(t *testing.T) {
	object := func(n int, name func(i int) string) map[string]any {
		m := map[string]any{}
		for i := range n {
			m[name(i)] = 0.0
		}
		return m
	}
	numbers := func(n int) []any {
		a := make([]any, n)
		for i := range a {
			a[i] = float64(i)
		}
		return a
	}
	key := func(i int) string { return fmt.Sprintf("k%d", i) }
	// quoted gives a JSON array of n names, and entries n entries of a
	// dependentRequired that no object of a, b and c meets.
	quoted := func(n int, name func(i int) string) string {
		var all []string
		for i := range n {
			all = append(all, strconv.Quote(name(i)))
		}
		return "[" + strings.Join(all, ", ") + "]"
	}
	var names []string
	for i := range 32 {
		names = append(names, strconv.Quote(key(i))+`: {}`)
	}
	declared := strings.Join(names, ", ")
	entries := func(n int) []string {
		var all []string
		for i := range n {
			all = append(all, fmt.Sprintf(`"m%d": ["x"]`, i))
		}
		return all
	}
	// chain refers through 20 levels of allOf and $ref, 39 schemas on one
	// value below the root.
	var levels []string
	for i := range 19 {
		levels = append(levels, fmt.Sprintf(`"a%d": {"allOf": [{"$ref": "#/$defs/a%d"}]}`, i, i+1))
	}
	chain := `{"$defs": {` + strings.Join(levels, ", ") + `, "a19": {"type": "integer"}}, "$ref": "#/$defs/a0"}`
	abc := object(3, func(i int) string { return string(rune('a' + i)) })
	long := strings.Repeat("a", 32)  // two units for each keyword that reads it
	k512 := strings.Repeat("k", 512) // two units for each hash or comparison
	a256 := strings.Repeat("a", 256) // one unit for each hash, 16 for each read
	for _, c := range []struct {
		name, schema string
		v            any
		units        int64
	}{
		{"the root, the walk and three items", `{"items": {"type": "integer"}}`, []any{0.0, 0.0, 0.0}, 7},
		// The member checks the value of the not, two units, and builds
		// an error, three.
		{"a not and its member", `{"not": {"type": "string"}}`, 0.0, 6},
		// Each item meets its schema, the member of allOf and the target
		// of the $ref, two units each.
		{"a $ref counts on its own", `{"$defs": {"x": {"type": "integer"}}, "items": {"allOf": [{"$ref": "#/$defs/x"}]}}`, []any{0.0, 0.0}, 13},
		// The first member builds an error.
		{"an error counts three units", `{"anyOf": [{"type": "string"}, {"type": "integer"}]}`, 0.0, 8},
		// The k-th schema of a chain on one value walks k scopes for its
		// check of cycles, one unit for each 16: the 39 schemas count two
		// units each, and those from the 16th one more, from the 32nd two.
		{"a chain on one value counts the scopes of its check of cycles", chain, 0.0, 111},
		// An array of an enum is compared with each member, two units for
		// its two values; a number that is the shortest form of no float64
		// counts four units more.
		{"an enum counts a number that no float64 equals", `{"enum": [[1.00000000000000000001e-300], [1e-300]]}`, []any{1e-300}, 9},
		{"an object without a keyword for its names", `{"type": "object"}`, abc, 1},
		{"properties look up their names", `{"properties": {"a": {}}}`, abc, 3},
		{"properties walk the names of a smaller object", `{"properties": {"a": {}, "b": {}, "c": {}, "d": {}}}`, map[string]any{"a": 0.0}, 3},
		{"properties hash a long name", `{"properties": {"` + k512 + `": {}}}`, map[string]any{k512: 0.0, "b": 0.0}, 5},
		{"additionalProperties walk every name", `{"additionalProperties": {}}`, map[string]any{k512: 0.0}, 5},
		// A pattern counts one unit for each 8 steps of its match
		// (TestMatchStringCountedSteps in third_party/regexp pins the
		// steps). ^a takes fewer on a name of 32 bytes.
		{"a small pattern counts one unit for a name", `{"patternProperties": {"^a": {}}}`, map[string]any{long: 0.0}, 4},
		{"patternProperties try each pattern", `{"patternProperties": {"^x": {}, "^y": {}}}`, abc, 10},
		// a{0,99}$ has 201 instructions, so the backtracker matches it on
		// 256 bytes and visits 47,072 states. b{0,99}$ takes 1,048 steps.
		// Both patterns match every name, so the value meets two schemas.
		{"patternProperties count the steps of the match for a name", `{"patternProperties": {"a{0,99}$": {}}}`, map[string]any{a256: 0.0}, 5890},
		{"patternProperties add the steps of their patterns", `{"patternProperties": {"a{0,99}$": {}, "b{0,99}$": {}}}`, map[string]any{a256: 0.0}, 6021},
		// required and dependentRequired look up one name for a unit: a
		// lookup in an object of 690,000 names took as long as a unit.
		{"required looks up a name for a unit", `{"required": ` + quoted(32, key) + `}`, object(32, key), 33},
		{"required hashes a long name", `{"required": ["` + k512 + `"]}`, map[string]any{k512: 0.0}, 4},
		{"dependentRequired looks up its names", `{"dependentRequired": {` + strings.Join(entries(32), ", ") + `}}`, abc, 33},
		{"dependentRequired hashes a long name", `{"dependentRequired": {"` + k512 + `": ["a"]}}`, abc, 4},
		{"dependentRequired looks up the names that apply", `{"dependentRequired": {"a": ` + quoted(32, key) + `}}`, object(33, func(i int) string {
			if i == 32 {
				return "a"
			}
			return key(i)
		}), 34},
		{"propertyNames walk the names and check each", `{"propertyNames": {"maxLength": 99}}`, object(2, key), 5},
		{"propertyNames hash a long name", `{"propertyNames": {}}`, map[string]any{k512: 0.0}, 5},
		{"propertyNames sort the names", `{"propertyNames": {}}`, object(32, key), 105},
		{"unevaluatedProperties keep track of the names", `{"allOf": [{"properties": {"a": {}}}], "unevaluatedProperties": {}}`, object(2, func(i int) string { return string(rune('a' + i)) }), 10},
		{"unevaluatedProperties hash a long name", `{"unevaluatedProperties": {}}`, map[string]any{k512: 0.0}, 5},
		{"uniqueItems compares a few items", `{"uniqueItems": true}`, numbers(3), 10},
		{"uniqueItems compares the values of items", `{"uniqueItems": true}`, []any{[]any{1.0, 2.0}, []any{3.0, 4.0}, []any{5.0, 6.0}}, 28},
		{"uniqueItems compares strings by their bytes", `{"uniqueItems": true}`, []any{k512 + "1", k512 + "2", k512 + "3"}, 28},
		// A number that uniqueItems hashes counts three units and four
		// for its exact value.
		{"uniqueItems hashes many items", `{"uniqueItems": true}`, numbers(21), 148},
		{"uniqueItems hashes strings without an exact value", `{"uniqueItems": true}`, []any{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u"}, 64},
		{"an enum looks a string up by its bytes", `{"enum": ["x", "` + k512 + `"]}`, k512, 3},
		{"an enum looks a number up", `{"enum": [1, 2]}`, 2.0, 1},
		{"an enum compares an object with each object", `{"enum": [{"a": 1}, {"a": 2}, "x"]}`, map[string]any{"a": 2.0}, 5},
		{"a const looks a number up", `{"const": 3}`, 3.0, 1},
		// A member of a oneOf or an anyOf is checked as with boolResult:
		// the names whose schema has a const or an enum come first, and
		// the check of the member stops at the first that fails.
		{"an anyOf checks a const first", `{"anyOf": [{"properties": {"t": {"const": "b"}, "a": {"type": "integer"}, "b": {"type": "integer"}}}, {"properties": {"t": {"const": "a"}}}]}`, map[string]any{"t": "a", "a": 1.0, "b": 1.0}, 12},
		{"a oneOf checks a const first", `{"oneOf": [{"properties": {"t": {"const": "b"}, "a": {"type": "integer"}, "b": {"type": "integer"}}}, {"properties": {"t": {"const": "a"}}}]}`, map[string]any{"t": "a", "a": 1.0, "b": 1.0}, 12},
		{"a oneOf checks a const behind a $ref first", `{"$defs": {"T": {"const": "b"}}, "oneOf": [{"properties": {"t": {"$ref": "#/$defs/T"}, "a": {"type": "integer"}, "b": {"type": "integer"}}}, {"properties": {"t": {"const": "a"}}}]}`, map[string]any{"t": "a", "a": 1.0, "b": 1.0}, 17},
		{"a oneOf checks a const first after the match", `{"oneOf": [{"properties": {"t": {"const": "a"}}}, {"properties": {"t": {"const": "b"}, "a": {"type": "integer"}, "b": {"type": "integer"}}}]}`, map[string]any{"t": "a", "a": 1.0, "b": 1.0}, 12},
		// The check sorts the names it walks: 32 names take 32·5
		// compares, 40 units, and 31 names 31.
		{"a walk sorts the names", `{"additionalProperties": {"type": "integer"}}`, object(32, key), 105},
		{"unevaluatedProperties sort the names that are left", `{"unevaluatedProperties": {}}`, object(32, key), 105},
		{"properties sort the names of a smaller object", `{"properties": {` + declared + `}}`, object(31, key), 94},
		// A number that a keyword reads exactly counts four units: a
		// maximum equal to the number that is not its shortest form, and a
		// multipleOf whose divisor is not an integer, which counts four
		// more. 0.1 rounds to the number.
		{"a maximum reads an equal number exactly", `{"maximum": 0.1000000000000000000001}`, 0.1, 5},
		{"a minimum that is the shortest form of the number does not", `{"minimum": 0}`, 0.0, 1},
		{"a minimum below the number does not", `{"minimum": 0}`, 1.0, 1},
		{"a multipleOf of 0.01 reads the number exactly", `{"multipleOf": 0.01}`, 19.99, 9},
		{"a multipleOf of 2 does not", `{"multipleOf": 2}`, 4.0, 1},
		// The exact read counts one more unit for each 16 of the decimal
		// exponent, 18 for about 1e-300, and the quotient half the share
		// of the exponent and of the 318 digits of 1e-316, 18 more.
		{"an exact read counts the exponent of the number", `{"maximum": 1.00000000000000000001e-300}`, 1e-300, 23},
		{"a multipleOf counts the exponent and the digits of the divisor", `{"multipleOf": 1e-316}`, 1e-300, 45},
		{"contains walks the items and checks each", `{"contains": {"type": "integer"}}`, []any{0.0, 0.0}, 5},
		{"prefixItems and items walk their items", `{"prefixItems": [{}, {}], "items": {}}`, []any{0.0, 0.0, 0.0}, 7},
		{"maxLength reads the string", `{"maxLength": 99}`, long, 3},
		{"maxLength reads the string and a pattern counts its steps", `{"pattern": "a{0,99}$", "maxLength": 99}`, long, 11},
		// The onepass machine takes 515 steps for ^[a-z]+$ on 256 bytes.
		{"a pattern counts the steps of its match", `{"pattern": "^[a-z]+$"}`, a256, 65},
		{"a pattern counts each state that the backtracker visits", `{"pattern": "a{0,99}$"}`, a256, 5886},
		// Each item takes 5 steps: the 15 make one unit, and 7 are left.
		{"the steps of short matches add up", `{"items": {"pattern": "^[a-z]+$"}}`, []any{"a", "a", "a"}, 8},
		{"a string that no keyword reads", `{"type": "string"}`, long, 1},
	} {
		sch := compileSchema(t, c.schema)
		if err := sch.ValidateFirstWithin(context.Background(), c.v, c.units); err != nil {
			t.Errorf("%s: %v within %d units", c.name, err, c.units)
		}
		if err := sch.ValidateFirstWithin(context.Background(), c.v, c.units-1); !errors.Is(err, jsonschema.ErrTooManySchemas) {
			t.Errorf("%s: %v within %d units, want %v", c.name, err, c.units-1, jsonschema.ErrTooManySchemas)
		}
	}
	// A format reads the string too.
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"format": "date"}`))
	if err != nil {
		t.Fatal(err)
	}
	comp := jsonschema.NewCompiler()
	comp.AssertFormat()
	if err := comp.AddResource("https://pin.gatewright.invalid/f.json", doc); err != nil {
		t.Fatal(err)
	}
	format, err := comp.Compile("https://pin.gatewright.invalid/f.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := format.ValidateFirstWithin(context.Background(), long, 2); !errors.Is(err, jsonschema.ErrTooManySchemas) {
		t.Errorf("a format within 2 units: %v, want %v", err, jsonschema.ErrTooManySchemas)
	}
	// A pattern of an engine that does not count its steps counts the
	// share of the bytes of the string or name before its match: 16 for a
	// string of 256 bytes, and the root.
	for _, c := range []struct {
		name, schema string
		v            any
		units        int64
	}{
		{"a pattern of Go's regexp counts the bytes of a name", `{"patternProperties": {"^a": {}}}`, map[string]any{long: 0.0}, 6},
		{"a pattern of Go's regexp counts the bytes of a string", `{"pattern": "a{0,99}$"}`, a256, 17},
	} {
		sch := compileWith(t, c.schema, nil)
		if err := sch.ValidateFirstWithin(context.Background(), c.v, c.units); err != nil {
			t.Errorf("%s: %v within %d units", c.name, err, c.units)
		}
		if err := sch.ValidateFirstWithin(context.Background(), c.v, c.units-1); !errors.Is(err, jsonschema.ErrTooManySchemas) {
			t.Errorf("%s: %v within %d units, want %v", c.name, err, c.units-1, jsonschema.ErrTooManySchemas)
		}
	}
	other := strings.Repeat("(?=a)", 6) + "aa"
	doc, err = jsonschema.UnmarshalJSON(strings.NewReader(`{"pattern": "` + other + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	comp = jsonschema.NewCompiler()
	comp.UseRegexpEngine(func(s string) (jsonschema.Regexp, error) { return anyRegexp(s), nil })
	if err := comp.AddResource("https://pin.gatewright.invalid/e.json", doc); err != nil {
		t.Fatal(err)
	}
	engine, err := comp.Compile("https://pin.gatewright.invalid/e.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.ValidateFirstWithin(context.Background(), a256, 17); err != nil {
		t.Errorf("a pattern of another engine within 17 units: %v", err)
	}
	if err := engine.ValidateFirstWithin(context.Background(), a256, 16); !errors.Is(err, jsonschema.ErrTooManySchemas) {
		t.Errorf("a pattern of another engine within 16 units: %v, want %v", err, jsonschema.ErrTooManySchemas)
	}
	// A match stops once the bound is spent, in the middle of the string:
	// a{0,1000}$ took 8.1 s on 1 MiB before it counted its steps. A not
	// cannot turn the stop into a pass.
	for _, schema := range []string{`{"pattern": "a{0,1000}$"}`, `{"not": {"pattern": "a{0,1000}$"}}`} {
		sch := compileSchema(t, schema)
		var err error
		took := timed(func() { err = sch.ValidateFirstWithin(context.Background(), strings.Repeat("a", 1<<20), 100_000) })
		if b := bar(500 * time.Millisecond); !errors.Is(err, jsonschema.ErrTooManySchemas) || took.over(b) {
			t.Errorf("%s on 1 MiB within 100,000 units: %v after %v, want %v at once, %v", schema, err, took, jsonschema.ErrTooManySchemas, b)
		}
	}
	// The check looks at the context once it has done 1024 units since the
	// last look, before the walk or read that reaches them, and at each
	// charge of a pattern match, every 1,024 steps.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	items := compileSchema(t, `{"items": {"type": "integer"}}`)
	walk := compileSchema(t, `{"properties": {"a": {}}, "additionalProperties": true}`)
	read := compileSchema(t, `{"maxLength": 100000}`)
	letters := compileSchema(t, `{"pattern": "^[a-z]+$"}`)
	for _, c := range []struct {
		name string
		sch  *jsonschema.Schema
		v    any
		want error
	}{
		{"before 1024 units", items, []any{0.0}, nil},
		{"at 1024 units", items, numbers(2000), context.Canceled},
		// 340 names and their sort take 1,020 units, 341 names 1,023.
		{"a walk and a sort of 1023 units", walk, object(340, key), nil},
		{"a walk and a sort of 1024 units", walk, object(341, key), context.Canceled},
		{"a read of 1023 units", read, strings.Repeat("a", 1022*16+15), nil},
		{"a read of 1024 units", read, strings.Repeat("a", 1023*16), context.Canceled},
		{"a match of 4,003 steps, 500 units", letters, strings.Repeat("a", 2000), context.Canceled},
	} {
		if err := c.sch.ValidateFirstWithin(canceled, c.v, 1<<20); !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
			t.Errorf("a context that has ended, %s: %v, want %v", c.name, err, c.want)
		}
	}
	// The verdict is that of ValidateFirst within the bound.
	if err := items.ValidateFirstWithin(context.Background(), []any{0.0, "x"}, 10); err == nil || errors.Is(err, jsonschema.ErrTooManySchemas) {
		t.Errorf("a string among integers: %v, want a violation", err)
	}
}

// anyRegexp is a pattern of another engine that matches every string.
type anyRegexp string

func (r anyRegexp) String() string          { return string(r) }
func (r anyRegexp) MatchString(string) bool { return true }

// Once the bound is spent, a schema that the check meets next fails before
// it copies the names of its value for unevaluatedProperties: the loops of
// anyOf and contains go on after a failure, and each member or item copied
// the 100 names again, 15 allocations each. contains stops at the next
// item: each item that it checked after the bound built an error.
func TestJSONSchemaValidateFirstWithinSpent(t *testing.T) {
	obj := map[string]any{}
	for i := range 100 {
		obj[fmt.Sprintf("k%d", i)] = 0.0
	}
	items := make([]any, 100)
	for i := range items {
		items[i] = obj
	}
	zeros := make([]any, 100_000)
	for i := range zeros {
		zeros[i] = 0.0
	}
	member := `{"unevaluatedProperties": {}}`
	for _, c := range []struct {
		name, schema string
		v            any
		units        int64 // spent at the first member or item
	}{
		{"100 members of an anyOf", `{"anyOf": [` + strings.TrimSuffix(strings.Repeat(member+", ", 100), ", ") + `]}`, obj, 100},
		{"100 items of a contains", `{"contains": ` + member + `}`, items, 200},
		{"1,000 items of a contains", `{"contains": {"type": "string"}}`, zeros[:1000], 1001},
	} {
		sch := compileSchema(t, c.schema)
		var err error
		allocs := testing.AllocsPerRun(10, func() { err = sch.ValidateFirstWithin(context.Background(), c.v, c.units) })
		if !errors.Is(err, jsonschema.ErrTooManySchemas) || allocs > 300 {
			t.Errorf("%s: %v after %.0f allocations, want %v after 300 at most", c.name, err, allocs, jsonschema.ErrTooManySchemas)
		}
	}
	// A not turns the failure of its member into a pass, and the check goes
	// on to unevaluatedItems, which fails before it sorts the items that
	// are left: the sort took 8 bytes for each of them. A bound of 0 ends
	// the check at the root, after the root has copied the items as well.
	not := compileSchema(t, `{"not": {"items": {"type": "integer"}}, "unevaluatedItems": {}}`)
	allocated := func(units int64) uint64 {
		least := uint64(math.MaxUint64)
		for range 3 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := not.ValidateFirstWithin(context.Background(), zeros, units)
			runtime.ReadMemStats(&after)
			if !errors.Is(err, jsonschema.ErrTooManySchemas) {
				t.Fatalf("a not within %d units: %v, want %v", units, err, jsonschema.ErrTooManySchemas)
			}
			least = min(least, after.TotalAlloc-before.TotalAlloc)
		}
		return least
	}
	// The root counts itself and the 100,000 items it copies, the member
	// itself, and then the walk of the items spends the bound.
	if atRoot, inNot := allocated(0), allocated(100_002); inNot > atRoot+100_000 {
		t.Errorf("unevaluatedItems behind a not: %d bytes, %d when the bound ends the root; want at most 100,000 more", inNot, atRoot)
	}
}

// A name or an item that the check copies for unevaluatedProperties or
// unevaluatedItems counts one unit, and three in a map of more than
// 262,144, which no longer fits the caches (spec 010, Memory). Besides the
// copy, the root, the sort of the items that are left and their check.
func TestJSONSchemaValidateFirstWithinLargeCopy(t *testing.T) {
	sch := compileSchema(t, `{"unevaluatedItems": {}}`)
	for _, c := range []struct {
		items int
		units int64
	}{
		// 1 + 262,144 + 262,144·18/4 + 262,144
		{262_144, 1_703_937},
		// 1 + 3·262,145 + 262,145·18/4 + 262,145
		{262_145, 2_228_233},
	} {
		zeros := make([]any, c.items)
		for i := range zeros {
			zeros[i] = 0.0
		}
		if err := sch.ValidateFirstWithin(context.Background(), zeros, c.units); err != nil {
			t.Errorf("%d items: %v within %d units", c.items, err, c.units)
		}
		if err := sch.ValidateFirstWithin(context.Background(), zeros, c.units-1); !errors.Is(err, jsonschema.ErrTooManySchemas) {
			t.Errorf("%d items: %v within %d units, want %v", c.items, err, c.units-1, jsonschema.ErrTooManySchemas)
		}
	}
}

// unitsOf gives the units of work that ValidateFirstWithin does on v: the
// smallest bound within which it does not end with ErrTooManySchemas.
func unitsOf(s *jsonschema.Schema, v any) int64 {
	lo, hi := int64(0), int64(1)<<30
	for lo < hi {
		mid := (lo + hi) / 2
		if err := s.ValidateFirstWithin(context.Background(), v, mid); errors.Is(err, jsonschema.ErrTooManySchemas) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// The same value takes the same work each time, also where no error is
// built, so that a body near its bound is always refused or always passes
// (spec 010, Place and rule of an OpenAPI violation). Go visits the names
// of a map in a random order, and a check that stopped at the first
// failing name in that order did more or less work each time.
func TestJSONSchemaValidateFirstWithinSame(t *testing.T) {
	obj := map[string]any{}
	var props []string
	for i := range 30 {
		name := fmt.Sprintf("p%02d", i)
		obj[name] = 1.0
		props = append(props, `"`+name+`": {"type": "integer"}`)
	}
	obj["p15"] = "x"
	for _, c := range []struct{ name, schema string }{
		// The second member is checked for valid or invalid only.
		{"properties after a match", `{"oneOf": [{}, {"properties": {` + strings.Join(props, ", ") + `}}]}`},
		{"additionalProperties after a match", `{"oneOf": [{}, {"additionalProperties": {"type": "integer"}}]}`},
		{"not", `{"not": {"additionalProperties": {"type": "integer"}}}`},
		{"a member of anyOf", `{"anyOf": [{"patternProperties": {"^p": {"type": "integer"}}}, {}]}`},
		// Go visits the patterns of patternProperties in a random order
		// too, and the steps of each match differ.
		{"patterns", `{"patternProperties": {"^p0": {"type": "integer"}, "p[0-9]$": {}, "^p.*5$": {"pattern": "^x+$"}, "(p|q)[1-2]{1,3}": {}}, "additionalProperties": {"pattern": "a{0,9}$"}}`},
	} {
		s := compileSchema(t, c.schema)
		first := unitsOf(s, obj)
		for range 20 {
			if u := unitsOf(s, obj); u != first {
				t.Errorf("%s: %d units, then %d", c.name, first, u)
				break
			}
		}
	}
}

// contextKey is the key of a value that TestJSONSchemaContext puts into the
// context of a check.
type contextKey struct{}

// contextSeen is a keyword of a vocabulary that keeps the value of
// contextKey in the context of its check.
type contextSeen struct{ seen *[]any }

func (e contextSeen) Validate(ctx *jsonschema.ValidatorContext, _ any) {
	*e.seen = append(*e.seen, ctx.Context().Value(contextKey{}))
}

// A keyword of a vocabulary reads the context of ValidateFirstWithin and
// ValidateFirstLeft through ValidatorContext.Context, and a check without
// one gets context.Background; rules.nameCase reaches the keyword nameCase
// that way. This is the seventh change in third_party/jsonschema
// (third_party/README.md). If this test fails, the change is missing.
func TestJSONSchemaContext(t *testing.T) {
	var seen []any
	vocab := &jsonschema.Vocabulary{
		URL: "https://pin.gatewright.invalid/vocab/seen",
		Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			if _, ok := obj["seen"]; !ok {
				return nil, nil
			}
			return contextSeen{&seen}, nil
		},
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"seen": true}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.RegisterVocabulary(vocab)
	c.AssertVocabs()
	if err := c.AddResource("https://pin.gatewright.invalid/s.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("https://pin.gatewright.invalid/s.json")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), contextKey{}, "set")
	if err := s.ValidateFirstWithin(ctx, 1.0, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateFirstLeft(ctx, 1.0, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(1.0); err != nil {
		t.Fatal(err)
	}
	if want := []any{"set", "set", nil}; !slices.Equal(seen, want) {
		t.Errorf("the keyword saw %v, want %v", seen, want)
	}
}

// ValidateFirstLeft gives the units of the bound that the check left, so
// that several checks of one body count on one bound: a bound of exactly
// the units that the check did lets it pass, and one less refuses it. This
// is the eighth change in third_party/jsonschema (third_party/README.md).
// If this test fails, the change is missing or counts otherwise.
func TestJSONSchemaValidateFirstLeft(t *testing.T) {
	s := compileSchema(t, `{"type": "array", "items": {"type": "object", "properties": {"a": {"type": "integer", "minimum": 0}}, "required": ["a"]}}`)
	var v any
	if err := json.Unmarshal([]byte(`[{"a":1},{"a":2},{"a":3,"b":"`+strings.Repeat("x", 100)+`"}]`), &v); err != nil {
		t.Fatal(err)
	}
	const max = 1_000_000
	left, err := s.ValidateFirstLeft(context.Background(), v, max)
	if err != nil {
		t.Fatal(err)
	}
	used := max - left
	if used <= 0 {
		t.Fatalf("the check used %d units", used)
	}
	if left, err := s.ValidateFirstLeft(context.Background(), v, used); err != nil || left != 0 {
		t.Errorf("a bound of %d units: %d left, %v; want 0, nil", used, left, err)
	}
	if left, err := s.ValidateFirstLeft(context.Background(), v, used-1); !errors.Is(err, jsonschema.ErrTooManySchemas) || left >= 0 {
		t.Errorf("a bound of %d units: %d left, %v; want below 0, %v", used-1, left, err, jsonschema.ErrTooManySchemas)
	}
	// Two checks on one bound: the second gets what the first left.
	left, err = s.ValidateFirstLeft(context.Background(), v, 2*used)
	if err != nil || left != used {
		t.Fatalf("the first of two checks: %d left, %v; want %d", left, err, used)
	}
	if left, err := s.ValidateFirstLeft(context.Background(), v, left); err != nil || left != 0 {
		t.Errorf("the second of two checks: %d left, %v; want 0, nil", left, err)
	}
}
