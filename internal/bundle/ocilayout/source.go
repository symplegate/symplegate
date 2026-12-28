package ocilayout

import (
	"context"
	"crypto/sha256"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
)

// This file lets the agent read a layout as it reads a registry (spec 004,
// bundle.layout).

// At returns a directory of blobs, as a layout has them, that need not be a
// layout: the agent keeps the parts of its bundles in one. Only Manifest and
// Download work there.
func At(dir string) *Layout { return &Layout{filepath.Clean(dir)} }

// Manifest returns the manifest of an artifact.
func (l *Layout) Manifest(_ context.Context, digest string, limit int64) ([]byte, error) {
	return l.read(digest, limit)
}

// Download writes the blob with a digest to w. An error of w comes back as it
// is. After an error w can hold a part of the blob or another content.
func (l *Layout) Download(_ context.Context, digest string, limit int64, w io.Writer) error {
	_, f, _, err := l.open(digest, limit)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	// The file can grow meanwhile.
	n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(f, limit+1))
	switch {
	case err != nil:
		return reason(err)
	case n > limit:
		return ErrLong
	case fmt.Sprintf("sha256:%x", sum.Sum(nil)) != digest:
		return ErrDigest
	}
	return nil
}

// Signatures returns the layout as a source of signatures.
func (l *Layout) Signatures() sign.Source { return signatures{l} }

type signatures struct{ l *Layout }

// maxReferrer is the longest manifest of a signature (spec 007).
const maxReferrer = 64 << 10

// errList is a list of signatures that is not read to its end.
var errList = errors.New("the layout holds too many signatures")

// Referrers reads the manifests that index.json names, because only a manifest
// says what its subject is. One that cannot be read is no signature.
func (s signatures) Referrers(_ context.Context, digest, artifactType string, limit int) ([]sign.Referrer, error) {
	index, err := s.l.index()
	if err != nil {
		return nil, err
	}
	var found []sign.Referrer
	seen := map[string]bool{}
	for _, e := range index {
		// Other programs leave out artifactType in the index.
		if e.MediaType != ManifestType || e.ArtifactType != "" && e.ArtifactType != artifactType || seen[e.Digest] {
			continue
		}
		seen[e.Digest] = true
		data, err := s.l.read(e.Digest, maxReferrer)
		if err != nil {
			if err = usable(err); err != sign.ErrContent {
				return nil, err
			}
			continue
		}
		var m struct {
			ArtifactType string            `json:"artifactType"`
			Annotations  map[string]string `json:"annotations"`
			Subject      descriptor        `json:"subject"`
		}
		if jsonv2.Unmarshal(data, &m) != nil || m.ArtifactType != artifactType || m.Subject.Digest != digest {
			continue
		}
		if len(found) == limit {
			return nil, errList
		}
		found = append(found, sign.Referrer{Digest: e.Digest, Created: m.Annotations["org.opencontainers.image.created"], Predicate: m.Annotations["dev.sigstore.bundle.predicateType"]})
	}
	return found, nil
}

func (s signatures) Manifest(_ context.Context, digest string, limit int64) ([]byte, error) {
	data, err := s.l.read(digest, limit)
	return data, usable(err)
}

func (s signatures) Blob(ctx context.Context, digest string, limit int64) ([]byte, error) {
	return s.Manifest(ctx, digest, limit)
}

// usable returns sign.ErrContent for what the layout lacks or holds wrongly.
func usable(err error) error {
	switch err {
	case ErrMissing, ErrDigest, errForm, ErrLong:
		return sign.ErrContent
	}
	return err
}
