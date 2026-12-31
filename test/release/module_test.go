//go:build unix

package release_test

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/andreaseri/gatewright/catalog"
)

// registry stands in front of the registry of scripts/release-test.sh.
type registry struct {
	// host is its name as oras takes it. oras speaks HTTP only to localhost.
	host string
	// writes counts the requests that can change something.
	writes atomic.Int32
	// closed refuses every request.
	closed atomic.Bool
	// denials is the number of manifests that it still denies.
	denials atomic.Int32
}

func newRegistry(t *testing.T) *registry {
	t.Helper()
	target, err := url.Parse(os.Getenv("GWR_RELEASE_REGISTRY"))
	if err != nil {
		t.Fatal(err)
	}
	r := &registry{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if r.closed.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if q.Method != http.MethodGet && q.Method != http.MethodHead {
			r.writes.Add(1)
		}
		if q.Method == http.MethodPut && strings.Contains(q.URL.Path, "/manifests/") && r.denials.Add(-1) >= 0 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"errors":[{"code":"DENIED","message":"requested access to the resource is denied"}]}`)
			return
		}
		proxy.ServeHTTP(w, q)
	}))
	t.Cleanup(s.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(s.URL, "http://"), ":")
	r.host = "localhost:" + port
	return r
}

// repository is the name of an artifact in the registry, without its tag.
func (r *registry) repository(path string) string {
	_, prefix, _ := strings.Cut(catalog.ImagePrefix, "/")
	return r.host + "/" + prefix + "/" + path
}

// release runs the script for a tag and returns the image and the digest that
// it prints.
func (r *repository) release(tag, registry string) (image, digest string, err error) {
	r.Helper()
	out, err := r.output("sh", "scripts/release-artifact.sh", tag, registry)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(out, "\n")
	image, ok := strings.CutPrefix(lines[0], "image: ")
	if !ok || len(lines) != 2 {
		r.Fatalf("the script prints %q", out)
	}
	digest, ok = strings.CutPrefix(lines[1], "digest: ")
	if !ok {
		r.Fatalf("the script prints %q", out)
	}
	return image, digest, nil
}

// sections reads the custom sections of a Wasm module.
func sections(t *testing.T, module string) map[string]string {
	t.Helper()
	found := map[string]string{}
	take := func(from *string) string { // a length and as many bytes
		n, size := binary.Uvarint([]byte(*from))
		if size <= 0 || n > uint64(len(*from)-size) {
			t.Fatal("this is no Wasm module")
		}
		taken := (*from)[size:][:n]
		*from = (*from)[size:][n:]
		return taken
	}
	for rest := module[len("\x00asm\x01\x00\x00\x00"):]; rest != ""; {
		id := rest[0]
		rest = rest[1:]
		if content := take(&rest); id == 0 {
			name := take(&content)
			found[name] = content
		}
	}
	return found
}

// TestModule publishes the module of a policy (criteria 1 and 2).
func TestModule(t *testing.T) {
	oras := os.Getenv("ORAS")
	r, reg := clone(t), newRegistry(t)
	const policy, tag = "gwr-client-contract", "wasm/gwr-client-contract/v1.0.0"
	repository := reg.repository("policies/" + policy)
	r.git("tag", tag)
	image, pinned, err := r.release(tag, reg.host)
	if err != nil {
		t.Fatal(err)
	}
	if image != repository+":1.0.0" {
		t.Errorf("the image is %s", image)
	}
	if got := r.run(oras, "resolve", image); got != pinned {
		t.Errorf("the registry has %s under the tag, and the script prints %s", got, pinned)
	}

	layout := filepath.Join(t.TempDir(), "layout")
	r.run(oras, "cp", repository+"@"+pinned, "--to-oci-layout", layout)
	var got, want any
	manifest := r.run(oras, "manifest", "fetch", repository+"@"+pinned)
	if err := json.Unmarshal([]byte(manifest), &got); err != nil {
		t.Fatal(err)
	}
	var layer struct {
		Layers []struct {
			Digest digest.Digest
		}
	}
	if err := json.Unmarshal([]byte(manifest), &layer); err != nil || len(layer.Layers) != 1 {
		t.Fatalf("the manifest is %s", manifest)
	}
	form := strings.NewReplacer("$layer", string(layer.Layers[0].Digest), "$date", r.committed().Format(time.RFC3339), "$commit", r.git("rev-parse", "HEAD")).Replace(`{
		"schemaVersion": 2,
		"mediaType": "application/vnd.oci.image.manifest.v1+json",
		"artifactType": "application/vnd.wasm.config.v0+json",
		"config": { "mediaType": "application/vnd.wasm.config.v0+json", "digest": "sha256:ca3d163bab055381827226140568f3bef7eaac187cebd76878e0b63e9e442356", "size": 3 },
		"layers": [{ "mediaType": "application/wasm", "digest": "$layer", "annotations": { "org.opencontainers.image.title": "gwr-client-contract.wasm" } }],
		"annotations": {
			"org.opencontainers.image.created": "$date",
			"org.opencontainers.image.source": "https://github.com/andreaseri/gatewright",
			"org.opencontainers.image.version": "1.0.0",
			"org.opencontainers.image.revision": "$commit"
		}
	}`)
	if err := json.Unmarshal([]byte(form), &want); err != nil {
		t.Fatal(err)
	}
	// The size of the module changes with every version of Go.
	delete(got.(map[string]any)["layers"].([]any)[0].(map[string]any), "size")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the manifest is %s\nwant the form\n%s", manifest, form)
	}

	// The module carries its licenses.
	module := sections(t, r.read(filepath.Join(layout, "blobs/sha256", layer.Layers[0].Digest.Encoded())))
	for _, want := range [][2]string{{"LICENSE", r.read("LICENSE")}, {"NOTICE", r.read("NOTICE")},
		{"THIRD_PARTY_NOTICES", "\ngithub.com/proxy-wasm/proxy-wasm-go-sdk v"}, {"THIRD_PARTY_NOTICES", "Copyright (C) 1993 by Sun Microsystems"}} {
		if got := module[want[0]]; !strings.Contains(got, want[1]) {
			t.Errorf("the section %s of the module is %.60q, want %.60q", want[0], got, want[1])
		}
	}

	// gwr reads the module from the copy.
	gwr := filepath.Join(t.TempDir(), "gwr")
	r.run("sh", "scripts/build.sh", gwr, "./cmd/gwr")
	const example = "testdata/render/example/repo/platform/policy-definitions/gwr-client-contract/1.3.0.yaml"
	r.write(example, strings.Replace(r.read(example), "sha256:4b1e0000000000000000000000000000000000000000000000000000000000aa", pinned, 1))
	render := func(modules string) (string, error) {
		return r.try(gwr, "render", "--platform", "testdata/render/example/repo/platform", "--source", "testdata/render/example/repo/groups",
			"--gateway", "main", "--env", "prod", "--now", "2027-06-01", "-o", t.TempDir(), "--validation-dir", t.TempDir(), "--wasm-dir", modules)
	}
	if out, err := render(layout); err != nil {
		t.Errorf("gwr render --wasm-dir: %v\n%s", err, out)
	}

	t.Run("again", func(t *testing.T) {
		if err := os.Symlink(oras, filepath.Join(r.dir, "oras.link")); err != nil {
			t.Fatal(err)
		}
		relative := *r
		relative.env = []string{"ORAS=./oras.link"}
		before := reg.writes.Load()
		_, again, err := relative.release(tag, reg.host)
		if err != nil || again != pinned {
			t.Errorf("the second run gives %s, %v, and the first %s", again, err, pinned)
		}
		if n := reg.writes.Load() - before; n > 0 {
			t.Errorf("the second run changes the registry with %d requests", n)
		}
	})
	t.Run("another digest under the tag", func(t *testing.T) {
		r.git("tag", "wasm/gwr-client-contract/v1.0.1")
		r.run(oras, "tag", image, "1.0.1")
		before := reg.writes.Load()
		if _, d, err := r.release("wasm/gwr-client-contract/v1.0.1", reg.host); err == nil || !strings.Contains(err.Error(), "exists with the digest "+pinned) {
			t.Errorf("the script gives %s, %v", d, err)
		}
		if n := reg.writes.Load() - before; n > 0 {
			t.Errorf("it changes the registry with %d requests", n)
		}
	})
	t.Run("a registry that does not say", func(t *testing.T) {
		r.git("tag", "wasm/gwr-client-contract/v1.0.2")
		reg.closed.Store(true)
		defer reg.closed.Store(false)
		if _, d, err := r.release("wasm/gwr-client-contract/v1.0.2", reg.host); err == nil || !strings.Contains(err.Error(), "does not say") {
			t.Errorf("the script gives %s, %v", d, err)
		}
	})

	// The script does not wait here before it pushes again.
	hasty := *r
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hasty.env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	t.Run("a manifest that is denied at first", func(t *testing.T) {
		r.git("tag", "wasm/gwr-client-contract/v1.0.3")
		reg.denials.Store(1)
		defer reg.denials.Store(0)
		image, d, err := hasty.release("wasm/gwr-client-contract/v1.0.3", reg.host)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.run(oras, "resolve", image); got != d {
			t.Errorf("the registry has %s under the tag, and the script prints %s", got, d)
		}
	})
	t.Run("a push that is denied for good", func(t *testing.T) {
		r.git("tag", "wasm/gwr-client-contract/v1.0.4")
		reg.denials.Store(math.MaxInt32)
		defer reg.denials.Store(0)
		if _, d, err := hasty.release("wasm/gwr-client-contract/v1.0.4", reg.host); err == nil || strings.Count(err.Error(), "denied: requested") != 4 {
			t.Errorf("the script gives %s, %v", d, err)
		}
	})
}
