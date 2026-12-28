package oas

import (
	"bytes"
	"encoding/json/jsontext"
	"strings"
	"testing"
)

func TestScanJSON(t *testing.T) {
	nested := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for _, c := range []struct {
		name, body string
		values     int64
		code, rule string
	}{
		{"an object", `{"a":1,"b":[true,null,"x"]}`, 10, "", ""},
		{"scalars", `[0,0,0]`, 5, "", ""},
		{"empty objects", `[{},{}]`, 6, "", ""},
		{"members", `[{"a":1},{"a":1}]`, 10, "", ""},
		{"a string", `"x"`, 1, "", ""},
		{"white space around", " \t\r\n{}\n ", 2, "", ""},
		{"an escaped pair", `"\ud83d\ude00"`, 1, "", ""},
		{"the largest number", `[1.7976931348623157e308,-1.7976931348623157e308,5e-324,1e-400]`, 6, "", ""},
		{"a large exponent", `1e999`, 0, CodeInvalid, RuleNumber},
		{"a large negative number", `{"a":-1e400}`, 0, CodeInvalid, RuleNumber},
		{"a long integer", `1` + strings.Repeat("0", 400), 0, CodeInvalid, RuleNumber},
		{"a long fraction", `0.` + strings.Repeat("1", 100000), 1, "", ""},
		{"100 levels", nested(100), 200, "", ""},
		{"101 levels", nested(101), 0, CodeTooComplex, RuleDepth},
		{"101 levels of objects", strings.Repeat(`{"a":`, 101) + "1" + strings.Repeat("}", 101), 0, CodeTooComplex, RuleDepth},
		{"a duplicate name", `{"a":1,"a":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"a duplicate escaped name", `{"\u0061":1,"a":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"a nested duplicate", `[{"b":{"a":1,"a":2}}]`, 0, CodeInvalid, RuleDuplicateName},
		{"the same name in two objects", `[{"a":1},{"a":2}]`, 10, "", ""},
		{"invalid UTF-8", "\"\xff\"", 0, CodeInvalid, RuleUTF8},
		{"invalid UTF-8 in a name", "{\"\xc3\":1}", 0, CodeInvalid, RuleUTF8},
		{"an unpaired surrogate", `"\ud800"`, 0, CodeInvalid, RuleSyntax},
		{"a lone low surrogate", `"\udc00x"`, 0, CodeInvalid, RuleSyntax},
		{"a byte order mark", "\xef\xbb\xbf{}", 0, CodeInvalid, RuleByteOrderMark},
		{"two values", `{}{}`, 0, CodeInvalid, RuleTrailingData},
		{"two numbers", `0 1`, 0, CodeInvalid, RuleTrailingData},
		{"a leading zero", `01`, 0, CodeInvalid, RuleTrailingData},
		{"garbage after the value", `{} x`, 0, CodeInvalid, RuleTrailingData},
		{"a NUL after the value", "{}\x00", 0, CodeInvalid, RuleTrailingData},
		{"nothing", ``, 0, CodeInvalid, RuleSyntax},
		{"only white space", `  `, 0, CodeInvalid, RuleSyntax},
		{"a trailing comma", `[1,]`, 0, CodeInvalid, RuleSyntax},
		{"a missing colon", `{"a" 1}`, 0, CodeInvalid, RuleSyntax},
		{"a single quote", `{'a':1}`, 0, CodeInvalid, RuleSyntax},
		{"a comment", `{} // x`, 0, CodeInvalid, RuleTrailingData},
		{"a comment inside", `{/* x */}`, 0, CodeInvalid, RuleSyntax},
		{"NaN", `NaN`, 0, CodeInvalid, RuleSyntax},
		{"a plus sign", `+1`, 0, CodeInvalid, RuleSyntax},
		{"a control character", "\"a\tb\"", 0, CodeInvalid, RuleSyntax},
		{"an open array", `[1`, 0, CodeInvalid, RuleSyntax},
		{"a name that is no string", `{1:1}`, 0, CodeInvalid, RuleSyntax},
	} {
		t.Run(c.name, func(t *testing.T) {
			values, v := ScanJSON([]byte(c.body))
			switch {
			case c.code == "" && v != nil:
				t.Fatalf("refused: %+v", *v)
			case c.code == "" && values != c.values:
				t.Errorf("%d values, want %d", values, c.values)
			case c.code != "" && v == nil:
				t.Fatalf("accepted with %d values", values)
			case c.code != "" && (v.Code != c.code || v.Rule != c.rule || v.Status != 400 || v.In != InBody || v.At != ""):
				t.Errorf("violation %+v, want %s %s", *v, c.code, c.rule)
			}
		})
	}
}

// TestScanJSONBuildsNothing checks that the scan of a large body holds no
// copy of it: its allocations do not grow with the body.
func TestScanJSONBuildsNothing(t *testing.T) {
	allocs := func(n int) float64 {
		body := []byte("[" + strings.Repeat(`{"a":"bcdefgh","i":[1,2.5,true,null]},`, n) + "0]")
		return testing.AllocsPerRun(5, func() {
			if _, v := ScanJSON(body); v != nil {
				t.Fatal(*v)
			}
		})
	}
	small, large := allocs(10), allocs(100_000)
	if large > small+20 {
		t.Errorf("%v allocations for 4 MB, %v for 400 bytes", large, small)
	}
}

// FuzzScanJSON compares the scan with the strict validity of jsontext,
// which accepts one value with white space around it.
func FuzzScanJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,2,{"b":null}]}`, `{"a":1,"a":2}`, "\xef\xbb\xbf{}", `{}{}`, `"\ud800"`, "\"\xff\"", `[[[[]]]]`, ` 1 `, ``} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		values, v := ScanJSON(body)
		valid := jsontext.Value(body).IsValid() && !bytes.HasPrefix(body, byteOrderMark)
		switch {
		case v != nil && v.Rule == RuleNumber && valid:
			return // valid JSON, but a number that float64 cannot hold
		case v == nil && !valid:
			t.Fatalf("accepted %q", body)
		case v == nil && values < 1:
			t.Fatalf("no values in %q", body)
		case v != nil && v.Code == CodeInvalid && valid:
			t.Fatalf("refused %q with %s", body, v.Rule)
		case v != nil && v.Code == CodeTooComplex && !valid:
			t.Fatalf("too deep, but invalid: %q", body)
		}
	})
}

func BenchmarkScanJSON(b *testing.B) {
	body := []byte("[" + strings.Repeat(`{"number":"INV-2026-0001","amount":{"value":125.5,"currency":"EUR"},"paid":false},`, 100_000) + "0]")
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if _, v := ScanJSON(body); v != nil {
			b.Fatal(*v)
		}
	}
}
