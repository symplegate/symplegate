package resolve

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// Level is a level of the cascade as the resolved model names it (spec 002,
// Cascade). A group has two, its bindings without and with environments,
// and so has the platform.
type Level string

const (
	LevelPlatform    Level = "platform"
	LevelEnvironment Level = "environment"
	LevelGroup       Level = "group"
	LevelAPI         Level = "api"
	LevelRoute       Level = "route"
)

// The ranks of the levels in the cascade, 0 for the highest: the platform's
// two, two for each group on the path, the API and the route.
const (
	rankPlatform = 0
	rankGroup    = 2
	rankAPI      = 1000
	rankRoute    = 1001
)

// Entry is a policy entry of the form ref or policy that applies to a route
// chain.
type Entry struct {
	*model.Entry
	Target
	Level Level
	// Binding is the binding that requires the entry, and Exemption the one
	// that the entry is the replacement of; both are nil for an entry of an
	// API or a route.
	Binding   *Binding
	Exemption *Exemption
	// Group is the group that holds the entry, nil on the platform; API is
	// the API of an entry of an API or a route.
	Group *model.Group
	API   *model.API
	// Units are those of the resource that holds the entry.
	Units []finding.Unit
	// ID is the id the entry gives an instance: its id, or the name of its
	// definition or named policy, with a suffix from the second ref entry
	// without id for one definition in a list on (spec 002, Ids).
	ID string
	// lost is the name of the definition of an entry that is left out because
	// of an error, "" for any other one and if the name cannot be read. Such
	// an entry only counts for the exemptions that cover it and, if it is a
	// ref entry without id, for the ids and for which instance another one
	// belongs to.
	lost string
	// seq tells the entries of a resolver apart.
	seq int
	// rank is the level in the cascade and pos the position in the list.
	// Entries with one rank and binding are of one list.
	rank, pos int
	// own are the directions of the entry.
	own []string
	// phases are the phases that the entry sets per direction, only in a
	// platform binding; phaseFault is true if one of them has a finding.
	phases     map[string]phaseAt
	phaseFault bool
}

// definition returns the name of the definition of the entry.
func (e *Entry) definition() string {
	if e.lost != "" {
		return e.lost
	}
	return e.Definition.ID.Name
}

// naming is the value that gives the entry its id.
func (e *Entry) naming() model.Value[string] {
	if e.Entry.ID.Node != nil {
		return e.Entry.ID
	}
	return e.target()
}

// target is the reference of the entry, its ref or its policy.
func (e *Entry) target() model.Value[string] {
	if e.Entry.Ref.Node != nil {
		return e.Entry.Ref
	}
	return e.Entry.Policy
}

// ReferencePlace is a place at the reference of the entry, its ref or its
// policy, in the resource that holds it.
func (e *Entry) ReferencePlace(text string) Place {
	t := e.target()
	return e.place(t.Node, "%s: %s", t.Path, text)
}

// settings is the entry that holds the config: the named policy for a
// policy entry.
func (e *Entry) settings() *model.Entry {
	if e.Target.Policy != nil {
		return e.Target.Policy
	}
	return e.Entry
}

// configAt is where a finding about the configuration as a whole points in
// the entry: the key config, or the start of the entry without one.
func (e *Entry) configAt() *source.Node {
	if s := e.settings(); s.Config.Key == nil {
		return Start(s)
	}
	return e.settings().Config.Key
}

// Settings is the config of the entry, that of the named policy for a policy
// entry.
func (e *Entry) Settings() model.Value[any] { return e.settings().Config }

// Below reports whether the entry is of a lower level of the cascade than
// another one.
func (e *Entry) Below(o *Entry) bool { return e.rank > o.rank }

// sameSettings reports whether two entries have their config from one place.
func (e *Entry) sameSettings(o *Entry) bool { return e.settings() == o.settings() }

// sameList reports whether two entries stand in one list.
func (e *Entry) sameList(o *Entry) bool { return e.rank == o.rank && e.Binding == o.Binding }

// Name names the resource that holds the entry in the message of another
// one.
func (e *Entry) Name() string {
	switch {
	case e.Binding != nil:
		return "binding " + e.Binding.FullName()
	case e.Exemption != nil:
		return "exemption " + e.Exemption.FullName()
	}
	return "API " + e.Group.Path + ":" + e.API.Name
}

// seenFrom names the entry in the message of a finding at another entry: by
// its path in the same resource, otherwise by its resource. At an entry of a
// binding, an API is not named, so several with the same cause are one
// finding.
func (e *Entry) seenFrom(o *Entry) string {
	if o.Binding != nil && e.Binding == nil && e.Exemption == nil {
		return "an API"
	}
	if e.sameResource(o) {
		return e.Path
	}
	return e.Name()
}

