package validate

import (
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/catalog"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/version"
)

// The prefix gwr- belongs to the policies that Gatewright ships (spec 002,
// Reserved names). A finding leaves the resource or entry in.
var codePolicyNameReserved = finding.Define("POLICY_NAME_RESERVED", finding.Error, "The name of a policy definition or a named policy, or the `id` of a policy entry, starts with `gwr-`, which only standard policies may use.")

const reservedPrefix = "has the prefix " + catalog.Prefix + ", which is reserved for standard policies"

// reservedPlatformNames reports every version of a definition with the
// prefix that is no standard policy, and every platform Policy with the
// prefix, at its name.
func reservedPlatformNames(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		if name := d.ID.Name; catalog.Reserved(name) && !catalog.Standard(name) {
			out = append(out, at(codePolicyNameReserved, d.Name.Node, d.Units, "%s: %q %s, and %s knows none of this name", d.Name.Path, name, reservedPrefix, version.Phrase()))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Policies)) {
		if p := ix.Policies[name]; catalog.Reserved(name) {
			out = append(out, at(codePolicyNameReserved, p.Name.Node, p.Units, "%s: %q %s", p.Name.Path, name, reservedPrefix))
		}
	}
	return out
}

// reservedPolicyNames reports every named policy of a group with the
// prefix, at its key.
func reservedPolicyNames(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, p := range sortedValues(g.Policies) {
			if !p.Unknown && catalog.Reserved(p.Name) {
				out = append(out, at(codePolicyNameReserved, p.Key, g.Units, "%s: key %q %s", g.Policies.Path, p.Name, reservedPrefix))
			}
		}
	}
	return out
}

// reservedID reports an id with the prefix, at it. The id names an
// instance, like the name of a definition or of a named policy does.
func reservedID(l index.EntryList, e *model.Entry) []finding.Finding {
	if !e.ID.Set() || !catalog.Reserved(e.ID.V) {
		return nil
	}
	return []finding.Finding{at(codePolicyNameReserved, e.ID.Node, l.Units, "%s: %q %s", e.ID.Path, e.ID.V, reservedPrefix)}
}
