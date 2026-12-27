package canonical

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func readJSON(s string) (any, error) {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	return v, d.Decode(&v)
}

func TestJSON(t *testing.T) {
	for in, want := range map[string]string{
		"{\"b\":\"ü<&\u2028\u007f\", \"~\":3, \"ü\":2, \"a\":1}": `{"a":1,"b":"\u00fc<&\u2028\u007f","~":3,"\u00fc":2}`,
		`{"a": [], "b": {}, "c": null, "d": [1.50, 1e3, true]}`:  `{"a":[],"b":{},"c":null,"d":[1.50,1e3,true]}`,
		`["\u0000\n\"\\/\ud83d\ude00"]`:                          `["\u0000\n\"\\/\ud83d\ude00"]`,
	} {
		v, err := readJSON(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := JSON(v); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// Whatever a value holds, its JSON says the same in printable ASCII.
func FuzzJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,2.50,"x"]}`, "\"Z\u00fc \u2028\x7f\"", `{"ä":null,"\u0000":"\ud83d\ude00"}`, `12345678901234567890.10`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := readJSON(s)
		if err != nil {
			return
		}
		got := JSON(v)
		if strings.ContainsFunc(got, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("%q holds more than printable ASCII", got)
		}
		again, err := readJSON(got)
		if err != nil {
			t.Fatalf("%q cannot be read: %v", got, err)
		}
		a, _ := json.Marshal(v)
		if b, _ := json.Marshal(again); !bytes.Equal(a, b) {
			t.Errorf("%q says something else than %q", got, s)
		}
	})
}
