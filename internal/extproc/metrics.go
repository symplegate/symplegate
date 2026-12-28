package extproc

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"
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
			Name: "gwr_proc_check_duration_seconds", Help: "Time from the end of the body, or from the headers for an answer before it, to the line, with the wait for memory.",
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
