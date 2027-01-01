package schema

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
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
	"group.json#/$defs/labelKey":                                     "a name of lower-case letters, digits and hyphens, at most 63 characters, optionally with the prefix symplegate.org/",
	"group.json#/$defs/httpUrl":                                      "an http or https URL with a host of at most 253 characters, an optional port and an optional path",
	"group.json#/$defs/httpsUrl":                                     "an https URL with a host",
	"group.json#/$defs/api/properties/host":                          "a lower-case DNS name without port, at most 253 characters",
	"group.json#/$defs/credentialPath":                               "segments joined by /, none of them empty, . or .., of printable ASCII characters without a backslash, at most 1024 characters in all",
	"environment.json#/$defs/directory":                              "an absolute path: a / and segments joined by /, none of them empty, . or .., of printable ASCII characters without a backslash, at most 1025 characters in all",
	"environment.json#/$defs/serviceUrl":                             "an http or https URL with a host of at most 253 characters and an optional port, without a path",
	"policy.json#/$defs/date":                                        "a date in the form YYYY-MM-DD that exists in the calendar",
	"group.json#/$defs/route/properties/path":                        "a path that starts with /",
	"group.json#/$defs/route/properties/methods/items":               "an HTTP method that Envoy accepts, in upper case",
	"environment.json#/$defs/issuer":                                 "an https URL with a host, an optional port and an optional path",
	"policy.json#/$defs/definitionRef":                               "a definition reference name, name@MAJOR or name@MAJOR.MINOR.PATCH: a name of lower-case letters, digits and hyphens, at most 63 characters, and a version without leading zeros",
	"policydefinition.json#/$defs/version":                           "a version MAJOR.MINOR.PATCH of digits without leading zeros",
	"policydefinition.json#/$defs/image":                             "an OCI image reference without digest, such as registry.example.com/team/image:1.0.0",
	"policydefinition.json#/$defs/digest":                            "sha256: followed by 64 lower-case hexadecimal digits",
	"policydefinition.json#/$defs/quantity":                          "a Kubernetes quantity greater than 0 of at most 64 characters, such as 500m or 256Mi",
	"policydefinition.json#/$defs/implementation/properties/timeout": "a whole number of ms, s or m, such as 200ms, greater than 0 and shorter than 5m",
	"policydefinition.json#/$defs/interface/properties/capabilities/items/properties/when": "config. followed by the name of a property",
	"gateway.json#/$defs/noDoubleHyphen":                                                   "a name without --",
	"gateway.json#/$defs/groupPath":                                                        "a group path without a leading /: names of lower-case letters, digits and hyphens, joined by /",
	"gateway.json#/$defs/repository":                                                       "an OCI repository without tag and digest, such as registry.example.com/team/bundles",
	"gateway.json#/$defs/allowedSource":                                                    "an OCI repository without tag and digest, or only a host with an optional port",
	"gateway.json#/$defs/pollInterval":                                                     "a whole number of ms, s, m or h, from 5s to 24h",
	"gateway.json#/$defs/credentialRefreshInterval":                                        "a whole number of ms, s, m or h, from 1m to 24h",
	"gateway.json#/$defs/machinePath":                                                      "a path of 1 to 1024 characters, none of them a control character",
	"gateway.json#/$defs/layoutPath":                                                       "a path of at most 1024 characters that ends with a name, not with /, . or .., without a backslash and control characters",
	"gateway.json#/$defs/drainTime":                                                        "a whole number of s, m or h, such as 30s, of at most 24h",
}

// formats describes each format the kind schemas and the metaschema of a
// configSchema assert, and the forms that x-type demands of a string.
var formats = map[string]string{
	"date":          "a date in the form YYYY-MM-DD that exists in the calendar",
	"regex":         "a regular expression in the syntax of Go's regexp package (RE2)",
	"uri":           "a URI",
	"uri-reference": "a URI reference",
	formDuration:    "a whole number of ms, s, m or h, such as 5s, of at most 2562047h",
	formCIDR:        "an IPv4 or IPv6 network whose bits behind the length are zero, such as 10.0.0.0/8 or 10.1.2.3/32; an IPv4 network is not written in the form ::ffff:10.0.0.0/104",
}

