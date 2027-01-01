package agent

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/symplegate/symplegate/internal/agent/apply"
	"github.com/symplegate/symplegate/internal/agent/config"
	"github.com/symplegate/symplegate/internal/agent/envoy"
	"github.com/symplegate/symplegate/internal/agent/envoy/envoytest"
	"github.com/symplegate/symplegate/internal/agent/state"
	"github.com/symplegate/symplegate/internal/agent/status"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
	"github.com/symplegate/symplegate/internal/bundle/sign/signtest"
	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
	"github.com/symplegate/symplegate/internal/secrets"
)

// pod is an agent next to an Envoy, with a registry and Vault. It lives in a
// bubble of synctest, whose clock begins at midnight on 2000-01-01.
type pod struct {
	t      *testing.T
	root   string
	config map[string]any

	registry *registrytest.Registry
	// mu guards what the test changes while others read it.
	mu sync.Mutex
	// fault and store answer in place of the registry and of Vault if they return
	// true. values are the secrets in Vault by their path, each beginning with
	// "leak-". The agent calls wrote after every write.
	fault, store func(w http.ResponseWriter, q *http.Request) bool
	values       map[string]string
	wrote        func(path string)
	// asked are the requests to the registry, and reads the paths read in Vault.
	asked []time.Time
	reads []string
	// credential changes the credentials of a bundle that the test makes.
	credential func(c *bundle.Credential)

	socket *envoytest.Envoy
	envoy  *envoytest.XDS
	// outside calls a function outside of the bubble, in which a goroutine that
	// waits for a socket would hold up the clock.
	outside func(func())

	log   *buffer
	agent *Agent
	loop  *loop
	// cancel tells the agent to end, and end waits for it, too.
	cancel, end func()
}

const repository = "gateway/bundles/main"

func (p *pod) set(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

// take returns what p keeps in a field since the last call.
func take[T any](p *pod, field *[]T) (out []T) {
	p.set(func() { out, *field = *field, nil })
	return out
}

// secret changes the value of a credential in Vault. "" removes it.
func (p *pod) secret(path, value string) {
	p.set(func() {
		if p.values[path] = value; value == "" {
			delete(p.values, path)
		}
	})
}

// seal lets every request to Vault fail, or none.
func (p *pod) seal(sealed bool) {
	p.set(func() {
		if p.store = nil; sealed {
			p.store = func(w http.ResponseWriter, _ *http.Request) bool {
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, `{"errors":["Vault is sealed"]}`)
				return true
			}
		}
	})
}

// inPod runs a test in a pod in which nothing runs yet.
func inPod(t *testing.T, f func(p *pod)) {
	t.Helper()
	p := &pod{root: t.TempDir(), socket: envoytest.New(t), registry: registrytest.New(), values: map[string]string{"secret": "leak-1"}, log: &buffer{}}
	p.envoy = p.socket.ReadFiles(p.root + apply.Generated)
	jobs, done := make(chan func()), make(chan struct{})
	go func() {
		defer close(done) // also if a function ends the test
		for f := range jobs {
			f()
			done <- struct{}{}
		}
	}()
	defer close(jobs)
	p.outside = func(f func()) {
		jobs <- f
		if _, ok := <-done; !ok {
			p.t.FailNow()
		}
	}
	if err := os.MkdirAll(p.root+filepath.Dir(tokenFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.root+tokenFile, []byte("leak-jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.config = map[string]any{
		"gateway": "main", "environment": "prod", "envoy": map[string]any{"version": "1.40.2"},
		"bundle":      map[string]any{"repository": "registry.test/" + repository},
		"registry":    map[string]any{"allowedSources": []any{"registry.test/gateway"}},
		"secretStore": map[string]any{"type": "vault", "address": "https://vault.test:8200", "pathPrefix": "kv/gateway", "auth": map[string]any{"method": "kubernetes", "mount": "kubernetes", "role": "agent"}},
	}
	synctest.Test(t, func(t *testing.T) {
		p.t = t
		net := registrytest.NewNet(t)
		secrets.Testing.Dial = registry.Testing.Dial
		defer func() { secrets.Testing.Dial = nil }()
		net.Serve("registry.test:443", net.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			var fault func(http.ResponseWriter, *http.Request) bool
			p.set(func() { p.asked, fault = append(p.asked, time.Now()), p.fault })
			if fault == nil || !fault(w, q) {
				p.registry.ServeHTTP(w, q)
			}
		}))
		net.Serve("vault.test:8200", net.Trusted, http.HandlerFunc(p.vault))
		defer p.stop()
		f(p)
	})
}

