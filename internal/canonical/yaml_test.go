package canonical

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestYAML(t *testing.T) {
	type m = map[string]any
	for _, c := range []struct {
		name string
		tree any
		want string
	}{
		{"empty map", m{}, "{}\n"},
		{"empty list", []any{}, "[]\n"},
		{"scalars", m{"n": json.Number("4294967295"), "f": json.Number("0.5"), "t": true, "x": false, "z": nil},
			"\"f\": 0.5\n\"n\": 4294967295\n\"t\": true\n\"x\": false\n\"z\": null\n"},
		{"keys by bytes", m{"b": "", "a_": "", "a": "", "B": "", "ä": "", "@type": ""},
			"\"@type\": \"\"\n\"B\": \"\"\n\"a\": \"\"\n\"a_\": \"\"\n\"b\": \"\"\n\"ä\": \"\"\n"},
		{"nested", m{"a": m{"b": []any{m{"c": "1", "d": []any{"x"}}, []any{"y", []any{}, m{}}, "z"}, "e": m{}, "f": []any{}}},
			"\"a\":\n  \"b\":\n    - \"c\": \"1\"\n      \"d\":\n        - \"x\"\n    - - \"y\"\n      - []\n      - {}\n    - \"z\"\n  \"e\": {}\n  \"f\": []\n"},
		{"list at the top", []any{m{"a": m{"b": "c"}}}, "- \"a\":\n    \"b\": \"c\"\n"},
		{"words that YAML reads in other ways", []any{"on", "y", "no", "null", "~", "1e3", "0x1f", "017", "", "- a", "a: b", "#"},
			"- \"on\"\n- \"y\"\n- \"no\"\n- \"null\"\n- \"~\"\n- \"1e3\"\n- \"0x1f\"\n- \"017\"\n- \"\"\n- \"- a\"\n- \"a: b\"\n- \"#\"\n"},
		{"characters", []any{`a"b\c`, "a\nb", "\t\r\x00\x7f", "\u0085\u00a0\u2028\ufeff", "ü\U0001F600", "\U000E0001", "\uffff"},
			"- \"a\\\"b\\\\c\"\n- \"a\\nb\"\n- \"\\u0009\\u000D\\u0000\\u007F\"\n- \"\\u0085\\u00A0\\u2028\\uFEFF\"\n- \"ü\U0001F600\"\n- \"\\U000E0001\"\n- \"\\uFFFF\"\n"},
		{"key with characters", m{"a: \n#": "b"}, "\"a: \\n#\": \"b\"\n"},
	} {
		got, err := YAML(c.tree)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.name, err, got, c.want)
		}
	}
	long := strings.Repeat("long ", 100)
	if got, _ := YAML(map[string]any{"a": long}); bytes.Count(got, []byte("\n")) != 1 {
		t.Errorf("a long string is folded:\n%s", got)
	}
	for _, bad := range []any{1, 1.5, []string{"a"}, map[string]any{"a": []any{struct{}{}}}} {
		if got, err := YAML(bad); err == nil {
			t.Errorf("%#v gives %q", bad, got)
		}
	}
}

// Random trees read back with a YAML library are equal, and written twice
// give the same bytes.
func TestYAMLReadsBack(t *testing.T) {
	tree := randomTrees(rand.New(rand.NewPCG(1, 2)))
	// plain replaces the numbers by what the library reads.
	var plain func(v any) any
	plain = func(v any) any {
		switch v := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, x := range v {
				out[k] = plain(x)
			}
			return out
		case []any:
			out := []any{}
			for _, x := range v {
				out = append(out, plain(x))
			}
			return out
		case json.Number:
			if i, err := v.Int64(); err == nil {
				return int(i)
			}
			f, _ := v.Float64()
			return f
		}
		return v
	}
	for range 5000 {
		v := tree(4)
		got, err := YAML(v)
		if err != nil {
			t.Fatal(err)
		}
		var back any
		if err := yaml.Unmarshal(got, &back); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if want := plain(v); !reflect.DeepEqual(back, want) {
			t.Fatalf("read back as %#v, want %#v\n%s", back, want, got)
		}
		if again, _ := YAML(v); !bytes.Equal(got, again) {
			t.Fatalf("not stable:\n%s\n%s", got, again)
		}
	}
}

// randomTrees returns a function that returns another tree each time, at most
// so deep.
func randomTrees(r *rand.Rand) func(depth int) any {
	alphabet := []rune("ab01-:#?!&*%@`'\"\\{}[],|> \n\t\r.~\x00\u0085\u00a0\u2028\ufeffäß\U0001F600\U000E0001")
	text := func() string {
		out := make([]rune, r.IntN(6))
		for i := range out {
			out[i] = alphabet[r.IntN(len(alphabet))]
		}
		return string(out)
	}
	var tree func(depth int) any
	tree = func(depth int) any {
		n := r.IntN(8)
		if depth == 0 {
			n = 2 + r.IntN(6)
		}
		switch n {
		case 0:
			out := map[string]any{}
			for range r.IntN(4) {
				out[text()] = tree(depth - 1)
			}
			return out
		case 1:
			out := []any{}
			for range r.IntN(4) {
				out = append(out, tree(depth-1))
			}
			return out
		case 2:
			return r.IntN(2) == 0
		case 3:
			return nil
		case 4:
			return json.Number([]string{"0", "-1", "4294967295", "0.5"}[r.IntN(4)])
		}
		return text()
	}
	return tree
}

// YAML reads no longer key on the line of its value, although the library
// here does.
func TestYAMLKeyLength(t *testing.T) {
	for key, ok := range map[string]bool{
		strings.Repeat("ä", 1022): true, strings.Repeat("ä", 1023): false, strings.Repeat("a", 1023): false, strings.Repeat(`"`, 511): true, strings.Repeat(`"`, 512): false,
	} {
		if _, err := YAML(map[string]any{key: "v"}); (err == nil) != ok {
			t.Errorf("a key of %d bytes: %v", len(key), err)
		} else if err != nil && strings.Contains(err.Error(), key[:20]) {
			t.Errorf("the error holds the key: %v", err)
		}
	}
}
