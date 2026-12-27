package validate

import (
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// The codes of what cannot be rendered whatever gateway serves an API (spec
// 003, Findings).
var codeRenderOrder = finding.Define("RENDER_ORDER")

// renderProblems returns what keeps the route chains of the APIs from being
// rendered, for each slice in which it occurs first.
func renderProblems(visits []visit) []chainProblem {
	var out []chainProblem
	var add func(chainProblem)
	for _, v := range visits {
		if v.from == "" {
			add = newRecord(&out).add
		}
		if v.api.Gone {
			continue
		}
		for _, c := range render.Clashes(v.api) {
			add(chainProblem{Problem: orderProblem(c), group: v.group, api: v.api.API, chain: c.Chain, from: v.from, ended: v.ended(c.Chain)})
		}
	}
	return out
}

// orderProblem reports a policy whose filter cannot run where the chain needs
// it.
func orderProblem(c render.Clash) *resolve.Problem {
	p := &resolve.Problem{Code: codeRenderOrder, Severity: finding.Error, Policy: c.Later.ID}
	var text string
	if c.First == nil {
		text = "policy " + c.Later.ID + " runs only on the " + c.Later.Directions[0] + ", but its filter needs both directions"
		p.Places = []resolve.Place{c.Later.Entries[0].ReferencePlace(text)}
	} else {
		runs := func(a, b *resolve.Instance) string {
			where := " runs behind "
			if render.Before(c.Chain, a, b, model.Request) {
				where = " runs before "
			}
			return "policy " + a.ID + where + b.ID + " in both directions, but Envoy reverses the order for the response and can split neither of them"
		}
		text = runs(c.Later, c.First)
		p.Places = []resolve.Place{c.Later.Entries[0].ReferencePlace(text), c.First.Entries[0].ReferencePlace(runs(c.First, c.Later))}
		p.Lacks = c.First.ID
	}
	for _, i := range []*resolve.Instance{c.Later, c.First} {
		if i != nil && i.Entries[0].Binding != nil {
			p.Bindings = append(p.Bindings, i.Entries[0].Binding)
		}
	}
	p.About = func(*model.Group) string { return text }
	return p
}
