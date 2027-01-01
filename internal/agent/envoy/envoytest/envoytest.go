// Package envoytest stands in for Envoy's admin interface in tests.
package envoytest

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// Envoy answers on a Unix socket what a test tells it to.
type Envoy struct {
	// Socket is the path of the socket.
	Socket string

	listener net.Listener
	server   *http.Server
	mu       sync.Mutex
	answers  map[string]http.HandlerFunc
	requests []string
}

// New returns an Envoy that does not run yet.
func New(t testing.TB) *Envoy {
	t.Helper()
	// t.TempDir is too long for a socket on macOS.
	dir, err := os.MkdirTemp("", "spg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	e := &Envoy{Socket: filepath.Join(dir, "admin.sock"), answers: map[string]http.HandlerFunc{}}
	t.Cleanup(e.Stop)
	e.Answer("/ready", http.StatusOK, "LIVE\n")
	e.Answer("/server_info", http.StatusOK, `{"version": "b2d89e0a/1.40.2/Clean/RELEASE/BoringSSL"}`)
	e.Answer("/stats", http.StatusOK, `{"stats":[{"name":"listener_manager.lds.version_text","value":"v-1"},{"name":"http.spg---ingress.rds.spg---ingress.version_text","value":"v-2"}]}`)
	e.Handle("/stats/prometheus", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
		_, _ = w.Write([]byte("# TYPE envoy_x counter\nenvoy_x{} 1\n"))
	})
	e.Answer("/drain_listeners", http.StatusOK, "OK\n")
	return e
}

// Start lets it listen, in place of the socket of an earlier start.
func (e *Envoy) Start(t testing.TB) {
	t.Helper()
	if err := os.RemoveAll(e.Socket); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", e.Socket)
	if err != nil {
		t.Fatal(err)
	}
	// As after the end of Envoy, the socket stays.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	s := &http.Server{Handler: http.HandlerFunc(e.serve)}
	e.mu.Lock()
	e.listener, e.server = l, s
	e.mu.Unlock()
	go func() { _ = s.Serve(l) }()
}

// Stop ends it with all its connections, as when the process is gone.
func (e *Envoy) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.server != nil {
		// The server may not know its listener yet.
		_ = e.listener.Close()
		_ = e.server.Close()
		e.server = nil
	}
}

func (e *Envoy) serve(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.requests = append(e.requests, r.Method+" "+r.URL.RequestURI())
	f := e.answers[r.URL.Path]
	e.mu.Unlock()
	if f == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f(w, r)
}

// Answer sets what it answers to a path from now on.
func (e *Envoy) Answer(path string, status int, body string) {
	e.Handle(path, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

// Handle is Answer with a function.
func (e *Envoy) Handle(path string, f http.HandlerFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answers[path] = f
}

// Requests returns the requests so far, each as its method and its address.
func (e *Envoy) Requests() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.requests)
}
