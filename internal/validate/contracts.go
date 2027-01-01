package validate

import (
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
	"github.com/symplegate/symplegate/internal/source"
)

// The codes of the rules on plans and contracts (spec 001, Plans and
// contracts).
var (
	codeContractPlan            = finding.Define("CONTRACT_PLAN", finding.Error, "A contract names a plan that its API does not offer.")
	codeContractEnvironment     = finding.Define("CONTRACT_ENVIRONMENT", finding.Error, "A contract lists an environment that does not exist.")
	codeContractAPIEnvironment  = finding.Define("CONTRACT_API_ENVIRONMENT", finding.Error, "A contract lists an environment in which its API does not exist.")
	codeContractSuspendedReason = finding.Define("CONTRACT_SUSPENDED_REASON", finding.Error, "A suspended contract has no `reason`.")
	codeContractOverride        = finding.Define("CONTRACT_OVERRIDE", finding.Error, "A contract's `overrides` hold a setting that the `spg-rate-limit` definition does not declare, or the definition does not accept the rate limit that results for the client.")
	codeContractExpired         = finding.Define("CONTRACT_EXPIRED", finding.Warning, "A contract has expired and grants no access.")
	codeContractExpiring        = finding.Define("CONTRACT_EXPIRING", finding.Warning, "A contract expires on the reference date or in the 30 days after it.")
)

// contractPlan reports a contract whose plan does not exist in its API. It
// is skipped when the API cannot be found, because REF_NOT_FOUND or
// REF_FORM report that, and when the plan or the API is unknown.
func contractPlan(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, c := range ix.Contracts {
		if !c.Plan.Set() || !c.API.Set() {
			continue
		}
		api, st := ix.API(c.API.V)
		if st != index.Found || api.Plans.Unknown {
			continue
		}
		if _, ok := api.Plans.V[c.Plan.V]; ok {
			continue
		}
		out = append(out, at(codeContractPlan, c.Plan.Node, c.Units, "plan %q does not exist in api %s", c.Plan.V, api.Name))
	}
	return out
}

// contractEnvironments reports each item of a contract's environments that
// names no environment (CONTRACT_ENVIRONMENT), and each that names one in
// which the contract's API does not exist (CONTRACT_API_ENVIRONMENT), also
// a name listed twice. An Environment the load stage left out exists but is
// unknown, so it gets neither; an item with CONTRACT_ENVIRONMENT gets no
// CONTRACT_API_ENVIRONMENT, and that check is skipped when the API cannot
// be found or is unknown. It runs once: contracts and environments are the
// same in every variant, and an environment leaves out the contracts of an
// API that does not exist in it.
func contractEnvironments(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, c := range ix.Contracts {
		if !c.Environments.Set() {
			continue
		}
		api, apiSt := ix.API(c.API.V)
		for _, e := range c.Environments.V {
			if !e.Set() {
				continue
			}
			switch ix.EnvironmentNamed(e.V) {
			case index.NotFound:
				out = append(out, at(codeContractEnvironment, e.Node, c.Units, "%s: environment %q does not exist", e.Path, e.V))
			case index.Found:
				if c.API.Set() && apiSt == index.Found && !api.In(e.V) {
					out = append(out, at(codeContractAPIEnvironment, e.Node, c.Units, "%s: api %s does not exist in environment %q", e.Path, c.API.V, e.V))
				}
			}
		}
	}
	return out
}

// contractSuspendedReason reports suspended: true without a reason, at the
// value of suspended. A reason that is set counts, whatever its value; a
// SCHEMA finding reports one that is not a string.
func contractSuspendedReason(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, c := range ix.Contracts {
		if c.Suspended.Set() && c.Suspended.V && c.Reason.Node == nil {
			out = append(out, at(codeContractSuspendedReason, c.Suspended.Node, c.Units, "reason is required with suspended: true"))
		}
	}
	return out
}

// contractOverride checks a contract's overrides against the configSchema
// of the spg-rate-limit definition with the highest version: a key that is
// not declared under its properties is one finding at the key, and the
// value of a declared key is checked against the schema of that property,
// with required. Its credential properties are found by applying the whole
// configSchema to the overrides map, so an undeclared key gets only the
// finding that it is not declared. It depends on the definition only, not on the contract's
// references. It runs once and never moves, because a contract has no
// override file.
func contractOverride(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	cs, d := rateLimitSchema(ix)
	if cs == nil {
		return nil
	}
	var out []finding.Finding
	for _, c := range ix.Contracts {
		out = append(out, overrideFindings(cs, d, c)...)
	}
	return out
}

