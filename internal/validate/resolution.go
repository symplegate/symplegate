package validate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// The findings of resolution (spec 002, Reporting). They do not go through
// the collector of the rules: a finding has an ordered list of places, and
// which one it points to, how many route chains it names and which
// environments depends on the scope.

// knowledge tells resolution what the Files stage knows of a config.
type knowledge struct{ files *files }

func (k knowledge) File(n *source.Node) (string, bool) {
	res, ok := k.files.lookup(n)
	return res.Abs, !ok || res.Problem == load.PathOK
}

func (k knowledge) Credential(n *source.Node) bool { return k.files.credential[pos(n)] }

// chainFinding is a finding of resolution in one route chain of one
// environment.
type chainFinding struct {
	code     finding.Code
	severity finding.Severity
	// places are the places of the finding, the key of the API last.
	places []finding.Finding
	// ownAPI is true if the last place is the key of the API.
	ownAPI bool
	env    string
	chain  chainKey
	// route is the name of the route in this environment, "" for a finding
	// that does not depend on a route chain.
	route string
}

// chainKey identifies a route chain in every environment.
type chainKey struct {
	group, api string
	route      resolve.RouteKey
}

// resolution is what resolving every API in every environment gives.
type resolution struct {
	findings []chainFinding
	// uses are what each exemption meets, and noEffect the exemptions that an
	// error leaves without effect.
	uses     map[useKey]*resolve.Use
	noEffect map[useKey]bool
}

// useKey is an exemption, by the position of its ref, in an environment.
type useKey struct {
	ref finding.Position
	env string
}

// compareChains orders route chains as the resolved model does.
func compareChains(a, b chainKey) int {
	return cmp.Or(cmp.Compare(a.group, b.group), cmp.Compare(a.api, b.api), a.route.Compare(b.route))
}

// resolveAll resolves every API in every environment that is checked, at the
// validation date. Its findings are masked, with every place already moved
// to the override that causes it. unread says where a resource may be that
// cannot be read.
func resolveAll(b *index.Built, files *files, unread []resolve.Region, now time.Time, masked func(finding.Finding) finding.Finding) *resolution {
	know, cache := knowledge{files}, resolve.NewCache()
	out := &resolution{uses: map[useKey]*resolve.Use{}, noEffect: map[useKey]bool{}}
	for _, ix := range b.Environments {
		r := resolve.New(ix, know, cache, unread, now)
		for _, x := range r.Exemptions() {
			if !x.Effect {
				out.noEffect[useKey{pos(x.Ref.Node), ix.Env}] = true
			}
		}
		found, uses := problems(ix, r)
		for _, u := range uses {
			out.uses[useKey{pos(u.Ref.Node), ix.Env}] = u
		}
		m := mover{ix: ix, base: b.Base}
		if slices.ContainsFunc(found, func(f chainProblem) bool { return overridden(ix, f.group.Path) }) {
			unmerged := ix.Unmerged(b.Base)
			before, _ := problems(unmerged, resolve.New(unmerged, know, cache, unread, now))
			m.compare(before)
			m.targets(found)
		}
		for _, f := range found {
			out.findings = append(out.findings, m.finding(f, masked))
		}
	}
	return out
}

// chainProblem is a problem of an API, in one of its route chains or, with
// chain nil, in none.
type chainProblem struct {
	*resolve.Problem
	group *model.Group
	api   *model.API
	chain *resolve.Chain
}

// problems resolves every API of a variant that can be resolved, in the
// order of the resolved model, and also returns what exemptions meet in it.
func problems(ix *index.Index, r *resolve.Resolver) ([]chainProblem, []*resolve.Use) {
	var out []chainProblem
	var uses []*resolve.Use
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if !resolve.Resolvable(ix, g, a) {
				continue
			}
			api := r.API(g, a)
			uses = append(uses, api.Uses...)
			for _, p := range api.Problems {
				out = append(out, chainProblem{p, g, a, nil})
			}
			for _, c := range api.Chains {
				for _, p := range c.Problems {
					out = append(out, chainProblem{p, g, a, c})
				}
			}
		}
	}
	return out, uses
}

