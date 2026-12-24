package index

import (
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
)

// Place says where a list of policy entries is written (spec 001, Policy
// entries).
type Place int

const (
	// APIPolicies is the policies of an API.
	APIPolicies Place = iota + 1
	// RoutePolicies is the policies of a route.
	RoutePolicies
	// Require is the require of a PolicyBinding, on platform level or in a
	// group.
	Require
	// NamedPolicy is a named policy: the spec of a platform Policy or an
	// entry of a group's policies.
	NamedPolicy
	// Replacement is the replacement of an Exemption.
	Replacement
)

// EntryList is one list of policy entries, or a single entry as a list of
// one: a named policy or a replacement.
type EntryList struct {
	Place Place
	// Group is the group the entries are written in, nil on the platform.
	Group *model.Group
	// Units are the scope units of the resource that holds the entries.
	Units []finding.Unit
	// Binding is the binding of a Require list, with Platform true for a
	// platform PolicyBinding.
	Binding *model.Binding
	// Entries are the known entries, in their order; a list or entry that a
	// SCHEMA finding leaves out is not listed.
	Entries []*model.Entry
	// CredentialsOnly marks the replacement of an exemption without ref,
	// which only POLICY_CREDENTIAL_LITERAL checks (spec 001, Exemptions).
	CredentialsOnly bool
}

// Platform reports whether the entries are written in a platform resource.
func (l EntryList) Platform() bool { return l.Group == nil }

// GroupEntries returns the entry lists of every group of the variant, by
// group path: of each API that exists in the variant and of its routes, its
// named policies, the require of its bindings and the replacement of its
// exemptions; that of an exemption without ref is marked CredentialsOnly
// (spec 001, Exemptions).
func (ix *Index) GroupEntries() []EntryList {
	var out []EntryList
	for _, path := range slices.Sorted(maps.Keys(ix.Groups)) {
		g := ix.Groups[path]
		add := func(p Place, b *model.Binding, entries ...*model.Entry) {
			out = append(out, EntryList{Place: p, Group: g, Units: g.Units, Binding: b, Entries: known(entries)})
		}
		for _, a := range sorted(g.APIs) {
			if a.Unknown || (!ix.Base && !a.In(ix.Env)) {
				continue
			}
			if a.Policies.Set() {
				add(APIPolicies, nil, a.Policies.V...)
			}
			if !a.Routes.Set() {
				continue
			}
			for _, r := range a.Routes.V {
				if !r.Unknown && r.Policies.Set() {
					add(RoutePolicies, nil, r.Policies.V...)
				}
			}
		}
		for _, e := range sorted(g.Policies) {
			add(NamedPolicy, nil, e)
		}
		for _, b := range sorted(g.PolicyBindings) {
			if !b.Unknown && b.Require.Set() {
				add(Require, b, b.Require.V...)
			}
		}
		for _, e := range sorted(g.Exemptions) {
			if !e.Unknown && e.Replacement.Set() {
				out = append(out, EntryList{Place: Replacement, Group: g, Units: g.Units, Entries: known([]*model.Entry{e.Replacement.V}), CredentialsOnly: e.Ref.Node == nil})
			}
		}
	}
	return out
}

// PlatformEntries returns the entry lists of the platform's Policy,
// PolicyBinding and Exemption resources, by kind and name; the replacement
// of an exemption without ref is marked CredentialsOnly. They are the same
// in every variant.
func (ix *Index) PlatformEntries() []EntryList {
	var out []EntryList
	for _, name := range slices.Sorted(maps.Keys(ix.Policies)) {
		p := ix.Policies[name]
		out = append(out, EntryList{Place: NamedPolicy, Units: p.Units, Entries: known([]*model.Entry{p.Spec})})
	}
	for _, name := range slices.Sorted(maps.Keys(ix.PolicyBindings)) {
		b := ix.PolicyBindings[name]
		if !b.Spec.Unknown && b.Spec.Require.Set() {
			out = append(out, EntryList{Place: Require, Units: b.Units, Binding: b.Spec, Entries: known(b.Spec.Require.V)})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Exemptions)) {
		e := ix.Exemptions[name]
		if !e.Spec.Unknown && e.Spec.Replacement.Set() {
			out = append(out, EntryList{Place: Replacement, Units: e.Units, Entries: known([]*model.Entry{e.Spec.Replacement.V}), CredentialsOnly: e.Spec.Ref.Node == nil})
		}
	}
	return out
}

// known drops the entries that a SCHEMA finding leaves out.
func known(entries []*model.Entry) []*model.Entry {
	var out []*model.Entry
	for _, e := range entries {
		if e != nil && !e.Unknown {
			out = append(out, e)
		}
	}
	return out
}

// sorted returns the entries of a known map by key, nil for an unknown one.
func sorted[T any](v model.Value[map[string]T]) []T {
	if !v.Set() {
		return nil
	}
	out := make([]T, 0, len(v.V))
	for _, k := range slices.Sorted(maps.Keys(v.V)) {
		out = append(out, v.V[k])
	}
	return out
}
