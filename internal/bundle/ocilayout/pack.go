package ocilayout

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/canonical"
)

// The media types of a bundle (spec 005, OCI artifact).
const (
	BundleType = "application/vnd.gatewright.bundle.v1"
	ConfigType = "application/vnd.gatewright.bundle.config.v1+json"
	LayerType  = "application/vnd.gatewright.bundle.content.v1.tar+gzip"

	ManifestType = "application/vnd.oci.image.manifest.v1+json"
	indexType    = "application/vnd.oci.image.index.v1+json"
)

// refName is the annotation of an entry of index.json that takes the place of
// a tag.
const refName = "org.opencontainers.image.ref.name"

// Packed is a bundle as an artifact: its manifest, which its digest names, and
// the two blobs that it refers to.
type Packed struct{ Manifest, Config, Layer []byte }

// Digest returns the digest of the bundle.
func (p *Packed) Digest() string { return digest(p.Manifest) }

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

// Pack returns a bundle as an artifact. files are the contents of the bundle by
// their path. The bytes depend on nothing but the arguments and, for the
// compression, on the release of Go that built this program.
func Pack(m *bundle.Manifest, files map[string][]byte) (*Packed, error) {
	layer, err := archive(files)
	if err != nil {
		return nil, err
	}
	p := &Packed{Config: m.Encode(), Layer: layer}
	annotations := map[string]any{
		"org.gatewright.environment":        m.Environment,
		"org.gatewright.gateway":            m.Gateway,
		"org.opencontainers.image.revision": m.Revision,
	}
	if m.Bundle != "" {
		annotations["org.gatewright.bundle"] = m.Bundle
	}
	p.Manifest = []byte(canonical.JSON(map[string]any{
		"schemaVersion": 2,
		"mediaType":     ManifestType,
		"artifactType":  BundleType,
		"config":        describe(ConfigType, p.Config),
		"layers":        []any{describe(LayerType, p.Layer)},
		"annotations":   annotations,
	}))
	return p, nil
}

func describe(mediaType string, data []byte) map[string]any {
	return map[string]any{"mediaType": mediaType, "digest": digest(data), "size": len(data)}
}

// archive returns the files as tar+gzip, sorted by path.
func archive(files map[string][]byte) ([]byte, error) {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	for _, path := range slices.Sorted(maps.Keys(files)) {
		h := &tar.Header{Typeflag: tar.TypeReg, Name: path, Mode: 0o644, Size: int64(len(files[path])), Format: tar.FormatPAX}
		if err := w.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := w.Write(files[path]); err != nil {
			return nil, err
		}
	}
	err := errors.Join(w.Close(), z.Close())
	return out.Bytes(), err
}

// Write hands the files of a layout with this bundle to a function, index.json
// as the last one: without it, a layout holds nothing. ref is the name of the
// bundle in the layout.
func (p *Packed) Write(ref string, write func(path string, data []byte) error) error {
	entry := describe(ManifestType, p.Manifest)
	entry["artifactType"] = BundleType
	entry["annotations"] = map[string]any{refName: ref}
	index := map[string]any{"schemaVersion": 2, "mediaType": indexType, "manifests": []any{entry}}
	blob := func(data []byte) string { return "blobs/sha256/" + digest(data)[len("sha256:"):] }
	for _, f := range []struct {
		path string
		data []byte
	}{
		{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		{blob(p.Layer), p.Layer},
		{blob(p.Config), p.Config},
		{blob(p.Manifest), p.Manifest},
		{"index.json", []byte(canonical.JSON(index))},
	} {
		if err := write(f.path, f.data); err != nil {
			return err
		}
	}
	return nil
}

// The errors of Unpack.
var (
	ErrLimit   = errors.New("the layer holds more than allowed")
	ErrArchive = errors.New("the layer is no archive of a bundle")
)

// headers is the most that the archive may need for a file besides its content:
// two headers, a path of 4096 bytes in a PAX record and what fills up blocks.
const headers = 8 << 10

// around returns the most that the archive may need besides the contents. It
// ends with two empty blocks.
func around(maxFiles int) int64 { return int64(maxFiles)*headers + 1024 }

// MaxLayer returns the size of the longest layer that Unpack accepts with these
// limits. A caller reads no more than this.
func MaxLayer(maxBytes int64, maxFiles int) int64 { return maxBytes + around(maxFiles) }

// Unpack returns the files of a layer by their path. It accepts only regular
// files, each once, and stops as soon as the contents have more than maxBytes
// together or the files are more than maxFiles. It writes nothing and does not
// check the paths: bundle.Check does. An error of the reader comes back as it
// is, and nothing is read behind MaxLayer.
func Unpack(layer io.Reader, maxBytes int64, maxFiles int) (map[string][]byte, error) {
	packed := &limited{r: layer, left: MaxLayer(maxBytes, maxFiles)}
	files, err := unpack(bufio.NewReader(packed), maxBytes, maxFiles)
	if packed.err != nil {
		return nil, packed.err
	}
	return files, err
}

// limited reads no more than left bytes, and keeps why it stopped before the
// end of its reader: the packages for archives have errors of their own then.
type limited struct {
	r    io.Reader
	left int64
	err  error
}

func (l *limited) Read(p []byte) (int, error) {
	if l.err != nil {
		return 0, l.err
	}
	// One byte more than allowed tells a layer that is too long.
	n, err := l.r.Read(p[:min(int64(len(p)), l.left+1)])
	if l.left -= int64(n); l.left < 0 {
		err = ErrLimit
	}
	if err != nil && err != io.EOF {
		l.err = err
	}
	return n, err
}

// unpack needs a reader of single bytes: only from one does gzip take no more
// than it needs.
func unpack(in *bufio.Reader, maxBytes int64, maxFiles int) (map[string][]byte, error) {
	z, err := gzip.NewReader(in)
	if err != nil {
		return nil, ErrArchive
	}
	z.Multistream(false)
	// The headers have a limit of their own, because a small layer could hold
	// an endless row of them. Each file adds the size of its content.
	all := &io.LimitedReader{R: z, N: around(maxFiles) + 1}
	fail := func() (map[string][]byte, error) {
		if all.N <= 0 {
			return nil, ErrLimit
		}
		return nil, ErrArchive
	}
	files := map[string][]byte{}
	r := tar.NewReader(all)
	for left := maxBytes; ; {
		h, err := r.Next()
		if err == io.EOF && all.N > 0 {
			break
		}
		if err != nil || h.Typeflag != tar.TypeReg {
			return fail()
		}
		if _, twice := files[h.Name]; twice {
			return fail()
		}
		if left -= h.Size; left < 0 || len(files) == maxFiles {
			return nil, ErrLimit
		}
		all.N += h.Size
		data := make([]byte, h.Size)
		if _, err := io.ReadFull(r, data); err != nil {
			return fail()
		}
		files[h.Name] = data
	}
	// Nothing may follow, and the checksum of gzip stands at the end.
	if n, err := io.Copy(io.Discard, all); n > 0 || err != nil {
		return nil, ErrArchive
	}
	if _, err := in.ReadByte(); err != io.EOF {
		return nil, ErrArchive
	}
	return files, nil
}
