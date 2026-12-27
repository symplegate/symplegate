package resolve

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// API is an API as resolved in one environment.
type API struct {
	Group *model.Group
	API   *model.API
	// Bindings are those that match it, in the order of the cascade.
	Bindings []*Binding
	// Chains are its route chains in the order of the resolved model, that of
	// the default route last.
	Chains []*Chain
	// Gone is true after the sunset of an API with afterSunset: gone. It
	// then has only the chain of the default route, and no finding but
	// EXEMPTION_ROUTE_NOT_FOUND.
	Gone bool
	// Uses are the exemptions for the API that have an effect, and Problems
	// the findings about its exemptions, which belong to no route chain.
	Uses     []*Use
	Problems []*Problem
	// Plans are its plans, sorted by name, and Contracts those that grant
	// access to it. Slices fills them in; gwr validate sets Contracts itself,
	// for the document of a service.
	Plans     []*Plan
	Contracts []*Contract
}

// Chain is the route chain of one route.
type Chain struct {
	// Route is the declared route, nil for the default route.
	Route *model.Route
	Key   RouteKey
	// Instances are in the order of their first entries, Request and
	// Response those of each direction in the order they run.
	Instances         []*Instance
	Request, Response []*Instance
	Problems          []*Problem
	// Applied are the exemptions that apply to the chain: those that remove
	// an entry of it, and those that lift a prohibition of an instance.
	Applied []*Exemption
	// Allowed are the exemptions with mode allow that keep an instance, in
	// the order of the cascade.
	Allowed map[*Instance][]*Exemption
	// Dropped are the ids of the instances that the chain lacks because the
	// drop of the route left out entries of the API, and Skipped those that
	// it lacks because of an exemption with mode skip. Both are sorted by id.
	Dropped []string
	Skipped []Skipped
	// complete is false if something that could belong to the chain is left
	// out because of an error (spec 002, Incomplete chains).
	complete bool
}

// Complete reports whether nothing that could belong to the chain is left out
// because of an error (spec 002, Incomplete chains).
func (c *Chain) Complete() bool { return c.complete }

// OrderKnown reports whether it is certain in which order the instances run:
// nothing that could belong to the chain is left out, and no phase has an
// error (spec 002, Incomplete chains).
func (c *Chain) OrderKnown() bool {
	return c.complete && !slices.ContainsFunc(c.Instances, func(i *Instance) bool { return i.phaseFault || i.phaseConflict })
}

// Skipped is an instance that an exemption with mode skip removed.
type Skipped struct {
	ID string
	By *Exemption
}

// Name writes a route for messages: its methods and its path, or default.
func (c *Chain) Name() string {
	if c.Route == nil {
		return "default"
	}
	return routeName(c.Route.RoutePath, c.Route.Methods)
}

func routeName(path model.Value[string], methods model.Value[[]model.Value[string]]) string {
	ms, _ := Strings(methods)
	if len(ms) == 0 {
		return path.V
	}
	return strings.Join(ms, ",") + " " + path.V
}

// RouteKey identifies a route of an API, in every environment: by its path
// and the set of its methods (spec 002, Building instances).
type RouteKey struct {
	Default bool
	Path    string
	// Methods are sorted and joined.
	Methods string
	// Number tells equal routes apart, in the order in which they are
	// written (API_ROUTE_DUPLICATE).
	Number int
}

// Compare orders routes as the resolved model does: a longer path first,
// then by path, with methods before without, and by the methods; the default
// route comes last.
func (k RouteKey) Compare(o RouteKey) int {
	without := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	return cmp.Or(
		cmp.Compare(without(k.Default), without(o.Default)),
		cmp.Compare(len(o.Path), len(k.Path)),
		cmp.Compare(k.Path, o.Path),
		cmp.Compare(without(k.Methods == ""), without(o.Methods == "")),
		cmp.Compare(k.Methods, o.Methods),
		cmp.Compare(k.Number, o.Number),
	)
}

// routeKeys returns the keys of declared routes.
func routeKeys(routes []*model.Route) []RouteKey {
	out := make([]RouteKey, 0, len(routes))
	count := map[RouteKey]int{}
	for _, r := range routes {
		methods, _ := Strings(r.Methods)
		slices.Sort(methods)
		k := RouteKey{Path: r.RoutePath.V, Methods: strings.Join(slices.Compact(methods), ",")}
		count[k]++
		k.Number = count[k]
		out = append(out, k)
	}
	return out
}

