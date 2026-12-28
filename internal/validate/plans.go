package validate

import (
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
)

var (
	codePlanRateLimit    = finding.Define("PLAN_RATE_LIMIT", finding.Error, "The rate limit of a plan has a value that the policy `gwr-rate-limit` does not accept.")
	codePlanNoDefinition = finding.Define("PLAN_NO_DEFINITION", finding.Error, "An API offers plans, but no policy definition `gwr-rate-limit` exists to check their rate limits.")
)

// rateLimitName is the standard policy that plans and contract overrides
// are checked against.
const rateLimitName = index.RateLimitName

// rateLimitSchema returns the configSchema of the gwr-rate-limit definition
// with the highest version and the definition, or nil if the checks against
// it are skipped: no definition, an unknown choice, or a configSchema that
// is unknown or has DEF_SCHEMA_INVALID.
func rateLimitSchema(ix *index.Index) (*schema.ConfigSchema, *model.PolicyDefinition) {
	d, st := ix.HighestDefinition(rateLimitName)
	if st != index.Found {
		return nil, nil
	}
	cs, _, err := ix.ConfigSchema(d)
	if err != nil {
		panic(err) // the embedded vocabulary is broken; its tests rule that out
	}
	return cs, d
}

// planRateLimit checks the rateLimit of every plan against the configSchema
// of the gwr-rate-limit definition with the highest version, including
// required. In an environment, the values that take part are those of a
// POLICY_CONFIG finding without the ref: the value at fault with the maps
// and lists around it up to rateLimit, and the values below it. A missing
// property placed at the field that makes it required has that field as
// the value at fault.
func planRateLimit(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	cs, _ := rateLimitSchema(ix)
	if cs == nil {
		return nil
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			for _, p := range sortedValues(a.Plans) {
				if p.Unknown || !p.RateLimit.Set() {
					continue
				}
				for _, v := range planViolations(cs, p, g.Units) {
					f := v.Finding
					loc := v.Location
					if v.At != nil { // the field that makes it required takes part
						loc = v.At
					}
					f.Parts = configParts(p.RateLimit.Node, loc)
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// planViolations checks the rateLimit of a plan against the configSchema.
func planViolations(cs *schema.ConfigSchema, p *model.Plan, units []finding.Unit) []schema.Violation {
	rl := p.RateLimit
	vs, err := cs.CheckConfig(rl.Node, rl.Key, rl.Path, units, schema.ConfigCheck{Config: codePlanRateLimit, Credential: codePolicyCredential, Required: true})
	if err != nil {
		panic(err)
	}
	return vs
}

// planNoDefinition reports, once per API at the key plans, an API with
// plans when no gwr-rate-limit definition exists, active or left out by the
// load stage. A plan with a SCHEMA finding still counts as a plan.
func planNoDefinition(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	if _, st := ix.HighestDefinition(rateLimitName); st != index.NotFound {
		return nil
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if a.Plans.Set() && len(a.Plans.V) > 0 {
				out = append(out, at(codePlanNoDefinition, a.Plans.Key, g.Units, "%s: plans need a %s definition, and none exists", a.Plans.Path, rateLimitName))
			}
		}
	}
	return out
}
