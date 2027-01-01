package proctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/symplegate/symplegate/sdk/extproc"
	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
)

// tested is a policy that gives every result: a body with "bad" violates
// its rule, one with "fail" cannot be checked.
type tested struct{ report bool }

// documented checks against a document.
type documented struct {
	*tested
	path string
}

func (p documented) DocumentPath() string { return p.path }

func configure(d *policylog.Document) (extproc.Instance, error) {
	var c struct {
		Mode     string `json:"mode"`
		Document string `json:"document"`
	}
	if json.Unmarshal(d.Config, &c) != nil || c.Mode != "reject" && c.Mode != "report" {
		return nil, errors.New("mode is neither reject nor report")
	}
	if c.Document != "" {
		return documented{&tested{report: c.Mode == "report"}, c.Document}, nil
	}
	return &tested{report: c.Mode == "report"}, nil
}

// loader loads a file that starts with "openapi"; any other fails.
type loader struct{}

type document struct{}

func (document) Version() string { return "1.4.2" }
func (document) Bytes() int64    { return 1 }

func (loader) Is(dir fs.FS, name string) bool { return true }

func (loader) Load(dir fs.FS, name string) (extproc.Document, error) {
	b, err := fs.ReadFile(dir, name)
	if err != nil || !bytes.HasPrefix(b, []byte("openapi")) {
		return nil, errors.New("no document")
	}
	return document{}, nil
}

func (p *tested) Report() bool { return p.report }

func (p *tested) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	r.Step("counted the values", map[string]int{"values": 2})
	return 100, nil
}

func (p *tested) Check(_ context.Context, r *extproc.Request) (extproc.Outcome, error) {
	o := extproc.Outcome{Document: "1.0.0", Operation: "POST /invoices"}
	switch {
	case bytes.Contains(r.Body, []byte(`"panic"`)):
		panic("the check broke on " + string(r.Body))
	case bytes.Contains(r.Body, []byte(`"fail"`)):
		return o, errors.New("the document of the API cannot be read")
	case bytes.Contains(r.Body, []byte(`"bad"`)):
		o.Violations, o.Total = []extproc.Violation{{Code: "request_invalid", Status: 400, In: "body", At: "/a", Rule: "enum"}}, 1
	}
	return o, nil
}

// results are those that the policy of the tests can give.
var results = []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}

