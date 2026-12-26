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

// RateLimitName is the standard policy whose configSchema describes the
// limits of plans and contracts (spec 001, Plans and contracts).
const RateLimitName = "gwr-rate-limit"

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
	plan := a.Plans.V[c.Plan.V]
	if plan == nil || plan.Unknown || !plan.RateLimit.Set() {
		return nil
	}
	out := &Limit{plan: plan.RateLimit.Node}
	var marks *schema.ConfigSchema // also used with a DEF_MERGE
	if d, st := r.ix.HighestDefinition(RateLimitName); st == index.Found {
		x := r.definition(d)
		if marks = x.schema; x.rules != nil {
			out.definition = x
		}
	}
	v := r.limitValue(marks, plan.RateLimit)
	if c.Overrides.Set() && c.Overrides.Node.Resolved().Kind == source.Mapping {
		out.overrides = c.Overrides.Node
		own := r.limitValue(marks, c.Overrides)
		merged := *v
		merged.Props = maps.Clone(v.Props)
		for name, p := range own.Props {
			if _, bad := p.Node.Plain(); len(bad) == 0 { // or SCHEMA reports it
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
	c := &checked{at: map[string]int{}}
	root := c.tree(l.Value, base, nil, 0)
	key := &source.Node{File: base, Column: columnKey}
	const literal = finding.Code("credential") // the plan or the contract has a finding about it
	vs, err := l.definition.schema.CheckConfig(root, key, base, nil, schema.ConfigCheck{Config: codeConfig, Credential: literal, Required: true})
	must(err)
	var out []string
	for _, v := range vs {
		if v.Code == literal {
			continue
		}
		if text := r.publicText(c, v, "rateLimit", []*source.Node{l.plan, l.overrides}); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}
