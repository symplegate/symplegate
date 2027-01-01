package secrets

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/registry"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

const hashA, hashB = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// found and none are what Vault says about a value that is there and about a
// path where nothing is.
const (
	found = `{"data":{"data":{"sha256":"` + hashA + `"},"metadata":{"version":1}}}`
	none  = `{"errors":[]}`
)

// server stands in for Vault. A test changes its fields between two reads.
type server struct {
	// login answers a login, read a read; request is its address.
	login func(w http.ResponseWriter)
	read  func(w http.ResponseWriter, request string)
	log   []string
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Vault-Request") != "true" {
		http.Error(w, "no header", http.StatusTeapot)
		return
	}
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		s.log = append(s.log, "login "+r.URL.RequestURI()+" "+string(body))
		s.login(w)
		return
	}
	s.log = append(s.log, r.URL.RequestURI()+" "+r.Header.Get("X-Vault-Token"))
	s.read(w, r.URL.RequestURI())
}

func says(status int, body string, headers ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := 0; i < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func token(name string, seconds int) func(http.ResponseWriter) {
	return says(200, fmt.Sprintf(`{"auth":{"client_token":%q,"lease_duration":%d}}`, name, seconds))
}

// requests returns the requests since the last call.
func (s *server) requests() string {
	defer func() { s.log = nil }()
	return strings.Join(s.log, "\n")
}

// answers lets a read find what a map has for the end of its address, and
// nothing elsewhere.
func (s *server) answers(m map[string]func(http.ResponseWriter)) {
	s.read = func(w http.ResponseWriter, request string) {
		for end, f := range m {
			if strings.HasSuffix(request, end) {
				f(w)
				return
			}
		}
		says(404, none)(w)
	}
}

// open returns a reader for Vault and the server behind it.
func open(t *testing.T, change func(*Options)) (*Reader, *server) {
	t.Helper()
	n, s := registrytest.NewNet(t), &server{login: token("t1", 3600)}
	s.read = func(w http.ResponseWriter, _ string) { says(200, found)(w) }
	n.Serve("vault.test:8200", n.Trusted, s)
	Testing.Dial = registry.Testing.Dial
	t.Cleanup(func() { Testing.Dial = nil })
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("jwt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := Options{Type: "vault", Address: "https://vault.test:8200", Mount: "kubernetes", Role: "agent", PathPrefix: "kv/gateway", TokenFile: file}
	if change != nil {
		change(&o)
	}
	r, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.store.(*vault).client.CloseIdleConnections)
	return r, s
}

func client(path string) bundle.Credential {
	return bundle.Credential{ID: "client." + path, Path: path, Format: bundle.FormatHashes}
}

func pinned(path string, version int64) bundle.Credential {
	c := client(path)
	c.Version = &version
	return c
}

// result is what a value gives for a credential, in short.
func result(v Values, c bundle.Credential) string {
	content, _, f := v.Of(c)
	if f != nil {
		return f.Text
	}
	return fmt.Sprint(content)
}

func mustRead(t *testing.T, r *Reader, old Values, credentials ...bundle.Credential) Values {
	t.Helper()
	v, err := r.Read(t.Context(), credentials, old, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVaultReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		v := mustRead(t, r, nil, client("sales/app one"), client("sales/app one"), pinned("sales/app one", 13), client("sales/%2e?x=1#y"))
		if got := result(v, pinned("sales/app one", 13)); got != "["+hashA+"]" {
			t.Errorf("got %s", got)
		}
		const want = `login /v1/auth/kubernetes/login {"role":"agent","jwt":"jwt"}
/v1/kv/data/gateway/sales/app%20one t1
/v1/kv/data/gateway/sales/app%20one?version=13 t1
/v1/kv/data/gateway/sales/%252e%3Fx=1%23y t1`
		if got := s.requests(); got != want {
			t.Errorf("requests\n%s\nwant\n%s", got, want)
		}
		if r.Warning() != nil {
			t.Error(r.Warning())
		}
	})
}

// The mount alone can be the prefix, the address can have a path, and the login
// can lie elsewhere.
func TestVaultPlaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, func(o *Options) {
			o.PathPrefix, o.Mount, o.Address = "kv", "clusters/one", o.Address+"/proxy/"
		})
		mustRead(t, r, nil, client("a/b"))
		if got := s.requests(); got != `login /proxy/v1/auth/clusters/one/login {"role":"agent","jwt":"jwt"}`+"\n/proxy/v1/kv/data/a/b t1" {
			t.Errorf("requests\n%s", got)
		}
	})
}

