//go:build unix

package source

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/symplegate/symplegate/internal/agent/config"
	"github.com/symplegate/symplegate/internal/agent/state"
	"github.com/symplegate/symplegate/internal/agent/status"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
	"github.com/symplegate/symplegate/internal/bundle/sign/signtest"
	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

const (
	repository = "gateway/bundles/main"
	modules    = "gateway/policies/geoip"
	// secret stands in every password, and in no output.
	secret = "S3cret-Marker"
)

// pod is an agent with a registry and a layout that hold the same.
type pod struct {
	t        *testing.T
	config   map[string]any
	version  string
	registry *registrytest.Registry
	// fault answers in place of the registry if it returns true.
	fault  func(w http.ResponseWriter, q *http.Request) bool
	net    *registrytest.Net
	layout string
	index  []string
	state  string
	log    bytes.Buffer

	loader  *Loader
	metrics *status.Metrics
}

func newPod(t *testing.T) *pod {
	t.Helper()
	p := &pod{t: t, version: "0.3.0", registry: registrytest.New(), layout: t.TempDir(), state: t.TempDir()}
	p.net = registrytest.NewNet(t)
	for _, host := range []string{"registry.test", "other.test"} {
		p.serve(host, p.net.Trusted)
	}
	p.config = map[string]any{
		"gateway": "main", "environment": "prod", "envoy": map[string]any{"version": "1.40.2"},
		"bundle":      map[string]any{"repository": "registry.test/" + repository},
		"registry":    map[string]any{"allowedSources": []any{"registry.test/gateway"}},
		"secretStore": map[string]any{"type": "env"},
	}
	p.write("oci-layout", `{"imageLayoutVersion":"1.0.0"}`)
	return p
}

// serve lets the registry answer at a host.
func (p *pod) serve(host string, cert *tls.Certificate) {
	p.net.Serve(host+":443", cert, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if p.fault == nil || !p.fault(w, q) {
			p.registry.ServeHTTP(w, q)
		}
	}))
}

func (p *pod) write(name, content string) {
	p.t.Helper()
	name = filepath.Join(p.layout, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// start makes the loader, for the layout or for the registry.
func (p *pod) start(local bool) {
	p.t.Helper()
	if local {
		p.config["bundle"] = map[string]any{"layout": p.layout}
	}
	text, err := json.Marshal(p.config)
	if err != nil {
		p.t.Fatal(err)
	}
	c, err := config.Read(string(text))
	if err != nil {
		p.t.Fatal(err)
	}
	p.metrics = status.NewMetrics("x", "1", "x")
	p.loader = NewLoader(c, p.version, state.NewBlobs(p.state), status.NewReporter(&p.log, time.Now, p.metrics))
}

// blob puts a blob into both, and returns its digest.
func (p *pod) blob(name string, data []byte) string {
	p.registry.PutBlob(name, data)
	digest := registry.Digest(data)
	p.write("blobs/sha256/"+digest[7:], string(data))
	return digest
}

// manifest puts a manifest into both, with a tag unless it is "".
func (p *pod) manifest(name, tag string, data []byte) string {
	p.registry.Put(name, tag, ocilayout.ManifestType, data)
	digest := p.blob(name, data)
	p.index = append(p.index, fmt.Sprintf(`{"mediaType":%q,"digest":%q,"size":%d,"annotations":{"org.opencontainers.image.ref.name":%q}}`, ocilayout.ManifestType, digest, len(data), tag))
	p.write("index.json", `{"manifests":[`+strings.Join(p.index, ",")+`]}`)
	return digest
}

// module puts a module into both and returns its entry.
func (p *pod) module(content, mediaType string) bundle.Artifact {
	layer := p.blob(modules, []byte(content))
	digest := p.manifest(modules, "", fmt.Appendf(nil, `{"schemaVersion":2,"layers":[{"mediaType":%q,"digest":%q,"size":%d}]}`, mediaType, layer, len(content)))
	return bundle.Artifact{Type: "wasm", Name: "geoip", Image: "registry.test/" + modules + ":1.0.0", Digest: digest, Path: bundle.ModulePath("geoip", digest)}
}

const empty = "\"resources\": []\n"

// contents returns the files of a small bundle and its manifest.
func contents(change func(m *bundle.Manifest, files map[string][]byte)) (*bundle.Manifest, map[string][]byte) {
	files := map[string][]byte{"envoy/cds.yaml": []byte(empty), "envoy/lds.yaml": []byte(empty)}
	m := &bundle.Manifest{
		FormatVersion: 1, Gateway: "main", Environment: "prod", Revision: "3f2c1ab9e0d4", ReferenceTime: "2027-06-01T00:00:00Z",
		Generator: bundle.Generator{Name: "spg"}, Agent: bundle.Agent{MinVersion: "0.1.0"}, Envoy: bundle.Envoy{Version: "1.40.0"},
	}
	for _, path := range []string{"envoy/cds.yaml", "envoy/lds.yaml"} {
		m.Files = append(m.Files, bundle.File{Path: path, Type: bundle.TypeOf(path), SHA256: bundle.Digest(files[path])})
	}
	if change != nil {
		change(m, files)
	}
	return m, files
}

// push puts a bundle into both, under the tag prod, and returns its digest.
func (p *pod) push(change func(m *bundle.Manifest, files map[string][]byte)) string {
	p.t.Helper()
	b, err := ocilayout.Pack(contents(change))
	if err != nil {
		p.t.Fatal(err)
	}
	return p.packed(b)
}

func (p *pod) packed(b *ocilayout.Packed) string {
	p.index = slices.DeleteFunc(p.index, func(e string) bool { return strings.Contains(e, `"prod"`) })
	p.blob(repository, b.Config)
	p.blob(repository, b.Layer)
	return p.manifest(repository, "prod", b.Manifest)
}

// sign attaches a signature to an artifact and returns the digests of its
// manifest and of the Sigstore bundle.
func (p *pod) sign(key signtest.Key, digest string) []string {
	p.t.Helper()
	s := key.Sign(p.t, digest)
	return []string{p.manifest(repository, "", []byte(signtest.Manifest(digest, s, "2027-06-01T00:00:00Z"))), p.blob(repository, []byte(s))}
}

// trust makes the agent ask for a signature.
func (p *pod) trust(mode string, keys ...signtest.Key) {
	var signers, names []any
	for i, k := range keys {
		name := fmt.Sprintf("pipeline-%d", i)
		signers = append(signers, map[string]any{"name": name, "publicKey": k.Public(p.t)})
		names = append(names, name)
	}
	p.config["trust"] = map[string]any{"signers": signers, "verify": map[string]any{"bundle": map[string]any{"mode": mode, "signers": names}}}
}

// load resolves the tag and loads the bundle.
func (p *pod) load(applied ...string) (*Bundle, *Refusal) {
	p.t.Helper()
	digest, r := p.loader.Resolve(p.t.Context())
	if r != nil {
		return nil, r
	}
	return p.loader.Load(p.t.Context(), digest, applied)
}

// both runs a test with the registry and with the layout.
func both(t *testing.T, f func(t *testing.T, p *pod, local bool)) {
	for name, local := range map[string]bool{"registry": false, "layout": true} {
		t.Run(name, func(t *testing.T) { f(t, newPod(t), local) })
	}
}

func text(r *Refusal) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%d %v", r.Again, r.Problem)
}

func TestLoad(t *testing.T) {
	both(t, func(t *testing.T, p *pod, local bool) {
		module := p.module("a module", "application/wasm")
		// The agent is just new enough, and the limits are just large enough.
		want := p.push(func(m *bundle.Manifest, _ map[string][]byte) {
			m.Artifacts, m.Agent.MinVersion, m.Envoy.Version = []bundle.Artifact{module}, "0.3.0", "1.40.9"
		})
		p.config["limits"] = map[string]any{"wasmBytes": 8, "bundleBytes": 2 * len(empty), "files": 2}
		p.start(local)
		b, r := p.load()
		if r != nil {
			t.Fatal(text(r))
		}
		if b.Digest != want || b.Manifest.Gateway != "main" || b.Signature != "" || len(b.Warnings) != 0 {
			t.Errorf("got %+v", b)
		}
		got, err := b.Files()
		if _, files := contents(nil); err != nil || !maps.EqualFunc(got, files, bytes.Equal) {
			t.Errorf("the files are %q, %v", got, err)
		}
		if size, ok := p.loader.blobs.Size(b.Modules[module.Path]); !ok || size != 8 || len(b.Modules) != 1 {
			t.Errorf("the modules are %v", b.Modules)
		}
		// The manifest, the config blob, the layer, and the two of the module.
		if parts := b.Parts(); len(parts) != 5 || !same(p.parts(), parts) {
			t.Errorf("the parts are %v, on the disk %v", parts, p.parts())
		}
		if requests := p.registry.Requests(); local != (len(requests) == 0) {
			t.Errorf("requests %v", requests)
		}

		// What is there is not asked for again.
		if _, r := p.load(); r != nil {
			t.Error(text(r))
		}
		if requests := p.registry.Requests(); !local && !slices.Equal(requests, []string{"HEAD " + repository + "/manifests/prod"}) {
			t.Errorf("requests %v", requests)
		}

		// Another bundle takes the place of all that is not applied.
		p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Revision = "000000000000" })
		next, r := p.load(b.Parts()[:2]...)
		if r != nil {
			t.Fatal(text(r))
		}
		if parts := append(next.Parts(), b.Parts()[:2]...); !same(p.parts(), parts) {
			t.Errorf("the parts are %v, on the disk %v", parts, p.parts())
		}
	})
}

