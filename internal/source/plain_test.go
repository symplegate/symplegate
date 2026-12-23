package source

import (
	"encoding/json"
	"reflect"
	"testing"
)

func plainOf(t *testing.T, in string) (any, []Bad) {
	t.Helper()
	docs, problems := Parse("f", []byte(in))
	if len(problems) != 0 || len(docs) != 1 {
		t.Fatalf("%q: %d documents, problems %v", in, len(docs), problems)
	}
	return docs[0].Root.Plain()
}

func TestPlainValues(t *testing.T) {
	v, bad := plainOf(t, "s: text\nd: 2027-12-31\nqd: '2027-12-31'\ni: 8\no: 0755\nf: 1.5\nn1: 1.0\ne: 1e3\nb: true\nnull: ~\nl: [1, a]\nm: {k: v}\noff: off\n")
	want := map[string]any{
		"s": "text", "d": "2027-12-31", "qd": "2027-12-31", "i": int64(8), "o": int64(493), "f": 1.5, "n1": int64(1), "e": int64(1000),
		"b": true, "null": nil, "l": []any{int64(1), "a"}, "m": map[string]any{"k": "v"}, "off": "off",
	}
	if len(bad) != 0 || !reflect.DeepEqual(v, want) {
		t.Errorf("got %#v, bad %v", v, bad)
	}
}

// Values JSON cannot represent are reported, each once, and become a map
// that equals no other value.
func TestPlainUnrepresentable(t *testing.T) {
	v, bad := plainOf(t, "a: .inf\nb: -.inf\nc: .nan\nd: 9223372036854775808\ne: 99999999999999999999\nf: -9223372036854775809\ng: 1e20\nh: -1.0e19\ni: 9223372036854775808.0\nj: 1.5e300\nok: 9223372036854775807\nmin: -9223372036854775808\nfmin: -9223372036854775808.0\nfloat: 1.5e18\nfmax: 9223372036854775807.0\nfrac: 9223372036854775807.4\nsep: 1_000_000_000_000_000_000_000\nbig: 12345678901234567.0\nexp: 1.2345678901234567e16\n")
	m := v.(map[string]any)
	var lines []int
	for _, b := range bad {
		lines = append(lines, b.Node.Line)
	}
	if !reflect.DeepEqual(lines, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 17}) {
		t.Errorf("bad nodes at lines %v, want 1 to 10 and 17", lines)
	}
	for i, key := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		if !reflect.DeepEqual(m[key], map[string]any{BadKey: i}) {
			t.Errorf("%s: got %#v, want the placeholder %d", key, m[key], i)
		}
	}
	if m["ok"] != int64(9223372036854775807) || m["min"] != int64(-9223372036854775808) || m["fmin"] != int64(-9223372036854775808) || m["float"] != int64(1500000000000000000) || m["fmax"] != int64(9223372036854775807) || m["frac"] != json.Number("9223372036854775807.4") ||
		m["big"] != int64(12345678901234567) || m["exp"] != int64(12345678901234567) {
		t.Errorf("got %#v", m)
	}
	_, bad = plainOf(t, "l: [1, {x: .nan}]\n")
	if len(bad) != 1 || !reflect.DeepEqual(bad[0].Location, []string{"l", "1", "x"}) {
		t.Errorf("nested: got %+v", bad)
	}
}

func TestAt(t *testing.T) {
	docs, _ := Parse("f", []byte("spec:\n  routes:\n    - path: /a\n    - path: /b\n"))
	root := docs[0].Root
	k, v, ok := root.At([]string{"spec", "routes", "1", "path"})
	if !ok || k.Value != "path" || k.Line != 4 || v.Value != "/b" {
		t.Errorf("got %+v %+v %v", k, v, ok)
	}
	if k, v, ok := root.At([]string{"spec", "routes", "0"}); !ok || k != nil || v.Line != 3 {
		t.Errorf("list item: got %+v %+v %v", k, v, ok)
	}
	if k, v, ok := root.At(nil); !ok || k != nil || v != root {
		t.Errorf("root: got %+v %+v %v", k, v, ok)
	}
	for _, loc := range [][]string{{"nope"}, {"spec", "routes", "2"}, {"spec", "routes", "x"}, {"spec", "routes", "0", "path", "deeper"}} {
		if _, _, ok := root.At(loc); ok {
			t.Errorf("%v: found", loc)
		}
	}
}
