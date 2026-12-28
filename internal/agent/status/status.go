// Package status is how the agent says what happens: the status codes, the
// log, the metrics and the answer of /status (spec 004). None of them ever
// holds a credential value, a token or the content of a file, so no other
// package of the agent writes to the log or to standard output.
package status

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"
)

// Code is a status code (spec 004, Status codes).
type Code string

const (
	Config             Code = "AGENT_CONFIG"
	Bootstrap          Code = "AGENT_BOOTSTRAP"
	Registry           Code = "AGENT_REGISTRY"
	Signature          Code = "AGENT_SIGNATURE"
	StateSignature     Code = "AGENT_STATE_SIGNATURE"
	Target             Code = "AGENT_TARGET"
	Partial            Code = "AGENT_PARTIAL"
	Format             Code = "AGENT_FORMAT"
	Version            Code = "AGENT_VERSION"
	UnknownField       Code = "AGENT_FORMAT_UNKNOWN_FIELD"
	EnvoyVersion       Code = "AGENT_ENVOY_VERSION"
	EnvoyMismatch      Code = "AGENT_ENVOY_MISMATCH"
	Content            Code = "AGENT_CONTENT"
	Source             Code = "AGENT_SOURCE"
	Artifact           Code = "AGENT_ARTIFACT"
	ServiceMissing     Code = "AGENT_SERVICE_MISSING"
	SecretStore        Code = "AGENT_SECRET_STORE"
	CredentialMissing  Code = "AGENT_CREDENTIAL_MISSING"
	CredentialForm     Code = "AGENT_CREDENTIAL_MALFORMED"
	CertificateExpired Code = "AGENT_CERTIFICATE_EXPIRED"
	EnvoyUnavailable   Code = "AGENT_ENVOY_UNAVAILABLE"
	EnvoyWarming       Code = "AGENT_ENVOY_WARMING"
	EnvoyRejected      Code = "AGENT_ENVOY_REJECTED"
	EnvoyTimeout       Code = "AGENT_ENVOY_TIMEOUT"
	SliceRejected      Code = "AGENT_SLICE_REJECTED"
	Drift              Code = "AGENT_DRIFT"
	Storage            Code = "AGENT_STORAGE"
)

// Problem is something with a status code.
type Problem struct {
	Code Code
	// Warning is false for an error.
	Warning bool
	// Text says what happened, in words that hold no secret.
	Text string
	// Digest, Revision, File and Credential name what it is about, each "" if
	// it is about none.
	Digest, Revision, File, Credential string
	// Slice is the number of a time slice, "" if it is not about one.
	Slice string
}

func (p *Problem) Error() string { return string(p.Code) + ": " + p.Text }

// Last is the last problem that was reported, for /status.
type Last struct {
	Code Code      `json:"code"`
	At   time.Time `json:"at"`
}

// Reporter writes the log and counts the problems.
type Reporter struct {
	log *slog.Logger
	now func() time.Time
	*Metrics

	mu   sync.Mutex
	last *Last
}

// NewReporter returns a reporter that writes JSON lines to w.
func NewReporter(w io.Writer, now func() time.Time, m *Metrics) *Reporter {
	return &Reporter{log: slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{ReplaceAttr: names})), now: now, Metrics: m}
}

// names calls the fields as the spec does.
func names(groups []string, a slog.Attr) slog.Attr {
	switch a.Key {
	case slog.TimeKey:
		a.Value = slog.TimeValue(a.Value.Time().UTC())
	case slog.MessageKey:
		a.Key = "message"
	case slog.LevelKey:
		a.Value = slog.StringValue(map[slog.Level]string{slog.LevelInfo: "info", slog.LevelWarn: "warning", slog.LevelError: "error"}[a.Value.Any().(slog.Level)])
	}
	return a
}

// Report logs a problem, counts it and keeps it for /status.
func (r *Reporter) Report(p *Problem) {
	level := slog.LevelError
	if p.Warning {
		level = slog.LevelWarn
	}
	r.write(level, p.Text, "code", string(p.Code), "digest", p.Digest, "revision", p.Revision, "slice", p.Slice, "file", p.File, "credential", p.Credential)
	r.errors.WithLabelValues(string(p.Code)).Inc()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = &Last{p.Code, r.now().UTC().Truncate(time.Second)}
}

// Info logs what the agent did. fields are names and values in turn; an empty
// value is left out.
func (r *Reporter) Info(text string, fields ...string) { r.write(slog.LevelInfo, text, fields...) }

func (r *Reporter) write(level slog.Level, text string, fields ...string) {
	line := slog.NewRecord(r.now(), level, short(text), 0)
	for i := 0; i < len(fields); i += 2 {
		if fields[i+1] != "" {
			line.Add(fields[i], short(fields[i+1]))
		}
	}
	_ = r.log.Handler().Handle(context.Background(), line)
}

// longest is the most bytes that a text in the log has.
const longest = 2000

// short cuts a text that is too long: parts of it can come from whoever pushed
// a bundle.
func short(text string) string {
	if len(text) <= longest {
		return text
	}
	end := longest
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + " ..."
}

// Last returns the last problem, nil if there was none.
func (r *Reporter) Last() *Last {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}