// parts returns the digests on the disk.
func (p *pod) parts() []string {
	entries, err := os.ReadDir(filepath.Join(p.state, "blobs", "sha256"))
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, "sha256:"+e.Name())
	}
	return out
}

func same(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

// Each way to refuse a bundle, with its code and whether another try helps.
func TestRefused(t *testing.T) {
	// files changes a file and leaves the manifest as it is.
	manifest := func(change func(m *bundle.Manifest)) func(*pod) {
		return func(p *pod) { p.push(func(m *bundle.Manifest, _ map[string][]byte) { change(m) }) }
	}
	zip := func(data []byte) []byte {
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		_, _ = z.Write(data)
		_ = z.Close()
		return out.Bytes()
	}
	// artifact pushes the manifest of a bundle with another text.
	artifact := func(old, text string) func(*pod) {
		return func(p *pod) {
			b, err := ocilayout.Pack(contents(nil))
			if err != nil || !bytes.Contains(b.Manifest, []byte(old)) {
				p.t.Fatalf("%v, no %q", err, old)
			}
			b.Manifest = bytes.Replace(b.Manifest, []byte(old), []byte(text), 1)
			p.packed(b)
		}
	}
	// part pushes a bundle with another content of a part.
	part := func(change func(b *ocilayout.Packed)) func(*pod) {
		return func(p *pod) {
			b, err := ocilayout.Pack(contents(nil))
			if err != nil {
				p.t.Fatal(err)
			}
			old := *b
			change(b)
			for _, x := range [][2][]byte{{old.Config, b.Config}, {old.Layer, b.Layer}} {
				b.Manifest = bytes.ReplaceAll(b.Manifest, []byte(registry.Digest(x[0])), []byte(registry.Digest(x[1])))
				b.Manifest = bytes.Replace(b.Manifest, fmt.Appendf(nil, `"size":%d`, len(x[0])), fmt.Appendf(nil, `"size":%d`, len(x[1])), 1)
			}
			p.packed(b)
		}
	}
	withModule := func(content, mediaType string, change func(p *pod, a *bundle.Artifact)) func(*pod) {
		return func(p *pod) {
			a := p.module(content, mediaType)
			if change != nil {
				change(p, &a)
			}
			p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{a} })
		}
	}
	limit := func(name string, value int, push func(*pod)) func(*pod) {
		return func(p *pod) {
			limits, _ := p.config["limits"].(map[string]any)
			if limits == nil {
				limits = map[string]any{}
			}
			limits[name] = value
			p.config["limits"] = limits
			push(p)
		}
	}
	plain := manifest(func(*bundle.Manifest) {})
	const never, later = "0 ", "1 "
	for _, c := range []struct {
		name string
		do   func(*pod)
		want string // the start of the text; behind |, that with a layout
	}{
		{"no tag", func(p *pod) { p.manifest(repository, "test", []byte(`{"schemaVersion":2}`)) },
			later + "AGENT_REGISTRY: registry.test/gateway/bundles/main has no tag prod|" + later + "AGENT_REGISTRY: bundle.layout, the tag prod: it holds no bundle"},
		{"another artifact", func(p *pod) { p.manifest(repository, "prod", []byte(`{"schemaVersion":2}`)) },
			never + "AGENT_FORMAT: the tag names no bundle|" + later + "AGENT_REGISTRY: bundle.layout, the tag prod: it holds no bundle"},
		{"another type of the config", artifact(ocilayout.ConfigType, "text/plain"), never + "AGENT_FORMAT: the tag names no bundle"},
		{"no digest", artifact(`"digest":"sha256:`, `"digest":"sha512:`), never + "AGENT_FORMAT: the tag names no bundle"},
		{"a digest that leads elsewhere", artifact(`"digest":"sha256:`, `"digest":"sha256:../../`), never + "AGENT_FORMAT: the tag names no bundle"},
		{"a digest of the layer that leads elsewhere", artifact(`"layers":[{"digest":"sha256:`, `"layers":[{"digest":"sha256:../../`), never + "AGENT_FORMAT: the tag names no bundle"},
		{"a manifest that is long for a bundle", artifact("{", "{"+strings.Repeat(" ", 64<<10)),
			never + "AGENT_FORMAT: the tag names no bundle|" + later + "AGENT_REGISTRY: bundle.layout, the tag prod: it holds no bundle"},
		{"a manifest that is too long", artifact("{", "{"+strings.Repeat(" ", maxManifest)),
			later + "AGENT_CONTENT: the manifest of the bundle is too long|" + later + "AGENT_REGISTRY: bundle.layout, the tag prod: the bundle is not valid"},
		{"bundle.json is no JSON", part(func(b *ocilayout.Packed) { b.Config = []byte("{") }), never + "AGENT_FORMAT: bundle.json: no valid JSON"},
		{"bundle.json of another format", part(func(b *ocilayout.Packed) { b.Config = []byte(`{"formatVersion":2}`) }), never + "AGENT_FORMAT: bundle.json: formatVersion must be 1"},
		{"bundle.json is too long", part(func(b *ocilayout.Packed) {
			b.Config = append(b.Config, bytes.Repeat([]byte(" "), bundle.MaxManifest)...)
		}), never + "AGENT_CONTENT: bundle.json has 16777"},
		{"another size of bundle.json", artifact(`"size":`, `"size":1`), never + "AGENT_CONTENT: bundle.json has another size than the manifest says"},
		{"a newer agent", manifest(func(m *bundle.Manifest) { m.Agent.MinVersion = "0.4.0" }), never + `AGENT_VERSION: the bundle needs the agent "0.4.0" or a newer one, and this is 0.3.0`},
		{"another gateway", manifest(func(m *bundle.Manifest) { m.Gateway = "other" }), never + `AGENT_TARGET: the bundle is for gateway "other", bundle "-", environment "prod", and the agent is for gateway "main", bundle "-", environment "prod"`},
		{"another bundle", manifest(func(m *bundle.Manifest) { m.Bundle = "finance" }), never + `AGENT_TARGET: the bundle is for gateway "main", bundle "finance", `},
		{"another environment", manifest(func(m *bundle.Manifest) { m.Environment = "test" }), never + "AGENT_TARGET: "},
		{"a part", manifest(func(m *bundle.Manifest) { m.Partial, m.Revision = true, "not from Git" }), never + "AGENT_PARTIAL: "},
		{"a newer Envoy", manifest(func(m *bundle.Manifest) { m.Envoy.Version = "1.41.0" }), never + `AGENT_ENVOY_VERSION: the bundle was rendered for Envoy "1.41.0", and envoy.version is 1.40.2`},
		{"no version of Envoy", manifest(func(m *bundle.Manifest) { m.Envoy.Version = "x" }), never + "AGENT_FORMAT: envoy.version is missing or invalid"},
		{"no version of the agent", manifest(func(m *bundle.Manifest) { m.Agent.MinVersion = "x" }), never + "AGENT_FORMAT: agent.minVersion is missing or invalid"},
		{"a layer that is no archive", part(func(b *ocilayout.Packed) { b.Layer = []byte("x") }), never + "AGENT_CONTENT: the layer is no archive of a bundle"},
		{"a layer with a file outside", part(func(b *ocilayout.Packed) {
			var out bytes.Buffer
			w := tar.NewWriter(&out)
			_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "../../etc/passwd"})
			_ = w.Close()
			b.Layer = zip(out.Bytes())
		}), never + "AGENT_CONTENT: "},
		{"too many bytes", limit("bundleBytes", 2*len(empty)-1, plain), never + "AGENT_CONTENT: the layer holds more than 31 bytes or 10000 files"},
		{"too many files", limit("files", 1, plain), never + "AGENT_CONTENT: the layer holds more than"},
		{"too many files in the list", limit("files", 3, manifest(func(m *bundle.Manifest) {
			m.Files = append(m.Files, bundle.File{Path: "files/x"})
			m.Schedule = []bundle.Entry{{Slice: 1, Files: []bundle.File{{Path: "schedule/1/envoy/cds.yaml"}}}}
		})), never + "AGENT_CONTENT: bundle.json lists more than 3 files"},
		{"a layer longer than any", limit("files", 1, limit("bundleBytes", 1, part(func(b *ocilayout.Packed) { b.Layer = make([]byte, 10<<10) }))), never + "AGENT_CONTENT: the layer has 10240 bytes, and 9217 are allowed"},
		{"a layer as long as any", limit("files", 1, limit("bundleBytes", 1, part(func(b *ocilayout.Packed) { b.Layer = make([]byte, 9217) }))), never + "AGENT_CONTENT: the layer is no archive of a bundle"},
		{"an unlisted file", func(p *pod) {
			p.push(func(_ *bundle.Manifest, files map[string][]byte) { files["envoy/rds/x.yaml"] = nil })
		}, never + `AGENT_CONTENT: "envoy/rds/x.yaml" is not listed`},
		{"several mistakes", manifest(func(m *bundle.Manifest) { m.Generator.Name, m.ReferenceTime = "", "" }), never + "AGENT_FORMAT: generator.name is missing or invalid; and 1 more"},
		{"no module", withModule("x", "application/wasm", func(p *pod, a *bundle.Artifact) {
			a.Digest = registry.Digest(nil)
			a.Path = bundle.ModulePath(a.Name, a.Digest)
		}), later + `AGENT_ARTIFACT: the manifest of the module geoip from "registry.test/gateway/policies/geoip:1.0.0" is missing`},
		{"another module format", withModule("x", "application/gzip", nil), never + `AGENT_ARTIFACT: the module geoip from "registry.test/gateway/policies/geoip:1.0.0" is not one layer of the type application/wasm`},
		{"a module whose digest leads elsewhere", withModule("x", "application/wasm", func(p *pod, a *bundle.Artifact) {
			a.Digest = p.manifest(modules, "", []byte(`{"layers":[{"mediaType":"application/wasm","digest":"sha256:../../x","size":1}]}`))
			a.Path = bundle.ModulePath(a.Name, a.Digest)
		}), never + `AGENT_ARTIFACT: the module geoip from "registry.test/gateway/policies/geoip:1.0.0" is not one layer of the type application/wasm`},
		{"a manifest of a module that is too long", withModule("x", "application/wasm", func(p *pod, a *bundle.Artifact) {
			a.Digest = p.manifest(modules, "", append(bytes.Repeat([]byte(" "), 64<<10), p.registry.Manifest(modules, a.Digest)...))
			a.Path = bundle.ModulePath(a.Name, a.Digest)
		}), never + `AGENT_ARTIFACT: the module geoip from "registry.test/gateway/policies/geoip:1.0.0" is not one layer of the type application/wasm`},
		{"a module that is too long", limit("wasmBytes", 1, withModule("xx", "application/wasm", nil)), never + `AGENT_CONTENT: the module geoip from "registry.test/gateway/policies/geoip:1.0.0" has more than 1 bytes`},
		{"a module from elsewhere", withModule("x", "application/wasm", func(_ *pod, a *bundle.Artifact) { a.Image = "registry.test/gatewayx/geoip:1" }), never + `AGENT_SOURCE: registry.allowedSources does not cover "registry.test/gatewayx/geoip:1"`},
	} {
		both(t, func(t *testing.T, p *pod, local bool) {
			c.do(p)
			p.start(local)
			b, r := p.load()
			want, other, _ := strings.Cut(c.want, "|")
			if local && other != "" {
				want = other
			}
			if got := text(r); b != nil || !strings.HasPrefix(got, want) {
				t.Errorf("%s: got %s, want %s", c.name, got, want)
			}
			if r != nil && r.Code != status.Registry && r.Digest == "" {
				t.Errorf("%s: the refusal names no digest", c.name)
			}
			if r != nil && strings.HasSuffix(r.Text, "and 0 more") {
				t.Errorf("%s: %s", c.name, r.Text)
			}
			// Only the path and the revision of a valid form get into the log.
			if r != nil && (r.File != "") != strings.Contains(c.want, "is not listed") || r != nil && r.Revision != "" && r.Revision != "3f2c1ab9e0d4" {
				t.Errorf("%s: the file %q, the revision %q", c.name, r.File, r.Revision)
			}
			if entries, _ := os.ReadDir(p.state); len(entries) > 1 {
				t.Errorf("%s: files %v", c.name, entries)
			}
		})
	}
}

