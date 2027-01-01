package render_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/agent/apply"
	"github.com/symplegate/symplegate/internal/agent/source"
	agentstatus "github.com/symplegate/symplegate/internal/agent/status"
)

// stop is an agent that ends after some writes: a context that is over then.
func (g *gateway) stop(after int) (context.Context, *int) {
	ctx, cancel := context.WithCancel(g.t.Context())
	n := new(int)
	g.agent.engine.After = func(string) {
		if *n++; *n == after {
			cancel()
		}
	}
	return ctx, n
}

// restart is an agent that begins anew in the same pod.
func (g *gateway) restart() {
	bundle, applied := g.agent.bundle, g.agent.applied
	g.newAgent()
	g.agent.bundle, g.agent.applied = bundle, applied
}

// Spec 004, criterion 30: the agent stops after every single write of a change
// and then goes back or on. No request is lost, and none passes unchecked.
func TestStops(t *testing.T) {
	const drain = 1
	invoices, watch := serve(t, nil), &service{}
	other := serve(t, nil)
	before := platform(t).group("billing", `  apis:
    invoices: { host: invoices.example.com, upstream: http://invoices.internal, policies: [ { ref: acme-check@1 } ] }
    payments: { host: payments.example.com, upstream: http://invoices.internal, policies: [ { ref: acme-watch@1 } ] }
`).group("sales", `  apis:
    orders: { host: orders.example.com, upstream: http://invoices.internal }
`)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices, "other.internal": other}, drain: drain,
		services: map[string]*service{"acme-check": {}, "acme-watch": watch}, repo: before})
	old := g.agent.applied

	// An API moves to another group, one gets another backend, and one comes.
	g.repo = platform(t).group("billing", `  apis:
    invoices: { host: invoices.example.com, upstream: http://other.internal, policies: [ { ref: acme-check@1 } ] }
`).group("sales", `  apis:
    orders: { host: orders.example.com, upstream: http://invoices.internal }
    payments: { host: payments.example.com, upstream: http://invoices.internal, policies: [ { ref: acme-watch@1 } ] }
`).group("extra", `  apis:
    returns: { host: returns.example.com, upstream: http://invoices.internal }
`)
	g.render()
	next := g.target(now)

	// clean waits as the agent does.
	clean := func(ctx context.Context, target *apply.Target) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After((drain*1000 + 200) * time.Millisecond):
		}
		done, err := g.agent.engine.Clean(ctx, target)
		if err == nil && !done {
			err = errors.New("stage 5 did not end")
		}
		return err
	}
	restore := func(target *apply.Target) {
		if settled, err := g.agent.engine.Restore(t.Context(), target); !settled || err != nil {
			t.Fatalf("settled %v, %v\n%s", settled, err, &g.agent.log)
		}
		if err := clean(t.Context(), target); err != nil {
			t.Fatal(err)
		}
	}
	stops := 0
	var payments []response
	happens := func() {
		for after, ended := 1, false; !ended; after++ {
			for _, back := range []bool{true, false} {
				ctx, n := g.stop(after)
				_, err := g.agent.engine.Apply(ctx, next, old)
				if err == nil {
					err = clean(ctx, next)
				}
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Fatalf("%v\n%s", err, &g.agent.log)
				}
				ended = *n < after
				if stops++; back {
					// The agent died while it wrote the next file.
					if err := os.WriteFile(filepath.Join(g.dir, apply.Generated, ".tmp"), []byte("\"resou"), 0o640); err != nil {
						t.Fatal(err)
					}
				}
				g.restart()
				if !back {
					restore(next)
				}
				restore(old)
			}
		}
	}
	total := 0
	check := func(answers []response) {
		for _, r := range answers {
			if total++; r.status != 200 {
				t.Errorf("%v", r)
			}
		}
	}
	check(g.during(request{}, func() {
		check(g.during(request{host: "orders.example.com"}, func() {
			payments = g.during(request{host: "payments.example.com"}, happens)
		}))
	}))
	check(payments)
	if n := watch.requests(); n != len(payments) {
		t.Errorf("the service saw %d of %d requests", n, len(payments))
	}
	if stops != 2*8 { // after each of 7 writes, and at the end
		t.Errorf("%d stops", stops)
	}
	t.Logf("%d stops, %d requests", stops, total)
}

