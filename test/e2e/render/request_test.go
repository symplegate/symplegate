package render_test

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// request is sent byte by byte as it stands here. It gets x-correlation-id
// and content-length unless its headers hold them.
type request struct {
	method, host, path string // GET, invoices.example.com and / if empty
	headers            [][2]string
	body               []byte
	// chunked sends the body in chunks, with trailer after the last one.
	chunked bool
	trailer [][2]string
	// expect100 sends the body only after 100 Continue.
	expect100 bool
	// pieces sends the body in so many parts, pace apart.
	pieces int
	pace   time.Duration
	// gate holds the body after its first 64 KiB until it is closed.
	gate <-chan struct{}
}

// response is an answer, and the ID by which the logs and the backends know
// its request.
type response struct {
	id     string
	status int
	header http.Header
	body   []byte
	// continued says that 100 Continue came before the answer.
	continued bool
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

// exchange is a request and its answer.
type exchange struct {
	sent request
	got  response
}

// traffic sends requests from clients without a pause, until the test calls
// stop, which returns what was sent and answered. next gives the n-th
// request of a client.
func (g *gateway) traffic(clients int, next func(client, n int) request) (stop func() []exchange) {
	g.t.Helper()
	var halt atomic.Bool
	sent, errs := make([][]exchange, clients), make([]error, clients)
	var wait sync.WaitGroup
	for i := range clients {
		wait.Go(func() {
			c, err := g.connect()
			for n := 0; err == nil && !halt.Load(); n++ {
				r := next(i, n)
				var answer response
				answer, err = c.do(r)
				sent[i] = append(sent[i], exchange{r, answer})
			}
			if c != nil {
				c.Close()
			}
			errs[i] = err
		})
	}
	return func() []exchange {
		g.t.Helper()
		halt.Store(true)
		wait.Wait()
		if err := errors.Join(errs...); err != nil {
			g.t.Fatalf("a client lost its connection: %v", err)
		}
		return slices.Concat(sent...)
	}
}

// parallel runs f for 0 to n-1 at once: every goroutine waits until all
// have started.
func parallel(n int, f func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(n)
	for i := range n {
		done.Go(func() {
			ready.Done()
			<-start
			f(i)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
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
	_ = c.SetDeadline(time.Now().Add(30*time.Second + time.Duration(r.pieces)*r.pace))
	out := response{id: r.id()}
	// Envoy can answer and close before it has read the whole body. With
	// expect100 the body waits for the word of the reader.
	proceed := make(chan bool, 1)
	go func() { _ = r.send(c, out.id, proceed) }()
	answer, err := http.ReadResponse(c.in, &http.Request{Method: r.method})
	if r.expect100 {
		out.continued = err == nil && answer.StatusCode == http.StatusContinue
		proceed <- out.continued
		if out.continued {
			answer, err = http.ReadResponse(c.in, &http.Request{Method: r.method})
		}
	}
	if err != nil {
		return out, err
	}
	defer answer.Body.Close()
	out.status, out.header = answer.StatusCode, answer.Header
	out.body, err = io.ReadAll(answer.Body)
	return out, err
}

// id returns the correlation ID of a request: its own, or a new one.
func (r request) id() string {
	if v, ok := r.header("x-correlation-id"); ok {
		return v
	}
	return fmt.Sprintf("t-%d", requests.Add(1))
}

// header returns the value of a header of the request.
func (r request) header(name string) (string, bool) {
	for _, h := range r.headers {
		if strings.EqualFold(h[0], name) {
			return h[1], true
		}
	}
	return "", false
}

// head returns the request line and the headers.
func (r request) head(id string) []byte {
	or := func(s, empty string) string {
		if s == "" {
			return empty
		}
		return s
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nhost: %s\r\n", or(r.method, "GET"), or(r.path, "/"), or(r.host, "invoices.example.com"))
	if _, ok := r.header("x-correlation-id"); !ok {
		fmt.Fprintf(&b, "x-correlation-id: %s\r\n", id)
	}
	for _, h := range r.headers {
		fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
	}
	_, length := r.header("content-length")
	_, encoding := r.header("transfer-encoding")
	switch {
	case r.chunked && !encoding:
		b.WriteString("transfer-encoding: chunked\r\n")
	case !r.chunked && !length && !encoding && (len(r.body) > 0 || r.method == "POST"):
		fmt.Fprintf(&b, "content-length: %d\r\n", len(r.body))
	}
	if r.expect100 {
		b.WriteString("expect: 100-continue\r\n")
	}
	b.WriteString("\r\n")
	return b.Bytes()
}

// bytes returns the whole request as it goes over the wire.
func (r request) bytes(id string) []byte {
	var b bytes.Buffer
	_ = r.send(&b, id, nil)
	return b.Bytes()
}

// send writes the request. The head and the body go out without a copy of
// the body. With expect100, the body follows only if proceed says so.
func (r request) send(w io.Writer, id string, proceed <-chan bool) error {
	if _, err := w.Write(r.head(id)); err != nil {
		return err
	}
	if r.expect100 && proceed != nil && !<-proceed {
		return nil
	}
	for i, p := range r.parts() {
		switch {
		case i > 0 && r.gate != nil:
			<-r.gate
		case i > 0:
			time.Sleep(r.pace)
		}
		out := net.Buffers{p}
		if r.chunked {
			out = net.Buffers{fmt.Appendf(nil, "%x\r\n", len(p)), p, []byte("\r\n")}
		}
		if _, err := out.WriteTo(w); err != nil {
			return err
		}
	}
	if !r.chunked {
		return nil
	}
	var end bytes.Buffer
	end.WriteString("0\r\n")
	for _, h := range r.trailer {
		fmt.Fprintf(&end, "%s: %s\r\n", h[0], h[1])
	}
	end.WriteString("\r\n")
	_, err := w.Write(end.Bytes())
	return err
}

// parts splits the body, without copying it: after its first 64 KiB for a
// gate, into pieces, or into chunks of 1 MiB. No part is empty.
func (r request) parts() [][]byte {
	size := 1 << 20
	switch {
	case r.gate != nil:
		size = 64 << 10
		if len(r.body) > size {
			return [][]byte{r.body[:size], r.body[size:]}
		}
	case r.pieces > 1:
		size = (len(r.body) + r.pieces - 1) / r.pieces
	case !r.chunked:
		size = len(r.body)
	}
	var out [][]byte
	for rest := r.body; len(rest) > 0; {
		n := min(size, len(rest))
		out, rest = append(out, rest[:n]), rest[n:]
	}
	return out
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

// The parts of an MTOM message, as in the tests of gwr-wsdl-validation: the
// boundary, the root with its Content-ID, and a part p1@x.
const (
	mtomBoundary = "part-boundary"
	mtomRoot     = "--" + mtomBoundary + "\r\nContent-Type: application/xop+xml; charset=UTF-8; type=\"%s\"\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <root@x>\r\n\r\n"
	mtomData     = "\r\n--" + mtomBoundary + "\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\nContent-ID: <p1@x>\r\n\r\n"
)

// mtom returns the headers and the body of an MTOM message of a SOAP
// version, 11 or 12, with an envelope and, unless data is nil, the part
// p1@x. The headers hold the SOAPAction of action, none if it is empty.
func mtom(version int, envelope, action string, data []byte) ([][2]string, []byte) {
	t := "text/xml"
	if version == 12 {
		t = "application/soap+xml"
	}
	var b bytes.Buffer
	b.Grow(len(envelope) + len(data) + 512)
	fmt.Fprintf(&b, mtomRoot, t)
	b.WriteString(envelope)
	if data != nil {
		b.WriteString(mtomData)
		b.Write(data)
	}
	b.WriteString("\r\n--" + mtomBoundary + "--\r\n")
	headers := [][2]string{{"content-type", `multipart/related; type="application/xop+xml"; boundary=` + mtomBoundary + `; start="<root@x>"; start-info="` + t + `"`}}
	if action != "" {
		headers = append(headers, [2]string{"soapaction", strconv.Quote(action)})
	}
	return headers, b.Bytes()
}

// part is a part of a multipart/form-data body: a field, or a file if it
// has a filename.
type part struct {
	name, filename, contentType string
	header                      [][2]string // further headers of the part
	body                        []byte
}

// formBoundary is the boundary of formData.
const formBoundary = "form-boundary-7f3a"

// formData returns the media type and the body of a multipart/form-data body
// with its parts.
func formData(parts ...part) (string, []byte) {
	size := 64
	for _, p := range parts {
		size += len(p.body) + 256
	}
	var b bytes.Buffer
	b.Grow(size)
	for _, p := range parts {
		fmt.Fprintf(&b, "--%s\r\ncontent-disposition: form-data; name=%q", formBoundary, p.name)
		if p.filename != "" {
			fmt.Fprintf(&b, "; filename=%q", p.filename)
		}
		b.WriteString("\r\n")
		if p.contentType != "" {
			fmt.Fprintf(&b, "content-type: %s\r\n", p.contentType)
		}
		for _, h := range p.header {
			fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
		}
		b.WriteString("\r\n")
		b.Write(p.body)
		b.WriteString("\r\n")
	}
	fmt.Fprintf(&b, "--%s--\r\n", formBoundary)
	return "multipart/form-data; boundary=" + formBoundary, b.Bytes()
}

// TestRequestBytes checks what the sender writes, without Envoy: a request
// as Go's server reads it, with its own correlation ID and length, chunked
// with a trailer, with Expect, and the builders of MTOM and multipart.
func TestRequestBytes(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789"), 300_000)
	read := func(r request) (*http.Request, []byte) {
		t.Helper()
		in, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(r.bytes("t-0"))))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in.Body)
		if err != nil {
			t.Fatal(err)
		}
		return in, data
	}
	in, data := read(request{method: "POST", body: body, expect100: true})
	if !bytes.Equal(data, body) || in.ContentLength != int64(len(body)) || in.Header.Get("x-correlation-id") != "t-0" || in.Header.Get("expect") != "100-continue" {
		t.Errorf("with a length: %v", in.Header)
	}
	own := request{method: "POST", body: body, headers: [][2]string{{"X-Correlation-ID", "mine"}, {"content-length", strconv.Itoa(len(body))}}}
	in, data = read(own)
	if !bytes.Equal(data, body) || len(in.Header.Values("x-correlation-id")) != 1 || len(in.Header.Values("content-length")) != 1 || own.id() != "mine" {
		t.Errorf("with its own headers: %v", in.Header)
	}
	in, data = read(request{method: "POST", body: body, chunked: true, trailer: [][2]string{{"x-sum", "1"}}})
	if !bytes.Equal(data, body) || in.ContentLength != -1 || !slices.Equal(in.TransferEncoding, []string{"chunked"}) || in.Trailer.Get("x-sum") != "1" {
		t.Errorf("chunked: %v %v", in.Header, in.Trailer)
	}
	if n := len((request{body: body, pieces: 7}).parts()); n != 7 {
		t.Errorf("%d pieces, want 7", n)
	}
	if p := (request{body: body, gate: make(chan struct{})}).parts(); len(p) != 2 || len(p[0]) != 64<<10 {
		t.Errorf("a gate splits after 64 KiB: %d parts", len(p))
	}

	contentType, form := formData(part{name: "meta", body: []byte(`{"a":1}`), contentType: "application/json"}, part{name: "file", filename: "a.bin", body: body})
	headers, message := mtom(12, "<e/>", "urn:up/upload", []byte("\x00\xff"))
	for _, c := range []struct {
		contentType string
		body        []byte
		want        [][2]string // the Content-Disposition or Content-ID of each part, and its content
	}{
		{contentType, form, [][2]string{{`form-data; name="meta"`, `{"a":1}`}, {`form-data; name="file"; filename="a.bin"`, string(body)}}},
		{headers[0][1], message, [][2]string{{"<root@x>", "<e/>"}, {"<p1@x>", "\x00\xff"}}},
	} {
		_, params, err := mime.ParseMediaType(c.contentType)
		if err != nil {
			t.Fatal(err)
		}
		mr := multipart.NewReader(bytes.NewReader(c.body), params["boundary"])
		for _, want := range c.want {
			p, err := mr.NextRawPart()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(p)
			if got := cmp.Or(p.Header.Get("content-disposition"), p.Header.Get("content-id")); got != want[0] || string(data) != want[1] {
				t.Errorf("a part %q of %d bytes, want %q", got, len(data), want[0])
			}
		}
		if _, err := mr.NextRawPart(); err != io.EOF {
			t.Errorf("after the parts: %v", err)
		}
	}
	if headers[1] != [2]string{"soapaction", `"urn:up/upload"`} {
		t.Errorf("the headers of MTOM: %v", headers)
	}
}
