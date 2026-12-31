package resolve

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The modes of an exemption.
const (
	modeSkip    = "skip"
	modeReplace = "replace"
	modeAllow   = "allow"
)

// Exemption is an exemption from a policy: one with ref and without rule,
// which takes no part in resolution (spec 002, Exemption).
type Exemption struct {
	*model.ExemptionSpec
	// Name is the name of the Exemption, or the key of the exemption in its
	// group.
	Name string
	// Group is the group the exemption is written in, nil on the platform.
	Group *model.Group
	Units []finding.Unit
	// Path and API are the group and the API that scope.api names, "" if it
	// has another form.
	Path, API string
	// Effect is false if an error of spec 001 leaves the exemption without
	// effect (spec 002, Exemptions with an error).
	Effect bool
	// order is the place in the order of the levels and names.
	order int
	// replacement is the entry of the replacement, with mode replace.
	replacement *Entry
}

// Exemptions returns the exemptions from policies of a variant: those of
// the platform by name, then those of the groups by path and name. One that
// a SCHEMA finding leaves out is missing.
func Exemptions(ix *index.Index) []*Exemption {
	var out []*Exemption
	add := func(g *model.Group, name string, units []finding.Unit, spec *model.ExemptionSpec) {
		if spec.Unknown || spec.Ref.Node == nil || spec.Rule.Node != nil {
			return
		}
		x := &Exemption{ExemptionSpec: spec, Name: name, Group: g, Units: units, order: len(out)}
		x.Path, x.API = x.target()
		x.Effect = x.effective(ix)
		out = append(out, x)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Exemptions)) {
		e := ix.Exemptions[name]
		add(nil, name, e.Units, e.Spec)
	}
	for _, path := range slices.Sorted(maps.Keys(ix.Groups)) {
		g := ix.Groups[path]
		for _, name := range slices.Sorted(maps.Keys(g.Exemptions.V)) {
			add(g, name, g.Units, g.Exemptions.V[name])
		}
	}
	return out
}

// CompareExemptions orders exemptions by their level, the platform first and
// then the groups by their path, and within a level by name.
func CompareExemptions(a, b *Exemption) int { return cmp.Compare(a.order, b.order) }

// FullName names the exemption in messages: one of a group with the path of
// the group.
func (x *Exemption) FullName() string {
	if x.Group == nil {
		return x.Name
	}
	return x.Group.Path + ":" + x.Name
}

// target reads scope.api: <group-path>:<name>, or in a group also <name>
// for an API of the group itself.
func (x *Exemption) target() (path, name string) {
	v := x.Scope.V.API.V
	if x.Group != nil && !strings.Contains(v, ":") {
		return x.Group.Path, v
	}
	path, name, _ = model.ParseReference(v)
	return path, name
}

// Allows reports whether the exemption has mode allow.
func (x *Exemption) Allows() bool { return x.Mode.V == modeAllow }

// Outside reports whether the exemption of a group names an API outside the
// subtree of the group (EXEMPTION_SCOPE).
func (x *Exemption) Outside() bool {
	return x.Group != nil && x.Path != "" && !model.Within(x.Path, x.Group.Path)
}

// effective reports whether the exemption has none of the errors of spec
// 001 that leave it without effect. An expires that is missing or too far
// away, an unknown environment and an error in the config of the
// replacement do not (spec 002, Exemptions with an error).
func (x *Exemption) effective(ix *index.Index) bool {
	ref, ok := reference(x.Ref, bare)
	if !ok || !model.ValidName(x.Name) || x.Path == "" || x.Outside() {
		return false
	}
	if _, st := ix.Definition(ref); st == index.NotFound {
		return false
	}
	if x.Binding.Node != nil {
		if _, _, prefixed := model.ParseReference(x.Binding.V); prefixed || ix.Binding(x.Group, x.Binding.V) == index.NotFound {
			return false
		}
	}
	if slices.ContainsFunc(x.Scope.V.Routes.V, wildcard) {
		return false
	}
	g, st := ix.Group(x.Path)
	if st == index.NotFound || st == index.Found && index.APIIn(g, x.API) == index.NotFound {
		return false
	}
	if x.Mode.V != modeReplace {
		return x.Replacement.Node == nil
	}
	return x.Replacement.Set() && x.replaces(ix)
}

