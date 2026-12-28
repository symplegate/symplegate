package apply

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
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

	"github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/envoy/envoytest"
	"github.com/andreaseri/gatewright/internal/agent/files"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/canonical"
)

// world is a small gateway: groups by the name of their route file, each with
// its hosts and the backend of each host. The listener of a group has the name
// of its route file without the number of slots, as in a---40.
type world map[string]map[string]string

func (w world) hosts() map[string]string {
	out := map[string]string{}
	for group, hosts := range w {
		for host := range hosts {
			out[host] = group
		}
	}
	return out
}

func yaml(t testing.TB, resources ...any) []byte {
	t.Helper()
	data, err := canonical.YAML(map[string]any{"resources": slices.Concat([]any{}, resources)})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func routes(name string, clusters map[string]string) map[string]any {
	hosts := []any{}
	for _, host := range slices.Sorted(maps.Keys(clusters)) {
		hosts = append(hosts, map[string]any{"domains": []any{host}, "name": host, "routes": []any{map[string]any{"route": map[string]any{"cluster": clusters[host]}}}})
	}
	return map[string]any{"name": name, "virtual_hosts": hosts}
}

// files returns the rendered files. A backend with the name tls-<n> has an SDS
// file with the credential secret in it.
func (w world) files(t testing.TB) map[string][]byte {
	clusters, listeners := map[string]any{}, []any{map[string]any{"name": "gwr---ingress", "path": Generated + "/" + publicFile}}
	out := map[string][]byte{}
	public := map[string]string{}
	for _, group := range slices.Sorted(maps.Keys(w)) {
		listener, _, _ := strings.Cut(group, "---")
		listeners = append(listeners, map[string]any{"name": listener, "path": Generated + "/rds/" + group + ".yaml"})
		clusters["hcm---"+listener] = map[string]any{"name": "hcm---" + listener, "listener": listener}
		to := map[string]string{}
		for host, backend := range w[group] {
			name := "upstream---" + backend
			c := map[string]any{"name": name}
			if strings.HasPrefix(backend, "tls-") {
				c["path"] = Generated + "/sds/" + backend + ".yaml"
				out["envoy/sds/"+backend+".yaml"] = yaml(t, map[string]any{"name": backend, "key": bundle.Placeholder("secret")})
			}
			clusters[name], to[host], public[host] = c, name, "hcm---"+listener
		}
		out["envoy/rds/"+group+".yaml"] = yaml(t, routes(group, to))
	}
	sorted := []any{}
	for _, name := range slices.Sorted(maps.Keys(clusters)) {
		sorted = append(sorted, clusters[name])
	}
	out["envoy/cds.yaml"] = yaml(t, sorted...)
	out["envoy/lds.yaml"] = yaml(t, listeners...)
	out["envoy/rds/gwr---ingress.yaml"] = yaml(t, routes("gwr---ingress", public))
	return out
}

// pod is a volume with an Envoy next to it.
type pod struct {
	t      testing.TB
	dir    string
	socket *envoytest.Envoy
	envoy  *envoytest.XDS
	engine *Engine
	log    *bytes.Buffer
	blobs  *state.Blobs
	// secret is the value of the credential, and known says that the agent
	// knows it.
	secret string
	known  bool
	// before are the files that the agent finds in its state.
	before map[string]File
	// wrote are the files in the order of the writes, and onWrite is called
	// after each.
	wrote   []string
	onWrite func(path string)
}

func newPod(t testing.TB) *pod {
	p := &pod{t: t, dir: t.TempDir(), socket: envoytest.New(t), log: &bytes.Buffer{}, secret: "s-1", known: true}
	p.envoy = p.socket.ReadFiles(p.dir + Generated)
	p.start()
	for _, dir := range []string{Generated, Data} {
		if err := os.MkdirAll(p.dir+dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// Envoy needs this file at every start, and no change is about it.
	name := p.dir + Generated + "/bootstrap.yaml"
	if err := os.WriteFile(name, []byte("bootstrap"), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if data, err := os.ReadFile(name); string(data) != "bootstrap" {
			t.Errorf("bootstrap.yaml holds %q, %v", data, err)
		}
	})
	return p
}

// start stands for a start of the agent, which forgets what it knew.
func (p *pod) start() {
	p.blobs = state.NewBlobs(p.dir + state.Dir)
	report := status.NewReporter(p.log, time.Now, status.NewMetrics("1.0.0", "1", "1.40.2"))
	p.engine = New(p.dir, envoy.New(p.socket.Socket), p.blobs, report, 400*time.Millisecond)
	// Only a test that lets Envoy hang back waits for use.
	p.engine.poll, p.engine.use, p.engine.pass = time.Millisecond, 10*time.Second, 0
	p.engine.After = func(path string) {
		p.wrote = append(p.wrote, path)
		p.envoy.Sync()
		if p.onWrite != nil {
			p.onWrite(path)
		}
	}
}

// target returns the target for a bundle with files.
func (p *pod) target(contents map[string][]byte, change ...func(b *source.Bundle)) *Target {
	p.t.Helper()
	m := &bundle.Manifest{Revision: "r"}
	for _, path := range slices.Sorted(maps.Keys(contents)) {
		f := bundle.File{Path: path, Type: "x", SHA256: bundle.Digest(contents[path])}
		if strings.HasPrefix(path, "files/") {
			f.Type = bundle.TypeData
		}
		m.Files = append(m.Files, f)
	}
	b := &source.Bundle{Digest: "sha256:" + bundle.Digest([]byte(fmt.Sprint(m.Files))), Manifest: m, Modules: map[string]string{}}
	for _, f := range change {
		f(b)
	}
	secret := p.secret
	target, err := newTarget(b, func() (map[string][]byte, error) { return contents, nil },
		func(string) (any, bool) { return secret, p.known }, time.Now(), p.before)
	if err != nil {
		p.t.Fatal(err)
	}
	return target
}

func (p *pod) world(w world) *Target { p.t.Helper(); return p.target(w.files(p.t)) }

// applied applies a first target to an Envoy that then runs.
func (p *pod) applied(t *Target) {
	p.t.Helper()
	if settled, err := p.engine.Apply(p.t.Context(), t, nil); settled || err != nil {
		p.t.Fatal(settled, err)
	}
	p.envoy.Start(p.t)
	if settled, err := p.engine.Settle(p.t.Context(), t, nil); !settled || err != nil {
		p.t.Fatal(settled, err, p.log)
	}
	p.is(t)
	p.wrote = nil
	p.log.Reset()
	p.before = map[string]File{}
	for path, f := range t.Files {
		p.before[path] = File{SHA256: f.SHA256, Version: f.Version}
	}
}

// disk returns the files for Envoy with their contents.
func (p *pod) disk() map[string]string {
	p.t.Helper()
	out := map[string]string{}
	disk, err := p.engine.inGenerated()
	if err != nil {
		p.t.Fatal(err)
	}
	for path := range disk {
		out[path] = string(read(p.engine.generated, path))
	}
	return out
}

// is checks that the disk holds a target and nothing else, and that Envoy runs it.
func (p *pod) is(t *Target) {
	p.t.Helper()
	disk, err := p.engine.inGenerated()
	if err != nil {
		p.t.Fatal(err)
	}
	for path, f := range t.Files {
		if disk[path] != f.SHA256 {
			p.t.Errorf("%s: %q on the disk, want %q", path, disk[path], f.SHA256)
		}
		if s, ok := p.envoy.Subs()[path]; !ok || s.Version != f.Version {
			p.t.Errorf("%s: Envoy runs %q, want %q", path, s.Version, f.Version)
		}
	}
	for path, digest := range t.modules {
		if disk[path] != digest {
			p.t.Errorf("%s: %q on the disk", path, disk[path])
		}
	}
	if len(disk) != len(t.Files)+len(t.modules) {
		p.t.Errorf("on the disk: %q", slices.Sorted(maps.Keys(disk)))
	}
}

// problems returns the codes in the log since the last call, with the files.
func (p *pod) problems() []string {
	p.t.Helper()
	var out []string
	for line := range strings.Lines(p.log.String()) {
		var l struct{ Code, File string }
		if err := json.Unmarshal([]byte(line), &l, json.MatchCaseInsensitiveNames(true)); err != nil {
			p.t.Fatal(err)
		}
		if l.Code != "" {
			out = append(out, strings.TrimSpace(l.Code+" "+l.File))
		}
	}
	p.log.Reset()
	return out
}

func refused(t testing.TB, err error) *source.Refusal {
	t.Helper()
	r := (*source.Refusal)(nil)
	if !errors.As(err, &r) {
		t.Fatalf("got %v, want a refusal", err)
	}
	return r
}

func (p *pod) clean(t *Target) {
	p.t.Helper()
	p.envoy.Drained()
	if done, err := p.engine.Clean(p.t.Context(), t); !done || err != nil {
		p.t.Fatal(done, err, p.log)
	}
}

// serves checks after every write that Envoy answers for some hosts.
func (p *pod) serves(hosts ...string) {
	p.onWrite = func(path string) {
		for _, host := range hosts {
			if _, fault := p.envoy.Request(host); fault != "" {
				p.t.Errorf("%s after %q: %s", host, p.wrote, fault)
			}
		}
	}
}

// stay checks after every write from one world to another, or back, that the hosts
// that stay reach the backend of one of the two.
func (p *pod) stay(a, b world) {
	hosts := stays(a, b)
	p.onWrite = func(path string) {
		for _, host := range hosts {
			cluster, fault := p.envoy.Request(host)
			if x, y := a[a.hosts()[host]][host], b[b.hosts()[host]][host]; cluster != "upstream---"+x && cluster != "upstream---"+y {
				p.t.Errorf("%s after %q: %q %s, want %s or %s", host, p.wrote, cluster, fault, x, y)
			}
		}
	}
}

func TestApply(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x", "two": "y"}, "b": {"three": "z"}})
	p.applied(one)

	// Group b goes, c comes, two changes its backend, and a loses host one.
	two := p.world(world{"a": {"two": "tls-1"}, "c": {"one": "x", "four": "v"}})
	p.serves("one", "two")
	settled, err := p.engine.Apply(t.Context(), two, one)
	if !settled || err != nil {
		t.Fatal(settled, err)
	}
	want := []string{"envoy/sds/tls-1.yaml", "envoy/cds.yaml", "envoy/rds/c.yaml", "envoy/lds.yaml", "envoy/rds/gwr---ingress.yaml", "envoy/rds/a.yaml"}
	if !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
	clusters := p.envoy.Subs()["cds.yaml"].Resources
	if got := slices.Sorted(maps.Keys(clusters)); !slices.Equal(got, []string{"hcm---a", "hcm---b", "hcm---c", "upstream---tls-1", "upstream---v", "upstream---x", "upstream---y", "upstream---z"}) {
		t.Errorf("clusters before stage 5: %q", got)
	}

	p.wrote = nil
	p.clean(two)
	if want := []string{"envoy/cds.yaml", "rds/b.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("stage 5 wrote %q, want %q", p.wrote, want)
	}
	p.is(two)
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}

	// Nothing differs, so nothing is written and nobody waits.
	p.wrote = nil
	if settled, err := p.engine.Restore(t.Context(), two); !settled || err != nil || p.wrote != nil {
		t.Error(settled, err, p.wrote)
	}
	p.clean(two)
	if p.wrote != nil {
		t.Errorf("wrote %q", p.wrote)
	}
}

// TestRow applies one bundle after the other without stage 5, so that files and
// clusters of earlier ones lie on the disk. Some of them Envoy refuses.
func TestRow(t *testing.T) {
	for seed := range uint64(30) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			p, r := newPod(t), rand.New(rand.NewPCG(seed, 2))
			p.envoy.Lag(int(seed) % 4)
			row := []world{random(r)}
			last := p.world(row[0])
			p.applied(last)
			for range 4 {
				from, to := row[len(row)-1], random(r)
				next := p.world(to)
				p.stay(from, to)
				if r.IntN(3) == 0 {
					files := slices.Sorted(maps.Keys(next.Files))
					bad := files[r.IntN(len(files))]
					p.envoy.RefuseVersion(next.Files[bad].Version)
					if last.Files[bad].SHA256 == "" && strings.HasPrefix(bad, "rds/") {
						p.onWrite = nil // the listener that names it has no routes
					}
				}
				settled, err := p.engine.Apply(t.Context(), next, last)
				p.envoy.RefuseVersion("")
				if !settled {
					t.Fatal(err, p.log)
				}
				// A file that Envoy refuses can be as before, and not written.
				if err == nil {
					row, last = append(row, to), next
				} else {
					refused(t, err)
				}
			}
			p.onWrite = nil
			p.clean(last)
			p.is(last)
			if t.Failed() {
				t.Log(row)
			}
		})
	}
}