// Resolvable reports whether an API is resolved in the environment of the
// variant: it exists there, and neither it nor a group on its path is left
// out because of an error (spec 002, APIs that are not resolved).
func Resolvable(ix *index.Index, g *model.Group, a *model.API) bool {
	return !a.Unknown && a.In(ix.Env) && GroupResolved(ix, g.Path)
}

// API resolves an API that is Resolvable, at a date: midnight UTC.
func (r *Resolver) API(g *model.Group, a *model.API, at time.Time) *API {
	c := &chains{Resolver: r, group: g, api: a, at: at, complete: r.pathComplete(g), bansKnown: true, built: map[string]*built{}}
	labels := Labels(g.Path, a)
	for _, b := range r.bindings {
		if !b.Reaches(g.Path) {
			continue
		}
		applies, certain := b.in(r.ix)
		switch {
		case b.LeftOut():
			c.complete = c.complete && !applies && certain
		case !b.Expressions.Matches(labels):
		case !applies:
			c.complete = c.complete && certain
		default:
			c.add(b)
		}
	}
	own := r.read(index.APIPolicies, a.Policies, Entry{Level: LevelAPI, Group: g, API: a, Units: g.Units, rank: rankAPI})
	c.complete = c.complete && own.complete
	c.entries = slices.Concat(c.requiredEntries, own.entries)
	c.lost = append(c.lost, own.lost...)
	declared := slices.DeleteFunc(slices.Clone(a.Routes.V), func(route *model.Route) bool { return route.Unknown })
	var routes []*routeEntries
	for i, k := range routeKeys(declared) {
		l := r.read(index.RoutePolicies, declared[i].Policies, Entry{Level: LevelRoute, Group: g, API: a, Units: g.Units, rank: rankRoute})
		routes = append(routes, &routeEntries{declared[i], k, l})
	}
	routes = append(routes, &routeEntries{nil, RouteKey{Default: true}, &entryList{complete: true}})
	c.exempt(routes)
	if sunset, ok := Sunset(a); ok && !at.Before(sunset) {
		return c.gone(routes[len(routes)-1])
	}
	out := &API{Group: g, API: a, Bindings: c.bindings, Uses: c.uses}
	for _, route := range routes {
		out.Chains = append(out.Chains, c.chain(route))
	}
	slices.SortFunc(out.Chains, func(a, b *Chain) int { return a.Key.Compare(b.Key) })
	c.unmet(out.Chains)
	out.Problems = c.problems
	return out
}

// gone resolves an API after its sunset, given its default route.
func (c *chains) gone(r *routeEntries) *API {
	chain := c.chain(r)
	chain.Problems = nil
	routes := slices.DeleteFunc(c.problems, func(p *Problem) bool { return p.Code != codeRouteNotFound })
	return &API{Group: c.group, API: c.api, Bindings: c.bindings, Gone: true, Chains: []*Chain{chain}, Problems: routes}
}

// pathComplete reports whether nothing that could belong to a route chain
// of a group is left out as a whole: a PolicyBinding, a map of the group or
// of one above it, or a file or document that cannot be read.
func (r *Resolver) pathComplete(g *model.Group) bool {
	if r.ix.BindingLeftOut() || slices.ContainsFunc(r.regions, func(x Region) bool { return x.Holds(g.Path, r.ix.Env) }) {
		return false
	}
	for p, ok := g.Path, true; ok; p, ok = model.ParentGroup(p) {
		if on := r.ix.Groups[p]; on.PolicyBindings.Unknown || on.Policies.Unknown || on.Exemptions.Unknown {
			return false
		}
	}
	return true
}

// in reports whether the binding applies in the environment of the variant,
// and whether that is certain: it is not if the environment is not among
// its environments, but one of them is not known.
func (b *Binding) in(ix *index.Index) (applies, certain bool) {
	if b.Unknown {
		return false, false
	}
	if b.Environments.Node == nil {
		return true, true
	}
	certain = true
	for _, e := range b.Environments.V {
		if e.V == ix.Env {
			return true, true
		}
		if ix.EnvironmentNamed(e.V) == index.NotFound {
			certain = false
		}
	}
	return false, certain
}

