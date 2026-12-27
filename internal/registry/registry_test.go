package registry_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

const (
	mediaType = "application/vnd.oci.image.manifest.v1+json"
	// marker stands in every text that no output may hold.
	marker = "S3cret-Marker"
)

var (
	content  = []byte("blob")
	theBlob  = "blobs/" + registry.Digest(content)
	theOther = []byte(`{"schemaVersion":2}`)
)

func TestValid(t *testing.T) {
	for name, want := range map[string]bool{
		"registry.internal/a": true, "registry.internal/gatewright/bundles/main": true, "REGISTRY:5000/a": true, "localhost/a": true,
		"127.0.0.1:1/a": true, "a.b:65535/x__y/z.a-b--c": true,
		"": false, "a": false, "bundles/main": false, "localhost": false, "registry.internal": false, "registry.internal/": false, "/a": false,
		"a.b:0/a": false, "a.b:65536/a": false, "a.b:99999999999999999999/a": false, "a.b:/a": false, "a.b:x/a": false,
		"registry.internal/A": false, "registry.internal/a/": false, "registry.internal/a//b": false, "registry.internal/a_": false, "registry.internal/a...b": false,
		"registry.internal/a:tag": false, "registry.internal/a@sha256:00": false, "https://registry.internal/a": false, "user@registry.internal/a": false,
		"registry.internal/a\n": false, "registry.internal/a?b": false, "registry..internal/a": false, "-a.b/a": false, "[::1]:5000/a": false,
	} {
		if got := registry.Valid(name); got != want {
			t.Errorf("%q: %t, want %t", name, got, want)
		} else if _, err := registry.Open(name, nil); want && err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// credentials writes a file with an entry for registry.test and reads it.
func credentials(t *testing.T, host string) *registry.Credentials {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.json")
	text := fmt.Sprintf(`{"auths":{"registry.test":{"auth":%q}}}`, base64.StdEncoding.EncodeToString([]byte("pusher:"+marker)))
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := registry.ReadCredentials(file, host)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A fault answers in place of the registry and reports that it did. n counts
// the requests from 1.
type fault func(w http.ResponseWriter, q *http.Request, n int) bool

func status(code, times int, header ...string) fault {
	return func(w http.ResponseWriter, _ *http.Request, n int) bool {
		if n > times {
			return false
		}
		for i := 0; i < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		registrytest.Fail(w, code, "SOME_CODE")
		return true
	}
}

func location(code int, to string) fault {
	return func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		w.Header().Set("Location", to)
		w.WriteHeader(code)
		return true
	}
}

// on limits a fault to requests with a method.
func on(method string, f fault) fault {
	return func(w http.ResponseWriter, q *http.Request, n int) bool { return q.Method == method && f(w, q, n) }
}

// hangUp ends the connection without an answer.
func hangUp(http.ResponseWriter, *http.Request, int) bool { panic(http.ErrAbortHandler) }

// cut ends the first answer in the middle. Its digest is that of data.
func cut(data []byte) fault {
	return func(w http.ResponseWriter, _ *http.Request, n int) bool {
		if n > 1 {
			return false
		}
		w.Header().Set("Content-Type", mediaType)
		if data != nil {
			w.Header().Set("Docker-Content-Digest", registry.Digest(data))
		}
		w.Header().Set("Content-Length", "3")
		w.Write([]byte("o"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
}

func noLength(w http.ResponseWriter, _ *http.Request, _ int) bool {
	w.(http.Flusher).Flush()
	return true
}

// login asks for one of some kinds of login.
func login(kinds ...string) fault {
	return func(w http.ResponseWriter, q *http.Request, n int) bool {
		w.Header()["Www-Authenticate"] = kinds
		return q.Header.Get("Authorization") == "" && status(401, 99)(w, q, n)
	}
}

// The steps of the tests. Each returns what it got.
func getManifest(ctx context.Context, r *registry.Repository) (string, error) {
	data, err := r.Manifest(ctx, "prod", 100)
	return string(data), err
}

func getBlob(ctx context.Context, r *registry.Repository) (string, error) {
	data, err := r.Blob(ctx, registry.Digest(content), 100)
	return string(data), err
}

func pushBlob(ctx context.Context, r *registry.Repository) (string, error) {
	return "", r.PushBlob(ctx, "text/plain", content)
}

func move(ctx context.Context, r *registry.Repository) (string, error) {
	return "", r.Tag(ctx, "prod", mediaType, theOther, false)
}

func set(ctx context.Context, r *registry.Repository) (string, error) {
	return "", r.Tag(ctx, "prod-1", mediaType, theOther, true)
}

func TestRepository(t *testing.T) {
	get, tag := "GET manifests/prod", "PUT manifests/prod"
	const from = "; the credentials come from <file>"
	second := time.Second
	doubled := []time.Duration{second, 2 * second, 4 * second, 8 * second, 16 * second}
	for _, c := range []struct {
		name     string
		step     func(context.Context, *registry.Repository) (string, error)
		have     bool // the blob
		fault    fault
		lost     string // the method whose first answer is lost
		want     string // what the step got, or the reason why not
		unsure   bool
		requests []string
		waits    []time.Duration
	}{
		{name: "a manifest", step: getManifest, want: "old", requests: []string{get}},
		{name: "a blob", step: getBlob, have: true, want: "blob", requests: []string{"GET " + theBlob}},
		{name: "no blob", step: getBlob, want: "the registry does not have it", requests: []string{"GET " + theBlob}},
		{name: "a new blob", step: pushBlob, requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1"}},
		{name: "a blob that is there", step: pushBlob, have: true, requests: []string{"HEAD " + theBlob}},
		{name: "a tag that moves", step: move, requests: []string{tag}},
		{name: "a new tag that must not move", step: set, requests: []string{get + "-1", tag + "-1"}},

		{name: "429", step: getManifest, fault: status(429, 1, "Retry-After", "3"), want: "old", requests: []string{get, get}, waits: []time.Duration{3 * second}},
		{name: "429 for longer than a number can say", step: getManifest, fault: status(429, 9, "Retry-After", "99999999999"), want: "the registry answered 429 SOME_CODE", requests: []string{get}},
		{name: "429 with a date that is over", step: getManifest, fault: status(429, 1, "Retry-After", "Mon, 02 Jan 2006 15:04:05 GMT"), want: "old", requests: []string{get, get}, waits: []time.Duration{second}},
		{name: "429 for an hour", step: getManifest, fault: status(429, 9, "Retry-After", "3600"), want: "the registry answered 429 SOME_CODE", requests: []string{get}},
		{name: "503 once", step: getManifest, fault: status(503, 1), want: "old", requests: []string{get, get}, waits: doubled[:1]},
		{name: "503 five times", step: getManifest, fault: status(503, 5), want: "old", requests: []string{get, get, get, get, get, get}, waits: doubled},
		{name: "503", step: getManifest, fault: status(503, 99), want: "the registry answered 503 SOME_CODE", requests: []string{get, get, get, get, get, get}, waits: doubled},
		{name: "501", step: getManifest, fault: status(501, 99), want: "the registry answered 501 SOME_CODE", requests: []string{get}},
		{name: "403", step: move, fault: status(403, 99), want: "the registry answered 403 SOME_CODE" + from, requests: []string{tag}},
		{name: "400 with a page", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.WriteHeader(400)
			fmt.Fprint(w, "<html>"+marker+"</html>")
			return true
		}, want: "the registry answered 400", requests: []string{get}},
		{name: "400 with a strange code", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			registrytest.Fail(w, 400, "The Password "+marker)
			return true
		}, want: "the registry answered 400", requests: []string{get}},
		{name: "a wrong password", step: getManifest, fault: status(401, 99, "WWW-Authenticate", `Basic realm="x"`), want: "the registry answered 401 SOME_CODE" + from, requests: []string{get, get + " Basic"}},

		{name: "the answer to a blob is lost", step: pushBlob, lost: "PUT", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1", "HEAD " + theBlob}, waits: doubled[:1]},
		{name: "the answer to a moved tag is lost", step: move, lost: "PUT", requests: []string{tag, get}, waits: doubled[:1]},
		{name: "the answer to a new tag is lost", step: set, lost: "PUT", requests: []string{get + "-1", tag + "-1", get + "-1"}, waits: doubled[:1]},
		{name: "no answer to a tag", step: move, fault: on("PUT", hangUp), want: "the registry closed the connection", unsure: true,
			requests: []string{tag, get, tag, get, tag, get, tag, get, tag, get, tag}, waits: doubled},
		{name: "no answer to a tag, then no look at it", step: move, fault: func(w http.ResponseWriter, q *http.Request, n int) bool {
			return on("PUT", hangUp)(w, q, n) || status(403, 99)(w, q, n)
		}, want: "the registry answered 403 SOME_CODE" + from, unsure: true, requests: []string{tag, get}, waits: doubled[:1]},
		{name: "no answer to a tag, then a refusal", step: move, fault: on("PUT", func(w http.ResponseWriter, q *http.Request, n int) bool {
			return n == 1 && hangUp(w, q, n) || status(403, 99)(w, q, n)
		}), want: "the registry answered 403 SOME_CODE" + from, requests: []string{tag, get, tag}, waits: doubled[:1]},
		{name: "an answer that ends early", step: getManifest, fault: cut([]byte("old")), want: "old", requests: []string{get, get}, waits: doubled[:1]},

		{name: "a busy registry and a tag", step: move, fault: on("PUT", status(500, 99)), want: "the registry answered 500 SOME_CODE", unsure: true,
			requests: []string{tag, get, tag, get, tag, get, tag, get, tag, get, tag}, waits: doubled},
		{name: "a registry that sets no tags", step: move, fault: on("PUT", status(501, 99)), want: "the registry answered 501 SOME_CODE", requests: []string{tag}},
		{name: "a tag that may be set later", step: move, fault: on("PUT", status(202, 99)), want: "the registry answered 202 SOME_CODE", unsure: true, requests: []string{tag}},
		{name: "a tag with another digest", step: move, fault: on("PUT", status(201, 99, "Docker-Content-Digest", registry.Digest(content))), want: "the registry sent an answer that is not valid", unsure: true, requests: []string{tag}},
		{name: "an answer without a digest that ends early", step: getManifest, fault: cut(nil), want: "old", requests: []string{get, get}, waits: doubled[:1]},
		{name: "an answer with another digest", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, n int) bool {
			w.Header().Set("Content-Type", mediaType)
			w.Header().Set("Docker-Content-Digest", registry.Digest([]byte("old")))
			return n == 1
		}, want: "old", requests: []string{get, get}, waits: doubled[:1]},
		{name: "an answer without a length and a digest", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Type", mediaType)
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "new")
			return true
		}, want: "new", requests: []string{get}},
		{name: "a long answer without a length", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Type", mediaType)
			w.(http.Flusher).Flush()
			w.Write(make([]byte, 101))
			return true
		}, want: "an answer of the registry is too long", requests: []string{get}},
		{name: "as long as it may be", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Type", mediaType)
			w.Write([]byte(strings.Repeat("x", 100)))
			return true
		}, want: strings.Repeat("x", 100), requests: []string{get}},
		{name: "the page of a login", step: getManifest, fault: location(302, "https://storage.test/page"), want: "the registry sent an answer that is not valid", requests: []string{get, "storage.test GET"}},
		{name: "a blob that is empty", step: pushBlob, fault: on("HEAD", func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Length", "0")
			return true
		}), requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1"}},
		{name: "a blob of which the length is missing", step: pushBlob, have: true, fault: on("HEAD", noLength), requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1"}},
		{name: "the page of a login in place of a blob", step: pushBlob, fault: location(302, "https://storage.test/page"), want: "the registry sends the upload to another address",
			requests: []string{"HEAD " + theBlob, "storage.test HEAD", "POST blobs/uploads/"}},
		{name: "no answer about a blob", step: pushBlob, fault: func(w http.ResponseWriter, q *http.Request, n int) bool { return n == 1 && hangUp(w, q, n) },
			requests: []string{"HEAD " + theBlob, "HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1"}, waits: doubled[:1]},
		{name: "no look at a new tag", step: set, fault: status(403, 99), want: "the registry answered 403 SOME_CODE" + from, requests: []string{get + "-1"}},
		{name: "no upload", step: pushBlob, fault: on("POST", func(w http.ResponseWriter, _ *http.Request, _ int) bool { w.WriteHeader(400); return true }),
			want: "the registry answered 400", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/"}},
		{name: "400 with nothing in it", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.WriteHeader(400)
			fmt.Fprint(w, "{}")
			return true
		}, want: "the registry answered 400", requests: []string{get}},
		{name: "an upload with the port", step: pushBlob, fault: on("POST", location(202, "https://REGISTRY.test:443/v2/x/main/blobs/uploads/9")), requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/9"}},
		{name: "an upload below another path", step: pushBlob, fault: on("POST", location(202, "/upload")).then(on("PUT", status(403, 99))), want: "the registry answered 403 SOME_CODE" + from,
			requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT /upload"}},
		{name: "no look at a blob", step: pushBlob, fault: status(400, 99), want: "the registry answered 400", requests: []string{"HEAD " + theBlob}},
		{name: "a blob with another kind of digest", step: func(ctx context.Context, r *registry.Repository) (string, error) {
			data, err := r.Blob(ctx, "sha512:"+strings.Repeat("0", 128), 100)
			return string(data), err
		}, want: "the registry sent a content with another digest"},

		{name: "a blob without a digest", step: func(ctx context.Context, r *registry.Repository) (string, error) {
			data, err := r.Blob(ctx, "abc", 100)
			return string(data), err
		}, want: "the registry sent a content with another digest"},
		{name: "a tag that cannot be one", step: func(ctx context.Context, r *registry.Repository) (string, error) {
			data, err := r.Manifest(ctx, "../blobs/x", 100)
			return string(data), err
		}, want: "the registry does not have it"},

		{name: "a manifest that is too long", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Type", mediaType)
			w.Header().Set("Content-Length", "101")
			w.Write(make([]byte, 101))
			return true
		}, want: "an answer of the registry is too long", requests: []string{get}},
		{name: "another blob", step: getBlob, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Length", "4")
			w.Write([]byte("blub"))
			return true
		}, want: "the registry sent a content with another digest", requests: []string{"GET " + theBlob}},
		{name: "a manifest without a type", step: getManifest, fault: func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header()["Content-Type"] = nil
			return true
		}, want: "the registry sent an answer that is not valid", requests: []string{get}},

		{name: "a storage", step: getBlob, fault: location(307, "https://storage.test/blob?sig="+marker), want: "blob", requests: []string{"GET " + theBlob, "storage.test GET"}},
		{name: "a storage for good", step: getBlob, fault: location(308, "https://storage.test/blob"), want: "blob", requests: []string{"GET " + theBlob, "storage.test GET"}},
		{name: "a storage since the old days", step: getBlob, fault: location(301, "https://storage.test/blob"), want: "blob", requests: []string{"GET " + theBlob, "storage.test GET"}},
		{name: "a storage below the registry", step: getBlob, fault: status(401, 1, "WWW-Authenticate", `Basic realm="x"`).then(location(307, "https://registry.test:444/blob")), want: "blob",
			requests: []string{"GET " + theBlob, "GET " + theBlob + " Basic", "registry.test:444 GET"}},
		{name: "a storage that refuses", step: getBlob, fault: location(307, "https://storage.test/403?sig="+marker), want: "the storage storage.test answered 403 DENIED", requests: []string{"GET " + theBlob, "storage.test GET"}},
		{name: "a storage that is busy", step: getBlob, fault: location(307, "https://storage.test/503?sig="+marker), want: "the storage storage.test answered 503",
			requests: slices.Repeat([]string{"GET " + theBlob, "storage.test GET"}, 6), waits: doubled},
		{name: "a storage without TLS", step: getBlob, fault: location(307, "http://storage.test/blob?sig="+marker), want: "the registry sends the request to an address without TLS", requests: []string{"GET " + theBlob}},
		{name: "a storage that moved", step: getBlob, fault: location(307, "https://storage.test/302"), want: "the storage storage.test answered 302", requests: []string{"GET " + theBlob, "storage.test GET"}},
		{name: "a storage with a strange name", step: getBlob, fault: location(307, "https://"+strings.Repeat("a", 300)+".invalid/x"), want: "no such host: (a name that is not valid)", requests: []string{"GET " + theBlob}},
		{name: "a storage without an address", step: getBlob, fault: location(307, "https://%zz/"+marker), want: "the registry sent an answer that is not valid", requests: []string{"GET " + theBlob}},
		{name: "a storage with a port that does not exist", step: getBlob, fault: location(307, "https://storage.test:99999/x"), want: "the registry sent an answer that is not valid", requests: []string{"GET " + theBlob}},
		{name: "a storage on this machine without TLS", step: getBlob, fault: location(307, "http://localhost:5000/blob"), want: "the registry sends the request to an address without TLS", requests: []string{"GET " + theBlob}},
		{name: "redirects without an end", step: getBlob, fault: location(307, "https://registry.test/v2/x/main/"+theBlob), want: "the registry redirects the request again and again", requests: slices.Repeat([]string{"GET " + theBlob}, 10)},
		{name: "an upload to another host", step: pushBlob, fault: on("POST", location(202, "https://storage.test/upload?_state="+marker)), want: "the registry sends the upload to another address", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/"}},
		{name: "an upload to another port", step: pushBlob, fault: on("POST", location(202, "https://registry.test:444/upload")), want: "the registry sends the upload to another address", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/"}},
		{name: "an upload without an address", step: pushBlob, fault: on("POST", func(w http.ResponseWriter, _ *http.Request, _ int) bool { w.WriteHeader(202); return true }),
			want: "the registry sends the upload to another address", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/"}},
		{name: "a blob that is sent elsewhere", step: pushBlob, fault: on("PUT", location(307, "https://storage.test/blob")), want: "the registry sends the upload to another address", requests: []string{"HEAD " + theBlob, "POST blobs/uploads/", "PUT blobs/uploads/1"}},
		{name: "a manifest that is sent elsewhere", step: move, fault: on("PUT", location(307, "https://storage.test/blob")), want: "the registry sends the upload to another address", requests: []string{tag}},

		{name: "a token", step: getManifest, fault: bearer("https://auth.test/token"), want: "old", requests: []string{get, "auth.test GET Basic", get + " Bearer"}},
		{name: "no token", step: getManifest, fault: bearer("https://auth.test/401"), want: "the token service auth.test answered 401 DENIED" + from, requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that hangs up", step: getManifest, fault: bearer("https://auth.test/abort"), want: "the token service auth.test closed the connection", requests: slices.Repeat([]string{get, "auth.test GET Basic"}, 6), waits: doubled},
		{name: "a token that ends early", step: getManifest, fault: bearer("https://auth.test/cut"), want: "the token service auth.test closed the connection", requests: slices.Repeat([]string{get, "auth.test GET Basic"}, 6), waits: doubled},
		{name: "no token for a tag", step: move, fault: bearer("https://auth.test/abort"), want: "the token service auth.test closed the connection", requests: slices.Concat([]string{tag, "auth.test GET Basic"}, slices.Repeat([]string{get, "auth.test GET Basic"}, 5)), waits: doubled},
		{name: "a token service that sends the login elsewhere", step: getManifest, fault: bearer("https://auth.test/plain"), want: "the token service auth.test sends the request to an address without TLS", requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that moved", step: getManifest, fault: bearer("https://auth.test/moved"), want: "old", requests: []string{get, "auth.test GET Basic", "storage.test GET", get + " Bearer"}},
		{name: "a token service without an address", step: getManifest, fault: bearer(""), want: "the registry sent an answer that is not valid", requests: []string{get}},
		{name: "a token service with a strange address", step: getManifest, fault: bearer("http://[localhost]:5001/" + marker), want: "the registry sent an answer that is not valid", requests: []string{get}},
		{name: "a token service at the registry", step: getManifest, fault: func(w http.ResponseWriter, q *http.Request, n int) bool {
			if q.URL.Path == "/token" {
				registrytest.Fail(w, 403, "DENIED")
				return true
			}
			return bearer("https://registry.test/token")(w, q, n)
		}, want: "the token service registry.test answered 403 DENIED" + from, requests: []string{get, "GET /token Basic"}},
		{name: "a token service at the registry below /v2/", step: getManifest, fault: func(w http.ResponseWriter, q *http.Request, n int) bool {
			if q.URL.Path == "/v2/token" {
				registrytest.Fail(w, 401, "DENIED")
				return true
			}
			return bearer("https://registry.test/v2/token")(w, q, n)
		}, want: "the token service registry.test answered 401 DENIED" + from, requests: []string{get, "GET /v2/token Basic"}},
		{name: "a token service that sends a page", step: getManifest, fault: bearer("https://auth.test/page"), want: "the token service auth.test sent an answer that is not valid", requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that sends no token", step: getManifest, fault: bearer("https://auth.test/none"), want: "the token service auth.test sent an answer that is not valid", requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that sends too much", step: getManifest, fault: bearer("https://auth.test/large"), want: "the token service auth.test sent an answer that is not valid", requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that sends a strange token", step: getManifest, fault: bearer("https://auth.test/strange"), want: "the token service auth.test sent an answer that is not valid", requests: []string{get, "auth.test GET Basic"}},
		{name: "a token service that redirects without an end", step: getManifest, fault: bearer("https://auth.test/loop"), want: "the token service auth.test redirects the request again and again", requests: slices.Concat([]string{get}, slices.Repeat([]string{"auth.test GET Basic"}, 10))},
		{name: "a token service that sends the login nowhere", step: getManifest, fault: bearer("https://auth.test/nowhere"), want: "the token service auth.test sent an answer that is not valid", requests: []string{get, "auth.test GET Basic"}},
		{name: "a password that is wrong without a word", step: getManifest, fault: status(401, 1, "WWW-Authenticate", `Basic realm="x"`).then(status(401, 99)), want: "the registry answered 401 SOME_CODE" + from, requests: []string{get, get + " Basic"}},
		{name: "two kinds of login", step: getManifest, fault: login("Negotiate", `Basic realm="x"`), want: "old", requests: []string{get, get + " Basic"}},
		{name: "two kinds of login in one header", step: getManifest, fault: login(`Negotiate, Basic realm="x, Bearer \" y"`), want: "old", requests: []string{get, get + " Basic"}},
		{name: "a login that gwr does not know", step: getManifest, fault: login("Negotiate"), want: "the registry answered 401 SOME_CODE and names no login that gwr knows", requests: []string{get}},
		{name: "a login that the registry does not name", step: getManifest, fault: login(), want: "the registry answered 401 SOME_CODE and names no login that gwr knows", requests: []string{get}},
		{name: "a token service without TLS", step: getManifest, fault: bearer("http://auth.test/token"), want: "the registry sent an answer that is not valid", requests: []string{get}},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, reg := registrytest.NewNet(t), registrytest.New()
			reg.Put("x/main", "prod", mediaType, []byte("old"))
			if c.have {
				reg.PutBlob("x/main", content)
			}
			var requests []string
			count := 0
			n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				count++
				requests = append(requests, strings.TrimSpace(q.Method+" "+strings.TrimPrefix(q.URL.Path, "/v2/x/main/")+" "+scheme(q)))
				if q.Method == http.MethodGet && strings.Contains(q.Header.Get("Accept"), mediaType) != strings.Contains(q.URL.Path, "/manifests/") {
					t.Errorf("%s: Accept %q", q.URL.Path, q.Header.Get("Accept"))
				}
				if q.Header.Get("User-Agent") != "gwr" {
					t.Errorf("User-Agent %q", q.Header.Get("User-Agent"))
				}
				if q.Method == c.lost {
					c.lost = ""
					reg.ServeHTTP(httptest.NewRecorder(), q)
					hangUp(nil, nil, 0)
				}
				if c.fault == nil || !c.fault(w, q, count) {
					reg.ServeHTTP(w, q)
				}
			}))
			other := func(host string) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
					requests = append(requests, strings.TrimSpace(host+" "+q.Method+" "+scheme(q)))
					switch q.URL.Path {
					case "/blob":
						w.Write(content)
					case "/token":
						if user, password, _ := q.BasicAuth(); user != "pusher" || password != marker || q.URL.Query().Get("scope") != "repository:x/main:pull,push" {
							t.Errorf("the token service got %s, %s:%s", q.URL.RawQuery, user, password)
						}
						fmt.Fprint(w, `{"token":"A"}`)
					case "/503":
						w.WriteHeader(503)
					case "/302":
						w.WriteHeader(302)
					case "/none":
						fmt.Fprint(w, "{}")
					case "/strange":
						fmt.Fprint(w, `{"token":"A\nB"}`)
					case "/large":
						fmt.Fprintf(w, `{"x":%q,"token":"A"}`, strings.Repeat("x", 200<<10))
					case "/loop":
						location(307, "https://auth.test/loop")(w, q, 0)
					case "/nowhere":
						location(307, "https://%zz/"+marker)(w, q, 0)
					case "/page":
						w.Header().Set("Content-Type", "text/html")
						w.(http.Flusher).Flush()
						fmt.Fprint(w, "<html>"+marker+"</html>")
					case "/abort":
						hangUp(nil, nil, 0)
					case "/cut":
						w.Header().Set("Content-Length", "13")
						fmt.Fprint(w, `{"token`)
						w.(http.Flusher).Flush()
						hangUp(nil, nil, 0)
					case "/plain":
						location(307, "http://auth.test/token")(w, q, 0)
					case "/moved":
						location(307, "https://storage.test/anonymous")(w, q, 0)
					case "/anonymous":
						fmt.Fprint(w, `{"token":"A"}`)
					case "/401":
						registrytest.Fail(w, 401, "DENIED")
					default:
						registrytest.Fail(w, 403, "DENIED")
					}
				})
			}
			n.Serve("registry.test:444", n.Trusted, other("registry.test:444"))
			n.Serve("storage.test:443", n.Trusted, other("storage.test"))
			n.Serve("auth.test:443", n.Trusted, other("auth.test"))

			r, err := registry.Open("registry.test/x/main", credentials(t, "registry.test"))
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.step(context.Background(), r)
			var unsure *registry.UnsureError
			if err != nil {
				got = r.Reason(err)
				if i := strings.LastIndex(got, "come from "); i >= 0 {
					got = got[:i] + "come from <file>"
				}
			}
			if got != c.want || errors.As(err, &unsure) != c.unsure {
				t.Errorf("got %q (%v), want %q", got, err, c.want)
			}
			if !slices.Equal(requests, c.requests) {
				t.Errorf("got the requests\n%s\nwant\n%s", strings.Join(requests, "\n"), strings.Join(c.requests, "\n"))
			}
			if !slices.Equal(n.Waits(), c.waits) {
				t.Errorf("got the waits %v, want %v", n.Waits(), c.waits)
			}
		})
	}
}

