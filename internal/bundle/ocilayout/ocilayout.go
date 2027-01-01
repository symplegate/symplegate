// Package ocilayout writes and reads OCI image layouts, directories that hold
// images and artifacts by their digest, and packs a bundle as such an artifact
// (spec 005, OCI artifact).
package ocilayout

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/symplegate/symplegate/internal/bundle"
)

// Layout is a directory with an OCI image layout.
type Layout struct{ dir string }

// The errors of a layout and of what it holds. Others say why something
// cannot be read, without its path.
var (
	ErrNoLayout = errors.New("it is no OCI image layout")
	// ErrMissing: the layout lacks the artifact or its layer.
	ErrMissing = errors.New("the artifact is missing")
	// ErrDigest: the content of the artifact or of its layer has another
	// digest than its name says.
	ErrDigest = errors.New("the artifact has another digest")
	// ErrLong: the content is longer than the caller allows.
	ErrLong = errors.New("the content is too long")
	// ErrNoModule: the artifact is not one layer with a Wasm module.
	ErrNoModule = errors.New("the artifact is no Wasm module")

	ErrNoBundle      = errors.New("it holds no bundle")
	ErrSeveral       = errors.New("it holds several bundles")
	ErrInvalidBundle = errors.New("the bundle is not valid")
	ErrLongManifest  = errors.New("the manifest of the bundle is too long")

	errNoIndex   = errors.New("it holds no index.json, which spg bundle writes last")
	errNoRegular = errors.New("not a regular file")
	errForm      = errors.New("the digest has another form")
)

// wasmLayer is the media type of the only layer of a module (spec 004, Wasm
// modules).
const wasmLayer = "application/wasm"

const (
	// maxManifest is the size that registries have to accept for a manifest.
	maxManifest = 4 << 20
	// maxOwn is the longest manifest of a bundle or a module. spg writes less
	// than 1 KiB, and an agent decodes it before it looks at the signature: as
	// an object, a manifest can need a hundred times its length.
	maxOwn = 64 << 10
)

var digestForm = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Open returns the layout in a directory. As in the path of -o, "." and ".."
// are resolved in the text.
func Open(dir string) (*Layout, error) {
	dir = filepath.Clean(dir)
	if _, err := os.ReadDir(dir); err != nil {
		return nil, reason(err)
	}
	switch info, err := os.Stat(filepath.Join(dir, "oci-layout")); {
	case errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular():
		return nil, ErrNoLayout
	case err != nil:
		return nil, reason(err)
	}
	return &Layout{dir}, nil
}

// Module returns the path of a Wasm module, below the directory that Open got.
// The digest is that of the artifact, whose only layer is the module; the
// content of both is compared with their digests.
func (l *Layout) Module(digest string) (string, error) {
	fail := func(err error) (string, error) {
		switch err {
		case errForm:
			err = ErrNoModule
		case ErrLong:
			err = ErrDigest
		}
		return "", err
	}
	manifest, err := l.read(digest, maxManifest)
	if err != nil {
		return fail(err)
	}
	layer, err := ModuleDigest(manifest)
	if err != nil {
		return "", err
	}
	path, f, _, err := l.open(layer, math.MaxInt64)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	// Not in memory: a module can be long.
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", reason(err)
	}
	if "sha256:"+hex.EncodeToString(sum.Sum(nil)) != layer {
		return "", ErrDigest
	}
	return path, nil
}

// ModuleDigest returns the digest of the module that the OCI manifest of its
// artifact names, or ErrNoModule for any other content.
func ModuleDigest(manifest []byte) (string, error) {
	var m struct {
		Layers []struct{ MediaType, Digest string }
	}
	if len(manifest) > maxOwn || json.Unmarshal(manifest, &m) != nil || len(m.Layers) != 1 || m.Layers[0].MediaType != wasmLayer {
		return "", ErrNoModule
	}
	return m.Layers[0].Digest, nil
}

// descriptor names a blob. Its type and that of an artifact are read with the
// second version of encoding/json: it takes a key only as it is written here
// and refuses one that stands twice. Another program could read another value.
type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int               `json:"size"`
	Annotations map[string]string `json:"annotations"`
	// ArtifactType can be missing in an index.
	ArtifactType string `json:"artifactType"`
}

// Bundle returns the bundle that index.json names with a tag, or without a tag
// the only one. The blobs have the digests and the sizes that name them.
// maxBytes and maxFiles are the limits of Unpack: a longer layer is not read.
func (l *Layout) Bundle(tag string, maxBytes int64, maxFiles int) (*Packed, error) {
	found, err := l.find(tag)
	if err != nil {
		return nil, err
	}
	if !found.valid() {
		return nil, ErrInvalidBundle
	}
	config, err := l.content(found.Config, bundle.MaxManifest, ErrLongManifest)
	if err != nil {
		return nil, err
	}
	layer, err := l.content(found.Layers[0], MaxLayer(maxBytes, maxFiles), ErrLimit)
	if err != nil {
		return nil, err
	}
	return &Packed{Manifest: found.data, Config: config, Layer: layer}, nil
}

// Resolve returns the digest of the bundle that Bundle would return, without a
// look at its blobs.
func (l *Layout) Resolve(tag string) (string, error) {
	found, err := l.find(tag)
	if err != nil {
		return "", err
	}
	return digest(found.data), nil
}