// Spec 004, criterion 5: Envoy refuses a file of each stage, and the agent goes
// back.
func TestRefused(t *testing.T) {
	invoices, orders := serveTLS(t, "invoices.internal", nil, nil), serve(t, nil)
	cert, key := texts(t, authority.issue(t, "gateway"))
	const spec = `  apis:
    invoices: { host: invoices.example.com, upstream: https://invoices.internal, upstreamTls: { clientCertificate: { credential: tls/billing } } }
`
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices, "orders.internal": orders}, drain: 1, repo: platform(t).group("billing", spec),
		credentials: map[string][]string{}, pairs: map[string][2]string{"tls/billing": {cert, key}}})
	old, versions := g.agent.applied, g.running()
	g.repo.group("billing", strings.Replace(spec, "invoices.internal", "invoices.internal/v2", 1)+"    returns: { host: returns.example.com, upstream: http://orders.internal }\n").
		group("sales", "  apis:\n    orders: { host: orders.example.com, upstream: http://orders.internal }\n")
	for _, c := range []struct{ file, old, new string }{
		{"envoy/sds/upstream---billing---invoices.yaml", `"certificate_chain"`, `"ocsp_staple"`},
		{"envoy/cds.yaml", `"connect_timeout": "5s"`, `"connect_timeout": "-5s"`},
		{"envoy/rds/billing.yaml", `"cluster": "upstream---billing---returns"`, `"cluster": ""`},
		{"envoy/lds.yaml", `"max_concurrent_streams": 100`, `"max_concurrent_streams": 0`},
		{"envoy/rds/spg---ingress.yaml", `"cluster": "hcm---sales"`, `"cluster": ""`},
	} {
		g.tamper = func(path string, data []byte) []byte {
			if path != c.file {
				return data
			}
			out := bytes.Replace(data, []byte(c.old), []byte(c.new), 1)
			if bytes.Equal(out, data) {
				t.Fatalf("%s has no %s", path, c.old)
			}
			return out
		}
		g.render()
		var settled bool
		var err error
		for _, r := range g.during(request{}, func() { settled, err = g.agent.engine.Apply(t.Context(), g.target(now), old) }) {
			if r.status != 200 {
				t.Errorf("%s: %v", c.file, r)
			}
		}
		refusal := (*source.Refusal)(nil)
		if !errors.As(err, &refusal) || refusal.Code != agentstatus.EnvoyRejected || refusal.File != c.file || refusal.Again != source.Never || !settled || g.agent.log.Len() > 0 {
			t.Errorf("%s: settled %v, %v\n%s", c.file, settled, err, &g.agent.log)
		}
		time.Sleep(1200 * time.Millisecond)
		g.clean()
		g.eventually(c.file+": Envoy runs the files of before", func() bool { return slices.Equal(g.running(), versions) })
	}
	// The same bundle without the mistake passes.
	g.tamper = nil
	g.change()
	g.send(request{host: "orders.example.com"}).expect(t, "afterwards", 200, "")
}

// A group comes back while its route file still waits for stage 5. No request
// passes with the routes in that file, which lack a policy.
func TestGroupReturns(t *testing.T) {
	invoices, watch := serve(t, nil), &service{}
	const plain, checked = "    payments: { host: payments.example.com, upstream: http://invoices.internal }\n",
		"    payments: { host: payments.example.com, upstream: http://invoices.internal, policies: [ { ref: acme-watch@1 } ] }\n"
	const others = "    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n"
	const orders = "    orders: { host: orders.example.com, upstream: http://invoices.internal }\n"
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, services: map[string]*service{"acme-watch": watch},
		repo: platform(t).group("billing", "  apis:\n"+plain+others).group("sales", "  apis:\n"+orders)})
	apply := func() {
		t.Helper()
		g.render()
		next := g.target(now)
		if settled, err := g.agent.engine.Apply(t.Context(), next, g.agent.applied); !settled || err != nil {
			t.Fatalf("settled %v, %v", settled, err)
		}
		g.agent.applied = next
	}
	g.repo = platform(t).group("sales", "  apis:\n"+orders+others+checked)
	apply()
	g.repo = platform(t).group("billing", "  apis:\n"+checked).group("sales", "  apis:\n"+orders+others)
	answers := g.during(request{host: "payments.example.com"}, apply)
	for _, r := range answers {
		if r.status != 200 {
			t.Errorf("%v", r)
		}
	}
	if n := watch.requests(); n != len(answers) {
		t.Errorf("the service saw %d of %d requests", n, len(answers))
	}
}