func (p *pod) vault(w http.ResponseWriter, q *http.Request) {
	path := strings.TrimPrefix(q.URL.Path, "/v1/kv/data/gateway/")
	if version := q.URL.Query().Get("version"); version != "" {
		path += "@" + version
	}
	var value string
	var store func(http.ResponseWriter, *http.Request) bool
	p.set(func() {
		value, store = p.values[path], p.store
		if q.Method == http.MethodGet {
			p.reads = append(p.reads, path)
		}
	})
	switch {
	case store != nil && store(w, q):
	case q.Method == http.MethodPost:
		fmt.Fprint(w, `{"auth":{"client_token":"leak-token","lease_duration":3600}}`)
	case value == "":
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"errors":[]}`)
	case value[0] == '{':
		fmt.Fprintf(w, `{"data":{"data":%s,"metadata":{"version":1}}}`, value)
	default:
		fmt.Fprintf(w, `{"data":{"data":{"value":%q},"metadata":{"version":1}}}`, value)
	}
}

// start starts an agent, which knows of an earlier one only what lies on the disk.
func (p *pod) start() {
	p.t.Helper()
	text, err := json.Marshal(p.config)
	if err != nil {
		p.t.Fatal(err)
	}
	c, err := config.Read(string(text))
	if err != nil {
		p.t.Fatal(err)
	}
	p.log = &buffer{}
	report := status.NewReporter(p.log, time.Now, status.NewMetrics("0.3.0", "1", "1.40.2"))
	p.agent = &Agent{config: c, bootstrap: "node: {}\n", report: report, envoy: envoy.New(p.socket.Socket), syncs: make(chan struct{}, 1)}
	report.SetStatus(p.agent.first("0.3.0"))
	if p.loop, err = p.agent.newLoop("0.3.0", p.root); err != nil {
		p.t.Fatal(err)
	}
	_, _ = p.loop.engine.Bootstrap(p.agent.bootstrap) // a test can take away the right to write
	p.loop.engine.After = func(path string) {
		var wrote func(string)
		if p.set(func() { wrote = p.wrote }); wrote != nil {
			wrote(path)
		}
	}
	ctx, cancel := context.WithCancel(p.t.Context())
	over := make(chan struct{})
	go func() {
		defer close(over)
		p.loop.run(ctx, p.root)
	}()
	p.cancel = cancel
	p.end = func() { cancel(); <-over }
}

// stop ends the agent.
func (p *pod) stop() {
	if p.end != nil {
		p.end()
		p.end = nil
		p.tight()
	}
}

// tight checks that nothing that the agent says or keeps holds a value of the
// secret store, its token or that of the agent (spec 004, acceptance criterion 14).
func (p *pod) tight() {
	p.t.Helper()
	texts := map[string]string{"the log": p.log.String()}
	for _, path := range []string{"/status", "/metrics", "/ready", "/envoy/ready"} {
		texts[path] = get(p.agent.endpoints(), path).Body.String()
	}
	for path, data := range tree(p.t, p.root, state.Dir) {
		texts[path] = string(data)
	}
	for where, text := range texts {
		if strings.Contains(text, "leak-") {
			p.t.Errorf("%s holds a value:\n%s", where, text)
		}
	}
}

// tree returns the files below a directory by their path from root.
func tree(t *testing.T, root, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

func (p *pod) wait(d time.Duration) { time.Sleep(d); synctest.Wait() }

// envoyStarts lets the kubelet start Envoy.
func (p *pod) envoyStarts() {
	p.outside(func() {
		p.envoy.Start(p.t)
	})
	now := time.Now()
	if err := os.Chtimes(p.socket.Socket, now, now); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pod) envoyEnds() { p.outside(p.envoy.Stop) }

// push puts a bundle with a slice for every world behind the tag prod. Slice i
// begins i days after the start of the test. It returns the digest.
func (p *pod) push(worlds ...envoytest.World) string {
	p.t.Helper()
	return p.pushWith(nil, worlds...)
}

func (p *pod) pushWith(change func(m *bundle.Manifest, files map[string][]byte), worlds ...envoytest.World) string {
	p.t.Helper()
	last := worlds[0].Files(p.t)
	files := maps.Clone(last)
	m := &bundle.Manifest{
		FormatVersion: 1, Gateway: "main", Environment: "prod", ReferenceTime: "2000-01-01T00:00:00Z",
		Generator: bundle.Generator{Name: "spg"}, Agent: bundle.Agent{MinVersion: "0.1.0"}, Envoy: bundle.Envoy{Version: "1.40.0"},
	}
	list := func(prefix string, paths []string) (out []bundle.File) {
		for _, path := range paths {
			out = append(out, bundle.File{Path: prefix + path, Type: bundle.TypeOf(prefix + path), SHA256: bundle.Digest(files[prefix+path])})
		}
		return out
	}
	for i, w := range worlds {
		next := w.Files(p.t)
		changed, removed := bundle.Diff(last, next)
		if i > 0 {
			prefix := bundle.Prefix(i)
			for _, path := range changed {
				files[prefix+path] = next[path]
			}
			m.Schedule = append(m.Schedule, bundle.Entry{Slice: i, At: fmt.Sprintf("2000-01-%02dT00:00:00Z", i+1), Files: list(prefix, changed), Remove: removed})
		}
		last = next
	}
	if change != nil {
		change(m, files)
	}
	places := bundle.Places(files)
	for _, id := range slices.Sorted(maps.Keys(places)) {
		c := bundle.Credential{ID: id, Path: id, Format: bundle.FormatString, Files: places[id]}
		if p.credential != nil {
			p.credential(&c)
		}
		m.Credentials = append(m.Credentials, c)
	}
	m.Files = list("", slices.Sorted(func(yield func(string) bool) {
		for path := range files {
			if !strings.HasPrefix(path, "schedule/") && !yield(path) {
				return
			}
		}
	}))
	m.Revision = bundle.Digest([]byte(fmt.Sprint(m.Files, m.Schedule)))[:12]
	b, err := ocilayout.Pack(m, files)
	if err != nil {
		p.t.Fatal(err)
	}
	p.registry.PutBlob(repository, b.Config)
	p.registry.PutBlob(repository, b.Layer)
	p.registry.Put(repository, "prod", ocilayout.ManifestType, b.Manifest)
	return registry.Digest(b.Manifest)
}

// runs checks that Envoy answers for exactly the hosts of a world, each with its
// backend.
func (p *pod) runs(w envoytest.World) {
	p.t.Helper()
	p.envoy.Sync()
	all := envoytest.World{"one": {"one.test": ""}, "two": {"two.test": ""}, "three": {"three.test": ""}}
	maps.Copy(all, w)
	for host := range all.Hosts() {
		want := ""
		for _, hosts := range w {
			if backend := hosts[host]; backend != "" {
				want = "upstream---" + backend
			}
		}
		if got, fault := p.envoy.Request(host); got != want {
			p.t.Errorf("%s goes to %q (%s), want %q", host, got, fault, want)
		}
	}
}

// status returns the answer of /status.
func (p *pod) status() *status.Status {
	p.t.Helper()
	w := get(p.agent.endpoints(), "/status")
	s := &status.Status{}
	if err := json.Unmarshal(w.Body.Bytes(), s, json.RejectUnknownMembers(true)); err != nil || w.Header().Get("Content-Type") != "application/json" {
		p.t.Fatal(err, w.Body, w.Header())
	}
	return s
}

// synced checks which bundle and slice is applied, and whether that is the one
// that should be.
func (p *pod) synced(digest string, slice int, in bool) {
	p.t.Helper()
	s := p.status()
	switch {
	case digest == "" && s.Applied == nil && s.InSync == in:
	case s.Applied == nil:
		p.t.Fatalf("want %s, slice %d, got nothing\n%s", digest, slice, p.log)
	case s.Applied.Digest != digest, s.Applied.Slice.Index != slice, s.InSync != in:
		p.t.Errorf("want %s, slice %d, in sync: %t, got %+v\n%s", digest, slice, in, s, p.log)
	}
}

func (p *pod) metric(line string) {
	p.t.Helper()
	if body := get(p.agent.endpoints(), "/metrics").Body.String(); !strings.Contains(body, "\nspg_agent_"+line+"\n") {
		p.t.Errorf("no metric %q in\n%s", line, body)
	}
}

func (p *pod) ready(want bool) {
	p.t.Helper()
	if got := get(p.agent.endpoints(), "/ready").Code == http.StatusOK; got != want {
		p.t.Errorf("/ready: %t, want %t", got, want)
	}
}

func (p *pod) sync() int {
	w := request(p.agent.endpoints(), http.MethodPost, "/sync")
	synctest.Wait()
	return w.Code
}

// problems returns the codes in the log since the last call.
func (p *pod) problems() []string {
	p.t.Helper()
	var out []string
	log := p.log.take()
	if strings.Contains(log, "leak-") {
		p.t.Errorf("the log holds a value:\n%s", log)
	}
	for line := range strings.Lines(log) {
		var l struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			p.t.Fatal(err)
		}
		if l.Code != "" {
			out = append(out, l.Code)
		}
	}
	return out
}

func (p *pod) reported(want ...string) {
	p.t.Helper()
	log := p.log.String()
	if got := p.problems(); !slices.Equal(got, want) {
		p.t.Errorf("problems %q, want %q\n%s", got, want, log)
	}
}

// says checks that a line of the log holds some texts.
func (p *pod) says(texts ...string) {
	p.t.Helper()
	log := p.log.String()
	for line := range strings.Lines(log) {
		if !slices.ContainsFunc(texts, func(text string) bool { return !strings.Contains(line, text) }) {
			return
		}
	}
	p.t.Errorf("no line has %q:\n%s", texts, log)
}

// files returns when each file for Envoy was written.
func (p *pod) files() map[string]os.FileInfo {
	p.t.Helper()
	out := map[string]os.FileInfo{}
	err := filepath.Walk(p.root+apply.Generated, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			out[strings.TrimPrefix(path, p.root+apply.Generated+"/")] = info
		}
		return err
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return out
}

// changed returns the files that were written or removed since.
func (p *pod) changed(since map[string]os.FileInfo) []string {
	p.t.Helper()
	now := p.files()
	var out []string
	for path := range now {
		// A file system can give a new file the number of one that is gone.
		if since[path] == nil || !os.SameFile(now[path], since[path]) || !now[path].ModTime().Equal(since[path].ModTime()) {
			out = append(out, path)
		}
	}
	for path := range since {
		if now[path] == nil {
			out = append(out, "-"+path)
		}
	}
	slices.Sort(out)
	return out
}

var (
	first  = envoytest.World{"one": {"one.test": "a", "two.test": "tls-1"}}
	second = envoytest.World{"one": {"one.test": "b"}, "three": {"three.test": "tls-1"}}
)

// running starts an agent and an Envoy with a bundle.
func (p *pod) running(worlds ...envoytest.World) string {
	p.t.Helper()
	digest := p.push(worlds...)
	p.start()
	p.wait(time.Second)
	p.ready(true)
	p.envoyStarts()
	p.wait(2 * time.Second)
	p.synced(digest, 0, true)
	p.runs(worlds[0])
	p.reported()
	return digest
}

func TestFirstStart(t *testing.T) {
	inPod(t, func(p *pod) {
		p.start()
		p.wait(5 * time.Minute)
		p.ready(false)
		if got := p.problems(); len(got) < 13 || len(got) > 16 || slices.Compact(got)[0] != "AGENT_REGISTRY" {
			t.Errorf("problems %q", got)
		}
		if s := p.status(); s.Desired != nil || s.Applied != nil || s.InSync || s.LastError.Code != "AGENT_REGISTRY" || s.Gateway != "main" || s.Agent.Version != "0.3.0" || !slices.Equal(s.Agent.Formats, []int{1}) {
			t.Errorf("%+v", s)
		}
		digest := p.push(first, second)
		p.wait(35 * time.Second)
		p.ready(true)
		p.synced("", 0, false)
		if s := p.status(); s.Desired == nil || s.Desired.Digest != digest || s.Desired.Revision == "" {
			t.Errorf("%+v", s.Desired)
		}
		if code := get(p.agent.endpoints(), "/envoy/ready").Code; code != http.StatusServiceUnavailable {
			t.Error(code)
		}

		p.envoyStarts()
		before := time.Now()
		p.wait(2 * time.Second)
		p.reported()
		p.synced(digest, 0, true)
		p.runs(first)
		s := p.status()
		if !s.Envoy.Live || !s.Envoy.Confirmed || s.Envoy.Version != "1.40.2" || s.Credentials.Total != 1 || len(s.Credentials.Missing) != 0 ||
			s.NextSlice == nil || s.NextSlice.Index != 1 || !s.NextSlice.From.Equal(time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC)) ||
			s.Applied.At.After(before) || before.Sub(s.Applied.At) > 36*time.Second {
			t.Errorf("%+v", s)
		}
		p.metric("in_sync 1")
		p.metric(`apply_total{result="applied"} 1`)
		p.metric("slice 0")
		p.metric("next_slice_timestamp_seconds 9.467712e+08")
		p.metric(fmt.Sprintf(`bundle_info{digest="%s",revision="%s",state="applied"} 1`, digest, s.Applied.Revision))
		if code := get(p.agent.endpoints(), "/envoy/ready").Code; code != http.StatusOK {
			t.Error(code)
		}
	})
}

func TestNextBundle(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		files := p.files()
		p.registry.Requests()
		p.wait(time.Hour)
		p.synced(old, 0, true)
		// A poll is one HEAD, and nothing else is written.
		if polls := p.registry.Requests(); len(polls) < 115 || len(polls) > 125 {
			t.Errorf("%d polls in an hour: %q", len(polls), polls[:min(len(polls), 9)])
		}
		if got := p.changed(files); got != nil {
			t.Errorf("written: %q", got)
		}

		p.set(func() {
			p.wrote = func(path string) {
				if !p.agent.changing.Load() {
					t.Errorf("%s is no change", path)
				}
			}
		})
		next := p.push(second)
		p.sync()
		p.wait(29 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
		if !strings.Contains(p.file("cds.yaml"), "upstream---a") {
			t.Error("stage 5 came too early")
		}
		p.envoy.Drained()
		p.wait(4 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
		if got := slices.Sorted(maps.Keys(p.files())); !slices.Equal(got, []string{"bootstrap.yaml", "cds.yaml", "lds.yaml", "rds/one.yaml", "rds/spg---ingress.yaml", "rds/three.yaml", "sds/tls-1.yaml"}) {
			t.Errorf("files %q", got)
		}
		if strings.Contains(p.file("cds.yaml"), "upstream---a") {
			t.Error("stage 5 did not come")
		}
		p.reported()

		// The parts of the bundle before last go with the next one.
		p.push(envoytest.World{"one": {"one.test": "tls-2"}})
		p.wait(2 * time.Minute)
		if parts, _ := os.ReadDir(p.root + state.Dir + "/blobs/sha256"); len(parts) != 6 {
			t.Errorf("%d parts", len(parts))
		}
	})
}

func TestSlices(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 10*time.Second)
		digest := p.running(first, second, first)
		p.wait(6*time.Second + 900*time.Millisecond)
		p.synced(digest, 0, true)
		p.wait(3 * time.Second)
		p.synced(digest, 1, true)
		p.runs(second)
		p.metric("slice 1")
		p.metric("slice_from_timestamp_seconds 9.467712e+08")
		p.metric("next_slice_timestamp_seconds 9.468576e+08")
		p.metric(`apply_total{result="applied"} 2`)
		p.reported()

		// The agent does not run at the next boundary, and the registry is gone.
		p.stop()
		time.Sleep(24 * time.Hour)
		p.registryGone()
		p.start()
		p.wait(2 * time.Second)
		p.synced(digest, 2, false)
		p.runs(first)
		if s := p.status(); s.NextSlice != nil || s.Desired != nil {
			t.Errorf("%+v", s)
		}
		p.set(func() { p.fault = nil })
		p.sync()
		p.wait(2 * time.Second)
		p.synced(digest, 2, true)
	})
}

// Envoy takes a slice or a bundle that it has refused only with other values.
func TestSliceRefused(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 10*time.Second)
		bad := envoytest.World{"one": {"one.test": "tls-2"}}
		digest := p.running(first, bad)
		p.envoy.Refuse(func(name string, r map[string]any) bool { return r["key"] == "leak-1" && name == "tls-2" })
		p.wait(12 * time.Second)
		p.synced(digest, 0, false)
		p.runs(first)
		p.says(`"slice":"1"`)
		p.reported("AGENT_SLICE_REJECTED")
		p.metric(`apply_total{result="rejected"} 1`)
		p.metric("slice 0")
		before := p.files()
		p.wait(time.Hour)
		p.synced(digest, 0, false)
		p.reported()
		if got := p.changed(before); !slices.Equal(got, []string{"-sds/tls-2.yaml"}) { // stage 5
			t.Errorf("written: %q", got)
		}

		p.secret("secret", "leak-2")
		p.sync()
		p.wait(5 * time.Second)
		p.synced(digest, 1, true)
		p.runs(bad)
		p.reported()
	})
}

// The log says what the agent has done, and a metric how long it took.
func TestSays(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		digest := p.push(first, second)
		p.start()
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.says("the agent has applied the bundle", digest, `"slice":"0"`)
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(5 * time.Second)
		p.says("the agent has applied new values of credentials")
		p.wait(time.Minute)
		p.says("the agent has applied the time slice", `"slice":"1"`)
		digest = p.push(first)
		p.wait(40 * time.Second)
		p.says("the agent has applied the bundle", digest)
		p.metric("apply_duration_seconds_count 4")
		p.reported()
	})
}

func TestBundleRefused(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		bad := envoytest.World{"one": {"one.test": "tls-2"}}
		p.envoy.Refuse(func(name string, r map[string]any) bool { return r["key"] == "leak-1" && name == "tls-2" })
		next := p.push(bad)
		p.wait(40 * time.Second)
		p.synced(old, 0, false)
		p.runs(first)
		p.reported("AGENT_ENVOY_REJECTED")
		p.metric(`apply_total{result="rejected"} 1`)
		if s := p.status(); s.Desired.Digest != next || s.Desired.Revision == "" || s.LastError.Code != "AGENT_ENVOY_REJECTED" {
			t.Errorf("%+v", s)
		}
		p.wait(time.Hour)
		before := p.files()
		p.wait(time.Hour)
		p.sync()
		p.wait(time.Minute)

		// A restart does not make the agent forget.
		p.stop()
		p.start()
		p.wait(time.Hour)
		p.reported("AGENT_ENVOY_REJECTED")
		p.synced(old, 0, false)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}

		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		p.synced(next, 0, true)
		p.runs(bad)
		p.reported()

		// The tag goes back.
		if got := p.push(first); got != old {
			t.Fatal(got)
		}
		p.wait(40 * time.Second)
		p.synced(old, 0, true)
		p.runs(first)
	})
}

func TestRotation(t *testing.T) {
	inPod(t, func(p *pod) {
		w := envoytest.World{"one": {"one.test": "tls-1", "two.test": "b"}}
		digest := p.running(w)
		before := p.files()
		p.wait(20 * time.Minute)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		at := p.status().Applied.At
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		if got := p.changed(before); !slices.Equal(got, []string{"sds/tls-1.yaml"}) {
			t.Errorf("written: %q", got)
		}
		if got := p.envoy.Subs()["sds/tls-1.yaml"].Resources["tls-1"]["key"]; got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		p.synced(digest, 0, true)
		if s := p.status(); !s.Applied.At.Equal(at) {
			t.Errorf("the time of the bundle became %s", s.Applied.At)
		}
		p.reported()

		// Without a value, the old one stays.
		before = p.files()
		p.secret("secret", "")
		p.wait(34 * time.Minute)
		p.synced(digest, 0, true)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		if got := p.problems(); len(got) < 2 || slices.Compact(got)[0] != "AGENT_CREDENTIAL_MISSING" {
			t.Errorf("problems %q", got)
		}
		if s := p.status(); !slices.Equal(s.Credentials.Missing, []string{"secret"}) {
			t.Errorf("%+v", s.Credentials)
		}
		p.metric("credentials_missing 1")

		// The store does not answer: the agent asks less and less often.
		p.secret("secret", "leak-3")
		p.seal(true)
		p.sync()
		p.wait(time.Hour)
		if got := p.problems(); len(got) < 18 || len(got) > 24 || slices.Compact(got)[0] != "AGENT_SECRET_STORE" {
			t.Errorf("%d problems %q", len(got), slices.Compact(got))
		}
		p.seal(false)
		p.wait(6 * time.Minute)
		p.synced(digest, 0, true)
		if got := p.envoy.Subs()["sds/tls-1.yaml"].Resources["tls-1"]["key"]; got != "leak-3" {
			t.Errorf("Envoy has %q", got)
		}
		if s := p.status(); len(s.Credentials.Missing) != 0 {
			t.Errorf("%+v", s.Credentials)
		}
	})
}

// A new bundle without a value for a credential waits for it.
func TestValueComesLater(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(envoytest.World{"one": {"one.test": "a"}})
		p.secret("secret", "")
		next := p.push(first)
		p.wait(10 * time.Minute)
		p.synced(old, 0, false)
		p.reported("AGENT_CREDENTIAL_MISSING")
		p.metric(`apply_total{result="refused"} 1`)
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(3 * time.Second)
		p.synced(next, 0, true)
		p.runs(first)
	})
}

func TestSync(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		next := p.push(second)
		take(p, &p.reads)
		if code := p.sync(); code != http.StatusAccepted {
			t.Error(code)
		}
		p.wait(4900 * time.Millisecond)
		p.synced(next, 0, true)
		if take(p, &p.reads) == nil {
			t.Error("no value was read")
		}
		if code := p.sync(); code != http.StatusTooManyRequests {
			t.Error(code)
		}
		p.wait(100 * time.Millisecond)
		if code := p.sync(); code != http.StatusAccepted {
			t.Error(code)
		}
		if code := get(p.agent.endpoints(), "/sync").Code; code != http.StatusMethodNotAllowed {
			t.Error(code)
		}
	})
}

// Secrets that stay the same unpack no bundle: the loader can unpack another one
// at the same time, and there is no memory for two (spec 004, Memory).
func TestSameSecretsUnpackNothing(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(envoytest.World{"one": {"one.test": "tls-1"}})
		blobs := p.root + state.Dir + "/blobs"
		if err := os.Rename(blobs, blobs+"-away"); err != nil {
			t.Fatal(err)
		}
		take(p, &p.reads)
		p.sync()
		p.wait(4 * time.Second)
		if take(p, &p.reads) == nil {
			t.Error("no value was read")
		}
		p.reported()
		if err := os.Rename(blobs+"-away", blobs); err != nil {
			t.Fatal(err)
		}
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		p.synced(digest, 0, true)
		p.reported()
		if got := p.envoy.Subs()["sds/tls-1.yaml"].Resources["tls-1"]["key"]; got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// POST /sync during a request to Vault asks again after it.
func TestSyncDuringARead(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.set(func() {
			p.store = func(_ http.ResponseWriter, q *http.Request) bool {
				p.set(func() { p.store = nil })
				select {
				case <-time.After(7 * time.Second):
				case <-q.Context().Done():
				}
				return false
			}
		})
		p.sync()
		p.wait(5 * time.Second)
		p.sync()
		take(p, &p.reads)
		p.wait(4 * time.Second)
		if got := take(p, &p.reads); len(got) != 1 {
			t.Errorf("read: %q", got)
		}
	})
}

// The registry decides when it is asked again, also after POST /sync.
func TestThrottled(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		take(p, &p.asked)
		p.set(func() {
			p.fault = func(w http.ResponseWriter, _ *http.Request) bool {
				w.Header().Set("Retry-After", "100")
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			}
		})
		p.wait(40 * time.Second)
		asked := take(p, &p.asked)
		if len(asked) != 1 {
			t.Fatalf("%d requests", len(asked))
		}
		p.sync()
		p.wait(time.Until(asked[0].Add(99 * time.Second)))
		if asked := take(p, &p.asked); asked != nil {
			t.Errorf("%d requests", len(asked))
		}
		p.wait(3 * time.Second)
		if asked := take(p, &p.asked); len(asked) != 1 {
			t.Errorf("%d requests", len(asked))
		}
		p.reported("AGENT_REGISTRY", "AGENT_REGISTRY")
		p.metric("registry_throttled_total 2")
		p.metric("in_sync 1")
		p.synced(digest, 0, true)

		// Without such a wish it comes less and less often.
		p.registryGone()
		p.wait(time.Hour)
		if asked := take(p, &p.asked); len(asked) < 11 || len(asked) > 16 {
			t.Errorf("%d requests", len(asked))
		}
	})
}

func TestAgentRestarts(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		before, at := p.files(), p.status().Applied.At
		p.registryGone()
		p.seal(true)
		p.stop()
		p.start()
		p.wait(0)
		p.ready(true) // Envoy serves
		if s := p.status(); s.Applied == nil || s.Applied.Digest != digest || !s.Applied.At.Equal(at) || !s.Envoy.Confirmed || s.InSync {
			t.Errorf("%+v", s)
		}
		if code := get(p.agent.endpoints(), "/envoy/ready").Code; code != http.StatusOK {
			t.Error(code)
		}
		p.wait(time.Minute)
		if got := slices.Compact(slices.Sorted(slices.Values(p.problems()))); !slices.Equal(got, []string{"AGENT_REGISTRY", "AGENT_SECRET_STORE"}) {
			t.Errorf("problems %q", got)
		}
		p.set(func() { p.fault = nil })
		p.wait(6 * time.Minute)
		p.synced(digest, 0, true) // the files need no value
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}

		// The container of Envoy starts, too, and waits for the agent, but not for
		// the registry.
		p.registryGone()
		p.stop()
		p.envoyEnds()
		p.start()
		p.wait(time.Second)
		p.ready(true)
		p.set(func() { p.fault = nil })
		p.wait(time.Minute)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
		p.runs(first)

		// A file is gone, and its value is in the store.
		p.stop()
		p.envoyEnds()
		if err := os.Remove(p.root + apply.Generated + "/sds/tls-1.yaml"); err != nil {
			t.Fatal(err)
		}
		p.start()
		p.wait(time.Minute)
		p.ready(false)
		p.seal(false)
		p.sync()
		p.wait(6 * time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
		p.runs(first)
		if got := p.problems(); !slices.Contains(got, "AGENT_DRIFT") {
			t.Errorf("problems %q", got)
		}
	})
}

// While the store does not answer, a boundary has to wait: the agent could not
// go back to files whose values it does not know.
func TestBoundaryWithoutStore(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		digest := p.running(first, second)
		p.seal(true)
		p.stop()
		p.start()
		p.wait(10 * time.Minute)
		p.synced(digest, 0, false)
		p.runs(first)
		p.seal(false)
		p.wait(6 * time.Minute)
		p.synced(digest, 1, true)
		p.runs(second)
	})
}

// Whenever the agent stops during a change, the next one brings it to its end.
func TestStopped(t *testing.T) {
	said := 0
	for stop, over := 1, false; !over; stop++ {
		inPod(t, func(p *pod) {
			p.running(first)
			next := p.push(second)
			writes := 0
			p.set(func() {
				p.wrote = func(string) {
					if writes++; writes == stop {
						p.cancel()
					}
				}
			})
			p.wait(5 * time.Minute)
			if over = writes < stop; over {
				if stop < 7 {
					t.Errorf("only %d writes", writes)
				}
				return
			}
			p.start()
			p.wait(2 * time.Second)
			p.ready(true)
			p.synced(next, 0, true)
			p.runs(second)
			if strings.Contains(p.log.String(), `"level":"info","message":"a change was stopped before its end; the agent writes back what differs from its state: envoy/`) {
				said++
			}
			p.reported()
		})
	}
	if said == 0 {
		t.Error("no log says that a change was stopped")
	}
}

