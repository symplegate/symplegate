package changed

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   string
		want []Line
	}{
		{"lines", "a.yaml\nb/c.yaml\n", []Line{{1, "a.yaml"}, {2, "b/c.yaml"}}},
		{"blank lines and carriage returns", "\r\na.yaml\r\n\n  \n", []Line{{2, "a.yaml"}, {4, "  "}}},
		{"spaces belong to the path", " a b.yaml ", []Line{{1, " a b.yaml "}}},
		{"byte-order mark once", "\xef\xbb\xbfa.yaml\n\xef\xbb\xbfb.yaml", []Line{{1, "a.yaml"}, {2, "\xef\xbb\xbfb.yaml"}}},
		{"Git quoting", `"caf\303\251.yaml"` + "\n" + `"a\"b\\c\td.yaml"`, []Line{{1, "café.yaml"}, {2, "a\"b\\c\td.yaml"}}},
		{"every escape", `"a\ab\bc\nd\ve\ff\rg.yaml"`, []Line{{1, "a\ab\bc\nd\ve\ff\rg.yaml"}}},
		{"a quote inside is no quoting", `a"b".yaml`, []Line{{1, `a"b".yaml`}}},
		{"one quote alone", `"`, []Line{{1, `"`}}},
		{"no trailing newline", "a.yaml", []Line{{1, "a.yaml"}}},
		{"empty", "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"NUL byte", "a.yaml\nb\x00.yaml\n", "line 2 holds a NUL byte"},
		{"unknown escape", `"a\qb"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"short octal", `"a\30"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"octal above a byte", `"a\400"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"backslash at the end", `"a\"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"unescaped quote", `"a"b"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"decodes to NUL", `"a\000b"`, "line 1 is quoted but does not decode as Git quotes paths"},
		{"decodes to nothing", `""`, "line 1 is quoted but does not decode as Git quotes paths"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.in))
			if err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}
