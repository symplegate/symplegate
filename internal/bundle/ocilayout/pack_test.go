package ocilayout

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/andreaseri/gatewright/internal/bundle"
)

// small is a manifest that says little. Pack does not check it.
func small(name string) *bundle.Manifest {
	return &bundle.Manifest{FormatVersion: 1, Gateway: "main", Bundle: name, Environment: "prod", Revision: "3f2c1ab9e0d4"}
}

func packed(t *testing.T, name string) *Packed {
	t.Helper()
	p, err := Pack(small(name), map[string][]byte{"b": []byte("2"), "a": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// save writes the blobs of a bundle into a layout and returns the entry that
// names it.
func save(t *testing.T, dir string, p *Packed) string {
	t.Helper()
	for _, data := range [][]byte{p.Layer, p.Config, p.Manifest} {
		put(t, dir, string(data))
	}
	return entry(p.Digest(), len(p.Manifest), "prod")
}

func entry(digest string, size int, tag string) string {
	return fmt.Sprintf(`{"mediaType":%q,"digest":%q,"size":%d,"annotations":{"org.opencontainers.image.ref.name":%q}}`, ManifestType, digest, size, tag)
}

func newLayout(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "oci-layout"), `{"imageLayoutVersion":"1.0.0"}`)
	return dir
}

func TestWrite(t *testing.T) {
	p := packed(t, "billing")
	var order []string
	files := map[string]string{}
	keep := func(path string, data []byte) error {
		order, files[path] = append(order, path), string(data)
		return nil
	}
	if err := p.Write("prod", keep); err != nil {
		t.Fatal(err)
	}
	blob := func(data []byte) string { return "blobs/sha256/" + digest(data)[7:] }
	if want := []string{"oci-layout", blob(p.Layer), blob(p.Config), blob(p.Manifest), "index.json"}; !slices.Equal(order, want) {
		t.Errorf("got the files %q, want %q", order, want)
	}
	want := fmt.Sprintf(`{"annotations":{"org.gatewright.bundle":"billing","org.gatewright.environment":"prod","org.gatewright.gateway":"main","org.opencontainers.image.revision":"3f2c1ab9e0d4"},"artifactType":"application/vnd.gatewright.bundle.v1","config":{"digest":%q,"mediaType":"application/vnd.gatewright.bundle.config.v1+json","size":%d},"layers":[{"digest":%q,"mediaType":"application/vnd.gatewright.bundle.content.v1.tar+gzip","size":%d}],"mediaType":"application/vnd.oci.image.manifest.v1+json","schemaVersion":2}`,
		digest(p.Config), len(p.Config), digest(p.Layer), len(p.Layer))
	if string(p.Manifest) != want {
		t.Errorf("got the manifest\n%s\nwant\n%s", p.Manifest, want)
	}
	want = fmt.Sprintf(`{"manifests":[{"annotations":{"org.opencontainers.image.ref.name":"prod"},"artifactType":"application/vnd.gatewright.bundle.v1","digest":%q,"mediaType":"application/vnd.oci.image.manifest.v1+json","size":%d}],"mediaType":"application/vnd.oci.image.index.v1+json","schemaVersion":2}`,
		p.Digest(), len(p.Manifest))
	if files["index.json"] != want {
		t.Errorf("got index.json\n%s\nwant\n%s", files["index.json"], want)
	}
	if strings.Contains(string(packed(t, "").Manifest), "org.gatewright.bundle\"") {
		t.Error("a gateway without bundles has the annotation of one")
	}

	// The first error ends it.
	full, calls := errors.New("no space"), 0
	if err := p.Write("prod", func(string, []byte) error { calls++; return full }); err != full || calls != 1 {
		t.Errorf("got %v after %d files", err, calls)
	}
}

func TestBundle(t *testing.T) {
	billing, sales := packed(t, "billing"), packed(t, "sales")
	// other returns the entry of a manifest that is that of billing with
	// another text.
	other := func(t *testing.T, dir string, old, text string) string {
		if !strings.Contains(string(billing.Manifest), old) {
			t.Fatalf("the manifest does not hold %q", old)
		}
		data := strings.Replace(string(billing.Manifest), old, text, 1)
		return entry(put(t, dir, data), len(data), "prod")
	}
	signature := func(t *testing.T, dir string) string {
		data := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","artifactType":"application/vnd.dev.sigstore.bundle.v0.3+json","layers":[]}`
		return entry(put(t, dir, data), len(data), "sha256-1.sig")
	}
	zeros := "sha256:" + strings.Repeat("0", 64)
	size := func(data []byte) string { return fmt.Sprintf(`"size":%d`, len(data)) }
	for _, c := range []struct {
		name string
		tag  string
		// entries are those of index.json.
		entries func(t *testing.T, dir string) []string
		want    error
	}{
		{"the only one", "", func(t *testing.T, dir string) []string { return []string{save(t, dir, billing)} }, nil},
		{"by its name", "prod", func(t *testing.T, dir string) []string { return []string{save(t, dir, billing)} }, nil},
		{"with artifactType in the index", "prod", func(t *testing.T, dir string) []string {
			return []string{strings.Replace(save(t, dir, billing), "{", `{"artifactType":"text/plain",`, 1)}
		}, nil},
		{"without a name", "", func(t *testing.T, dir string) []string {
			return []string{strings.Replace(save(t, dir, billing), "ref.name", "x", 1)}
		}, nil},
		{"without the name that is wanted", "prod", func(t *testing.T, dir string) []string {
			return []string{strings.Replace(save(t, dir, billing), "ref.name", "x", 1)}
		}, ErrNoBundle},
		{"another name", "test", func(t *testing.T, dir string) []string { return []string{save(t, dir, billing)} }, ErrNoBundle},
		{"behind its signature", "", func(t *testing.T, dir string) []string {
			return []string{signature(t, dir), save(t, dir, billing)}
		}, nil},
		{"two names", "", func(t *testing.T, dir string) []string {
			e := save(t, dir, billing)
			return []string{e, strings.Replace(e, `"prod"`, `"other"`, 1)}
		}, nil},
		{"one of two", "test", func(t *testing.T, dir string) []string {
			return []string{save(t, dir, sales), strings.Replace(save(t, dir, billing), `"prod"`, `"test"`, 1)}
		}, nil},
		{"two bundles", "", func(t *testing.T, dir string) []string {
			return []string{save(t, dir, sales), save(t, dir, billing)}
		}, ErrSeveral},
		{"two bundles of a name", "prod", func(t *testing.T, dir string) []string {
			return []string{save(t, dir, sales), save(t, dir, billing)}
		}, ErrSeveral},
		{"nothing", "", func(*testing.T, string) []string { return nil }, ErrNoBundle},
		{"only a signature", "", func(t *testing.T, dir string) []string { return []string{signature(t, dir)} }, ErrNoBundle},
		{"only an index", "", func(t *testing.T, dir string) []string {
			return []string{strings.Replace(save(t, dir, billing), ManifestType, indexType, 1)}
		}, ErrNoBundle},
		{"another algorithm", "", func(t *testing.T, dir string) []string {
			return []string{entry("sha512:"+strings.Repeat("0", 128), 1, "prod")}
		}, ErrInvalidBundle},
		{"a manifest that is missing", "", func(t *testing.T, dir string) []string { return []string{entry(zeros, 1, "prod")} }, ErrMissing},
		{"a manifest with another size", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{entry(billing.Digest(), len(billing.Manifest)+1, "prod")}
		}, ErrInvalidBundle},
		{"a manifest that is no JSON", "", func(t *testing.T, dir string) []string { return []string{entry(put(t, dir, "{"), 1, "prod")} }, ErrInvalidBundle},
		{"a manifest that is too long", "", func(t *testing.T, dir string) []string {
			long := string(billing.Manifest) + strings.Repeat(" ", maxManifest)
			return []string{entry(put(t, dir, long), len(long), "prod")}
		}, ErrInvalidBundle},
		{"a manifest that is too long for a bundle", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			long := string(billing.Manifest) + strings.Repeat(" ", maxOwn+1-len(billing.Manifest))
			return []string{entry(put(t, dir, long), len(long), "prod")}
		}, ErrNoBundle},
		{"a changed manifest", "", func(t *testing.T, dir string) []string {
			e := save(t, dir, billing)
			write(t, filepath.Join(dir, "blobs", "sha256", billing.Digest()[7:]), string(sales.Manifest))
			return []string{e}
		}, ErrDigest},
		{"a changed layer", "", func(t *testing.T, dir string) []string {
			e := save(t, dir, billing)
			write(t, filepath.Join(dir, "blobs", "sha256", digest(billing.Layer)[7:]), "x")
			return []string{e}
		}, ErrDigest},
		{"a config that is missing", "", func(t *testing.T, dir string) []string {
			e := save(t, dir, billing)
			if err := os.Remove(filepath.Join(dir, "blobs", "sha256", digest(billing.Config)[7:])); err != nil {
				t.Fatal(err)
			}
			return []string{e}
		}, ErrMissing},
		{"another type of the config", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, ConfigType, "application/json")}
		}, ErrInvalidBundle},
		{"another type of the layer", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, LayerType, "application/gzip")}
		}, ErrInvalidBundle},
		{"two layers", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			layer := fmt.Sprintf(`{"digest":%q,"mediaType":%q,%s}`, digest(billing.Layer), LayerType, size(billing.Layer))
			return []string{other(t, dir, `"layers":[`, `"layers":[`+layer+`,`)}
		}, ErrInvalidBundle},
		// Another program reads the first of two keys, or only the one in lower
		// case.
		{"layers twice", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, `"layers":[`, `"layers":[],"layers":[`)}
		}, ErrInvalidBundle},
		{"layers in another case", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, `"layers":[`, `"layers":[],"Layers":[`)}
		}, ErrInvalidBundle},
		{"the type of a bundle in another case", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, `"artifactType"`, `"ArtifactType"`)}
		}, ErrNoBundle},
		{"another media type in the manifest", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, ManifestType, indexType)}
		}, ErrInvalidBundle},
		{"two names, one with another size", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{entry(billing.Digest(), len(billing.Manifest), "prod"), entry(billing.Digest(), 1, "other")}
		}, ErrInvalidBundle},
		{"no layer", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, `"layers":[`, `"layers":[],"x":[`)}
		}, ErrInvalidBundle},
		{"another size of the config", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, size(billing.Config), `"size":1`)}
		}, ErrInvalidBundle},
		{"another size of the layer", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, size(billing.Layer), `"size":1`)}
		}, ErrInvalidBundle},
		{"another digest form of the layer", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			return []string{other(t, dir, digest(billing.Layer), "sha256:../../oci-layout")}
		}, ErrInvalidBundle},
		{"a config that is too long", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			long := put(t, dir, strings.Repeat(" ", bundle.MaxManifest+1))
			return []string{other(t, dir, digest(billing.Config), long)}
		}, ErrLongManifest},
		{"a layer that is too long", "", func(t *testing.T, dir string) []string {
			save(t, dir, billing)
			long := put(t, dir, strings.Repeat(" ", int(MaxLayer(2, 2))+1))
			return []string{other(t, dir, digest(billing.Layer), long)}
		}, ErrLimit},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := newLayout(t)
			write(t, filepath.Join(dir, "index.json"), `{"schemaVersion":2,"manifests":[`+strings.Join(c.entries(t, dir), ",")+`]}`)
			l, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			p, err := l.Bundle(c.tag, 2, 2)
			if err != c.want || (p != nil) != (c.want == nil) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if p != nil && (p.Digest() != billing.Digest() || !bytes.Equal(p.Config, billing.Config) || !bytes.Equal(p.Layer, billing.Layer)) {
				t.Error("got another bundle")
			}
			// Resolve chooses the same one, but does not look at its blobs.
			name, err := l.Resolve(c.tag)
			switch {
			case p != nil && name != p.Digest(), err != nil && err != c.want, (name == "") != (err != nil),
				err == nil && (c.want == ErrNoBundle || c.want == ErrSeveral), err != nil && (c.want == ErrLimit || c.want == ErrLongManifest):
				t.Errorf("Resolve: got %s, %v", name, err)
			}
		})
	}
}

