package render_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// credential is what a client sends to identify itself.
func credential(id, secret string) [][2]string {
	return [][2]string{{"x-client-id", id}, {"x-client-secret", secret}}
}

// Criterion 6: the example of spec 001, with the order of its policies.
func TestExample(t *testing.T) {
	login, invoices, validator := newIssuer(t), serveTLS(t, "invoices.prod.internal", nil, nil), &service{}
	repo := example(t)
	repo.edit(t, "groups/billing/group.yaml", "      routes:\n", "      routes:\n        - { path: /open, drop: [gwr-jwt] }\n")
	// No request of this test meets a limit that has filled up again.
	repo.edit(t, "groups/billing/contracts/sales/orders/orders-app.invoices.yaml", "{ requests: 250 }", "{ requests: 250, per: 1h }")
	g := start(t, setup{
		repo: repo, args: []string{"--env", "prod", "--gateway", "main"},
		backends:    map[string]*backend{"invoices.prod.internal": invoices, "login.example.com": login.server},
		services:    map[string]*service{"gwr-oas-validation-1-0-0": validator},
		credentials: map[string][]string{"sales.orders.orders-app": {"secret-1"}, "billing.billing-app": {"secret-2"}},
	})
	client := credential("orders-app", "secret-1")
	both := append(slices.Clip(client), login.token(t, "invoices"))
	// A service for both directions also gets the answers of the policies in
	// front of it.
	validated := func(r response) bool {
		return slices.ContainsFunc(validator.got(r.id), func(m message) bool { return !m.response })
	}
	none := func(what string, r response) {
		t.Helper()
		if validated(r) || len(invoices.got(r.id)) > 0 {
			t.Errorf("%s: a later policy or the backend got the request", what)
		}
	}
	for _, path := range []string{"/invoices", "/other"} {
		g.send(request{method: "POST", path: path}).expect(t, path+" without anything", 401, "invalid_client")
		r := g.send(request{method: "POST", path: path, headers: [][2]string{login.token(t, "invoices")}})
		r.expect(t, path+" without a credential", 401, "invalid_client")
		none(path+" without a credential", r)
		r = g.send(request{method: "POST", path: path, headers: client})
		r.expect(t, path+" without a token", 401, "token_invalid")
		none(path+" without a token", r)
		r = g.send(request{method: "POST", path: path, headers: append(slices.Clip(client), login.token(t, "others"))})
		r.expect(t, path+" with a token for others", 401, "token_invalid")

		r = g.send(request{method: "POST", path: path, headers: both, body: []byte(`{"amount":1}`)})
		r.expect(t, path, 200, "")
		seen, calls := validator.got(r.id), invoices.got(r.id)
		if len(seen) != 2 || seen[0].response || !seen[1].response || len(calls) != 1 {
			t.Fatalf("%s: the validator got %d messages, the backend %d", path, len(seen), len(calls))
		}
		if m := seen[0]; string(m.body) != `{"amount":1}` || m.attributes["filter_state['wasm.client_id']"] != "orders-app" || m.attributes["filter_state['wasm.plan']"] != "gold" ||
			m.document.Context.API != "billing:invoices" || !strings.Contains(string(m.document.Config), "/etc/gwr/files/billing/@") && !strings.Contains(string(m.document.Config), g.dir) {
			t.Errorf("%s: the validator got %s, %v and %s", path, m.body, m.attributes, m.document.Config)
		}
		if h := calls[0].header; string(calls[0].body) != `{"amount":1}` || h.Get("x-client-secret") != "" || h.Get("x-client-id") != "orders-app" {
			t.Errorf("%s: the backend got %s and %v", path, calls[0].body, h)
		}
	}
	r := g.send(request{method: "POST", path: "/open", headers: client})
	r.expect(t, "a route without gwr-jwt", 200, "")

	// The token is checked in front of the limit of the contract, 250 per hour.
	for _, r := range g.burst(300, request{method: "POST", path: "/other", headers: client}) {
		if r.status != 401 || r.code() != "token_invalid" {
			t.Fatalf("a request of 300 without a token: %v", r)
		}
	}

	// The validator runs behind the limit of the contract, and in front of that
	// of the route, 5 per second.
	limited := func(path string, n, pass int, seen bool) {
		t.Helper()
		passed, rejected := 0, 0
		for _, r := range g.burst(n, request{method: "POST", path: path, headers: both}) {
			switch {
			case r.status == 200:
				passed++
			case r.status == 429 && r.code() == "rate_limited":
				rejected++
				if got := validated(r); got != seen {
					t.Fatalf("%s: a rejected request reached the validator: %v, want %v", path, got, seen)
				}
			default:
				t.Fatalf("%s: %v", path, r)
			}
		}
		if passed < pass || rejected == 0 {
			t.Errorf("%s: %d of %d passed, want at least %d and not all", path, passed, n, pass)
		}
	}
	time.Sleep(1100 * time.Millisecond) // the bucket of the route is full again
	limited("/invoices", 40, 5, true)
	limited("/other", 300, 250-43, false) // 43 requests have reached the limit of the contract
}

