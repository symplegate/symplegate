// Package proctest runs the log test of all custom policies for a service on
// the library sdk/extproc (spec 003, How the rule is enforced). It calls
// the service as Envoy does without a size limit in front: the headers, the
// body in pieces and its end as an empty piece of its own. Do sends one
// request the same way and returns the whole answer, for the tests of a
// service that the log test cannot express.
package proctest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	filterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/symplegate/symplegate/sdk/extproc"
	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
)

// readPiece is the size of the pieces in which the body arrives.
const readPiece = 16 << 10

// largest is the largest piece that the library may return (spec 003,
// Request bodies).
const largest = 64 << 10

// Service is the policy that the log test runs.
type Service struct {
	Configure extproc.Configure
	// Loader reads the documents of a policy that has them, from Files,
	// the directory behind extproc.FilesDir. A Service with a Loader needs
	// Files, so that the test never reads the files of the machine. A document
	// lies there as <group-path>/@<digest>/<path>, and the digest is any 12
	// lower-case hexadecimal digits.
	Loader extproc.Loader
	Files  string
}

// Check runs the cases, which must have all the results that the policy can
// give.
func Check(t *testing.T, s Service, results []policylog.Result, cases []logtest.Case) {
	t.Helper()
	if err := s.check(); err != nil {
		t.Fatal(err)
	}
	logtest.Check(t, results, cases, sender(s))
}

// check refuses a Service that would read the files of the machine.
func (s Service) check() error {
	if s.Loader != nil && s.Files == "" {
		return errors.New("a Service with a Loader needs Files")
	}
	return nil
}

func sender(s Service) logtest.Send {
	return func(document []byte, c logtest.Case, r policylog.Request) ([]byte, logtest.Answer, error) {
		if c.Direction != "request" {
			return nil, logtest.Answer{}, errors.New("the library acts on requests only")
		}
		answers, out, err := serve(s, document, messages(c, r))
		if err != nil {
			return out, logtest.Answer{}, err
		}
		answer, err := judge(answers, []byte(c.Body))
		return out, answer, err
	}
}

// serve sends the messages of one request to a new service of the policy
// and returns its answers and its lines, once it has stopped.
func serve(s Service, document []byte, messages []*procv3.ProcessingRequest) ([]*procv3.ProcessingResponse, []byte, error) {
	out := &lines{}
	o := extproc.Options{Service: "tested-1-2-3", MemoryLimit: 512 << 20, Version: "1.2.3", Log: out, Loader: s.Loader, Files: s.Files}
	service, err := extproc.NewService(o, s.Configure)
	if err != nil {
		return nil, nil, err
	}
	answers, err := call(service, document, messages)
	service.Stop()
	return answers, out.bytes(), err
}

// messages are those of Envoy for a case: the marker in every part of the
// request that the case does not set.
func messages(c logtest.Case, r policylog.Request) []*procv3.ProcessingRequest {
	headers := map[string]string{
		":path": "/invoices/" + logtest.Marker + "?q=" + logtest.Marker, ":method": "POST", ":authority": logtest.Marker,
		"x-correlation-id": r.CorrelationID, "traceparent": r.Traceparent, "cookie": logtest.Marker, "x-other": logtest.Marker,
	}
	if c.Body != "" {
		headers["content-length"] = strconv.Itoa(len(c.Body))
	}
	maps.Copy(headers, c.Headers)
	h := &corev3.HeaderMap{}
	for name, value := range headers {
		h.Headers = append(h.Headers, &corev3.HeaderValue{Key: name, RawValue: []byte(value)})
	}
	return envoyMessages(h, r, []byte(c.Body))
}

