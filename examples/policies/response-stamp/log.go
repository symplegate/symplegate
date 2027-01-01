package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// document is the JSON that every custom policy gets. A policy ignores fields that it
// does not know: spg can be newer than the policy.
type document struct {
	Context struct {
		Gateway, Environment, Group, API string
		Definition                       string // <name>@<version>
		ID                               string
		Directions                       []string
		LogLevel                         string
		OnFailure                        string // only for a service
	}
	Config json.RawMessage
}

// request is what Envoy says about a request.
type request struct{ route, id, correlation, traceparent, client, plan string }

// line is one line of the log. It holds no header, query or body at any level.
type line struct {
	Time          string         `json:"time"`
	Level         string         `json:"level"`
	Event         string         `json:"event"`
	Result        string         `json:"result,omitempty"`
	Effect        string         `json:"effect,omitempty"`
	Message       string         `json:"message,omitempty"`
	Gateway       string         `json:"gateway,omitempty"`
	Environment   string         `json:"environment,omitempty"`
	Group         string         `json:"group,omitempty"`
	API           string         `json:"api,omitempty"`
	Route         string         `json:"route,omitempty"`
	Direction     string         `json:"direction,omitempty"`
	Policy        string         `json:"policy,omitempty"`
	Version       string         `json:"version,omitempty"`
	ID            string         `json:"id,omitempty"`
	Type          string         `json:"type"`
	Runtime       string         `json:"runtime"`
	ClientID      string         `json:"clientId,omitempty"`
	Plan          string         `json:"plan,omitempty"`
	RequestID     string         `json:"requestId,omitempty"`
	CorrelationID string         `json:"correlationId,omitempty"`
	TraceID       string         `json:"traceId,omitempty"`
	Code          string         `json:"code,omitempty"`
	Status        int            `json:"status,omitempty"`
	DurationMs    *float64       `json:"durationMs,omitempty"`
	Data          map[string]any `json:"data,omitempty"`
}

// line starts a line with the fields of the instance.
func (d *document) line(level, event string) line {
	c := d.Context
	name, version, _ := strings.Cut(c.Definition, "@")
	return line{
		Level: level, Event: event, Gateway: c.Gateway, Environment: c.Environment, Group: c.Group, API: c.API,
		Policy: name, Version: version, ID: c.ID,
	}
}

// The forms that an ID of the client must have. Anything else could be a value that
// does not belong into a log.
var (
	correlationForm = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	traceForm       = regexp.MustCompile(`^([0-9a-f]{2})-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}(-.*)?$`)
)

// verdict completes the line about a request. With a failure, the client gets 503,
// unless the definition of a service says onFailure: allow.
func (d *document) verdict(direction string, r request, failure error, took time.Duration) line {
	l := d.line("info", "policy")
	l.Result, l.Direction = "passed", direction
	if failure != nil {
		l.Level, l.Result, l.Message = "error", "failed", failure.Error()
		l.Effect, l.Code, l.Status = "denied", "policy_unavailable", 503
		if d.Context.OnFailure == "allow" {
			l.Effect, l.Code, l.Status = "passed", "", 0
		}
	}
	l.Route, l.ClientID, l.Plan = r.route, r.client, r.plan
	l.RequestID, l.CorrelationID = r.id, r.id
	if correlationForm.MatchString(r.correlation) {
		l.CorrelationID = r.correlation
	}
	if m := traceForm.FindStringSubmatch(r.traceparent); m != nil && m[1] != "ff" && strings.Trim(m[2], "0") != "" {
		l.TraceID = m[2]
	}
	ms := float64(took.Microseconds()) / 1000
	l.DurationMs = &ms
	return l
}

var levels = map[string]int{"error": 1, "warning": 2, "info": 3, "debug": 4}

// encode returns the line as JSON, or nothing if the level of the instance leaves it
// out.
func (l line) encode(level string) []byte {
	if levels[l.Level] > levels[level] {
		return nil
	}
	l.Time = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	out, _ := json.Marshal(l)
	return out
}
