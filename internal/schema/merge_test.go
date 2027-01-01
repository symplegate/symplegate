package schema

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/source"
)

// mergeProblems compiles a configSchema and returns its DEF_MERGE findings
// as "column path: problem", sorted by position.
func mergeProblems(t *testing.T, text string) []string {
	t.Helper()
	cs, invalid := compileConfig(t, text)
	if cs == nil {
		t.Fatalf("%q: DEF_SCHEMA_INVALID: %v", text, invalid)
	}
	n := configNode(t, text)
	vs := cs.MergeProblems(n, n, "s", nil, CodeDefMerge)
	slices.SortFunc(vs, func(a, b Violation) int { return finding.ComparePosition(a.Position, b.Position) })
	var out []string
	for _, v := range vs {
		if v.Severity != finding.Error || v.Code != "DEF_MERGE" {
			t.Errorf("%q: %s %s", text, v.Severity, v.Code)
		}
		out = append(out, v.Message)
		if want := markedColumns(text); !slices.Contains(want, v.Column) {
			t.Errorf("%q: %s is at column %d, want one of %v", text, v.Message, v.Column, want)
		}
	}
	return out
}

// markedColumns returns the columns of a schema that follow two spaces.
func markedColumns(text string) []int {
	var out []int
	for i := 1; i < len(text); i++ {
		if text[i-1] == ' ' && i > 1 && text[i-2] == ' ' {
			out = append(out, i+1)
		}
	}
	return out
}

const (
	noOrder  = " needs values with an order: type integer, number or boolean, type string with x-type: duration, or an enum of only strings, only numbers or only booleans"
	noList   = "intersect needs type: array"
	noWhole  = "applies to the configSchema as a whole, which is no property"
	noItems  = "has no effect below items, because a list is merged as a whole"
	noNames  = "has no effect below additionalProperties, where the keys are free"
	noBelow  = "has no effect below a property with x-merge: override, which is merged as a whole"
	noSecret = "has no effect below a property with x-type: credential, which is merged as a whole"
)

