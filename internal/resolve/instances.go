package resolve

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// Instance is a policy of a route chain, built from the entries that
// contribute to it (spec 002, Building instances).
type Instance struct {
	ID         string
	Definition *model.PolicyDefinition
	// Entries are in the order of the cascade, without those left out by
	// RESOLVE_VERSION_CONFLICT, which all still holds.
	Entries, all []*Entry
	// Directions are the directions it runs in, request first, and Phases
	// its phase in each.
	Directions []string
	Phases     map[string]string
	// PlacedBy are the platform bindings per direction whose place states
	// the phase that the instance has there, in the order of the cascade.
	PlacedBy map[string][]*Binding
	// Adapter is what renders the instance, nil if its definition does not
	// fit one.
	Adapter *schema.Adapter
	// Config is the merged config, filled in, nil if it is unknown because
	// of an error.
	Config *Value
	// ConfigFault is set if the merged config has a finding or, after
	// RESOLVE_AMBIGUOUS or RESOLVE_VERSION_CONFLICT, was not checked as a
	// whole, so that the schema of the adapter may not accept it.
	ConfigFault bool
	// ambiguous is set after RESOLVE_AMBIGUOUS, conflict after
	// RESOLVE_VERSION_CONFLICT: its config is not checked as a whole.
	ambiguous, conflict bool
	// phaseFault is set if one of its phases has an error, and phaseConflict
	// after a RESOLVE_CONFLICT about them, so that its place in the order is
	// not certain.
	phaseFault, phaseConflict bool
	// replaces is the instance that this one replaces, as it is without any
	// exemption, nil for one that is no replacement; permitted is what an
	// expired allow leaves of it.
	replaces, permitted *Instance
}

// Replaces returns the instance that this one replaces, as it is without any
// exemption, or nil. The exemption is that of its only entry.
func (i *Instance) Replaces() *Instance { return i.replaces }

// compareInstances orders the instances of a route chain by their first
// entries. A replacement has the place of the instance it replaces, after
// what remains of it, and those at one place follow their exemptions.
func compareInstances(a, b *Instance) int {
	at := func(i *Instance) (*Entry, int) {
		if i.replaces != nil {
			return i.replaces.Entries[0], 1 + i.Entries[0].Exemption.order
		}
		return i.Entries[0], 0
	}
	x, m := at(a)
	y, n := at(b)
	return cmp.Or(compareEntries(x, y), cmp.Compare(m, n))
}

// instanceKey says which entries form one instance: ref entries without id
// by the name of their definition, those with an id by the id, and policy
// entries by the named policy they use.
type instanceKey struct {
	kind, name string
	policy     *model.Entry
}

func (e *Entry) plain() bool { return e.Target.Policy == nil && e.Entry.ID.Node == nil }

func keyOf(e *Entry) instanceKey {
	switch {
	case e.Target.Policy != nil:
		return instanceKey{"policy", e.Entry.Policy.V, e.Target.Policy}
	case e.Entry.ID.Node != nil:
		return instanceKey{"id", e.ID, nil}
	}
	return instanceKey{"ref", e.definition(), nil}
}

// group forms the instances of a route chain from its entries and gives them
// their ids. It returns them in the order of their first entries, and one
// RESOLVE_AMBIGUOUS per entry that could belong to two instances and per
// instance whose id another one has.
//
// The entries lost take part as if they had no error, so that solving it
// does not change which instance another entry belongs to, nor its id. No
// instance holds one in the end, and none gets a finding.
//
// reserved are ids that replacements have, which no instance gets as its next
// free id.
func group(entries, lost []*Entry, reserved map[string]bool) ([]*Instance, []*Problem) {
	all := entries
	if len(lost) > 0 {
		all = slices.Concat(entries, lost)
		slices.SortStableFunc(all, compareEntries)
	}
	var out []*Instance
	var problems []*Problem
	byKey := map[instanceKey]*Instance{}
	add := func(e *Entry) *Instance {
		i := &Instance{ID: e.ID, Entries: []*Entry{e}}
		out = append(out, i)
		return i
	}
	// split holds the definitions that the first list with one has several
	// times: each of these entries has an instance of its own.
	split := map[string]bool{}
	for _, e := range all {
		k := keyOf(e)
		i := byKey[k]
		switch {
		case i == nil:
			byKey[k] = add(e)
		case !e.plain():
			i.Entries = append(i.Entries, e)
		case i.Entries[0].sameList(e):
			split[k.name] = true
			add(e)
		case split[k.name] || slices.ContainsFunc(i.Entries, e.sameList):
			if e.lost == "" {
				problems = append(problems, ambiguous(e, beside(i.Entries[0], entries), false))
			}
			add(e).ambiguous = true
		default:
			i.Entries = append(i.Entries, e)
		}
	}
	isLost := func(e *Entry) bool { return e.lost != "" }
	kept := func(i *Instance) *Entry {
		return i.Entries[slices.IndexFunc(i.Entries, func(e *Entry) bool { return !isLost(e) })]
	}
	taken := map[string]*Instance{}
	left := map[string]bool{} // the ids of those that only lost entries form
	var again []*Instance
	for _, i := range out {
		if i.ambiguous {
			again = append(again, i)
			continue
		}
		if !slices.ContainsFunc(i.Entries, func(e *Entry) bool { return !isLost(e) }) {
			left[i.ID] = true
			continue
		}
		if first := taken[i.ID]; first != nil {
			problems = append(problems, ambiguous(kept(i), kept(first), true))
			i.ambiguous = true
			again = append(again, i)
			continue
		}
		taken[i.ID] = i
	}
	for _, i := range again {
		i.ID = free(unnumbered(i.ID), func(id string) bool { return taken[id] != nil || left[id] || reserved[id] })
		taken[i.ID] = i
	}
	if len(lost) > 0 {
		for _, i := range out {
			i.Entries = slices.DeleteFunc(i.Entries, isLost)
		}
		out = slices.DeleteFunc(out, func(i *Instance) bool { return len(i.Entries) == 0 })
		slices.SortStableFunc(out, func(a, b *Instance) int { return compareEntries(a.Entries[0], b.Entries[0]) })
	}
	return out, problems
}

