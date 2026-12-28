package canonical

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// found returns what Strings finds, one line each.
func found(data []byte) ([]string, error) {
	var out []string
	err := Strings(data, func(at []string, text string, key bool) {
		out = append(out, event(at, text, key))
	})
	return out, err
}

func event(at []string, text string, key bool) string {
	return fmt.Sprintf("%q %q %v", at, text, key)
}

func TestStrings(t *testing.T) {
	type m = map[string]any
	data, err := YAML(m{"a: \"\n": []any{m{"b": "x: y", "c": m{}}, []any{"d\\", json.Number("-1.5"), nil, true}, []any{}}, "e": "\u0085\U000E0001ü", "f": m{"g": "", "h": "- i"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := found(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	want := []string{`[] "a: \"\n" true`, `["a: \"\n" "-"] "b" true`, `["a: \"\n" "-" "b"] "x: y" false`, `["a: \"\n" "-"] "c" true`, `["a: \"\n" "-" "-"] "d\\" false`,
		`[] "e" true`, `["e"] "\u0085\U000e0001ü" false`, `[] "f" true`, `["f"] "g" true`, `["f" "g"] "" false`, `["f"] "h" true`, `["f" "h"] "- i" false`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for text, line := range map[string]int{
		"": 1, "\n": 1, "{}": 1, "a: 1\n": 1, "\"a\": b\n": 1, "\"a\":1\n": 1, "\"a\": \n": 1, "\"a\": \"b\" # c\n": 1, "\"a\": 'b'\n": 1,
		"\"a\": 1\n---\n": 2, "\"a\": \"b\n": 1, "\"a\": \"\\x24\"\n": 1, "\"a\": \"\\u00e4\"\n": 1, "\"a\": \"\\u00FF\"\n": 1, "\"a\": \"\\u0041\"\n": 1, "\"a\": \"\u0085\"\n": 1, "\"a\": \"\u2028\"\n": 1, "\"a\": \"\ufeff\"\n": 1, "\"a\": \"\ue000\"\n": 1, "\"a\": \"\x00\"\n": 1, "\"a\": \"\xff\"\n": 1,
		"\"a\": {\"b\": 1}\n": 1, "\"a\": [1, 2]\n": 1, "\"a\": &x 1\n": 1, "\"a\": \"\\\"\n": 1, "\"a\" \"b\"\n": 1, "\"a\": 0x1f\n": 1, "\"a\": 1\r\n": 1,
		// A document that is indented as a whole, or in another way.
		"  \"a\": 1\n": 1, "\"a\":\n   \"b\": 1\n": 2, "\"a\":\n\"b\": 1\n": 2, "\"a\":\n- 1\n": 2, "\"a\":\n  - 1\n - 2\n": 3, "\"a\": 1\n  \"b\": 1\n": 2,
		// A value that another reader joins from several lines.
		"\"a\": 1\n  \"b\"\n": 2, "\"a\":\n  1\n": 2, "\"a\":\n  \"b\"\n": 2, "\"a\":\n  {}\n": 2, "\"a\":\n": 2, "- 1\n  2\n": 2, "1\n2\n": 2,
		// Keys in another order, twice, and one that is too long.
		"\"b\": 1\n\"a\": 1\n": 2, "\"a\": 1\n\"a\": 1\n": 2, "\"a\": 1\n\"b\"\n": 2, "\"a\": 1\n- 1\n": 2, "- 1\n\"a\": 1\n": 2,
		"\"" + strings.Repeat("a", maxKey) + "\": 1\n": 1,
		strings.Repeat("- ", maxDepth+2) + "1\n":       1,
	} {
		if _, err := found([]byte(text)); err == nil || err.Error() != fmt.Sprintf("line %d is not canonical YAML", line) {
			t.Errorf("%q: %v, want line %d", text, err, line)
		}
	}
	for _, text := range []string{"{}\n", "[]\n", "\"a\"\n", "1\n", "null\n", "- - - 1\n", "\"" + strings.Repeat("a", maxKey) + "\"\n", "\"" + strings.Repeat("a", maxKey-2) + "\": 1\n", strings.Repeat("- ", maxDepth) + "1\n"} {
		if _, err := found([]byte(text)); err != nil {
			t.Errorf("%.40q: %v", text, err)
		}
	}
}

// Characters that a later release of Go can print stand in both forms, also
// one that no version of Unicode has yet.
func TestStringsOfAnotherGo(t *testing.T) {
	for text, want := range map[string]string{
		`"\U0001FAE9"`: "\U0001FAE9", "\"\U0001FAE9\"": "\U0001FAE9", `"\U0003FFF0"`: "\U0003FFF0", "\"\U0003FFF0\"": "\U0003FFF0",
		"\"ü\\n\U0001FAE9\\U0001FAE9\\\\\"": "ü\n\U0001FAE9\U0001FAE9\\", `"\u0394"`: "Δ",
	} {
		if got, err := found([]byte(text + "\n")); err != nil || !slices.Equal(got, []string{event(nil, want, false)}) {
			t.Errorf("%s: %q, %v", text, got, err)
		}
	}
}

// Whatever Strings accepts holds the same strings for a YAML library, also
// text that is almost canonical.
func TestStringsAsYAML(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	tree := randomTrees(r)
	var walk func(at []string, v any, out *[]string)
	walk = func(at []string, v any, out *[]string) {
		switch v := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for key := range v {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				*out = append(*out, event(at, key, true))
				walk(append(slices.Clip(at), key), v[key], out)
			}
		case []any:
			for _, item := range v {
				walk(append(slices.Clip(at), "-"), item, out)
			}
		case string:
			*out = append(*out, event(at, v, false))
		}
	}
	accepted := 0
	for range 60000 {
		data, err := YAML(tree(4))
		if err != nil {
			t.Fatal(err)
		}
		if r.IntN(10) > 0 { // change one place, or the order of two lines
			at := r.IntN(len(data))
			lines := strings.SplitAfter(string(data), "\n")
			i, j := r.IntN(len(lines)), r.IntN(len(lines))
			switch r.IntN(4) {
			case 0:
				data = slices.Delete(data, at, at+1)
			case 1:
				data = slices.Insert(data, at, " \n\":-1a\\{"[r.IntN(9)])
			case 2:
				lines[i], lines[j] = lines[j], lines[i]
				data = []byte(strings.Join(lines, ""))
			case 3:
				lines[i] = "  " + lines[i]
				data = []byte(strings.Join(lines, ""))
			}
		}
		got, err := found(data)
		if err != nil {
			continue
		}
		accepted++
		var back any
		if err := yaml.Unmarshal(data, &back); err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		var want []string
		walk(nil, back, &want)
		if !slices.Equal(got, want) {
			t.Fatalf("got\n%s\nwant\n%s\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
	}
	if accepted < 6000 || accepted > 50000 {
		t.Errorf("%d texts are accepted", accepted)
	}
}

// Replace gives what YAML writes for the changed tree.
func TestReplace(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	tree := randomTrees(r)
	var other func(v any, swap func(string) (any, bool)) any
	other = func(v any, swap func(string) (any, bool)) any {
		switch v := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for key, item := range v {
				out[key] = other(item, swap)
			}
			return out
		case []any:
			out := []any{}
			for _, item := range v {
				out = append(out, other(item, swap))
			}
			return out
		case string:
			if x, ok := swap(v); ok {
				return x
			}
		}
		return v
	}
	changed := 0
	for range 20000 {
		v := tree(4)
		data, err := YAML(v)
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]any{}
		swap := func(text string) (any, bool) {
			if _, ok := values[text]; !ok {
				values[text] = []any{tree(2), nil}[r.IntN(2)]
			}
			return values[text], values[text] != nil
		}
		want, err := YAML(other(v, swap))
		if err != nil {
			t.Fatal(err)
		}
		got, err := Replace(data, swap)
		if err != nil || string(got) != string(want) {
			t.Fatalf("%v, got\n%s\nwant\n%s\nfrom\n%s", err, got, want, data)
		}
		if string(got) != string(data) {
			changed++
		}
	}
	if changed < 4000 {
		t.Errorf("only %d of the trees changed", changed)
	}
	if _, err := Replace([]byte("a: 1\n"), func(string) (any, bool) { return nil, false }); err == nil || err.Error() != "line 1 is not canonical YAML" {
		t.Errorf("another form: %v", err)
	}
	if _, err := Replace([]byte("\"a\"\n"), func(string) (any, bool) { return 1, true }); err == nil {
		t.Error("a value of another type passed")
	}
}
