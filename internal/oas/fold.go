package oas

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// foldCase gives a name in one case under Unicode simple case folding: each
// letter becomes the smallest of the letters that fold to it, so that two
// names that strings.EqualFold finds equal give the same text. This takes
// in the letters that Go's encoding/json and other parsers also fold, such
// as U+017F to s and the Kelvin sign to k. U+0130 and U+0131, the Turkish
// dotted capital I and dotless small i, fold to I as well.
func foldCase(s string) string {
	return string(appendFold(nil, s))
}

// appendFold appends the folded form of s to dst. A name in ASCII without a
// lower-case letter is its own folded form.
func appendFold(dst []byte, s string) []byte {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			// The orbit of each ASCII letter has its upper-case form as its
			// smallest member, also k and s, whose orbits hold U+212A and
			// U+017F.
			if 'a' <= c && c <= 'z' {
				c -= 'a' - 'A'
			}
			dst = append(dst, c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		dst = utf8.AppendRune(dst, foldRune(r))
		i += n
	}
	return dst
}

// foldRune gives the folded form of one letter, as appendFold folds it.
func foldRune(r rune) rune {
	switch {
	case 'a' <= r && r <= 'z':
		return r - ('a' - 'A')
	case r < utf8.RuneSelf:
		return r
	case r == 'İ', r == 'ı':
		// Simple case folding keeps the dotted capital I and the dotless
		// small i apart from i and I, but Jackson lower-cases with the
		// default locale of the JVM, and in Turkish İ becomes i.
		return 'I'
	}
	return smallestFold(r)
}

// smallestFold gives the smallest rune of the orbit of r under simple case
// folding.
func smallestFold(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// queryFolder reads a query name as PHP does: ., space and [ become _.
var queryFolder = strings.NewReplacer(".", "_", " ", "_", "[", "_")

// foldQuery gives a query name as a backend may read it (spec 010,
// Parameters): its base (partsOf), in one case, with ., space and [ as _.
func foldQuery(name string) string { return foldBase(partsOf(name).base) }

// foldBase gives the base of a query name in one case, with ., space and [
// as _.
func foldBase(base string) string { return foldCase(queryFolder.Replace(base)) }

// nameParts is a query name as a backend may read it, before it is folded:
// the name up to its first index, and that index, if it has one.
type nameParts struct {
	base, index string
	indexed     bool
}

// partsOf gives the parts of a query name (spec 010, Parameters). A name
// that begins with [ and a ], with no other bracket between them, is the
// text inside them, and its first index is the next pair of brackets that
// holds no bracket: qs reads [qty] as qty and [role][$ne] as role[$ne].
// Any other name loses the spaces in front, the end from a NUL and a ! in
// front, as PHP and Spring read it. Its first index is what stands between
// its first [ and the next ]: PHP, qs, Rack, Spring and ASP.NET Core read
// name[] and name[0] as name, and qs and PHP read name[a] as a member of
// name. PHP ignores the rest after the ] unless it is another [. A [ at the
// start, or with no ] after it, stays in the base.
func partsOf(name string) nameParts {
	if strings.HasPrefix(name, "[") {
		if end := strings.IndexAny(name[1:], "[]") + 1; end > 0 && name[end] == ']' {
			p, rest := nameParts{base: name[1:end]}, name[end+1:]
			if s, e, ok := bracketed(rest); ok {
				p.index, p.indexed = rest[s+1:e-1], true
			}
			return p
		}
	}
	name = strings.TrimLeft(name, " ")
	name, _, _ = strings.Cut(name, "\x00")
	name = strings.TrimPrefix(name, "!")
	if i := strings.IndexByte(name, '['); i > 0 {
		if j := strings.IndexByte(name[i+1:], ']'); j >= 0 {
			return nameParts{base: name[:i], index: name[i+1 : i+1+j], indexed: true}
		}
	}
	return nameParts{base: name}
}

// bracketed finds the first pair of brackets in s that holds no other
// bracket, as qs finds an index: the offset of its [ and the offset after
// its ].
func bracketed(s string) (start, end int, ok bool) {
	start = -1
	for i := range len(s) {
		switch s[i] {
		case '[':
			start = i
		case ']':
			if start >= 0 {
				return start, i + 1, true
			}
		}
	}
	return 0, 0, false
}

// keys gives the folded forms by which a name sent meets a declared name
// (declaredKey): its base, and its base with its first index, "" for a
// name without an index.
func (p nameParts) keys() (base, indexed string) {
	base = foldBase(p.base)
	if p.indexed {
		indexed = base + "[" + foldCase(p.index) + "]"
	}
	return base, indexed
}

// declaredKey gives the folded form by which a declared name meets the
// names sent (keys): a declared name loses only [] and indexes of digits at
// its end, which stand for the array of its name. If it then holds an
// index, such as page[size], a name meets it only with the same base and
// the same first index: PHP and qs read page[number] as another member of
// page, not as page[size].
func declaredKey(name string) string {
	for strings.HasSuffix(name, "]") {
		i := strings.LastIndexByte(name, '[')
		if i <= 0 || strings.Trim(name[i+1:len(name)-1], "0123456789") != "" {
			break
		}
		name = name[:i]
	}
	base, indexed := partsOf(name).keys()
	if indexed != "" {
		return indexed
	}
	return base
}

// foldCookie gives a cookie name as a backend may read it: in one case,
// and with . as _, as PHP reads it. Go refuses the other characters that
// PHP turns into _.
func foldCookie(name string) string { return foldCase(strings.ReplaceAll(name, ".", "_")) }

// foldHeader gives a header name as a backend may read it: in one case, and
// with _ as -, as CGI and WSGI read both alike (spec 010, Parameters).
func foldHeader(name string) string { return foldCase(strings.ReplaceAll(name, "_", "-")) }

// control reports whether a name holds a control character, such as
// U+001F, at which the library splits the names of an object parameter.
func control(name string) bool { return strings.ContainsFunc(name, unicode.IsControl) }