// metaForms describes the patterns of the metaschema of draft 2020-12 that
// a configSchema can fail, by the location of the schema that holds them:
// that of $anchor and $dynamicAnchor. The pattern of $id is never
// reported, because $id is not allowed (TestCompileConfig).
var metaForms = map[string]string{
	"https://json-schema.org/draft/2020-12/meta/core#/$defs/anchorString": "a name of letters, digits, hyphens, dots and underscores that begins with a letter or an underscore",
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

// describe says what is wrong for an error that points to a value. A const
// or an enum of a configSchema that may hold a credential value is not
// quoted.
func (c *checker) describe(e *jsonschema.ValidationError) string {
	if c.config != nil && c.config.adapter { // it marks no credential
		return strings.ReplaceAll(describe(e.ErrorKind, e.SchemaURL), "the configSchema", "the adapter")
	}
	if c.config != nil {
		if p, ok := readPointer(strings.TrimPrefix(e.SchemaURL, configURL+"#")); ok {
			secrets := c.config.marks().secrets()
			switch k := e.ErrorKind.(type) {
			case *kind.Enum:
				for i := range k.Want {
					if secrets.covers(child(child(p.tokens, "enum"), strconv.Itoa(i))) {
						return listedValues
					}
				}
			case *kind.Const:
				if secrets.covers(child(p.tokens, "const")) {
					return fixedValue
				}
			}
		}
	}
	return describe(e.ErrorKind, e.SchemaURL)
}

const (
	listedValues = "must be one of the values that the configSchema lists"
	fixedValue   = "must be the value that the configSchema fixes"
)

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
			text, ok := scalar(w)
			if !ok {
				return listedValues
			}
			want = append(want, text)
		}
		return "must be one of " + strings.Join(want, ", ")
	case *kind.Const:
		text, ok := scalar(k.Want)
		if !ok {
			return fixedValue
		}
		return "must be " + text
	case *kind.Format:
		if f, ok := formats[k.Want]; ok {
			return "must be " + f
		}
		return "must have the format " + k.Want
	case *kind.Pattern:
		if f, ok := forms[strings.TrimPrefix(schemaURL, base)]; ok {
			return "must be " + f
		}
		if f, ok := metaForms[schemaURL]; ok {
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
		if k.Want == 1 {
			return "must have only one entry"
		}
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
		if f, ok := forms[strings.TrimPrefix(schemaURL, base)]; ok {
			return "must be " + f
		}
		if strings.HasPrefix(schemaURL, configURL) {
			return "has a form that the configSchema rules out"
		}
		return "is not allowed here"
	case *kind.AnyOf:
		if strings.HasSuffix(schemaURL, "/meta/validation#/properties/type") {
			return "must be a type name or a list of type names"
		}
		return "matches none of the forms that the configSchema allows here"
	case *kind.OneOf:
		if len(k.Subschemas) > 1 {
			return "matches more than one of the forms that the configSchema allows here"
		}
		return "matches none of the forms that the configSchema allows here"
	case *kind.Contains:
		return "has no item of the form that the configSchema requires"
	case *kind.MinContains:
		return fmt.Sprintf("must have at least %d items of the form that the configSchema requires", k.Want)
	case *kind.MaxContains:
		return fmt.Sprintf("must have at most %d items of the form that the configSchema names", k.Want)
	}
	return "does not match the schema"
}

// scalar writes a value of a schema as a message quotes it: a string as it
// is, null, true, false and numbers as in JSON. A map or a list is not
// written.
func scalar(v any) (string, bool) {
	switch v := v.(type) {
	case nil:
		return "null", true
	case string:
		return v, true
	case bool:
		return fmt.Sprint(v), true
	case map[string]any, []any:
		return "", false
	}
	r, ok := new(big.Rat).SetString(fmt.Sprint(v))
	if !ok {
		return fmt.Sprint(v), true
	}
	return number(r), true
}

