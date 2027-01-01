package gateway

import (
	"maps"
	"slices"

	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
)

// Selector returns the selector of a gateway, false if it is not known or
// has a finding.
func Selector(ix *index.Index, g *model.Gateway) (resolve.Selector, bool) {
	if !g.APIs.V.Selector.Set() {
		return nil, false
	}
	for _, x := range g.APIs.V.Selector.V {
		if x.Unknown {
			return nil, false
		}
	}
	s, problems := resolve.ReadSelector(ix, g.APIs.V.Selector)
	return s, len(problems) == 0
}

// ListsGroup returns the index of the first item that names a group or one
// above it, -1 if there is none.
func ListsGroup(items model.Value[[]model.Value[string]], group string) int {
	return slices.IndexFunc(items.V, func(v model.Value[string]) bool { return v.Set() && model.Within(group, v.V) })
}

// Serves reports whether a gateway serves the APIs of a group that it
// selects.
func Serves(g *model.Gateway, group string) bool {
	groups := g.APIs.V.Groups
	return groups.Node == nil || ListsGroup(groups, group) >= 0
}

// Contains reports whether a bundle contains the APIs of a group that the
// gateway serves.
func Contains(b *model.Bundle, group string) bool {
	return ListsGroup(b.Groups, group) >= 0 && ListsGroup(b.Except, group) < 0
}

// APIs returns the APIs that a gateway serves in the environment of the
// index, sorted by group path and name: those of one of its bundles, or all
// with nil. An API that is not resolved there is left out.
func APIs(ix *index.Index, g *model.Gateway, bundle *model.Bundle) []*resolve.API {
	selector, ok := Selector(ix, g)
	if !ok {
		return nil
	}
	var out []*resolve.API
	for _, path := range slices.Sorted(maps.Keys(ix.Groups)) {
		if !Serves(g, path) || bundle != nil && !Contains(bundle, path) {
			continue
		}
		group := ix.Groups[path]
		for _, name := range slices.Sorted(maps.Keys(group.APIs.V)) {
			a := group.APIs.V[name]
			if resolve.Resolvable(ix, group, a) && selector.Matches(resolve.Labels(path, a)) {
				out = append(out, &resolve.API{Group: group, API: a})
			}
		}
	}
	return out
}
