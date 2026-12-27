package render

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// This file orders and splits the policies of the route chains of an API and
// gives them slots (spec 003, Policy chains). It knows nothing about Envoy.

// routeFeatures are the adapters whose policies have no filter: they set
// fields of the route.
var routeFeatures = []string{routeAdapter, logAdapter}

// part is what one filter does: an instance, or one direction of it.
type part struct {
	instance *resolve.Instance
	// direction is empty for the whole instance.
	direction string
}

// name is the name of the filter in its slot.
func (p part) name() string {
	switch {
	case p.instance.Adapter.Name == corsAdapter:
		// The filter reads its settings from the route by this name, and an id
		// can be that of a slot.
		return p.instance.ID + "/cors"
	case p.direction == "":
		return p.instance.ID
	}
	return p.instance.ID + "/" + p.direction
}

// directions are those in which the filter acts.
func (p part) directions() []string {
	if p.direction == "" {
		return p.instance.Directions
	}
	return []string{p.direction}
}

// slotKey says which filters of an API may share a slot: the same part of the
// same id with the same version of a definition.
type slotKey struct {
	id, direction string
	definition    *model.PolicyDefinition
}

func (p part) key() slotKey { return slotKey{p.instance.ID, p.direction, p.instance.Definition} }

// filtered returns the instances that have a filter.
func filtered(instances []*resolve.Instance) []*resolve.Instance {
	return without(instances, func(i *resolve.Instance) bool { return slices.Contains(routeFeatures, i.Adapter.Name) })
}

// without returns a new list of the items for which left out is false.
func without[T any](list []T, out func(T) bool) []T {
	return slices.DeleteFunc(slices.Clone(list), out)
}

// sequence returns the filters of a chain without clashes in the order of
// Envoy's list, which runs forwards for a request and backwards for a
// response. An instance whose places in the two directions do not fit into
// one list is split.
func sequence(c *resolve.Chain) []part {
	request, response := filtered(c.Request), filtered(c.Response)
	slices.Reverse(response)
	missing := func(list []*resolve.Instance) func(*resolve.Instance) bool {
		return func(i *resolve.Instance) bool { return !slices.Contains(list, i) }
	}
	// Those that run in both directions, in the order of each.
	a, b := without(request, missing(response)), without(response, missing(request))
	// An instance on different sides of one that cannot be split has to give
	// way to it.
	forced := func(i *resolve.Instance) bool {
		return i.Adapter.Single && slices.ContainsFunc(a, func(w *resolve.Instance) bool {
			return !w.Adapter.Single && (slices.Index(a, w) < slices.Index(a, i)) != (slices.Index(b, w) < slices.Index(b, i))
		})
	}
	whole := without(a, forced)
	for j, partner := range slices.Backward(align(without(b, forced), whole)) {
		if partner < 0 {
			whole = slices.Delete(whole, j, j+1)
		}
	}
	var out []part
	add := func(i *resolve.Instance, direction string) {
		if !slices.Contains(a, i) {
			direction = "" // it runs in this direction only
		}
		out = append(out, part{i, direction})
	}
	// until adds the filters for the response that stand before the next
	// whole one.
	until := func() {
		for len(response) > 0 && !slices.Contains(whole, response[0]) {
			add(response[0], model.Response)
			response = response[1:]
		}
	}
	for _, i := range request {
		if slices.Contains(whole, i) {
			until()
			out, response = append(out, part{instance: i}), response[1:]
			continue
		}
		add(i, model.Request)
	}
	until()
	return out
}

// align returns, for every item of b, the index of its partner in a, or -1:
// a longest common subsequence. If there are several, the first item of b in
// which they differ has a partner, and of two partners it has the earlier
// one.
func align[T comparable](a, b []T) []int {
	rest := make([][]int, len(a)+1) // rest[i][j] is the length for a[i:] and b[j:]
	for i := range rest {
		rest[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			rest[i][j] = max(rest[i+1][j], rest[i][j+1])
			if a[i] == b[j] {
				rest[i][j] = 1 + rest[i+1][j+1]
			}
		}
	}
	out := make([]int, len(b))
	from := 0
	for j := range b {
		out[j] = -1
		for i := from; i < len(a); i++ {
			if a[i] == b[j] && 1+rest[i+1][j+1] == rest[from][j] {
				out[j], from = i, i+1
				break
			}
		}
	}
	return out
}

