package model

import "slices"

// parts are the locations of the parts that a SCHEMA finding leaves out as
// a whole (spec 001, Follow-up findings): clients, APIs, plans, routes,
// policy entries, signers, named entries and the configSchema of a
// definition. "*" stands for any key or index.
var groupParts = [][]string{
	{"spec", "clients", "*"},
	{"spec", "apis", "*"},
	{"spec", "apis", "*", "plans", "*"},
	{"spec", "apis", "*", "policies", "*"},
	{"spec", "apis", "*", "routes", "*"},
	{"spec", "apis", "*", "routes", "*", "policies", "*"},
	{"spec", "policies", "*"},
	{"spec", "policyBindings", "*"},
	{"spec", "policyBindings", "*", "require", "*"},
	{"spec", "exemptions", "*"},
	{"spec", "exemptions", "*", "replacement"},
	{"spec", "rulesets", "*"},
	{"spec", "rulesets", "*", "rules", "*"},
}

var parts = map[Kind][][]string{
	KindGroup:            groupParts,
	KindGroupOverride:    groupParts,
	KindEnvironment:      {{"spec", "trust", "signers", "*"}, {"spec", "services", "*"}},
	KindPolicyDefinition: {{"spec", "interface", "configSchema"}},
	KindPolicy:           {{"spec"}},
	KindPolicyBinding:    {{"spec"}, {"spec", "require", "*"}},
	KindExemption:        {{"spec"}, {"spec", "replacement"}},
	KindRuleset:          {{"spec"}, {"spec", "rules", "*"}},
	KindGateway:          {{"spec", "bundles", "*"}},
}

// LeftOut returns the location of what a SCHEMA finding at location leaves
// out of a resource of the kind: the smallest part that contains it, or
// else the field itself.
func LeftOut(kind Kind, location []string) []string {
	best := -1
	for _, p := range parts[kind] {
		if len(p) > best && len(p) <= len(location) && matches(p, location[:len(p)]) {
			best = len(p)
		}
	}
	if best < 0 {
		return slices.Clone(location)
	}
	return slices.Clone(location[:best])
}

func matches(pattern, location []string) bool {
	for i, p := range pattern {
		if p != "*" && p != location[i] {
			return false
		}
	}
	return true
}

// Unknown returns a function that reports whether a location lies at or
// below one of the locations left out.
func Unknown(leftOut [][]string) func([]string) bool {
	return func(location []string) bool {
		for _, l := range leftOut {
			if len(location) >= len(l) && slices.Equal(location[:len(l)], l) {
				return true
			}
		}
		return false
	}
}
