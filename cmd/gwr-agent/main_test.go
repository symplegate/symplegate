package main

import (
	"bytes"
	"context"
	"strings"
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
