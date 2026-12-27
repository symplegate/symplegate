package schema

import (
	"fmt"
	"slices"
	"testing"
)

// TestFiles checks where a file mark applies to a config as draft 2020-12
// applies subschemas (spec 001, Files).
func TestFiles(t *testing.T) {
	const crs = `{properties: {rules: {anyOf: [{type: string, x-type: file, not: {pattern: "^builtin:"}}, {type: string, pattern: "^builtin:"}]}}}`
	for _, c := range []struct {
		name, schema, config string
		required             bool
		want                 string
	}{
		{"a property", `{properties: {f: {type: string, x-type: file}}}`, `{f: a.yaml}`, false, `[[f]]`},
		{"only a string", `{properties: {f: {x-type: file}}}`, `{f: [a.yaml]}`, false, `[]`},
		{"a path that breaks the schema is still one", `{properties: {f: {type: string, pattern: "\\.conf$", x-type: file}}}`, `{f: rules.txt}`, false, `[[f]]`},
		{"anyOf: the branch that matches", crs, `{rules: crs.yaml}`, false, `[[rules]]`},
		{"anyOf: no branch with a mark matches", crs, `{rules: "builtin:crs"}`, false, `[]`},
		{"oneOf: every branch that matches", `{properties: {f: {oneOf: [{x-type: file}, {type: integer}]}}}`, `{f: a.yaml}`, false, `[[f]]`},
		{"a branch that fails only on required matches", `{anyOf: [{properties: {f: {type: string, x-type: file}}, required: [owner]}, {properties: {f: {pattern: "^builtin:"}}}]}`, `{f: "builtin:x"}`, false, `[[f]]`},
		{"with required it does not", `{anyOf: [{properties: {f: {type: string, x-type: file}}, required: [owner]}, {properties: {f: {pattern: "^builtin:"}}}]}`, `{f: "builtin:x"}`, true, `[]`},
		{"a branch that fails only at a credential matches", `{anyOf: [{properties: {k: {x-type: credential, type: string}, f: {x-type: file}}}]}`, `{k: {credential: kv/x}, f: a.yaml}`, false, `[[f]]`},
		{"then as the if decides", `{if: {properties: {kind: {const: file}}}, then: {properties: {v: {x-type: file}}}, else: {properties: {w: {x-type: file}}}}`, `{kind: file, v: a.yaml, w: b.yaml}`, false, `[[v]]`},
		{"else as the if decides", `{if: {properties: {kind: {const: file}}}, then: {properties: {v: {x-type: file}}}, else: {properties: {w: {x-type: file}}}}`, `{kind: other, v: a.yaml, w: b.yaml}`, false, `[[w]]`},
		{"if decides with required", `{if: {required: [a]}, then: {properties: {v: {x-type: file}}}}`, `{v: a.yaml}`, false, `[]`},
		{"then without if applies nothing", `{then: {properties: {v: {x-type: file}}}}`, `{v: a.yaml}`, false, `[]`},
		{"dependentSchemas of a present key", `{dependentSchemas: {a: {properties: {v: {x-type: file}}}, b: {properties: {w: {x-type: file}}}}}`, `{a: 1, v: a.yaml, w: b.yaml}`, false, `[[v]]`},
		{"a branch that fails only on dependentRequired matches", `{anyOf: [{properties: {f: {type: string, x-type: file}}, dependentRequired: {f: [owner]}}, {properties: {f: {pattern: "^builtin:"}}}]}`, `{f: "builtin:x"}`, false, `[[f]]`},
		{"with required, dependentRequired counts", `{anyOf: [{properties: {f: {type: string, x-type: file}}, dependentRequired: {f: [owner]}}, {properties: {f: {pattern: "^builtin:"}}}]}`, `{f: "builtin:x"}`, true, `[]`},
		{"$dynamicRef", `{$defs: {f: {$dynamicAnchor: f, x-type: file}}, properties: {a: {$dynamicRef: "#f"}}}`, `{a: a.yaml}`, false, `[[a]]`},
		{"a mark below a mark of another branch", `{properties: {rules: {anyOf: [{type: string, x-type: file}, {type: object, properties: {path: {type: string, x-type: file}}}]}}}`, `{rules: {path: r.yaml}}`, false, `[[rules path]]`},
		{"$ref and allOf", `{$defs: {f: {x-type: file}}, allOf: [{properties: {a: {$ref: "#/$defs/f"}}}], properties: {b: {$ref: "#/$defs/f"}}}`, `{a: a.yaml, b: b.yaml}`, false, `[[a] [b]]`},
		{"patternProperties and additionalProperties", `{properties: {x: {}}, patternProperties: {"^p": {x-type: file}}, additionalProperties: {x-type: file}}`, `{x: x.yaml, p1: p.yaml, z: z.yaml}`, false, `[[p1] [z]]`},
		{"prefixItems and items", `{properties: {l: {prefixItems: [{}], items: {x-type: file}}}}`, `{l: [a.yaml, b.yaml, c.yaml]}`, false, `[[l 1] [l 2]]`},
		{"a key with a slash", `{properties: {"a/b": {properties: {"c~d": {anyOf: [{x-type: file}]}}}}}`, `{"a/b": {"c~d": a.yaml}}`, false, `[[a/b c~d]]`},
		{"a credential mark comes first", `{properties: {k: {allOf: [{x-type: credential}, {x-type: file}]}}}`, `{k: s3cr3t}`, false, `[]`},
		{"nothing below a credential", `{properties: {k: {x-type: credential, properties: {f: {x-type: file}}}}}`, `{k: {f: a.yaml}}`, false, `[]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, problems := compileConfig(t, c.schema)
			if cs == nil {
				t.Fatal(problems)
			}
			v, _ := configNode(t, c.config).Plain()
			got, err := cs.Files(v, c.required)
			if err != nil {
				t.Fatal(err)
			}
			if s := fmt.Sprint(got); s != c.want {
				t.Errorf("Files = %s, want %s", s, c.want)
			}
		})
	}
}

// TestFilesAtDefault checks a default as a value of the subschema that
// holds it.
func TestFilesAtDefault(t *testing.T) {
	cs, problems := compileConfig(t, `{properties: {p: {type: object, properties: {rules: {x-type: file}, k: {x-type: credential}}, default: {rules: a.yaml, k: {credential: kv/x}}}}}`)
	if cs == nil {
		t.Fatal(problems)
	}
	v, _ := configNode(t, `{rules: a.yaml, k: {credential: kv/x}}`).Plain()
	got, err := cs.FilesAt([]string{"properties", "p"}, v, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(got); s != `[[rules]]` {
		t.Errorf("FilesAt = %s", s)
	}
}

// TestFileMarks checks the marks that count for use: every branch, but
// nothing at or below a credential mark.
func TestFileMarks(t *testing.T) {
	for _, c := range []struct{ name, schema, config, want string }{
		{"every branch", `{properties: {rules: {anyOf: [{x-type: file, not: {pattern: "^builtin:"}}, {pattern: "^builtin:"}]}}}`, `{rules: "builtin:crs"}`, `[[rules]]`},
		{"both then and else", `{if: {required: [x]}, then: {properties: {v: {x-type: file}}}, else: {properties: {w: {x-type: file}}}}`, `{v: a, w: b}`, `[[v] [w]]`},
		{"every dependentSchemas", `{dependentSchemas: {a: {properties: {v: {x-type: file}}}}}`, `{v: a}`, `[[v]]`},
		{"not below a credential", `{properties: {k: {x-type: credential, properties: {f: {x-type: file}}}}}`, `{k: {f: a.yaml}}`, `[]`},
		{"a pattern that is not RE2 matches every key", `{patternProperties: {"^(?=k)": {x-type: file}}}`, `{key: a, other: b}`, `[[key] [other]]`},
		{"a mark below a mark of another branch", `{properties: {rules: {anyOf: [{type: string, x-type: file}, {type: object, properties: {path: {x-type: file}}}]}}}`, `{rules: {path: r.yaml}}`, `[[rules] [rules path]]`},
		{"an element that merging can move", `{properties: {l: {prefixItems: [{x-type: file}, {type: string}], items: {type: string}}, m: {prefixItems: [{type: string}], items: {x-type: file}}}}`, `{l: [a, b, c], m: [d, e]}`, `[[l 0] [l 1] [l 2] [m 0] [m 1]]`},
	} {
		schema, _ := configNode(t, c.schema).Plain()
		config, _ := configNode(t, c.config).Plain()
		if got := fmt.Sprint(FileMarks(schema, []string{}, config)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDefaultFiles(t *testing.T) {
	const schema = `{properties: {rules: {type: string, x-type: file, default: crs.yaml}, k: {x-type: credential, default: {credential: kv/x}}, o: {type: object, properties: {f: {x-type: file}}, default: {f: o.yaml}}, a: {anyOf: [{x-type: file, pattern: "\\.yaml$"}, {pattern: "^builtin:"}], default: "builtin:x"}}}`
	cs, problems := compileConfig(t, schema)
	if cs == nil {
		t.Fatal(problems)
	}
	got, err := cs.DefaultFiles()
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(got); s != `[[properties o default f] [properties rules default]]` {
		t.Errorf("DefaultFiles = %s", s)
	}
	broken, _ := configNode(t, `{properties: {a: [{x-type: file, default: a.yaml}], b: {items: [{x-type: file, default: b.yaml}], default: [c.yaml]}, c: {allOf: {x-type: file, default: d.yaml}}, d: [{x-type: credential}, {x-type: file, default: e.yaml}]}, definitions: {f: {x-type: file, default: f.yaml}}}`).Plain()
	marks := DefaultFileMarks(broken)
	slices.SortFunc(marks, slices.Compare)
	if s := fmt.Sprint(marks); s != `[[definitions f default] [properties a 0 default] [properties b default 0] [properties b items 0 default] [properties c allOf default]]` {
		t.Errorf("DefaultFileMarks of a schema that is not valid = %s", s)
	}
	raw, _ := configNode(t, schema).Plain()
	if s := fmt.Sprint(DefaultFileMarks(raw)); s != `[[properties a default] [properties o default f] [properties rules default]]` {
		t.Errorf("DefaultFileMarks = %s", s)
	}
}

// TestDefaultFileMarksElsewhere checks marks in another subschema than the
// default, which the merged config can bring to the same value.
func TestDefaultFileMarksElsewhere(t *testing.T) {
	for _, c := range []struct{ name, schema, want string }{
		{"in allOf", `{properties: {v: {type: string, default: a.yaml}, o: {default: {f: b.yaml, g: c.yaml}}}, allOf: [{properties: {v: {x-type: file}, o: {properties: {f: {x-type: file}}}}}]}`, `[[properties o default f] [properties v default]]`},
		{"in then", `{properties: {v: {default: a.yaml}}, if: {required: [v]}, then: {properties: {v: {x-type: file}}}}`, `[[properties v default]]`},
		{"in patternProperties", `{properties: {v: {default: a.yaml}, w: {default: b.yaml}}, patternProperties: {"^v": {x-type: file}}}`, `[[properties v default]]`},
		{"on the map above", `{default: {v: a.yaml}, allOf: [{properties: {v: {x-type: file}}}]}`, `[[default v]]`},
		{"in the items of a list", `{properties: {l: {default: [a.yaml, b.yaml]}}, allOf: [{properties: {l: {items: {x-type: file}}}}]}`, `[[properties l default 0] [properties l default 1]]`},
		{"a credential in another branch", `{properties: {v: {default: a.yaml}}, allOf: [{properties: {v: {x-type: file}}}, {properties: {v: {x-type: credential}}}]}`, `[]`},
		{"of another property", `{properties: {v: {default: a.yaml}}, allOf: [{properties: {w: {x-type: file}}}]}`, `[]`},
	} {
		schema, _ := configNode(t, c.schema).Plain()
		got := DefaultFileMarks(schema)
		slices.SortFunc(got, slices.Compare)
		if s := fmt.Sprint(got); s != c.want {
			t.Errorf("%s: got %s, want %s", c.name, s, c.want)
		}
	}
}