// TestMergeProblems covers DEF_MERGE clause by clause (spec 002, Where the
// keywords are found, Supported types). Two spaces before a value or a key
// mark where a finding points.
func TestMergeProblems(t *testing.T) {
	through := func(path, keyword string) string {
		return "s." + path + ": reached through " + keyword + ", which merging does not follow"
	}
	differs := func(path, first string) string {
		return "s." + path + ": contradicts s." + first + ", which applies to the same value"
	}
	for _, c := range []struct {
		name, schema string
		want         []string
	}{
		{"no schema of a property", `{}`, nil},
		{"boolean", `true`, nil},

		// Supported types.
		{"ordered types", `{properties: {a: {type: integer, x-merge: min}, b: {type: number, x-merge: max}, c: {type: boolean, x-merge: max}, d: {type: string, x-type: duration, x-merge: min}, e: {type: [integer, number], x-merge: min}, f: {type: [boolean], x-merge: min}, g: {type: [string], x-type: duration, x-merge: min}}}`, nil},
		{"ordered enums", `{properties: {a: {enum: [report, reject], x-merge: max}, b: {type: string, enum: [1s, 1m], x-merge: min}, c: {enum: [1, 2.5], x-merge: min}, d: {enum: [false, true], x-merge: max}, e: {type: [string, "null"], enum: [a, b], x-merge: max}, f: {type: string, x-type: file, enum: [a, b], x-merge: max}, g: {enum: [], x-merge: min}}}`, nil},
		{"list", `{properties: {a: {type: array, x-merge: intersect}, b: {type: [array], x-merge: intersect}}}`, nil},
		{"override takes any type", `{properties: {a: {x-merge: override}, b: {type: object, x-merge: override}, c: {type: string, x-merge: override}, d: {enum: [1, a], x-merge: override}, e: {x-type: credential, x-merge: override}}}`, nil},
		{"min without an order", `{properties: {a: {x-merge:  min}, b: {type: string, x-merge:  max}, c: {type: [integer, "null"], x-merge:  min}, d: {enum: [1, a], x-merge:  min}, e: {enum: [a, null], x-merge:  min}, f: {type: string, x-type: cidr, x-merge:  min}, g: {type: array, x-merge:  max}, h: {type: object, x-merge:  min}, i: {const: 1, x-merge:  min}, j: {x-type: duration, x-merge:  min}, k: {type: [string, integer], x-type: duration, x-merge:  min}, l: {type: "null", x-merge:  min}, m: {enum: [1, true], x-merge:  min}, n: {type: [boolean, integer], x-merge:  min}, o: {enum: [null], x-merge:  min}}}`, []string{
			"s.properties.a.x-merge: min" + noOrder,
			"s.properties.b.x-merge: max" + noOrder,
			"s.properties.c.x-merge: min" + noOrder,
			"s.properties.d.x-merge: min" + noOrder,
			"s.properties.e.x-merge: min" + noOrder,
			"s.properties.f.x-merge: min" + noOrder,
			"s.properties.g.x-merge: max" + noOrder,
			"s.properties.h.x-merge: min" + noOrder,
			"s.properties.i.x-merge: min" + noOrder,
			"s.properties.j.x-merge: min" + noOrder,
			"s.properties.k.x-merge: min" + noOrder,
			"s.properties.l.x-merge: min" + noOrder,
			"s.properties.m.x-merge: min" + noOrder,
			"s.properties.n.x-merge: min" + noOrder,
			"s.properties.o.x-merge: min" + noOrder,
		}},
		{"intersect without a list", `{properties: {a: {x-merge:  intersect}, b: {type: string, x-merge:  intersect}, c: {type: [array, "null"], x-merge:  intersect}, d: {type: object, x-merge:  intersect}}}`, []string{
			"s.properties.a.x-merge: " + noList, "s.properties.b.x-merge: " + noList, "s.properties.c.x-merge: " + noList, "s.properties.d.x-merge: " + noList,
		}},
		{"credential", `{properties: {a: {x-type: credential, type: integer, x-merge:  min}, b: {x-type: credential, type: array, x-merge:  intersect}}}`, []string{
			"s.properties.a.x-merge: a property with x-type: credential allows only override", "s.properties.b.x-merge: a property with x-type: credential allows only override",
		}},

		// Reached through $ref and allOf.
		{"through $ref", `{$defs: {n: {type: integer, x-merge: min}}, properties: {a: {$ref: "#/$defs/n"}, b: {allOf: [{$ref: "#/$defs/n"}, {maximum: 5}]}}}`, nil},
		{"type and x-merge in different subschemas", `{$defs: {tight: {x-merge: min}}, allOf: [{properties: {a: {type: integer}}}], properties: {a: {$ref: "#/$defs/tight"}}}`, nil},
		{"through an anchor", `{$defs: {n: {$anchor: x, type: string, x-merge:  min}}, properties: {a: {$ref: "#x"}}}`, []string{"s.$defs.n.x-merge: min" + noOrder}},
		{"a property that only another subschema names", `{properties: {a: {type: integer, x-merge: min}}, allOf: [{properties: {b: {type: string, x-merge:  min}}}]}`, []string{"s.allOf[0].properties.b.x-merge: min" + noOrder}},
		{"the type through $dynamicRef does not count", `{$defs: {n: {$dynamicAnchor: x, type: integer}}, properties: {a: {$dynamicRef: "#x", x-merge:  min}}}`, []string{"s.properties.a.x-merge: min" + noOrder}},
		{"every x-merge without an order", `{properties: {a: {type: string, x-merge:  min, allOf: [{x-merge:  min}]}}}`, []string{"s.properties.a.x-merge: min" + noOrder, "s.properties.a.allOf[0].x-merge: min" + noOrder}},
		{"one keyword for several properties", `{$defs: {tight: {x-merge:  min}}, properties: {a: {$ref: "#/$defs/tight"}, b: {$ref: "#/$defs/tight", type: integer}, c: {$ref: "#/$defs/tight"}}}`, []string{"s.$defs.tight.x-merge: min" + noOrder}},
		{"free keys", `{properties: {a: {type: object, additionalProperties: {type: integer, x-merge: min}}}, additionalProperties: {type: string, x-merge:  max}}`, []string{"s.additionalProperties.x-merge: max" + noOrder}},
		{"recursion", `{properties: {a: {type: integer, x-merge: min}, next: {$ref: "#"}}}`, nil},
		{"recursion through a property that is wrong", `{$defs: {n: {type: object, properties: {v: {type: string, x-merge:  min}, next: {$ref: "#/$defs/n"}}}}, properties: {a: {$ref: "#/$defs/n"}}}`, []string{"s.$defs.n.properties.v.x-merge: min" + noOrder}},
		{"unused $defs", `{$defs: {a: {x-merge: min}, b: {anyOf: [{x-merge: min}]}, c: {properties: {d: {x-type: file, x-from: api.wsdl}}}}}`, nil},

		// Reached in another way.
		{"other keywords", `{patternProperties: {"^x": {x-merge:  min}}, properties: {a: {prefixItems: [{x-merge:  min}], contains: {x-merge:  min}, unevaluatedItems: {x-merge:  min}}, b: {propertyNames: {x-merge:  min}, dependentSchemas: {c: {x-merge:  min}}, unevaluatedProperties: {x-merge:  min}, contentSchema: {x-merge:  min}, not: {x-merge:  min}, if: {x-merge:  min}, then: {x-merge:  min}, else: {x-merge:  min}, anyOf: [{x-merge:  min}], oneOf: [true, {x-merge:  min}]}}}`, []string{
			through("patternProperties.^x.x-merge", "patternProperties"),
			through("properties.a.prefixItems[0].x-merge", "prefixItems"),
			through("properties.a.contains.x-merge", "contains"),
			through("properties.a.unevaluatedItems.x-merge", "unevaluatedItems"),
			through("properties.b.propertyNames.x-merge", "propertyNames"),
			through("properties.b.dependentSchemas.c.x-merge", "dependentSchemas"),
			through("properties.b.unevaluatedProperties.x-merge", "unevaluatedProperties"),
			through("properties.b.contentSchema.x-merge", "contentSchema"),
			through("properties.b.not.x-merge", "not"),
			through("properties.b.if.x-merge", "if"),
			through("properties.b.then.x-merge", "then"),
			through("properties.b.else.x-merge", "else"),
			through("properties.b.anyOf[0].x-merge", "anyOf"),
			through("properties.b.oneOf[1].x-merge", "oneOf"),
		}},
		{"$dynamicRef", `{$defs: {n: {$dynamicAnchor: x, type: integer, x-merge:  min}}, properties: {a: {$dynamicRef: "#x"}}}`, []string{through("$defs.n.x-merge", "$dynamicRef")}},
		{"everything further down", `{anyOf: [{properties: {a: {type: integer, x-merge:  min}, b: {$ref: "#/$defs/n"}, c: {x-type: file, x-from:  api.openapi}}}], $defs: {n: {type: integer, x-merge:  min}}}`, []string{
			through("anyOf[0].properties.a.x-merge", "anyOf"), through("anyOf[0].properties.c.x-from", "anyOf"), through("$defs.n.x-merge", "anyOf"),
		}},
		{"further down through every keyword that is followed", `{properties: {a: {anyOf: [{items: {type: integer, x-merge:  min}}]}, b: {anyOf: [{allOf: [{type: integer, x-merge:  min}]}]}, c: {anyOf: [{additionalProperties: {type: integer, x-merge:  min}}]}}}`, []string{
			through("properties.a.anyOf[0].items.x-merge", "anyOf"), through("properties.b.anyOf[0].allOf[0].x-merge", "anyOf"), through("properties.c.anyOf[0].additionalProperties.x-merge", "anyOf"),
		}},
		{"also reached in an allowed way", `{$defs: {n: {type: integer, x-merge:  min}}, properties: {a: {$ref: "#/$defs/n"}}, then: {properties: {b: {$ref: "#/$defs/n"}}}}`, []string{through("$defs.n.x-merge", "then")}},

		// Below a whole value, and at the root.
		{"below items", `{properties: {a: {type: array, x-merge: intersect, items: {type: integer, x-merge:  min}}, b: {items: {properties: {c: {x-merge:  override}, d: {x-type: file, x-from:  api.wsdl}}}}}}`, []string{
			"s.properties.a.items.x-merge: " + noItems, "s.properties.b.items.properties.c.x-merge: " + noItems, "s.properties.b.items.properties.d.x-from: " + noItems,
		}},
		{"x-from below additionalProperties", `{properties: {a: {additionalProperties: {x-type: file, x-from:  api.wsdl}}, b: {additionalProperties: {properties: {c: {x-type: file, x-from:  api.wsdl, x-merge: override}}}}}}`, []string{
			"s.properties.a.additionalProperties.x-from: " + noNames, "s.properties.b.additionalProperties.properties.c.x-from: " + noNames,
		}},
		{"below override", `{properties: {a: {x-merge: override, properties: {b: {type: integer, x-merge:  min}, c: {x-type: file, x-from: api.wsdl}, d: {additionalProperties: {x-merge:  override}}}}}}`, []string{
			"s.properties.a.properties.b.x-merge: " + noBelow, "s.properties.a.properties.d.additionalProperties.x-merge: " + noBelow,
		}},
		{"below override in another subschema", `{properties: {a: {allOf: [{x-merge: override}, {properties: {b: {type: integer, x-merge:  min}}}]}}}`, []string{"s.properties.a.allOf[1].properties.b.x-merge: " + noBelow}},
		{"below a credential", `{properties: {a: {x-type: credential, x-merge: override, properties: {credential: {x-merge:  override}, b: {x-type: file, x-from:  api.wsdl}}}}}`, []string{
			"s.properties.a.properties.credential.x-merge: " + noBelow, "s.properties.a.properties.b.x-from: " + noSecret,
		}},
		{"below a credential without x-merge", `{properties: {a: {x-type: credential, properties: {b: {type: integer, x-merge:  min}}}}}`, []string{"s.properties.a.properties.b.x-merge: " + noSecret}},
		{"one schema at a property and below override", `{$defs: {n: {properties: {x: {type: integer, x-merge:  min}}}}, properties: {a: {$ref: "#/$defs/n"}, b: {x-merge: override, $ref: "#/$defs/n"}}}`, []string{"s.$defs.n.properties.x.x-merge: " + noBelow}},
		{"at the root", `{x-merge:  override, allOf: [{x-merge:  min}, {$ref: "#/$defs/r"}], $defs: {r: {x-merge:  max, x-type: file, x-from:  api.wsdl}}}`, []string{
			"s.x-merge: " + noWhole, "s.allOf[0].x-merge: " + noWhole, "s.$defs.r.x-merge: " + noWhole, "s.$defs.r.x-from: " + noWhole,
		}},
		{"override at the root is no whole value", `{x-merge:  override, properties: {a: {type: integer, x-merge: min}}}`, []string{"s.x-merge: " + noWhole}},
		{"the root also as a property", `{x-merge:  override, properties: {a: {$ref: "#"}}}`, []string{"s.x-merge: " + noWhole}},

		// Contradictions.
		{"two branches", `{properties: {a: {type: integer, allOf: [{x-merge: min}, {x-merge:  max}]}}}`, []string{differs("properties.a.allOf[1].x-merge", "properties.a.allOf[0].x-merge")}},
		{"each statement that differs from the first in the file", `{properties: {a: {default: 1, allOf: [{$ref: "#/$defs/z"}, {default:  2}, {default: 1.0}, {default:  3}]}}, $defs: {z: {default:  4}}}`, []string{
			differs("properties.a.allOf[1].default", "properties.a.default"),
			differs("properties.a.allOf[3].default", "properties.a.default"),
			differs("$defs.z.default", "properties.a.default"),
		}},
		{"the first in the file is behind a reference", `{$defs: {z: {default: 4}}, properties: {a: {default:  1, $ref: "#/$defs/z"}}}`, []string{differs("properties.a.default", "$defs.z.default")}},
		{"equal statements", `{properties: {a: {type: integer, enum: [1, 2], default: 1, x-merge: min, allOf: [{type: [integer], enum: [1.0, 2.0], default: 1.0, x-merge: min}]}, b: {type: [string, "null"], allOf: [{type: ["null", string]}]}}}`, nil},
		{"type and enum", `{properties: {a: {type: integer, enum: [1, 2], allOf: [{type:  number}, {enum:  [2, 1]}]}}}`, []string{
			differs("properties.a.allOf[0].type", "properties.a.type"), differs("properties.a.allOf[1].enum", "properties.a.enum"),
		}},
		{"x-type and x-from", `{properties: {a: {x-type: file, x-from: api.openapi, allOf: [{x-type:  duration}, {x-type: file, x-from:  api.wsdl}]}}}`, []string{
			differs("properties.a.allOf[0].x-type", "properties.a.x-type"), differs("properties.a.allOf[1].x-from", "properties.a.x-from"),
		}},
		{"a map is reported at its key", `{properties: {a: {default: {b: 1}, allOf: [{  default: {b: 2}}]}}}`, []string{differs("properties.a.allOf[0].default", "properties.a.default")}},
		{"elements of a list", `{properties: {a: {items: {type: string}, allOf: [{items: {type:  integer}}]}}}`, []string{differs("properties.a.allOf[0].items.type", "properties.a.items.type")}},
		{"additionalProperties next to properties elsewhere", `{properties: {a: {type: integer}}, allOf: [{additionalProperties: {type:  string}}]}`, []string{differs("allOf[0].additionalProperties.type", "properties.a.type")}},
		{"a pattern takes a name from additionalProperties", `{properties: {a: {type: integer}}, allOf: [{patternProperties: {"^a": {}}, additionalProperties: {type: string}}]}`, nil},
		{"a pattern matches a part of a name", `{properties: {abc: {type: integer}}, allOf: [{patternProperties: {"b": {}}, additionalProperties: {type: string}}]}`, nil},
		{"a name that only a pattern matches is locked", `{allOf: [{patternProperties: {"^x": {}}, additionalProperties: {type: string}}, {additionalProperties: {type:  integer}}, {additionalProperties: {type: string}}]}`, []string{differs("allOf[1].additionalProperties.type", "allOf[0].additionalProperties.type")}},
		{"elements that prefixItems describes elsewhere", `{properties: {a: {allOf: [{prefixItems: [{}], items: {default: 1}}, {items: {default:  2}}, {items: {default:  1}}]}}}`, []string{
			differs("properties.a.allOf[1].items.default", "properties.a.allOf[0].items.default"), differs("properties.a.allOf[2].items.default", "properties.a.allOf[1].items.default"),
		}},
		{"no further name is allowed", `{properties: {a: {type: integer}}, additionalProperties: false, allOf: [{additionalProperties: {x-merge: min}}]}`, nil},
		{"no value is allowed", `{$defs: {no: false}, properties: {a: {allOf: [{$ref: "#/$defs/no"}, {type: string, x-merge: min}]}, b: {items: false, allOf: [{items: {type: string}}, {items: {type: integer}}]}}}`, nil},
		{"the root is checked although it allows nothing", `{x-merge:  override, allOf: [{$ref: "#/$defs/none"}], $defs: {none: false}}`, []string{"s.x-merge: " + noWhole}},
		{"a name that is ruled out is still reached through anyOf", `{allOf: [{additionalProperties: false}], properties: {a: {anyOf: [{x-merge:  override}]}, b: {type: string, x-merge: min}}}`, []string{through("properties.a.anyOf[0].x-merge", "anyOf")}},
		{"the root is no property", `{type: object, allOf: [{type: [object, "null"]}]}`, nil},
		{"the type is open", `{properties: {a: {type: string, x-merge: min, allOf: [{type:  integer}]}}}`, []string{differs("properties.a.allOf[0].type", "properties.a.type")}},
		{"contradictory override makes no whole value", `{properties: {a: {allOf: [{x-merge: override}, {x-merge:  min}], type: integer, properties: {b: {type: integer, x-merge: min}}}}}`, []string{differs("properties.a.allOf[1].x-merge", "properties.a.allOf[0].x-merge")}},
		{"a contradictory credential makes no whole value", `{properties: {a: {x-type: credential, allOf: [{x-type:  file}], properties: {credential: {type: string, x-merge: override}}}}}`, []string{differs("properties.a.allOf[0].x-type", "properties.a.x-type")}},
		{"the type is open because of enum or x-type", `{properties: {a: {enum: [a, 1], x-merge: min, allOf: [{enum:  [1, a]}]}, b: {type: string, x-merge: min, x-type: cidr, allOf: [{x-type:  duration}]}}}`, []string{
			differs("properties.a.allOf[0].enum", "properties.a.enum"), differs("properties.b.allOf[0].x-type", "properties.b.x-type"),
		}},
		{"one schema at a property and below additionalProperties", `{$defs: {doc: {properties: {file: {x-type: file, x-from:  api.openapi}}}}, properties: {a: {$ref: "#/$defs/doc"}, b: {additionalProperties: {$ref: "#/$defs/doc"}}}}`, []string{"s.$defs.doc.properties.file.x-from: " + noNames}},

		// One finding per keyword, for the first problem.
		{"place before contradiction", `{properties: {a: {type: array, items: {type: integer, x-merge:  min, allOf: [{x-merge:  max}]}}}}`, []string{"s.properties.a.items.x-merge: " + noItems, "s.properties.a.items.allOf[0].x-merge: " + noItems}},
		{"place before type, whichever property comes first", `{$defs: {t: {x-merge:  min}}, properties: {a: {type: string, $ref: "#/$defs/t"}, b: {type: array, items: {type: integer, $ref: "#/$defs/t"}}}}`, []string{"s.$defs.t.x-merge: " + noItems}},
		{"place before contradiction before type", `{properties: {a: {type: string, x-merge:  min, allOf: [{x-merge:  max}]}, b: {items: {type: string, x-merge:  min}}}}`, []string{
			"s.properties.a.x-merge: min" + noOrder, differs("properties.a.allOf[0].x-merge", "properties.a.x-merge"), "s.properties.b.items.x-merge: " + noItems,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := mergeProblems(t, c.schema)
			if !slices.Equal(got, c.want) {
				t.Errorf("%s\ngot  %q\nwant %q", c.schema, got, c.want)
			}
			if marks := markedColumns(c.schema); len(marks) != len(got) {
				t.Errorf("%s\n%d marks, %d findings", c.schema, len(marks), len(got))
			}
		})
	}
}