// file returns a file for Envoy.
func (p *pod) file(path string) string {
	p.t.Helper()
	data, err := os.ReadFile(p.root + apply.Generated + "/" + path)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(data)
}

// edit changes a file for Envoy by hand.
func (p *pod) edit(path, content string) {
	p.t.Helper()
	if err := os.WriteFile(p.root+apply.Generated+"/"+path, []byte(content), 0o640); err != nil {
		p.t.Fatal(err)
	}
}

func TestDrift(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		p.wait(2 * time.Minute)
		for _, path := range []string{"rds/one.yaml", "rds/one.yaml", "bootstrap.yaml", "bootstrap.yaml"} { // each time is reported
			p.edit(path, "x")
			before := p.files()
			p.wait(68 * time.Second)
			p.synced(digest, 0, true)
			p.runs(first)
			p.says(`"level":"warning"`, "AGENT_DRIFT", ": envoy/"+path+`"`)
			p.reported("AGENT_DRIFT")
			if got := p.changed(before); !slices.Equal(got, []string{path}) {
				t.Errorf("written: %q", got)
			}
		}
		if got, err := os.ReadFile(p.root + apply.Generated + "/bootstrap.yaml"); string(got) != p.agent.bootstrap {
			t.Errorf("bootstrap %q, %v", got, err)
		}
		if err := os.Remove(p.root + apply.Generated + "/rds/one.yaml"); err != nil {
			t.Fatal(err)
		}
		// A new Envoy is a reason to look at once.
		p.envoyEnds()
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
		p.runs(first)
		p.reported("AGENT_DRIFT")

		// A change that comes before the next look reports it, too.
		p.edit("lds.yaml", "x")
		next := p.push(second)
		p.sync()
		p.wait(3 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
		p.reported("AGENT_DRIFT")

		if os.Getuid() == 0 {
			return // it writes everywhere
		}
		// Nobody can write the file.
		if err := os.RemoveAll(p.root + apply.Generated + "/rds"); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p.root+apply.Generated, 0o500); err != nil {
			t.Fatal(err)
		}
		p.wait(5 * time.Minute)
		p.synced(next, 0, false)
		if got := p.problems(); !slices.Equal(slices.Compact(got), []string{"AGENT_DRIFT", "AGENT_STORAGE"}) {
			t.Errorf("problems %q", got)
		}
		if err := os.Chmod(p.root+apply.Generated, 0o750); err != nil {
			t.Fatal(err)
		}
		p.wait(2 * time.Minute)
		p.synced(next, 0, true)
		p.runs(second)
	})
}

