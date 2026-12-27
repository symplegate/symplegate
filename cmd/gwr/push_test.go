package main

// Tests of gwr push. The registry and the network are in the process, see
// registrytest. testdata/push/findings.txt holds what push reports;
// GWR_UPDATE_GOLDEN=1 rewrites it.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

const (
	pushRoot = "../../testdata/push"
	pushTo   = "registry.test/bundles/main"
	pushName = "bundles/main" // of the repository in the registry
	pushTag  = "prod-" + testRevision
)

// pusher is a new working directory, and a registry that nobody has used.
type pusher struct {
	net      *registrytest.Net
	registry *registrytest.Registry
	rendered string
}

func newPusher(t *testing.T) *pusher {
	t.Helper()
	rendered, err := filepath.Abs(renderRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("DOCKER_CONFIG", filepath.Join(t.TempDir(), "none"))
	p := &pusher{registrytest.NewNet(t), registrytest.New(), rendered}
	p.serve(p.registry)
	return p
}

// serve puts a handler in the place of the registry.
func (p *pusher) serve(h http.Handler) { p.net.Serve("registry.test:443", p.net.Trusted, h) }

// bundle writes the layout of a rendered bundle, whose manifest can be changed
// before. The layer is empty, because gwr push does not look at it.
func (p *pusher) bundle(t *testing.T, dir, from string, change func(*bundle.Manifest)) *ocilayout.Packed {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.rendered, from+".out", bundle.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := bundle.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Revision = testRevision
	if change != nil {
		change(m)
	}
	b, err := ocilayout.Pack(m, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.write(t, dir, b)
	return b
}

func (p *pusher) write(t *testing.T, dir string, b *ocilayout.Packed) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	err := b.Write("prod", func(path string, data []byte) error {
		write(t, filepath.Join(dir, path), string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// has returns the digest of a tag, "" if there is none.
func (p *pusher) has(tag string) string {
	data := p.registry.Manifest(pushName, tag)
	if data == nil {
		return ""
	}
	return (&ocilayout.Packed{Manifest: data}).Digest()
}

func gwrPush(t *testing.T, args ...string) (int, string) {
	t.Helper()
	return gwrRun(t, "", append([]string{"push"}, args...)...)
}

func pushed(b *ocilayout.Packed, tags string) string {
	return fmt.Sprintf("0 errors, 0 warnings in 1 file (digest: %s; tags: %s)\n", b.Digest(), tags)
}

// The tag of the environment moves last, and what the registry has is not sent
// again (acceptance criterion 6).
func TestPush(t *testing.T) {
	p := newPusher(t)
	b := p.bundle(t, "one/bundle", "core/prod", nil)
	config, layer := (&ocilayout.Packed{Manifest: b.Config}).Digest(), (&ocilayout.Packed{Manifest: b.Layer}).Digest()
	step := func(name string, args []string, want string, requests ...string) {
		t.Helper()
		if exit, got := gwrPush(t, args...); exit != exitOK || got != want {
			t.Errorf("%s: exit code %d, got %s, want %s", name, exit, got, want)
		}
		for i := range requests {
			method, path, _ := strings.Cut(requests[i], " ")
			requests[i] = method + " " + pushName + "/" + path
		}
		if got := p.registry.Requests(); !slices.Equal(got, requests) {
			t.Errorf("%s: requests\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(requests, "\n"))
		}
	}
	plain, hold := []string{"one/bundle", "--to", pushTo}, []string{"one/bundle", "--to", pushTo, "--hold"}
	upload := []string{
		"GET manifests/" + pushTag,
		"HEAD blobs/" + config, "POST blobs/uploads/", "PUT blobs/uploads/1",
		"HEAD blobs/" + layer, "POST blobs/uploads/", "PUT blobs/uploads/2",
		"GET manifests/" + pushTag, "PUT manifests/" + pushTag,
	}
	step("hold", hold, pushed(b, pushTag), slices.Clone(upload)...)
	if exists("one/push-receipt.json") || p.has("prod") != "" || p.has(pushTag) != b.Digest() {
		t.Errorf("hold: a receipt is there: %t, prod is %q, %s is %q", exists("one/push-receipt.json"), p.has("prod"), pushTag, p.has(pushTag))
	}
	step("hold again", hold, pushed(b, pushTag), "GET manifests/"+pushTag)
	step("push after it", plain, pushed(b, pushTag+", prod"), "GET manifests/"+pushTag, "PUT manifests/prod")
	step("push again", plain, pushed(b, pushTag+", prod"), "GET manifests/"+pushTag, "PUT manifests/prod")
	if p.has("prod") != b.Digest() || !bytes.Equal(p.registry.Blob(pushName, config), b.Config) || !bytes.Equal(p.registry.Blob(pushName, layer), b.Layer) {
		t.Error("the registry has another bundle")
	}

	p.registry = registrytest.New()
	p.serve(p.registry)
	step("first", plain, pushed(b, pushTag+", prod"), append(slices.Clone(upload), "PUT manifests/prod")...)
	p.registry = registrytest.New()
	p.registry.PutBlob(pushName, b.Layer)
	p.serve(p.registry)
	step("the layer is there", plain, pushed(b, pushTag+", prod"),
		"GET manifests/"+pushTag, "HEAD blobs/"+config, "POST blobs/uploads/", "PUT blobs/uploads/1", "HEAD blobs/"+layer,
		"GET manifests/"+pushTag, "PUT manifests/"+pushTag, "PUT manifests/prod")

	// The next revision.
	next := p.bundle(t, "one/bundle", "core/prod", func(m *bundle.Manifest) { m.Revision = strings.Repeat("ab", 20) })
	if exit, got := gwrPush(t, plain...); exit != exitOK || got != pushed(next, "prod-abababababab, prod") {
		t.Errorf("exit code %d, got %s", exit, got)
	}
	if p.has("prod") != next.Digest() || p.has(pushTag) != b.Digest() {
		t.Error("a tag has the wrong bundle")
	}
}

// Every golden directory that is no preview goes through gwr bundle and gwr
// push.
func TestPushRendered(t *testing.T) {
	p := newPusher(t)
	dirs, err := filepath.Glob(filepath.Join(p.rendered, "*", "*.out"))
	if err != nil || len(dirs) < 40 {
		t.Fatal(len(dirs), err)
	}
	for _, dir := range dirs {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(dir), filepath.ToSlash(p.rendered)+"/"), ".out")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, bundle.ManifestFile))
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := bundle.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if exit, got := gwrBundle(t, dir, "--revision", testRevision, "-o", name); exit != exitOK {
				t.Fatal(exit, got)
			}
			args := []string{name, "--to", "registry.test/" + strings.ToLower(name) + "/" + m.Bundle}
			if m.Bundle == "" {
				args[2] = strings.TrimSuffix(args[2], "/")
			}
			if m.Signature.Required {
				args = append(args, "--hold")
			}
			want := exitOK
			if m.Partial {
				want = exitFindings
			}
			if exit, got := gwrPush(t, args...); exit != want {
				t.Errorf("exit code %d, want %d, got %s", exit, want, got)
			}
		})
	}
}

