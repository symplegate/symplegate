// Package bundle is the format of a bundle (spec 005): its manifest, the
// rules for its files and the state at an instant. spg writes it and the
// agent reads it, so the package knows neither Envoy nor the network.
package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/symplegate/symplegate/internal/canonical"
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

// The value formats of credentials that spg render writes.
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
	complete(tree, reflect.TypeFor[Manifest]())
	return []byte(canonical.JSON(tree))
}

// Decode reads a manifest and returns the fields that it does not know,
// sorted: the agent ignores them, spg does not accept them. It refuses what two
// programs could read in two ways: a text that is not UTF-8 or that holds half of a
// surrogate pair, and a known field that stands twice in its object. It checks
// nothing else of the form, and not what the fields hold.
//
// Whoever pushes a bundle chooses how many entries its lists have, and the agent
// has little memory. So Decode reads the manifest twice, and each list gets its
// memory once. A list that grows is copied again and again, and what the garbage
// collector has not freed yet counts as well.
func Decode(data []byte) (m *Manifest, unknown []string, err error) {
	if err := check(data); err != nil {
		return nil, nil, err
	}
	r := reader{}
	if err := r.read(data, reflect.Value{}); err != nil {
		return nil, nil, err
	}
	// Another version may give a field another type.
	if !r.one {
		return nil, nil, fmt.Errorf("formatVersion must be %d", FormatVersion)
	}
	m = &Manifest{}
	if err := r.read(data, reflect.ValueOf(m).Elem()); err != nil {
		return nil, nil, err
	}
	slices.Sort(r.unknown)
	return m, slices.Compact(r.unknown), nil
}

// reader reads a manifest twice: first without a value to fill, when it only counts
// the entries of the lists and collects the unknown fields.
type reader struct {
	d *jsontext.Decoder
	// one says that formatVersion is 1.
	one bool
	// path leads to the value that comes next, without the numbers of entries.
	path    []byte
	unknown []string
	// lengths are the numbers of entries of the lists, in the order of the text.
	lengths []int
}

func (r *reader) read(data []byte, v reflect.Value) error {
	r.d = decoder(data)
	return r.value(reflect.TypeFor[Manifest](), v)
}

func decoder(data []byte) *jsontext.Decoder {
	// It reads a buffer in place, without a copy.
	return jsontext.NewDecoder(bytes.NewBuffer(data), jsontext.AllowDuplicateNames(true))
}

// value reads the next value, which should have a type, into v if that is valid.
func (r *reader) value(t reflect.Type, v reflect.Value) error {
	kind := r.d.PeekKind()
	if kind == 'n' {
		return r.d.SkipValue()
	}
	if t.Kind() == reflect.Pointer {
		if t = t.Elem(); v.IsValid() {
			v.Set(reflect.New(t))
			v = v.Elem()
		}
	}
	switch {
	case t.Kind() == reflect.Slice && kind == '[':
		return r.list(t, v)
	case t.Kind() == reflect.Struct && kind == '{':
		return r.object(t, v)
	case !v.IsValid():
		return r.d.SkipValue()
	}
	text, err := r.d.ReadToken()
	if err != nil {
		return err
	}
	switch {
	case t.Kind() == reflect.String && kind == '"':
		v.SetString(text.String())
		return nil
	case t.Kind() == reflect.Bool && (kind == 't' || kind == 'f'):
		v.SetBool(text.Bool())
		return nil
	case v.CanInt() && kind == '0':
		if n, err := strconv.ParseInt(text.String(), 10, t.Bits()); err == nil {
			v.SetInt(n)
			return nil
		}
	}
	return wrongType("")
}

func (r *reader) list(t reflect.Type, v reflect.Value) error {
	if _, err := r.d.ReadToken(); err != nil {
		return err
	}
	at, n := len(r.lengths), 0
	if v.IsValid() {
		v.Set(reflect.MakeSlice(t, r.lengths[0], r.lengths[0]))
		r.lengths = r.lengths[1:]
	} else {
		r.lengths = append(r.lengths, 0)
	}
	for ; r.d.PeekKind() != ']'; n++ {
		entry := reflect.Value{}
		if v.IsValid() {
			entry = v.Index(n)
		}
		if err := r.value(t.Elem(), entry); err != nil {
			return in(strconv.Itoa(n), err)
		}
	}
	if !v.IsValid() {
		r.lengths[at] = n
	}
	_, err := r.d.ReadToken()
	return err
}

