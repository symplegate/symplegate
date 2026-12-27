package extproc

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// metrics are what the library counts per request (spec 010, Logs and
// metrics).
type metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func newMetrics() *metrics {
	return &metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gwr_proc_requests_total", Help: "Requests by what became of them.",
		}, []string{"policy", "api", "mode", "result", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "gwr_proc_check_duration_seconds", Help: "Time from the end of the body to the verdict, with the wait for memory.",
			Buckets: prometheus.DefBuckets,
		}, []string{"policy", "api"}),
	}
}

// count counts a request. Its verdict is checked, so a failure that let the
// request pass still has its code.
func (m *metrics) count(r record) {
	c := r.config.doc.Context
	name, _, _ := strings.Cut(c.Definition, "@")
	mode := ""
	if r.config.instance != nil {
		mode = "reject"
		if r.config.report {
			mode = "report"
		}
	}
	m.requests.WithLabelValues(name, c.API, mode, string(r.verdict.Result), r.verdict.Code).Inc()
	m.duration.WithLabelValues(name, c.API).Observe(r.took.Seconds())
}

// write writes the line of a request and counts it. Neither may hold or
// change what becomes of the request.
func (s *server) write(r record) {
	defer func() { _ = recover() }()
	if r.config.log != nil {
		r.config.log.Verdict(r.facts, r.verdict, r.effect, r.took)
	}
	s.metrics.count(r)
}

// event writes a line of the service, whatever the level of the instances
// (spec 003, Logging of custom policies).
func (s *server) event(level policylog.Level, event, message string, data any) {
	l := &policylog.Log{Context: policylog.Context{LogLevel: policylog.Debug}, Type: "extProc", Runtime: s.service, Write: s.logs.write, Now: s.now}
	l.Event(level, event, message, data)
}

// instanceLog returns the log of an instance, filtered by its level.
func (s *server) instanceLog(c policylog.Context) *policylog.Log {
	return &policylog.Log{Context: c, Type: "extProc", Runtime: s.service, Write: s.logs.write, Now: s.now}
}
