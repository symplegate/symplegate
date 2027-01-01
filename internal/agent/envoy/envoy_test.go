package envoy

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/agent/envoy/envoytest"
)

func start(t *testing.T) (*envoytest.Envoy, *Client) {
	t.Helper()
	e := envoytest.New(t)
	e.Start(t)
	return e, New(e.Socket)
}

func TestReady(t *testing.T) {
	e, c := start(t)
	if live, err := c.Ready(t.Context()); !live || err != nil {
		t.Errorf("LIVE: %t, %v", live, err)
	}
	e.Answer("/ready", http.StatusServiceUnavailable, "PRE_INITIALIZING\n")
	if live, err := c.Ready(t.Context()); live || err != nil {
		t.Errorf("starting: %t, %v", live, err)
	}
	e.Answer("/ready", http.StatusForbidden, "")
	if live, err := c.Ready(t.Context()); live || err == nil || err.Error() != "the answer of Envoy to /ready is 403" {
		t.Errorf("forbidden: %t, %v", live, err)
	}
}

func TestVersion(t *testing.T) {
	e, c := start(t)
	if got, err := c.Version(t.Context()); err != nil || got != "1.40.2" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, body := range []string{`{}`, `{"version": "1.40.2"}`, `x`} {
		e.Answer("/server_info", http.StatusOK, body)
		if got, err := c.Version(t.Context()); err == nil {
			t.Errorf("%s: got %q", body, got)
		}
	}
}

func TestStats(t *testing.T) {
	e, c := start(t)
	e.Answer("/stats", http.StatusOK, `{"stats":[{"name":"listener_manager.lds.version_text","value":"v-1"},
		{"name":"listener_manager.lds.version","value":17241709254077376921},{"name":"cluster_manager.warming_clusters","value":0},
		{"histograms":{"supported_quantiles":[0,25],"computed_quantiles":[]}}]}`)
	got, err := c.Stats(t.Context(), `^(a\.b|c d)$`)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got.Texts, map[string]string{"listener_manager.lds.version_text": "v-1"}) ||
		!maps.Equal(got.Numbers, map[string]uint64{"listener_manager.lds.version": 17241709254077376921, "cluster_manager.warming_clusters": 0}) {
		t.Errorf("got %+v", got)
	}
	if want := `GET /stats?format=json&filter=%5E%28a%5C.b%7Cc+d%29%24`; !slices.Contains(e.Requests(), want) {
		t.Errorf("requests %q, want %q", e.Requests(), want)
	}
	for _, body := range []string{"", "x", `{"stats": {}}`, `{"stats":[{"name":"a","value":-1}]}`, `{"stats":[{"name":"a","value":1.5}]}`} {
		e.Answer("/stats", http.StatusOK, body)
		if got, err := c.Stats(t.Context(), ""); err == nil {
			t.Errorf("%s: got %+v", body, got)
		}
	}
}

func TestPrometheusAndDrain(t *testing.T) {
	e, c := start(t)
	body, contentType, err := c.Prometheus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "text/plain; charset=UTF-8" {
		t.Errorf("content type %q", contentType)
	}
	defer body.Close()
	if data, err := io.ReadAll(body); err != nil || !strings.Contains(string(data), "envoy_x{} 1\n") {
		t.Errorf("got %q, %v", data, err)
	}
	if err := c.Drain(t.Context()); err != nil {
		t.Error(err)
	}
	if want := []string{"GET /stats/prometheus?usedonly", "POST /drain_listeners?graceful"}; !slices.Equal(e.Requests(), want) {
		t.Errorf("requests %q, want %q", e.Requests(), want)
	}
}

// An Envoy that does not run is told apart from one that hangs.
func TestDown(t *testing.T) {
	e := envoytest.New(t)
	c := New(e.Socket)
	down := func(name string) {
		t.Helper()
		if _, err := c.Ready(t.Context()); err != ErrDown {
			t.Errorf("%s: %v", name, err)
		}
	}
	down("without a socket")
	if _, err := c.Started(); err != ErrDown {
		t.Errorf("without a socket: %v", err)
	}
	e.Start(t)
	if _, err := c.Ready(t.Context()); err != nil {
		t.Error(err)
	}
	first, err := c.Started()
	if err != nil {
		t.Error(err)
	}
	e.Stop()
	down("after its end")
	if at, err := c.Started(); err != nil || !at.Equal(first) {
		t.Errorf("the end of Envoy is a start: %v, %v", at, err)
	}
	time.Sleep(10 * time.Millisecond) // file systems count in milliseconds
	e.Start(t)
	if at, err := c.Started(); err != nil || at.Equal(first) {
		t.Errorf("a start is not seen: %v, %v", at, err)
	}
	e.Handle("/ready", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	down("an end before the answer")
	e.Handle("/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "50")
		_, _ = w.Write([]byte(`{"stats":[`))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	if _, err := c.Stats(t.Context(), ""); err != ErrDown {
		t.Errorf("an end in the middle of the answer: %v", err)
	}
	e.Handle("/ready", func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = conn.Write([]byte("no HTTP\r\n\r\n"))
		conn.Close()
	})
	if _, err := c.Ready(t.Context()); err == nil || err.Error() != "the answer of Envoy to /ready is no HTTP" {
		t.Errorf("no HTTP: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	e.Handle("/ready", func(_ http.ResponseWriter, r *http.Request) { cancel(); <-r.Context().Done() })
	if _, err := c.Ready(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

// An Envoy that ends while the request waits unread resets the connection. On
// macOS this is a plain end.
func TestReset(t *testing.T) {
	// It can also end before it has the request.
	for _, wait := range []time.Duration{50 * time.Millisecond, 0} {
		reset(t, wait)
	}
}

func reset(t *testing.T, wait time.Duration) {
	e := envoytest.New(t)
	l, err := net.Listen("unix", e.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			time.Sleep(wait) // after 50 ms the request is there
			conn.Close()
		}
	}()
	for range 20 {
		if _, err := New(e.Socket).Ready(t.Context()); err != ErrDown {
			t.Errorf("after %s: %v", wait, err)
		}
	}
}

// The limit counts from the last byte, not from the request, and a slow reader
// does not count at all.
func TestSlow(t *testing.T) {
	e, c := start(t)
	c.Limit = 200 * time.Millisecond
	e.Handle("/ready", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if _, err := c.Ready(t.Context()); !errors.Is(err, ErrSilent) || err.Error() != "no answer of Envoy to /ready within 200ms" {
		t.Errorf("no answer: %v", err)
	}
	parts := func(n int, hang bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for range n {
				_, _ = w.Write([]byte("x\n"))
				w.(http.Flusher).Flush()
				time.Sleep(c.Limit / 4)
			}
			if hang {
				<-r.Context().Done()
			}
		}
	}
	read := func() (int, error) {
		body, _, err := c.Prometheus(t.Context())
		if err != nil {
			return 0, err
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		return len(data), err
	}
	e.Handle("/stats/prometheus", parts(10, false))
	if n, err := read(); n != 20 || err != nil {
		t.Errorf("a long answer: %d bytes, %v", n, err)
	}
	func() {
		body, _, err := c.Prometheus(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		time.Sleep(2 * c.Limit)
		if data, err := io.ReadAll(body); len(data) != 20 || err != nil {
			t.Errorf("a slow reader: %d bytes, %v", len(data), err)
		}
	}()
	e.Handle("/stats/prometheus", parts(1, true))
	if n, err := read(); n != 2 || err == nil || err.Error() != "no answer of Envoy to /stats/prometheus within 200ms" {
		t.Errorf("an answer that stops: %d bytes, %v", n, err)
	}
}
