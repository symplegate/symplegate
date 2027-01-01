package render_test

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// outside is a service outside the pod (spec 019, A service of its own). Its
// server has the default settings of gRPC, like one of another author, but for
// the size of a message, which every service has to raise (spec 003).
type outside struct {
	*service
	// tls is how it speaks TLS, nil for plain HTTP/2.
	tls     *tls.Config
	port    int
	mu      sync.Mutex
	callers []caller
}

// caller is what a call says about Envoy.
type caller struct{ authority, sni, certificate string }

// listen starts the service on a port, 0 for a free one.
func (o *outside) listen(t *testing.T, port int) *backend {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	options := []grpc.ServerOption{grpc.MaxRecvMsgSize(1 << 30), grpc.StreamInterceptor(o.note)}
	if o.tls != nil {
		options = append(options, grpc.Creds(credentials.NewTLS(o.tls)))
	}
	o.server, o.port = grpc.NewServer(options...), l.Addr().(*net.TCPAddr).Port
	procv3.RegisterExternalProcessorServer(o.server, o.service)
	go func(s *grpc.Server) { _ = s.Serve(l) }(o.server)
	t.Cleanup(o.server.Stop)
	return &backend{port: o.port}
}

func (o *outside) note(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	c := caller{authority: strings.Join(md.Get(":authority"), " ")}
	if p, ok := peer.FromContext(stream.Context()); ok {
		if info, ok := p.AuthInfo.(credentials.TLSInfo); ok {
			c.sni = info.State.ServerName
			if len(info.State.PeerCertificates) > 0 {
				c.certificate = info.State.PeerCertificates[0].Subject.CommonName
			}
		}
	}
	o.mu.Lock()
	o.callers = append(o.callers, c)
	o.mu.Unlock()
	return next(srv, stream)
}

// environment gives the platform services, as the text of the field.
func (r repository) environment(services string) repository {
	r["platform/test.yaml"] = "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata: { name: test }\nspec:\n  secretStore: { type: env }\n  services:\n" + services
	return r
}

// define adds a definition without a local block, whose service has its name.
func (r repository) define(name, timeout, onFailure string) repository {
	r["platform/definitions/"+name+".yaml"] = `apiVersion: gatewright.org/v1alpha1
kind: PolicyDefinition
metadata: { name: ` + name + `, version: 1.0.0 }
spec:
  interface:
    category: validation
    directions: [request]
    capabilities: [reads-body, can-reject]
    configSchema: { type: object, properties: { mark: { type: string } } }
  implementation:
    type: extProc
    service: ` + name + `
    needs: [requestHeaders, requestBody]
    timeout: ` + timeout + `
    onFailure: ` + onFailure + `
`
	return r
}