// places returns the places of a problem, the key of the API last.
func (f chainProblem) places() []resolve.Place {
	places := slices.Clone(f.Places)
	if last, ok := f.At(f.group, f.api); ok {
		places = append(places, last)
	}
	return places
}

// overridden reports whether an override is merged into a group or into one
// above it.
func overridden(ix *index.Index, path string) bool {
	for p, ok := path, true; ok; p, ok = model.ParentGroup(p) {
		if ix.Overridden(p) {
			return true
		}
	}
	return false
}

// mover moves the places of findings to the overrides that cause them
// (spec 002, Overrides).
type mover struct {
	ix, base *index.Index
	// before holds the places of the findings that the environment has
	// without any override.
	before map[seenKey]bool
	// to is where a place moves to, the same for every API that has it: to
	// the first value of an override that takes part in one of them.
	to map[seenKey]finding.Position
	// first holds the first position from an override of a group in a value,
	// nil if there is none.
	first map[ownValue]*finding.Position
}

// ownValue is a value that takes part in a finding at a place in a group.
type ownValue struct {
	value *source.Node
	group string
}

func placeKey(code finding.Code, pl resolve.Place) seenKey {
	return seenKey{code, pos(pl.Node), pl.Text}
}

// compare takes the findings of the environment without the overrides.
func (m *mover) compare(without []chainProblem) {
	m.before = map[seenKey]bool{}
	for _, f := range without {
		for _, pl := range f.places() {
			m.before[placeKey(f.Code, pl)] = true
		}
	}
}

// targets decides where the places of the findings move to that occur only
// after merging: if one lies in group.yaml and one of the values that take
// part comes from the override of the same group, to the first of these
// values.
func (m *mover) targets(all []chainProblem) {
	m.to, m.first = map[seenKey]finding.Position{}, map[ownValue]*finding.Position{}
	for _, f := range all {
		for _, pl := range f.places() {
			k := placeKey(f.Code, pl)
			if m.before[k] || pl.Group == nil || m.ix.FromOverride(pos(pl.Node)) {
				continue
			}
			for _, n := range slices.Concat(pl.Parts, f.Parts, m.labels(f)) {
				q := m.overriding(ownValue{n, pl.Group.Path})
				if q == nil {
					continue
				}
				if to, ok := m.to[k]; !ok || finding.ComparePosition(*q, to) < 0 {
					m.to[k] = *q
				}
			}
		}
	}
}

// overriding returns the first position in a value that the override of the
// group sets, nil if it sets none.
func (m *mover) overriding(v ownValue) *finding.Position {
	first, ok := m.first[v]
	if !ok {
		for _, q := range positions(v.value) {
			if u, ok := m.ix.OverrideUnit(q); ok && u.Group == v.group && (first == nil || finding.ComparePosition(q, *first) < 0) {
				first = &q
			}
		}
		m.first[v] = first
	}
	return first
}

// labels returns the labels of the API that the selector of a binding in
// the problem reads and that the binding would not match with the values of
// group.yaml.
func (m *mover) labels(f chainProblem) []*source.Node {
	var out []*source.Node
	before := resolve.Labels(f.group.Path, m.base.Groups[f.group.Path].APIs.V[f.api.Name])
	for _, b := range f.Bindings {
		for key, e := range b.Expressions {
			if (resolve.Selector{key: e}).Matches(before) {
				continue
			}
			if v, ok := f.api.Labels.V[key]; ok && v.Node != nil {
				out = append(out, v.Node)
			}
		}
	}
	return out
}