// TestGroupReturns brings a group back whose route file still lies on the disk,
// with a host less. Its listener opens with the new file.
func TestGroupReturns(t *testing.T) {
	p := newPod(t)
	a, b := world{"a": {"one": "old", "two": "x"}, "b": {"three": "z"}}, world{"b": {"one": "new", "two": "x", "three": "z"}}
	c := world{"a": {"one": "new"}, "b": {"two": "x", "three": "z"}}
	one, two, three := p.world(a), p.world(b), p.world(c)
	p.applied(one)
	for _, x := range [][2]*Target{{two, one}, {three, two}} {
		p.wrote = nil
		p.onWrite = func(string) {
			if got, fault := p.envoy.Request("one"); x[1] == two && got != "upstream---new" {
				t.Errorf("one after %q: %q %s", p.wrote, got, fault)
			}
		}
		if settled, err := p.engine.Apply(t.Context(), x[0], x[1]); !settled || err != nil {
			t.Fatal(settled, err)
		}
	}
	if want := []string{"envoy/cds.yaml", "envoy/rds/a.yaml", "envoy/lds.yaml", "envoy/rds/gwr---ingress.yaml", "envoy/rds/b.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
}

func TestCredential(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1", "two": "y"}}
	old := p.world(w)
	p.applied(old)
	p.secret = "s-2"
	next := p.world(w)
	if old.Mark() == next.Mark() || next.Mark() != p.world(w).Mark() {
		t.Error("the mark does not follow the files")
	}
	if settled, err := p.engine.Apply(t.Context(), next, old); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/sds/tls-1.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
	if !strings.Contains(p.disk()["sds/tls-1.yaml"], `"key": "s-2"`) {
		t.Error(p.disk()["sds/tls-1.yaml"])
	}
	p.is(next)
}

func TestRefused(t *testing.T) {
	before := world{"a": {"one": "x", "two": "y"}, "b": {"three": "z"}}
	after := world{"a": {"two": "bad"}, "bad": {"one": "x", "four": "v"}}
	for _, c := range []struct {
		name, file string
		refuse     func(name string, r map[string]any) bool
		// kept says that the clusters of the refused bundle stay until stage 5.
		kept bool
	}{
		{"cluster", "envoy/cds.yaml", func(name string, _ map[string]any) bool { return name == "upstream---bad" }, false},
		{"route file", "envoy/rds/bad.yaml", func(name string, r map[string]any) bool { return name == "bad" && r["virtual_hosts"] != nil }, true},
		{"listener", "envoy/lds.yaml", func(name string, r map[string]any) bool { return name == "bad" && r["path"] != nil }, true},
		{"public", "envoy/rds/gwr---ingress.yaml", func(name string, r map[string]any) bool {
			return name == "gwr---ingress" && strings.Contains(fmt.Sprint(r), "four")
		}, true},
		{"late", "envoy/rds/a.yaml", func(name string, r map[string]any) bool { return name == "a" && strings.Contains(fmt.Sprint(r), "bad") }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPod(t)
			one := p.world(before)
			p.applied(one)
			p.envoy.Refuse(c.refuse)
			p.serves("one", "two")
			two := p.world(after)
			settled, err := p.engine.Apply(t.Context(), two, one)
			r := refused(t, err)
			if !settled || r.Code != status.EnvoyRejected || r.File != c.file || r.Again != source.Never || r.Warning || r.Digest != two.Bundle.Digest || r.Revision != "r" {
				t.Errorf("settled %v, %+v", settled, r.Problem)
			}
			if want := "Envoy refused the file; its log says why; the gateway goes back to " + one.Bundle.Digest; r.Text != want {
				t.Errorf("got %q", r.Text)
			}
			_, kept := p.envoy.Subs()["cds.yaml"].Resources["hcm---bad"]
			if kept != c.kept {
				t.Errorf("the new clusters stay: %v", kept)
			}
			p.clean(one)
			p.is(one)
			if got := p.problems(); got != nil {
				t.Errorf("problems: %q", got)
			}
			// The next bundle is fine.
			three := p.world(world{"a": {"two": "y"}, "c": {"one": "x"}})
			if settled, err := p.engine.Apply(t.Context(), three, one); !settled || err != nil {
				t.Error(settled, err)
			}
		})
	}
}

// stays returns the hosts that are served all the time while a gateway goes from
// one world to another or back: those in both, without the ones for which spec
// 004 allows a moment of 404.
func stays(a, b world) []string {
	loses := func(from, to map[string]string) bool {
		for host := range from {
			if _, ok := to[host]; !ok {
				return true
			}
		}
		return false
	}
	listener := func(group string) string { name, _, _ := strings.Cut(group, "---"); return name }
	resized := func(group string) bool {
		for _, w := range []world{a, b} {
			for other := range w {
				if other != group && listener(other) == listener(group) {
					return true
				}
			}
		}
		return false
	}
	var out []string
	from, to := a.hosts(), b.hosts()
	for host, group := range from {
		other, ok := to[host]
		if !ok {
			continue
		}
		moves := listener(group) != listener(other)
		if moves && (loses(a[other], b[other]) || loses(b[group], a[group]) || resized(group) || resized(other)) {
			continue
		}
		out = append(out, host)
	}
	return out
}

// random returns a world of up to three groups with up to six hosts.
func random(r *rand.Rand) world {
	names := []string{"a", "b", "c"}
	for i := range names {
		if r.IntN(4) == 0 {
			names[i] += "---40"
		}
	}
	w := world{}
	for _, host := range []string{"h1", "h2", "h3", "h4", "h5", "h6"} {
		if r.IntN(4) == 0 {
			continue
		}
		group := names[r.IntN(len(names))]
		if w[group] == nil {
			w[group] = map[string]string{}
		}
		w[group][host] = []string{"x", "y", "z", "tls-1", "tls-2"}[r.IntN(5)]
	}
	return w
}

// TestStop stops the agent after every write of a change, starts it again and
// lets it go back or on. No request is lost, and the disk is as it should be.
func TestStop(t *testing.T) {
	for seed := range uint64(8) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 1))
			a, b := random(r), random(r)
			for len(stays(a, b)) == 0 {
				a, b = random(r), random(r)
			}
			for _, back := range []bool{true, false} {
				for stop := 1; !stopped(t, a, b, stop, back, int(seed)%3); stop++ {
				}
			}
			if t.Failed() {
				t.Logf("from %v to %v", a, b)
			}
		})
	}
}

// stopped is one run of TestStop. It returns true if the change ended before the
// stop.
func stopped(t *testing.T, a, b world, stop int, back bool, lag int) bool {
	p := newPod(t)
	p.envoy.Lag(lag)
	one, two := p.world(a), p.world(b)
	p.applied(one)
	p.stay(a, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watch := p.onWrite
	p.onWrite = func(path string) {
		watch(path)
		if len(p.wrote) == stop {
			cancel()
		}
	}
	settled, err := p.engine.Apply(ctx, two, one)
	if settled != (err == nil) {
		t.Error(settled, err)
	}
	if err == nil {
		_, err = p.engine.Clean(ctx, two)
	}
	if err != nil && err != context.Canceled {
		t.Fatal(err)
	}
	if ctx.Err() != nil && len(p.wrote) != stop {
		t.Errorf("%q written, and the agent ended after %d", p.wrote, stop)
	}
	p.start()
	to := two
	if back {
		to = one
	}
	if settled, err := p.engine.Restore(t.Context(), to); !settled || err != nil {
		t.Fatal(settled, err, p.log)
	}
	p.clean(to)
	p.is(to)
	return ctx.Err() == nil || t.Failed()
}

// TestStopAlone stops the agent while Envoy does not run, so that it waits for
// nothing between two writes.
func TestStopAlone(t *testing.T) {
	for stop, ended := 1, false; !ended; stop++ {
		p := newPod(t)
		ctx, cancel := context.WithCancel(t.Context())
		p.onWrite = func(string) {
			if len(p.wrote) == stop {
				cancel()
			}
		}
		one, two := p.world(world{"a": {"one": "tls-1"}, "b": {"two": "x"}}), p.world(world{"a": {"one": "y"}})
		_, err := p.engine.Apply(ctx, one, nil)
		if err == nil {
			_, err = p.engine.Apply(ctx, two, one)
		}
		if err == nil {
			p.envoy.Start(t)
			if _, err = p.engine.Settle(ctx, two, one); err == nil {
				_, err = p.engine.Clean(ctx, two)
			}
		}
		// After the last write there is nothing left to end.
		if ended = ctx.Err() == nil; !ended && (err != nil && err != context.Canceled || len(p.wrote) != stop) {
			t.Errorf("%v after %d, wrote %q", err, stop, p.wrote)
		}
		cancel()
	}
}

// TestWithoutEnvoy applies a bundle while Envoy does not run.
func TestWithoutEnvoy(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}, "b": {"two": "tls-1"}})
	if settled, err := p.engine.Apply(t.Context(), one, nil); settled || err != nil {
		t.Fatal(settled, err)
	}
	// Nobody has seen an Envoy yet, so nobody misses it.
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
	for range 2 {
		if settled, err := p.engine.Settle(t.Context(), one, nil); settled || err != nil {
			t.Error(settled, err)
		}
	}
	p.envoy.Starting(2)
	p.envoy.Start(t)
	for _, want := range []bool{false, false, true} {
		if settled, err := p.engine.Settle(t.Context(), one, nil); settled != want || err != nil {
			t.Error(settled, err)
		}
	}
	p.is(one)

	p.envoy.Stop()
	p.wrote = nil
	two := p.world(world{"a": {"one": "y"}})
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/cds.yaml", "envoy/lds.yaml", "envoy/rds/gwr---ingress.yaml", "envoy/rds/a.yaml"}; !slices.Equal(slices.Sorted(slices.Values(p.wrote)), slices.Sorted(slices.Values(want))) {
		t.Errorf("wrote %q", p.wrote)
	}
	if !strings.Contains(p.log.String(), `"level":"warning"`) {
		t.Errorf("log: %s", p.log)
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_UNAVAILABLE"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	// The clusters stay, in case Envoy starts meanwhile.
	if !strings.Contains(p.disk()["cds.yaml"], "upstream---x") {
		t.Error("stage 2 dropped a cluster")
	}
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
	p.clean(two)
	p.is(two)
}

// An Envoy that listens and is not ready yet has not ended, however long it takes.
func TestSlowStart(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}})
	p.applied(one)
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	p.envoy.Starting(3)
	p.engine.young = 0
	for range 3 {
		if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
			t.Fatal(settled, err)
		}
	}
	// It does not say what it runs, which refuses nothing.
	stats := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	p.socket.Handle("/stats", stats)
	p.wrote = nil
	settled, err := p.engine.Settle(t.Context(), two, one)
	if r := refused(t, err); settled || r.Again != source.Soon || p.wrote != nil {
		t.Errorf("settled %v, %v, wrote %q", settled, r, p.wrote)
	}
}