// Spec 019, the table under A service of its own.
func TestServiceOutside(t *testing.T) {
	needEnvoy(t)
	private, strange := &ca{}, &ca{}
	private.make(t)
	roots := x509.NewCertPool()
	roots.AddCert(private.cert)
	with := func(by *ca, name string) *tls.Config {
		return &tls.Config{Certificates: []tls.Certificate{by.issue(t, name)}}
	}
	asks := with(private, "mutual.policies.internal")
	asks.ClientAuth, asks.ClientCAs = tls.RequireAndVerifyClientCert, roots

	plain, secure := &outside{}, &outside{tls: with(private, "secure.policies.internal")}
	mutual := &outside{tls: asks}
	cases := []struct {
		// name is that of the service, the definition and the API.
		name, url, tls string
		to             *outside // nil if nobody listens
		allow          bool
		want           caller
		// reason is what the access log says about a call that fails.
		reason string
	}{
		{name: "plain", url: "http://plain.policies.internal:8080", to: plain, want: caller{authority: "plain.policies.internal:8080"}},
		{name: "standard", url: "http://Standard.policies.internal:80", to: &outside{}, want: caller{authority: "standard.policies.internal"}},
		{name: "address", url: "http://10.20.0.9:50051", to: &outside{}, want: caller{authority: "10.20.0.9:50051"}},
		{name: "secure", url: "https://secure.policies.internal:8443", tls: "{ ca: policies-ca.pem }", to: secure,
			want: caller{authority: "secure.policies.internal:8443", sni: "secure.policies.internal"}},
		{name: "public", url: "https://public.policies.internal", to: &outside{tls: with(authority, "public.policies.internal")},
			want: caller{authority: "public.policies.internal", sni: "public.policies.internal"}},
		{name: "secure-address", url: "https://10.20.0.10:8443", tls: "{ ca: policies-ca.pem }", to: &outside{tls: with(private, "10.20.0.10")},
			want: caller{authority: "10.20.0.10:8443"}},
		{name: "mutual", url: "https://mutual.policies.internal:8443", tls: "{ ca: policies-ca.pem, clientCertificate: { credential: tls/policies } }", to: mutual,
			want: caller{authority: "mutual.policies.internal:8443", sni: "mutual.policies.internal", certificate: "gateway"}},

		{name: "no-certificate", url: "https://mutual.policies.internal:8443", tls: "{ ca: policies-ca.pem }", to: mutual, reason: "connection_termination"},
		{name: "another-host", url: "https://another.policies.internal:8443", tls: "{ ca: policies-ca.pem }", to: secure, reason: "verify_cert_failed:_SAN_matcher"},
		{name: "unknown-ca", url: "https://unknown.policies.internal:8443", tls: "{ ca: policies-ca.pem }", to: &outside{tls: with(strange, "unknown.policies.internal")}, reason: "unable_to_get_local_issuer_certificate"},
		{name: "tls-to-plain", url: "https://plain.policies.internal:8081", tls: "{ ca: policies-ca.pem }", to: plain, reason: "WRONG_VERSION_NUMBER"},
		{name: "plain-to-tls", url: "http://secure.policies.internal:8081", to: secure, reason: "connection_termination"},
		{name: "nobody", url: "http://nobody.policies.internal:8080", reason: "Connection_refused"},
		{name: "nobody-allow", url: "http://nobody.policies.internal:8080", allow: true, reason: "Connection_refused"},
		{name: "unresolved", url: "http://unresolved.policies.internal:8080", reason: "no_healthy_upstream"},
	}

	invoices := serve(t, nil)
	s := setup{repo: platform(t), backends: map[string]*backend{"invoices.internal": invoices}, credentials: map[string][]string{},
		dns: unknownHosts(t), unresolved: "unresolved.policies.internal"}
	s.repo["platform/policies-ca.pem"] = string(private.pem)
	cert, key := texts(t, private.issue(t, "gateway"))
	s.pairs = map[string][2]string{"tls/policies": {cert, key}}
	services, apis := "", "  apis:\n"
	for _, c := range cases {
		onFailure, tls := "deny", ""
		if c.allow {
			onFailure = "allow"
		}
		if c.tls != "" {
			tls = ", tls: " + c.tls
		}
		services += fmt.Sprintf("    %s: { url: %q%s }\n", c.name, c.url, tls)
		s.repo.define(c.name, "2s", onFailure)
		apis += fmt.Sprintf("    %[1]s:\n      host: %[1]s.example.com\n      upstream: http://invoices.internal\n      policies: [ { ref: gwr-access-log@1 }, { ref: gwr-size-limit@1, config: { maxRequestBytes: 10485760 } }, { ref: %[1]s@1, config: { mark: %[1]s } } ]\n", c.name)
		if c.to == nil {
			continue
		}
		if c.to.service == nil {
			c.to.service = &service{decide: func(m message) verdict {
				if m.header["x-reject"] != "" {
					return verdict{status: 400, code: "request_invalid", detail: "body: word"}
				}
				return verdict{}
			}}
			c.to.listen(t, 0)
		}
		_, host, _ := strings.Cut(strings.ToLower(c.url), "://")
		if !strings.Contains(host, ":") {
			host += ":443"
		}
		s.backends[host] = &backend{port: c.to.port}
	}
	s.repo.environment(services).group("billing", apis)
	g := start(t, s)

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ask := request{method: "POST", host: c.name + ".example.com", body: bytes.Repeat([]byte("word "), 1<<20)}
			if c.reason != "" {
				ask.body = ask.body[:100]
				r := g.send(ask)
				r.expect(t, "with a body", 503, "policy_unavailable")
				if len(invoices.got(r.id)) > 0 {
					t.Error("the backend got a request that no policy has seen")
				}
				g.eventually("the access log names the reason "+c.reason, func() bool {
					return slices.ContainsFunc(g.access(r.requestID()), func(l map[string]any) bool {
						return l["event"] == "access" && strings.Contains(fmt.Sprint(l["details"]), c.reason)
					})
				})
				r = g.send(request{host: ask.host})
				if c.allow {
					r.expect(t, "without a body", 200, "")
				} else {
					r.expect(t, "without a body", 503, "policy_unavailable")
				}
				return
			}
			r := g.send(ask)
			r.expect(t, "5 MiB", 200, "")
			if got := invoices.got(r.id); len(got) != 1 || !bytes.Equal(got[0].body, ask.body) {
				t.Errorf("the backend got %d requests, or another body", len(got))
			}
			var config struct{ Mark string }
			seen := c.to.got(r.id)
			if len(seen) != 1 || json.Unmarshal(seen[0].document.Config, &config) != nil || config.Mark != c.name || seen[0].document.Context.API != "billing:"+c.name || !bytes.Equal(seen[0].body, ask.body) {
				t.Errorf("the service got %d messages, config %v", len(seen), config)
			}
			ask.headers = [][2]string{{"x-reject", "1"}}
			r = g.send(ask)
			r.expect(t, "a rejection", 400, "request_invalid")
			if !strings.Contains(string(r.body), `"detail":"body: word"`) || len(invoices.got(r.id)) > 0 {
				t.Errorf("a rejection: %v", r)
			}
			c.to.mu.Lock()
			defer c.to.mu.Unlock()
			if got := slices.Compact(slices.Clone(c.to.callers)); !slices.Equal(got, []caller{c.want}) {
				t.Errorf("the service was called as %+v, want %+v", got, c.want)
			}
		})
	}
}