// The next Envoy starts with the bootstrap, so it stays as it was.
func TestBootstrapStays(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		dir := p.root + apply.Generated
		path := dir + "/bootstrap.yaml"
		is := func() {
			t.Helper()
			if got, err := os.ReadFile(path); string(got) != p.agent.bootstrap {
				t.Errorf("bootstrap %q, %v", got, err)
			}
		}
		if err := errors.Join(os.Remove(path), os.MkdirAll(path+"/x", 0o750)); err != nil {
			t.Fatal(err)
		}
		p.wait(68 * time.Second)
		is()
		p.reported("AGENT_DRIFT")

		if os.Getuid() == 0 {
			return // it writes everywhere
		}
		for range 2 {
			p.edit("bootstrap.yaml", "x")
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			p.wait(10 * time.Minute)
			p.says("AGENT_STORAGE", "the bootstrap cannot be written: ")
			p.reported("AGENT_STORAGE")
			if err := os.Chmod(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			p.wait(68 * time.Second)
			is()
			p.reported("AGENT_DRIFT")
			p.wait(5 * time.Minute)
			p.reported()
		}
	})
}

// Envoy does not run while a bundle, a value and a slice arrive.
func TestEnvoyIsAway(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 2*time.Minute)
		old := p.running(first)
		p.envoyEnds()
		p.push(second)
		p.sync()
		p.wait(10 * time.Second)
		p.synced(old, 0, false)
		if p.status().Envoy.Live {
			t.Error("Envoy is live")
		}
		p.reported("AGENT_ENVOY_UNAVAILABLE")
		next := p.push(second, first)
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(3 * time.Minute)
		p.synced(old, 0, false)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(next, 1, true)
		p.runs(first)
		if got := p.envoy.Subs()["sds/tls-1.yaml"].Resources["tls-1"]["key"]; got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// Envoy starts with files that the agent has written without it, and refuses one.
