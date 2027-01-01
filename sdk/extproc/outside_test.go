package extproc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"golang.org/x/net/http2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/andreaseri/gatewright/sdk/policylog"
)

// authority signs the certificates of a test.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newAuthority(t *testing.T) *authority {
	t.Helper()
	a := &authority{}
	_, a.key, a.cert = a.sign(t, time.Hour)
	return a
}

// sign returns a certificate for the service and for a caller, and its key.
// The first one is that of the authority itself.
func (a *authority) sign(t *testing.T, valid time.Duration) (tls.Certificate, *ecdsa.PrivateKey, *x509.Certificate) {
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
		SerialNumber: serial, Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(valid),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	parent, signer := a.cert, a.key
	if parent == nil {
		c.IsCA, c.BasicConstraintsValid, c.KeyUsage, c.ExtKeyUsage = true, true, x509.KeyUsageCertSign, nil
		parent, signer = c, key
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, key, parsed
}

func (a *authority) pem() string { return toPEM("CERTIFICATE", a.cert.Raw) }

func (a *authority) pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.cert)
	return p
}

func toPEM(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

// tlsFiles are the files of a service outside the pod in a directory.
type tlsFiles struct{ cert, key, ca string }

func filesIn(dir string) tlsFiles {
	return tlsFiles{filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), filepath.Join(dir, "ca.crt")}
}

// issue writes a new certificate of an authority and its key, and returns it.
func (f tlsFiles) issue(t *testing.T, a *authority, valid time.Duration) *x509.Certificate {
	t.Helper()
	_, key, cert := a.sign(t, valid)
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.cert, toPEM("CERTIFICATE", cert.Raw))
	put(t, f.key, toPEM("EC PRIVATE KEY", der))
	return cert
}

// put replaces a file in one step, as Kubernetes does.
func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path+".new", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

// anyPort lets the system choose the port of a service; startWith reads it.
const anyPort = "127.0.0.1:0"

// connect returns a client with a connection of its own, over TLS if it has a
// configuration.
func connect(t *testing.T, address string, c *tls.Config) procv3.ExternalProcessorClient {
	t.Helper()
	creds := insecure.NewCredentials()
	if c != nil {
		creds = credentials.NewTLS(c)
	}
	conn, err := grpc.NewClient("passthrough:"+address, grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return procv3.NewExternalProcessorClient(conn)
}

// ask sends a request without a body, which passes if the error is nil.
func ask(client procv3.ExternalProcessorClient) error { return askWith(client, document(nil)) }

func askWith(client procv3.ExternalProcessorClient, document string) error {
	ctx, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(context.Background(), configKey, document), 10*time.Second)
	defer cancel()
	stream, err := client.Process(ctx)
	if err != nil {
		return err
	}
	_ = stream.Send(requestHeaders(true)) // Recv says why it fails
	answer, err := stream.Recv()
	if err == nil && answer.GetRequestHeaders() == nil {
		err = fmt.Errorf("the answer is %v", answer)
	}
	return err
}