// unknownHosts starts a DNS server that knows no host, and returns its port.
func unknownHosts(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		for b := make([]byte, 1500); ; {
			n, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			if n > 3 {
				b[2], b[3] = b[2]|0x80, 3 // an answer: the name does not exist
				_, _ = c.WriteTo(b[:n], from)
			}
		}
	}()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// oneOutside starts a gateway with an API whose policy calls the service at an
// address.
func oneOutside(t *testing.T, at *backend, timeout string) *gateway {
	t.Helper()
	repo := platform(t).define("acme", timeout, "deny").environment("    acme: { url: \"http://acme.policies.internal:8080\" }\n")
	return start(t, setup{backends: map[string]*backend{"invoices.internal": serve(t, nil), "acme.policies.internal:8080": at}, credentials: map[string][]string{},
		repo: repo.group("billing", "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal, policies: [ { ref: acme@1 } ] }\n")})
}

// Envoy finds a service again after it was away, without a new configuration.
func TestServiceOutsideReturns(t *testing.T) {
	needEnvoy(t)
	o := &outside{service: &service{}}
	g := oneOutside(t, o.listen(t, 0), "2s")
	g.send(request{}).expect(t, "before", 200, "")
	o.server.Stop()
	g.send(request{}).expect(t, "without the service", 503, "policy_unavailable")
	o.listen(t, o.port)
	g.eventually("the service answers again", func() bool { return g.send(request{}).status == 200 })
}

// A new address in the environment takes effect with a bundle, and no request
// is lost, also not when the agent removes the old cluster.
func TestServiceOutsideMoves(t *testing.T) {
	needEnvoy(t)
	before, after := &outside{service: &service{}}, &outside{service: &service{}}
	g := oneOutside(t, before.listen(t, 0), "2s")
	g.backends["new.policies.internal:9090"] = after.listen(t, 0)
	g.repo.edit(t, "platform/test.yaml", "http://acme.policies.internal:8080", "http://new.policies.internal:9090")
	answers := g.during(request{}, func() {
		g.change()
		time.Sleep(2 * time.Second) // the drain time
		g.clean()
		time.Sleep(time.Second)
	})
	seen := map[string]int{}
	for _, o := range []*outside{before, after} {
		o.service.mu.Lock()
		for _, m := range o.seen {
			seen[m.header["x-correlation-id"]]++
		}
		o.service.mu.Unlock()
	}
	for _, r := range answers {
		if r.status != 200 || seen[r.id] != 1 {
			t.Errorf("%v, seen %d times", r, seen[r.id])
		}
	}
	r := g.send(request{})
	after.mu.Lock()
	defer after.mu.Unlock()
	if want := (caller{authority: "new.policies.internal:9090"}); len(after.got(r.id)) != 1 || !slices.Equal(slices.Compact(slices.Clone(after.callers)), []caller{want}) {
		t.Errorf("%v does not reach the new address as %+v", r, want)
	}
}

// A service that reads a body enforces its own time limit: Envoy does not apply
// the timeout of the definition to the call.
func TestServiceOutsideSilent(t *testing.T) {
	needEnvoy(t)
	t.Parallel()
	release := make(chan struct{})
	o := &outside{service: &service{decide: func(message) verdict { <-release; return verdict{} }}}
	g := oneOutside(t, o.listen(t, 0), "1s")
	c := g.begin(request{})
	select {
	case r := <-c:
		t.Errorf("an answer to a call without one: %v", r)
	case <-time.After(6 * time.Second):
	}
	close(release)
	(<-c).expect(t, "after the service has answered", 200, "")
}

// begin sends a request over a connection of its own and returns at once. The
// answer may take a minute.
func (g *gateway) begin(r request) <-chan response {
	out := make(chan response, 1)
	go func() {
		defer close(out)
		c, err := g.connect()
		if err != nil {
			return
		}
		defer c.Close()
		out <- c.patient(r)
	}()
	return out
}

