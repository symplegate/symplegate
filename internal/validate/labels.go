package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/selector"
)

// The codes of the rules on labels (spec 002, Labels and selectors); those
// on selectors are defined in internal/resolve.
var (
	codeLabelValue   = finding.Define("LABEL_VALUE", finding.Error, "An API label has a value that its label definition does not allow.")
	codeLabelMissing = finding.Define("LABEL_MISSING", finding.Error, "An API lacks a label that a label definition requires.")
)

// labels checks the labels of every API of the variant: a key with the
// prefix of the built-in labels (LABEL_RESERVED), a value that the
// LabelDefinition of the label does not allow (LABEL_VALUE), and a required
// label that is not set (LABEL_MISSING).
func labels(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var required []string
	for _, name := range slices.Sorted(maps.Keys(ix.LabelDefinitions)) {
		if d := resolve.LabelDefinition(ix, name); d != nil && d.Required.Set() && d.Required.V {
			required = append(required, name)
		}
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if a.Labels.Unknown {
				continue
			}
			for _, key := range slices.Sorted(maps.Keys(a.Labels.V)) {
				v := a.Labels.V[key]
				if strings.HasPrefix(key, selector.Prefix) {
					out = append(out, at(resolve.CodeLabelReserved, v.Key, g.Units, "%s: key %q has the prefix %s, which is reserved for built-in labels", a.Labels.Path, key, selector.Prefix))
					continue
				}
				if allowed, restricted := resolve.AllowedValues(ix, key); restricted && !slices.Contains(allowed, v.V) {
					out = append(out, at(codeLabelValue, v.Node, g.Units, "%s: must be a value of the LabelDefinition: %s", v.Path, resolve.ValueList(allowed)))
				}
			}
			for _, name := range required {
				if _, set := a.Labels.V[name]; set {
					continue
				}
				n, path := a.Labels.Key, a.Labels.Path
				if n == nil {
					n, path = a.Key, a.Path
				}
				out = append(out, at(codeLabelMissing, n, g.Units, "%s: label %q is required", path, name))
			}
		}
	}
	return out
}

// platformSelectors checks the selectors of the platform's bindings, rulesets
// and gateways.
func platformSelectors(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.PolicyBindings)) {
		b := ix.PolicyBindings[name]
		out = append(out, selectorProblems(ix, b.Spec.Selector, b.Units)...)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Rulesets)) {
		rs := ix.Rulesets[name]
		out = append(out, selectorProblems(ix, rs.Spec.Selector, rs.Units)...)
	}
	for _, g := range sortedGateways(ix) {
		out = append(out, selectorProblems(ix, g.APIs.V.Selector, g.Units)...)
	}
	return out
}

// groupSelectors checks the selectors of the bindings and rulesets of every
// group.
func groupSelectors(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, b := range sortedValues(g.PolicyBindings) {
			out = append(out, selectorProblems(ix, b.Selector, g.Units)...)
		}
		for _, rs := range sortedValues(g.Rulesets) {
			out = append(out, selectorProblems(ix, rs.Selector, g.Units)...)
		}
	}
	return out
}

func selectorProblems(ix *index.Index, v model.Value[map[string]model.Value[string]], units []finding.Unit) []finding.Finding {
	if !v.Set() {
		return nil
	}
	var out []finding.Finding
	_, problems := resolve.ReadSelector(ix, v)
	for _, p := range problems {
		out = append(out, at(p.Code, p.Node, units, "%s", p.Text))
	}
	return out
}
