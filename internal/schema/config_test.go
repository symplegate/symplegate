package schema

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/source"
)

// configNode parses one line of YAML.
func configNode(t *testing.T, text string) *source.Node {
	t.Helper()
	docs, problems := source.Parse("c.yaml", []byte(text))
	if len(problems) > 0 || len(docs) != 1 {
		t.Fatalf("%q: %v", text, problems)
	}
	return docs[0].Root
}

// lines writes violations as "column code message", sorted by column.
func lines(vs []Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, fmt.Sprintf("%d %s %s", v.Column, v.Code, v.Message))
	}
	slices.Sort(out)
	return out
}

var (
	testCodeConfig     = finding.Code("POLICY_CONFIG")
	testCodeCredential = finding.Code("POLICY_CREDENTIAL_LITERAL")
)

func compileConfig(t *testing.T, text string) (*ConfigSchema, []string) {
	t.Helper()
	n := configNode(t, text)
	cs, vs, err := CompileConfig(n, n, "s", nil, CodeDefSchemaInvalid)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	if (cs == nil) == (len(vs) == 0) {
		t.Fatalf("%q: a schema is returned if and only if there is no finding, got %v and %v", text, cs != nil, vs)
	}
	return cs, lines(vs)
}

// TestCompileConfig covers DEF_SCHEMA_INVALID clause by clause (spec 001,
// Policies and definitions). A line is "column code message"; every
// schema is one line, so the column says where a finding points.
func TestCompileConfig(t *testing.T) {
	const d = "DEF_SCHEMA_INVALID s"
	for _, c := range []struct {
		name, schema string
		want         []string
	}{
		{"true", `true`, nil},
		{"false", `false`, nil},
		{"empty", `{}`, nil},
		{"every keyword", `{$schema: "https://json-schema.org/draft/2020-12/schema", $comment: c, $defs: {a: {}}, title: t, description: d, deprecated: false, readOnly: false, writeOnly: false, examples: [1], default: 1, type: object, properties: {a: {type: string, minLength: 1, maxLength: 2, pattern: "^a", format: date, contentEncoding: base64, contentMediaType: text/plain, contentSchema: {}}, b: {type: number, minimum: 1, maximum: 2, exclusiveMinimum: 0, exclusiveMaximum: 3, multipleOf: 0.5}, c: {type: array, prefixItems: [{}], items: {}, contains: {}, minContains: 1, maxContains: 2, minItems: 0, maxItems: 3, uniqueItems: true, unevaluatedItems: false}, d: {enum: [1], const: 1}, e: {not: {}, if: {}, then: {}, else: {}, allOf: [{}], anyOf: [{}], oneOf: [{}]}}, patternProperties: {"^x-": {}}, additionalProperties: true, propertyNames: {}, unevaluatedProperties: true, required: [a], dependentRequired: {a: [b]}, dependentSchemas: {a: {}}, minProperties: 0, maxProperties: 9}`, nil},
		{"extensions", `{properties: {a: {x-merge: intersect}, b: {x-merge: min}, c: {x-merge: max}, d: {x-merge: override}, e: {x-type: credential}, f: {x-type: file, x-from: api.openapi}, g: {x-type: file, x-from: api.wsdl}, h: {x-type: duration}, i: {x-type: cidr}}}`, nil},
		{"references", `{$defs: {"a b": {}, "a/b": {}, "a~b": {}, n: {$anchor: x, $dynamicAnchor: x}}, properties: {a: {$ref: "#/$defs/a%20b"}, b: {$ref: "#/$defs/a~1b"}, c: {$ref: "#/$defs/a~0b"}, d: {$ref: "#x"}, e: {$dynamicRef: "#x"}, f: {$ref: "#"}, g: {items: {$ref: "#"}}}}`, nil},
		{"recursion that descends", `{$defs: {tree: {properties: {children: {items: {$ref: "#/$defs/tree"}}}}}, $ref: "#/$defs/tree"}`, nil},

		{"unknown key", `{properties: {a: {x-tpye: credential}}}`, []string{"19 " + d + ".properties.a.x-tpye: not a keyword of JSON Schema draft 2020-12"}},
		{"nothing below an unknown key", `{definitions: {a: {type: 5, x-merge: bogus}}}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"legacy keywords", `{dependencies: {a: [b]}, $recursiveAnchor: true, properties: {a: {$recursiveRef: "#"}}}`, []string{
			"2 " + d + ".dependencies: not a keyword of JSON Schema draft 2020-12; use dependentRequired or dependentSchemas",
			"26 " + d + ".$recursiveAnchor: not a keyword of JSON Schema draft 2020-12; use $dynamicAnchor",
			"67 " + d + ".properties.a.$recursiveRef: not a keyword of JSON Schema draft 2020-12; use $dynamicRef",
		}},
		{"$schema", `{$schema: "http://json-schema.org/draft-07/schema#"}`, []string{"11 " + d + ".$schema: must be https://json-schema.org/draft/2020-12/schema"}},
		{"$schema below the root", `{properties: {a: {$schema: x}}}`, []string{"28 " + d + ".properties.a.$schema: must be https://json-schema.org/draft/2020-12/schema"}},
		{"$id", `{$id: "https://example.com/s.json"}`, []string{"2 " + d + ".$id: not allowed in a configSchema"}},
		{"$id below the root", `{properties: {a: {$id: "x#y"}}}`, []string{"19 " + d + ".properties.a.$id: not allowed in a configSchema"}},
		{"ref without #", `{$ref: "other.json#/a"}`, []string{"8 " + d + ".$ref: must refer to a part of the configSchema, with #"}},
		{"ref to nothing", `{$ref: "#/$defs/a"}`, []string{"8 " + d + ".$ref: names no schema in the configSchema"}},
		{"ref to no schema", `{$ref: "#/properties", properties: {}}`, []string{"8 " + d + ".$ref: names no schema in the configSchema"}},
		{"ref to no anchor", `{$dynamicRef: "#x"}`, []string{"15 " + d + ".$dynamicRef: names no anchor of the configSchema"}},
		{"ref into an unknown key", `{definitions: {a: {}}, $ref: "#/definitions/a"}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"same anchor twice", `{$defs: {a: {$anchor: x}, b: {$dynamicAnchor: x}}}`, []string{"47 " + d + ".$defs.b.$dynamicAnchor: the same anchor as s.$defs.a.$anchor"}},
		{"cycle", `{$defs: {b: {not: {$ref: "#/$defs/a"}}, a: {anyOf: [{$ref: "#/$defs/b"}]}}}`, []string{"26 " + d + ".$defs.b.not.$ref: forms a cycle of references that never descends into the value"}},
		{"cycle at the root", `{allOf: [{$ref: "#"}]}`, []string{"17 " + d + ".allOf[0].$ref: forms a cycle of references that never descends into the value"}},
		{"cycle through dependentSchemas", `{dependentSchemas: {a: {$ref: "#"}}}`, []string{"31 " + d + ".dependentSchemas.a.$ref: forms a cycle of references that never descends into the value"}},
		{"lookaround", `{pattern: "^(?=a)"}`, []string{"11 " + d + ".pattern: must be a regular expression in the syntax of Go's regexp package (RE2)"}},
		{"backreference", `{patternProperties: {"(a)\\1": {}}}`, []string{"22 " + d + `.patternProperties: key "(a)\\1" must be a regular expression in the syntax of Go's regexp package (RE2)`}},
		{"x-merge", `{x-merge: sum}`, []string{"11 " + d + ".x-merge: must be one of intersect, min, max, override"}},
		{"x-type", `{x-type: secret}`, []string{"10 " + d + ".x-type: must be one of credential, file, duration, cidr"}},
		{"x-from", `{x-type: file, x-from: api.grpc}`, []string{"24 " + d + ".x-from: must be one of api.openapi, api.wsdl"}},
		{"x-from without x-type", `{x-from: api.openapi}`, []string{"10 " + d + ".x-from: needs x-type: file"}},
		{"x-from with another x-type", `{x-type: credential, x-from: api.openapi}`, []string{"30 " + d + ".x-from: needs x-type: file"}},
		{"marks below inert keywords", `{not: {x-type: credential}, if: {x-type: file}, contains: {x-type: credential}, propertyNames: {x-type: credential}, unevaluatedProperties: {x-type: credential}, unevaluatedItems: {x-type: file}, contentSchema: {x-type: credential}}`, []string{
			"150 " + d + ".unevaluatedProperties.x-type: marks no value of the config below unevaluatedProperties",
			"190 " + d + ".unevaluatedItems.x-type: marks no value of the config below unevaluatedItems",
			"16 " + d + ".not.x-type: marks no value of the config below not",
			"221 " + d + ".contentSchema.x-type: marks no value of the config below contentSchema",
			"42 " + d + ".if.x-type: marks no value of the config below if",
			"68 " + d + ".contains.x-type: marks no value of the config below contains",
			"105 " + d + ".propertyNames.x-type: marks no value of the config below propertyNames",
		}},
		{"other marks below inert keywords", `{not: {x-type: duration}, if: {properties: {a: {x-type: cidr}}}}`, nil},
		{"mark below a mark of an inert keyword", `{not: {properties: {a: {x-type: credential}}}}`, []string{"33 " + d + ".not.properties.a.x-type: marks no value of the config below not"}},
		{"credential values", `{x-type: credential, default: zx81q, const: {credential: a}, enum: [{credential: a}, 5], examples: [{credential: a, b: c}]}`, []string{
			"31 " + d + ".default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"86 " + d + ".enum[1]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"101 " + d + ".examples[0]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"type name", `{type: strin}`, []string{"8 " + d + ".type: must be a type name or a list of type names"}},
		{"type list item", `{type: [string, 5]}`, []string{"17 " + d + ".type[1]: must be one of array, boolean, integer, null, number, object, string"}},
		{"type of a number", `{type: 5}`, []string{"8 " + d + ".type: must be a type name or a list of type names"}},
		{"one finding per node", `{minimum: x, required: a, anchor: 1}`, []string{
			"11 " + d + ".minimum: must be a number",
			"24 " + d + ".required: must be a list",
			"27 " + d + ".anchor: not a keyword of JSON Schema draft 2020-12",
		}},
		{"anchor form", `{$anchor: 1a}`, []string{"11 " + d + ".$anchor: must be a name of letters, digits, hyphens, dots and underscores that begins with a letter or an underscore"}},
		{"schema of the wrong type", `{properties: {a: 5}}`, []string{"18 " + d + ".properties.a: must be true or false or a map"}},
		{"type list with a repeated name", `{type: [string, integer, string]}`, []string{"26 " + d + ".type[2]: the same as s.type[0]"}},
		{"cycle through oneOf", `{oneOf: [{$ref: "#"}]}`, []string{"17 " + d + ".oneOf[0].$ref: forms a cycle of references that never descends into the value"}},
		{"cycle through if", `{if: {$ref: "#"}}`, []string{"13 " + d + ".if.$ref: forms a cycle of references that never descends into the value"}},
		{"cycle through then", `{then: {$ref: "#"}}`, []string{"15 " + d + ".then.$ref: forms a cycle of references that never descends into the value"}},
		{"cycle through else", `{else: {$ref: "#"}}`, []string{"15 " + d + ".else.$ref: forms a cycle of references that never descends into the value"}},
		{"reference to itself", `{$defs: {a: {$ref: "#/$defs/a"}}}`, []string{"20 " + d + ".$defs.a.$ref: forms a cycle of references that never descends into the value"}},
		{"recursion through items, additionalProperties and propertyNames", `{items: {$ref: "#"}, additionalProperties: {$ref: "#"}, propertyNames: {$ref: "#"}}`, nil},
		{"one finding per group of schemas in a cycle", `{$defs: {a: {allOf: [{$ref: "#/$defs/b"}], anyOf: [{$ref: "#/$defs/c"}]}, b: {$ref: "#/$defs/a"}, c: {$ref: "#/$defs/a"}}}`, []string{"29 " + d + ".$defs.a.allOf[0].$ref: forms a cycle of references that never descends into the value"}},
		{"cycle next to another finding", `{foo: 1, allOf: [{$ref: "#"}]}`, []string{
			"2 " + d + ".foo: not a keyword of JSON Schema draft 2020-12",
			"25 " + d + ".allOf[0].$ref: forms a cycle of references that never descends into the value",
		}},
		{"same anchor twice, later key first", `{$defs: {b: {$anchor: x}, a: {$anchor: x}}}`, []string{"40 " + d + ".$defs.a.$anchor: the same anchor as s.$defs.b.$anchor"}},
		{"ref to an anchor in an unknown key", `{definitions: {a: {$anchor: x}}, $ref: "#x"}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"ref to a boolean schema", `{$defs: {t: true, f: false}, properties: {a: {$ref: "#/$defs/t"}, b: {$ref: "#/$defs/f"}}}`, nil},
		{"pointer escapes in order", `{$defs: {"~1": {}}, $ref: "#/$defs/~01"}`, nil},
		{"literal const", `{x-type: credential, const: zx81q}`, []string{"29 " + d + ".const: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"credential values of a property marked through $ref and allOf", `{$defs: {s: {x-type: credential}}, properties: {a: {$ref: "#/$defs/s", default: zx81q}, b: {anyOf: [{x-type: credential}], examples: [zx81q]}}}`, []string{
			"135 " + d + ".properties.b.examples[0]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"81 " + d + ".properties.a.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"mark below a list keyword below an inert keyword", `{not: {allOf: [{x-type: credential}]}}`, []string{"25 " + d + ".not.allOf[0].x-type: marks no value of the config below not"}},
		{"anchor in a list below a key that is not allowed", `{definitions: {a: {allOf: [{$anchor: inlist}]}}, properties: {b: {$ref: "#inlist"}}}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"dynamic anchor below a key that is not allowed", `{definitions: {a: {$dynamicAnchor: dyn}}, properties: {b: {$dynamicRef: "#dyn"}}}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"cycle at its own reference, not an earlier one", `{$ref: "#/$defs/x", $defs: {x: {}}, allOf: [{$ref: "#"}]}`, []string{"52 " + d + ".allOf[0].$ref: forms a cycle of references that never descends into the value"}},
		{"type list with a repeated name and an item at fault", `{type: [string, 5, string]}`, []string{"17 " + d + ".type[1]: must be one of array, boolean, integer, null, number, object, string", "20 " + d + ".type[2]: the same as s.type[0]"}},
		{"same anchor three times", `{$defs: {a: {$anchor: x}, b: {$anchor: x}, c: {$anchor: x}}}`, []string{"40 " + d + ".$defs.b.$anchor: the same anchor as s.$defs.a.$anchor", "57 " + d + ".$defs.c.$anchor: the same anchor as s.$defs.a.$anchor"}},
		{"credential value of a property marked in a cycle", `{$defs: {a: {allOf: [{$ref: "#/$defs/b"}, {x-type: credential}]}, b: {$ref: "#/$defs/a", default: zx81q}}}`, []string{
			"29 " + d + ".$defs.a.allOf[0].$ref: forms a cycle of references that never descends into the value",
			"99 " + d + ".$defs.b.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, got := compileConfig(t, c.schema)
			want := slices.Clone(c.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s\n got: %q\nwant: %q", c.schema, got, want)
			}
		})
	}
}

// TestPrecheckWalksEverySchemaKeyword places a key that is not allowed below
// every keyword whose value holds schemas.
func TestPrecheckWalksEverySchemaKeyword(t *testing.T) {
	for _, c := range []struct{ schema, at string }{
		{`{additionalProperties: {x-tpye: 1}}`, "additionalProperties"},
		{`{contains: {x-tpye: 1}}`, "contains"},
		{`{contentSchema: {x-tpye: 1}}`, "contentSchema"},
		{`{else: {x-tpye: 1}}`, "else"},
		{`{if: {x-tpye: 1}}`, "if"},
		{`{items: {x-tpye: 1}}`, "items"},
		{`{not: {x-tpye: 1}}`, "not"},
		{`{propertyNames: {x-tpye: 1}}`, "propertyNames"},
		{`{then: {x-tpye: 1}}`, "then"},
		{`{unevaluatedItems: {x-tpye: 1}}`, "unevaluatedItems"},
		{`{unevaluatedProperties: {x-tpye: 1}}`, "unevaluatedProperties"},
		{`{$defs: {a: {x-tpye: 1}}}`, "$defs.a"},
		{`{dependentSchemas: {a: {x-tpye: 1}}}`, "dependentSchemas.a"},
		{`{patternProperties: {"^a": {x-tpye: 1}}}`, "patternProperties.^a"},
		{`{properties: {a: {x-tpye: 1}}}`, "properties.a"},
		{`{allOf: [{x-tpye: 1}]}`, "allOf[0]"},
		{`{anyOf: [{x-tpye: 1}]}`, "anyOf[0]"},
		{`{oneOf: [{x-tpye: 1}]}`, "oneOf[0]"},
		{`{prefixItems: [{x-tpye: 1}]}`, "prefixItems[0]"},
	} {
		_, got := compileConfig(t, c.schema)
		want := "s." + c.at + ".x-tpye: not a keyword of JSON Schema draft 2020-12"
		if len(got) != 1 || !strings.HasSuffix(got[0], want) {
			t.Errorf("%s: got %q, want one finding %q", c.schema, got, want)
		}
	}
}

// TestCheckConfig covers POLICY_CONFIG and POLICY_CREDENTIAL_LITERAL
// (spec 001, Policy entries).
func TestCheckConfig(t *testing.T) {
	const p, l = "POLICY_CONFIG c", "POLICY_CREDENTIAL_LITERAL c"
	const literal = ": must be a reference { credential: <path> } to the secret store"
	for _, c := range []struct {
		name, schema, config string
		want                 []string
	}{
		{"valid", `{properties: {a: {type: integer}}}`, `{a: 1}`, nil},
		{"required is left out", `{required: [a], dependentRequired: {b: [c]}, properties: {d: {required: [e]}}}`, `{b: 1, d: {}}`, nil},
		{"an anyOf branch that fails only on required matches", `{properties: {a: {anyOf: [{required: [x]}, {type: string}]}}}`, `{a: {}}`, nil},
		{"anyOf", `{properties: {a: {anyOf: [{type: string}, {type: integer}]}}}`, `{a: true}`, []string{"5 " + p + ".a: matches none of the forms that the configSchema allows here"}},
		{"oneOf with none", `{properties: {a: {oneOf: [{type: string}, {type: integer}]}}}`, `{a: true}`, []string{"5 " + p + ".a: matches none of the forms that the configSchema allows here"}},
		{"oneOf with two", `{properties: {a: {oneOf: [{type: string}, {minLength: 1}]}}}`, `{a: x}`, []string{"5 " + p + ".a: matches more than one of the forms that the configSchema allows here"}},
		{"contains keeps required", `{properties: {a: {contains: {required: [x]}}}}`, `{a: [{}]}`, []string{"5 " + p + ".a: has no item of the form that the configSchema requires"}},
		{"minContains", `{properties: {a: {contains: {const: 1}, minContains: 2}}}`, `{a: [1]}`, []string{"5 " + p + ".a: must have at least 2 items of the form that the configSchema requires"}},
		{"maxContains", `{properties: {a: {contains: {const: 1}, maxContains: 1}}}`, `{a: [1, 1]}`, []string{"5 " + p + ".a: must have at most 1 items of the form that the configSchema names"}},
		{"not", `{properties: {a: {not: {const: admin}}}}`, `{a: admin}`, []string{"5 " + p + ".a: has a form that the configSchema rules out"}},
		{"enum of scalars", `{properties: {a: {enum: [x, 1.50, null, true]}}}`, `{a: y}`, []string{"5 " + p + ".a: must be one of x, 1.5, null, true"}},
		{"enum with a map", `{properties: {a: {enum: [x, {b: 1}]}}}`, `{a: y}`, []string{"5 " + p + ".a: must be one of the values that the configSchema lists"}},
		{"const", `{properties: {a: {const: 0.1}}}`, `{a: 1}`, []string{"5 " + p + ".a: must be 0.1"}},
		{"const of a list", `{properties: {a: {const: [1]}}}`, `{a: 1}`, []string{"5 " + p + ".a: must be the value that the configSchema fixes"}},
		{"exact bound", `{properties: {a: {minimum: 0.1234567}}}`, `{a: 0}`, []string{"5 " + p + ".a: must be at least 0.1234567"}},
		{"unknown field", `{additionalProperties: false}`, `{a: 1}`, []string{"2 " + p + ".a: unknown field"}},
		{"false property", `{properties: {a: false}}`, `{a: 1}`, []string{"2 " + p + ".a: not allowed here by the configSchema"}},
		{"false configSchema", `false`, `{a: 1}`, []string{"1 " + p + ": not allowed, as the configSchema is false"}},
		{"format is not asserted", `{properties: {a: {format: date}}}`, `{a: x}`, nil},
		{"credential literal", `{properties: {a: {x-type: credential, type: object, required: [credential], properties: {credential: {minLength: 3}}}}}`, `{a: zx81q}`, []string{"5 " + l + ".a" + literal}},
		{"credential forms", `{properties: {a: {x-type: credential}, b: {x-type: credential}, c: {x-type: credential}, d: {x-type: credential}}}`, `{a: {credential: x}, b: {credential: ""}, c: {credential: x, d: y}, d: {credential: 1}}`, []string{"46 " + l + ".c" + literal, "72 " + l + ".d" + literal}},
		{"credential errors are pruned", `{properties: {a: {x-type: credential, maxProperties: 0}}}`, `{a: {credential: x}}`, nil},
		{"an anyOf branch that fails only below a credential matches", `{anyOf: [{properties: {a: {x-type: credential, type: string}}}, {required: [b]}]}`, `{a: {credential: x}}`, nil},
		{"$ref", `{$defs: {s: {x-type: credential}}, properties: {a: {$ref: "#/$defs/s"}}}`, `{a: zx81q}`, []string{"5 " + l + ".a" + literal}},
		{"$dynamicRef", `{$defs: {s: {$dynamicAnchor: s, x-type: credential}}, properties: {a: {$dynamicRef: "#s"}}}`, `{a: zx81q}`, []string{"5 " + l + ".a" + literal}},
		{"allOf, anyOf, oneOf", `{allOf: [{properties: {a: {x-type: credential}}}], anyOf: [{properties: {b: {x-type: credential}}}], oneOf: [{properties: {c: {x-type: credential}}}]}`, `{a: zx81q, b: zx81q, c: zx81q}`, []string{"15 " + l + ".b" + literal, "25 " + l + ".c" + literal, "5 " + l + ".a" + literal}},
		{"then and else", `{if: {required: [x]}, then: {properties: {a: {x-type: credential}}}, else: {properties: {b: {x-type: credential}}}}`, `{a: zx81q, b: zx81q}`, []string{"15 " + l + ".b" + literal, "5 " + l + ".a" + literal}},
		{"dependentSchemas", `{dependentSchemas: {x: {properties: {a: {x-type: credential}}}}}`, `{a: zx81q}`, []string{"5 " + l + ".a" + literal}},
		{"patternProperties and additionalProperties", `{properties: {k: {}}, patternProperties: {"^p": {x-type: credential}}, additionalProperties: {x-type: credential}}`, `{k: zx81q, p1: zx81q, other: zx81q}`, []string{"16 " + l + ".p1" + literal, "30 " + l + ".other" + literal}},
		{"prefixItems and items", `{properties: {a: {prefixItems: [{x-type: credential}], items: {x-type: credential}}}}`, `{a: [zx81q, zx81q]}`, []string{"13 " + l + ".a[1]" + literal, "6 " + l + ".a[0]" + literal}},
		{"nothing below a credential is searched", `{properties: {a: {x-type: credential, properties: {b: {x-type: credential}}}}}`, `{a: {b: zx81q}}`, []string{"5 " + l + ".a" + literal}},
		{"nothing below a credential is searched through another branch", `{properties: {a: {x-type: credential}}, allOf: [{properties: {a: {properties: {b: {x-type: credential}}}}}]}`, `{a: {b: zx81q}}`, []string{"5 " + l + ".a" + literal}},
		{"minContains with a failing item", `{properties: {a: {contains: {const: 1}, minContains: 2}}}`, `{a: [1, 2]}`, []string{"5 " + p + ".a: must have at least 2 items of the form that the configSchema requires"}},
		{"minContains keeps required", `{properties: {a: {contains: {required: [x]}, minContains: 1}}}`, `{a: [{}]}`, []string{"5 " + p + ".a: must have at least 1 items of the form that the configSchema requires"}},
		{"a oneOf branch that fails only on required matches", `{properties: {a: {oneOf: [{required: [x]}, {type: string}]}}}`, `{a: {}}`, nil},
		{"patternProperties keeps additionalProperties away", `{patternProperties: {"^p": {}}, additionalProperties: {x-type: credential}}`, `{p1: zx81q}`, nil},
		{"equal credentials are not compared", `{properties: {a: {uniqueItems: true, items: {x-type: credential}}, b: {uniqueItems: true}}}`, `{a: [{credential: x}, {credential: x}], b: [1, 1]}`, []string{"48 " + p + ".b[1]: the same as c.b[0]"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, problems := compileConfig(t, c.schema)
			if cs == nil {
				t.Fatalf("%s: %q", c.schema, problems)
			}
			n := configNode(t, c.config)
			vs, err := cs.CheckConfig(n, n, "c", nil, ConfigCodes{Config: testCodeConfig, Credential: testCodeCredential})
			if err != nil {
				t.Fatal(err)
			}
			got := lines(vs)
			want := slices.Clone(c.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s with %s\n got: %q\nwant: %q", c.schema, c.config, got, want)
			}
			for _, g := range got {
				if strings.Contains(g, "zx81q") {
					t.Errorf("a finding quotes a credential value: %s", g)
				}
			}
		})
	}
}

// TestCredentialsInInvalidSchemas checks that credential properties are
// found in a configSchema as written, also one that does not compile, and
// that a value JSON cannot represent is not searched.
func TestCredentialsInInvalidSchemas(t *testing.T) {
	for _, c := range []struct {
		name, schema, config string
		want                 [][]string
	}{
		{"keys that are not allowed", `{type: strin, properties: {a: {x-type: credential}, m: {additionalProperties: {x-type: credential}}}, x-tpye: 1}`, `{a: 1, m: .inf}`, [][]string{{"a"}}},
		{"a cycle of references", `{allOf: [{$ref: "#"}], properties: {a: {x-type: credential}}}`, `{a: 1}`, [][]string{{"a"}}},
		{"a pattern that is not RE2 matches every key", `{patternProperties: {"^(?=k)": {x-type: credential}}}`, `{key: 1, other: 2}`, [][]string{{"key"}, {"other"}}},
		{"additionalProperties next to a pattern that is not RE2", `{patternProperties: {"^(?=k)": {}}, additionalProperties: {x-type: credential}}`, `{key: 1}`, [][]string{{"key"}}},
		{"a reference into a key that is not allowed", `{definitions: {k: {x-type: credential}}, properties: {a: {$ref: "#/definitions/k"}}}`, `{a: 1}`, [][]string{{"a"}}},
		{"an anchor below a key that is not allowed", `{definitions: {k: {$anchor: k, x-type: credential}}, properties: {a: {$ref: "#k"}}}`, `{a: 1}`, [][]string{{"a"}}},
		{"an anchor declared twice, the first marks", `{$defs: {z: {$anchor: s, x-type: credential}, a: {$anchor: s}}, properties: {k: {$ref: "#s"}}}`, `{k: 1}`, [][]string{{"k"}}},
		{"an anchor declared twice, the later marks", `{$defs: {a: {$anchor: s}, z: {$anchor: s, x-type: credential}}, properties: {k: {$ref: "#s"}}}`, `{k: 1}`, [][]string{{"k"}}},
	} {
		schema, _ := configNode(t, c.schema).Plain()
		config, _ := configNode(t, c.config).Plain()
		if got := Credentials(schema, config); !slices.EqualFunc(got, c.want, slices.Equal[[]string]) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestCredentialValues checks which default, const, enum and examples
// values of a configSchema count as credential values.
func TestCredentialValues(t *testing.T) {
	for _, c := range []struct{ name, schema, want string }{
		{"every kind of value", `{x-type: credential, default: 1, const: 1, enum: [1, 2], examples: [3]}`, `[[default] [const] [enum 0] [enum 1] [examples 0]]`},
		{"marked through every applicator", `{$defs: {s: {$dynamicAnchor: s, x-type: credential}}, properties: {d: {dependentSchemas: {x: {x-type: credential}}, default: 1}, e: {else: {x-type: credential}, default: 1}, o: {oneOf: [{x-type: credential}], default: 1}, r: {$dynamicRef: "#s", default: 1}, t: {then: {x-type: credential}, default: 1}}}`,
			`[[properties d default] [properties e default] [properties o default] [properties r default] [properties t default]]`},
		{"not marked", `{properties: {p: {type: object, default: {a: 1}}, n: {not: {x-type: credential}, default: 1}}}`, `[]`},
		{"in a cycle, the mark first", `{$defs: {a: {allOf: [{x-type: credential}, {$ref: "#/$defs/b"}]}, b: {$ref: "#/$defs/a", default: 1}}}`, `[[$defs b default]]`},
		{"in a cycle, the mark last", `{$defs: {a: {allOf: [{$ref: "#/$defs/b"}, {x-type: credential}]}, b: {$ref: "#/$defs/a", default: 1}}}`, `[[$defs b default]]`},
		{"below a key that is not allowed", `{definitions: {k: {x-type: credential, default: {s: 1}}}}`, `[[definitions k default]]`},
	} {
		schema, _ := configNode(t, c.schema).Plain()
		if got := fmt.Sprint(CredentialValues(schema)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// TestCredentialsAreFoundInInvalidConfigs checks that credential
// properties are found whether or not the config is valid, so that they
// can be masked in every finding.
func TestCredentialsAreFoundInInvalidConfigs(t *testing.T) {
	cs, problems := compileConfig(t, `{type: object, additionalProperties: false, properties: {a: {type: object, properties: {k: {x-type: credential}}}}, anyOf: [{required: [z]}]}`)
	if cs == nil {
		t.Fatal(problems)
	}
	v, _ := configNode(t, `{a: {k: {zx81q: 1}}, b: 1}`).Plain()
	got := cs.Credentials(v)
	if !slices.EqualFunc(got, [][]string{{"a", "k"}}, slices.Equal[[]string]) {
		t.Errorf("got %q", got)
	}
}
