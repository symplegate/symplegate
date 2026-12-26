package resolve

import (
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// GroupResolved reports whether the APIs of a group can be resolved in the
// environment of the variant: every group on its path is among the inputs
// and known, and so is its override for the environment (spec 002, APIs
// that are not resolved).
func GroupResolved(ix *index.Index, path string) bool {
	for p, ok := path, true; ok; p, ok = model.ParentGroup(p) {
		g, st := ix.Group(p)
		if st != index.Found || g.APIs.Unknown || ix.OverrideLeftOut(p) {
			return false
		}
	}
	return true
}

// Region is a part of the group tree about which something is not known,
// because a file or document that could hold a resource for it cannot be
// read: a group with the groups below it, or every group.
type Region struct {
	Group string
	All   bool
	// Env is the environment that the resource is for if OneEnv is set;
	// otherwise it may be for any.
	Env    string
	OneEnv bool
}

// Touches reports whether the region holds a group in the reach of a
// binding, or one above it.
func (r Region) Touches(b *Binding) bool {
	return r.All || b.Reaches(r.Group) || model.Within(b.Group.Path, r.Group)
}

// Holds reports whether a resource for a group or for one above it may be
// in the region, in an environment.
func (r Region) Holds(group, env string) bool {
	return (!r.OneEnv || r.Env == env) && (r.All || model.Within(group, r.Group))
}