var pushFindings = []struct {
	name   string
	bundle func(t *testing.T, p *pusher)
	args   []string
	sent   int // the requests until then
}{
	{"partial", func(t *testing.T, p *pusher) { p.bundle(t, "bundle", "scope/preview-json", nil) }, nil, 0},
	{"no-revision", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Revision = "" })
	}, nil, 0},
	{"signature", func(t *testing.T, p *pusher) { p.bundle(t, "bundle", "example/prod", nil) }, nil, 0},
	{"everything", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "example/prod", func(m *bundle.Manifest) { m.Revision, m.Partial = "", true })
	}, []string{"--format", "json"}, 0},
	{"junit", func(t *testing.T, p *pusher) { p.bundle(t, "bundle", "example/prod", nil) }, []string{"--format", "junit"}, 0},
	// A finding about the form hides the others.
	{"fields", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "example/prod", func(m *bundle.Manifest) { m.Partial, m.Revision, m.Environment = true, "release/1.2", "" })
	}, nil, 0},
	{"environment-like-a-tag", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Environment = pushTag })
	}, []string{"--hold"}, 0},
	{"environment-that-is-no-tag", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Environment = "-prod" })
	}, nil, 0},
	{"environment-with-a-dash-at-the-end", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Environment = "prod-" })
	}, nil, 0},
	{"names-that-are-too-long", func(t *testing.T, p *pusher) {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) {
			m.Gateway, m.Bundle, m.Environment = strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
		})
	}, nil, 0},
	{"form", func(t *testing.T, p *pusher) { p.config(t, func(s string) string { return s + "\n" }) }, nil, 0},
	{"unknown-field", func(t *testing.T, p *pusher) {
		p.config(t, func(s string) string { return strings.Replace(s, `{`, `{"a":1,`, 1) })
	}, nil, 0},
	{"no-json", func(t *testing.T, p *pusher) { p.config(t, func(s string) string { return s[1:] }) }, nil, 0},
	{"conflict", func(t *testing.T, p *pusher) { p.conflict(t) }, nil, 1},
	{"conflict-with-hold", func(t *testing.T, p *pusher) { p.conflict(t) }, []string{"--hold"}, 1},
}

