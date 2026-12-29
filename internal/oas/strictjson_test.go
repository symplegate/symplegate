package oas

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"reflect"
	"runtime"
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
		// Two names of one object that are the same under Unicode case
		// folding are duplicates too (decided, Andreas, 2026-12-28).
		{"a name in another case", `{"qty":1,"QTY":-5}`, 0, CodeInvalid, RuleDuplicateName},
		{"a name in mixed case", `{"Qty":1,"qtY":-5}`, 0, CodeInvalid, RuleDuplicateName},
		{"a long s", `{"sku":1,"\u017fku":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"a Kelvin sign", "{\"k\":1,\"\u212a\":2}", 0, CodeInvalid, RuleDuplicateName},
		{"a dotted capital I", `{"\u0130":1,"i":2}`, 0, CodeInvalid, RuleDuplicateName}, // Jackson in a Turkish JVM
		{"a dotless small i", `{"\u0131":1,"I":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"a fold among many names", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"B":1}`, 0, CodeInvalid, RuleDuplicateName},
		// The sort of an object of more than 8 names puts this pair first.
		{"a fold that sorts first", `{"A":1,"a":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"i":1}`, 0, CodeInvalid, RuleDuplicateName},
		{"a fold that sorts last", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"z":1,"Z":1}`, 0, CodeInvalid, RuleDuplicateName},
		{"many names without a fold", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"i":1}`, 20, "", ""},
		{"a nested fold", `[{"b":{"a":1,"A":2}}]`, 0, CodeInvalid, RuleDuplicateName},
		{"a fold after a nested object", `{"a":{"x":1,"y":2},"A":1}`, 0, CodeInvalid, RuleDuplicateName},
		{"one case in two objects", `[{"a":1},{"A":2}]`, 10, "", ""},
		{"one case at two levels", `{"a":{"A":1}}`, 7, "", ""},
		{"names that differ once folded", `{"ab":1,"a_b":1,"áb":1,"ab ":1}`, 10, "", ""},
		{"many names that differ once folded", `{"ab":1,"a_b":1,"áb":1,"ab ":1,"a\"b":1,"a\"c":1,"a\\b":1,"b":1,"c":1}`, 20, "", ""},
		// An object of 3,000 names spans three chunks of the scan.
		{"many names", manyNames(3000, -1, ""), 6002, "", ""},
		{"a fold across chunks", manyNames(3000, 2500, "N5"), 0, CodeInvalid, RuleDuplicateName},
		{"a fold in a later chunk", manyNames(3000, 2999, "N2000"), 0, CodeInvalid, RuleDuplicateName},
		{"an escaped fold among many names", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"\u0042":1}`, 0, CodeInvalid, RuleDuplicateName},
		// The scan reads the escapes of a name rune by rune.
		{"an escaped pair and its rune", "{\"\\ud83d\\ude00\":1,\"\U0001F600\":2}", 0, CodeInvalid, RuleDuplicateName},
		{"escapes in upper and lower case", `{"\u00C9":1,"\u00e9":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"short escapes and their runes", `{"\/\b\f\n\r\t\"\\":1,"/\u0008\u000c\u000A\u000d\u0009\u0022\u005c":2}`, 0, CodeInvalid, RuleDuplicateName},
		{"escapes that differ", `{"\u00e9a":1,"\u00e9":1,"\n":1,"\r":1,"\ud83d\ude00":1,"\ud83d\ude01":1}`, 14, "", ""},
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
		// The scan compares two names with the same hash by their folded
		// forms: with every hash the same, the verdicts stay.
		for _, mask := range []uint64{^uint64(0), 0} {
			t.Run(fmt.Sprintf("%s, hash mask %x", c.name, mask), func(t *testing.T) {
				defer func(m uint64) { nameHashMask = m }(nameHashMask)
				nameHashMask = mask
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
}

// manyNames gives an object of n names n0, n1, …; the name at index at, if
// any, is replaced by name.
func manyNames(n, at int, name string) string {
	var sb strings.Builder
	sb.WriteByte('{')
	for i := range n {
		if i > 0 {
			sb.WriteByte(',')
		}
		if i == at {
			fmt.Fprintf(&sb, `"%s":0`, name)
		} else {
			fmt.Fprintf(&sb, `"n%d":0`, i)
		}
	}
	sb.WriteByte('}')
	return sb.String()
}

// TestScanJSONMergesParts closes an object of three parts whose hashes are
// chosen so that a merge out of order separates the two names with the same
// hash, a and A.
func TestScanJSONMergesParts(t *testing.T) {
	body := `{"h":0,"i":0,"j":0,"e":0,"f":0,"a":0,"g":0,"b":0,"c":0,"A":0,"d":0}`
	order := []string{"h", "i", "j", "e", "f", "a", "g", "b", "c", "A", "d"}
	hashes := []uint64{21, 29, 31, 8, 17, 20, 32, 5, 9, 20, 37}
	var entries []nameEntry
	for i, name := range order {
		at := strings.Index(body, `"`+name+`"`)
		entries = append(entries, nameEntry{uint32(hashes[i] >> 32), uint32(hashes[i]), uint32(at)})
	}
	ns := names{
		body:   []byte(body),
		chunks: [][]nameEntry{entries[:3], entries[3:7], entries[7:]},
		bases:  []int{0, 3, 7},
		n:      len(entries),
		starts: []int{0},
	}
	if ns.close() {
		t.Error("close() = true, want the duplicate of a and A")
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
	// One large object costs 12 bytes for each name, whatever its length
	// (decided, Andreas, 2026-12-28), and at most one chunk of 768 KB
	// besides.
	for _, width := range []int{1, 32} {
		var sb strings.Builder
		sb.WriteByte('{')
		n := 0
		for ; sb.Len() < 8<<20; n++ {
			if n > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `"%0*x":0`, width, n)
		}
		sb.WriteByte('}')
		object := []byte(sb.String())
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, v := ScanJSON(object); v != nil {
			t.Fatal(*v)
		}
		runtime.ReadMemStats(&after)
		if got, bound := after.TotalAlloc-before.TotalAlloc, uint64(12*n+1<<20); got > bound {
			t.Errorf("the scan of one object of 8 MiB with %d names of %d bytes or more allocated %d bytes, more than %d", n, width, got, bound)
		}
	}
	// A long string is read in place, not copied into the decoder's buffer.
	long := []byte(`"` + strings.Repeat("a", 8<<20) + `"`)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, v := ScanJSON(long); v != nil {
		t.Fatal(*v)
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("the scan of a string of 8 MiB allocated %d bytes", n)
	}
	// Names that repeat cost no more than twice the distinct ones: the scan
	// compares the names of the open objects each time their number has
	// doubled, and two names with the same hash without a copy of either.
	half := func() []byte {
		var sb strings.Builder
		sb.WriteByte('{')
		for i := range 1 << 19 {
			fmt.Fprintf(&sb, `"%x":0,`, i)
		}
		for sb.Len() < 8<<20 {
			sb.WriteString(`"0":0,`)
		}
		sb.WriteString(`"0":0}`)
		return []byte(sb.String())
	}
	for _, c := range []struct {
		name string
		body []byte
		max  uint64
	}{
		{"one name 1.7 million times", []byte(`{` + strings.Repeat(`"":0,`, 8<<20/5) + `"":0}`), 1 << 20},
		{"one name in two cases", []byte(`{` + strings.Repeat(`"a":0,"A":0,`, 8<<20/12) + `"a":0}`), 1 << 20},
		{"2^19 distinct names, then one name again", half(), 12<<20 + 1<<20},
		{"two equal names of 4 MiB", []byte(`{"` + strings.Repeat("a", 4<<20) + `":0,"` + strings.Repeat("a", 4<<20) + `":0}`), 1 << 20},
		{"two names of 4 MiB in another case", []byte(`{"` + strings.Repeat("\u023a", 2<<20) + `":0,"` + strings.Repeat("\u2c65", 2<<20) + `":0}`), 1 << 20},
		{"two names of 4 MiB with escapes", []byte(`{"\u0061` + strings.Repeat("a", 4<<20) + `":0,"a` + strings.Repeat("a", 4<<20) + `":0}`), 1 << 20},
	} {
		runtime.ReadMemStats(&before)
		_, v := ScanJSON(c.body)
		runtime.ReadMemStats(&after)
		if v == nil || v.Rule != RuleDuplicateName {
			t.Errorf("%s: %v, want %s", c.name, v, RuleDuplicateName)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > c.max {
			t.Errorf("%s: the scan allocated %d bytes, more than %d", c.name, n, c.max)
		}
	}
}

// FuzzScanJSON compares the scan with the strict validity of jsontext,
// which accepts one value with white space around it, and with a plain
// search for names of one object that are equal under strings.EqualFold.
func FuzzScanJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,2,{"b":null}]}`, `{"a":1,"a":2}`, `{"a":1,"A":2}`, `{"a":{"b":1},"B":1}`, "\xef\xbb\xbf{}", `{}{}`, `"\ud800"`, "\"\xff\"", `[[[[]]]]`, ` 1 `, ``, strings.Repeat("[", MaxDepth+1)} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		values, v := ScanJSON(body)
		valid := jsontext.Value(body).IsValid() && !bytes.HasPrefix(body, byteOrderMark)
		switch {
		case v != nil && v.Rule == RuleNumber && valid:
			return // valid JSON, but a number that float64 cannot hold
		case valid && (v != nil && v.Rule == RuleDuplicateName) != foldedTwice(body):
			t.Fatalf("%q: %v, but names folded twice: %v", body, v, foldedTwice(body))
		case v != nil && v.Rule == RuleDuplicateName && valid:
			return // valid JSON, but two names that differ only in case
		case v == nil && !valid:
			t.Fatalf("accepted %q", body)
		case v == nil && values < 1:
			t.Fatalf("no values in %q", body)
		case v != nil && v.Code == CodeInvalid && valid:
			t.Fatalf("refused %q with %s", body, v.Rule)
		case v != nil && v.Code == CodeTooComplex && !valid && !deeper(body):
			t.Fatalf("too deep, but invalid before that: %q", body)
		}
	})
}