// seenIn names the entry in the message of a finding in a group, nil on the
// platform: by its path if the group holds it, otherwise by its resource.
func (e *Entry) seenIn(g *model.Group) string {
	if e.Group != nil && g != nil && e.Group.Path == g.Path {
		return e.Path
	}
	return e.Name()
}

func (e *Entry) sameResource(o *Entry) bool {
	if e.Group == nil || o.Group == nil {
		return e.Binding == o.Binding && e.Exemption == o.Exemption
	}
	return e.Group.Path == o.Group.Path
}

// entryList is a list of entries as resolution reads it.
type entryList struct {
	// leftOut are the entries with the field lost set, which entries does not
	// hold, and lost those of them that count for the ids.
	entries, lost, leftOut []*Entry
	// complete is false if an entry is left out because of an error.
	complete bool
}

// read reads the entries of the form ref or policy in one list, written in
// the group from, nil on the platform. A requirement by category inserts
// nothing, and one that is left out does not make the list incomplete (spec
// 002, Incomplete chains).
func (r *Resolver) read(place index.Place, v model.Value[[]*model.Entry], base Entry) *entryList {
	out := &entryList{complete: !v.Unknown}
	count := map[string]int{} // of the ref entries without id, by definition name
	for i, m := range v.V {
		if place == index.Require && m.Category.Node != nil && m.Ref.Node == nil && m.Policy.Node == nil {
			continue
		}
		id, name := idOf(m), ""
		if m.ID.Node == nil && m.Ref.Node != nil {
			// An entry that is left out counts as well, also with an error in
			// its ref, as long as that names a definition.
			name = model.RefName(m.Ref.V)
			count[name]++
			id = numbered(name, count[name])
		}
		e := base
		e.Entry, e.pos, e.ID = m, i, id
		leaveOut := func() {
			out.complete = false
			if e.lost = r.definitionName(base.Group, m); e.lost != "" {
				out.leftOut = append(out.leftOut, &e)
			}
			if name != "" {
				out.lost = append(out.lost, &e)
			}
		}
		if !WellFormed(place, m) {
			leaveOut()
			continue
		}
		t, ok := TargetOf(r.ix, base.Group, m)
		if !ok || !r.ix.InterfaceKnown(t.Definition) {
			leaveOut()
			continue
		}
		e.Target = t
		e.own = Narrowed(t.Directions, m.Directions)
		if m.Phase.Node != nil {
			var faults []Fault
			if e.Binding != nil && e.Group == nil {
				e.phases, faults = requirePhases(r.ix, m)
			}
			e.phaseFault = len(e.phases) == 0 || len(faults) > 0 // BINDING_PHASE, POLICY_PHASE_OUTSIDE_BINDING
		}
		r.seq++
		e.seq = r.seq
		out.entries = append(out.entries, &e)
	}
	return out
}

// definitionName returns the name of the definition that an entry in a group,
// nil on the platform, refers to itself or through its named policy, "" if it
// cannot be read.
func (r *Resolver) definitionName(from *model.Group, m *model.Entry) string {
	if m.Ref.Node != nil {
		return model.RefName(m.Ref.V)
	}
	if p, _, ok := namedPolicy(r.ix, from, m); ok {
		return model.RefName(p.Ref.V)
	}
	return ""
}

// idOf returns the id that an entry gives an instance, without a suffix: its
// id, or the name of its named policy or of its definition.
func idOf(m *model.Entry) string {
	switch {
	case m.ID.Node != nil:
		return m.ID.V
	case m.Policy.Node != nil:
		return m.Policy.V
	}
	return model.RefName(m.Ref.V)
}

// required reads the entries in the require of a binding, once.
func (r *Resolver) required(b *Binding) *entryList {
	if l, ok := r.lists[b]; ok {
		return l
	}
	level, rank := b.level()
	l := r.read(index.Require, b.Require, Entry{Level: level, Binding: b, Group: b.Group, Units: b.Units, rank: rank})
	r.lists[b] = l
	return l
}

// compareEntries orders entries in the order of the cascade: by level, by
// the name of the binding within a level, and by position in a list.
func compareEntries(a, b *Entry) int {
	name := func(e *Entry) string {
		if e.Binding == nil {
			return ""
		}
		return e.Binding.Name
	}
	return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(name(a), name(b)), cmp.Compare(a.pos, b.pos))
}

// numbered writes an id with its suffix, which the first of a name has not.
func numbered(name string, n int) string {
	if n == 1 {
		return name
	}
	return name + "#" + strconv.Itoa(n)
}

// unnumbered returns an id without its suffix. No name holds a "#".
func unnumbered(id string) string {
	name, _, _ := strings.Cut(id, "#")
	return name
}