// Names with 63 characters are valid, and so is an environment that only nearly
// ends like an immutable tag.
func TestPushNames(t *testing.T) {
	p := newPusher(t)
	long := strings.Repeat("a", 63)
	for _, env := range []string{long, pushTag[:len(pushTag)-1], pushTag + "5", "3f2c1ab9e0d4"} {
		p.bundle(t, "bundle", "core/prod", func(m *bundle.Manifest) { m.Gateway, m.Bundle, m.Environment = long, long, env })
		if exit, got := gwrPush(t, "bundle", "--to", pushTo+"/"+long); exit != exitOK {
			t.Errorf("%s: exit code %d, got %s", env, exit, got)
		}
	}
}

func (p *pusher) conflict(t *testing.T) {
	t.Helper()
	p.bundle(t, "bundle", "core/prod", nil)
	p.registry.Put(pushName, pushTag, ocilayout.ManifestType, []byte("{}"))
}

// config writes a layout whose config blob is not what gwr writes.
func (p *pusher) config(t *testing.T, change func(string) string) {
	t.Helper()
	b := p.bundle(t, "bundle", "core/prod", nil)
	sum := func(data []byte) string {
		return fmt.Sprintf(`"digest":%q,"mediaType":%q,"size":%d`, (&ocilayout.Packed{Manifest: data}).Digest(), ocilayout.ConfigType, len(data))
	}
	config := []byte(change(string(b.Config)))
	manifest := strings.Replace(string(b.Manifest), sum(b.Config), sum(config), 1)
	if manifest == string(b.Manifest) {
		t.Fatal("the descriptor of the config is not in the manifest")
	}
	p.write(t, "bundle", &ocilayout.Packed{Manifest: []byte(manifest), Config: config, Layer: b.Layer})
}

var ownDigest = regexp.MustCompile(`this bundle has sha256:[0-9a-f]{64}`)

// With a finding no tag moves, and only the search for the tag needs a request
// (acceptance criteria 4, 6 and 14).
func TestPushFindings(t *testing.T) {
	golden, err := filepath.Abs(pushRoot + "/findings.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, c := range pushFindings {
		t.Run(c.name, func(t *testing.T) {
			p := newPusher(t)
			c.bundle(t, p)
			exit, text := gwrPush(t, append([]string{"./bundle/", "--to", pushTo}, c.args...)...)
			if exit != exitFindings {
				t.Errorf("exit code %d, want %d", exit, exitFindings)
			}
			if sent := p.registry.Requests(); len(sent) != c.sent || p.has("prod") != "" || exists("push-receipt.json") {
				t.Errorf("requests %q, prod is %q, a receipt is there: %t", sent, p.has("prod"), exists("push-receipt.json"))
			}
			// The digest of the bundle changes with the release of Go.
			fmt.Fprintf(&got, "== %s\n%s", c.name, ownDigest.ReplaceAllString(text, "this bundle has <digest>"))
		})
	}
	compareFile(t, golden, []byte(got.String()))
}

