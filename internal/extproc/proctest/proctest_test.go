package proctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func configure(d *policylog.Document) (extproc.Instance, error) {
	var c struct {
		Mode string `json:"mode"`
	}
	if json.Unmarshal(d.Config, &c) != nil || c.Mode != "reject" && c.Mode != "report" {
		return nil, errors.New("mode is neither reject nor report")
	}
	return &tested{report: c.Mode == "report"}, nil
}

func (p *tested) Report() bool { return p.report }

func (p *tested) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	r.Step("counted the values", map[string]int{"values": 2})
	return 100, nil
}

func (p *tested) Check(_ context.Context, r *extproc.Request) (extproc.Outcome, error) {
	o := extproc.Outcome{Document: "1.0.0", Operation: "POST /invoices"}
	switch {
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
	Check(t, configure, []policylog.Result{policylog.Passed, policylog.Rejected, policylog.Reported, policylog.Unchecked, policylog.Failed}, []logtest.Case{
		{Name: "passed", Config: reject, Body: valid, Want: policylog.Pass("", nil)},
		{Name: "passed without a body", Config: reject, Want: policylog.Pass("", nil)},
		{Name: "rejected", Config: reject, Body: bad, Want: policylog.Reject(400, "request_invalid", "", nil)},
		{Name: "too large", Config: reject, Body: large, Want: policylog.Reject(413, "request_too_large", "", nil)},
		{Name: "reported", Config: report, Body: bad, Want: policylog.Verdict{Result: policylog.Reported, Code: "request_invalid"}},
		{Name: "unchecked", Config: report, Body: large, Want: policylog.Verdict{Result: policylog.Unchecked}},
		{Name: "failed", Config: reject, Body: fails, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
		{Name: "failed and passed", Config: reject, Body: fails, Want: policylog.Fail(""), Effect: policylog.EffectPassed, OnFailure: "allow"},
		{Name: "refused configuration", Config: `{"mode":"other"}`, Body: valid, Want: policylog.Fail(""), Effect: policylog.EffectDenied},
	})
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
