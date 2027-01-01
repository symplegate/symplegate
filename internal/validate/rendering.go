package validate

import (
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// The codes of what cannot be rendered whatever gateway serves an API (spec
// 003, Findings).
var (
	codeRenderOrder          = finding.Define("RENDER_ORDER", finding.Error, "A policy that must run in both directions, such as `gwr-cors`, runs in only one of them on a route.")
	codeRenderConflict       = finding.Define("RENDER_CONFLICT", finding.Error, "Two policies of a route set the same thing for the whole route, such as its timeout or its CORS headers.")
	codeRenderServiceAddress = finding.Define("RENDER_SERVICE_ADDRESS", finding.Error, "A route uses a policy whose service has no `local` block, and gwr knows no address for that service.")
)

// renderProblems returns what keeps the route chains of the APIs from being
// rendered, for each slice in which it occurs first.
func renderProblems(env *model.Environment, visits []visit) []chainProblem {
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
				if p := addressProblem(env, i); p != nil {
					add(chainProblem{Problem: p, group: v.group, api: v.api.API, chain: c, from: v.from, ended: v.ended(c)})
				}
			}
		}
		for _, c := range render.Clashes(v.api) {
			problem := conflictProblem
			if c.First == nil {
				problem = orderProblem
			}
			add(chainProblem{Problem: problem(c), group: v.group, api: v.api.API, chain: c.Chain, from: v.from, ended: v.ended(c.Chain)})
		}
	}
	return out
}

// orderProblem reports a policy that runs in one direction although its
// filter needs both.
func orderProblem(c render.Clash) *resolve.Problem {
	text := "policy " + c.Later.ID + " runs only on the " + c.Later.Directions[0] + ", but its filter needs both directions"
	return &resolve.Problem{
		Code: codeRenderOrder, Policy: c.Later.ID, Bindings: bindingsOf(c.Later.Entries[0]),
		Places: []resolve.Place{c.Later.Entries[0].ReferencePlace(text)}, About: func(*model.Group) resolve.Said { return resolve.Said{Text: text} },
	}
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

// addressProblem reports a policy whose service runs outside the pods and has
// no address in the environment. An address that a SCHEMA finding leaves out
// is there.
//
// The renderer cannot build the cluster of such a service yet (spec 019, tasks,
// B), so a service with an address is reported as well.
func addressProblem(env *model.Environment, i *resolve.Instance) *resolve.Problem {
	d := i.Definition.Implementation.V
	if d.Type.V != model.TypeExtProc || !i.Definition.WithoutLocal() || !d.Service.Set() || env == nil || env.Services.Unknown {
		return nil
	}
	missing := " and no address in the environment"
	if s, ok := env.Services.V[d.Service.V]; ok {
		if s.Unknown {
			return nil
		}
		missing = ", and this version of gwr cannot render its address"
	}
	text := "policy " + i.ID + " calls the service " + quote(d.Service.V) + ", which has no local block" + missing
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