// count returns a metric with its labels, as /metrics shows them.
func (p *pod) count(name string, labels ...string) float64 {
	p.t.Helper()
	families, err := p.metrics.Registry.Gather()
	if err != nil {
		p.t.Fatal(err)
	}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			var values []string
			for _, l := range m.GetLabel() {
				values = append(values, l.GetValue())
			}
			if f.GetName() == name && slices.Equal(values, labels) {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestSignature(t *testing.T) {
	good, bad := signtest.NewKey(t), signtest.NewKey(t)
	const (
		missing = `the bundle has no signature; it needs one from pipeline-0 for sha256:`
		invalid = `the bundle has no valid signature from pipeline-0; checked 1, the newest: `
	)
	for _, c := range []struct {
		name, mode string
		signers    []signtest.Key // of the signatures, the oldest first
		result     string
		want       string // the text of the refusal
		warning    string
	}{
		{"valid", "enforce", []signtest.Key{good}, status.Valid, "", ""},
		{"valid under warn", "warn", []signtest.Key{good}, status.Valid, "", ""},
		{"valid behind another one", "enforce", []signtest.Key{good, bad}, status.Valid, "", ""},
		{"another key", "enforce", []signtest.Key{bad}, status.Invalid, "1 AGENT_SIGNATURE: " + invalid, ""},
		{"none", "enforce", nil, status.Missing, "1 AGENT_SIGNATURE: " + missing, ""},
		{"no mode", "", nil, status.Missing, "1 AGENT_SIGNATURE: " + missing, ""},
		{"another key under warn", "warn", []signtest.Key{bad}, status.Invalid, "", invalid},
		{"none under warn", "warn", nil, status.Missing, "", missing},
		{"off", "off", nil, "", "", ""},
	} {
		both(t, func(t *testing.T, p *pod, local bool) {
			digest := p.push(nil)
			var kept []string
			for _, k := range c.signers {
				parts := p.sign(k, digest)
				if k == good {
					kept = parts
				}
			}
			p.trust(c.mode, good)
			p.start(local)
			b, r := p.load()
			if got := text(r); (got == "") != (c.want == "") || !strings.HasPrefix(got, c.want) {
				t.Fatalf("%s: got %s, want %s", c.name, got, c.want)
			}
			for _, result := range []string{status.Valid, status.Invalid, status.Missing} {
				want := 0.0
				if result == c.result {
					want = 1
				}
				if got := p.count("spg_agent_signature_checks_total", "bundle", result); got != want {
					t.Errorf("%s: %s is %v, want %v", c.name, result, got, want)
				}
			}
			if c.want != "" {
				// Nothing but the manifest was read.
				if parts := p.parts(); !same(parts, []string{digest}) {
					t.Errorf("%s: the parts are %v", c.name, parts)
				}
				if p.sign(good, digest); true {
					if _, r := p.load(); r != nil {
						t.Errorf("%s: with a signature it is refused: %s", c.name, text(r))
					}
				}
				return
			}
			if c.result == status.Valid && (b.Signature != kept[0] || !slices.Contains(b.Parts(), kept[1])) || c.result != status.Valid && b.Signature != "" {
				t.Errorf("%s: the signature is %q", c.name, b.Signature)
			}
			if !same(p.parts(), b.Parts()) {
				t.Errorf("%s: the parts are %v, on the disk %v", c.name, b.Parts(), p.parts())
			}
			switch {
			case c.warning == "":
				if len(b.Warnings) > 0 {
					t.Errorf("%s: the warning is %v", c.name, b.Warnings[0])
				}
			case len(b.Warnings) != 1 || b.Warnings[0].Code != status.Signature || !b.Warnings[0].Warning || !strings.HasPrefix(b.Warnings[0].Text, c.warning) || b.Warnings[0].Digest != digest || b.Warnings[0].Revision != "3f2c1ab9e0d4":
				t.Errorf("%s: the warnings are %v", c.name, b.Warnings)
			}
			asked := slices.ContainsFunc(p.registry.Requests(), func(r string) bool { return strings.Contains(r, "/referrers/") })
			if asked != (c.mode != "off" && !local) {
				t.Errorf("%s: asked for the signatures: %t", c.name, asked)
			}
			// The next try looks again only if a signature is still missing.
			_, r = p.load()
			if again := len(p.registry.Requests()) > 1; r != nil || again != (c.warning != "" && !local) {
				t.Errorf("%s: the next try asks again: %t, %s", c.name, again, text(r))
			}
			if c.warning != "" {
				p.sign(good, digest)
				if b, r := p.load(); r != nil || b.Signature == "" || len(b.Warnings) > 0 {
					t.Errorf("%s: with a signature: %s", c.name, text(r))
				}
			}
		})
	}
}

// A signature counts for one bundle: not for the next one under the tag, and not
// if somebody attaches that of another one.
func TestSignatureOfAnother(t *testing.T) {
	for _, mode := range []string{"enforce", "warn"} {
		both(t, func(t *testing.T, p *pod, local bool) {
			key := signtest.NewKey(t)
			signed := p.push(nil)
			p.sign(key, signed)
			p.trust(mode, key)
			p.start(local)
			if b, r := p.load(); r != nil || b.Signature == "" {
				t.Fatalf("%s: %s", mode, text(r))
			}
			unsigned := p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Revision = "000000000000" })
			for _, want := range []string{"the bundle has no signature;", "the bundle has no valid signature from pipeline-0; checked 1,"} {
				b, r := p.load()
				if mode == "enforce" && !strings.HasPrefix(text(r), "1 AGENT_SIGNATURE: "+want) {
					t.Errorf("got %s, want %s", text(r), want)
				}
				if mode == "warn" && (r != nil || b.Signature != "" || len(b.Warnings) != 1 || !strings.HasPrefix(b.Warnings[0].Text, want)) {
					t.Errorf("got %+v, %s, want %s", b, text(r), want)
				}
				s := key.Sign(t, signed)
				p.manifest(repository, "", []byte(signtest.Manifest(unsigned, s, "2027-06-01T00:00:00Z")))
				p.blob(repository, []byte(s))
			}
			p.push(nil)
			if b, r := p.load(); r != nil || b.Signature == "" {
				t.Errorf("the first bundle again: %s", text(r))
			}
		})
	}
}

