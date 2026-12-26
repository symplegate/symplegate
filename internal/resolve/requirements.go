package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// clientIdentity is the fact that the plans and contracts of an API need
// (spec 002, Dependencies between policies).
const clientIdentity = "client-identity"

// requirement is an entry { category, oneOf } in the require of a binding.
type requirement struct {
	binding  *Binding
	category model.Value[string]
	oneOf    []model.DefinitionRef
	// names lists the items of oneOf.
	names string
}

// requirements reads the requirements by category of a binding, without
// those with an item that has an error (spec 002, Requirements by category).
func (r *Resolver) requirements(b *Binding) []*requirement {
	var out []*requirement
	for _, e := range b.Require.V {
		if e.Category.Node == nil || e.Unknown || !WellFormed(index.Require, e) {
			continue
		}
		q := &requirement{binding: b, category: e.Category}
		var names []string
		for _, item := range e.OneOf.V {
			d := Definition(r.ix, item)
			if d == nil || !d.Interface.Set() || d.Interface.V.Category.V != e.Category.V {
				q = nil
				break
			}
			ref, _ := reference(item, versioned)
			q.oneOf = append(q.oneOf, ref)
			if !slices.Contains(names, item.V) {
				names = append(names, item.V)
			}
		}
		if q != nil {
			q.names = strings.Join(names, ", ")
			out = append(out, q)
		}
	}
	return out
}

// met reports whether an instance meets the requirement: its definition is
// of the category and one of the references matches it. One that logs a
// client in or decides what it may do must run on the request.
func (q *requirement) met(i *Instance) bool {
	if i.Definition.Interface.V.Category.V != q.category.V ||
		!slices.ContainsFunc(q.oneOf, func(r model.DefinitionRef) bool { return matches(r, i.Definition) }) {
		return false
	}
	switch q.category.V {
	case "authentication", "authorization":
		return slices.Contains(i.Directions, model.Request)
	}
	return true
}

// metBy reports whether a replacement meets the requirement in place of the
// instance it replaced: only for a binding of the level of its exemption or
// of a lower one that allows exemptions.
func (q *requirement) metBy(i *Instance) bool {
	if i.replaces == nil {
		return false
	}
	b, x := q.binding, i.Entries[0].Exemption
	lower := b.Group != nil && (x.Group == nil || b.Group.Path != x.Group.Path && model.Within(b.Group.Path, x.Group.Path))
	return (lower || x.from(b)) && b.exemptible() && q.met(i.permitted)
}

// unmet reports the requirements that a route chain does not meet: at the
// key of the API if the chain of the default route does not meet it either,
// otherwise at the start of each route.
func (c *chains) unmet(chains []*Chain) {
	for _, q := range c.needs {
		var lacking []*Chain
		atAPI := false
		for _, chain := range chains {
			if chain.complete && !slices.ContainsFunc(chain.Instances, func(i *Instance) bool {
				return q.met(i) || q.metBy(i)
			}) {
				lacking = append(lacking, chain)
				atAPI = atAPI || chain.Route == nil
			}
		}
		for _, chain := range lacking {
			chain.Problems = append(chain.Problems, c.requirementUnmet(q, chain.Route, atAPI))
		}
	}
}

func (c *chains) requirementUnmet(q *requirement, route *model.Route, atAPI bool) *Problem {
	text := fmt.Sprintf("binding %s requires one of %s for the category %s", q.binding.FullName(), q.names, q.category.V)
	p := &Problem{
		Code: codeRequirementUnmet, Severity: finding.Error, Parts: c.policies(route), Bindings: []*Binding{q.binding},
		Lacks: fmt.Sprintf("%s:%d:%d", q.category.Node.File, q.category.Node.Line, q.category.Node.Column),
	}
	second := Place{
		Node: q.category.Node, Text: q.category.Path + ": an API has none of the policies in oneOf",
		Units: q.binding.Units, Group: q.binding.Group, Parts: []*source.Node{q.category.Node},
	}
	p.About = func(*model.Group) string { return text }
	if atAPI {
		p.Places, p.Placed = []Place{apiPlace(c.group, c.api, "%s", text), second}, true
		return p
	}
	start := route.Node
	if len(start.Content) > 0 {
		start = start.Content[0]
	}
	p.Places = []Place{{Node: start, Text: route.Path + ": " + text, Units: c.group.Units, Group: c.group}, second}
	return p
}

// policies returns the lists of policies that the API and the route set.
func (c *chains) policies(route *model.Route) []*source.Node {
	lists := []model.Value[[]*model.Entry]{c.api.Policies}
	if route != nil {
		lists = append(lists, route.Policies)
	}
	var out []*source.Node
	for _, v := range lists {
		if v.Node != nil {
			out = append(out, v.Node)
		}
	}
	return out
}