func TestEnvoyRefusesLater(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		p.envoyEnds()
		p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---c" })
		p.push(envoytest.World{"one": {"one.test": "c"}})
		p.sync()
		p.wait(10 * time.Second)
		p.envoyStarts()
		p.wait(5 * time.Second)
		p.synced(old, 0, false)
		p.runs(first)
		p.reported("AGENT_ENVOY_UNAVAILABLE", "AGENT_ENVOY_REJECTED")
		p.wait(time.Hour)
		p.synced(old, 0, false)
		p.reported()
		next := p.push(second)
		p.wait(time.Minute)
		p.synced(next, 0, true)
		p.runs(second)
	})
}

func TestDrainStopsAChange(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		next := p.push(second)
		drained := make(chan int, 1)
		p.set(func() {
			p.wrote = func(string) {
				p.set(func() { p.wrote = nil })
				go func() { drained <- get(p.agent.drainEndpoints(), "/envoy/drain").Code }()
				for !p.agent.draining() {
					time.Sleep(time.Millisecond)
				}
			}
		})
		p.wait(40 * time.Second)
		if !p.agent.draining() {
			t.Fatal("nothing drains")
		}
		before := p.files()
		if code := <-drained; code != http.StatusOK {
			t.Error(code)
		}
		p.wait(5 * time.Minute)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.synced(old, 0, false)
		p.reported()

		// The next Envoy gets the rest.
		p.envoyEnds()
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
		p.reported()
	})
}