// cases give every result without a document, with a value of the marker in
// the body that the policy reads.
func cases() []logtest.Case {
	reject, report := `{"mode":"reject"}`, `{"mode":"report"}`
	valid, bad, fails := `{"a":"`+logtest.Marker+`"}`, `{"a":"bad","b":"`+logtest.Marker+`"}`, `{"a":"fail","b":"`+logtest.Marker+`"}`
	large := `{"a":"` + strings.Repeat(logtest.Marker, 1<<20/len(logtest.Marker)) + `"}`
	return []logtest.Case{
		{Name: "passed", Config: reject, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "passed without a body", Config: reject, Want: policylog.Pass("", nil)},
		{Name: "rejected", Config: reject, Body: bad, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "too large", Config: reject, Body: large, Want: policylog.Reject(413, "request_too_large", "", nil)},
		{Name: "reported", Config: report, Body: bad, Want: policylog.Verdict{Result: policylog.Reported, Code: "request_invalid"}},
		{Name: "unchecked", Config: report, Body: large, Want: policylog.Verdict{Result: policylog.Unchecked}},
		{Name: "failed", Config: reject, Body: fails, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "failed and passed", Config: reject, Body: fails, Want: policylog.Fail(""), Effect: policylog.EffectPassed, OnFailure: "allow"},
		{Name: "a check that panics", Config: reject, Body: `{"a":"panic","b":"` + logtest.Marker + `"}`, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "refused configuration", Config: `{"mode":"other"}`, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	}
}

// TestLibrary checks that the library writes the lines of spec 003 for every
// result.
func TestLibrary(t *testing.T) {
	files := t.TempDir()
	for name, content := range map[string]string{"billing/@0123456789ab/openapi.yaml": "openapi: 3.1.0", "billing/@aaaaaaaaaaaa/openapi.yaml": "broken"} {
		p := filepath.Join(files, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	valid, bad := `{"a":"`+logtest.Marker+`"}`, `{"a":"bad","b":"`+logtest.Marker+`"}`
	withDocument := `{"mode":"reject","document":"` + extproc.FilesDir + `billing/@0123456789ab/openapi.yaml"}`
	brokenDocument := `{"mode":"reject","document":"` + extproc.FilesDir + `billing/@aaaaaaaaaaaa/openapi.yaml"}`
	Check(t, Service{Configure: configure, Loader: loader{}, Files: files}, results, append([]logtest.Case{
		{Name: "passed against a document", Config: withDocument, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "rejected against a document", Config: withDocument, Body: bad, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a document that cannot be loaded", Config: brokenDocument, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	}, cases()...))
}

// TestLibraryOutside runs the log test against a service outside the pod, over
// TCP (spec 019, criterion 11).
func TestLibraryOutside(t *testing.T) {
	logtest.Check(t, results, cases(), func(document []byte, c logtest.Case, r policylog.Request) ([]byte, logtest.Answer, error) {
		answers, out, err := serveOutside(document, messages(c, r))
		if err != nil {
			return out, logtest.Answer{}, err
		}
		answer, err := judge(answers, []byte(c.Body))
		return out, answer, err
	})
}

// listensOn finds the address in the line started.
var listensOn = regexp.MustCompile(`"event":"started".*"address":"([^"]+)"`)

// serveOutside is serve over TCP.
func serveOutside(document []byte, messages []*procv3.ProcessingRequest) ([]*procv3.ProcessingResponse, []byte, error) {
	out := &lines{}
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() {
		stopped <- extproc.Run(ctx, extproc.Options{Service: "tested-1-2-3", MemoryLimit: 512 << 20, Version: "1.2.3", Log: out, Listen: "127.0.0.1:0", Address: "127.0.0.1:0"}, configure)
	}()
	// The service names its address in its first line.
	var address []byte
	for end := time.Now().Add(10 * time.Second); address == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		if m := listensOn.FindSubmatch(out.bytes()); m != nil {
			address = m[1]
		}
	}
	answers, err := callOutside(string(address), document, messages)
	stop()
	err = errors.Join(err, <-stopped) // the last lines come before this
	return answers, out.bytes(), err
}

func callOutside(address string, document []byte, messages []*procv3.ProcessingRequest) ([]*procv3.ProcessingResponse, error) {
	conn, err := grpc.NewClient("passthrough:"+address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(context.Background(), "x-spg-config", string(document)), 10*time.Second)
	defer cancel()
	stream, err := procv3.NewExternalProcessorClient(conn).Process(ctx)
	if err != nil {
		return nil, err
	}
	// The service returns pieces of the body while others are on their way.
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for _, m := range messages {
			if stream.Send(m) != nil {
				return // Recv says why
			}
		}
	}()
	var answers []*procv3.ProcessingResponse
	for {
		m, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return answers, nil
		} else if err != nil {
			return nil, err
		}
		answers = append(answers, m)
		// Envoy closes the stream after the last answer. After a rejection the
		// service does.
		if m.GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetEndOfStream() || len(messages) == 1 && m.GetImmediateResponse() == nil {
			<-sent
			_ = stream.CloseSend()
		}
	}
}

// TestServiceFiles checks that a Service with a Loader needs Files, so that
// the log test never reads the files of the machine.
func TestServiceFiles(t *testing.T) {
	for _, c := range []struct {
		s  Service
		ok bool
	}{
		{Service{Configure: configure, Loader: loader{}}, false},
		{Service{Configure: configure, Loader: loader{}, Files: t.TempDir()}, true},
		{Service{Configure: configure}, true},
	} {
		if err := c.s.check(); (err == nil) != c.ok {
			t.Errorf("loader %v, files %q: %v", c.s.Loader, c.s.Files, err)
		}
	}
}

// TestCheckRefuses runs Check with a Service that has a Loader and no Files
// in a child process, which must fail.
func TestCheckRefuses(t *testing.T) {
	if os.Getenv("PROCTEST_REFUSED") == "1" {
		Check(t, Service{Configure: configure, Loader: loader{}}, nil, nil)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCheckRefuses$")
	cmd.Env = append(os.Environ(), "PROCTEST_REFUSED=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "a Service with a Loader needs Files") {
		t.Errorf("Check passed a Loader without Files: %v\n%s", err, out)
	}
}

func answerTo(c *procv3.CommonResponse) *procv3.ProcessingResponse {
	return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: &procv3.HeadersResponse{Response: c}}}
}

// TestSender checks that the sender refuses a stream that the service ends
// with an error, or without one before Envoy closed it.
func TestSender(t *testing.T) {
	r := policylog.Request{Route: "billing:invoices default", RequestID: "1e639755-0000-4000-8000-000000000000"}
	if _, _, err := sender(Service{Configure: configure})([]byte(`{"context":{}}`), logtest.Case{Direction: "request"}, r); err == nil || !strings.Contains(err.Error(), "ended the stream with") {
		t.Errorf("a document that is none of spg: %v", err)
	}
	// A service that answers the headers and ends the stream at once.
	early := func(s procv3.ExternalProcessor_ProcessServer) error {
		if _, err := s.Recv(); err != nil {
			return err
		}
		return s.Send(answerTo(&procv3.CommonResponse{}))
	}
	if _, err := callWith(early, nil, messages(logtest.Case{Direction: "request"}, r)); err == nil || !strings.Contains(err.Error(), "before Envoy closed it") {
		t.Errorf("an end after the answer: %v", err)
	}
}

// TestJudge checks that the sender refuses answers that break the protocol.
func TestJudge(t *testing.T) {
	headers := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: &procv3.HeadersResponse{Response: &procv3.CommonResponse{}}}}
	piece := func(data string, end bool) *procv3.ProcessingResponse {
		return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestBody{RequestBody: &procv3.BodyResponse{Response: &procv3.CommonResponse{
			BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_StreamedResponse{StreamedResponse: &procv3.StreamedBodyResponse{Body: []byte(data), EndOfStream: end}}},
		}}}}
	}
	reject := func(details string) *procv3.ProcessingResponse {
		return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ImmediateResponse{ImmediateResponse: &procv3.ImmediateResponse{Body: []byte("request_invalid"), Details: details}}}
	}
	for _, c := range []struct {
		name    string
		answers []*procv3.ProcessingResponse
		body    string
	}{
		{"no answer", nil, ""},
		{"a body without a request body", []*procv3.ProcessingResponse{headers, piece("x", true)}, ""},
		{"no answer to the headers", []*procv3.ProcessingResponse{piece("{}", false), piece("", true)}, "{}"},
		{"a changed body", []*procv3.ProcessingResponse{headers, piece("{ }", false), piece("", true)}, "{}"},
		{"the end in the last piece", []*procv3.ProcessingResponse{headers, piece("{}", true)}, "{}"},
		{"no end", []*procv3.ProcessingResponse{headers, piece("{}", false)}, "{}"},
		{"a piece after the end", []*procv3.ProcessingResponse{headers, piece("{}", false), piece("", true), piece("", false)}, "{}"},
		{"a piece that is too large", []*procv3.ProcessingResponse{headers, piece(strings.Repeat("x", largest+1), false), piece("", true)}, strings.Repeat("x", largest+1)},
		{"a rejection with other details", []*procv3.ProcessingResponse{reject("other")}, "{}"},
		{"a rejection after the headers", []*procv3.ProcessingResponse{headers, reject("spg.request_invalid")}, "{}"},
		{"an answer after a rejection", []*procv3.ProcessingResponse{reject("spg.request_invalid"), piece("", true)}, "{}"},
		{"headers that change", []*procv3.ProcessingResponse{answerTo(&procv3.CommonResponse{HeaderMutation: &procv3.HeaderMutation{RemoveHeaders: []string{"x-a"}}}), piece("{}", false), piece("", true)}, "{}"},
		{"headers that replace", []*procv3.ProcessingResponse{answerTo(&procv3.CommonResponse{Status: procv3.CommonResponse_CONTINUE_AND_REPLACE}), piece("{}", false), piece("", true)}, "{}"},
		{"a body in the answer to the headers", []*procv3.ProcessingResponse{answerTo(&procv3.CommonResponse{BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_Body{Body: []byte("{}")}}}), piece("{}", false), piece("", true)}, "{}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := judge(c.answers, []byte(c.body)); err == nil {
				t.Error("the answers pass")
			}
		})
	}
	if a, err := judge([]*procv3.ProcessingResponse{headers, piece("{", false), piece("}", false), piece("", true)}, []byte("{}")); err != nil || a != (logtest.Answer{}) {
		t.Errorf("a body in pieces: %v, %v", a, err)
	}
}

