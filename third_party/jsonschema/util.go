// This file was changed for symplegate; see third_party/README.md.

package jsonschema

import (
	"encoding/json"
	"fmt"
	"hash/maphash"
	"math"
	"math/big"
	gourl "net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/message"
)

// --

type url (string)

func (u url) String() string {
	return string(u)
}

func (u url) join(ref string) (*urlFrag, error) {
	base, err := gourl.Parse(string(u))
	if err != nil {
		return nil, &ParseURLError{URL: u.String(), Err: err}
	}

	ref, frag, err := splitFragment(ref)
	if err != nil {
		return nil, err
	}
	refURL, err := gourl.Parse(ref)
	if err != nil {
		return nil, &ParseURLError{URL: ref, Err: err}
	}
	resolved := base.ResolveReference(refURL)

	// see https://github.com/golang/go/issues/66084 (net/url: ResolveReference ignores Opaque value)
	if !refURL.IsAbs() && base.Opaque != "" {
		resolved.Opaque = base.Opaque
	}

	return &urlFrag{url: url(resolved.String()), frag: frag}, nil
}

// --

type jsonPointer string

func escape(tok string) string {
	tok = strings.ReplaceAll(tok, "~", "~0")
	tok = strings.ReplaceAll(tok, "/", "~1")
	return tok
}

func unescape(tok string) (string, bool) {
	tilde := strings.IndexByte(tok, '~')
	if tilde == -1 {
		return tok, true
	}
	sb := new(strings.Builder)
	for {
		sb.WriteString(tok[:tilde])
		tok = tok[tilde+1:]
		if tok == "" {
			return "", false
		}
		switch tok[0] {
		case '0':
			sb.WriteByte('~')
		case '1':
			sb.WriteByte('/')
		default:
			return "", false
		}
		tok = tok[1:]
		tilde = strings.IndexByte(tok, '~')
		if tilde == -1 {
			sb.WriteString(tok)
			break
		}
	}
	return sb.String(), true
}

func (ptr jsonPointer) isEmpty() bool {
	return string(ptr) == ""
}

func (ptr jsonPointer) concat(next jsonPointer) jsonPointer {
	return jsonPointer(fmt.Sprintf("%s%s", ptr, next))
}

func (ptr jsonPointer) append(tok string) jsonPointer {
	return jsonPointer(fmt.Sprintf("%s/%s", ptr, escape(tok)))
}

func (ptr jsonPointer) append2(tok1, tok2 string) jsonPointer {
	return jsonPointer(fmt.Sprintf("%s/%s/%s", ptr, escape(tok1), escape(tok2)))
}

// --

type anchor string

// --

type fragment string

func decode(frag string) (string, error) {
	return gourl.PathUnescape(frag)
}

// avoids escaping /.
func encode(frag string) string {
	var sb strings.Builder
	for i, tok := range strings.Split(frag, "/") {
		if i > 0 {
			sb.WriteByte('/')
		}
		sb.WriteString(gourl.PathEscape(tok))
	}
	return sb.String()
}

func splitFragment(str string) (string, fragment, error) {
	u, f := split(str)
	f, err := decode(f)
	if err != nil {
		return "", fragment(""), &ParseURLError{URL: str, Err: err}
	}
	return u, fragment(f), nil
}

func split(str string) (string, string) {
	hash := strings.IndexByte(str, '#')
	if hash == -1 {
		return str, ""
	}
	return str[:hash], str[hash+1:]
}

func (frag fragment) convert() any {
	str := string(frag)
	if str == "" || strings.HasPrefix(str, "/") {
		return jsonPointer(str)
	}
	return anchor(str)
}

// --

type urlFrag struct {
	url  url
	frag fragment
}

