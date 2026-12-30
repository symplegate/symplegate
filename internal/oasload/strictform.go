package oasload

import (
	"encoding/json"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
)

// ScalarTypes is the set of types that the schemas of a value list.
type ScalarTypes uint8

const (
	TypeBoolean ScalarTypes = 1 << iota
	TypeInteger
	TypeNumber
	TypeString
	TypeOther // array, object or null, which a value of a form never is
)

// typesOf gives the types that schemas list, through $ref, allOf, anyOf and
// oneOf (EachMember), and for a schema without type those of its enum and
// its const, as the library reads such a parameter.
func typesOf(schemas []*openapi3.SchemaRef) ScalarTypes {
	var t ScalarTypes
	for _, sr := range schemas {
		EachMember(sr, func(s *openapi3.Schema) bool {
			t |= OwnTypes(s)
			return false
		})
	}
	return t
}

// OwnTypes gives the types that one schema lists, and for a schema without
// type those of its enum and its const.
func OwnTypes(s *openapi3.Schema) ScalarTypes {
	var t ScalarTypes
	list := s.Type.Slice()
	for _, typ := range list {
		t |= typeNamed(typ)
	}
	if len(list) == 0 {
		for _, v := range s.Enum {
			t |= typeOfValue(v)
		}
		if s.Const != nil {
			t |= typeOfValue(s.Const)
		}
	}
	return t
}

func typeNamed(typ string) ScalarTypes {
	switch typ {
	case openapi3.TypeBoolean:
		return TypeBoolean
	case openapi3.TypeInteger:
		return TypeInteger
	case openapi3.TypeNumber:
		return TypeNumber
	case openapi3.TypeString:
		return TypeString
	}
	return TypeOther
}

func typeOfValue(v any) ScalarTypes {
	switch v.(type) {
	case bool:
		return TypeBoolean
	case string:
		return TypeString
	case float64, float32, int, int64, int32, uint64, json.Number:
		return TypeNumber
	}
	return TypeOther
}

// Reading is how the values of a name are read: the types of a value, and
// whether the name is an array, as the library decodes a parameter
// (ShapeOf), with the types of its items. JSON reports whether a part of a
// multipart body for the name must be JSON: one of its schemas is an
// object or an array of objects (spec 010, JSON parts).
type Reading struct {
	Types, Items ScalarTypes
	Array, JSON  bool
}

// Or gives the reading of a name that both readings cover.
func (r Reading) Or(o Reading) Reading {
	return Reading{Types: r.Types | o.Types, Items: r.Items | o.Items, Array: r.Array || o.Array, JSON: r.JSON || o.JSON}
}

// readingOf gives the reading of the schemas that cover a name.
func readingOf(schemas []*openapi3.SchemaRef) Reading {
	r := Reading{Types: typesOf(schemas)}
	var items []*openapi3.SchemaRef
	for _, sr := range schemas {
		switch ShapeOf(sr) {
		case openapi3.TypeArray:
			r.Array = true
			r.JSON = r.JSON || slices.ContainsFunc(AllItems(sr, nil), func(items *openapi3.SchemaRef) bool { return ShapeOf(items) == openapi3.TypeObject })
		case openapi3.TypeObject:
			r.JSON = true
		}
		items = AllItems(sr, items)
	}
	r.Items = typesOf(items)
	return r
}

// FieldProp is a property that the schemas on the value of a form or a
// multipart body declare.
type FieldProp struct {
	Name string
	// Schemas are those of properties in the schemas on the value that
	// declare the name, in their order.
	Schemas []*openapi3.SchemaRef
	// Read is how its values are read: by these schemas and by those of
	// the keys of patternProperties that cover the name.
	Read Reading
	// Shape is the type that the library decodes it as: array, object or
	// "" (ShapeOf of the first of schemas that has one).
	Shape         string
	Serialization *openapi3.SerializationMethod // of its encoding, form with explode true without one
	// Ranges are the media ranges of the encoding.contentType of a part of
	// a multipart body for the name, nil without one.
	Ranges []string
}

// Deep reports whether the property is an object with style deepObject.
func (p *FieldProp) Deep() bool {
	return p.Shape == openapi3.TypeObject && p.Serialization.Style == openapi3.SerializationDeepObject
}
