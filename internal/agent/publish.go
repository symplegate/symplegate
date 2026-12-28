package agent

import (
	"maps"
	"slices"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
)

// first returns the status of an agent that has done nothing yet.
func (a *Agent) first(version string) *status.Status {
	c := a.config
	s := &status.Status{Gateway: c.Gateway, Bundle: c.Bundle.Name, Environment: c.Environment}
	s.Agent.Version, s.Agent.Formats = version, []int{bundle.FormatVersion}
	s.Credentials.Missing, s.Certificates = []string{}, []status.Certificate{}
	return s
}

// publish says how things are, in /status and in the metrics.
func (l *loop) publish() {
	s := l.first(l.report.Status().Agent.Version)
	s.Envoy.Version = l.running
	if l.desired != "" {
		s.Desired = &status.Bundle{Digest: l.desired, Revision: l.revision}
	}
	if v := l.applied; v != nil {
		m := v.bundle.Manifest
		from := m.Slices()
		s.Applied = &status.Bundle{Digest: v.bundle.Digest, Revision: m.Revision, At: v.at, Slice: &status.Slice{Index: v.target.Slice, From: from[v.target.Slice]}}
		holds := sliceAt(from)
		if holds+1 < len(from) {
			s.NextSlice = &status.Slice{Index: holds + 1, From: from[holds+1]}
		}
		s.InSync = l.matches && l.written == nil && l.desired == v.bundle.Digest && holds == v.target.Slice
		s.Credentials.Total = len(m.Credentials)
		missing := v.set.Unusable
		if v.fresh != nil {
			missing = slices.Concat(missing, v.fresh.set.Unusable)
		}
		s.Credentials.Missing = append(s.Credentials.Missing, slices.Compact(slices.Sorted(slices.Values(missing)))...)
		for _, id := range slices.Sorted(maps.Keys(v.set.Ends)) {
			s.Certificates = append(s.Certificates, status.Certificate{ID: id, NotAfter: v.set.Ends[id].UTC().Truncate(time.Second)})
		}
	}
	l.report.SetStatus(s)
}
