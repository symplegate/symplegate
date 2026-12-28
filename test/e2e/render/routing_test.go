package render_test

import (
	"bufio"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Criterion 9: which address counts behind one load balancer.
func TestClientAddress(t *testing.T) {
	invoices := serve(t, nil)
	repo := platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies:
        - { ref: gwr-ip-allow-list@1, config: { allow: [198.51.100.0/24, "2001:db8::/32"] } }
        - { ref: gwr-access-log@1 }
      routes:
        - path: /deny
          drop: [gwr-ip-allow-list]
          policies: [ { ref: gwr-ip-allow-list@1, id: deny, config: { deny: [203.0.113.0/24, "::/0"] } } ]
`)
	repo.edit(t, "platform/main.yaml", "  apis: { selector: {} }\n", "  apis: { selector: {} }\n  listener: { trustedProxies: 1 }\n")
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices}})
	for _, test := range []struct {
		path, forwarded string
		client          string // "" if it is refused
	}{
		{"/", "203.0.113.9, 198.51.100.7", "198.51.100.7"},
		{"/", "198.51.100.7, 203.0.113.9", ""}, // the first entry is forged
		{"/", "198.51.100.7", "198.51.100.7"},
		{"/", "", ""}, // without the load balancer, the address is that of the connection
		{"/", "2001:db8::7", "2001:db8::7"},
		{"/", "2001:db9::7", ""},
		{"/deny", "203.0.113.9", ""},
		{"/deny", "198.51.100.7", "198.51.100.7"}, // ::/0 is about IPv6 only
		{"/deny", "2001:db8::7", ""},
	} {
		var h [][2]string
		if test.forwarded != "" {
			h = [][2]string{{"x-forwarded-for", test.forwarded}}
		}
		r, what := g.send(request{path: test.path, headers: h}), test.path+" from "+test.forwarded
		if test.client == "" {
			r.expect(t, what, 403, "access_denied")
			continue
		}
		r.expect(t, what, 200, "")
		id := invoices.got(r.id)[0].header.Get("x-request-id")
		g.eventually("the line of the access log", func() bool { return len(g.access(id)) > 0 })
		if got := g.access(id)[0]["clientIp"]; got != test.client {
			t.Errorf("%s: clientIp is %v", what, got)
		}
	}
}

// Criterion 10, and which route takes a request.
func TestPaths(t *testing.T) {
	invoices := serve(t, nil)
	set := func(value string) string {
		return "policies: [ { ref: gwr-header-mutation@1, config: { request: { set: { x-route: " + value + " } } } } ]"
	}
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal/api
      routes:
        - { path: /invoices, methods: [GET, DELETE], `+set("invoices")+` }
        - { path: /invoices, methods: [POST], `+set("post")+` }
        - { path: /invoices/items, `+set("items")+` }
`)})
	for _, test := range []struct {
		method, path, route, backend string
	}{
		{"GET", "/invoices", "invoices", "/api/invoices"}, {"GET", "/x/../invoices", "invoices", "/api/invoices"}, {"GET", "//invoices", "invoices", "/api/invoices"}, {"GET", "/./invoices", "invoices", "/api/invoices"},
		{"GET", "/%69nvoices", "invoices", "/api/invoices"}, {"GET", "/invoices;v=1", "invoices", "/api/invoices;v=1"}, {"GET", "/invoices?a=/../b", "invoices", "/api/invoices?a=/../b"},
		{"GET", "/invoices/7", "invoices", "/api/invoices/7"}, {"GET", "/invoices/items/7", "items", "/api/invoices/items/7"}, {"GET", "/invoices/x/../items", "items", "/api/invoices/items"},
		{"POST", "/invoices", "post", "/api/invoices"}, {"POST", "//invoices", "post", "/api/invoices"}, {"OPTIONS", "/invoices", "", "/api/invoices"}, {"PUT", "//invoices", "", "/api/invoices"}, {"OPTIONS", "/invoices/items", "items", "/api/invoices/items"}, {"DELETE", "/invoices", "invoices", "/api/invoices"},
		{"GET", "/invoicesx", "", "/api/invoicesx"}, {"GET", "/Invoices", "", "/api/Invoices"}, {"GET", "/", "", "/api/"}, {"GET", "//", "", "/api//"},
	} {
		r := g.send(request{method: test.method, path: test.path})
		got := invoices.got(r.id)
		if r.status != 200 || len(got) != 1 {
			t.Errorf("%s %s: %v", test.method, test.path, r)
		} else if got[0].header.Get("x-route") != test.route || got[0].path != test.backend {
			t.Errorf("%s %s: route %q and path %s, want %q and %s", test.method, test.path, got[0].header.Get("x-route"), got[0].path, test.route, test.backend)
		}
	}
	for _, path := range []string{"/%2Finvoices", "/x%2F..%2Finvoices", "/x%5C..%5Cinvoices", "/%2finvoices", "/;x/invoices"} {
		g.send(request{path: path}).expect(t, path, 400, "gateway_error")
	}
	g.send(request{host: "nobody.example.com"}).expect(t, "an unknown host", 404, "unknown_host")
	g.send(request{host: "INVOICES.example.com:8443"}).expect(t, "a host in capitals with a port", 200, "")
}

