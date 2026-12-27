package source

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// BadKey is the only key of the map that stands in for a value JSON cannot
// represent. It starts with the byte 0xFF, which is no valid UTF-8, so no
// YAML document can hold it: the parser rejects such a byte, and escapes
// decode to valid UTF-8.
const BadKey = "\xffgwr-bad"

// Bad is a value that JSON cannot represent, and where it is: map keys and
// list indexes, one token each, as in a JSON Schema instance location.
type Bad struct {
	Node     *Node
	Location []string
}

// Plain converts the node into the value a JSON document would give:
// map[string]any, []any, string, bool, int64, float64, json.Number or nil.
// Dates keep their text. A value that JSON cannot represent (.inf, .nan, an integer
// outside the range of a signed 64-bit integer, also one written as 1e20 or
// 1.0e19, because JSON Schema counts it as an integer, a number beyond the
// range of float64 and one so small that float64 makes it 0) is returned in bad,
// in document order. In v it becomes a map with the one key BadKey and the
// index in bad, so that it equals no other value.
func (n *Node) Plain() (v any, bad []Bad) {
	v = n.plain(nil, &bad)
	return v, bad
}

func (n *Node) plain(location []string, bad *[]Bad) any {
	n = n.Resolved()
	switch n.Kind {
	case Mapping:
		m := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Resolved().Value
			m[key] = n.Content[i+1].plain(append(location[:len(location):len(location)], key), bad)
		}
		return m
	case Sequence:
		items := make([]any, len(n.Content))
		for i, item := range n.Content {
			items[i] = item.plain(append(location[:len(location):len(location)], strconv.Itoa(i)), bad)
		}
		return items
	}
	switch n.Tag {
	case "!!null":
		return nil
	case "!!bool":
		if b, ok := n.decoded.(bool); ok && n.decodedErr == nil {
			return b
		}
	case "!!int":
		if n.decodedErr == nil {
			switch i := n.decoded.(type) {
			case int:
				return int64(i)
			case int64:
				return i
			}
		}
		// a uint64 above the int64 range, or a value that does not decode
	case "!!float":
		if f, ok := n.decoded.(float64); ok && n.decodedErr == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			if v, ok := floatValue(n.Value, f); ok {
				return v
			}
		}
	default: // !!str, !!timestamp
		return n.Value
	}
	*bad = append(*bad, Bad{Node: n, Location: location})
	return map[string]any{BadKey: len(*bad) - 1}
}

// floatValue returns the value of a !!float scalar with text and the finite
// value f, and false for an integer, as JSON Schema counts integers, outside
// the range of a signed 64-bit integer and for a number that is 0 only in
// float64. The exact text decides where it
// parses, f otherwise. Where float64 would change what the value is, the
// exact value is returned: an integer of the range as int64, so that
// 12345678901234567.0 stays that integer, and a number with a fractional
// part that rounds to an integer as json.Number, which the JSON Schema
// library compares exactly.
func floatValue(text string, f float64) (any, bool) {
	exact := strings.ReplaceAll(text, "_", "")
	if digits, _, _ := strings.Cut(strings.ToLower(exact), "e"); f == 0 && strings.ContainsAny(digits, "123456789") {
		return nil, false
	}
	r, parsed := new(big.Rat).SetString(exact)
	switch {
	case !parsed:
		if f == math.Trunc(f) && (f >= 0x1p63 || f < -0x1p63) {
			return nil, false
		}
	case r.IsInt() && !r.Num().IsInt64():
		return nil, false
	case r.IsInt():
		return r.Num().Int64(), true
	case !r.IsInt() && f == math.Trunc(f):
		return json.Number(exact), true
	}
	return f, true
}

// At returns the key node and the value at a JSON Schema instance location:
// map keys and list indexes, one token each. The key node is nil for the
// root and for list items. ok is false if the location does not exist.
func (n *Node) At(location []string) (key, value *Node, ok bool) {
	value = n
	for _, token := range location {
		switch value.Kind {
		case Mapping:
			k, v := value.Entry(token)
			if k == nil {
				return nil, nil, false
			}
			key, value = k, v
		case Sequence:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(value.Content) {
				return nil, nil, false
			}
			key, value = nil, value.Content[i]
		default:
			return nil, nil, false
		}
	}
	return key, value, true
}

// Number returns the exact value of a number as it is written, false for a
// node that is no number or one that JSON cannot represent.
func (n *Node) Number() (*big.Rat, bool) {
	if n = n.Resolved(); n == nil || n.Kind != Scalar || n.Tag != "!!int" && n.Tag != "!!float" {
		return nil, false
	}
	v, bad := n.Plain()
	if len(bad) > 0 {
		return nil, false
	}
	if n.Tag == "!!float" {
		if r, ok := new(big.Rat).SetString(strings.ReplaceAll(n.Value, "_", "")); ok {
			return r, true
		}
	}
	return Number(v)
}

// Equal compares two values that Plain returns as JSON Schema does: numbers
// by value, whether int64, float64 or json.Number.
func Equal(a, b any) bool {
	if x, ok := Number(a); ok {
		y, ok := Number(b)
		return ok && x.Cmp(y) == 0
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if w, ok := y[k]; !ok || !Equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// Number returns the exact value of a number that Plain returns.
func Number(v any) (*big.Rat, bool) {
	switch n := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(n), true
	case float64:
		return new(big.Rat).SetFloat64(n), true
	case json.Number:
		return new(big.Rat).SetString(string(n))
	}
	return nil, false
}

// Decimal writes a number with all its digits, without an exponent and
// without zeros at the end.
func Decimal(n *big.Rat) string {
	digits, _ := n.FloatPrec() // exact, as every number in YAML is a decimal fraction
	return n.FloatString(digits)
}
