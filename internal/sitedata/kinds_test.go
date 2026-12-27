package sitedata

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/schema"
)

const kindsDir = "../../site/data/kinds"

// TestSiteDataKinds compares site/data/kinds with the data of the kind
// schemas; GWR_UPDATE_GOLDEN=1 writes it, as make site-data does. It fails
// for every field without a description, also after writing, because the
// resource pages show the descriptions.
func TestSiteDataKinds(t *testing.T) {
	files, err := schema.Files()
	if err != nil {
		t.Fatal(err)
	}
	data, missing, err := Kinds(files)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GWR_UPDATE_GOLDEN") == "1" {
		if err := Write(kindsDir, data); err != nil {
			t.Fatal(err)
		}
	} else {
		diffs, err := Check(kindsDir, data)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range diffs {
			t.Errorf("site/data/kinds/%s; run make site-data", d)
		}
	}
	if len(missing) > 0 {
		var b strings.Builder
		for _, m := range missing {
			b.WriteString("\n  " + m.Kind + ": " + m.Path + " (" + m.Schema + ")")
		}
		t.Errorf("fields without a description: %d%s", len(missing), b.String())
	}
}

// fields walks the kind in the file name among files and returns one line
// per field, level by level in the order of the walk:
//
//	<path> <name>: <type> -> <level> | <type> [required] [default=<json>]
func fields(t *testing.T, files map[string]string, name string) string {
	t.Helper()
	k, _ := walk(t, files, name)
	var b strings.Builder
	for _, lv := range k.Levels {
		for _, f := range lv.Fields {
			var types []string
			for _, a := range f.Type {
				s := a.Text
				if a.Level != nil {
					s += " -> " + *a.Level
				}
				types = append(types, s)
			}
			fmt.Fprintf(&b, "%s %s: %s", lv.Path, f.Name, strings.Join(types, " | "))
			if f.Required {
				b.WriteString(" required")
			}
			if f.Default != "" {
				b.WriteString(" default=" + f.Default)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func walk(t *testing.T, files map[string]string, name string) (*kind, []Missing) {
	t.Helper()
	docs := map[string]any{}
	for n, data := range files {
		v, err := decodeJSON([]byte(data))
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		docs[n] = v
	}
	k, missing, err := walkKind(docs, name)
	if err != nil {
		t.Fatal(err)
	}
	return k, missing
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	want = strings.TrimLeft(want, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestKindsRefIntoOtherFile(t *testing.T) {
	files := map[string]string{
		"a.json": `{"properties": {"spec": {"$ref": "b.json#/$defs/spec"}}}`,
		"b.json": `{"$defs": {"spec": {"type": "object", "properties": {"host": {"type": "string"}}}}}`,
	}
	expect(t, fields(t, files, "a.json"), `
 spec: object -> spec
spec host: string
`)
}

func TestKindsRefWithEscapedPointer(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {"x": {"$ref": "#/$defs/a~1b/properties/c%20d"}},
			"$defs": {"a/b": {"properties": {"c d": {"type": "integer"}}}}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 x: integer
`)
}

func TestKindsSharedDefinition(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"first": {"$ref": "#/$defs/entry"},
				"list": {"type": "array", "items": {"$ref": "#/$defs/entry"}},
				"again": {"description": "the same", "$ref": "#/$defs/entry"}
			},
			"$defs": {"entry": {"type": "object", "properties": {"id": {"type": "string"}}}}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 first: object -> first
 list: list of object -> first
 again: object -> first
first id: string
`)
}

func TestKindsSharedDefinitionIsDescribedWhereTheReaderMeetsItFirst(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"outer": {"type": "object", "properties": {"inner": {"$ref": "#/$defs/x"}}},
				"later": {"$ref": "#/$defs/x"}
			},
			"$defs": {"x": {"properties": {"v": {"type": "string"}}}}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 outer: object -> outer
 later: object -> outer.inner
outer inner: object -> outer.inner
outer.inner v: string
`)
}

func TestKindsMapsAndLists(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"apis": {"type": "object", "additionalProperties": {"type": "object", "properties": {
					"routes": {"type": "array", "items": {"type": "object", "properties": {"path": {"type": "string"}}}}
				}}},
				"labels": {"type": "object", "additionalProperties": {"type": "string"}},
				"names": {"type": "array", "items": {"type": "string"}},
				"matrix": {"type": "array", "items": {"type": "array", "items": {"type": "integer"}}},
				"byPattern": {"type": "object", "patternProperties": {"^x-": {"type": "boolean"}}},
				"tuple": {"type": "array", "prefixItems": [{"type": "string"}, {"type": "integer"}]},
				"free": {"type": "object"},
				"anyList": {"type": "array"}
			}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 apis: map of object -> apis.<name>
 labels: map of string
 names: list of string
 matrix: list of list of integer
 byPattern: map of boolean
 tuple: list of string or integer
 free: object
 anyList: list
apis.<name> routes: list of object -> apis.<name>.routes[]
apis.<name>.routes[] path: string
`)
}

func TestKindsTypes(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"required": ["kind", "phase"],
			"properties": {
				"kind": {"const": "Group"},
				"mode": {"enum": ["skip", "replace", 3, null]},
				"phase": {"type": ["string", "object"], "properties": {"request": {"type": "string"}}},
				"size": {"type": ["string", "number"]},
				"count": {"allOf": [{"type": "number"}, {"type": ["integer", "string"]}]},
				"timeout": {"type": "string", "default": "5s"},
				"limits": {"type": "object", "default": {"b": 1, "a": [true, "<&>"]}},
				"anything": {},
				"directions": {"type": "array", "items": {"enum": ["request", "response"]}}
			}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 kind: "Group" required
 mode: "skip" | "replace" | 3 | null
 phase: string | object -> phase required
 size: string | number
 count: integer
 timeout: string default="5s"
 limits: object default={"b": 1, "a": [true, "<&>"]}
 anything: any
 directions: list of "request" or "response"
phase request: string
`)
}

func TestKindsAllOfMergesFieldsAndRequired(t *testing.T) {
	files := map[string]string{
		"group.json": `{
			"properties": {"spec": {"allOf": [{"$ref": "#/$defs/spec"}, {"$ref": "#/$defs/required"}]}},
			"$defs": {
				"spec": {"type": "object", "properties": {
					"owner": {"type": "string"},
					"apis": {"type": "object", "additionalProperties": {"type": "object", "properties": {
						"host": {"type": "string"}, "docs": {"type": "string"}
					}}}
				}},
				"required": {"properties": {"apis": {"additionalProperties": {"required": ["host"]}}}}
			}
		}`,
		"override.json": `{
			"properties": {"spec": {
				"allOf": [{"$ref": "group.json#/$defs/spec"}],
				"properties": {"owner": false}
			}}
		}`,
	}
	expect(t, fields(t, files, "group.json"), `
 spec: object -> spec
spec owner: string
spec apis: map of object -> spec.apis.<name>
spec.apis.<name> host: string required
spec.apis.<name> docs: string
`)
	expect(t, fields(t, files, "override.json"), `
 spec: object -> spec
spec apis: map of object -> spec.apis.<name>
spec.apis.<name> host: string
spec.apis.<name> docs: string
`)
}

func TestKindsConditionsAreNotFollowed(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {"store": {"type": "object",
				"properties": {"type": {"enum": ["vault", "file"]}, "address": {"type": "string"}},
				"if": {"properties": {"type": {"const": "file"}}},
				"then": {"required": ["address"], "properties": {"address": false, "hidden": {"type": "string"}}},
				"anyOf": [{"properties": {"other": {"type": "string"}}}],
				"dependentSchemas": {"type": {"properties": {"more": {"type": "string"}}}}
			}}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 store: object -> store
store type: "vault" | "file"
store address: string
`)
}

func TestKindsCycle(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"tree": {"$ref": "#/$defs/node"},
				"nested": {"$ref": "#/$defs/notNull"},
				"loop": {"$ref": "#/$defs/loop"}
			},
			"$defs": {
				"node": {"type": "object", "properties": {
					"name": {"type": "string"},
					"children": {"type": "array", "items": {"$ref": "#/$defs/node"}}
				}},
				"notNull": {"type": ["array", "object"], "items": {"$ref": "#/$defs/notNull"}, "additionalProperties": {"$ref": "#/$defs/notNull"}},
				"loop": {"$ref": "#/$defs/loop"}
			}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 tree: object -> tree
 nested: list | map
 loop: any
tree name: string
tree children: list of object -> tree
`)
}

func TestKindsReachTheRootAgain(t *testing.T) {
	files := map[string]string{
		"a.json": `{"type": "object", "properties": {"self": {"$ref": "#"}}}`,
	}
	k, _ := walk(t, files, "a.json")
	if len(k.Levels) != 1 || *k.Levels[0].Fields[0].Type[0].Level != "" {
		t.Errorf("self should name the top level, got %s", fields(t, files, "a.json"))
	}
}

func TestKindsKeepTheOrderOfTheFile(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"zeta": {"type": "object", "properties": {"b": {"type": "string"}, "a": {"type": "string"}}},
				"alpha": {"type": "object", "properties": {"y": {"type": "object", "properties": {"z": {"type": "string"}}}}},
				"mid": {"type": "string"}
			}
		}`,
	}
	expect(t, fields(t, files, "a.json"), `
 zeta: object -> zeta
 alpha: object -> alpha
 mid: string
zeta b: string
zeta a: string
alpha y: object -> alpha.y
alpha.y z: string
`)
}

