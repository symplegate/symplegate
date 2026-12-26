package validate

import (
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/selector"
)

// The codes of the rules on bindings (spec 002, Bindings and definitions).
var (
	codeBindingEmpty         = finding.Define("BINDING_EMPTY")
	codeBindingPhase         = finding.Define("BINDING_PHASE")
	codeBindingOneOfCategory = finding.Define("BINDING_ONEOF_CATEGORY")
	codeBindingNoMatch       = finding.Define("BINDING_NO_MATCH")
)

// platformBindings checks each PolicyBinding of the platform on its own.
func platformBindings(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, b := range resolve.Bindings(ix) {
		if b.Group != nil || b.Unknown {
			continue
		}
		if emptyBinding(b.Binding) {
			out = append(out, at(codeBindingEmpty, b.Key, b.Units, "spec: needs at least one of require, forbid and place"))
		}
		out = append(out, bindingPhases(ix, b)...)
		out = append(out, oneOfCategories(ix, b)...)
	}
	return out
}

// groupBindings checks each binding of the groups on its own.
func groupBindings(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, b := range resolve.Bindings(ix) {
		if b.Group == nil || b.Unknown {
			continue
		}
		// With place there is POLICY_PHASE_OUTSIDE_BINDING.
		if b.Place.Node == nil && emptyBinding(b.Binding) {
			out = append(out, at(codeBindingEmpty, b.Key, b.Units, "%s: needs at least one of require and forbid", b.Path))
		}
		out = append(out, oneOfCategories(ix, b)...)
	}
	return out
}

// emptyBinding reports whether a binding has none of require, forbid and
// place; an empty list or map counts as missing. What a SCHEMA finding
// leaves out counts as present.
func emptyBinding(b *model.Binding) bool {
	if holds(b.Require) || holds(b.Place) {
		return false
	}
	return !b.Forbid.Unknown && (b.Forbid.Node == nil || !holds(b.Forbid.V.Capabilities) && !holds(b.Forbid.V.Definitions))
}

// holds reports whether a list is not empty, or left out by a SCHEMA
// finding.
func holds[T any](v model.Value[[]T]) bool {
	return v.Unknown || v.Node != nil && len(v.Node.Content) > 0
}

// oneOfCategories reports each definition in the oneOf of a requirement
// that has another category than the requirement.
func oneOfCategories(ix *index.Index, b *resolve.Binding) []finding.Finding {
	if !b.Require.Set() {
		return nil
	}
	var out []finding.Finding
	for _, e := range b.Require.V {
		if e.Unknown || !e.Category.Set() || !e.OneOf.Set() || !wellFormed(e) {
			continue
		}
		for _, item := range e.OneOf.V {
			d := resolved(ix, item)
			if d == nil || !d.Interface.Set() || !d.Interface.V.Category.Set() {
				continue
			}
			if c := d.Interface.V.Category.V; c != e.Category.V {
				out = append(out, at(codeBindingOneOfCategory, item.Node, b.Units, "%s: definition %s@%s has the category %s, not %s", item.Path, d.ID.Name, d.ID.Version, c, e.Category.V))
			}
		}
	}
	return out
}

// wellFormed reports whether an entry of require has no POLICY_ENTRY_FORM.
func wellFormed(e *model.Entry) bool {
	return len(entryForm(index.EntryList{Place: index.Require}, e)) == 0
}

// bindingPhases reports each phase in require and place that does not exist
// for a direction it applies to, and each direction of the map form that no
// definition has.
func bindingPhases(ix *index.Index, b *resolve.Binding) []finding.Finding {
	var out []finding.Finding
	if b.Require.Set() {
		for _, e := range b.Require.V {
			if e.Unknown || !wellFormed(e) {
				continue
			}
			target, definition, known := targetDirections(ix, e)
			if len(target) > 0 {
				target = narrowed(target, e.Directions)
			} else {
				target, _ = names(e.Directions)
			}
			out = append(out, phaseProblems(e.Phase, target, definition, known, b.Units)...)
		}
	}
	if b.Place.Set() {
		for _, p := range b.Place.V {
			if p.Unknown {
				continue
			}
			directions, known := placedDirections(ix, p)
			out = append(out, phaseProblems(p.Phase, directions, directions, known, b.Units)...)
		}
	}
	return out
}

