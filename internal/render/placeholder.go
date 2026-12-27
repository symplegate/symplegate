package render

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protopath"

	"github.com/andreaseri/gatewright/internal/canonical"
	"github.com/andreaseri/gatewright/internal/model"
)

// This file writes and finds the placeholders that the agent replaces by
// credentials (spec 003, Placeholders).

const (
	placeholderStart = "${gwr:credential:"
	// pathID starts the id of a credential that a config names by its path.
	// The id of a client has no slash.
	pathID = "path/"
)

// credential returns the placeholder for the value at a path of the secret
// store.
func (b *builder) credential(path string) string {
	return b.placeholder(pathID+fmt.Sprintf("%x", sha256.Sum256([]byte(path)))[:12], path)
}

// clientHashes returns the placeholder for the hashes of the secrets of a
// client.
func (b *builder) clientHashes(client string) string {
	group, name, _ := model.ParseReference(client)
	return b.placeholder(strings.ReplaceAll(group, "/", ".")+"."+name, client)
}

// placeholder returns the text for a credential, stands, and records it.
func (b *builder) placeholder(id, stands string) string {
	if other, ok := b.credentials[id]; ok && other != stands && b.err == nil {
		b.err = fmt.Errorf("internal error: two credentials have the id %s", id)
	}
	if b.credentials == nil {
		b.credentials = map[string]string{}
	}
	b.credentials[id] = stands
	return placeholderStart + id + "}"
}

// checkPlaceholders makes sure that a resource holds only placeholders that
// were recorded, each as a whole value: the agent replaces nothing else.
func (b *builder) checkPlaceholders(file string, r Resource) {
	b.walk(file, r, func(at protopath.Values) {
		last := at.Index(-1)
		if last.Step.Kind() == protopath.MapIndexStep && strings.Contains(last.Step.MapIndex().String(), placeholderStart) {
			b.fail(file, r.GetName(), "has a placeholder in a key")
		}
		var text string
		switch v := last.Value.Interface().(type) {
		case string:
			text = v
		case []byte:
			text = string(v)
		}
		if strings.Contains(text, placeholderStart) && !b.recorded(text) {
			b.fail(file, r.GetName(), "has text that looks like a placeholder")
		}
	})
}

// recorded reports whether a text is a placeholder, or JSON in which no
// string but a whole value holds one.
func (b *builder) recorded(text string) bool {
	if id, ok := idOf(text); ok {
		_, known := b.credentials[id]
		return known
	}
	var tree any
	if json.Unmarshal([]byte(text), &tree) != nil {
		return false
	}
	good := true
	replaceStrings(tree, func(s string, key bool) any {
		if strings.Contains(s, placeholderStart) {
			id, ok := idOf(s)
			_, known := b.credentials[id]
			good = good && !key && ok && known
		}
		return s
	})
	return good
}

// idOf returns the id of a text that is one placeholder and nothing else.
func idOf(text string) (string, bool) {
	id, found := strings.CutPrefix(text, placeholderStart)
	id, closed := strings.CutSuffix(id, "}")
	return id, found && closed && !strings.ContainsAny(id, "${}")
}

// replaceStrings returns a JSON value with every string replaced by what f
// returns for it. f also sees the keys, which stay as they are.
func replaceStrings(v any, f func(text string, key bool) any) any {
	switch v := v.(type) {
	case string:
		return f(v, false)
	case []any:
		for i, item := range v {
			v[i] = replaceStrings(item, f)
		}
	case map[string]any:
		for key, item := range v {
			f(key, true)
			v[key] = replaceStrings(item, f)
		}
	}
	return v
}

// withTestValues returns a document with fixed values for its placeholders:
// a list with one hash for a client, a text for any other credential.
func withTestValues(document string) string {
	d := json.NewDecoder(strings.NewReader(document))
	d.UseNumber()
	var tree any
	if d.Decode(&tree) != nil {
		return document
	}
	return canonical.JSON(replaceStrings(tree, func(s string, _ bool) any {
		switch id, ok := idOf(s); {
		case !ok:
			return s
		case strings.HasPrefix(id, pathID):
			return "test"
		}
		return []any{strings.Repeat("0", 2*sha256.Size)}
	}))
}
