// Package index builds what the rules of gwr validate look at: it loads the
// inputs of a configuration, checks the resources against their schemas,
// merges the overrides and indexes the result, once for the base and once
// per environment. It reports the findings of these stages, including
// GROUP_MISSING, GROUP_SEGMENT and GROUP_DEPTH, which need only the loaded
// groups, but runs none of the rules over the indexes, so that validate,
// explain, render and the second load for --base can all call it.
package index

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/merge"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// Index holds the resources of one variant: the base group.yaml files, or
// their merge with the overrides of one environment. Platform resources and
// contracts are not merged, so every variant shares them, except that a
// Gateway has overrides of its own; the contracts of an API that does not
// exist in the environment are left out of its variant.
type Index struct {
	// Base is true for the base variant. An environment may be named ""
	// (LOAD_NAME leaves it in), so Env alone does not tell.
	Base bool
	// Env is the environment of the variant, empty for the base.
	Env string
	// Environment is the Environment of the variant, nil for the base.
	Environment *model.Environment
	// Groups by path.
	Groups map[string]*model.Group
	// Contracts in the order of their files.
	Contracts []*model.Contract
	// Environments by name.
	Environments map[string]*model.Environment
	// Definitions by name, sorted by version.
	Definitions      map[string][]*model.PolicyDefinition
	Policies         map[string]*model.Policy
	PolicyBindings   map[string]*model.PolicyBinding
	Exemptions       map[string]*model.Exemption
	LabelDefinitions map[string]*model.LabelDefinition
	Rulesets         map[string]*model.Ruleset
	// Gateways by name, as they are, and GatewayOverrides in the order of
	// their files; every variant shares them.
	Gateways         map[string]*model.Gateway
	GatewayOverrides []*load.Resource
	// GatewayVariants are the gateways of the variant, sorted by name and
	// bundle: as they are in the base, and in an environment merged with
	// their overrides, once per bundle.
	GatewayVariants []*GatewayVariant
	// Gateway is the one of them that a rule judges, nil for a rule that
	// does not judge a single gateway (ForGateway).
	Gateway *GatewayVariant
	// targets are the identities of the documents the load stage left out
	// that still count as reference targets.
	targets map[model.Identity]bool
	// leftDefinitions are the versions of the PolicyDefinitions among the
	// targets, by name.
	leftDefinitions map[string][]string
	// overridden holds the position of every node of the GroupOverrides
	// merged into the variant, and of the GatewayOverrides that name no
	// bundle, with the unit of its override, nil for the base (FromOverride,
	// OverrideUnit).
	overridden map[finding.Position]finding.Unit
	// overrides are the groups that have an override in the environment
	// that the load stage does not leave out, nil for the base.
	overrides map[string]bool
	// ungrouped are the groups of the overrides, for any environment or
	// without a readable one, used or left out, that have no Group among the
	// inputs.
	ungrouped map[string]bool
	// brokenInterfaces are the definitions with a SCHEMA finding in their
	// interface outside the configSchema.
	brokenInterfaces map[*model.PolicyDefinition]bool
	// unmerged is true for the result of Unmerged.
	unmerged bool
	// configSchemas caches the compiled configSchema of each definition;
	// every variant shares it, as it shares the definitions.
	configSchemas map[*model.PolicyDefinition]*compiledConfig
	// adapters caches for each definition what Adapter returns, in the same
	// way.
	adapters map[*model.PolicyDefinition]*fit
}

// Built is the result of Build.
type Built struct {
	// Base is the index of the base variant.
	Base *Index
	// Environments are the indexes of the environments, sorted by name.
	Environments []*Index
	// Loaded is what the load stage read.
	Loaded *load.Result
	// Violations are the SCHEMA findings with their locations, per resource.
	Violations map[*load.Resource][]schema.Violation
}

// Variants returns the base and then the environments.
func (b *Built) Variants() []*Index {
	return append([]*Index{b.Base}, b.Environments...)
}

