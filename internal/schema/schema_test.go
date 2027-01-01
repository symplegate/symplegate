package schema

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/model"
)

// visit calls f for every subschema of a parsed schema file, with its JSON
// pointer. Only keyword positions that hold schemas are followed, so a
// property named oneOf is a property and not the keyword.
func visit(node any, ptr string, f func(ptr string, schema any)) {
	f(ptr, node)
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"additionalProperties", "items", "not", "if", "then", "else", "propertyNames", "contains", "unevaluatedProperties", "unevaluatedItems"} {
		if sub, ok := m[key]; ok {
			visit(sub, ptr+"/"+key, f)
		}
	}
	for _, key := range []string{"properties", "patternProperties", "$defs", "dependentSchemas"} {
		subs, _ := m[key].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(subs)) {
			escaped := strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
			visit(subs[name], ptr+"/"+key+"/"+escaped, f)
		}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		subs, _ := m[key].([]any)
		for i, sub := range subs {
			visit(sub, ptr+"/"+key+"/"+strconv.Itoa(i), f)
		}
	}
}

// eachSchema calls f for every subschema of every embedded file.
func eachSchema(t *testing.T, f func(file, ptr string, schema map[string]any)) {
	t.Helper()
	ks, err := compiled()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range slices.Sorted(maps.Keys(ks.raw)) {
		visit(ks.raw[file], "", func(ptr string, s any) {
			if m, ok := s.(map[string]any); ok {
				f(file, ptr, m)
			}
		})
	}
}