func (m *mover) finding(f chainProblem, masked func(finding.Finding) finding.Finding) chainFinding {
	o := chainFinding{
		code: f.Code, severity: f.Severity, env: m.ix.Env, ownAPI: f.About != nil,
		chain: chainKey{group: f.group.Path, api: f.api.Name},
	}
	if f.chain != nil {
		o.chain.route, o.route = f.chain.Key, f.chain.Name()
	}
	for _, pl := range f.places() {
		x := masked(finding.Finding{Code: f.Code, Severity: f.Severity, Position: pos(pl.Node), Message: pl.Text, Units: pl.Units})
		if to, ok := m.to[placeKey(f.Code, pl)]; ok {
			x.Position = to
		}
		o.places = append(o.places, withOverrideUnits(x, m.ix))
	}
	return o
}

// reported is a finding of resolution at the place chosen for it.
type reported struct {
	finding.Finding
	envs []string
	// chains holds the name of the route of each route chain.
	chains map[chainKey]string
}

// resolved returns the findings of resolution in scope as they are reported
// (spec 002, Reporting): each cause once, at its first place that is in
// scope for an environment it occurs in, with the environments for which one
// of its places is, and the route chains that have it there. At the key of
// an API it is one finding per API.
func (s *scope) resolved(all []chainFinding) []finding.Finding {
	var causes [][]chainFinding
	byCause := map[string]int{}
	for _, o := range all {
		fixed := o.places
		if o.ownAPI {
			fixed = fixed[:len(fixed)-1]
		}
		var k strings.Builder
		fmt.Fprintf(&k, "%s", o.code)
		for _, f := range fixed {
			fmt.Fprintf(&k, "\x00%s:%d:%d\x00%s", f.File, f.Line, f.Column, f.Message)
		}
		n, ok := byCause[k.String()]
		if !ok {
			n = len(causes)
			byCause[k.String()] = n
			causes = append(causes, nil)
		}
		causes[n] = append(causes[n], o)
	}
	var out []*reported
	byKey := map[seenKey]*reported{}
	add := func(f finding.Finding, o chainFinding) {
		k := keyOf(f)
		r, ok := byKey[k]
		if !ok {
			r = &reported{Finding: f, chains: map[chainKey]string{}}
			byKey[k] = r
			out = append(out, r)
		}
		if !slices.Contains(r.envs, o.env) {
			r.envs = append(r.envs, o.env)
		}
		if _, ok := r.chains[o.chain]; !ok {
			r.chains[o.chain] = o.route
		}
	}
	for _, cause := range causes {
		// The environments for which one of the places is in scope.
		counts := map[string]bool{}
		first := -1
		for _, o := range cause {
			for n, f := range o.places {
				if !s.inEnv(f.Units, o.env) {
					continue
				}
				counts[o.env] = true
				if (n < len(o.places)-1 || !o.ownAPI) && (first < 0 || n < first) {
					first = n
				}
			}
		}
		for _, o := range cause {
			switch last := len(o.places) - 1; {
			case !counts[o.env]:
			case first >= 0:
				add(o.places[first], o)
			case s.inEnv(o.places[last].Units, o.env):
				add(o.places[last], o)
			}
		}
	}
	fs := make([]finding.Finding, 0, len(out))
	for _, r := range out {
		fs = append(fs, r.suffixed())
	}
	return fs
}

// suffixed is the finding with its route chains, if it depends on them, and
// environments.
func (r *reported) suffixed() finding.Finding {
	f := r.Finding
	f.Units, f.Parts, f.Other = nil, nil, nil
	first := slices.MinFunc(slices.Collect(maps.Keys(r.chains)), compareChains)
	route := first.group + ":" + first.api + " " + r.chains[first]
	switch {
	case r.chains[first] == "":
	case len(r.chains) == 1:
		f.Message += " on " + route
	default:
		f.Message += fmt.Sprintf(" on %d routes (first: %s)", len(r.chains), route)
	}
	slices.Sort(r.envs)
	f.Message += " (in " + strings.Join(r.envs, ", ") + ")"
	return f
}
