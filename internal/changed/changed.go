// Package changed reads the list of changed paths that --changed-files
// names (spec 001, Scope and context, Reading the list): one path per line,
// as Git writes them.
package changed

import (
	"bytes"
	"fmt"
	"strings"
)

// Line is one path of the list, decoded, with its line number.
type Line struct {
	Number int
	Path   string
}

// Parse reads the lines of a list. Each line is taken as written: spaces
// belong to the path, a trailing carriage return is removed, and a line
// that is empty then is skipped. One UTF-8 byte-order mark at the start is
// ignored. A line that starts and ends with a double quote is decoded as
// Git quotes paths. A NUL byte, or a quoted line that does not decode, is
// an error that names the line number, never its content.
func Parse(data []byte) ([]Line, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var out []Line
	for i, raw := range bytes.Split(data, []byte("\n")) {
		n := i + 1
		line := string(bytes.TrimSuffix(raw, []byte("\r")))
		if strings.IndexByte(line, 0) >= 0 {
			return nil, fmt.Errorf("line %d holds a NUL byte", n)
		}
		if line == "" {
			continue
		}
		if len(line) >= 2 && line[0] == '"' && line[len(line)-1] == '"' {
			p, ok := unquote(line[1 : len(line)-1])
			if !ok {
				return nil, fmt.Errorf("line %d is quoted but does not decode as Git quotes paths", n)
			}
			line = p
			if line == "" || strings.IndexByte(line, 0) >= 0 {
				return nil, fmt.Errorf("line %d is quoted but does not decode as Git quotes paths", n)
			}
		}
		out = append(out, Line{Number: n, Path: line})
	}
	return out, nil
}

// unquote decodes the inside of a path that Git quotes: the escapes \a, \b,
// \t, \n, \v, \f, \r, \", \\ and three octal digits for a byte. Any other
// escape, a lone backslash at the end or an unescaped double quote does not
// decode.
func unquote(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return "", false
		case c != '\\':
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(s) {
			return "", false
		}
		switch e := s[i]; e {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'v':
			b.WriteByte('\v')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case '"', '\\':
			b.WriteByte(e)
		default:
			if i+2 >= len(s) || !octal(e, '3') || !octal(s[i+1], '7') || !octal(s[i+2], '7') {
				return "", false
			}
			b.WriteByte((e-'0')<<6 | (s[i+1]-'0')<<3 | (s[i+2] - '0'))
			i += 2
		}
	}
	return b.String(), true
}

func octal(c, max byte) bool { return c >= '0' && c <= max }