// A registry that asks to wait when it is asked for the signatures gets no
// further request, and somebody learns of it.
func TestSignatureThrottled(t *testing.T) {
	for _, mode := range []string{"enforce", "warn"} {
		for part := range 3 {
			synctest.Test(t, func(t *testing.T) {
				p, key := newPod(t), signtest.NewKey(t)
				digest := p.push(nil)
				s := p.sign(key, digest)
				path := []string{"/referrers/", "/manifests/" + s[0], "/blobs/" + s[1]}[part]
				throttled := true
				p.fault = func(w http.ResponseWriter, q *http.Request) bool {
					if hit := throttled && strings.Contains(q.URL.Path, path); hit {
						w.Header().Set("Retry-After", "90")
						registrytest.Fail(w, 429, "X")
						return true
					}
					return false
				}
				p.trust(mode, key)
				p.start(false)
				until := time.Now().Add(90 * time.Second)
				first, second := "the signatures of the bundle cannot be read: the registry answered 429 X", "the signatures of the bundle cannot be read: the registry has asked to wait"
				if mode == "warn" {
					first, second = "bundle.json: the registry has asked to wait", "bundle.json: the registry has asked to wait"
				}
				for i, want := range []string{first, second} {
					p.registry.Requests()
					_, r := p.loader.Load(t.Context(), digest, nil)
					if text(r) != "1 AGENT_REGISTRY: "+want || !r.Until.Equal(until) || r.Digest != digest {
						t.Errorf("%s, %s: got %s, want %s", mode, path, text(r), want)
					}
					if n := p.count("spg_agent_registry_throttled_total"); n != 1 || i > 0 && len(p.registry.Requests()) > 0 {
						t.Errorf("%s, %s: %v were throttled", mode, path, n)
					}
				}
				time.Sleep(90 * time.Second)
				if mode == "enforce" {
					throttled = false
				}
				b, r := p.load()
				if r != nil {
					t.Fatalf("%s, %s: got %s", mode, path, text(r))
				}
				if mode == "enforce" && b.Signature != s[0] || mode == "warn" && (b.Signature != "" || len(b.Warnings) != 1 || b.Warnings[0].Text != "the signatures of the bundle cannot be read: the registry answered 429 X") {
					t.Errorf("%s, %s: got %+v", mode, path, b)
				}
				// Only the try after the wait does not look.
				throttled = false
				if b, r := p.load(); r != nil || b.Signature != s[0] {
					t.Errorf("%s, %s: got %s", mode, path, text(r))
				}
			})
		}
	}
}

