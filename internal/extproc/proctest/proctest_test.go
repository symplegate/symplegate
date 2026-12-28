package proctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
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

// TestLibrary checks that the library writes the lines of spec 003 for every
// result, with a value of the marker in the body that the policy reads.
func TestLibrary(t *testing.T) {
	reject, report := `{"mode":"reject"}`, `{"mode":"report"}`
	valid, bad, fails := `{"a":"`+logtest.Marker+`"}`, `{"a":"bad","b":"`+logtest.Marker+`"}`, `{"a":"fail","b":"`+logtest.Marker+`"}`
	large := `{"a":"` + strings.Repeat(logtest.Marker, 1<<20/len(logtest.Marker)) + `"}`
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
	withDocument := `{"mode":"reject","document":"` + extproc.FilesDir + `billing/@0123456789ab/openapi.yaml"}`
	brokenDocument := `{"mode":"reject","document":"` + extproc.FilesDir + `billing/@aaaaaaaaaaaa/openapi.yaml"}`
	Check(t, Service{Configure: configure, Loader: loader{}, Files: files}, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}, []logtest.Case{
		{Name: "passed against a document", Config: withDocument, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "rejected against a document", Config: withDocument, Body: bad, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "a document that cannot be loaded", Config: brokenDocument, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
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
	})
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
		t.Errorf("a document that is none of gwr: %v", err)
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
		{"a rejection after the headers", []*procv3.ProcessingResponse{headers, reject("gwr.request_invalid")}, "{}"},
		{"an answer after a rejection", []*procv3.ProcessingResponse{reject("gwr.request_invalid"), piece("", true)}, "{}"},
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
