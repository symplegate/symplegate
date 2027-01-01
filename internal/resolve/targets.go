package resolve

import (
	"slices"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
)

// Reading a policy entry and what it refers to. The rules of spg validate
// on entries and bindings use these functions as well, so that resolution
// leaves out exactly what they report.

// versioned, nameOrMajor and bare are the forms of a definition reference in
// an entry, in place and forbid, and in an exemption (spec 001, Definition
// references).
var (
	versioned   = []model.DefinitionForm{model.FormMajor, model.FormExact}
	nameOrMajor = []model.DefinitionForm{model.FormName, model.FormMajor}
	bare        = []model.DefinitionForm{model.FormName}
)

// reference parses a definition reference that needs one of the forms.
func reference(v model.Value[string], forms []model.DefinitionForm) (model.DefinitionRef, bool) {
	if !v.Set() {
		return model.DefinitionRef{}, false
	}
	r, ok := model.ParseDefinitionRef(v.V)
	return r, ok && !r.Prefixed && slices.Contains(forms, r.Form)
}

// Definition returns the definition a reference in an entry resolves to, or
// nil if it has a finding of its own or its target is unknown, so that what
// depends on it is skipped.
func Definition(ix *index.Index, v model.Value[string]) *model.PolicyDefinition {
	r, ok := reference(v, versioned)
	if !ok {
		return nil
	}
	d, st := ix.Definition(r)
	if st != index.Found {
		return nil
	}
	return d
}

// Directions returns the directions of a definition, false if they are not
// known.
func Directions(d *model.PolicyDefinition) ([]string, bool) {
	if d == nil || !d.Interface.Set() {
		return nil, false
	}
	return Strings(d.Interface.V.Directions)
}

// Strings returns the values of a list of strings, false if it or one of
// its items is not known.
func Strings(v model.Value[[]model.Value[string]]) ([]string, bool) {
	if !v.Set() {
		return nil, false
	}
	out := make([]string, 0, len(v.V))
	for _, item := range v.V {
		if !item.Set() {
			return nil, false
		}
		out = append(out, item.V)
	}
	return out, true
}

// Narrowed returns the directions that own names, or all of them if it
// names none. One that is not among them is ignored (POLICY_DIRECTION).
func Narrowed(all []string, own model.Value[[]model.Value[string]]) []string {
	var out []string
	for _, d := range own.V {
		if slices.Contains(all, d.V) && !slices.Contains(out, d.V) {
			out = append(out, d.V)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// Allowed returns the directions that an entry of the form ref or policy may
// name, which is written in the group from, nil on the platform: those that
// its named policy states, or else those of the definition. policy is the
// named policy with the group it is in, nil for one on the platform, or nil
// for a ref entry. ok is false if the directions are not known (spec 001,
// POLICY_DIRECTION).
func Allowed(ix *index.Index, from *model.Group, e *model.Entry) (directions []string, policy *model.Entry, group *model.Group, ok bool) {
	ref := e.Ref
	if !e.Ref.Set() {
		if policy, group, ok = namedPolicy(ix, from, e); !ok {
			return nil, nil, nil, false
		}
		if policy.Directions.Unknown || len(policy.Directions.V) > 0 { // an empty list counts as not set
			directions, ok = Strings(policy.Directions)
			return directions, policy, group, ok
		}
		ref = policy.Ref
	}
	directions, ok = Directions(Definition(ix, ref))
	return directions, policy, group, ok
}

// namedPolicy looks up the named policy of a policy entry that is written in
// the group from, nil on the platform.
func namedPolicy(ix *index.Index, from *model.Group, e *model.Entry) (*model.Entry, *model.Group, bool) {
	if !e.Policy.Set() {
		return nil, nil, false
	}
	if _, _, ok := model.ParseReference(e.Policy.V); ok {
		return nil, nil, false
	}
	path := ""
	if from != nil {
		path = from.Path
	}
	p, g, st := ix.NamedPolicy(path, from != nil, e.Policy.V)
	return p, g, st == index.Found
}

// Target is what an entry inserts.
type Target struct {
	Definition *model.PolicyDefinition
	// Policy is the named policy of a policy entry, with the group it is in,
	// nil for one on the platform, and the units of its resource.
	Policy      *model.Entry
	PolicyGroup *model.Group
	PolicyUnits []finding.Unit
	// Directions are those of an entry without directions of its own: of
	// the named policy, or else of the definition.
	Directions []string
}

// TargetOf returns what an entry of the form ref or policy inserts that is
// written in the group from, nil on the platform. It returns false if the
// reference has a finding of its own or its target is not known; then only
// the directions that a named policy states may be set.
func TargetOf(ix *index.Index, from *model.Group, e *model.Entry) (Target, bool) {
	var t Target
	ref := e.Ref
	if !e.Ref.Set() {
		p, g, ok := namedPolicy(ix, from, e)
		if !ok || !WellFormed(index.NamedPolicy, p) || p.Directions.Unknown {
			return t, false
		}
		t.Policy, t.PolicyGroup, ref = p, g, p.Ref
		if g != nil {
			t.PolicyUnits = g.Units
		} else {
			t.PolicyUnits = ix.Policies[e.Policy.V].Units
		}
	}
	t.Definition = Definition(ix, ref)
	ds, ok := Directions(t.Definition)
	if !ok {
		if t.Policy != nil {
			t.Directions, _ = Strings(t.Policy.Directions)
		}
		return t, false
	}
	t.Directions = ds
	if t.Policy != nil {
		t.Directions = Narrowed(ds, t.Policy.Directions)
	}
	return t, true
}