// A try that could not ask for the signatures does not count as one that did.
func TestSignatureNotAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, key := newPod(t), signtest.NewKey(t)
		digest := p.push(nil)
		throttled := true
		p.fault = func(w http.ResponseWriter, q *http.Request) bool {
			if throttled && strings.Contains(q.URL.Path, "/blobs/") {
				w.Header().Set("Retry-After", "90")
				registrytest.Fail(w, 429, "X")
				return true
			}
			return false
		}
		p.trust("warn", key)
		p.start(false)
		for _, want := range []string{"bundle.json: the registry answered 429 X", "bundle.json: the registry has asked to wait"} {
			if _, r := p.loader.Load(t.Context(), digest, nil); text(r) != "1 AGENT_REGISTRY: "+want {
				t.Errorf("got %s, want %s", text(r), want)
			}
		}
		throttled = false
		p.sign(key, digest)
		time.Sleep(90 * time.Second)
		if b, r := p.load(); r != nil || b.Signature == "" || len(b.Warnings) > 0 {
			t.Errorf("got %+v, %s", b, text(r))
		}
	})
}

// A part that is damaged on the disk between two tries comes from the registry
// again, and the bundle is not to blame.
func TestDamagedPart(t *testing.T) {
	p, key := newPod(t), signtest.NewKey(t)
	module, later := p.module("a module", "application/wasm"), p.module("another", "application/wasm")
	later.Name, later.Path = "other", bundle.ModulePath("other", later.Digest)
	digest := p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{module, later} })
	p.sign(key, digest)
	config, layer, err := ocilayout.Parts(p.registry.Manifest(repository, digest))
	if err != nil {
		t.Fatal(err)
	}
	waits := true
	p.fault = func(w http.ResponseWriter, q *http.Request) bool {
		if waits && strings.HasSuffix(q.URL.Path, later.Digest) {
			registrytest.Fail(w, 404, "X")
			return true
		}
		return false
	}
	p.trust("enforce", key)
	p.start(false)
	const missing = `1 AGENT_ARTIFACT: the manifest of the module other from "registry.test/gateway/policies/geoip:1.0.0" is missing`
	load := func(name, want string) {
		t.Helper()
		if _, r := p.load(); text(r) != want {
			t.Errorf("%s: got %s, want %s", name, text(r), want)
		}
	}
	load("the first try", missing)
	file := func(digest string) string { return filepath.Join(p.state, "blobs", "sha256", digest[7:]) }
	for part, digest := range map[string]string{"the manifest": digest, "bundle.json": config.Digest, "the layer": layer.Digest, "a module": registry.Digest([]byte("a module"))} {
		data, err := os.ReadFile(file(digest))
		if err != nil {
			t.Fatal(err)
		}
		damaged := slices.Clone(data)
		damaged[len(data)/2] ^= 1
		if err := os.WriteFile(file(digest), damaged, 0o600); err != nil {
			t.Fatal(err)
		}
		load(part, missing)
		if got, err := os.ReadFile(file(digest)); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s: got %q, %v", part, got, err)
		}
	}
	waits = false
	load("the last try", "")
}

// If the registry does not give the signatures, nothing is known about them.
func TestSignatureUnreadable(t *testing.T) {
	for mode, want := range map[string]string{"enforce": "1 AGENT_REGISTRY: the signatures of the bundle cannot be read: the registry answered 405 X", "warn": ""} {
		p, key := newPod(t), signtest.NewKey(t)
		digest := p.push(nil)
		p.sign(key, digest)
		asks := func(q *http.Request) bool { return strings.Contains(q.URL.Path, "/referrers/") }
		p.fault = func(w http.ResponseWriter, q *http.Request) bool {
			if asks(q) {
				registrytest.Fail(w, 405, "X")
			}
			return asks(q)
		}
		p.trust(mode, key)
		p.start(false)
		b, r := p.load()
		if got := text(r); got != want {
			t.Errorf("%s: got %s", mode, got)
		}
		if mode == "warn" && (len(b.Warnings) != 1 || !b.Warnings[0].Warning || b.Warnings[0].Text != "the signatures of the bundle cannot be read: the registry answered 405 X" || b.Signature != "") {
			t.Errorf("the warnings are %v", b.Warnings)
		}
		// Nothing counts, and the next try looks again.
		p.fault = nil
		if b, r := p.load(); r != nil || b.Signature == "" || len(b.Warnings) != 0 {
			t.Errorf("%s: the next try: %s", mode, text(r))
		}
		if n := p.count("spg_agent_signature_checks_total", "bundle", status.Valid); n != 1 {
			t.Errorf("%s: %v checks", mode, n)
		}
	}
}

func TestUnknownFields(t *testing.T) {
	const ten = `"f0":0,"f1":0,"f2":0,"f3":0,"f4":0,"f5":0,"f6":0,"f7":0,"f8":0,"f9":0,`
	for fields, want := range map[string]string{
		`"future":{"x":1},`:  `["future"]`,
		ten:                  `["f0" "f1" "f2" "f3" "f4" "f5" "f6" "f7" "f8" "f9"]`,
		`"g":0,"h":0,` + ten: `["f0" "f1" "f2" "f3" "f4" "f5" "f6" "f7" "f8" "f9"] and 2 more`,
	} {
		p := newPod(t)
		p.packed(edited(t, `"gateway":`, fields+`"gateway":`))
		p.start(false)
		got, r := p.load()
		if r != nil || len(got.Warnings) != 1 || !got.Warnings[0].Warning || got.Warnings[0].Error() != "AGENT_FORMAT_UNKNOWN_FIELD: bundle.json has fields that this version of the agent does not know: "+want {
			t.Errorf("got %+v, %s", got, text(r))
		}
	}
}

