package agent

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/envoy/envoytest"
	"github.com/andreaseri/gatewright/internal/agent/status"
)

const minimal = `{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"}, "bundle": {"repository": "127.0.0.1:1/bundles/main"},
	"registry": {"allowedSources": ["127.0.0.1:1/bundles/main"]}, "secretStore": {"type": "env"}, "listen": "127.0.0.1:0", "drainListen": "localhost:0"`

// buffer is a log that a test reads while the agent runs.
type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

// take returns the log and empties it.
func (b *buffer) take() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	defer b.b.Reset()
	return b.b.String()
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestRun(t *testing.T) {
	// t.TempDir is too long for a socket on macOS.
	root, err := os.MkdirTemp("", "gwr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	log, e := &buffer{}, envoytest.New(t)
	e.Socket = filepath.Join(root, "var/run/envoy/admin.sock")
	if err := os.MkdirAll(filepath.Dir(e.Socket), 0o755); err != nil {
		t.Fatal(err)
	}
	e.Start(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() {
		done <- Run(ctx, Options{Config: minimal + `, "trust": {"signers": [{"name": "ci", "keyless": {}}], "verify": {"bundle": {"signers": ["ci"]}, "wasm": {"signers": ["ci"]}}}}`,
			Bootstrap: "node: {id: main}\n", Root: root, Log: log})
	}()
	for !strings.Contains(log.String(), "the agent runs") {
		select {
		case err := <-done:
			t.Fatalf("%v\n%s", err, log)
		case <-time.After(time.Millisecond):
		}
	}
	path := filepath.Join(root, "etc/envoy/generated/bootstrap.yaml")
	if data, err := os.ReadFile(path); err != nil || string(data) != "node: {id: main}\n" {
		t.Errorf("bootstrap %q, %v", data, err)
	}
	for path, want := range map[string]fs.FileMode{path: 0o640, filepath.Dir(path): 0o750} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}
	_, at, _ := strings.Cut(log.String(), `"listen":"`)
	at, _, _ = strings.Cut(at, `"`)
	resp, err := http.Get("http://" + at + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, line := range []string{`gwr_agent_build_info{envoy="1.40.2",formats="1",version="dev"} 1`, `gwr_agent_errors_total{code="AGENT_CONFIG"} 2`} {
		if !strings.Contains(string(body), "\n"+line+"\n") {
			t.Errorf("the metrics lack %s:\n%s", line, body)
		}
	}
	if resp, err := http.Get("http://" + at + "/envoy/metrics"); err != nil || resp.StatusCode != 200 {
		t.Errorf("/envoy/metrics: %v, %v", resp, err)
	} else {
		resp.Body.Close()
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if _, err := http.Get("http://" + at + "/metrics"); err == nil {
		t.Error("the endpoints are still there")
	}
	for _, text := range []string{`"level":"warning","message":"trust.verify.wasm: this version of the agent does not verify the signatures of modules"`, "cannot verify the keyless signers ci", `"version":"dev"`, "the agent stops"} {
		if !strings.Contains(log.String(), text) {
			t.Errorf("the log lacks %q:\n%s", text, log)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("the bootstrap is gone")
	}
}

func TestRunFails(t *testing.T) {
	taken := t.TempDir()
	if err := os.WriteFile(filepath.Join(taken, "etc"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		o    Options
		code status.Code
		text string
	}{
		"no configuration":      {Options{Bootstrap: "a: 1"}, status.Config, "GWR_AGENT_CONFIG: it is missing"},
		"no bootstrap":          {Options{Config: minimal + "}"}, status.Bootstrap, "GWR_ENVOY_BOOTSTRAP: it is missing"},
		"an address of nobody":  {Options{Config: strings.Replace(minimal, "127.0.0.1:0", "192.0.2.1:1", 1) + "}", Bootstrap: "a: 1"}, status.Config, "listen: "},
		"the other address":     {Options{Config: strings.Replace(minimal, "localhost:0", "192.0.2.1:1", 1) + "}", Bootstrap: "a: 1"}, status.Config, "drainListen: "},
		"no directory to write": {Options{Config: minimal + "}", Bootstrap: "a: 1", Root: taken}, status.Bootstrap, "the bootstrap cannot be written: "},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			tt.o.Log = &log
			if tt.o.Root == "" {
				tt.o.Root = t.TempDir()
			}
			p, _ := Run(t.Context(), tt.o).(*status.Problem)
			if p == nil || p.Code != tt.code || !strings.HasPrefix(p.Text, tt.text) || !strings.Contains(log.String(), `"code":"`+string(tt.code)+`"`) {
				t.Errorf("got %v, log %s", p, &log)
			}
		})
	}
}
