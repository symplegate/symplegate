//go:build unix

package source

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

// What cosign signs, the agent accepts, from a registry with and without the
// referrers API, and nobody contacts another host (spec 007, acceptance criteria
// 1 and 9; the tests of gwr have the other types of keys). make cosign runs this
// test.
func TestCosign(t *testing.T) {
	cosign := os.Getenv("COSIGN")
	if cosign == "" {
		t.Skip("needs cosign, see make cosign")
	}
	home := t.TempDir()
	proxy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) { t.Errorf("a request for %s", q.Host) }))
	defer proxy.Close()
	call := func(args ...string) {
		t.Helper()
		cmd := exec.Command(cosign, args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "DOCKER_CONFIG=" + home, "COSIGN_PASSWORD=", "HTTP_PROXY=" + proxy.URL, "HTTPS_PROXY=" + proxy.URL}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cosign %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	call("signing-config", "create", "--out", "signing-config.json")
	call("generate-key-pair")
	public, err := os.ReadFile(filepath.Join(home, "cosign.pub"))
	if err != nil {
		t.Fatal(err)
	}
	for name, api := range map[string]bool{"with the referrers API": true, "without it": false} {
		p := newPod(t)
		var server *httptest.Server
		registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != server.Listener.Addr().String() {
				t.Errorf("a connection to %s", address)
			}
			return new(net.Dialer).DialContext(ctx, network, address)
		}
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if !api && strings.Contains(q.URL.Path, "/referrers/") {
				registrytest.Fail(w, http.StatusNotFound, "NOT_FOUND")
				return
			}
			p.registry.ServeHTTP(w, q)
		}))
		defer server.Close()
		at := strings.TrimPrefix(server.URL, "http://") + "/" + repository
		key, err := json.Marshal(string(public))
		if err != nil {
			t.Fatal(err)
		}
		p.config["bundle"] = map[string]any{"repository": at}
		p.config["registry"] = map[string]any{"allowedSources": []any{at}}
		p.config["trust"] = json.RawMessage(`{"signers":[{"name":"pipeline","publicKey":` + string(key) + `}],"verify":{"bundle":{"signers":["pipeline"]}}}`)
		digest := p.push(nil)
		p.start(false)
		if _, r := p.load(); r == nil || r.Code != status.Signature {
			t.Errorf("%s: without a signature: %s", name, text(r))
		}
		call("sign", "--yes", "--key", "cosign.key", "--signing-config", "signing-config.json", at+"@"+digest)
		if b, r := p.load(); r != nil || b.Signature == "" {
			t.Errorf("%s: %s", name, text(r))
		}
	}
}