// Neither the next time slice nor a new value of a secret is written while Envoy
// drains. The next Envoy gets both (spec 004, acceptance criterion 24).
func TestDrainStopsASlice(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 10*time.Second)
		one, two := envoytest.World{"one": {"one.test": "tls-1"}}, envoytest.World{"one": {"one.test": "b", "two.test": "tls-1"}}
		digest := p.running(one, two)
		drained := make(chan int, 1)
		go func() { drained <- get(p.agent.drainEndpoints(), "/envoy/drain").Code }()
		p.wait(time.Second)
		if !p.agent.draining() {
			t.Fatal("nothing drains")
		}
		before := p.files()
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(20 * time.Minute) // over the boundary and the next refresh
		if code := <-drained; code != http.StatusOK {
			t.Error(code)
		}
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		if s := p.status(); s.Applied.Slice.Index != 0 {
			t.Errorf("slice %d", s.Applied.Slice.Index)
		}
		p.runs(one)
		p.reported()

		p.envoyEnds()
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(digest, 1, true)
		p.runs(two)
		if got := p.envoy.Subs()["sds/tls-1.yaml"].Resources["tls-1"]["key"]; got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		p.reported()
	})
}

func TestDamagedState(t *testing.T) {
	for name, damage := range map[string]func(p *pod) error{
		"state.json": func(p *pod) error { return os.WriteFile(p.root+state.Dir+"/state.json", []byte("{"), 0o600) },
		"another format": func(p *pod) error {
			return os.WriteFile(p.root+state.Dir+"/state.json", []byte(`{"format":2}`), 0o600)
		},
		"the bundle": func(p *pod) error { return os.RemoveAll(p.root + state.Dir + "/blobs") },
		"a part of it": func(p *pod) error {
			parts, err := filepath.Glob(p.root + state.Dir + "/blobs/sha256/*")
			for _, part := range parts {
				data, fault := os.ReadFile(part)
				data[len(data)-1] ^= 1
				err = errors.Join(err, fault, os.WriteFile(part, data, 0o600))
			}
			return err
		},
		"a file": func(p *pod) error {
			path := p.root + state.Dir + "/state.json"
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "rds/one.yaml", "rds/won.yaml")), 0o600)
		},
		"the slice": func(p *pod) error {
			path := p.root + state.Dir + "/state.json"
			data, err := os.ReadFile(path)
			if text := strings.Replace(string(data), `"slice":0`, `"slice":1`, 1); err == nil && text != string(data) {
				return os.WriteFile(path, []byte(text), 0o600)
			}
			return errors.Join(err, errors.New("the state has no slice"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			inPod(t, func(p *pod) {
				digest := p.running(first)
				p.stop()
				if err := damage(p); err != nil {
					t.Fatal(err)
				}
				before := p.files()
				p.start()
				p.wait(0)
				p.ready(true) // Envoy serves
				p.wait(3 * time.Second)
				p.synced(digest, 0, true)
				p.reported("AGENT_STATE_SIGNATURE")
				if got := p.changed(before); got != nil {
					t.Errorf("written: %q", got)
				}
			})
		})
	}
}