func number(r *big.Rat) string {
	if r == nil {
		return "?"
	}
	if r.IsInt() {
		return r.Num().String()
	}
	// A bound written in a file is a terminating decimal; 40 places are
	// more than YAML numbers have.
	text := strings.TrimRight(r.FloatString(40), "0")
	return strings.TrimSuffix(text, ".")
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

// thenCondition returns the condition of the if whose then reports a
// Required error at loc. In a configSchema the if must test exactly one
// field of that map by const, enum or presence, and the field must be
// present (spec 001, Plans and contracts, Required properties); otherwise
// the error is reported at the key of the map.
func (c *checker) thenCondition(ks *kindSchemas, schemaURL string, loc []string) (condition, bool) {
	if !strings.HasPrefix(schemaURL, configURL+"#") {
		return ks.thenCondition(schemaURL)
	}
	p, ok := readPointer(strings.TrimPrefix(schemaURL, configURL+"#"))
	if !ok || c.config == nil || !p.endsWithKeyword("then") {
		return condition{}, false
	}
	node, ok := walkTokens(c.config.raw, append(slices.Clip(p.tokens[:len(p.tokens)-1]), "if"))
	if !ok {
		return condition{}, false
	}
	cond, ok := configCondition(node)
	if !ok {
		return condition{}, false
	}
	if _, _, present := c.root.At(child(loc, cond.field)); !present {
		return condition{}, false
	}
	return cond, true
}

// annotations are the keywords of a schema that test nothing: those of the
// meta-data and content vocabularies, and format, which spg does not assert.
var annotations = map[string]bool{"$comment": true, "title": true, "description": true, "default": true, "deprecated": true, "readOnly": true, "writeOnly": true, "examples": true, "format": true, "contentEncoding": true, "contentMediaType": true, "contentSchema": true}

// configCondition reads an if of a configSchema that tests exactly one
// field: { properties: { f: { const } } } or with enum, optionally with
// required: [f], or { required: [f] } alone, beside annotations and type
// only. type changes nothing, because a required error arises only on a
// map; a true schema of f, like an empty one, and an empty properties test
// nothing (spec 001, Required properties).
func configCondition(node any) (condition, bool) {
	m, ok := node.(map[string]any)
	if !ok {
		return condition{}, false
	}
	var required string
	for k, v := range m {
		switch {
		case annotations[k], k == "properties", k == "type":
		case k == "required":
			req, _ := v.([]any)
			if len(req) != 1 {
				return condition{}, false
			}
			if required, ok = req[0].(string); !ok {
				return condition{}, false
			}
		default:
			return condition{}, false
		}
	}
	props, isMap := m["properties"].(map[string]any)
	if _, has := m["properties"]; has && (!isMap || len(props) > 1) {
		return condition{}, false
	}
	for name, p := range props {
		if required != "" && required != name {
			return condition{}, false
		}
		if p == true {
			p = map[string]any{}
		}
		ps, ok := p.(map[string]any)
		if !ok {
			return condition{}, false
		}
		tests := 0
		for k := range ps {
			switch {
			case annotations[k]:
			case k == "const", k == "enum":
				tests++
			default:
				return condition{}, false
			}
		}
		if tests == 0 && required == "" {
			return condition{}, false // an empty schema tests nothing
		}
		return condition{field: name, value: tests > 0}, true
	}
	if required == "" {
		return condition{}, false
	}
	return condition{field: required}, true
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
	if strings.HasPrefix(schemaURL, configURL) {
		if strings.TrimPrefix(schemaURL, configURL) == "#" {
			return "not allowed, as the configSchema is false"
		}
		return "not allowed here by the configSchema"
	}
	file, fragment, ok := split(schemaURL)
	if !ok {
		return "not allowed here"
	}
	// the closest branch around the field, also around an object that holds it
	for parent := fragment; ; {
		i := strings.LastIndex(parent, "/properties/")
		if i < 0 {
			break
		}
		parent = parent[:i]
		if c, ok := ks.thenCondition(base + file + "#" + parent); ok {
			return "not allowed with " + c.phrase()
		}
		if i := strings.LastIndex(parent, "/dependentSchemas/"); i >= 0 && !strings.Contains(parent[i+len("/dependentSchemas/"):], "/") {
			return "not allowed with " + parent[i+len("/dependentSchemas/"):]
		}
	}
	switch file {
	case "groupoverride.json":
		return "not allowed in a GroupOverride"
	case "gatewayoverride.json":
		return "not allowed in a GatewayOverride"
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
