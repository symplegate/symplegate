package render

import (
	"slices"

	"github.com/symplegate/symplegate/internal/resolve"
)

// Clash is what keeps a route chain from being rendered, whatever gateway
// serves the API.
type Clash struct {
	Chain *resolve.Chain
	// Later is the instance that the clash is about, and First the one before
	// it in the cascade that sets the same on the route, nil if Later runs in
	// one direction although its filter needs both.
	Later, First *resolve.Instance
	// Fields are the names of what both set on the route. LaterValue and
	// FirstValue are the values of the first field in their configs, nil for
	// one that no option sets.
	Fields                 []string
	LaterValue, FirstValue *resolve.Value
}

// Clashes returns the clashes in the route chains of an API (spec 003,
// Request and response order, and Adapters), without those of policies whose
// definition does not fit its adapter. What an incomplete chain lacks may be
// the entry that adds a direction.
func Clashes(a *resolve.API) []Clash {
	var out []Clash
	for _, c := range a.Chains {
		if !c.Incomplete {
			out = append(out, directionClashes(c)...)
		}
		out = append(out, fieldClashes(c)...)
	}
	return out
}

// directionClashes returns the instances that run in one direction although
// their filter needs both.
func directionClashes(c *resolve.Chain) []Clash {
	var out []Clash
	for _, i := range c.Instances {
		if i.Adapter != nil && unsplittable(i) && len(i.Directions) < 2 {
			out = append(out, Clash{Chain: c, Later: i})
		}
	}
	return out
}

// unsplittable reports whether the filter of an instance needs both
// directions, so that it cannot become two filters.
func unsplittable(i *resolve.Instance) bool {
	return len(i.Adapter.Directions) == 2 && !i.Adapter.Single
}

// orderable reports whether the filters of a chain can be put in order: every
// adapter is known, every unsplittable filter runs in both directions, and
// there is at most one of them.
func orderable(c *resolve.Chain) bool {
	unknown := func(i *resolve.Instance) bool { return i.Adapter == nil }
	return !slices.ContainsFunc(c.Instances, unknown) && len(directionClashes(c)) == 0 &&
		len(without(c.Instances, func(i *resolve.Instance) bool { return !unsplittable(i) })) < 2
}

func fieldClashes(c *resolve.Chain) []Clash {
	var out []Clash
	for n, i := range c.Instances {
		own := fieldsOf(i)
		for _, o := range c.Instances[:n] {
			clash := Clash{Chain: c, Later: i, First: o}
			for _, f := range fieldsOf(o) {
				k := slices.IndexFunc(own, func(g field) bool { return g.name == f.name })
				if k < 0 {
					continue
				}
				if len(clash.Fields) == 0 {
					clash.LaterValue, clash.FirstValue = own[k].value, f.value
				}
				clash.Fields = append(clash.Fields, f.name)
			}
			if len(clash.Fields) > 0 {
				out = append(out, clash)
			}
		}
	}
	return out
}

// field is something of a route that an instance sets, value what its config
// states for it.
type field struct {
	name  string
	value *resolve.Value
}

// fieldsOf returns what an instance sets on the route itself.
func fieldsOf(i *resolve.Instance) []field {
	if i.Adapter == nil {
		return nil
	}
	switch i.Adapter.Name {
	case corsAdapter:
		return []field{{name: "the CORS headers"}}
	case logAdapter:
		return []field{{name: "the access log line"}}
	case soapAdapter:
		return []field{{name: "the format of errors"}}
	case routeAdapter:
	default:
		return nil
	}
	if i.Config == nil {
		return nil
	}
	var out []field
	add := func(in *resolve.Value, prefix string, names ...string) {
		for _, name := range names {
			if v := in.Props[name]; v != nil {
				out = append(out, field{prefix + name, v})
			}
		}
	}
	add(i.Config, "", "timeout", "idleTimeout", "retries")
	if r := i.Config.Props["rewrite"]; r != nil {
		add(r, "rewrite.", "path", "host")
	}
	add(i.Config, "", "redirect")
	return out
}