// envoyMessages are the messages of Envoy for a request: its headers with
// the attributes that name it, the body in pieces, and the end of the body as
// an empty piece of its own.
func envoyMessages(h *corev3.HeaderMap, r policylog.Request, body []byte) []*procv3.ProcessingRequest {
	attributes, _ := structpb.NewStruct(map[string]any{
		"xds.route_name": r.Route, "request.id": r.RequestID,
		"request.headers['x-correlation-id']": r.CorrelationID, "request.headers['traceparent']": r.Traceparent,
	})
	// Envoy states the body mode of the filter in the first message of
	// every stream, also for a request without a body.
	first := &procv3.ProcessingRequest{
		Request:        &procv3.ProcessingRequest_RequestHeaders{RequestHeaders: &procv3.HttpHeaders{Headers: h, EndOfStream: len(body) == 0}},
		Attributes:     map[string]*structpb.Struct{"envoy.filters.http.ext_proc": attributes},
		ProtocolConfig: &procv3.ProtocolConfiguration{RequestBodyMode: filterv3.ProcessingMode_FULL_DUPLEX_STREAMED},
	}
	out := []*procv3.ProcessingRequest{first}
	if len(body) == 0 {
		return out
	}
	for len(body) > 0 {
		n := min(len(body), readPiece)
		out = append(out, bodyMessage(body[:n], false))
		body = body[n:]
	}
	return append(out, bodyMessage(nil, true))
}

func bodyMessage(data []byte, end bool) *procv3.ProcessingRequest {
	return &procv3.ProcessingRequest{Request: &procv3.ProcessingRequest_RequestBody{RequestBody: &procv3.HttpBody{Body: data, EndOfStream: end}}}
}

// call sends the messages on one stream and returns the answers. As Envoy
// does, it closes the stream only after the last answer. Before that, the
// service may end the stream only with an error, and after a rejection,
// which Envoy no longer reads the stream for (spec 003, What onFailure: deny
// does not cover).
func call(service *extproc.Service, document []byte, messages []*procv3.ProcessingRequest) ([]*procv3.ProcessingResponse, error) {
	return callWith(service.Process, document, messages)
}