// The files come while an Envoy starts that has read those of before. That it ends
// says nothing about them.
func TestWrittenDuringStart(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}})
	p.applied(one)
	p.envoy.Stop()
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	p.envoy.Starting(100)
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	p.envoy.Stop()
	p.engine.young = 0
	if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
		t.Error(settled, err)
	}
}

// The file of a secret lies on the disk before its cluster, as after a stop.
func TestSecretIsThere(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "tls-1"}})
	p.applied(one)
	data, _, err := two.content("envoy/sds/tls-1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.engine.generated.Write("sds/tls-1.yaml", files.Bytes(data)); err != nil {
		t.Fatal(err)
	}
	p.envoy.RefuseVersion(two.Files["sds/tls-1.yaml"].Version)
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); !settled || r.File != "envoy/sds/tls-1.yaml" || slices.Contains(p.wrote, "envoy/sds/tls-1.yaml") {
		t.Errorf("settled %v, %v, wrote %q", settled, r, p.wrote)
	}
}

// The file of a secret is gone, and Envoy still uses the secret until the routes
// change.
func TestSecretIsGone(t *testing.T) {
	p := newPod(t)
	a, b := world{"a": {"one": "tls-1", "two": "x"}}, world{"a": {"one": "y", "two": "x"}}
	p.applied(p.world(a))
	if err := os.Remove(p.dir + Generated + "/sds/tls-1.yaml"); err != nil {
		t.Fatal(err)
	}
	p.start()
	p.stay(a, b)
	if settled, err := p.engine.Apply(t.Context(), p.world(b), nil); !settled || err != nil {
		t.Error(settled, err)
	}
}

// A change to files that Envoy has not confirmed yet starts from them, and not from
// those that Envoy confirmed last.
func TestAnotherWithoutEnvoy(t *testing.T) {
	p := newPod(t)
	one, w := p.world(world{"a": {"one": "x"}, "b": {"two": "x"}}), world{"a": {"one": "tls-1"}, "c": {"three": "z"}}
	p.applied(one)
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), p.world(w), one); settled || err != nil {
		t.Fatal(settled, err)
	}
	p.secret, p.wrote = "s-2", nil
	next := p.world(w)
	if settled, err := p.engine.Apply(t.Context(), next, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/sds/tls-1.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
	// A look at them in between changes nothing.
	if settled, err := p.engine.Restore(t.Context(), next); settled || err != nil {
		t.Fatal(settled, err)
	}
	// What is missing of them comes back first.
	if err := os.Remove(p.dir + Generated + "/rds/a.yaml"); err != nil {
		t.Fatal(err)
	}
	p.wrote = nil
	three := p.world(world{"a": {"one": "y"}, "c": {"three": "z"}})
	if settled, err := p.engine.Apply(t.Context(), three, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/rds/a.yaml", "envoy/cds.yaml", "envoy/rds/a.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), three, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	// Now Envoy has confirmed them, and the next change goes back to them.
	if err := os.Remove(p.dir + Generated + "/rds/a.yaml"); err != nil {
		t.Fatal(err)
	}
	p.wrote = nil
	four := p.world(world{"a": {"one": "y"}, "c": {"three": "w"}})
	if settled, err := p.engine.Apply(t.Context(), four, three); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/rds/a.yaml", "envoy/cds.yaml", "envoy/rds/c.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q, want %q", p.wrote, want)
	}
}

// TestStarting applies a bundle while Envoy starts and does not take it over.
func TestStarting(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	p.envoy.Starting(3)
	two := p.world(world{"a": {"one": "y"}})
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
		t.Error(settled, err)
	}
	// This Envoy began before the files were there. That it ends says nothing
	// about them.
	p.envoy.Stop()
	if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
		t.Error(settled, err)
	}
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
}

// TestSettleRefused lets Envoy refuse files that were written without it.
func TestSettleRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(p *pod)
		text string
	}{
		{"refused", func(p *pod) {
			p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
			p.envoy.Start(p.t)
		}, "Envoy refused the file; its log says why"},
		{"ended", func(p *pod) {
			p.envoy.EndWith(func(path string) bool { return path == "cds.yaml" })
			p.envoy.Start(p.t)
			p.envoy.EndWith(nil)
		}, "Envoy read the files and ended"},
	} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprint(c.name, first), func(t *testing.T) {
				p := newPod(t)
				one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "bad"}})
				back := "; the gateway goes back to " + one.Bundle.Digest
				if first {
					one, back = nil, ""
				} else {
					p.applied(one)
					p.envoy.Stop()
				}
				if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
					t.Fatal(settled, err)
				}
				p.problems()
				written := p.disk()
				time.Sleep(10 * time.Millisecond) // another time of the socket
				c.act(p)
				if c.name == "ended" {
					// It could as well not listen yet.
					if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
						t.Fatal(settled, err)
					}
					p.engine.young = 0
				}
				settled, err := p.engine.Settle(t.Context(), two, one)
				r := refused(t, err)
				again := source.Never
				if first && c.name == "ended" {
					again = source.Later // the next Envoy decides
				}
				if r.Code != status.EnvoyRejected || r.Again != again || r.Text != c.text+back || settled != (!first && c.name == "refused") {
					t.Errorf("settled %v, %v %v", settled, r, r.Again)
				}
				if first {
					if !maps.Equal(p.disk(), written) {
						t.Error("the files did not stay")
					}
					if p.engine.Waits(two) != (c.name == "ended") {
						t.Error("the engine does not say whether the next Envoy can take them")
					}
					// The same end is reported once.
					if c.name == "ended" {
						if _, err := p.engine.Settle(t.Context(), two, one); err != nil {
							t.Error(err)
						}
					}
					return
				}
				if c.name == "ended" {
					p.envoy.Start(t)
					if settled, err := p.engine.Settle(t.Context(), one, nil); !settled || err != nil {
						t.Error(settled, err)
					}
				}
				// Not even the refused cluster is left.
				p.is(one)
				if got := p.problems(); got != nil {
					t.Errorf("problems: %q", got)
				}
				// The next change does not start from the refused files.
				if settled, err := p.engine.Apply(t.Context(), p.world(world{"a": {"one": "y"}}), one); !settled || err != nil {
					t.Error(settled, err)
				}
				if got := p.problems(); got != nil {
					t.Errorf("problems: %q", got)
				}
			})
		}
	}
}

// TestSettleServes lets an Envoy start with files of which it refuses a cluster.
// It serves the others, and the way back takes none of them away: the host stays,
// although its cluster has another name.
func TestSettleServes(t *testing.T) {
	for _, lag := range []int{0, 4} {
		settleServes(t, lag)
	}
}

func settleServes(t *testing.T, lag int) {
	p := newPod(t)
	p.envoy.Lag(lag)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"b": {"one": "y", "two": "bad"}})
	p.applied(one)
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
	p.envoy.Start(t)
	p.serves("one")
	settled, err := p.engine.Settle(t.Context(), two, one)
	if refused(t, err); !settled {
		t.Error("the files of before are not back")
	}
	p.clean(one)
	p.is(one)
}

// TestEnd lets Envoy end during a change.
func TestEnd(t *testing.T) {
	for _, file := range []string{"cds.yaml", "rds/a.yaml", "lds.yaml", "rds/gwr---ingress.yaml"} {
		t.Run(file, func(t *testing.T) {
			p := newPod(t)
			one := p.world(world{"a": {"one": "x"}})
			p.applied(one)
			p.envoy.EndWith(func(path string) bool { return path == file })
			two := p.world(world{"a": {"one": "y", "two": "z"}, "b": {"three": "z"}})
			settled, err := p.engine.Apply(t.Context(), two, one)
			r := refused(t, err)
			last := strings.Replace(file, "/a.", "/b.", 1) // stage 3 has two files
			want := "Envoy ended after the agent had written envoy/" + last + "; the gateway goes back to " + one.Bundle.Digest
			if settled || r.Code != status.EnvoyRejected || r.Again != source.Never || r.Text != want {
				t.Errorf("settled %v, %v", settled, r)
			}
			for path, f := range one.Files {
				if sum := bundle.Digest([]byte(p.disk()[path])); sum != f.SHA256 && path != "cds.yaml" {
					t.Errorf("%s is not as before", path)
				}
			}
			if got := p.problems(); got != nil {
				t.Errorf("problems: %q", got)
			}
			p.envoy.EndWith(nil)
			p.envoy.Start(t)
			if settled, err := p.engine.Settle(t.Context(), one, nil); !settled || err != nil {
				t.Error(settled, err)
			}
			p.clean(one)
			p.is(one)
		})
	}
}

// TestRestarted lets another Envoy run in the place of the one before when the
// agent looks again.
func TestRestarted(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	time.Sleep(10 * time.Millisecond)
	p.onWrite = func(path string) {
		p.onWrite = nil
		p.envoy.Stop()
		p.envoy.Start(t)
	}
	_, err := p.engine.Apply(t.Context(), p.world(world{"a": {"one": "y"}}), one)
	if r := refused(t, err); r.Code != status.EnvoyRejected || !strings.HasPrefix(r.Text, "Envoy ended after the agent had written envoy/cds.yaml") {
		t.Error(r)
	}
}

func TestTimeout(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	p.envoy.Ignore(func(path string) bool { return path == "rds/a.yaml" })
	two := p.world(world{"a": {"one": "y"}})
	settled, err := p.engine.Apply(t.Context(), two, one)
	r := refused(t, err)
	if r.Code != status.EnvoyTimeout || r.Again != source.Later || r.File != "envoy/rds/a.yaml" || !strings.HasPrefix(r.Text, "Envoy did not confirm the file within 400ms; ") {
		t.Error(r, r.Again)
	}
	// Envoy has the old version, so nothing says that it did not read the file.
	if settled {
		t.Error("the way back is confirmed")
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_TIMEOUT envoy/rds/a.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	p.envoy.Ignore(nil)
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
}

// TestSilent lets Envoy take connections and not answer.
func TestSilent(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	two := p.world(world{"a": {"one": "y"}})
	silent := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }

	check := func(where string) {
		t.Helper()
		settled, err := p.engine.Apply(t.Context(), two, one)
		if r := refused(t, err); settled || r.Code != status.EnvoyUnavailable || r.Again != source.Soon || !r.Warning {
			t.Errorf("%s: settled %v, %v", where, settled, r)
		}
		if r := refused(t, err); r.Digest != two.Bundle.Digest {
			t.Errorf("%s: it names %s", where, r.Digest)
		}
		if p.wrote != nil {
			t.Errorf("%s: wrote %q", where, p.wrote)
		}
	}
	p.socket.Handle("/ready", silent)
	check("ready")
	settle := func() {
		t.Helper()
		settled, err := p.engine.Settle(t.Context(), one, nil)
		if r := refused(t, err); settled || r.Code != status.EnvoyUnavailable || r.Again != source.Soon || !strings.HasPrefix(r.Text, "the answer of Envoy to /") {
			t.Error(settled, r)
		}
	}
	settle()
	p.envoy = p.socket.ReadFiles(p.dir + Generated)
	p.envoy.Start(t)
	p.socket.Handle("/stats", silent)
	check("stats")
	settle()

	// It stops to answer after the first write, and never again.
	p.envoy = p.socket.ReadFiles(p.dir + Generated)
	p.envoy.Start(t)
	p.onWrite = func(string) {
		p.onWrite = nil
		p.socket.Handle("/stats", silent)
	}
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); settled || r.Code != status.EnvoyTimeout || r.Again != source.Later {
		t.Errorf("settled %v, %v", settled, r)
	}
	if got := p.disk()["rds/a.yaml"]; bundle.Digest([]byte(got)) != one.Files["rds/a.yaml"].SHA256 {
		t.Error("the way back did not reach the route file")
	}
}

