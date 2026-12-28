package canonical

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxDepth is how deep maps and lists may stand in each other. Envoy reads no
// more than 100 levels.
const maxDepth = 200

// Strings calls f for every string in canonical YAML, with the keys of the
// maps around it, "-" for an item of a list, and whether it is a key itself.
// f must not keep at. Strings accepts nothing but what YAML writes, with any
// release of Go, so no other reader finds another value in the same bytes. The
// error names the first line that has another form.
func Strings(data []byte, f func(at []string, text string, key bool)) error {
	return (&reader{f: f}).read(string(data))
}

// Replace returns canonical YAML in which other values stand in the place of
// some strings, which are no keys: f returns such a value and true, or false for
// a string that stays. The result is what YAML writes for the changed tree, and
// every other line keeps its bytes.
func Replace(data []byte, f func(text string) (any, bool)) ([]byte, error) {
	r := reader{f: func([]string, string, bool) {}, swap: f}
	if err := r.read(string(data)); err != nil {
		return nil, err
	}
	r.out.WriteString(r.data[r.copied:])
	return r.out.Bytes(), r.out.err
}

// reader reads what writer writes, method by method.
type reader struct {
	data string
	rest string // of data
	at   []string
	f    func(at []string, text string, key bool)

	// For Replace: swap is nil otherwise, and out holds the result for the
	// first bytes of data, up to copied.
	swap   func(text string) (any, bool)
	out    writer
	copied int
}

func (r *reader) read(data string) error {
	r.data, r.rest = data, data
	if !r.value(0, true) || r.rest != "" {
		return fmt.Errorf("line %d is not canonical YAML", 1+strings.Count(data[:r.offset()], "\n"))
	}
	return nil
}

// offset is how much of data is read.
func (r *reader) offset() int { return len(r.data) - len(r.rest) }

// text ends the line of a string that is no key and starts at an offset. behind
// says that it stands behind its key, and indent is that of further lines.
func (r *reader) text(text string, start, indent int, behind bool) bool {
	r.f(r.at, text, false)
	if !r.take("\n") {
		return false
	}
	if r.swap == nil {
		return true
	}
	v, ok := r.swap(text)
	if !ok {
		return true
	}
	if behind && nested(v) {
		r.out.WriteString(r.data[r.copied:start-1] + "\n") // without the space
		r.out.value(v, indent, false)
	} else {
		r.out.WriteString(r.data[r.copied:start])
		r.out.value(v, indent, true)
	}
	r.copied = r.offset()
	return true
}

// take skips a text, or returns false if the rest does not start with it.
func (r *reader) take(text string) bool {
	rest, ok := strings.CutPrefix(r.rest, text)
	r.rest = rest
	return ok
}

var spaces = strings.Repeat(" ", 2*maxDepth+4)

// pad skips the spaces in front of a line if it goes on with a text there.
func (r *reader) pad(indent int, text string) bool {
	rest, ok := strings.CutPrefix(r.rest, spaces[:indent])
	if ok = ok && strings.HasPrefix(rest, text); ok {
		r.rest = rest
	}
	return ok
}

// value reads a value whose first line is read up to it. Its other lines are
// indented by indent spaces. single is false for one that has entries,
// because it stands in lines of its own.
func (r *reader) value(indent int, single bool) bool {
	if len(r.at) > maxDepth {
		return false
	}
	switch {
	case strings.HasPrefix(r.rest, "- "):
		return r.list(indent)
	case strings.HasPrefix(r.rest, `"`):
		start := r.offset()
		text, ok := r.quoted()
		switch {
		case !ok:
			return false
		case strings.HasPrefix(r.rest, ":"):
			return r.entries(indent, text)
		}
		return single && r.text(text, start, indent, false)
	}
	return single && r.plain()
}

func (r *reader) list(indent int) bool {
	r.at = append(r.at, "-")
	defer func() { r.at = r.at[:len(r.at)-1] }()
	for r.take("- ") {
		if !r.value(indent+2, true) {
			return false
		}
		if !r.pad(indent, "- ") {
			return true
		}
	}
	return false
}

// entries reads a map whose first key is read.
func (r *reader) entries(indent int, key string) bool {
	r.at = append(r.at, "")
	defer func() { r.at = r.at[:len(r.at)-1] }()
	for {
		r.f(r.at[:len(r.at)-1], key, true)
		r.at[len(r.at)-1] = key
		var ok bool
		switch {
		case r.take(": "):
			ok = r.scalar(indent + 2)
		case r.take(":\n"):
			ok = (r.pad(indent+2, "- ") || r.pad(indent+2, `"`)) && r.value(indent+2, false)
		}
		if !ok {
			return false
		}
		if !r.pad(indent, `"`) {
			return true
		}
		last := key
		if key, ok = r.quoted(); !ok || key <= last || !strings.HasPrefix(r.rest, ":") {
			return false
		}
	}
}

// scalar reads the value of a key that stands on the line of the key. A value
// that Replace puts there is indented by indent spaces if it has entries.
func (r *reader) scalar(indent int) bool {
	if !strings.HasPrefix(r.rest, `"`) {
		return r.plain()
	}
	start := r.offset()
	text, ok := r.quoted()
	return ok && r.text(text, start, indent, true)
}

// plain reads a line with a value that is no string.
func (r *reader) plain() bool {
	line, after, ended := strings.Cut(r.rest, "\n")
	if !ended || line != "{}" && line != "[]" && (strings.ContainsAny(line, "\"[{ \t\r") || !json.Valid([]byte(line))) {
		return false
	}
	r.rest = after
	return true
}

// quoted reads a string that quote wrote, in front of ":" not longer than a
// key may be.
func (r *reader) quoted() (string, bool) {
	end := 1
	for end < len(r.rest) && r.rest[end] != '"' {
		if r.rest[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(r.rest) {
		return "", false
	}
	quoted, after := r.rest[:end+1], r.rest[end+1:]
	text, err := strconv.Unquote(quoted)
	if err != nil || quote(text) != quoted && !written(quoted[1:end], text) ||
		strings.HasPrefix(after, ":") && utf8.RuneCountInString(quoted) > maxKey {
		return "", false
	}
	r.rest = after
	return text, true
}

// written reports whether quote writes a text so with any release of Go: a
// later one can print more characters.
func written(s, text string) bool {
	for _, r := range text {
		own := quote(string(r))
		rest, ok := strings.CutPrefix(s, own[1:len(own)-1])
		if !ok && r > unicode.MaxLatin1 {
			rest, ok = strings.CutPrefix(s, escape(r))
			if !ok && !unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Z) {
				rest, ok = strings.CutPrefix(s, string(r))
			}
		}
		if !ok {
			return false
		}
		s = rest
	}
	return s == ""
}