func TestPushExitCode2(t *testing.T) {
	p := newPusher(t)
	p.bundle(t, "bundle", "core/prod", nil)
	p.bundle(t, "named", "schedule/billing", func(m *bundle.Manifest) { m.Signature.Required = false })
	p.bundle(t, "signed", "schedule/billing", nil)
	p.bundle(t, "changed", "core/prod", nil)
	p.bundle(t, "no-index", "core/prod", nil)
	blobs, err := filepath.Glob("changed/blobs/sha256/*")
	if err != nil || len(blobs) != 3 {
		t.Fatal(blobs, err)
	}
	for _, name := range blobs {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(string(data), "\x1f") {
			write(t, name, string(data[:len(data)-1])+"x")
		}
	}
	remove(t, "no-index/index.json")
	write(t, "empty/x", "")
	write(t, "file", "")
	write(t, "directory/push-receipt.json/x", "")
	p.bundle(t, "directory/bundle", "core/prod", nil)
	docker := filepath.Join(t.TempDir(), "docker")
	write(t, filepath.Join(docker, "config.json"), `{"auths":{"registry.test":{"auth":"eA=="}}}`)
	p.registry.Requests()
	type test struct {
		name string
		args []string
		want string
	}
	tests := []test{
		{"no layout", []string{"--format", "xml"}, "gwr: push needs the directory that gwr bundle wrote, or --existing with a tag"},
		{"an empty layout", []string{"", "--to", pushTo}, "gwr: push needs the directory that gwr bundle wrote, or --existing with a tag"},
		{"two layouts", []string{"bundle", "b", "--format", "xml"}, "gwr: unexpected second argument: name the repository with --to"},
		{"an unknown option", []string{"bundle", "--to", pushTo, "--wait"}, "gwr: unknown flag: --wait"},
		{"promotion", []string{"bundle", "--to", pushTo, "--promoted-from", "x"}, "gwr: unknown flag: --promoted-from"},
		// No line quotes a login, whatever slip brings it there.
		{"no --to before a login", []string{"bundle", "https://ci:s3cret@registry.internal/a"}, "gwr: unexpected second argument: name the repository with --to"},
		{"-to", []string{"bundle", "-to=https://ci:s3cret@registry.internal/a"}, "gwr: unknown shorthand flag: 't' in ***@registry.internal/a"},
		{"---to", []string{"bundle", "---to=https://ci:s3cret@registry.internal/a"}, "gwr: bad flag syntax: ***@registry.internal/a"},
		{"--to:", []string{"bundle", "--to:ci:s3cret@registry.internal/a"}, "gwr: unknown flag: ***@registry.internal/a"},
		{"no --to=", []string{"bundle", "--https://ci:s3cret@registry.internal/a"}, "gwr: unknown flag: ***@registry.internal/a"},
		{"no value for --format", []string{"bundle", "--format", `--to=https://ci:s3"c/r@et@registry.internal/a`}, `gwr: invalid value "***@registry.internal/a" for --format: want text, json or junit`},
		{"no login for --format", []string{"bundle", "--format", "--to=https://ci:s3cret%40registry.internal/a"}, `gwr: invalid value "***@registry.internal/a" for --format: want text, json or junit`},
		{"--hold with a value", []string{"bundle", "--hold=https://ci:s3cret@registry.internal/a"}, `gwr: invalid argument "***@registry.internal/a" for "--hold" flag: strconv.ParseBool: parsing "***@registry.internal/a": invalid syntax`},
		{"--format", []string{"nope", "--format", "xml", "--to", ""}, `gwr: invalid value "xml" for --format: want text, json or junit`},
		{"no --to", []string{"nope"}, "gwr: --to is required: name the repository"},
		{"no such layout", []string{"nope", "--to", pushTo}, "gwr: cannot read nope: no such file or directory"},
		{"no layout in the directory", []string{"empty", "--to", pushTo}, "gwr: cannot read empty: it is no OCI image layout"},
		{"no index", []string{"no-index", "--to", pushTo}, "gwr: cannot read no-index: it holds no index.json, which gwr bundle writes last"},
		{"a changed blob", []string{"changed", "--to", pushTo}, "gwr: cannot read changed: the artifact has another digest"},
		{"another repository than that of the bundle", []string{"named", "--to", pushTo}, "gwr: --to registry.test/bundles/main must end with /billing, the name of the bundle"},
		{"nearly that of the bundle", []string{"named", "--to", pushTo + "/xbilling"}, "gwr: --to registry.test/bundles/main/xbilling must end with /billing, the name of the bundle"},
		{"the same with --hold", []string{"signed", "--hold", "--to", pushTo}, "gwr: --to registry.test/bundles/main must end with /billing, the name of the bundle"},
		{"a directory for the receipt", []string{"directory/bundle", "--to", pushTo}, "gwr: cannot write directory/push-receipt.json: it is a directory"},
	}
	for _, name := range []string{"", "bundles/main", "registry.internal:99999/a", "registry.internal/a:tag", "https://registry.internal/a", "registry.internal/A", "registry.internal/a/", "registry.internal/a@sha256:00", "registry.internal/a\n", "https://ci:s3cret@registry.internal/a", "ci:s3cret@registry.internal/a", "https://ci:s3cret%40registry.internal/a", "https://ci:s3cret"} {
		tests = append(tests, test{"--to " + name, []string{"nope", "--to", name}, "gwr: invalid value for --to: want <host>[:<port>]/<path> without a tag or a login"})
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			if exit, got := gwrPush(t, c.args...); exit != exitUsage || got != c.want {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
		})
	}
	t.Run("proxy", func(t *testing.T) {
		t.Setenv("HTTPS_PROXY", "%zz")
		if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitUsage || got != "gwr: HTTPS_PROXY is not the address of a proxy" {
			t.Errorf("exit code %d, got %s", exit, got)
		}
	})
	t.Run("credentials", func(t *testing.T) {
		t.Setenv("DOCKER_CONFIG", docker)
		want := "gwr: cannot read " + filepath.Join(docker, "config.json") + ": the entry for registry.test has no valid auth"
		if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitUsage || got != want {
			t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
		}
	})
	if sent := p.registry.Requests(); len(sent) > 0 {
		t.Errorf("requests %q", sent)
	}
	if left := receiptFiles(t, "."); len(left) > 0 {
		t.Errorf("files of a receipt are left: %q", left)
	}
}

