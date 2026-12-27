package resolve

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// Contract is a contract in the resolved model of its API (spec 002,
// Contracts per API): the contract as written, and what the environment
// makes of it.
type Contract struct {
	*model.Contract
	// ClientKnown is false if it is not known what the client is in the
	// environment. ClientID is its effective clientId, and Credential where
	// its credential is, relative to the pathPrefix of the environment.
	ClientKnown          bool
	ClientID, Credential string
	// CredentialVersion is the version to read, not set for the latest one.
	CredentialVersion model.Value[int64]
	// Limit is the effective rate limit, nil if the plan is not known.
	Limit *Limit
}

// contractsAt returns the contracts that grant access to an API at a date,
// in the order of their clients.
func (r *Resolver) contractsAt(a *model.API, at time.Time) []*Contract {
	if r.contracts == nil {
		r.contracts = map[*model.API][]*Contract{}
		for _, c := range r.ix.Contracts {
			if a := r.ContractAPI(c); a != nil {
				r.contracts[a] = append(r.contracts[a], r.contract(c, a))
			}
		}
		for _, cs := range r.contracts {
			// By the path of the group and then by the name of the client.
			slices.SortStableFunc(cs, func(a, b *Contract) int {
				return slices.Compare(strings.SplitN(a.Client.V, ":", 2), strings.SplitN(b.Client.V, ":", 2))
			})
		}
	}
	return slices.DeleteFunc(slices.Clone(r.contracts[a]), func(c *Contract) bool {
		end, ok := expiry(c.Expires)
		return ok && !at.Before(end)
	})
}

func (r *Resolver) contract(c *model.Contract, a *model.API) *Contract {
	out := &Contract{Contract: c, Limit: r.Limit(c, a)}
	path, name, _ := model.ParseReference(c.Client.V)
	g, st := r.ix.Group(path)
	if st != index.Found || g.Clients.V[name] == nil || g.Clients.V[name].Unknown || r.ix.OverrideLeftOut(path) {
		return out
	}
	client := g.Clients.V[name]
	out.ClientKnown, out.ClientID, out.Credential = true, client.EffectiveID(), path+"/"+name
	if own := client.Credential.V; own != nil {
		out.CredentialVersion = own.Version
		if own.Path.Set() {
			out.Credential = own.Path.V
		}
	}
	return out
}

// ContractAPI returns the API that a contract is for if it exists in the
// environment and the contract applies there, whether it has expired or not,
// or nil. A contract is left out if a SCHEMA finding reports its
// environments, expires or suspended (spec 002, Contracts with findings).
func (r *Resolver) ContractAPI(c *model.Contract) *model.API {
	if c.Environments.Unknown || c.Expires.Unknown || c.Suspended.Unknown {
		return nil
	}
	in := c.Environments.Node == nil
	for _, e := range c.Environments.V {
		if e.Unknown {
			return nil
		}
		in = in || e.V == r.ix.Env
	}
	if path, name, ok := model.ParseReference(c.API.V); in && ok {
		return r.api(path, name)
	}
	return nil
}

// Limit is the effective rate limit of a contract.
type Limit struct {
	*Value
	// plan and overrides are what it is computed from.
	plan, overrides *source.Node
	definition      *definition
}

// Limit computes the effective rate limit of a contract for an API (spec
// 002, Effective rate limit): the rateLimit of the plan, then each key of
// the overrides, then the defaults. It is nil if the plan is not known.
func (r *Resolver) Limit(c *model.Contract, a *model.API) *Limit {
	return r.limit(a.Plans.V[c.Plan.V], c.Overrides, c.OverridesOut)
}

// PlanLimit computes the rate limit of a contract without overrides.
func (r *Resolver) PlanLimit(p *model.Plan) *Limit { return r.limit(p, model.Value[any]{}, nil) }

// Plan is a plan in the resolved model of its API.
type Plan struct {
	Name string
	// Limit is that of a contract without overrides, nil if the plan is not
	// known.
	Limit *Limit
}

func (r *Resolver) plansOf(a *model.API) []*Plan {
	var out []*Plan
	for _, name := range slices.Sorted(maps.Keys(a.Plans.V)) {
		out = append(out, &Plan{name, r.PlanLimit(a.Plans.V[name])})
	}
	return out
}