// chains builds the route chains of one API. Most of its routes have the
// same instances, so each is built once per list of entries.
type chains struct {
	*Resolver
	group *model.Group
	api   *model.API
	at    time.Time
	// bindings are those that match the API, in the order of the cascade.
	// requiredEntries are what they require, entries also what the API sets,
	// in this order. lost are the ref entries without id that are left out
	// because of an error, and leftOut the ones of the bindings of any form
	// whose definition is known. places are what the bindings move, needs their requirements by
	// category and bans what they forbid; bansKnown is false if an item of
	// that is left out because of an error.
	bindings        []*Binding
	requiredEntries []*Entry
	entries, lost   []*Entry
	leftOut         []*Entry
	places          []*placed
	needs           []*requirement
	bans            []*ban
	bansKnown       bool
	// complete is false if something that could belong to every chain is left
	// out because of an error.
	complete bool
	// removers are the exemptions that remove an entry of a binding, allows
	// those with mode allow, also after they have expired, and replacements
	// what the removers insert.
	uses, allows []*Use
	removers     []*Exemption
	replacements []*replaced
	problems     []*Problem
	built        map[string]*built
}

// routeEntries are the entries of a route, nil for the default route.
type routeEntries struct {
	route *model.Route
	key   RouteKey
	*entryList
}

// add adds a binding that matches the API.
func (c *chains) add(b *Binding) {
	l := c.required(b)
	places, placesKnown := c.Resolver.places(b)
	bans, bansKnown := c.Resolver.bans(b)
	c.bindings = append(c.bindings, b)
	c.requiredEntries = append(c.requiredEntries, l.entries...)
	c.lost = append(c.lost, l.lost...)
	c.leftOut = append(c.leftOut, l.leftOut...)
	c.places = append(c.places, places...)
	c.needs = append(c.needs, c.requirements(b)...)
	c.bans = append(c.bans, bans...)
	c.bansKnown = c.bansKnown && bansKnown
	c.complete = c.complete && l.complete && placesKnown
}

type built struct {
	Instance
	problems []*Problem
}

// chain builds the route chain of a route.
func (c *chains) chain(r *routeEntries) *Chain {
	out := &Chain{Route: r.route, Key: r.key, complete: c.complete && r.complete}
	for _, u := range c.uses {
		u.Uncertain = u.Uncertain || !out.complete && u.OnRoute(r.route)
	}
	entries, lost, dropped, problems := c.dropped(r.route, true)
	active := func(e *Entry) bool { return c.removed(e, r.route, false) != nil }
	for _, x := range c.removers {
		if x.ActiveAt(c.at) && x.OnRoute(r.route) && slices.ContainsFunc(slices.Concat(c.requiredEntries, c.leftOut), x.Removes) {
			out.Applied = append(out.Applied, x)
		}
	}
	// The instances without any exemption, if one removes an entry, and what
	// an expired allow leaves of them.
	var full, before []*Instance
	if slices.ContainsFunc(c.requiredEntries, active) {
		all, lost, _, _ := c.dropped(r.route, false)
		instances, _ := group(slices.Concat(all, r.entries), slices.Concat(lost, r.lost), nil)
		for _, i := range instances {
			b := c.build(i)
			full = append(full, &b.Instance)
			if b = c.permitted(r.route, b); b != nil {
				before = append(before, &b.Instance)
			}
		}
	}
	replacements := map[string]*replaced{}
	reserved := map[string]bool{}
	for _, p := range c.replacements {
		if p.x.ActiveAt(c.at) && p.x.OnRoute(r.route) {
			replacements[p.entry.ID], reserved[p.entry.ID] = p, true
		}
	}
	entries, lost = slices.Concat(entries, r.entries), slices.Concat(lost, r.lost)
	var all []*built
	// Without the entries that an expired allow leaves out, the others may
	// form other instances, so it starts again until it leaves out none. Only
	// the findings about these entries stay.
	for left := true; left; {
		instances, ambiguous := group(entries, lost, reserved)
		for id, p := range replacements {
			of := func(is []*Instance) *Instance {
				return is[slices.IndexFunc(is, func(i *Instance) bool { return i.Entries[0] == p.first })]
			}
			instances = append(instances, &Instance{ID: id, Entries: []*Entry{p.entry}, replaces: of(full), permitted: of(before)})
		}
		slices.SortStableFunc(instances, compareInstances)
		all = nil
		for _, i := range instances {
			all = append(all, c.build(i))
		}
		var lifted []*Exemption
		var forbidden []*Problem
		all, out.Allowed, lifted, forbidden = c.prohibit(r.route, all)
		for _, x := range lifted {
			if !slices.Contains(out.Applied, x) {
				out.Applied = append(out.Applied, x)
			}
		}
		gone := func(e *Entry) bool {
			return !slices.ContainsFunc(all, func(b *built) bool { return slices.Contains(b.all, e) })
		}
		if left = slices.ContainsFunc(entries, gone); left {
			forbidden = slices.DeleteFunc(forbidden, func(p *Problem) bool { return !gone(p.entry) })
			ambiguous = nil
		}
		entries = slices.DeleteFunc(entries, gone)
		problems = slices.Concat(problems, forbidden, ambiguous)
	}
	slices.SortFunc(out.Applied, func(a, b *Exemption) int { return cmp.Compare(a.order, b.order) })
	for _, b := range all {
		problems = append(problems, b.problems...)
		out.Instances = append(out.Instances, &b.Instance)
	}
	out.Dropped = slices.DeleteFunc(dropped, func(id string) bool {
		return slices.ContainsFunc(all, func(b *built) bool { return b.ID == id })
	})
	out.Skipped = c.skipped(r.route, full, all)
	out.Request = ordered(out.Instances, model.Request)
	out.Response = ordered(out.Instances, model.Response)
	slices.Reverse(out.Response)
	slices.SortStableFunc(out.Response, func(a, b *Instance) int { return byPhase(a, b, model.Response) })
	problems = append(problems, c.dependencies(out, before)...)
	problems = append(problems, c.unenforced(out, before)...)
	out.Problems = slices.DeleteFunc(problems, func(p *Problem) bool { return !p.in(out.complete) })
	return out
}