func TestWarming(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	p.envoy.Warming("upstream---y", "upstream---z")
	p.engine.use, p.engine.confirm = 60*time.Millisecond, 10*time.Second
	two := p.world(world{"a": {"one": "x", "two": "y", "three": "z"}})
	began := time.Now()
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if d := time.Since(began); d < p.engine.use || d > p.engine.confirm {
		t.Errorf("it took %s", d)
	}
	if log := p.log.String(); !strings.Contains(log, "and their hosts can answer 503 until then: upstream---y, upstream---z\"") || !strings.Contains(log, `"level":"warning"`) {
		t.Error(log)
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_WARMING"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}

	// Nobody waits for them on the way back.
	three := p.world(world{"a": {"one": "x"}, "b": {"four": "y"}})
	p.envoy.RefuseVersion(three.Files["rds/b.yaml"].Version)
	p.engine.use = time.Second
	began = time.Now()
	settled, err := p.engine.Apply(t.Context(), three, two)
	if refused(t, err); !settled {
		t.Error("the way back is not confirmed")
	}
	if d := time.Since(began); d >= 2*p.engine.use {
		t.Errorf("it took %s", d)
	}
}

// TestPending confirms a route file that Envoy does not use yet.
func TestPending(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	p.envoy.Pending(func(path string) bool { return path == "rds/a.yaml" })
	p.engine.use, p.engine.confirm = 60*time.Millisecond, 10*time.Second
	two := p.world(world{"a": {"one": "x", "two": "x"}})
	began := time.Now()
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if d := time.Since(began); d < p.engine.use || d > p.engine.confirm {
		t.Errorf("it took %s", d)
	}
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
}

// TestInUse waits until Envoy uses what it has confirmed, and no longer.
func TestInUse(t *testing.T) {
	// It ends before the agent gives up to wait for the use.
	within := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		t.Cleanup(cancel)
		return ctx
	}
	t.Run("routes", func(t *testing.T) {
		p := newPod(t)
		one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "x", "two": "x"}})
		p.applied(one)
		p.engine.use, p.engine.confirm = time.Minute, time.Minute
		p.envoy.Pending(func(path string) bool { return path == "rds/a.yaml" })
		used := make(chan struct{})
		time.AfterFunc(50*time.Millisecond, func() {
			p.envoy.Use("rds/a.yaml")
			close(used)
		})
		p.onWrite = func(path string) {
			select {
			case <-used:
			default:
				if path != "envoy/rds/a.yaml" {
					t.Errorf("wrote %q too early", p.wrote)
				}
			}
		}
		if settled, err := p.engine.Apply(within(t), two, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
	})
	t.Run("listeners", func(t *testing.T) {
		p := newPod(t)
		one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "x"}, "b": {"two": "x"}})
		p.applied(one)
		p.engine.use, p.engine.confirm = time.Minute, time.Minute
		p.onWrite = func(path string) {
			switch path {
			case "envoy/lds.yaml":
				p.envoy.WarmListeners(5)
			case "envoy/rds/gwr---ingress.yaml":
				if n := p.envoy.WarmingListeners(); n > 0 {
					t.Errorf("it comes %d looks too early", n)
				}
			}
		}
		if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
	})
	t.Run("the same version", func(t *testing.T) {
		// Envoy counts no other content then, and nobody waits for one.
		p := newPod(t)
		one := p.world(world{"a": {"one": "x"}})
		p.applied(one)
		if err := os.Remove(p.dir + Generated + "/rds/a.yaml"); err != nil {
			t.Fatal(err)
		}
		p.engine.use, p.engine.confirm = time.Minute, time.Minute
		if settled, err := p.engine.Restore(within(t), one); !settled || err != nil {
			t.Fatal(settled, err)
		}
	})
}

// TestRequestsOnTheirWay gives the requests that Envoy has sent to a group some
// time before the group loses their host.
func TestRequestsOnTheirWay(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x", "two": "x"}}), p.world(world{"a": {"one": "x"}, "b": {"two": "x"}})
	p.applied(one)
	p.engine.pass = 50 * time.Millisecond
	at := map[string]time.Time{}
	p.onWrite = func(path string) { at[path] = time.Now() }
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if d := at["envoy/rds/a.yaml"].Sub(at["envoy/rds/gwr---ingress.yaml"]); d < p.engine.pass {
		t.Errorf("group a loses host two after %s", d)
	}
	// No group loses a host on the way to one with more.
	three := p.world(world{"a": {"one": "x", "three": "x"}, "b": {"two": "x"}})
	p.engine.pass = 5 * time.Second
	began := time.Now()
	if settled, err := p.engine.Apply(t.Context(), three, two); !settled || err != nil {
		t.Fatal(settled, err)
	}
	// Without Envoy there are none.
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), one, three); settled || err != nil {
		t.Fatal(settled, err)
	}
	if d := time.Since(began); d >= p.engine.pass {
		t.Errorf("it took %s", d)
	}
}

// TestRefusedBefore applies files that Envoy accepts, after it has refused others
// of the same names. It reads them some time after they were written.
func TestRefusedBefore(t *testing.T) {
	p := newPod(t)
	one, bad, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}}), p.world(world{"a": {"one": "z"}})
	p.applied(one)
	p.envoy.Lag(3)
	p.envoy.RefuseVersion(bad.Files["rds/a.yaml"].Version)
	settled, err := p.engine.Apply(t.Context(), bad, one)
	if r := refused(t, err); !settled || r.File != "envoy/rds/a.yaml" {
		t.Fatal(settled, r)
	}
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	p.clean(two)
	p.is(two)
}

// TestUnreadable writes a file that Envoy cannot read.
func TestUnreadable(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	two := p.world(world{"a": {"one": "y"}})
	p.envoy.Misread(two.Files["rds/a.yaml"].Version)
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); !settled || r.Code != status.EnvoyRejected || r.File != "envoy/rds/a.yaml" {
		t.Error(settled, r)
	}
	p.clean(one)
	p.is(one)
}

// TestExtension writes the files of extension configurations with the route files,
// and waits for one that Envoy reads only with its new listener.
func TestExtension(t *testing.T) {
	p := newPod(t)
	with := func(text string, more ...string) *Target {
		w := world{"a": {"one": "x"}}
		contents := w.files(t)
		listeners := []any{map[string]any{"name": "gwr---ingress", "path": Generated + "/" + publicFile}}
		for _, name := range append([]string{"a"}, more...) {
			contents["envoy/ecds/"+name+".yaml"] = yaml(t, map[string]any{"name": name, "text": text})
			listeners = append(listeners, map[string]any{"name": name, "path": Generated + "/rds/a.yaml", "filter": Generated + "/ecds/" + name + ".yaml"})
		}
		contents["envoy/lds.yaml"] = yaml(t, listeners...)
		return p.target(contents)
	}
	one, two, three := with("1"), with("2"), with("2", "b")
	p.applied(one)
	p.envoy.Lag(3)
	for _, c := range []struct {
		next, last *Target
		want       []string
	}{
		{two, one, []string{"envoy/ecds/a.yaml"}},
		{three, two, []string{"envoy/ecds/b.yaml", "envoy/lds.yaml"}},
	} {
		p.wrote = nil
		if settled, err := p.engine.Apply(t.Context(), c.next, c.last); !settled || err != nil {
			t.Fatal(settled, err)
		}
		if !slices.Equal(p.wrote, c.want) {
			t.Errorf("wrote %q, want %q", p.wrote, c.want)
		}
		p.is(c.next)
	}
	bad := with("3", "b")
	p.envoy.RefuseVersion(bad.Files["ecds/b.yaml"].Version)
	_, err := p.engine.Apply(t.Context(), bad, three)
	if r := refused(t, err); r.File != "envoy/ecds/b.yaml" {
		t.Error(r)
	}
}

// parts gives a target a module and a file for a validator.
func (p *pod) parts(module, data string, backend ...string) *Target {
	return p.partsOf(world{"a": {"one": append(backend, "x")[0]}}, module, data)
}

func (p *pod) partsOf(w world, module, data string) *Target {
	p.t.Helper()
	contents := w.files(p.t)
	small := []byte("small")
	dir := "files/a/" + bundle.DataDir(map[string]string{"a": bundle.Digest(small), "x": bundle.Digest([]byte(data))})
	contents[dir+"/a"], contents[dir+"/x"] = small, []byte(data)
	digest := bundle.Digest([]byte(module))
	if err := p.blobs.Put("sha256:"+digest, files.Bytes([]byte(module))); err != nil {
		p.t.Fatal(err)
	}
	return p.target(contents, func(b *source.Bundle) { b.Modules[bundle.ModulePath("m", "sha256:"+digest)] = "sha256:" + digest })
}

func TestParts(t *testing.T) {
	p := newPod(t)
	one, two := p.parts("module 1", "data 1"), p.parts("module 2", "data 2")
	p.applied(one)
	check := func(want ...*Target) {
		t.Helper()
		disk, err := p.engine.inData()
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]string{}
		for _, w := range want {
			maps.Copy(all, w.data)
		}
		if !maps.Equal(disk, all) {
			t.Errorf("data %q, want %q", disk, all)
		}
	}
	check(one)
	info, err := os.Stat(filepath.Join(p.dir+Data, slices.Collect(maps.Keys(one.data))[0]))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Error(info, err)
	}
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if len(p.wrote) != 3 || !strings.HasPrefix(p.wrote[0], "wasm/m-") || !strings.HasPrefix(p.wrote[1], "files/a/@") || !strings.HasPrefix(p.wrote[2], "files/a/@") {
		t.Errorf("wrote %q", p.wrote)
	}
	check(one, two)
	p.clean(two)
	p.is(two)
	check(two)
	if dirs, err := os.ReadDir(p.dir + Data + "/a"); err != nil || len(dirs) != 1 {
		t.Error(dirs, err)
	}
}

// TestStorage lets the volumes refuse files.
func TestStorage(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	lock := func(t *testing.T, dir string) {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	t.Run("generated", func(t *testing.T) {
		p := newPod(t)
		one := p.parts("module 1", "data")
		p.parts("module 2", "data") // the parts of the next bundle
		p.applied(one)
		// The module still fits, and the data, but no file after them.
		contents := world{"a": {"one": "y"}}.files(t)
		digest := bundle.Digest([]byte("module 2"))
		two := p.target(contents, func(b *source.Bundle) { b.Modules[bundle.ModulePath("m", digest)] = "sha256:" + digest })
		p.onWrite = func(string) { p.onWrite = nil; lock(t, p.dir+Generated) }
		settled, err := p.engine.Apply(t.Context(), two, one)
		r := refused(t, err)
		if !settled || r.Code != status.Storage || r.Again != source.Never || r.File != "envoy/cds.yaml" ||
			r.Text != "/etc/envoy/generated does not take the file: permission denied; the gateway goes back to "+one.Bundle.Digest {
			t.Errorf("settled %v, %v %q", settled, r, r.File)
		}
		if err := os.Chmod(p.dir+Generated, 0o700); err != nil {
			t.Fatal(err)
		}
		p.clean(one) // the new module goes with stage 5
		p.is(one)
	})
	t.Run("data", func(t *testing.T) {
		p := newPod(t)
		one, two := p.parts("module 1", "data 1"), p.parts("module 2", "data 2")
		p.applied(one)
		lock(t, p.dir+Data+"/a")
		lock(t, p.dir+Data)
		settled, err := p.engine.Apply(t.Context(), two, one)
		r := refused(t, err)
		if settled || r.Code != status.Storage || r.Again != source.Later || !strings.HasPrefix(r.File, "files/a/@") || r.Text != "/etc/gwr/files does not take the file: permission denied" {
			t.Errorf("settled %v, %v %q", settled, r, r.File)
		}
	})
	t.Run("part", func(t *testing.T) {
		p := newPod(t)
		one, two := p.parts("module 1", "data 1"), p.parts("module 2", "data 2")
		p.applied(one)
		if err := os.RemoveAll(p.dir + state.Dir); err != nil {
			t.Fatal(err)
		}
		_, err := p.engine.Apply(t.Context(), two, one)
		if r := refused(t, err); r.Code != status.Storage || r.Again != source.Later || !strings.HasPrefix(r.File, "wasm/m-") || r.Text != "/var/lib/gwr does not give the file back: no such file or directory" {
			t.Errorf("%v %q", r, r.File)
		}
	})
	t.Run("layer", func(t *testing.T) {
		p := newPod(t)
		one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}})
		p.applied(one)
		two.files = func() (map[string][]byte, error) { return nil, os.ErrClosed }
		_, err := p.engine.Apply(t.Context(), two, one)
		if r := refused(t, err); r.Code != status.Storage || r.Again != source.Later || r.File != "envoy/cds.yaml" || p.wrote != nil {
			t.Errorf("%v, wrote %q", r, p.wrote)
		}
	})
}