// Envoy refuses a cluster of the first bundle of a pod. The next bundle does not
// have it, and passes.
func TestFirstRefused(t *testing.T) {
	invoices := serve(t, nil)
	const good, bad = "    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n",
		"    returns: { host: returns.example.com, upstream: http://invoices.internal }\n"
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, repo: platform(t).group("billing", "  apis:\n"+good)})
	// A new agent, which knows of no bundle before. The files lie there.
	g.restart()
	g.agent.applied = nil
	g.repo = platform(t).group("sales", "  apis:\n"+bad)
	g.tamper = func(path string, data []byte) []byte {
		if path != "envoy/cds.yaml" {
			return data
		}
		return bytes.Replace(data, []byte(`"connect_timeout": "5s"`), []byte(`"connect_timeout": "-5s"`), 1)
	}
	g.render()
	_, err := g.agent.engine.Apply(t.Context(), g.target(now), nil)
	if refusal := (*source.Refusal)(nil); !errors.As(err, &refusal) || refusal.File != "envoy/cds.yaml" {
		t.Fatal(err)
	}
	g.tamper = nil
	g.repo = platform(t).group("billing", "  apis:\n"+good)
	g.render()
	if settled, err := g.agent.engine.Apply(t.Context(), g.target(now), nil); !settled || err != nil {
		t.Errorf("settled %v, %v", settled, err)
	}
	g.send(request{}).expect(t, "afterwards", 200, "")
}

// running returns the versions of the files that Envoy runs, with their
// subscriptions.
func (g *gateway) running() []string {
	lines := strings.Split(strings.TrimSpace(g.ask("/stats?filter=version_text")), "\n")
	slices.Sort(lines)
	return lines
}

// Envoy takes the good part of a cds.yaml or lds.yaml that it refuses. That is why
// the agent goes back.
func TestTakenInPart(t *testing.T) {
	invoices := serve(t, nil)
	const spec = "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n"
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, repo: platform(t).group("billing", spec)})
	g.repo.group("sales", "  apis:\n    orders: { host: orders.example.com, upstream: http://invoices.internal }\n")
	files := map[string][]byte{}
	g.tamper = func(path string, data []byte) []byte { files[path] = data; return data }
	g.render()
	put := func(file, data string) {
		path := g.dir + apply.Generated + "/" + file
		if err := errors.Join(os.WriteFile(path+".new", []byte(data), 0o640), os.Rename(path+".new", path)); err != nil {
			t.Fatal(err)
		}
	}
	put("rds/sales.yaml", string(files["envoy/rds/sales.yaml"]))
	for _, c := range []struct{ file, stats, old, new, list, added string }{
		{"cds.yaml", "cluster_manager.cds", `"type": "STRICT_DNS"`, `"type": "ORIGINAL_DST"`, "/clusters", "upstream---sales---orders::"},
		{"lds.yaml", "listener_manager.lds", "/rds/billing.yaml", "/rds/none.yaml", "/listeners", "sales::"},
	} {
		first, rest, ok := strings.Cut(string(files["envoy/"+c.file]), c.old) // that of billing, which is before sales
		if !ok {
			t.Fatalf("%s has no %s", c.file, c.old)
		}
		put(c.file, first+c.new+rest)
		g.eventually("Envoy refuses "+c.file, func() bool {
			return strings.Contains(g.ask("/stats?filter="+c.stats+".update_rejected"), "update_rejected: 1")
		})
		if got := g.ask(c.list); !strings.Contains(got, c.added) {
			t.Errorf("%s: Envoy has not taken %s:\n%s", c.file, c.added, got)
		}
	}
	g.send(request{}).expect(t, "the API with the mistake", 200, "")
}

// An API gets another backend. The new one can see the path and the host of the
// old one, but only until the route file is confirmed.
func TestNewUpstream(t *testing.T) {
	old, other := serve(t, nil), serve(t, nil)
	const spec = "  apis:\n    invoices: { host: invoices.example.com, upstream: http://old.internal/v1 }\n"
	g := start(t, setup{backends: map[string]*backend{"old.internal": old, "other.internal": other}, repo: platform(t).group("billing", spec)})
	g.repo.group("billing", strings.Replace(spec, "old.internal/v1", "other.internal/v2", 1))
	g.render()
	for _, r := range g.during(request{}, func() { g.write(now) }) {
		if r.status != 200 {
			t.Errorf("%v", r)
		}
	}
	other.mu.Lock()
	for _, c := range other.seen {
		if got := c.host + c.path; got != "old.internal/v1/" && got != "other.internal/v2/" {
			t.Errorf("during the change: %s", got)
		}
	}
	other.mu.Unlock()
	for range 20 {
		if c := other.got(g.send(request{}).id); len(c) != 1 || c[0].host+c[0].path != "other.internal/v2/" {
			t.Errorf("after the change: %v", c)
		}
	}
}