// TestAddress checks a service outside the pod: who gets in, and that it
// opens no socket (spec 019, criterion 11).
func TestAddress(t *testing.T) {
	ours, theirs := newAuthority(t), newAuthority(t)
	files := filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	put(t, files.ca, ours.pem())
	caller, _, _ := ours.sign(t, time.Hour)
	stranger, _, _ := theirs.sign(t, time.Hour)
	expired, _, _ := ours.sign(t, -time.Minute)
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// As openssl ecparam writes it: the curve, then the key.
	both := filepath.Join(t.TempDir(), "both.pem")
	put(t, both, read(files.cert)+toPEM("EC PARAMETERS", []byte{6, 8, 42, 134, 72, 206, 61, 3, 1, 7})+read(files.key))
	plain := Options{}
	encrypted := Options{TLSCert: files.cert, TLSKey: files.key}
	known := Options{TLSCert: files.cert, TLSKey: files.key, TLSClientCA: files.ca}
	with := func(c ...tls.Certificate) *tls.Config {
		// A client sends only a certificate of an authority that the
		// service names, unless it is forced to.
		return &tls.Config{RootCAs: ours.pool(), GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &append(c, tls.Certificate{})[0], nil
		}}
	}
	for _, c := range []struct {
		name    string
		options Options
		client  *tls.Config
		ok      bool
	}{
		{"plain", plain, nil, true},
		{"TLS to a service without it", plain, with(), false},
		{"TLS", encrypted, with(), true},
		{"TLS with the key in the file of the certificate", Options{TLSCert: both, TLSKey: both}, with(), true},
		{"no TLS to a service with it", encrypted, nil, false},
		{"a caller with a certificate", known, with(caller), true},
		{"a caller without one", known, with(), false},
		{"a caller with one of another authority", known, with(stranger), false},
		{"a caller whose certificate has expired", known, with(expired), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, p := socketDir(t), &policy{}
			c.options.Address, c.options.Socket = anyPort, filepath.Join(dir, "gwr-test-1-0-0.sock")
			s := startWith(t, dir, c.options, p)
			want := map[string]any{"version": "1.0.0", "address": s.address, "tls": c.options.TLSCert != "", "clientCertificates": c.options.TLSClientCA != ""}
			if got := eventsOf(decoded(t, s.out), "started"); len(got) != 1 || !reflect.DeepEqual(got[0]["data"], want) {
				t.Errorf("the lines of the start: %v", got)
			}
			err := ask(connect(t, s.address, c.client))
			if (err == nil) != c.ok || err != nil && status.Code(err) != codes.Unavailable {
				t.Errorf("the request: %v", err)
			}
			if n := len(p.requests()); (n == 1) != c.ok {
				t.Errorf("the policy saw %d requests", n)
			}
			if _, err := os.Lstat(c.options.Socket); err == nil {
				t.Error("the service opened the socket")
			}
		})
	}
}

// TestAddressRefused checks that a service does not start with settings that
// would leave it without TLS or open to every caller, and never with files
// that it cannot use (spec 019, A service of its own on the library).
func TestAddressRefused(t *testing.T) {
	ours := newAuthority(t)
	dir := t.TempDir()
	files, other, old := filesIn(dir), filesIn(t.TempDir()), filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	other.issue(t, ours, time.Hour)
	old.issue(t, ours, -time.Minute)
	put(t, files.ca, ours.pem())
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		put(t, path, content)
		return path
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Each of these holds a block that the functions of Go leave out, or that
	// they take as it is.
	good, garbage := ours.pem(), toPEM("CERTIFICATE", []byte("x"))
	cutOff, typo, joined := good+good[:len(good)/2], good+strings.Replace(good, "MII", "M!I", 1), strings.TrimSpace(good)+good+good
	address := "GWR_PROC_ADDRESS"
	cert, key, ca := "GWR_PROC_TLS_CERT", "GWR_PROC_TLS_KEY", "GWR_PROC_TLS_CLIENT_CA"
	for _, c := range []struct {
		name   string
		set    map[string]string
		loader Loader
		want   string
	}{
		{"an empty address", map[string]string{address: ""}, nil, address + " is empty"},
		{"an empty certificate", map[string]string{address: ":0", cert: "", key: ""}, nil, cert + " is empty"},
		{"an empty key", map[string]string{address: ":0", cert: files.cert, key: ""}, nil, key + " is empty"},
		{"an empty client CA", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: ""}, nil, ca + " is empty"},
		{"no key", map[string]string{address: ":0", cert: files.cert}, nil, "need each other"},
		{"no certificate", map[string]string{address: ":0", key: files.key}, nil, "need each other"},
		{"a client CA without TLS", map[string]string{address: ":0", ca: files.ca}, nil, ca + " needs"},
		{"a client CA without a key", map[string]string{address: ":0", cert: files.cert, ca: files.ca}, nil, "need each other"},
		{"TLS for the socket", map[string]string{cert: files.cert, key: files.key}, nil, "need " + address},
		{"a client CA for the socket", map[string]string{ca: files.ca}, nil, "need " + address},
		{"a policy that reads documents", map[string]string{address: ":0"}, &loader{}, "reads documents"},
		{"no address", map[string]string{address: "no address"}, nil, "cannot listen on no address"},
		{"no such certificate", map[string]string{address: ":0", cert: filepath.Join(dir, "none"), key: files.key}, nil, cert + ": no such file"},
		{"a key in place of its path", map[string]string{address: ":0", cert: files.cert, key: read(files.key)}, nil, key + ": "},
		{"a certificate that has ended", map[string]string{address: ":0", cert: old.cert, key: old.key}, nil, old.cert + ": the certificate ended at "},
		{"a chain that is cut off", map[string]string{address: ":0", cert: file("chain", read(files.cert)+cutOff), key: files.key}, nil, "chain: only 2 of 3 PEM blocks"},
		{"a chain with a damaged certificate", map[string]string{address: ":0", cert: file("gap", read(files.cert)+garbage), key: files.key}, nil, "gap: x509"},
		{"the key of another certificate", map[string]string{address: ":0", cert: files.cert, key: other.key}, nil, "does not match"},
		{"a client CA that is a key", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: files.key}, nil, files.key + ": holds a EC PRIVATE KEY"},
		{"a client CA without a certificate", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("empty", "\n")}, nil, "holds no certificate"},
		{"a client CA with a damaged certificate", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("damaged", good+garbage)}, nil, "damaged: x509"},
		{"a client CA that is cut off", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("cut", cutOff)}, nil, "cut: only 1 of 2 PEM blocks"},
		{"a client CA with a typing error", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("typo", typo)}, nil, "typo: only 1 of 2 PEM blocks"},
		{"a client CA without its first line", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("headless", good[strings.Index(good, "\n")+1:]+good)}, nil, "headless: only 1 of 2 PEM blocks"},
		{"client CAs joined without a new line", map[string]string{address: ":0", cert: files.cert, key: files.key, ca: file("joined", joined)}, nil, "of 3 PEM blocks"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GWR_PROC_SERVICE", "gwr-test-1-0-0")
			t.Setenv("GWR_PROC_MEMORY_LIMIT", "268435456")
			t.Setenv("GWR_PROC_LISTEN", "127.0.0.1:0")
			for name, value := range c.set {
				t.Setenv(name, value)
			}
			o, err := mainOptions("1.0.0", c.loader)
			if err == nil {
				// A service that starts all the same ends at once.
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				o.Log = io.Discard
				o.Socket = filepath.Join(socketDir(t), "gwr-test-1-0-0.sock")
				err = Run(ctx, o, nil)
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v, want %q", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), "BEGIN") {
				t.Errorf("the error holds a file: %v", err)
			}
		})
	}
}

