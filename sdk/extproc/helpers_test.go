package extproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	filterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/symplegate/symplegate/sdk/internal/logline"
	"github.com/symplegate/symplegate/sdk/policylog"
)

// policy is a policy for the tests. Its fields say what it does.
type policy struct {
	report bool
	cost   int64
	// counted is a violation that Cost finds.
	counted *Violation
	// counting runs in Cost.
	counting func(*Request)
	// check decides; nil passes every request.
	check func(context.Context, *Request) (Outcome, error)
	// checked gets every request that reached Check.
	mu      sync.Mutex
	checked []Request
}

func (p *policy) Report() bool { return p.report }

func (p *policy) Cost(r *Request) (int64, *Violation) {
	if p.counting != nil {
		p.counting(r)
	}
	return p.cost, p.counted
}

// requests returns the requests that reached Check.
func (p *policy) requests() []Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Request(nil), p.checked...)
}

func (p *policy) Check(ctx context.Context, r *Request) (Outcome, error) {
	p.mu.Lock()
	p.checked = append(p.checked, *r)
	p.mu.Unlock()
	if p.check == nil {
		return Outcome{Document: "1.0.0", Operation: "POST /invoices"}, nil
	}
	return p.check(ctx, r)
}

// noLog is the log of an instance that writes nowhere.
func noLog(c policylog.Context) *logline.Log {
	return &logline.Log{Context: c, Write: func(policylog.Level, []byte) {}, Now: time.Now}
}

// tested is a server with a policy and the records of its requests.
type tested struct {
	*server
	policy  *policy
	mu      sync.Mutex
	records []record
}

func newTested(p *policy, limit int64) *tested {
	t := &tested{policy: p}
	t.server = newServer(func(*policylog.Document) (Instance, error) { return p, nil }, limit)
	t.observe = func(r record) {
		t.mu.Lock()
		t.records = append(t.records, r)
		t.mu.Unlock()
		t.write(r)
	}
	return t
}

func (t *tested) recorded() []record {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]record(nil), t.records...)
}

// context is the context of the tests' documents.
func testContext() policylog.Context {
	return policylog.Context{
		Gateway: "main", Environment: "prod", Group: "billing", API: "billing:invoices", Definition: "spg-oas-validation@1.0.0",
		ID: "spg-oas-validation", Directions: []string{"request"}, LogLevel: policylog.Info,
		TimeoutMs: 300, OnFailure: "deny", MaxRequestBytes: 1 << 20,
	}
}

// document returns the JSON of a document, changed by edit.
func document(edit func(*policylog.Context)) string {
	c := testContext()
	if edit != nil {
		edit(&c)
	}
	out, err := json.Marshal(policylog.Document{Context: c, Config: json.RawMessage(`{"mode":"reject"}`)})
	if err != nil {
		panic(err)
	}
	return string(out)
}

// stream is a stream from Envoy for the tests.
type stream struct {
	ctx context.Context
	in  chan *procv3.ProcessingRequest
	out chan *procv3.ProcessingResponse
}

func (s *stream) Context() context.Context { return s.ctx }

