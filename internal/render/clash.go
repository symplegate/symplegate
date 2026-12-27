package render

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// Clash is what keeps a route chain from being rendered, whatever gateway
// serves the API.
type Clash struct {
	Chain *resolve.Chain
	// Later is the instance that the clash is about, and First the one before
	// it in the cascade that it clashes with, nil if it runs in one direction
	// although its filter needs both.
	Later, First *resolve.Instance
	// Fields are the names of what both set on the route, none if the clash is
	// about their order. LaterValue and FirstValue are the values of the first
	// field in their configs, nil for one that no option sets.
	Fields                 []string
	LaterValue, FirstValue *resolve.Value
}

// Clashes returns the clashes in the route chains of an API (spec 003,
// Request and response order, and Adapters), without those of policies whose
// definition does not fit its adapter, and those about the order only for a
// chain whose order is certain.
func Clashes(a *resolve.API) []Clash {
	var out []Clash
	for _, c := range a.Chains {
		if c.OrderKnown() {
			out = append(out, orderClashes(c)...)
		}
		out = append(out, fieldClashes(c)...)
	}
	return out
}

func orderClashes(c *resolve.Chain) []Clash {
	var out []Clash
	var whole []*resolve.Instance
	for _, i := range c.Instances {
		switch {
		case i.Adapter == nil || len(i.Adapter.Directions) < 2 || i.Adapter.Single:
			continue
		case len(i.Directions) < 2:
			out = append(out, Clash{Chain: c, Later: i})
			continue
		}
		for _, o := range whole {
			if Before(c, o, i, model.Request) == Before(c, o, i, model.Response) {
				out = append(out, Clash{Chain: c, Later: i, First: o})
			}
		}
		whole = append(whole, i)
	}
	return out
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

// Before reports whether an instance runs before another one in a direction
// in which both run.
func Before(c *resolve.Chain, a, b *resolve.Instance, direction string) bool {
	order := c.Request
	if direction == model.Response {
		order = c.Response
	}
	return slices.Index(order, a) < slices.Index(order, b)
}