// With several mistakes at once, the order of spec 005 decides which one is
// named.
func TestPushOrder(t *testing.T) {
	p := newPusher(t)
	p.bundle(t, "bundle", "schedule/billing", func(m *bundle.Manifest) { m.Signature.Required, m.Partial = false, true })
	write(t, "push-receipt.json/x", "")
	docker := t.TempDir()
	write(t, filepath.Join(docker, "config.json"), `{"auths":{"registry.test":{"auth":"eA=="}}}`)
	t.Setenv("DOCKER_CONFIG", docker)
	t.Setenv("HTTPS_PROXY", "%zz")
	to := pushTo
	for _, c := range []struct {
		want string
		exit int
		mend func()
	}{
		{"bundle:1:1: error BUNDLE_PARTIAL a preview cannot be pushed\n1 error, 0 warnings in 1 file\n", exitFindings, func() {
			p.bundle(t, "bundle", "schedule/billing", func(m *bundle.Manifest) { m.Signature.Required = false })
		}},
		{"gwr: --to registry.test/bundles/main must end with /billing, the name of the bundle", exitUsage, func() { to += "/billing" }},
		{"gwr: cannot write push-receipt.json: it is a directory", exitUsage, func() { remove(t, "push-receipt.json/x"); remove(t, "push-receipt.json") }},
		{"gwr: cannot read " + filepath.Join(docker, "config.json") + ": the entry for registry.test has no valid auth", exitUsage, func() { remove(t, filepath.Join(docker, "config.json")) }},
		{"gwr: HTTPS_PROXY is not the address of a proxy", exitUsage, func() { t.Setenv("HTTPS_PROXY", "") }},
	} {
		if exit, got := gwrPush(t, "bundle", "--to", to); exit != c.exit || got != c.want || len(p.registry.Requests()) > 0 {
			t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
		}
		c.mend()
	}
	if exit, got := gwrPush(t, "bundle", "--to", to); exit != exitOK {
		t.Errorf("exit code %d, got %s", exit, got)
	}
}

// receiptFiles returns the receipts in a directory, and what is left of writing
// them.
func receiptFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.Contains(e.Name(), "receipt") {
			out = append(out, e.Name())
		}
	}
	return out
}

// answer puts a handler in front of the registry, which counts the requests from
// 1. The registry answers if the handler returns false.
func (p *pusher) answer(h func(w http.ResponseWriter, q *http.Request, n int) bool) {
	n := 0
	p.serve(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		n++
		if !h(w, q, n) {
			p.registry.ServeHTTP(w, q)
		}
	}))
}

func abort() { panic(http.ErrAbortHandler) }

// lost does what a request asks for and loses the answer.
func (p *pusher) lost(q *http.Request) {
	p.registry.ServeHTTP(discard{http.Header{}}, q)
	abort()
}

type discard struct{ header http.Header }

func (d discard) Header() http.Header         { return d.header }
func (d discard) Write(b []byte) (int, error) { return len(b), nil }
func (d discard) WriteHeader(int)             {}

