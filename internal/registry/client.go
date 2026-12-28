package registry

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"oras.land/oras-go/v2/registry/remote/auth"
)

// Testing replaces what a test must not use: the network, the certificates of
// the system and the clock. gwr sets none of it.
var Testing struct {
	Dial    func(ctx context.Context, network, address string) (net.Conn, error)
	Proxy   func(*http.Request) (*url.URL, error)
	RootCAs *x509.CertPool
	Sleep   func(context.Context, time.Duration) error
}

// The limits of a single request (spec 005, Registry access).
const (
	connectLimit = 30 * time.Second // for the connection, and again for TLS
	answerLimit  = time.Minute      // without a byte in either direction
)

// client returns the client for a repository of the registry at a host. plain
// says that it is contacted without TLS. roots are the CA certificates that
// count, nil for those of the system.
func client(host, repository string, plain bool, cred *Credentials, roots *x509.CertPool) *auth.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSHandshakeTimeout = connectLimit
	// Without it, every attempt would use the same dead connection again. The
	// two together are shorter than answerLimit, so that the next attempt finds
	// the connection closed.
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: answerLimit / 2, PingTimeout: answerLimit / 4}
	// Otherwise net/http unpacks a layer that a storage calls compressed.
	t.DisableCompression = true
	t.OnProxyConnectResponse = func(ctx context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		if resp.StatusCode != http.StatusOK {
			w := wayOf(ctx)
			w.asked.Store(int64(RetryAfter(resp.Header.Get("Retry-After"))))
			w.status.Store(int32(resp.StatusCode))
			return answered("the proxy", resp.StatusCode, "")
		}
		return nil
	}
	if roots != nil {
		t.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	if Testing.Dial != nil {
		t.Proxy, t.DialContext = Testing.Proxy, Testing.Dial
	}
	if proxy := t.Proxy; proxy != nil {
		t.Proxy = func(r *http.Request) (*url.URL, error) {
			u, err := proxy(r)
			if u != nil {
				wayOf(r.Context()).through(u)
			}
			return u, err
		}
	}
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err == nil {
			wayOf(ctx).dialed(c)
		}
		return c, err
	}
	base := &url.URL{Scheme: "https", Host: host, Path: "/v2/" + repository + "/"}
	if plain {
		base.Scheme = "http"
	}
	return &auth.Client{
		Client:   &http.Client{Transport: &transport{t, base, cred}, CheckRedirect: redirect},
		Header:   http.Header{"User-Agent": {"gwr"}},
		ClientID: "gwr",
		// It finds the token also if the registry calls its scope otherwise.
		Cache: auth.NewSingleContextCache(),
		Credential: func(_ context.Context, asked string) (auth.Credential, error) {
			if asked != host { // oras-go asks for no other one
				return auth.EmptyCredential, nil
			}
			return cred.value, nil
		},
		// With nil, oras-go looks up the address of the token service itself.
		// TLS already decides who gets the credentials.
		BlockedRealmPrefixes: []netip.Prefix{},
	}
}

// checkProxy refuses an address of a proxy that net/http cannot read, because
// it would connect directly instead.
func checkProxy() error {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		v := os.Getenv(name)
		if v == "" {
			continue
		}
		for _, address := range []string{v, "http://" + v} {
			if u, err := url.Parse(address); err == nil && u.Host != "" {
				return nil
			}
		}
		return refused(name + " is not the address of a proxy")
	}
	return nil
}

// loopback reports whether a host, with or without a port, is this machine.
func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && ip.Is4() && ip.IsLoopback()
}

// note is what a step wants to know about its requests besides their answers.
type note struct {
	// asked is how long to wait, says the last answer.
	asked time.Duration
	// status is that of the last answer, 0 without one.
	status int
	// moved says that the last request to set a tag may have been sent, and
	// that no answer says it failed.
	moved bool
}

// noteKey is the key of the note in the context of a step.
type noteKey struct{}

// way is what the goroutines of net/http tell about the connection of a
// request. Some of them outlive the request.
type way struct {
	// proxy is how often TLS has to start on a new connection until the host is
	// reached through a proxy, 0 once it is or if there is no proxy.
	proxy atomic.Int32
	// conn says that there was a connection to the host. It can be another one
	// than the new one, which then serves a later request.
	conn atomic.Bool
	// there says the same of the last attempt of net/http.
	there atomic.Bool
	// asked is how long to wait, says the proxy, in nanoseconds.
	asked atomic.Int64
	// status is that of a proxy that opens no connection, 0 otherwise.
	status atomic.Int32
	// tunnel is the connection to the proxy.
	tunnel net.Conn
}

type wayKey struct{}

func wayOf(ctx context.Context) *way { return ctx.Value(wayKey{}).(*way) }