func TestSchemasCompile(t *testing.T) {
	ks, err := compiled()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, k := range model.Kinds() {
		info, _ := model.Lookup(string(k))
		want = append(want, info.Schema)
		if ks.byKind[k] == nil {
			t.Errorf("no schema for %s", k)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(ks.raw)); !slices.Equal(got, want) {
		t.Errorf("files %v, want one per kind %v", got, want)
	}
}

// Every file names the draft, a title, and no $id: the files refer to each
// other with relative $ref (spec 001, Command).
func TestSchemaFilesHeader(t *testing.T) {
	ks, _ := compiled()
	for name, doc := range ks.raw {
		m := doc.(map[string]any)
		if m["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Errorf("%s: $schema = %v", name, m["$schema"])
		}
		if _, ok := m["title"]; !ok {
			t.Errorf("%s: no title", name)
		}
	}
	eachSchema(t, func(file, ptr string, s map[string]any) {
		if _, ok := s["$id"]; ok {
			t.Errorf("%s#%s: $id", file, ptr)
		}
		if ref, ok := s["$ref"].(string); ok && strings.Contains(ref, "://") {
			t.Errorf("%s#%s: absolute $ref %s", file, ptr, ref)
		}
	})
}

// The kind schemas use if/then on a discriminator instead of oneOf and
// anyOf, whose errors cannot be mapped to one finding per problem.
func TestNoOneOfOrAnyOf(t *testing.T) {
	eachSchema(t, func(file, ptr string, s map[string]any) {
		for _, key := range []string{"oneOf", "anyOf"} {
			if _, ok := s[key]; ok {
				t.Errorf("%s#%s: %s", file, ptr, key)
			}
		}
	})
}

// open are the objects that accept any field: those of spec 001 (Common
// envelope), which have rules of their own, and what stands below the kind
// of a volume, which spg passes on (spec 011).
var open = []string{
	"contract.json#/properties/spec/properties/overrides",
	"gateway.json#/$defs/volume/properties/configMap",
	"gateway.json#/$defs/volume/properties/csi",
	"gateway.json#/$defs/volume/properties/downwardAPI",
	"gateway.json#/$defs/volume/properties/emptyDir",
	"gateway.json#/$defs/volume/properties/ephemeral",
	"gateway.json#/$defs/volume/properties/persistentVolumeClaim",
	"gateway.json#/$defs/volume/properties/projected",
	"gateway.json#/$defs/volume/properties/secret",
	"group.json#/$defs/api/properties/plans/additionalProperties/properties/rateLimit",
	"policy.json#/$defs/config",
	"policydefinition.json#/$defs/interface/properties/configSchema",
}

// Unknown fields are errors everywhere except in the open objects; maps
// such as labels name the schema of their values.
func TestObjectsAreClosed(t *testing.T) {
	var seenOpen, seenLayers []string
	eachSchema(t, func(file, ptr string, s map[string]any) {
		var types []any
		switch tp := s["type"].(type) {
		case string:
			types = []any{tp}
		case []any:
			types = tp
		}
		object := slices.Contains(types, any("object"))
		for _, k := range []string{"properties", "patternProperties", "required", "additionalProperties", "propertyNames", "dependentRequired", "dependentSchemas", "minProperties"} {
			if _, ok := s[k]; ok {
				object = true
			}
		}
		at := file + "#" + ptr
		if !object || inCondition(ptr) {
			return
		}
		if slices.Contains(open, at) {
			seenOpen = append(seenOpen, at)
			if _, ok := s["additionalProperties"]; ok {
				t.Errorf("%s: open object with additionalProperties", at)
			}
			return
		}
		if layer(at) {
			seenLayers = append(seenLayers, at)
			return
		}
		if _, ok := s["patternProperties"]; ok {
			t.Errorf("%s: patternProperties", at)
		}
		fields := false
		for _, k := range []string{"properties", "required", "dependentRequired", "dependentSchemas"} {
			if _, ok := s[k]; ok {
				fields = true
			}
		}
		switch ap := s["additionalProperties"].(type) {
		case bool:
			if ap {
				t.Errorf("%s: additionalProperties is true", at)
			}
		case map[string]any:
			// a map of names to values, such as clients or labels
			if fields || len(ap) == 0 {
				t.Errorf("%s: additionalProperties must be false, or a schema for a map without fields", at)
			}
		default:
			t.Errorf("%s: object without additionalProperties", at)
		}
	})
	slices.Sort(seenOpen)
	if !slices.Equal(seenOpen, open) {
		t.Errorf("open objects found %v, want %v", seenOpen, open)
	}
	for _, l := range layers {
		if !slices.ContainsFunc(seenLayers, func(at string) bool { return at == l || strings.HasPrefix(at, l+"/") }) {
			t.Errorf("layers has %s, which is no object schema", l)
		}
	}
}

// layers add constraints to an object that another schema closes: the
// branches of conditions and the second layers of gateway.json,
// gatewayoverride.json, group.json, groupoverride.json and policy.json.
var layers = []string{
	"gateway.json#/$defs/required",
	"gateway.json#/properties/metadata",
	"gatewayoverride.json#/properties/spec",
	"gatewayoverride.json#/then",
	"group.json#/$defs/required",
	"group.json#/properties/metadata",
	"groupoverride.json#/$defs/notNull",
	"groupoverride.json#/properties/spec",
	"policy.json#/properties/spec",
}

// layer reports whether the schema at is a layer: the root of a branch, or
// one of layers or below it.
func layer(at string) bool {
	_, ptr, _ := strings.Cut(at, "#")
	parts := strings.Split(ptr, "/")
	last := parts[len(parts)-1]
	if last == "then" || last == "else" || len(parts) >= 2 && parts[len(parts)-2] == "dependentSchemas" {
		return true
	}
	return slices.ContainsFunc(layers, func(l string) bool { return at == l || strings.HasPrefix(at, l+"/") })
}

// inCondition reports whether the schema at ptr is or lies in an if or a not:
// it tests a value and holds no structure.
func inCondition(ptr string) bool {
	for _, k := range []string{"/if", "/not"} {
		if strings.HasSuffix(ptr, k) || strings.Contains(ptr, k+"/") {
			return true
		}
	}
	return false
}

// Every pattern has a description for messages, every format is one spg
// describes, and no description is left over.
func TestFormsDescribeEveryPattern(t *testing.T) {
	used := map[string]bool{}
	lengths := 0
	eachSchema(t, func(file, ptr string, s map[string]any) {
		if _, ok := s["pattern"]; ok {
			// a value that a not rules out is described by the schema around it
			at := file + "#" + strings.TrimSuffix(ptr, "/not")
			used[at] = true
			if _, ok := forms[at]; !ok {
				t.Errorf("%s: pattern without an entry in forms", at)
			}
		}
		for _, limit := range []string{"minLength", "maxLength"} {
			v, ok := s[limit]
			if !ok {
				continue
			}
			n := fmt.Sprint(v) // a json.Number
			lengths++
			// describe reads a length error by the form of the value
			if f, ok := forms[file+"#"+ptr]; ok && !strings.Contains(f, n+" characters") {
				t.Errorf("%s#%s: %s %s is not stated in its form %q", file, ptr, limit, n, f)
			}
		}
		if f, ok := s["format"].(string); ok {
			if _, ok := formats[f]; !ok {
				t.Errorf("%s#%s: format %s without an entry in formats", file, ptr, f)
			}
		}
	})
	for at := range forms {
		if !used[at] {
			t.Errorf("forms has %s, which holds no pattern", at)
		}
	}
	if lengths == 0 {
		t.Error("no length limit found; the host has maxLength 253")
	}
}

// Messages about conditions name the field an if tests, the field a not
// rules out and the reason a false schema stands (see condition).
func TestConditionsCanBeNamed(t *testing.T) {
	ks, _ := compiled()
	eachSchema(t, func(file, ptr string, s map[string]any) {
		at := base + file + "#" + ptr
		if _, ok := s["if"]; ok && (needsCondition(s["then"]) || needsCondition(s["else"])) {
			if _, ok := ks.condition(file, ptr+"/if"); !ok {
				t.Errorf("%s: the if names no field", at)
			}
		}
		if _, ok := s["not"]; ok {
			_, form := forms[file+"#"+ptr]
			if _, ok := ks.notRequired(at); !form && (!ok || !strings.HasSuffix(ptr, "/then")) {
				t.Errorf("%s: a not must have an entry in forms or be {required: [field]} in a then", at)
			}
		}
		for _, key := range []string{"properties", "patternProperties", "dependentSchemas"} {
			subs, _ := s[key].(map[string]any)
			for name, sub := range subs {
				if sub == false && ks.falseReason(at+"/"+key+"/"+name) == "not allowed here" {
					t.Errorf("%s/%s/%s: a false schema without a reason", at, key, name)
				}
			}
		}
	})
}

// A date must exist in the calendar: format assertion is on (spec 001,
// Common envelope).
func TestDateFormatIsAsserted(t *testing.T) {
	ks, _ := compiled()
	contract := func(expires string) error {
		return ks.byKind[model.KindContract].Validate(map[string]any{
			"apiVersion": model.APIVersion, "kind": "Contract",
			"spec": map[string]any{"client": "a:b", "api": "c:d", "plan": "p", "expires": expires},
		})
	}
	for _, date := range []string{"2027-02-30", "2027-4-1", "2027-12-31T00:00:00Z"} {
		if contract(date) == nil {
			t.Errorf("expires %s is valid, want SCHEMA", date)
		}
	}
	if err := contract("2028-02-29"); err != nil {
		t.Errorf("expires 2028-02-29: %v", err)
	}
}

// needsCondition reports whether a then or else reports errors whose
// message names the condition: a required field, a not or a false schema.
func needsCondition(branch any) bool {
	m, ok := branch.(map[string]any)
	if !ok {
		return false
	}
	if _, ok := m["required"]; ok {
		return true
	}
	if _, ok := m["not"]; ok {
		return true
	}
	props, _ := m["properties"].(map[string]any)
	for _, p := range props {
		if p == false {
			return true
		}
	}
	return false
}