func wildcard(r *model.ScopeRoute) bool { return strings.Contains(r.RoutePath.V, "*") }

// replaces reads the replacement, false if it has an error outside its
// config or if what it inserts is not known.
func (x *Exemption) replaces(ix *index.Index) bool {
	m := x.Replacement.V
	if m.Unknown || !WellFormed(index.Replacement, m) || m.Phase.Node != nil {
		return false
	}
	t, ok := TargetOf(ix, x.Group, m)
	if !ok || !ix.InterfaceKnown(t.Definition) {
		return false
	}
	allowed, _, _, _ := Allowed(ix, x.Group, m)
	if slices.ContainsFunc(m.Directions.V, func(d model.Value[string]) bool { return !slices.Contains(allowed, d.V) }) {
		return false // POLICY_DIRECTION
	}
	level := LevelPlatform
	if x.Group != nil {
		level = LevelGroup
	}
	x.replacement = &Entry{Entry: m, Target: t, Level: level, Exemption: x, Group: x.Group, Units: x.Units, ID: idOf(m), own: Narrowed(t.Directions, m.Directions)}
	return true
}

// ActiveAt reports whether the exemption has not expired at midnight UTC of
// a date. It holds through the end of the day it names, and one without
// expires always (spec 002, Time slices).
func (x *Exemption) ActiveAt(at time.Time) bool {
	date, err := time.Parse(time.DateOnly, x.Expires.V)
	return x.Expires.Node == nil || err == nil && !date.Before(at)
}

// End returns the instant from which on the exemption no longer applies,
// false if there is none.
func (x *Exemption) End() (time.Time, bool) { return Expiry(x.Expires) }

// In reports whether the exemption applies in an environment.
func (x *Exemption) In(env string) bool {
	return x.Environments.Node == nil || slices.ContainsFunc(x.Environments.V, func(v model.Value[string]) bool { return v.V == env })
}

// OnRoute reports whether the exemption covers a route chain, that of the
// default route for nil: every one if scope.routes is empty.
func (x *Exemption) OnRoute(route *model.Route) bool {
	routes := x.Scope.V.Routes.V
	return len(routes) == 0 || route != nil && slices.ContainsFunc(routes, func(s *model.ScopeRoute) bool { return sameRoute(s, route) })
}

// sameRoute reports whether an item of scope.routes equals a declared route:
// the same path as written and the same methods, in any order.
func sameRoute(s *model.ScopeRoute, route *model.Route) bool {
	return s.RoutePath.V == route.RoutePath.V && slices.Equal(methodSet(s.Methods), methodSet(route.Methods))
}

// methodSet returns the methods of a route, each once and sorted.
func methodSet(v model.Value[[]model.Value[string]]) []string {
	ms, _ := Strings(v)
	slices.Sort(ms)
	return slices.Compact(ms)
}

// ofLevel reports whether a binding is of the level of the exemption: of
// the platform, or of the same group.
func (x *Exemption) ofLevel(b *Binding) bool {
	if x.Group == nil || b.Group == nil {
		return x.Group == nil && b.Group == nil
	}
	return x.Group.Path == b.Group.Path
}

// from reports whether the exemption is from a binding: from one of its
// level, or only from the one that its field binding names. Whether the
// binding allows it is exemptible.
func (x *Exemption) from(b *Binding) bool {
	return x.ofLevel(b) && (x.Binding.Node == nil || x.Binding.V == b.Name)
}

func (b *Binding) exemptible() bool { return !b.Exemptible.Set() || b.Exemptible.V }

// Removes reports whether the exemption, with mode skip or replace, removes
// an entry from the chains it covers.
func (x *Exemption) Removes(e *Entry) bool {
	return x.Mode.V != modeAllow && e.Binding != nil && e.definition() == x.Ref.V && x.from(e.Binding) && e.Binding.exemptible()
}

// place is a place in the resource that holds the exemption.
func (x *Exemption) place(n *source.Node, format string, args ...any) Place {
	s := Say(format, args...)
	return Place{Node: n, Text: s.Text, Reasons: s.Reasons, Units: x.Units, Group: x.Group}
}