// recorder is a policy that keeps the request it checks and the time its
// check had left, and rejects a body with "bad" with the detail body /a: enum.
type recorder struct {
	mu   sync.Mutex
	seen *extproc.Request
	left time.Duration
}

func (p *recorder) configure(*policylog.Document) (extproc.Instance, error) { return p, nil }

func (p *recorder) Report() bool { return false }

func (p *recorder) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	r.Step("counted", map[string]int{"values": 1})
	return 1, nil
}

func (p *recorder) Check(ctx context.Context, r *extproc.Request) (extproc.Outcome, error) {
	deadline, _ := ctx.Deadline()
	p.mu.Lock()
	seen := *r
	p.seen, p.left = &seen, time.Until(deadline)
	p.mu.Unlock()
	o := extproc.Outcome{Operation: "POST /a"}
	if bytes.Contains(r.Body, []byte("bad")) {
		o.Violations, o.Total = []extproc.Violation{{Code: "request_invalid", Status: 400, In: "body", At: "/a", Rule: "enum"}}, 1
	}
	return o, nil
}

func (p *recorder) request() (*extproc.Request, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen, p.left
}

// TestDo checks that Do sends the headers in their order with their
// repeats, and returns the status, the code, the detail, the passed body and
// the lines.
func TestDo(t *testing.T) {
	large := bytes.Repeat([]byte("0123456789abcdef"), 200<<10/16) // more than three pieces
	for _, c := range []struct {
		name        string
		call        Call
		headers     []extproc.Header // what the policy sees
		want        Result           // without the lines
		lines, none []string         // what the lines hold, and what not
	}{
		{
			name: "a body that passes, in pieces",
			call: Call{Path: "/a?b", Headers: []extproc.Header{{Name: "x-b", Value: "2"}, {Name: "x-a", Value: "1"}, {Name: "x-b", Value: "3"}}, Body: large},
			headers: []extproc.Header{
				{Name: ":method", Value: "POST"}, {Name: ":path", Value: "/a?b"}, {Name: "x-b", Value: "2"}, {Name: "x-a", Value: "1"}, {Name: "x-b", Value: "3"}, {Name: "content-length", Value: strconv.Itoa(len(large))},
			},
			want:  Result{Passed: large},
			lines: []string{`"result":"passed"`, `"operation":"POST /a"`},
			none:  []string{`"policy_step"`},
		},
		{
			name:    "a content-length of the call",
			call:    Call{Method: "PUT", Headers: []extproc.Header{{Name: "content-length", Value: "2"}}, Body: []byte("ok")},
			headers: []extproc.Header{{Name: ":method", Value: "PUT"}, {Name: ":path", Value: "/"}, {Name: "content-length", Value: "2"}},
			want:    Result{Passed: []byte("ok")},
		},
		{
			name:    "a request without a body",
			call:    Call{Method: "GET"},
			headers: []extproc.Header{{Name: ":method", Value: "GET"}, {Name: ":path", Value: "/"}},
			want:    Result{},
		},
		{
			name:  "a rejection with its detail, at the level debug",
			call:  Call{LogLevel: policylog.Debug, Headers: []extproc.Header{{Name: "x-correlation-id", Value: "c-1"}}, Body: []byte("bad")},
			want:  Result{Status: 400, Code: "request_invalid", Detail: "body /a: enum"},
			lines: []string{`"result":"rejected"`, `"policy_step"`, `"correlationId":"c-1"`},
		},
		{
			name:  "too large",
			call:  Call{MaxRequestBytes: 2, Body: []byte("bad")},
			want:  Result{Status: 413, Code: "request_too_large"},
			lines: []string{`"result":"rejected"`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &recorder{}
			got, err := Do(Service{Configure: p.configure}, c.call)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != c.want.Status || got.Code != c.want.Code || got.Detail != c.want.Detail || !bytes.Equal(got.Passed, c.want.Passed) {
				t.Errorf("got %d %q %q and %d bytes, want %d %q %q and %d bytes", got.Status, got.Code, got.Detail, len(got.Passed), c.want.Status, c.want.Code, c.want.Detail, len(c.want.Passed))
			}
			if (got.Passed == nil) != (c.want.Passed == nil) {
				t.Errorf("passed %v, want %v", got.Passed == nil, c.want.Passed == nil)
			}
			if c.headers != nil {
				r, left := p.request()
				if r == nil || !slices.Equal(r.Headers, c.headers) || !bytes.Equal(r.Body, c.call.Body) {
					t.Errorf("the policy saw %+v", r)
				}
				// The time limit is 500 ms, as in the log test.
				if left <= 100*time.Millisecond || left > 500*time.Millisecond {
					t.Errorf("the check had %v left", left)
				}
			}
			for _, s := range c.lines {
				if !bytes.Contains(got.Lines, []byte(s)) {
					t.Errorf("the lines lack %s:\n%s", s, got.Lines)
				}
			}
			for _, s := range c.none {
				if bytes.Contains(got.Lines, []byte(s)) {
					t.Errorf("the lines hold %s:\n%s", s, got.Lines)
				}
			}
			if !bytes.Contains(got.Lines, []byte(`"event":"stopped"`)) {
				t.Errorf("the lines end before the stop:\n%s", got.Lines)
			}
		})
	}
	if _, err := Do(Service{Configure: configure, Loader: loader{}}, Call{}); err == nil || !strings.Contains(err.Error(), "a Service with a Loader needs Files") {
		t.Errorf("a Loader without Files: %v", err)
	}
	if _, err := Do(Service{Configure: configure}, Call{Config: "{"}); err == nil {
		t.Error("a configuration that is no JSON passes")
	}
}