// Only an explicit answer says that a value is missing (spec 004, Vault, Found
// or not).
func TestVaultAnswers(t *testing.T) {
	const deleted = `{"data":{"data":null,"metadata":{"deletion_time":"2026-01-01T00:00:00Z","destroyed":false}}}`
	for name, tt := range map[string]struct {
		answer func(http.ResponseWriter)
		// want is what the value says, or the error of the run.
		want string
		// known says that a deleted version is no unknown path.
		known bool
	}{
		"a value":              {says(200, found), "[" + hashA + "]", true},
		"with warnings":        {says(200, `{"warnings":["x"],`+found[1:]), "[" + hashA + "]", true},
		"nothing":              {says(404, none), `the value at "a" is missing`, false},
		"a deleted version":    {says(404, deleted), `the value at "a" is missing`, true},
		"no object":            {says(200, `{"data":{"data":"x","metadata":{}}}`), `the value at "a" is malformed: it is no JSON object in UTF-8`, true},
		"too long":             {says(200, `{"data":{"data":{"x":"`+strings.Repeat("x", maxValue)+`"},"metadata":{}}}`), `the value at "a" is malformed: it has more than 1 MiB`, true},
		"KV version 1":         {says(200, `{"data":{"sha256":"`+hashA+`"}}`), `the store answered 200 for "a", which is no value of KV version 2`, false},
		"a page":               {says(200, `<html>`), `the store answered 200 for "a", which is no value of KV version 2`, false},
		"no mount":             {says(404, `{"errors":["no handler for route"]}`), `the store answered 404 for "a", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix`, false},
		"the page of a proxy":  {says(404, `not found`), `the store answered 404 for "a", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix`, false},
		"an empty object":      {says(404, `{}`), `the store answered 404 for "a", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix`, false},
		"errors that are null": {says(404, `{"errors":null}`), `the store answered 404 for "a", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix`, false},
		"an empty list":        {says(500, none), `the store answered 500 for "a"`, false},
		"a broken value":       {says(500, found), `the store answered 500 for "a"`, false},
		"no value":             {says(200, `{"data":{"metadata":{}}}`), `the store answered 200 for "a", which is no value of KV version 2`, false},
		"no metadata":          {says(200, `{"data":{"data":{},"metadata":null}}`), `the store answered 200 for "a", which is no value of KV version 2`, false},
		"a long page":          {says(404, strings.Repeat("x", maxValue+1)), `the store answered 404 for "a", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix`, false},
		"a redirect":           {says(307, "", "Location", "https://elsewhere.test/"), `the store answered 307 for "a"; the agent follows no redirect, so secretStore.address must lead to the active node`, false},
		"sealed":               {says(503, `{"errors":["Vault is sealed"]}`), "the store answered 503", false},
		"broken":               {says(500, `{"errors":["hidden"]}`), `the store answered 500 for "a"`, false},
		"bad request":          {says(400, `{"errors":["hidden"]}`), `the store answered 400 for "a"`, false},
		"the end of it":        {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, "the secret store closed the connection", false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, s := open(t, nil)
				s.read = func(w http.ResponseWriter, _ string) { tt.answer(w) }
				got := ""
				v, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil)
				if err != nil {
					got = err.Text
				} else {
					got = result(v, client("a"))
				}
				if got != tt.want || err == nil && v[key{path: "a"}].known != tt.known {
					t.Errorf("got %s, %+v", got, v)
				}
				if err != nil && v != nil {
					t.Error("values besides the error")
				}
			})
		})
	}
}