func (w *way) through(proxy *url.URL) {
	w.there.Store(false)
	w.proxy.Store(1)
	if proxy.Scheme == "https" {
		w.proxy.Store(2)
	}
}

// dialed limits what a proxy may take to open a connection: net/http does so
// for some kinds only, and goes on without the request.
func (w *way) dialed(c net.Conn) {
	if w.proxy.Load() > 0 {
		w.tunnel = c
		c.SetDeadline(time.Now().Add(answerLimit))
	}
}

// startsTLS notes that TLS starts, with the proxy or with the host.
func (w *way) startsTLS() {
	if w.proxy.Load() > 0 && w.proxy.Add(-1) == 0 {
		w.tunnel.SetDeadline(time.Time{})
	}
}

// transport holds the rules for every single request, also for those that
// oras-go sends to a token service and those that follow a redirect. What goes
// wrong is known best here, so the transport already returns the errors that
// gwr reports.
type transport struct {
	next http.RoundTripper
	base *url.URL // of the repository
	cred *Credentials
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	from := t.from(r)
	if err := t.allowed(r.URL, "the registry"); err != nil {
		return nil, err
	}
	n := r.Context().Value(noteKey{}).(*note)
	sets := r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/manifests/")

	// The request ends if nothing moves for a while, and only the request: the
	// step can be repeated.
	w := new(way)
	ctx, cancel := context.WithCancelCause(context.WithValue(r.Context(), wayKey{}, w))
	idle := time.AfterFunc(2*connectLimit+answerLimit, func() { cancel(errIdle) })
	moves := func() { idle.Reset(answerLimit) }
	end := func() { idle.Stop(); cancel(nil) }
	sent := r.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeStart: w.startsTLS,
		GotConn: func(httptrace.GotConnInfo) {
			moves()
			w.there.Store(true)
			w.conn.Store(true)
		},
	}))
	if r.Body != nil && r.Body != http.NoBody {
		// Without GetBody, only the step repeats what it sends.
		sent.Body, sent.GetBody = &body{r.Body, moves, nil, nil}, nil
	}
	resp, err := t.next.RoundTrip(sent)
	if err != nil {
		if w.proxy.Load() > 0 && !w.there.Load() {
			from.name = "the proxy"
		}
		n.asked, n.status = time.Duration(w.asked.Load()), int(w.status.Load())
		n.moved = sets && w.conn.Load()
		err = lost(ctx, from.name, err)
		end()
		return nil, err
	}
	resp.Body = &body{resp.Body, moves, end, func(err error) error { return lost(ctx, from.name, err) }}
	n.asked = RetryAfter(resp.Header.Get("Retry-After"))
	s := resp.StatusCode
	n.status = s
	n.moved = sets && !(s >= 300 && s < 500 || s == http.StatusNotImplemented)
	if err := t.check(resp, from); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// role is what a host does for the client.
type role int

const (
	theRegistry role = iota
	aTokenService
	aStorage // to which the registry redirects a download
)

// source is where an answer comes from.
type source struct {
	name     string // as the texts name it
	role     role
	requests int // until this answer, with those that were redirected
}

func (t *transport) from(r *http.Request) source {
	first, requests := r, 1
	for first.Response != nil {
		first = first.Response.Request
		requests++
	}
	// The registry says where an upload goes, also below another path.
	asked := sameHost(first.URL, t.base) && (first.Method == http.MethodPut || strings.HasPrefix(first.URL.Path, t.base.Path))
	switch {
	case !asked:
		return source{"the token service " + printable(r.URL.Host), aTokenService, requests}
	case !sameHost(r.URL, t.base):
		return source{"the storage " + printable(r.URL.Host), aStorage, requests}
	}
	return source{"the registry", theRegistry, requests}
}

// allowed returns why no request may go to an address that who named.
func (t *transport) allowed(u *url.URL, who string) error {
	number, err := strconv.ParseUint(cmp.Or(u.Port(), "443"), 10, 16)
	switch {
	case u.Host == "" || err != nil || number == 0:
		return invalid(who)
	case u.Scheme == "https" && !loopback(u.Host):
		return checkProxy()
	case u.Scheme != "https" && !(t.base.Scheme == "http" && u.Scheme == "http" && loopback(u.Host)):
		return refused(who + " sends the request to an address without TLS")
	}
	return nil
}