// skipped returns the instances of a route that exemptions with mode skip
// removed, given its instances without any exemption, full, and those that it
// has. One that entries of other levels keep, or whose id they now have, is
// not among them, and neither is one for which an exemption inserted a
// replacement.
func (c *chains) skipped(route *model.Route, full []*Instance, has []*built) []Skipped {
	var out []Skipped
	for _, i := range full {
		if slices.ContainsFunc(has, func(b *built) bool {
			return b.ID == i.ID || slices.ContainsFunc(b.all, func(e *Entry) bool { return slices.Contains(i.all, e) })
		}) {
			continue
		}
		var by []Skipped
		replaced := false
		for _, x := range c.removers {
			if x.ActiveAt(c.at) && x.OnRoute(route) && slices.ContainsFunc(i.all, x.Removes) {
				replaced = replaced || x.Mode.V == modeReplace
				by = append(by, Skipped{i.ID, x})
			}
		}
		if !replaced {
			out = append(out, by...)
		}
	}
	slices.SortFunc(out, func(a, b Skipped) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.By.order, b.By.order))
	})
	return out
}

// ordered returns the instances that run in a direction by their phase and,
// within it, in the order of their first entries.
func ordered(instances []*Instance, direction string) []*Instance {
	var out []*Instance
	for _, i := range instances {
		if slices.Contains(i.Directions, direction) {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b *Instance) int { return byPhase(a, b, direction) })
	return out
}

func byPhase(a, b *Instance, direction string) int {
	order := model.Phases(direction)
	return slices.Index(order, a.Phases[direction]) - slices.Index(order, b.Phases[direction])
}

// dropped returns the entries of the bindings and the API that stay on a
// route, and those lost that still count, with the exemptions that are active
// or without any. ids are those of the instances for which its drop leaves
// out entries of the API, sorted. It also returns a finding per item of its
// drop that names an instance a binding contributes to, which has no effect,
// or none at all (spec 002, Dropping a policy on a route). The findings do
// not depend on whether an exemption is active.
func (c *chains) dropped(route *model.Route, exempt bool) (kept, lost []*Entry, ids []string, problems []*Problem) {
	gone := map[*Entry]bool{}
	if exempt {
		for _, e := range slices.Concat(c.requiredEntries, c.lost) {
			gone[e] = c.removed(e, route, false) != nil
		}
	}
	if route != nil && len(route.Drop.V) > 0 {
		byID := map[string]*Instance{}
		instances, _ := group(c.entries, c.lost, nil)
		for _, i := range instances {
			byID[i.ID] = i
		}
		for _, item := range route.Drop.V {
			if i, ok := byID[item.V]; !ok {
				problems = append(problems, c.dropUnknown(route, item))
			} else {
				stays := func(e *Entry) bool { return e.Binding != nil && !gone[e] }
				if n := slices.IndexFunc(i.Entries, func(e *Entry) bool { return e.Binding != nil && c.removed(e, route, true) == nil }); n >= 0 {
					problems = append(problems, c.dropRequired(item, i.Entries[n]))
				}
				if slices.ContainsFunc(i.Entries, stays) {
					continue
				}
				for _, e := range i.Entries {
					gone[e] = true
					if e.API != nil {
						ids = append(ids, i.ID)
					}
				}
			}
			for _, e := range c.lost {
				gone[e] = gone[e] || e.Level == LevelAPI && e.ID == item.V
			}
		}
	}
	isGone := func(e *Entry) bool { return gone[e] }
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Clone(c.entries), isGone), slices.DeleteFunc(slices.Clone(c.lost), isGone), slices.Compact(ids), problems
}

