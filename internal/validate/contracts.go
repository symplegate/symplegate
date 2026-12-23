package validate

import (
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
)

// The codes of the rules on plans and contracts (spec 001, Plans and
// contracts).
var codeContractPlan = finding.Define("CONTRACT_PLAN")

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