// assign gives every filter of every route of an API a slot and returns how
// many there are. The filters of the default route are the last ones. A
// filter has the same slot on all routes, unless two of them contradict each
// other in the order of the filters.
func assign(routes [][]part) (count int, at [][]int) {
	var g slotGraph
	at = make([][]int, len(routes))
	for n := range routes {
		r := (n + len(routes) - 1) % len(routes) // the default route, then the others in their order
		at[r] = g.add(routes[r])
	}
	slots := g.order()
	for _, row := range at {
		for i, n := range row {
			row[i] = slices.Index(slots, n)
		}
	}
	return len(slots), at
}

// slotGraph holds the filters that need a slot of their own, in the order in
// which they appear first, and which of them run before which.
type slotGraph struct {
	keys  []slotKey
	after [][]int // the filters that run after each one
}

// counts says how much depends on a filter having one slot: a counter exists
// once per slot, and that of the clients is a promise to them.
func (p part) counts() int {
	switch p.instance.Adapter.Name {
	case contractAdapter:
		return 2
	case limitAdapter:
		return 1
	}
	return 0
}

// add adds the filters of a route and returns the numbers they have in the
// graph: for each one the first with its key that fits the order of all
// routes so far, or a new one. Filters with counters choose first, so the
// limit of the clients always has the same.
func (g *slotGraph) add(route []part) []int {
	known := len(g.keys)
	at, order := make([]int, len(route)), make([]int, len(route))
	for i := range route {
		at[i], order[i] = known+i, i // as if all were new
	}
	slices.SortStableFunc(order, func(a, b int) int { return route[b].counts() - route[a].counts() })
	for _, i := range order {
		for n, key := range g.keys {
			if key != route[i].key() {
				continue
			}
			if at[i] = n; !reaches(g.with(route, at), n, n) {
				break
			}
			at[i] = known + i
		}
	}
	for i, n := range at {
		if n >= known {
			g.keys = append(g.keys, route[i].key())
			at[i] = len(g.keys) - 1
		}
	}
	g.after = g.with(route, at)
	return at
}

// with returns after with the order of the filters of a route that have some
// numbers.
func (g *slotGraph) with(route []part, at []int) [][]int {
	out := make([][]int, len(g.keys)+len(route))
	for n, list := range g.after[:min(len(g.after), len(g.keys))] {
		out[n] = slices.Clip(list)
	}
	for j := range route {
		for i := range j {
			if ordered(route[i], route[j]) && !slices.Contains(out[at[i]], at[j]) {
				out[at[i]] = append(out[at[i]], at[j])
			}
		}
	}
	return out
}

// ordered reports whether it matters which of two filters stands first.
func ordered(a, b part) bool {
	return slices.ContainsFunc(a.directions(), func(d string) bool { return slices.Contains(b.directions(), d) })
}

// reaches reports whether one filter runs before another, directly or
// through others.
func reaches(after [][]int, from, to int) bool {
	seen := make([]bool, len(after))
	var visit func(int) bool
	visit = func(n int) bool {
		return slices.ContainsFunc(after[n], func(m int) bool {
			if m == to {
				return true
			}
			if seen[m] {
				return false
			}
			seen[m] = true
			return visit(m)
		})
	}
	return visit(from)
}

// order returns the filters in an order that fits all routes: of those that
// can be next always the one that appears first.
func (g *slotGraph) order() []int {
	waits := make([]int, len(g.keys)) // for how many others
	for _, list := range g.after {
		for _, n := range list {
			waits[n]++
		}
	}
	var out []int
	for range g.keys {
		n := slices.Index(waits, 0)
		out = append(out, n)
		waits[n] = -1
		for _, m := range g.after[n] {
			waits[m]--
		}
	}
	return out
}

// minSlots is the number of slots in the listener of every group.
const minSlots = 32

// slotCount returns the number of slots in the listener of a group whose APIs
// need that many.
func slotCount(needed int) int { return max(minSlots, (needed+7)/8*8) }
