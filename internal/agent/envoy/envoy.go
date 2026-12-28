// Package envoy talks to Envoy's admin interface over its Unix socket (spec
// 004, Security, Admin socket). It calls /ready, /stats, /stats/prometheus,
// /server_info and /drain_listeners, and nothing else: /config_dump would show
// the configuration of the policies with its hashes.
package envoy

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Socket is where the bootstrap of the workload puts the admin interface.
const Socket = "/var/run/envoy/admin.sock"

// answerLimit is how long Envoy may take to begin an answer, and for the next
// part of a long one.
const answerLimit = 5 * time.Second

// maxStats is the longest answer of /stats that the client reads: a version and
// some counters for each of 10000 files.
const maxStats = 64 << 20

var (
	// ErrDown means that Envoy does not run: nobody listens on the socket, or
	// Envoy ended before its answer. Any other error means that Envoy may run
	// and does not answer as it should.
	ErrDown = errors.New("nobody listens on the admin socket of Envoy")
	// ErrSilent means that Envoy took the connection and does not answer. It may
	// still carry out what it was asked for.
	ErrSilent = errors.New("no answer of Envoy")
)

// Client is a client for the admin interface of one Envoy.
type Client struct {
	socket string
	http   *http.Client
	// Limit is answerLimit, which a test shortens.
	Limit time.Duration
}

// New returns a client for the socket with a path. It connects to nothing.
func New(socket string) *Client {
	return &Client{socket: socket, Limit: answerLimit, http: &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "unix", socket)
			},
			// Envoy compresses nothing, and /stats/prometheus is passed on.
			DisableCompression: true,
			// A connection that is kept would hide a restart of Envoy until the
			// next request, which would then fail.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Started returns when Envoy last started, to be compared only: Envoy makes its
// socket anew with every start. The uptime among the statistics is up to 5 s
// old. It fails if there is no socket.
func (c *Client) Started() (time.Time, error) {
	info, err := os.Stat(c.socket)
	if err != nil {
		return time.Time{}, ErrDown
	}
	return info.ModTime(), nil
}

// send returns an answer with the status 200, or 503 for /ready. The answer ends
// if Envoy sends nothing for a while.
func (c *Client) send(ctx context.Context, method, path, query string) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	idle := time.AfterFunc(c.Limit, func() { cancel(slow{c.Limit}) })
	end := func() { idle.Stop(); cancel(nil) }
	u := url.URL{Scheme: "http", Host: "envoy", Path: path, RawQuery: query}
	q, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		end()
		return nil, err
	}
	resp, err := c.http.Do(q)
	if err != nil {
		err = failed(ctx, path, err)
		end()
		return nil, err
	}
	idle.Stop()
	resp.Body = &body{resp.Body, ctx, path, idle, c.Limit, end}
	if resp.StatusCode != http.StatusOK && !(path == "/ready" && resp.StatusCode == http.StatusServiceUnavailable) {
		resp.Body.Close()
		return nil, fmt.Errorf("the answer of Envoy to %s is %d", path, resp.StatusCode)
	}
	return resp, nil
}

// slow ends a request in which nothing moves.
type slow struct{ limit time.Duration }

func (s slow) Error() string { return "no answer within " + s.limit.String() }

// failed puts an error of net/http into words. It quotes only the path.
func failed(ctx context.Context, path string, err error) error {
	idle, hangs := context.Cause(ctx).(slow)
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, fs.ErrNotExist),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		// net/http does not export the error for an end before the request.
		strings.Contains(err.Error(), "server closed idle connection"):
		return ErrDown
	case hangs:
		return fmt.Errorf("%w to %s within %s", ErrSilent, path, idle.limit)
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, fs.ErrPermission):
		return errors.New("the agent may not use the admin socket of Envoy")
	}
	return fmt.Errorf("the answer of Envoy to %s is no HTTP", path)
}

// body is the body of an answer.
type body struct {
	io.ReadCloser
	ctx  context.Context
	path string
	// idle ends the request after limit. It runs only while Envoy has to send
	// something, not while the reader takes its time.
	idle  *time.Timer
	limit time.Duration
	end   func()
}

func (b *body) Read(p []byte) (int, error) {
	b.idle.Reset(b.limit)
	n, err := b.ReadCloser.Read(p)
	b.idle.Stop()
	if err != nil && err != io.EOF {
		return n, failed(b.ctx, b.path, err)
	}
	return n, err
}

func (b *body) Close() error {
	defer b.end()
	return b.ReadCloser.Close()
}

// Ready reports whether Envoy's /ready answers 200, which it does only in the
// state LIVE.
func (c *Client) Ready(ctx context.Context) (bool, error) {
	resp, err := c.send(ctx, http.MethodGet, "/ready", "")
	if err != nil {
		return false, err
	}
	return resp.StatusCode == http.StatusOK, resp.Body.Close()
}

// Version asks for the version of Envoy, such as 1.40.2.
func (c *Client) Version(ctx context.Context) (string, error) {
	var answer struct {
		Version string `json:"version"`
	}
	if err := c.json(ctx, "/server_info", "", &answer); err != nil {
		return "", err
	}
	// <revision>/<version>/<status>/<build type>/<TLS library>
	parts := strings.Split(answer.Version, "/")
	if len(parts) != 5 {
		return "", errors.New("the answer of Envoy to /server_info has another form")
	}
	return parts[1], nil
}

// Stats are statistics by their names: counters and gauges, and texts such as
// version_text.
type Stats struct {
	Numbers map[string]uint64
	Texts   map[string]string
}

// Stats returns the statistics whose names match a regular expression. RE2 reads
// it, in Envoy.
func (c *Client) Stats(ctx context.Context, filter string) (Stats, error) {
	var answer struct {
		Stats []struct {
			// Histograms have no name.
			Name  string         `json:"name"`
			Value jsontext.Value `json:"value"`
		} `json:"stats"`
	}
	out := Stats{map[string]uint64{}, map[string]string{}}
	if err := c.json(ctx, "/stats", "format=json&filter="+url.QueryEscape(filter), &answer); err != nil {
		return out, err
	}
	for _, s := range answer.Stats {
		switch s.Value.Kind() {
		case '"':
			var text string
			if err := json.Unmarshal(s.Value, &text); err != nil {
				return out, err
			}
			out.Texts[s.Name] = text
		case '0':
			// A gauge is never negative, and 64 bits wide.
			n, err := strconv.ParseUint(string(s.Value), 10, 64)
			if err != nil {
				return out, fmt.Errorf("the statistic %s of Envoy is no whole number", s.Name)
			}
			out.Numbers[s.Name] = n
		}
	}
	return out, nil
}

func (c *Client) json(ctx context.Context, path, query string, v any) error {
	resp, err := c.send(ctx, http.MethodGet, path, query)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxStats+1))
	if err != nil {
		return err
	}
	if len(data) > maxStats || json.Unmarshal(data, v) != nil {
		return fmt.Errorf("the answer of Envoy to %s is no JSON that the agent knows", path)
	}
	return nil
}

// Prometheus returns Envoy's own metrics in the text format of Prometheus,
// without those that Envoy has not written since its start, and their content
// type.
func (c *Client) Prometheus(ctx context.Context) (io.ReadCloser, string, error) {
	resp, err := c.send(ctx, http.MethodGet, "/stats/prometheus", "usedonly")
	if err != nil {
		return nil, "", err
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

// Drain tells Envoy to drain its listeners and to stop them at the end of
// --drain-time-s.
func (c *Client) Drain(ctx context.Context) error {
	resp, err := c.send(ctx, http.MethodPost, "/drain_listeners", "graceful")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}