// Do hands the contracts of the API to the service.
func TestDoWithContracts(t *testing.T) {
	var got []policylog.Contract
	s := Service{Configure: func(d *policylog.Document) (extproc.Instance, error) {
		got = d.Contracts
		return &recorder{}, nil
	}}
	for _, want := range [][]policylog.Contract{nil, {}, {{ClientID: "client-a"}}} {
		if _, err := Do(s, Call{Contracts: want}); err != nil || (got == nil) != (want == nil) || len(got) != len(want) {
			t.Errorf("%v: the service got %#v, want %#v", err, got, want)
		}
	}
}

// TestRead checks what read takes from a rejection: the detail as the only
// dynamic metadata.
func TestRead(t *testing.T) {
	reject := func(metadata map[string]any) *procv3.ProcessingResponse {
		r := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ImmediateResponse{ImmediateResponse: &procv3.ImmediateResponse{
			Status: &typev3.HttpStatus{Code: 400}, Body: []byte("request_invalid"), Details: "spg.request_invalid",
		}}}
		if metadata != nil {
			r.DynamicMetadata, _ = structpb.NewStruct(metadata)
		}
		return r
	}
	detail := map[string]any{"symplegate": map[string]any{"detail": "body /a: enum"}}
	if a, err := read([]*procv3.ProcessingResponse{reject(detail)}, true); err != nil || a.status != 400 || a.code != "request_invalid" || a.detail != "body /a: enum" || a.passed != nil {
		t.Errorf("a rejection with a detail: %+v, %v", a, err)
	}
	if a, err := read([]*procv3.ProcessingResponse{reject(nil)}, true); err != nil || a.detail != "" {
		t.Errorf("a rejection without a detail: %+v, %v", a, err)
	}
	for _, m := range []map[string]any{
		{"symplegate": map[string]any{"detail": "x", "other": "y"}},
		{"symplegate": map[string]any{"detail": "x"}, "other": map[string]any{}},
		{"symplegate": map[string]any{"detail": 1}},
		{"symplegate": map[string]any{"detail": ""}},
		{"other": map[string]any{"detail": "x"}},
	} {
		if _, err := read([]*procv3.ProcessingResponse{reject(m)}, true); err == nil {
			t.Errorf("the metadata %v pass", m)
		}
	}
	// A request with a body needs the end of the body, as a piece of its
	// own, also when no other piece came.
	headers := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: &procv3.HeadersResponse{Response: &procv3.CommonResponse{}}}}
	end := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestBody{RequestBody: &procv3.BodyResponse{Response: &procv3.CommonResponse{
		BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_StreamedResponse{StreamedResponse: &procv3.StreamedBodyResponse{EndOfStream: true}}},
	}}}}
	if a, err := read([]*procv3.ProcessingResponse{headers}, true); err == nil {
		t.Errorf("a body without its end passes: %+v", a)
	}
	if a, err := read([]*procv3.ProcessingResponse{headers, end}, true); err != nil || a.status != 0 || a.passed == nil || len(a.passed) != 0 {
		t.Errorf("the end of the body alone: %+v, %v", a, err)
	}
}
