package index

import (
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

type fit struct {
	adapter  *schema.Adapter
	problems []finding.Finding
}

// Adapter returns the adapter that renders the policies of a definition, nil
// if there is none that the definition fits; problems are then its
// DEF_ADAPTER_UNKNOWN or DEF_ADAPTER_SCHEMA findings (spec 003, Adapters).
// It is also nil, without problems, if the implementation is unknown.
func (ix *Index) Adapter(d *model.PolicyDefinition) (*schema.Adapter, []finding.Finding) {
	x, ok := ix.adapters[d]
	if !ok {
		a, problems := ix.adapter(d)
		if len(problems) > 0 {
			a = nil
		}
		x = &fit{a, problems}
		ix.adapters[d] = x
	}
	return x.adapter, x.problems
}

func (ix *Index) adapter(d *model.PolicyDefinition) (*schema.Adapter, []finding.Finding) {
	im := d.Implementation.V
	if !d.Implementation.Set() || !im.Type.Set() || im.Type.V == model.TypeEnvoy && !im.Filter.Set() {
		return nil, nil
	}
	var out []finding.Finding
	add := func(code finding.Code, n *source.Node, message string) {
		out = append(out, finding.Finding{
			Code: code, Severity: code.Severity(), Units: d.Units, Message: message,
			Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
		})
	}
	a := schema.AdapterOf(im.Type.V, im.Filter.V)
	if a == nil {
		switch im.Type.V {
		case model.TypeExtAuthz:
			add(schema.CodeDefAdapterUnknown, im.Type.Node, im.Type.Path+": gwr cannot render extAuthz yet; use extProc")
		case model.TypeEnvoy:
			add(schema.CodeDefAdapterUnknown, im.Filter.Node, im.Filter.Path+": no adapter has this name; gwr knows: "+strings.Join(schema.Filters(), ", "))
		}
		return nil, out
	}
	if a.Name == contractLimit {
		if l, name := ix.limitAdapter(); l != nil && name != requestLimit {
			add(schema.CodeDefAdapterSchema, im.Filter.Node, im.Filter.Path+": the adapter "+a.Name+" needs the filter "+requestLimit+" in the definition "+l.ID.Name+", but version "+l.ID.Version+" has "+name)
			out[0].Units = append(slices.Clone(d.Units), l.Units...)
		}
	}
	if !d.Interface.Set() {
		return a, out
	}
	if directions := d.Interface.V.Directions; directions.Set() {
		seen, unknown := map[string]bool{}, false
		for _, item := range directions.V {
			seen[item.V] = true
			unknown = unknown || !item.Set()
			if item.Set() && len(a.Directions) == 1 && item.V != a.Directions[0] {
				add(schema.CodeDefAdapterSchema, item.Node, item.Path+": the adapter "+a.Name+" acts only on the "+a.Directions[0])
			}
		}
		if len(a.Directions) == 2 && !a.Single && !unknown && !(seen[model.Request] && seen[model.Response]) {
			add(schema.CodeDefAdapterSchema, directions.Key, directions.Path+": the adapter "+a.Name+" needs both request and response")
		}
	}
	cs, _, err := ix.ConfigSchema(d)
	if err != nil {
		panic(err) // the embedded vocabulary is broken; its tests rule that out
	}
	if cs == nil {
		return a, out
	}
	c := d.Interface.V.ConfigSchema
	if len(cs.MergeProblems(c.Node, c.Key, c.Path, nil, schema.CodeDefMerge)) > 0 {
		return a, out
	}
	for _, p := range a.Misfits(cs, d.WithoutLocal(), c.Node, c.Key, c.Path, d.Units) {
		out = append(out, p.Finding)
	}
	return a, out
}

// RateLimitName is the standard policy whose configSchema describes the
// limits of plans and contracts (spec 001, Plans and contracts).
const RateLimitName = "gwr-rate-limit"

// The adapter that limits every client by its plan or contract, and the one
// whose definition describes these limits (spec 003, What DEF_ADAPTER_SCHEMA
// compares).
const (
	contractLimit = "gwr.contract_rate_limit"
	requestLimit  = "envoy.filters.http.local_ratelimit"
)

// LimitsPlans reports whether a definition names the adapter that limits every
// client by its plan or contract, or may name it: an error keeps gwr from
// knowing how the policy runs.
func LimitsPlans(d *model.PolicyDefinition) bool {
	im := d.Implementation.V
	if !d.Implementation.Set() || !im.Type.Set() || im.Type.V == model.TypeEnvoy && !im.Filter.Set() {
		return true
	}
	return im.Type.V == model.TypeEnvoy && im.Filter.V == contractLimit
}

// limitAdapter returns the definition that describes the limits of plans and
// contracts and the name of its adapter, or nil if either is not known.
func (ix *Index) limitAdapter() (*model.PolicyDefinition, string) {
	d, st := ix.HighestDefinition(RateLimitName)
	if st != Found || !d.Implementation.Set() {
		return nil, ""
	}
	a := schema.AdapterOf(d.Implementation.V.Type.V, d.Implementation.V.Filter.V)
	if a == nil {
		return nil, ""
	}
	return d, a.Name
}
