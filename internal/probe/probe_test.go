package probe

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// serve answers one path on a port of 127.0.0.1, which it returns.
func serve(t *testing.T, path string, answer http.HandlerFunc) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, answer)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

func TestReady(t *testing.T) {
	status := func(path string, code int) string {
		return serve(t, path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
	}
	ready := status("/ready", 200)
	for name, tt := range map[string]struct{ listen, want string }{
		"every address":      {":" + ready, ""},
		"every IPv4 address": {"0.0.0.0:" + ready, ""},
		"every IPv6 address": {"[::]:" + ready, ""},
		"one address":        {"127.0.0.1:" + ready, ""},
		"a name":             {"localhost:" + ready, ""},
		// The server listens on 127.0.0.1 only.
		"nobody listens":      {"[::1]:" + ready, "dial tcp [::1]:" + ready},
		"an address and zone": {"[::1%lo]:" + ready, "dial tcp [::1%lo]:" + ready},
		"not ready":           {":" + status("/ready", 503), "/ready answers 503 Service Unavailable"},
		"another success":     {":" + status("/ready", 204), "/ready answers 204 No Content"},
		"another program":     {":" + status("/", 404), "/ready answers 404 Not Found"},
		"no port":             {"8081", "missing port in address"},
		"an unset variable":   {"", "missing port in address"},
		"no brackets":         {"::1:" + ready, "too many colons"},
	} {
		t.Run(name, func(t *testing.T) {
			switch err := Ready(tt.listen); {
			case tt.want == "" && err != nil:
				t.Error(err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestReadyGivesUp(t *testing.T) {
	old := timeout
	timeout = 200 * time.Millisecond
	t.Cleanup(func() { timeout = old })
	end := make(chan struct{})
	silent := serve(t, "/ready", func(http.ResponseWriter, *http.Request) { <-end })
	t.Cleanup(func() { close(end) }) // runs first: the server waits for its answers
	if err := Ready(":" + silent); err == nil || !strings.Contains(err.Error(), "127.0.0.1:"+silent) || !strings.Contains(err.Error(), "Client.Timeout") {
		t.Errorf("got %v", err)
	}
}
