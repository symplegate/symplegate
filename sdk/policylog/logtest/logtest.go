// Package logtest is the log test that every custom policy has to pass,
// whatever it is built as (spec 003, How the rule is enforced).
package logtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/andreaseri/gatewright/sdk/internal/logline"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// Marker stands in every part of a request: a sender puts it into all that a
// policy does not read, a case into the values that its policy reads. No
// correlation ID can hold it.
const Marker = "MARKER<7f3a>"

// Case is a message and what the policy has to do with it.
type Case struct {
	Name      string
	Config    string // JSON, {} if empty
	Contracts []policylog.Contract
	Direction string // request if empty
	Headers   map[string]string
	Body      string
	// Want is the verdict. Message and Data are not compared.
	Want policylog.Verdict
	// Effect is what becomes of the message if the policy fails, and OnFailure
	// what its definition says about that, deny if empty.
	Effect, OnFailure string
}

// Answer is what the client gets from the policy, zero if the message passes.
type Answer struct {
	Status int
	Code   string
}

// Send gives a message to a policy with a document and returns the lines that
// it wrote and its answer. This is all in which the kinds of policies differ.
// It returns an error for a case that it cannot send. Where a test environment
// keeps more than the gateway does, Send takes it away: before the response,
// the headers of the request and the IDs.
type Send func(document []byte, c Case, r policylog.Request) (log []byte, answer Answer, err error)

// levels is the table of the spec, on purpose not taken from policylog.
var levels = map[policylog.Result]policylog.Level{"passed": "info", "rejected": "warning", "reported": "warning", "unchecked": "warning", "failed": "error"}

// lifeCycle are the events of the lines that belong to no message. service
// are those of them that belong to the service, not to an instance; the test
// does not compare their level. types are the kinds of custom policies.
var (
	lifeCycle = []string{"started", "config_loaded", "config_failed", "document_loaded", "document_failed", "certificates_loaded", "certificates_failed", "handshake_failed", "stopped"}
	service   = []string{"started", "document_loaded", "document_failed", "certificates_loaded", "certificates_failed", "handshake_failed", "stopped"}
	types     = []string{"wasm", "extProc", "extAuthz"}
)

// required are the fields that every line for a request has.
var required = []string{"time", "level", "event", "gateway", "environment", "group", "api", "route", "direction", "policy", "version", "id", "type", "runtime", "requestId", "correlationId", "traceId"}

var timeForm = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`)

// Check runs every case at every level. The cases must have all the results
// that the policy can give.
func Check(t *testing.T, results []policylog.Result, cases []Case, send Send) {
	for _, r := range missing(results, cases) {
		t.Errorf("no case has the result %s", r)
	}
	for _, c := range cases {
		for _, level := range []policylog.Level{policylog.Error, policylog.Warning, policylog.Info, policylog.Debug} {
			t.Run(c.Name+"/"+string(level), func(t *testing.T) {
				for _, problem := range c.problems(level, send) {
					t.Error(problem)
				}
			})
		}
	}
}

func missing(results []policylog.Result, cases []Case) []policylog.Result {
	seen := map[policylog.Result]bool{}
	for _, c := range cases {
		seen[c.Want.Result] = true
	}
	var out []policylog.Result
	for _, r := range results {
		if !seen[r] {
			out = append(out, r)
		}
	}
	return out
}

// problems sends the case to a policy with a level and returns what is wrong
// with its lines and its answer.
func (c Case) problems(level policylog.Level, send Send) (out []string) {
	bad := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if c.Direction == "" {
		c.Direction = "request"
	}
	if c.Config == "" {
		c.Config = "{}"
	}
	if c.OnFailure == "" {
		c.OnFailure = "deny"
	}
	context := policylog.Context{
		Gateway: "main", Environment: "test", Group: "billing", API: "billing:invoices", Definition: "tested@1.2.3", ID: "instance",
		Directions: []string{c.Direction}, LogLevel: level, TimeoutMs: 500, OnFailure: c.OnFailure, MaxRequestBytes: 1 << 20, MaxResponseBytes: 1 << 20,
	}
	document, err := json.Marshal(policylog.Document{Config: json.RawMessage(c.Config), Contracts: c.Contracts, Context: context})
	if err != nil {
		bad("the configuration is no JSON: %v", err)
		return out
	}
	r := policylog.Request{
		Route: "billing:invoices default", RequestID: "1e639755-0000-4000-8000-000000000000",
		CorrelationID: Marker, Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-" + Marker,
	}
	log, answer, err := send(document, c, r)
	if err != nil {
		bad("the case cannot be sent: %v", err)
		return out
	}
	want := c.Want.Checked()
	if want.Result == policylog.Reported && want.Code != c.Want.Code {
		bad("the line of a report leaves out the code %q, which has not the form [a-z][a-z0-9_]{0,63}", c.Want.Code)
	}
	if c.Effect == policylog.EffectPassed {
		want.Status, want.Code = 0, ""
	}
	a := Answer{want.Status, want.Code}
	if want.Status == 0 {
		a = Answer{} // the code of a violation that is only reported is in the line alone
	}
	if answer != a {
		bad("the answer is %v, want %v", answer, a)
	}
	if bytes.Contains(log, []byte("MARKER")) {
		bad("the log holds a value of the message:\n%s", log)
	}
	verdicts := 0
	for raw := range bytes.Lines(log) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		fields, line := map[string]any{}, logline.Line{}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if json.Unmarshal(raw, &fields) != nil || d.Decode(&line) != nil {
			bad("no line of the form of the spec: %s", raw)
			continue
		}
		if !line.Level.Valid() || !level.Writes(line.Level) && !slices.Contains(service, line.Event) {
			bad("a line of the level %s at the level %s: %s", line.Level, level, raw)
		}
		if slices.Contains(lifeCycle, line.Event) {
			continue
		}
		if line.Event != "policy" && line.Event != "policy_step" {
			bad("no event of the spec: %s", raw)
			continue
		}
		for _, name := range required {
			if fields[name] == nil {
				bad("%s is missing: %s", name, raw)
			}
		}
		if line.Policy != "tested" || line.Version != "1.2.3" || line.ID != "instance" || line.Direction != c.Direction || line.Route != r.Route ||
			line.Gateway != context.Gateway || line.Environment != context.Environment || line.Group != context.Group || line.API != context.API ||
			!slices.Contains(types, line.Type) || line.Runtime == "" ||
			line.RequestID != r.RequestID || line.CorrelationID != r.RequestID || line.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || !timeForm.MatchString(line.Time) {
			bad("wrong names, IDs or time: %s", raw)
		}
		if line.Event == "policy_step" {
			if line.Level != policylog.Debug {
				bad("a step at the level %s: %s", line.Level, raw)
			}
			continue
		}
		verdicts++
		if line.Result != want.Result || line.Level != levels[want.Result] || line.Code != want.Code || line.Status != want.Status || line.Effect != c.Effect {
			bad("a wrong result: %s", raw)
		}
		if line.DurationMs == nil {
			bad("durationMs is missing: %s", raw)
		}
		if line.Result != policylog.Passed && line.Message == "" {
			bad("the line gives no reason: %s", raw)
		}
	}
	expected := 0
	if level.Writes(levels[want.Result]) {
		expected = 1
	}
	if verdicts != expected {
		bad("%d lines for the message, want %d:\n%s", verdicts, expected, log)
	}
	return out
}