// deeper reports whether a reader of body meets more than MaxDepth open
// arrays and objects before a syntax error: such a body is too deep, even
// if it ends badly.
func deeper(body []byte) bool {
	d := jsontext.NewDecoder(bytes.NewReader(body), jsontext.AllowDuplicateNames(true))
	for {
		if _, err := d.ReadToken(); err != nil {
			return false
		}
		if d.StackDepth() > MaxDepth {
			return true
		}
	}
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

// foldedTwice reports whether an object of a valid JSON value has two names
// that strings.EqualFold finds equal; it compares every pair.
func foldedTwice(body []byte) bool {
	d := jsontext.NewDecoder(bytes.NewReader(body))
	var stack [][]string
	for {
		t, err := d.ReadToken()
		if err != nil {
			return false
		}
		switch t.Kind() {
		case '{':
			stack = append(stack, nil)
		case '}':
			names := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := range names {
				for j := range i {
					if strings.EqualFold(names[i], names[j]) {
						return true
					}
				}
			}
		case '"':
			if k, n := d.StackIndex(d.StackDepth()); k == '{' && n%2 == 1 {
				stack[len(stack)-1] = append(stack[len(stack)-1], t.String())
			}
		}
		if d.StackDepth() == 0 {
			return false
		}
	}
}

// decodeSeeds are bodies that ScanJSON accepts, with the escapes, numbers
// and nesting that decodeJSON must decode as json.Unmarshal does.
var decodeSeeds = []string{
	`{"a":[1,2,{"b":null}],"c":true,"d":false}`, `[]`, `{}`, `[[],{}]`, `""`, `0`, `-0`, `1e300`, `-1.5e-10`,
	`1.7976931348623157e308`, `5e-324`, `0.1`, `[1,2.5,-3]`, `"a\"b\\c\/d\b\f\n\r\t"`, `"\u00e9\u4e00\ud83d\ude00"`,
	`"x\u0000y"`, `"é€😀"`, `{"\u00e9\n":"\t"}`, `{"k\\":["\n",{"x":"\"\""}]}`, `"\\"`, `"\\\\\n"`, ` [ 1 , 2 ] `,
}

// decodeJSON decodes a body as json.Unmarshal does, also a string or a name
// with an escape, and builds such a string in one allocation (spec 010,
// Memory): json.Unmarshal allocated 16.8 MB for a string of 8 MB with an
// escape.
func TestDecodeJSON(t *testing.T) {
	for _, s := range decodeSeeds {
		sameAsUnmarshal(t, []byte(s))
	}
	long := strings.Repeat("a", 8<<20)
	for _, s := range []string{`{"s":"\n` + long + `"}`, `{"\n` + long + `":0}`} {
		body := []byte(s)
		sameAsUnmarshal(t, body)
		var ms1, ms2 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms1)
		v, err := decodeJSON(body)
		runtime.ReadMemStats(&ms2)
		runtime.KeepAlive(v)
		if n := ms2.TotalAlloc - ms1.TotalAlloc; err != nil || n > 9<<20 {
			t.Errorf("%.20q: %v after %d bytes, want at most %d", body, err, n, 9<<20)
		}
	}
	// The check of a body decodes it so.
	doc := loadDoc(t, []byte(memoryDoc))
	b, mt := mustBodies(t, doc), bodyOf(t, doc, "/string")
	body := []byte(`{"a":"\n` + long + `"}`)
	var ms1, ms2 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms1)
	v, err := b.check(context.Background(), mt, body)
	runtime.ReadMemStats(&ms2)
	if n := ms2.TotalAlloc - ms1.TotalAlloc; v != nil || err != nil || n > 9<<20 {
		t.Errorf("the check of a string of 8 MB with an escape: %v, %v after %d bytes, want a pass after %d at most", v, err, n, 9<<20)
	}
}

// sameAsUnmarshal checks that decodeJSON gives what json.Unmarshal gives for
// a body that ScanJSON accepts.
func sameAsUnmarshal(t *testing.T, body []byte) {
	t.Helper()
	if _, v := ScanJSON(body); v != nil {
		return
	}
	var want any
	if err := json.Unmarshal(body, &want); err != nil {
		t.Fatalf("%q: json.Unmarshal: %v", body, err)
	}
	got, err := decodeJSON(body)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%.40q: %#v, %v; want %#v", body, got, err, want)
	}
}

// FuzzDecodeJSON compares decodeJSON with json.Unmarshal on the bodies that
// ScanJSON accepts.
func FuzzDecodeJSON(f *testing.F) {
	for _, s := range decodeSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(sameAsUnmarshal)
}