// limit leaves out the keys of the overrides that leftOut names.
func (r *Resolver) limit(plan *model.Plan, overrides model.Value[any], leftOut map[string]bool) *Limit {
	if plan == nil || plan.Unknown || !plan.RateLimit.Set() {
		return nil
	}
	out := &Limit{plan: plan.RateLimit.Node}
	var marks *schema.ConfigSchema // also used with a DEF_MERGE
	if d, st := r.ix.HighestDefinition(index.RateLimitName); st == index.Found {
		x := r.definition(d)
		if marks = x.schema; x.rules != nil {
			out.definition = x
		}
	}
	v := r.limitValue(marks, plan.RateLimit)
	if overrides.Set() && overrides.Node.Resolved().Kind == source.Mapping {
		out.overrides = overrides.Node
		own := r.limitValue(marks, overrides)
		merged := *v
		merged.Props = maps.Clone(v.Props)
		for name, p := range own.Props {
			if _, ok := leftOut[name]; !ok {
				merged.Props[name] = p
			}
		}
		v = &merged
	}
	if out.definition != nil {
		// Only defaults are filled in, so there is no field for x-from.
		m := &merger{Resolver: r, api: &model.API{}}
		v = m.fill(out.definition, out.definition.rules, v, nil, nil)
	}
	out.Value = v
	return out
}

// limitValue reads a rateLimit or overrides as a value. marks is nil if
// there is no configSchema that says which values are credentials and files.
func (r *Resolver) limitValue(marks *schema.ConfigSchema, v model.Value[any]) *Value {
	c := &entryConfig{credentials: map[*source.Node]bool{}, files: map[*source.Node]string{}}
	if marks != nil {
		for _, loc := range marks.Credentials(v.V) {
			if _, n, ok := v.Node.At(loc); ok {
				c.credentials[n] = true
			}
		}
		paths, err := marks.Files(v.V, true)
		must(err)
		for _, loc := range paths {
			if _, n, ok := v.Node.At(loc); ok {
				c.files[n], _ = r.know.File(n)
			}
		}
	}
	return r.treeOf(Value{Origin: FromLimit, Written: Written{Key: v.Key, Node: v.Node, Path: v.Path}, name: "rateLimit"}, c)
}

// Violations checks the rate limit against the whole configSchema and says
// what violates it, with paths that start with rateLimit.
func (r *Resolver) Violations(l *Limit) []string {
	if l.definition == nil || l.definition.schema.NoOptions() {
		return nil
	}
	var out []string
	for _, m := range r.misfits(l, l.definition.schema, "") {
		if !slices.Contains(out, m.Text) {
			out = append(out, m.Text)
		}
	}
	return out
}

// Misfit is what a schema does not accept in a rate limit. Text says it, with
// a path that starts with rateLimit. At is where the plan or the overrides
// hold it: the value, or the key of a map and of a property that is not
// allowed. It is nil if a default brings the value in.
type Misfit struct {
	Text string
	At   *source.Node
}

// Misfits checks the rate limit against the schema of the adapter, as
// RESOLVE_CONFIG checks a config (spec 001, Limits and the adapter). It finds
// nothing if the definition does not fit an adapter with a schema.
func (r *Resolver) Misfits(l *Limit) []Misfit {
	if l.definition == nil || l.definition.adapter == nil || l.definition.adapter.Config == nil {
		return nil
	}
	return r.misfits(l, l.definition.adapter.Config, l.definition.adapter.Name)
}

// misfits checks the rate limit against a schema, with the name of the
// adapter if it is that of one.
func (r *Resolver) misfits(l *Limit, s *schema.ConfigSchema, adapter string) []Misfit {
	c := &checked{at: map[string]int{}, adapter: adapter}
	root := c.tree(l.Value, base, nil, 0)
	key := &source.Node{File: base, Column: columnKey}
	const literal = finding.Code("credential") // the plan or the contract has a finding about it
	vs, err := s.CheckConfig(root, key, base, nil, schema.ConfigCheck{Config: codeConfig, Credential: literal, Required: true})
	must(err)
	var out []Misfit
	for _, v := range vs {
		if v.Code == literal {
			continue
		}
		if adapter != "" {
			v.Message += " (adapter " + adapter + ")"
		}
		m := Misfit{Text: r.publicText(c, v, "rateLimit", []*source.Node{l.plan, l.overrides})}
		if x := c.values[c.at[locationKey(v.Where)]]; x.Origin == FromLimit {
			if m.At = x.at(); v.Key {
				m.At = x.Key
			}
		}
		out = append(out, m)
	}
	return out
}
