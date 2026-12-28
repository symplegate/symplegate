// Package bundle is the format of a bundle (spec 005): its manifest, the
// rules for its files and the state at an instant. gwr writes it and the
// agent reads it, so the package knows neither Envoy nor the network.
package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/canonical"
)

const (
	// FormatVersion is the version of the manifest that this package knows.
	FormatVersion = 1
	// ManifestFile is the name of the manifest in the directory.
	ManifestFile = "bundle.json"

	// MaxBytes and MaxFiles are the most that the files of a bundle may have
	// together and in number: what the agent accepts by default.
	MaxBytes = 64 << 20
	MaxFiles = 10000

	// MaxManifest is the most bytes that a manifest may have.
	MaxManifest = 16 << 20
)

// TypeWasm is the type of an artifact that is a Wasm module.
const TypeWasm = "wasm"

// The value formats of credentials that gwr render writes.
const (
	FormatString      = "string"
	FormatHashes      = "sha256-hex-list"
	FormatCertificate = "pem-certificate"
	FormatPrivateKey  = "pem-private-key"
)

// Manifest is bundle.json. Only the fields with omitempty can be missing in
// it.
type Manifest struct {
	FormatVersion int          `json:"formatVersion"`
	Gateway       string       `json:"gateway"`
	Bundle        string       `json:"bundle,omitempty"`
	Environment   string       `json:"environment"`
	Revision      string       `json:"revision,omitempty"`
	Partial       bool         `json:"partial"`
	Generator     Generator    `json:"generator"`
	Agent         Agent        `json:"agent"`
	Envoy         Envoy        `json:"envoy"`
	Signature     Signature    `json:"signature"`
	Status        *Status      `json:"status,omitempty"`
	ReferenceTime string       `json:"referenceTime"`
	Files         []File       `json:"files"`
	Artifacts     []Artifact   `json:"artifacts"`
	Services      []Service    `json:"services"`
	Credentials   []Credential `json:"credentials"`
	Schedule      []Entry      `json:"schedule"`
}

// Generator is what wrote the bundle, without a version if it is no release.
type Generator struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// Agent says which agent the bundle needs.
type Agent struct {
	MinVersion string `json:"minVersion"`
}

// Envoy says for which Envoy the bundle was rendered.
type Envoy struct {
	Version string `json:"version"`
}

// Signature says whether the environment refuses a bundle without one.
type Signature struct {
	Required bool `json:"required"`
}

// Status says how status records are verified.
type Status struct {
	Mode    string   `json:"mode"`
	Signers []Signer `json:"signers"`
}

// Signer is an agent that signs status records.
type Signer struct {
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
}

// File is a file of the bundle.
type File struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	SHA256 string `json:"sha256"`
}

// Artifact is a module that the agent fetches. Path is where it puts it,
// below the directory with the generated files.
type Artifact struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	Digest string `json:"digest"`
	Path   string `json:"path"`
}

// Service is a container that has to run in the pod.
type Service struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	Digest string `json:"digest"`
}

// Credential is what a placeholder stands for, and where it stands.
type Credential struct {
	ID      string   `json:"id"`
	Path    string   `json:"path"`
	Version *int64   `json:"version,omitempty"`
	Format  string   `json:"format"`
	Files   []string `json:"files"`
}

// Entry is a later slice, as the difference from the one before.
type Entry struct {
	Slice  int      `json:"slice"`
	At     string   `json:"at"`
	Files  []File   `json:"files"`
	Remove []string `json:"remove"`
}

// Digest returns the SHA-256 of a content as the manifest writes it.
func Digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// DataDir returns the name of the directory for a document with the files that
// it refers to: "@" and the start of a SHA-256 over their paths in it and the
// digests of their contents, by which files holds them.
func DataDir(files map[string]string) string {
	sum := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(sum, "%s\x00%s\n", path, files[path])
	}
	return fmt.Sprintf("@%x", sum.Sum(nil))[:13]
}

// ModulePath returns the path of the module of a definition as an artifact.
func ModulePath(definition, digest string) string {
	return "wasm/" + definition + "-" + strings.TrimPrefix(digest, "sha256:") + ".wasm"
}

// ImmutableTag returns the tag that names this bundle for good: its environment
// and the first 12 characters of its revision, which must be valid.
func (m *Manifest) ImmutableTag() string { return m.Environment + "-" + m.Revision[:12] }

