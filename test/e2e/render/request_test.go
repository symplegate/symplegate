package render_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// request is sent byte by byte as it stands here.
type request struct {
	method, host, path string // GET, invoices.example.com and / if empty
	headers            [][2]string
	body               []byte
}

// response is an answer, and the ID by which the logs and the backends know
// its request.
type response struct {
	id     string
	status int
	header http.Header
	body   []byte
}

// code returns the code of an answer in the uniform error format.
func (r response) code() string {
	var e struct{ Code string }
	_ = json.Unmarshal(r.body, &e)
	return e.Code
}

// requestID returns the ID that the gateway gave a request that it answered.
func (r response) requestID() string {
	var e struct{ RequestID string }
	_ = json.Unmarshal(r.body, &e)
	return e.RequestID
}

func (r response) String() string {
	return fmt.Sprintf("%d %.300s (%v)", r.status, r.body, r.header)
}

var requests atomic.Int64

// send sends a request over a connection of its own.
func (g *gateway) send(r request) response {
	g.t.Helper()
	out, err := g.try(r)
	if err != nil {
		g.t.Fatal(err)
	}
	return out
}

// try is send for tests in which the connection may break.
func (g *gateway) try(r request) (response, error) {
	c, err := g.connect()
	if err != nil {
		return response{}, err
	}
	defer c.Close()
	return c.do(r)
}

// burst sends n requests as fast as 50 connections can.
func (g *gateway) burst(n int, r request) []response {
	g.t.Helper()
	const connections = 50
	out, errs := make([]response, n), make([]error, connections)
	var next atomic.Int64
	var wait sync.WaitGroup
	for k := range min(n, connections) {
		wait.Go(func() {
			c, err := g.connect()
			for i := int(next.Add(1)); err == nil && i <= n; i = int(next.Add(1)) {
				out[i-1], err = c.do(r)
			}
			if errs[k] = err; c != nil {
				c.Close()
			}
		})
	}
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		g.t.Fatal(err)
	}
	return out
}

// during sends requests from 8 clients without a pause while something happens,
// and returns the answers.
func (g *gateway) during(r request, happens func()) []response {
	g.t.Helper()
	const clients = 8
	var stop atomic.Bool
	answers, errs := make([][]response, clients), make([]error, clients)
	var wait sync.WaitGroup
	for i := range clients {
		wait.Go(func() {
			c, err := g.connect()
			for err == nil && !stop.Load() {
				var answer response
				answer, err = c.do(r)
				answers[i] = append(answers[i], answer)
			}
			errs[i] = err
		})
	}
	defer stop.Store(true)
	time.Sleep(300 * time.Millisecond)
	happens()
	stop.Store(true)
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		g.t.Fatalf("a client lost its connection: %v", err)
	}
	return slices.Concat(answers...)
}

// connection is one of a client that sends its requests one after the other.
type connection struct {
	net.Conn
	in *bufio.Reader
}

func (g *gateway) connect() (*connection, error) {
	c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(g.port))
	if err != nil {
		return nil, err
	}
	return &connection{c, bufio.NewReader(c)}, nil
}

func (c *connection) do(r request) (response, error) {
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	out := response{id: fmt.Sprintf("t-%d", requests.Add(1))}
	// Envoy can answer and close before it has read the whole body.
	go func() { _, _ = c.Write(r.bytes(out.id)) }()
	answer, err := http.ReadResponse(c.in, &http.Request{Method: r.method})
	if err != nil {
		return out, err
	}
	defer answer.Body.Close()
	out.status, out.header = answer.StatusCode, answer.Header
	out.body, err = io.ReadAll(answer.Body)
	return out, err
}

func (r request) bytes(id string) []byte {
	or := func(s, empty string) string {
		if s == "" {
			return empty
		}
		return s
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nhost: %s\r\nx-correlation-id: %s\r\n", or(r.method, "GET"), or(r.path, "/"), or(r.host, "invoices.example.com"), id)
	for _, h := range r.headers {
		fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
	}
	if len(r.body) > 0 || r.method == "POST" {
		fmt.Fprintf(&b, "content-length: %d\r\n", len(r.body))
	}
	b.WriteString("\r\n")
	b.Write(r.body)
	return b.Bytes()
}

// expect compares the status and the code of an answer. An error of the
// gateway also names its status.
func (r response) expect(t *testing.T, what string, status int, code string) {
	t.Helper()
	var e struct{ Status int }
	_ = json.Unmarshal(r.body, &e)
	if r.status != status || r.code() != code || code != "" && e.Status != status {
		t.Errorf("%s: %v, want %d %s", what, r, status, code)
	}
}