// TestMergeProblemsBound checks that a short configSchema whose subschemas
// combine in exponentially many ways is one finding.
func TestMergeProblemsBound(t *testing.T) {
	ways := func(n int) string {
		var b strings.Builder
		b.WriteString(`{x-merge: min, properties: {root: {$ref: "#/$defs/q0"}}, $defs: {q0: {properties: {a: {allOf: [{$ref: "#/$defs/q0"}, {$ref: "#/$defs/q1"}]}, b: {$ref: "#/$defs/q0"}}}`)
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, `, q%d: {properties: {a: {$ref: "#/$defs/q%d"}, b: {$ref: "#/$defs/q%d"}}}`, i, i+1, i+1)
		}
		fmt.Fprintf(&b, `, q%d: {type: object}}}`, n)
		return b.String()
	}
	for n, want := range map[int]string{
		10: "s.x-merge: " + noWhole,
		60: "s: combines its subschemas in more than 5000 ways, so how its properties are merged cannot be checked",
	} {
		text := ways(n)
		cs, _ := compileConfig(t, text)
		if cs == nil {
			t.Fatalf("n = %d: DEF_SCHEMA_INVALID", n)
		}
		root := configNode(t, text)
		key := &source.Node{File: "f", Line: 7, Column: 3}
		vs := cs.MergeProblems(root, key, "s", nil, CodeDefMerge)
		if len(vs) != 1 || vs[0].Message != want || n == 60 && vs[0].Line != 7 {
			t.Errorf("n = %d: %v, want %q", n, vs, want)
		}
	}
	// A set of subschemas counts once, however many of its places say that a
	// keyword has no effect there.
	var b strings.Builder
	b.WriteString(`{$defs: {big: {properties: {`)
	for i := range 1300 {
		fmt.Fprintf(&b, "p%d: {type: integer}, ", i)
	}
	b.WriteString(`}}}, properties: {a: {$ref: "#/$defs/big"}, b: {items: {$ref: "#/$defs/big"}}, c: {additionalProperties: {$ref: "#/$defs/big"}}, d: {x-merge: override, $ref: "#/$defs/big"}}}`)
	if got := mergeProblems(t, b.String()); len(got) != 0 {
		t.Errorf("one schema in four places: %q", got)
	}
}