// lookOften lets a service read its files every 20 ms.
func lookOften(t *testing.T) {
	t.Helper()
	if certificatesEvery != time.Minute {
		t.Errorf("the library reads the files every %v", certificatesEvery)
	}
	old := certificatesEvery
	certificatesEvery = 20 * time.Millisecond
	t.Cleanup(func() { certificatesEvery = old })
}

// TestCertificateEnds checks that a service says so when its certificate ends
// and nobody has replaced it.
func TestCertificateEnds(t *testing.T) {
	ours := newAuthority(t)
	files := filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	c, err := newCertificates(Options{TLSCert: files.cert, TLSKey: files.key})
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := c.load(); changed || err != nil {
		t.Errorf("a second look: %v, %v", changed, err)
	}
	c.config.Load().Certificates[0].Leaf.NotAfter = time.Now().Add(-time.Minute)
	if _, err := c.load(); err == nil || !strings.Contains(err.Error(), files.cert+": the certificate ended at ") {
		t.Errorf("after its end: %v", err)
	}
	files.issue(t, ours, time.Hour)
	if changed, err := c.load(); !changed || err != nil {
		t.Errorf("a new certificate: %v, %v", changed, err)
	}
}

// TestNewCertificate checks that a service without a client CA uses new files
// as well.
func TestNewCertificate(t *testing.T) {
	lookOften(t)
	ours, next := newAuthority(t), newAuthority(t)
	files := filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	s := startWith(t, socketDir(t), Options{Address: anyPort, TLSCert: files.cert, TLSKey: files.key}, &policy{})
	files.issue(t, next, time.Hour)
	eventually(t, "the new certificate", func() bool { return len(eventsOf(decoded(t, s.out), "certificates_loaded")) == 1 })
	if err := ask(connect(t, s.address, &tls.Config{RootCAs: next.pool()})); err != nil {
		t.Error(err)
	}
}