// A token is used until two thirds of its time have passed.
func TestVaultToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		s.login = token("t1", 90)
		reads := func(want string) {
			t.Helper()
			mustRead(t, r, nil, client("a"))
			got := s.requests()
			got = strings.ReplaceAll(got, ` {"role":"agent","jwt":"jwt"}`, "")
			got = strings.NewReplacer("login /v1/auth/kubernetes/login", "login", "/v1/kv/data/gateway/a", "a").Replace(got)
			if got = strings.ReplaceAll(got, "\n", ", "); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		}
		reads("login, a t1")
		time.Sleep(time.Minute - 1)
		reads("a t1")
		time.Sleep(time.Nanosecond)
		s.login = token("t2", 90)
		reads("login, a t2")

		// A login that fails does no harm while the old token counts.
		time.Sleep(61 * time.Second)
		s.login = says(500, "hidden")
		reads("login, a t2")
		if w := r.Warning(); w == nil || w.Text != `the store answered 500 to the login at auth/kubernetes/login with the role "agent"` {
			t.Errorf("warning %v", w)
		}
		reads("login, a t2") // every run tries again
		s.login = token("t3", 0)
		reads("login, a t3")
		if r.Warning() != nil {
			t.Error("the warning stays")
		}
		time.Sleep(50 * time.Minute) // the certificate of the server lasts an hour
		reads("a t3")                // a token without an end
	})
}

// A login goes on with the old token, once in a run.
func TestVaultLoginOncePerRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		s.login = token("t1", 900)
		mustRead(t, r, nil, client("a"))
		time.Sleep(700 * time.Second)
		s.requests()
		s.login = says(500, "")
		mustRead(t, r, nil, client("a"), client("b"), client("c"))
		if n := strings.Count(s.requests(), "jwt\":"); n != 1 {
			t.Errorf("%d logins", n)
		}
	})
}

func TestVaultForbidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		mustRead(t, r, nil, client("a"))
		s.requests()

		// Somebody revoked the token.
		s.login = token("t2", 3600)
		s.read = func(w http.ResponseWriter, _ string) {
			if strings.HasSuffix(s.log[len(s.log)-1], " t1") {
				says(403, `{"errors":["permission denied"]}`)(w)
				return
			}
			says(200, found)(w)
		}
		if got := result(mustRead(t, r, nil, client("a"), client("b")), client("b")); got != "["+hashA+"]" {
			t.Error(got)
		}
		if got := s.requests(); strings.Count(got, "jwt\":") != 1 || strings.Count(got, "data") != 3 {
			t.Errorf("requests\n%s", got)
		}

		// The role lacks a path.
		s.answers(map[string]func(http.ResponseWriter){"/a": says(200, found), "/b": says(403, `{"errors":["permission denied"]}`)})
		v, err := r.Read(t.Context(), []bundle.Credential{client("a"), client("b"), client("c")}, nil, nil)
		if v != nil || err == nil || err.Text != `the store answered 403 for "b"; the role "agent" must be allowed to read everything below secretStore.pathPrefix` {
			t.Errorf("got %v, %v", v, err)
		}
		if got := s.requests(); strings.Count(got, "jwt\":") != 1 || strings.Count(got, "data") != 3 {
			t.Errorf("requests\n%s", got)
		}

		// The next login fails, too.
		s.login = says(403, "hidden")
		if _, err := r.Read(t.Context(), []bundle.Credential{client("b")}, nil, nil); err == nil || err.Text != `the store answered 403 to the login at auth/kubernetes/login with the role "agent"` {
			t.Errorf("got %v", err)
		}
	})
}

