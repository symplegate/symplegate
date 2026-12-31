package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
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