// Defaults that bring in each other are bounded as well, before a config is
// filled in with a factorial number of them. A default inside itself is not
// filled in.
func TestMergeProblemsBoundsDefaults(t *testing.T) {
	leading := func(n int) string {
		return `{$ref: "#/$defs/n", $defs: {n: {properties: {` + properties(n, `{$ref: "#/$defs/n", default: {}}`) + `}}}}`
	}
	for _, tt := range []struct {
		name, text string
		tooMany    bool
	}{
		{"one", leading(1), false},
		{"six", leading(6), false},
		{"seven", leading(7), true},
		{"two hundred", leading(200), true},
		{"many without a default inside", `{properties: {` + properties(2000, `{default: 1}`) + `}}`, false},
		{"many with two inside", `{$defs: {e: {properties: {a: {items: {properties: {x: {default: 1}}}}, b: {default: 2}}}}, properties: {` + properties(1700, `{default: {a: [{}]}, $ref: "#/$defs/e"}`) + `}}`, true},
	} {
		cs, invalid := compileConfig(t, tt.text)
		if cs == nil {
			t.Fatalf("%s: DEF_SCHEMA_INVALID: %v", tt.name, invalid)
		}
		key := &source.Node{File: "f", Line: 7, Column: 3}
		vs := cs.MergeProblems(configNode(t, tt.text), key, "s", nil, CodeDefMerge)
		const want = "s: its defaults bring in each other in more than 5000 ways, so a config cannot be filled in"
		if got := len(vs) == 1 && vs[0].Message == want && vs[0].Line == 7; got != tt.tooMany || !got && len(vs) != 0 {
			t.Errorf("%s: %v", tt.name, vs)
		}
	}
}

