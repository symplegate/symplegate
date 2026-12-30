package oas

import (
	"strings"
	"unicode"

	"github.com/andreaseri/gatewright/internal/oasload"
)

// foldCookie gives a cookie name as a backend may read it: in one case,
// and with . as _, as PHP reads it. Go refuses the other characters that
// PHP turns into _.
func foldCookie(name string) string { return oasload.FoldCase(strings.ReplaceAll(name, ".", "_")) }

// foldHeader gives a header name as a backend may read it: in one case, and
// with _ as -, as CGI and WSGI read both alike (spec 010, Parameters).
func foldHeader(name string) string { return oasload.FoldCase(strings.ReplaceAll(name, "_", "-")) }

// control reports whether a name holds a control character, such as
// U+001F, at which the library splits the names of an object parameter.
func control(name string) bool { return strings.ContainsFunc(name, unicode.IsControl) }