// check looks at an answer before oras-go and net/http do, whose errors do not
// tell the hosts apart.
func (t *transport) check(resp *http.Response, from source) error {
	r := resp.Request
	switch s := resp.StatusCode; {
	case slices.Contains([]int{301, 302, 303, 307, 308}, s) && resp.Header.Get("Location") != "":
		to, err := resp.Location()
		if err != nil {
			return invalid(from.name)
		}
		if err := t.allowed(to, from.name); err != nil {
			return err
		}
		switch {
		case r.Method != http.MethodGet && r.Method != http.MethodHead && from.role == aTokenService:
			return refused(from.name + " sends the login to another address")
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			return errUpload
		case from.requests == 10:
			return refused(from.name + " redirects the request again and again")
		}
	case from.role != theRegistry && s != http.StatusOK:
		f := answered(from.name, s, codeOf(resp))
		if from.role == aTokenService {
			f.login(s, t.cred)
		}
		return f
	case from.role == aTokenService:
		return token(resp, from.name)
	case s == http.StatusUnauthorized:
		return t.challenge(resp)
	case s == http.StatusAccepted && r.Method == http.MethodPost:
		// The session of an upload.
		to, err := resp.Location()
		if err != nil || !sameHost(to, t.base) {
			return errUpload
		}
		// oras-go compares the letters.
		to.Host = t.base.Host
		resp.Header.Set("Location", to.String())
		// oras-go would send the login of this request with the upload, and ask
		// for no other one if it has run out.
		resp.Request = r.Clone(r.Context())
		resp.Request.Header.Del("Authorization")
	}
	return nil
}

// maxToken is the longest answer with a token that oras-go reads.
const maxToken = 128 << 10

// token looks into the answer of a token service, because the errors of oras-go
// do not say that it is one.
func token(resp *http.Response, who string) error {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxToken))
	if err != nil {
		return err
	}
	var answer struct {
		Token  string `json:"token"`
		Access string `json:"access_token"`
	}
	if json.NewDecoder(bytes.NewReader(data)).Decode(&answer) != nil {
		return invalid(who)
	}
	if answer.Access == "" && resp.Request.Method == http.MethodGet {
		answer.Access = answer.Token
	}
	if !sendable(answer.Access) {
		return invalid(who)
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{bytes.NewReader(data), resp.Body}
	return nil
}

// sendable reports whether a header can hold a token.
func sendable(token string) bool {
	return token != "" && !strings.ContainsFunc(token, unicode.IsControl)
}

// challenge leaves the first login that can work, because oras-go looks at the
// first one only, or returns why there is none.
func (t *transport) challenge(resp *http.Response) error {
	const name = "Www-Authenticate"
	password := false
	for _, c := range challenges(resp.Header[name]) {
		scheme, _, _ := strings.Cut(c, " ")
		basic := strings.EqualFold(scheme, "Basic")
		if strings.EqualFold(scheme, "Bearer") || basic && t.cred.password() {
			resp.Header[name] = []string{c}
			return nil
		}
		password = password || basic
	}
	switch {
	case password:
		return refused("the registry asks for a password; " + t.cred.noPassword())
	case resp.Request.Header.Get("Authorization") != "":
		return nil
	}
	f := answered("the registry", resp.StatusCode, codeOf(resp))
	f.text += " and names no login that gwr knows"
	return f
}

// scheme matches the beginning of a challenge. In front of = stands the name of
// a parameter.
var scheme = regexp.MustCompile(`^\s*[^\s=,"]+(\s*$|\s*,|\s+[^\s=])`)

// challenges returns the challenges in the headers, of which each can hold
// several.
func challenges(headers []string) (out []string) {
	for _, h := range headers {
		start, quoted := 0, false
		for i := 0; i < len(h); i++ {
			switch {
			case h[i] == '\\' && quoted:
				i++
			case h[i] == '"':
				quoted = !quoted
			case h[i] == ',' && !quoted && scheme.MatchString(h[i+1:]):
				out = append(out, strings.TrimSpace(h[start:i]))
				start = i + 1
			}
		}
		out = append(out, strings.TrimSpace(h[start:]))
	}
	return out
}

func sameHost(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return map[string]string{"http": "80", "https": "443"}[u.Scheme]
}

// redirect follows what check lets through. oras-go takes the credentials out
// of a request that leaves the registry.
func redirect(*http.Request, []*http.Request) error { return nil }

// RetryAfter returns the time that the header Retry-After asks for, 0 or less if
// it asks for none.
func RetryAfter(v string) time.Duration {
	s, err := strconv.ParseUint(v, 10, 31)
	if err == nil {
		return time.Duration(s) * time.Second
	}
	if errors.Is(err, strconv.ErrRange) {
		return math.MaxInt64
	}
	if at, err := http.ParseTime(v); err == nil {
		return time.Until(at)
	}
	return 0
}

// body is the body of a request or of an answer.
type body struct {
	io.ReadCloser
	moves func()            // is called for everything that is read
	end   func()            // when nobody reads any more, nil for a request
	lost  func(error) error // names the error of an answer, nil for a request
}

func (b *body) Read(p []byte) (int, error) {
	b.moves()
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && b.lost != nil {
		err = b.lost(err)
	}
	return n, err
}

func (b *body) Close() error {
	err := b.ReadCloser.Close()
	if b.end != nil {
		b.end()
	}
	return err
}
