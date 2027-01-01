package registry_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/symplegate/symplegate/internal/bundle/sign"
	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

// reader opens a repository as the agent does.
func reader(t *testing.T, cred *registry.Credentials) *registry.Repository {
	t.Helper()
	r, err := registry.Open("registry.test/x/main", cred, registry.Options{Pull: true, Once: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// faulty serves a registry behind a fault and returns it with the requests that
// it gets.
func faulty(t *testing.T, f fault) (*registrytest.Registry, *registrytest.Net) {
	t.Helper()
	n, reg := registrytest.NewNet(t), registrytest.New()
	reg.Put("x/main", "prod", mediaType, theOther)
	reg.PutBlob("x/main", content)
	n.Serve("registry.test:443", n.Trusted, counted(f, reg))
	return reg, n
}

func TestResolve(t *testing.T) {
	digest := registry.Digest(theOther)
	head, get := "HEAD x/main/manifests/prod", "GET x/main/manifests/prod"
	// header changes a header of the answers.
	header := func(name, value string, code int) fault {
		return on("HEAD", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			if value != "" {
				w.Header().Set(name, value)
			}
			w.WriteHeader(code)
			return true
		})
	}
	const named = "Docker-Content-Digest"
	for _, c := range []struct {
		name     string
		tag      string
		fault    fault
		digest   string
		err      string
		requests []string
	}{
		{"a tag", "prod", nil, digest, "", []string{head}},
		{"no tag", "test", nil, "", "the registry does not have it", []string{"HEAD x/main/manifests/test"}},
		{"no name of a tag", "a/b", nil, "", "the registry does not have it", nil},
		{"no digest in the answer", "prod", header(named, "", 200), digest, "", []string{get}},
		{"another digest than SHA-256", "prod", header(named, "sha512:00", 200), digest, "", []string{get}},
		{"no HEAD", "prod", header(named, "", 405), digest, "", []string{get}},
		{"no HEAD, no tag", "test", header(named, "", 405), "", "the registry does not have it", []string{"GET x/main/manifests/test"}},
		{"an error with a digest", "prod", header(named, digest, 500), "", "the registry answered 500", nil},
		{"refused", "prod", header(named, "", 403), "", "the registry answered 403; the credentials come from", nil},
	} {
		reg, n := faulty(t, c.fault)
		r := reader(t, credentials(t, "registry.test"))
		got, err := r.Resolve(context.Background(), c.tag)
		reason := ""
		if err != nil {
			reason = r.Reason(err)
		}
		if got != c.digest || !strings.HasPrefix(reason, c.err) || (err != nil) != (c.err != "") {
			t.Errorf("%s: got %s, %q", c.name, got, reason)
		}
		if requests := reg.Requests(); !slices.Equal(requests, c.requests) || len(n.Waits()) > 0 {
			t.Errorf("%s: requests %v, waits %v", c.name, requests, n.Waits())
		}
	}
}

// failing is a writer that takes n bytes.
type failing struct {
	bytes.Buffer
	n int
}

func (f *failing) Write(p []byte) (int, error) {
	if f.Len()+len(p) > f.n {
		return 0, syscall.ENOSPC
	}
	return f.Buffer.Write(p)
}

func TestDownload(t *testing.T) {
	size := int64(len(content))
	noLength := func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		w.(http.Flusher).Flush()
		return false
	}
	digest := registry.Digest(content)
	for _, c := range []struct {
		name   string
		digest string
		limit  int64
		room   int
		fault  fault
		err    error  // what errors.Is finds
		reason string // otherwise
	}{
		{"a blob", digest, size, 99, nil, nil, ""},
		{"a blob without its length", digest, size, 99, noLength, nil, ""},
		{"longer than allowed", digest, size - 1, 99, nil, registry.ErrLimit, ""},
		{"longer than allowed, without its length", digest, size - 1, int(size), noLength, registry.ErrLimit, ""},
		{"without an end", digest, 9, 10, func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			for {
				if _, err := w.Write(content); err != nil {
					return true
				}
			}
		}, registry.ErrLimit, ""},
		{"no blob", registry.Digest(theOther), 99, 99, nil, registry.ErrNotFound, ""},
		{"no digest", "sha256:../x", 99, 99, nil, registry.ErrDigest, ""},
		{"another content", digest, 99, 99, func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			fmt.Fprint(w, "blub")
			return true
		}, registry.ErrDigest, ""},
		{"no room", digest, 99, 3, nil, syscall.ENOSPC, ""},
		{"cut", digest, 99, 99, cut(content), nil, "the registry closed the connection"},
		{"an error", digest, 99, 99, status(500, 1), nil, "the registry answered 500 SOME_CODE"},
	} {
		_, n := faulty(t, c.fault)
		// Download never repeats, whatever the options say.
		r := open(t, "registry.test/x/main")
		w := &failing{n: c.room}
		err := r.Download(context.Background(), c.digest, c.limit, w)
		switch {
		case c.err != nil && !errors.Is(err, c.err),
			c.reason != "" && (err == nil || r.Reason(err) != c.reason),
			c.err == nil && c.reason == "" && (err != nil || w.String() != string(content)):
			t.Errorf("%s: got %q, %v", c.name, w, err)
		}
		if len(n.Waits()) > 0 {
			t.Errorf("%s: waits %v", c.name, n.Waits())
		}
	}
}