// scheme returns how a request logs in, without the credentials.
func scheme(q *http.Request) string {
	s, _, _ := strings.Cut(q.Header.Get("Authorization"), " ")
	return s
}

// then answers with f until it does not, and with g from there on.
func (f fault) then(g fault) fault {
	return func(w http.ResponseWriter, q *http.Request, n int) bool { return f(w, q, n) || g(w, q, n) }
}

// bearer asks for a token of a service.
func bearer(realm string) fault {
	return func(w http.ResponseWriter, q *http.Request, n int) bool {
		return q.Header.Get("Authorization") != "Bearer A" &&
			status(401, 99, "WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="reg"`, realm))(w, q, n)
	}
}

// open returns a repository of a registry that serves at its address.
func open(t *testing.T, name string) *registry.Repository {
	t.Helper()
	host, _, _ := strings.Cut(name, "/")
	r, err := registry.Open(name, credentials(t, host))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A tag that must not move stays, and the error names its digest. One with the
// same manifest is as if it had been set.
func TestTaken(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	var taken *registry.TakenError
	for name, f := range map[string]fault{
		"a registry": nil,
		// Its answer to GET has no length, and it knows no HEAD.
		"a gateway": func(w http.ResponseWriter, q *http.Request, _ int) bool {
			if q.Method == http.MethodGet {
				w.Header().Set("Content-Type", mediaType)
				w.(http.Flusher).Flush()
				return false
			}
			return on("HEAD", status(404, 99))(w, q, 1)
		},
		// Another run sets the tag after the request of this one was lost.
		"another run": func(w http.ResponseWriter, q *http.Request, n int) bool {
			if n == 1 {
				return status(404, 1)(w, q, 1)
			}
			return on("PUT", hangUp)(w, q, n)
		},
	} {
		reg.Put("x/main", "prod-1", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, counted(f, reg))
		_, err := set(context.Background(), open(t, "registry.test/x/main"))
		if !errors.As(err, &taken) || taken.Digest != registry.Digest([]byte("old")) || errors.As(err, new(*registry.UnsureError)) || string(reg.Manifest("x/main", "prod-1")) != "old" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	n.Serve("registry.test:443", n.Trusted, reg)
	reg.Put("x/main", "prod-1", mediaType, theOther)
	reg.Requests()
	if _, err := set(context.Background(), open(t, "registry.test/x/main")); err != nil || len(reg.Requests()) != 1 {
		t.Errorf("got %v", err)
	}
}

// counted puts a fault in front of a registry.
func counted(f fault, reg http.Handler) http.Handler {
	n := 0
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if n++; f == nil || !f(w, q, n) {
			reg.ServeHTTP(w, q)
		}
	})
}

// The tag has moved, but no answer says so.
func TestUnsure(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	n.Serve("registry.test:443", n.Trusted, counted(func(w http.ResponseWriter, q *http.Request, n int) bool {
		if q.Method == http.MethodPut {
			reg.ServeHTTP(httptest.NewRecorder(), q)
			return status(504, 99)(w, q, n)
		}
		return status(403, 99)(w, q, n)
	}, reg))
	r := open(t, "registry.test/x/main")
	if _, err := move(context.Background(), r); !errors.As(err, new(*registry.UnsureError)) || !strings.HasPrefix(r.Reason(err), "the registry answered 403") || string(reg.Manifest("x/main", "prod")) != string(theOther) {
		t.Errorf("got %v", err)
	}
}

// The transport is the real one: it speaks HTTP/2 with TLS and checks the
// certificate. A large blob arrives whole.
func TestTLS(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	protocol := ""
	h := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		protocol = q.Proto
		reg.ServeHTTP(w, q)
	})
	other, _ := registrytest.NewCertificate(t)
	n.Serve("registry.test:443", n.Trusted, h)
	n.Serve("other.test:5000", other, h)
	n.Serve("plain.test:443", nil, h)
	n.Serve("registry.example:443", n.Trusted, h)
	n.Serve("broken.test:443", &tls.Certificate{Certificate: [][]byte{{1}}, PrivateKey: n.Trusted.PrivateKey}, h)
	n.ServeTLS("old.test:443", &tls.Config{Certificates: []tls.Certificate{*n.Trusted}, MaxVersion: tls.VersionTLS11}, h)
	large := []byte(strings.Repeat("0123456789", 300000))
	if err := open(t, "registry.test/x/main").PushBlob(context.Background(), "text/plain", large); err != nil || protocol != "HTTP/2.0" || len(reg.Blob("x/main", registry.Digest(large))) != len(large) {
		t.Errorf("%s: %v", protocol, err)
	}
	for name, want := range map[string]string{
		"other.test:5000/x/main":    "the certificate of the registry is not trusted: its authority is unknown",
		"registry.example/x/main":   "the certificate of the registry is not trusted: it is not valid for registry.example",
		"broken.test/x/main":        "the TLS connection to the registry failed",
		"old.test/x/main":           "the registry refuses the connection: tls: protocol version not supported",
		"plain.test/x/main":         "the registry does not speak TLS",
		"registry.test:444/x/main":  "the registry refuses the connection",
		"registry.invalid/x/main":   "no such host: registry.invalid",
		"localhost.invalid:80/main": "no such host: localhost.invalid",
	} {
		r := open(t, name)
		if _, err := getManifest(context.Background(), r); err == nil || r.Reason(err) != want || len(n.Waits()) > 0 {
			t.Errorf("%s: got %q (%v) after %v, want %q", name, r.Reason(err), err, n.Waits(), want)
		}
	}
}