// edited returns a bundle with another text in its bundle.json.
func edited(t *testing.T, old, new string) *ocilayout.Packed {
	b, err := ocilayout.Pack(contents(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := b.Config
	b.Config = bytes.Replace(before, []byte(old), []byte(new), 1)
	b.Manifest = bytes.ReplaceAll(b.Manifest, []byte(registry.Digest(before)), []byte(registry.Digest(b.Config)))
	b.Manifest = bytes.Replace(b.Manifest, fmt.Appendf(nil, `"size":%d`, len(before)), fmt.Appendf(nil, `"size":%d`, len(b.Config)), 1)
	return b
}

// Whoever pushes a bundle chooses how many mistakes it has and how long its texts
// are. None of these bundles needs more than the 128 MiB that Go has in the container
// of the agent (spec 004, Memory).
func TestMemory(t *testing.T) {
	const credentials = `"credentials":[`
	entries := func(n int) string { return credentials + strings.Repeat("{},", n) + "{}" }
	numbered := func(format string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	long := func(without int) string { return strings.Repeat("\x7f", bundle.MaxManifest-3000-without) }
	short := strings.Repeat(`\x7f`, 200) + "..."
	for name, c := range map[string]struct {
		old  string
		new  func() string // a test holds no more texts than its own
		want string
	}{
		"a mistake in each entry": {credentials, func() string { return entries(900_000) }, `0 AGENT_FORMAT: credentials: "" has an invalid value; and 1800000 more`},
		"too many entries":        {credentials, func() string { return entries(5_000_000) }, "0 AGENT_FORMAT: bundle.json: it has more than 1000000 names and values"},
		"too many files": {`"files":[`, func() string { return `"files":[` + numbered(`{"path":"envoy/rds/%020d.yaml"},`, 330_000) },
			"0 AGENT_CONTENT: bundle.json lists more than 10000 files"},
		"a schedule": {`"schedule":[`, func() string { return `"schedule":[` + strings.Repeat("{},", 900_000) + "{}" },
			"0 AGENT_FORMAT: schedule: slice 0: at is missing or invalid; and 1800001 more"},
		"unknown fields": {credentials, func() string { return numbered(`"%026d":0,`, 490_000) + credentials }, ""},
		"a long name":    {credentials, func() string { return `"` + long(0) + `":0,` + credentials }, ""},
		"a long text":    {credentials, func() string { return credentials + `{"id":"` + long(0) + `"}` }, `0 AGENT_FORMAT: credentials: "` + short + `" has an invalid value`},
		"a long gateway": {`"gateway":"`, func() string { return `"gateway":"` + long(0) },
			`0 AGENT_TARGET: the bundle is for gateway "` + short + `", bundle "-", environment "prod", and the agent is for gateway "main", bundle "-", environment "prod"`},
		"a long image": {`"artifacts":[`, func() string {
			digest := registry.Digest(nil)
			return fmt.Sprintf(`"artifacts":[{"name":"a","type":%q,"digest":%q,"path":%q,"image":"%s"}`, bundle.TypeWasm, digest, bundle.ModulePath("a", digest), long(0))
		}, `0 AGENT_SOURCE: registry.allowedSources does not cover "` + short + `"`},
		"entries and a long text": {credentials, func() string { return entries(900_000) + `,{"id":"` + long(2_700_000) + `"}` },
			`0 AGENT_FORMAT: credentials: "" has an invalid value; and 1800001 more`},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPod(t)
			p.packed(edited(t, c.old, c.new()))
			p.start(true)
			var r *Refusal
			used := registrytest.Allocated(func() { _, r = p.load() })
			t.Logf("%d MiB", used>>20)
			if got := text(r); got != c.want || used > 128<<20 {
				t.Errorf("got %.60s ... %s", got, got[max(0, len(got)-60):])
			}
		})
	}
}

// A build that is no release refuses nothing for its version.
func TestDevelopment(t *testing.T) {
	p := newPod(t)
	p.version = ""
	p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Agent.MinVersion = "9.0.0" })
	p.start(false)
	if _, r := p.load(); r != nil {
		t.Error(text(r))
	}
}

// The agent of a candidate reads what its release reads.
func TestCandidate(t *testing.T) {
	both(t, func(t *testing.T, p *pod, local bool) {
		p.version = "0.4.0-rc.1"
		for needs, want := range map[string]string{
			"0.4.0":      "",
			"0.4.0-rc.2": fmt.Sprint(Never) + ` AGENT_VERSION: the bundle needs the agent "0.4.0-rc.2" or a newer one, and this is 0.4.0-rc.1`,
		} {
			p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Agent.MinVersion = needs })
			p.start(local)
			if _, r := p.load(); text(r) != want {
				t.Errorf("%s: got %s, want %s", needs, text(r), want)
			}
		}
	})
}

// A part that is missing or that arrives damaged can come with the next try,
// which asks only for what is not there.
func TestAgain(t *testing.T) {
	p := newPod(t)
	module := p.module("a module", "application/wasm")
	digest := p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{module} })
	config, layer, err := ocilayout.Parts(p.registry.Manifest(repository, digest))
	if err != nil {
		t.Fatal(err)
	}
	p.start(false)
	const manifests, blobs, from = repository + "/manifests/", repository + "/blobs/", ` geoip from "registry.test/gateway/policies/geoip:1.0.0" `
	asked := map[string]bool{}
	for _, c := range []struct{ path, code, what string }{
		{manifests + digest, "AGENT_REGISTRY", "the manifest of the bundle "},
		{blobs + config.Digest, "AGENT_REGISTRY", "bundle.json "},
		{blobs + layer.Digest, "AGENT_REGISTRY", "the layer "},
		{modules + "/manifests/" + module.Digest, "AGENT_ARTIFACT", "the manifest of the module" + from},
		{modules + "/blobs/" + registry.Digest([]byte("a module")), "AGENT_ARTIFACT", "the module" + from},
	} {
		damaged := strings.Replace(c.code, "AGENT_REGISTRY", "AGENT_CONTENT", 1)
		for _, f := range []struct {
			answer func(w http.ResponseWriter)
			want   string
		}{
			{func(w http.ResponseWriter) { registrytest.Fail(w, 404, "X") }, c.code + ": " + c.what + "is missing"},
			{func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", ocilayout.ManifestType)
				w.Header().Set("Docker-Content-Digest", c.path[strings.LastIndex(c.path, "/")+1:])
				fmt.Fprint(w, "{}")
			}, damaged + ": " + c.what + "arrived with another digest"},
			{func(w http.ResponseWriter) { registrytest.Fail(w, 500, "X") }, "AGENT_REGISTRY: " + c.what[:len(c.what)-1] + ": the registry answered 500 X"},
		} {
			p.fault = func(w http.ResponseWriter, q *http.Request) bool {
				if q.URL.Path != "/v2/"+c.path {
					return false
				}
				f.answer(w)
				return true
			}
			if _, r := p.load(); text(r) != "1 "+f.want {
				t.Errorf("%s: got %s, want %s", c.path, text(r), f.want)
			}
		}
		for _, request := range p.registry.Requests() {
			if asked[request] && !strings.HasPrefix(request, "HEAD ") {
				t.Errorf("%s was sent twice", request)
			}
			asked[request] = true
		}
	}
	p.fault = nil
	if _, r := p.load(); r != nil {
		t.Error(text(r))
	}
}

