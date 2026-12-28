package registry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"oras.land/oras-go/v2/registry/remote/errcode"
)

// fault is an error with a text of gwr. The text quotes neither an address nor
// a text of a server, because both can hold a secret. A server can choose the
// name of a host and an error code, so gwr quotes only those that look like
// one.
type fault struct {
	text string
	// again says that the same step can work later.
	again bool
	// is is an error below that it is as well, for errors.Is.
	is error
}

func (f *fault) Error() string { return f.text }
func (f *fault) Unwrap() error { return f.is }

// BusyError is a step that failed because a host asks to wait, with 429, or with
// 503 and Retry-After.
type BusyError struct {
	Err error
	// Throttled says that the status was 429.
	Throttled bool
	// After is how long to wait, 0 if the answer does not say.
	After time.Duration
}

func (e *BusyError) Error() string { return e.Err.Error() }
func (e *BusyError) Unwrap() error { return e.Err }

// refused is the fault that ends the run at once.
func refused(text string) *fault { return &fault{text: text} }

// The errors about a content.
var (
	ErrNotFound error = refused("the registry does not have it")
	ErrLimit    error = refused("an answer of the registry is too long")
	ErrDigest   error = refused("the registry sent a content with another digest")
)

var (
	errTime     = refused("the time limit is over")
	errCanceled = refused("the run was canceled")
	errInvalid  = invalid("the registry")
	errUpload   = refused("the registry sends the upload to another address")
	// errChanged is an answer that does not fit its own header.
	errChanged = &fault{text: errInvalid.text, again: true}
	// errDamaged is one that has neither the digest of its header nor the one
	// that was asked for.
	errDamaged = &fault{errInvalid.text, true, ErrDigest}
	// errIdle ends a request in which nothing moves.
	errIdle = errors.New("idle")
)

// invalid is the fault for an answer that nobody can use.
func invalid(who string) *fault { return refused(who + " sent an answer that is not valid") }

// answered is the fault for an answer with a status that is no success.
func answered(who string, status int, code string) *fault {
	text := fmt.Sprintf("%s answered %d", who, status)
	if validCode.MatchString(code) {
		text += " " + code
	}
	return &fault{text: text, again: status == http.StatusTooManyRequests || status >= 500 && status != http.StatusNotImplemented}
}

// login adds where the credentials come from, if a status is about them.
func (f *fault) login(status int, cred *Credentials) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		f.text += "; " + cred.hint()
	}
}

var (
	validCode = regexp.MustCompile(`^[A-Z][A-Z_]{0,63}$`)
	validHost = regexp.MustCompile(`^[-A-Za-z0-9._:\[\]]{1,260}$`)
)

func printable(host string) string {
	if !validHost.MatchString(host) {
		return "(a name that is not valid)"
	}
	return host
}

// codeOf returns the first error code in an answer.
func codeOf(resp *http.Response) string {
	var body struct{ Errors []struct{ Code string } }
	if json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&body) != nil || len(body.Errors) == 0 {
		return ""
	}
	return body.Errors[0].Code
}

