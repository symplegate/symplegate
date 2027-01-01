// Package logline writes the log lines of the frames, with every field that the
// spec fixes (spec 003, Logging of custom policies). It is internal: a policy
// hands its verdict to a frame and writes no line itself (spec 019, The SDK).
package logline

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/sdk/policylog"
)

// The events of the lines for a request.
const (
	eventPolicy = "policy"
	eventStep   = "policy_step"
)

// Line is one line of the log, with the fields in the order of the spec. A
// field without a value is left out, as in a line of a service, which has no
// instance (spec 003, Logging of custom policies).
type Line struct {
	Time          string           `json:"time"`
	Level         policylog.Level  `json:"level"`
	Event         string           `json:"event"`
	Result        policylog.Result `json:"result,omitempty"`
	Effect        string           `json:"effect,omitempty"`
	Message       string           `json:"message,omitempty"`
	Gateway       string           `json:"gateway,omitempty"`
	Environment   string           `json:"environment,omitempty"`
	Group         string           `json:"group,omitempty"`
	API           string           `json:"api,omitempty"`
	Route         string           `json:"route,omitempty"`
	Direction     string           `json:"direction,omitempty"`
	Policy        string           `json:"policy,omitempty"`
	Version       string           `json:"version,omitempty"`
	ID            string           `json:"id,omitempty"`
	Type          string           `json:"type"`
	Runtime       string           `json:"runtime"`
	ClientID      string           `json:"clientId,omitempty"`
	Plan          string           `json:"plan,omitempty"`
	RequestID     string           `json:"requestId,omitempty"`
	CorrelationID string           `json:"correlationId,omitempty"`
	TraceID       string           `json:"traceId,omitempty"`
	Code          string           `json:"code,omitempty"`
	Status        int              `json:"status,omitempty"`
	DurationMs    *float64         `json:"durationMs,omitempty"`
	Data          any              `json:"data,omitempty"`
}

// Log writes the lines of one instance.
type Log struct {
	Context policylog.Context
	Type    string // of the implementation: wasm or extProc
	Runtime string // the digest of the module or the name of the service
	// Write gets every line that the level of the context lets through,
	// without a line feed.
	Write func(policylog.Level, []byte)
	Now   func() time.Time
}

// Verdict writes the line of a request. effect counts only for a failure.
func (l *Log) Verdict(r policylog.Request, v policylog.Verdict, effect string, took time.Duration) {
	line := l.request(v.Result.Level(), eventPolicy, r)
	ms := float64(took.Microseconds()) / 1000
	line.Result, line.Message, line.Data, line.DurationMs = v.Result, v.Message, v.Data, &ms
	line.Code, line.Status = v.Code, v.Status
	if v.Result == policylog.Failed {
		line.Effect = effect
	}
	if line.Effect == policylog.EffectPassed {
		line.Code, line.Status = "", 0 // the client gets no answer of the policy
	}
	l.write(line)
}

// Step writes a step on the way to a verdict, at the level debug.
func (l *Log) Step(r policylog.Request, message string, data any) {
	line := l.request(policylog.Debug, eventStep, r)
	line.Message, line.Data = message, data
	l.write(line)
}

// Event writes a line about the life cycle of the instance.
func (l *Log) Event(level policylog.Level, event, message string, data any) {
	line := l.line(level, event)
	line.Message, line.Data = message, data
	l.write(line)
}

func (l *Log) request(level policylog.Level, event string, r policylog.Request) Line {
	line := l.line(level, event)
	line.Route, line.Direction = r.Route, r.Direction
	line.ClientID, line.Plan = r.ClientID, r.Plan
	line.RequestID, line.CorrelationID, line.TraceID = r.RequestID, CorrelationID(r.CorrelationID, r.RequestID), TraceID(r.Traceparent)
	return line
}

func (l *Log) line(level policylog.Level, event string) Line {
	c := l.Context
	name, version, _ := strings.Cut(c.Definition, "@")
	return Line{
		Time: l.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Level: level, Event: event,
		Gateway: c.Gateway, Environment: c.Environment, Group: c.Group, API: c.API,
		Policy: name, Version: version, ID: c.ID, Type: l.Type, Runtime: l.Runtime,
	}
}

func (l *Log) write(line Line) {
	if !l.Context.LogLevel.Writes(line.Level) {
		return
	}
	out, failed := encode(line)
	if failed != nil {
		// Its text could name a value.
		line.Data = nil
		line.Message = strings.TrimSpace(line.Message + fmt.Sprintf(" (data left out: %T)", failed))
		out, _ = encode(line)
	}
	l.Write(line.Level, out)
}

// encode returns a line as JSON, or the error or the panic with which its data
// ended that. What is wrong with a line does not change what becomes of a
// request.
func encode(line Line) (out []byte, failed any) {
	defer func() {
		if r := recover(); r != nil {
			failed = r
		}
	}()
	out, err := json.Marshal(line)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CorrelationID returns the ID that the client sent, or that of the request
// if the client sent none of the allowed form.
func CorrelationID(sent, request string) string {
	if sent != "" && len(sent) <= 128 && only(sent, letters+strings.ToUpper(letters)+digits+"._:-") {
		return sent
	}
	return request
}

// TraceID returns the trace ID in the header traceparent, "" if the header is
// none of W3C Trace Context.
func TraceID(traceparent string) string {
	hex := func(s string, n int) bool { return len(s) == n && only(s, digits+"abcdef") }
	p := strings.Split(traceparent, "-")
	if len(p) < 4 || !hex(p[0], 2) || !hex(p[1], 32) || !hex(p[2], 16) || !hex(p[3], 2) || p[0] == "ff" || only(p[1], "0") {
		return ""
	}
	return p[1]
}

// Crash describes a panic that was caught by its type: its text can hold a
// value of the request.
func Crash(recovered any) string { return fmt.Sprintf("internal error: %T", recovered) }

const (
	digits  = "0123456789"
	letters = "abcdefghijklmnopqrstuvwxyz"
)

// only reports whether s has no other characters than those of set.
func only(s, set string) bool { return strings.Trim(s, set) == "" }