// properties returns n properties with a schema each.
func properties(n int, schema string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "p%d: %s, ", i, schema)
	}
	return b.String()
}

// TestSchemaChecksStayFast checks that the time of the checks of a
// configSchema does not grow with the square of its length, nor go on after
// the bound of MergeProblems is reached: each of these took more than 30
// seconds.
func TestSchemaChecksStayFast(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures time")
	}
	enum := make([]string, 10_000)
	for i := range enum {
		enum[i] = fmt.Sprintf("v%d", i)
	}
	var ways strings.Builder
	extra := func(i int) {
		for j := range 20 {
			fmt.Fprintf(&ways, ", x%d_%d: {}", i, j)
		}
	}
	ways.WriteString(`{properties: {root: {$ref: "#/$defs/q0"}}, $defs: {q0: {properties: {a: {allOf: [{$ref: "#/$defs/q0"}, {$ref: "#/$defs/q1"}]}, b: {$ref: "#/$defs/q0"}`)
	extra(0)
	ways.WriteString("}}")
	for i := 1; i < 60; i++ {
		fmt.Fprintf(&ways, `, q%d: {properties: {a: {$ref: "#/$defs/q%d"}, b: {$ref: "#/$defs/q%d"}`, i, i+1, i+1)
		extra(i)
		ways.WriteString("}}")
	}
	ways.WriteString(", q60: {type: object}}}")
	// Every subschema refers to others at random, and every one names a
	// credential value.
	var secrets strings.Builder
	random := rand.New(rand.NewPCG(1, 1))
	secrets.WriteString(`{properties: {root: {allOf: [{$ref: "#/$defs/q0"}, {$ref: "#/$defs/q1"}]}}, $defs: {end: {}`)
	for i := range 800 {
		fmt.Fprintf(&secrets, `, q%d: {properties: {a: {$ref: "#/$defs/q%d"}, b: {$ref: "#/$defs/q%d"}, c: {$ref: "#/$defs/q%d"}, t: {x-type: credential, default: {credential: x}}}}`, i, random.IntN(800), random.IntN(800), random.IntN(800))
	}
	secrets.WriteString("}}")
	// 400 alternatives that refer back to all of them, with an example each,
	// and an enum that many properties share: neither is too much.
	var alternatives, shared strings.Builder
	for i := range 400 {
		fmt.Fprintf(&alternatives, `{properties: {op: {const: op%d}, a: {$ref: "#/$defs/e"}, b: {$ref: "#/$defs/e"}, c: {$ref: "#/$defs/e"}, token: {x-type: credential}}, examples: [{op: op%d, a: {op: op1, b: {op: op2, token: {credential: x}}}, d: 1, e: 2, f: 3}]}, `, i, i)
		fmt.Fprintf(&shared, `p%d: {$ref: "#/$defs/e"}, `, i)
	}
	// The same as references, each with names of its own, with a property that
	// may be null, and as if and then.
	forms := func(property, item string) string {
		var refs, defs strings.Builder
		for i := range 400 {
			fmt.Fprintf(&refs, item+", ", i, i)
			fmt.Fprintf(&defs, `, q%d: {properties: {op: {const: op%d}, a: %s, b: %s, c: %s, token: {x-type: credential}`, i, i, property, property, property)
			for j := range 8 {
				fmt.Fprintf(&defs, ", x%d_%d: {type: string}", i, j)
			}
			fmt.Fprintf(&defs, "}, examples: [{op: op%d, a: {op: op1}", i)
			for j := range 8 {
				fmt.Fprintf(&defs, ", x%d_%d: x", i, j)
			}
			defs.WriteString("}]}")
		}
		return `{$ref: "#/$defs/e", $defs: {e: {allOf: [` + refs.String() + `]}` + defs.String() + `}}`
	}
	var chain strings.Builder
	chain.WriteString(`{$ref: "#/$defs/q0", $defs: {q500: {}`)
	for i := range 500 {
		fmt.Fprintf(&chain, `, q%d: {properties: {token: {x-type: credential}, u%d: {default: x}}, allOf: [{$ref: "#/$defs/q%d"}]}`, i, i, i+1)
	}
	chain.WriteString("}}")
	// Versions of which each adds to the one before, and the oldest one has a
	// name that is no longer allowed.
	versions := func(second string) string {
		var out strings.Builder
		out.WriteString(`{$ref: "#/$defs/v400", $defs: {s: {type: string}, v0: {properties: {old: false, key: {x-type: credential}`)
		for i := range 1500 {
			fmt.Fprintf(&out, `, p%d: {$ref: "#/$defs/s"}`, i)
		}
		fmt.Fprintf(&out, "}}, v1: {allOf: [{$ref: \"#/$defs/v0\"}], %s}", second)
		for i := 2; i <= 400; i++ {
			fmt.Fprintf(&out, `, v%d: {allOf: [{$ref: "#/$defs/v%d"}]}`, i, i-1)
		}
		out.WriteString("}}")
		return out.String()
	}
	// 400 alternatives, each on a base of ten parts that describe further
	// names, and one schema of 200 such parts.
	based := func(further string) string {
		var parts, base, items strings.Builder
		for i := range 10 {
			fmt.Fprintf(&parts, "m%d: {properties: {", i)
			for j := range 8 {
				fmt.Fprintf(&parts, "p%dx%d: {type: string}, ", i, j)
			}
			fmt.Fprintf(&parts, "}, %s}, ", further)
			fmt.Fprintf(&base, `{$ref: "#/$defs/m%d"}, `, i)
		}
		for i := range 400 {
			fmt.Fprintf(&items, `{allOf: [{$ref: "#/$defs/base"}], properties: {op: {const: op%d}, a: {$ref: "#/$defs/e"}, b: {$ref: "#/$defs/e"}, c: {$ref: "#/$defs/e"}, token: {x-type: credential}}, examples: [{op: op%d}]}, `, i, i)
		}
		return `{$ref: "#/$defs/e", $defs: {` + parts.String() + `base: {allOf: [` + base.String() + `]}, e: {oneOf: [` + items.String() + `]}}}`
	}
	var parts, tuples, hops strings.Builder
	for i := range 200 {
		fmt.Fprintf(&parts, "{properties: {")
		for j := range 8 {
			fmt.Fprintf(&parts, "p%dx%d: {type: string}, ", i, j)
		}
		parts.WriteString("}, additionalProperties: true}, ")
	}
	// 100 alternatives on 60 lists, each with one element more.
	tuples.WriteString("{properties: {key: {x-type: credential}}, $defs: {base: {items: {x-type: credential}, allOf: [")
	for i := range 60 {
		fmt.Fprintf(&tuples, "{prefixItems: [%s], items: {type: string}}, ", strings.Repeat("{}, ", i+1))
	}
	tuples.WriteString("]}}, anyOf: [")
	for i := range 100 {
		fmt.Fprintf(&tuples, `{allOf: [{$ref: "#/$defs/base"}], properties: {op: {const: op%d}}}, `, i)
	}
	tuples.WriteString("]}")
	// 300 alternatives on a base of 300 names, each behind 300 references.
	hops.WriteString("{$defs: {c300: {properties: {t: {x-type: credential}}}, base: {properties: {")
	for i := range 300 {
		fmt.Fprintf(&hops, `p%d: {$ref: "#/$defs/c0"}, `, i)
	}
	hops.WriteString("}}")
	for i := range 300 {
		fmt.Fprintf(&hops, `, c%d: {allOf: [{$ref: "#/$defs/c%d"}]}`, i, i+1)
	}
	hops.WriteString("}, anyOf: [")
	for i := range 300 {
		fmt.Fprintf(&hops, `{allOf: [{$ref: "#/$defs/base"}], properties: {op: {const: op%d}}}, `, i)
	}
	hops.WriteString("]}")
	const tooMany = "s: combines its subschemas in too many ways to find the credential values in it"
	for name, text := range map[string]string{
		"credentials in many places": secrets.String(),
		"a long enum":                `{properties: {code: {enum: [` + strings.Join(enum, ", ") + `]}, key: {x-type: credential}}}`,
		"a long enum of credentials": `{properties: {code: {x-type: credential, enum: [{credential: ` + strings.Join(enum, "}, {credential: ") + `}]}}}`,
		"many ways to combine":       ways.String(),
		"many alternatives":          `{$ref: "#/$defs/e", $defs: {e: {oneOf: [` + alternatives.String() + `]}}}`,
		"many references":            forms(`{$ref: "#/$defs/e"}`, `{$ref: "#/$defs/q%[1]d"}`),
		"many nullable references":   forms(`{anyOf: [{$ref: "#/$defs/e"}, {type: "null"}]}`, `{$ref: "#/$defs/q%[1]d"}`),
		"many conditions":            forms(`{$ref: "#/$defs/e"}`, `{if: {properties: {op: {const: op%d}}}, then: {$ref: "#/$defs/q%d"}}`),
		"many nullable conditions":   forms(`{anyOf: [{$ref: "#/$defs/e"}, {type: "null"}]}`, `{if: {properties: {op: {const: op%d}}}, then: {$ref: "#/$defs/q%d"}}`),
		"many described conditions":  forms(`{description: the next step, allOf: [{$ref: "#/$defs/e"}]}`, `{if: {properties: {op: {const: op%d}}}, then: {$ref: "#/$defs/q%d"}}`),
		"a long chain":               chain.String(),
		"many versions":              versions("description: x"),
		"further names":              based("additionalProperties: true"),
		"names by pattern":           based(`patternProperties: {"^x-": {}}`),
		"many parts":                 `{properties: {key: {x-type: credential}}, allOf: [` + parts.String() + `]}`,
		"lists of many lengths":      tuples.String(),
		"many references in a row":   hops.String(),
		"a name in two versions":     versions("properties: {old: {x-type: credential}}"),
		"an enum of many properties": `{$defs: {e: {enum: [` + strings.Join(enum, ", ") + `]}}, properties: {key: {x-type: credential}, ` + shared.String() + `}}`,
	} {
		run := func() time.Duration {
			n := configNode(t, text)
			start := time.Now()
			cs, problems, err := CompileConfig(n, n, "s", nil, testCodeConfig)
			switch {
			case err == nil && cs != nil:
				cs.MergeProblems(n, n, "s", nil, CodeDefMerge)
			case err != nil || len(problems) != 1 || problems[0].Message != tooMany || name != "credentials in many places":
				t.Fatal(name, len(problems), err)
			}
			schema, _ := n.Plain()
			CredentialValues(schema)
			return time.Since(start)
		}
		// The other packages of go test ./... share the machine, and one
		// slow run can measure their load: the fastest of three counts.
		best := run()
		for i := 1; i < 3 && best > 20*time.Second; i++ {
			t.Logf("%s: %s, once more", name, best)
			best = min(best, run())
		}
		if best > 20*time.Second {
			t.Errorf("%s: %s", name, best)
		}
	}
}