// TestDrift restores what somebody changed by hand.
func TestDrift(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(p *pod, name func(string) string) error
		want []string
	}{
		{"nothing", func(p *pod, name func(string) string) error { return nil }, nil},
		{"content", func(p *pod, name func(string) string) error {
			return os.WriteFile(name("rds/a.yaml"), []byte("x"), 0o640)
		}, []string{"envoy/rds/a.yaml"}},
		{"mode", func(p *pod, name func(string) string) error { return os.Chmod(name("rds/a.yaml"), 0o600) }, []string{"envoy/rds/a.yaml"}},
		{"gone", func(p *pod, name func(string) string) error { return os.Remove(name("rds/gwr---ingress.yaml")) }, []string{"envoy/rds/gwr---ingress.yaml"}},
		{"directory", func(p *pod, name func(string) string) error {
			return errors.Join(os.Remove(name("lds.yaml")), os.MkdirAll(name("lds.yaml/x/y"), 0o700))
		}, []string{"envoy/lds.yaml"}},
		{"no directory", func(p *pod, name func(string) string) error {
			return errors.Join(os.RemoveAll(name("sds")), os.WriteFile(name("sds"), nil, 0o600))
		}, []string{"envoy/sds/tls-1.yaml"}},
		{"link", func(p *pod, name func(string) string) error {
			return errors.Join(os.Rename(name("cds.yaml"), p.dir+"/x"), os.Symlink(p.dir+"/x", name("cds.yaml")))
		}, []string{"envoy/cds.yaml"}},
		{"clusters", func(p *pod, name func(string) string) error {
			return os.WriteFile(name("cds.yaml"), []byte("resources: []\n"), 0o640)
		}, []string{"envoy/cds.yaml"}},
		{"version", func(p *pod, name func(string) string) error {
			// Envoy reads another file, and the old one comes back behind its back.
			data := read(p.engine.generated, "rds/a.yaml")
			err := os.WriteFile(name("x"), yaml(p.t, map[string]any{"name": "a"}), 0o640)
			err = errors.Join(err, os.Rename(name("x"), name("rds/a.yaml")))
			p.envoy.Sync()
			return errors.Join(err, os.WriteFile(name("rds/a.yaml"), data, 0o640))
		}, []string{"envoy/rds/a.yaml"}},
		{"broken", func(p *pod, name func(string) string) error {
			return errors.Join(os.WriteFile(name("x"), []byte("{"), 0o640), os.Rename(name("x"), name("lds.yaml")))
		}, []string{"envoy/lds.yaml"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPod(t)
			one := p.world(world{"a": {"one": "x", "two": "tls-1"}})
			p.applied(one)
			if err := c.do(p, func(path string) string { return filepath.Join(p.dir+Generated, path) }); err != nil {
				t.Fatal(err)
			}
			if settled, err := p.engine.Restore(t.Context(), one); !settled || err != nil {
				t.Error(settled, err, p.log)
			}
			if !slices.Equal(p.wrote, c.want) {
				t.Errorf("wrote %q, want %q", p.wrote, c.want)
			}
			p.clean(one)
			p.is(one)
		})
	}
}

// TestDriftBefore restores what is missing before a new bundle comes.
func TestDriftBefore(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x", "two": "x"}}), p.world(world{"a": {"one": "y"}})
	p.applied(one)
	if err := os.Remove(p.dir + Generated + "/rds/a.yaml"); err != nil {
		t.Fatal(err)
	}
	p.serves("one")
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if want := []string{"envoy/rds/a.yaml", "envoy/cds.yaml", "envoy/rds/gwr---ingress.yaml", "envoy/rds/a.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q", p.wrote)
	}
}

// TestCleanLeaves does not remove anything while something else is wrong.
func TestCleanLeaves(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}, "b": {"two": "x"}}), p.world(world{"a": {"one": "x"}})
	p.applied(one)
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	p.wrote = nil
	name := p.dir + Generated + "/rds/a.yaml"
	data, err := os.ReadFile(name)
	if err := errors.Join(err, os.Remove(name)); err != nil {
		t.Fatal(err)
	}
	if done, err := p.engine.Clean(t.Context(), two); done || err != nil || p.wrote != nil {
		t.Error(done, err, p.wrote)
	}
	if err := os.WriteFile(name, data, 0o640); err != nil {
		t.Fatal(err)
	}
	p.envoy.Sync() // Envoy takes the file, as it is a new one
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---x" })
	if done, err := p.engine.Clean(t.Context(), two); done || err != nil || !slices.Equal(p.wrote, []string{"envoy/cds.yaml"}) {
		t.Error(done, err, p.wrote)
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_REJECTED envoy/cds.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	p.envoy.Refuse(nil)
	ctx, cancel := context.WithCancel(t.Context())
	p.onWrite = func(string) { cancel() }
	p.wrote = nil
	if done, err := p.engine.Clean(ctx, two); done || err != context.Canceled || !slices.Equal(p.wrote, []string{"envoy/cds.yaml"}) {
		t.Error(done, err, p.wrote)
	}
}

// TestStuck stops the agent after Envoy refused a cluster. The next bundle does
// not keep that cluster, or Envoy would refuse it as well.
func TestStuck(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
	ctx, cancel := context.WithCancel(t.Context())
	p.onWrite = func(string) { cancel() }
	if _, err := p.engine.Apply(ctx, p.world(world{"a": {"one": "bad"}}), one); err != context.Canceled {
		t.Fatal(err)
	}
	p.start()
	p.onWrite = nil
	p.envoy.Lag(4) // no multiple of the looks that a step begins with
	two := p.world(world{"a": {"one": "y"}})
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if got := p.disk()["cds.yaml"]; !strings.Contains(got, "upstream---x") || strings.Contains(got, "upstream---bad") {
		t.Errorf("cds.yaml:\n%s", got)
	}
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
	p.clean(two)
	p.is(two)
}

// TestAfterRefusal lets Envoy refuse a cluster that no confirmed bundle has. The
// next bundle gets through without it.
func TestAfterRefusal(t *testing.T) {
	bad := world{"a": {"one": "bad"}, "b": {"two": "tls-1"}}
	refuse := func(name string, _ map[string]any) bool { return name == "upstream---bad" }
	t.Run("the first bundle", func(t *testing.T) {
		p := newPod(t)
		p.envoy.Refuse(refuse)
		one := p.world(bad)
		if _, err := p.engine.Apply(t.Context(), one, nil); err != nil {
			t.Fatal(err)
		}
		p.envoy.Start(t)
		_, err := p.engine.Settle(t.Context(), one, nil)
		if r := refused(t, err); r.File != "envoy/cds.yaml" {
			t.Error(r)
		}
		p.start() // no difference
		two := p.world(world{"a": {"one": "x"}})
		if settled, err := p.engine.Apply(t.Context(), two, nil); !settled || err != nil {
			t.Fatal(settled, err)
		}
		p.clean(two)
		p.is(two)
	})
	t.Run("two without Envoy", func(t *testing.T) {
		p := newPod(t)
		one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}})
		p.applied(one)
		p.envoy.Refuse(refuse)
		p.envoy.Stop()
		for _, next := range []*Target{p.world(bad), two} {
			if _, err := p.engine.Apply(t.Context(), next, one); err != nil {
				t.Fatal(err)
			}
		}
		if got := p.disk()["cds.yaml"]; strings.Contains(got, "bad") || !strings.Contains(got, "upstream---x") {
			t.Errorf("cds.yaml:\n%s", got)
		}
		p.envoy.Start(t)
		if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil {
			t.Error(settled, err)
		}
	})
	t.Run("a stop", func(t *testing.T) {
		p := newPod(t)
		one := p.world(world{"a": {"one": "x"}})
		p.applied(one)
		p.envoy.Refuse(refuse)
		ctx, cancel := context.WithCancel(t.Context())
		p.onWrite = func(path string) {
			if path == "envoy/cds.yaml" {
				cancel()
			}
		}
		if _, err := p.engine.Apply(ctx, p.world(bad), one); err != context.Canceled {
			t.Fatal(err)
		}
		p.start()
		p.onWrite = nil
		if settled, err := p.engine.Restore(t.Context(), one); !settled || err != nil {
			t.Error(settled, err)
		}
		if got := p.problems(); got != nil {
			t.Errorf("problems: %q", got)
		}
	})
	t.Run("the cluster is one of the bundle", func(t *testing.T) {
		p := newPod(t)
		one := p.world(world{"a": {"one": "x"}})
		p.applied(one)
		p.wrote = nil
		p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---x" })
		p.envoy.Stop()
		p.envoy.Start(t)
		for range 3 {
			if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
				t.Error(settled, err)
			}
		}
		if got, want := p.problems(), []string{"AGENT_ENVOY_REJECTED envoy/cds.yaml"}; !slices.Equal(got, want) { // once
			t.Errorf("problems: %q", got)
		}
	})
}

// TestEndsAgain lets Envoy end with the new files, and another one start before
// the agent looks.
func TestEndsAgain(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "bad"}})
	p.applied(one)
	p.envoy.Stop()
	if _, err := p.engine.Apply(t.Context(), two, one); err != nil {
		t.Fatal(err)
	}
	start := func() {
		time.Sleep(10 * time.Millisecond) // another time of the socket
		p.envoy.EndWith(func(path string) bool { return path == "cds.yaml" })
		p.envoy.Start(t)
		p.envoy.EndWith(nil)
	}
	start()
	for range 2 {
		if settled, err := p.engine.Settle(t.Context(), two, one); settled || err != nil {
			t.Fatal(settled, err)
		}
	}
	start()
	_, err := p.engine.Settle(t.Context(), two, one)
	if r := refused(t, err); r.Again != source.Never || !strings.HasPrefix(r.Text, "Envoy read the files and ended") {
		t.Error(r)
	}
	if got := p.disk()["cds.yaml"]; strings.Contains(got, "bad") {
		t.Errorf("cds.yaml:\n%s", got)
	}
}