// TestNewCertificates checks that a service outside the pod uses files that
// the platform replaces, and keeps what it has if it cannot use them.
func TestNewCertificates(t *testing.T) {
	lookOften(t)
	ours, next := newAuthority(t), newAuthority(t)
	files := filesIn(t.TempDir())
	first := files.issue(t, ours, time.Hour)
	put(t, files.ca, ours.pem())
	o := Options{Address: anyPort, TLSCert: files.cert, TLSKey: files.key, TLSClientCA: files.ca}
	s := startWith(t, socketDir(t), o, &policy{})

	caller, _, _ := ours.sign(t, time.Hour)
	later, _, _ := next.sign(t, time.Hour)
	roots := ours.pool()
	// With the cache a caller could resume a session, in which the service
	// shows no certificate.
	sessions := tls.NewLRUClientSessionCache(0)
	client := func(c tls.Certificate) procv3.ExternalProcessorClient {
		return connect(t, s.address, &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{c}, ClientSessionCache: sessions})
	}
	// expect opens a connection, on which the service shows a certificate.
	expect := func(what string, c tls.Certificate, want *x509.Certificate) procv3.ExternalProcessorClient {
		t.Helper()
		var shown atomic.Pointer[x509.Certificate]
		client := connect(t, s.address, &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{c}, ClientSessionCache: sessions, VerifyConnection: func(c tls.ConnectionState) error {
			shown.Store(c.PeerCertificates[0])
			return nil
		}})
		if err := ask(client); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if !shown.Load().Equal(want) {
			t.Fatalf("%s: the service shows another certificate", what)
		}
		return client
	}
	// loaded waits for one more line on files that the service uses.
	lines := 0
	loaded := func(what string) map[string]any {
		t.Helper()
		lines++
		eventually(t, what, func() bool { return len(eventsOf(decoded(t, s.out), "certificates_loaded")) == lines })
		return eventsOf(decoded(t, s.out), "certificates_loaded")[lines-1]
	}
	stays := expect("the first certificate", caller, first)
	time.Sleep(5 * certificatesEvery)
	if n := len(eventsOf(decoded(t, s.out), "certificates_loaded")) + len(eventsOf(decoded(t, s.out), "certificates_failed")); n != 0 {
		t.Errorf("%d lines without new files", n)
	}

	// failed waits for two lines on a file that the service cannot use.
	failed := func(what, message string) {
		t.Helper()
		var found []map[string]any
		eventually(t, what, func() bool {
			found = nil
			for _, l := range eventsOf(decoded(t, s.out), "certificates_failed") {
				if strings.Contains(l["message"].(string), message) {
					found = append(found, l)
				}
			}
			return len(found) > 1
		})
		if found[0]["level"] != "error" || found[0]["runtime"] != "gwr-test-1-0-0" {
			t.Errorf("the line is %v", found[0])
		}
		expect("after "+what, caller, first)
		if err := ask(client(later)); status.Code(err) != codes.Unavailable {
			t.Errorf("a stranger after %s: %v", what, err)
		}
	}
	for _, path := range []string{files.cert, files.ca} {
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		put(t, path, "no certificate")
		failed("a damaged file", path+": holds no certificate")
		put(t, path, string(good))
		loaded("a line once the file is good again")
	}
	files.issue(t, ours, -time.Minute)
	failed("a certificate that has ended", files.cert+": the certificate ended at ")

	second := files.issue(t, ours, 2*time.Hour)
	line := loaded("the new certificate")
	expect("the second certificate", caller, second)
	if line["level"] != "info" || line["data"].(map[string]any)["notAfter"] != second.NotAfter.UTC().Format(time.RFC3339) {
		t.Errorf("the line is %v", line)
	}

	put(t, files.ca, ours.pem()+next.pem())
	loaded("two client CAs")
	expect("a caller of the first CA", caller, second)
	expect("a caller of the second CA", later, second)

	put(t, files.ca, next.pem())
	loaded("the new client CA")
	if err := ask(client(caller)); status.Code(err) != codes.Unavailable {
		t.Errorf("a caller of the old CA: %v", err)
	}
	expect("a caller of the new CA", later, second)
	if err := ask(stays); err != nil {
		t.Errorf("the connection that was open: %v", err)
	}
}