// facts returns the facts that an instance provides: none if it does not
// run on the request.
func (i *Instance) facts() []string {
	if !slices.Contains(i.Directions, model.Request) {
		return nil
	}
	out, _ := Strings(i.Definition.Interface.V.Provides)
	return out
}

func (i *Instance) provides(fact string) bool { return slices.Contains(i.facts(), fact) }

// dependencies reports each fact that an instance requires and that no
// earlier one on the request provides (spec 002, Dependencies between
// policies). before are the instances without any exemption, nil if none
// removes an entry of the chain.
func (c *chains) dependencies(chain *Chain, before []*Instance) []*Problem {
	if !chain.complete || slices.ContainsFunc(chain.Instances, func(i *Instance) bool { return i.phaseFault || i.phaseConflict }) {
		return nil
	}
	var out []*Problem
	for _, i := range chain.Instances {
		needs, _ := Strings(i.Definition.Interface.V.Requires)
		earlier, later := chain.Request, []*Instance(nil)
		if n := slices.Index(chain.Request, i); n >= 0 {
			earlier, later = chain.Request[:n], chain.Request[n+1:]
		}
		for n, fact := range needs {
			provides := func(o *Instance) bool { return o.provides(fact) }
			if slices.Contains(needs[:n], fact) || slices.ContainsFunc(earlier, provides) {
				continue
			}
			var after *Instance
			if n := slices.IndexFunc(later, provides); n >= 0 {
				after = later[n]
			}
			out = append(out, c.dependency(chain, i, fact, after, before))
		}
	}
	return out
}

// dependency reports a fact that no earlier instance provides; later is a
// later one that does, nil if there is none. Only an entry of the API names
// it: its id may be of the API, and a binding or an exemption has the same
// finding for all of them.
func (c *chains) dependency(chain *Chain, i *Instance, fact string, later *Instance, before []*Instance) *Problem {
	e := i.Entries[0]
	why := "but no policy of the request provides it"
	switch {
	case later != nil && e.API != nil:
		why = "but only the later policy " + later.ID + " provides it"
	case later != nil: // another one in each API, and so another finding
		why = "but only a later policy provides it"
	}
	t := e.target()
	p := &Problem{
		Code:     codeDependency,
		Severity: finding.Error,
		Policy:   unnumbered(i.ID),
		Lacks:    fact,
		Places:   []Place{e.place(t.Node, "%s: the policy %s needs the fact %s, %s", t.Path, i.ID, fact, why)},
		About: func(g *model.Group) string {
			return fmt.Sprintf("policy %s, which %s adds, needs the fact %s, %s", i.ID, e.seenIn(g), fact, why)
		},
		Parts:    c.policies(chain.Route),
		Bindings: bindingsOf(e),
	}
	for _, x := range c.removers {
		if !x.ActiveAt(c.at) || !x.OnRoute(chain.Route) {
			continue
		}
		gone := slices.IndexFunc(before, func(o *Instance) bool {
			return o.provides(fact) && slices.ContainsFunc(o.Entries, x.removes) &&
				!slices.ContainsFunc(chain.Instances, func(n *Instance) bool {
					return n.provides(fact) && slices.ContainsFunc(n.Entries, func(e *Entry) bool { return slices.Contains(o.all, e) })
				})
		})
		if gone < 0 {
			continue
		}
		v := x.Ref.Node
		path := x.Ref.Path
		if x.Mode.V == modeReplace {
			v, path = x.Replacement.Key, x.Replacement.Path
		}
		p.Places = append(p.Places, x.place(v, "%s: the policy %s needs the fact %s, which the policy %s provides without this exemption", path, i.ID, fact, before[gone].ID))
		break
	}
	return p
}

// unenforced warns about an API with plans if a route chain has no policy
// that tells which client calls: its contracts would grant nothing and its
// plans limit nothing. A chain that lacks it only because of an active
// exemption is passed over, because the exemption states the reason.
func (c *chains) unenforced(chain *Chain, before []*Instance) []*Problem {
	provides := func(i *Instance) bool { return i.provides(clientIdentity) }
	if len(c.api.Plans.V) == 0 || !chain.complete || slices.ContainsFunc(chain.Instances, provides) || slices.ContainsFunc(before, provides) {
		return nil
	}
	return []*Problem{{
		Code:     codeUnenforced,
		Severity: finding.Warning,
		About: func(*model.Group) string {
			return "no policy provides " + clientIdentity + ", so contracts grant nothing and plans limit nothing"
		},
		Placed: true,
		Places: []Place{{
			Node: c.api.Plans.Key, Text: c.api.Plans.Path + ": without a policy that provides " + clientIdentity + ", contracts grant nothing and plans limit nothing",
			Units: c.group.Units, Group: c.group,
		}},
		Parts: c.policies(chain.Route),
	}}
}