func (s *stream) Recv() (*procv3.ProcessingRequest, error) {
	select {
	case m, ok := <-s.in:
		if !ok {
			return nil, io.EOF
		}
		return m, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func (s *stream) Send(m *procv3.ProcessingResponse) error {
	select {
	case s.out <- m:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

// call is a stream that a test feeds: send puts messages into it, and
// answers returns what the library sent until it ended.
type call struct {
	t      *testing.T
	stream *stream
	cancel context.CancelFunc
	ended  chan error
}

func (ts *tested) open(t *testing.T, doc string) *call {
	t.Helper()
	if doc == "" {
		return ts.openWith(t, nil)
	}
	return ts.openWith(t, metadata.Pairs(configKey, doc))
}

// openWith opens a stream with this metadata.
func (ts *tested) openWith(t *testing.T, md metadata.MD) *call {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	if md != nil {
		ctx = metadata.NewIncomingContext(ctx, md)
	}
	s := &stream{ctx: ctx, in: make(chan *procv3.ProcessingRequest, 1024), out: make(chan *procv3.ProcessingResponse, 1<<16)}
	c := &call{t: t, stream: s, cancel: cancel, ended: make(chan error, 1)}
	go func() { c.ended <- ts.process(s) }()
	t.Cleanup(cancel)
	return c
}

func (c *call) send(m ...*procv3.ProcessingRequest) {
	for _, x := range m {
		c.stream.in <- x
	}
}

// close ends the stream as Envoy does after the request.
func (c *call) close() { close(c.stream.in) }

// wait returns the end of Process and everything that it sent.
func (c *call) wait() ([]*procv3.ProcessingResponse, error) {
	c.t.Helper()
	select {
	case err := <-c.ended:
		close(c.stream.out)
		var out []*procv3.ProcessingResponse
		for m := range c.stream.out {
			out = append(out, m)
		}
		return out, err
	case <-time.After(5 * time.Second):
		c.t.Fatal("the library did not end the stream")
		return nil, nil
	}
}

// next returns the next answer of the library.
func (c *call) next() *procv3.ProcessingResponse {
	c.t.Helper()
	select {
	case m := <-c.stream.out:
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatal("no answer")
		return nil
	}
}

// requestHeaders is the first message of a stream. Without eos a body
// follows.
func requestHeaders(eos bool, headers ...string) *procv3.ProcessingRequest {
	h := &corev3.HeaderMap{}
	all := append([]string{":method", "POST", ":path", "/invoices?limit=5"}, headers...)
	for i := 0; i+1 < len(all); i += 2 {
		h.Headers = append(h.Headers, &corev3.HeaderValue{Key: all[i], RawValue: []byte(all[i+1])})
	}
	attributes, _ := structpb.NewStruct(map[string]any{
		"xds.route_name": "billing:invoices POST /invoices", "request.id": "1e639755-0000-4000-8000-000000000000",
		"request.headers['x-correlation-id']": "order-4711", "filter_state['wasm.client_id']": "orders-app",
	})
	return &procv3.ProcessingRequest{
		Request:        &procv3.ProcessingRequest_RequestHeaders{RequestHeaders: &procv3.HttpHeaders{Headers: h, EndOfStream: eos}},
		ProtocolConfig: &procv3.ProtocolConfiguration{RequestBodyMode: filterv3.ProcessingMode_FULL_DUPLEX_STREAMED},
		Attributes:     map[string]*structpb.Struct{"envoy.filters.http.ext_proc": attributes},
	}
}

func requestBody(data []byte, eos bool) *procv3.ProcessingRequest {
	return &procv3.ProcessingRequest{Request: &procv3.ProcessingRequest_RequestBody{RequestBody: &procv3.HttpBody{Body: data, EndOfStream: eos}}}
}

func requestTrailers() *procv3.ProcessingRequest {
	return &procv3.ProcessingRequest{Request: &procv3.ProcessingRequest_RequestTrailers{RequestTrailers: &procv3.HttpTrailers{}}}
}

// passed checks that the answers let a request with this body pass
// unchanged: the answer to the headers first, then the body in pieces of at
// most 64 KiB, and then its end on its own, or the answer to the trailers.
func passed(t *testing.T, out []*procv3.ProcessingResponse, body []byte, withBody, trailers bool) {
	t.Helper()
	if len(out) == 0 || out[0].GetRequestHeaders() == nil {
		t.Fatalf("the first answer is no answer to the headers: %v", out)
	}
	if m := out[0].GetRequestHeaders().GetResponse(); m.GetHeaderMutation() != nil || m.GetBodyMutation() != nil || m.GetStatus() != procv3.CommonResponse_CONTINUE {
		t.Errorf("the answer to the headers changes the request: %v", m)
	}
	var got []byte
	rest := out[1:]
	for len(rest) > 0 && rest[0].GetRequestBody() != nil {
		s := rest[0].GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse()
		if s == nil {
			t.Fatalf("a body answer without a streamed response: %v", rest[0])
		}
		if len(s.GetBody()) > 64<<10 {
			t.Errorf("a piece of %d bytes", len(s.GetBody()))
		}
		if s.GetEndOfStream() {
			if len(s.GetBody()) != 0 || len(rest) != 1 || trailers {
				t.Errorf("the end is not an empty piece of its own at the end: %v", rest)
			}
			rest = rest[1:]
			break
		}
		got = append(got, s.GetBody()...)
		rest = rest[1:]
	}
	if !bytes.Equal(got, body) {
		t.Errorf("the body came back with %d bytes, want %d unchanged", len(got), len(body))
	}
	switch {
	case trailers:
		if len(rest) != 1 || rest[0].GetRequestTrailers() == nil {
			t.Errorf("no answer to the trailers at the end: %v", rest)
		}
	case withBody:
		if len(out) < 2 || !out[len(out)-1].GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetEndOfStream() || len(rest) != 0 {
			t.Errorf("the body has no end of its own: %v", out[len(out)-1])
		}
	default:
		if len(out) != 1 {
			t.Errorf("more than the answer to the headers for a request without a body: %v", out)
		}
	}
}

// rejected checks that the only answer is a rejection.
func rejected(t *testing.T, out []*procv3.ProcessingResponse, status int, code, detail string) *procv3.ImmediateResponse {
	t.Helper()
	if len(out) != 1 || out[0].GetImmediateResponse() == nil {
		t.Fatalf("the answers are no single rejection: %v", out)
	}
	r := out[0].GetImmediateResponse()
	if int(r.GetStatus().GetCode()) != status || string(r.GetBody()) != code || r.GetDetails() != "spg."+code {
		t.Errorf("the rejection is %d %q %q, want %d %q", r.GetStatus().GetCode(), r.GetBody(), r.GetDetails(), status, code)
	}
	got := ""
	if m := out[0].GetDynamicMetadata(); m != nil {
		got = m.GetFields()["symplegate"].GetStructValue().GetFields()["detail"].GetStringValue()
	}
	if got != detail {
		t.Errorf("the detail is %q, want %q", got, detail)
	}
	return r
}

// eventually waits until f holds.
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
	}
}

var errFixed = errors.New("the document of the API cannot be read")
