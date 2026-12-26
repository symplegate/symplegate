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