// Only a registry on this machine is contacted without TLS, and only such a
// one may name others there.
func TestPlain(t *testing.T) {
	for _, c := range []struct {
		name  string
		fault fault
		want  string
	}{
		{"localhost:5000/main", nil, "old"},
		{"127.0.0.2:5000/main", nil, "old"},
		{"localhost:5000/main", bearer("http://127.0.0.1:5001/token"), "old"},
		{"localhost:5000/main", bearer("http://auth.test/token"), "the registry sends the request to an address without TLS"},
		{"localhost:5000/main", location(307, "http://localhost:5001/manifest"), "old"},
		{"localhost:5000/main", location(307, "http://storage.test/manifest"), "the registry sends the request to an address without TLS"},
		{"localhost:5000/main", location(307, "http://10.0.0.5/manifest"), "the registry sends the request to an address without TLS"},
		{"localhost:5000/main", location(307, "http://[::1]:5001/manifest"), "the registry sends the request to an address without TLS"},
		{"localhost/main", nil, "old"},
		{"10.0.0.5:5000/main", nil, "the registry does not speak TLS"},
		{"0.0.0.0:5000/main", nil, "the registry does not speak TLS"},
		{"registry.test/main", nil, "the registry does not speak TLS"},
	} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("main", "prod", mediaType, []byte("old"))
		host, _, _ := strings.Cut(c.name, "/")
		if !strings.Contains(host, ":") {
			host += map[bool]string{true: ":80", false: ":443"}[host == "localhost"]
		}
		n.Serve(host, nil, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if c.fault == nil || !c.fault(w, q, 1) {
				reg.ServeHTTP(w, q)
			}
		}))
		other := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/token" {
				fmt.Fprint(w, `{"token":"A"}`)
				return
			}
			w.Header().Set("Content-Type", mediaType)
			w.Write([]byte("old"))
		})
		n.Serve("127.0.0.1:5001", nil, other)
		n.Serve("localhost:5001", nil, other)
		n.Serve("[::1]:5001", nil, other)
		n.Serve("auth.test:80", nil, other)
		n.Serve("storage.test:80", nil, other)
		r := open(t, c.name)
		got, err := getManifest(context.Background(), r)
		if err != nil {
			got = r.Reason(err)
		}
		if got != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.name, got, err, c.want)
		}
	}
}

