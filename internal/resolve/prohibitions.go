package resolve

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// ban is an item in the forbid of a binding: of a definition, by ref, or of
// a capability.
type ban struct {
	binding *Binding
	item    model.Value[string]
	ref     *model.DefinitionRef
}

// what names what the item forbids.
func (b *ban) what() string {
	if b.ref != nil {
		return "the policy " + b.item.V
	}
	return "the capability " + b.item.V
}

// bans returns the prohibitions of a binding, false if an item is left out
// because of an error.
func (r *Resolver) bans(b *Binding) ([]*ban, bool) {
	var out []*ban
	complete := true
	for _, item := range b.Forbid.V.Capabilities.V {
		out = append(out, &ban{binding: b, item: item})
	}
	for _, item := range b.Forbid.V.Definitions.V {
		ref, ok := reference(item, nameOrMajor)
		if ok {
			known, _ := r.ix.MatchingDefinitions(ref)
			ok = len(known) > 0
		}
		if !ok {
			complete = false
			continue
		}
		out = append(out, &ban{b, item, &ref})
	}
	return out, complete
}

// prohibition is an instance that a binding forbids, with the entry that
// makes it forbidden.
type prohibition struct {
	*ban
	entry *Entry
}

// prohibited returns what forbids an instance, in the order of the cascade
// (spec 002, Prohibitions). certain is false if a capability cannot be
// checked.
func (c *chains) prohibited(i *Instance) (out []prohibition, certain bool) {
	certain = c.bansKnown
	for _, b := range c.bans {
		if b.ref != nil {
			if matches(*b.ref, i.Definition) {
				out = append(out, prohibition{b, i.Entries[0]})
			}
			continue
		}
		var first *Entry
		for _, capability := range i.Definition.Interface.V.Capabilities.V {
			if capability.CapabilityName.V != b.item.V {
				continue
			}
			e, ok := c.gives(i, capability)
			certain = certain && ok
			if e != nil && (first == nil || compareEntries(e, first) < 0) {
				first = e
			}
		}
		if first != nil {
			out = append(out, prohibition{b, first})
		}
	}
	return out, certain
}

// gives returns the entry that gives an instance a capability of its
// definition, nil if the instance does not have it, and false if that cannot
// be said, because the config or the property that when names is not known.
func (r *Resolver) gives(i *Instance, capability *model.Capability) (*Entry, bool) {
	by := i.Entries[0]
	if capability.Directions.Node != nil {
		only, _ := Strings(capability.Directions)
		n := slices.IndexFunc(i.Entries, func(e *Entry) bool {
			return slices.ContainsFunc(e.own, func(d string) bool { return slices.Contains(only, d) })
		})
		if n < 0 {
			return nil, true
		}
		by = i.Entries[n]
	}
	if capability.When.Node == nil {
		return by, true
	}
	if i.Config == nil || WhenFault(r.ix, i.Definition, capability) != "" {
		return nil, false
	}
	v := i.Config.Props[whenProperty(capability)]
	if v == nil {
		return nil, true
	}
	if on, _ := v.Node.Plain(); on != true {
		return nil, true
	}
	if v.Origin == FromEntry && compareEntries(v.Entry, by) > 0 {
		by = v.Entry
	}
	return by, true
}

