//go:build unix

package pod_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/canonical"
)

// large is a directory with two bundles as large as the limits of the agent
// allow, each in a layout, and with a file that names the one that counts.
var large = os.Getenv("GWR_LARGE")

// The route files of a large bundle, and their size together. The limits of the
// agent are 10,000 files and 64 MiB.
const count, all = 9_990, 62 << 20

// TestLargeBundles makes what TestMemory needs.
func TestLargeBundles(t *testing.T) {
	if large == "" || tools != "" {
		t.Skip("scripts/pod.sh runs it")
	}
	layout := filepath.Join(large, "layout")
	if err := os.MkdirAll(filepath.Join(layout, "blobs/sha256"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(layout, path), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blob := func(data []byte) string {
		write("blobs/sha256/"+bundle.Digest(data), data)
		return "sha256:" + bundle.Digest(data)
	}
	write("oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`))
	for i, name := range []string{"one", "two"} {
		r := rand.New(rand.NewPCG(uint64(i), 0))
		noise := func(n int) []byte {
			out := make([]byte, n)
			for i := range out {
				out[i] = "abcdefghijklmnopqrstuvwxyz 0123456789"[r.IntN(37)]
			}
			return out
		}
		files := map[string][]byte{}
		add := func(path string, resources ...any) {
			data, err := canonical.YAML(map[string]any{"resources": append([]any{}, resources...)})
			if err != nil {
				t.Fatal(err)
			}
			files["envoy/"+path] = data
		}
		add("lds.yaml")
		add("cds.yaml")
		for k := range count {
			name := fmt.Sprintf("group-%05d", k)
			add("rds/"+name+".yaml", map[string]any{"@type": "type.googleapis.com/envoy.config.route.v3.RouteConfiguration", "name": name, "noise": string(noise(all / count))})
		}
		m := &bundle.Manifest{
			FormatVersion: 1, Gateway: "main", Environment: "prod", ReferenceTime: "2027-06-01T00:00:00Z", Revision: strings.Repeat(fmt.Sprint(i), 40),
			Generator: bundle.Generator{Name: "gwr"}, Agent: bundle.Agent{MinVersion: "0.1.0"}, Envoy: bundle.Envoy{Version: "1.40.2"},
		}
		// Both bundles have the same modules: the volume with the files for Envoy
		// has 128 MiB, and does not hold two times 40 MiB more.
		for k, a := range []string{"a", "b"} {
			module := append([]byte("\x00asm\x01\x00\x00\x00"), bytes.Repeat([]byte{byte(k)}, 20<<20)...)
			manifest := fmt.Appendf(nil, `{"schemaVersion":2,"layers":[{"mediaType":"application/wasm","digest":%q,"size":%d}]}`, blob(module), len(module))
			d := blob(manifest)
			m.Artifacts = append(m.Artifacts, bundle.Artifact{Type: "wasm", Name: a, Image: "registry.internal/" + a + ":1", Digest: d, Path: bundle.ModulePath(a, d)})
		}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			m.Files = append(m.Files, bundle.File{Path: path, Type: bundle.TypeOf(path), SHA256: bundle.Digest(files[path])})
		}
		b, err := ocilayout.Pack(m, files)
		if err != nil {
			t.Fatal(err)
		}
		blob(b.Config)
		blob(b.Layer)
		write("index-"+name+".json", fmt.Appendf(nil, `{"schemaVersion":2,"manifests":[{"mediaType":%q,"digest":%q,"size":%d,"annotations":{"org.opencontainers.image.ref.name":"prod"}}]}`,
			ocilayout.ManifestType, blob(b.Manifest), len(b.Manifest)))
	}
}

// TestMemory lets an agent with the memory of spec 011 apply both bundles, one in
// the place of the other. The agent runs alone in its container. This test runs in
// another one, with Envoy, and shares its network and its volumes.
func TestMemory(t *testing.T) {
	if large == "" || tools == "" {
		t.Skip("scripts/pod.sh runs it")
	}
	p := &pod{T: t}
	for _, name := range []string{"one", "two", "one"} {
		index := must(os.ReadFile(filepath.Join(large, "layout/index-"+name+".json")))
		var want struct{ Manifests []struct{ Digest string } }
		p.must(json.Unmarshal(index, &want))
		// Envoy would confirm no route file without a listener, so it is away while
		// the agent writes them.
		if p.envoy != nil {
			p.ends(p.envoy, os.Kill)
		}
		last := filepath.Join("/etc/envoy/generated/rds", fmt.Sprintf("group-%05d.yaml", count-1))
		before, _ := os.ReadFile(last)
		p.must(os.WriteFile(filepath.Join(large, "layout/.index"), index, 0o644))
		p.must(os.Rename(filepath.Join(large, "layout/.index"), filepath.Join(large, "layout/index.json")))
		begin := time.Now()
		p.eventually("the agent has written bundle "+name, 5*time.Minute, func() bool {
			// It reads the secrets as well. They stay the same, so this takes no memory.
			p.ask(http.MethodPost, ":8081/sync")
			now, err := os.ReadFile(last)
			return err == nil && !bytes.Equal(now, before)
		})
		p.eventually("the agent is ready", time.Minute, p.says(":8081/ready", 200))
		p.startEnvoy()
		p.eventually("Envoy has confirmed bundle "+name, 5*time.Minute, func() bool {
			got, ok := p.applied()
			return got == want.Manifests[0].Digest && ok
		})
		t.Logf("bundle %s after %s", name, time.Since(begin).Round(time.Second))
	}
}
