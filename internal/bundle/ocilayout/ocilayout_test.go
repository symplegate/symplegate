package ocilayout

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// put writes a blob into the layout and returns its digest.
func put(t *testing.T, dir, content string) string {
	t.Helper()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	write(t, filepath.Join(dir, "blobs", "sha256", hash), content)
	return "sha256:" + hash
}

func write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func manifest(layers ...string) string {
	return `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","layers":[` + strings.Join(layers, ",") + `]}`
}

func layer(mediaType, digest string) string {
	return fmt.Sprintf(`{"mediaType":%q,"digest":%q,"size":4}`, mediaType, digest)
}

func TestModule(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "oci-layout"), `{"imageLayoutVersion":"1.0.0"}`)
	module := put(t, dir, "wasm")
	good := put(t, dir, manifest(layer(wasmLayer, module)))
	absent := "sha256:" + strings.Repeat("0", 64)
	changed := put(t, dir, "before")
	write(t, filepath.Join(dir, "blobs", "sha256", changed[7:]), "after")
	long := put(t, dir, manifest(layer(wasmLayer, module))+strings.Repeat(" ", maxManifest))
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := l.Module(good); err != nil || path != filepath.Join(dir, "blobs", "sha256", module[7:]) {
		t.Errorf("got %q, %v", path, err)
	}
	for _, c := range []struct {
		name, digest string
		want         error
	}{
		{"no artifact", absent, ErrMissing},
		{"no layer", put(t, dir, manifest(layer(wasmLayer, absent))), ErrMissing},
		{"another artifact", changed, ErrDigest},
		{"another layer", put(t, dir, manifest(layer(wasmLayer, changed))), ErrDigest},
		{"a manifest that is too long", long, ErrDigest},
		{"the module itself", module, ErrNoModule},
		{"an index", put(t, dir, `{"schemaVersion":2,"manifests":[]}`), ErrNoModule},
		{"two layers", put(t, dir, manifest(layer(wasmLayer, module), layer(wasmLayer, module))), ErrNoModule},
		{"another media type", put(t, dir, manifest(layer("application/vnd.oci.image.layer.v1.tar+gzip", module))), ErrNoModule},
		{"a path as digest", put(t, dir, manifest(layer(wasmLayer, "sha256:../../oci-layout"))), ErrNoModule},
		{"another algorithm", "sha512:" + strings.Repeat("0", 128), ErrNoModule},
	} {
		if path, err := l.Module(c.digest); err != c.want || path != "" {
			t.Errorf("%s: got %q, %v, want %v", c.name, path, err, c.want)
		}
	}
}

func TestModuleNoFile(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "oci-layout"), `{"imageLayoutVersion":"1.0.0"}`)
	hash := strings.Repeat("1", 64)
	write(t, filepath.Join(dir, "blobs", "sha256", hash, "x"), "")
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{"sha256:" + hash, put(t, dir, manifest(layer(wasmLayer, "sha256:"+hash)))} {
		if path, err := l.Module(digest); err == nil || err.Error() != "not a regular file" || path != "" {
			t.Errorf("got %q, %v", path, err)
		}
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), "")
	write(t, filepath.Join(dir, "directory", "oci-layout", "x"), "")
	for name, want := range map[string]string{
		".": ErrNoLayout.Error(), "directory": ErrNoLayout.Error(), "nowhere": "no such file or directory",
	} {
		if _, err := Open(filepath.Join(dir, name)); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", name, err, want)
		}
	}
	if _, err := Open(filepath.Join(dir, "file")); err == nil || err == ErrNoLayout {
		t.Errorf("a file: got %v", err)
	}
}