// With Once, a host that asks to wait gives a BusyError; every other answer is
// what it was, and nothing is repeated.
func TestOnce(t *testing.T) {
	const after = "Retry-After"
	for _, c := range []struct {
		name  string
		fault fault
		want  *registry.BusyError
	}{
		{"429", status(429, 1), &registry.BusyError{Throttled: true}},
		{"429 with a time", status(429, 1, after, "7"), &registry.BusyError{Throttled: true, After: 7 * time.Second}},
		{"503 with a time", status(503, 1, after, "7"), &registry.BusyError{After: 7 * time.Second}},
		{"429 with a time that is over", status(429, 1, after, "Sun, 06 Nov 1994 08:49:37 GMT"), &registry.BusyError{Throttled: true}},
		{"503 with a time that is over", status(503, 1, after, "Sun, 06 Nov 1994 08:49:37 GMT"), nil},
		{"503", status(503, 1), nil},
		{"403 with a time", status(403, 1, after, "7"), nil},
		{"502 with a time", status(502, 1, after, "7"), nil},
		{"the token service", bearer("https://auth.test/token"), &registry.BusyError{Throttled: true, After: 3 * time.Second}},
	} {
		var r *registry.Repository
		for what, step := range map[string]func() error{
			"Resolve":  func() error { _, err := r.Resolve(context.Background(), "prod"); return err },
			"Manifest": func() error { _, err := r.Manifest(context.Background(), "prod", 99); return err },
			"Download": func() error { return r.Download(context.Background(), registry.Digest(content), 99, io.Discard) },
			"Referrers": func() error {
				_, err := r.Signatures().Referrers(context.Background(), registry.Digest(content), "x", 9)
				return err
			},
		} {
			_, n := faulty(t, c.fault)
			n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				status(429, 1, after, "3")(w, q, 0)
			}))
			r = reader(t, credentials(t, "registry.test"))
			err := step()
			got := (*registry.BusyError)(nil)
			if errors.As(err, &got) != (c.want != nil) || got != nil && (got.Throttled != c.want.Throttled || got.After != c.want.After) || err == nil {
				t.Errorf("%s, %s: got %v, %+v", c.name, what, err, got)
			}
			if got != nil && (r.Reason(err) != r.Reason(got.Err) || !strings.Contains(r.Reason(err), " answered ")) {
				t.Errorf("%s, %s: the reason is %q", c.name, what, r.Reason(err))
			}
			if len(n.Waits()) > 0 {
				t.Errorf("%s, %s: waits %v", c.name, what, n.Waits())
			}
		}
	}
}

// An answer that breaks off asks for nothing, whatever its header says.
func TestOnceCut(t *testing.T) {
	_, _ = faulty(t, func(w http.ResponseWriter, q *http.Request, n int) bool {
		w.Header().Set("Retry-After", "7")
		return cut(content)(w, q, n)
	})
	r := reader(t, registry.NoCredentials("x"))
	err := r.Download(t.Context(), registry.Digest(content), 99, io.Discard)
	if err == nil || errors.As(err, new(*registry.BusyError)) || r.Reason(err) != "the registry closed the connection" {
		t.Errorf("got %v", err)
	}
}

// Some token services refuse somebody without a login who asks for more than
// the right to pull.
func TestPull(t *testing.T) {
	for pull, want := range map[bool]string{true: "repository:x/main:pull", false: "repository:x/main:pull,push"} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, theOther)
		n.Serve("registry.test:443", n.Trusted, counted(bearer("https://auth.test/token"), reg))
		var scope string
		n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			scope = q.URL.Query().Get("scope")
			fmt.Fprint(w, `{"token":"A"}`)
		}))
		r, err := registry.Open("registry.test/x/main", registry.NoCredentials("x"), registry.Options{Pull: pull, Once: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Resolve(context.Background(), "prod"); err != nil || scope != want {
			t.Errorf("pull %t: the scope is %q, %v", pull, scope, err)
		}
	}
}