// find returns the bundle that index.json names with a tag, or without a tag
// the only one.
func (l *Layout) find(tag string) (*artifact, error) {
	index, err := l.index()
	if err != nil {
		return nil, err
	}
	var found *artifact
	sizes := map[string]int{} // of the manifests that were read, by their digest
	for _, e := range index {
		// Signatures and other tags stand in the same list. Other programs
		// leave out artifactType there, so only the manifest tells.
		if e.MediaType != ManifestType || tag != "" && e.Annotations[refName] != tag {
			continue
		}
		if size, ok := sizes[e.Digest]; ok {
			if e.Size != size {
				return nil, ErrInvalidBundle
			}
			continue
		}
		sizes[e.Digest] = e.Size
		a, err := l.artifact(e)
		switch {
		case err != nil:
			return nil, err
		case a.ArtifactType != BundleType:
		case found != nil:
			return nil, ErrSeveral
		default:
			found = a
		}
	}
	if found == nil {
		return nil, ErrNoBundle
	}
	return found, nil
}

// index returns the entries of index.json.
func (l *Layout) index() ([]descriptor, error) {
	data, err := readFile(filepath.Join(l.dir, "index.json"), maxManifest)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errNoIndex
	case err == ErrLong:
		return nil, ErrNoLayout
	case err != nil:
		return nil, err
	}
	var index struct {
		Manifests []descriptor `json:"manifests"`
	}
	if jsonv2.Unmarshal(data, &index) != nil {
		return nil, ErrNoLayout
	}
	return index.Manifests, nil
}

// artifact is the manifest of an artifact.
type artifact struct {
	MediaType    string       `json:"mediaType"`
	ArtifactType string       `json:"artifactType"`
	Config       descriptor   `json:"config"`
	Layers       []descriptor `json:"layers"`

	data []byte // its text
}

// valid reports whether the artifact has the parts of a bundle.
func (a *artifact) valid() bool {
	return a.MediaType == ManifestType && a.Config.MediaType == ConfigType && len(a.Layers) == 1 && a.Layers[0].MediaType == LayerType
}

// ConfigDigest returns the digest of the config blob that the OCI manifest of a
// bundle names, or ErrNoBundle for any other content.
func ConfigDigest(manifest []byte) (string, error) {
	config, _, err := Parts(manifest)
	return config.Digest, err
}

// Part names a blob of a bundle.
type Part struct {
	Digest string
	Size   int64
}

// Parts returns the config blob and the layer that the OCI manifest of a bundle
// names, or ErrNoBundle for any other content.
func Parts(manifest []byte) (config, layer Part, err error) {
	var a artifact
	if len(manifest) > maxOwn || jsonv2.Unmarshal(manifest, &a) != nil || a.ArtifactType != BundleType || !a.valid() {
		return Part{}, Part{}, ErrNoBundle
	}
	return Part{a.Config.Digest, int64(a.Config.Size)}, Part{a.Layers[0].Digest, int64(a.Layers[0].Size)}, nil
}

// artifact reads the manifest of an entry of the index. One that is too long for
// a bundle has no type.
func (l *Layout) artifact(e descriptor) (*artifact, error) {
	data, err := l.read(e.Digest, maxManifest)
	a := &artifact{data: data}
	switch {
	case err == nil && len(data) > maxOwn:
		return a, nil
	case err == errForm || err == ErrLong || err == nil && (e.Size != len(data) || jsonv2.Unmarshal(data, a) != nil):
		return nil, ErrInvalidBundle
	case err != nil:
		return nil, err
	}
	return a, nil
}

// content returns the blob of a bundle that a descriptor names. The error long
// says that it is longer than the limit.
func (l *Layout) content(d descriptor, limit int64, long error) ([]byte, error) {
	data, err := l.read(d.Digest, limit)
	switch {
	case err == ErrLong:
		return nil, long
	case err == errForm || err == nil && d.Size != len(data):
		return nil, ErrInvalidBundle
	}
	return data, err
}

// read returns the content of a digest and reports another one than the digest
// says.
func (l *Layout) read(name string, limit int64) ([]byte, error) {
	_, f, size, err := l.open(name, limit)
	if err != nil {
		return nil, err
	}
	data, err := readAll(f, size, limit)
	if err == nil && digest(data) != name {
		err = ErrDigest
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// open opens the blob of a digest, which is no longer than the limit, and
// returns its path and its size as well.
func (l *Layout) open(digest string, limit int64) (string, *os.File, int64, error) {
	if !digestForm.MatchString(digest) {
		return "", nil, 0, errForm
	}
	path := filepath.Join(l.dir, "blobs", "sha256", strings.TrimPrefix(digest, "sha256:"))
	f, size, err := openFile(path, limit)
	if errors.Is(err, fs.ErrNotExist) {
		err = ErrMissing
	}
	return path, f, size, err
}

// openFile opens a regular file that is no longer than the limit.
func openFile(name string, limit int64) (*os.File, int64, error) {
	// Look first: opening a FIFO would block.
	info, err := os.Stat(name)
	switch {
	case err != nil:
		return nil, 0, reason(err)
	case !info.Mode().IsRegular():
		return nil, 0, errNoRegular
	case info.Size() > limit:
		return nil, 0, ErrLong
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, 0, reason(err)
	}
	return f, info.Size(), nil
}

func readFile(name string, limit int64) ([]byte, error) {
	f, size, err := openFile(name, limit)
	if err != nil {
		return nil, err
	}
	return readAll(f, size, limit)
}

// readAll reads and closes a file. The memory is that of its size: a buffer
// that grows needs three times as much.
func readAll(f *os.File, size, limit int64) ([]byte, error) {
	defer f.Close()
	b := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	if _, err := b.ReadFrom(io.LimitReader(f, limit)); err != nil {
		return nil, reason(err)
	}
	return b.Bytes(), nil
}

// reason leaves out the path of an error of the file system.
func reason(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}