// RuleContext is what a rule needs besides the index.
type RuleContext struct {
	// Now is the validation date, at midnight UTC.
	Now time.Time
	// Environment is the environment of the variant, empty for the base.
	Environment string
	// Platform is true with --context platform: a reference into a group
	// that is not loaded is SCOPE_UNCHECKED, not REF_NOT_FOUND.
	Platform bool
}

// Build reads the inputs, checks every resource against the schema of its
// kind, decodes the resources, merges the overrides and builds one index
// per variant. An error means the inputs cannot be read at all, which is
// exit code 2; problems in the configuration are findings.
func Build(inputs []load.Input) (*Built, []finding.Finding, error) {
	loaded, err := load.Load(inputs)
	if err != nil {
		return nil, nil, err
	}
	return BuildLoaded(loaded, nil)
}

// BuildLoaded builds the indexes of what the load stage read: the base, and
// the environments that envs holds, every one if envs is nil (spec 001,
// --env). A document that a piped one replaces is neither checked nor
// indexed.
func BuildLoaded(loaded *load.Result, envs map[string]bool) (*Built, []finding.Finding, error) {
	b := &Built{Loaded: loaded, Violations: map[*load.Resource][]schema.Violation{}}
	findings := slices.Clone(loaded.Findings)
	for _, r := range loaded.Resources {
		if r.Replaced {
			continue
		}
		vs, err := schema.Check(r)
		if err != nil {
			return nil, nil, err
		}
		if len(vs) > 0 {
			b.Violations[r] = vs
		}
		for _, v := range vs {
			findings = append(findings, v.Finding)
		}
	}
	bl := builder{built: b, envs: envs}
	findings = append(findings, bl.build()...)
	return b, findings, nil
}

type builder struct {
	built *Built
	// envs are the environments to build, nil for all.
	envs map[string]bool
	base *Index
	// groups are the active Group resources by path.
	groups map[string]*load.Resource
	// overrides are the active GroupOverride resources by environment.
	overrides map[string][]*load.Resource
	// gateways are the active Gateway resources by name.
	gateways map[string]*load.Resource
	findings []finding.Finding
}