// beside returns, for an entry that is lost, the first one of its definition
// in the same list that is not, or the entry itself.
func beside(e *Entry, entries []*Entry) *Entry {
	if e.lost != "" {
		if n := slices.IndexFunc(entries, func(o *Entry) bool { return o.plain() && o.sameList(e) && o.definition() == e.lost }); n >= 0 {
			return entries[n]
		}
	}
	return e
}

// free returns an id with the next free suffix.
func free(name string, taken func(string) bool) string {
	for n := 2; ; n++ {
		if id := numbered(name, n); !taken(id) {
			return id
		}
	}
}

// ambiguous reports the entry e because of the earlier entry other: it could
// belong to the instance of that entry or to another one of its definition,
// or sameID, it gives its instance the id that the instance of that entry
// has.
func ambiguous(e, other *Entry, sameID bool) *Problem {
	a, b := e.naming(), other.naming()
	text := func(see string) string {
		if sameID {
			return "gives its instance the same id as " + see + "; another name or id solves this"
		}
		return "could belong to several instances of its definition, see " + see + "; an id solves this"
	}
	return &Problem{
		Code:     codeAmbiguous,
		Severity: finding.Error,
		Places: []Place{
			e.place(a.Node, "%s: %s", a.Path, text(other.seenFrom(e))),
			other.place(b.Node, "%s: %s cannot be told apart from this entry", b.Path, e.seenFrom(other)),
		},
		About: func(g *model.Group) string {
			a, b := e.seenIn(g), other.seenIn(g)
			if a == b {
				return fmt.Sprintf("policy %s: two entries of %s cannot be told apart", unnumbered(e.ID), a)
			}
			return fmt.Sprintf("policy %s: %s cannot be told apart from %s", unnumbered(e.ID), a, b)
		},
		Bindings: bindingsOf(e, other),
	}
}

// versions leaves out the entries of an instance that resolve to another
// definition or version than its first one, each a RESOLVE_VERSION_CONFLICT.
func (i *Instance) versions() []*Problem {
	first := i.Entries[0]
	i.Definition = first.Definition
	var out []*Problem
	var kept []*Entry
	for _, e := range i.Entries {
		if e.Definition == first.Definition {
			kept = append(kept, e)
			continue
		}
		i.conflict = true
		a, b := e.target(), first.target()
		of, is := versionOf(e.Definition), versionOf(first.Definition)
		out = append(out, &Problem{
			Code:     codeVersionConflict,
			Severity: finding.Error,
			Places: []Place{
				e.place(a.Node, "%s: resolves to %s, but %s to %s", a.Path, of, first.seenFrom(e), is),
				first.place(b.Node, "%s: resolves to %s, but %s to %s", b.Path, is, e.seenFrom(first), of),
			},
			About: func(g *model.Group) string {
				a, b := e.seenIn(g), first.seenIn(g)
				if a == b {
					return fmt.Sprintf("policy %s: two entries of %s resolve to %s and %s", i.ID, a, is, of)
				}
				return fmt.Sprintf("policy %s: %s resolves to %s, but %s to %s", i.ID, a, of, b, is)
			},
			Bindings: bindingsOf(e, first),
		})
	}
	i.all, i.Entries = i.Entries, kept
	return out
}

func versionOf(d *model.PolicyDefinition) string { return d.ID.Name + "@" + d.ID.Version }

