// Package canonical writes generic trees as canonical YAML and JSON (spec
// 005): the same tree always gives the same bytes.
package canonical

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// YAML writes a tree of map[string]any, []any, string, bool, json.Number and
// nil. Strings are valid UTF-8.
func YAML(tree any) ([]byte, error) {
	var w writer
	w.value(tree, 0, false)
	if w.err != nil {
		return nil, w.err
	}
	return w.Bytes(), nil
}

// maxKey is how long a key in quotes may be: YAML reads no longer one that
// stands on one line with its value.
const maxKey = 1024

type writer struct {
	bytes.Buffer
	err error
}

// value writes a value that starts a line, or one behind "- " of a list item
// with inItem. Its lines are indented by indent spaces.
func (w *writer) value(v any, indent int, inItem bool) {
	pad := func(i int) {
		if i > 0 || !inItem {
			w.WriteString(strings.Repeat(" ", indent))
		}
	}
	switch v := v.(type) {
	case map[string]any:
		if len(v) == 0 {
			w.WriteString("{}\n")
			return
		}
		for i, key := range slices.Sorted(maps.Keys(v)) {
			pad(i)
			k := quote(key)
			if utf8.RuneCountInString(k) > maxKey {
				w.err = errors.New("canonical YAML: a key is longer than a line may hold")
				return
			}
			w.WriteString(k + ":")
			if nested(v[key]) {
				w.WriteString("\n")
				w.value(v[key], indent+2, false)
			} else {
				w.WriteString(" ")
				w.value(v[key], 0, true)
			}
		}
	case []any:
		if len(v) == 0 {
			w.WriteString("[]\n")
			return
		}
		for i, item := range v {
			pad(i)
			w.WriteString("- ")
			w.value(item, indent+2, true)
		}
	case nil:
		w.WriteString("null\n")
	case string:
		w.WriteString(quote(v) + "\n")
	case bool:
		fmt.Fprintf(w, "%t\n", v)
	case json.Number:
		w.WriteString(v.String() + "\n")
	default:
		w.err = fmt.Errorf("canonical YAML: a value of type %T", v)
	}
}

// nested reports whether a value of a map stands in lines of its own.
func nested(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		return len(v) > 0
	case []any:
		return len(v) > 0
	}
	return false
}

// quote returns a string in double quotes on one line.
func quote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2) // a long text is not copied again and again
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteString(escape(r))
		}
	}
	b.WriteByte('"')
	return b.String()
}

// escape returns how quote writes a character that cannot be printed.
func escape(r rune) string {
	if r > 0xffff {
		return fmt.Sprintf(`\U%08X`, r)
	}
	return fmt.Sprintf(`\u%04X`, r)
}