// A blob can be longer than the manifest says, and a module can have a name
// that no registry takes.
func TestRegistryOnly(t *testing.T) {
	p := newPod(t)
	b, err := ocilayout.Pack(contents(nil))
	if err != nil {
		t.Fatal(err)
	}
	b.Manifest = bytes.Replace(b.Manifest, fmt.Appendf(nil, `"size":%d`, len(b.Config)), []byte(`"size":2`), 1)
	p.packed(b)
	p.start(false)
	if _, r := p.load(); text(r) != "0 AGENT_CONTENT: bundle.json has another size than the manifest says" {
		t.Errorf("got %s", text(r))
	}
	module := p.module("a module", "application/wasm")
	long := "registry.test/gateway/" + strings.Repeat("a", 1002)
	for name, want := range map[string]string{
		"registry.test/gateway/GeoIP:1": `0 AGENT_ARTIFACT: the module geoip from "registry.test/gateway/GeoIP:1": its name is no repository with its host`,
		long + "a:1":                    `0 AGENT_ARTIFACT: the module geoip from "` + long[:200] + `...": its name has more than 1024 bytes`,
		long + ":1":                     `1 AGENT_ARTIFACT: the manifest of the module geoip from "` + long[:200] + `..." is missing`,
	} {
		module.Image = name
		p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{module} })
		if _, r := p.load(); text(r) != want {
			t.Errorf("%s: got %s", name, text(r))
		}
	}
}

// The agent asks only for the right to pull, and it repeats nothing at once.
func TestRights(t *testing.T) {
	p := newPod(t)
	p.push(nil)
	var scope string
	code, asked := 0, 0
	p.fault = func(w http.ResponseWriter, q *http.Request) bool {
		asked++
		switch {
		case q.URL.Path == "/token":
			scope = q.URL.Query().Get("scope")
			fmt.Fprint(w, `{"token":"T"}`)
		case code != 0:
			registrytest.Fail(w, code, "X")
		case q.Header.Get("Authorization") != "Bearer T":
			w.Header().Set("WWW-Authenticate", `Bearer realm="https://registry.test/token",service="x",scope="repository:`+repository+`:pull"`)
			registrytest.Fail(w, 401, "UNAUTHORIZED")
		default:
			return false
		}
		return true
	}
	p.start(false)
	if _, r := p.load(); r != nil || scope != "repository:"+repository+":pull" {
		t.Errorf("%s, the scope is %q", text(r), scope)
	}
	asked, code = 0, 500
	if _, r := p.load(); r == nil || asked != 1 {
		t.Errorf("%s after %d requests", text(r), asked)
	}
}

// The agent asks no repository that allowedSources does not cover.
func TestRepositoryNotAllowed(t *testing.T) {
	p := newPod(t)
	p.push(nil)
	p.config["registry"] = map[string]any{"allowedSources": []any{"registry.test/gateway/policies"}}
	p.start(false)
	if _, r := p.load(); text(r) != "0 AGENT_SOURCE: registry.allowedSources does not cover the repository of the bundle" || len(p.registry.Requests()) > 0 {
		t.Errorf("got %s", text(r))
	}
	// A layout has no repository.
	p.start(true)
	if _, r := p.load(); r != nil {
		t.Error(text(r))
	}
}

func TestLayoutUnreadable(t *testing.T) {
	p := newPod(t)
	p.push(nil)
	p.start(true)
	if err := os.Remove(filepath.Join(p.layout, "oci-layout")); err != nil {
		t.Fatal(err)
	}
	const want = "1 AGENT_REGISTRY: bundle.layout: it is no OCI image layout"
	if _, r := p.loader.Resolve(t.Context()); text(r) != want {
		t.Errorf("got %s", text(r))
	}
	if _, r := p.loader.Load(t.Context(), registry.Digest(nil), nil); text(r) != want {
		t.Errorf("got %s", text(r))
	}
}

