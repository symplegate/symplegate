// Package registrytest is a registry and a network in the process, so that the
// tests of everything that speaks to a registry use the real transport and
// open no socket (spec 005, plan, Testing).
package registrytest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/registry"
)

// Net is a network of hosts, each with a handler.
type Net struct {
	// Trusted is a certificate for each host one label below .test or
	// .example.com, such as registry.example.com. The client trusts it.
	Trusted *tls.Certificate

	mu    sync.Mutex
	hosts map[string]*listener
	waits []time.Duration
	limit time.Duration
}

// NewNet returns a network that the registry client uses until the test ends.
// The client does not wait: Waits tells how long it would have.
func NewNet(t testing.TB) *Net {
	t.Helper()
	cert, pool := NewCertificate(t)
	n := &Net{Trusted: cert, hosts: map[string]*listener{}, limit: 10 * time.Minute}
	old := registry.Testing
	registry.Testing.Dial, registry.Testing.Proxy, registry.Testing.RootCAs, registry.Testing.Sleep = n.dial, nil, pool, n.sleep
	t.Cleanup(func() {
		registry.Testing = old
		n.mu.Lock()
		defer n.mu.Unlock()
		for _, l := range n.hosts {
			l.server.Close()
		}
	})
	return n
}

// NewCertificate returns a certificate for each host one label below .test or
// .example.com, the domain of the examples on the documentation site (spec
// 012), and the pool that trusts it.
func NewCertificate(t testing.TB) (*tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"*.test", "*.example.com"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// Serve answers at an address, <host>:<port>, with TLS if there is a
// certificate.
func (n *Net) Serve(address string, cert *tls.Certificate, h http.Handler) {
	if cert == nil {
		n.ServeTLS(address, nil, h)
		return
	}
	n.ServeTLS(address, &tls.Config{Certificates: []tls.Certificate{*cert}}, h)
}

// ServeTLS answers at an address with a configuration of TLS, nil for none.
func (n *Net) ServeTLS(address string, config *tls.Config, h http.Handler) {
	l := &listener{address: address, conns: make(chan net.Conn), closed: make(chan struct{})}
	l.server = &http.Server{Handler: h, ErrorLog: log.New(io.Discard, "", 0)}
	n.mu.Lock()
	n.hosts[address] = l
	n.mu.Unlock()
	if config == nil {
		go l.server.Serve(l)
		return
	}
	l.server.TLSConfig = config
	go l.server.ServeTLS(l, "", "")
}

// dial connects to a host. One below .invalid does not exist, and an address
// without a handler refuses the connection.
func (n *Net) dial(ctx context.Context, _, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) { return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	if strings.HasSuffix(host, ".invalid") {
		return fail(&net.DNSError{Err: "no such host", Name: host, IsNotFound: true})
	}
	n.mu.Lock()
	l := n.hosts[address]
	n.mu.Unlock()
	if l == nil {
		return fail(syscall.ECONNREFUSED)
	}
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return fail(syscall.ECONNREFUSED)
	case <-ctx.Done():
		return fail(ctx.Err())
	}
}

func (n *Net) sleep(ctx context.Context, d time.Duration) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if d > n.limit {
		return context.DeadlineExceeded
	}
	n.waits = append(n.waits, d)
	return ctx.Err()
}

// Waits returns how long the client waited between its attempts.
func (n *Net) Waits() []time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.waits)
}

// listener hands the connections of dial to a server.
type listener struct {
	address string
	server  *http.Server
	conns   chan net.Conn
	once    sync.Once
	closed  chan struct{}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *listener) Addr() net.Addr { return address(l.address) }

type address string

func (address) Network() string  { return "memory" }
func (a address) String() string { return string(a) }

// Mortal is a connection on which nothing arrives any more when it is dead, and
// that takes what is written as if it did.
type Mortal struct {
	net.Conn
	// Dead is closed when nothing arrives any more.
	Dead chan struct{}
}

func (m *Mortal) Write(p []byte) (int, error) {
	select {
	case <-m.Dead:
		return len(p), nil
	default:
		return m.Conn.Write(p)
	}
}
