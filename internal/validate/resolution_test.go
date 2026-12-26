package validate

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// A cause is one finding at its first place in scope, whatever the
// environment that this place is selected for, and counts the environments
// for which one of its places is; only at the key of an API it is one per
// API (spec 002, Reporting).
func TestResolvedByScope(t *testing.T) {
	// A place is a unit, with "=" and what it says there if that is not its
	// name.
	place := func(text string) finding.Finding {
		unit, message, ok := strings.Cut(text, "=")
		if !ok {
			message = unit
		}
		return finding.Finding{Code: "RESOLVE_CONFLICT", Position: finding.Position{File: unit, Line: 1, Column: 1}, Message: message, Units: []finding.Unit{{Kind: finding.UnitGroup, Key: unit, Group: unit, Grouped: true}}}
	}
	at := func(env string, api int, places ...string) chainFinding {
		o := chainFinding{code: "RESOLVE_CONFLICT", severity: finding.Error, ownAPI: true, env: env, chain: chainKey{group: "g", api: fmt.Sprintf("x%d", api), route: resolve.RouteKey{Default: true}}, route: "default"}
		for _, p := range places {
			o.places = append(o.places, place(p))
		}
		return o
	}
	only := func(o chainFinding) chainFinding { o.ownAPI = false; return o }
	// ends is a finding from July on, after the exemptions with these units.
	ends := func(o chainFinding, exemptions ...string) chainFinding {
		o.from = "2027-07-01"
		for _, e := range exemptions {
			o.ended = append(o.ended, place(e))
		}
		return o
	}
	known := func(o chainFinding) chainFinding { o.known = true; return ends(o) }
	for _, tt := range []struct {
		name string
		// scope are the environments each group is selected for.
		scope map[string]string
		found []chainFinding
		want  []string
	}{
		{"one cause of two APIs", map[string]string{"a": "test prod", "x1": "test prod"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("test", 1, "a", "b", "x1"), at("prod", 2, "a", "b", "x2")},
			[]string{"a: a on 2 routes (first: g:x1 default) (in prod, test)"}},
		{"the first place selected in any environment", map[string]string{"a": "test", "b": "prod"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("test", 1, "a", "b", "x1")},
			[]string{"a: a on g:x1 default (in prod, test)"}},
		{"only the environments that count", map[string]string{"b": "prod"},
			[]chainFinding{at("test", 1, "a", "b", "x1"), at("prod", 2, "a", "b", "x2"), at("stage", 3, "a", "b", "x3")},
			[]string{"b: b on g:x2 default (in prod)"}},
		{"at the keys of the APIs", map[string]string{"x1": "prod", "x2": "prod"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("prod", 2, "a", "b", "x2"), at("prod", 3, "a", "b", "x3")},
			[]string{"x1: x1 on g:x1 default (in prod)", "x2: x2 on g:x2 default (in prod)"}},
		{"another place is another cause", map[string]string{"a": "prod"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("prod", 1, "a", "c", "x1")},
			[]string{"a: a on g:x1 default (in prod)"}},
		{"a cause without a place at the API", map[string]string{"x1": "prod"},
			[]chainFinding{only(at("prod", 1, "a", "x1")), only(at("prod", 1, "b", "x1"))},
			[]string{"x1: x1 on g:x1 default (in prod)"}},
		{"causes that differ in the last place, without one at the API", map[string]string{"b": "prod", "c": "prod"},
			[]chainFinding{only(at("prod", 1, "a", "b")), only(at("prod", 1, "a", "c"))},
			[]string{"b: b on g:x1 default (in prod)", "c: c on g:x1 default (in prod)"}},
		{"places selected for different environments", map[string]string{"a": "test", "b": "prod"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("test", 2, "a", "b", "x2")},
			[]string{"a: a on 2 routes (first: g:x1 default) (in prod, test)"}},
		{"environments of two causes", map[string]string{"x1": "prod test stage"},
			[]chainFinding{at("prod", 1, "a", "b", "x1"), at("test", 1, "a", "b", "x1"), at("stage", 1, "a", "c", "x1")},
			[]string{"x1: x1 on g:x1 default (in prod, stage, test)"}},
		{"the first route, whatever the order", map[string]string{"a": "prod"},
			[]chainFinding{at("prod", 3, "a", "x3"), at("prod", 1, "a", "x1"), at("prod", 2, "a", "x2"), at("prod", 1, "a", "x1")},
			[]string{"a: a on 3 routes (first: g:x1 default) (in prod)"}},
		{"each API only for its own environments", map[string]string{"x1": "prod", "x2": "test"},
			[]chainFinding{at("prod", 1, "a", "x1"), at("test", 1, "a", "x1"), at("prod", 2, "a", "x2"), at("test", 2, "a", "x2")},
			[]string{"x1: x1 on g:x1 default (in prod)", "x2: x2 on g:x2 default (in test)"}},
		{"places for different dates", map[string]string{"a": "test", "b": "prod"},
			[]chainFinding{at("test", 1, "a", "b", "x1"), ends(at("prod", 1, "a", "b", "x1")), ends(at("test", 2, "a", "b", "x2"))},
			[]string{"a: a on g:x1 default (in test)", "b: b on g:x1 default from 2027-07-01 (in prod)"}},
		{"another text at a place is another cause", map[string]string{"a": "test", "b": "prod"},
			[]chainFinding{at("prod", 1, "a=one", "b", "x1"), at("test", 1, "a=two", "b", "x1")},
			[]string{"a: two on g:x1 default (in test)", "b: b on g:x1 default (in prod)"}},
		{"at the exemption that ends", map[string]string{"e2": "prod"},
			[]chainFinding{ends(at("prod", 1, "a", "x1"), "e1", "e2"), ends(at("prod", 2, "a", "x2"), "e3")},
			[]string{"e2: e2 on g:x1 default from 2027-07-01 (in prod)"}},
		{"at an exemption for its own environments", map[string]string{"e": "prod"},
			[]chainFinding{ends(at("prod", 1, "a", "x1"), "e"), ends(at("test", 1, "a", "x1"), "e")},
			[]string{"e: e on g:x1 default from 2027-07-01 (in prod)"}},
		{"the place for one environment, the exemption for another", map[string]string{"a": "test", "e": "prod"},
			[]chainFinding{ends(at("prod", 1, "a", "x1"), "e"), ends(at("test", 1, "a", "x1"), "e")},
			[]string{"a: a on g:x1 default from 2027-07-01 (in prod, test)"}},
		{"the key of the API for one environment, the exemption for another", map[string]string{"x1": "test", "e": "prod"},
			[]chainFinding{ends(at("prod", 1, "a", "x1"), "e"), ends(at("test", 1, "a", "x1"), "e"), ends(at("prod", 2, "a", "x2"), "e")},
			[]string{"e: e on g:x2 default from 2027-07-01 (in prod)", "x1: x1 on g:x1 default from 2027-07-01 (in prod, test)"}},
		{"another day in each environment", map[string]string{"a": "prod test"},
			[]chainFinding{at("prod", 1, "a", "x1"), ends(at("prod", 2, "a", "x2")), ends(at("test", 1, "a", "x1"))},
			[]string{"a: a on g:x1 default (in prod)", "a: a on g:x1 default from 2027-07-01 (in test)"}},
		{"one that the chain had before", map[string]string{"b": "prod", "x1": "prod", "x2": "prod"},
			[]chainFinding{known(at("prod", 1, "a", "b", "x1")), known(at("prod", 2, "a", "c", "x2"))},
			[]string{"b: b on g:x1 default from 2027-07-01 (in prod)"}},
		{"nothing in scope", map[string]string{"z": "prod"}, []chainFinding{at("prod", 1, "a", "x1")}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &scope{exact: map[string]envSet{}}
			for group, envs := range tt.scope {
				set := envSet{names: map[string]bool{}}
				for _, e := range []string{"prod", "test", "stage"} {
					if strings.Contains(envs, e) {
						set.names[e] = true
					}
				}
				s.exact[group] = set
			}
			var got []string
			for _, f := range finding.Sort(s.resolved(tt.found)) {
				got = append(got, f.File+": "+f.Message)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
