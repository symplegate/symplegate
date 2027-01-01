package status

import (
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics are the metrics of the agent (spec 004, Metrics).
type Metrics struct {
	Registry *prometheus.Registry
	errors   *prometheus.CounterVec
	// EnvoyLive is 1 if Envoy's /ready answers 200.
	EnvoyLive prometheus.Gauge
	// Throttled counts the answers with 429.
	Throttled prometheus.Counter
	// Changes counts the ends of changes: applied, refused by the agent, or
	// rejected by Envoy. Duration is how long the applied ones took.
	Changes   *prometheus.CounterVec
	Duration  prometheus.Histogram
	signature *prometheus.CounterVec
	status    atomic.Pointer[Status]
}

// The results of a check of signatures.
const (
	Valid   = "valid"
	Invalid = "invalid"
	Missing = "missing"
)

// Signature counts a check of the signatures of a class of artifacts: bundle,
// wasm or state.
func (m *Metrics) Signature(class, result string) { m.signature.WithLabelValues(class, result).Inc() }

// NewMetrics returns the metrics of an agent with a version that reads the
// formats of bundles and stands next to an Envoy.
func NewMetrics(version, formats, envoy string) *Metrics {
	m := &Metrics{
		Registry:  prometheus.NewRegistry(),
		errors:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "spg_agent_errors_total", Help: "Status codes of level warning and error."}, []string{"code"}),
		EnvoyLive: prometheus.NewGauge(prometheus.GaugeOpts{Name: "spg_agent_envoy_live", Help: "1 if Envoy's /ready answers 200."}),
		Throttled: prometheus.NewCounter(prometheus.CounterOpts{Name: "spg_agent_registry_throttled_total", Help: "Answers with 429, also of the token service or the storage of a registry."}),
		signature: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "spg_agent_signature_checks_total", Help: "Checks of signatures."}, []string{"class", "result"}),
		Changes:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "spg_agent_apply_total", Help: "Bundles, time slices and new values of credentials by outcome."}, []string{"result"}),
		Duration: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "spg_agent_apply_duration_seconds", Help: "From the check of the tag to the last confirmation of Envoy.",
			Buckets: []float64{0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300, 600}}),
	}
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "spg_agent_build_info", Help: "Always 1, with the version of the agent, the formats of bundles that it reads and the configured version of Envoy.",
		ConstLabels: prometheus.Labels{"version": version, "formats": formats, "envoy": envoy},
	})
	info.Set(1)
	m.SetStatus(&Status{})
	m.Registry.MustRegister(info, m.errors, m.EnvoyLive, m.Throttled, m.signature, m.Changes, m.Duration, m)
	for _, result := range []string{"applied", "refused", "rejected"} {
		m.Changes.WithLabelValues(result)
	}
	return m
}
