package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/registry"
)

// Testing replaces the network for tests. The agent sets none of it.
var Testing struct {
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// requestLimit is the time for one request.
const requestLimit = 10 * time.Second

// vault is a mount of the KV secrets engine, version 2.
type vault struct {
	client *http.Client
	base   *url.URL
	// data is the path below which the values lie.
	data                   string
	login, role, tokenFile string

	token string
	// renew is when two thirds of the time of the token have passed, zero if it
	// does not end.
	renew time.Time
	// again says that the agent has logged in after a 403 in this run.
	again bool
	// failed is what went wrong with a login of this run while the old token
	// still counts.
	failed *Error
}

func newVault(o Options) (*vault, error) {
	base, err := url.Parse(o.Address)
	if err != nil {
		return nil, errors.New("the address of the store is no URL") // err quotes it
	}
	roots, err := registry.Roots(o.CAs)
	if err != nil {
		return nil, err
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: roots}
	t.OnProxyConnectResponse = registry.ProxyAnswer
	if Testing.Dial != nil {
		t.Proxy, t.DialContext = registry.Testing.Proxy, Testing.Dial
	}
	mount, rest, below := strings.Cut(o.PathPrefix, "/")
	data := mount + "/data/"
	if below {
		data += rest + "/"
	}
	// net/http would send the token to wherever a redirect leads.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &vault{
		client: &http.Client{Transport: t, Timeout: requestLimit, CheckRedirect: stay},
		base:   base, data: data, login: "auth/" + o.Mount + "/login", role: o.Role, tokenFile: o.TokenFile,
	}, nil
}

// begin drops the connections of the last run: the node behind them can be dead,
// or no longer the active one, and only a new connection leads to another.
func (v *vault) begin() {
	v.again, v.failed = false, nil
	v.client.CloseIdleConnections()
}

func (v *vault) warning() *Error { return v.failed }

// answer is what Vault says to a login or to a read.
type answer struct {
	Auth *struct {
		Token string `json:"client_token"`
		TTL   int64  `json:"lease_duration"`
	} `json:"auth"`
	Errors *[]jsontext.Value `json:"errors"`
	Data   *struct {
		Data     jsontext.Value  `json:"data"`
		Metadata *jsontext.Value `json:"metadata"`
	} `json:"data"`
}

func (v *vault) get(ctx context.Context, k key) (value, *Error) {
	if v.token == "" || v.failed == nil && !v.renew.IsZero() && !time.Now().Before(v.renew) {
		if v.failed = v.newToken(ctx); v.failed != nil && v.token == "" {
			return value{}, v.failed
		}
	}
	x, status, err := v.read(ctx, k)
	if status == http.StatusForbidden && !v.again {
		// The token has ended before its time, or the role lacks the path.
		if err := v.newToken(ctx); err != nil {
			return value{}, err
		}
		v.again, v.failed = true, nil
		x, _, err = v.read(ctx, k)
	}
	return x, err
}

func (v *vault) read(ctx context.Context, k key) (value, int, *Error) {
	query := ""
	if k.version != 0 {
		query = "version=" + strconv.FormatInt(k.version, 10)
	}
	a, status, err := v.ask(ctx, http.MethodGet, v.data+k.path, query, nil)
	if err != nil {
		return value{}, status, err
	}
	known := a != nil && a.Data != nil && a.Data.Metadata != nil && a.Data.Metadata.Kind() == '{'
	switch {
	case status == http.StatusOK && a == nil:
		return malformed(tooLong), status, nil
	case status == http.StatusOK && known && a.Data.Data != nil:
		return object(a.Data.Data), status, nil
	case status == http.StatusNotFound && known:
		return value{missing: true, known: true}, status, nil
	case status == http.StatusNotFound && a != nil && a.Errors != nil && len(*a.Errors) == 0:
		return value{missing: true}, status, nil
	}
	text := "the store answered " + strconv.Itoa(status) + " for " + strconv.Quote(k.path)
	switch status {
	case http.StatusOK:
		text += ", which is no value of KV version 2"
	case http.StatusNotFound:
		text += ", which is not how Vault says that a value is missing; there may be no mount at the start of secretStore.pathPrefix"
	case http.StatusForbidden:
		text += "; the role " + strconv.Quote(v.role) + " must be allowed to read everything below secretStore.pathPrefix"
	}
	return value{}, status, failure("%s", text+redirect(status))
}

// redirect is what to do about a node that names another one.
func redirect(status int) string {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return "; the agent follows no redirect, so secretStore.address must lead to the active node"
	}
	return ""
}

// newToken logs in. Without an error, the token of before is gone.
func (v *vault) newToken(ctx context.Context) *Error {
	jwt, err := os.ReadFile(v.tokenFile)
	if err != nil {
		return failure("the token of the ServiceAccount cannot be read: %v", cause(err))
	}
	body, err := json.Marshal(struct {
		Role string `json:"role"`
		JWT  string `json:"jwt"`
	}{v.role, strings.TrimSpace(string(jwt))})
	if err != nil {
		return failure("the token of the ServiceAccount is not in UTF-8")
	}
	at := time.Now()
	old := v.token
	v.token = ""
	a, status, failed := v.ask(ctx, http.MethodPost, v.login, "", body)
	switch {
	case failed != nil:
	case status == http.StatusOK && a != nil && a.Auth != nil && a.Auth.Token != "":
		v.token, v.renew = a.Auth.Token, time.Time{}
		if a.Auth.TTL > 0 {
			v.renew = at.Add(time.Duration(a.Auth.TTL) * time.Second * 2 / 3)
		}
		return nil
	default:
		failed = failure("the store answered %d to the login at %s with the role %q%s", status, v.login, v.role, redirect(status))
	}
	v.token = old
	return failed
}

// ask sends one request. It returns no answer if that has more than 1 MiB, and an
// empty one if it is not of Vault. An error is a request without an answer, or a
// store that is busy.
func (v *vault) ask(ctx context.Context, method, path, query string, body []byte) (*answer, int, *Error) {
	segments := strings.Split("v1/"+path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	u := v.base.JoinPath(segments...)
	u.RawQuery = query
	q, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, 0, failure("the store cannot be asked for this path")
	}
	q.Header.Set("X-Vault-Request", "true")
	if v.token != "" {
		q.Header.Set("X-Vault-Token", v.token)
	}
	r, err := v.client.Do(q)
	if p := (*registry.ProxyError)(nil); errors.As(err, &p) {
		e := failure("%v", p)
		e.busy, e.After = p.Status == http.StatusTooManyRequests, p.After
		return nil, 0, e
	}
	if err != nil {
		return nil, 0, failure("%s", registry.Lost(ctx, "the secret store", err))
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxValue+1))
	if err != nil {
		return nil, 0, failure("%s", registry.Lost(ctx, "the secret store", err))
	}
	if after := registry.RetryAfter(r.Header.Get("Retry-After")); r.StatusCode == http.StatusTooManyRequests || r.StatusCode == http.StatusServiceUnavailable {
		e := failure("the store answered %d", r.StatusCode)
		e.busy, e.After = r.StatusCode == http.StatusTooManyRequests, max(after, 0)
		return nil, r.StatusCode, e
	}
	if len(data) > maxValue {
		return nil, r.StatusCode, nil
	}
	a := &answer{}
	if json.Unmarshal(data, a) != nil {
		a = &answer{}
	}
	return a, r.StatusCode, nil
}
