package render_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Criterion 11, with the schedule of the bundle.
func TestLifecycle(t *testing.T) {
	invoices := serve(t, nil)
	g := start(t, setup{backends: map[string]*backend{"invoices.internal": invoices}, credentials: map[string][]string{}, repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://invoices.internal
      docs: https://developer.example.com/invoices
      lifecycle: { deprecated: 2027-04-01, sunset: 2027-12-31, afterSunset: gone, successor: invoices-v2 }
      routes: [ { path: /closed, policies: [ { ref: spg-client-contract@1 } ] } ]
    invoices-v2: { host: v2.example.com, upstream: http://invoices.internal, docs: "https://developer.example.com/v2" }
    soap:
      host: soap.example.com
      upstream: http://invoices.internal
      policies: [ { ref: spg-soap-fault@1 } ]
      docs: https://developer.example.com/invoices
      lifecycle: { deprecated: 2027-04-01, sunset: 2027-12-31, afterSunset: gone, successor: invoices-v2 }
    keep:
      host: keep.example.com
      upstream: http://invoices.internal
      lifecycle: { deprecated: 2027-04-01, sunset: 2027-12-31, afterSunset: keep }
`)})
	headers := func(what string, r response) {
		t.Helper()
		link := strings.Join(r.header.Values("link"), ", ")
		if r.header.Get("deprecation") != "@1806537600" || r.header.Get("sunset") != "Sat, 01 Jan 2028 00:00:00 GMT" ||
			!strings.Contains(link, `rel="successor-version"`) || !strings.Contains(link, "https://developer.example.com/invoices") {
			t.Errorf("%s: %v", what, r.header)
		}
	}
	r := g.send(request{})
	r.expect(t, "before the sunset", 200, "")
	headers("before the sunset", r)
	r = g.send(request{path: "/closed"})
	r.expect(t, "a rejection before the sunset", 401, "invalid_client")
	headers("a rejection before the sunset", r)
	if r = g.send(request{host: "v2.example.com"}); r.header.Get("deprecation")+r.header.Get("sunset") != "" {
		t.Errorf("the successor: %v", r.header)
	}

	g.write("2027-12-31")
	g.send(request{}).expect(t, "on the day of the sunset", 200, "")
	// The answers of the API change to 410 directly.
	seen := map[int]int{}
	for _, r := range g.during(request{}, func() {
		g.write("2028-01-01")
		g.eventually("the API is gone", func() bool { return g.send(request{}).status == 410 })
	}) {
		if seen[r.status]++; r.status != 200 && r.status != 410 {
			t.Errorf("while the API goes: %v", r)
		}
	}
	if seen[200] == 0 || seen[410] == 0 {
		t.Errorf("answers while the API goes: %v", seen)
	}
	g.clean()
	for _, path := range []string{"/", "/closed", "/x"} {
		for _, method := range []string{"GET", "POST", "DELETE", "OPTIONS"} {
			r = g.send(request{method: method, path: path})
			r.expect(t, method+" "+path+" after the sunset", 410, "api_sunset")
			headers(method+" "+path+" after the sunset", r)
			if len(invoices.got(r.id)) > 0 {
				t.Errorf("%s %s: the backend got the request", method, path)
			}
		}
	}
	// Envoy refuses an upgrade before the API is asked, on every route.
	upgrade := request{headers: [][2]string{{"connection", "upgrade"}, {"upgrade", "websocket"}, {"sec-websocket-version", "13"}, {"sec-websocket-key", "eA=="}}}
	r = g.send(upgrade)
	r.expect(t, "a WebSocket after the sunset", 403, "gateway_error")
	if r.header.Get("sunset") != "" {
		t.Errorf("a WebSocket after the sunset: %v", r.header)
	}
	r = g.send(request{host: "soap.example.com", method: "POST", headers: [][2]string{{"content-type", "text/xml"}}})
	if f := fault(t, r); r.status != 500 || f.version != "1.1" || f.code != "Client" || !strings.Contains(string(r.body), "api_sunset") {
		t.Errorf("a SOAP client after the sunset: %v", r)
	}
	headers("a SOAP client after the sunset", r)
	r = g.send(request{host: "keep.example.com"})
	r.expect(t, "an API that stays after its sunset", 200, "")
	if r.header.Get("sunset") == "" {
		t.Errorf("an API that stays after its sunset: %v", r.header)
	}
}

// Criterion 15.
func TestUpstreamTLS(t *testing.T) {
	private := &ca{}
	private.make(t)
	roots := x509.NewCertPool()
	roots.AddCert(private.cert)
	ask := func(c *tls.Config) { c.ClientAuth, c.ClientCAs = tls.RequireAndVerifyClientCert, roots }
	own := func(name string) *backend {
		return serveTLS(t, name, nil, func(c *tls.Config) { c.Certificates = []tls.Certificate{private.issue(t, name)} })
	}
	invoices, reports := serveTLS(t, "invoices.internal", nil, ask), own("reports.internal")
	cert, key := texts(t, private.issue(t, "gateway"))
	repo := platform(t).group("billing", `  apis:
    invoices: { host: invoices.example.com, upstream: https://invoices.internal, upstreamTls: { clientCertificate: { credential: tls/billing } } }
    without: { host: without.example.com, upstream: https://invoices.internal }
    other: { host: other.example.com, upstream: https://other.internal }
    reports: { host: reports.example.com, upstream: https://reports.internal, upstreamTls: { ca: files/ca-certificates/ca.pem } }
    untrusted: { host: untrusted.example.com, upstream: https://reports.internal }
    address: { host: address.example.com, upstream: "https://10.20.0.5" }
`)
	repo["groups/billing/files/ca-certificates/ca.pem"] = string(private.pem)
	g := start(t, setup{repo: repo, backends: map[string]*backend{"invoices.internal": invoices, "other.internal": serveTLS(t, "another.internal", nil, nil), "reports.internal": reports, "10.20.0.5": serveTLS(t, "10.20.0.5", nil, nil)},
		credentials: map[string][]string{}, pairs: map[string][2]string{"tls/billing": {cert, key}}})
	for host, status := range map[string]int{"invoices": 200, "without": 503, "other": 503, "reports": 200, "untrusted": 503, "address": 200} {
		code := ""
		if status == 503 {
			code = "upstream_unavailable"
		}
		g.send(request{host: host + ".example.com"}).expect(t, host, status, code)
	}
	r := g.send(request{})
	if got := invoices.got(r.id); len(got) != 1 || got[0].tls.ServerName != "invoices.internal" || got[0].tls.PeerCertificates[0].Subject.CommonName != "gateway" {
		t.Errorf("the backend that asks for a certificate: %v", r)
	}
}

// The codes of answers that the gateway makes itself.
func TestErrors(t *testing.T) {
	slow := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			time.Sleep(time.Second)
		case "/retry":
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("short and stout"))
	})
	login := newIssuer(t)
	g := start(t, setup{backends: map[string]*backend{"slow.internal": slow}, repo: platform(t).group("billing", `  apis:
    invoices:
      host: invoices.example.com
      upstream: http://slow.internal
      routes:
        - { path: /slow, policies: [ { ref: route-options@1, config: { timeout: 200ms } } ] }
        - { path: /retry, policies: [ { ref: route-options@1, config: { retries: { max: 2, on: [gateway-error] } } } ] }
        - { path: /old, policies: [ { ref: route-options@1, config: { redirect: { path: /new } } } ] }
        - { path: /jwt, policies: [ { ref: spg-jwt@1, config: { issuer: "https://login.example.com", audiences: [invoices], jwksUri: "https://login.example.com/jwks" } } ] }
    gone: { host: gone.example.com, upstream: http://nobody.internal }
`)})
	if r := g.send(request{}); r.status != 418 || string(r.body) != "short and stout" {
		t.Errorf("an error of the backend: %v", r)
	}
	g.send(request{path: "/slow"}).expect(t, "a slow backend", 504, "upstream_timeout")
	g.send(request{host: "gone.example.com"}).expect(t, "no backend", 503, "upstream_unavailable")
	r := g.send(request{method: "POST", path: "/retry", body: []byte("{}")})
	if got := slow.got(r.id); r.status != 502 || len(got) != 3 || string(got[2].body) != "{}" {
		t.Errorf("two retries: %v after %d requests", r, len(got))
	}
	if r := g.send(request{path: "/old"}); r.status != 307 || !strings.HasSuffix(r.header.Get("location"), "/new") || len(r.body) > 0 {
		t.Errorf("a redirect: %v", r)
	}
	g.send(request{path: "/jwt"}).expect(t, "without a token", 401, "token_invalid")
	g.send(request{path: "/jwt", headers: [][2]string{login.token(t, "invoices")}}).expect(t, "nobody answers for the keys", 503, "policy_unavailable")
	if r := g.send(request{host: "gone.example.com", headers: [][2]string{{"content-type", "application/grpc"}}}); r.status != 200 || r.header.Get("grpc-status") != "14" || !strings.Contains(r.header.Get("grpc-message"), "upstream_unavailable") {
		t.Errorf("a gRPC client: %v", r)
	}
}

// soap is what a fault says. version is empty if the answer is no fault of
// either version.
type soap struct{ version, code, text, detail string }

// envelopes are the root elements of the versions and their content types.
var envelopes = map[[2]string]string{
	{"{http://schemas.xmlsoap.org/soap/envelope/}Envelope", "text/xml; charset=utf-8"}:           "1.1",
	{"{http://www.w3.org/2003/05/soap-envelope}Envelope", "application/soap+xml; charset=utf-8"}: "1.2",
}

func fault(t *testing.T, r response) soap {
	t.Helper()
	var e struct {
		XMLName xml.Name
		Body    struct {
			Fault struct {
				FaultCode   string `xml:"faultcode"`
				FaultString string `xml:"faultstring"`
				Old         struct {
					Inner string `xml:",innerxml"`
				} `xml:"detail"`
				Code   string `xml:"Code>Value"`
				Reason string `xml:"Reason>Text"`
				New    struct {
					Inner string `xml:",innerxml"`
				} `xml:"Detail"`
			}
		}
	}
	if err := xml.Unmarshal(r.body, &e); err != nil {
		t.Errorf("no XML: %v: %v", err, r)
		return soap{}
	}
	_, code, _ := strings.Cut(e.Body.Fault.FaultCode+e.Body.Fault.Code, ":")
	version := envelopes[[2]string{"{" + e.XMLName.Space + "}" + e.XMLName.Local, r.header.Get("content-type")}]
	return soap{version, code, e.Body.Fault.FaultString + e.Body.Fault.Reason, e.Body.Fault.Old.Inner + e.Body.Fault.New.Inner}
}

// Criterion 22, except for what the validator of spec 010 finds.
func TestSOAPFault(t *testing.T) {
	const own = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Server</faultcode><faultstring>of the backend</faultstring></s:Fault></s:Body></s:Envelope>`
	orders := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/404", "/json/404":
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"internal":"detail"}`))
		case "/502":
			w.Header().Set("content-type", "text/html")
			w.WriteHeader(502)
			_, _ = w.Write([]byte("<html>internal"))
		case "/fault":
			w.Header().Set("content-type", "text/xml; charset=utf-8")
			w.WriteHeader(500)
			_, _ = w.Write([]byte(own))
		}
	})
	check := &service{decide: func(m message) verdict {
		if m.header["x-reject"] != "" {
			return verdict{status: 400, code: "request_invalid", detail: "body /amount: enum"}
		}
		return verdict{}
	}}
	spec := `  apis:
    orders:
      host: invoices.example.com
      upstream: http://orders.internal
      policies: [ { ref: spg-soap-fault@1 } ]
      routes:
        - { path: /401, policies: [ { ref: spg-client-contract@1 } ] }
        - { path: /429, policies: [ { ref: spg-rate-limit@1, config: { requests: 1, per: 10m } } ] }
        - { path: /503, policies: [ { ref: acme-probe@1 } ] }
        - { path: /check, policies: [ { ref: acme-check@1 } ] }
        - { path: /json, drop: [spg-soap-fault], policies: [ { ref: spg-client-contract@1 } ] }
        - { path: /json/404, drop: [spg-soap-fault] }
        - { path: /json/check, drop: [spg-soap-fault], policies: [ { ref: acme-check@1 } ] }
    gone: { host: gone.example.com, upstream: http://nobody.internal, policies: [ { ref: spg-soap-fault@1 } ] }
`
	g := start(t, setup{backends: map[string]*backend{"orders.internal": orders}, services: map[string]*service{"acme-check": check}, credentials: map[string][]string{},
		repo: platform(t).group("billing", spec)})
	const mtom = `multipart/related; type="application/xop+xml"; start-info="application/soap+xml"; boundary=x`
	for _, version := range []struct {
		name, content, version string
	}{{"SOAP 1.1", "text/xml; charset=utf-8", "1.1"}, {"SOAP 1.2", "application/soap+xml", "1.2"}, {"MTOM 1.2", mtom, "1.2"}} {
		send := func(host, path string, h ...[2]string) response {
			return g.send(request{method: "POST", host: host, path: path, body: []byte("<x/>"), headers: append([][2]string{{"content-type", version.content}}, h...)})
		}
		send("", "/429")
		for _, test := range []struct {
			what, code, detail string
			r                  response
			client             bool
		}{
			{"401 of a policy", "invalid_client", "", send("", "/401"), true},
			{"429", "rate_limited", "", send("", "/429"), true},
			{"a crash", "policy_unavailable", "", send("", "/503", [2]string{"x-mode", "panic"}), false},
			{"a violation", "request_invalid", "body /amount: enum", send("", "/check", [2]string{"x-reject", "1"}), true},
			{"404 of the backend", "upstream_error", "backend answered 404", send("", "/404"), true},
			{"502 of the backend", "upstream_error", "backend answered 502", send("", "/502"), false},
			{"no backend", "upstream_unavailable", "", send("gone.example.com", "/"), false},
		} {
			f := fault(t, test.r)
			codes := map[string][2]string{"1.1": {"Server", "Client"}, "1.2": {"Receiver", "Sender"}}[version.version]
			code, status := codes[0], 500
			if test.client {
				if code = codes[1]; version.version == "1.2" {
					status = 400
				}
			}
			if test.code == "rate_limited" && test.r.header.Get("retry-after") == "" {
				t.Errorf("%s, %s: no retry-after: %v", version.name, test.what, test.r.header)
			}
			if f.version != version.version || f.code != code || test.r.status != status || !strings.Contains(string(test.r.body), test.code) || !strings.Contains(f.detail, test.detail) || strings.Contains(string(test.r.body), "internal") {
				t.Errorf("%s, %s: %+v in %v", version.name, test.what, f, test.r)
			}
		}
		if r := send("", "/fault"); r.status != 500 || string(r.body) != own {
			t.Errorf("%s: a fault of the backend: %v", version.name, r)
		}
		send("", "/json").expect(t, version.name+": a route without the policy", 401, "invalid_client")
		r := send("", "/json/check", [2]string{"x-reject", "1"})
		r.expect(t, version.name+": a violation on a route without the policy", 400, "request_invalid")
		if r.header.Get("content-type") != "application/problem+json" {
			t.Errorf("%s: a violation on a route without the policy: %v", version.name, r)
		}
		if r := send("", "/json/404"); r.status != 404 || string(r.body) != `{"internal":"detail"}` {
			t.Errorf("%s: an error of the backend on a route without the policy: %v", version.name, r)
		}
	}

	listeners := g.version("envoy/lds.yaml")
	g.repo.group("billing", strings.Replace(spec, "policies: [ { ref: spg-soap-fault@1 } ]\n      routes", "routes", 1))
	g.repo.edit(t, "groups/billing/group.yaml", "        - { path: /json, drop: [spg-soap-fault], ", "        - { path: /json, ")
	g.repo.edit(t, "groups/billing/group.yaml", "        - { path: /json/404, drop: [spg-soap-fault] }\n", "")
	g.repo.edit(t, "groups/billing/group.yaml", "        - { path: /json/check, drop: [spg-soap-fault], ", "        - { path: /json/check, ")
	g.change()
	if g.version("envoy/lds.yaml") != listeners {
		t.Error("the policy changes the listeners")
	}
	g.send(request{method: "POST", path: "/401", headers: [][2]string{{"content-type", "text/xml"}}}).expect(t, "without the policy", 401, "invalid_client")
}
