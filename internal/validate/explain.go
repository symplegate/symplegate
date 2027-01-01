package validate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/explain"
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
	"github.com/symplegate/symplegate/internal/source"
)

// Request is what spg explain shows of an API: the route chain that a method
// and a path use, or every one without them. With Slices it shows every time
// slice.
type Request struct {
	Group, API   string
	Method, Path string
	Slices       bool
}

// Explain resolves an API in the environments of o as spg validate does, and
// returns what spg explain shows of it. o has no scope. An error means that
// the run could not be done, which is exit code 2.
func Explain(o Options, q Request) (*explain.API, error) {
	loaded, err := loadFor(o, func(l *load.Result) error {
		if !lists(l, q.Group, "apis", q.API) {
			return fmt.Errorf("unknown API %q: no Group %q among the inputs lists it", q.Group+":"+q.API, q.Group)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	a, err := analyse(o, loaded, withoutLoads)
	if err != nil {
		return nil, err
	}
	know := newExplainKnowledge(a)
	out := &explain.API{Name: q.Group + ":" + q.API, One: q.Method != "", Every: q.Slices, Knowledge: know}
	var chosen func(*model.API) *model.Route
	if out.One {
		chosen = func(x *model.API) *model.Route { return resolve.Route(x, q.Method, q.Path) }
	}
	routes := map[string]resolve.RouteKey{} // of the shown chain, by environment
	for _, env := range slices.Sorted(slices.Values(o.Envs)) {
		e := &explain.Environment{Name: env, State: explain.Unresolved, Slices: []*explain.Slice{{From: o.Now}}}
		out.Environments = append(out.Environments, e)
		ix := variant(a.built, env)
		if ix != nil {
			e.Resolver = a.resolved.resolvers[env]
			e.Slices = nil
		}
		if missing(a.built.Base, q, env) {
			e.State = explain.Missing
		}
		if ix == nil {
			continue
		}
		var apis []*resolve.API
		if g := ix.Groups[q.Group]; e.State != explain.Missing && g != nil {
			if x := g.APIs.V[q.API]; x != nil && resolve.Resolvable(ix, g, x) {
				e.State = explain.Resolved
				apis = append(apis, &resolve.API{Group: g, API: x})
			}
		}
		e.Descriptions = map[string]string{}
		for name, d := range ix.LabelDefinitions {
			e.Descriptions[name] = d.Description.V
		}
		for _, s := range e.Resolver.Slices(o.Now, apis...) {
			next := &explain.Slice{From: s.From, Until: s.Until}
			if len(s.APIs) > 0 {
				next.API = s.APIs[0]
				next.Chains = s.APIs[0].Chains
				if chosen != nil && !next.API.Gone {
					c := chainOf(next.Chains, chosen(next.API.API))
					next.Chains, routes[env] = []*resolve.Chain{c}, c.Key
				}
			}
			e.Slices = append(e.Slices, next)
		}
	}
	concerns := newAPIConcerns(newExplained(a.built, o.Envs), a, q.Group, q.API, chosen)
	out.Findings = a.listed(concerns.counts, func(f chainFinding) bool {
		if f.chain.group != q.Group || f.chain.api != q.API {
			return false
		}
		key, one := routes[f.env]
		return f.route == "" || aboutExemption(f) || !out.One || one && f.chain.route == key
	})
	return out, know.files.err
}

// ExplainBinding returns the APIs that a binding matches in the environments
// of o, or in every one without any: one of a group, or of the platform
// with ofGroup false.
func ExplainBinding(o Options, group string, ofGroup bool, name string) (*explain.Binding, error) {
	loaded, err := loadFor(o, func(l *load.Result) error {
		switch {
		case ofGroup && !lists(l, group, "policyBindings", name):
			return fmt.Errorf("unknown value %q for --binding: no Group %q among the inputs lists it", group+":"+name, group)
		case !ofGroup && !slices.ContainsFunc(l.Resources, func(r *load.Resource) bool {
			return !r.Replaced && r.Known && r.HasID && r.Kind == model.KindPolicyBinding && r.ID.Name == name
		}):
			return fmt.Errorf("unknown value %q for --binding: no PolicyBinding of that name is among the inputs", name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	a, err := analyse(o, loaded, withoutLoads)
	if err != nil {
		return nil, err
	}
	envs := o.Envs
	if envs == nil {
		envs = a.built.Base.EnvironmentNames()
	}
	m := memberKey{platform: !ofGroup, group: group, name: name}
	find := func(ix *index.Index) *resolve.Binding {
		all := resolve.Bindings(ix)
		if i := slices.IndexFunc(all, func(b *resolve.Binding) bool { return memberOf(b.Group, b.Name) == m }); i >= 0 && !all[i].LeftOut() {
			return all[i]
		}
		return nil
	}
	out := &explain.Binding{Name: name, Group: ofGroup}
	if ofGroup {
		out.Name = group + ":" + name
	}
	if b := find(a.built.Base); b != nil {
		out.Reason = b.Reason.V
	}
	for _, env := range slices.Sorted(slices.Values(envs)) {
		x := explain.Matches{Environment: env}
		if ix := variant(a.built, env); ix != nil {
			if b := find(ix); b != nil && (!ofGroup || resolve.GroupResolved(ix, group)) {
				x.Known = true
				x.APIs = matched(ix, a.resolved.resolvers[env], b)
			}
		}
		out.Environments = append(out.Environments, x)
	}
	concerns := &bindingConcerns{explained: newExplained(a.built, envs), binding: m}
	out.Findings = a.listed(concerns.counts, nil)
	return out, nil
}

// matched returns the names of the APIs that a binding matches in the
// environment of a variant, in the order of the resolved model.
func matched(ix *index.Index, r *resolve.Resolver, b *resolve.Binding) []string {
	var out []string
	for _, g := range sortedGroups(ix) {
		for _, x := range apis(ix, g) {
			if resolve.Resolvable(ix, g, x) && r.Matches(b, g.Path, x) {
				out = append(out, g.Path+":"+x.Name)
			}
		}
	}
	return out
}

// loadFor reads the inputs of spg explain and checks in the order of spec
// 001, Exit codes, what is asked for and then the environments.
func loadFor(o Options, known func(*load.Result) error) (*load.Result, error) {
	if err := load.Check(o.Inputs); err != nil {
		return nil, err
	}
	loaded, err := load.LoadWith(o.Inputs, o.Piped, o.Stdin)
	if err != nil {
		return nil, err
	}
	if err := known(loaded); err != nil {
		return nil, err
	}
	return loaded, checkSelection(o, loaded)
}

// lists reports whether a Group among the inputs has an entry in one of its
// maps, as it is written, also if the Group or the entry is left out because
// of an error.
func lists(l *load.Result, group, list, name string) bool {
	return slices.ContainsFunc(l.Resources, func(r *load.Resource) bool {
		return !r.Replaced && r.Known && r.Kind == model.KindGroup && r.HasGroup && r.Group == group && field(r, "spec", list, name) != nil
	})
}

// variant returns the index of an environment, nil if the load stage leaves
// it out.
func variant(b *index.Built, env string) *index.Index {
	for _, ix := range b.Environments {
		if ix.Env == env {
			return ix
		}
	}
	return nil
}

// missing reports whether an API does not exist in an environment. That
// stands in its entry in group.yaml, which no override changes.
func missing(base *index.Index, q Request, env string) bool {
	g, st := base.Group(q.Group)
	if st != index.Found || g.APIs.Unknown {
		return false
	}
	a := g.APIs.V[q.API]
	return a != nil && !a.Unknown && !a.In(env)
}

func chainOf(chains []*resolve.Chain, route *model.Route) *resolve.Chain {
	return chains[slices.IndexFunc(chains, func(c *resolve.Chain) bool { return c.Route == route })]
}

// aboutExemption reports whether a finding of resolution in a route chain is
// one of the table Exemptions of spec 002, not of Resolution.
func aboutExemption(f chainFinding) bool { return strings.HasPrefix(string(f.code), "EXEMPTION_") }

// listed returns the findings that spg explain lists, as spg validate
// reports them: those of resolution with an occurrence that is shown, and
// the errors, and for an API EXEMPTION_UNUSED, at a place that counts. The
// findings of documents are left to spg validate (spec 010, The same check
// in the pipeline).
func (a *analysis) listed(counts func(place, seen) bool, shown func(chainFinding) bool) []finding.Finding {
	everything := &scope{all: true}
	places := newPlaceIndex(a.built, a.dropped, a.masked)
	var found []seen
	for _, x := range a.found {
		if documentCode(x.Code) || x.Severity != finding.Error && (shown == nil || x.Code != codeExemptionUnused) {
			continue
		}
		at := func(f finding.Finding) bool {
			return slices.ContainsFunc(places.of(f), func(p place) bool { return counts(p, x) })
		}
		if at(x.Finding) || x.Other != nil && at(*x.Other) {
			found = append(found, x)
		}
	}
	out := everything.report(found)
	if shown != nil {
		for _, r := range everything.reported(a.resolved.findings) {
			out = append(out, r.bySlice(shown)...)
		}
	}
	return finding.Sort(out)
}

// explainKnowledge tells the output of spg explain what the run knows of the
// values in a config.
type explainKnowledge struct {
	files *files
	// schemas are the configSchemas of every definition, as they are written,
	// by name.
	schemas map[string][]any
}

func newExplainKnowledge(a *analysis) explainKnowledge {
	w := &entryWalk{config: func(*source.Node, string, []any) {}, definition: func(*source.Node) {}}
	w.run(walkDocs(a.built))
	return explainKnowledge{a.files, w.schemas}
}

func (k explainKnowledge) Credential(n *source.Node) bool { return k.files.credential[pos(n)] }

func (k explainKnowledge) Credentials(definition string, config any) [][]string {
	var out [][]string
	for _, s := range k.schemas[definition] {
		out = append(out, schema.Credentials(s, config)...)
	}
	return out
}

// Path returns the path of a file from the working directory. A value that
// is no relative path is returned as it is written.
func (k explainKnowledge) Path(n *source.Node) string {
	if res, ok := k.files.lookup(n); ok && res.Written != "" {
		return res.Written
	}
	v, _ := n.Text()
	return v
}
