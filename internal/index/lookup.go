package index

import (
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The lookups the rules on references need (spec 001, References). Whether
// a target exists is the same in every variant, because an override can
// neither add nor remove clients, APIs, plans or named policies and the
// platform resources are shared; only its parts can be unknown in a variant.

// FromOverride reports whether a position lies in an override merged into
// the variant, always false for the base. It compares positions, not
// files, because a Group and its GroupOverride may share a file, and not
// nodes, because the merge builds new nodes for maps and lists.
func (ix *Index) FromOverride(p finding.Position) bool {
	_, ok := ix.OverrideUnit(p)
	return ok
}

// OverrideUnit returns the scope unit of the GroupOverride merged into the
// variant that a position lies in, if any: a finding there belongs to it as
// well (spec 001, Scope and context, -f). For a rule that judges a gateway,
// the GatewayOverrides merged into it count as well.
func (ix *Index) OverrideUnit(p finding.Position) (finding.Unit, bool) {
	if ix.Gateway != nil {
		if u, ok := ix.Gateway.overridden[p]; ok {
			return u, true
		}
	}
	u, ok := ix.overridden[p]
	return u, ok
}

// mark records the position of a node and of every node below it with the
// unit of the override that holds them.
func mark(n *source.Node, u finding.Unit, set map[finding.Position]finding.Unit) {
	if n == nil {
		return
	}
	set[finding.Position{File: n.File, Line: n.Line, Column: n.Column}] = u
	for _, c := range n.Content {
		mark(c, u, set)
	}
}

// EnvironmentNamed looks up an Environment by name. One the load stage left
// out whose name can be read exists, but is unknown.
func (ix *Index) EnvironmentNamed(name string) Status {
	if _, ok := ix.Environments[name]; ok {
		return Found
	}
	if ix.targets[model.Identity{Kind: model.KindEnvironment, Name: name}] {
		return Unknown
	}
	return NotFound
}

// EnvironmentNames returns the name of every Environment among the inputs,
// sorted, also of one the load stage leaves out.
func (ix *Index) EnvironmentNames() []string {
	names := map[string]bool{}
	for name := range ix.Environments {
		names[name] = true
	}
	for id := range ix.targets {
		if id.Kind == model.KindEnvironment {
			names[id.Name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// OverrideLeftOut reports whether the load stage leaves out every
// GroupOverride of a group for the environment of the variant, always false
// for the base and for the result of Unmerged.
func (ix *Index) OverrideLeftOut(group string) bool {
	return !ix.Base && !ix.unmerged && !ix.overrides[group] && ix.targets[model.Identity{Kind: model.KindGroupOverride, GroupPath: group, Environment: ix.Env}]
}

// Overridden reports whether a GroupOverride of a group is merged into the
// variant.
func (ix *Index) Overridden(group string) bool {
	_, ok := ix.Groups[group]
	return ok && ix.overrides[group]
}

// Unmerged returns the variant of an environment with every group.yaml as
// it is: what holds in the environment without any override of it (spec
// 002, Overrides). base is the index of the base variant.
func (ix *Index) Unmerged(base *Index) *Index {
	out := *ix
	out.Groups = base.Groups
	out.overridden, out.overrides, out.unmerged = nil, nil, true
	return &out
}

// InterfaceKnown reports whether the interface of a definition is known: no
// SCHEMA finding lies in it outside the configSchema (spec 002, What is
// left out).
func (ix *Index) InterfaceKnown(d *model.PolicyDefinition) bool {
	return d.Interface.Set() && !ix.brokenInterfaces[d]
}

// BindingLeftOut reports whether the load stage leaves out every
// PolicyBinding of a name, so that it is not known what it requires.
func (ix *Index) BindingLeftOut() bool {
	for id := range ix.targets {
		if id.Kind == model.KindPolicyBinding && ix.PolicyBindings[id.Name] == nil {
			return true
		}
	}
	return false
}

// LostGroups returns the groups that have a document among the inputs but
// no usable Group, sorted: those whose every Group the load stage leaves
// out, and those that only a GroupOverride names, used or left out.
func (ix *Index) LostGroups() []string {
	lost := maps.Clone(ix.ungrouped)
	for id := range ix.targets {
		if _, active := ix.Groups[id.Name]; id.Kind == model.KindGroup && !active {
			lost[id.Name] = true
		}
	}
	return slices.Sorted(maps.Keys(lost))
}

// Client looks up a client in a group: unknown if the group's clients are.
// A client with a SCHEMA finding still exists.
func Client(g *model.Group, name string) Status {
	if g.Clients.Unknown {
		return Unknown
	}
	if _, ok := g.Clients.V[name]; ok {
		return Found
	}
	return NotFound
}

// APIIn looks up an API in a group, like Client.
func APIIn(g *model.Group, name string) Status {
	if g.APIs.Unknown {
		return Unknown
	}
	if _, ok := g.APIs.V[name]; ok {
		return Found
	}
	return NotFound
}

// Definition looks up a definition reference without prefix (spec 001,
// Definition references). NotFound means no definition of the name, active
// or left out by the load stage; NoVersion means no version of it matches.
// Found returns the highest active version that matches, for the bare name
// the highest active version. A reference is unknown, with no finding, when
// the highest match is a definition the load stage left out, or when
// nothing matches and a definition of the name has a version of another
// form, which counts for its name.
func (ix *Index) Definition(r model.DefinitionRef) (*model.PolicyDefinition, Status) {
	active, left := ix.Definitions[r.Name], ix.leftDefinitions[r.Name]
	if len(active) == 0 && len(left) == 0 {
		return nil, NotFound
	}
	if r.Form == model.FormName {
		if len(active) == 0 {
			return nil, Unknown
		}
		return active[len(active)-1], Found
	}
	return ix.matching(r.Name, r.Matches)
}

// DefinitionLeftOut reports whether the load stage leaves out every
// document of a PolicyDefinition whose identity can be read, so that
// nothing is known of it. A copy left out next to an active one, with the
// same name and version, does not count (spec 002, What is left out).
func (ix *Index) DefinitionLeftOut() bool {
	for name := range ix.leftDefinitions {
		if ix.VersionLeftOut(name) {
			return true
		}
	}
	return false
}

// VersionLeftOut reports whether the load stage leaves out a version of a
// definition, but not a copy next to an active one with its version.
func (ix *Index) VersionLeftOut(name string) bool {
	return slices.ContainsFunc(ix.leftDefinitions[name], func(v string) bool {
		return !slices.ContainsFunc(ix.Definitions[name], func(d *model.PolicyDefinition) bool { return d.ID.Version == v })
	})
}

// MatchingDefinitions returns every active definition that a reference
// without prefix matches, by version; all is false if more may match: one
// that the load stage leaves out, or one of the name whose version has
// another form.
func (ix *Index) MatchingDefinitions(r model.DefinitionRef) (ds []*model.PolicyDefinition, all bool) {
	all = true
	var versions []string
	for _, d := range ix.Definitions[r.Name] {
		versions = append(versions, d.ID.Version)
		if r.Matches(d.ID.Version) {
			ds = append(ds, d)
		} else if !model.ValidVersion(d.ID.Version) {
			all = false
		}
	}
	for _, v := range ix.leftDefinitions[r.Name] {
		if !slices.Contains(versions, v) && (r.Matches(v) || !model.ValidVersion(v)) {
			all = false
		}
	}
	return ds, all
}

// HighestDefinition looks up the definition of a name with the highest
// version, as a reference that matches every version would find it (spec
// 001, Plans and contracts): NotFound means no definition of the name,
// active or left out by the load stage. It is unknown, with no finding, when
// the highest valid version is a definition the load stage left out, or when
// no definition of the name has a valid version.
func (ix *Index) HighestDefinition(name string) (*model.PolicyDefinition, Status) {
	if len(ix.Definitions[name]) == 0 && len(ix.leftDefinitions[name]) == 0 {
		return nil, NotFound
	}
	d, st := ix.matching(name, model.ValidVersion)
	if st == NoVersion {
		return nil, Unknown
	}
	return d, st
}

// matching returns the highest version of a name that matches, among the
// active definitions and those the load stage left out, as Definition
// describes.
func (ix *Index) matching(name string, matches func(string) bool) (*model.PolicyDefinition, Status) {
	active, left := ix.Definitions[name], ix.leftDefinitions[name]
	var best *model.PolicyDefinition
	bestLeft, other := "", false
	for _, d := range active {
		v := d.ID.Version
		switch {
		case !model.ValidVersion(v):
			other = true
		case matches(v) && (best == nil || model.CompareVersions(v, best.ID.Version) > 0):
			best = d
		}
	}
	for _, v := range left {
		switch {
		case !model.ValidVersion(v):
			other = true
		case matches(v) && (bestLeft == "" || model.CompareVersions(v, bestLeft) > 0):
			bestLeft = v
		}
	}
	switch {
	case best == nil && bestLeft == "" && other:
		return nil, Unknown
	case best == nil && bestLeft == "":
		return nil, NoVersion
	case best == nil, bestLeft != "" && model.CompareVersions(bestLeft, best.ID.Version) > 0:
		return nil, Unknown
	}
	return best, Found
}

// NamedPolicy looks up a named policy for an entry written in the group
// from if inGroup, also the group "", or else on the platform: in the
// policies of that group,
// then of each group above it, then among the platform's Policy resources
// (spec 001, Policy entries). A group above that is not among the inputs
// is passed over; one the load stage left out, or whose policies are
// unknown, makes the result unknown. Found returns the named policy and the
// group it is in, nil for a platform Policy.
func (ix *Index) NamedPolicy(from string, inGroup bool, name string) (*model.Entry, *model.Group, Status) {
	for p, ok := from, inGroup; ok; p, ok = model.ParentGroup(p) {
		g, st := ix.Group(p)
		if st == Unknown {
			return nil, nil, Unknown
		}
		if st == NotFound {
			continue
		}
		if g.Policies.Unknown {
			return nil, nil, Unknown
		}
		if e, ok := g.Policies.V[name]; ok {
			if e.Unknown {
				return nil, nil, Unknown
			}
			return e, g, Found
		}
	}
	if p, ok := ix.Policies[name]; ok {
		if p.Spec.Unknown {
			return nil, nil, Unknown
		}
		return p.Spec, nil, Found
	}
	if ix.targets[model.Identity{Kind: model.KindPolicy, Name: name}] {
		return nil, nil, Unknown
	}
	return nil, nil, NotFound
}

// Binding looks up the binding an exemption names: an entry of the
// policyBindings of its group g, or a platform PolicyBinding if g is nil.
func (ix *Index) Binding(g *model.Group, name string) Status {
	if g != nil {
		if g.PolicyBindings.Unknown {
			return Unknown
		}
		if _, ok := g.PolicyBindings.V[name]; ok {
			return Found
		}
		return NotFound
	}
	if _, ok := ix.PolicyBindings[name]; ok {
		return Found
	}
	if ix.targets[model.Identity{Kind: model.KindPolicyBinding, Name: name}] {
		return Unknown
	}
	return NotFound
}
