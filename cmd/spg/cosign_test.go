package main

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

// What cosign signs with each kind of key, spg accepts, from a registry with
// and without the referrers API; and nobody contacts another host (spec 007,
// acceptance criteria 1 and 9). make cosign runs this test.
func TestCosign(t *testing.T) {
	cosign := os.Getenv("COSIGN")
	if cosign == "" {
		t.Skip("needs cosign, see make cosign")
	}
	p := newPusher(t)
	registry.Testing.Dial = nil // the real network, to the servers below

	home := t.TempDir()
	proxy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) { t.Errorf("a request for %s", q.Host) }))
	defer proxy.Close()
	call := func(args ...string) {
		t.Helper()
		cmd := exec.Command(cosign, args...)
		cmd.Env = []string{"HOME=" + home, "DOCKER_CONFIG=" + home, "COSIGN_PASSWORD=", "HTTP_PROXY=" + proxy.URL, "HTTPS_PROXY=" + proxy.URL}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cosign %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	call("signing-config", "create", "--out", "signing-config.json")

	key := func(k crypto.Signer, err error) crypto.Signer {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	b := p.bundle(t, "bundle", "core/prod", nil)
	for name, k := range map[string]crypto.Signer{
		"ecdsa-p256": key(ecdsa.GenerateKey(elliptic.P256(), rand.Reader)),
		"ecdsa-p384": key(ecdsa.GenerateKey(elliptic.P384(), rand.Reader)),
		"rsa-2048":   key(rsa.GenerateKey(rand.Reader, 2048)),
	} {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		write(t, name+".pem", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
		call("import-key-pair", "--key", name+".pem", "--output-key-prefix", name)
		public, err := os.ReadFile(name + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		write(t, "prod.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: prod }\nspec:\n  secretStore: { type: file, pathPrefix: /secrets }\n"+
			"  trust:\n    signers:\n      - name: "+name+"\n        publicKey: |\n          "+strings.ReplaceAll(strings.TrimSpace(string(public)), "\n", "\n          ")+"\n"+
			"    verify:\n      bundle: { signers: ["+name+"] }\n")
		for _, api := range []bool{true, false} {
			reg := registrytest.New()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if !api && strings.Contains(q.URL.Path, "/referrers/") {
					registrytest.Fail(w, http.StatusNotFound, "NOT_FOUND")
					return
				}
				reg.ServeHTTP(w, q)
			}))
			to := strings.TrimPrefix(server.URL, "http://") + "/" + pushName
			if exit, got := spgPush(t, "bundle", "--to", to, "--hold"); exit != exitOK {
				t.Fatalf("exit code %d, got %s", exit, got)
			}
			move := []string{"--existing", pushTag, "--to", to, "--platform", "prod.yaml"}
			if exit, got := spgPush(t, move...); exit != exitFindings || !strings.Contains(got, "PUSH_SIGNATURE_INVALID") || reg.Manifest(pushName, "prod") != nil {
				t.Errorf("%s, referrers API %t, unsigned: exit code %d, got %s", name, api, exit, got)
			}
			call("sign", "--yes", "--key", name+".key", "--signing-config", "signing-config.json", to+"@"+b.Digest())
			if exit, got := spgPush(t, move...); exit != exitOK || got != pushed(b, pushTag+", prod") || !bytes.Equal(reg.Manifest(pushName, "prod"), b.Manifest) {
				t.Errorf("%s, referrers API %t: exit code %d, got %s", name, api, exit, got)
			}
			server.Close()
		}
	}
}