// The file with the logins can come later and change.
func TestAuthFile(t *testing.T) {
	p := newPod(t)
	p.push(nil)
	file := filepath.Join(t.TempDir(), "config.json")
	p.config["registry"].(map[string]any)["authFile"] = file
	password, asked := "one", 0
	p.fault = func(w http.ResponseWriter, q *http.Request) bool {
		asked++
		if user, got, _ := q.BasicAuth(); user != "agent" || got != secret+password {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			registrytest.Fail(w, 401, "UNAUTHORIZED")
			return true
		}
		return false
	}
	write := func(password string) {
		t.Helper()
		auth := base64.StdEncoding.EncodeToString([]byte("agent:" + secret + password))
		if err := os.WriteFile(file, fmt.Appendf(nil, `{"auths":{"registry.test":{"auth":%q}}}`, auth), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.start(false)
	resolve := func(want string, requests int) {
		t.Helper()
		asked = 0
		_, r := p.loader.Resolve(t.Context())
		if got := text(r); got != want || asked != requests {
			t.Errorf("got %s after %d requests, want %s", got, asked, want)
		}
	}
	resolve("1 AGENT_REGISTRY: registry.authFile cannot be read: no such file or directory", 0)
	write("one")
	resolve("", 2)
	resolve("", 1) // the login stays
	password = "two"
	resolve("1 AGENT_REGISTRY: registry.test/gateway/bundles/main, the tag prod: the registry answered 401; the credentials come from "+file, 2)
	write("two")
	resolve("", 2)
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolve("1 AGENT_REGISTRY: registry.authFile cannot be read: it is no valid configuration of Docker", 0)

	// Load reads it as well, and each host sees only its own login.
	module := p.module("a module", "application/wasm")
	module.Image = "other.test/" + modules + ":1.0.0"
	digest := p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{module} })
	p.config["registry"].(map[string]any)["allowedSources"] = []any{"registry.test", "other.test"}
	p.start(false)
	login := map[string]string{"registry.test": "agent:" + secret + "a", "other.test": "robot:" + secret + "b"}
	p.fault = func(w http.ResponseWriter, q *http.Request) bool {
		user, password, sent := q.BasicAuth()
		if got := user + ":" + password; got != login[q.Host] {
			if sent && got != "robot:"+secret+"old" {
				t.Errorf("%s got the login of %s", q.Host, user)
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			registrytest.Fail(w, 401, "UNAUTHORIZED")
			return true
		}
		return false
	}
	for _, c := range []struct{ other, want string }{
		{secret + "old", `1 AGENT_REGISTRY: the manifest of the module geoip from "other.test/gateway/policies/geoip:1.0.0": the registry answered 401 UNAUTHORIZED; the credentials come from ` + file},
		{secret + "b", ""},
	} {
		auths := fmt.Sprintf(`{"auths":{"registry.test":{"username":"agent","password":%q},"other.test":{"username":"robot","password":%q}}}`, secret+"a", c.other)
		if err := os.WriteFile(file, []byte(auths), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, r := p.loader.Load(t.Context(), digest, nil); text(r) != c.want {
			t.Errorf("got %s, want %s", text(r), c.want)
		}
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, r := p.loader.Load(t.Context(), digest, nil); text(r) != "1 AGENT_REGISTRY: registry.authFile cannot be read: no such file or directory" {
		t.Errorf("got %s", text(r))
	}

	p.fault = func(w http.ResponseWriter, _ *http.Request) bool {
		asked++
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		registrytest.Fail(w, 401, "UNAUTHORIZED")
		return true
	}
	p.config["registry"].(map[string]any)["authFile"] = ""
	p.start(false)
	resolve("1 AGENT_REGISTRY: registry.test/gateway/bundles/main, the tag prod: the registry asks for a password; there are no credentials, because the configuration of the agent has no registry.authFile", 1)
}

// The host stands in the file as it stands in the name of the repository, and
// caBundle makes a private registry trusted.
func TestPrivateRegistry(t *testing.T) {
	p := newPod(t)
	p.push(nil)
	cert, _ := registrytest.NewCertificate(t)
	p.serve("Private.test", cert)
	p.fault = func(w http.ResponseWriter, q *http.Request) bool {
		if user, _, _ := q.BasicAuth(); user != "agent" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			registrytest.Fail(w, 401, "UNAUTHORIZED")
			return true
		}
		return false
	}
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"auths":{"Private.test":{"username":"agent","password":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p.config["bundle"] = map[string]any{"repository": "Private.test/" + repository}
	p.config["registry"] = map[string]any{"allowedSources": []any{"Private.test/gateway"}, "authFile": file}
	p.start(false)
	if _, r := p.load(); r == nil || !strings.Contains(text(r), "certificate") {
		t.Errorf("got %s", text(r))
	}
	p.config["caBundle"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	p.start(false)
	if _, r := p.load(); r != nil {
		t.Error(text(r))
	}
}

// A host that asks to wait gets no request before that time. Another host does.
func TestWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPod(t)
		p.config["registry"] = map[string]any{"allowedSources": []any{"registry.test", "other.test"}}
		module := p.module("a module", "application/wasm")
		module.Image = "other.test/" + modules + ":1.0.0"
		p.push(func(m *bundle.Manifest, _ map[string][]byte) { m.Artifacts = []bundle.Artifact{module} })
		code, after, asked := 429, "90", 0
		p.fault = func(w http.ResponseWriter, _ *http.Request) bool {
			asked++
			if code != 0 {
				w.Header().Set("Retry-After", after)
				registrytest.Fail(w, code, "X")
			}
			return code != 0
		}
		p.start(false)
		start := time.Now()
		resolve := func(want string, until time.Duration, requests int, throttled float64) {
			t.Helper()
			asked = 0
			_, r := p.loader.Resolve(t.Context())
			if got := text(r); got != want || asked != requests || p.count("spg_agent_registry_throttled_total") != throttled {
				t.Errorf("got %s after %d requests, %v were throttled", got, asked, p.count("spg_agent_registry_throttled_total"))
			}
			if r != nil && (until != 0) == r.Until.IsZero() || r != nil && until != 0 && !r.Until.Equal(start.Add(until)) {
				t.Errorf("wait until %v, want %v", r.Until.Sub(start), until)
			}
		}
		const waits = "1 AGENT_REGISTRY: registry.test/gateway/bundles/main, the tag prod: the registry has asked to wait"
		const refused = "1 AGENT_REGISTRY: registry.test/gateway/bundles/main, the tag prod: the registry answered "
		resolve(refused+"429", 90*time.Second, 1, 1)
		resolve(waits, 90*time.Second, 0, 1)
		time.Sleep(90*time.Second - 1)
		resolve(waits, 90*time.Second, 0, 1)
		time.Sleep(time.Nanosecond)

		// Without a time, only the pause of the agent counts.
		after = ""
		resolve(refused+"429", 0, 1, 2)
		resolve(refused+"429", 0, 1, 3)
		// A time in the past asks for nothing.
		after = "Sun, 06 Nov 1994 08:49:37 GMT"
		resolve(refused+"429", 0, 1, 4)

		// The other host asks for a break while the module is loaded.
		n := 0
		p.fault = func(w http.ResponseWriter, q *http.Request) bool {
			asked++
			if q.Host != "other.test" {
				return false
			}
			if n++; n == 1 {
				w.Header().Set("Retry-After", "5")
				registrytest.Fail(w, 429, "X")
			}
			return n == 1
		}
		_, r := p.load()
		if want := `1 AGENT_REGISTRY: the manifest of the module geoip from "other.test/gateway/policies/geoip:1.0.0": the registry answered 429 X`; text(r) != want || r.Until.IsZero() {
			t.Errorf("got %s", text(r))
		}
		resolve("", 0, 1, 5)
		if _, r := p.load(); !strings.HasSuffix(text(r), ": the registry has asked to wait") || n != 1 {
			t.Errorf("got %s after %d requests", text(r), n)
		}
		time.Sleep(5 * time.Second)
		if _, r := p.load(); r != nil {
			t.Error(text(r))
		}

		// A time that is too long is cut.
		p.fault = func(w http.ResponseWriter, _ *http.Request) bool {
			asked++
			w.Header().Set("Retry-After", "99999999999")
			registrytest.Fail(w, 503, "X")
			return true
		}
		resolve(refused+"503", 95*time.Second+time.Hour, 1, 5)
		time.Sleep(time.Hour - 1)
		resolve(waits, 95*time.Second+time.Hour, 0, 5)
		p.fault = func(http.ResponseWriter, *http.Request) bool { asked++; return false }
		time.Sleep(time.Nanosecond)
		resolve("", 0, 1, 5)
	})
}

// A registry that does not answer, or that sends a byte now and then, does not
// hold up the agent for good.
func TestLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPod(t)
		digest := p.push(nil)
		var silent atomic.Bool
		p.fault = func(w http.ResponseWriter, q *http.Request) bool {
			w.Header().Set("Content-Type", ocilayout.ManifestType)
			if q.Method == "HEAD" && !silent.Load() {
				return true // without a digest, so that Resolve reads the manifest
			}
			for !silent.Load() && q.Context().Err() == nil {
				if _, err := w.Write([]byte(" ")); err != nil {
					return true
				}
				w.(http.Flusher).Flush()
				time.Sleep(time.Second)
			}
			<-q.Context().Done()
			return true
		}
		p.start(false)
		start := time.Now()
		_, r := p.loader.Load(t.Context(), digest, nil)
		if took := time.Since(start); text(r) != "1 AGENT_REGISTRY: the manifest of the bundle: the time limit is over" || took != loadLimit {
			t.Errorf("got %s after %v", text(r), took)
		}
		for _, c := range []struct {
			silent bool
			took   time.Duration
			want   string
		}{
			{false, pollLimit, "the time limit is over"},
			{true, time.Minute, "the registry does not answer"},
		} {
			silent.Store(c.silent)
			start = time.Now()
			_, r = p.loader.Resolve(t.Context())
			if took := time.Since(start); text(r) != "1 AGENT_REGISTRY: registry.test/gateway/bundles/main, the tag prod: "+c.want || took != c.took {
				t.Errorf("got %s after %v", text(r), took)
			}
		}
	})
}

// A volume that takes nothing is no fault of the bundle.
func TestStorage(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	both(t, func(t *testing.T, p *pod, local bool) {
		p.push(nil)
		p.start(local)
		if err := os.Chmod(p.state, 0o500); err != nil {
			t.Fatal(err)
		}
		const want = "1 AGENT_STORAGE: /var/lib/spg does not keep the parts of the bundle: permission denied"
		if _, r := p.load(); text(r) != want {
			t.Errorf("got %s", text(r))
		}
		if err := os.Chmod(p.state, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, r := p.load(); r != nil {
			t.Error(text(r))
		}
	})
}

func TestServices(t *testing.T) {
	dir, err := os.MkdirTemp("", "spg") // the path of a socket is short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "one.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.WriteFile(filepath.Join(dir, "file.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for want, names := range map[string][]string{
		"": {"one"},
		"2 AGENT_SERVICE_MISSING: there is no socket in /var/run/spg/proc for: file, two": {"file", "one", "two"},
	} {
		m := &bundle.Manifest{}
		for _, n := range names {
			m.Services = append(m.Services, bundle.Service{Name: n})
		}
		if r := Services(dir, m); text(r) != want {
			t.Errorf("got %s", text(r))
		}
	}
}