func TestVaultLoginFails(t *testing.T) {
	const refused = ` to the login at auth/kubernetes/login with the role "agent"`
	for name, tt := range map[string]struct {
		login func(http.ResponseWriter)
		want  string
	}{
		"an unknown role":  {says(400, `{"errors":["invalid role name \"hidden\""]}`), "the store answered 400" + refused},
		"no token":         {says(200, `{"auth":null}`), "the store answered 200" + refused},
		"an empty token":   {says(200, `{"auth":{"client_token":""}}`), "the store answered 200" + refused},
		"a page":           {says(200, `<html>`), "the store answered 200" + refused},
		"a long page":      {says(200, strings.Repeat("x", maxValue+1)), "the store answered 200" + refused},
		"a broken token":   {says(500, `{"auth":{"client_token":"t"}}`), "the store answered 500" + refused},
		"a redirect":       {says(307, "", "Location", "https://elsewhere.test/"), "the store answered 307" + refused + "; the agent follows no redirect, so secretStore.address must lead to the active node"},
		"sealed":           {says(503, ""), "the store answered 503"},
		"busy for minutes": {says(429, "", "Retry-After", "61"), "the store answered 429"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, s := open(t, nil)
				s.login = tt.login
				if v, err := r.Read(t.Context(), []bundle.Credential{client("a"), client("b")}, nil, nil); v != nil || err == nil || err.Text != tt.want {
					t.Errorf("got %v, %v", v, err)
				}
				if got := s.requests(); strings.Contains(got, "\n") {
					t.Errorf("requests\n%s", got)
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		r, _ := open(t, func(o *Options) { o.TokenFile += "x" })
		if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || err.Text != "the token of the ServiceAccount cannot be read: no such file or directory" {
			t.Errorf("got %v", err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, func(o *Options) { _ = os.WriteFile(o.TokenFile, []byte("\xff"), 0o600) })
		if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || err.Text != "the token of the ServiceAccount is not in UTF-8" || s.requests() != "" {
			t.Errorf("got %v", err)
		}
	})
}

// A 429 pauses a run and does not start it again.
func TestVaultBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		busy := 0 // answers to give
		after := ""
		s.read = func(w http.ResponseWriter, request string) {
			if busy > 0 && strings.HasSuffix(request, "/b") {
				busy--
				says(429, `{"errors":["request path: rate limit quota exceeded"]}`, "Retry-After", after)(w)
				return
			}
			says(200, found)(w)
		}
		run := func(name string, answers int, header string, took time.Duration, reads int, want string) {
			t.Helper()
			busy, after = answers, header
			start := time.Now()
			_, err := r.Read(t.Context(), []bundle.Credential{client("a"), client("b"), client("c")}, nil, nil)
			if got := time.Since(start); got != took {
				t.Errorf("%s: took %s, want %s", name, got, took)
			}
			if got := ""; err != nil && err.Text != want || err == nil && want != got {
				t.Errorf("%s: got %v, want %q", name, err, want)
			}
			if got := strings.Count(s.requests(), "data"); got != reads {
				t.Errorf("%s: %d reads, want %d", name, got, reads)
			}
			busy = 0
		}
		run("once", 1, "", time.Second, 4, "")
		run("four times", 4, "", 15*time.Second, 7, "")
		run("five times", 5, "", 15*time.Second, 6, "the store answered 429")
		run("with a wait", 1, "60", time.Minute, 4, "")
		run("with a short wait", 3, "2", 8*time.Second, 6, "")
		run("with a long wait", 1, "61", 0, 2, "the store answered 429")

		busy, after = 1, "61"
		if _, err := r.Read(t.Context(), []bundle.Credential{client("b")}, nil, nil); err == nil || err.After != 61*time.Second {
			t.Errorf("got %+v", err)
		}
		s.answers(map[string]func(http.ResponseWriter){"/b": says(503, "", "Retry-After", "7")})
		if _, err := r.Read(t.Context(), []bundle.Credential{client("b")}, nil, nil); err == nil || err.After != 7*time.Second || err.Text != "the store answered 503" {
			t.Errorf("got %+v", err)
		}

		// The login can be busy as well, and is tried again after it.
		s.requests()
		r2, s2 := open(t, nil)
		n := 0
		s2.login = func(w http.ResponseWriter) {
			if n++; n < 3 {
				says(429, "")(w)
				return
			}
			token("t", 60)(w)
		}
		start := time.Now()
		mustRead(t, r2, nil, client("a"))
		if got := time.Since(start); got != 3*time.Second || strings.Count(s2.requests(), "jwt\":") != 3 {
			t.Errorf("a busy login took %s", got)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		s2.read = func(w http.ResponseWriter, _ string) { says(429, "")(w) }
		if _, err := r2.Read(ctx, []bundle.Credential{client("a")}, nil, nil); err == nil || err.Text != "the time limit is over" {
			t.Errorf("got %v", err)
		}
	})
}

// A login that is due and gets 429 or 503 does not hold up the reads while the
// old token counts.
func TestVaultLoginBusy(t *testing.T) {
	for _, status := range []int{429, 503} {
		synctest.Test(t, func(t *testing.T) {
			r, s := open(t, nil)
			s.login = token("t1", 900)
			mustRead(t, r, nil, client("a"))
			s.requests()
			time.Sleep(700 * time.Second)
			s.login = says(status, "", "Retry-After", "120")
			start := time.Now()
			mustRead(t, r, nil, client("a"), client("b"))
			if got := s.requests(); strings.Count(got, "jwt\":") != 1 || strings.Count(got, " t1") != 2 || time.Since(start) != 0 {
				t.Errorf("after %s the requests\n%s", time.Since(start), got)
			}
			if w := r.Warning(); w == nil || w.Text != fmt.Sprintf("the store answered %d", status) {
				t.Errorf("warning %v", w)
			}
			// The error of a run is no warning besides.
			s.read = func(w http.ResponseWriter, _ string) { says(500, "")(w) }
			if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || r.Warning() != nil {
				t.Errorf("got %v and the warning %v", err, r.Warning())
			}
		})
	}
}