func startsWithWindowsDrive(s string) bool {
	if s != "" && strings.HasPrefix(s[1:], `:\`) {
		return (s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')
	}
	return false
}

func absolute(input string) (*urlFrag, error) {
	u, frag, err := splitFragment(input)
	if err != nil {
		return nil, err
	}

	// if windows absolute file path, convert to file url
	// because: net/url parses driver name as scheme
	if runtime.GOOS == "windows" && startsWithWindowsDrive(u) {
		u = "file:///" + filepath.ToSlash(u)
	}

	gourl, err := gourl.Parse(u)
	if err != nil {
		return nil, &ParseURLError{URL: input, Err: err}
	}
	if gourl.IsAbs() {
		return &urlFrag{url(u), frag}, nil
	}

	// avoid filesystem api in wasm
	if runtime.GOOS != "js" {
		abs, err := filepath.Abs(u)
		if err != nil {
			return nil, &ParseURLError{URL: input, Err: err}
		}
		u = abs
	}
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	u = "file://" + filepath.ToSlash(u)

	_, err = gourl.Parse(u)
	if err != nil {
		return nil, &ParseURLError{URL: input, Err: err}
	}
	return &urlFrag{url: url(u), frag: frag}, nil
}

func (uf *urlFrag) String() string {
	return fmt.Sprintf("%s#%s", uf.url, encode(string(uf.frag)))
}

// --

type urlPtr struct {
	url url
	ptr jsonPointer
}

func (up *urlPtr) lookup(v any) (any, error) {
	for _, tok := range strings.Split(string(up.ptr), "/")[1:] {
		tok, ok := unescape(tok)
		if !ok {
			return nil, &InvalidJsonPointerError{up.String()}
		}
		switch val := v.(type) {
		case map[string]any:
			if pvalue, ok := val[tok]; ok {
				v = pvalue
				continue
			}
		case []any:
			if index, err := strconv.Atoi(tok); err == nil {
				if index >= 0 && index < len(val) {
					v = val[index]
					continue
				}
			}
		}
		return nil, &JSONPointerNotFoundError{up.String()}
	}
	return v, nil
}

func (up *urlPtr) format(tok string) string {
	return fmt.Sprintf("%s#%s/%s", up.url, encode(string(up.ptr)), encode(escape(tok)))
}

func (up *urlPtr) String() string {
	return fmt.Sprintf("%s#%s", up.url, encode(string(up.ptr)))
}

// --

func minInt(i, j int) int {
	if i < j {
		return i
	}
	return j
}

func strVal(obj map[string]any, prop string) (string, bool) {
	v, ok := obj[prop]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func isInteger(num any) bool {
	// changed for symplegate: a float64 is an integer if it has no
	// fraction, which is what its decimal form below says too, without
	// building it.
	if f, ok := num.(float64); ok {
		return !math.IsInf(f, 0) && math.Trunc(f) == f
	}
	rat, ok := new(big.Rat).SetString(fmt.Sprint(num))
	return ok && rat.IsInt()
}

// quote returns single-quoted string.
// used for embedding quoted strings in json.
func quote(s string) string {
	s = fmt.Sprintf("%q", s)
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s[1:len(s)-1] + "'"
}

func equals(v1, v2 any) (bool, ErrorKind) {
	// Changed for symplegate: a float64 against a float64 or a json.Number
	// without a big.Rat where the result is plain, see floatEquals.
	if f, ok := v1.(float64); ok {
		if equal, known := floatEquals(f, v2); known {
			return equal, nil
		}
	} else if f, ok := v2.(float64); ok {
		if equal, known := floatEquals(f, v1); known {
			return equal, nil
		}
	}
	switch v1 := v1.(type) {
	case map[string]any:
		v2, ok := v2.(map[string]any)
		if !ok || len(v1) != len(v2) {
			return false, nil
		}
		for k, val1 := range v1 {
			val2, ok := v2[k]
			if !ok {
				return false, nil
			}
			if ok, k := equals(val1, val2); !ok || k != nil {
				return ok, k
			}
		}
		return true, nil
	case []any:
		v2, ok := v2.([]any)
		if !ok || len(v1) != len(v2) {
			return false, nil
		}
		for i := range v1 {
			if ok, k := equals(v1[i], v2[i]); !ok || k != nil {
				return ok, k
			}
		}
		return true, nil
	case nil:
		return v2 == nil, nil
	case bool:
		v2, ok := v2.(bool)
		return ok && v1 == v2, nil
	case string:
		v2, ok := v2.(string)
		return ok && v1 == v2, nil
	case json.Number, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		if typeOf(v2) != numberType {
			return false, nil
		}
		num1, ok1 := new(big.Rat).SetString(fmt.Sprint(v1))
		num2, ok2 := new(big.Rat).SetString(fmt.Sprint(v2))
		return ok1 && ok2 && num1.Cmp(num2) == 0, nil
	default:
		return false, &kind.InvalidJsonValue{Value: v1}
	}
}

// floatEquals compares a finite float64 with a float64 or a json.Number as
// equals does, and reports whether it could without a big.Rat (changed for
// symplegate). equals compares the shortest decimal form of f, which rounds
// to f and to no other float64. So two float64 are equal exactly when they
// are, and a json.Number that rounds to another float64, or to none, differs
// from f. One that rounds to f equals it exactly when its digits and
// exponent are those of the shortest form of f (sameDecimal): a big.Rat of
// an exponent near 300 took microseconds to build and compare.
func floatEquals(f float64, v any) (equal, known bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return false, false
	}
	switch v := v.(type) {
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) {
			return f == v, true
		}
	case json.Number:
		g, err := strconv.ParseFloat(string(v), 64)
		if err != nil || g != f {
			return false, true
		}
		return sameDecimal(string(v), strconv.FormatFloat(f, 'g', -1, 64)), true
	}
	return false, false
}

// sameDecimal reports whether two numbers in the decimal form of JSON are
// the same number, as their big.Rat are, from their digits (changed for
// symplegate).
func sameDecimal(a, b string) bool {
	negA, digitsA, expA := decimalParts(a)
	negB, digitsB, expB := decimalParts(b)
	if digitsA == "" || digitsB == "" {
		return digitsA == digitsB // 0 and -0 are the same number
	}
	return negA == negB && digitsA == digitsB && expA == expB
}

// decimalParts gives the sign of a number in the decimal form of JSON, its
// digits without the zeros in front and at the end, "" for 0, and the
// exponent of 10 that makes 0.<digits> the number. The exponent stops at
// ±1e15: a number of such an exponent that rounds to a float64 would need
// more digits than memory holds (changed for symplegate).
func decimalParts(s string) (neg bool, digits string, exp int64) {
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e := s[i+1:]
		s = s[:i]
		minus := strings.HasPrefix(e, "-")
		e = strings.TrimLeft(e, "+-")
		for j := 0; j < len(e) && exp < 1e15; j++ {
			exp = 10*exp + int64(e[j]-'0')
		}
		if minus {
			exp = -exp
		}
	}
	whole, frac, _ := strings.Cut(s, ".")
	exp += int64(len(whole))
	digits = whole + frac
	trimmed := strings.TrimLeft(digits, "0")
	exp -= int64(len(digits) - len(trimmed))
	digits = strings.TrimRight(trimmed, "0")
	return neg, digits, exp
}

// exactFloat gives the float64 whose shortest decimal form is the number of
// text, and false if no float64 has it as its shortest form, so that no
// float64 equals the number as equals compares them (changed for
// symplegate). A number beyond the range of float64, or one that rounds to
// 0 without being 0, equals no float64; that test needs no big.Rat, whose
// exponents can be costly.
func exactFloat(text string) (float64, bool) {
	f, err := strconv.ParseFloat(text, 64)
	switch {
	case err != nil:
		return 0, false
	case f == 0:
		if mantissa, _, _ := strings.Cut(strings.ToLower(text), "e"); strings.Trim(mantissa, "+-0.") == "" {
			return 0, true
		}
		return 0, false
	}
	return f, sameDecimal(text, strconv.FormatFloat(f, 'g', -1, 64))
}

// floatsIn gives a copy of a member of an enum or of a const in which each
// number that is the shortest decimal form of a float64 is that float64,
// so that equals compares it with a number of a body without a big.Rat
// (changed for symplegate). Comparing [1e-300, …] of a body with such a
// member took about 0.8 µs for each number before. A number that no float64
// has as its shortest form stays as it is; inEnum counts exactUnits for
// each, because floatEquals reads it and the float64 to compare their
// digits.
func floatsIn(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = floatsIn(x)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = floatsIn(x)
		}
		return out
	case json.Number:
		if f, ok := exactFloat(string(v)); ok {
			return f
		}
	}
	return v
}

// index sorts the members of e by the type of value that can equal them,
// so that a string or a float64 is looked up and not compared with each
// member (changed for symplegate). A float64 x equals a number exactly when
// the number is the shortest decimal form of x, as equals compares them.
// That form rounds to x, so the number is a key of floats under x: the
// float64 it rounds to, if it is the shortest decimal form of that float64
// (exactFloat). An array or an object keeps its numbers as float64 where it
// can (floatsIn).
func (e *Enum) index() {
	e.strings = map[string]bool{}
	e.floats = map[float64]bool{}
	for _, m := range e.Values {
		switch typeOf(m) {
		case stringType:
			e.strings[m.(string)] = true
		case numberType:
			e.numbers = append(e.numbers, m)
			if f, ok := exactFloat(fmt.Sprint(m)); ok {
				e.floats[f] = true
			}
		default:
			m = floatsIn(m)
			e.others = append(e.others, m)
			e.widest = max(e.widest, values(m))
			e.inexact += jsonNumbers(m)
		}
	}
}

func duplicates(arr []any) (int, int, ErrorKind) {
	return duplicatesWithin(arr, nil)
}

// duplicatesWithin is duplicates that counts the values it hashes and
// compares in l, and stops once l is spent; the result is then of no use.
// A comparison of two items reads at most the values of the first.
//
// Changed for symplegate: new, see ValidateFirstWithin.
func duplicatesWithin(arr []any, l *limit) (int, int, ErrorKind) {
	if len(arr) <= 20 {
		for i := 1; i < len(arr); i++ {
			if l != nil && !l.take(hashUnits*int64(i)*values(arr[i])) {
				return -1, -1, nil
			}
			for j := 0; j < i; j++ {
				if ok, k := equals(arr[i], arr[j]); ok || k != nil {
					return j, i, k
				}
			}
		}
		return -1, -1, nil
	}

	// Changed for symplegate: the first index of each hash, and a list only
	// for a hash that several distinct items share, instead of a list for
	// every item. The release held a slice per item, which made the check
	// of 8 MB of distinct numbers need more than the 128 bytes per value
	// that internal/oas reserves.
	first := make(map[uint64]int, len(arr))
	var more map[uint64][]int
	h := new(maphash.Hash)
	for i, item := range arr {
		h.Reset()
		writeHash(item, h)
		hash := h.Sum64()
		j, ok := first[hash]
		// Changed for symplegate: the hash and each comparison read the
		// values of the item. A value hashed costs about three times what
		// a schema met on a value costs, so it counts three units, and a
		// number, which writeHash reads exactly, the units of an exact read
		// more.
		n := int64(hashUnits)
		if l != nil {
			n = hashUnits*values(item) + exactReads(item)
		}
		if !ok {
			if !l.take(n) {
				return -1, -1, nil
			}
			first[hash] = i
			continue
		}
		if !l.take(n * int64(2+len(more[hash]))) {
			return -1, -1, nil
		}
		if ok, k := equals(item, arr[j]); ok || k != nil {
			return j, i, k
		}
		for _, j := range more[hash] {
			if ok, k := equals(item, arr[j]); ok || k != nil {
				return j, i, k
			}
		}
		if more == nil {
			more = map[uint64][]int{}
		}
		more[hash] = append(more[hash], i)
	}
	return -1, -1, nil
}

// hashUnits are the units of work for each value that duplicatesWithin
// hashes or compares (changed for symplegate).
const hashUnits = 3

// exactReads gives the units of reading the numbers in v exactly, as
// writeHash does: exactUnits and exponentUnits for each (changed for
// symplegate).
func exactReads(v any) int64 {
	switch v := v.(type) {
	case map[string]any:
		n := int64(0)
		for _, x := range v {
			n += exactReads(x)
		}
		return n
	case []any:
		n := int64(0)
		for _, x := range v {
			n += exactReads(x)
		}
		return n
	case string, bool, nil:
		return 0
	}
	return exactUnits + exponentUnits(v)
}

// jsonNumbers counts the json.Number in v (changed for symplegate).
func jsonNumbers(v any) int64 {
	switch v := v.(type) {
	case map[string]any:
		n := int64(0)
		for _, x := range v {
			n += jsonNumbers(x)
		}
		return n
	case []any:
		n := int64(0)
		for _, x := range v {
			n += jsonNumbers(x)
		}
		return n
	case json.Number:
		return 1
	}
	return 0
}

// values counts the units of hashing or comparing v: one for v itself and
// for every value below it, and the share of the bytes of each string and
// name (changed for symplegate).
func values(v any) int64 { return valuesUpTo(v, math.MaxInt64) }

// valuesUpTo is values, but stops counting at most, so that it costs no
// more than it gives (changed for symplegate).
func valuesUpTo(v any, most int64) int64 {
	n := int64(1)
	switch v := v.(type) {
	case string:
		n += int64(hashShare(v))
	case map[string]any:
		for k, x := range v {
			if n >= most {
				break
			}
			n += int64(hashShare(k)) + valuesUpTo(x, most-n)
		}
	case []any:
		for _, x := range v {
			if n >= most {
				break
			}
			n += valuesUpTo(x, most-n)
		}
	}
	return min(n, most)
}

func writeHash(v any, h *maphash.Hash) ErrorKind {
	switch v := v.(type) {
	case map[string]any:
		_ = h.WriteByte(0)
		props := make([]string, 0, len(v))
		for prop := range v {
			props = append(props, prop)
		}
		slices.Sort(props)
		for _, prop := range props {
			writeHash(prop, h)
			writeHash(v[prop], h)
		}
	case []any:
		_ = h.WriteByte(1)
		for _, item := range v {
			writeHash(item, h)
		}
	case nil:
		_ = h.WriteByte(2)
	case bool:
		_ = h.WriteByte(3)
		if v {
			_ = h.WriteByte(1)
		} else {
			_ = h.WriteByte(0)
		}
	case string:
		_ = h.WriteByte(4)
		_, _ = h.WriteString(v)
	case json.Number, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		_ = h.WriteByte(5)
		num, _ := new(big.Rat).SetString(fmt.Sprint(v))
		_, _ = h.Write(num.Num().Bytes())
		_, _ = h.Write(num.Denom().Bytes())
	default:
		return &kind.InvalidJsonValue{Value: v}
	}
	return nil
}

// --

type ParseURLError struct {
	URL string
	Err error
}

func (e *ParseURLError) Error() string {
	return fmt.Sprintf("error in parsing %q: %v", e.URL, e.Err)
}

// --

type InvalidJsonPointerError struct {
	URL string
}

func (e *InvalidJsonPointerError) Error() string {
	return fmt.Sprintf("invalid json-pointer %q", e.URL)
}

// --

type JSONPointerNotFoundError struct {
	URL string
}

func (e *JSONPointerNotFoundError) Error() string {
	return fmt.Sprintf("json-pointer in %q not found", e.URL)
}

// --

type SchemaValidationError struct {
	URL string
	Err error
}

func (e *SchemaValidationError) Error() string {
	return fmt.Sprintf("%q is not valid against metaschema: %v", e.URL, e.Err)
}

// --

// LocalizableError is an error whose message is localizable.
func LocalizableError(format string, args ...any) error {
	return &localizableError{format, args}
}

type localizableError struct {
	msg  string
	args []any
}

func (e *localizableError) Error() string {
	return fmt.Sprintf(e.msg, e.args...)
}

func (e *localizableError) LocalizedError(p *message.Printer) string {
	return p.Sprintf(e.msg, e.args...)
}