func (c *chains) dropUnknown(route *model.Route, item model.Value[string]) *Problem {
	parts := []*source.Node{item.Node}
	for _, v := range []model.Value[[]*model.Entry]{c.api.Policies, route.Policies} {
		if v.Node != nil {
			parts = append(parts, v.Node)
		}
	}
	return &Problem{
		Code:     codeDropUnknown,
		Severity: finding.Error,
		Places:   []Place{{Node: item.Node, Text: fmt.Sprintf("%s: neither the API nor a binding has the policy %q", item.Path, item.V), Units: c.group.Units, Group: c.group}},
		About: func(*model.Group) string {
			return fmt.Sprintf("a route drops the policy %q, which neither the API nor a binding has", item.V)
		},
		Parts:   parts,
		missing: true,
	}
}

func (c *chains) dropRequired(item model.Value[string], e *Entry) *Problem {
	t := e.target()
	return &Problem{
		Code:     codeDropRequired,
		Severity: finding.Error,
		Places: []Place{
			{
				Node:  item.Node,
				Text:  fmt.Sprintf("%s: %s requires the policy %q; leaving it out needs an exemption", item.Path, e.seenIn(c.group), item.V),
				Units: c.group.Units, Group: c.group, Parts: []*source.Node{item.Node},
			},
			e.place(t.Node, "%s: a route drops the required policy %s", t.Path, item.V),
		},
		About: func(g *model.Group) string {
			return fmt.Sprintf("a route drops the policy %s, which %s requires", item.V, e.seenIn(g))
		},
		Bindings: bindingsOf(e),
	}
}

// build completes an instance: version, directions, phases and config.
func (c *chains) build(i *Instance) *built {
	var key strings.Builder
	fmt.Fprintf(&key, "%s %t", i.ID, i.ambiguous)
	for _, e := range i.Entries {
		key.WriteString(" " + strconv.Itoa(e.seq))
	}
	if i.replaces != nil {
		// What an expired allow leaves of the replaced one differs by route.
		fmt.Fprintf(&key, " for %s %v %t %v", i.replaces.ID, i.replaces.Phases, i.replaces.phaseFault, i.permitted.Directions)
	}
	if b, ok := c.built[key.String()]; ok {
		return b
	}
	b := &built{Instance: *i}
	b.problems = append(b.problems, b.versions()...)
	b.problems = append(b.problems, b.phases(c.places)...)
	b.Adapter = c.definition(b.Definition).adapter
	config, problems := c.config(&b.Instance)
	b.Config, b.problems = config, append(b.problems, problems...)
	b.ConfigFault = len(problems) > 0 || b.ambiguous || b.conflict
	for _, p := range b.problems {
		p.Policy = i.ID
	}
	c.built[key.String()] = b
	return b
}

// config merges the config of an instance, nil if one of its entries has an
// error in its config.
func (c *chains) config(i *Instance) (*Value, []*Problem) {
	d := c.definition(i.Definition)
	for _, e := range i.Entries {
		if !c.configOf(e).known {
			return nil, nil
		}
	}
	m := &merger{Resolver: c.Resolver, id: i.ID, group: c.group, api: c.api}
	v := m.merge(d.rules, i.Entries)
	if v == nil {
		v = &Value{Origin: FromDefault, Written: Written{Node: &source.Node{Kind: source.Mapping}}, Props: map[string]*Value{}, name: "config"}
	}
	v = m.fill(d, d.rules, v, nil, nil)
	if !i.ambiguous && !i.conflict {
		m.verify(d, v, i.Entries)
	}
	return v, m.problems
}
