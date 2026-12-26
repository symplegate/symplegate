package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the exemptions that depend on the route chains of an API
// (spec 002, Exemptions).
var (
	codeNotExemptible = finding.Define("EXEMPTION_NOT_EXEMPTIBLE")
	codeDirection     = finding.Define("EXEMPTION_DIRECTION")
	codeRouteNotFound = finding.Define("EXEMPTION_ROUTE_NOT_FOUND")
)

// Use says what an exemption meets in the route chains of its API in one
// environment. EXEMPTION_LEVEL and EXEMPTION_UNUSED are judged over all
// environments of the exemption, so it is for the caller to report them.
type Use struct {
	*Exemption
	// Matched is true if the exemption covers a requirement or, while it is
	// active, a prohibition.
	Matched bool
	// Own is true if a binding of the level of the exemption requires or
	// forbids the policy; Other is the first binding of another level that
	// does.
	Own   bool
	Other *Binding
	// Reported is true if the exemption has another finding of its own.
	Reported bool
	// Uncertain is true if something that it could match is not known.
	Uncertain bool
	// notExemptible holds the bindings already reported for it.
	notExemptible map[*Binding]bool
}

// Foreign returns the first binding of another level that requires or forbids
// the policy of an exemption, given its uses in all its environments, or nil
// if there is none or if a binding of its own level does (EXEMPTION_LEVEL).
func Foreign(uses []*Use) *Binding {
	var first *Binding
	for _, u := range uses {
		if u.Own {
			return nil
		}
		if u.Other != nil && (first == nil || compareBindings(u.Other, first) < 0) {
			first = u.Other
		}
	}
	return first
}

// meets records a binding that requires or forbids the policy.
func (u *Use) meets(b *Binding) {
	switch {
	case u.ofLevel(b):
		u.Own = true
	case u.Other == nil || compareBindings(b, u.Other) < 0:
		u.Other = b
	}
}

// Together joins the uses that the exemptions of an API have in two slices.
func Together(a, b []*Use) []*Use {
	out := make([]*Use, 0, len(a))
	for _, u := range a {
		if n := slices.IndexFunc(b, func(o *Use) bool { return o.Exemption == u.Exemption }); n >= 0 {
			o, x := b[n], *u
			x.Matched, x.Own = u.Matched || o.Matched, u.Own || o.Own
			x.Reported, x.Uncertain = u.Reported || o.Reported, u.Uncertain || o.Uncertain
			if o.Other != nil {
				x.meets(o.Other)
			}
			u = &x
		}
		out = append(out, u)
	}
	return out
}

// replaced is an instance that an exemption replaces: first is the first
// entry of the instance without any exemption, and entry the one of the
// replacement with its id.
type replaced struct {
	x     *Exemption
	first *Entry
	entry *Entry
}

// exempt reads the exemptions of the API: which remove entries, allow a
// prohibition and insert replacements, with what is wrong with them.
func (c *chains) exempt(routes []*routeEntries) {
	known := !slices.ContainsFunc(c.api.Routes.V, func(r *model.Route) bool { return r.Unknown })
	onRoute := func(is func(*model.Route) bool) bool {
		return slices.ContainsFunc(routes, func(r *routeEntries) bool { return is(r.route) })
	}
	for _, x := range c.exemptions {
		if x.Path != c.group.Path || x.API != c.api.Name || x.Outside() || !x.In(c.ix.Env) {
			continue
		}
		u := &Use{Exemption: x, Uncertain: !c.complete, notExemptible: map[*Binding]bool{}}
		for _, s := range x.Scope.V.Routes.V {
			switch {
			case wildcard(s) || onRoute(func(r *model.Route) bool { return r != nil && sameRoute(s, r) }):
			case known:
				u.Reported = true
				c.report(routeNotFound(x, s, c.group, c.api))
			default: // it may name a route that is left out
				u.Uncertain = true
			}
		}
		if !known && x.Mode.V == modeAllow && len(x.Scope.V.Routes.V) == 0 {
			u.Uncertain = true
		}
		if !x.Effect {
			continue
		}
		c.uses = append(c.uses, u)
		switch covers := onRoute(x.OnRoute); {
		case x.Mode.V != modeAllow:
			c.require(u, covers)
		case covers:
			c.allows = append(c.allows, u)
		}
	}
	c.replace(routes)
}

