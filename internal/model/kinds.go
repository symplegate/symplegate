package model

import (
	"slices"
	"strings"
)

// APIVersion is the apiVersion of every resource.
const APIVersion = "gatewright.org/v1alpha1"

// Kind is the kind of a resource.
type Kind string

const (
	KindGroup            Kind = "Group"
	KindGroupOverride    Kind = "GroupOverride"
	KindContract         Kind = "Contract"
	KindEnvironment      Kind = "Environment"
	KindPolicyDefinition Kind = "PolicyDefinition"
	KindPolicy           Kind = "Policy"
	KindPolicyBinding    Kind = "PolicyBinding"
	KindExemption        Kind = "Exemption"
	KindLabelDefinition  Kind = "LabelDefinition"
	KindRuleset          Kind = "Ruleset"
	KindGateway          Kind = "Gateway"
	KindGatewayOverride  Kind = "GatewayOverride"
)

// KindInfo describes one kind.
type KindInfo struct {
	// Platform kinds are read only from a platform input (SOURCE_KIND).
	Platform bool
	// Schema is the file of the kind's JSON Schema in schemas/v1alpha1.
	Schema string
	// NameKeyedMaps are the paths below spec of the maps whose keys are
	// names (LOAD_NAME); "*" stands for any key.
	NameKeyedMaps [][]string
}

// groupMaps are the name-keyed maps of a Group. A GroupOverride has none of
// its own: a key the Group lacks is OVERRIDE_STRUCTURE, one it has is
// reported in the Group, and policyBindings, exemptions and rulesets are
// SCHEMA in an override.
var groupMaps = [][]string{
	{"clients"},
	{"apis"},
	{"apis", "*", "plans"},
	{"policies"},
	{"policyBindings"},
	{"exemptions"},
	{"rulesets"},
	{"rulesets", "*", "rules"},
}

var kinds = map[Kind]KindInfo{
	KindGroup:            {Schema: "group.json", NameKeyedMaps: groupMaps},
	KindGroupOverride:    {Schema: "groupoverride.json"},
	KindContract:         {Schema: "contract.json"},
	KindEnvironment:      {Platform: true, Schema: "environment.json"},
	KindPolicyDefinition: {Platform: true, Schema: "policydefinition.json"},
	KindPolicy:           {Platform: true, Schema: "policy.json"},
	KindPolicyBinding:    {Platform: true, Schema: "policybinding.json"},
	KindExemption:        {Platform: true, Schema: "exemption.json"},
	KindLabelDefinition:  {Platform: true, Schema: "labeldefinition.json"},
	KindRuleset:          {Platform: true, Schema: "ruleset.json", NameKeyedMaps: [][]string{{"rules"}}},
	KindGateway:          {Platform: true, Schema: "gateway.json", NameKeyedMaps: [][]string{{"bundles"}}},
	KindGatewayOverride:  {Platform: true, Schema: "gatewayoverride.json"},
}

// Lookup returns the description of a kind.
func Lookup(kind string) (KindInfo, bool) {
	info, ok := kinds[Kind(kind)]
	return info, ok
}

// Kinds returns the kinds of resources, sorted by name.
func Kinds() []Kind {
	out := make([]Kind, 0, len(kinds))
	for k := range kinds {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Identity is what makes a resource unique (spec 001, Inputs): kind and
// metadata.name, plus metadata.version for a PolicyDefinition;
// metadata.group and metadata.environment for a GroupOverride, which has no
// name of its own; client and api for a Contract; metadata.gateway,
// metadata.environment and metadata.bundle for a GatewayOverride, where a
// missing environment or bundle counts as a value of its own (spec 011).
type Identity struct {
	Kind        Kind
	Name        string
	Version     string
	GroupPath   string
	Environment string
	Client      string
	API         string
	Gateway     string
	Bundle      string
	// HasEnvironment and HasBundle tell, for a GatewayOverride, a missing
	// environment or bundle from one named "".
	HasEnvironment, HasBundle bool
}

// Group is the group a resource belongs to: the name of a Group, the group
// of a GroupOverride, also "", and the group of the API of a Contract.
// Platform resources belong to no group.
func (id Identity) Group() (string, bool) {
	switch id.Kind {
	case KindGroup:
		return id.Name, true
	case KindGroupOverride:
		return id.GroupPath, true
	case KindContract:
		group, _, ok := ParseReference(id.API)
		return group, ok
	}
	return "", false
}

// String names the resource in messages.
func (id Identity) String() string {
	switch id.Kind {
	case KindContract:
		return "Contract " + id.Client + " for " + id.API
	case KindGroupOverride:
		return "GroupOverride " + id.GroupPath + " for " + id.Environment
	case KindGatewayOverride:
		s := "GatewayOverride " + id.Gateway + " for"
		if id.HasEnvironment {
			s += " " + id.Environment
		}
		if id.HasBundle {
			s += " bundle " + id.Bundle
		}
		return s
	case KindPolicyDefinition:
		return "PolicyDefinition " + id.Name + " " + id.Version
	}
	return string(id.Kind) + " " + id.Name
}

// ParseReference splits a reference across groups, <group-path>:<name>.
func ParseReference(s string) (group, name string, ok bool) {
	g, n, found := strings.Cut(s, ":")
	if !found || strings.HasPrefix(g, "/") || !ValidName(n) {
		return "", "", false
	}
	g, ok = ParseGroupPath(g)
	if !ok {
		return "", "", false
	}
	return g, n, true
}

// Within reports whether group is the group base or lies below it.
func Within(group, base string) bool {
	return group == base || strings.HasPrefix(group, base+"/")
}