// Criterion 21.
func TestHost(t *testing.T) {
	invoices := serve(t, nil)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices, "invoices.internal:8080": invoices}, repo: platform(t).group("billing", `  apis:
    invoices: { host: invoices.example.com, upstream: http://invoices.internal }
    port: { host: port.example.com, upstream: "http://invoices.internal:8080" }
    preserve: { host: preserve.example.com, upstream: http://invoices.internal, hostHeader: preserve }
`)})
	for _, test := range []struct{ host, upstream, forwarded string }{
		{"invoices.example.com", "invoices.internal", "invoices.example.com"},
		{"port.example.com:8443", "invoices.internal:8080", "port.example.com"},
		{"preserve.example.com:8443", "preserve.example.com", ""},
	} {
		r := g.send(request{host: test.host, headers: [][2]string{{"x-forwarded-host", "forged.example.com"}}})
		got := invoices.got(r.id)
		if len(got) != 1 {
			t.Fatalf("%s: %v", test.host, r)
		}
		if h := got[0].header.Values("x-forwarded-host"); got[0].host != test.upstream || slices.Contains(h, "forged.example.com") || strings.Join(h, ",") != test.forwarded {
			t.Errorf("%s: the backend got the host %s and x-forwarded-host %q, want %s and %q", test.host, got[0].host, h, test.upstream, test.forwarded)
		}
	}
}