// overrideFindings checks the overrides of a contract, each key on its own.
func overrideFindings(cs *schema.ConfigSchema, d *model.PolicyDefinition, c *model.Contract) []finding.Finding {
	n := c.Overrides.Node
	if !c.Overrides.Set() || n.Kind != source.Mapping {
		return nil
	}
	var out []finding.Finding
	marks := cs.Credentials(c.Overrides.V)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		path := c.Overrides.Path + "." + k.Value
		whole, leftOut := c.OverridesOut[k.Value]
		if whole {
			continue
		}
		if !cs.Declared(k.Value) {
			out = append(out, at(codeContractOverride, k, c.Units, "%s: not declared under properties of the configSchema of %s %s", path, rateLimitName, d.ID.Version))
			continue
		}
		if leftOut {
			continue
		}
		vs, err := cs.CheckProperty(k.Value, v, k, path, c.Units, schema.ConfigCheck{Config: codeContractOverride, Credential: codePolicyCredential, Required: true}, marks)
		if err != nil {
			panic(err) // the configSchema compiled as a whole, so its properties compile too
		}
		for _, x := range vs {
			out = append(out, x.Finding)
		}
	}
	return out
}

// effectiveLimits checks the rate limits in one environment, with the
// defaults filled in: every plan against the schema of the adapter (spec 001,
// Limits and the adapter), and the effective rate limit of every contract
// first against the whole configSchema, for what neither the plan nor a key
// of the overrides shows on its own (spec 002, Effective rate limit), and
// then against the schema of the adapter as well. Without overrides only a
// default can cause a finding about a contract.
func effectiveLimits(ix *index.Index, r *resolve.Resolver, masked func(finding.Finding) finding.Finding) []seen {
	cs, d := rateLimitSchema(ix)
	if cs == nil {
		return nil
	}
	of := func(code finding.Code) func(finding.Finding) bool {
		return func(f finding.Finding) bool { return f.Code == code }
	}
	var out []seen
	add := func(f finding.Finding) {
		out = append(out, seen{Finding: withOverrideUnits(masked(f), ix), envs: []string{ix.Env}})
	}
	wrong := map[*model.Plan]bool{} // the plans with a finding
	for _, g := range sortedGroups(ix) {
		if ix.OverrideLeftOut(g.Path) {
			continue // the rateLimit of a plan in this environment is not known
		}
		for _, a := range apis(ix, g) {
			for _, p := range sortedValues(a.Plans) {
				l := r.PlanLimit(p)
				if l == nil {
					continue
				}
				if slices.ContainsFunc(planViolations(cs, p, nil), func(v schema.Violation) bool { return v.Code == codePlanRateLimit }) {
					wrong[p] = true
					continue
				}
				for _, m := range r.Misfits(l) {
					wrong[p] = true
					if m.At != nil {
						add(at(codePlanRateLimit, m.At, g.Units, "%s%s", p.RateLimit.Path, strings.TrimPrefix(m.Text, "rateLimit")))
					} else {
						add(at(codePlanRateLimit, p.RateLimit.Key, g.Units, "%s: with the defaults of the configSchema, %s", p.RateLimit.Path, m.Text))
					}
				}
			}
		}
	}
	for _, c := range ix.Contracts {
		a := r.ContractAPI(c)
		if a == nil || slices.ContainsFunc(overrideFindings(cs, d, c), of(codeContractOverride)) {
			continue
		}
		if path, _, _ := model.ParseReference(c.API.V); ix.OverrideLeftOut(path) {
			continue // the rateLimit of the plan in this environment is not known
		}
		l := r.Limit(c, a)
		if l == nil || wrong[a.Plans.V[c.Plan.V]] {
			continue
		}
		whole := func(text string) finding.Finding {
			if k := c.Overrides.Key; k != nil {
				return at(codeContractOverride, k, c.Units, "%s: with plan %s, %s", c.Overrides.Path, c.Plan.V, text)
			}
			return at(codeContractOverride, c.Plan.Node, c.Units, "%s: with the defaults of the configSchema, %s", c.Plan.Path, text)
		}
		violations := r.Violations(l)
		for _, text := range violations {
			add(whole(text))
		}
		if len(violations) > 0 {
			continue
		}
		for _, m := range r.Misfits(l) {
			if m.At != nil { // in the overrides, since the plan fits
				add(at(codeContractOverride, m.At, c.Units, "%s%s", c.Overrides.Path, strings.TrimPrefix(m.Text, "rateLimit")))
			} else {
				add(whole(m.Text))
			}
		}
	}
	return out
}

// contractExpiry warns about a contract whose expires lies before the
// validation date (CONTRACT_EXPIRED) or is the validation date or one of
// the 30 days after it (CONTRACT_EXPIRING). An expired contract is still
// checked by every other rule (spec 001, Expiry and validation date).
func contractExpiry(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, c := range ix.Contracts {
		date, ok := expiryDate(c.Expires)
		if !ok {
			continue // not set, or SCHEMA reports it
		}
		switch expiryOf(date, ctx.Now) {
		case expired:
			out = append(out, at(codeContractExpired, c.Expires.Node, c.Units, "%s: the contract expired at the end of %s and grants no access", c.Expires.Path, c.Expires.V))
		case expiresSoon:
			out = append(out, at(codeContractExpiring, c.Expires.Node, c.Units, "%s: the contract expires at the end of %s, %s", c.Expires.Path, c.Expires.V, until(ctx.Now, date)))
		}
	}
	return out
}
