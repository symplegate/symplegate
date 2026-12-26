package resolve

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// Binding is a binding with its selector read.
type Binding struct {
	*model.Binding
	// Name is the name of the PolicyBinding, or the key of the binding in
	// its group.
	Name string
	// Group is the group the binding is written in, nil on the platform.
	Group *model.Group
	Units []finding.Unit
	// Expressions is the selector, empty if the binding or its selector is
	// left out by a SCHEMA finding.
	Expressions Selector
	// Problems are the errors in the selector.
	Problems []SelectorProblem
}

// Bindings returns every binding of a variant: those of the platform by
// name, then those of the groups by path and name.
func Bindings(ix *index.Index) []*Binding {
	var out []*Binding
	add := func(g *model.Group, name string, units []finding.Unit, spec *model.Binding) {
		b := &Binding{Binding: spec, Name: name, Group: g, Units: units}
		if !b.LeftOut() {
			b.Expressions, b.Problems = ReadSelector(ix, spec.Selector)
		}
		out = append(out, b)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.PolicyBindings)) {
		b := ix.PolicyBindings[name]
		add(nil, name, b.Units, b.Spec)
	}
	for _, path := range slices.Sorted(maps.Keys(ix.Groups)) {
		g := ix.Groups[path]
		if !g.PolicyBindings.Set() {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(g.PolicyBindings.V)) {
			add(g, name, g.Units, g.PolicyBindings.V[name])
		}
	}
	return out
}

// FullName names the binding in messages and in the resolved model: a
// binding of a group with the path of the group.
func (b *Binding) FullName() string {
	if b.Group == nil {
		return b.Name
	}
	return b.Group.Path + ":" + b.Name
}

// level returns the level of the entries that the binding requires and its
// rank in the cascade: within the platform or a group, a binding without
// environments ranks above one with (spec 002, Cascade).
func (b *Binding) level() (Level, int) {
	limited := 0
	if b.Environments.Node != nil {
		limited = 1
	}
	switch {
	case b.Group != nil:
		return LevelGroup, rankGroup + 2*strings.Count(b.Group.Path, "/") + limited
	case limited == 1:
		return LevelEnvironment, rankPlatform + limited
	}
	return LevelPlatform, rankPlatform
}

// compareBindings orders bindings that reach one API in the order of the
// cascade: by level, and within a level by name.
func compareBindings(a, b *Binding) int {
	_, x := a.level()
	_, y := b.level()
	return cmp.Or(cmp.Compare(x, y), cmp.Compare(a.Name, b.Name))
}

// LeftOut reports whether a finding on the binding or its selector leaves
// the binding out as a whole (spec 002, What is left out).
func (b *Binding) LeftOut() bool {
	return b.Unknown || !b.Selector.Set() || len(b.Problems) > 0
}

// Reaches reports whether the binding applies to the APIs of a group: a
// platform binding to all, one of a group to those of this group and of the
// groups below it.
func (b *Binding) Reaches(group string) bool {
	return b.Group == nil || model.Within(group, b.Group.Path)
}

// Bindings returns the bindings of the variant, those that reach one API in
// the order of the cascade.
func (r *Resolver) Bindings() []*Binding { return r.bindings }

// Concerns reports whether a binding takes part in the route chains of an
// API of a group, or would if an error did not leave it out: it reaches the
// group, its selector matches or is not known, and it applies in the
// environment of the variant or one of its environments is not known.
func (r *Resolver) Concerns(b *Binding, group string, a *model.API) bool {
	applies, certain := b.in(r.ix)
	return b.Reaches(group) && (applies || !certain) && (b.LeftOut() || b.Expressions.Matches(Labels(group, a)))
}

// Matches reports whether a binding matches an API of a group that exists in
// the environment of the variant.
func (r *Resolver) Matches(b *Binding, group string, a *model.API) bool {
	applies, _ := b.in(r.ix)
	return applies && !b.LeftOut() && b.Reaches(group) && a.In(r.ix.Env) && b.Expressions.Matches(Labels(group, a))
}