func TestPushRegistryErrors(t *testing.T) {
	put := func(q *http.Request, tag string) bool {
		return q.Method == http.MethodPut && strings.HasSuffix(q.URL.Path, "/manifests/"+tag)
	}
	const cannot = "gwr: cannot push to " + pushTo + ": "
	const denied = cannot + "the registry answered 403 DENIED; <file> has no credentials for registry.test"
	// refuse denies the nth request with a method and nothing else. A run that
	// goes on after it would come to another end.
	refuse := func(method string, nth int) func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
		return func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
			n := 0
			return func(w http.ResponseWriter, q *http.Request, _ int) bool {
				if q.Method == method {
					n++
				}
				if q.Method != method || n != nth {
					return false
				}
				registrytest.Fail(w, http.StatusForbidden, "DENIED")
				return true
			}
		}
	}
	for _, c := range []struct {
		name   string
		answer func(p *pusher) func(http.ResponseWriter, *http.Request, int) bool
		want   string // "" is a success
		moved  bool
	}{
		{"reading the tag is refused", refuse(http.MethodGet, 1), denied, false},
		{"the config blob is refused", refuse(http.MethodPost, 1), denied, false},
		{"the layer is refused", refuse(http.MethodPost, 2), denied, false},
		{"the manifest is refused", func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
			return func(w http.ResponseWriter, q *http.Request, _ int) bool {
				if put(q, pushTag) {
					registrytest.Fail(w, http.StatusBadRequest, "MANIFEST_INVALID")
				}
				return put(q, pushTag)
			}
		}, cannot + "the registry answered 400 MANIFEST_INVALID", false},
		{"the tag of the environment is refused", func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
			return func(w http.ResponseWriter, q *http.Request, _ int) bool {
				if put(q, "prod") {
					registrytest.Fail(w, http.StatusBadRequest, "TAG_INVALID")
				}
				return put(q, "prod")
			}
		}, cannot + "the registry answered 400 TAG_INVALID", false},
		{"the answer for the immutable tag is lost", func(p *pusher) func(http.ResponseWriter, *http.Request, int) bool {
			done := false
			return func(_ http.ResponseWriter, q *http.Request, _ int) bool {
				if put(q, pushTag) && !done {
					done = true
					p.lost(q)
				}
				return false
			}
		}, "", true},
		{"the answer for the environment is lost", func(p *pusher) func(http.ResponseWriter, *http.Request, int) bool {
			done := false
			return func(_ http.ResponseWriter, q *http.Request, _ int) bool {
				if put(q, "prod") && !done {
					done = true
					p.lost(q)
				}
				return false
			}
		}, "", true},
		{"no answer for the environment", func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
			return func(_ http.ResponseWriter, q *http.Request, _ int) bool {
				if put(q, "prod") {
					abort()
				}
				return false
			}
		}, cannot + "prod may point to the bundle already: the registry closed the connection", false},
		{"no answer for the environment, then a refusal", func(*pusher) func(http.ResponseWriter, *http.Request, int) bool {
			n := 0
			return func(w http.ResponseWriter, q *http.Request, _ int) bool {
				if !put(q, "prod") {
					return false
				}
				if n++; n == 1 {
					abort()
				}
				registrytest.Fail(w, http.StatusForbidden, "DENIED")
				return true
			}
		}, denied, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPusher(t)
			b := p.bundle(t, "bundle", "core/prod", nil)
			p.answer(c.answer(p))
			exit, got := gwrPush(t, "bundle", "--to", pushTo)
			got = strings.ReplaceAll(got, filepath.Join(os.Getenv("DOCKER_CONFIG"), "config.json"), "<file>")
			want, code := c.want, exitUsage
			if want == "" {
				want, code = pushed(b, pushTag+", prod"), exitOK
			}
			if exit != code || got != want {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
			}
			if moved := p.has("prod") == b.Digest(); moved != c.moved || exists("push-receipt.json") != (code == exitOK) {
				t.Errorf("prod has moved: %t, a receipt is there: %t", moved, exists("push-receipt.json"))
			}
		})
	}
	t.Run("nobody is there", func(t *testing.T) {
		p := newPusher(t)
		p.bundle(t, "bundle", "core/prod", nil)
		if exit, got := gwrPush(t, "bundle", "--to", "registry.invalid/a"); exit != exitUsage || got != "gwr: cannot push to registry.invalid/a: no such host: registry.invalid" {
			t.Errorf("exit code %d, got %s", exit, got)
		}
	})
}