// Criteria 7 and 8, and how a client identifies itself.
func TestContracts(t *testing.T) {
	invoices := serve(t, nil)
	repo := platform(t).group("sales", "  clients: { shop: {}, web: {}, old: {}, new: {}, app: {} }\n").group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      plans:
        basic: { rateLimit: { requests: 10, per: 1s } }
        slow: { rateLimit: { requests: 10, per: 1m } }
      policies: [ { ref: gwr-client-contract@1 }, { ref: gwr-contract-rate-limit@1 } ]
    orders:
      host: orders.example.com
      upstream: http://invoices.internal
      plans: { slow: { rateLimit: { requests: 10, per: 1m } } }
      policies: [ { ref: gwr-client-contract@1 }, { ref: gwr-contract-rate-limit@1 } ]
    joined:
      host: joined.example.com
      upstream: http://invoices.internal
      plans: { slow: { rateLimit: { requests: 10, per: 1m } } }
      policies: [ { ref: gwr-client-contract@1, config: { idHeader: authorization } }, { ref: gwr-contract-rate-limit@1 } ]
`).contract("sales:shop", "billing:invoices", "slow", "").contract("sales:web", "billing:invoices", "slow", "").
		contract("sales:old", "billing:invoices", "basic", ", suspended: true, reason: not paid").
		contract("sales:new", "billing:orders", "slow", "").contract("sales:shop", "billing:orders", "slow", ", overrides: { requests: 12 }").
		contract("sales:web", "billing:orders", "slow", "").contract("sales:app", "billing:orders", "slow", "").
		contract("sales:shop", "billing:joined", "slow", "").contract("sales:web", "billing:joined", "slow", "")
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices},
		credentials: map[string][]string{"sales.shop": {"secret-1", "secret-2"}, "sales.web": {"secret-3"}, "sales.old": {"secret-4"}, "sales.new": {}, "sales.app": {"secret-5"}}})

	for _, test := range []struct {
		name    string
		headers [][2]string
		status  int
		code    string
	}{
		{"nothing", nil, 401, "invalid_client"},
		{"a wrong secret", credential("shop", "secret-3"), 401, "invalid_client"},
		{"the second secret", credential("shop", "secret-2"), 200, ""},
		{"HTTP Basic", [][2]string{{"authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("web:secret-3"))}}, 200, ""},
		{"no contract for this API", credential("new", "x"), 403, "no_contract"},
		{"an unknown client", credential("nobody", "x"), 403, "no_contract"},
		{"a suspended contract", credential("old", "secret-4"), 403, "contract_suspended"},
		{"a suspended contract and a wrong secret", credential("old", "secret-1"), 401, "invalid_client"},
		{"two IDs", append(credential("shop", "secret-1"), [2]string{"x-client-id", "web"}), 401, "invalid_client"},
	} {
		r := g.send(request{headers: test.headers})
		r.expect(t, test.name, test.status, test.code)
		if test.status == 200 {
			if h := invoices.got(r.id)[0].header; h.Get("x-client-secret") != "" || h.Get("authorization") != "" {
				t.Errorf("%s: the backend got the secret: %v", test.name, h)
			}
		} else if r.header.Get("content-type") != "application/problem+json" || r.requestID() == "" || len(invoices.got(r.id)) > 0 {
			t.Errorf("%s: %v", test.name, r)
		}
	}
	// A client whose secret the store does not hold is refused, and only it.
	g.send(request{host: "orders.example.com", headers: credential("new", "x")}).expect(t, "a client without a secret", 401, "invalid_client")
	// Envoy joins the lines of this header, so the policy sees one ID.
	g.send(request{host: "joined.example.com", headers: [][2]string{{"authorization", "shop"}, {"authorization", "web"}, {"x-client-secret", "secret-1"}}}).
		expect(t, "two IDs in a header that Envoy joins", 403, "no_contract")

	// limit sends requests until one is rejected and returns their number.
	limit := func(host, id, secret string) int {
		t.Helper()
		for n := 0; n < 30; n++ {
			r := g.send(request{host: host, headers: credential(id, secret)})
			if r.status != 200 {
				r.expect(t, id, 429, "rate_limited")
				if _, err := strconv.Atoi(r.header.Get("retry-after")); err != nil {
					t.Errorf("%s: retry-after is %q", id, r.header.Get("retry-after"))
				}
				return n
			}
		}
		return -1
	}
	if n := limit("orders.example.com", "shop", "secret-1"); n != 12 {
		t.Errorf("%d requests of a contract with 12 passed", n)
	}
	// These two have the same plan.
	for id, secret := range map[string]string{"web": "secret-3", "app": "secret-5"} {
		if n := limit("orders.example.com", id, secret); n != 10 {
			t.Errorf("%d requests of %s with a plan of 10 passed", n, id)
		}
	}

	// With a period of one second.
	g.repo.contract("sales:shop", "billing:invoices", "basic", "")
	g.change()
	rejected := 0
	for range 5 {
		for _, r := range g.burst(20, request{headers: credential("shop", "secret-1")}) {
			if r.status == 429 {
				rejected++
				if r.code() != "rate_limited" || r.header.Get("retry-after") != "1" {
					t.Errorf("over the limit: %v", r)
				}
			}
		}
	}
	if rejected == 0 {
		t.Error("20 requests at once pass a limit of 10 per second")
	}
	g.send(request{headers: credential("web", "secret-3")}).expect(t, "another client", 200, "")
}

// No policy chooses the client but the one that knows the contracts: neither
// one in front of it nor one behind it.
func TestIdentity(t *testing.T) {
	invoices := serve(t, nil)
	api := func(name, more string) string {
		return "    " + name + `:
      host: ` + name + `.example.com
      upstream: http://invoices.internal
      plans: { gold: { rateLimit: { requests: 1000, per: 1s } } }
` + more
	}
	repo := platform(t).group("sales", "  clients: { shop: {} }\n").group("billing", "  apis:\n"+
		api("before", "      labels: { probe: before }\n      policies: [ { ref: gwr-client-contract@1 }, { ref: gwr-contract-rate-limit@1 } ]\n")+
		api("behind", "      policies: [ { ref: gwr-client-contract@1 }, { ref: gwr-contract-rate-limit@1 }, { ref: acme-probe@1 } ]\n")).
		contract("sales:shop", "billing:before", "gold", "").contract("sales:shop", "billing:behind", "gold", "")
	repo["platform/probe.yaml"] = `apiVersion: gatewright.org/v1alpha1
kind: PolicyBinding
metadata: { name: probe }
spec: { reason: A policy in front of the contracts, selector: { probe: before }, require: [ { ref: acme-probe@1, phase: { request: pre-auth, response: custom } } ] }
`
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices}, credentials: map[string][]string{"sales.shop": {"secret-1"}}})
	for _, name := range []string{"before", "behind"} {
		host, shop := name+".example.com", credential("shop", "secret-1")
		g.send(request{host: host, headers: shop}).expect(t, name, 200, "")
		r := g.send(request{host: host, headers: append(shop, [2]string{"x-mode", "identify"})})
		r.expect(t, name+": a policy that sets another client", 503, "policy_unavailable")
		if len(invoices.got(r.id)) > 0 {
			t.Errorf("%s: the backend got the request", name)
		}
	}
}

// Criterion 13.
func TestFailures(t *testing.T) {
	invoices, check := serve(t, nil), &service{}
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, services: map[string]*service{"acme-check": check, "acme-watch": {}},
		repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: acme-probe@1 } ]
      routes:
        - { path: /check, policies: [ { ref: acme-check@1 } ] }
        - { path: /watch, policies: [ { ref: acme-watch@1 } ] }
    others: { host: others.example.com, upstream: http://invoices.internal, policies: [ { ref: acme-probe@1 } ] }
`)})
	g.send(request{}).expect(t, "before", 200, "")
	for _, mode := range []string{"goroutine", "stack"} {
		r := g.send(request{headers: [][2]string{{"x-mode", mode}}})
		r.expect(t, mode, 503, "policy_unavailable")
		if len(invoices.got(r.id)) > 0 {
			t.Errorf("%s: the backend got the request", mode)
		}
		time.Sleep(200 * time.Millisecond)
		g.send(request{}).expect(t, "0.2 s after "+mode, 200, "")
		g.send(request{host: "others.example.com"}).expect(t, "another API 0.2 s after "+mode, 200, "")
	}
	for _, mode := range []string{"panic", "index", "fail", "badcode"} { // the helper catches these
		g.send(request{headers: [][2]string{{"x-mode", mode}}}).expect(t, mode, 503, "policy_unavailable")
		g.send(request{}).expect(t, "right after "+mode, 200, "")
	}
	// Envoy ignores os.Exit, so the review of a module looks for it.
	g.send(request{headers: [][2]string{{"x-mode", "exit"}}}).expect(t, "exit", 200, "")

	g.send(request{path: "/check"}).expect(t, "with the service", 200, "")
	check.stop()
	g.services["acme-watch"].stop()
	for _, body := range [][]byte{nil, []byte("{}")} {
		r := g.send(request{method: "POST", path: "/check", body: body})
		r.expect(t, "without the service", 503, "policy_unavailable")
		if len(invoices.got(r.id)) > 0 {
			t.Error("the backend got a request that nobody has checked")
		}
	}
	g.send(request{path: "/watch"}).expect(t, "without a service that may be missing", 200, "")
	check.start(t, check.socket)
	g.eventually("the service answers again", func() bool { return g.send(request{path: "/check"}).status == 200 })
}