// TestEndsLater lets an Envoy end that had confirmed the files, or that ran
// before they were written. That says nothing about them.
func TestEndsLater(t *testing.T) {
	one := world{"a": {"one": "x"}}
	settle := func(p *pod) {
		p.t.Helper()
		p.engine.young = 0
		for range 2 {
			if settled, err := p.engine.Settle(p.t.Context(), p.world(one), nil); settled || err != nil {
				p.t.Error(settled, err)
			}
		}
	}
	restore := func(p *pod, want bool) {
		p.t.Helper()
		if settled, err := p.engine.Restore(p.t.Context(), p.world(one)); settled != want || err != nil {
			p.t.Error(settled, err)
		}
	}
	t.Run("a new agent", func(t *testing.T) {
		p := newPod(t)
		p.applied(p.world(one))
		p.envoy.Stop()
		p.start()
		restore(p, false)
		settle(p)
	})
	t.Run("the second Envoy", func(t *testing.T) {
		p := newPod(t)
		p.applied(p.world(one))
		p.envoy.Stop()
		time.Sleep(10 * time.Millisecond) // another time of the socket
		p.envoy.Start(t)
		restore(p, true)
		p.envoy.Stop()
		settle(p)
		restore(p, false)
		settle(p)
	})
	t.Run("after a time-out", func(t *testing.T) {
		p := newPod(t)
		p.applied(p.world(one))
		p.onWrite = func(string) {
			p.onWrite = nil
			p.socket.Handle("/stats", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
		}
		_, err := p.engine.Apply(t.Context(), p.world(world{"a": {"one": "y"}}), p.world(one))
		if r := refused(t, err); r.Code != status.EnvoyTimeout {
			t.Error(r)
		}
		p.envoy.Stop()
		settle(p)
	})
}

// TestKeptOfBefore refuses a cluster of the bundle itself while clusters of the
// one before still wait for stage 5. They stay all the time.
func TestKeptOfBefore(t *testing.T) {
	p := newPod(t)
	zero, one := p.world(world{"a": {"one": "w"}}), p.world(world{"a": {"one": "x"}})
	p.applied(zero)
	if settled, err := p.engine.Apply(t.Context(), one, zero); !settled || err != nil {
		t.Fatal(settled, err)
	}
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
	p.onWrite = func(string) {
		if _, ok := p.envoy.Subs()["cds.yaml"].Resources["upstream---w"]; !ok {
			t.Errorf("after %q the cluster is gone", p.wrote)
		}
	}
	settled, err := p.engine.Apply(t.Context(), p.world(world{"a": {"one": "bad"}}), one)
	if r := refused(t, err); !settled || r.File != "envoy/cds.yaml" {
		t.Error(settled, r)
	}
}

// TestEndsEarly lets Envoy end before it can have read a new file.
func TestEndsEarly(t *testing.T) {
	p := newPod(t)
	one, two := p.parts("module 1", "data 1"), p.parts("module 2", "data 2", "y")
	p.applied(one)
	p.onWrite = func(string) { p.onWrite = nil; p.envoy.Stop() }
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
	p.clean(two)
	p.is(two)
}

// TestHangs lets Envoy hang after a write. The files of before are back after two
// time-outs, one for the change and one for the way back.
func TestHangs(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}, "b": {"two": "x"}}), p.world(world{"a": {"one": "y"}, "b": {"two": "tls-1"}})
	p.applied(one)
	p.engine.confirm = time.Second
	p.onWrite = func(path string) {
		if path == "envoy/rds/b.yaml" {
			p.onWrite = nil
			p.socket.Handle("/stats", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
		}
	}
	began := time.Now()
	_, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); r.Code != status.EnvoyTimeout {
		t.Error(r)
	}
	if d := time.Since(began); d < p.engine.confirm || d >= 2*p.engine.confirm {
		t.Errorf("it took %s", d)
	}
	for path, f := range one.Files {
		if got := bundle.Digest([]byte(p.disk()[path])); got != f.SHA256 && path != "cds.yaml" {
			t.Errorf("%s is not as before", path)
		}
	}
}

// TestLost takes the layer of the last bundle away. The next one gets through,
// and a refusal of it is still one of it.
func TestLost(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		p := newPod(t)
		one, two := p.world(world{"a": {"one": "x"}, "b": {"two": "x"}}), p.world(world{"a": {"one": "y"}})
		p.applied(one)
		lost := func() (map[string][]byte, error) { return nil, os.ErrClosed }
		if refuse {
			p.envoy.RefuseVersion(two.Files["rds/a.yaml"].Version)
			p.onWrite = func(string) { one.files = lost }
		} else {
			one.files = lost
		}
		settled, err := p.engine.Apply(t.Context(), two, one)
		if !refuse {
			if !settled || err != nil {
				t.Error(settled, err)
			}
			continue
		}
		if r := refused(t, err); settled || r.Code != status.EnvoyRejected || r.Digest != two.Bundle.Digest {
			t.Error(settled, r)
		}
		if got := p.problems(); len(got) == 0 || !strings.HasPrefix(got[0], "AGENT_STORAGE envoy/") {
			t.Errorf("problems: %q", got)
		}
		for path, data := range p.disk() {
			if data == "" {
				t.Errorf("%s is empty", path)
			}
		}
	}

	// All files are gone, and what they held too.
	p := newPod(t)
	one := p.parts("module", "data")
	p.applied(one)
	if err := errors.Join(os.RemoveAll(p.dir+Data+"/a"), os.Remove(p.dir+Generated+"/rds/a.yaml")); err != nil {
		t.Fatal(err)
	}
	one.files = func() (map[string][]byte, error) { return nil, os.ErrClosed }
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
		t.Error(settled, err)
	}
	if disk, err := p.engine.inData(); err != nil || len(disk) > 0 || p.disk()["rds/a.yaml"] != "" || p.wrote != nil {
		t.Errorf("%q, %v, wrote %q", disk, err, p.wrote)
	}
	if got := p.problems(); len(got) != 4 {
		t.Errorf("problems: %q", got)
	}
}

// TestFull fills the volumes.
func TestFull(t *testing.T) {
	// Each bundle has as much of its own as is left of the volume once the first
	// is there.
	fill := func(name string, n int) string { return strings.Repeat(name, n) }
	size := func(p *pod) (n int64) {
		for path := range p.disk() {
			info, err := os.Stat(filepath.Join(p.dir+Generated, path))
			if err != nil {
				t.Fatal(err)
			}
			n += info.Size()
		}
		return n
	}
	t.Run("modules of before", func(t *testing.T) {
		p := newPod(t)
		one := p.partsOf(world{"a": {"one": "tls-1"}, "b": {"two": "x"}}, fill("1", 9000), "")
		two, three := p.parts(fill("2", 9000), ""), p.parts(fill("3", 9000), "")
		p.applied(one)
		p.engine.generated.Space = size(p) + 9000 + 4000 // two modules, not three
		for _, x := range [][2]*Target{{two, one}, {three, two}} {
			if settled, err := p.engine.Apply(t.Context(), x[0], x[1]); !settled || err != nil {
				t.Fatal(settled, err)
			}
		}
		// Envoy still has the cluster and the listener of the first bundle.
		for path := range one.Files {
			if p.disk()[path] == "" {
				t.Errorf("%s is gone", path)
			}
		}
		p.clean(three)
		p.is(three)
	})
	t.Run("the first bundle", func(t *testing.T) {
		p := newPod(t)
		p.engine.generated.Space, p.engine.data.Space = 9000, 9000
		for _, big := range []*Target{p.parts(fill("1", 10000), ""), p.parts("", fill("1", 10000))} {
			_, err := p.engine.Apply(t.Context(), big, nil)
			if r := refused(t, err); r.Code != status.Storage {
				t.Error(r)
			}
		}
		for _, name := range []string{"2", "3"} {
			next := p.parts(fill(name, 6000), fill(name, 6000))
			if _, err := p.engine.Apply(t.Context(), next, nil); err != nil {
				t.Fatal(err)
			}
			disk, err := p.engine.inData()
			if err != nil {
				t.Fatal(err)
			}
			for path, digest := range next.data {
				if disk[path] != digest {
					t.Errorf("%s: %q on the disk", path, disk[path])
				}
			}
		}
	})
	t.Run("route files", func(t *testing.T) {
		p := newPod(t)
		small, large := world{}, world{}
		for i := range 8 {
			name := fmt.Sprintf("g%d", i)
			small[name], large["a"+name] = map[string]string{"h" + name: "x"}, map[string]string{}
			for j := range 9 {
				large["a"+name][fmt.Sprintf("h%s-%d", name, j)] = "x"
			}
		}
		large["ag0"]["tls"] = "tls-1"
		one, two := p.world(small), p.world(large)
		p.applied(one)
		p.engine.generated.Space = size(p) + 6000
		settled, err := p.engine.Apply(t.Context(), two, one)
		if r := refused(t, err); r.Code != status.Storage || r.Again != source.Never || !settled {
			t.Error(settled, r, r.File)
		}
		if p.disk()["sds/tls-1.yaml"] == "" && strings.Contains(p.disk()["cds.yaml"], "tls-1") {
			t.Error("a cluster lacks its file")
		}
		p.clean(one)
		p.is(one)
	})
	t.Run("the way back", func(t *testing.T) {
		// The volume is full at some file of the new bundle. The files that go
		// back need more than is left, so those of the new one have to go.
		hosts := func(name string, n int, backend string) map[string]string {
			out := map[string]string{}
			for i := range n {
				out[fmt.Sprintf("%s-%d", name, i)] = backend
			}
			return out
		}
		first, next := world{"a": hosts("a", 40, fill("x", 200))}, world{"a": hosts("a", 40, "y")}
		for i := range 20 {
			name := fmt.Sprintf("b%d", i)
			next[name] = hosts(name, 10, "y")
		}
		next["a"]["tls"] = "tls-1"
		p := newPod(t)
		one, two := p.world(first), p.world(next)
		p.applied(one)
		small := size(p)
		if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
		large := size(p)
		backs := 0
		for space := small + 20000; space < large; space += 1000 {
			p := newPod(t)
			p.applied(one)
			p.engine.generated.Space = space
			settled, err := p.engine.Apply(t.Context(), two, one)
			if r := refused(t, err); r.Code != status.Storage || !settled {
				t.Error(space, settled, r, r.File)
			}
			if got := p.problems(); got != nil {
				t.Errorf("%d: problems: %q", space, got)
			}
			if slices.Contains(p.wrote, "envoy/rds/b5.yaml") {
				backs++
			}
			if disk := p.disk(); disk["sds/tls-1.yaml"] == "" && strings.Contains(disk["cds.yaml"], "tls-1") {
				t.Errorf("%d: a cluster lacks its file", space)
			}
			p.clean(one)
			p.is(one)
		}
		if backs == 0 {
			t.Errorf("no volume from %d to %d bytes took any of the new files", small, large)
		}
	})
	t.Run("data", func(t *testing.T) {
		p := newPod(t)
		one, two, three := p.parts("", fill("1", 9000)), p.parts("", fill("2", 9000)), p.parts("", fill("3", 9000))
		p.applied(one)
		p.engine.data.Space = 20000
		if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
		// A request can still need the data of the first one.
		_, err := p.engine.Apply(t.Context(), three, two)
		if r := refused(t, err); r.Code != status.Storage || r.Again != source.Later {
			t.Error(r)
		}
		p.clean(two)
		if settled, err := p.engine.Apply(t.Context(), three, two); !settled || err != nil {
			t.Fatal(settled, err)
		}
	})
}

// TestCleanLooks leaves everything as it is if a module or data is not there.
func TestCleanLooks(t *testing.T) {
	for what, act := range map[string]func(p *pod) (string, error){
		"a link": func(p *pod) (string, error) {
			name := p.dir + Generated + "/wasm"
			return name, errors.Join(os.Rename(name, p.dir+"/x"), os.Symlink(p.dir+"/x", name))
		},
		"no data": func(p *pod) (string, error) {
			return p.dir + Generated + "/wasm", os.RemoveAll(p.dir + Data + "/a")
		},
	} {
		p := newPod(t)
		one, two := p.parts("module", "data"), p.parts("another", "data")
		p.applied(one)
		if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
		name, err := act(p)
		if err != nil {
			t.Fatal(err)
		}
		if done, err := p.engine.Clean(t.Context(), two); done || err != nil {
			t.Error(what, done, err)
		}
		if files, err := os.ReadDir(name); len(files) != 2 {
			t.Error(what, files, err)
		}
	}
}

