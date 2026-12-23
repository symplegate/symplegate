package model

import (
	"slices"
	"strings"
)

// APIVersion is the apiVersion of every resource of spec 001.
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
}

// Lookup returns the description of a kind.
func Lookup(kind string) (KindInfo, bool) {
	info, ok := kinds[Kind(kind)]
	return info, ok
}

// Kinds returns the kinds of spec 001, sorted by name.
func Kinds() []Kind {
	out := make([]Kind, 0, len(kinds))
	for k := range kinds {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Identity is what makes a resource unique (spec 001, Inputs): kind and
// metadata.name, plus metadata.version for a PolicyDefinition and
// metadata.environment for a GroupOverride; client and api for a Contract.
type Identity struct {
	Kind        Kind
	Name        string
	Version     string
	Environment string
	Client      string
	API         string
}

// Group is the group a resource belongs to: the name of a Group or a
// GroupOverride, and the group of the API of a Contract. Platform resources
// belong to no group.
func (id Identity) Group() (string, bool) {
	switch id.Kind {
	case KindGroup, KindGroupOverride:
		return id.Name, id.Name != ""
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
		return "GroupOverride " + id.Name + " for " + id.Environment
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

// ReferenceGroup returns the group of a reference <group-path>:<name>,
// whether or not the name is valid.
func ReferenceGroup(s string) (string, bool) {
	g, _, found := strings.Cut(s, ":")
	if !found || strings.HasPrefix(g, "/") {
		return "", false
	}
	return ParseGroupPath(g)
}

// Within reports whether group is the group base or lies below it.
func Within(group, base string) bool {
	return group == base || strings.HasPrefix(group, base+"/")
}
