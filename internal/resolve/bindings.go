package resolve

import (
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// Binding is a binding with its selector read.
type Binding struct {
	*model.Binding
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
	add := func(g *model.Group, units []finding.Unit, spec *model.Binding) {
		b := &Binding{Binding: spec, Group: g, Units: units}
		if !b.LeftOut() {
			b.Expressions, b.Problems = ReadSelector(ix, spec.Selector)
		}
		out = append(out, b)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.PolicyBindings)) {
		b := ix.PolicyBindings[name]
		add(nil, b.Units, b.Spec)
	}
	for _, path := range slices.Sorted(maps.Keys(ix.Groups)) {
		g := ix.Groups[path]
		if !g.PolicyBindings.Set() {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(g.PolicyBindings.V)) {
			add(g, g.Units, g.PolicyBindings.V[name])
		}
	}
	return out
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