// TestUnknownBack goes back to a file whose value the agent does not know.
func TestUnknownBack(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.start()
	p.known = false
	one := p.world(w)
	before := p.disk()
	p.known, p.secret = true, "s-2"
	two := p.world(world{"a": {"one": "tls-1"}, "b": {"two": "y"}})
	p.envoy.RefuseVersion(two.Files["rds/b.yaml"].Version)
	settled, err := p.engine.Apply(t.Context(), two, one)
	if refused(t, err); !settled || !slices.Contains(p.wrote, "envoy/sds/tls-1.yaml") {
		t.Errorf("settled %v, wrote %q", settled, p.wrote)
	}
	p.clean(one)
	if !maps.Equal(p.disk(), before) {
		t.Errorf("on the disk: %q", p.disk())
	}
	if !one.Files["sds/tls-1.yaml"].unknown {
		t.Error("the target has changed")
	}
}

// keyed is a world whose route file a has a value in it.
func (p *pod) keyed(w world) *Target {
	p.t.Helper()
	contents, to := w.files(p.t), map[string]string{}
	for host, backend := range w["a"] {
		to[host] = "upstream---" + backend
	}
	r := routes("a", to)
	r["key"] = bundle.Placeholder("secret")
	contents["envoy/rds/a.yaml"] = yaml(p.t, r)
	return p.target(contents)
}

// TestUnknownChanges changes a file whose value the agent does not know.
// Without Envoy the way back can come much later, and the disk has the new value
// by then.
func TestUnknownBackLater(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.start()
	p.known = false
	one := p.world(w)
	before := p.disk()
	p.known, p.secret = true, "s-2"
	p.envoy.Stop()
	for _, backend := range []string{"y", "bad"} { // the second change comes while the first one waits
		if settled, err := p.engine.Apply(t.Context(), p.world(world{"a": {"one": "tls-1"}, "b": {"two": backend}}), one); settled || err != nil {
			t.Fatal(settled, err)
		}
	}
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	settled, err := p.engine.Settle(t.Context(), p.world(world{"a": {"one": "tls-1"}, "b": {"two": "bad"}}), one)
	if refused(t, err); !settled {
		t.Error("the files of before are not back")
	}
	p.clean(one)
	if !maps.Equal(p.disk(), before) {
		t.Errorf("on the disk: %q", p.disk())
	}
	if !one.Files["sds/tls-1.yaml"].unknown || one.held != nil {
		t.Error("the target has changed")
	}
}

// Somebody has changed a file whose value nobody knows. A change that is not about
// this file passes all the same.
func TestUnknownIsLost(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.start()
	p.known = false
	one := p.world(w)
	p.before = one.Files
	if err := p.engine.generated.Write("sds/tls-1.yaml", files.Bytes([]byte("other"))); err != nil {
		t.Fatal(err)
	}
	two := p.world(world{"a": {"one": "tls-1"}, "b": {"two": "y"}})
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if got, want := p.problems(), []string{"AGENT_CREDENTIAL_MISSING envoy/sds/tls-1.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	if cluster, fault := p.envoy.Request("two"); cluster != "upstream---y" {
		t.Error(cluster, fault)
	}
	if got := p.disk()["sds/tls-1.yaml"]; got != "other" {
		t.Errorf("the file holds %q", got)
	}
}

// An Envoy that serves has the value of a file that is gone. The next one would
// refuse the cluster without the file.
func TestUnknownIsGone(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.start()
	p.known = false
	one := p.world(w)
	p.before = one.Files
	two := p.world(world{"a": {"one": "tls-1"}, "b": {"two": "y"}})
	if err := os.Remove(filepath.Join(p.engine.generated.Dir, "sds/tls-1.yaml")); err != nil {
		t.Fatal(err)
	}
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Fatal(settled, err)
	}
	if cluster, fault := p.envoy.Request("two"); cluster != "upstream---y" {
		t.Error(cluster, fault)
	}
	p.envoy.Stop()
	before := p.disk()
	_, err := p.engine.Apply(t.Context(), one, two)
	if r := refused(t, err); r.Code != status.CredentialMissing || r.Again != source.Later || r.File != "envoy/sds/tls-1.yaml" || !maps.Equal(p.disk(), before) {
		t.Errorf("%+v, on the disk: %q", r, p.disk())
	}
}

// A change that fails before its first file for Envoy leaves everything as it was,
// also what waits for Envoy.
func TestWaits(t *testing.T) {
	p := newPod(t)
	one, two, three := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}}), p.parts("module", "data", "z")
	p.applied(one)
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil || !p.engine.Waits(p.world(world{"a": {"one": "y"}})) || p.engine.Waits(one) {
		t.Fatal(settled, err)
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_UNAVAILABLE"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	three.files = func() (map[string][]byte, error) { return nil, os.ErrClosed }
	for range 2 {
		_, err := p.engine.Apply(t.Context(), three, one)
		if r := refused(t, err); r.Code != status.Storage || !p.engine.Waits(two) || p.engine.Waits(three) {
			t.Error(r)
		}
	}
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil || p.engine.Waits(two) {
		t.Error(settled, err)
	}
	if settled, err := p.engine.Apply(t.Context(), one, two); !settled || err != nil || p.engine.Waits(one) {
		t.Error(settled, err)
	}
}

func TestUnknownChanges(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "x", "gone": "x"}, "b": {"two": "x"}}
	p.applied(p.keyed(w))
	p.start()
	p.known = false
	one := p.keyed(w)
	p.before = one.Files
	two := p.keyed(world{"a": {"one": "x"}, "b": {"two": "z"}}) // cds.yaml changes too
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); settled || r.Code != status.CredentialMissing || r.Again != source.Later || r.File != "envoy/rds/a.yaml" || r.Digest != two.Bundle.Digest || p.wrote != nil {
		t.Errorf("settled %v, %v, wrote %q", settled, r, p.wrote)
	}
	// The file is the same in this one.
	three := p.keyed(world{"a": {"one": "x", "gone": "x"}, "b": {"two": "y"}})
	if settled, err := p.engine.Apply(t.Context(), three, one); !settled || err != nil {
		t.Error(settled, err)
	}
	p.clean(three)
	p.is(three)
}

// TestUnknownStopped stops the agent in the middle of a change. Afterwards it does
// not know the value in a file that it had written.
func TestUnknownStopped(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "x"}}
	p.applied(p.keyed(w))
	ctx, cancel := context.WithCancel(t.Context())
	p.onWrite = func(path string) {
		if path == "envoy/rds/a.yaml" {
			cancel()
		}
	}
	if _, err := p.engine.Apply(ctx, p.keyed(world{"a": {"one": "y"}}), p.keyed(w)); err != context.Canceled {
		t.Fatal(err)
	}
	p.start()
	p.onWrite, p.known = nil, false
	one := p.keyed(w)
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
		t.Error(settled, err)
	}
	if got, want := p.problems(), []string{"AGENT_CREDENTIAL_MISSING envoy/rds/a.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
	if done, err := p.engine.Clean(t.Context(), one); done || err != nil {
		t.Error(done, err)
	}
	if cluster, fault := p.envoy.Request("one"); cluster != "upstream---y" {
		t.Error(cluster, fault)
	}
	// A bundle that comes meanwhile has all its values.
	p.known = true
	two := p.keyed(world{"a": {"one": "z"}})
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
	p.clean(two)
	p.is(two)
}

// TestUnknown restores a file whose value the agent does not know.
func TestUnknown(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.known = false
	one := p.world(w)
	if settled, err := p.engine.Restore(t.Context(), one); !settled || err != nil || p.wrote != nil {
		t.Error(settled, err, p.wrote)
	}
	p.clean(one)
	if p.disk()["sds/tls-1.yaml"] == "" {
		t.Fatal("the file is gone")
	}
	if err := errors.Join(os.Remove(p.dir+Generated+"/sds/tls-1.yaml"), os.Remove(p.dir+Generated+"/rds/b.yaml")); err != nil {
		t.Fatal(err)
	}
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil || !slices.Equal(p.wrote, []string{"envoy/rds/b.yaml"}) {
		t.Error(settled, err, p.wrote)
	}
	if got, want := p.problems(), []string{"AGENT_CREDENTIAL_MISSING envoy/sds/tls-1.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
}

// TestStageThree refuses one of two route files that come together. The other one
// uses a new cluster already, which therefore stays on the way back.
func TestStageThree(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}, "b": {"two": "y"}}), p.world(world{"a": {"one": "v"}, "b": {"two": "bad"}})
	p.applied(one)
	p.envoy.Refuse(func(name string, r map[string]any) bool {
		return name == "b" && r["virtual_hosts"] != nil && strings.Contains(fmt.Sprint(r), "bad")
	})
	p.serves("one", "two")
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); !settled || r.File != "envoy/rds/b.yaml" {
		t.Error(settled, r)
	}
	p.clean(one)
	p.is(one)
}

// TestOwnRefusal refuses a new value of the bundle that runs.
func TestOwnRefusal(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}}
	old := p.world(w)
	p.applied(old)
	p.secret = "s-2"
	p.envoy.Refuse(func(_ string, r map[string]any) bool { return r["key"] == "s-2" })
	settled, err := p.engine.Apply(t.Context(), p.world(w), old)
	if r := refused(t, err); !settled || r.Text != "Envoy refused the file; its log says why; the gateway goes back to the files of before" {
		t.Error(settled, r)
	}
	p.is(old)
}

// TestStopOnTheWayBack ends the agent while it goes back. That is no verdict on
// the bundle.
func TestStopOnTheWayBack(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "bad"}})
	p.applied(one)
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---bad" })
	ctx, cancel := context.WithCancel(t.Context())
	p.onWrite = func(string) {
		if len(p.wrote) == 2 {
			cancel()
		}
	}
	if settled, err := p.engine.Apply(ctx, two, one); settled || err != context.Canceled {
		t.Error(settled, err)
	}
}

// TestEndsAfterLook lets the agent look at files that an Envoy is just reading.
// It writes nothing, so the end of that Envoy still says something about them.
func TestEndsAfterLook(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "bad"}})
	p.applied(one)
	p.envoy.Stop()
	if _, err := p.engine.Apply(t.Context(), two, one); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Starting(100)
	p.envoy.Start(t)
	p.wrote = nil
	if settled, err := p.engine.Restore(t.Context(), two); settled || err != nil || p.wrote != nil {
		t.Fatal(settled, err, p.wrote)
	}
	p.envoy.Stop()
	p.engine.young = 0
	_, err := p.engine.Settle(t.Context(), two, one)
	if r := refused(t, err); r.Again != source.Never || !strings.HasPrefix(r.Text, "Envoy read the files and ended") {
		t.Error(r)
	}
}

// TestToldAgain reports a fault once, and again after everything was fine.
func TestToldAgain(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	for range 2 {
		if err := p.engine.generated.Write("cds.yaml", files.Bytes([]byte("resources: []\n"))); err != nil {
			t.Fatal(err)
		}
		p.envoy.Sync()
		p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---x" })
		for range 2 {
			if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
				t.Error(settled, err)
			}
		}
		if got, want := p.problems(), []string{"AGENT_ENVOY_REJECTED envoy/cds.yaml"}; !slices.Equal(got, want) {
			t.Errorf("problems: %q", got)
		}
		p.envoy.Refuse(nil)
		if settled, err := p.engine.Restore(t.Context(), one); !settled || err != nil {
			t.Error(settled, err)
		}
		p.log.Reset()
	}
}

