package validate

import (
	"fmt"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on plans and contracts (spec 001, Plans and
// contracts).
var (
	codeContractPlan            = finding.Define("CONTRACT_PLAN")
	codeContractEnvironment     = finding.Define("CONTRACT_ENVIRONMENT")
	codeContractAPIEnvironment  = finding.Define("CONTRACT_API_ENVIRONMENT")
	codeContractSuspendedReason = finding.Define("CONTRACT_SUSPENDED_REASON")
	codeContractOverride        = finding.Define("CONTRACT_OVERRIDE")
	codeContractExpired         = finding.Define("CONTRACT_EXPIRED")
	codeContractExpiring        = finding.Define("CONTRACT_EXPIRING")
)

// expiringDays is how many days after the validation date an expiry is
// reported as close.
const expiringDays = 30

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
// of the gwr-rate-limit definition with the highest version: a key that is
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
		n := c.Overrides.Node
		if !c.Overrides.Set() || n.Kind != source.Mapping {
			continue
		}
		marks := cs.Credentials(c.Overrides.V)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			path := c.Overrides.Path + "." + k.Value
			if _, bad := v.Plain(); len(bad) > 0 && len(bad[0].Location) == 0 {
				continue // SCHEMA reports the value, and the field is left out
			}
			if !cs.Declared(k.Value) {
				out = append(out, at(codeContractOverride, k, c.Units, "%s: not declared under properties of the configSchema of %s %s", path, rateLimitName, d.ID.Version))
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
		if !c.Expires.Set() {
			continue
		}
		expires, err := time.Parse(time.DateOnly, c.Expires.V)
		if err != nil {
			continue // SCHEMA reports it
		}
		switch {
		case expires.Before(ctx.Now):
			out = append(out, warning(codeContractExpired, c.Expires.Node, c.Units, "%s: the contract expired at the end of %s and grants no access", c.Expires.Path, c.Expires.V))
		case !expires.After(ctx.Now.AddDate(0, 0, expiringDays)):
			out = append(out, warning(codeContractExpiring, c.Expires.Node, c.Units, "%s: the contract expires at the end of %s, %s", c.Expires.Path, c.Expires.V, until(ctx.Now, expires)))
		}
	}
	return out
}

// until says how far a date lies after the validation date, both at
// midnight UTC.
func until(now, date time.Time) string {
	switch days := int(date.Sub(now).Hours() / 24); days {
	case 0:
		return "the validation date"
	case 1:
		return "in 1 day"
	default:
		return fmt.Sprintf("in %d days", days)
	}
}