func TestBundleIndex(t *testing.T) {
	dir := newLayout(t)
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, "index.json")
	for _, c := range []struct{ text, want string }{
		{"", "it holds no index.json, which gwr bundle writes last"},
		{"[", ErrNoLayout.Error()},
		{strings.Repeat(" ", maxManifest+1), ErrNoLayout.Error()},
		{"{}", ErrNoBundle.Error()},
		{`{"manifests":[],"manifests":[]}`, ErrNoLayout.Error()},
	} {
		if c.text != "" {
			write(t, index, c.text)
		}
		if p, err := l.Bundle("", 1, 1); err == nil || err.Error() != c.want || p != nil {
			t.Errorf("index.json %.5q: got %v, want %s", c.text, err, c.want)
		}
	}
	if err := errors.Join(os.Remove(index), os.Mkdir(index, 0o755)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Bundle("", 1, 1); err == nil || err.Error() != "not a regular file" {
		t.Errorf("index.json is a directory: got %v", err)
	}
}

// A manifest that stands in the index many times is read once, and a blob is
// read into memory of its own size.
func TestBundleCost(t *testing.T) {
	dir := newLayout(t)
	data := `{"artifactType":"x","annotations":{"x":"` + strings.Repeat("x", maxManifest-100) + `"}}`
	e := entry(put(t, dir, data), len(data), "prod")
	write(t, filepath.Join(dir, "index.json"), `{"manifests":[`+strings.Repeat(e+",", 9999)+e+`]}`)
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	allocated := func(f func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	if n := allocated(func() { _, err = l.Bundle("", 1, 1) }); err != ErrNoBundle || n > 100<<20 {
		t.Errorf("%v after %d bytes of memory", err, n)
	}
	digest := put(t, dir, strings.Repeat("x", 32<<20))
	var blob []byte
	if n := allocated(func() { blob, err = l.read(digest, 32<<20) }); err != nil || len(blob) != 32<<20 || n > 33<<20 {
		t.Errorf("%v, %d bytes with %d bytes of memory", err, len(blob), n)
	}
	if _, err := l.read(digest, 32<<20-1); err != ErrLong {
		t.Errorf("got %v", err)
	}
}

// tarball returns an archive with any headers. Uname carries the content.
func tarball(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, h := range entries {
		content := h.Uname
		h.Uname, h.Size = "", int64(len(content))
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func zip(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestUnpack(t *testing.T) {
	file := func(name, content string) tar.Header {
		return tar.Header{Typeflag: tar.TypeReg, Name: name, Uname: content}
	}
	plain := tarball(t, file("a", "1"), file("b/c", "23"))
	good := zip(t, plain)
	damaged := slices.Clone(good)
	damaged[len(damaged)-5] ^= 1 // in the checksum
	// The header of gzip, and then blocks that hold nothing.
	empty := append(zip(t, nil)[:10], bytes.Repeat([]byte{0, 0, 0, 0xff, 0xff}, int(MaxLayer(1, 1)))...)
	global := tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "x", PAXRecords: map[string]string{"comment": "x"}}
	// record is an archive with a file, whose headers have two blocks and a PAX
	// record of a length.
	record := func(length int, content string) []byte {
		h := file("a", content)
		value := strings.Repeat("x", length-len(fmt.Sprintf("%d GWR.x=\n", length)))
		h.PAXRecords = map[string]string{"GWR.x": value}
		return tarball(t, h)
	}
	want := map[string]string{"a": "1", "b/c": "23"}
	for _, c := range []struct {
		name  string
		layer []byte
		bytes int64
		files int
		want  map[string]string
		err   error
	}{
		{"at the limits", good, 3, 2, want, nil},
		{"one byte more", good, 2, 2, nil, ErrLimit},
		{"one file more", good, 3, 1, nil, ErrLimit},
		{"no files", zip(t, tarball(t)), 0, 0, map[string]string{}, nil},
		{"an empty file", zip(t, tarball(t, file("a", ""))), 0, 1, map[string]string{"a": ""}, nil},
		{"a path outside", zip(t, tarball(t, file("../../etc/x", "1"))), 1, 1, map[string]string{"../../etc/x": "1"}, nil},
		{"a file twice", zip(t, tarball(t, file("a", "1"), file("a", "1"))), 9, 9, nil, ErrArchive},
		{"a link", zip(t, tarball(t, tar.Header{Typeflag: tar.TypeSymlink, Name: "a", Linkname: "b"})), 9, 9, nil, ErrArchive},
		{"a hard link", zip(t, tarball(t, file("b", "1"), tar.Header{Typeflag: tar.TypeLink, Name: "a", Linkname: "b"})), 9, 9, nil, ErrArchive},
		{"a directory", zip(t, tarball(t, tar.Header{Typeflag: tar.TypeDir, Name: "a/"})), 9, 9, nil, ErrArchive},
		{"a device", zip(t, tarball(t, tar.Header{Typeflag: tar.TypeChar, Name: "a"})), 9, 9, nil, ErrArchive},
		{"a global header", zip(t, tarball(t, global, file("a", "1"))), 9, 9, nil, ErrArchive},
		{"cut", good[:len(good)-9], 9, 9, nil, ErrArchive},
		{"cut in a file", zip(t, plain[:3*512+1]), 9, 9, nil, ErrArchive},
		{"another checksum", damaged, 9, 9, nil, ErrArchive},
		{"no gzip", plain, 9, 9, nil, ErrArchive},
		{"nothing", nil, 9, 9, nil, ErrArchive},
		{"text behind the archive", zip(t, append(slices.Clone(plain), 'x')), 9, 9, nil, ErrArchive},
		{"zeros behind the archive", zip(t, append(slices.Clone(plain), make([]byte, 512)...)), 9, 9, nil, ErrArchive},
		{"bytes behind gzip", append(slices.Clone(good), 0), 9, 9, nil, ErrArchive},
		{"a second member of gzip", append(slices.Clone(good), good...), 9, 9, nil, ErrArchive},
		{"an empty second member of gzip", append(slices.Clone(good), zip(t, nil)...), 9, 9, nil, ErrArchive},
		{"empty blocks up to the limit", empty[:MaxLayer(1, 1)], 1, 1, nil, ErrArchive},
		{"longer than any layer with these limits", empty[:MaxLayer(1, 1)+1], 1, 1, nil, ErrLimit},
		{"8 KiB of headers for a file", zip(t, record(7168, "")), 0, 1, map[string]string{"a": ""}, nil},
		{"more headers, with room for contents", zip(t, record(7169, "")), 1 << 20, 1, nil, ErrLimit},
		// Here the limit falls between two blocks.
		{"headers up to the limit", zip(t, record(8192, strings.Repeat("1", 511))), 1 << 20, 1, nil, ErrLimit},
	} {
		got, err := Unpack(bytes.NewReader(c.layer), c.bytes, c.files)
		if err != c.err || !maps.EqualFunc(got, c.want, func(a []byte, b string) bool { return string(a) == b }) {
			t.Errorf("%s: got %q, %v, want %q, %v", c.name, got, err, c.want, c.err)
		}
	}
}

// Neither long headers nor a long row of them make Unpack read without end.
func TestUnpackHeaders(t *testing.T) {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	for i := range 1000 {
		// Each has records of 100 KiB and no content.
		h := &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprint(i), PAXRecords: map[string]string{"GWR.x": strings.Repeat("x", 100<<10)}}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	if files, err := Unpack(&out, 1<<20, 1000); err != ErrLimit || files != nil {
		t.Errorf("got %d files, %v", len(files), err)
	}
}

// What Pack writes can be read with the same limits, also if nothing in it can
// be compressed.
func TestUnpackPacked(t *testing.T) {
	random := make([]byte, 1<<20)
	source := rand.NewChaCha8([32]byte{})
	if _, err := source.Read(random); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"envoy/cds.yaml": random, "files/a/@0123456789ab/" + strings.Repeat("ü", 2000) + ".yaml": {}}
	p, err := Pack(small(""), files)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(p.Layer)) <= 1<<20 || int64(len(p.Layer)) > MaxLayer(1<<20, 2) {
		t.Errorf("the layer has %d bytes", len(p.Layer))
	}
	// A reader that fails is no fault of the archive.
	broken := errors.New("broken")
	if _, err := Unpack(io.MultiReader(bytes.NewReader(p.Layer[:len(p.Layer)/2]), iotest.ErrReader(broken)), 1<<20, 2); err != broken {
		t.Errorf("got %v", err)
	}
	got, err := Unpack(bytes.NewReader(p.Layer), 1<<20, 2)
	if err != nil || !maps.EqualFunc(got, files, bytes.Equal) {
		t.Errorf("got %d files, %v", len(got), err)
	}
}