// phases sets the directions of an instance and its phase in each (spec 002,
// Building instances, steps 5 and 6): the one that the platform bindings of
// the chain set, through phase in require or a matching place, or else the
// defaultPhase of the definition. Every phase that differs from the first
// one in the order of the cascade is a RESOLVE_CONFLICT.
//
// A replacement has the phases of the instance it replaces in the directions
// of that one, whatever else sets them. They are certain also if bindings set
// different ones for that instance: it has the first, and no finding.
func (i *Instance) phases(places []*placed) []*Problem {
	i.Phases = map[string]string{}
	var open []string // the directions whose phase is not that of the instance replaced
	for _, d := range []string{model.Request, model.Response} {
		if !slices.ContainsFunc(i.Entries, func(e *Entry) bool { return slices.Contains(e.own, d) }) {
			continue
		}
		i.Directions = append(i.Directions, d)
		if i.replaces != nil && i.replaces.Phases[d] != "" {
			i.Phases[d] = i.replaces.Phases[d]
			i.phaseFault = i.phaseFault || i.replaces.phaseFault
			continue
		}
		open = append(open, d)
	}
	if len(open) == 0 {
		return nil
	}
	type setting struct {
		b      *Binding
		phases map[string]phaseAt
	}
	var all []setting // of each binding, require before place, in the order of the lists
	for _, e := range i.Entries {
		i.phaseFault = i.phaseFault || e.phaseFault
		if e.phases != nil {
			all = append(all, setting{e.Binding, e.phases})
		}
	}
	for _, p := range places {
		if matches(p.ref, i.Definition) {
			i.phaseFault = i.phaseFault || p.fault
			all = append(all, setting{p.binding, p.phases})
		}
	}
	slices.SortStableFunc(all, func(a, b setting) int { return compareBindings(a.b, b.b) })
	var out []*Problem
	type pair struct {
		phase *source.Node
		first *Binding
	}
	reported := map[pair]bool{}
	for _, d := range open {
		var first *phaseAt
		var by *Binding
		for _, s := range all {
			p, ok := s.phases[d]
			switch {
			case !ok:
			case first == nil:
				first, by = &p, s.b
			case p.name != first.name:
				i.phaseConflict = true
				if at := (pair{p.node, by}); !reported[at] {
					reported[at] = true
					out = append(out, i.differingPhase(p, *first, s.b, by))
				}
			}
		}
		if first != nil {
			i.Phases[d] = first.name
			for _, p := range places {
				if matches(p.ref, i.Definition) && p.phases[d].name == first.name && !slices.Contains(i.PlacedBy[d], p.binding) {
					if i.PlacedBy == nil {
						i.PlacedBy = map[string][]*Binding{}
					}
					i.PlacedBy[d] = append(i.PlacedBy[d], p.binding)
				}
			}
			continue
		}
		phase, ok := defaultPhase(i.Definition, d)
		i.Phases[d] = phase
		i.phaseFault = i.phaseFault || !ok
	}
	return out
}

// differingPhase reports the phase p of the binding a, which differs from
// the first one, of the binding b.
func (i *Instance) differingPhase(p, first phaseAt, a, b *Binding) *Problem {
	see := func(from, to *Binding, path string) string {
		if from == to {
			return path
		}
		return "binding " + to.FullName()
	}
	name := i.Definition.ID.Name
	return &Problem{
		Code:     codeConflict,
		Severity: finding.Error,
		Places: []Place{
			{Node: p.node, Text: fmt.Sprintf("%s: policy %s has another phase in %s", p.path, name, see(a, b, first.path)), Units: a.Units, Parts: []*source.Node{p.node}},
			{Node: first.node, Text: fmt.Sprintf("%s: policy %s has another phase in %s", first.path, name, see(b, a, p.path)), Units: b.Units, Parts: []*source.Node{first.node}},
		},
		About: func(*model.Group) string {
			if a == b {
				return fmt.Sprintf("policy %s: binding %s sets different phases", name, a.FullName())
			}
			return fmt.Sprintf("policy %s: binding %s and binding %s set different phases", name, b.FullName(), a.FullName())
		},
		Bindings: []*Binding{a, b},
	}
}

// placed is an item of the place of a platform binding.
type placed struct {
	binding *Binding
	ref     model.DefinitionRef
	phases  map[string]phaseAt
	fault   bool
}

// matches reports whether a reference of the form name or name@major, as in
// place and forbid, matches a definition.
func matches(ref model.DefinitionRef, d *model.PolicyDefinition) bool {
	return d.ID.Name == ref.Name && (ref.Form == model.FormName || ref.Matches(d.ID.Version))
}

// places reads the place of a platform binding, false if one of its items is
// left out because of an error.
func (r *Resolver) places(b *Binding) ([]*placed, bool) {
	if b.Group != nil {
		return nil, true
	}
	var out []*placed
	complete := true
	for _, p := range b.Place.V {
		ref, ok := reference(p.Ref, nameOrMajor)
		if !ok {
			complete = false
			continue
		}
		if known, _ := r.ix.MatchingDefinitions(ref); len(known) == 0 {
			complete = false
			continue
		}
		phases, faults := placePhases(r.ix, p)
		out = append(out, &placed{b, ref, phases, len(faults) > 0})
	}
	return out, complete
}