// phaseProblems checks one phase: a string must be a phase of each of the
// directions the entry has, and a key of a map one of the directions the
// definition has, with a phase of this direction. Nothing is said of the
// directions of a definition if not all of them are known.
func phaseProblems(phase model.Value[any], entry, definition []string, known bool, units []finding.Unit) []finding.Finding {
	if !phase.Set() {
		return nil
	}
	if name, ok := phase.V.(string); ok {
		wrong := slices.ContainsFunc(entry, func(d string) bool { return !model.PhaseExists(d, name) })
		switch {
		case !wrong:
			return nil
		case len(entry) > 1:
			return []finding.Finding{at(codeBindingPhase, phase.Node, units, "%s: must exist in both directions, as custom does; another phase is set per direction, with the keys request and response", phase.Path)}
		}
		return []finding.Finding{at(codeBindingPhase, phase.Node, units, "%s: %s", phase.Path, phaseOf(entry[0]))}
	}
	var out []finding.Finding
	for i := 0; i+1 < len(phase.Node.Content); i += 2 {
		k, v := phase.Node.Content[i], phase.Node.Content[i+1]
		path := phase.Path + "." + k.Value
		switch {
		case known && !slices.Contains(definition, k.Value):
			out = append(out, at(codeBindingPhase, k, units, "%s: the definition has no direction %s", path, k.Value))
		case !model.PhaseExists(k.Value, v.Value):
			out = append(out, at(codeBindingPhase, v, units, "%s: %s", path, phaseOf(k.Value)))
		}
	}
	return out
}

func phaseOf(direction string) string {
	return "must be a " + direction + " phase: " + strings.Join(model.Phases(direction), ", ")
}

// targetDirections returns the directions that an entry of a platform
// binding has without directions of its own, those of its definition or
// named policy, and those of the definition; false if the latter are not
// known. The named policy may state directions all the same.
func targetDirections(ix *index.Index, e *model.Entry) (target, definition []string, known bool) {
	if e.Ref.Set() {
		ds, ok := directionsOf(resolved(ix, e.Ref))
		return ds, ds, ok
	}
	if !e.Policy.Set() {
		return nil, nil, false
	}
	if _, _, ok := model.ParseReference(e.Policy.V); ok {
		return nil, nil, false
	}
	p, _, st := ix.NamedPolicy("", false, e.Policy.V)
	if st != index.Found || p.Directions.Unknown {
		return nil, nil, false
	}
	ds, ok := directionsOf(resolved(ix, p.Ref))
	if !ok {
		target, _ = names(p.Directions)
		return target, nil, false
	}
	return narrowed(ds, p.Directions), ds, true
}