func TestKindsMissingDescriptions(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"title": "A",
			"description": "An A.",
			"properties": {
				"apiVersion": {"const": "example.org/v1", "description": "The version."},
				"date": {"$ref": "b.json#/$defs/date"},
				"spec": {"description": "The spec.", "$ref": "b.json#/$defs/spec"},
				"blank": {"description": "  "}
			}
		}`,
		"b.json": `{
			"title": "B",
			"properties": {"spec": {"$ref": "#/$defs/spec"}},
			"$defs": {
				"date": {"description": "A date.", "type": "string"},
				"spec": {"properties": {"x": {"type": "string"}, "y": {"description": "Why.", "type": "string"}}}
			}
		}`,
	}
	k, missing := walk(t, files, "a.json")
	if k.Kind != "A" || k.APIVersion != "example.org/v1" || k.Description != "An A." {
		t.Errorf("got kind %q, apiVersion %q, description %q", k.Kind, k.APIVersion, k.Description)
	}
	got := fmt.Sprint(missing)
	want := "[{a.json#/properties/date a.json date} {a.json#/properties/blank a.json blank} {b.json#/$defs/spec/properties/x a.json spec.x}]"
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}

	data := map[string][]byte{}
	for n, s := range files {
		data[n] = []byte(s)
	}
	out, missing, err := Kinds(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out["a.yaml"] == nil || out["b.yaml"] == nil {
		t.Errorf("got files %v", out)
	}
	// b.json's x is met by both kinds and reported once, for the first.
	got = fmt.Sprint(missing)
	want = "[{a.json#/properties/blank a.json blank} {a.json#/properties/date a.json date} {b.json#/$defs/spec/properties/x a.json spec.x} {b.json#/properties/spec b.json spec}]"
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestKindsOutput(t *testing.T) {
	files := map[string][]byte{
		"labeldefinition.json": []byte(`{
			"title": "LabelDefinition",
			"description": "Restricts a label.",
			"properties": {
				"apiVersion": {"const": "gatewright.org/v1alpha1", "description": "The version."},
				"spec": {"description": "What the label allows.", "type": "object", "required": ["values"], "properties": {
					"values": {"description": "The values: a | b.", "type": "array", "items": {"type": "string"}, "default": []},
					"phase": {"description": "A phase.", "type": ["string", "object"], "properties": {"request": {"description": "Its request.", "type": "string"}}}
				}}
			}
		}`),
	}
	out, _, err := Kinds(files)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, string(out["labeldefinition.yaml"]), `