// TestHandshakeFailed checks that the service says why callers do not get in,
// in one line for all of them since the last look.
func TestHandshakeFailed(t *testing.T) {
	lookOften(t)
	ours, theirs := newAuthority(t), newAuthority(t)
	files := filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	put(t, files.ca, ours.pem())
	caller, _, _ := ours.sign(t, time.Hour)
	stranger, _, _ := theirs.sign(t, time.Hour)
	o := Options{Address: anyPort, TLSCert: files.cert, TLSKey: files.key, TLSClientCA: files.ca}
	s := startWith(t, socketDir(t), o, &policy{})
	dial := func() net.Conn {
		conn, err := net.Dial("tcp", s.address)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
	// shake ends once the service has closed the connection.
	shake := func(roots *authority, certs ...tls.Certificate) {
		conn := tls.Client(dial(), &tls.Config{ServerName: "127.0.0.1", RootCAs: roots.pool(), NextProtos: []string{"h2"}, GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &append(certs, tls.Certificate{})[0], nil
		}})
		defer conn.Close()
		if err := conn.Handshake(); err == nil {
			_, _ = conn.Read(make([]byte, 1)) // in TLS 1.3 the refusal comes after the handshake of the client
		}
	}
	// None of these is refused: a caller that gets in, one that closes at
	// once, and one that breaks off without a word.
	if err := ask(connect(t, s.address, &tls.Config{RootCAs: ours.pool(), Certificates: []tls.Certificate{caller}})); err != nil {
		t.Fatal(err)
	}
	dial().Close()
	reset := dial().(*net.TCPConn)
	_ = reset.SetLinger(0)
	reset.Close()
	time.Sleep(5 * certificatesEvery)
	if got := eventsOf(decoded(t, s.out), "handshake_failed"); len(got) != 0 {
		t.Errorf("lines without a caller that is refused: %v", got)
	}

	seen := 0
	for _, c := range []struct {
		name  string
		shake func()
		want  string
	}{
		{"no certificate", func() { shake(ours) }, "tls: client didn't provide a certificate"},
		{"a certificate of another authority", func() { shake(ours, stranger) }, "x509: certificate signed by unknown authority"},
		{"a caller that refuses the service", func() { shake(theirs, caller) }, "remote error: tls: "},
		{"no TLS", func() {
			conn := dial()
			defer conn.Close()
			_, _ = io.WriteString(conn, http2.ClientPreface)
			_, _ = io.Copy(io.Discard, conn)
		}, "first record does not look like a TLS handshake"},
		{"a caller that sends much", func() {
			conn := tls.Client(dial(), &tls.Config{ServerName: "127.0.0.1", RootCAs: ours.pool(), NextProtos: slices.Repeat([]string{strings.Repeat("\x80", 255)}, 240)})
			defer conn.Close()
			_ = conn.Handshake()
		}, "unsupported application protocols"},
	} {
		for range 3 {
			c.shake()
		}
		count := 0
		eventually(t, c.name, func() bool {
			count = 0
			for _, l := range eventsOf(decoded(t, s.out), "handshake_failed")[seen:] {
				if m := l["message"].(string); l["level"] != "warning" || !strings.Contains(m, c.want) || len(m) > maxReason {
					t.Fatalf("%s: the line is %v", c.name, l)
				}
				count += int(l["data"].(map[string]any)["count"].(float64))
			}
			return count >= 3
		})
		if count != 3 {
			t.Errorf("%s: %d instead of 3", c.name, count)
		}
		seen = len(eventsOf(decoded(t, s.out), "handshake_failed"))
	}
}

