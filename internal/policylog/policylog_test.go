package policylog

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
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
	for result, want := range map[Result]string{Passed: "info debug", Rejected: "warning info debug", Reported: "warning info debug", Unchecked: "warning info debug", Failed: "error warning info debug"} {
		var got []string
		for _, limit := range []Level{Error, Warning, Info, Debug} {
			l := Log{Context: Context{LogLevel: limit}, Now: time.Now, Write: func(level Level, _ []byte) {
				if level != result.Level() {
					t.Errorf("%s is written at %s", result, level)
				}
				got = append(got, string(limit))
			}}
			l.Verdict(Request{}, Verdict{Result: result}, "", 0)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s has lines at %v, want %s", result, got, want)
		}
	}
	if Level("trace").Valid() || Level("").Valid() || !Error.Valid() {
		t.Error("wrong levels are valid")
	}
}

func TestChecked(t *testing.T) {
	const invalid, none = "the policy rejected without a valid status and code", "the policy gave no result"
	code := strings.Repeat("a", 64)
	for _, c := range []struct{ in, want Verdict }{
		{Pass("m", 1), Pass("m", 1)},
		{Verdict{Result: Passed, Status: 403, Code: "x"}, Pass("", nil)},
		{Verdict{Result: Reported, Status: 200}, Verdict{Result: Reported}},
		{Verdict{Result: Reported, Status: 400, Code: "request_invalid"}, Verdict{Result: Reported, Code: "request_invalid"}},
		{Verdict{Result: Reported, Code: "No Code"}, Verdict{Result: Reported}},
		{Verdict{Result: Unchecked, Code: "x"}, Verdict{Result: Unchecked}},
		{Reject(400, code, "m", 1), Reject(400, code, "m", 1)},
		{Reject(599, "a_9", "", nil), Reject(599, "a_9", "", nil)},
		{Reject(399, "a", "", nil), Fail(invalid)},
		{Reject(600, "a", "", nil), Fail(invalid)},
		{Reject(200, "a", "", nil), Fail(invalid)},
		{Reject(403, "No Contract", "secret", "secret"), Fail(invalid)},
		{Reject(403, "9a", "", nil), Fail(invalid)},
		{Reject(403, "_a", "", nil), Fail(invalid)},
		{Reject(403, "", "", nil), Fail(invalid)},
		{Reject(403, code+"a", "", nil), Fail(invalid)},
		{Fail("m"), Verdict{Result: Failed, Status: 503, Code: "policy_unavailable", Message: "m"}},
		{Verdict{Result: Failed, Message: "m"}, Fail("m")},
		{Verdict{Result: Failed, Code: "policy_overloaded", Message: "m"}, Verdict{Result: Failed, Status: 503, Code: "policy_overloaded", Message: "m"}},
		{Verdict{Result: Failed, Status: 400, Code: "x", Message: "m"}, Fail("m")},
		{Verdict{}, Fail(none)},
		{Verdict{Result: "ok"}, Fail(none)},
	} {
		if got := c.in.Checked(); got != c.want {
			t.Errorf("%+v gives %+v, want %+v", c.in, got, c.want)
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
		Context: Context{Gateway: "main", Environment: "prod", Group: "billing", API: "billing:invoices", Definition: "gwr-oas-validation@1.0.0", ID: "oas", LogLevel: Debug},
		Type:    "extProc", Runtime: "gwr-oas-validation-1-0-0",
		Write: func(_ Level, line []byte) { got = append(got, string(line)) },
		Now:   func() time.Time { return time.Date(2026, 12, 23, 16, 5, 11, 482999999, time.FixedZone("", 3600)) },
	}
	r := Request{Route: "billing:invoices POST /invoices", Direction: "request", ClientID: "orders-app", Plan: "gold", RequestID: id, CorrelationID: "order-4711", Traceparent: "00-" + trace + "-00f067aa0ba902b7-01"}
	l.Verdict(r, Reject(400, "request_invalid", "body /amount/currency: enum", map[string]any{"document": "1.4.2"}), "denied", 3100*time.Microsecond)
	l.Verdict(Request{RequestID: id}, Fail(Crash(errors.New("MARKER"))), "denied", 0)
	l.Verdict(Request{RequestID: id}, Fail("the document is missing"), "passed", 0)
	l.Step(r, "operation found", nil)
	l.Event(Info, "started", "", map[string]string{"build": "1"})
	l.Event(Info, "started", "x", secret{})
	l.Event(Info, "started", "x", bomb{})
	l.Verdict(Request{RequestID: id}, Verdict{Result: Reported, Code: "request_invalid", Message: "m"}, "", 0)
	who := `"gateway":"main","environment":"prod","group":"billing","api":"billing:invoices",`
	policy := `"policy":"gwr-oas-validation","version":"1.0.0","id":"oas","type":"extProc","runtime":"gwr-oas-validation-1-0-0"`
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

// An API without contracts, and a client without a secret, are in a document;
// what the definition does not need is not.
func TestEmptyLists(t *testing.T) {
	for want, contracts := range map[string][]Contract{
		`"config":{}}`:                               nil,
		`"config":{},"contracts":[]}`:                {},
		`"plan":"","status":""}]}`:                   {{}},
		`"plan":"","status":"","secretHashes":[]}]}`: {{SecretHashes: []string{}}},
	} {
		got, err := json.Marshal(Document{Config: json.RawMessage("{}"), Contracts: contracts})
		if err != nil || !strings.HasSuffix(string(got), want) {
			t.Errorf("%v: got %s, want it to end with %s", err, got, want)
		}
	}
}

// A policy starts with a document of a newer gwr.
func TestUnknownFields(t *testing.T) {
	d := Document{}
	if err := json.Unmarshal([]byte(`{"new":1,"context":{"new":{},"logLevel":"info","maxRequestBytes":20971520},"config":{"a":[1]},"contracts":[{"clientId":"x","new":1}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Context.MaxRequestBytes != 20<<20 || string(d.Config) != `{"a":[1]}` || d.Contracts[0].ClientID != "x" {
		t.Errorf("got %+v", d)
	}
}
