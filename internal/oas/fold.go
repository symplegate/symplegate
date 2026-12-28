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
// Parameters). PHP drops the spaces in front of a name and ends it at a
// NUL. Spring binds !name as name. qs, PHP, Rack, Spring and ASP.NET Core
// read name[] and name[0] as name. Then the name is in one case, with .,
// space and [ as _.
func foldQuery(name string) string {
	name = strings.TrimLeft(name, " ")
	name, _, _ = strings.Cut(name, "\x00")
	name = trimIndexes(strings.TrimPrefix(name, "!"))
	return foldCase(queryFolder.Replace(name))
}

// trimIndexes removes the [] and [<digits>] at the end of a name.
func trimIndexes(name string) string {
	for strings.HasSuffix(name, "]") {
		i := strings.LastIndexByte(name, '[')
		if i <= 0 || strings.Trim(name[i+1:len(name)-1], "0123456789") != "" {
			break
		}
		name = name[:i]
	}
	return name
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