func (r *reader) object(t reflect.Type, v reflect.Value) error {
	if _, err := r.d.ReadToken(); err != nil {
		return err
	}
	seen := uint64(0) // a bit for each field that has come
	for r.d.PeekKind() != '}' {
		text, err := r.d.ReadValue()
		if err != nil {
			return err
		}
		above := len(r.path)
		if above > 0 {
			r.path = append(r.path, '.')
		}
		start := len(r.path)
		r.path = appendName(r.path, text)
		f, ok := fields()[t][string(r.path[start:])]
		switch n := len(r.unknown); {
		case !ok:
			if !v.IsValid() && (n == 0 || r.unknown[n-1] != string(r.path)) {
				r.unknown = append(r.unknown, string(r.path))
			}
			err = r.d.SkipValue()
		case seen&(1<<f.at) != 0:
			return fmt.Errorf("%s stands twice", r.path)
		case v.IsValid():
			err = in(f.name, r.value(f.t, v.Field(f.at)))
		case string(r.path) == "formatVersion":
			text, err = r.d.ReadValue()
			r.one = string(text) == "1"
		default:
			err = r.value(f.t, v)
		}
		if err != nil {
			return err
		}
		if r.path = r.path[:above]; ok {
			seen |= 1 << f.at
		}
	}
	_, err := r.d.ReadToken()
	return err
}

// appendName appends the name that stands in a text, or the start of a long one.
// The names that a manifest has are much shorter, however they are written.
func appendName(name, text []byte) []byte {
	const most = 200
	if len(text) > most {
		return append(append(name, bytes.ToValidUTF8(text[1:most], nil)...), "..."...)
	}
	name, _ = jsontext.AppendUnquote(name, text) // Decode has checked the text
	return name
}

// wrongType is the path to a value of another type.
type wrongType string

func (w wrongType) Error() string { return string(w) + " has a value of another type" }

// in adds the name or the number of what holds a value to an error about its type.
func in(name string, err error) error {
	if w, ok := err.(wrongType); ok && w != "" {
		return wrongType(name + "." + string(w))
	} else if ok {
		return wrongType(name)
	}
	return err
}

type field struct {
	name string
	at   int
	t    reflect.Type
}

// fields returns the fields of each type in a manifest, by their name in JSON.
var fields = sync.OnceValue(func() map[reflect.Type]map[string]field {
	out := map[reflect.Type]map[string]field{}
	var add func(t reflect.Type)
	add = func(t reflect.Type) {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice:
			add(t.Elem())
		case reflect.Struct:
			out[t] = map[string]field{}
			for i := range t.NumField() {
				name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
				out[t][name] = field{name, i, t.Field(i).Type}
				add(t.Field(i).Type)
			}
		}
	}
	add(reflect.TypeFor[Manifest]())
	return out
})

// Read reads a manifest as spg accepts it: it knows every field, and the bytes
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
		return fail("the manifest is not in the form in which spg writes it")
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

// maxValues is the most names and values that a manifest may have. One that spg
// writes stays far below it at MaxManifest. In memory an entry of three bytes
// needs 80.
const maxValues = 1_000_000

// check makes sure that a text is one value in JSON and valid UTF-8, and that it
// has no more than maxValues before its first mistake.
func check(data []byte) error {
	d := decoder(data)
	for n := 0; ; {
		t, err := d.ReadToken()
		if err == io.EOF && n > 0 {
			return nil
		}
		if _, values := d.StackIndex(0); err != nil || values > 1 {
			return errors.New("no valid JSON")
		}
		if k := t.Kind(); k != '}' && k != ']' {
			n++
		}
		if n > maxValues {
			return fmt.Errorf("it has more than %d names and values", maxValues)
		}
	}
}

// complete gives every list that is null its entries, none.
func complete(v any, t reflect.Type) {
	switch t.Kind() {
	case reflect.Pointer:
		complete(v, t.Elem())
	case reflect.Slice:
		items, _ := v.([]any)
		for _, item := range items {
			complete(item, t.Elem())
		}
	case reflect.Struct:
		object, _ := v.(map[string]any)
		for name, field := range object {
			if of := fields()[t][name].t; field == nil && of.Kind() == reflect.Slice {
				object[name] = []any{}
			} else {
				complete(field, of)
			}
		}
	}
}
