package main

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/crypto/x509roots/fallback/bundle"

	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

// TestRoots shows that the agent trusts the public root certificates on a system
// that has none (spec 015, Images). Go reads the certificates of the system once,
// so the test starts itself without them. make release-test runs it in the image.
func TestRoots(t *testing.T) {
	if os.Getenv("SPG_NO_CERTIFICATES") == "" {
		c := exec.Command(os.Args[0], "-test.run=^TestRoots$")
		c.Env = append(os.Environ(), "SPG_NO_CERTIFICATES=1", "SSL_CERT_FILE=/nonexistent", "SSL_CERT_DIR=/nonexistent")
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	own, _ := registrytest.NewCertificate(t)
	withBundle, err := registry.Roots(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]}))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for root := range bundle.Roots() {
		if root.Constraint != nil {
			continue // it counts only for certificates that were issued before a date
		}
		cert, err := x509.ParseCertificate(root.Certificate)
		if err != nil {
			t.Fatal(err)
		}
		// Without caBundle there is no pool, and Go takes the certificates of the system.
		for _, pool := range []*x509.CertPool{nil, withBundle} {
			if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: cert.NotBefore.Add(time.Hour), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
				t.Errorf("%s, with caBundle %t: %v", cert.Subject, pool != nil, err)
			}
		}
		checked++
	}
	if checked < 50 {
		t.Errorf("%d certificates checked", checked)
	}
}
