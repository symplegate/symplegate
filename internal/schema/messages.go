package schema

import (
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// forms describes each pattern of the kind schemas in words, by the
// location of the schema that holds it, so that a message says what is
// expected without quoting the value. A test checks that every pattern in
// the schemas has an entry.
var forms = map[string]string{
	"group.json#/$defs/name":                                         "a name of lower-case letters, digits and hyphens, at most 63 characters",
	"group.json#/$defs/labelKey":                                     "a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix gatewright.org/",
	"group.json#/$defs/httpUrl":                                      "an http or https URL with a host, an optional port and an optional path",
	"group.json#/$defs/httpsUrl":                                     "an https URL with a host",
	"group.json#/$defs/api/properties/host":                          "a lower-case DNS name without port, at most 253 characters",
	"policy.json#/$defs/date":                                        "a date in the form YYYY-MM-DD that exists in the calendar",
	"group.json#/$defs/route/properties/path":                        "a path that starts with /",
	"group.json#/$defs/route/properties/methods/items":               "an HTTP method in upper case",
	"environment.json#/$defs/issuer":                                 "an https URL with a host, an optional port and an optional path",
	"policy.json#/$defs/definitionRef":                               "a definition reference name, name@MAJOR or name@MAJOR.MINOR.PATCH: a name of lower-case letters, digits and hyphens, at most 63 characters, and a version without leading zeros",
	"policydefinition.json#/$defs/version":                           "a version MAJOR.MINOR.PATCH of digits without leading zeros",
	"policydefinition.json#/$defs/image":                             "an OCI image reference without digest, such as registry.example.com/team/image:1.0.0",
	"policydefinition.json#/$defs/digest":                            "sha256: followed by 64 lower-case hexadecimal digits",
	"policydefinition.json#/$defs/quantity":                          "a Kubernetes quantity, such as 500m or 256Mi",
	"policydefinition.json#/$defs/implementation/properties/timeout": "a whole number of ms, s, m or h, such as 200ms",
	"policydefinition.json#/$defs/interface/properties/capabilities/items/properties/when": "config. followed by the name of a property",
}

// formats describes each format the kind schemas assert.
var formats = map[string]string{
	"date": "a date in the form YYYY-MM-DD that exists in the calendar",
}

// typeNames are the JSON types in the words of a YAML file.
var typeNames = map[string]string{
	"string":  "a string",
	"integer": "an integer",
	"number":  "a number",
	"boolean": "true or false",
	"object":  "a map",
	"array":   "a list",
	"null":    "null",
}

// describe says what is wrong for an error kind that points to a value,
// reported by the schema at schemaURL. It uses the values of the schema,
// never those of the resource.
func describe(k jsonschema.ErrorKind, schemaURL string) string {
	switch k := k.(type) {
	case *kind.Type:
		if k.Got == "null" && !slices.Contains(k.Want, "null") && len(k.Want) >= 5 {
			return "must not be null"
		}
		var want []string
		for _, w := range k.Want {
			want = append(want, typeNames[w])
		}
		return "must be " + strings.Join(want, " or ")
	case *kind.Enum:
		var want []string
		for _, w := range k.Want {
			want = append(want, fmt.Sprint(w))
		}
		return "must be one of " + strings.Join(want, ", ")
	case *kind.Const:
		return fmt.Sprintf("must be %v", k.Want)
	case *kind.Format:
		if f, ok := formats[k.Want]; ok {
			return "must be " + f
		}
		return "must have the format " + k.Want
	case *kind.Pattern:
		if f, ok := forms[strings.TrimPrefix(schemaURL, base)]; ok {
			return "must be " + f
		}
		return "does not have the required form"
	case *kind.MinLength:
		if f, ok := forms[strings.TrimPrefix(schemaURL, base)]; ok {
			return "must be " + f // the form states the length, so both errors read the same
		}
		if k.Want == 1 {
			return "must not be empty"
		}
		return fmt.Sprintf("must have at least %d characters", k.Want)
	case *kind.MaxLength:
		if f, ok := forms[strings.TrimPrefix(schemaURL, base)]; ok {
			return "must be " + f
		}
		return fmt.Sprintf("must have at most %d characters", k.Want)
	case *kind.MinItems:
		if k.Want == 1 {
			return "must not be empty"
		}
		return fmt.Sprintf("must have at least %d items", k.Want)
	case *kind.MaxItems:
		return fmt.Sprintf("must have at most %d items", k.Want)
	case *kind.MinProperties:
		if k.Want == 1 {
			return "must not be empty"
		}
		return fmt.Sprintf("must have at least %d entries", k.Want)
	case *kind.MaxProperties:
		return fmt.Sprintf("must have at most %d entries", k.Want)
	case *kind.Minimum:
		return "must be at least " + number(k.Want)
	case *kind.Maximum:
		return "must be at most " + number(k.Want)
	case *kind.ExclusiveMinimum:
		return "must be greater than " + number(k.Want)
	case *kind.ExclusiveMaximum:
		return "must be less than " + number(k.Want)
	case *kind.MultipleOf:
		return "must be a multiple of " + number(k.Want)
	case *kind.Not:
		return "is not allowed here"
	}
	return "does not match the schema"
}

func number(r *big.Rat) string {
	if r == nil {
		return "?"
	}
	if r.IsInt() {
		return r.Num().String()
	}
	return r.FloatString(6)
}

// condition is the field an if of the kind schemas tests. Each if tests one
// field: its value (const or enum), a field it requires inside it, or only
// that it is present.
type condition struct {
	field  string
	nested string
	value  bool
}

// phrase names the condition in a message: "this type", "scope.client" or
// "check".
func (c condition) phrase() string {
	switch {
	case c.value:
		return "this " + c.field
	case c.nested != "":
		return c.field + "." + c.nested
	}
	return c.field
}

// split returns the file and the fragment of a schema location.
func split(schemaURL string) (file, fragment string, ok bool) {
	return strings.Cut(strings.TrimPrefix(schemaURL, base), "#")
}

// condition reads the if at fragment in file.
func (ks *kindSchemas) condition(file, fragment string) (condition, bool) {
	node, ok := pointer(ks.raw[file], fragment)
	if !ok {
		return condition{}, false
	}
	m, _ := node.(map[string]any)
	if props, _ := m["properties"].(map[string]any); len(props) == 1 {
		for name, p := range props {
			c := condition{field: name}
			p, _ := p.(map[string]any)
			_, isConst := p["const"]
			_, isEnum := p["enum"]
			c.value = isConst || isEnum
			if req, _ := p["required"].([]any); len(req) == 1 {
				c.nested, _ = req[0].(string)
			}
			return c, true
		}
	}
	if req, _ := m["required"].([]any); len(req) == 1 {
		name, ok := req[0].(string)
		return condition{field: name}, ok
	}
	return condition{}, false
}

// thenCondition returns the condition of the if whose then holds schemaURL,
// for an error that the then reports (spec 001, Findings: type for the
// fields of a secretStore).
func (ks *kindSchemas) thenCondition(schemaURL string) (condition, bool) {
	file, fragment, ok := split(schemaURL)
	if !ok || !strings.HasSuffix(fragment, "/then") {
		return condition{}, false
	}
	return ks.condition(file, strings.TrimSuffix(fragment, "/then")+"/if")
}

// elseConditions returns the conditions of the chain of ifs whose last else
// holds schemaURL, outermost first: a field required there is needed when
// none of them holds.
func (ks *kindSchemas) elseConditions(schemaURL string) ([]condition, bool) {
	file, fragment, ok := split(schemaURL)
	if !ok {
		return nil, false
	}
	var chain []condition
	for strings.HasSuffix(fragment, "/else") {
		fragment = strings.TrimSuffix(fragment, "/else")
		c, ok := ks.condition(file, fragment+"/if")
		if !ok {
			return nil, false
		}
		chain = append([]condition{c}, chain...)
	}
	return chain, len(chain) > 0
}

// notRequired returns the field that the not of a then at schemaURL rules
// out: a then of the form {not: {required: [field]}}.
func (ks *kindSchemas) notRequired(schemaURL string) (string, bool) {
	file, fragment, ok := split(schemaURL)
	if !ok {
		return "", false
	}
	node, ok := pointer(ks.raw[file], fragment+"/not")
	if !ok {
		return "", false
	}
	m, _ := node.(map[string]any)
	if req, _ := m["required"].([]any); len(req) == 1 && len(m) == 1 {
		name, ok := req[0].(string)
		return name, ok
	}
	return "", false
}

// falseReason says why a false schema at schemaURL rules a field out: the
// condition of the then or the dependent schema it belongs to, or the kind
// it is in.
func (ks *kindSchemas) falseReason(schemaURL string) string {
	file, fragment, ok := split(schemaURL)
	if !ok {
		return "not allowed here"
	}
	parent := fragment
	if i := strings.LastIndex(parent, "/properties/"); i >= 0 {
		parent = parent[:i]
	}
	if c, ok := ks.thenCondition(base + file + "#" + parent); ok {
		return "not allowed with " + c.phrase()
	}
	if i := strings.LastIndex(parent, "/dependentSchemas/"); i >= 0 {
		return "not allowed with " + parent[i+len("/dependentSchemas/"):]
	}
	if file == "groupoverride.json" {
		return "not allowed in a GroupOverride"
	}
	return "not allowed here"
}

// pointer resolves a JSON pointer in a parsed document.
func pointer(doc any, ptr string) (any, bool) {
	if ptr == "" {
		return doc, true
	}
	if !strings.HasPrefix(ptr, "/") {
		return nil, false
	}
	node := doc
	for _, token := range strings.Split(ptr[1:], "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch n := node.(type) {
		case map[string]any:
			v, ok := n[token]
			if !ok {
				return nil, false
			}
			node = v
		case []any:
			var i int
			if _, err := fmt.Sscan(token, &i); err != nil || i < 0 || i >= len(n) {
				return nil, false
			}
			node = n[i]
		default:
			return nil, false
		}
	}
	return node, true
}
