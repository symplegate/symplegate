package render_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"maps"
	"net"
	"os"
	"sync"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// quiet drops what servers say about connections that the tests break.
var quiet = log.New(io.Discard, "", 0)

// service is a process in the pod that runs policies over ext_proc. It keeps
// the rules of spec 003 for services: it answers the headers only with its
// verdict, returns a body in pieces of 64 KiB with its end on its own, and ends
// a stream early only with an error.
type service struct {
	procv3.UnimplementedExternalProcessorServer
	// decide judges a complete message. nil lets everything pass.
	decide func(message) verdict

	socket string
	server *grpc.Server
	mu     sync.Mutex
	// unbounded lets the service collect more than the document allows.
	unbounded bool
	seen      []message
}

// message is one direction of a request as a policy gets it.
type message struct {
	document policylog.Document
	response bool
	header   map[string]string
	body     []byte
	// attributes are the values that Envoy sends along, by their names.
	attributes map[string]any
}

// verdict is the answer of a policy. The zero value lets the message pass.
type verdict struct {
	status int // rejects if it is not 0
	code   string
	detail string
	set    map[string]string // headers of the message, or of the rejection
	fail   bool              // end the call with an error
}

// requests returns how many requests the service got. It sees an answer as well.
func (s *service) requests() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.seen {
		if !m.response {
			n++
		}
	}
	return n
}

func (s *service) start(t *testing.T, socket string) {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.MaxRecvMsgSize(1 << 30))
	procv3.RegisterExternalProcessorServer(server, s)
	s.socket, s.server = socket, server
	go func() { _ = server.Serve(l) }()
	t.Cleanup(server.Stop)
}

// stop ends the service and removes its socket.
func (s *service) stop() {
	s.server.Stop()
	_ = os.Remove(s.socket)
}

// got returns the messages with a correlation ID.
func (s *service) got(id string) []message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []message
	for _, m := range s.seen {
		if m.attributes["request.headers['x-correlation-id']"] == id || m.header["x-correlation-id"] == id {
			out = append(out, m)
		}
	}
	return out
}

func (s *service) judge(m message) verdict {
	s.mu.Lock()
	s.seen = append(s.seen, m)
	unbounded := s.unbounded
	s.mu.Unlock()
	if limit := m.document.Context.MaxRequestBytes; !m.response && !unbounded && int64(len(m.body)) > limit {
		return verdict{status: 413, code: "request_too_large"}
	}
	if s.decide == nil {
		return verdict{}
	}
	return s.decide(m)
}

// document reads the document that Envoy sends with every call.
func document(ctx context.Context) (policylog.Document, error) {
	var d policylog.Document
	md, _ := metadata.FromIncomingContext(ctx)
	v := md.Get("x-gwr-config")
	if len(v) != 1 {
		return d, status.Error(codes.InvalidArgument, "no document")
	}
	return d, json.Unmarshal([]byte(v[0]), &d)
}

func values(h []*corev3.HeaderValue) map[string]string {
	out := map[string]string{}
	for _, v := range h {
		text := v.GetValue()
		if text == "" {
			text = string(v.GetRawValue())
		}
		out[v.GetKey()] = text
	}
	return out
}

func options(set map[string]string) []*corev3.HeaderValueOption {
	var out []*corev3.HeaderValueOption
	for k, v := range set {
		out = append(out, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: k, RawValue: []byte(v)},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	}
	return out
}

const piece = 64 << 10

// Process serves ext_proc.
func (s *service) Process(stream procv3.ExternalProcessor_ProcessServer) error {
	doc, err := document(stream.Context())
	if err != nil {
		return err
	}
	var m message
	var bodies [2]bool // whether the body of the request and of the response follow
	attributes := map[string]any{}
	for {
		in, err := stream.Recv()
		if err != nil {
			return err
		}
		if c := in.GetProtocolConfig(); c != nil {
			bodies = [2]bool{c.GetRequestBodyMode() != 0, c.GetResponseBodyMode() != 0}
		}
		for _, a := range in.GetAttributes() {
			maps.Copy(attributes, a.AsMap())
		}
		var complete, trailers bool
		switch r := in.GetRequest().(type) {
		case *procv3.ProcessingRequest_RequestHeaders:
			m = message{document: doc, header: values(r.RequestHeaders.GetHeaders().GetHeaders())}
			complete = !bodies[0] || r.RequestHeaders.GetEndOfStream()
		case *procv3.ProcessingRequest_ResponseHeaders:
			m = message{document: doc, response: true, header: values(r.ResponseHeaders.GetHeaders().GetHeaders())}
			complete = !bodies[1] || r.ResponseHeaders.GetEndOfStream()
		case *procv3.ProcessingRequest_RequestBody:
			m.body, complete = append(m.body, r.RequestBody.GetBody()...), r.RequestBody.GetEndOfStream()
		case *procv3.ProcessingRequest_ResponseBody:
			m.body, complete = append(m.body, r.ResponseBody.GetBody()...), r.ResponseBody.GetEndOfStream()
		default:
			complete, trailers = true, true
		}
		if !complete {
			continue
		}
		m.attributes = maps.Clone(attributes)
		v := s.judge(m)
		switch {
		case v.fail:
			return status.Error(codes.Internal, "the policy fails, marker "+m.header["x-marker"])
		case v.status != 0:
			return stream.Send(rejection(v))
		}
		if err := s.pass(stream, m, v, trailers); err != nil {
			return err
		}
	}
}

func rejection(v verdict) *procv3.ProcessingResponse {
	out := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ImmediateResponse{ImmediateResponse: &procv3.ImmediateResponse{
		Status:  &typev3.HttpStatus{Code: typev3.StatusCode(v.status)},
		Headers: &procv3.HeaderMutation{SetHeaders: options(v.set)},
		Body:    []byte(v.code),
		Details: "gwr." + v.code,
	}}}
	if v.detail != "" {
		out.DynamicMetadata, _ = structpb.NewStruct(map[string]any{"gatewright": map[string]any{"detail": v.detail}})
	}
	return out
}

// pass answers a message that goes on: its headers, its body and its trailers.
func (s *service) pass(stream procv3.ExternalProcessor_ProcessServer, m message, v verdict, trailers bool) error {
	headers := &procv3.HeadersResponse{Response: &procv3.CommonResponse{HeaderMutation: &procv3.HeaderMutation{SetHeaders: options(v.set)}}}
	send := func(request, response *procv3.ProcessingResponse) error {
		if m.response {
			return stream.Send(response)
		}
		return stream.Send(request)
	}
	if err := send(&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: headers}},
		&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseHeaders{ResponseHeaders: headers}}); err != nil {
		return err
	}
	if m.body == nil && !trailers {
		return nil
	}
	part := func(data []byte, end bool) error {
		b := &procv3.BodyResponse{Response: &procv3.CommonResponse{BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_StreamedResponse{
			StreamedResponse: &procv3.StreamedBodyResponse{Body: data, EndOfStream: end}}}}}
		return send(&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestBody{RequestBody: b}},
			&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseBody{ResponseBody: b}})
	}
	for r := bytes.NewBuffer(m.body); r.Len() > 0; {
		data := r.Next(piece)
		if err := part(data, false); err != nil {
			return err
		}
	}
	if !trailers {
		return part(nil, true)
	}
	t := &procv3.TrailersResponse{}
	return send(&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestTrailers{RequestTrailers: t}},
		&procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseTrailers{ResponseTrailers: t}})
}
