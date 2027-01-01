package validate

import (
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
)

var codeDefNeeds = finding.Define("DEF_NEEDS", finding.Error, "An item of `needs` does not fit its policy definition, such as `requestBody` without `reads-body`, or an `extProc` definition lacks the headers of a direction it runs in.")

// needsOf are the values of needs by the type of the implementation (spec
// 003, Custom policies).
var needsOf = map[string][]string{
	model.TypeWasm:    {"contracts", "credentialHashes"},
	model.TypeExtProc: {"requestHeaders", "requestBody", "responseHeaders", "responseBody", "contracts"},
}

// definitionNeeds reports every entry of needs that a definition cannot have,
// and the headers that a service lacks: without them Envoy does not call it
// (DEF_NEEDS).
func definitionNeeds(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		i := d.Implementation.V
		if !d.Implementation.Set() || !i.Type.Set() || needsOf[i.Type.V] == nil || i.Needs.Unknown {
			continue
		}
		var directions []string
		directed := false
		if d.Interface.Set() {
			directions, directed = resolve.Strings(d.Interface.V.Directions)
		}
		var needs []string
		complete := true // no entry is unknown or has a finding
		for _, n := range i.Needs.V {
			needs = append(needs, n.V)
			complete = complete && n.Set()
		}
		whole := complete
		for _, n := range i.Needs.V {
			if !n.Set() {
				continue
			}
			direction, body := strings.CutSuffix(n.V, "Body")
			direction, headers := strings.CutSuffix(direction, "Headers")
			problem := ""
			switch {
			case !slices.Contains(needsOf[i.Type.V], n.V):
				problem = "a definition of type " + i.Type.V + " can need only " + strings.Join(needsOf[i.Type.V], ", ")
			case n.V == "credentialHashes" && whole && !slices.Contains(needs, "contracts"):
				problem = "credentialHashes needs contracts too"
			case (body || headers) && directed && !slices.Contains(directions, direction):
				problem = "the definition does not run on the " + direction
			case body && !mayReadBody(d, direction):
				problem = "needs the capability reads-body for the " + direction + ", without when"
			}
			if problem != "" {
				complete = false
				out = append(out, at(codeDefNeeds, n.Node, d.Units, "%s: %s", n.Path, problem))
			}
		}
		if i.Type.V != model.TypeExtProc || !directed || !complete {
			continue
		}
		key, path := i.Needs.Key, i.Needs.Path
		if i.Needs.Node == nil {
			key, path = d.Implementation.Key, d.Implementation.Path
		}
		for _, direction := range directions {
			if !slices.Contains(needs, direction+"Headers") {
				out = append(out, at(codeDefNeeds, key, d.Units, "%s: needs %sHeaders, because the policy runs on the %s", path, direction, direction))
			}
		}
	}
	return out
}

// mayReadBody reports whether a definition states that it reads the bodies
// of a direction, whatever its configuration says. It is also true if a part
// of its capabilities is not known.
func mayReadBody(d *model.PolicyDefinition, direction string) bool {
	if !d.Interface.Set() || !d.Interface.V.Capabilities.Set() {
		return true
	}
	return slices.ContainsFunc(d.Interface.V.Capabilities.V, func(c *model.Capability) bool {
		if c.Unknown || !c.CapabilityName.Set() {
			return true
		}
		if c.CapabilityName.V != "reads-body" || c.When.Node != nil {
			return false
		}
		directions, known := resolve.Strings(c.Directions)
		return c.Directions.Node == nil || !known || slices.Contains(directions, direction)
	})
}