// TestConnectionAge checks that a connection to an address ends after a while,
// so that new replicas get calls, and that no call is cut. The socket of the
// pod has no such limit.
func TestConnectionAge(t *testing.T) {
	if connectionAge != 5*time.Minute {
		t.Errorf("a connection takes new calls for %v", connectionAge)
	}
	old := connectionAge
	connectionAge = 100 * time.Millisecond
	t.Cleanup(func() { connectionAge = old })
	dir := socketDir(t)
	for name, o := range map[string]Options{"address": {Address: anyPort}, "socket": {Socket: filepath.Join(dir, "gwr-test-1-0-0.sock")}} {
		t.Run(name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var first atomic.Bool
			s := startWith(t, socketDir(t), o, &policy{check: func(context.Context, *Request) (Outcome, error) {
				if first.CompareAndSwap(false, true) {
					close(started)
					<-release
				}
				return Outcome{}, nil
			}})
			var connections atomic.Int64
			network, address := "tcp", s.address
			if o.Address == "" {
				network, address = "unix", o.Socket
			}
			conn, err := grpc.NewClient("passthrough:service", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
				connections.Add(1)
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			client := procv3.NewExternalProcessorClient(conn)
			held := make(chan error, 1)
			go func() {
				held <- askWith(client, document(func(c *policylog.Context) { c.TimeoutMs = 10_000 }))
			}()
			<-started
			// On a slow machine the second connection may come late.
			more := func(since time.Duration) bool {
				return since < 5*connectionAge || o.Address != "" && connections.Load() < 2 && since < 5*time.Second
			}
			for begin := time.Now(); more(time.Since(begin)); time.Sleep(connectionAge / 20) {
				if err := ask(client); err != nil {
					t.Errorf("a call while connections end: %v", err)
				}
			}
			close(release)
			if err := <-held; err != nil {
				t.Errorf("the call that took long: %v", err)
			}
			if n := connections.Load(); (n > 1) != (o.Address != "") {
				t.Errorf("%d connections", n)
			}
		})
	}
}

// TestSilentConnection checks that a connection that never says anything does
// not hold up the stop: gRPC would wait for it before it ends the others.
func TestSilentConnection(t *testing.T) {
	if handshakeTime != 3*time.Second {
		t.Errorf("a connection may take %v to begin", handshakeTime)
	}
	old := handshakeTime
	handshakeTime = time.Second
	t.Cleanup(func() { handshakeTime = old })
	lookOften(t)
	ours := newAuthority(t)
	files := filesIn(t.TempDir())
	files.issue(t, ours, time.Hour)
	for name, c := range map[string]struct {
		options Options
		client  *tls.Config
	}{
		"plain": {Options{}, nil},
		"TLS":   {Options{TLSCert: files.cert, TLSKey: files.key}, &tls.Config{RootCAs: ours.pool()}},
	} {
		t.Run(name, func(t *testing.T) {
			c.options.Address = anyPort
			s := startWith(t, socketDir(t), c.options, &policy{})
			dial := func() net.Conn {
				conn, err := net.Dial("tcp", s.address)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				return conn
			}
			// The service closes it, and it is no caller that was refused.
			_, _ = io.Copy(io.Discard, dial())
			time.Sleep(5 * certificatesEvery)
			if got := eventsOf(decoded(t, s.out), "handshake_failed"); len(got) != 0 {
				t.Errorf("lines on a silent connection: %v", got)
			}

			dial()
			eventually(t, "a caller that gets in", func() bool { return ask(connect(t, s.address, c.client)) == nil })
			s.stop()
			select {
			case <-s.done:
			case <-time.After(stopTime * 8 / 10): // before the service gives up on gRPC
				t.Fatal("the service does not stop")
			}
			if s.err != nil {
				t.Error(s.err)
			}
			if len(eventsOf(decoded(t, s.out), "stopped")) != 1 {
				t.Error("the service wrote no line on its stop")
			}
		})
	}
}

// TestQuestions checks that a gateway may ask without a call whether the
// service is alive, as often as questionEvery says. gRPC would close the
// connection by default.
func TestQuestions(t *testing.T) {
	if questionEvery != 5*time.Second {
		t.Errorf("a gateway may ask every %v", questionEvery)
	}
	old := questionEvery
	questionEvery = 100 * time.Millisecond
	t.Cleanup(func() { questionEvery = old })
	o := Options{Address: anyPort}
	s := startWith(t, socketDir(t), o, &policy{})
	conn, err := net.Dial("tcp", s.address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, http2.ClientPreface); err != nil {
		t.Fatal(err)
	}
	f := http2.NewFramer(conn, conn)
	if err := f.WriteSettings(); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		time.Sleep(questionEvery * 3 / 4) // sooner than promised, as a clock may have it
		if err := f.WritePing(false, [8]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		for answered := false; !answered; {
			frame, err := f.ReadFrame()
			if err != nil {
				t.Fatalf("question %d: %v", i, err)
			}
			switch frame := frame.(type) {
			case *http2.PingFrame:
				answered = frame.IsAck() && frame.Data[0] == byte(i)
			case *http2.GoAwayFrame:
				t.Fatalf("question %d: the service closes the connection: %s", i, frame.DebugData())
			}
		}
	}
}
