package bundle

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/canonical"
)

// This file writes and finds the placeholders that the agent replaces by
// credentials (spec 005, Placeholders).

// placeholderStart is the reserved text: no string holds it but a placeholder
// or a JSON document with one.
const placeholderStart = "${gwr:credential:"

var placeholderID = regexp.MustCompile(`^[a-z0-9./-]+$`)

// Placeholder returns the text that stands for the credential with an id.
func Placeholder(id string) string { return placeholderStart + id + "}" }

// Reserved reports whether a text holds what only a placeholder may hold.
func Reserved(text string) bool { return strings.Contains(text, placeholderStart) }

// Placeholders returns the ids of the placeholders in the value of a string,
// sorted, and false if Replace refuses the value.
func Placeholders(value string) ([]string, bool) {
	ids := map[string]bool{}
	_, ok := Replace(value, func(id string) any {
		ids[id] = true
		return nil
	})
	return slices.Sorted(maps.Keys(ids)), ok
}

// Replace returns the value of a string with what f returns in the place of
// every placeholder. The value is a placeholder itself, or a JSON document in
// canonical form in which whole strings are some, and which stays one. A value
// without the reserved text stays as it is. For any other value Replace
// returns false: in a document of another form, a key that occurs twice or an
// escape could hide a placeholder from one reader and not from the next.
func Replace(value string, f func(id string) any) (any, bool) {
	if id, ok := idOf(value); ok {
		return f(id), true
	}
	if !Reserved(value) {
		return value, true
	}
	tree, err := decode([]byte(value))
	if err != nil || canonical.JSON(tree) != value {
		return nil, false
	}
	ok := true
	tree = replace(tree, f, &ok)
	return canonical.JSON(tree), ok
}

func replace(v any, f func(id string) any, ok *bool) any {
	switch v := v.(type) {
	case string:
		if id, whole := idOf(v); whole {
			return f(id)
		}
		*ok = *ok && !Reserved(v)
	case []any:
		for i, item := range v {
			v[i] = replace(item, f, ok)
		}
	case map[string]any:
		for key, item := range v {
			*ok = *ok && !Reserved(key)
			v[key] = replace(item, f, ok)
		}
	}
	return v
}

// idOf returns the id of a text that is a placeholder and nothing else.
func idOf(text string) (string, bool) {
	id, found := strings.CutPrefix(text, placeholderStart)
	id, closed := strings.CutSuffix(id, "}")
	return id, found && closed && placeholderID.MatchString(id)
}