// Envoy ends after each file of a change, and starts again. The agent goes back.
func TestEnvoyEnds(t *testing.T) {
	invoices := serve(t, nil)
	const spec = "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n"
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, repo: platform(t).group("billing", spec)})
	old, versions := g.agent.applied, g.running()
	g.repo.group("sales", "  apis:\n    orders: { host: orders.example.com, upstream: http://invoices.internal }\n")
	g.render()
	for _, last := range []string{"envoy/cds.yaml", "envoy/rds/sales.yaml", "envoy/lds.yaml", "envoy/rds/spg---ingress.yaml"} {
		g.agent.engine.After = func(path string) {
			if path == last {
				g.agent.engine.After = func(string) {}
				g.kill()
			}
		}
		settled, err := g.agent.engine.Apply(t.Context(), g.target(now), old)
		refusal := (*source.Refusal)(nil)
		if !errors.As(err, &refusal) || refusal.Code != agentstatus.EnvoyRejected || refusal.Again != source.Never || settled ||
			!strings.HasPrefix(refusal.Text, "Envoy ended after the agent had written "+last+"; ") {
			t.Fatalf("%s: settled %v, %v", last, settled, err)
		}
		g.launch()
		g.clean()
		if got := g.running(); !slices.Equal(got, versions) {
			t.Errorf("%s: Envoy runs %q, want %q", last, got, versions)
		}
		g.send(request{}).expect(t, "after the restart", 200, "")
	}
}

// Spec 004, criterion 6: Envoy refuses the listeners or the public routes when it
// starts. It is LIVE then, and the agent sees the refusal.
func TestStartRefused(t *testing.T) {
	invoices := serve(t, nil)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices},
		repo: platform(t).group("billing", "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n")})
	for _, c := range []struct{ file, old, new string }{
		{"envoy/lds.yaml", `"max_concurrent_streams": 100`, `"max_concurrent_streams": 0`},
		{"envoy/rds/spg---ingress.yaml", `"cluster": "hcm---billing"`, `"cluster": ""`},
	} {
		g.kill()
		g.restart()
		g.agent.applied = nil
		g.tamper = func(path string, data []byte) []byte {
			if path == c.file {
				return bytes.ReplaceAll(data, []byte(c.old), []byte(c.new))
			}
			return data
		}
		g.render()
		next := g.target(now)
		if settled, err := g.agent.engine.Apply(t.Context(), next, nil); settled || err != nil {
			t.Fatalf("%s: settled %v, %v", c.file, settled, err)
		}
		g.boot()
		refusal := (*source.Refusal)(nil)
		g.eventually("the agent sees that Envoy refuses "+c.file, func() bool {
			settled, err := g.settle(next)
			if settled {
				t.Fatalf("%s is confirmed", c.file)
			}
			return errors.As(err, &refusal)
		})
		if refusal.Code != agentstatus.EnvoyRejected || refusal.File != c.file {
			t.Errorf("%s: %v", c.file, refusal)
		}
		if got := strings.TrimSpace(g.ask("/ready")); got != "LIVE" {
			t.Errorf("%s: Envoy is %s", c.file, got)
		}
	}
}

// Spec 004, criterion 30: a bundle brings new releases of the services that check
// the requests, another module and listeners with more slots. Envoy first refuses
// its last file, so the agent goes back before it goes on. No request is lost, and
// each is checked.
func TestNewReleases(t *testing.T) {
	const drain = 15
	invoices := serve(t, nil)
	slow := func(message) verdict { time.Sleep(100 * time.Millisecond); return verdict{} }
	services := map[string]*service{}
	for _, name := range []string{"acme-check", "acme-check-2", "acme-watch", "acme-watch-2"} {
		services[name] = &service{decide: slow}
	}
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, services: services, drain: drain,
		repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: acme-probe@1 }, { ref: acme-check@1 } ]
    payments:
      host: payments.example.com
      upstream: http://invoices.internal
      policies: [ { ref: acme-watch@1 } ]
