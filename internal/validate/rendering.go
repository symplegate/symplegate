package validate

import (
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// The codes of what cannot be rendered whatever gateway serves an API (spec
// 003, Findings).
var (
	codeRenderOrder          = finding.Define("RENDER_ORDER", finding.Error, "Two policies of a route need an order on the request and the response that the gateway cannot give them, or a policy that needs both directions runs in one.")
	codeRenderConflict       = finding.Define("RENDER_CONFLICT", finding.Error, "Two policies of a route set the same setting of the whole route, such as its timeout.")
	codeRenderServiceAddress = finding.Define("RENDER_SERVICE_ADDRESS", finding.Error, "A route uses a policy whose service has no `local` block, and gwr knows no address for that service.")
)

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
		for _, c := range v.api.Chains {
			for _, i := range c.Instances {
				if p := addressProblem(i); p != nil {
					add(chainProblem{Problem: p, group: v.group, api: v.api.API, chain: c, from: v.from, ended: v.ended(c)})
				}
			}
		}
		for _, c := range render.Clashes(v.api) {
			problem := orderProblem
			if len(c.Fields) > 0 {
				problem = conflictProblem
			}
			add(chainProblem{Problem: problem(c), group: v.group, api: v.api.API, chain: c.Chain, from: v.from, ended: v.ended(c.Chain)})
		}
	}
	return out
}

// orderProblem reports a policy whose filter cannot run where the chain needs
// it.
func orderProblem(c render.Clash) *resolve.Problem {
	p := &resolve.Problem{Code: codeRenderOrder, Policy: c.Later.ID, Bindings: bindingsOf(c.Later.Entries[0])}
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
		p.Lacks, p.Bindings = c.First.ID, bindingsOf(c.Later.Entries[0], c.First.Entries[0])
	}
	p.About = func(*model.Group) resolve.Said { return resolve.Said{Text: text} }
	return p
}

// conflictProblem reports two policies that set the same field of a route,
// each at the entry that sets the first of these fields.
func conflictProblem(c render.Clash) *resolve.Problem {
	text := func(a, b *resolve.Instance) string {
		return "policy " + a.ID + " and policy " + b.ID + " both set " + strings.Join(c.Fields, ", ")
	}
	entry := func(i *resolve.Instance, v *resolve.Value) *resolve.Entry {
		if v != nil && v.Entry != nil {
			return v.Entry
		}
		return i.Entries[0]
	}
	later, first := entry(c.Later, c.LaterValue), entry(c.First, c.FirstValue)
	return &resolve.Problem{
		Code: codeRenderConflict, Policy: c.Later.ID, Lacks: c.First.ID,
		Places:   []resolve.Place{later.ReferencePlace(text(c.Later, c.First)), first.ReferencePlace(text(c.First, c.Later))},
		About:    func(*model.Group) resolve.Said { return resolve.Said{Text: text(c.Later, c.First)} },
		Bindings: bindingsOf(later, first),
	}
}

// addressProblem reports a policy whose service runs outside the pods: no
// environment can state the address of one yet.
func addressProblem(i *resolve.Instance) *resolve.Problem {
	d := i.Definition.Implementation
	if d.V.Type.V != model.TypeExtProc || gateway.LocalUnknown(i.Definition) || d.V.Local.Node != nil || !d.V.Service.Set() {
		return nil
	}
	text := "policy " + i.ID + " calls the service " + quote(d.V.Service.V) + ", which has no local block and no address in the environment"
	return &resolve.Problem{
		Code: codeRenderServiceAddress, Policy: i.ID, Bindings: bindingsOf(i.Entries[0]),
		Places: []resolve.Place{i.Entries[0].ReferencePlace(text)}, About: func(*model.Group) resolve.Said { return resolve.Said{Text: text} },
	}
}

// bindingsOf returns the bindings that bring the entries in.
func bindingsOf(entries ...*resolve.Entry) []*resolve.Binding {
	var out []*resolve.Binding
	for _, e := range entries {
		if e.Binding != nil {
			out = append(out, e.Binding)
		}
	}
	return out
}