func callWith(process func(procv3.ExternalProcessor_ProcessServer) error, document []byte, messages []*procv3.ProcessingRequest) ([]*procv3.ProcessingResponse, error) {
	ctx, cancel := context.WithCancel(metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-spg-config", string(document))))
	defer cancel()
	s := &stream{ctx: ctx, in: make(chan *procv3.ProcessingRequest, len(messages)), waits: make(chan struct{})}
	for _, m := range messages {
		s.in <- m
	}
	ended := make(chan error, 1)
	go func() { ended <- process(s) }()
	timeout := time.After(10 * time.Second)
	select {
	case err := <-ended:
		switch {
		case err != nil:
			return nil, fmt.Errorf("the service ended the stream with %v", err)
		case !s.rejected():
			return nil, errors.New("the service broke the protocol: it ended the stream without an error before Envoy closed it")
		}
		return s.answers(), nil
	case <-s.waits: // after its last answer, the service waits for the end
	case <-timeout:
		return nil, errors.New("the service did not answer")
	}
	close(s.in)
	select {
	case err := <-ended:
		if err != nil {
			return nil, fmt.Errorf("the service ended the stream with %v", err)
		}
	case <-timeout:
		return nil, errors.New("the service did not end the stream")
	}
	return s.answers(), nil
}

// judge checks that the answers keep the protocol of spec 003 and returns
// what the client got: nothing if the request passed with its body
// unchanged, otherwise the status and the code of the rejection.
func judge(answers []*procv3.ProcessingResponse, body []byte) (logtest.Answer, error) {
	a, err := read(answers, len(body) > 0)
	if err != nil {
		return logtest.Answer{}, err
	}
	if a.status == 0 && !bytes.Equal(a.passed, body) {
		return logtest.Answer{}, errors.New("the service broke the protocol: the body changed")
	}
	return logtest.Answer{Status: a.status, Code: a.code}, nil
}

// answer is what the client got from a service that kept the protocol.
type answer struct {
	status       int // 0 if the request passed
	code, detail string
	// passed is the body as the service returned it, nil for a rejection
	// and for a request without a body.
	passed []byte
}

// read checks that the answers keep the protocol of spec 003 and returns
// what the client got. A rejection is the only answer, with the details
// spg.<code> and the detail, if any, as the only dynamic metadata. A request
// that passes gets its headers unchanged first, then its body in pieces of
// at most 64 KiB, and the end of the body as an empty piece of its own.
func read(answers []*procv3.ProcessingResponse, hasBody bool) (answer, error) {
	broke := func(format string, args ...any) (answer, error) {
		return answer{}, fmt.Errorf("the service broke the protocol: "+format, args...)
	}
	if len(answers) == 0 {
		return broke("no answer")
	}
	if r := answers[0].GetImmediateResponse(); r != nil {
		code := string(r.GetBody())
		if len(answers) != 1 || r.GetDetails() != "spg."+code {
			return broke("a rejection with other answers or details %q", r.GetDetails())
		}
		a := answer{status: int(r.GetStatus().GetCode()), code: code}
		if m := answers[0].GetDynamicMetadata(); m != nil {
			fields := m.GetFields()["symplegate"].GetStructValue().GetFields()
			a.detail = fields["detail"].GetStringValue()
			if len(m.GetFields()) != 1 || len(fields) != 1 || a.detail == "" {
				return broke("dynamic metadata other than the detail: %v", m)
			}
		}
		return a, nil
	}
	h := answers[0].GetRequestHeaders().GetResponse()
	if answers[0].GetRequestHeaders() == nil || h.GetStatus() != procv3.CommonResponse_CONTINUE || h.GetHeaderMutation() != nil || h.GetBodyMutation() != nil {
		return broke("the first answer does not let the headers pass: %v", answers[0])
	}
	if !hasBody {
		if len(answers) != 1 {
			return broke("%d answers for a request without a body", len(answers))
		}
		return answer{}, nil
	}
	if len(answers) == 1 {
		return broke("no end of the body")
	}
	got := []byte{}
	for i, a := range answers[1:] {
		piece := a.GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse()
		if piece == nil {
			return broke("answer %d is no piece of the body: %v", i+1, a)
		}
		last := i == len(answers)-2
		switch {
		case len(piece.GetBody()) > largest:
			return broke("a piece of %d bytes", len(piece.GetBody()))
		case piece.GetEndOfStream() != last:
			return broke("the end of the body is not the last answer")
		case last && len(piece.GetBody()) != 0:
			return broke("the end of the body is not a piece of its own")
		}
		got = append(got, piece.GetBody()...)
	}
	return answer{passed: got}, nil
}

// Call is one request for Do.
type Call struct {
	// Config is the config of the instance, JSON; {} if empty.
	Config string
	// Contracts are those of the API: nil if the definition does not need
	// contracts, an empty list if the API has none.
	Contracts []policylog.Contract
	// LogLevel is info and OnFailure deny if empty. MaxRequestBytes is 1
	// MiB and TimeoutMs 500 if zero, as in the log test.
	LogLevel                   policylog.Level
	OnFailure                  string
	MaxRequestBytes, TimeoutMs int64
	// Method and Path are POST and / if empty.
	Method, Path string
	// Headers have lower-case names and go to the service in this order,
	// with their repeats, after :method and :path. Do adds content-length
	// for a body unless they have one. The first x-correlation-id and
	// traceparent are also the attributes that Envoy sends along.
	Headers []extproc.Header
	// Body is nil or empty for a request without one.
	Body []byte
}

// Result is what came of a Call.
type Result struct {
	// Status is 0 if the request passed; then the headers passed unchanged,
	// content-length included.
	Status int
	// Code is the code of the rejection, and Detail its detail, "" for none.
	Code, Detail string
	// Passed is the body as the service returned it, nil for a rejection
	// and for a request without a body.
	Passed []byte
	// Lines are the lines of the service, up to its stopped.
	Lines []byte
}

// The names of a Call's request, as the log test gives them.
const (
	doRoute     = "billing:invoices default"
	doRequestID = "1e639755-0000-4000-8000-000000000000"
)

// Do sends one request to a new service of the policy as Envoy sends it,
// checks that the answers keep the protocol of spec 003, and returns what
// came of the request. It compares nothing: what the client should get is
// up to the test. A Service with a Loader needs Files, as for Check.
func Do(s Service, c Call) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	c = c.withDefaults()
	ctx := policylog.Context{
		Gateway: "main", Environment: "test", Group: "billing", API: "billing:invoices", Definition: "tested@1.2.3", ID: "instance",
		Directions: []string{"request"}, LogLevel: c.LogLevel, TimeoutMs: c.TimeoutMs, OnFailure: c.OnFailure, MaxRequestBytes: c.MaxRequestBytes, MaxResponseBytes: 1 << 20,
	}
	document, err := json.Marshal(policylog.Document{Config: json.RawMessage(c.Config), Contracts: c.Contracts, Context: ctx})
	if err != nil {
		return Result{}, fmt.Errorf("the configuration is no JSON: %w", err)
	}
	answers, out, err := serve(s, document, c.messages())
	if err != nil {
		return Result{Lines: out}, err
	}
	a, err := read(answers, len(c.Body) > 0)
	if err != nil {
		return Result{Lines: out}, err
	}
	return Result{Status: a.status, Code: a.code, Detail: a.detail, Passed: a.passed, Lines: out}, nil
}