// Certificates of the caller count besides those of the system.
func TestCAs(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	reg.Put("x/main", "prod", mediaType, theOther)
	own, _ := registrytest.NewCertificate(t)
	other, _ := registrytest.NewCertificate(t)
	n.Serve("registry.test:443", n.Trusted, reg)
	n.Serve("own.test:443", own, reg)
	n.Serve("other.test:443", other, reg)
	cas := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]})
	for host, want := range map[string]string{
		"registry.test": "", "own.test": "",
		"other.test": "the certificate of the registry is not trusted: its authority is unknown",
	} {
		r, err := registry.Open(host+"/x/main", registry.NoCredentials("x"), registry.Options{CAs: cas, Once: true})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if _, err := r.Resolve(context.Background(), "prod"); err != nil {
			got = r.Reason(err)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", host, got, want)
		}
	}
	if _, err := registry.Open("own.test/x/main", nil, registry.Options{CAs: []byte("x")}); err == nil {
		t.Error("a text without a certificate is accepted")
	}
	// Without a test, the certificates of the system count as well.
	registry.Testing.RootCAs = nil
	want, err := x509.SystemCertPool()
	if err != nil {
		t.Fatal(err)
	}
	want.AppendCertsFromPEM(cas)
	if got, err := registry.Roots(cas); err != nil || !got.Equal(want) || got.Equal(x509.NewCertPool()) {
		t.Errorf("the certificates of the system are gone: %v", err)
	}
}

// A proxy can ask to wait as well.
func TestOnceProxy(t *testing.T) {
	n := registrytest.NewNet(t)
	registry.Testing.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy.test:3128"})
	n.Serve("proxy.test:3128", nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
	}))
	_, err := reader(t, registry.NoCredentials("x")).Resolve(t.Context(), "prod")
	if busy := (*registry.BusyError)(nil); !errors.As(err, &busy) || !busy.Throttled || busy.After != 7*time.Second {
		t.Errorf("got %v", err)
	}
}

// A manifest that arrives damaged has another digest than the one that was asked
// for, whatever its header says.
func TestDamaged(t *testing.T) {
	asked := registry.Digest(theOther)
	for name, header := range map[string]string{"no header": "", "the right header": asked, "another header": registry.Digest([]byte("{}"))} {
		_, _ = faulty(t, on("GET", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Type", mediaType)
			if header != "" {
				w.Header().Set("Docker-Content-Digest", header)
			}
			fmt.Fprint(w, "{}")
			return true
		}))
		if _, err := reader(t, registry.NoCredentials("x")).Manifest(t.Context(), asked, 99); !errors.Is(err, registry.ErrDigest) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	// spg push asks again, also for a signature: it is no wrong one.
	n, reg := registrytest.NewNet(t), registrytest.New()
	reg.Put("x/main", "", mediaType, theOther)
	asks := 0
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if asks++; asks%2 == 1 {
			w.Header().Set("Content-Type", mediaType)
			w.Header().Set("Docker-Content-Digest", asked)
			fmt.Fprint(w, "{}")
			return
		}
		reg.ServeHTTP(w, q)
	}))
	for name, get := range map[string]func(context.Context, string, int64) ([]byte, error){
		"a manifest":  open(t, "registry.test/x/main").Manifest,
		"a signature": open(t, "registry.test/x/main").Signatures().Manifest,
	} {
		if data, err := get(t.Context(), asked, 99); err != nil || !bytes.Equal(data, theOther) {
			t.Errorf("%s: got %q, %v", name, data, err)
		}
	}
	// The content counts, not a wrong header.
	_, _ = faulty(t, on("GET", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Docker-Content-Digest", registry.Digest([]byte("{}")))
		_, _ = w.Write(theOther)
		return true
	}))
	if _, err := reader(t, registry.NoCredentials("x")).Manifest(t.Context(), asked, 99); err != nil {
		t.Error(err)
	}
}

// Whoever pushes chooses what stands in the list of referrers.
func TestReferrersMemory(t *testing.T) {
	list := []byte(`{"manifests":[` + strings.Repeat("{},", 1<<20) + `{}]}`)
	n := registrytest.NewNet(t)
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		_, _ = w.Write(list)
	}))
	r := reader(t, registry.NoCredentials("x")).Signatures()
	var found []sign.Referrer
	var err error
	used := registrytest.Peak(func() { found, err = r.Referrers(t.Context(), registry.Digest(content), "x", 9) })
	if used > 60<<20 || err != nil || len(found) > 0 {
		t.Errorf("a list of 3 MiB needs %d MiB, %v", used>>20, err)
	}
}
