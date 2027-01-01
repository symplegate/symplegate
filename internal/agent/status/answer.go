package status

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Status is the answer of /status (spec 004, Endpoints).
type Status struct {
	Gateway     string `json:"gateway"`
	Bundle      string `json:"bundle,omitempty"`
	Environment string `json:"environment"`
	// Desired is the bundle that the tag names, nil before the first answer of
	// the registry, and Applied the one that Envoy has confirmed.
	Desired   *Bundle `json:"desired,omitempty"`
	Applied   *Bundle `json:"applied,omitempty"`
	NextSlice *Slice  `json:"nextSlice,omitempty"`
	InSync    bool    `json:"inSync"`
	Agent     struct {
		Version string `json:"version"`
		Formats []int  `json:"formats"`
	} `json:"agent"`
	Envoy struct {
		Live      bool   `json:"live"`
		Confirmed bool   `json:"confirmed"`
		Version   string `json:"version,omitempty"`
	} `json:"envoy"`
	Credentials struct {
		Total   int      `json:"total"`
		Missing []string `json:"missing"`
	} `json:"credentials"`
	Certificates []Certificate `json:"certificates"`
	LastError    *Last         `json:"lastError,omitempty"`
}

// Bundle is a bundle in Status. At and Slice are those of the applied one.
type Bundle struct {
	Digest   string    `json:"digest"`
	Revision string    `json:"revision,omitempty"`
	At       time.Time `json:"at,omitzero"`
	Slice    *Slice    `json:"slice,omitempty"`
}

// Slice is a time slice. Slice 0 has no instant.
type Slice struct {
	Index int       `json:"index"`
	From  time.Time `json:"from,omitzero"`
}

// Certificate says when a certificate ends, by the id of its credential.
type Certificate struct {
	ID       string    `json:"id"`
	NotAfter time.Time `json:"notAfter"`
}

// The metrics that say the same as Status. One without a value is absent.
var (
	bundleInfo = describe("bundle_info", "Always 1, with the bundle that the tag names and the applied one.", "state", "digest", "revision")
	inSync     = describe("in_sync", "1 if Envoy runs the bundle that the tag names, in the time slice that holds.")
	slice      = describe("slice", "Number of the applied time slice.")
	sliceFrom  = describe("slice_from_timestamp_seconds", "When the applied time slice began; absent for slice 0.")
	nextSlice  = describe("next_slice_timestamp_seconds", "When the next time slice begins; absent if there is none.")
	lastApply  = describe("last_apply_timestamp_seconds", "When the agent applied the applied bundle.")
	missing    = describe("credentials_missing", "Credentials of the applied bundle without a usable value.")
	ends       = describe("certificate_expiry_timestamp_seconds", "When the certificates end that Envoy presents to backends.", "credential")
)

func describe(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc("spg_agent_"+name, help, labels, nil)
}

// Describe implements prometheus.Collector: Status is one, so that nobody ever
// sees a part of an old status with a part of a new one.
func (m *Metrics) Describe(c chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{bundleInfo, inSync, slice, sliceFrom, nextSlice, lastApply, missing, ends} {
		c <- d
	}
}

// Collect implements prometheus.Collector.
func (m *Metrics) Collect(c chan<- prometheus.Metric) {
	s := m.Status()
	set := func(d *prometheus.Desc, v float64, labels ...string) {
		c <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	at := func(d *prometheus.Desc, t time.Time, labels ...string) {
		if !t.IsZero() {
			set(d, float64(t.Unix()), labels...)
		}
	}
	set(inSync, map[bool]float64{true: 1}[s.InSync])
	set(missing, float64(len(s.Credentials.Missing)))
	if b := s.Desired; b != nil {
		set(bundleInfo, 1, "desired", b.Digest, b.Revision)
	}
	if b := s.Applied; b != nil {
		set(bundleInfo, 1, "applied", b.Digest, b.Revision)
		set(slice, float64(b.Slice.Index))
		at(sliceFrom, b.Slice.From)
		at(lastApply, b.At)
	}
	if s.NextSlice != nil {
		at(nextSlice, s.NextSlice.From)
	}
	for _, e := range s.Certificates {
		at(ends, e.NotAfter, e.ID)
	}
}

// SetStatus replaces the status.
func (m *Metrics) SetStatus(s *Status) { m.status.Store(s) }

// Status returns the last status. Nobody may change it.
func (m *Metrics) Status() *Status { return m.status.Load() }
