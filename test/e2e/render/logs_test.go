package render_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/policylog/logtest"
)

const traced = "4bf92f3577b34da6a3ce929d0e0e4736"

// Criteria 23 and 25. The lines of services come from their library and are
// tested there (spec 010).
func TestPolicyLines(t *testing.T) {
	invoices := serve(t, nil)
	repo := platform(t).group("sales", "  clients: { shop: {} }\n").group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }
      policies: [ { ref: gwr-client-contract@1 }, { ref: acme-probe@1 }, { ref: acme-probe@1, id: second } ]
`).contract("sales:shop", "billing:invoices", "gold", "")
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices}, credentials: map[string][]string{"sales.shop": {"secret-1"}}})
	send := func(mode string) (response, []map[string]any) {
		h := append(credential("shop", "secret-1"), [2]string{"traceparent", "00-" + traced + "-00f067aa0ba902b7-01"})
		if mode != "" {
			h = append(h, [2]string{"x-mode", mode})
		}
		r := g.send(request{headers: h})
		return r, g.settled(func() []map[string]any { return g.logged(r.id) })
	}
	text := func(l map[string]any, fields ...string) string {
		var out []string
		for _, f := range fields {
			s, _ := l[f].(string)
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}

	r, got := send("")
	r.expect(t, "a request", 200, "")
	id := invoices.got(r.id)[0].header.Get("x-request-id")
	var ran []string
	for _, l := range got {
		if s := text(l, "event", "gateway", "environment", "group", "api", "route", "clientId", "plan", "requestId", "traceId", "level", "result"); s !=
			"policy main test billing billing:invoices billing:invoices default shop gold "+id+" "+traced+" info passed" {
			t.Errorf("a line of %v: %s", l["id"], s)
		}
		ran = append(ran, text(l, "policy", "version", "id", "direction"))
	}
	if want := []string{"gwr-client-contract 1.3.0 gwr-client-contract request", "acme-probe 1.0.0 acme-probe request", "acme-probe 1.0.0 second request",
		"acme-probe 1.0.0 second response", "acme-probe 1.0.0 acme-probe response"}; !slices.Equal(ran, want) {
		t.Errorf("lines of %q, want %q", ran, want)
	}
	for mode, want := range map[string]string{"reject": "warning rejected no_contract", "report": "warning reported ", "unchecked": "warning unchecked ", "fail": "error failed policy_unavailable", "panic": "error failed policy_unavailable"} {
		_, got := send(mode)
		if i := slices.IndexFunc(got, func(l map[string]any) bool { return l["id"] == "acme-probe" }); i < 0 || text(got[i], "level", "result", "code") != want {
			t.Errorf("%s: %v, want %s", mode, got, want)
		}
	}

	// A policy behind the one that rejects writes nothing.
	r = g.send(request{headers: credential("shop", "wrong")})
	if got := g.settled(func() []map[string]any { return g.logged(r.id) }); len(got) != 1 || text(got[0], "policy", "level", "result", "code") != "gwr-client-contract warning rejected invalid_client" {
		t.Errorf("a wrong secret: %v", got)
	}

	// Another level changes only the route files, and Envoy keeps running.
	before := g.versions()
	repo.edit(t, "platform/main.yaml", "  apis: { selector: {} }\n", "  apis: { selector: {} }\n  logging: { level: debug, policies: { gwr-client-contract: warning } }\n")
	g.change()
	for path, version := range g.versions() {
		if changed := before[path] != version; changed != (path == "envoy/rds/billing.yaml") {
			t.Errorf("%s: changed is %v", path, changed)
		}
	}
	_, got = send("")
	if steps := slices.DeleteFunc(slices.Clone(got), func(l map[string]any) bool { return l["event"] != "policy_step" || l["level"] != "debug" }); len(steps) != 4 {
		t.Errorf("%d steps of the policies at the level debug: %v", len(steps), got)
	}
	if slices.ContainsFunc(got, func(l map[string]any) bool { return l["policy"] == "gwr-client-contract" }) {
		t.Errorf("a line at the level info of a policy with the level warning: %v", got)
	}
}

func (g *gateway) versions() map[string]string {
	out := map[string]string{}
	for path, version := range g.written {
		out[path] = version
	}
	return out
}

// settled returns the lines when no more of them come: Envoy writes them after
// it has answered.
func (g *gateway) settled(read func() []map[string]any) []map[string]any {
	g.t.Helper()
	var out []map[string]any
	for since := time.Now(); time.Since(since) < 300*time.Millisecond; time.Sleep(20 * time.Millisecond) {
		if now := read(); len(now) != len(out) {
			out, since = now, time.Now()
		}
	}
	return out
}

// Criterion 24.
func TestPolicyFailed(t *testing.T) {
	var late atomic.Bool // acme-watch fails for the answer of the backend
	invoices, check, watch := serve(t, nil), &service{}, &service{decide: func(m message) verdict { return verdict{fail: m.response && late.Load()} }}
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, services: map[string]*service{"acme-check": check, "acme-watch": watch},
		repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      routes:
        - { path: /probe, policies: [ { ref: acme-probe@1 } ] }
        - { path: /check, policies: [ { ref: acme-check@1 } ] }
        - { path: /watch, policies: [ { ref: acme-watch@1 } ] }
`)})
	failed := func(r response) []map[string]any {
		id := r.requestID()
		if got := invoices.got(r.id); id == "" && len(got) > 0 {
			id = got[0].header.Get("x-request-id")
		}
		return g.settled(func() []map[string]any {
			return slices.DeleteFunc(g.access(id), func(l map[string]any) bool { return l["event"] != "policy_failed" })
		})
	}
	for _, r := range []request{{path: "/probe"}, {path: "/check"}, {path: "/watch"}, {path: "/probe", headers: [][2]string{{"x-mode", "reject"}}}, {path: "/probe", headers: [][2]string{{"x-mode", "panic"}}}} {
		if got := failed(g.send(r)); len(got) > 0 {
			t.Errorf("%s %v: %v", r.path, r.headers, got)
		}
	}
	for _, test := range []struct {
		before func()
		request
		status  float64
		policy  string
		details string
		open    string // failedOpen of the policy
		call    string // a pattern for its call
	}{
		{func() {}, request{path: "/probe", headers: [][2]string{{"x-mode", "goroutine"}}}, 503, "acme-probe@1.0.0", "wasm_fail_stream", "", ""},
		{func() { late.Store(true) }, request{path: "/watch"}, 200, "acme-watch@1.0.0", "via_upstream", "0", `^rh:\d+:0,.*sh:\d+:13,.*ds:service---acme-watch`},
		{func() { check.stop(); watch.stop() }, request{path: "/check"}, 503, "acme-check@1.0.0", "ext_proc_error", "0", `^rh:\d+:14,.*ds:`},
		{func() {}, request{path: "/watch"}, 200, "acme-watch@1.0.0", "via_upstream", "1", `^rh:\d+:14,.*ds:`},
	} {
		test.before()
		got := failed(g.send(test.request))
		if len(got) != 1 {
			t.Errorf("%s: %d lines: %v", test.path, len(got), got)
			continue
		}
		policies, _ := got[0]["policies"].(map[string]any)
		details, _ := got[0]["details"].(string)
		opened, _ := got[0]["failedOpen"].(map[string]any)
		calls, _ := got[0]["calls"].(map[string]any)
		var names []any
		for slot, name := range policies {
			names = append(names, name)
			open, _ := opened[slot].(string)
			if call, _ := calls[slot].(string); open != test.open || !regexp.MustCompile(test.call).MatchString(call) {
				t.Errorf("%s: failedOpen %q and the call %q", test.path, open, call)
			}
		}
		if got[0]["level"] != "error" || got[0]["status"] != test.status || !slices.Equal(names, []any{test.policy}) || !strings.HasPrefix(details, test.details) || got[0]["api"] != "billing:invoices" {
			t.Errorf("%s: %v", test.path, got[0])
		}
	}
}