// TestToldOnce tries a change again whose way back has the same fault.
func TestToldOnce(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}})
	p.applied(one)
	for range 2 {
		p.envoy.Ignore(func(path string) bool { return path == "rds/a.yaml" })
		for range 2 {
			if _, err := p.engine.Apply(t.Context(), two, one); refused(t, err).Code != status.EnvoyTimeout {
				t.Error(err)
			}
		}
		if got, want := p.problems(), []string{"AGENT_ENVOY_TIMEOUT envoy/rds/a.yaml"}; !slices.Equal(got, want) {
			t.Errorf("problems: %q", got)
		}
		p.envoy.Ignore(nil)
		p.log.Reset()
		for _, next := range []*Target{two, one} {
			if settled, err := p.engine.Apply(t.Context(), next, one); !settled || err != nil {
				t.Fatal(settled, err)
			}
		}
	}
}

// TestRestoreAlone goes back without Envoy. It can start at any moment, so the
// clusters stay that the files on the disk need.
func TestRestoreAlone(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"b": {"one": "y"}})
	p.applied(one)
	ctx, cancel := context.WithCancel(t.Context())
	p.onWrite = func(path string) {
		if path == "envoy/rds/gwr---ingress.yaml" {
			cancel()
		}
	}
	if _, err := p.engine.Apply(ctx, two, one); err != context.Canceled {
		t.Fatal(err)
	}
	p.envoy.Stop()
	p.start()
	p.onWrite = func(string) {
		if got := p.disk()["cds.yaml"]; !strings.Contains(got, "hcm---b") {
			t.Errorf("after %q cds.yaml lacks a cluster", p.wrote)
		}
	}
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
		t.Error(settled, err)
	}
}

// TestSilentLater lets Envoy fall silent before the first file for it.
func TestSilentLater(t *testing.T) {
	silent := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}, "b": {"two": "x"}}), p.parts("module", "data", "y")
	p.applied(one)
	p.onWrite = func(path string) { p.socket.Handle("/stats", silent) }
	settled, err := p.engine.Apply(t.Context(), two, one)
	if r := refused(t, err); settled || r.Code != status.EnvoyUnavailable || r.Again != source.Soon || !strings.Contains(r.Text, "500") {
		t.Error(settled, r)
	}
	if len(p.wrote) != 3 {
		t.Errorf("wrote %q", p.wrote)
	}

	// A run that restores waits for it once, and then writes the rest.
	p = newPod(t)
	p.applied(one)
	p.engine.confirm = 2 * time.Second
	for _, path := range []string{"rds/a.yaml", "rds/gwr---ingress.yaml"} {
		if err := os.Remove(filepath.Join(p.dir+Generated, path)); err != nil {
			t.Fatal(err)
		}
	}
	data := p.parts("module", "data", "x")
	p.onWrite = func(string) { p.socket.Handle("/stats", silent) }
	began := time.Now()
	if settled, err := p.engine.Restore(t.Context(), data); settled || err != nil {
		t.Error(settled, err)
	}
	if d := time.Since(began); d < p.engine.confirm || d >= 2*p.engine.confirm {
		t.Errorf("it took %s", d)
	}
	for path := range data.Files {
		if p.disk()[path] == "" {
			t.Errorf("%s is missing", path)
		}
	}
}

// TestFirstLive applies the first bundle to an Envoy that runs already. It refuses
// a listener without its route files.
func TestFirstLive(t *testing.T) {
	p := newPod(t)
	p.envoy.Start(t)
	one := p.world(world{"a": {"one": "x"}})
	if settled, err := p.engine.Apply(t.Context(), one, nil); !settled || err != nil {
		t.Fatal(settled, err)
	}
	p.is(one)
}

// TestOwnFault goes back to files of which Envoy refuses a cluster as well. The
// agent says so, and does not count them as confirmed.
func TestOwnFault(t *testing.T) {
	p := newPod(t)
	one, two := p.world(world{"a": {"one": "x"}}), p.world(world{"b": {"one": "y"}})
	p.applied(one)
	p.envoy.Stop()
	if _, err := p.engine.Apply(t.Context(), two, one); err != nil {
		t.Fatal(err)
	}
	p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "upstream---x" || name == "upstream---y" })
	p.envoy.Start(t)
	settled, err := p.engine.Settle(t.Context(), two, one)
	if refused(t, err); settled {
		t.Error("files that Envoy refuses count as confirmed")
	}
	if got, want := p.problems(), []string{"AGENT_ENVOY_UNAVAILABLE", "AGENT_ENVOY_REJECTED envoy/cds.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}
}

// TestUnknownGone writes a new value while the file with the old one, which
// nobody knows any more, is gone from the disk. Nothing is wrong then.
func TestUnknownGone(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "x"}}
	p.applied(p.keyed(w))
	p.start()
	p.known = false
	one := p.keyed(w)
	p.known, p.secret = true, "s-2"
	two := p.keyed(w)
	if err := os.Remove(p.dir + Generated + "/rds/a.yaml"); err != nil {
		t.Fatal(err)
	}
	if settled, err := p.engine.Apply(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
	p.is(two)
}

// TestEndsInRestore restores a file for an Envoy that then ends. That is no fault
// of the file.
func TestEndsInRestore(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "x"}})
	p.applied(one)
	if err := p.engine.generated.Write("cds.yaml", files.Bytes([]byte("resources: []\n"))); err != nil {
		t.Fatal(err)
	}
	p.envoy.Sync()
	p.onWrite = func(string) { p.envoy.Stop() }
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
		t.Error(settled, err)
	}
	if got := p.problems(); got != nil {
		t.Errorf("problems: %q", got)
	}
}

// TestClusterWithoutFile applies a bundle after a restart of the node. The last one
// has a certificate that nobody knows any more, so its cluster cannot stay.
func TestClusterWithoutFile(t *testing.T) {
	p := newPod(t)
	w := world{"a": {"one": "tls-1"}, "b": {"two": "x"}}
	p.applied(p.world(w))
	p.envoy.Stop()
	p.start()
	p.known = false
	one := p.world(w)
	p.known = true
	two := p.world(world{"b": {"two": "y"}})
	for path := range one.Files {
		if err := os.Remove(filepath.Join(p.dir+Generated, path)); err != nil {
			t.Fatal(err)
		}
	}
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if got := p.disk()["cds.yaml"]; strings.Contains(got, "upstream---tls-1") || !strings.Contains(got, "upstream---x") {
		t.Errorf("cds.yaml:\n%s", got)
	}
	time.Sleep(10 * time.Millisecond) // another time of the socket
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), two, one); !settled || err != nil {
		t.Error(settled, err)
	}
}

// TestStillStarting writes again while an Envoy starts, which ends for another
// reason. The next one that starts has not read the new files yet.
func TestStillStarting(t *testing.T) {
	p := newPod(t)
	one, two, three := p.world(world{"a": {"one": "x"}}), p.world(world{"a": {"one": "y"}}), p.world(world{"a": {"one": "z"}})
	p.applied(one)
	p.envoy.Stop()
	for _, next := range []*Target{two, three} {
		if settled, err := p.engine.Apply(t.Context(), next, one); settled || err != nil {
			t.Fatal(settled, err)
		}
		time.Sleep(10 * time.Millisecond) // another time of the socket
		p.envoy.Starting(1)
		p.envoy.Start(t)
		if settled, err := p.engine.Settle(t.Context(), next, one); settled || err != nil {
			t.Fatal(settled, err)
		}
		p.envoy.Stop()
	}
	p.envoy.Start(t)
	if settled, err := p.engine.Settle(t.Context(), three, one); !settled || err != nil {
		t.Error(settled, err)
	}
}

// TestRestoreWaitsOnce restores files of two stages while Envoy takes none.
func TestRestoreWaitsOnce(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "tls-1"}})
	p.applied(one)
	p.envoy.Ignore(func(string) bool { return true })
	for _, path := range []string{"cds.yaml", "rds/a.yaml", "lds.yaml"} {
		if err := os.WriteFile(filepath.Join(p.dir+Generated, path), []byte("resources: []\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	p.engine.confirm = time.Second
	began := time.Now()
	if settled, err := p.engine.Restore(t.Context(), one); settled || err != nil {
		t.Error(settled, err)
	}
	if d := time.Since(began); d < p.engine.confirm || d >= 2*p.engine.confirm {
		t.Errorf("it took %s", d)
	}
	if want := []string{"envoy/cds.yaml", "envoy/rds/a.yaml", "envoy/lds.yaml"}; !slices.Equal(p.wrote, want) {
		t.Errorf("wrote %q", p.wrote)
	}
}

// TestUnknownStays changes a bundle without Envoy while somebody has edited a file
// whose value the agent does not know. The other files are written.
func TestUnknownStays(t *testing.T) {
	p := newPod(t)
	p.applied(p.world(world{"a": {"one": "tls-1"}}))
	p.start()
	p.known = false
	one, two := p.world(world{"a": {"one": "tls-1"}}), p.world(world{"a": {"one": "tls-1", "two": "x"}})
	name := filepath.Join(p.dir+Generated, "sds/tls-1.yaml")
	if err := os.WriteFile(name, []byte("resources: []\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	p.envoy.Stop()
	if settled, err := p.engine.Apply(t.Context(), two, one); settled || err != nil {
		t.Fatal(settled, err)
	}
	if got := p.disk(); !strings.Contains(got["rds/a.yaml"], "upstream---x") || got["sds/tls-1.yaml"] != "resources: []\n" {
		t.Errorf("on the disk: %q", got)
	}
	if got, want := p.problems(), []string{"AGENT_CREDENTIAL_MISSING envoy/sds/tls-1.yaml"}; !slices.Equal(got, want) {
		t.Errorf("problems: %q", got)
	}

	// Nobody goes back to what somebody has edited.
	two.hold(p.engine.generated)
	if len(two.held) != 0 {
		t.Errorf("held: %q", two.held)
	}
	two.release()

	// If the file is gone too, the agent restores the others.
	p.start()
	if err := errors.Join(os.Remove(name), os.Remove(p.dir+Generated+"/rds/a.yaml")); err != nil {
		t.Fatal(err)
	}
	if settled, err := p.engine.Restore(t.Context(), two); settled || err != nil {
		t.Fatal(settled, err)
	}
	if got := p.disk(); !strings.Contains(got["rds/a.yaml"], "upstream---x") || got["sds/tls-1.yaml"] != "" {
		t.Errorf("on the disk: %q", got)
	}
}

// TestAwayTwice says once for each time that Envoy is away that it confirms the
// files later.
func TestAwayTwice(t *testing.T) {
	p := newPod(t)
	one := p.world(world{"a": {"one": "tls-1"}, "b": {"two": "x"}})
	p.applied(one)
	for range 2 {
		p.envoy.Stop()
		next := one
		for _, backend := range []string{"y", "z"} {
			next = p.world(world{"a": {"one": backend}, "b": {"two": backend}})
			if settled, err := p.engine.Apply(t.Context(), next, one); settled || err != nil {
				t.Fatal(settled, err)
			}
		}
		if got, want := p.problems(), []string{"AGENT_ENVOY_UNAVAILABLE"}; !slices.Equal(got, want) {
			t.Errorf("problems: %q", got)
		}
		p.envoy.Start(t)
		if settled, err := p.engine.Settle(t.Context(), next, one); !settled || err != nil {
			t.Fatal(settled, err)
		}
		if settled, err := p.engine.Apply(t.Context(), one, next); !settled || err != nil {
			t.Fatal(settled, err)
		}
		p.log.Reset()
	}
}

func TestDomains(t *testing.T) {
	data := yaml(t, map[string]any{"name": "a", "x": []any{map[string]any{"domains": []any{"no"}}}, "virtual_hosts": []any{
		map[string]any{"name": "h", "domains": []any{"one", "two"}, "request_headers_to_remove": []any{"no"}},
	}})
	if got := slices.Sorted(maps.Keys(domains(data))); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("got %q", got)
	}
}