// Wherever a run ends, prod has not moved, and the next one completes it.
func TestPushAborted(t *testing.T) {
	p := newPusher(t)
	b := p.bundle(t, "bundle", "core/prod", nil)
	for n := range 10 {
		p.registry = registrytest.New()
		p.answer(func(_ http.ResponseWriter, _ *http.Request, i int) bool {
			if i > n {
				abort()
			}
			return false
		})
		want := "gwr: cannot push to " + pushTo + ": " + map[int]string{8: pushTag + " may point to the bundle already: ", 9: "prod may point to the bundle already: "}[n] + "the registry closed the connection"
		if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitUsage || got != want {
			t.Errorf("after %d requests: exit code %d, got %s, want %s", n, exit, got, want)
		}
		if p.has("prod") != "" || exists("push-receipt.json") {
			t.Errorf("after %d requests: prod is %q, a receipt is there: %t", n, p.has("prod"), exists("push-receipt.json"))
		}
		p.serve(p.registry)
		if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitOK || got != pushed(b, pushTag+", prod") || p.has("prod") != b.Digest() {
			t.Errorf("after %d requests, the next run: exit code %d, got %s", n, exit, got)
		}
		remove(t, "push-receipt.json")
	}
}

func TestPushReceipt(t *testing.T) {
	p := newPusher(t)
	b := p.bundle(t, "finance/bundle", "schedule/billing", func(m *bundle.Manifest) { m.Signature.Required = false })
	write(t, "target", "target")
	if err := os.Symlink("../target", "finance/push-receipt.json"); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	// While gwr speaks with the registry, no file of it lies there.
	var moved time.Time
	p.answer(func(_ http.ResponseWriter, q *http.Request, _ int) bool {
		if got := receiptFiles(t, "finance"); len(got) > 1 {
			t.Errorf("files of a receipt: %q", got)
		}
		if q.Method == http.MethodPut && strings.HasSuffix(q.URL.Path, "/manifests/prod") {
			moved = time.Now().Truncate(time.Second).Add(time.Second)
			time.Sleep(time.Until(moved))
		}
		return false
	})
	if exit, got := gwrPush(t, "finance/bundle", "--to", pushTo+"/billing"); exit != exitOK {
		t.Fatal(exit, got)
	}
	data, err := os.ReadFile("finance/push-receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	var r struct{ PushedAt string }
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if at, err := time.Parse("2006-01-02T15:04:05Z", r.PushedAt); err != nil || at.Before(moved) || at.After(time.Now()) {
		t.Errorf("pushedAt is %q", r.PushedAt)
	}
	want := fmt.Sprintf(`{
  "repository": "registry.test/bundles/main/billing",
  "digest": %q,
  "tags": [
    "prod-3f2c1ab9e0d4",
    "prod"
  ],
  "gateway": "main",
  "bundle": "billing",
  "environment": "prod",
  "revision": "3f2c1ab9e0d4",
  "pushedAt": %q
}
`, b.Digest(), r.PushedAt)
	if string(data) != want {
		t.Errorf("got\n%s\nwant\n%s", data, want)
	}
	if text, err := os.ReadFile("target"); string(text) != "target" {
		t.Errorf("the target of the link has %q, %v", text, err)
	}

	p.bundle(t, "finance/bundle", "core/prod", nil)
	if exit, got := gwrPush(t, "finance/bundle", "--to", pushTo); exit != exitOK {
		t.Fatal(exit, got)
	}
	if data, err = os.ReadFile("finance/push-receipt.json"); err != nil || strings.Contains(string(data), `"bundle"`) || !strings.Contains(string(data), `"repository": "registry.test/bundles/main"`) {
		t.Errorf("the receipt was not replaced: %s, %v", data, err)
	}

	// A run that moves no tag leaves the receipt of an older one.
	p.conflict(t)
	for _, args := range [][]string{{"bundle", "--to", pushTo}, {"finance/bundle", "--to", pushTo, "--hold"}} {
		if exit, got := gwrPush(t, args...); exit == exitUsage {
			t.Error(exit, got)
		}
		if after, err := os.ReadFile("finance/push-receipt.json"); err != nil || !bytes.Equal(after, data) || exists("push-receipt.json") {
			t.Errorf("%s: the receipt changed: %s, %v", args, after, err)
		}
	}

	// The layout is the working directory.
	remove(t, "finance/push-receipt.json")
	p.registry = registrytest.New()
	p.serve(p.registry)
	t.Chdir("finance/bundle")
	if exit, got := gwrPush(t, ".", "--to", pushTo); exit != exitOK || !exists("../push-receipt.json") || exists("push-receipt.json") {
		t.Errorf("exit code %d, got %s", exit, got)
	}
}

// Something else takes the place of the receipt during the run.
func TestPushReceiptTaken(t *testing.T) {
	p := newPusher(t)
	b := p.bundle(t, "one/bundle", "core/prod", nil)
	p.answer(func(_ http.ResponseWriter, q *http.Request, _ int) bool {
		if q.Method == http.MethodPut {
			write(t, "one/push-receipt.json/x", "")
		}
		return false
	})
	const want = "gwr: prod points to the bundle now, but one/push-receipt.json cannot be written: "
	exit, got := gwrPush(t, "one/bundle", "--to", pushTo)
	if reason, ok := strings.CutPrefix(got, want); exit != exitUsage || !ok || strings.Contains(reason, "receipt") || p.has("prod") != b.Digest() {
		t.Errorf("exit code %d, got %s", exit, got)
	}
	if left := receiptFiles(t, "one"); len(left) != 1 {
		t.Errorf("files of a receipt are left: %q", left)
	}
}

func TestPushReceiptDenied(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("no permission is missing")
	}
	p := newPusher(t)
	b := p.bundle(t, "one/bundle", "core/prod", nil)
	mode := func(m fs.FileMode) {
		if err := os.Chmod("one", m); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { mode(0o755) })
	mode(0o555)
	if exit, got := gwrPush(t, "one/bundle", "--to", pushTo); exit != exitUsage || got != "gwr: cannot write one/push-receipt.json: permission denied" || len(p.registry.Requests()) > 0 {
		t.Errorf("exit code %d, got %s", exit, got)
	}
	if exit, got := gwrPush(t, "one/bundle", "--to", pushTo, "--hold"); exit != exitOK {
		t.Errorf("--hold writes no receipt: exit code %d, got %s", exit, got)
	}
	// The permission goes away during the run.
	mode(0o755)
	p.answer(func(_ http.ResponseWriter, q *http.Request, _ int) bool {
		if q.Method == http.MethodPut {
			mode(0o555)
		}
		return false
	})
	if exit, got := gwrPush(t, "one/bundle", "--to", pushTo); exit != exitUsage || got != "gwr: prod points to the bundle now, but one/push-receipt.json cannot be written: permission denied" || p.has("prod") != b.Digest() {
		t.Errorf("exit code %d, got %s", exit, got)
	}
}