// Criterion 26, over every way in which a policy or Envoy writes a line.
func TestNoContentInLines(t *testing.T) {
	invoices, check := serve(t, nil), &service{decide: func(m message) verdict {
		if m.header["x-mode"] == "reject" {
			return verdict{status: 400, code: "request_invalid", detail: "body /amount: enum"}
		}
		return verdict{fail: m.header["x-mode"] == "fail"}
	}}
	repo := platform(t).group("sales", "  clients: { shop: {} }\n").group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }
      policies: [ { ref: gwr-client-contract@1 } ]
      routes:
        - { path: /probe, policies: [ { ref: acme-probe@1 } ] }
        - { path: /check, policies: [ { ref: acme-check@1 } ] }
        - { path: /open, drop: [gwr-client-contract], policies: [ { ref: acme-probe@1 } ] }
`).contract("sales:shop", "billing:invoices", "gold", "")
	repo.edit(t, "platform/main.yaml", "  apis: { selector: {} }\n", "  apis: { selector: {} }\n  logging: { level: debug }\n")
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices}, services: map[string]*service{"acme-check": check}, credentials: map[string][]string{"sales.shop": {"secret-1"}}})
	marker := logtest.Marker
	basic := base64.StdEncoding.EncodeToString([]byte(marker + ":" + marker))
	send := func(path, mode string, client [][2]string) {
		t.Helper()
		h := append(slices.Clip(client), [2]string{"x-mode", mode}, [2]string{"x-marker", marker}, [2]string{"user-agent", marker}, [2]string{"cookie", marker}, [2]string{"content-type", marker},
			[2]string{"x-correlation-id", marker}, [2]string{"traceparent", marker}, [2]string{"x-request-id", marker}, [2]string{"x-forwarded-for", marker})
		_, _ = g.try(request{method: "POST", path: path + "?q=" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(marker), body: []byte(marker), headers: h})
		time.Sleep(110 * time.Millisecond) // a crashed module starts again
	}
	shop := credential("shop", "secret-1")
	for _, mode := range []string{"", "reject", "report", "unchecked", "fail", "panic", "index", "badcode", "nil"} {
		send("/probe", mode, shop)
		send("/check", mode, shop)
		send("/open", mode, credential(marker, marker))
	}
	send("/", "", credential(marker, marker))
	send("/", "", credential("shop", marker))
	send("/", "", [][2]string{{"authorization", "Basic " + basic}})
	send("/", "", [][2]string{{"authorization", marker}})
	send("/nowhere", "", shop)
	check.stop()
	send("/check", "", shop)
	g.settled(func() []map[string]any { return lines(filepath.Join(g.dir, "access.log"), "event", "policy_failed") })

	written := 0
	for _, file := range []string{"access.log", "envoy.log"} {
		data, err := os.ReadFile(filepath.Join(g.dir, file))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			if !strings.Contains(line, `"event":"policy`) {
				continue
			}
			written++
			for _, secret := range []string{marker, "MARKER", basic, "secret-1"} {
				if strings.Contains(line, secret) {
					t.Errorf("%s in %s: %s", secret, file, line)
				}
			}
		}
	}
	if written < 60 {
		t.Errorf("only %d lines", written)
	}
}
