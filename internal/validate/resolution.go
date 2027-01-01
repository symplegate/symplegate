package validate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/source"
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
// environment, in the first slice in which the chain has it.
type chainFinding struct {
	code     finding.Code
	severity finding.Severity
	// places are the places of the finding, the key of the API last.
	places []finding.Finding
	// ownAPI is true if the last place is the key of the API.
	ownAPI bool
	// from is the first day of the slice, "" for the validation date, and
	// ended are the places at the expires of the exemptions that end there
	// and applied to the chain before.
	from  string
	ended []finding.Finding
	known bool // see chainProblem
	env   string
	// gateway is the name of the gateway that the finding is about, and bundle
	// one of the of bundles of it, "" with of 0 for every other finding.
	gateway, bundle string
	of              int
	chain           chainKey
	// route is the name of the route in this environment, "" for a finding
	// that does not depend on a route chain.
	route string
}

// where tells apart the places in which a finding begins on a day of its own:
// the environments and, for one about a gateway, its bundles.
func (o chainFinding) where() string { return o.env + "/" + o.bundle }

// chainKey identifies a route chain in every environment.
type chainKey struct {
	group, api string
	route      resolve.RouteKey
}

// resolution is what resolving every API in every environment gives.
type resolution struct {
	findings []chainFinding
	// rendering are those about rendering a route chain and about the APIs
	// behind a gateway, which spg explain does not list.
	rendering []chainFinding
	// uses are what each exemption meets, and noEffect the exemptions that an
	// error leaves without effect.
	uses     map[useKey][]datedUse
	noEffect map[useKey]bool
	// limits are the findings about the effective rate limits of contracts.
	limits []seen
	// documents are the values whose documents the instances of the route
	// chains load (spec 010, The same check in the pipeline).
	documents documentUses
	// resolvers hold the resolver of each environment, by its name.
	resolvers map[string]*resolve.Resolver
}