func (c Call) withDefaults() Call {
	if c.Config == "" {
		c.Config = "{}"
	}
	if c.LogLevel == "" {
		c.LogLevel = policylog.Info
	}
	if c.OnFailure == "" {
		c.OnFailure = "deny"
	}
	if c.MaxRequestBytes == 0 {
		c.MaxRequestBytes = 1 << 20
	}
	if c.TimeoutMs == 0 {
		c.TimeoutMs = 500
	}
	if c.Method == "" {
		c.Method = "POST"
	}
	if c.Path == "" {
		c.Path = "/"
	}
	return c
}

// messages are those of Envoy for a Call: the pseudo headers, then the
// headers in their order.
func (c Call) messages() []*procv3.ProcessingRequest {
	r := policylog.Request{Route: doRoute, RequestID: doRequestID}
	h := &corev3.HeaderMap{}
	add := func(name, value string) {
		h.Headers = append(h.Headers, &corev3.HeaderValue{Key: name, RawValue: []byte(value)})
	}
	add(":method", c.Method)
	add(":path", c.Path)
	length := false
	for _, x := range c.Headers {
		add(x.Name, x.Value)
		switch x.Name {
		case "content-length":
			length = true
		case "x-correlation-id":
			r.CorrelationID = cmp.Or(r.CorrelationID, x.Value)
		case "traceparent":
			r.Traceparent = cmp.Or(r.Traceparent, x.Value)
		}
	}
	if len(c.Body) > 0 && !length {
		add("content-length", strconv.Itoa(len(c.Body)))
	}
	return envoyMessages(h, r, c.Body)
}

// stream is a stream from Envoy.
type stream struct {
	grpc.ServerStream // the library calls none of its methods
	ctx               context.Context
	in                chan *procv3.ProcessingRequest
	// waits is closed once the service reads after the last message.
	waits chan struct{}
	once  sync.Once
	mu    sync.Mutex
	out   []*procv3.ProcessingResponse
}

func (s *stream) Context() context.Context { return s.ctx }

// Recv returns the messages of the request. Once they are all read, it
// tells call that the service waits, and returns the end when call closes
// the stream.
func (s *stream) Recv() (*procv3.ProcessingRequest, error) {
	select {
	case m, ok := <-s.in:
		if !ok {
			return nil, io.EOF
		}
		return m, nil
	default:
	}
	s.once.Do(func() { close(s.waits) })
	m, ok := <-s.in
	if !ok {
		return nil, io.EOF
	}
	return m, nil
}

func (s *stream) Send(m *procv3.ProcessingResponse) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out = append(s.out, m)
	return nil
}

func (s *stream) answers() []*procv3.ProcessingResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.out)
}

// rejected is true if the last answer is a rejection.
func (s *stream) rejected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.out) > 0 && s.out[len(s.out)-1].GetImmediateResponse() != nil
}

// lines keeps what the service writes.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Clone(l.buf.Bytes())
}
