// Package proctest runs the log test of all custom policies for a service on
// the library internal/extproc (spec 003, How the rule is enforced). It calls
// the service as Envoy does without a size limit in front: the headers, the
// body in pieces and its end as an empty piece of its own.
package proctest

import (
	"bytes"
	"context"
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

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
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
	// Files, so that the test never reads the files of the machine.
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
		out := &lines{}
		o := extproc.Options{Service: "tested-1-2-3", MemoryLimit: 512 << 20, Version: "1.2.3", Log: out, Loader: s.Loader, Files: s.Files}
		service, err := extproc.NewService(o, s.Configure)
		if err != nil {
			return nil, logtest.Answer{}, err
		}
		answers, err := call(service, document, messages(c, r))
		service.Stop()
		if err != nil {
			return out.bytes(), logtest.Answer{}, err
		}
		answer, err := judge(answers, []byte(c.Body))
		return out.bytes(), answer, err
	}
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
	attributes, _ := structpb.NewStruct(map[string]any{
		"xds.route_name": r.Route, "request.id": r.RequestID,
		"request.headers['x-correlation-id']": r.CorrelationID, "request.headers['traceparent']": r.Traceparent,
	})
	// Envoy states the body mode of the filter in the first message of
	// every stream, also for a request without a body.
	first := &procv3.ProcessingRequest{
		Request:        &procv3.ProcessingRequest_RequestHeaders{RequestHeaders: &procv3.HttpHeaders{Headers: h, EndOfStream: c.Body == ""}},
		Attributes:     map[string]*structpb.Struct{"envoy.filters.http.ext_proc": attributes},
		ProtocolConfig: &procv3.ProtocolConfiguration{RequestBodyMode: filterv3.ProcessingMode_FULL_DUPLEX_STREAMED},
	}
	if c.Body == "" {
		return []*procv3.ProcessingRequest{first}
	}
	out := []*procv3.ProcessingRequest{first}
	for body := []byte(c.Body); len(body) > 0; {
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
	ctx, cancel := context.WithCancel(metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-gwr-config", string(document))))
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
	broke := func(format string, args ...any) (logtest.Answer, error) {
		return logtest.Answer{}, fmt.Errorf("the service broke the protocol: "+format, args...)
	}
	if len(answers) == 0 {
		return broke("no answer")
	}
	if r := answers[0].GetImmediateResponse(); r != nil {
		code := string(r.GetBody())
		if len(answers) != 1 || r.GetDetails() != "gwr."+code {
			return broke("a rejection with other answers or details %q", r.GetDetails())
		}
		return logtest.Answer{Status: int(r.GetStatus().GetCode()), Code: code}, nil
	}
	h := answers[0].GetRequestHeaders().GetResponse()
	if answers[0].GetRequestHeaders() == nil || h.GetStatus() != procv3.CommonResponse_CONTINUE || h.GetHeaderMutation() != nil || h.GetBodyMutation() != nil {
		return broke("the first answer does not let the headers pass: %v", answers[0])
	}
	if len(body) == 0 {
		if len(answers) != 1 {
			return broke("%d answers for a request without a body", len(answers))
		}
		return logtest.Answer{}, nil
	}
	var got []byte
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
	if !bytes.Equal(got, body) {
		return broke("the body changed")
	}
	return logtest.Answer{}, nil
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