// datedUse is what an exemption meets in the slice that begins at from, ""
// for the validation date.
type datedUse struct {
	from string
	*resolve.Use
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
// validation date and at every later boundary, and judges the gateways that
// serve it. Its findings are masked, with every place already moved to the
// override that causes it. unread says where a resource may be that cannot
// be read.
func resolveAll(b *index.Built, files *files, unread []resolve.Region, base index.RuleContext, masked func(finding.Finding) finding.Finding) *resolution {
	now := base.Now
	know, cache := knowledge{files}, resolve.NewCache()
	out := &resolution{uses: map[useKey][]datedUse{}, noEffect: map[useKey]bool{}, resolvers: map[string]*resolve.Resolver{}}
	for _, ix := range b.Environments {
		r := resolve.New(ix, know, cache, unread)
		out.resolvers[ix.Env] = r
		for _, x := range r.Exemptions() {
			if !x.Effect {
				out.noEffect[useKey{pos(x.Ref.Node), ix.Env}] = true
			}
		}
		ctx := base
		ctx.Environment = ix.Env
		found, uses, visits := problems(ix, r, now)
		out.documents.add(files, ix.Env, visits)
		rendering := append(renderProblems(ix.Environment, visits), gatewayProblems(ix, &ctx, visits, files.packed)...)
		for _, u := range uses {
			k := useKey{pos(u.Ref.Node), ix.Env}
			out.uses[k] = append(out.uses[k], u)
		}
		out.limits = append(out.limits, effectiveLimits(ix, r, masked)...)
		m := mover{ix: ix, base: b.Base}
		if all := slices.Concat(found, rendering); slices.ContainsFunc(all, func(f chainProblem) bool { return overridden(ix, f.group.Path) }) {
			unmerged := ix.Unmerged(b.Base)
			before, _, visits := problems(unmerged, resolve.New(unmerged, know, cache, unread), now)
			m.compare(slices.Concat(before, renderProblems(unmerged.Environment, visits), gatewayProblems(unmerged, &ctx, visits, files.packed)))
			m.targets(all)
		}
		if slices.ContainsFunc(rendering, func(f chainProblem) bool { return f.gateway != nil }) {
			m.gatewayTargets(rendering, gatewayProblems(ix.UnmergedGateways(), &ctx, visits, files.packed))
		}
		for _, f := range found {
			out.findings = append(out.findings, m.finding(f, masked))
		}
		for _, f := range rendering {
			out.rendering = append(out.rendering, m.finding(f, masked))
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
	// from is the first day of the slice, "" for the validation date, and
	// ended are the exemptions that end there and applied to the chain
	// before.
	from  string
	ended []*resolve.Exemption
	// known is set if the chain has the finding in an earlier slice as well,
	// there with another place. It does not begin with this slice then.
	known bool
	// selector is that of the gateway that a finding is about, nil for one of
	// resolution.
	selector resolve.Selector
	// gateway is set for a finding about what the pods of a gateway run or
	// load: the gateway as it is merged for one bundle, to which the second
	// place belongs.
	gateway *index.GatewayVariant
}

// visit is an API as it is resolved in a slice.
type visit struct {
	group *model.Group
	api   *resolve.API
	// from is the first day of the slice, "" for the validation date, and
	// ended returns the exemptions that end there and applied to a chain
	// before.
	from  string
	ended func(*resolve.Chain) []*resolve.Exemption
}

// record collects the problems of an API in all its slices, each once in the
// first slice that has it.
type record struct {
	found map[cause]bool
	since map[cause]string // the first day of a finding, whatever its places
	out   *[]chainProblem
}

func newRecord(out *[]chainProblem) record {
	return record{map[cause]bool{}, map[cause]string{}, out}
}

func (r record) add(f chainProblem) {
	k := f.cause(f.Places)
	if r.found[k] {
		return
	}
	r.found[k] = true
	k = f.subject()
	if day, ok := r.since[k]; !ok {
		r.since[k] = f.from
	} else if day != f.from {
		if f.Lacks != "" && f.Policy == "" {
			return // a requirement: only the place moves
		}
		f.known, f.ended = true, nil
	}
	*r.out = append(*r.out, f)
}

// problems resolves every API of a variant that can be resolved, in the
// order of the resolved model, at the validation date and at every later
// date on which its route chains may change (spec 002, Validation of all
// slices). It also returns what exemptions meet in each of these slices, and
// every API in each slice that changes it.
func problems(ix *index.Index, r *resolve.Resolver, now time.Time) ([]chainProblem, []datedUse, []visit) {
	var out []chainProblem
	var uses []datedUse
	var visits []visit
	boundaries := r.Boundaries(now)
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if !resolve.Resolvable(ix, g, a) {
				continue
			}
			api := r.API(g, a, now)
			add := newRecord(&out).add
			meets := func(a *resolve.API, from string) {
				for _, u := range a.Uses {
					uses = append(uses, datedUse{from, u})
				}
			}
			for _, p := range api.Problems {
				add(chainProblem{Problem: p, group: g, api: a})
			}
			for _, c := range api.Chains {
				for _, p := range c.Problems {
					add(chainProblem{Problem: p, group: g, api: a, chain: c})
				}
			}
			meets(api, "")
			api.Contracts = r.Granted(a, now)
			visits = append(visits, visit{g, api, "", func(*resolve.Chain) []*resolve.Exemption { return nil }})
			for _, b := range boundaries {
				next := r.Next(api, b)
				if next == api {
					continue
				}
				before := map[resolve.RouteKey][]*resolve.Exemption{}
				for _, c := range api.Chains {
					before[c.Key] = slices.DeleteFunc(slices.Clone(c.Applied), func(x *resolve.Exemption) bool {
						end, ok := x.End()
						return !ok || !end.Equal(b.At)
					})
				}
				from := b.At.Format(time.DateOnly)
				ended := func(c *resolve.Chain) []*resolve.Exemption { return before[c.Key] }
				api = next
				api.Contracts = r.Granted(a, b.At)
				meets(api, from)
				visits = append(visits, visit{g, api, from, ended})
				for _, p := range api.Problems {
					add(chainProblem{Problem: p, group: g, api: a})
				}
				for _, c := range api.Chains {
					for _, p := range c.Problems {
						if p.Later() {
							add(chainProblem{Problem: p, group: g, api: a, chain: c, from: from, ended: ended(c)})
						}
					}
				}
			}
		}
	}
	return out, uses, visits
}

// cause tells the findings of an API apart in all its slices: by the bundle
// of a gateway, the route chain, the code and the places. A run may have very
// many of them, so only one with more than two places needs a text of its own.
type cause struct {
	bundle       string
	chained      bool
	route        resolve.RouteKey
	code         finding.Code
	places       [2]seenKey
	more         string
	policy, lack string // only in a subject
}

// cause returns what tells the finding apart, with the given places.
func (f chainProblem) cause(places []resolve.Place) cause {
	k := cause{code: f.Code}
	if f.gateway != nil {
		k.bundle = f.gateway.BundleName
	}
	if f.chain != nil {
		k.chained, k.route = true, f.chain.Key
	}
	for i, pl := range places {
		if i < len(k.places) {
			k.places[i] = placeKey(f.Code, pl)
		} else {
			k.more += fmt.Sprintf("\x00%v\x00%s", pos(pl.Node), pl.Text)
		}
	}
	return k
}

// subject tells apart what the findings of an API are about, whatever its
// slices: by the route chain, the code, the policy, and the first place or
// what is missing. The further places may differ by slice.
func (f chainProblem) subject() cause {
	var places []resolve.Place
	if f.Lacks == "" {
		places = f.places()[:1]
	}
	k := f.cause(places)
	k.policy, k.lack = f.Policy, f.Lacks
	return k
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
	// without any override, each with the first day on which it does.
	before map[seenKey]string
	// to is where a place moves to, the same for every API that has it: to
	// the first value of an override that takes part in one of them.
	to map[seenKey]finding.Position
	// first holds the first position from an override of a group in a value,
	// nil if there is none.
	first map[ownValue]*finding.Position
	// gateways is where the place in a gateway moves to, per bundle.
	gateways map[bundleKey]finding.Position
	// moved holds the places of the problems of gateways, which many route
	// chains of an API share.
	moved map[apiProblem][]finding.Finding
}

type apiProblem struct {
	*resolve.Problem
	api *model.API
}

// bundleKey is a place in a gateway for one of its bundles.
type bundleKey struct {
	seenKey
	bundle string
}

// ownValue is a value that takes part in a finding at a place in a group.
type ownValue struct {
	value *source.Node
	group string
}

func placeKey(code finding.Code, pl resolve.Place) seenKey {
	return seenKey{code, pos(pl.Node), pl.Text}
}

// firstDays returns the first day on which findings have each place, "" for
// the validation date.
func firstDays(all []chainProblem) map[seenKey]string {
	out := map[seenKey]string{}
	for _, f := range all {
		for _, pl := range f.places() {
			k := placeKey(f.Code, pl)
			if from, ok := out[k]; !ok || f.from < from {
				out[k] = f.from
			}
		}
	}
	return out
}

// compare takes the findings of the environment without the overrides.
func (m *mover) compare(without []chainProblem) { m.before = firstDays(without) }

// targets decides where the places of the findings move to that occur only
// after merging: if one lies in group.yaml and one of the values that take
// part comes from the override of the same group, to the first of these
// values.
func (m *mover) targets(all []chainProblem) {
	m.to, m.first = map[seenKey]finding.Position{}, map[ownValue]*finding.Position{}
	days := firstDays(all)
	for _, f := range all {
		for _, pl := range f.places() {
			k := placeKey(f.Code, pl)
			if from, ok := m.before[k]; ok && from == days[k] || pl.Group == nil || m.ix.FromOverride(pos(pl.Node)) {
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

// gatewayTargets decides where the places in a gateway move to: like those in
// a group, but compared with the findings of the environment that has every
// Gateway as it is, and for each bundle on its own, because its overrides
// may be others. The days need no comparison: what a gateway runs and loads
// is the same in every slice.
func (m *mover) gatewayTargets(all, unmerged []chainProblem) {
	key := func(f chainProblem) bundleKey { return bundleKey{placeKey(f.Code, f.Places[1]), f.gateway.BundleName} }
	before := map[bundleKey]bool{}
	for _, f := range unmerged {
		if f.gateway != nil {
			before[key(f)] = true
		}
	}
	m.gateways = map[bundleKey]finding.Position{}
	for _, f := range all {
		if f.gateway == nil || before[key(f)] {
			continue
		}
		k, parts := key(f), f.Places[1].Parts
		if first, ok := f.gateway.Override(pos(f.Places[1].Node)); ok {
			// The key is that of the first override that sets the list, the
			// list that of the last one.
			parts = parts[len(parts)-1:]
			if last, _ := f.gateway.Override(pos(parts[0])); last == first {
				continue
			}
		}
		for _, n := range parts {
			for _, q := range positions(n) {
				to, moved := m.gateways[k]
				if _, ok := f.gateway.Override(q); ok && (!moved || finding.ComparePosition(q, to) < 0) {
					m.gateways[k] = q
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
// the problem, or of its gateway, reads and that it would not match with the
// values of group.yaml.
func (m *mover) labels(f chainProblem) []*source.Node {
	var out []*source.Node
	before := resolve.Labels(f.group.Path, m.base.Groups[f.group.Path].APIs.V[f.api.Name])
	selectors := []resolve.Selector{f.selector}
	for _, b := range f.Bindings {
		selectors = append(selectors, b.Expressions)
	}
	for _, s := range selectors {
		for key, e := range s {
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
	ix := m.ix
	o := chainFinding{
		code: f.Code, severity: f.Code.Severity(), env: m.ix.Env, from: f.from, ownAPI: f.About != nil && !f.Placed,
		known: f.known, chain: chainKey{group: f.group.Path, api: f.api.Name},
	}
	if f.chain != nil {
		o.chain.route, o.route = f.chain.Key, f.chain.Name()
	}
	if f.gateway != nil {
		o.gateway, o.bundle, o.of, ix = f.gateway.ID.Name, f.gateway.BundleName, f.gateway.Of, ix.ForGateway(f.gateway)
	}
	o.places = m.places(f, ix, masked)
	for _, x := range f.ended {
		about := f.About(x.Group)
		o.ended = append(o.ended, masked(finding.Finding{
			Code: f.Code, Severity: f.Code.Severity(), Position: pos(x.Expires.Node), Units: x.Units,
			Message: x.Expires.Path + ": after this date, " + about.Text, Reasons: about.Reasons,
		}))
	}
	return o
}

// places returns the places of a finding, masked, where they move to.
func (m *mover) places(f chainProblem, ix *index.Index, masked func(finding.Finding) finding.Finding) []finding.Finding {
	key := apiProblem{f.Problem, f.api}
	if out, ok := m.moved[key]; ok {
		return out
	}
	var out []finding.Finding
	for n, pl := range f.places() {
		x := masked(finding.Finding{Code: f.Code, Severity: f.Code.Severity(), Position: pos(pl.Node), Message: pl.Text, Reasons: pl.Reasons, Units: pl.Units})
		if to, ok := m.to[placeKey(f.Code, pl)]; ok {
			x.Position = to
		}
		if f.gateway != nil && n == 1 {
			if to, ok := m.gateways[bundleKey{placeKey(f.Code, pl), f.gateway.BundleName}]; ok {
				x.Position = to
			}
		}
		out = append(out, withOverrideUnits(x, ix))
	}
	if f.gateway != nil {
		if m.moved == nil {
			m.moved = map[apiProblem][]finding.Finding{}
		}
		m.moved[key] = out
	}
	return out
}

// reported is a finding of resolution at the place chosen for it, with
// everywhere it occurs.
type reported struct {
	finding.Finding
	in []chainFinding
}

// resolved returns the findings of resolution in scope as they are reported
// (spec 002, Reporting): each cause once for the environments that have it
// from one day on, at its first place that is in scope for one of them, with
// the environments for which one of its places is, and the route chains that
// have it there. At the key of an API it is one finding per API. One that
// only occurs once an exemption has ended belongs to the exemption as well.
func (s *scope) resolved(all []chainFinding) []finding.Finding {
	var fs []finding.Finding
	for _, r := range s.reported(all) {
		fs = append(fs, r.bySlice(func(chainFinding) bool { return true })...)
	}
	return fs
}

// reported groups the findings of resolution as resolved reports them.
func (s *scope) reported(all []chainFinding) []*reported {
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
			r = &reported{Finding: f}
			byKey[k] = r
			out = append(out, r)
		}
		r.in = append(r.in, o)
	}
	for _, cause := range causes {
		atAPI := s.keysInScope(cause)
		for _, cause := range byFirstDay(cause) {
			// The environments for which one of the places is in scope.
			counts := map[string]bool{}
			first := -1
			for _, o := range cause {
				for n, f := range o.places {
					if !s.inEnv(f.Units, o.env) {
						continue
					}
					counts[o.env] = true
					if (!o.ownAPI || n < len(o.places)-1) && (first < 0 || n < first) {
						first = n
					}
				}
			}
			for _, o := range cause {
				ended := slices.IndexFunc(o.ended, func(f finding.Finding) bool { return s.inEnv(f.Units, o.env) })
				switch last := len(o.places) - 1; {
				case !counts[o.env] && ended < 0:
				case first >= 0:
					add(o.places[first], o)
				case o.known:
				case s.inEnv(o.places[last].Units, o.env), ended >= 0 && atAPI(o):
					add(o.places[last], o)
				case ended >= 0:
					add(o.ended[ended], o)
				}
			}
		}
	}
	return out
}

// keysInScope returns whether the finding at the key of the API is reported
// there for an environment: the API is in scope for one that has the finding
// from the same day on. Other APIs with the same cause do not count.
func (s *scope) keysInScope(cause []chainFinding) func(chainFinding) bool {
	key := func(o chainFinding) seenKey { return keyOf(o.places[len(o.places)-1]) }
	byAPI := map[seenKey][]chainFinding{}
	for _, o := range cause {
		if o.ownAPI {
			byAPI[key(o)] = append(byAPI[key(o)], o)
		}
	}
	type onDay struct {
		seenKey
		day string
	}
	in := map[onDay]bool{}
	days := map[seenKey]map[string]string{}
	for k, all := range byAPI {
		days[k] = firstDay(all)
		for _, o := range all {
			if s.inEnv(o.places[len(o.places)-1].Units, o.env) {
				in[onDay{k, days[k][o.where()]}] = true
			}
		}
	}
	return func(o chainFinding) bool { return o.ownAPI && in[onDay{key(o), days[key(o)][o.where()]}] }
}

// byFirstDay splits a cause by the day on which an environment, or a bundle
// of a gateway there, has it first.
func byFirstDay(cause []chainFinding) [][]chainFinding {
	var out [][]chainFinding
	first := firstDay(cause)
	for _, day := range slices.Compact(slices.Sorted(maps.Values(first))) {
		out = append(out, slices.DeleteFunc(slices.Clone(cause), func(o chainFinding) bool { return first[o.where()] != day }))
	}
	return out
}

// firstDay returns the first day of the findings in each environment, for
// those about a gateway in each of its bundles there.
func firstDay(all []chainFinding) map[string]string {
	first := map[string]string{}
	for _, o := range all {
		if from, ok := first[o.where()]; !ok || o.from < from {
			first[o.where()] = o.from
		}
	}
	return first
}

// bySlice returns the finding as it is reported: once per slice in which it
// occurs first in an environment, because a later slice of the same
// environment does not count; only those for an environment in which it has
// an occurrence that is shown.
func (r *reported) bySlice(shown func(chainFinding) bool) []finding.Finding {
	first := firstDay(r.in)
	days := map[string]bool{}
	for _, o := range r.in {
		if shown(o) {
			days[first[o.where()]] = true
		}
	}
	var out []finding.Finding
	for _, from := range slices.Sorted(maps.Keys(days)) {
		var in seen                     // where it occurs from this day on
		chains := map[chainKey]string{} // the name of the route
		for _, o := range r.in {
			if o.from != from || first[o.where()] != from {
				continue
			}
			var bundles []string
			if o.of > 0 {
				bundles = []string{o.bundle}
			}
			in.occurs(o.env, bundles, o.of)
			if _, ok := chains[o.chain]; !ok {
				chains[o.chain] = o.route
			}
		}
		out = append(out, r.suffixed(chains, from, in.where()))
	}
	return out
}

// suffixed is the finding with its route chains, if it depends on them, the
// date from which on it occurs, and its environments.
func (r *reported) suffixed(chains map[chainKey]string, from, environments string) finding.Finding {
	f := r.Finding
	f.Units, f.Parts, f.Other = nil, nil, nil
	first := slices.MinFunc(slices.Collect(maps.Keys(chains)), compareChains)
	route := first.group + ":" + first.api + " " + chains[first]
	switch {
	case chains[first] == "":
	case len(chains) == 1:
		f.Message += " on " + route
	default:
		f.Message += fmt.Sprintf(" on %d routes (first: %s)", len(chains), route)
	}
	if from != "" {
		f.Message += " from " + from
	}
	f.Message += " (in " + environments + ")"
	return f.WithReasons()
}
