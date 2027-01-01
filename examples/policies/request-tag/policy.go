package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// policy answers the calls of Envoy.
type policy struct {
	procv3.UnimplementedExternalProcessorServer
	runtime string // the name of the service
	log     *log
}

// Process handles one request. The definition asks for its headers only, so Envoy sends
// one message, and the time limit of the definition bounds the answer.
//
// It ends the stream with an error, or after Envoy has ended it. If it ended the stream
// without an error before its answer, Envoy would let the request pass unchanged.
func (p *policy) Process(stream procv3.ExternalProcessor_ProcessServer) error {
	document, err := readDocument(stream.Context())
	if err != nil {
		return err
	}
	for {
		in, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if in.GetRequestHeaders() == nil {
			return status.Error(codes.InvalidArgument, "the definition asks for more than the request headers")
		}
		start := time.Now()
		answer, failure := tag(document)
		p.write(document, document.verdict("request", read(in), failure, time.Since(start)))
		if failure != nil {
			// Envoy then does what the definition says under onFailure. It also logs this text.
			return status.Error(codes.Internal, "the policy failed")
		}
		if err := stream.Send(answer); err != nil {
			return err
		}
	}
}

// tag returns the answer that adds the header. It replaces one that the client has sent.
func tag(d *document) (answer *procv3.ProcessingResponse, err error) {
	defer func() {
		if r := recover(); r != nil { // the text of a crash could hold a value of the request
			err = fmt.Errorf("internal error: %T", r)
		}
	}()
	var settings struct{ Value string }
	if json.Unmarshal(d.Config, &settings) != nil || settings.Value == "" {
		return nil, errors.New("value is no text")
	}
	set := &corev3.HeaderValueOption{
		Header:       &corev3.HeaderValue{Key: "x-demo-tag", RawValue: []byte(settings.Value)},
		AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
	}
	return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: &procv3.HeadersResponse{
		Response: &procv3.CommonResponse{HeaderMutation: &procv3.HeaderMutation{SetHeaders: []*corev3.HeaderValueOption{set}}},
	}}}, nil
}

// readDocument reads the document, which Envoy sends with every call.
func readDocument(ctx context.Context) (*document, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	sent := md.Get("x-spg-config")
	d := &document{}
	if len(sent) != 1 || json.Unmarshal([]byte(sent[0]), d) != nil || levels[d.Context.LogLevel] == 0 {
		return nil, status.Error(codes.InvalidArgument, "x-spg-config holds no document of spg")
	}
	return d, nil
}

// read returns what Envoy says about the request in the attributes of the call.
func read(in *procv3.ProcessingRequest) (r request) {
	for _, attributes := range in.GetAttributes() {
		for name, to := range map[string]*string{
			"xds.route_name": &r.route, "request.id": &r.id,
			"request.headers['x-correlation-id']": &r.correlation, "request.headers['traceparent']": &r.traceparent,
			"filter_state['wasm.client_id']": &r.client, "filter_state['wasm.plan']": &r.plan,
		} {
			if value, ok := attributes.GetFields()[name]; ok {
				*to = value.GetStringValue()
			}
		}
	}
	return r
}

func (p *policy) write(d *document, l line) {
	l.Type, l.Runtime = "extProc", p.runtime
	p.log.write(l.encode(d.Context.LogLevel))
}

// event writes a line of the service itself. It belongs to no instance and ignores their
// levels.
func (p *policy) event(name string, data map[string]any) {
	p.log.write(line{Level: "info", Event: name, Type: "extProc", Runtime: p.runtime, Data: data}.encode("debug"))
}
