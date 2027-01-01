package extproc

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/credentials"

	"github.com/symplegate/symplegate/sdk/policylog"
)

// certificatesEvery is how often the library reads the files again and writes
// whom it has refused, a variable for the tests.
var certificatesEvery = time.Minute

// tlsVariables name the files, in the order of paths.
var tlsVariables = [3]string{"SPG_PROC_TLS_CERT", "SPG_PROC_TLS_KEY", "SPG_PROC_TLS_CLIENT_CA"}

// certificates is how a service outside the pod speaks TLS (spec 019, A
// service of its own on the library). The platform may replace the files
// while the service runs. A new connection gets what the last good files
// say; one that is open stays as it is.
type certificates struct {
	// paths are those of the certificate, the key and the CA certificates
	// of the callers, which may be empty. used is what the files held.
	paths, used [3]string
	config      atomic.Pointer[tls.Config]
	refused     refusals
}

// refusals are the connections whose handshake has failed since the last look.
// Everyone who reaches the address can cause them, so they share a line. Go
// quotes what the caller sent, so the reason is cut.
type refusals struct {
	mu    sync.Mutex
	count int
	last  string
}

func (r *refusals) add(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count, r.last = r.count+1, cut(err.Error(), maxReason)
}

func (r *refusals) take() (count int, last string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count, last, r.count, r.last = r.count, r.last, 0, ""
	return count, last
}

// handshakes are credentials of a server that count the callers it refuses.
type handshakes struct {
	credentials.TransportCredentials
	refused *refusals
}

func (h handshakes) ServerHandshake(conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	out, info, err := h.TransportCredentials.ServerHandshake(conn)
	// A connection that closes or says nothing, such as the check of a load
	// balancer, is no caller, and its error would hold an address. The alerts
	// of TLS are errors of the same type, without an address.
	var network *net.OpError
	if err != nil && !errors.Is(err, io.EOF) && (!errors.As(err, &network) || network.Source == nil) {
		h.refused.add(err)
	}
	return out, info, err
}

// newCertificates reads the files, which must be good at the start.
func newCertificates(o Options) (*certificates, error) {
	c := &certificates{paths: [3]string{o.TLSCert, o.TLSKey, o.TLSClientCA}}
	_, err := c.load()
	return c, err
}

// credentials are those of the gRPC server.
func (c *certificates) credentials() credentials.TransportCredentials {
	return handshakes{credentials.NewTLS(&tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return c.config.Load(), nil }}), &c.refused}
}

// load reads the files and uses them if they have changed. After an error
// it uses what it had.
func (c *certificates) load() (changed bool, err error) {
	var files [3]string
	for i, path := range c.paths {
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			// The variable may hold the key itself in place of its path, so
			// the error must not show what it holds.
			var p *fs.PathError
			if errors.As(err, &p) {
				err = p.Err
			}
			return false, fmt.Errorf("%s: %w", tlsVariables[i], err)
		}
		files[i] = string(b)
	}
	if files == c.used {
		return false, c.ended(c.config.Load())
	}
	if _, err := parse(files[0], true); err != nil {
		return false, fmt.Errorf("%s: %w", c.paths[0], err)
	}
	pair, err := tls.X509KeyPair([]byte(files[0]), []byte(files[1]))
	if err != nil {
		return false, fmt.Errorf("%s with %s: %w", c.paths[0], c.paths[1], err)
	}
	// The service shows no certificate when a connection resumes a session,
	// so the caller would keep the old one.
	config := &tls.Config{Certificates: []tls.Certificate{pair}, SessionTicketsDisabled: true}
	if err := c.ended(config); err != nil {
		return false, err
	}
	if c.paths[2] != "" {
		callers, err := parse(files[2], false)
		if err != nil {
			return false, fmt.Errorf("%s: %w", c.paths[2], err)
		}
		config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, x509.NewCertPool()
		for _, ca := range callers {
			config.ClientCAs.AddCert(ca)
		}
	}
	c.used = files
	c.config.Store(config)
	return true, nil
}

// ended returns an error if the certificate of the service is valid no longer.
func (c *certificates) ended(config *tls.Config) error {
	if end := config.Certificates[0].Leaf.NotAfter; time.Now().After(end) {
		return fmt.Errorf("%s: the certificate ended at %s", c.paths[0], end.UTC().Format(time.RFC3339))
	}
	return nil
}

// parse returns the certificates of a PEM file, which may also hold their key
// with its parameters if key is set. The functions of Go leave out a damaged
// block: callers of that CA would be refused, or the chain would have a gap, and
// nothing would say so.
func parse(file string, key bool) (out []*x509.Certificate, err error) {
	blocks := 0
	for block, rest := pem.Decode([]byte(file)); block != nil; block, rest = pem.Decode(rest) {
		blocks++
		if block.Type != "CERTIFICATE" {
			if key && (strings.HasSuffix(block.Type, "PRIVATE KEY") || strings.HasSuffix(block.Type, " PARAMETERS")) {
				continue
			}
			return nil, fmt.Errorf("holds a %s", block.Type)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, cert)
	}
	if n := max(strings.Count(file, "-----BEGIN "), strings.Count(file, "-----END ")); n != blocks {
		return nil, fmt.Errorf("only %d of %d PEM blocks can be read", blocks, n)
	}
	if len(out) == 0 {
		return nil, errors.New("holds no certificate")
	}
	return out, nil
}

// watch looks at the files until done is closed. It writes a line when it uses
// new ones, one each time it cannot, and one when they are good again. At each
// look it also writes a line if callers have been refused.
func (c *certificates) watch(done <-chan struct{}, every time.Duration, event func(level policylog.Level, event, message string, data any)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for failed := false; ; {
		select {
		case <-done:
			return
		case <-t.C:
		}
		changed, err := c.load()
		switch {
		case err != nil:
			event(policylog.Error, "certificates_failed", err.Error(), nil)
		case changed || failed:
			end := c.config.Load().Certificates[0].Leaf.NotAfter
			event(policylog.Info, "certificates_loaded", "the service uses the certificates of the files", map[string]string{"notAfter": end.UTC().Format(time.RFC3339)})
		}
		failed = err != nil
		if count, last := c.refused.take(); count > 0 {
			event(policylog.Warning, "handshake_failed", last, map[string]int{"count": count})
		}
	}
}
