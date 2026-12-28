package status

import (
	"time"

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
	signature *prometheus.CounterVec
	missing   prometheus.Gauge
	ends      *prometheus.GaugeVec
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

// Credentials says how many credentials of the applied bundle have no usable
// value, and when its certificates end, by the id of the credential.
func (m *Metrics) Credentials(unusable int, ends map[string]time.Time) {
	m.missing.Set(float64(unusable))
	m.ends.Reset()
	for id, end := range ends {
		m.ends.WithLabelValues(id).Set(float64(end.Unix()))
	}
}

// NewMetrics returns the metrics of an agent with a version that reads the
// formats of bundles and stands next to an Envoy.
func NewMetrics(version, formats, envoy string) *Metrics {
	m := &Metrics{
		Registry:  prometheus.NewRegistry(),
		errors:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gwr_agent_errors_total", Help: "Status codes of level warning and error."}, []string{"code"}),
		EnvoyLive: prometheus.NewGauge(prometheus.GaugeOpts{Name: "gwr_agent_envoy_live", Help: "1 if Envoy's /ready answers 200."}),
		Throttled: prometheus.NewCounter(prometheus.CounterOpts{Name: "gwr_agent_registry_throttled_total", Help: "Answers with 429, also of the token service or the storage of a registry."}),
		signature: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gwr_agent_signature_checks_total", Help: "Checks of signatures."}, []string{"class", "result"}),
		missing:   prometheus.NewGauge(prometheus.GaugeOpts{Name: "gwr_agent_credentials_missing", Help: "Credentials of the applied bundle without a usable value."}),
		ends:      prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "gwr_agent_certificate_expiry_timestamp_seconds", Help: "When the certificates end that Envoy presents to backends."}, []string{"credential"}),
	}
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "gwr_agent_build_info", Help: "Always 1, with the version of the agent, the formats of bundles that it reads and the configured version of Envoy.",
		ConstLabels: prometheus.Labels{"version": version, "formats": formats, "envoy": envoy},
	})
	info.Set(1)
	m.Registry.MustRegister(info, m.errors, m.EnvoyLive, m.Throttled, m.signature, m.missing, m.ends)
	return m
}
