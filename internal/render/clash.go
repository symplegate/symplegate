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
}

// Clashes returns the clashes in the route chains of an API (spec 003,
// Request and response order), none for a chain whose order is not certain
// and for a policy whose definition does not fit its adapter.
func Clashes(a *resolve.API) []Clash {
	var out []Clash
	for _, c := range a.Chains {
		if c.OrderKnown() {
			out = append(out, clashes(c)...)
		}
	}
	return out
}

func clashes(c *resolve.Chain) []Clash {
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
				out = append(out, Clash{c, i, o})
			}
		}
		whole = append(whole, i)
	}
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
