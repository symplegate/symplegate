package logline

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/symplegate/symplegate/sdk/policylog"
)

const (
	trace = "4bf92f3577b34da6a3ce929d0e0e4736"
	id    = "1e639755-0000-4000-8000-000000000000"
)

func TestTraceID(t *testing.T) {
	for in, want := range map[string]string{
		"00-" + trace + "-00f067aa0ba902b7-01":                      trace,
		"cc-" + trace + "-00f067aa0ba902b7-01-extra":                trace,
		"ff-" + trace + "-00f067aa0ba902b7-01":                      "",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01":   "",
		"00-" + strings.ToUpper(trace) + "-00f067aa0ba902b7-01":     "",
		"00-" + trace[1:] + "-00f067aa0ba902b7-01":                  "",
		"00-" + trace + "-MARKER<7f3a>xxxx-01":                      "",
		"00-" + trace + "-00f067aa0ba902b7":                         "",
		"00-" + trace + "-00f067aa0ba902b7-1":                       "",
		"0-" + trace + "-00f067aa0ba902b7-01":                       "",
		"00-" + trace[:16] + "MARKERMARKERMARK-00f067aa0ba902b7-01": "",
		"MARKER": "", "": "",
	} {
		if got := TraceID(in); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}

func TestCorrelationID(t *testing.T) {
	for in, want := range map[string]string{
		"order-4711": "order-4711", "a_B.9:x": "a_B.9:x", strings.Repeat("a", 128): strings.Repeat("a", 128),
		strings.Repeat("a", 129): id, "a b": id, "MARKER<7f3a>": id, "": id, "é": id, "a\n": id,
	} {
		if got := CorrelationID(in, id); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}

// Which lines a level lets through, and the level of every result.
func TestLevels(t *testing.T) {
	for result, want := range map[policylog.Result]string{policylog.Passed: "info debug", policylog.Rejected: "warning info debug", policylog.Reported: "warning info debug", policylog.Unchecked: "warning info debug", policylog.Failed: "error warning info debug"} {
		var got []string
		for _, limit := range []policylog.Level{policylog.Error, policylog.Warning, policylog.Info, policylog.Debug} {
			l := Log{Context: policylog.Context{LogLevel: limit}, Now: time.Now, Write: func(level policylog.Level, _ []byte) {
				if level != result.Level() {
					t.Errorf("%s is written at %s", result, level)
				}
				got = append(got, string(limit))
			}}
			l.Verdict(policylog.Request{}, policylog.Verdict{Result: result}, "", 0)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s has lines at %v, want %s", result, got, want)
		}
	}
}

type secret struct{}

func (secret) MarshalJSON() ([]byte, error) { return nil, errors.New("MARKER") }

type bomb struct{}

func (bomb) MarshalJSON() ([]byte, error) { panic("MARKER") }

// The lines have the fields of the spec in its order, and never the text of
// an error that could hold a value.
func TestLines(t *testing.T) {
	var got []string
	l := Log{
		Context: policylog.Context{Gateway: "main", Environment: "prod", Group: "billing", API: "billing:invoices", Definition: "spg-oas-validation@1.0.0", ID: "oas", LogLevel: policylog.Debug},
		Type:    "extProc", Runtime: "spg-oas-validation-1-0-0",
		Write: func(_ policylog.Level, line []byte) { got = append(got, string(line)) },
		Now:   func() time.Time { return time.Date(2026, 12, 23, 16, 5, 11, 482999999, time.FixedZone("", 3600)) },
	}
	r := policylog.Request{Route: "billing:invoices POST /invoices", Direction: "request", ClientID: "orders-app", Plan: "gold", RequestID: id, CorrelationID: "order-4711", Traceparent: "00-" + trace + "-00f067aa0ba902b7-01"}
	l.Verdict(r, policylog.Reject(400, "request_invalid", "body /amount/currency: enum", map[string]any{"document": "1.4.2"}), "denied", 3100*time.Microsecond)
	l.Verdict(policylog.Request{RequestID: id}, policylog.Fail(Crash(errors.New("MARKER"))), "denied", 0)
	l.Verdict(policylog.Request{RequestID: id}, policylog.Fail("the document is missing"), "passed", 0)
	l.Step(r, "operation found", nil)
	l.Event(policylog.Info, "started", "", map[string]string{"build": "1"})
	l.Event(policylog.Info, "started", "x", secret{})
	l.Event(policylog.Info, "started", "x", bomb{})
	l.Verdict(policylog.Request{RequestID: id}, policylog.Report("request_invalid", "m", nil), "", 0)
	who := `"gateway":"main","environment":"prod","group":"billing","api":"billing:invoices",`
	policy := `"policy":"spg-oas-validation","version":"1.0.0","id":"oas","type":"extProc","runtime":"spg-oas-validation-1-0-0"`
	ids := `"clientId":"orders-app","plan":"gold","requestId":"` + id + `","correlationId":"order-4711","traceId":"` + trace + `"`
	want := []string{
		`"level":"warning","event":"policy","result":"rejected","message":"body /amount/currency: enum",` + who + `"route":"billing:invoices POST /invoices","direction":"request",` + policy + `,` + ids + `,"code":"request_invalid","status":400,"durationMs":3.1,"data":{"document":"1.4.2"}}`,
		`"level":"error","event":"policy","result":"failed","effect":"denied","message":"internal error: *errors.errorString",` + who + policy + `,"requestId":"` + id + `","correlationId":"` + id + `","code":"policy_unavailable","status":503,"durationMs":0}`,
		`"level":"error","event":"policy","result":"failed","effect":"passed","message":"the document is missing",` + who + policy + `,"requestId":"` + id + `","correlationId":"` + id + `","durationMs":0}`,
		`"level":"debug","event":"policy_step","message":"operation found",` + who + `"route":"billing:invoices POST /invoices","direction":"request",` + policy + `,` + ids + `}`,
		`"level":"info","event":"started",` + who + policy + `,"data":{"build":"1"}}`,
		`"level":"info","event":"started","message":"x (data left out: *json.MarshalerError)",` + who + policy + `}`,
		`"level":"info","event":"started","message":"x (data left out: string)",` + who + policy + `}`,
		`"level":"warning","event":"policy","result":"reported","message":"m",` + who + policy + `,"requestId":"` + id + `","correlationId":"` + id + `","code":"request_invalid","durationMs":0}`,
	}
	for i, line := range got {
		if line != `{"time":"2026-12-23T15:05:11.482Z",`+want[i] {
			t.Errorf("got  %s\nwant {time,%s", line, want[i])
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d lines", len(got))
	}
}
