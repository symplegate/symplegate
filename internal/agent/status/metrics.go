package status

import (
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics are the metrics of the agent (spec 004, Metrics).
type Metrics struct {
	Registry *prometheus.Registry
	errors   *prometheus.CounterVec
	// EnvoyLive is 1 if Envoy's /ready answers 200.
	EnvoyLive prometheus.Gauge
}

// NewMetrics returns the metrics of an agent with a version that reads the
// formats of bundles and stands next to an Envoy.
func NewMetrics(version, formats, envoy string) *Metrics {
	m := &Metrics{
		Registry:  prometheus.NewRegistry(),
		errors:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gwr_agent_errors_total", Help: "Status codes of level warning and error."}, []string{"code"}),
		EnvoyLive: prometheus.NewGauge(prometheus.GaugeOpts{Name: "gwr_agent_envoy_live", Help: "1 if Envoy's /ready answers 200."}),
	}
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "gwr_agent_build_info", Help: "Always 1, with the version of the agent, the formats of bundles that it reads and the configured version of Envoy.",
		ConstLabels: prometheus.Labels{"version": version, "formats": formats, "envoy": envoy},
	})
	info.Set(1)
	m.Registry.MustRegister(info, m.errors, m.EnvoyLive)
	return m
}