// narrowed returns the directions that own names, or all of them if it
// names none. One that is not among them is ignored (POLICY_DIRECTION).
func narrowed(all []string, own model.Value[[]model.Value[string]]) []string {
	var out []string
	for _, d := range own.V {
		if slices.Contains(all, d.V) {
			out = append(out, d.V)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// placedDirections returns the directions of all versions of the definition
// an item of place moves, false if one of them is not known.
func placedDirections(ix *index.Index, p *model.Place) ([]string, bool) {
	if !p.Ref.Set() {
		return nil, false
	}
	r, ok := model.ParseDefinitionRef(p.Ref.V)
	if !ok || r.Prefixed || !slices.Contains(nameOrMajor.allowed, r.Form) {
		return nil, false
	}
	ds, known := ix.MatchingDefinitions(r)
	known = known && len(ds) > 0 // otherwise the reference has a finding
	var out []string
	for _, d := range ds {
		of, ok := directionsOf(d)
		known = known && ok
		for _, x := range of {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out, known
}

// bindingNoMatch warns about a binding that matches no API in any of its
// environments, and about one whose selector names a group that does not
// exist (BINDING_NO_MATCH). It looks at all environments at once, and says
// nothing about a binding that might match an API in an environment that is
// not checked, or one that an error hides. dropped are the files that are
// used as data files and have no LOAD_YAML.
func bindingNoMatch(b *index.Built, dropped map[*load.File]bool) []finding.Finding {
	all := b.Base.EnvironmentNames()
	merged := map[string]*index.Index{}
	for _, ix := range b.Environments {
		merged[ix.Env] = ix
	}
	unread := unreadGroups(b.Loaded, dropped)
	// An Environment whose name cannot be read is one that is not checked.
	unnamed := slices.ContainsFunc(b.Loaded.Resources, func(r *load.Resource) bool {
		return r.Known && r.Kind == model.KindEnvironment && !r.HasID && !r.Replaced
	})
	if len(all) == 0 && !unnamed {
		return nil // no Environment among the inputs
	}
	var out []finding.Finding
	for _, bd := range resolve.Bindings(b.Base) {
		if bd.LeftOut() {
			continue
		}
		envs, known := all, !unnamed
		if bd.Environments.Node != nil {
			envs, known = names(bd.Environments)
		}
		var checked []*index.Index
		for _, env := range envs {
			ix, ok := merged[env]
			if !ok {
				known = false
				continue
			}
			checked = append(checked, ix)
		}
		if slices.ContainsFunc(unread, func(r region) bool { return r.touches(bd) }) || unresolvedInReach(b.Base, b.Base, bd) ||
			slices.ContainsFunc(checked, func(ix *index.Index) bool { return unresolvedInReach(b.Base, ix, bd) }) {
			continue
		}
		if f, ok := unknownGroup(b.Base, bd); ok {
			out = append(out, f)
			continue
		}
		if known && !slices.ContainsFunc(checked, func(ix *index.Index) bool { return matchesAny(ix, bd) }) {
			out = append(out, warning(codeBindingNoMatch, bd.Selector.Key, bd.Units, "%s: matches no API in any environment of the binding", bd.Selector.Path))
		}
	}
	return out
}

// matchesAny reports whether a binding matches an API that exists in the
// environment of the variant.
func matchesAny(ix *index.Index, b *resolve.Binding) bool {
	for _, g := range sortedGroups(ix) {
		if !b.Reaches(g.Path) {
			continue
		}
		for _, a := range apis(ix, g) {
			if b.Expressions.Matches(resolve.Labels(g.Path, a)) {
				return true
			}
		}
	}
	return false
}

// unresolvedInReach reports whether a group or an API in the reach of a
// binding cannot be resolved in the variant. An API that does not exist in
// its environment, which is decided on the base, does not count.
func unresolvedInReach(base, ix *index.Index, b *resolve.Binding) bool {
	if slices.ContainsFunc(ix.LostGroups(), func(p string) bool { return region{group: p}.touches(b) }) {
		return true
	}
	for path, g := range ix.Groups {
		if !b.Reaches(path) {
			continue
		}
		if !resolve.GroupResolved(ix, path) {
			return true
		}
		for name, a := range g.APIs.V {
			if a.Unknown && (ix.Base || base.Groups[path].APIs.V[name].In(ix.Env)) {
				return true
			}
		}
	}
	return false
}

// unknownGroup warns about a selector that names a group that has no Group
// among the inputs, in the short form, In or Under, at the expression.
func unknownGroup(ix *index.Index, b *resolve.Binding) (finding.Finding, bool) {
	e, ok := b.Expressions[selector.Group]
	if !ok || e.Op != selector.In && e.Op != selector.Under {
		return finding.Finding{}, false
	}
	var missing []string
	for _, path := range e.Values {
		if _, st := ix.Group(path); st == index.NotFound && !slices.Contains(missing, path) {
			missing = append(missing, path)
		}
	}
	v := b.Selector.V[selector.Group]
	switch len(missing) {
	case 0:
		return finding.Finding{}, false
	case 1:
		return warning(codeBindingNoMatch, v.Node, b.Units, "%s: group %q does not exist", v.Path, missing[0]), true
	}
	for i := range missing {
		missing[i] = quote(missing[i])
	}
	return warning(codeBindingNoMatch, v.Node, b.Units, "%s: groups %s do not exist", v.Path, strings.Join(missing, ", ")), true
}

// region is a part of the group tree about which something is not known: a
// group with the groups below it, or every group.
type region struct {
	group string
	all   bool
}

// touches reports whether the region holds a group in the reach of a
// binding, or one above it.
func (r region) touches(b *resolve.Binding) bool {
	return r.all || b.Reaches(r.group) || model.Within(b.Group.Path, r.group)
}

// unreadGroups returns where a Group or a GroupOverride may be that cannot
// be read: in a file that LOAD_YAML leaves out, and in a document without a
// readable kind or identity (spec 002, Findings in explain). The files in
// dropped are data files without a LOAD_YAML.
func unreadGroups(loaded *load.Result, dropped map[*load.File]bool) []region {
	var out []region
	add := func(f *load.File) {
		if f.Input != nil && f.Input.Group != "" {
			out = append(out, region{group: f.Input.Group})
			return
		}
		out = append(out, region{all: true})
	}
	for _, f := range append(slices.Clone(loaded.Files), loaded.Piped...) {
		if f.Unparsable && !dropped[f] {
			add(f)
		}
	}
	for _, r := range loaded.Resources {
		switch {
		case r.Replaced || r.Known && (r.HasID || r.Kind != model.KindGroup && r.Kind != model.KindGroupOverride):
		case r.Known && r.HasGroup:
			// A group outside the group of its source cannot be there.
			if in := r.File.Input; in == nil || in.Group == "" || model.Within(r.Group, in.Group) {
				out = append(out, region{group: r.Group})
			}
		default:
			add(r.File)
		}
	}
	return out
}
