// Package credentials holds what stands in the files for Envoy in the place of
// the placeholders of a bundle (spec 004, Missing values).
package credentials

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/secrets"
)

// Set is what stands in the place of the placeholders of one bundle.
type Set struct {
	contents map[string]any
	// Unusable are the ids without a usable value in the store, sorted. Envoy can
	// have refused it, too. An old value can still be in use.
	Unusable []string
	// Ends says when the certificates end, by the id of the credential.
	Ends map[string]time.Time
}

// Content returns what stands in the place of a placeholder, or false if the
// agent does not know it.
func (s *Set) Content(id string) (any, bool) {
	v, ok := s.contents[id]
	return v, ok
}

// Load returns the set for a bundle that is to be applied. The problems are what
// is wrong with single credentials. Without a set, they refuse the bundle.
func Load(credentials []bundle.Credential, v secrets.Values, now time.Time) (*Set, []*status.Problem) {
	s, problems := build(credentials, v, nil, now)
	if slices.ContainsFunc(problems, func(p *status.Problem) bool { return !p.Warning }) {
		return nil, problems
	}
	return s, problems
}

// Refresh returns the set for the bundle that runs, after another read of the
// store. A credential of a client without a usable value denies the client, as in
// a new pod; for any other one the content of before stays, if there is one.
func (s *Set) Refresh(credentials []bundle.Credential, v secrets.Values, now time.Time) (*Set, []*status.Problem) {
	return build(credentials, v, s, now)
}

// Keep returns the set with the contents of before for the credentials of a file
// that Envoy has refused, or nil if that changes nothing. A client does not get
// its former secret back.
func (s *Set) Keep(credentials []bundle.Credential, file string, before *Set) *Set {
	paths := map[string]bool{}
	for _, c := range credentials {
		if slices.ContainsFunc(c.Files, func(f string) bool { return f == file || strings.HasSuffix(f, "/"+file) }) {
			paths[c.Path] = true // a certificate and its key change together
		}
	}
	out := &Set{contents: maps.Clone(s.contents), Unusable: slices.Clone(s.Unusable), Ends: maps.Clone(s.Ends)}
	changed := false
	for _, c := range credentials {
		if !paths[c.Path] || c.Format == bundle.FormatHashes || reflect.DeepEqual(s.contents[c.ID], before.contents[c.ID]) {
			continue
		}
		changed = true
		delete(out.contents, c.ID)
		delete(out.Ends, c.ID)
		if old, ok := before.contents[c.ID]; ok {
			out.contents[c.ID] = old
		}
		if end, ok := before.Ends[c.ID]; ok {
			out.Ends[c.ID] = end
		}
		if !slices.Contains(out.Unusable, c.ID) {
			out.Unusable = append(out.Unusable, c.ID)
		}
	}
	if !changed {
		return nil
	}
	slices.Sort(out.Unusable)
	return out
}

func build(credentials []bundle.Credential, v secrets.Values, before *Set, now time.Time) (*Set, []*status.Problem) {
	s := &Set{contents: map[string]any{}, Ends: map[string]time.Time{}}
	var problems []*status.Problem
	for _, c := range credentials {
		content, end, fault := v.Of(c)
		if fault != nil {
			code := status.CredentialForm
			if fault.Missing {
				code = status.CredentialMissing
			}
			client := c.Format == bundle.FormatHashes
			problems = append(problems, &status.Problem{Code: code, Warning: client, Text: fault.Text, Credential: c.ID})
			s.Unusable = append(s.Unusable, c.ID)
			switch {
			case client:
				content = []any{}
			case before != nil:
				content, end = before.contents[c.ID], before.Ends[c.ID]
			}
		}
		if content != nil {
			s.contents[c.ID] = content
		}
		if !end.IsZero() {
			s.Ends[c.ID] = end
			if !now.Before(end) {
				problems = append(problems, &status.Problem{Code: status.CertificateExpired, Warning: true, Credential: c.ID,
					Text: "the certificate ended at " + end.UTC().Format(time.RFC3339)})
			}
		}
	}
	slices.Sort(s.Unusable)
	return s, problems
}