// require looks for the requirements that an exemption with mode skip or
// replace is from, and keeps it if it removes one. covers is false if it
// covers no route chain, so that it removes none.
func (c *chains) require(u *Use, covers bool) {
	var removed []string
	for _, b := range c.bindings {
		for _, e := range c.required(b).entries {
			if e.Definition.ID.Name != u.Ref.V {
				continue
			}
			u.meets(b)
			switch {
			case !covers:
			case u.removes(e):
				removed = append(removed, e.own...)
			case u.from(b):
				c.notExemptible(u, b)
			}
		}
	}
	if len(removed) == 0 {
		return
	}
	u.Matched = true
	if u.Mode.V == modeReplace {
		var missing []string
		for _, d := range []string{model.Request, model.Response} {
			if slices.Contains(removed, d) && !slices.Contains(u.replacement.own, d) {
				missing = append(missing, d)
			}
		}
		if len(missing) > 0 {
			u.Reported = true
			c.report(direction(u.Exemption, missing))
			return
		}
	}
	c.removers = append(c.removers, u.Exemption)
}

// replace gives the replacements their ids (spec 002, Ids): the same on
// every route and in every slice, so an exemption that has expired counts
// as well.
func (c *chains) replace(routes []*routeEntries) {
	given := map[string]bool{}
	instances, _ := group(c.requiredEntries, nil, nil)
	for _, x := range c.removers {
		if x.Mode.V != modeReplace {
			continue
		}
		taken := map[string]bool{}
		for _, r := range routes {
			others := slices.DeleteFunc(slices.Concat(c.entries, r.entries), x.removes)
			is, _ := group(others, nil, nil)
			for _, i := range is {
				taken[i.ID] = true
			}
			// An entry that joins an instance here may form one with its own id
			// once another exemption removes the first entry.
			for _, e := range others {
				taken[e.ID] = true
			}
		}
		for _, i := range instances {
			if !slices.ContainsFunc(i.Entries, x.removes) {
				continue
			}
			e := *x.replacement
			if taken[e.ID] || given[e.ID] {
				e.ID = free(e.ID, func(id string) bool { return taken[id] || given[id] })
			}
			given[e.ID] = true
			c.seq++
			e.seq = c.seq
			c.replacements = append(c.replacements, &replaced{x, i.Entries[0], &e})
		}
	}
}

// removed returns the first exemption with mode skip or replace that covers
// an entry on a route and is active, or any of them if expired is set.
func (c *chains) removed(e *Entry, route *model.Route, expired bool) *Exemption {
	for _, x := range c.removers {
		if x.removes(e) && x.OnRoute(route) && (expired || x.ActiveAt(c.at)) {
			return x
		}
	}
	return nil
}

func (c *chains) report(p *Problem) { c.problems = append(c.problems, p) }

func routeNotFound(x *Exemption, s *model.ScopeRoute, g *model.Group, a *model.API) *Problem {
	name := routeName(s.RoutePath, s.Methods)
	p := &Problem{
		Code:     codeRouteNotFound,
		Severity: finding.Error,
		Places: []Place{
			x.place(s.RoutePath.Node, "%s: the API has no route %s", s.RoutePath.Path, name),
			apiPlace(g, a, "has no route %s, which exemption %s names", name, x.FullName()),
		},
	}
	if a.Routes.Node != nil {
		p.Parts = []*source.Node{a.Routes.Node}
	}
	return p
}

func direction(x *Exemption, missing []string) *Problem {
	r := x.Replacement.V
	node, path := x.replacement.target().Node, x.replacement.target().Path
	if len(r.Directions.V) > 0 {
		node, path = r.Directions.Node, r.Directions.Path
	}
	return &Problem{
		Code:     codeDirection,
		Severity: finding.Error,
		Places: []Place{{
			Node: node, Text: fmt.Sprintf("%s: the replacement does not run on the %s, as the policy it replaces does", path, strings.Join(missing, " and the ")),
			Units: x.Units, Group: x.Group, Parts: x.replacement.parts(),
		}},
	}
}

// notExemptible reports a binding that does not allow exemptions, once.
func (c *chains) notExemptible(u *Use, b *Binding) {
	if u.notExemptible[b] {
		return
	}
	u.notExemptible[b], u.Reported = true, true
	c.report(&Problem{
		Code:     codeNotExemptible,
		Severity: finding.Error,
		Places: []Place{
			u.place(u.Ref.Node, "%s: binding %s allows no exemption", u.Ref.Path, b.FullName()),
			{Node: b.Exemptible.Node, Text: b.Exemptible.Path + ": the binding allows no exemption, but " + u.FullName() + " is one from it", Units: b.Units, Group: b.Group},
		},
		Bindings: []*Binding{b},
	})
}
