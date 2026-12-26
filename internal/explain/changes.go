package explain

import (
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// changes writes what changes at each later boundary (spec 002, Text
// output): one line per instance and contract of the section, and one for
// the sunset, after which nothing changes any more.
func (a *API) changes(all []*Slice) []string {
	type line struct {
		row  []string // of an instance
		text string   // of a contract or the sunset
	}
	var lines []line
	for n, next := range all[1:] {
		before := all[n]
		if next.API.Gone {
			lines = append(lines, line{text: day(next.From) + "  every request gets 410  ← sunset"})
			break
		}
		for k, c := range next.Chains {
			for _, d := range difference(before.Chains[k], c, next.From) {
				row := []string{day(next.From)}
				if len(next.Chains) > 1 {
					row = append(row, text("route "+c.Name()))
				}
				lines = append(lines, line{row: append(row, d.phase, text(d.what), text("← "+d.cause))})
			}
		}
		if a.One {
			continue
		}
		for _, c := range before.API.Contracts {
			if !slices.ContainsFunc(next.API.Contracts, func(o *resolve.Contract) bool { return o.Contract == c.Contract }) {
				lines = append(lines, line{text: text(day(next.From) + "  contract " + c.Client.V + " removed  ← contract expires")})
			}
		}
	}
	var rows [][]string
	for _, l := range lines {
		if l.row != nil {
			rows = append(rows, l.row)
		}
	}
	aligned := columns(rows)
	var out []string
	for _, l := range lines {
		if l.row != nil {
			l.text, aligned = aligned[0], aligned[1:]
		}
		out = append(out, l.text)
	}
	return out
}

// changed is an instance that differs between two slices of a route chain.
type changed struct {
	phase, what, cause string
	// place is its place among the changes of the route chain.
	place []int
}

// difference compares a route chain with the same one in the slice before,
// which ends at a date.
func difference(before, after *resolve.Chain, at time.Time) []changed {
	find := func(c *resolve.Chain, id string) *resolve.Instance {
		if n := slices.IndexFunc(c.Instances, func(i *resolve.Instance) bool { return i.ID == id }); n >= 0 {
			return c.Instances[n]
		}
		return nil
	}
	var out []changed
	// add adds a line about an instance of the chain c, with the others that
	// the line is about.
	add := func(c *resolve.Chain, i *resolve.Instance, removed int, what string, about ...*resolve.Instance) {
		direction, order, n := model.Request, c.Request, 0
		if !slices.Contains(i.Directions, model.Request) {
			direction, order, n = model.Response, c.Response, 1
		}
		phase := i.Phases[direction]
		out = append(out, changed{
			phase: phase, what: what, cause: cause(before, append(about, i), at),
			place: []int{n, slices.Index(model.Phases(direction), phase), removed, slices.Index(order, i)},
		})
	}
	const first, second = 0, 1 // within a phase, what is removed stands first
	replaced := map[string]bool{}
	for _, i := range after.Instances {
		if old := find(before, i.ID); old != nil {
			if !same(old, i) {
				add(after, i, second, full(i)+" changed", old)
			}
			continue
		}
		var stood []*resolve.Instance // for the instance, in the order they ran
		for _, r := range running(before) {
			if r.Replaces() != nil && r.Replaces().ID == i.ID && find(after, r.ID) == nil {
				stood = append(stood, r)
			}
		}
		if len(stood) == 0 {
			add(after, i, second, full(i)+" added")
			continue
		}
		replaced[stood[0].ID] = true
		add(after, i, second, full(i)+" replaces "+full(stood[0]), stood[0])
	}
	for _, i := range before.Instances {
		if find(after, i.ID) == nil && !replaced[i.ID] {
			add(before, i, first, full(i)+" removed")
		}
	}
	slices.SortStableFunc(out, func(a, b changed) int { return slices.Compare(a.place, b.place) })
	return out
}

// running returns the instances of a route chain in the order they run, those
// of the request first.
func running(c *resolve.Chain) []*resolve.Instance {
	out := slices.Clone(c.Request)
	for _, i := range c.Response {
		if !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

// full names an instance with its version.
func full(i *resolve.Instance) string {
	if plainID(i) {
		return version(i)
	}
	return i.ID + " (" + version(i) + ")"
}

// same reports whether an instance is the same in two slices: its version,
// its phases and its sources, from which its config follows.
func same(a, b *resolve.Instance) bool {
	return a.Definition == b.Definition && slices.Equal(a.Directions, b.Directions) &&
		a.Phases[model.Request] == b.Phases[model.Request] && a.Phases[model.Response] == b.Phases[model.Response] &&
		slices.EqualFunc(a.Entries, b.Entries, func(x, y *resolve.Entry) bool {
			return x.Entry == y.Entry && x.Binding == y.Binding && x.Exemption == y.Exemption
		})
}

// cause names the exemptions that end at a date and applied to one of the
// instances in the route chain before, or else those that applied to the
// chain.
func cause(before *resolve.Chain, instances []*resolve.Instance, at time.Time) string {
	ending := slices.DeleteFunc(slices.Clone(before.Applied), func(x *resolve.Exemption) bool {
		end, ok := x.End()
		return !ok || !end.Equal(at)
	})
	applied := func(x *resolve.Exemption) bool {
		return slices.ContainsFunc(instances, func(i *resolve.Instance) bool {
			return slices.Contains(before.Allowed[i], x) || slices.ContainsFunc(i.Entries, func(e *resolve.Entry) bool {
				return e.Exemption == x || x.Removes(e)
			})
		})
	}
	if slices.ContainsFunc(ending, applied) {
		ending = slices.DeleteFunc(ending, func(x *resolve.Exemption) bool { return !applied(x) })
	}
	slices.SortFunc(ending, resolve.CompareExemptions)
	names := make([]string, 0, len(ending))
	for _, x := range ending {
		names = append(names, x.FullName())
	}
	if len(names) == 1 {
		return "exemption " + names[0] + " expires"
	}
	return "exemptions " + strings.Join(names, ", ") + " expire"
}