`)})
	for _, name := range []string{"acme-check", "acme-watch"} { // onFailure is deny for one and allow for the other
		g.repo.edit(t, "platform/definitions/"+name+".yaml", "service: "+name, "service: "+name+"-2")
	}
	var policies strings.Builder
	for i := range 33 {
		fmt.Fprintf(&policies, "        - { ref: spg-header-mutation@1, id: h%d, config: { request: { set: { x-h%d: \"1\" } } } }\n", i, i)
	}
	g.repo.edit(t, "groups/billing/group.yaml", "policies: [ { ref: acme-probe@1 }, { ref: acme-check@1 } ]\n",
		"policies:\n        - { ref: acme-probe@1 }\n        - { ref: acme-check@1 }\n"+policies.String())
	module := modules["acme-probe"]
	modules["acme-probe"] = append(slices.Clone(module), 0, 2, 1, 'x') // a section that says nothing
	defer func() { modules["acme-probe"] = module }()

	g.tamper = func(path string, data []byte) []byte {
		if path != "envoy/rds/spg---ingress.yaml" {
			return data
		}
		return bytes.Replace(data, []byte(`"cluster": "hcm---billing"`), []byte(`"cluster": ""`), 1)
	}
	g.render()
	bad := g.target(now)
	var payments []response
	answers := g.during(request{}, func() {
		payments = g.during(request{host: "payments.example.com"}, func() {
			settled, err := g.agent.engine.Apply(t.Context(), bad, g.agent.applied)
			if refusal := (*source.Refusal)(nil); !errors.As(err, &refusal) || refusal.File != "envoy/rds/spg---ingress.yaml" || !settled {
				t.Errorf("settled %v, %v", settled, err)
			}
			time.Sleep((drain + 1) * time.Second)
			g.clean()
			g.tamper = nil
			g.change()
			time.Sleep((drain + 1) * time.Second)
			g.clean()
			time.Sleep(time.Second)
		})
	})
	for what, c := range map[string]struct {
		answers  []response
		services [2]*service
	}{
		"check": {answers, [2]*service{services["acme-check"], services["acme-check-2"]}},
		"watch": {payments, [2]*service{services["acme-watch"], services["acme-watch-2"]}},
	} {
		for _, r := range c.answers {
			if r.status != 200 {
				t.Errorf("%s: %v", what, r)
			}
		}
		if a, b := c.services[0].requests(), c.services[1].requests(); a == 0 || b == 0 || a+b != len(c.answers) {
			t.Errorf("%s: the releases saw %d and %d of %d requests", what, a, b, len(c.answers))
		}
	}
	if got := lines(filepath.Join(g.dir, "access.log"), "event", "policy_failed"); len(got) > 0 {
		t.Errorf("%d checks failed: %v", len(got), got[0])
	}
}

// Spec 004, criterion 31: a DNS server that never answers holds up only the
// hosts that it should know.
func TestSilentDNS(t *testing.T) {
	needEnvoy(t)
	silent, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	invoices := serve(t, nil)
	const spec = "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal }\n"
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, dns: silent.LocalAddr().(*net.UDPAddr).Port, unresolved: "silent.internal",
		repo: platform(t).group("billing", spec)})
	g.repo.group("billing", spec+"    slow: { host: slow.example.com, upstream: http://silent.internal }\n    returns: { host: returns.example.com, upstream: http://invoices.internal }\n")
	g.render()
	next, began := g.target(now), time.Now()
	for _, r := range g.during(request{}, func() {
		if settled, err := g.agent.engine.Apply(t.Context(), next, g.agent.applied); !settled || err != nil {
			t.Errorf("settled %v, %v", settled, err)
		}
	}) {
		if r.status != 200 {
			t.Errorf("%v", r)
		}
	}
	if d := time.Since(began); d < 5*time.Second || d > 15*time.Second {
		t.Errorf("it took %s", d)
	}
	if log := g.agent.log.String(); !strings.Contains(log, "AGENT_ENVOY_WARMING") || !strings.Contains(log, ": upstream---billing---slow\"") {
		t.Error(log)
	}
	g.send(request{host: "returns.example.com"}).expect(t, "a new API", 200, "")
	if r := g.send(request{host: "slow.example.com"}); r.status != 503 {
		t.Errorf("the API without DNS: %v", r)
	}
}