// The end of the run ends a request, and no wait is longer than the run.
func TestTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := registrytest.NewNet(t)
		n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() }))
		r := open(t, "registry.test/x/main")
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
		defer cancel()
		start := time.Now()
		if _, err := move(ctx, r); err == nil || r.Reason(err) != "the time limit is over" || !errors.As(err, new(*registry.UnsureError)) || len(n.Waits()) > 0 || time.Since(start) != 50*time.Second {
			t.Errorf("got %v after %v and %v", err, time.Since(start), n.Waits())
		}

		ctx, cancel = context.WithCancel(t.Context())
		cancel()
		if _, err := getManifest(ctx, r); err == nil || r.Reason(err) != "the run was canceled" || len(n.Waits()) > 0 {
			t.Errorf("got %v after %v", err, n.Waits())
		}
	})
}

// An answer can arrive before net/http knows that its request was sent.
func TestSlowWrite(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	n.Serve("registry.test:443", n.Trusted, counted(on("PUT", status(403, 99)), reg))
	dial := registry.Testing.Dial
	registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		return slow{c}, err
	}
	r := open(t, "registry.test/x/main")
	for range 20 {
		if _, err := set(context.Background(), r); err == nil || errors.As(err, new(*registry.UnsureError)) {
			t.Fatalf("got %v", err)
		}
	}
}

// slow is a connection that says late that it has written.
type slow struct{ net.Conn }

func (s slow) Write(p []byte) (int, error) {
	n, err := s.Conn.Write(p)
	time.Sleep(2 * time.Millisecond)
	return n, err
}

