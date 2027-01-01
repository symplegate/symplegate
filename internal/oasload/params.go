package oasload

import (
	"maps"
	"mime"
	"regexp"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
	counted "github.com/symplegate/symplegate/third_party/regexp"
)

// Patterns holds the patterns of the schemas of the parameters, compiled
// once at the load with the copy of Go's matcher whose match counts its
// steps (third_party/regexp), by the pattern as the library hands it over.
type Patterns map[string]*counted.Regexp

// parameterPatterns compiles the pattern of every schema that the check of
// a parameter reads, as the library compiles it (KinPattern).
func parameterPatterns(doc *openapi3.T) Patterns {
	out := Patterns{}
	seen := map[*openapi3.Schema]bool{}
	for _, p := range parameters(operations(doc)) {
		for _, root := range checkedSchemas(p.p) {
			eachSchema(root, seen, func(s *openapi3.Schema) {
				if _, done := out[s.Pattern]; s.Pattern == "" || done {
					return
				}
				if re, err := counted.Compile(KinPattern(s.Pattern)); err == nil {
					out[s.Pattern] = re
				}
			})
		}
	}
	return out
}

// kinRewrite is the rewrite of the escape \uXXXX that the library applies
// to a pattern before it compiles it (intoGoRegexp, openapi3/schema_pattern.go
// of kin-openapi v0.154.0).
var kinRewrite = regexp.MustCompile(`(?P<replaced_with_slash_x>\\u)(?P<code>[0-9A-F]{4})`)

// KinPattern gives a pattern as the library compiles it.
func KinPattern(p string) string { return kinRewrite.ReplaceAllString(p, `\x{${code}}`) }

// AllItems adds the items of a schema that the library may read as an
// array: of the schema itself and of each of its allOf, anyOf and oneOf
// members.
func AllItems(sr *openapi3.SchemaRef, out []*openapi3.SchemaRef) []*openapi3.SchemaRef {
	EachMember(sr, func(m *openapi3.Schema) bool {
		if m.Items != nil && m.Type != nil && m.Type.Permits(openapi3.TypeArray) && !m.Type.Permits(openapi3.TypeObject) {
			out = AppendNew(out, m.Items)
		}
		return false
	})
	return out
}

// EachMember calls fn for a schema and for each schema that its allOf,
// anyOf and oneOf reach, depth first in their order, each once, until fn
// returns true; it reports whether fn did. A schema that two members reach
// is met once, so that the walk takes no longer than the schemas it meets.
func EachMember(sr *openapi3.SchemaRef, fn func(*openapi3.Schema) bool) bool {
	var seen map[*openapi3.Schema]bool
	var walk func(sr *openapi3.SchemaRef, depth int) bool
	walk = func(sr *openapi3.SchemaRef, depth int) bool {
		if sr == nil || sr.Value == nil || depth > MaxDecodeDepth || seen[sr.Value] {
			return false
		}
		s := sr.Value
		if fn(s) {
			return true
		}
		if len(s.AllOf)+len(s.AnyOf)+len(s.OneOf) == 0 {
			return false
		}
		if seen == nil {
			seen = map[*openapi3.Schema]bool{}
		}
		seen[s] = true
		for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, m := range list {
				if walk(m, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(sr, 0)
}

// AppendNew appends a schema that the list does not hold yet, so that a
// schema that several members reach is walked once.
func AppendNew(out []*openapi3.SchemaRef, sr *openapi3.SchemaRef) []*openapi3.SchemaRef {
	if slices.ContainsFunc(out, func(o *openapi3.SchemaRef) bool { return o.Value == sr.Value }) {
		return out
	}
	return append(out, sr)
}

// ShapeOf gives the type that the library decodes a parameter as: array,
// object, or "" for a primitive. Like the library, it looks at allOf, anyOf
// and oneOf before the type.
func ShapeOf(sr *openapi3.SchemaRef) string {
	seen := map[*openapi3.Schema]bool{}
	var shape func(sr *openapi3.SchemaRef, depth int) string
	shape = func(sr *openapi3.SchemaRef, depth int) string {
		if sr == nil || sr.Value == nil || depth > MaxDecodeDepth || seen[sr.Value] {
			return ""
		}
		s := sr.Value
		seen[s] = true // a schema met again gives "" again
		for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, m := range list {
				if k := shape(m, depth+1); k != "" {
					return k
				}
			}
		}
		// soleType, because unsupported calls this before parameterSchemas has
		// made a 3.1 [X, "null"] the nullable X of 3.0.
		switch t := soleType(s); t {
		case openapi3.TypeArray, openapi3.TypeObject:
			return t
		}
		return ""
	}
	return shape(sr, 0)
}

// JSONContent reports whether the value of a content parameter with this
// key is checked: as JSON, for application/json or a +json type.
func JSONContent(key string) bool {
	base, _, err := mime.ParseMediaType(key)
	return err == nil && JSONType(base)
}

// checkedSchemas gives the schemas that the check of a parameter reads: its
// schema, or that of its content if the value is JSON.
func checkedSchemas(p *openapi3.Parameter) []*openapi3.SchemaRef {
	out := []*openapi3.SchemaRef{p.Schema}
	if key, mt := OnlyEntry(p.Content); mt != nil && JSONContent(key) {
		out = append(out, mt.Schema)
	}
	return out
}

// OnlyEntry gives the entry of a content map, which has one.
func OnlyEntry(content openapi3.Content) (string, *openapi3.MediaType) {
	if len(content) == 0 {
		return "", nil
	}
	key := slices.Min(slices.Collect(maps.Keys(content)))
	return key, content[key]
}
