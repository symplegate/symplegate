// Package ocilayout reads OCI image layouts, directories that hold images and
// artifacts by their digest.
package ocilayout

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
	// ErrNoModule: the artifact is not one layer with a Wasm module.
	ErrNoModule = errors.New("the artifact is no Wasm module")
)

// wasmLayer is the media type of the only layer of a module (spec 004, Wasm
// modules).
const wasmLayer = "application/wasm"

// maxManifest is the size that registries have to accept for a manifest.
const maxManifest = 4 << 20

var digestForm = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Open returns the layout in a directory.
func Open(dir string) (*Layout, error) {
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
	var manifest bytes.Buffer
	if _, err := l.blob(digest, &manifest, maxManifest); err != nil {
		return "", err
	}
	var m struct {
		Layers []struct{ MediaType, Digest string }
	}
	if json.Unmarshal(manifest.Bytes(), &m) != nil || len(m.Layers) != 1 || m.Layers[0].MediaType != wasmLayer {
		return "", ErrNoModule
	}
	return l.blob(m.Layers[0].Digest, io.Discard, -1)
}

// blob copies the content of a digest, returns its path and reports other
// content than the digest says. A limit of -1 is none.
func (l *Layout) blob(digest string, to io.Writer, limit int64) (string, error) {
	if !digestForm.MatchString(digest) {
		return "", ErrNoModule
	}
	hash := strings.TrimPrefix(digest, "sha256:")
	path := filepath.Join(l.dir, "blobs", "sha256", hash)
	// Look first: opening a FIFO would block.
	switch info, err := os.Stat(path); {
	case errors.Is(err, fs.ErrNotExist):
		return "", ErrMissing
	case err != nil:
		return "", reason(err)
	case !info.Mode().IsRegular():
		return "", errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", reason(err)
	}
	defer f.Close()
	var from io.Reader = f
	if limit >= 0 {
		from = io.LimitReader(f, limit)
	}
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(to, sum), from); err != nil {
		return "", reason(err)
	}
	if hex.EncodeToString(sum.Sum(nil)) != hash {
		return "", ErrDigest
	}
	return path, nil
}

// reason leaves out the path of an error of the file system.
func reason(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}