// Criterion 14.
func TestHeaderText(t *testing.T) {
	invoices := serve(t, nil)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: gwr-header-mutation@1, config: { request: { set: { x-text: "100% %REQ(authorization)%" } }, response: { set: { x-text: "%CEL(1)% %%" } } } } ]
`)})
	r := g.send(request{headers: [][2]string{{"authorization", "Basic eA=="}}})
	if got := invoices.got(r.id); len(got) != 1 || got[0].header.Get("x-text") != "100% %REQ(authorization)%" || r.header.Get("x-text") != "%CEL(1)% %%" {
		t.Errorf("%v, the backend got %v", r, got)
	}
}

// Criterion 20.
func TestBodies(t *testing.T) {
	invoices, check := serve(t, nil), &service{unbounded: true, decide: func(m message) verdict {
		if m.header["x-reject"] != "" {
			return verdict{status: 400, code: "request_invalid", detail: "body /amount: enum"}
		}
		return verdict{}
	}}
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, services: map[string]*service{"acme-check": check},
		repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      routes:
        - { path: /limit, policies: [ { ref: gwr-size-limit@1, config: { maxRequestBytes: 10485760 } } ] }
        - { path: /check, policies: [ { ref: acme-check@1 } ] }
        - { path: /both, policies: [ { ref: gwr-size-limit@1, config: { maxRequestBytes: 20971520 } }, { ref: acme-check@1 } ] }
`)})
	text := make([]byte, 100<<20)
	_, _ = rand.Read(text)
	send := func(path string, size, status int, code string, h ...[2]string) response {
		t.Helper()
		r := g.send(request{method: "POST", path: path, body: text[:size], headers: h})
		r.expect(t, path+" with "+strconv.Itoa(size)+" bytes", status, code)
		got := invoices.got(r.id)
		switch {
		case status == 200 && (len(got) != 1 || !bytes.Equal(got[0].body, text[:size]) || got[0].header.Get("content-length") != strconv.Itoa(size)):
			t.Errorf("%s with %d bytes: the backend got something else", path, size)
		case status != 200 && len(got) > 0:
			t.Errorf("%s with %d bytes: the backend got the request", path, size)
		}
		return r
	}

	// Envoy keeps the memory of a large body, so this one is the first.
	send("/check", 1000, 200, "")
	before, peak := g.memory(), 0
	done := make(chan bool)
	go func() { send("/check", 48<<20, 200, ""); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(5 * time.Millisecond):
		}
		peak = max(peak, g.memory())
	}
	t.Logf("48 MiB through a service: Envoy grows from %d to %d MiB", before>>20, peak>>20)
	if peak-before >= 48<<20 {
		t.Errorf("Envoy grows from %d to %d MiB", before>>20, peak>>20)
	}
	check.mu.Lock()
	check.unbounded = false
	check.mu.Unlock()

	send("/", 50<<20, 200, "")
	send("/limit", 5<<20, 200, "")
	send("/limit", 12<<20, 413, "request_too_large")
	send("/check", 1<<20, 200, "")
	send("/check", 1<<20+1, 413, "request_too_large")
	send("/both", 6<<20, 200, "")
	send("/both", 21<<20, 413, "request_too_large")
	r := send("/check", 1000, 400, "request_invalid", [2]string{"x-reject", "1"})
	if !strings.Contains(string(r.body), `"detail":"body /amount: enum"`) {
		t.Errorf("a rejection with a detail: %v", r)
	}
}

// memory returns the resident memory of Envoy in bytes.
func (g *gateway) memory() int {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(g.process.Process.Pid)).Output()
	kib, atoi := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || atoi != nil {
		g.t.Errorf("ps: %v", err)
	}
	return kib << 10
}