// Criterion 12: a change of the routes does not touch what is running.
func TestStream(t *testing.T) {
	// A stream goes on until the change is over and then for 50 events, longer
	// than the drain time.
	changed := make(chan struct{})
	events := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		for i, left := 0, 50; left > 0; i++ {
			fmt.Fprintf(w, "data: %d\n\n", i)
			_ = http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
			select {
			case <-changed:
				left--
			default:
			}
		}
	})
	g := start(t, setup{backends: map[string]*backend{"events.internal": events}, credentials: map[string][]string{"sales.shop": {"secret-1"}, "sales.web": {"secret-2"}},
		repo: platform(t).group("sales", "  clients: { shop: {}, web: {} }\n").group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://events.internal
      plans: { basic: { rateLimit: { requests: 1000, per: 1s } } }
      policies: [ { ref: gwr-client-contract@1 }, { ref: gwr-contract-rate-limit@1 } ]
`).contract("sales:shop", "billing:invoices", "basic", "")})
	g.send(request{headers: credential("web", "secret-2")}).expect(t, "before the contract", 403, "no_contract")

	c, err := g.connect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write(request{headers: credential("shop", "secret-1")}.bytes("stream"))
	answer, err := http.ReadResponse(c.in, nil)
	if err != nil {
		t.Fatal(err)
	}
	in, n := bufio.NewScanner(answer.Body), 0
	read := func(until int) {
		for n < until && in.Scan() {
			if text, ok := strings.CutPrefix(in.Text(), "data: "); ok {
				if text != fmt.Sprint(n) {
					t.Fatalf("event %s after %d", text, n)
				}
				n++
			}
		}
	}
	read(5)
	// Spec 004, criterion 4.
	g.repo.contract("sales:web", "billing:invoices", "basic", "")
	attempts := g.ask("/stats?filter=listener_manager.lds.update_attempt")
	var written []string
	g.agent.engine.After = func(path string) { written = append(written, path) }
	g.change()
	if !slices.Equal(written, []string{"envoy/rds/billing.yaml"}) {
		t.Errorf("a contract changes %q", written)
	}
	if got := g.ask("/stats?filter=listener_manager.lds.update_attempt"); got != attempts || !strings.Contains(got, "update_attempt: ") {
		t.Errorf("Envoy read the listeners: %q, %q before", got, attempts)
	}
	web, err := g.connect()
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	_, _ = web.Write(request{headers: credential("web", "secret-2")}.bytes("web"))
	if r, err := http.ReadResponse(web.in, nil); err != nil || r.StatusCode != 200 {
		t.Errorf("with the contract: %v, %v", r, err)
	}
	close(changed)
	if read(math.MaxInt); n < 50 || in.Err() != nil {
		t.Errorf("the stream ended after %d events: %v", n, in.Err())
	}
}

// One more policy than the listener has slots for replaces the listener. No
// request is lost, and each has its line in the access log.
func TestListenerChange(t *testing.T) {
	invoices := serve(t, nil)
	repo := platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies: [ { ref: gwr-access-log@1 } ]
`)
	const drain = 10
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices}, drain: drain})
	listeners := g.version("envoy/lds.yaml")
	var policies strings.Builder
	for i := range 33 {
		fmt.Fprintf(&policies, "        - { ref: gwr-header-mutation@1, id: h%d, config: { request: { set: { x-h%d: \"1\" } } } }\n", i, i)
	}
	repo.edit(t, "groups/billing/group.yaml", "policies: [ { ref: gwr-access-log@1 } ]\n", "policies:\n        - { ref: gwr-access-log@1 }\n"+policies.String())
	answers := g.during(request{method: "POST", body: []byte("{}")}, func() {
		g.change()
		time.Sleep((drain + 1) * time.Second) // then the old listener is gone
		g.clean()
		time.Sleep(time.Second)
	})
	if g.version("envoy/lds.yaml") == listeners {
		t.Error("the listeners are the same")
	}
	total, changed := 0, 0
	for _, r := range answers {
		total++
		if r.status != 200 {
			t.Fatalf("%v", r)
		}
	}
	invoices.mu.Lock()
	if len(invoices.seen) != total {
		t.Errorf("the backend got %d of %d requests", len(invoices.seen), total)
	}
	for _, c := range invoices.seen {
		if c.header.Get("x-h32") != "" {
			changed++
		}
	}
	invoices.mu.Unlock()
	if changed == 0 || changed == total {
		t.Errorf("%d of %d requests ran through the new listener", changed, total)
	}
	var written int
	g.eventually("a line for every request", func() bool {
		written = len(lines(filepath.Join(g.dir, "access.log"), "event", "access"))
		return written >= total
	})
	if written != total {
		t.Errorf("%d lines for %d requests", written, total)
	}
	t.Logf("%d requests, %d of them through the new listener", total, changed)
}

// Preflight requests pass gwr-cors and none of the policies that need a client.
func TestCORS(t *testing.T) {
	invoices := serve(t, nil)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, credentials: map[string][]string{}, repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      policies:
        - { ref: gwr-cors@1, config: { allowOrigins: ["https://app.example.com"], allowMethods: [GET, POST], exposeHeaders: [x-total] } }
        - { ref: gwr-client-contract@1 }
`)})
	preflight := func(origin string) response {
		return g.send(request{method: "OPTIONS", headers: [][2]string{{"origin", origin}, {"access-control-request-method", "POST"}}})
	}
	if r := preflight("https://app.example.com"); r.status != 200 || r.header.Get("access-control-allow-origin") != "https://app.example.com" || !strings.Contains(r.header.Get("access-control-allow-methods"), "POST") || len(invoices.got(r.id)) > 0 {
		t.Errorf("a preflight request: %v", r)
	}
	if r := preflight("https://evil.example.com"); r.header.Get("access-control-allow-origin") != "" || len(invoices.got(r.id)) > 0 {
		t.Errorf("a preflight request of another origin: %v", r)
	}
	g.send(request{method: "OPTIONS"}).expect(t, "OPTIONS that is no preflight request", 401, "invalid_client")
	r := g.send(request{headers: [][2]string{{"origin", "https://app.example.com"}}})
	r.expect(t, "a request of the origin without a credential", 401, "invalid_client")
	if r.header.Get("access-control-allow-origin") != "https://app.example.com" {
		t.Errorf("a script cannot read the error: %v", r)
	}
}
