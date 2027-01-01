package resolve

import (
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// phaseAt is a phase that a platform binding sets for one direction, with
// its value and the path of it.
type phaseAt struct {
	name string
	node *source.Node
	path string
}

// PhaseFaults returns each phase in the require and place of a platform
// binding that does not exist for a direction it applies to, and each
// direction of the map form that no definition has (BINDING_PHASE).
func PhaseFaults(ix *index.Index, b *Binding) []Fault {
	var out []Fault
	if b.Require.Set() {
		for _, e := range b.Require.V {
			if !e.Unknown && WellFormed(index.Require, e) {
				_, faults := requirePhases(ix, e)
				out = append(out, faults...)
			}
		}
	}
	if b.Place.Set() {
		for _, p := range b.Place.V {
			if !p.Unknown {
				_, faults := placePhases(ix, p)
				out = append(out, faults...)
			}
		}
	}
	return out
}

// requirePhases reads the phase of an entry in the require of a platform
// binding, per direction. A string applies to the directions of the entry,
// or to those it states itself if those of its definition are not known.
func requirePhases(ix *index.Index, e *model.Entry) (map[string]phaseAt, []Fault) {
	if e.Phase.Node == nil {
		return nil, nil
	}
	t, known := TargetOf(ix, nil, e)
	own, _ := Strings(e.Directions)
	if len(t.Directions) > 0 {
		own = Narrowed(t.Directions, e.Directions)
	}
	all, _ := Directions(t.Definition)
	return phases(e.Phase, own, all, known)
}

// placePhases reads the phase of an item of place, per direction. A string
// applies to the directions of every version of the definition that ref
// matches.
func placePhases(ix *index.Index, p *model.Place) (map[string]phaseAt, []Fault) {
	var all []string
	r, known := reference(p.Ref, nameOrMajor)
	if known {
		var ds []*model.PolicyDefinition
		ds, known = ix.MatchingDefinitions(r)
		known = known && len(ds) > 0 // otherwise the reference has a finding
		for _, d := range ds {
			of, ok := Directions(d)
			known = known && ok
			for _, x := range of {
				if !slices.Contains(all, x) {
					all = append(all, x)
				}
			}
		}
	}
	return phases(p.Phase, all, all, known)
}

// phases reads one phase: a string must be a phase of each of the
// directions the entry has, and a key of a map one of the directions the
// definition has, with a phase of this direction. A phase with a fault
// counts as not set. Nothing is said of the directions of a definition if
// not all of them are known.
func phases(phase model.Value[any], entry, definition []string, known bool) (map[string]phaseAt, []Fault) {
	if !phase.Set() {
		return nil, nil
	}
	out := map[string]phaseAt{}
	if name, ok := phase.V.(string); ok {
		if slices.ContainsFunc(entry, func(d string) bool { return !model.PhaseExists(d, name) }) {
			text := "must exist in both directions, as custom does; another phase is set per direction, with the keys request and response"
			if len(entry) == 1 {
				text = phaseOf(entry[0])
			}
			return nil, []Fault{{phase.Node, phase.Path + ": " + text}}
		}
		for _, d := range entry {
			out[d] = phaseAt{name, phase.Node, phase.Path}
		}
		return out, nil
	}
	var faults []Fault
	for i := 0; i+1 < len(phase.Node.Content); i += 2 {
		k, v := phase.Node.Content[i], phase.Node.Content[i+1]
		path := phase.Path + "." + k.Value
		switch {
		case known && !slices.Contains(definition, k.Value):
			faults = append(faults, Fault{k, path + ": the definition has no direction " + k.Value})
		case !model.PhaseExists(k.Value, v.Value):
			faults = append(faults, Fault{v, path + ": " + phaseOf(k.Value)})
		default:
			out[k.Value] = phaseAt{v.Value, v, path}
		}
	}
	return out, faults
}

func phaseOf(direction string) string {
	return "must be a " + direction + " phase: " + strings.Join(model.Phases(direction), ", ")
}

// defaultPhase returns the phase of a definition for a direction: custom
// if it sets none or one that has DEF_PHASE, for which it returns false.
func defaultPhase(d *model.PolicyDefinition, direction string) (string, bool) {
	const custom = "custom"
	of := d.Interface.V.DefaultPhase
	if !of.Set() {
		return custom, true
	}
	v := of.V.Request
	if direction == model.Response {
		v = of.V.Response
	}
	switch {
	case !v.Set():
		return custom, true
	case !model.PhaseExists(direction, v.V):
		return custom, false
	}
	return v.V, true
}