// A token that runs out between the two requests of an upload.
func TestTokenRunsOut(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	tokens := 0
	n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tokens++
		fmt.Fprintf(w, `{"token":"T%d"}`, tokens)
	}))
	var used []string
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		token := strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer ")
		used = append(used, q.Method+" "+token)
		if token == "" || q.Method == http.MethodPut && token == "T1" {
			io.Copy(io.Discard, q.Body)
			status(401, 99, "WWW-Authenticate", `Bearer realm="https://auth.test/token",service="reg",error="invalid_token"`)(w, q, 1)
			return
		}
		reg.ServeHTTP(w, q)
	}))
	want := []string{"HEAD ", "HEAD T1", "POST T1", "PUT T1", "PUT T2"}
	if _, err := pushBlob(context.Background(), open(t, "registry.test/x/main")); err != nil || !slices.Equal(used, want) || len(n.Waits()) > 0 || reg.Blob("x/main", registry.Digest(content)) == nil {
		t.Errorf("got %v with %q", err, used)
	}
}

// Of the logins that a registry names, gwr takes the one that can work.
func TestLogins(t *testing.T) {
	const basic, token = `Basic realm="x"`, `Bearer realm="https://auth.test/token",service="reg"`
	for _, c := range []struct {
		headers []string
		entry   string
		want    string
	}{
		{[]string{basic, token}, "", "old"},
		{[]string{basic + ", " + token}, "", "old"},
		{[]string{token + ", " + basic}, "", "old"},
		{[]string{basic, token}, `"identitytoken":"R"`, "old"},
		{[]string{basic, token}, `"registrytoken":"A"`, "old"},
		{[]string{basic}, `"registrytoken":"A"`, "the registry asks for a password; the entry for registry.test in <file> has no user name with a password"},
		{[]string{basic, "Negotiate"}, "", "the registry asks for a password; <file> has no credentials for registry.test"},
		{[]string{`Negotiate realm="a\", b", ` + token}, "", "old"},
		{[]string{`Bearer realm="https://auth.test/token",service="reg",scope="aws"`}, "", "old"},
		{[]string{`Negotiate realm="x, Basic y"`}, `"username":"u","password":"p"`, "the registry answered 401 SOME_CODE and names no login that gwr knows"},
	} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, counted(login(c.headers...), reg))
		n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"access_token":"A"}`) }))
		r, file := withEntry(t, "registry.test/x/main", c.entry)
		got, err := getManifest(context.Background(), r)
		if err != nil {
			got = strings.ReplaceAll(r.Reason(err), file, "<file>")
		}
		if got != c.want {
			t.Errorf("%q with %s: got %q (%v), want %q", c.headers, c.entry, got, err, c.want)
		}
	}
}

// withEntry opens a repository with an entry for its host, "" for none, and
// returns the file with it.
func withEntry(t *testing.T, name, entry string) (*registry.Repository, string) {
	t.Helper()
	host, _, _ := strings.Cut(name, "/")
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(fmt.Sprintf(`{"auths":{%q:{%s}}}`, host, entry)), 0o600); err != nil {
		t.Fatal(err)
	}
	cred, err := registry.ReadCredentials(file, host)
	if err != nil {
		t.Fatal(err)
	}
	r, err := registry.Open(name, cred)
	if err != nil {
		t.Fatal(err)
	}
	return r, file
}

// What answers is no registry, or none that speaks HTTP.
func TestGarbage(t *testing.T) {
	for answer, waits := range map[string]int{
		// These look like an answer that is cut within a line.
		"SSH-2.0-OpenSSH_9.9\r\n":                   5,
		"HTTP/1.1 two hundred\r\n\r\n":              5,
		"HTTP/1.1 200 OK\r\n" + marker + "\r\n\r\n": 5,

		"HTTP/1.1 200 OK\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\nab": 0,
		"HTTP/1.1 200 OK\r\nContent-Length: x\r\n\r\nab":                      0,
		"HTTP/1.1 200 OK\r\nX: " + strings.Repeat("x", 11<<20) + "\r\n\r\n":   0,
	} {
		n := registrytest.NewNet(t)
		registry.Testing.Dial = func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				server.Read(make([]byte, 4096))
				io.WriteString(server, answer)
				server.Close()
			}()
			return client, nil
		}
		r := open(t, "localhost:5000/main")
		if _, err := getManifest(context.Background(), r); err == nil || r.Reason(err) != "the registry sent an answer that is not valid" || len(n.Waits()) != waits {
			t.Errorf("%.40q: got %v after %v", answer, err, n.Waits())
		}
	}
}

// An answer that ends within a line of its header is no answer: the step is
// repeated, and a tag is looked up first.
func TestCut(t *testing.T) {
	for _, answer := range []string{"HT", "HTTP/1.1 20", "HTTP/1.1 200 OK\r\nContent-Ty", "HTTP/1.1 200 OK\r\nContent-Length: 3\r\nDocker-Con"} {
		for name, step := range map[string]func(context.Context, *registry.Repository) (string, error){"GET": getManifest, "PUT": move} {
			n, reg := registrytest.NewNet(t), registrytest.New()
			reg.Put("x/main", "prod", mediaType, theOther)
			n.Serve("localhost:5000", nil, counted(func(w http.ResponseWriter, q *http.Request, n int) bool {
				if n > 1 {
					return false
				}
				reg.ServeHTTP(httptest.NewRecorder(), q)
				c, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return true
				}
				io.WriteString(c, answer)
				c.Close()
				return true
			}, reg))
			if _, err := step(context.Background(), open(t, "localhost:5000/x/main")); err != nil || len(n.Waits()) != 1 {
				t.Errorf("%s, %q: %v after %v", name, answer, err, n.Waits())
			}
			if got, want := reg.Requests(), []string{name + " x/main/manifests/prod", "GET x/main/manifests/prod"}; !slices.Equal(got, want) {
				t.Errorf("%s, %q: requests %q", name, answer, got)
			}
		}
	}
}

// An answer that is too long is not read to its end.
func TestEndless(t *testing.T) {
	n, sent := registrytest.NewNet(t), new(atomic.Int64)
	done := make(chan struct{})
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defer close(done)
		w.Header().Set("Content-Type", mediaType)
		for sent.Load() < 1<<30 {
			m, err := w.Write(make([]byte, 1<<16))
			if err != nil {
				return
			}
			sent.Add(int64(m))
		}
	}))
	r := open(t, "registry.test/x/main")
	if _, err := getManifest(context.Background(), r); err != registry.ErrLimit {
		t.Errorf("got %v", err)
	}
	if <-done; sent.Load() > 32<<20 {
		t.Errorf("the registry sent %d bytes", sent.Load())
	}
}

// The real waits, by an artificial clock.
func TestWaits(t *testing.T) {
	for _, c := range []struct {
		limit, takes time.Duration
		want         string
	}{
		{0, time.Minute, "old"},
		{61 * time.Second, time.Minute, "old"},
		{59 * time.Second, 0, "the registry answered 503 SOME_CODE"},
	} {
		synctest.Test(t, func(t *testing.T) {
			n, reg := registrytest.NewNet(t), registrytest.New()
			registry.Testing.Sleep = nil
			reg.Put("x/main", "prod", mediaType, []byte("old"))
			n.Serve("registry.test:443", n.Trusted, counted(status(503, 1, "Retry-After", "60"), reg))
			ctx, cancel := context.WithCancel(t.Context())
			if c.limit > 0 {
				ctx, cancel = context.WithTimeout(t.Context(), c.limit)
			}
			defer cancel()
			start, r := time.Now(), open(t, "registry.test/x/main")
			got, err := getManifest(ctx, r)
			if err != nil {
				got = r.Reason(err)
			}
			if got != c.want || time.Since(start) != c.takes {
				t.Errorf("limit %v: got %q after %v, want %q after %v", c.limit, got, time.Since(start), c.want, c.takes)
			}
		})
	}
}

// What does not move ends after a minute and is tried again, on another
// connection. The clock is an artificial one.
func TestIdle(t *testing.T) {
	large := []byte(strings.Repeat("0123456789", 1000000))
	stop := func(w http.ResponseWriter, q *http.Request) {
		w.(http.Flusher).Flush()
		<-q.Context().Done()
	}
	for _, c := range []struct {
		name  string
		step  func(context.Context, *registry.Repository) (string, error)
		fault func(w http.ResponseWriter, q *http.Request) // of the first request
		takes time.Duration
	}{
		{"no answer", getManifest, func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() }, time.Minute},
		{"the beginning of an answer", getManifest, func(w http.ResponseWriter, q *http.Request) {
			w.Header().Set("Content-Type", mediaType)
			w.Header().Set("Content-Length", "3")
			fmt.Fprint(w, "o")
			stop(w, q)
		}, time.Minute},
		{"the beginning of an error", getManifest, func(w http.ResponseWriter, q *http.Request) {
			w.WriteHeader(503)
			stop(w, q)
		}, time.Minute},
		{"a slow answer", getManifest, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", mediaType)
			for _, c := range "old" {
				time.Sleep(50 * time.Second)
				fmt.Fprint(w, string(c))
				w.(http.Flusher).Flush()
			}
		}, 150 * time.Second},
		{"a slow upload", func(ctx context.Context, r *registry.Repository) (string, error) {
			return "old", r.PushBlob(ctx, "text/plain", large)
		}, nil, 250 * time.Second},
		{"nobody reads the blob", func(ctx context.Context, r *registry.Repository) (string, error) {
			return "old", r.PushBlob(ctx, "text/plain", large)
		}, nil, time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, reg := registrytest.NewNet(t), registrytest.New()
				reg.Put("x/main", "prod", mediaType, []byte("old"))
				var done atomic.Bool
				n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
					switch {
					case done.Load():
					case c.fault != nil:
						done.Store(true)
						c.fault(w, q)
						return
					case q.Method == http.MethodPut && c.takes == time.Minute:
						done.Store(true)
						<-q.Context().Done()
						return
					case q.Method == http.MethodPut:
						data := make([]byte, len(large))
						for i := range 5 {
							time.Sleep(50 * time.Second)
							if _, err := io.ReadFull(q.Body, data[i*len(data)/5:(i+1)*len(data)/5]); err != nil {
								t.Error(err)
							}
						}
						q.Body = io.NopCloser(bytes.NewReader(data))
					}
					reg.ServeHTTP(w, q)
				}))
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
				defer cancel()
				start := time.Now()
				if got, err := c.step(ctx, open(t, "registry.test/x/main")); err != nil || got != "old" || time.Since(start) != c.takes {
					t.Errorf("got %q, %v after %v, want it after %v", got, err, time.Since(start), c.takes)
				}
			})
		})
	}
	t.Run("never an answer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := registrytest.NewNet(t)
			n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() }))
			start, r := time.Now(), open(t, "registry.test/x/main")
			if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != "the registry does not answer" || time.Since(start) != 6*time.Minute {
				t.Errorf("got %v after %v", err, time.Since(start))
			}
		})
	})
	t.Run("a certificate that has expired", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := registrytest.NewNet(t)
			n.Serve("registry.test:443", n.Trusted, registrytest.New())
			time.Sleep(2 * time.Hour)
			r := open(t, "registry.test/x/main")
			if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != "the certificate of the registry is not trusted: it has expired or is not valid yet" {
				t.Errorf("got %v", err)
			}
		})
	})
	t.Run("a dead connection", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n, reg := registrytest.NewNet(t), registrytest.New()
			reg.Put("x/main", "prod", mediaType, []byte("old"))
			n.Serve("registry.test:443", n.Trusted, reg)
			dial, dials := registry.Testing.Dial, 0
			dead := make(chan struct{})
			registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
				c, err := dial(ctx, network, address)
				if dials++; dials == 1 {
					return &mortal{Conn: c, dead: dead}, err
				}
				return c, err
			}
			r := open(t, "registry.test/x/main")
			for i := range 2 {
				if got, err := getManifest(t.Context(), r); err != nil || got != "old" || dials != i+1 {
					t.Errorf("got %q, %v over %d connections", got, err, dials)
				}
				if i == 0 {
					close(dead)
				}
			}
		})
	})
	t.Run("only dead connections", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := registrytest.NewNet(t)
			var last atomic.Pointer[mortal]
			n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
				close(last.Load().dead)
				<-q.Context().Done()
			}))
			dial := registry.Testing.Dial
			registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
				c, err := dial(ctx, network, address)
				m := &mortal{Conn: c, dead: make(chan struct{})}
				last.Store(m)
				return m, err
			}
			r := open(t, "registry.test/x/main")
			if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != "the registry does not answer" || len(n.Waits()) != 5 {
				t.Errorf("got %v after %v", err, n.Waits())
			}
		})
	})
	t.Run("a slow start of TLS", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n, reg := registrytest.NewNet(t), registrytest.New()
			reg.Put("x/main", "prod", mediaType, []byte("old"))
			slow := 29 * time.Second
			n.ServeTLS("registry.test:443", &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				time.Sleep(slow)
				return n.Trusted, nil
			}}, reg)
			if got, err := getManifest(t.Context(), open(t, "registry.test/x/main")); err != nil || got != "old" || len(n.Waits()) > 0 {
				t.Errorf("got %q, %v", got, err)
			}
			slow = 31 * time.Second
			r := open(t, "registry.test/x/main")
			if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != "the registry does not answer" || len(n.Waits()) != 5 {
				t.Errorf("got %v after %v", err, n.Waits())
			}
			time.Sleep(time.Minute) // for the last start
		})
	})
}

// mortal is a connection on which nothing arrives any more when it is dead, and
// that takes what is written as if it did.
type mortal struct {
	net.Conn
	dead chan struct{}
}

func (m *mortal) Write(p []byte) (int, error) {
	select {
	case <-m.dead:
		return len(p), nil
	default:
		return m.Conn.Write(p)
	}
}

// A date in Retry-After counts from now.
func TestRetryDate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, counted(status(429, 1, "Retry-After", time.Now().Add(20*time.Second).UTC().Format(http.TimeFormat)), reg))
		if got, err := getManifest(t.Context(), open(t, "registry.test/x/main")); err != nil || got != "old" || !slices.Equal(n.Waits(), []time.Duration{20 * time.Second}) {
			t.Errorf("got %q, %v after %v", got, err, n.Waits())
		}
	})
}

// A run asks for one token and sends it with every request after the first, also
// if the registry has another name for the scope.
func TestOneToken(t *testing.T) {
	for _, scope := range []string{"", `,scope="repository:x/main:pull"`, `,scope="aws"`} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		without, tokens := 0, 0
		n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if q.Header.Get("Authorization") != "Bearer A" {
				without++
				status(401, 99, "WWW-Authenticate", `Bearer realm="https://auth.test/token",service="reg"`+scope)(w, q, 1)
				return
			}
			reg.ServeHTTP(w, q)
		}))
		n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tokens++
			fmt.Fprint(w, `{"token":"A"}`)
		}))
		r := open(t, "registry.test/x/main")
		for _, step := range []func(context.Context, *registry.Repository) (string, error){pushBlob, set, move, getManifest, getBlob} {
			if _, err := step(context.Background(), r); err != nil {
				t.Error(err)
			}
		}
		if tokens != 1 || without != 1 {
			t.Errorf("%s: %d tokens, %d requests without one", scope, tokens, without)
		}
	}
}

// The number of a refused connection differs between systems.
func TestRefused(t *testing.T) {
	n := registrytest.NewNet(t)
	fails := func(op string, err error) {
		registry.Testing.Dial = func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: op, Net: "tcp", Err: err}
		}
	}
	for _, number := range []syscall.Errno{syscall.ECONNREFUSED, 10061} {
		fails("dial", os.NewSyscallError("connect", number))
		r := open(t, "registry.test/x/main")
		if _, err := move(context.Background(), r); err == nil || r.Reason(err) != "the registry refuses the connection" || errors.As(err, new(*registry.UnsureError)) || len(n.Waits()) > 0 {
			t.Errorf("%d: got %v after %v", number, err, n.Waits())
		}
	}
	for _, c := range []struct {
		op    string
		err   error
		want  string
		waits int // until then
	}{
		{"socks connect", errors.New("no acceptable authentication methods"), "the proxy does not open a connection", 0},
		{"dial", &net.DNSError{Err: "server misbehaving", Name: "registry.test", IsTemporary: true}, "the lookup of registry.test failed", 5},
		{"dial", os.NewSyscallError("connect", syscall.ENETUNREACH), "the connection to the registry failed: " + syscall.ENETUNREACH.Error(), 10},
	} {
		fails(c.op, c.err)
		r := open(t, "registry.test/x/main")
		if _, err := getManifest(context.Background(), r); err == nil || r.Reason(err) != c.want || len(n.Waits()) != c.waits {
			t.Errorf("got %v after %v, want %s", err, n.Waits(), c.want)
		}
	}
}

// Every connection goes through the proxy, and what it answers counts like an
// answer of the registry.
func TestProxy(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int // to CONNECT, 0 without a proxy at the address
		want   string
		waits  int
	}{
		{"a proxy", 200, "old", 0},
		{"a proxy that refuses", 407, "the proxy answered 407", 0},
		{"a busy proxy", 503, "the proxy answered 503", 5},
		{"no proxy", 0, "the proxy refuses the connection", 0},
	} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, reg)
		dial := registry.Testing.Dial
		registry.Testing.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy.test:3128"})
		registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "proxy.test:3128" {
				t.Errorf("%s: a connection to %s", c.name, address)
			}
			return dial(ctx, network, address)
		}
		if c.status != 0 {
			n.Serve("proxy.test:3128", nil, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if q.Method != http.MethodConnect || q.Host != "registry.test:443" || c.status != 200 {
					w.WriteHeader(c.status)
					return
				}
				to, err := dial(q.Context(), "tcp", q.Host)
				if err != nil {
					t.Error(err)
					return
				}
				from, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
				go io.Copy(to, from)
				go io.Copy(from, to)
			}))
		}
		r := open(t, "registry.test/x/main")
		got, err := getManifest(context.Background(), r)
		if err != nil {
			got = r.Reason(err)
		}
		if got != c.want || len(n.Waits()) != c.waits {
			t.Errorf("%s: got %q (%v) after %v, want %q", c.name, got, err, n.Waits(), c.want)
		}
	}
}

// A proxy can fail before it has opened a connection. That is neither the fault
// of the registry nor the end of the run.
func TestProxyFaults(t *testing.T) {
	silent := func(c net.Conn) { io.Copy(io.Discard, c) }
	says := func(answers ...string) func(net.Conn) {
		return func(c net.Conn) {
			for _, a := range answers {
				c.Read(make([]byte, 4096))
				io.WriteString(c, a)
			}
			c.Close()
		}
	}
	second := time.Second
	doubled := []time.Duration{second, 2 * second, 4 * second, 8 * second, 16 * second}
	for _, c := range []struct {
		name, scheme string
		proxy        func(net.Conn)
		want         string
		waits        []time.Duration
		takes        time.Duration
	}{
		{"silent", "socks5", silent, "the proxy does not answer", doubled, 6 * time.Minute},
		{"silent", "http", silent, "the proxy does not answer", doubled, 6 * time.Minute},
		{"silent", "https", silent, "the proxy does not answer", doubled, 3 * time.Minute},
		{"hangs up", "socks5", says(""), "the proxy closed the connection", doubled, 0},
		{"hangs up", "http", says(""), "the proxy closed the connection", doubled, 0},
		{"is cut within a line", "http", says("HTTP/1.1 200 OK\r\nVi"), "the proxy sent an answer that is not valid", doubled, 0},
		{"refuses", "socks5", says("\x05\xff"), "the proxy does not open a connection", nil, 0},
		{"finds no host", "socks5", says("\x05\x00", "\x05\x04\x00\x01\x00\x00\x00\x00\x00\x00"), "the proxy does not open a connection", nil, 0},
		{"asks to wait", "http", says("HTTP/1.1 429 Too Many Requests\r\nRetry-After: 30\r\n\r\n"), "the proxy answered 429", slices.Repeat([]time.Duration{30 * second}, 5), 0},
		{"opens a connection that ends", "socks5", says("\x05\x00", "\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00", ""), "the registry closed the connection", doubled, 0},
	} {
		t.Run(c.scheme+" "+c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := registrytest.NewNet(t)
				registry.Testing.Proxy = http.ProxyURL(&url.URL{Scheme: c.scheme, Host: "proxy.test:3128"})
				registry.Testing.Dial = func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go c.proxy(server)
					return client, nil
				}
				start, r := time.Now(), open(t, "registry.test/x/main")
				if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != c.want || !slices.Equal(n.Waits(), c.waits) || time.Since(start) != c.takes {
					t.Errorf("got %v after %v and the waits %v, want %q after %v", err, time.Since(start), n.Waits(), c.want, c.takes)
				}
			})
		})
	}
}

// A connection through a proxy lives longer than the time to open it.
func TestProxyStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, reg)
		p := newSocks(0)
		r := open(t, "registry.test/x/main")
		for range 3 {
			if got, err := getManifest(t.Context(), r); err != nil || got != "old" || p.dials.Load() != 1 {
				t.Errorf("got %q, %v over %d connections", got, err, p.dials.Load())
			}
			time.Sleep(50 * time.Second)
		}
	})
}

// serveOld serves without HTTP/2, so that two requests need two connections.
func serveOld(n *registrytest.Net, h http.HandlerFunc) {
	one := &tls.Config{Certificates: []tls.Certificate{*n.Trusted}, NextProtos: []string{"http/1.1"}}
	config := one.Clone()
	config.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) { return one, nil }
	n.ServeTLS("registry.test:443", config, h)
}

// A second connection is not needed after all, because the first one is free
// before the proxy has opened it. Its time limit must not stay for a request
// that uses it later.
func TestProxySpare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		serveOld(n, func(w http.ResponseWriter, q *http.Request) {
			time.Sleep(20 * time.Millisecond)
			reg.ServeHTTP(w, q)
		})
		p := newSocks(30 * time.Millisecond)
		r := open(t, "registry.test/x/main")
		both := func() {
			var wait sync.WaitGroup
			for i := range 2 {
				wait.Go(func() {
					time.Sleep(time.Duration(i) * time.Millisecond)
					if got, err := getManifest(t.Context(), r); err != nil || got != "old" {
						t.Errorf("got %q, %v", got, err)
					}
				})
			}
			wait.Wait()
		}
		if got, err := getManifest(t.Context(), r); err != nil || got != "old" {
			t.Errorf("got %q, %v", got, err)
		}
		both()
		time.Sleep(70 * time.Second)
		both()
		if p.dials.Load() != 2 {
			t.Errorf("%d connections", p.dials.Load())
		}
	})
}

// On a connection that is used again, a fault is one of the registry. If the
// registry has closed it and a new one is needed, it can be one of the proxy.
func TestProxyAgain(t *testing.T) {
	for answer, want := range map[string]string{
		"HTTP/1.1 200 OK\r\nContent-Length: x\r\n\r\n": "the registry sent an answer that is not valid",
		"": "the proxy refuses the connection",
	} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		p := newSocks(0)
		serveOld(n, func(w http.ResponseWriter, q *http.Request) {
			if !p.gone.Load() {
				reg.ServeHTTP(w, q)
				return
			}
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			io.WriteString(c, answer)
			c.Close()
		})
		r := open(t, "registry.test/x/main")
		if got, err := getManifest(t.Context(), r); err != nil || got != "old" {
			t.Errorf("got %q, %v", got, err)
		}
		p.gone.Store(true)
		if _, err := getManifest(t.Context(), r); err == nil || r.Reason(err) != want {
			t.Errorf("%q: got %v, want %s", answer, err, want)
		}
	}
}

// socks is a SOCKS proxy in front of registry.test.
type socks struct {
	dials atomic.Int32
	gone  atomic.Bool // refuses new connections
}

// newSocks puts a proxy there that takes a while for each of its answers.
func newSocks(takes time.Duration) *socks {
	p, dial := new(socks), registry.Testing.Dial
	registry.Testing.Proxy = http.ProxyURL(&url.URL{Scheme: "socks5", Host: "proxy.test:1080"})
	registry.Testing.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if p.gone.Load() {
			return dial(ctx, network, address)
		}
		p.dials.Add(1)
		to, err := dial(ctx, network, "registry.test:443")
		client, server := net.Pipe()
		go func() {
			for _, a := range []string{"\x05\x00", "\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00"} {
				server.Read(make([]byte, 4096))
				time.Sleep(takes)
				io.WriteString(server, a)
			}
			go func() { io.Copy(to, server); to.Close() }()
			io.Copy(server, to)
			server.Close()
		}()
		return client, err
	}
	return p
}

// There is a proxy, but not for this host.
func TestProxyForOthers(t *testing.T) {
	n, reg := registrytest.NewNet(t), registrytest.New()
	reg.Put("x/main", "prod", mediaType, []byte("old"))
	n.Serve("registry.test:443", n.Trusted, reg)
	registry.Testing.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	if got, err := getManifest(context.Background(), open(t, "registry.test/x/main")); err != nil || got != "old" {
		t.Errorf("got %q, %v", got, err)
	}
}

// A registry on this machine needs no proxy, but the token service that it names
// can.
func TestProxyOfOthers(t *testing.T) {
	t.Setenv("https_proxy", "")
	t.Setenv("HTTPS_PROXY", "http://a:"+marker+"%zz@proxy.test:3128")
	n := registrytest.NewNet(t)
	n.Serve("localhost:5000", nil, counted(bearer("https://auth.test/token"), registrytest.New()))
	n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("asked without the proxy") }))
	r := open(t, "localhost:5000/main")
	if _, err := getManifest(context.Background(), r); err == nil || r.Reason(err) != "HTTPS_PROXY is not the address of a proxy" || len(n.Waits()) > 0 {
		t.Errorf("got %v", err)
	}
}

// net/http ignores a proxy whose address it cannot read.
func TestProxyAddress(t *testing.T) {
	if _, err := registry.Open("registry.test", nil); err == nil {
		t.Error("a name without a path is accepted")
	}
	for _, c := range []struct {
		upper, lower, name, want string
	}{
		{"", "", "registry.test/a", ""},
		{"proxy.test:3128", "", "registry.test/a", ""},
		{"http://a:b@proxy.test:3128", "%zz", "registry.test/a", ""},
		{"http://a:" + marker + "%zz@proxy.test:3128", "", "registry.test/a", "HTTPS_PROXY is not the address of a proxy"},
		{"a:" + marker + "%zz@proxy.test:3128", "", "registry.test/a", "HTTPS_PROXY is not the address of a proxy"},
		{"", "%zz", "registry.test/a", "https_proxy is not the address of a proxy"},
		{"%zz", "", "localhost:5000/a", ""},
	} {
		t.Setenv("https_proxy", c.lower)
		t.Setenv("HTTPS_PROXY", c.upper)
		if runtime.GOOS == "windows" && c.lower != "" {
			continue // the two are one
		}
		got := ""
		if _, err := registry.Open(c.name, nil); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q, %q: got %q, want %q", c.upper, c.lower, got, c.want)
		}
	}
}

// A storage may name the compression of a layer as that of its answer, for those
// who accept one. net/http would unpack the layer then.
func TestCompression(t *testing.T) {
	var layer bytes.Buffer
	z := gzip.NewWriter(&layer)
	io.WriteString(z, "layer")
	z.Close()
	n := registrytest.NewNet(t)
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.Contains(q.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
		}
		w.Write(layer.Bytes())
	}))
	if got, err := open(t, "registry.test/x/main").Blob(context.Background(), registry.Digest(layer.Bytes()), 1000); err != nil || !bytes.Equal(got, layer.Bytes()) {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestCredentials(t *testing.T) {
	basic := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	entry := func(s string) string { return fmt.Sprintf(`{"auth":%q}`, basic(s)) }
	for _, c := range []struct {
		name, config string
		want         string // the login that the registry gets, or the reason or error
	}{
		{"the host", `{"auths":{"registry.test":` + entry("a:b") + `}}`, "a:b"},
		{"an address", `{"auths":{"https://registry.test/v2/":` + entry("a:b") + `}}`, "a:b"},
		{"an address without TLS", `{"auths":{"http://registry.test":` + entry("a:b") + `}}`, "a:b"},
		{"the host before an address", `{"auths":{"https://registry.test":` + entry("x:y") + `,"registry.test":` + entry("a:b") + `}}`, "a:b"},
		{"the first path", `{"auths":{"registry.test/z":` + entry("x:y") + `,"registry.test/other":` + entry("a:b") + `}}`, "a:b"},
		{"another port", `{"auths":{"registry.test:5000":` + entry("a:b") + `}}`, "the registry asks for a password; <file> has no credentials for registry.test"},
		{"a longer host", `{"auths":{"registry.test.example":` + entry("a:b") + `}}`, "the registry asks for a password; <file> has no credentials for registry.test"},
		{"no password", `{"auths":{"registry.test":{"username":"a"}}}`, "the registry asks for a password; the entry for registry.test in <file> has no user name with a password"},
		{"an empty password", `{"auths":{"registry.test":` + entry("a:") + `}}`, "the registry asks for a password; the entry for registry.test in <file> has no user name with a password"},
		{"no user name", `{"auths":{"registry.test":` + entry(":b") + `}}`, "the registry asks for a password; the entry for registry.test in <file> has no user name with a password"},
		{"a token but no password", `{"auths":{"registry.test":{"identitytoken":"R"}}}`, "the registry asks for a password; the entry for registry.test in <file> has no user name with a password"},
		{"username and password", `{"auths":{"registry.test":{"username":"a","password":"b:c"}}}`, "a:b:c"},
		{"zeros behind the password", `{"auths":{"registry.test":` + entry("a:b\x00\x00") + `}}`, "a:b"},
		{"no file", "", "the registry asks for a password; <file> has no credentials for registry.test"},
		{"a store", `{"auths":{"registry.test":{}},"credsStore":"desktop"}`, "the registry asks for a password; <file> has no credentials for registry.test but names a credential helper, and gwr starts no program"},
		{"a helper", `{"credHelpers":{"registry.test":"ecr-login"}}`, "the registry asks for a password; <file> has no credentials for registry.test but names a credential helper, and gwr starts no program"},
		{"a helper for another host", `{"credHelpers":{"other.test":"ecr-login"}}`, "the registry asks for a password; <file> has no credentials for registry.test"},
		{"more fields", `{"HttpHeaders":{"X":"y"},"auths":{"registry.test":{"email":"x","auth":"` + basic("a:b") + `"}}}`, "a:b"},
		{"no colon", `{"auths":{"registry.test":` + entry(marker) + `}}`, "error: the entry for registry.test has no valid auth"},
		{"a token that no header can hold", `{"auths":{"registry.test":{"registrytoken":"` + marker + `\n"}}}`, "error: the entry for registry.test has no valid registrytoken"},
		{"no base64", `{"auths":{"registry.test":{"auth":"%` + marker + `"}}}`, "error: the entry for registry.test has no valid auth"},
		{"no JSON", `{"auths":` + marker, "error: it is no valid configuration of Docker"},
		{"another type", `{"auths":["` + marker + `"]}`, "error: it is no valid configuration of Docker"},
	} {
		file := filepath.Join(t.TempDir(), "config.json")
		if c.config != "" {
			if err := os.WriteFile(file, []byte(c.config), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := ""
		if cred, err := registry.ReadCredentials(file, "registry.test"); err != nil {
			got = "error: " + err.Error()
		} else {
			n := registrytest.NewNet(t)
			n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				user, password, ok := q.BasicAuth()
				if !ok {
					status(401, 9, "WWW-Authenticate", `Basic realm="x"`)(w, q, 1)
					return
				}
				got = user + ":" + password
				registrytest.Fail(w, 404, "MANIFEST_UNKNOWN")
			}))
			r, err := registry.Open("registry.test/x/main", cred)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := getManifest(context.Background(), r); err != registry.ErrNotFound {
				got = strings.ReplaceAll(r.Reason(err), file, "<file>")
			}
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The tokens in the file: one for the registry itself, and one that the token
// service takes in exchange for such a one.
func TestTokens(t *testing.T) {
	for _, c := range []struct{ entry, answer, want, method, body string }{
		{`"registrytoken":"A"`, "", "old", "", ""},
		{`"auth":"eDo=","identitytoken":"R"`, `{"access_token":"A"}`, "old", "POST", "client_id=gwr&grant_type=refresh_token&refresh_token=R&scope=repository%3Ax%2Fmain%3Apull%2Cpush&service=reg"},
		// OAuth knows no field token.
		{`"auth":"eDo=","identitytoken":"R"`, `{"token":"A"}`, "the token service auth.test sent an answer that is not valid", "POST", "client_id=gwr&grant_type=refresh_token&refresh_token=R&scope=repository%3Ax%2Fmain%3Apull%2Cpush&service=reg"},
	} {
		n, reg := registrytest.NewNet(t), registrytest.New()
		reg.Put("x/main", "prod", mediaType, []byte("old"))
		n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if !bearer("https://auth.test/token")(w, q, 1) {
				reg.ServeHTTP(w, q)
			}
		}))
		method, body := "", ""
		n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			data, _ := io.ReadAll(q.Body)
			method, body = q.Method, string(data)
			fmt.Fprint(w, c.answer)
		}))
		file := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(file, []byte(`{"auths":{"registry.test":{`+c.entry+`}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cred, err := registry.ReadCredentials(file, "registry.test")
		if err != nil {
			t.Fatal(err)
		}
		r, err := registry.Open("registry.test/x/main", cred)
		if err != nil {
			t.Fatal(err)
		}
		got, err := getManifest(context.Background(), r)
		if err != nil {
			got = r.Reason(err)
		}
		if got != c.want || method != c.method || body != c.body {
			t.Errorf("%s: got %q, %v; the token service got %s %s", c.entry, got, err, method, body)
		}
	}
}

// A token service does not send the token of the user on.
func TestTokenElsewhere(t *testing.T) {
	n := registrytest.NewNet(t)
	n.Serve("registry.test:443", n.Trusted, counted(bearer("https://auth.test/token"), registrytest.New()))
	asked := 0
	n.Serve("auth.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		asked++
		location(307, "https://storage.test/token")(w, q, 1)
	}))
	n.Serve("storage.test:443", n.Trusted, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("another host was asked") }))
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"auths":{"registry.test":{"identitytoken":"`+marker+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cred, err := registry.ReadCredentials(file, "registry.test")
	if err != nil {
		t.Fatal(err)
	}
	r, err := registry.Open("registry.test/x/main", cred)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := getManifest(context.Background(), r); err == nil || r.Reason(err) != "the token service auth.test sends the login to another address" || asked != 1 || len(n.Waits()) > 0 {
		t.Errorf("got %v after %d requests", err, asked)
	}
}

func TestDefaultFile(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("USERPROFILE", "/home/x")
	t.Setenv("DOCKER_CONFIG", "")
	if got := registry.DefaultFile(); got != filepath.Join("/home/x", ".docker", "config.json") {
		t.Errorf("got %q", got)
	}
	t.Setenv("DOCKER_CONFIG", "d")
	if got := registry.DefaultFile(); got != filepath.Join("d", "config.json") {
		t.Errorf("got %q", got)
	}
	t.Setenv("DOCKER_CONFIG", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if got := registry.DefaultFile(); got != "" {
		t.Errorf("got %q", got)
	}
	n := registrytest.NewNet(t)
	n.Serve("registry.test:443", n.Trusted, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		status(401, 9, "WWW-Authenticate", `Basic realm="x"`)(w, q, 1)
	}))
	cred, err := registry.ReadCredentials("", "registry.test")
	if err != nil {
		t.Fatal(err)
	}
	r, err := registry.Open("registry.test/x/main", cred)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := getManifest(context.Background(), r); r.Reason(err) != "the registry asks for a password; there are no credentials, because neither DOCKER_CONFIG nor a home directory is set" {
		t.Errorf("got %q", r.Reason(err))
	}
}

func TestCredentialsUnreadable(t *testing.T) {
	dir := t.TempDir()
	if _, err := registry.ReadCredentials(dir, "registry.test"); err == nil || err.Error() != "not a regular file" {
		t.Errorf("a directory: got %v", err)
	}
	if os.Getuid() <= 0 {
		return // no permission is missing
	}
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file, []byte("{}"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ReadCredentials(file, "registry.test"); err == nil || err.Error() != "permission denied" {
		t.Errorf("a file without permission: got %v", err)
	}
}