// A run may take 10 minutes.
func TestPushLimit(t *testing.T) {
	p := newPusher(t)
	p.bundle(t, "bundle", "core/prod", nil)
	p.answer(func(_ http.ResponseWriter, _ *http.Request, n int) bool {
		if n == 1 {
			abort()
		}
		return false
	})
	wait, waits := registry.Testing.Sleep, 0
	registry.Testing.Sleep = func(ctx context.Context, d time.Duration) error {
		waits++
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 10*time.Minute || time.Until(end) < 9*time.Minute {
			t.Errorf("the run ends at %v", end)
		}
		return wait(ctx, d)
	}
	if exit, got := gwrPush(t, "bundle", "--to", pushTo); exit != exitOK || waits != 1 {
		t.Errorf("exit code %d after %d waits, got %s", exit, waits, got)
	}
}

func TestPushOutput(t *testing.T) {
	p := newPusher(t)
	b := p.bundle(t, "bundle", "core/prod", nil)
	for format, want := range map[string]string{
		"json":  fmt.Sprintf("{\n  \"findings\": [],\n  \"summary\": {\n    \"errors\": 0,\n    \"warnings\": 0,\n    \"files\": 1\n  },\n  \"digest\": %q,\n  \"tags\": [\n    \"prod-3f2c1ab9e0d4\",\n    \"prod\"\n  ]\n}\n", b.Digest()),
		"junit": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<testsuite name=\"gwr push\" tests=\"1\" failures=\"0\">\n  <testcase name=\"bundle\" classname=\"gwr push\"/>\n</testsuite>\n",
	} {
		if exit, got := gwrPush(t, "bundle", "--to", pushTo, "--format", format); exit != exitOK || got != want {
			t.Errorf("%s: exit code %d, got\n%s\nwant\n%s", format, exit, got, want)
		}
	}

	// Without a reader the tags and the receipt stay.
	p.registry = registrytest.New()
	p.serve(p.registry)
	remove(t, "push-receipt.json")
	var stderr bytes.Buffer
	if exit := run([]string{"push", "bundle", "--to", pushTo}, strings.NewReader(""), fullWriter{}, &stderr); exit != exitUsage || stderr.String() != "gwr: no space\n" {
		t.Errorf("exit code %d, %q", exit, stderr.String())
	}
	if p.has("prod") != b.Digest() || !exists("push-receipt.json") {
		t.Error("the tag or the receipt is gone")
	}
}
