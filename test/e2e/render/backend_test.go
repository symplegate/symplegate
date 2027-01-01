package render_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// backend is a server behind the gateway that remembers what it gets.
type backend struct {
	port     int
	standard string           // the port of its protocol
	answer   http.HandlerFunc // nil: 200 with {}

	mu   sync.Mutex
	seen []call
	// arrived holds the correlation ID of each request whose headers have
	// come, before its body, and conns counts the connections.
	arrived []string
	conns   int
}

// call is a request that reached a backend.
type call struct {
	method, path, host string
	header             http.Header
	body               []byte
	tls                *tls.ConnectionState
}

// serve starts a backend for http.
func serve(t *testing.T, answer http.HandlerFunc) *backend { return listen(t, answer, nil) }

// serveTLS starts a backend for https with a certificate of the public CA for
// a host. more changes the settings, e.g. to ask for client certificates.
func serveTLS(t *testing.T, host string, answer http.HandlerFunc, more func(*tls.Config)) *backend {
	config := &tls.Config{Certificates: []tls.Certificate{authority.issue(t, host)}}
	if more != nil {
		more(config)
	}
	return listen(t, answer, config)
}

func listen(t *testing.T, answer http.HandlerFunc, config *tls.Config) *backend {
	t.Helper()
	needEnvoy(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &backend{port: l.Addr().(*net.TCPAddr).Port, standard: "80", answer: answer}
	if config != nil {
		b.standard = "443"
		l = tls.NewListener(l, config)
	}
	s := &http.Server{Handler: b, ErrorLog: quiet, ConnState: func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			b.mu.Lock()
			b.conns++
			b.mu.Unlock()
		}
	}}
	go func() { _ = s.Serve(l) }()
	t.Cleanup(func() { s.Close() })
	return b
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.arrived = append(b.arrived, r.Header.Get("x-correlation-id"))
	b.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	b.seen = append(b.seen, call{r.Method, r.RequestURI, r.Host, r.Header.Clone(), body, r.TLS})
	b.mu.Unlock()
	if b.answer != nil {
		b.answer(w, r)
		return
	}
	w.Header().Set("content-type", "application/json")
	_, _ = w.Write([]byte("{}"))
}

// got returns what reached the backend with a correlation ID.
func (b *backend) got(id string) []call {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []call
	for _, c := range b.seen {
		if c.header.Get("x-correlation-id") == id {
			out = append(out, c)
		}
	}
	return out
}

// untouched fails a test if the headers of a request with one of the
// correlation IDs have reached the backend, even without its body.
func (b *backend) untouched(t *testing.T, ids ...string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range ids {
		if slices.Contains(b.arrived, id) {
			t.Errorf("the request %s reached the backend", id)
		}
	}
}

// connections returns how many connections the backend has accepted.
func (b *backend) connections() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conns
}

// ca is an authority of the tests. authority stands for the public ones.
type ca struct {
	once sync.Once
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

var authority = &ca{}

func (c *ca) make(t *testing.T) {
	t.Helper()
	c.once.Do(func() {
		key, der := certificate(t, "test ca", c)
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		c.cert, c.key, c.pem = cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	})
}

// file returns the path of a file with the certificate of the authority.
func (c *ca) file(t *testing.T) string {
	t.Helper()
	c.make(t)
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, c.pem, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// issue returns a certificate for a host, an IP address or a client.
func (c *ca) issue(t *testing.T, name string) tls.Certificate {
	t.Helper()
	c.make(t)
	key, der := certificate(t, name, c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// certificate signs a certificate, its own if the authority has none yet.
func certificate(t *testing.T, name string, by *ca) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	parent, signer := by.cert, by.key
	if parent == nil {
		c.IsCA, c.BasicConstraintsValid, c.KeyUsage, c.ExtKeyUsage = true, true, x509.KeyUsageCertSign, nil
		parent, signer = c, key
	} else if ip := net.ParseIP(name); ip != nil {
		c.IPAddresses = []net.IP{ip}
	} else {
		c.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return key, der
}

// texts returns a certificate and its key as PEM, as the secret store holds
// them.
func texts(t *testing.T, c tls.Certificate) (cert, key string) {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}
