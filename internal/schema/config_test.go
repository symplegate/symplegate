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
	testCodeConfig     = finding.Define("POLICY_CONFIG", finding.Error, "A test code; validate, which defines it, is not linked here.")
	testCodeCredential = CodeCredentialLiteral
	// The codes of the checks of a contract's overrides: CONTRACT_OVERRIDE,
	// and a code of its own for credentials, so that a test can tell the two
	// apart.
	testCodeOverride           = finding.Define("CONTRACT_OVERRIDE", finding.Error, "A test code; validate, which defines it, is not linked here.")
	testCodeCredentialOverride = finding.Define("CREDENTIAL", finding.Error, "A test code.")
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
		{"durations and networks", `{properties: {a: {x-type: duration, default: 5s, const: 0s, enum: [5s, five, 7], examples: [1h30m, 1h]}, b: {x-type: cidr, default: 10.1.2.3/8, enum: [10.0.0.0/8, foo]}}}`, []string{
			"133 " + d + ".properties.b.default: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"164 " + d + ".properties.b.enum[1]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"72 " + d + ".properties.a.enum[1]: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"93 " + d + ".properties.a.examples[0]: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
		}},
		{"durations and networks inside a value", `{$defs: {d: {x-type: duration}}, default: {a: x1, b: [x2, 5s], c: {k: x3}, d: x4, e: [x5, x6]}, properties: {a: {$ref: "#/$defs/d"}, b: {items: {allOf: [{$ref: "#/$defs/d"}]}}, c: {additionalProperties: {x-type: cidr}}, d: {anyOf: [{x-type: cidr}]}, e: {prefixItems: [true], items: {x-type: cidr}}}}`, []string{
			"47 " + d + ".default.a: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"55 " + d + ".default.b[0]: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"71 " + d + ".default.c.k: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"91 " + d + ".default.e[1]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
		}},
		{"one finding per string", `{properties: {a: {x-type: duration, allOf: [{x-type: cidr}], default: foo}, b: {x-type: credential, allOf: [{x-type: duration}], default: foo}}}`, []string{
			"71 " + d + ".properties.a.default: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"139 " + d + ".properties.b.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"durations inside lists", `{items: {items: {additionalProperties: {x-type: duration}}}, enum: [[], [[{k: 5s}, {k: x}]]]}`, []string{
			"88 " + d + ".enum[1][0][1].k: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
		}},
		{"durations at and below a credential", `{properties: {a: {additionalProperties: {additionalProperties: {x-type: duration}}, allOf: [{properties: {t: {x-type: credential}}}], default: {t: {credential: kv/app}, u: {k: x}}, examples: [{t: {s3cr3t: x}}]}}}`, []string{
			"177 " + d + ".properties.a.default.u.k: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"197 " + d + ".properties.a.examples[0].t: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"credential values in another branch than the mark", `{properties: {a: {x-type: credential, allOf: [{default: zx81q}]}, b: {$ref: "#/$defs/b"}, c: {anyOf: [{x-type: credential}, {const: none}]}, e: {default: {k: 5}, additionalProperties: {x-type: duration}}}, $defs: {b: {enum: [zx81q, {credential: x}]}}, allOf: [{properties: {b: {x-type: credential}, e: {x-type: credential}}}]}`, []string{
			"155 " + d + ".properties.e.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"226 " + d + ".$defs.b.enum[0]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"57 " + d + ".properties.a.allOf[0].default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"an anchor declared twice is not followed", `{properties: {z: {$anchor: n, x-type: cidr}, b: {$ref: "#n", default: 10.0.0.0/8}, a: {$anchor: n, x-type: duration}, c: {$anchor: m, $dynamicAnchor: m, x-type: duration}, d: {$ref: "#m", default: x}}}`, []string{
			"198 " + d + ".properties.d.default: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"97 " + d + ".properties.a.$anchor: the same anchor as s.properties.z.$anchor",
		}},
		{"a pattern that is not valid matches every name", `{patternProperties: {"^a(?!s)": {}}, additionalProperties: {x-type: duration}, default: {b: x}}`, []string{
			"22 " + d + ".patternProperties: key \"^a(?!s)\" must be a regular expression in the syntax of Go's regexp package (RE2)",
		}},
		{"durations and networks in a schema that applies to nothing", `{$defs: {u: {x-type: duration, default: x}}, not: {x-type: cidr, const: y}}`, []string{
			"41 " + d + ".$defs.u.default: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
			"73 " + d + ".not.const: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
		}},
		{"a value of another type is no duration or network", `{x-type: duration, default: 5, properties: {a: {x-type: cidr, default: [x]}}}`, nil},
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
		{"a literal in a branch that another branch marks as a whole", `{properties: {a: {anyOf: [{x-type: credential}, {properties: {t: {x-type: credential}}, default: {t: zx81q}}]}}}`, []string{"102 " + d + ".properties.a.anyOf[1].default.t: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a reference in a branch that another branch marks as a whole", `{properties: {a: {anyOf: [{x-type: credential}, {properties: {t: {x-type: credential}}, default: {t: {credential: kv/a}}}]}}}`, nil},
		{"a part of a reference that another branch asks for", `{properties: {a: {anyOf: [{x-type: credential}, {properties: {credential: {x-type: credential}}, default: {credential: kv/a}}]}}}`, nil},
		{"literals under patterns for a name stated elsewhere", `{properties: {token: {}}, patternProperties: {"^tok": {default: zx81q}, "^token$": {x-type: credential}}}`, []string{"65 " + d + ".patternProperties.^tok.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal under a pattern, the mark for the further names", `{properties: {token: {}}, patternProperties: {"^tok": {default: zx81q}, "(?=x": {}}, allOf: [{additionalProperties: {x-type: credential}}]}`, []string{
			"65 " + d + ".patternProperties.^tok.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"73 " + d + ".patternProperties: key \"(?=x\" must be a regular expression in the syntax of Go's regexp package (RE2)",
		}},
		{"a reference that one of two marks covers", `{properties: {l: {anyOf: [{x-type: credential}, {properties: {a: {x-type: credential}}}, {properties: {a: {properties: {credential: {x-type: credential}}}}, default: {a: {credential: kv/a}}}]}}}`, nil},
		{"a reference that one mark covers", `{properties: {l: {anyOf: [{properties: {a: {x-type: credential}}}, {properties: {a: {properties: {credential: {x-type: credential}}}}, default: {a: {credential: kv/a}}}]}}}`, nil},
		{"a reference that a mark below another keyword covers", `{$defs: {s: {x-type: credential}}, properties: {l: {not: {properties: {a: {$ref: "#/$defs/s"}}}, properties: {a: {properties: {credential: {x-type: credential}}}}, default: {a: {credential: kv/a}}}}}`, nil},
		{"a part of a reference that nothing marks as a whole", `{properties: {l: {anyOf: [{x-type: credential}, {properties: {a: {properties: {credential: {x-type: credential}}}}, default: {a: {credential: kv/a}}}]}}}`, []string{"143 " + d + ".properties.l.anyOf[1].default.a.credential: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal that one use marks in part and another as a whole", `{$defs: {e: {default: {t: zx81q}}}, properties: {a: {$ref: "#/$defs/e", properties: {t: {x-type: credential}}}, b: {$ref: "#/$defs/e", x-type: credential}}}`, []string{"23 " + d + ".$defs.e.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal below a key that is not allowed", `{definitions: {s: {x-type: credential, default: zx81q}}, properties: {a: {$ref: "#/definitions/s"}}}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"a literal below a misspelled keyword", `{properties: {a: {x-tpye: {x-type: credential, default: zx81q}}}}`, []string{"19 " + d + ".properties.a.x-tpye: not a keyword of JSON Schema draft 2020-12"}},
		{"a literal that applies although the root is false", `{allOf: [false, {properties: {a: {x-type: credential}}}], properties: {a: {default: zx81q}}}`, []string{"85 " + d + ".properties.a.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal that a false schema rules out in one use only", `{$defs: {l: {$dynamicAnchor: l, properties: {a: {default: zx81q}}, allOf: [{properties: {a: {x-type: credential}}}]}}, properties: {none: {$ref: "#l", additionalProperties: false}, main: {$dynamicRef: "#l"}}}`, []string{"59 " + d + ".$defs.l.properties.a.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal in a list of values that several properties share", `{$defs: {e: {enum: [none, {credential: kv/a}, {credential: {x: 1}}]}}, properties: {a: {$ref: "#/$defs/e"}, b: {$ref: "#/$defs/e", x-type: credential}}}`, []string{
			"21 " + d + ".$defs.e.enum[0]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"47 " + d + ".$defs.e.enum[2]: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"a pattern for other names than the one of a mark", `{patternProperties: {"-token$": {x-type: credential}, "-timeout$": {x-type: duration, default: 5 seconds}}}`, nil},
		{"the same without the mark", `{patternProperties: {"-timeout$": {x-type: duration, default: 5 seconds}}}`, []string{"63 " + d + ".patternProperties.-timeout$.default: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h"}},
		{"a literal under a pattern for no stated name", `{patternProperties: {"^tok": {default: zx81q}, "^token$": {x-type: credential}}}`, nil},
		{"a mark next to a pattern that may match", `{properties: {token: {default: none}}, allOf: [{patternProperties: {"(?=t)": {}}, additionalProperties: {x-type: credential}}]}`, []string{"69 " + d + ".allOf[0].patternProperties: key \"(?=t)\" must be a regular expression in the syntax of Go's regexp package (RE2)"}},
		{"a reference that another mark finds a part in", `{properties: {a: {properties: {b: {x-type: credential}}, allOf: [{additionalProperties: {additionalProperties: {x-type: credential}}}], default: {b: {credential: kv/a}}}}}`, nil},
		{"a value that looks like a schema", `{properties: {a: {default: {type: string, x-type: credential, default: none}}}}`, nil},
		{"elements that only prefixItems marks", `{properties: {l: {prefixItems: [{x-type: credential}], allOf: [{items: {default: none}}]}}}`, nil},
		{"elements behind the prefixItems", `{properties: {l: {prefixItems: [{}], items: {default: none}, allOf: [{prefixItems: [{}, {}], items: {x-type: credential}}]}}}`, []string{"55 " + d + ".properties.l.items.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal that a false schema rules out", `{properties: {a: {default: zx81q}}, allOf: [{properties: {a: {x-type: credential}}}, {properties: {a: false}}]}`, nil},
		{"a literal at a mark next to false", `{$defs: {never: false}, properties: {a: {x-type: credential, default: zx81q, allOf: [false]}, b: {x-type: credential, default: zx81q, $ref: "#/$defs/never"}, c: {allOf: [false], properties: {t: {x-type: credential}}, default: {t: zx81q}}}}`, []string{
			"128 " + d + ".properties.b.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"231 " + d + ".properties.c.default.t: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"71 " + d + ".properties.a.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"a literal under a pattern that is not valid", `{patternProperties: {"(?=tok)": {x-type: credential}}, default: {mode: strict}}`, []string{"22 " + d + ".patternProperties: key \"(?=tok)\" must be a regular expression in the syntax of Go's regexp package (RE2)"}},
		{"a literal for the further names next to a pattern that is not valid", `{patternProperties: {"(?=tok)": {}}, additionalProperties: {x-type: credential}, default: {mode: strict}}`, []string{"22 " + d + ".patternProperties: key \"(?=tok)\" must be a regular expression in the syntax of Go's regexp package (RE2)"}},
		{"a literal under a valid pattern next to one that is not", `{patternProperties: {"(?=x)": {}, "^tok": {x-type: credential}}, default: {mode: strict, token: strict}}`, []string{
			"22 " + d + ".patternProperties: key \"(?=x)\" must be a regular expression in the syntax of Go's regexp package (RE2)",
			"97 " + d + ".default.token: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
		}},
		{"an anchor inside an example declares nothing", `{$defs: {s: {$anchor: s, type: string}}, properties: {p: {examples: [{$anchor: s, x-type: credential}]}, q: {$ref: "#s", default: hello}}}`, nil},
		{"a literal in a keyword of the wrong form", `{properties: {a: {allOf: {x-type: credential, default: zx81q}}, b: {x-type: credential, examples: zx81q}, c: {items: [{x-type: credential}], default: [zx81q]}}}`, []string{
			"118 " + d + ".properties.c.items: must be true or false or a map",
			"26 " + d + ".properties.a.allOf: must be a list",
			"99 " + d + ".properties.b.examples: must be a list",
		}},
		{"a mark in a keyword of the wrong form that a reference reaches", `{properties: {t: {allOf: {x-type: credential}, default: zx81q}, l: {items: [{x-type: credential}], default: [zx81q]}, f: {$ref: "#/foo", default: zx81q}}, foo: {allOf: {x-type: credential}}, $defs: {r: {$ref: "#/properties"}, a: {$ref: "#/properties/t/allOf"}, l: {$ref: "#/properties/l/items/0"}}}`, []string{
			"156 " + d + ".foo: not a keyword of JSON Schema draft 2020-12",
			"26 " + d + ".properties.t.allOf: must be a list",
			"76 " + d + ".properties.l.items: must be true or false or a map",
			"210 " + d + ".$defs.r.$ref: names no schema in the configSchema",
			"237 " + d + ".$defs.a.$ref: names no schema in the configSchema",
			"272 " + d + ".$defs.l.$ref: names no schema in the configSchema",
		}},
		{"a mark in a keyword of the wrong form below a key that is not allowed", `{definitions: {a: {allOf: {x-type: credential}, default: zx81q}, b: {prefixItems: {x-type: credential}, default: [zx81q]}}}`, []string{"2 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs"}},
		{"a literal and a mark behind the reference and the allOf of a property", `{$defs: {m: {x-type: credential}, v: {default: zx81q}}, properties: {a: {$ref: "#/$defs/m", allOf: [{$ref: "#/$defs/v"}]}}}`, []string{"48 " + d + ".$defs.v.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal next to a mark behind a reference to its own items", `{properties: {login: {$ref: "#/properties/login/items", items: {properties: {token: {x-type: credential}}}}}, default: {login: [{token: zx81q}]}}`, []string{"137 " + d + ".default.login[0].token: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal next to an anchor that a key that is not allowed declares again", `{$defs: {a: {$anchor: s, default: zx81q}}, definitions: {b: {$anchor: s, x-type: credential}}, properties: {t: {$ref: "#s"}}}`, []string{
			"35 " + d + ".$defs.a.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential",
			"44 " + d + ".definitions: not a keyword of JSON Schema draft 2020-12; use $defs",
		}},
		{"a literal for a name that false rules out in one of two places", `{$defs: {a: {properties: {t: {x-type: credential}}}, b: {allOf: [{$ref: "#/$defs/a"}], properties: {t: {default: zx81q}}}, c: {properties: {t: false}}}, properties: {x: {allOf: [{$ref: "#/$defs/b"}, {$ref: "#/$defs/c"}]}}}`, []string{"114 " + d + ".$defs.b.properties.t.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"a literal behind prefixItems of another length", `{allOf: [{prefixItems: [{}, {}], items: {x-type: credential}}, {prefixItems: [{}, {}, {}], items: {default: zx81q}}, {items: {allOf: [{const: zx81q}]}}]}`, []string{"109 " + d + ".allOf[1].items.default: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential", "143 " + d + ".allOf[2].items.allOf[0].const: must be a reference { credential: <path> } to the secret store, as the property is marked x-type: credential"}},
		{"properties with the names of keywords", `{properties: {then: {x-type: credential}, default: {type: string, x-type: duration, default: 5 seconds}}}`, []string{"94 " + d + ".properties.default.default: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h"}},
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
		{"a const and an enum are quoted", `{properties: {a: {const: x}, b: {enum: [x, 1]}, t: {x-type: credential}}}`, `{a: y, b: y}`, []string{"5 " + p + ".a: must be x", "11 " + p + ".b: must be one of x, 1"}},
		{"a const and an enum of a credential are not", `{$defs: {e: {enum: [y, x]}, k: {properties: {n: {const: x}}}}, properties: {a: {$ref: "#/$defs/e"}, b: {$ref: "#/$defs/k"}, t: {anyOf: [{x-type: credential}, {$ref: "#/$defs/e"}]}, u: {x-type: credential, $ref: "#/$defs/k"}}}`, `{a: z, b: {n: z}}`, []string{
			"5 " + p + ".a: must be one of the values that the configSchema lists",
			"15 " + p + ".b.n: must be the value that the configSchema fixes",
		}},
		{"an enum that holds a credential", `{properties: {a: {properties: {t: {x-type: credential}}, enum: [1, {t: {credential: x}}]}}}`, `{a: 2}`, []string{"5 " + p + ".a: must be one of the values that the configSchema lists"}},
		{"a key that may be part of a credential", `{properties: {a: {propertyNames: {$ref: "#/$defs/n"}}, t: {x-type: credential, propertyNames: {$ref: "#/$defs/n"}}}, $defs: {n: {const: x}}}`, `{a: {y: 1}}`, []string{"6 " + p + ".a: key \"y\" must be the value that the configSchema fixes"}},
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
		{"credential forms", `{properties: {a: {x-type: credential}, b: {x-type: credential}, c: {x-type: credential}, d: {x-type: credential}}}`, `{a: {credential: x}, b: {credential: ""}, c: {credential: x, d: y}, d: {credential: 1}}`, []string{"25 " + l + ".b" + literal, "46 " + l + ".c" + literal, "72 " + l + ".d" + literal}},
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
		{"durations", `{properties: {a: {x-type: duration}, b: {x-type: duration}, c: {x-type: duration}, d: {x-type: duration, pattern: "^1"}}}`, `{a: 5s, b: five minutes, c: 5, d: 2d}`, []string{"12 " + p + ".b: must be a whole number of ms, s, m or h, such as 5s, of at most 2562047h", "35 " + p + ".d: does not have the required form"}},
		{"networks", `{properties: {a: {items: {type: string, x-type: cidr}}}}`, `{a: [10.0.0.0/99, foo, 10.1.2.3/8, 10.1.2.3, "2001:db8::/32", 10]}`, []string{
			"19 " + p + ".a[1]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"24 " + p + ".a[2]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"36 " + p + ".a[3]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
			"63 " + p + ".a[5]: must be a string",
			"6 " + p + ".a[0]: must be an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
		}},
		{"durations and networks apply like pattern", `{properties: {a: {anyOf: [{x-type: duration}, {x-type: cidr}]}, b: {not: {x-type: duration}}, c: {if: {x-type: cidr}, then: {const: x}}, d: {anyOf: [{x-type: duration}, {x-type: cidr}]}}}`, `{a: 10.0.0.0/8, b: 5s, c: 10.0.0.0/8, d: foo}`, []string{
			"20 " + p + ".b: has a form that the configSchema rules out", "27 " + p + ".c: must be x", "42 " + p + ".d: matches none of the forms that the configSchema allows here",
		}},
		{"equal credentials are not compared", `{properties: {a: {uniqueItems: true, items: {x-type: credential}}, b: {uniqueItems: true}}}`, `{a: [{credential: x}, {credential: x}], b: [1, 1]}`, []string{"48 " + p + ".b[1]: the same as c.b[0]"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, problems := compileConfig(t, c.schema)
			if cs == nil {
				t.Fatalf("%s: %q", c.schema, problems)
			}
			n := configNode(t, c.config)
			vs, err := cs.CheckConfig(n, n, "c", nil, ConfigCheck{Config: testCodeConfig, Credential: testCodeCredential})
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
		{"an anchor in an example next to the declared one", `{$defs: {a: {$anchor: s}, z: {examples: [{$anchor: s, x-type: credential}]}}, properties: {k: {$ref: "#s"}}}`, `{k: 1}`, nil},
		{"an anchor only in an example", `{$defs: {z: {examples: [{$anchor: s, x-type: credential}]}}, properties: {k: {$ref: "#s"}}}`, `{k: 1}`, [][]string{{"k"}}},
		{"an anchor in a property with the name of a keyword", `{properties: {default: {$anchor: s, x-type: credential}, k: {$ref: "#s"}}}`, `{k: 1}`, [][]string{{"k"}}},
		{"items as a list", `{items: [{}, {x-type: credential}]}`, `[1, 2]`, [][]string{{"0"}, {"1"}}},
		{"prefixItems as a map", `{prefixItems: {x-type: credential}, items: {}}`, `[1]`, [][]string{{"0"}}},
		{"additionalProperties, a property and then as a list", `{properties: {a: [[{x-type: credential}]], b: {then: [{x-type: credential}]}}, additionalProperties: [{x-type: credential}]}`, `{a: 1, b: 2, c: 3}`, [][]string{{"a"}, {"b"}, {"c"}}},
		{"a reference to a list", `{$defs: {k: [{x-type: credential}]}, definitions: {l: [{}, {x-type: credential}]}, properties: {a: {$ref: "#/$defs/k"}, b: {$ref: "#/definitions/l"}, c: {items: [{x-type: credential}]}, d: {$ref: "#/properties/c/items"}}}`, `{a: 1, b: 2, d: 3}`, [][]string{{"a"}, {"b"}, {"d"}}},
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
		{"every kind of value", `{x-type: credential, default: 1, const: 1, enum: [1, 2], examples: [3]}`, `[[const] [default] [enum 0] [enum 1] [examples 0]]`},
		{"marked through every applicator", `{$defs: {s: {$dynamicAnchor: s, x-type: credential}}, properties: {d: {dependentSchemas: {x: {x-type: credential}}, default: 1}, e: {else: {x-type: credential}, default: 1}, o: {oneOf: [{x-type: credential}], default: 1}, r: {$dynamicRef: "#s", default: 1}, t: {then: {x-type: credential}, default: 1}}}`,
			`[[properties d default] [properties e default] [properties o default] [properties r default] [properties t default]]`},
		{"not marked", `{$defs: {s: {x-type: credential}}, properties: {p: {type: object, default: {a: 1}}}}`, `[]`},
		{"the mark below not or if", `{$defs: {s: {x-type: credential}}, properties: {n: {not: {$ref: "#/$defs/s"}, default: 1}, i: {if: {properties: {t: {$ref: "#/$defs/s"}}}, default: {t: 1, u: 2}}}}`, `[[properties i default t] [properties n default]]`},
		{"the mark written below not, reached through a reference", `{properties: {o: {not: {$anchor: o, properties: {t: {x-type: credential}}}}, p: {$ref: "#o", default: {t: 1}}}}`, `[[properties p default t]]`},
		{"names and content of a mark", `{x-type: credential, propertyNames: {const: 1}, contentSchema: {examples: [2]}}`, `[[contentSchema examples 0] [propertyNames const]]`},
		{"names and content of the same value", `{propertyNames: {x-type: credential}, contentSchema: {x-type: credential}, allOf: [{propertyNames: {const: 1}, contentSchema: {const: 2}}]}`, `[[allOf 0 contentSchema const] [allOf 0 propertyNames const]]`},
		{"properties with the names of keywords", `{properties: {then: {x-type: credential}, default: {default: 1}, not: {const: 1}}}`, `[]`},
		{"a value that looks like a schema", `{properties: {p: {default: {x-type: credential, default: 1}}}, x-type: file}`, `[]`},
		{"such values further down", `{items: {default: {x-type: credential, default: 1}}, allOf: [{default: {x-type: credential, default: 1}}]}`, `[]`},
		{"such a value inside one that a reference leads to", `{properties: {p: {default: {default: {x-type: credential, default: 1}}}, q: {$ref: "#/properties/p/default"}}}`, `[]`},
		{"a value that a reference leads to", `{properties: {p: {default: {x-type: credential, default: 1}}, q: {$ref: "#/properties/p/default"}}}`, `[[properties p default default]]`},
		{"below the names of a key that is not allowed", `{definitions: {default: {properties: {enum: {x-type: credential, const: 1}}}, l: [{x-type: credential, const: 1}]}}`, `[[definitions default properties enum const] [definitions l 0 const]]`},
		{"parts below each other", `{properties: {p: {properties: {b: {x-type: credential}}, allOf: [{additionalProperties: {additionalProperties: {x-type: credential}}}], default: {b: {c: 1}, d: {c: 1}}}}}`, `[[properties p default b] [properties p default d c]]`},
		{"two patterns", `{patternProperties: {"^a": {default: 1}, "b$": {x-type: credential}}}`, `[[patternProperties ^a default]]`},
		{"a pattern and the further names", `{patternProperties: {"^a": {default: 1}, "^b": {default: 2}}, allOf: [{patternProperties: {"^b": {}}, additionalProperties: {x-type: credential}}]}`, `[[patternProperties ^a default]]`},
		{"a pattern that is not RE2", `{patternProperties: {"(?=a)": {x-type: credential}}, properties: {a: {default: 1}}, additionalProperties: {default: 2}}`, `[[additionalProperties default] [properties a default]]`},
		{"unevaluated names and elements", `{properties: {a: {default: 1}}, patternProperties: {"^b": {default: 2}}, prefixItems: [{default: 3}], items: {default: 4}, anyOf: [{unevaluatedProperties: {x-type: credential}, unevaluatedItems: {x-type: credential}}]}`,
			`[[items default] [patternProperties ^b default] [prefixItems 0 default] [properties a default]]`},
		{"an element that contains describes", `{contains: {x-type: credential}, prefixItems: [{default: 1}], items: {default: 2}}`, `[[items default] [prefixItems 0 default]]`},
		{"marked inside the value", `{properties: {p: {additionalProperties: true, properties: {t: {x-type: credential}}, default: {t: {k: 1}, u: 1}, examples: [1, {t: 2}]}}}`, `[[properties p default t] [properties p examples 1 t]]`},
		{"inside a value, the mark under if", `{$defs: {s: {x-type: credential}}, properties: {a: {default: {b: {t: 1, u: 2}}, properties: {b: {if: {properties: {t: {$ref: "#/$defs/s"}}}}}}}}`, `[[properties a default b t]]`},
		{"inside a value, the mark under not", `{$defs: {s: {x-type: credential}}, properties: {a: {default: {b: {t: 1, u: 2}}, properties: {b: {not: {properties: {t: {$ref: "#/$defs/s"}}}}}}}}`, `[[properties a default b t]]`},
		{"inside a value, an element that contains describes", `{$defs: {s: {x-type: credential}}, properties: {l: {default: [1, {k: 1}], prefixItems: [{}], contains: {$ref: "#/$defs/s"}}, m: {default: {l: [1, 2]}, properties: {l: {contains: {anyOf: [{$ref: "#/$defs/s"}]}}}}}}`,
			`[[properties l default 0] [properties l default 1] [properties m default l 0] [properties m default l 1]]`},
		{"inside a value, unevaluated names and elements", `{$defs: {s: {x-type: credential}}, properties: {a: {default: {k: 1, l: [2, 3]}, properties: {l: {items: {}, unevaluatedItems: {$ref: "#/$defs/s"}}}, patternProperties: {"^k": {}}, unevaluatedProperties: {properties: {t: {x-type: credential}}}}, b: {default: {k: 1}, properties: {k: {}}, unevaluatedProperties: {$ref: "#/$defs/s"}}}}`,
			`[[properties a default l 0] [properties a default l 1] [properties b default k]]`},
		{"inside a value, elements by position", `{properties: {l: {default: [1, 2, 3, 4], prefixItems: [{x-type: credential}, {}, {}], items: {x-type: credential}, allOf: [{prefixItems: [{}], items: {}}, {prefixItems: [{}, {x-type: credential}], items: {}}]}}}`, `[[properties l default 0] [properties l default 1] [properties l default 3]]`},
		{"a name that a pattern matches is no further name", `{properties: {ab: {default: 1}}, allOf: [{patternProperties: {"^a": {}}, additionalProperties: {x-type: credential}}]}`, `[]`},
		{"a name that a pattern may match may be a further name", `{properties: {ab: {default: 1}}, allOf: [{patternProperties: {"(?=a)": {}}, additionalProperties: {x-type: credential}}]}`, `[[properties ab default]]`},
		{"names with a boolean schema", `{properties: {a: true}, patternProperties: {"^b": true}, additionalProperties: {x-type: credential}, default: {a: 1, b: 2, c: 3}, allOf: [{properties: {a: {default: 1}, c: {default: 2}}, patternProperties: {"^b": {default: 3}, "^x": {default: 4}}}]}`,
			`[[allOf 0 patternProperties ^x default] [allOf 0 properties c default] [default c]]`},
		{"inside a value, one that JSON cannot represent", `{properties: {p: {default: {m: .inf, n: {k: 1}}, additionalProperties: {additionalProperties: {x-type: credential}}}}}`, `[[properties p default n k]]`},
		{"in a list below a key that is not allowed", `{definitions: {l: [{default: {x-type: credential, const: 1}}]}}`, `[[definitions l 0 default const]]`},
		{"an empty name and the first element", `{properties: {"": {x-type: credential}}, prefixItems: [{}], examples: [{"": 1}, [2]]}`, `[[examples 0 ]]`},
		{"elements behind a boolean schema", `{prefixItems: [true, {x-type: credential}], allOf: [{prefixItems: [{default: 1}, {default: 2}]}], default: [3, 4]}`, `[[allOf 0 prefixItems 1 default] [default 1]]`},
		{"inside a value, names of several patterns", `{properties: {a: {default: {ab: 1, b: 2, c: 3, d: 4}, patternProperties: {"a": {}, "b$": {x-type: credential}, "(?=d)": {}}, additionalProperties: {x-type: credential}, properties: {c: {}}}}}`, `[[properties a default ab] [properties a default b] [properties a default d]]`},
		{"two patterns that match no common name", `{patternProperties: {"-timeout$": {default: 1}, "-token$": {x-type: credential}}}`, `[[patternProperties -timeout$ default]]`},
		{"in a cycle, the mark first", `{$defs: {a: {allOf: [{x-type: credential}, {$ref: "#/$defs/b"}]}, b: {$ref: "#/$defs/a", default: 1}}}`, `[[$defs b default]]`},
		{"in a cycle, the mark last", `{$defs: {a: {allOf: [{$ref: "#/$defs/b"}, {x-type: credential}]}, b: {$ref: "#/$defs/a", default: 1}}}`, `[[$defs b default]]`},
		{"the mark next to the value, in another branch", `{properties: {p: {default: 1, allOf: [{const: 2}, {enum: [3]}]}}, allOf: [{properties: {p: {x-type: credential}}}]}`, `[[properties p allOf 0 const] [properties p allOf 1 enum 0] [properties p default]]`},
		{"the value behind a reference next to the mark", `{$defs: {b: {default: 1}}, properties: {p: {x-type: credential, $ref: "#/$defs/b"}, q: {$ref: "#/$defs/b"}}}`, `[[$defs b default]]`},
		{"the mark and the value in two branches of anyOf", `{properties: {p: {anyOf: [{x-type: credential}, {const: 1}]}, q: {if: {const: 2}, allOf: [{x-type: credential}]}}}`, `[[properties p anyOf 1 const] [properties q if const]]`},
		{"below a mark", `{properties: {p: {x-type: credential, properties: {k: {default: 1}}, items: {allOf: [{const: 2}]}}}, patternProperties: {"^p$": {additionalProperties: {examples: [3]}}, "^q": {default: 4}}, additionalProperties: {default: 5}}`,
			`[[patternProperties ^p$ additionalProperties examples 0] [properties p items allOf 0 const] [properties p properties k default]]`},
		{"inside a value of another branch", `{properties: {p: {properties: {t: {x-type: credential}}, allOf: [{default: {t: 1, u: 2}}]}}}`, `[[properties p allOf 0 default t]]`},
		{"a mark for other names", `{properties: {p: {default: 1}, "a.b": {default: 2}}, patternProperties: {"^x": {x-type: credential}}, additionalProperties: {x-type: credential}}`, `[]`},
		{"a mark for the further names of a branch", `{properties: {p: {default: 1}}, allOf: [{properties: {q: {}}, additionalProperties: {x-type: credential}}]}`, `[[properties p default]]`},
		{"elements", `{prefixItems: [{default: 1}, {default: 2}], items: {default: 3}, allOf: [{prefixItems: [{}], items: {x-type: credential}}]}`, `[[items default] [prefixItems 1 default]]`},
		{"items as a list", `{items: [{x-type: credential}, {}], default: [1, 2], allOf: [{items: {default: 3}}]}`, `[[allOf 0 items default] [default 0] [default 1]]`},
		{"properties as a list", `{properties: [{p: {x-type: credential, default: 1}}]}`, `[[properties 0 p default]]`},
		{"prefixItems and allOf as a map", `{prefixItems: {x-type: credential}, default: [1], allOf: {properties: {t: {x-type: credential}}}, examples: [{t: 1}]}`, `[[default 0] [examples 0 t]]`},
		{"a map or a list where none is allowed", `{properties: {a: [{x-type: credential, default: 1}], b: {type: {x-type: credential, default: 1}}, c: {title: [{x-type: credential, default: 1}]}}, allOf: [[{x-type: credential, default: 1}]], $defs: {d: [{x-type: credential, default: 1}]}, dependentSchemas: {e: [{x-type: credential, default: 1}]}, dependentRequired: {f: {x-type: credential, default: 1}}}`,
			`[[$defs d 0 default] [allOf 0 0 default] [dependentRequired f default] [dependentSchemas e 0 default] [properties a 0 default] [properties b type default] [properties c title 0 default]]`},
		{"a list where a subschema is meant", `{properties: {a: {then: [{x-type: credential}], default: 1}, b: [{x-type: credential}, {default: 2}]}, default: {b: 3}}`, `[[default b] [properties a default] [properties b 1 default]]`},
		{"a list where a subschema is meant and nothing refers to", `{$defs: {s: [{x-type: credential}, {default: 1}]}, definitions: {l: [{x-type: credential}, {default: 2}]}}`, `[[$defs s 1 default]]`},
		{"a list next to a subschema", `{properties: {p: [{x-type: credential}]}, allOf: [{properties: {p: {default: 1}}}]}`, `[[allOf 0 properties p default]]`},
		{"behind a reference to a list", `{$defs: {s: [{x-type: credential}]}, properties: {b: {$ref: "#/$defs/s", default: 1}}}`, `[[properties b default]]`},
		{"behind a reference to its own items", `{properties: {login: {anyOf: [{$ref: "#/$defs/creds"}], items: {properties: {token: {$ref: "#/$defs/fixed"}}}}, mode: {$ref: "#/$defs/fixed"}}, $defs: {creds: {$ref: "#/$defs/creds/items", items: {properties: {token: {x-type: credential}}}}, fixed: {const: 1}}}`, `[[$defs fixed const]]`},
		{"behind a reference to its own property", `{$defs: {x: {$ref: "#/$defs/x/properties/p", properties: {p: {properties: {t: {x-type: credential}}}}}}, properties: {y: {$ref: "#/$defs/x", default: {p: {t: 1}}}}}`, `[[properties y default p t]]`},
		{"enum and examples that are no list", `{x-type: credential, enum: 1, examples: {k: 2}}`, `[[enum] [examples]]`},
		{"behind a detour", `{properties: {p: {default: 1}}, additionalProperties: {allOf: [{x-type: credential, default: {a: {b: 1}}}]}}`, `[[additionalProperties allOf 0 default]]`},
		{"below a key that is not allowed", `{definitions: {k: {x-type: credential, default: {s: 1}}}}`, `[[definitions k default]]`},
	} {
		schema, _ := configNode(t, c.schema).Plain()
		values := CredentialValues(schema)
		slices.SortFunc(values, slices.Compare)
		if got := fmt.Sprint(values); got != c.want {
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

// TestCheckConfigWithRequired covers a plan's rateLimit (spec 001, Plans
// and contracts): required and dependentRequired are kept, a missing
// property points to the field that makes it required, and a failed anyOf
// is still one finding at the value.
// TestSameFindingEveryTime checks that a value which breaks several
// restrictions gets the same finding in every run, although the library
// visits patternProperties and dependentSchemas in random order.
func TestSameFindingEveryTime(t *testing.T) {
	for _, c := range []struct{ schema, config, want string }{
		{`{patternProperties: {"^net": {x-type: cidr}, "wait$": {x-type: duration}}}`, `{net-wait: x}`, "must be an IPv4 or IPv6 network"},
		{`{dependentSchemas: {b: {properties: {p: {maxLength: 2}}}, a: {properties: {p: {x-type: cidr}}}}}`, `{a: 1, b: 1, p: long}`, "must be an IPv4 or IPv6 network"},
	} {
		cs, problems := compileConfig(t, c.schema)
		if cs == nil {
			t.Fatalf("%s: %q", c.schema, problems)
		}
		n := configNode(t, c.config)
		for range 50 {
			vs, err := cs.CheckConfig(n, n, "c", nil, ConfigCheck{Config: testCodeConfig, Credential: testCodeCredential})
			if err != nil {
				t.Fatal(err)
			}
			if len(vs) != 1 || !strings.Contains(vs[0].Finding.Message, c.want) {
				t.Fatalf("%s: %v, want one finding with %q", c.schema, vs, c.want)
			}
		}
	}
}

func TestCheckConfigWithRequired(t *testing.T) {
	const p = "POLICY_CONFIG c"
	const then = `{properties: {per: {enum: [1s, 1h]}, burst: {}}, if: %s, then: {required: [burst]}}`
	for _, c := range []struct {
		name, schema, config string
		want                 []string
	}{
		{"required", `{required: [requests]}`, `{per: 1s}`, []string{"1 " + p + ": requests is missing"}},
		{"required in a property", `{properties: {w: {required: [size]}}}`, `{w: {}}`, []string{"2 " + p + ".w: size is missing"}},
		{"dependentRequired at the requiring field", `{dependentRequired: {burst: [period]}}`, `{a: 1, burst: 5}`, []string{"15 " + p + ": period is required with burst"}},
		{"anyOf with required is one finding", `{anyOf: [{required: [requests]}, {required: [bytes]}]}`, `{per: 1s}`, []string{"1 " + p + ": matches none of the forms that the configSchema allows here"}},
		{"then with const and required", fmt.Sprintf(then, `{properties: {per: {const: 1h}}, required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with this per"}},
		{"then with enum", fmt.Sprintf(then, `{properties: {per: {enum: [1h]}}}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with this per"}},
		{"then with presence", fmt.Sprintf(then, `{required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"then with annotations", fmt.Sprintf(then, `{$comment: x, title: t, description: d, default: {}, deprecated: true, readOnly: true, writeOnly: false, examples: [{}], properties: {per: {title: t, description: d, default: 1s, deprecated: true, readOnly: true, writeOnly: false, examples: [1h], $comment: c, format: f, contentEncoding: base64, contentMediaType: text/plain, contentSchema: {}, const: 1h}}}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with this per"}},
		{"then with type in the if", fmt.Sprintf(then, `{type: object, properties: {per: {const: 1h}}, required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with this per"}},
		{"then with presence and an empty property schema", fmt.Sprintf(then, `{properties: {per: {}}, required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"then with presence and a true property schema", fmt.Sprintf(then, `{properties: {per: true}, required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"then with presence and empty properties", fmt.Sprintf(then, `{properties: {}, required: [per]}`), `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"then with a false property schema", fmt.Sprintf(then, `{properties: {per: false}}`), `{per: 1h}`, nil},
		{"required beside a root if", `{required: [requests], properties: {per: {}, requests: {}, burst: {}}, if: {required: [per]}, then: {required: [burst]}}`, `{per: 1s, burst: 1}`, []string{"1 " + p + ": requests is missing"}},
		{"required and then for the same property", `{required: [burst], properties: {per: {}, burst: {}}, if: {required: [per]}, then: {required: [burst]}}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"required and dependentRequired for the same property", `{required: [burst], dependentRequired: {per: [burst]}}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then and dependentRequired for the same property", `{dependentRequired: {per: [burst]}, if: {required: [per]}, then: {required: [burst]}}`, `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"two fields after another finding", `{properties: {requests: {type: integer}}, dependentRequired: {a: [burst]}, if: {required: [per]}, then: {required: [burst]}}`, `{requests: x, per: 1h, a: 1}`, []string{"1 " + p + ": burst is missing", "12 " + p + ".requests: must be an integer"}},
		{"then inside allOf", `{properties: {per: {}, burst: {}}, allOf: [{if: {required: [per]}, then: {required: [burst]}}]}`, `{per: 1h}`, []string{"7 " + p + ": burst is required with per"}},
		{"then before an allOf for the same property", `{properties: {per: {}, burst: {}}, if: {required: [per]}, then: {required: [burst]}, allOf: [{required: [burst]}]}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then before a $ref for the same property", `{$defs: {r: {required: [burst]}}, $ref: "#/$defs/r", properties: {per: {}, burst: {}}, if: {required: [per]}, then: {required: [burst]}}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"dependentRequired before an allOf for the same property", `{dependentRequired: {per: [burst]}, allOf: [{required: [burst]}]}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then and dependentRequired at different fields", `{dependentRequired: {a: [burst]}, if: {required: [per]}, then: {required: [burst]}}`, `{per: 1h, a: 1}`, []string{"1 " + p + ": burst is missing"}},
		{"properties named if and then", `{properties: {if: {required: [a]}, then: {required: [b]}}}`, `{then: {a: 1}}`, []string{"2 " + p + ".then: b is missing"}},
		{"a then below a property named then", `{properties: {then: {properties: {a: {}}, if: {required: [a]}, then: {required: [b]}}}}`, `{then: {a: 1}}`, []string{"12 " + p + ".then: b is required with a"}},
		{"then on the key of a map value", `{properties: {per: {}, burst: {}}, if: {required: [per]}, then: {required: [burst]}}`, `{per: {a: 1}}`, []string{"2 " + p + ": burst is required with per"}},
		{"then with the tested field absent", fmt.Sprintf(then, `{properties: {per: {const: 1h}}}`), `{a: 1}`, []string{"1 " + p + ": burst is missing"}},
		{"then with two tested fields", fmt.Sprintf(then, `{properties: {per: {const: 1h}, a: {const: 1}}}`), `{per: 1h, a: 1}`, []string{"1 " + p + ": burst is missing"}},
		{"then with another keyword in the if", fmt.Sprintf(then, `{properties: {per: {const: 1h}}, minProperties: 1}`), `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then with another keyword in the property", fmt.Sprintf(then, `{properties: {per: {const: 1h, type: string}}}`), `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then with an empty property schema", fmt.Sprintf(then, `{properties: {per: {}}}`), `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then with required of another field", fmt.Sprintf(then, `{properties: {per: {const: 1h}}, required: [a]}`), `{per: 1h, a: 1}`, []string{"1 " + p + ": burst is missing"}},
		{"then with two required fields", fmt.Sprintf(then, `{required: [per, a]}`), `{per: 1h, a: 1}`, []string{"1 " + p + ": burst is missing"}},
		{"else", `{properties: {per: {}}, if: {properties: {per: {const: 1s}}}, then: {}, else: {required: [burst]}}`, `{per: 1h}`, []string{"1 " + p + ": burst is missing"}},
		{"then below a property", `{properties: {w: {properties: {per: {}}, if: {required: [per]}, then: {required: [burst]}}}}`, `{w: {per: 1h}}`, []string{"11 " + p + ".w: burst is required with per"}},
		{"then below an escaped property name", `{properties: {"a/b~c%": {properties: {per: {}}, if: {required: [per]}, then: {required: [burst]}}}}`, `{"a/b~c%": {per: 1h}}`, []string{"18 " + p + ".a/b~c%: burst is required with per"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, problems := compileConfig(t, c.schema)
			if cs == nil {
				t.Fatalf("%s: %q", c.schema, problems)
			}
			n := configNode(t, c.config)
			vs, err := cs.CheckConfig(n, n, "c", nil, ConfigCheck{Config: testCodeConfig, Credential: testCodeCredential, Required: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := lines(vs); !slices.Equal(got, c.want) {
				t.Errorf("%s with %s\n got: %q\nwant: %q", c.schema, c.config, got, c.want)
			}
		})
	}
}

// TestCheckProperty covers CONTRACT_OVERRIDE (spec 001, Plans and
// contracts): a declared property is checked against its own schema, with
// required, and a credential property as in a config.
func TestCheckProperty(t *testing.T) {
	const o = "CONTRACT_OVERRIDE overrides."
	const literal = ": must be a reference { credential: <path> } to the secret store"
	schema := `{required: [requests], properties: {requests: {minimum: 1}, w: {required: [size], properties: {size: {type: integer}}}, w2: {type: object, additionalProperties: false, properties: {size: {type: integer}}}, "a/b~c%d": {type: integer}, key: {x-type: credential}, k2: {properties: {s: {x-type: credential}}}, any: {anyOf: [{type: integer}, {required: [x]}]}}, additionalProperties: false}`
	cs, problems := compileConfig(t, schema)
	if cs == nil {
		t.Fatalf("%q", problems)
	}
	for _, c := range []struct {
		name, value string
		want        []string
	}{
		{"requests", `0`, []string{"1 " + o + "requests: must be at least 1"}},
		{"requests", `5`, nil},
		{"w", `{}`, []string{"1 " + o + "w: size is missing"}},
		{"w", `{size: x}`, []string{"8 " + o + "w.size: must be an integer"}},
		{"a/b~c%d", `x`, []string{"1 " + o + "a/b~c%d: must be an integer"}},
		{"key", `zx81q`, []string{"1 CREDENTIAL " + "overrides.key" + literal}},
		{"key", `{credential: x}`, nil},
		{"k2", `{s: zx81q, t: 1}`, []string{"5 CREDENTIAL overrides.k2.s" + literal}},
		{"any", `{y: 1}`, []string{"1 " + o + "any: matches none of the forms that the configSchema allows here"}},
		{"w2", `{size: 1, extra: .inf}`, nil}, // SCHEMA reports the value
	} {
		n := configNode(t, c.value)
		v, _ := n.Plain()
		marks := cs.Credentials(map[string]any{c.name: v})
		vs, err := cs.CheckProperty(c.name, n, n, "overrides."+c.name, nil, ConfigCheck{Config: testCodeOverride, Credential: testCodeCredentialOverride, Required: true}, marks)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := lines(vs); !slices.Equal(got, c.want) {
			t.Errorf("%s: %s\n got: %q\nwant: %q", c.name, c.value, got, c.want)
		}
	}
	for name, want := range map[string]bool{"requests": true, "a/b~c%d": true, "other": false, "": false} {
		if got := cs.Declared(name); got != want {
			t.Errorf("Declared(%q) = %v, want %v", name, got, want)
		}
	}
	for _, s := range []string{`true`, `false`, `{additionalProperties: {}}`, `{allOf: [{properties: {a: {}}}]}`} {
		cs, _ := compileConfig(t, s)
		if cs != nil && cs.Declared("a") {
			t.Errorf("%s declares a", s)
		}
	}
}

// TestPropertyNamesLocations checks where a propertyNames error is reported.
// The release of the library shares the location of such an error between
// siblings, which the copy in third_party/jsonschema changes, and Go visits
// properties in random order, so each case runs many times. A key below a
// credential property is dropped with the property and never named (spec
// 001, Messages and secrets), and a key in a map beside it is reported in
// that map.
func TestPropertyNamesLocations(t *testing.T) {
	const p = "POLICY_CONFIG c"
	const lit = "POLICY_CREDENTIAL_LITERAL c"
	const ref = ": must be a reference { credential: <path> } to the secret store"
	short := `{propertyNames: {maxLength: 2}}`
	// The then applies the schema of the other keys to n as well, but only
	// while m holds the key.
	nested := `{properties: {n: {}}, additionalProperties: ` + short + `, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {properties: {n: {$ref: "#/additionalProperties"}}}}`
	nestedCredential := `{properties: {n: {}, p: {x-type: credential}}, additionalProperties: ` + short + `, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {properties: {n: {$ref: "#/additionalProperties"}}}}`
	for _, c := range []struct {
		name, schema, config string
		want                 []string
	}{
		{"below a credential through additionalProperties", `{properties: {requests: {}, per: {}, burst: {}}, additionalProperties: {x-type: credential, propertyNames: {maxLength: 3}}}`, `{requests: 1, per: 1s, burst: 2, key: {zx81q-secret: 1}}`, []string{"39 POLICY_CREDENTIAL_LITERAL c.key: must be a reference { credential: <path> } to the secret store"}},
		{"below a credential property with a space", `{properties: {requests: {}, per: {}, "api key": {x-type: credential, propertyNames: {maxLength: 3}}}}`, `{requests: 1, per: 1s, "api key": {zx81q-secret: 1}}`, []string{"35 POLICY_CREDENTIAL_LITERAL c.api key: must be a reference { credential: <path> } to the secret store"}},
		{"a property with a space", `{properties: {"a b": ` + short + `, c: ` + short + `, d: ` + short + `}}`, `{"a b": {abc: 1}, c: {x: 1}, d: {y: 1}}`, []string{"10 " + p + ".a b: key \"abc\" must have at most 2 characters"}},
		{"through additionalProperties", `{additionalProperties: ` + short + `}`, `{x: {abc: 1}, y: {c: 1}, z: {d: 1}}`, []string{"6 " + p + ".x: key \"abc\" must have at most 2 characters"}},
		{"two maps with the same key", `{additionalProperties: ` + short + `}`, `{x: {abc: 1}, y: {abc: 1}}`, []string{"19 " + p + ".y: key \"abc\" must have at most 2 characters", "6 " + p + ".x: key \"abc\" must have at most 2 characters"}},
		{"through items", `{properties: {l: {items: ` + short + `}}}`, `{l: [{a: 1}, {abc: 1}]}`, []string{"15 " + p + ".l[1]: key \"abc\" must have at most 2 characters"}},
		{"the same key below a credential and beside it", `{properties: {plain: {type: object}}, additionalProperties: {x-type: credential, propertyNames: {maxLength: 3}}}`, `{plain: {abcd: 1}, secret: {abcd: 1}}`, []string{"28 POLICY_CREDENTIAL_LITERAL c.secret: must be a reference { credential: <path> } to the secret store"}},
		{"the same key in a map the schema path rules out", `{properties: {z: ` + short + `, b: {type: object}}}`, `{z: {abc: 1}, b: {abc: 1}}`, []string{"6 " + p + ".z: key \"abc\" must have at most 2 characters"}},
		{"additionalProperties below a property beside a credential", `{properties: {a: {additionalProperties: ` + short + `}, key: {x-type: credential}}}`, `{a: {x: {abc: 1}}, key: {credential: s}}`, []string{"10 " + p + ".a.x: key \"abc\" must have at most 2 characters"}},
		{"a key below a credential and in a map without propertyNames", `{properties: {a: {additionalProperties: {x-type: credential, propertyNames: {maxLength: 3}}}, z: {type: object}}}`, `{a: {s: {abcd: 1}}, z: {a: {abcd: 1}}}`, []string{"9 " + lit + ".a.s" + ref}},
		{"patternProperties below a property beside a credential", `{properties: {a: {patternProperties: {"^x": ` + short + `}}, key: {x-type: credential}}}`, `{a: {x1: {abc: 1}}, key: {credential: s}}`, []string{"11 " + p + ".a.x1: key \"abc\" must have at most 2 characters"}},
		{"a key below a credential pattern and in a map without propertyNames", `{properties: {a: {patternProperties: {"^s": {x-type: credential, propertyNames: {maxLength: 3}}}}, z: {type: object}}}`, `{a: {s1: {abcd: 1}}, z: {a: {abcd: 1}}}`, []string{"10 " + lit + ".a.s1" + ref}},
		{"prefixItems beside a credential item", `{properties: {l: {prefixItems: [{x-type: credential}, ` + short + `]}}}`, `{l: [{abc: 1}, {abc: 1}]}`, []string{"17 " + p + ".l[1]: key \"abc\" must have at most 2 characters", "6 " + lit + ".l[0]" + ref}},
		{"propertyNames of the root beside a credential", `{propertyNames: {maxLength: 5}, properties: {key: {x-type: credential}}}`, `{abcdefg: 1, key: {credential: x}}`, []string{"2 " + p + ": key \"abcdefg\" must have at most 5 characters"}},
		{"a nested parent beside a credential", `{required: [b], properties: {a: {required: [z], properties: {k: {x-type: credential}}, additionalProperties: ` + short + `}}}`, `{a: {p: {abc: 1}, k: {credential: x}}}`, []string{"1 " + p + ": b is missing", "10 " + p + ".a.p: key \"abc\" must have at most 2 characters", "2 " + p + ".a: z is missing"}},
		{"additionalProperties beside a credential with the same key", `{properties: {key: {x-type: credential}}, additionalProperties: {propertyNames: {maxLength: 3}}}`, `{key: {abcd: 1}, other: {abcd: 1}}`, []string{"26 " + p + ".other: key \"abcd\" must have at most 3 characters", "7 " + lit + ".key" + ref}},
		{"two patterns, one a credential", `{patternProperties: {"^s": {x-type: credential, propertyNames: {maxLength: 3}}, "^p": {propertyNames: {maxLength: 3}}}}`, `{p1: {abcd: 1}, s1: {abcd: 1}}`, []string{"21 " + lit + ".s1" + ref, "7 " + p + ".p1: key \"abcd\" must have at most 3 characters"}},
		{"a pattern for every key beside a credential pattern", `{patternProperties: {".": {propertyNames: {maxLength: 3}}, "^s": {x-type: credential}}}`, `{p1: {abcd: 1}, s1: {abcd: 1}}`, []string{"21 " + lit + ".s1" + ref, "7 " + p + ".p1: key \"abcd\" must have at most 3 characters"}},
		{"a map with two errors beside one with one", `{additionalProperties: ` + short + `}`, `{x: {abc: 1, abd: 1}, y: {abc: 1}}`, []string{"14 " + p + ".x: key \"abd\" must have at most 2 characters", "27 " + p + ".y: key \"abc\" must have at most 2 characters", "6 " + p + ".x: key \"abc\" must have at most 2 characters"}},
		{"a pattern that does not match the first map", `{patternProperties: {"^z": ` + short + `}}`, `{a: {abc: 1}, z: {abc: 1}}`, []string{"19 " + p + ".z: key \"abc\" must have at most 2 characters"}},
		{"additionalProperties beside a declared property", `{properties: {limits: {type: object}}, additionalProperties: {type: object, propertyNames: {maxLength: 2}}}`, `{limits: {abc: 1}, tags: {abc: 1}}`, []string{"27 " + p + ".tags: key \"abc\" must have at most 2 characters"}},
		{"a pattern that matches a credential property", `{properties: {mcred: {x-type: credential}}, patternProperties: {"^m": {propertyNames: {maxLength: 3}}}}`, `{mcred: {longkey: 1}, mother: {longkey: 1}}`, []string{"32 " + p + ".mother: key \"longkey\" must have at most 3 characters", "9 " + lit + ".mcred" + ref}},
		{"the key credential below a credential and beside it", `{properties: {token: {x-type: credential}}, additionalProperties: {type: object, propertyNames: {pattern: "^x-"}}}`, `{token: {credential: kv/rate}, headers: {credential: 1}}`, []string{"42 " + p + ".headers: key \"credential\" does not have the required form"}},
		{"two schemas for the same key", `{properties: {a: ` + short + `}, additionalProperties: {propertyNames: {pattern: "^x"}}}`, `{a: {abc: 1}, b: {abc: 1}}`, []string{"19 " + p + ".b: key \"abc\" does not have the required form", "6 " + p + ".a: key \"abc\" must have at most 2 characters"}},
		{"two errors in one map, one in another", `{propertyNames: true, additionalProperties: {propertyNames: false}}`, `{a: {xy: 1, z: 1}, b: {xy: 1}}`, []string{"13 " + p + ".a: key \"z\" does not match the schema", "24 " + p + ".b: key \"xy\" does not match the schema", "6 " + p + ".a: key \"xy\" does not match the schema"}},
		{"a then that applies to one of two maps", `{additionalProperties: {if: {required: [x]}, then: ` + short + `}}`, `{a: {abc: 1}, h: {x: 1, abc: 1}}`, []string{"25 " + p + ".h: key \"abc\" must have at most 2 characters"}},
		{"the same schema at two depths", `{$defs: {n: {propertyNames: {maxLength: 2}, additionalProperties: {$ref: "#/$defs/n"}}}, $ref: "#/$defs/n"}`, `{abc: {abc: {}}}`, []string{"2 " + p + ": key \"abc\" must have at most 2 characters", "8 " + p + ".abc: key \"abc\" must have at most 2 characters"}},
		{"a then that applies the other keys' schema to a property", nested, `{m: {abc: 1}, o: {abc: 1}, n: {abc: 1}}`, []string{"19 " + p + ".o: key \"abc\" must have at most 2 characters", "32 " + p + ".n: key \"abc\" must have at most 2 characters", "6 " + p + ".m: key \"abc\" must have at most 2 characters"}},
		{"a then that applies the other keys' schema to a property, another order", nested, `{a: {abc: 1}, m: {abc: 1}, n: {abc: 1}}`, []string{"19 " + p + ".m: key \"abc\" must have at most 2 characters", "32 " + p + ".n: key \"abc\" must have at most 2 characters", "6 " + p + ".a: key \"abc\" must have at most 2 characters"}},
		{"a map named like the key beside a credential", `{properties: {key: {x-type: credential}}, additionalProperties: {propertyNames: {maxLength: 3}}}`, `{abcd: {abcd: 1}, key: {abcd: 1}, other: {abcd: 1}}`, []string{"24 " + lit + ".key" + ref, "43 " + p + ".other: key \"abcd\" must have at most 3 characters", "9 " + p + ".abcd: key \"abcd\" must have at most 3 characters"}},
		{"a map named like the key below credentials", `{properties: {plain: {type: object}}, additionalProperties: {x-type: credential, propertyNames: {maxLength: 3}}}`, `{abcd: {abcd: 1}, plain: {abcd: 1}, secret: {abcd: 1}}`, []string{"45 " + lit + ".secret" + ref, "8 " + lit + ".abcd" + ref}},
		{"a map named like the key beside a declared property", `{properties: {b: {type: object}}, additionalProperties: ` + short + `}`, `{abc: {abc: 1}, b: {abc: 1}, x: {abc: 1}}`, []string{"34 " + p + ".x: key \"abc\" must have at most 2 characters", "8 " + p + ".abc: key \"abc\" must have at most 2 characters"}},
		{"a then that tests the key in another map", `{properties: {auth: {x-type: credential}, headers: {type: object}, mode: {type: object}}, if: {properties: {mode: {required: [X_Strict]}}, required: [mode]}, then: {properties: {headers: {propertyNames: {pattern: "^[a-z-]+$"}}}}}`, `{auth: {X_Strict: 1}, headers: {X_Strict: 1}, mode: {X_Strict: true}}`, []string{"33 " + p + ".headers: key \"X_Strict\" does not have the required form", "8 " + lit + ".auth" + ref}},
		{"the same schema directly and in an anyOf, beside a credential", `{$defs: {A: {additionalProperties: ` + short + `}}, properties: {a: {x-type: credential}}, $ref: "#/$defs/A", anyOf: [{$ref: "#/$defs/A"}, {properties: {b: {type: string}}}]}`, `{a: {abc: 1}, b: {abc: 1}}`, []string{"1 " + p + ": matches none of the forms that the configSchema allows here", "19 " + p + ".b: key \"abc\" must have at most 2 characters", "5 " + lit + ".a" + ref}},
		{"a then and an else that test the key, beside a credential", `{$defs: {A: {additionalProperties: ` + short + `}}, properties: {x: {x-type: credential}}, allOf: [{if: {properties: {x: {required: [abc]}}, required: [x]}, then: {$ref: "#/$defs/A"}}, {if: {properties: {y: {required: [abc]}}, required: [y]}, else: {$ref: "#/$defs/A"}}]}`, `{x: {abc: 1}, y: {abc: 1}}`, []string{"19 " + p + ".y: key \"abc\" must have at most 2 characters", "5 " + lit + ".x" + ref}},
		{"a then and an else that test the key", `{$defs: {A: {additionalProperties: ` + short + `}}, allOf: [{if: {properties: {x: {required: [abc]}}, required: [x]}, then: {$ref: "#/$defs/A"}}, {if: {properties: {y: {required: [abc]}}, required: [y]}, else: {$ref: "#/$defs/A"}}]}`, `{x: {abc: 1}, y: {abc: 1}}`, []string{"19 " + p + ".y: key \"abc\" must have at most 2 characters", "6 " + p + ".x: key \"abc\" must have at most 2 characters"}},
		{"two keys of one schema, one below a credential", `{allOf: [{properties: {x: {x-type: credential}}}], additionalProperties: ` + short + `}`, `{x: {zx81q: 1}, y: {abd: 1}}`, []string{"21 " + p + ".y: key \"abd\" must have at most 2 characters", "5 " + lit + ".x" + ref}},
		{"the same schema in allOf and anyOf, beside a credential", `{$defs: {n: {additionalProperties: ` + short + `}}, allOf: [{$ref: "#/$defs/n"}], anyOf: [{$ref: "#/$defs/n"}, {required: [zz]}], properties: {x: {x-type: credential}}}`, `{x: {abc: 1}, y: {abc: 1}}`, []string{"1 " + p + ": matches none of the forms that the configSchema allows here", "19 " + p + ".y: key \"abc\" must have at most 2 characters", "5 " + lit + ".x" + ref}},
		{"the same schema in allOf and anyOf", `{$defs: {n: {additionalProperties: ` + short + `}}, allOf: [{$ref: "#/$defs/n"}], anyOf: [{$ref: "#/$defs/n"}, {required: [zz]}]}`, `{x: {abc: 1}, y: {abc: 1}}`, []string{"1 " + p + ": matches none of the forms that the configSchema allows here", "19 " + p + ".y: key \"abc\" must have at most 2 characters", "6 " + p + ".x: key \"abc\" must have at most 2 characters"}},
		{"a credential map before a map with the error", nestedCredential, `{m: {abc: 1}, n: {abc: 1}, p: {abc: 1}, z: {abc: 1}}`, []string{"19 " + p + ".n: key \"abc\" must have at most 2 characters", "31 " + lit + ".p" + ref, "45 " + p + ".z: key \"abc\" must have at most 2 characters", "6 " + p + ".m: key \"abc\" must have at most 2 characters"}},
		{"a then that applies a schema to a property, beside a credential", nestedCredential, `{m: {abc: 1}, n: {abc: 1}, o: {abc: 1}, p: {abc: 1}}`, []string{"19 " + p + ".n: key \"abc\" must have at most 2 characters", "32 " + p + ".o: key \"abc\" must have at most 2 characters", "44 " + lit + ".p" + ref, "6 " + p + ".m: key \"abc\" must have at most 2 characters"}},
		{"a then with patternProperties beside a credential", `{properties: {p: {x-type: credential}}, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {patternProperties: {"^[mz]": ` + short + `}}}`, `{m: {abc: 1}, p: {abc: 1}, z: {abc: 1}}`, []string{"18 " + lit + ".p" + ref, "32 " + p + ".z: key \"abc\" must have at most 2 characters", "6 " + p + ".m: key \"abc\" must have at most 2 characters"}},
		{"a deeper map below a credential", `{properties: {n: {}, a: {properties: {b: {x-type: credential}}}}, additionalProperties: ` + short + `, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {properties: {n: {$ref: "#/additionalProperties"}}}}`, `{a: {b: {abc: 1}}, m: {abc: 1}, o: {abc: 1}, n: {abc: 1}}`, []string{"24 " + p + ".m: key \"abc\" must have at most 2 characters", "37 " + p + ".o: key \"abc\" must have at most 2 characters", "50 " + p + ".n: key \"abc\" must have at most 2 characters", "9 " + lit + ".a.b" + ref}},
		{"an empty credential map", `{properties: {n: {}, a: {x-type: credential}}, additionalProperties: ` + short + `, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {properties: {n: {$ref: "#/additionalProperties"}}}}`, `{a: {}, m: {abc: 1}, o: {abc: 1}, n: {abc: 1}}`, []string{"13 " + p + ".m: key \"abc\" must have at most 2 characters", "26 " + p + ".o: key \"abc\" must have at most 2 characters", "39 " + p + ".n: key \"abc\" must have at most 2 characters", "5 " + lit + ".a" + ref}},
		{"another key of the same schema", `{properties: {a: {$ref: "#/additionalProperties"}, b: {x-type: credential}}, additionalProperties: ` + short + `}`, `{a: {abc: 1}, b: {abc: 1}, c: {abc: 1}, d: {abd: 1}}`, []string{"18 " + lit + ".b" + ref, "32 " + p + ".c: key \"abc\" must have at most 2 characters", "45 " + p + ".d: key \"abd\" must have at most 2 characters", "6 " + p + ".a: key \"abc\" must have at most 2 characters"}},
		{"the key in a map below a map that holds it", `{additionalProperties: {properties: {k: {x-type: credential}}, additionalProperties: ` + short + `}}`, `{x: {k: {credential: s}, abc: {abc: 1}}}`, []string{"32 " + p + ".x.abc: key \"abc\" must have at most 2 characters"}},
		{"an error whose map comes later, in an anyOf", `{allOf: [{properties: {a: {x-type: credential}}}], properties: {z: {anyOf: [{$ref: "#/additionalProperties"}, {required: [q]}]}}, additionalProperties: ` + short + `}`, `{a: {abc: 1}, z: {abc: 1}}`, []string{"18 " + p + ".z: matches none of the forms that the configSchema allows here", "5 " + lit + ".a" + ref}},
		{"the same schema three times", `{$defs: {n: {additionalProperties: ` + short + `}}, allOf: [{$ref: "#/$defs/n"}, {$ref: "#/$defs/n"}], properties: {n: {}}, if: {properties: {m: {required: [abc]}}, required: [m]}, then: {properties: {n: {$ref: "#/$defs/n/additionalProperties"}}}}`, `{m: {abc: 1}, n: {abc: 1}}`, []string{"19 " + p + ".n: key \"abc\" must have at most 2 characters", "19 " + p + ".n: key \"abc\" must have at most 2 characters", "19 " + p + ".n: key \"abc\" must have at most 2 characters", "6 " + p + ".m: key \"abc\" must have at most 2 characters", "6 " + p + ".m: key \"abc\" must have at most 2 characters"}},
		{"an anyOf branch that fails only at the keys of a credential", `{properties: {a: {x-type: credential}, b: {}}, anyOf: [{properties: {a: ` + short + `}}, {properties: {b: {type: string}}}]}`, `{a: {credential: kv/x}, b: 5}`, nil},
		{"the key of a credential property itself", `{propertyNames: {maxLength: 3}, properties: {abcd: {x-type: credential}}}`, `{abcd: {credential: kv/x}}`, []string{"2 " + p + ": key \"abcd\" must have at most 3 characters"}},
		{"the key of a credential property itself, in an anyOf", `{properties: {abcd: {x-type: credential}, b: {}}, anyOf: [{propertyNames: {maxLength: 3}}, {properties: {b: {type: string}}}]}`, `{abcd: {credential: kv/x}, b: 5}`, []string{"1 " + p + ": matches none of the forms that the configSchema allows here"}},
		{"the key of a credential property beside a literal", `{propertyNames: {maxLength: 3}, properties: {abcd: {x-type: credential}}}`, `{abcd: zx81q}`, []string{"2 " + p + ": key \"abcd\" must have at most 3 characters", "8 " + lit + ".abcd" + ref}},
		{"two equal items with a key error each", `{properties: {l: {type: array, uniqueItems: true, items: ` + short + `}}}`, `{l: [{abc: 1}, {abc: 1}]}`, []string{"17 " + p + ".l[1]: key \"abc\" must have at most 2 characters", "7 " + p + ".l[0]: key \"abc\" must have at most 2 characters"}},
		{"a value of the wrong type", `{properties: {m: {allOf: [{type: array}], propertyNames: {maxLength: 2}}}}`, `{m: {abc: 1}}`, []string{"5 " + p + ".m: must be a list"}},
		{"below an unknown field", `{additionalProperties: false, allOf: [{properties: {x: ` + short + `}}]}`, `{x: {abc: 1}}`, []string{"2 " + p + ".x: unknown field"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, problems := compileConfig(t, c.schema)
			if cs == nil {
				t.Fatalf("%s: %q", c.schema, problems)
			}
			for range 50 {
				n := configNode(t, c.config)
				vs, err := cs.CheckConfig(n, n, "c", nil, ConfigCheck{Config: testCodeConfig, Credential: testCodeCredential, Required: true})
				if err != nil {
					t.Fatal(err)
				}
				got := lines(vs)
				if !slices.Equal(got, c.want) {
					t.Fatalf("%s with %s\n got: %q\nwant: %q", c.schema, c.config, got, c.want)
				}
			}
		})
	}
	// A declared key of a contract's overrides, below a credential.
	cs, problems := compileConfig(t, `{properties: {requests: {}, per: {}, keys: {type: object, properties: {n: {type: integer}, m: {type: integer}}, additionalProperties: {x-type: credential, propertyNames: {maxLength: 3}}}}}`)
	if cs == nil {
		t.Fatalf("%q", problems)
	}
	for range 50 {
		n := configNode(t, `{a: {zx81q-secret: 1}, n: 1, m: 2}`)
		v, _ := n.Plain()
		vs, err := cs.CheckProperty("keys", n, n, "overrides.keys", nil, ConfigCheck{Config: testCodeOverride, Credential: testCodeCredentialOverride, Required: true}, cs.Credentials(map[string]any{"keys": v}))
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"5 CREDENTIAL overrides.keys.a: must be a reference { credential: <path> } to the secret store"}
		if got := lines(vs); !slices.Equal(got, want) {
			t.Fatalf("overrides\n got: %q\nwant: %q", got, want)
		}
	}
}