// Encode returns the manifest as canonical JSON. A list without entries is
// [], never null.
func (m *Manifest) Encode() []byte {
	data, err := json.Marshal(m)
	if err != nil {
		panic(err) // the types hold nothing but what JSON knows
	}
	tree, err := decode(data)
	if err != nil {
		panic(err)
	}
	complete(tree, reflect.TypeFor[Manifest](), "", nil)
	return []byte(canonical.JSON(tree))
}

// Decode reads a manifest and returns the fields that it does not know,
// sorted: the agent ignores them, gwr does not accept them. Neither the form
// of the JSON nor what the fields hold is checked here.
func Decode(data []byte) (m *Manifest, unknown []string, err error) {
	if !few(data) {
		return nil, nil, fmt.Errorf("it has more than %d names and values", maxValues)
	}
	tree, err := decode(data)
	if err != nil {
		return nil, nil, err
	}
	// Another version may give a field another type.
	if top, _ := tree.(map[string]any); top["formatVersion"] != json.Number("1") {
		return nil, nil, fmt.Errorf("formatVersion must be %d", FormatVersion)
	}
	complete(tree, reflect.TypeFor[Manifest](), "", &unknown)
	slices.Sort(unknown)
	// Without the unknown fields: encoding/json would take Files for files.
	data, err = json.Marshal(tree)
	if err != nil {
		return nil, nil, err
	}
	m = &Manifest{}
	if err := json.Unmarshal(data, m); err != nil {
		if wrong := (*json.UnmarshalTypeError)(nil); errors.As(err, &wrong) {
			return nil, nil, fmt.Errorf("%s has a value of another type", wrong.Field)
		}
		return nil, nil, err
	}
	return m, slices.Compact(unknown), nil
}

// Read reads a manifest as gwr accepts it: it knows every field, and the bytes
// are those that Encode writes. The problems are all of KindFormat; without one,
// Check says what is wrong with the fields.
func Read(data []byte) (*Manifest, []Problem) {
	fail := func(text string) (*Manifest, []Problem) { return nil, []Problem{{Kind: KindFormat, Text: text}} }
	if len(data) > MaxManifest {
		return fail(fmt.Sprintf("the manifest has more than %d MiB", MaxManifest>>20))
	}
	m, unknown, err := Decode(data)
	switch {
	case err != nil:
		return fail(err.Error())
	case len(unknown) > 0:
		return fail("unknown fields: " + strings.Join(unknown, ", "))
	case !bytes.Equal(m.Encode(), data):
		return fail("the manifest is not in the form in which gwr writes it")
	}
	return m, nil
}

// decode reads one JSON value with all digits of its numbers.
func decode(data []byte) (tree any, err error) {
	if !json.Valid(data) {
		return nil, errors.New("no valid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return tree, d.Decode(&tree)
}

// maxValues is the most names and values that a manifest may have. One that gwr
// writes stays far below it at MaxManifest. In memory each can need a hundred
// times its text.
const maxValues = 1_000_000

// few reports whether JSON has no more than maxValues before its first mistake.
func few(data []byte) bool {
	d := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	for n := 0; ; {
		t, err := d.ReadToken()
		if err != nil {
			return true // or its end
		}
		if k := t.Kind(); k != '}' && k != ']' {
			n++
		}
		if n > maxValues {
			return false
		}
	}
}

// complete gives every list that is null its entries, none, and removes every
// field that the type does not have, whose path it adds to unknown.
func complete(v any, t reflect.Type, path string, unknown *[]string) {
	switch t.Kind() {
	case reflect.Pointer:
		complete(v, t.Elem(), path, unknown)
	case reflect.Slice:
		items, _ := v.([]any)
		for _, item := range items {
			complete(item, t.Elem(), path, unknown)
		}
	case reflect.Struct:
		fields, _ := v.(map[string]any)
		known := map[string]reflect.Type{}
		for i := range t.NumField() {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			known[name] = t.Field(i).Type
		}
		for name, field := range fields {
			of, ok := known[name]
			switch {
			case !ok:
				delete(fields, name)
				*unknown = append(*unknown, path+name)
			case field == nil && of.Kind() == reflect.Slice:
				fields[name] = []any{}
			default:
				complete(field, of, path+name+".", unknown)
			}
		}
	}
}
