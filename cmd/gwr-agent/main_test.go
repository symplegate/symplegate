package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andreaseri/gatewright/sdk/extproc"
)

func TestRun(t *testing.T) {
	const config = `{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"}, "bundle": {"layout": "/bundle"},
		"registry": {"allowedSources": ["r.io"]}, "secretStore": {"type": "env"}, "listen": "127.0.0.1:0", "drainListen": "localhost:0"}`
	env := func(name string) string {
		return map[string]string{"GWR_AGENT_CONFIG": config, "GWR_ENVOY_BOOTSTRAP": "node: {id: main}"}[name]
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for name, tt := range map[string]struct {
		args           []string
		env            func(string) string
		code           int
		stdout, stderr string
	}{
		"stopped by a signal": {[]string{"--root", t.TempDir()}, env, 0, `"message":"the agent stops"`, ""},
		"no configuration":    {nil, func(string) string { return "" }, 1, `"code":"AGENT_CONFIG"`, ""},
		"an unknown flag":     {[]string{"--rot"}, env, 2, "", "flag provided but not defined: -rot"},
		"the version":         {[]string{"--version"}, env, 0, "gwr-agent (no release)\n", ""},
		"an argument":         {[]string{"x"}, env, 2, "", `gwr-agent takes no argument, got "x"`},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(stopped, tt.args, tt.env, &stdout, &stderr); code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			if !strings.Contains(stdout.String(), tt.stdout) || tt.stdout == "" && stdout.Len() > 0 {
				t.Errorf("standard output %q, want %q", &stdout, tt.stdout)
			}
			if !strings.Contains(stderr.String(), tt.stderr) || tt.stderr == "" && stderr.Len() > 0 {
				t.Errorf("standard error %q, want %q", &stderr, tt.stderr)
			}
		})
	}
}

// TestProbe asks a stand-in for the agent, at the address of its configuration
// (spec 016, criterion 14).
func TestProbe(t *testing.T) {
	var ready atomic.Bool
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ready" || !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer agent.Close()
	config := `{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"}, "bundle": {"layout": "/bundle"},
		"registry": {"allowedSources": ["r.io"]}, "secretStore": {"type": "env"}, "listen": "` + strings.TrimPrefix(agent.URL, "http://") + `"}`
	check := func(config string, code int, want string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		got := run(t.Context(), []string{"--probe"}, func(name string) string { return map[string]string{"GWR_AGENT_CONFIG": config}[name] }, &stdout, &stderr)
		if got != code || stdout.Len() > 0 || stderr.String() != want {
			t.Errorf("exit code %d, want %d; standard output %q; standard error %q, want %q", got, code, &stdout, &stderr, want)
		}
	}
	check(config, 1, "gwr-agent: /ready answers 503 Service Unavailable\n")
	ready.Store(true)
	check(config, 0, "")
	check("", 1, "gwr-agent: GWR_AGENT_CONFIG: it is missing\n")
}

// TestProbeOfServices compares the probe of the agent with that of a service on the
// SDK, which holds a copy of internal/probe (spec 019, The SDK).
func TestProbeOfServices(t *testing.T) {
	ours, err := os.ReadFile("../../internal/probe/probe.go")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := os.ReadFile("../../sdk/internal/probe/probe.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ours, theirs) {
		t.Error("internal/probe/probe.go and sdk/internal/probe/probe.go differ")
	}

	answers := func(path string, code int) string {
		mux := http.NewServeMux()
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		s := httptest.NewServer(mux)
		t.Cleanup(s.Close)
		return strings.TrimPrefix(s.URL, "http://")
	}
	closed := httptest.NewServer(nil)
	closed.Close()
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"service", "--probe"}
	for name, tt := range map[string]struct {
		listen string
		want   int
	}{
		"ready":           {answers("/ready", 200), 0},
		"not ready":       {answers("/ready", 503), 1},
		"another success": {answers("/ready", 204), 1},
		"another program": {answers("/other", 200), 1},
		"nobody listens":  {strings.TrimPrefix(closed.URL, "http://"), 1},
		"no port":         {"127.0.0.1", 1},
	} {
		t.Run(name, func(t *testing.T) {
			config := `{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"}, "bundle": {"layout": "/bundle"},
				"registry": {"allowedSources": ["r.io"]}, "secretStore": {"type": "env"}, "listen": "` + tt.listen + `"}`
			agent := run(t.Context(), []string{"--probe"}, func(string) string { return config }, io.Discard, io.Discard)
			t.Setenv("GWR_PROC_LISTEN", tt.listen)
			if service := extproc.Main("1.0.0", nil, nil); agent != tt.want || service != tt.want {
				t.Errorf("the agent ends with %d and the service with %d, want %d", agent, service, tt.want)
			}
		})
	}
}