// Capabilities returns the effective capabilities of an instance, each once
// and sorted. One that cannot be checked is not among them.
func (r *Resolver) Capabilities(i *Instance) []string {
	var out []string
	for _, capability := range i.Definition.Interface.V.Capabilities.V {
		if e, _ := r.gives(i, capability); e != nil {
			out = append(out, capability.CapabilityName.V)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// whenProperty is the property that the when of a capability names.
func whenProperty(capability *model.Capability) string {
	return strings.TrimPrefix(capability.When.V, "config.")
}

// WhenFault says what is wrong with the when of a capability: it must name a
// property of type boolean at the root of the configSchema (DEF_WHEN). It is
// "" if nothing is, or if the configSchema is unknown or invalid.
func WhenFault(ix *index.Index, d *model.PolicyDefinition, capability *model.Capability) string {
	cs, _, err := ix.ConfigSchema(d)
	must(err)
	if cs == nil {
		return ""
	}
	name := whenProperty(capability)
	value, _ := d.Interface.V.ConfigSchema.Node.Plain()
	root, _ := value.(map[string]any)
	properties, _ := root["properties"].(map[string]any)
	p, present := properties[name]
	if !present {
		return fmt.Sprintf("the configSchema has no property %q", name)
	}
	of, _ := p.(map[string]any)
	t := of["type"]
	if l, ok := t.([]any); ok && len(l) == 1 {
		t = l[0]
	}
	if t != "boolean" {
		return fmt.Sprintf("property %q of the configSchema is not boolean", name)
	}
	return ""
}

// prohibit checks the instances of a route chain against the forbid of the
// bindings and applies the exemptions with mode allow (spec 002, Exemptions).
// It returns the instances without what an expired allow no longer permits,
// the exemptions that keep each of them, and all that lift a prohibition.
func (c *chains) prohibit(route *model.Route, instances []*built) (out []*built, allowed map[*Instance][]*Exemption, lifted []*Exemption, problems []*Problem) {
	if len(c.bans) == 0 && c.bansKnown {
		return instances, nil, nil, nil
	}
	allowed = map[*Instance][]*Exemption{}
	for _, i := range instances {
		ps, certain := c.prohibited(&i.Instance)
		allows := c.allowsOf(route, i)
		lift := func(certain bool) {
			var by []*Exemption
			for _, x := range c.match(allows, ps, certain) {
				if !slices.Contains(lifted, x) {
					lifted = append(lifted, x)
				}
				if !slices.Contains(by, x) {
					by = append(by, x)
				}
			}
			if len(by) > 0 {
				slices.SortFunc(by, func(a, b *Exemption) int { return cmp.Compare(a.order, b.order) })
				allowed[&i.Instance] = by
			}
		}
		lift(certain)
		var over bool // an allow of the instance has expired
		reported := map[prohibition]bool{}
		for _, p := range ps {
			active, expired := c.allowed(allows, p.binding)
			if active {
				continue
			}
			over = over || expired != nil
			if expired != nil && p.entry.API != nil {
				problems = append(problems, allowExpired(p, expired))
				continue
			}
			reported[p] = true
			problems = append(problems, c.forbidden(i.ID, p))
		}
		if over {
			if i = c.withoutOwn(i); i == nil {
				continue
			}
			ps, certain = c.prohibited(&i.Instance)
			lift(certain)
			for _, p := range ps {
				if active, _ := c.allowed(allows, p.binding); !active && !reported[p] {
					problems = append(problems, c.forbidden(i.ID, p))
				}
			}
		}
		out = append(out, i)
	}
	return out, allowed, lifted, problems
}

// match notes which prohibitions of an instance the exemptions with mode
// allow meet, and returns those that lift one; certain is false if there may
// be more prohibitions.
func (c *chains) match(allows []*Use, ps []prohibition, certain bool) (lifting []*Exemption) {
	for _, u := range allows {
		u.Uncertain = u.Uncertain || !certain
		for _, p := range ps {
			u.meets(p.binding)
			switch {
			case !u.from(p.binding):
			case !p.binding.exemptible():
				c.notExemptible(u, p.binding)
			case u.ActiveAt(c.at):
				u.Matched = true
				lifting = append(lifting, u.Exemption)
			}
		}
	}
	return lifting
}

// permitted returns an instance without what an expired allow no longer
// permits, nil if nothing remains, as prohibit does, but without a finding.
func (c *chains) permitted(route *model.Route, i *built) *built {
	allows := c.allowsOf(route, i)
	ps, _ := c.prohibited(&i.Instance)
	if slices.ContainsFunc(ps, func(p prohibition) bool {
		_, expired := c.allowed(allows, p.binding)
		return expired != nil
	}) {
		return c.withoutOwn(i)
	}
	return i
}

// allowsOf returns the exemptions with mode allow for the policy of an
// instance on a route, active or not.
func (c *chains) allowsOf(route *model.Route, i *built) []*Use {
	return slices.DeleteFunc(slices.Clone(c.allows), func(u *Use) bool { return u.Ref.V != i.Definition.ID.Name || !u.OnRoute(route) })
}

// allowed reports whether an active exemption lifts the prohibitions of a
// binding, or else the last one to expire of those that did.
func (c *chains) allowed(allows []*Use, b *Binding) (bool, *Exemption) {
	var last *Exemption
	for _, u := range allows {
		if !u.from(b) || !b.exemptible() {
			continue
		}
		if u.ActiveAt(c.at) {
			return true, nil
		}
		if last == nil || u.Expires.V > last.Expires.V {
			last = u.Exemption
		}
	}
	return false, last
}

// withoutOwn builds an instance again without the entries of the API and its
// routes, nil if none remains.
func (c *chains) withoutOwn(i *built) *built {
	rest := slices.DeleteFunc(slices.Clone(i.all), func(e *Entry) bool { return e.API != nil })
	switch len(rest) {
	case len(i.all):
		return i
	case 0:
		return nil
	}
	return c.build(&Instance{ID: i.ID, Entries: rest, ambiguous: i.ambiguous, replaces: i.replaces, permitted: i.permitted})
}

// forbidden reports an instance that a binding forbids: RESOLVE_FORBIDDEN at
// an entry of an API, a route or an exemption, and between two bindings
// RESOLVE_REQUIRE_FORBID_CONFLICT at the later one, or at the item of forbid
// if one binding holds both.
func (c *chains) forbidden(id string, p prohibition) *Problem {
	e, b := p.entry, p.binding
	t := e.target()
	of := "binding " + b.FullName()
	entry := e.place(t.Node, "%s: %s forbids %s", t.Path, of, p.what())
	// At the item, the policy has a name that does not depend on the API, so
	// several APIs with the same cause are one finding there.
	item := Place{Node: p.item.Node, Units: b.Units, Group: b.Group, Parts: []*source.Node{p.item.Node}}
	out := &Problem{
		entry:    e,
		Code:     codeForbidden,
		Severity: finding.Error,
		Policy:   unnumbered(id),
		About: func(g *model.Group) string {
			return fmt.Sprintf("policy %s: %s forbids %s, which %s adds", id, of, p.what(), e.seenIn(g))
		},
		Bindings: append(bindingsOf(e), b),
	}
	if e.Binding == nil {
		who, policy := "an API", e.Definition.ID.Name
		if e.Exemption != nil {
			who, policy = e.Name(), unnumbered(e.ID)
		}
		item.Text = fmt.Sprintf("%s: %s adds the policy %s, which this forbids", p.item.Path, who, policy)
		out.Places = []Place{entry, item}
		return out
	}
	out.Code = codeRequireForbid
	who := e.Name()
	if e.Binding == b {
		who = e.Path
	}
	item.Text = fmt.Sprintf("%s: %s requires the policy %s, which this forbids", p.item.Path, who, e.ID)
	if compareBindings(e.Binding, b) > 0 {
		out.Places = []Place{entry, item}
	} else {
		out.Places = []Place{item, entry}
	}
	return out
}

// allowExpired warns about an entry of an API or a route that an exemption
// no longer allows.
func allowExpired(p prohibition, x *Exemption) *Problem {
	t := p.entry.target()
	return &Problem{
		entry:    p.entry,
		Code:     codeAllowExpired,
		Severity: finding.Warning,
		Places: []Place{p.entry.place(t.Node, "%s: binding %s forbids %s, and exemption %s, which allowed it, expired at the end of %s; the entry is left out",
			t.Path, p.binding.FullName(), p.what(), x.FullName(), x.Expires.V)},
		Bindings: []*Binding{p.binding},
		today:    true,
	}
}

// Can reports whether an instance without errors has a capability in one of
// some directions.
func (i *Instance) Can(name string, directions []string) bool {
	return slices.ContainsFunc(i.Definition.Interface.V.Capabilities.V, func(c *model.Capability) bool {
		if c.CapabilityName.V != name || c.Directions.Node != nil && !slices.ContainsFunc(c.Directions.V, func(d model.Value[string]) bool { return slices.Contains(directions, d.V) }) {
			return false
		}
		if c.When.Node == nil {
			return true
		}
		v := i.Config.Props[whenProperty(c)]
		if v == nil {
			return false
		}
		on, _ := v.Node.Plain()
		return on == true
	})
}
