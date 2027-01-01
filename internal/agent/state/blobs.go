// Package state is what the agent keeps in its own volume, so that it can go on
// after a restart without the registry (spec 004, Artifacts and state). It never
// holds a credential value or a token.
package state

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
)

// Dir is the volume of the agent.
const Dir = "/var/lib/spg"

// The directory with the parts, as an OCI image layout has it. It is a volume of
// its own for package files, because a part arrives while the agent writes its
// state, and each volume takes one file at a time.
const (
	blobs = "blobs"
	below = "sha256"
)

// Blobs are the parts of bundles as their source gave them, each under its
// digest.
type Blobs struct {
	volume files.Volume
	layout *ocilayout.Layout
	// whole are the digests whose content was compared since the last Recheck.
	whole map[string]bool
}

// NewBlobs returns the parts in a volume.
func NewBlobs(dir string) *Blobs {
	return &Blobs{files.Volume{Dir: filepath.Join(dir, blobs), Mode: 0o600, DirMode: 0o700}, ocilayout.At(dir), map[string]bool{}}
}

func (b *Blobs) path(digest string) string {
	return filepath.Join(b.volume.Dir, below, name(digest))
}

func name(digest string) string { return strings.TrimPrefix(digest, "sha256:") }

// Recheck lets Size compare every part once more.
func (b *Blobs) Recheck() { clear(b.whole) }

// Size returns the size of a part, and false if it is not there or damaged.
func (b *Blobs) Size(digest string) (int64, bool) {
	info, err := os.Stat(b.path(digest))
	if err != nil {
		return 0, false
	}
	if !b.whole[digest] && b.Copy(digest, io.Discard) != nil {
		return 0, false
	}
	b.whole[digest] = true
	return info.Size(), true
}

// Put keeps what content writes. content compares it with the digest, and its
// error comes back as it is; one of the volume is a files.Error.
func (b *Blobs) Put(digest string, content func(io.Writer) error) error {
	if err := b.volume.Write(filepath.Join(below, name(digest)), content); err != nil {
		return err
	}
	b.whole[digest] = true
	return nil
}

// Copy writes a part to w, and fails at the end if it is damaged. An error of w
// comes back as it is.
func (b *Blobs) Copy(digest string, w io.Writer) error {
	info, err := os.Stat(b.path(digest))
	if err != nil {
		return err
	}
	return b.layout.Download(context.Background(), digest, info.Size(), w)
}

// Open returns the content of a part.
func (b *Blobs) Open(digest string) (io.ReadCloser, error) { return os.Open(b.path(digest)) }

// Read returns the content of a part that is at most limit bytes long, and
// compares it with the digest.
func (b *Blobs) Read(digest string, limit int64) ([]byte, error) {
	return b.layout.Manifest(context.Background(), digest, limit)
}

// Keep removes every other part, and what a crash left behind.
func (b *Blobs) Keep(digests ...string) error {
	keep := map[string]bool{}
	for _, d := range digests {
		keep[name(d)] = true
	}
	dir := filepath.Join(b.volume.Dir, below)
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return keep[e.Name()] })
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
		delete(b.whole, "sha256:"+e.Name())
	}
	return b.volume.Clean()
}