kind: LabelDefinition
apiVersion: gatewright.org/v1alpha1
description: Restricts a label.
levels:
- path: ''
  fields:
  - name: apiVersion
    type:
    - text: '"gatewright.org/v1alpha1"'
    required: false
    description: The version.
  - name: spec
    type:
    - text: object
      level: spec
    required: false
    description: What the label allows.
- path: spec
  fields:
  - name: values
    type:
    - text: list of string
    required: true
    default: '[]'
    description: 'The values: a | b.'
  - name: phase
    type:
    - text: string
    - text: object
      level: spec.phase
    required: false
    description: A phase.
- path: spec.phase
  fields:
  - name: request
    type:
    - text: string
    required: false
    description: Its request.
`)
}

func TestKindsErrors(t *testing.T) {
	for _, tc := range []struct{ name, schema, want string }{
		{"unknown file", `{"properties": {"x": {"$ref": "other.json#/a"}}}`, `names no schema file`},
		{"unknown pointer", `{"properties": {"x": {"$ref": "#/$defs/none"}}}`, `names nothing`},
		{"anchor", `{"properties": {"x": {"$ref": "#name"}}}`, `holds no JSON pointer`},
		{"bad JSON", `{"properties": `, `a.json: unexpected EOF`},
		{"two values", `{} {}`, `more than one JSON value`},
		{"duplicate key", `{"a": 1, "a": 2}`, `key "a" appears twice`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Kinds(map[string][]byte{"a.json": []byte(tc.schema)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestKindsTheReferringSchemaDescribesFirst(t *testing.T) {
	files := map[string]string{
		"a.json": `{
			"properties": {
				"metadata": {
					"description": "The metadata of an A.",
					"$ref": "#/$defs/metadata",
					"properties": {"name": {"description": "The name of an A.", "default": "a"}}
				},
				"other": {"$ref": "#/$defs/metadata"}
			},
			"$defs": {"metadata": {"properties": {"name": {"description": "A name.", "type": "string", "default": "x"}}}}
		}`,
	}
	k, missing := walk(t, files, "a.json")
	var got []string
	for _, lv := range k.Levels {
		for _, f := range lv.Fields {
			got = append(got, lv.Path+" "+f.Name+": "+f.Description+" default="+f.Default)
		}
	}
	want := []string{
		" metadata: The metadata of an A. default=",
		" other:  default=",
		"metadata name: The name of an A. default=\"a\"",
		"other name: A name. default=\"x\"",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(missing) != 1 || missing[0].Path != "other" {
		t.Errorf("got missing %v", missing)
	}
}
