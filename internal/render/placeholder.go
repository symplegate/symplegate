package render

import (
	"crypto/sha256"
	"strings"

	"google.golang.org/protobuf/reflect/protopath"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
)

// This file writes and finds the placeholders that the agent replaces by
// credentials (spec 003, Placeholders).

// pathID starts the id of a credential that a config names by its path. The
// id of a client has no slash.
const pathID = "path/"

// credential returns the placeholder for the value at a path of the secret
// store.
func (b *builder) credential(path string) string {
	return b.placeholder(bundle.Credential{ID: pathID + bundle.Digest([]byte(path))[:12], Path: path, Format: bundle.FormatString})
}

// clientHashes returns the placeholder for the hashes of the secrets of the
// client of a contract.
func (b *builder) clientHashes(c *resolve.Contract) string {
	group, name, _ := model.ParseReference(c.Client.V)
	return b.placeholder(bundle.Credential{ID: strings.ReplaceAll(group, "/", ".") + "." + name, Path: c.Credential, Version: versionOf(c.CredentialVersion), Format: bundle.FormatHashes})
}

// versionOf returns the version that a resource pins, nil for the latest one.
func versionOf(v model.Value[int64]) *int64 {
	if !v.Set() {
		return nil
	}
	return &v.V
}

// placeholder returns the text for a credential and records it.
func (b *builder) placeholder(c bundle.Credential) string {
	record(b, b.credentials, c.ID, c, "credentials have the id")
	return bundle.Placeholder(c.ID)
}

// checkPlaceholders makes sure that a resource holds only placeholders that
// were recorded, each as a whole value: the agent replaces nothing else.
func (b *builder) checkPlaceholders(file string, r Resource) {
	b.walk(file, r, func(at protopath.Values) {
		last := at.Index(-1)
		if last.Step.Kind() == protopath.MapIndexStep && bundle.Reserved(last.Step.MapIndex().String()) {
			b.fail(file, r.GetName(), "has a placeholder in a key")
		}
		var text string
		switch v := last.Value.Interface().(type) {
		case string:
			text = v
		case []byte:
			text = string(v)
		}
		if !b.recorded(text) {
			b.fail(file, r.GetName(), "has text that looks like a placeholder")
		}
	})
}

// recorded reports whether every placeholder in a value was recorded, and the
// value holds none anywhere else.
func (b *builder) recorded(text string) bool {
	ids, good := bundle.Placeholders(text)
	for _, id := range ids {
		_, known := b.credentials[id]
		good = good && known
	}
	return good
}

// withTestValues returns a document with fixed values for its placeholders:
// a list with one hash for a client, a text for any other credential.
func withTestValues(document string) string {
	out, ok := bundle.Replace(document, func(id string) any {
		if strings.HasPrefix(id, pathID) {
			return "test"
		}
		return []any{strings.Repeat("0", 2*sha256.Size)}
	})
	if text, isText := out.(string); ok && isText {
		return text
	}
	return document
}