// The agents of a gateway do not ask in step.
func TestJitter(t *testing.T) {
	least, most := time.Hour, time.Duration(0)
	for range 1000 {
		d := jitter(time.Minute)
		least, most = min(least, d), max(most, d)
	}
	if least < 54*time.Second || least > 56*time.Second || most > 66*time.Second || most < 64*time.Second {
		t.Error(least, most)
	}
}

func TestOtherEnvoy(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.socket.Answer("/server_info", http.StatusOK, `{"version": "b2d89e0a/1.41.0/Clean/RELEASE/BoringSSL"}`)
		p.envoyEnds()
		p.envoyStarts()
		p.wait(time.Hour)
		p.reported("AGENT_ENVOY_MISMATCH")
		if v := p.status().Envoy.Version; v != "1.41.0" {
			t.Error(v)
		}
		p.socket.Answer("/server_info", http.StatusOK, `{"version": "b2d89e0a/1.40.9/Clean/RELEASE/BoringSSL"}`)
		p.envoyEnds()
		p.envoyStarts()
		p.wait(time.Minute)
		p.reported()
	})
}

// A volume of the agent that takes nothing keeps the bundle that runs.
func TestStateIsFull(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	inPod(t, func(p *pod) {
		old := p.running(first)
		dir := p.root + state.Dir
		next := p.push(second)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		before := p.files()
		p.wait(10 * time.Minute)
		p.synced(old, 0, false)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.reported("AGENT_STORAGE")
		p.metric(`apply_total{result="refused"} 1`)
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p.wait(6 * time.Minute)
		p.synced(next, 0, true)
		p.runs(second)
	})
}