// patient is do for an answer that may take a minute. It returns the status 0
// if the connection breaks.
func (c *connection) patient(r request) response {
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	out := response{id: fmt.Sprintf("t-%d", requests.Add(1))}
	if _, err := c.Write(r.bytes(out.id)); err != nil {
		return out
	}
	answer, err := http.ReadResponse(c.in, nil)
	if err != nil {
		return out
	}
	defer answer.Body.Close()
	var body bytes.Buffer
	if _, err := body.ReadFrom(answer.Body); err == nil {
		out.status, out.header, out.body = answer.StatusCode, answer.Header, body.Bytes()
	}
	return out
}

// relay passes connections on to a service, until the test lets them die
// without a word: they stay open, but nothing goes through any more.
type relay struct {
	// to is the port to which new connections go.
	to    atomic.Int64
	mu    sync.Mutex
	dead  []*atomic.Bool
	total int
}

func (r *relay) start(t *testing.T, to int) *backend {
	t.Helper()
	r.to.Store(int64(to))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", "127.0.0.1:"+strconv.FormatInt(r.to.Load(), 10))
			if err != nil {
				in.Close()
				continue
			}
			dead := &atomic.Bool{}
			r.mu.Lock()
			r.dead = append(r.dead, dead)
			r.total++
			r.mu.Unlock()
			pass := func(to, from net.Conn) {
				for b := make([]byte, 32<<10); ; {
					n, err := from.Read(b)
					if err == nil && dead.Load() {
						continue
					}
					if err == nil {
						_, err = to.Write(b[:n])
					}
					if err != nil {
						to.Close()
						from.Close()
						return
					}
				}
			}
			go pass(out, in)
			go pass(in, out)
		}
	}()
	return &backend{port: l.Addr().(*net.TCPAddr).Port}
}

// kill lets the connections die that there are. New ones live.
func (r *relay) kill() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.dead {
		d.Store(true)
	}
	r.dead = nil
}

func (r *relay) connections() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total
}

// Spec 019, A connection that dies without a word: Envoy asks whether the
// service is alive before a call that follows 10 s of silence, and gives the
// connection up after 5 s without an answer.
func TestServiceOutsideDies(t *testing.T) {
	needEnvoy(t)
	t.Parallel()
	run := func(name string, decide func(message) verdict, test func(t *testing.T, g *gateway, r *relay)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, r := &outside{service: &service{decide: decide}}, &relay{}
			o.listen(t, 0)
			test(t, oneOutside(t, r.start(t, o.port), "2s"), r)
		})
	}

	// A thread of Envoy has connections of its own, and a connection of a
	// client stays with its thread.
	run("idle", nil, func(t *testing.T, g *gateway, r *relay) {
		c, err := g.connect()
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.patient(request{}).expect(t, "before", 200, "")
		r.kill()
		time.Sleep(11 * time.Second)
		began := time.Now()
		c.patient(request{}).expect(t, "the first call on the dead connection", 503, "policy_unavailable")
		if d := time.Since(began); d < 4*time.Second || d > 8*time.Second {
			t.Errorf("the answer took %s, want about 5 s", d)
		}
		c.patient(request{}).expect(t, "the next call", 200, "")
	})

	run("under traffic", nil, func(t *testing.T, g *gateway, r *relay) {
		for range 16 { // on both threads
			g.send(request{}).expect(t, "before", 200, "")
		}
		r.kill()
		began := time.Now()
		var answers []<-chan response
		for time.Since(began) < 20*time.Second {
			answers = append(answers, g.begin(request{}))
			time.Sleep(100 * time.Millisecond)
		}
		lost := 0
		for i, c := range answers {
			switch a := <-c; {
			case a.status == 503 && i < 180: // sent within 18 s
				lost++
			case a.status != 200:
				t.Errorf("call %d: %v", i, a)
			}
		}
		if d := time.Since(began); lost == 0 || d > 30*time.Second {
			t.Errorf("%d calls of %d lost, the last answer after %s", lost, len(answers), d)
		}
	})

	// Envoy does not ask during a call: a server with the default settings of
	// gRPC closes the connection at the fourth question in a row, here after
	// 40 s.
	run("a long call lives", func(message) verdict { time.Sleep(45 * time.Second); return verdict{} }, func(t *testing.T, g *gateway, r *relay) {
		(<-g.begin(request{})).expect(t, "a call of 45 s", 200, "")
		if n := r.connections(); n != 1 {
			t.Errorf("%d connections, want 1", n)
		}
	})
}