func (bl *builder) build() []finding.Finding {
	base := &Index{
		Base:             true,
		Groups:           map[string]*model.Group{},
		Environments:     map[string]*model.Environment{},
		Definitions:      map[string][]*model.PolicyDefinition{},
		Policies:         map[string]*model.Policy{},
		PolicyBindings:   map[string]*model.PolicyBinding{},
		Exemptions:       map[string]*model.Exemption{},
		LabelDefinitions: map[string]*model.LabelDefinition{},
		Rulesets:         map[string]*model.Ruleset{},
		Gateways:         map[string]*model.Gateway{},
		targets:          map[model.Identity]bool{},
		leftDefinitions:  map[string][]string{},
		brokenInterfaces: map[*model.PolicyDefinition]bool{},
		configSchemas:    map[*model.PolicyDefinition]*compiledConfig{},
		adapters:         map[*model.PolicyDefinition]*fit{},
	}
	bl.base = base
	bl.groups = map[string]*load.Resource{}
	bl.overrides = map[string][]*load.Resource{}
	bl.gateways = map[string]*load.Resource{}
	known := map[string]bool{} // the names of every Environment, also of those left out
	for _, r := range bl.built.Loaded.Resources {
		// A resource whose identity cannot be read states no identity: it is
		// neither indexed nor merged, and references to it find nothing
		// (spec 001, Follow-up findings).
		if !r.Known || !r.HasID || r.Replaced {
			continue
		}
		if r.Kind == model.KindEnvironment {
			known[r.ID.Name] = true
		}
		if r.Left {
			base.targets[r.ID] = true
			if r.Kind == model.KindPolicyDefinition {
				base.leftDefinitions[r.ID.Name] = append(base.leftDefinitions[r.ID.Name], r.ID.Version)
			}
			continue
		}
		bl.add(r)
	}
	for _, defs := range base.Definitions {
		slices.SortStableFunc(defs, func(a, b *model.PolicyDefinition) int { return model.CompareVersions(a.Version.V, b.Version.V) })
	}
	base.ungrouped = map[string]bool{}
	for _, r := range bl.built.Loaded.Resources { // also an override that is left out or states no environment
		if r.Known && r.Kind == model.KindGroupOverride && r.HasGroup {
			if _, st := base.Group(r.Group); st == NotFound {
				base.ungrouped[r.Group] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(base.Gateways)) {
		base.GatewayVariants = append(base.GatewayVariants, &GatewayVariant{Gateway: base.Gateways[name]})
	}
	bl.built.Base = base
	for _, env := range slices.Sorted(maps.Keys(base.Environments)) {
		if bl.envs == nil || bl.envs[env] {
			bl.built.Environments = append(bl.built.Environments, bl.variant(env))
		}
	}
	unknown := func(o *load.Resource) {
		if !known[o.ID.Environment] {
			n := o.Doc.Root.Get("metadata").Get("environment")
			bl.findings = append(bl.findings, at(merge.CodeEnvironment, n, []finding.Unit{o.Unit()}, "metadata.environment: environment %q does not exist", o.ID.Environment))
		}
	}
	for _, env := range slices.Sorted(maps.Keys(bl.overrides)) {
		for _, o := range bl.overrides[env] {
			unknown(o)
		}
	}
	for _, o := range base.GatewayOverrides {
		if o.ID.HasEnvironment {
			unknown(o)
		}
	}
	return bl.findings
}

// add decodes an active resource into the base.
func (bl *builder) add(r *load.Resource) {
	base := bl.base
	if r.Kind == model.KindGroupOverride {
		bl.overrides[r.ID.Environment] = append(bl.overrides[r.ID.Environment], r)
		return
	}
	if r.Kind == model.KindGatewayOverride {
		base.GatewayOverrides = append(base.GatewayOverrides, r)
		return
	}
	switch x := model.Decode(bl.source(r)).(type) {
	case *model.Group:
		base.Groups[x.Path] = x
		bl.groups[x.Path] = r
	case *model.Contract:
		base.Contracts = append(base.Contracts, x)
	case *model.Environment:
		base.Environments[r.ID.Name] = x
	case *model.PolicyDefinition:
		base.Definitions[r.ID.Name] = append(base.Definitions[r.ID.Name], x)
		if slices.ContainsFunc(bl.built.Violations[r], inInterface) {
			base.brokenInterfaces[x] = true
		}
	case *model.Policy:
		base.Policies[r.ID.Name] = x
	case *model.PolicyBinding:
		base.PolicyBindings[r.ID.Name] = x
	case *model.Exemption:
		base.Exemptions[r.ID.Name] = x
	case *model.LabelDefinition:
		base.LabelDefinitions[r.ID.Name] = x
	case *model.Ruleset:
		base.Rulesets[r.ID.Name] = x
	case *model.Gateway:
		base.Gateways[r.ID.Name] = x
		bl.gateways[r.ID.Name] = r
	}
}

// inInterface reports whether a SCHEMA finding of a PolicyDefinition lies in
// its interface, but not in the configSchema.
func inInterface(v schema.Violation) bool {
	l := v.Location
	return len(l) >= 2 && l[0] == "spec" && l[1] == "interface" && (len(l) == 2 || l[2] != "configSchema")
}

func (bl *builder) source(r *load.Resource) model.Source {
	return model.Source{Kind: r.Kind, ID: r.ID, Units: []finding.Unit{r.Unit()}, Root: r.Doc.Root, Unknown: model.Unknown(bl.leftOut(r, nil))}
}

// leftOut returns the locations that the SCHEMA findings of a resource
// leave out, only those below prefix.
func (bl *builder) leftOut(r *load.Resource, prefix []string) [][]string {
	var out [][]string
	for _, v := range bl.built.Violations[r] {
		l := model.LeftOut(r.Kind, v.Location)
		if len(l) >= len(prefix) && slices.Equal(l[:len(prefix)], prefix) {
			out = append(out, l)
		}
	}
	return out
}

// variant builds the index of one environment: the groups merged with their
// overrides for it, and the contracts whose API exists in it. An override
// cannot change an API's environments, so that is decided on the base, also
// where a SCHEMA finding of the override leaves the API out.
func (bl *builder) variant(env string) *Index {
	ix := *bl.base
	ix.Base = false
	ix.Env = env
	ix.Environment = bl.base.Environments[env]
	ix.Groups = maps.Clone(bl.base.Groups)
	ix.overridden = map[finding.Position]finding.Unit{}
	ix.overrides = map[string]bool{}
	for _, o := range bl.overrides[env] {
		ix.overrides[o.ID.GroupPath] = true
		if g, ok := bl.groups[o.ID.GroupPath]; ok { // otherwise GROUP_MISSING, or a Group the load stage left out
			ix.Groups[o.ID.GroupPath] = bl.merge(g, o)
			mark(o.Doc.Root.Get("spec"), o.Unit(), ix.overridden)
		}
	}
	ix.GatewayVariants = bl.gatewayVariants(env, ix.overridden)
	ix.Contracts = nil
	for _, c := range bl.base.Contracts {
		if a, st := bl.base.API(c.API.V); st == Found && !a.In(env) {
			continue
		}
		ix.Contracts = append(ix.Contracts, c)
	}
	return &ix
}

// merge merges an override into its group and decodes the result. A part
// that a SCHEMA finding leaves out of either document is unknown in the
// result.
func (bl *builder) merge(g, o *load.Resource) *model.Group {
	baseOut := bl.leftOut(g, nil)
	overOut := bl.leftOut(o, []string{"spec"})
	spec, problems := merge.Merge(g.Doc.Root.Get("spec"), o.Doc.Root.Get("spec"), merge.Options{
		BaseUnknown:     model.Unknown(baseOut),
		OverrideUnknown: model.Unknown(overOut),
	})
	for _, p := range problems {
		bl.findings = append(bl.findings, at(merge.CodeStructure, p.Node, []finding.Unit{o.Unit()}, "%s", p.Message))
	}
	s := bl.source(g)
	s.Root = withSpec(g.Doc.Root, spec)
	s.Unknown = model.Unknown(append(baseOut, overOut...))
	return model.Decode(s).(*model.Group)
}

// withSpec returns a copy of a document root with another spec.
func withSpec(root, spec *source.Node) *source.Node {
	out := *root
	out.Content = slices.Clone(root.Content)
	for i := 0; i+1 < len(out.Content); i += 2 {
		if out.Content[i].Value == "spec" {
			out.Content[i+1] = spec
		}
	}
	return &out
}

// Status is the result of a lookup.
type Status int

const (
	// NotFound means the target does not exist.
	NotFound Status = iota + 1
	// Found means the target exists and its part is known.
	Found
	// Unknown means the target is in a document the load stage left out or
	// in a part that a SCHEMA finding leaves out, or the reference is
	// malformed; checks that depend on it are skipped.
	Unknown
	// NoVersion means a definition of the name exists, but no version
	// matches the reference (REF_VERSION).
	NoVersion
)

// Group looks up a group by path.
func (ix *Index) Group(path string) (*model.Group, Status) {
	if g, ok := ix.Groups[path]; ok {
		return g, Found
	}
	if ix.targets[model.Identity{Kind: model.KindGroup, Name: path}] {
		return nil, Unknown
	}
	return nil, NotFound
}

// API looks up an API by a reference <group-path>:<name>. Whether it exists
// in the environment of the variant is a question of its own (API.In).
func (ix *Index) API(ref string) (*model.API, Status) {
	path, name, ok := model.ParseReference(ref)
	if !ok {
		return nil, Unknown
	}
	g, st := ix.Group(path)
	if st != Found {
		return nil, st
	}
	if g.APIs.Unknown {
		return nil, Unknown
	}
	a, ok := g.APIs.V[name]
	switch {
	case !ok:
		return nil, NotFound
	case a.Unknown:
		return a, Unknown
	}
	return a, Found
}

func at(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: code.Severity(),
		Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}
