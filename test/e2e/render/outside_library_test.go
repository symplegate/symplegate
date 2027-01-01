package render_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/sdk/extproc"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// words is a policy on the library. It rejects a body with "bad", and holds one
// with "wait" until the test releases it.
type words struct{ release chan struct{} }

func (words) Report() bool { return false }

func (words) Cost(*extproc.Request) (int64, *extproc.Violation) { return 0, nil }

func (w words) Check(ctx context.Context, r *extproc.Request) (extproc.Outcome, error) {
	switch {
	case bytes.Contains(r.Body, []byte("bad")):
		return extproc.Outcome{Violations: []extproc.Violation{{Code: "request_invalid", Status: 400, In: "body", At: "/", Rule: "word"}}, Total: 1}, nil
	case bytes.Contains(r.Body, []byte("wait")):
		select {
		case <-w.release:
		case <-ctx.Done():
			return extproc.Outcome{}, ctx.Err()
		}
	}
	return extproc.Outcome{}, nil
}

// output keeps what a service writes.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// listensOn finds the port in the line started.
var listensOn = regexp.MustCompile(`"event":"started".*"address":"127\.0\.0\.1:(\d+)"`)

// startLibrary starts a service on the library outside the pod, and returns its
// port and what ends it as SIGTERM does.
func startLibrary(t *testing.T, o extproc.Options, out *output, policy words) (port int, stop func()) {
	t.Helper()
	o.Service, o.MemoryLimit, o.Version, o.Listen, o.Address, o.Log = "acme", 512<<20, "1.0.0", "127.0.0.1:0", "127.0.0.1:0", out
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := extproc.Run(ctx, o, func(*policylog.Document) (extproc.Instance, error) { return policy, nil }); err != nil {
			t.Error(err)
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if m := listensOn.FindStringSubmatch(out.String()); m != nil {
			port, _ = strconv.Atoi(m[1])
			return port, stop
		}
	}
	t.Fatal("the service does not start")
	return 0, nil
}

// Spec 019, A service of its own on the library: Envoy calls it over TCP with
// TLS and a client certificate, and its questions never end a connection with
// calls that take long.
func TestServiceOutsideLibrary(t *testing.T) {
	needEnvoy(t)
	t.Parallel()
	private, dir := &ca{}, t.TempDir()
	out, policy := &output{}, words{release: make(chan struct{})}
	o := extproc.Options{}
	cert, key := texts(t, private.issue(t, "acme.policies.internal"))
	for _, f := range []struct {
		to            *string
		name, content string
	}{{&o.TLSCert, "tls.crt", cert}, {&o.TLSKey, "tls.key", key}, {&o.TLSClientCA, "ca.crt", string(private.pem)}} {
		*f.to = filepath.Join(dir, f.name)
		if err := os.WriteFile(*f.to, []byte(f.content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	port, _ := startLibrary(t, o, out, policy)

	s := setup{backends: map[string]*backend{"invoices.internal": serve(t, nil), "acme.policies.internal:8443": {port: port}}, credentials: map[string][]string{},
		repo: platform(t).define("acme", "1m", "deny").environment("    acme: { url: \"https://acme.policies.internal:8443\", tls: { ca: policies-ca.pem, clientCertificate: { credential: tls/policies } } }\n")}
	s.repo["platform/policies-ca.pem"] = string(private.pem)
	cert, key = texts(t, private.issue(t, "gateway"))
	s.pairs = map[string][2]string{"tls/policies": {cert, key}}
	s.repo.group("billing", "  apis:\n    invoices: { host: invoices.example.com, upstream: http://invoices.internal, policies: [ { ref: acme@1 } ] }\n")
	g := start(t, s)

	post := func(body string) request { return request{method: "POST", body: []byte(body)} }
	g.send(post("good")).expect(t, "a request that passes", 200, "")
	r := g.send(post("bad"))
	r.expect(t, "a rejection", 400, "request_invalid")
	if !strings.Contains(string(r.body), `"detail":"body /: word"`) {
		t.Errorf("a rejection: %s", r.body)
	}
	g.eventually("the service writes its line", func() bool {
		return strings.Contains(out.String(), `"requestId":"`+r.requestID()+`"`)
	})

	// Envoy asks before the calls of each round, as they follow 10 s of
	// silence. Several calls reach both of its threads.
	var held []<-chan response
	for round := range 5 {
		if round > 0 {
			time.Sleep(11 * time.Second)
		}
		for range 6 {
			held = append(held, g.begin(post("wait")))
		}
	}
	time.Sleep(time.Second) // the last questions
	close(policy.release)
	for i, c := range held {
		(<-c).expect(t, "call "+strconv.Itoa(i), 200, "")
	}
}

// A service on the library that stops ends its connections without loss, if new
// ones go elsewhere by then, as the preStop of spec 019 makes sure. A call that
// is open at the stop gets its answer.
func TestServiceOutsideLibraryStops(t *testing.T) {
	needEnvoy(t)
	release := make(chan struct{})
	before, stop := startLibrary(t, extproc.Options{}, &output{}, words{release: release})
	after, _ := startLibrary(t, extproc.Options{}, &output{}, words{})
	r := &relay{}
	g := oneOutside(t, r.start(t, before), "2s")
	var held <-chan response
	answers := g.during(request{}, func() {
		held = g.begin(request{method: "POST", body: []byte("wait")})
		time.Sleep(300 * time.Millisecond)
		r.to.Store(int64(after))
		time.Sleep(300 * time.Millisecond)
		time.AfterFunc(300*time.Millisecond, func() { close(release) })
		stop()
		time.Sleep(300 * time.Millisecond)
	})
	for _, a := range answers {
		if a.status != 200 {
			t.Errorf("one of %d requests: %v", len(answers), a)
		}
	}
	(<-held).expect(t, "a call that is open at the stop", 200, "")
}
