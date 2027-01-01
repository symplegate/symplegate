package model

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/symplegate/symplegate/internal/source"
)

// Value is a field of a decoded resource: its value, the nodes it stands at
// and whether a SCHEMA finding leaves it out.
type Value[T any] struct {
	V T
	// Node is the value node and Key the key node, both nil if the field is
	// not set; Key is nil for a list item.
	Node, Key *source.Node
	// Path names the field in messages: keys joined by ".", list indexes
	// in brackets, without the leading spec.
	Path string
	// Unknown is true in a part that a SCHEMA finding leaves out (spec 001,
	// Follow-up findings) and for a value not of the expected type; V is
	// then not reliable.
	Unknown bool
}

// Set reports whether the field is set and known.
func (v Value[T]) Set() bool { return v.Node != nil && !v.Unknown }

// Part is a part of a resource that a SCHEMA finding leaves out as a whole:
// a client, API, plan, route, policy entry, signer or named entry. Other
// list items carry it too, for their position.
type Part struct {
	// Name is the key of a part in a map, empty for a list item.
	Name string
	// Node is the value node, Key the key node, nil for a list item.
	Node, Key *source.Node
	Path      string
	Unknown   bool
}

// cursor walks a document while decoding it.
type cursor struct {
	key, node *source.Node
	location  []string
	path      string
	// spec is true for the spec of a resource, whose fields are named
	// without it.
	spec    bool
	unknown func([]string) bool
}

func (c cursor) field(name string) cursor {
	k, v := c.node.Entry(name)
	out := cursor{key: k, node: v, location: child(c.location, name), unknown: c.unknown}
	switch {
	case len(c.location) == 0 && name == "spec":
		out.path, out.spec = "spec", true
	case c.spec || c.path == "":
		out.path = name
	default:
		out.path = c.path + "." + name
	}
	return out
}

func (c cursor) item(i int) cursor {
	return cursor{
		node:     c.node.Content[i],
		location: child(c.location, strconv.Itoa(i)),
		path:     c.path + "[" + strconv.Itoa(i) + "]",
		unknown:  c.unknown,
	}
}

func (c cursor) isUnknown() bool { return c.unknown(c.location) }

func (c cursor) part() Part {
	p := Part{Node: c.node, Key: c.key, Path: c.path, Unknown: c.isUnknown() || c.node == nil || c.node.Kind != source.Mapping}
	if c.key != nil {
		p.Name = c.key.Value
	}
	return p
}

func value[T any](c cursor, v T, ok bool) Value[T] {
	return Value[T]{V: v, Node: c.node, Key: c.key, Path: c.path, Unknown: c.isUnknown() || (c.node != nil && !ok)}
}

func child(location []string, token string) []string {
	out := make([]string, len(location), len(location)+1)
	copy(out, location)
	return append(out, token)
}

func str(c cursor) Value[string] {
	s, ok := c.node.Text()
	return value(c, s, ok)
}

func boolean(c cursor) Value[bool] {
	var b, ok bool
	if c.node != nil && c.node.Kind == source.Scalar && c.node.Tag == "!!bool" {
		v, _ := c.node.Plain()
		b, ok = v.(bool)
	}
	return value(c, b, ok)
}

// integer decodes an integer as JSON Schema counts it, so 1.0 is 1.
func integer(c cursor) Value[int64] {
	var i int64
	ok := false
	if c.node != nil && c.node.Kind == source.Scalar {
		v, bad := c.node.Plain()
		if len(bad) == 0 {
			i, ok = toInt(v)
		}
	}
	return value(c, i, ok)
}

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case float64:
		if n == math.Trunc(n) && n >= -0x1p63 && n < 0x1p63 {
			return int64(n), true
		}
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

// open decodes a map that a rule checks key by key, a contract's
// overrides: a value inside it that JSON cannot represent leaves out only
// itself (spec 001, Follow-up findings), so V holds the placeholder of
// source.Node.Plain there, and the map is unknown only if a SCHEMA finding
// leaves out the field.
func open(c cursor) Value[any] {
	if c.node == nil {
		return value[any](c, nil, true)
	}
	v, _ := c.node.Plain()
	return value(c, v, true)
}

// keysOut returns the keys of a map at or below which a SCHEMA finding lies,
// with true for one that is left out itself.
func keysOut(c cursor) map[string]bool {
	out := map[string]bool{}
	if c.node == nil || c.node.Kind != source.Mapping {
		return out
	}
	for i := 0; i+1 < len(c.node.Content); i += 2 {
		if f := c.field(c.node.Content[i].Value); f.holdsUnknown() {
			out[c.node.Content[i].Value] = f.isUnknown()
		}
	}
	return out
}

func (c cursor) holdsUnknown() bool {
	if c.isUnknown() {
		return true
	}
	switch c.node.Kind {
	case source.Mapping:
		return len(keysOut(c)) > 0
	case source.Sequence:
		for i := range c.node.Content {
			if c.item(i).holdsUnknown() {
				return true
			}
		}
	}
	return false
}

// raw decodes any value as Plain converts it, for config, rateLimit and
// configSchema, which later checks read as JSON.
func raw(c cursor) Value[any] {
	if c.node == nil {
		return value[any](c, nil, true)
	}
	v, bad := c.node.Plain()
	return value(c, v, len(bad) == 0)
}

func list[T any](c cursor, each func(cursor) T) Value[[]T] {
	ok := c.node == nil || c.node.Kind == source.Sequence
	var items []T
	if c.node != nil && ok {
		for i := range c.node.Content {
			items = append(items, each(c.item(i)))
		}
	}
	return value(c, items, ok)
}

func strs(c cursor) Value[[]Value[string]] { return list(c, str) }

// named decodes a map whose keys are names or other free keys.
func named[T any](c cursor, each func(cursor) T) Value[map[string]T] {
	ok := c.node == nil || c.node.Kind == source.Mapping
	var items map[string]T
	if c.node != nil && ok {
		items = map[string]T{}
		for i := 0; i+1 < len(c.node.Content); i += 2 {
			name := c.node.Content[i].Value
			if _, dup := items[name]; !dup {
				items[name] = each(c.field(name))
			}
		}
	}
	return value(c, items, ok)
}

// object decodes a map with fixed fields. The struct is always there, so
// that its fields can be read without a check; Node says whether it is set.
func object[T any](c cursor, each func(cursor) *T) Value[*T] {
	ok := c.node == nil || c.node.Kind == source.Mapping
	return value(c, each(c), ok)
}
