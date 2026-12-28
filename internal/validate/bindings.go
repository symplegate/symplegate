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
	codeBindingEmpty         = finding.Define("BINDING_EMPTY", finding.Error, "A binding requires, forbids and moves no policy.")
	codeBindingPhase         = finding.Define("BINDING_PHASE", finding.Error, "A platform binding sets a phase that does not exist for a direction of the policy, or names a direction that the policy does not have.")
	codeBindingOneOfCategory = finding.Define("BINDING_ONEOF_CATEGORY", finding.Error, "A binding requires a category but lists a policy of another category under `oneOf`.")
	codeBindingNoMatch       = finding.Define("BINDING_NO_MATCH", finding.Warning, "A binding matches no API in any of its environments, or its selector names a group that does not exist.")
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
		if e.Unknown || !e.Category.Set() || !e.OneOf.Set() || !resolve.WellFormed(index.Require, e) {
			continue
		}
		for _, item := range e.OneOf.V {
			d := resolve.Definition(ix, item)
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

// bindingPhases reports the faults in the phases of a platform binding.
func bindingPhases(ix *index.Index, b *resolve.Binding) []finding.Finding {
	var out []finding.Finding
	for _, f := range resolve.PhaseFaults(ix, b) {
		out = append(out, at(codeBindingPhase, f.Node, b.Units, "%s", f.Text))
	}
	return out
}

// bindingNoMatch warns about a binding that matches no API in any of its
// environments, and about one whose selector names a group that does not
// exist (BINDING_NO_MATCH). It looks at all environments at once, and says
// nothing about a binding that might match an API in an environment that is
// not checked, or one that an error hides. dropped are the files that are
// used as data files and have no LOAD_YAML.
func bindingNoMatch(b *index.Built, dropped map[*load.File]bool) []finding.Finding {
	envs := environmentsOf(b)
	if envs == nil {
		return nil
	}
	unread := unreadGroups(b.Loaded, dropped)
	var out []finding.Finding
	for _, bd := range resolve.Bindings(b.Base) {
		if bd.LeftOut() {
			continue
		}
		checked, known := envs.of(bd.Environments)
		hidden := func(r resolve.Region) bool {
			return (!r.OneEnv || slices.ContainsFunc(checked, func(ix *index.Index) bool { return ix.Env == r.Env })) && r.Touches(bd)
		}
		if slices.ContainsFunc(unread, hidden) || unresolvedInReach(b.Base, b.Base, bd) ||
			slices.ContainsFunc(checked, func(ix *index.Index) bool { return unresolvedInReach(b.Base, ix, bd) }) {
			continue
		}
		if f, ok := unknownGroup(b.Base, bd); ok {
			out = append(out, f)
			continue
		}
		if known && !slices.ContainsFunc(checked, func(ix *index.Index) bool { return matchesAny(ix, bd) }) {
			out = append(out, at(codeBindingNoMatch, bd.Selector.Key, bd.Units, "%s: matches no API in any environment of the binding", bd.Selector.Path))
		}
	}
	return out
}

// environments are the environments among the inputs, for a rule that judges
// a resource over all of its environments together.
type environments struct {
	names  []string
	merged map[string]*index.Index
	// unnamed is true if the name of an Environment cannot be read: that is
	// one that is not checked.
	unnamed bool
}

// environmentsOf returns the environments among the inputs, nil without any.
func environmentsOf(b *index.Built) *environments {
	e := &environments{names: b.Base.EnvironmentNames(), merged: map[string]*index.Index{}}
	for _, ix := range b.Environments {
		e.merged[ix.Env] = ix
	}
	e.unnamed = slices.ContainsFunc(b.Loaded.Resources, func(r *load.Resource) bool {
		return r.Known && r.Kind == model.KindEnvironment && !r.HasID && !r.Replaced
	})
	if len(e.names) == 0 && !e.unnamed {
		return nil
	}
	return e
}

// named returns the names of the environments that a resource applies to:
// those that its field environments lists, or all without the field. It is
// false if one of them cannot be read.
func (e *environments) named(field model.Value[[]model.Value[string]]) ([]string, bool) {
	if field.Node != nil {
		return resolve.Strings(field)
	}
	return e.names, !e.unnamed
}

// of returns the variants of the environments that a resource applies to.
// It is false if one of them does not exist or is not checked.
func (e *environments) of(field model.Value[[]model.Value[string]]) ([]*index.Index, bool) {
	names, known := e.named(field)
	var out []*index.Index
	for _, name := range names {
		if ix, ok := e.merged[name]; ok {
			out = append(out, ix)
		} else {
			known = false
		}
	}
	return out, known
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
	if slices.ContainsFunc(ix.LostGroups(), func(p string) bool { return resolve.Region{Group: p}.Touches(b) }) {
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
		return at(codeBindingNoMatch, v.Node, b.Units, "%s: group %q does not exist", v.Path, missing[0]), true
	}
	for i := range missing {
		missing[i] = quote(missing[i])
	}
	return at(codeBindingNoMatch, v.Node, b.Units, "%s: groups %s do not exist", v.Path, strings.Join(missing, ", ")), true
}

// unreadGroups returns where a Group or a GroupOverride may be that cannot
// be read: in a file that LOAD_YAML leaves out, and in a document without a
// readable kind or identity (spec 002, Findings in explain). The files in
// dropped are data files without a LOAD_YAML.
func unreadGroups(loaded *load.Result, dropped map[*load.File]bool) []resolve.Region {
	var out []resolve.Region
	add := func(f *load.File, r resolve.Region) {
		if f.Input != nil && f.Input.Group != "" {
			r.Group = f.Input.Group
		} else {
			r.All = true
		}
		out = append(out, r)
	}
	for _, f := range append(slices.Clone(loaded.Files), loaded.Piped...) {
		if f.Unparsable && !dropped[f] {
			add(f, resolve.Region{})
		}
	}
	for _, r := range loaded.Resources {
		switch {
		case r.Replaced || r.Known && (r.HasID || r.Kind != model.KindGroup && r.Kind != model.KindGroupOverride):
		case r.Known && r.HasGroup:
			// A group outside the group of its source cannot be there.
			if in := r.File.Input; in == nil || in.Group == "" || model.Within(r.Group, in.Group) {
				out = append(out, resolve.Region{Group: r.Group})
			}
		default:
			var in resolve.Region
			if r.Known && r.Kind == model.KindGroupOverride {
				if _, n, ok := r.Doc.Root.At([]string{"metadata", "environment"}); ok {
					in.Env, in.OneEnv = n.Text()
				}
			}
			add(r.File, in)
		}
	}
	return out
}

// unreadBindings returns where a resource may be that cannot be read and
// that could add something to a route chain: a Group or a GroupOverride,
// and a PolicyBinding whose name cannot be read, which no source can hold.
func unreadBindings(loaded *load.Result, dropped map[*load.File]bool) []resolve.Region {
	out := unreadGroups(loaded, dropped)
	if slices.ContainsFunc(loaded.Resources, func(r *load.Resource) bool {
		return !r.Replaced && r.Known && !r.HasID && r.Kind == model.KindPolicyBinding && (r.File.Input == nil || r.File.Input.Platform)
	}) {
		out = append(out, resolve.Region{All: true})
	}
	return out
}