// sign puts a signature next to a bundle.
func (p *pod) sign(key signtest.Key, digest string) {
	p.t.Helper()
	s := key.Sign(p.t, digest)
	p.registry.PutBlob(repository, []byte(s))
	p.registry.Put(repository, "", ocilayout.ManifestType, []byte(signtest.Manifest(digest, s, "2000-01-01T00:00:00Z")))
}

func (p *pod) trust(mode string, key signtest.Key) {
	p.config["trust"] = map[string]any{
		"signers": []any{map[string]any{"name": "pipeline", "publicKey": key.Public(p.t)}},
		"verify":  map[string]any{"bundle": map[string]any{"mode": mode, "signers": []any{"pipeline"}}},
	}
}

func (p *pod) registryGone() {
	p.set(func() {
		p.fault = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusBadGateway); return true }
	})
}

// The state takes nothing more while a bundle is written. The bundle counts all the
// same, and so it does for an agent that starts later and can write again.
func TestStateFillsUp(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	inPod(t, func(p *pod) {
		p.running(first)
		dir := p.root + state.Dir
		defer os.Chmod(dir, 0o700)
		p.set(func() { p.wrote = func(string) { _ = os.Chmod(dir, 0o500) } })
		next := p.push(second)
		p.sync()
		p.wait(5 * time.Second)
		p.synced(next, 0, true)
		p.says("AGENT_STORAGE", "/var/lib/spg does not take the state: ")
		p.reported("AGENT_STORAGE")
		p.stop()
		p.set(func() { p.wrote = nil })
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p.start()
		p.wait(5 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
	})
}

func TestSignature(t *testing.T) {
	key, other := signtest.NewKey(t), signtest.NewKey(t)
	t.Run("enforce", func(t *testing.T) {
		inPod(t, func(p *pod) {
			p.trust("enforce", key)
			digest := p.push(first)
			p.sign(other, digest)
			p.start()
			p.wait(5 * time.Second)
			p.ready(false)
			p.reported("AGENT_SIGNATURE")
			p.sign(key, digest)
			p.wait(33 * time.Second)
			p.ready(true)
			p.envoyStarts()
			p.wait(2 * time.Second)
			p.synced(digest, 0, true)

			// The signature is in the state.
			p.registryGone()
			p.stop()
			p.start()
			p.wait(2 * time.Second)
			p.runs(first)
			p.reported("AGENT_REGISTRY")
			p.synced(digest, 0, false)
			p.metric(`signature_checks_total{class="state",result="valid"} 1`)

			// It still is after the next restart.
			p.stop()
			p.start()
			p.wait(2 * time.Second)
			p.runs(first)
			p.reported("AGENT_REGISTRY")
			p.synced(digest, 0, false)
			p.metric(`signature_checks_total{class="state",result="valid"} 1`)

			// Without it the agent believes nothing that lies there.
			p.stop()
			parts, err := filepath.Glob(p.root + state.Dir + "/blobs/sha256/*")
			if err != nil {
				t.Fatal(err)
			}
			removed := 0
			for _, part := range parts {
				if data, _ := os.ReadFile(part); strings.Contains(string(data), "dsseEnvelope") {
					if err := os.Remove(part); err != nil {
						t.Fatal(err)
					}
					removed++
				}
			}
			if removed == 0 {
				t.Fatal("the state holds no signature")
			}
			before := p.files()
			p.start()
			p.wait(2 * time.Second)
			p.reported("AGENT_STATE_SIGNATURE", "AGENT_REGISTRY", "AGENT_REGISTRY")
			p.synced("", 0, false)
			p.set(func() { p.fault = nil })
			p.wait(33 * time.Second)
			p.synced(digest, 0, true)
			if got := p.changed(before); got != nil {
				t.Errorf("written: %q", got)
			}
		})
	})
	// A state that the agent writes after a restart keeps the signature.
	t.Run("next-slice", func(t *testing.T) {
		inPod(t, func(p *pod) {
			p.trust("enforce", key)
			time.Sleep(24*time.Hour - 30*time.Second)
			digest := p.push(first, second)
			p.sign(key, digest)
			p.start()
			p.wait(time.Second)
			p.envoyStarts()
			p.wait(2 * time.Second)
			p.synced(digest, 0, true)
			p.registryGone()
			p.stop()
			p.start()
			p.wait(time.Minute)
			p.synced(digest, 1, false)
			p.stop()
			p.start()
			p.wait(2 * time.Second)
			p.reported("AGENT_REGISTRY")
			p.synced(digest, 1, false)
			p.runs(second)
		})
	})
	t.Run("warn", func(t *testing.T) {
		inPod(t, func(p *pod) {
			p.trust("warn", key)
			digest := p.push(first)
			p.start()
			p.wait(time.Second)
			p.envoyStarts()
			p.wait(2 * time.Second)
			p.synced(digest, 0, true)
			p.reported("AGENT_SIGNATURE")
			p.stop()
			p.start()
			p.wait(2 * time.Second)
			p.synced(digest, 0, true)
			p.reported("AGENT_SIGNATURE")
			p.metric(`signature_checks_total{class="state",result="missing"} 1`)
		})
	})
}

// A registry that takes its time holds up nothing but itself.
func TestSlowRegistry(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		digest := p.running(first, second)
		take(p, &p.asked)
		p.set(func() {
			p.fault = func(_ http.ResponseWriter, q *http.Request) bool {
				select {
				case <-time.After(90 * time.Second):
				case <-q.Context().Done():
				}
				return false
			}
		})
		p.wait(59 * time.Second)
		p.synced(digest, 1, true)
		p.runs(second)

		// POST /sync during a request asks again after it.
		asked := take(p, &p.asked)
		if len(asked) != 1 {
			t.Fatalf("%d requests", len(asked))
		}
		p.sync()
		p.wait(time.Until(asked[0].Add(62 * time.Second))) // a request has one minute
		if asked := take(p, &p.asked); len(asked) != 1 {
			t.Errorf("%d requests", len(asked))
		}
	})
}