// lost is the fault for a request without an answer, or without the end of it.
// It names what cannot pass, and takes everything else for a connection that
// ended: those errors differ between HTTP/1 and HTTP/2 and between systems.
func lost(ctx context.Context, who string, err error) *fault {
	var (
		own    *fault
		cert   *tls.CertificateVerificationError
		record tls.RecordHeaderError
		dns    *net.DNSError
		number syscall.Errno
		slow   interface{ Timeout() bool }
	)
	// during returns the error of an operation, nil if it is about another one.
	during := func(op string) error {
		for e := err; e != nil; e = errors.Unwrap(e) {
			if o, ok := e.(*net.OpError); ok && o.Op == op {
				return o.Err
			}
		}
		return nil
	}
	switch {
	case errors.As(err, &own):
		return own
	case context.Cause(ctx) == errIdle:
		return &fault{text: who + " does not answer", again: true}
	case errors.As(err, &cert):
		return refused("the certificate of " + who + " is not trusted" + distrust(cert.Err))
	case errors.As(err, &record):
		return refused(who + " does not speak TLS")
	case during("remote error") != nil: // the text of an alert is one of Go
		return refused(who + " refuses the connection: " + during("remote error").Error())
	case strings.HasPrefix(err.Error(), "tls: "):
		return refused("the TLS connection to " + who + " failed")
	case errors.As(err, &dns) && dns.IsNotFound:
		return refused("no such host: " + printable(dns.Name))
	case errors.As(err, &dns):
		return &fault{text: "the lookup of " + printable(dns.Name) + " failed", again: true}
	case errors.As(err, &number) && (number == syscall.ECONNREFUSED || number == wsaConnectionRefused):
		return refused(who + " refuses the connection")
	case errors.As(err, &number):
		return &fault{text: "the connection to " + who + " failed: " + number.Error(), again: true}
	case errors.As(err, &slow) && slow.Timeout():
		return &fault{text: who + " does not answer", again: true}
	case strings.Contains(err.Error(), "client connection lost"): // a ping of HTTP/2
		return &fault{text: who + " does not answer", again: true}
	case strings.Contains(err.Error(), "malformed"): // or cut within a line
		return &fault{text: invalid(who).text, again: true}
	case garbage.MatchString(err.Error()):
		return invalid(who)
	case during("socks connect") != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF):
		return refused("the proxy does not open a connection")
	}
	return &fault{text: who + " closed the connection", again: true}
}

// Lost says why a request to a host has no answer, without a text of the host
// and without a secret, for other clients than the one of this package.
func Lost(ctx context.Context, who string, err error) string {
	switch ctx.Err() {
	case nil:
		return lost(ctx, who, err).text
	case context.DeadlineExceeded:
		return errTime.text
	}
	return errCanceled.text
}

// ProxyError is a proxy that opens no connection, for other clients than the one
// of this package.
type ProxyError struct {
	Status int
	// After is the time that the proxy asks to wait.
	After time.Duration
}

func (e *ProxyError) Error() string { return "the proxy answered " + strconv.Itoa(e.Status) }

// ProxyAnswer returns a ProxyError for every other answer to CONNECT than 200,
// as http.Transport.OnProxyConnectResponse.
func ProxyAnswer(_ context.Context, _ *url.URL, _ *http.Request, r *http.Response) error {
	if r.StatusCode == http.StatusOK {
		return nil
	}
	return &ProxyError{r.StatusCode, max(0, RetryAfter(r.Header.Get("Retry-After")))}
}

// garbage matches the errors of net/http about an answer that is not HTTP. They
// have no types.
var garbage = regexp.MustCompile(`headers exceeded|bad Content-Length|multiple Content-Length`)

// wsaConnectionRefused is WSAECONNREFUSED, which Windows reports in place of
// ECONNREFUSED.
const wsaConnectionRefused syscall.Errno = 10061

// distrust says why a certificate is not trusted, without its names, which
// anybody on the way can choose.
func distrust(err error) string {
	var name x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &name):
		return ": it is not valid for " + printable(name.Host)
	case errors.As(err, &authority):
		return ": its authority is unknown"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return ": it has expired or is not valid yet"
	}
	return ""
}

// fault returns what is wrong, also for the errors of oras-go.
func (r *Repository) fault(err error) *fault {
	var own *fault
	var answer *errcode.ErrorResponse
	switch {
	case errors.As(err, &own):
		return own
	case errors.As(err, &answer):
		code := ""
		if len(answer.Errors) > 0 {
			code = answer.Errors[0].Code
		}
		return r.answered(answer.StatusCode, code)
	}
	return errInvalid
}

// answered is the fault for an answer of the registry.
func (r *Repository) answered(status int, code string) *fault {
	f := answered("the registry", status, code)
	f.login(status, r.cred)
	return f
}

// Reason says why a request failed, for a line that names the repository.
func (r *Repository) Reason(err error) string { return r.fault(err).text }