// A run can last longer than a token.
func TestVaultLongRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		logins, last := 0, time.Time{}
		s.login = func(w http.ResponseWriter) {
			logins, last = logins+1, time.Now()
			token("t", 60)(w)
		}
		n := 0
		s.read = func(w http.ResponseWriter, _ string) {
			if n++; n%2 == 1 {
				says(429, "", "Retry-After", "45")(w)
				return
			}
			if time.Since(last) >= time.Minute {
				says(403, "")(w)
				return
			}
			says(200, found)(w)
		}
		mustRead(t, r, nil, client("a"), client("b"), client("c"), client("d"), client("e"))
		if logins != 6 {
			t.Errorf("%d logins", logins)
		}
	})
}

// Every run opens a connection of its own, so that it reaches the node that took
// over from a dead one or from one that is no longer the active one.
func TestVaultConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _ := open(t, nil)
		dial, dials, dead := Testing.Dial, 0, make(chan struct{})
		r.store.(*vault).client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := dial(ctx, network, address)
			dials++
			return &registrytest.Mortal{Conn: c, Dead: dead}, err
		}
		mustRead(t, r, nil, client("a"), client("b"))
		close(dead)
		dead = make(chan struct{})
		start := time.Now()
		mustRead(t, r, nil, client("a"), client("b"))
		if dials != 2 || time.Since(start) != 0 {
			t.Errorf("%d connections, %s", dials, time.Since(start))
		}
	})
}

func TestVaultCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		mustRead(t, r, nil, client("a"))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		s.read = func(http.ResponseWriter, string) { cancel(); <-done }
		_, err := r.Read(ctx, []bundle.Credential{client("a")}, nil, nil)
		close(done)
		if err == nil || err.Text != "the run was canceled" {
			t.Errorf("got %v", err)
		}
	})
}

func TestVaultProxy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := registrytest.NewNet(t)
		registry.Testing.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy.test:3128"})
		Testing.Dial = registry.Testing.Dial
		defer func() { Testing.Dial = nil }()
		status, asked := 407, 0
		n.Serve("proxy.test:3128", nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			asked++
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		}))
		file := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(file, []byte("jwt"), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := Open(Options{Type: "vault", Address: "https://vault.test:8200", Mount: "kubernetes", Role: "agent", PathPrefix: "kv", TokenFile: file})
		if err != nil {
			t.Fatal(err)
		}
		for s, requests := range map[int]int{407: 1, 503: 1, 429: 5} {
			status, asked = s, 0
			if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || err.Text != fmt.Sprintf("the proxy answered %d", s) || err.After != 30*time.Second || asked != requests {
				t.Errorf("%d: got %+v after %d requests", s, err, asked)
			}
		}
	})
}

// The certificates of the configuration count besides those of the system.
func TestVaultCertificates(t *testing.T) {
	n, s := registrytest.NewNet(t), &server{login: token("t", 0)}
	s.answers(nil)
	own, _ := registrytest.NewCertificate(t)
	n.Serve("own.test:8200", own, s)
	Testing.Dial = registry.Testing.Dial
	t.Cleanup(func() { Testing.Dial = nil })
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, trusted := range []bool{false, true} {
		o := Options{Type: "vault", Address: "https://own.test:8200", Mount: "kubernetes", Role: "agent", PathPrefix: "kv", TokenFile: file}
		if trusted {
			o.CAs = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]})
		}
		r, err := Open(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); (err == nil) != trusted {
			t.Errorf("trusted %t: %v", trusted, err)
		}
	}
}

func TestVaultHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		mustRead(t, r, nil, client("a"))
		start, done := time.Now(), make(chan struct{})
		s.read = func(http.ResponseWriter, string) { <-done }
		_, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil)
		close(done)
		if took := time.Since(start); err == nil || err.Text != "the secret store does not answer" || took != 10*time.Second {
			t.Errorf("got %q after %s", err.Text, took)
		}
	})
}

func TestVaultConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for address, want := range map[string]string{
			"https://vault.test:1":       "the secret store refuses the connection",
			"https://vault.invalid:8200": "no such host: vault.invalid",
			"http://vault.test:8200":     "the store answered 400",
		} {
			r, _ := open(t, func(o *Options) { o.Address = address })
			if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || !strings.HasPrefix(err.Text, want) {
				t.Errorf("%s: got %v, want %s", address, err, want)
			}
		}
	})
	if _, err := Open(Options{Type: "vault", Address: "https://v", CAs: []byte("x")}); err == nil {
		t.Error("CA certificates that are none")
	}
	if _, err := Open(Options{Type: "vault", Address: "https://hidden:x"}); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Errorf("got %v", err)
	}
	if _, err := Open(Options{Type: "kubernetes"}); err == nil {
		t.Error("an unknown store")
	}
}

// A run asks for every path and version once, and not for a pinned version that
// is there already.
func TestVaultPinned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		s.answers(map[string]func(http.ResponseWriter){"/a": says(200, found), "/a?version=1": says(200, found), "/a?version=2": says(404, none), "/a?version=3": says(200, `{"data":{"data":"x","metadata":{}}}`)})
		all := []bundle.Credential{client("a"), pinned("a", 1), pinned("a", 2), pinned("a", 3)}
		old := mustRead(t, r, nil, all...)
		s.requests()
		s.read = func(w http.ResponseWriter, request string) {
			says(200, strings.ReplaceAll(found, hashA, hashB))(w)
		}
		v := mustRead(t, r, old, all...)
		if got := s.requests(); got != "/v1/kv/data/gateway/a t1\n/v1/kv/data/gateway/a?version=2 t1" {
			t.Errorf("requests\n%s", got)
		}
		var got []string
		for _, c := range all {
			got = append(got, result(v, c))
		}
		if want := []string{"[" + hashB + "]", "[" + hashA + "]", "[" + hashB + "]", `the version 3 of the value at "a" is malformed: it is no JSON object in UTF-8`}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// A wrong mount looks like a store in which nothing is.
func TestVaultKnowsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, s := open(t, nil)
		s.answers(nil)
		if got := result(mustRead(t, r, nil, client("a")), client("a")); got != `the value at "a" is missing` {
			t.Error(got)
		}
		if got := result(mustRead(t, r, nil, client("a"), pinned("a", 1)), client("a")); got != `the value at "a" is missing` {
			t.Error("one path is enough:", got)
		}
		v, err := r.Read(t.Context(), []bundle.Credential{client("b"), client("a"), client("a")}, nil, nil)
		if v != nil || err == nil || err.Text != `the store knows none of the 2 paths of the bundle, such as "a"; check secretStore.pathPrefix, and that a mount of Vault has KV version 2` {
			t.Errorf("got %v, %v", v, err)
		}
		// A value of before does not show that the store still knows it.
		all := []bundle.Credential{pinned("p", 1), client("a"), client("b")}
		s.answers(map[string]func(http.ResponseWriter){"/p?version=1": says(200, found)})
		old := mustRead(t, r, nil, all...)
		s.requests()
		v = mustRead(t, r, old, all...)
		if got := result(v, all[0]) + result(v, all[1]); got != "["+hashA+`]the value at "a" is missing` {
			t.Error(got)
		}
		if got := s.requests(); strings.Count(got, "\n") != 2 || !strings.HasSuffix(got, "/p?version=1 t1") {
			t.Errorf("requests\n%s", got)
		}
		s.answers(nil)
		if v, err := r.Read(t.Context(), all, old, nil); v != nil || err == nil || !strings.HasPrefix(err.Text, "the store knows none of the 3 paths of the bundle") {
			t.Errorf("got %v, %v", v, err)
		}
		s.answers(map[string]func(http.ResponseWriter){"/a": says(200, found)})
		if got := result(mustRead(t, r, old, all...), all[0]); got != "["+hashA+"]" {
			t.Error("a version that is known already:", got)
		}

		s.answers(map[string]func(http.ResponseWriter){"/b": says(404, `{"data":{"metadata":{}}}`)})
		if got := result(mustRead(t, r, nil, client("a"), client("b")), client("b")); got != `the value at "b" is missing` {
			t.Error(got)
		}
	})
}