// Every keyword of draft 2020-12 with subschemas, and every reference, is
// either followed by merging or not.
func TestMergeKnowsEverySchemaKeyword(t *testing.T) {
	for _, k := range slices.Concat(schemaKeywords, schemaMapKeywords, schemaListKeyword, refKeywords) {
		if k == "$defs" {
			continue
		}
		if slices.Contains(followedKeywords, k) == slices.Contains(unfollowedKeywords, k) {
			t.Errorf("%s: want it either in the walk or in unfollowedKeywords", k)
		}
	}
}

func TestParseDuration(t *testing.T) {
	for s, want := range map[string]string{
		"5s": "5s", "0s": "0s", "0h": "0s", "010ms": "10ms", "90m": "1h30m0s", "2562047h": "2562047h0m0s",
		"000000000000000000000000000000001s": "1s",
	} {
		if d, ok := ParseDuration(s); !ok || d.String() != want {
			t.Errorf("%q: %v, %t, want %s", s, d, ok, want)
		}
	}
	for _, s := range []string{"", "5", "s", "-5s", "+5s", "1.5s", "1h30m", "5 s", " 5s", "5s ", "5s\n", "5S", "5us", "5ns", "5d", "2562048h", "9223372036855ms", "99999999999999999999h", "five minutes"} {
		if d, ok := ParseDuration(s); ok {
			t.Errorf("%q: %v, want no duration", s, d)
		}
	}
}

func TestParseCIDR(t *testing.T) {
	for _, s := range []string{"10.0.0.0/8", "10.1.2.3/32", "0.0.0.0/0", "2001:db8::/32", "2001:DB8::/32", "2001:0db8:0:0:0:0:0:0/32", "::/0", "::1/128"} {
		if _, ok := ParseCIDR(s); !ok {
			t.Errorf("%q: want a network", s)
		}
	}
	for _, s := range []string{"", "foo", "10.0.0.0", "10.1.2.3", "10.0.0.0/99", "10.0.0.0/33", "10.1.2.3/8", "10.0.0.0/08", "10.0.0.0/+8", "10.0.0/8", "010.0.0.0/8", "10.0.0.0/8 ", "10.0.0.0/255.0.0.0", "2001:db8::/129", "2001:db8::1/32", "fe80::%eth0/10", "::ffff:10.0.0.0/104", "::ffff:0:0/96", "/8", "10.0.0.0/"} {
		if p, ok := ParseCIDR(s); ok {
			t.Errorf("%q: %v, want no network", s, p)
		}
	}
}
