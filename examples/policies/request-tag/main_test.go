package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

const marker = "MARKER<7f3a>"

// call stands in for Envoy: it sends the messages and keeps the answers.
type call struct {
	grpc.ServerStream
	document string
	messages []*procv3.ProcessingRequest
	answers  []*procv3.ProcessingResponse
}

func (c *call) Context() context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-spg-config", c.document))
}

func (c *call) Recv() (*procv3.ProcessingRequest, error) {
	if len(c.messages) == 0 {
		return nil, io.EOF
	}
	m := c.messages[0]
	c.messages = c.messages[1:]
	return m, nil
}

func (c *call) Send(r *procv3.ProcessingResponse) error {
	c.answers = append(c.answers, r)
	return nil
}

func headers(t *testing.T) *procv3.ProcessingRequest {
	t.Helper()
	attributes, err := structpb.NewStruct(map[string]any{
		"xds.route_name": "billing:invoices", "request.id": "r-1", "filter_state['wasm.client_id']": "app", "filter_state['wasm.plan']": "gold",
		"request.headers['x-correlation-id']": marker, "request.headers['traceparent']": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &procv3.ProcessingRequest{
		Request:    &procv3.ProcessingRequest_RequestHeaders{RequestHeaders: &procv3.HttpHeaders{EndOfStream: true}},
		Attributes: map[string]*structpb.Struct{"envoy.filters.http.ext_proc": attributes},
	}
}

func documentOf(onFailure, config string) string {
	return `{"context": {"gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices", "definition": "request-tag@1.0.0",
		"directions": ["request"], "id": "tag", "logLevel": "info", "timeoutMs": 500, "onFailure": "` + onFailure + `", "later": 1}, "config": ` + config + `}`
}

// run sends a call and returns its answers, its error and its lines.
func run(t *testing.T, c *call) ([]*procv3.ProcessingResponse, error, []map[string]any) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "log")
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	p := &policy{runtime: "request-tag-1-0-0", log: newLog(out)}
	ended := p.Process(c)
	p.log.close()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(marker)) {
		t.Errorf("a line holds a value of the request: %s", data)
	}
	var lines []map[string]any
	for text := range strings.Lines(string(data)) {
		var l map[string]any
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		for _, field := range []string{"time", "durationMs"} {
			if l[field] == nil {
				t.Errorf("the line has no %s", field)
			}
			delete(l, field)
		}
		lines = append(lines, l)
	}
	return c.answers, ended, lines
}

// about returns the fields of every line about the request, with others on top.
func about(more map[string]any) map[string]any {
	l := map[string]any{
		"event": "policy", "gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices", "route": "billing:invoices",
		"direction": "request", "policy": "request-tag", "version": "1.0.0", "id": "tag", "type": "extProc", "runtime": "request-tag-1-0-0",
		"clientId": "app", "plan": "gold", "requestId": "r-1", "correlationId": "r-1", "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
	}
	for k, v := range more {
		l[k] = v
	}
	return l
}

func TestTag(t *testing.T) {
	answers, err, lines := run(t, &call{document: documentOf("deny", `{"value": "seen"}`), messages: []*procv3.ProcessingRequest{headers(t)}})
	if err != nil || len(answers) != 1 {
		t.Fatalf("%d answers, error %v", len(answers), err)
	}
	set := answers[0].GetRequestHeaders().GetResponse().GetHeaderMutation().GetSetHeaders()
	if len(set) != 1 || set[0].GetHeader().GetKey() != "x-demo-tag" || string(set[0].GetHeader().GetRawValue()) != "seen" {
		t.Errorf("the answer sets %v", set)
	}
	if want := []map[string]any{about(map[string]any{"level": "info", "result": "passed"})}; !reflect.DeepEqual(lines, want) {
		t.Errorf("the lines are %v, want %v", lines, want)
	}
}

func TestFailure(t *testing.T) {
	failed := map[string]any{"level": "error", "result": "failed", "message": "value is no text"}
	for onFailure, more := range map[string]map[string]any{
		"deny":  {"effect": "denied", "code": "policy_unavailable", "status": 503.0},
		"allow": {"effect": "passed"},
	} {
		answers, err, lines := run(t, &call{document: documentOf(onFailure, `{"value": 1}`), messages: []*procv3.ProcessingRequest{headers(t)}})
		if status.Code(err) != codes.Internal || len(answers) != 0 {
			t.Errorf("%s: %d answers, error %v", onFailure, len(answers), err)
		}
		want := about(failed)
		for k, v := range more {
			want[k] = v
		}
		if !reflect.DeepEqual(lines, []map[string]any{want}) {
			t.Errorf("%s: the lines are %v, want %v", onFailure, lines, want)
		}
	}
}

// A call that the service cannot read ends with an error, and never with OK.
func TestRefused(t *testing.T) {
	body := &procv3.ProcessingRequest{Request: &procv3.ProcessingRequest_RequestBody{RequestBody: &procv3.HttpBody{}}}
	for name, c := range map[string]*call{
		"no document":      {document: "{}", messages: []*procv3.ProcessingRequest{headers(t)}},
		"no JSON":          {document: marker, messages: []*procv3.ProcessingRequest{headers(t)}},
		"a body":           {document: documentOf("deny", `{"value": "seen"}`), messages: []*procv3.ProcessingRequest{body}},
		"another protocol": {document: documentOf("deny", `{"value": "seen"}`), messages: []*procv3.ProcessingRequest{{}}},
	} {
		if answers, err, lines := run(t, c); status.Code(err) != codes.InvalidArgument || len(answers)+len(lines) != 0 {
			t.Errorf("%s: %d answers, %d lines, error %v", name, len(answers), len(lines), err)
		}
	}
}
