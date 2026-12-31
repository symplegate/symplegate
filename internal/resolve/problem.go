package resolve

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of resolving a route chain (spec 002, Resolution).
var (
	codeAmbiguous       = finding.Define("RESOLVE_AMBIGUOUS", finding.Error, "A policy entry could belong to more than one instance, or two instances on a route get the same id.")
	codeVersionConflict = finding.Define("RESOLVE_VERSION_CONFLICT", finding.Error, "The policy entries of one instance resolve to different policy definitions or versions.")
	codeLocked          = finding.Define("RESOLVE_LOCKED", finding.Error, "A lower level changes a locked setting that a higher level set.")
	codeLoosened        = finding.Define("RESOLVE_LOOSENED", finding.Error, "A lower level makes a setting less strict than a higher level set it.")
	codeConflict        = finding.Define("RESOLVE_CONFLICT", finding.Error, "Entries on the same level set one setting to values that gwr cannot merge, or platform bindings set different phases for one policy.")
	codeConfig          = finding.Define("RESOLVE_CONFIG", finding.Error, "The merged settings of a policy on a route break the rules of its definition, for example a required setting is missing.")
	codeDropRequired    = finding.Define("RESOLVE_DROP_REQUIRED", finding.Error, "A route drops a policy that a binding requires.")
	codeDropUnknown     = finding.Define("RESOLVE_DROP_UNKNOWN", finding.Error, "A route drops a policy that neither its API nor a binding has.")

	codeForbidden        = finding.Define("RESOLVE_FORBIDDEN", finding.Error, "An API, a route or an exemption adds a policy that a binding forbids.")
	codeRequireForbid    = finding.Define("RESOLVE_REQUIRE_FORBID_CONFLICT", finding.Error, "A binding requires a policy that the same or another binding forbids.")
	codeAllowExpired     = finding.Define("RESOLVE_ALLOW_EXPIRED", finding.Warning, "An exemption that allowed a forbidden policy has expired, so gwr leaves the policy entry out.")
	codeRequirementUnmet = finding.Define("RESOLVE_REQUIREMENT_UNMET", finding.Error, "A route has none of the policies that a binding requires for a category.")
	codeDependency       = finding.Define("RESOLVE_DEPENDENCY", finding.Error, "A policy requires a fact that no earlier policy on the request provides.")
	codeUnenforced       = finding.Define("RESOLVE_CONTRACTS_UNENFORCED", finding.Warning, "An API offers plans, but on a route no policy provides `client-identity`, so contracts grant nothing and plans limit nothing.")
	codeUnlimited        = finding.Define("RESOLVE_PLANS_UNENFORCED", finding.Warning, "An API offers plans, and a policy identifies the client, but on a route no policy applies the limits of the plans, so plans limit nothing.")
)

// Problem is a finding of resolution in one route chain, before the scope
// and the suffixes (spec 002, Reporting). Its severity is that of its code.
type Problem struct {
	Code finding.Code
	// Places are where the finding may point, the first one in scope wins.
	// After them comes the key of each API in whose route chains it occurs.
	Places []Place
	// About is what the finding says in a resource that holds none of its
	// places, given the group of that resource, nil on the platform: at the
	// key of the API, and at the expires of an exemption that ends before it
	// occurs. It is nil for a finding about an exemption itself.
	About func(g *model.Group) Said
	// Placed is true if the finding does not point to the key of the API
	// after its places, because one of them is there or because it only has
	// its own.
	Placed bool
	// Policy is the id, without its number, of the instance that the finding
	// is about, "" if it is about none. Lacks is what a finding says is
	// missing, a requirement or a fact: it tells the finding apart from others
	// in every slice, wherever it points. It is "" for others.
	Policy, Lacks string
	// Parts are the values that take part besides those of each place.
	Parts []*source.Node
	// Bindings are the bindings that take part, whose selectors may read a
	// label of an override: those that the finding names, and those that
	// contribute an entry to a config or a list with an error.
	Bindings []*Binding
	// missing is true for a finding that says that something is missing, which
	// an incomplete chain does not report, and partial for one that only an
	// incomplete chain reports, instead of such a finding.
	missing, partial bool
	// entry is the one that a finding about a prohibition is for.
	entry *Entry
	// today is true for a finding of the first slice only.
	today bool
}

// Later reports whether the finding is reported also if it occurs only in a
// later slice (spec 002, Validation of all slices).
func (p *Problem) Later() bool { return !p.today }

// in reports whether a route chain reports the problem.
func (p *Problem) in(complete bool) bool {
	if complete {
		return !p.partial
	}
	return !p.missing
}

// Place is a resource that a finding belongs to: where it points there and
// what it says there. Text names paths only within this resource.
type Place struct {
	Node *source.Node
	Text string
	// Reasons are those of the bindings and exemptions that Text names.
	Reasons []string
	Units   []finding.Unit
	// Group is the group the resource belongs to, nil on the platform.
	Group *model.Group
	// Parts are the values of the resource that take part: the entry the
	// place lies in with everything below it, and the named policy it uses.
	Parts []*source.Node
}

// place is a place in the resource that holds the entry.
func (e *Entry) place(n *source.Node, format string, args ...any) Place {
	s := Say(format, args...)
	return Place{Node: n, Text: s.Text, Reasons: s.Reasons, Units: e.Units, Group: e.Group, Parts: e.parts()}
}

// settingsPlace is a place in the resource that holds the config of the
// entry: that of the named policy for a policy entry.
func (e *Entry) settingsPlace(n *source.Node, format string, args ...any) Place {
	p := e.place(n, format, args...)
	if e.Target.Policy != nil {
		p.Units, p.Group, p.Parts = e.PolicyUnits, e.PolicyGroup, []*source.Node{e.Target.Policy.Node}
	}
	return p
}

func (e *Entry) parts() []*source.Node {
	parts := []*source.Node{e.Node}
	if e.Target.Policy != nil {
		parts = append(parts, e.Target.Policy.Node)
	}
	return parts
}

// At is the place of the problem at the key of an API in whose route chains
// it occurs, false if it does not point there.
func (p *Problem) At(g *model.Group, a *model.API) (Place, bool) {
	if p.About == nil || p.Placed {
		return Place{}, false
	}
	return apiPlace(g, a, "%s", p.About(g)), true
}

// apiPlace is a place at the key of an API.
func apiPlace(g *model.Group, a *model.API, format string, args ...any) Place {
	s := Say(format, args...)
	return Place{Node: a.Key, Text: a.Path + ": " + s.Text, Reasons: s.Reasons, Units: g.Units, Group: g}
}

// bindingsOf returns the bindings of the entries that come from one.
func bindingsOf(entries ...*Entry) []*Binding {
	var out []*Binding
	for _, e := range entries {
		if e.Binding != nil {
			out = append(out, e.Binding)
		}
	}
	return out
}

// Exemptions returns the exemptions from policies of the variant.
func (r *Resolver) Exemptions() []*Exemption { return r.exemptions }

// Knowledge is what the rules of spec 001 know of the values in a config.
type Knowledge interface {
	// File returns the file that a path names, by its absolute path, "" for
	// a value that is no path because another version of its definition
	// marks it as a credential; ok is false if a finding is reported for
	// the path.
	File(n *source.Node) (file string, ok bool)
	// Credential reports whether a value is at or below a credential of any
	// version of its definition, so that no message names a key below it.
	Credential(n *source.Node) bool
}

// must panics on an error of the embedded vocabulary, which its tests rule
// out, and of a subschema of a configSchema that compiled as a whole.
func must(err error) {
	if err != nil {
		panic(err)
	}
}

// definition is what merging knows of a definition.
func (r *Resolver) definition(d *model.PolicyDefinition) *definition {
	if x, ok := r.cache.definitions[d]; ok {
		return x
	}
	x := &definition{}
	cs, _, err := r.ix.ConfigSchema(d)
	must(err)
	if cs != nil {
		v := d.Interface.V.ConfigSchema
		x.schema, x.rules = cs, cs.MergeRules(v.Node, v.Key, v.Path)
		x.node, x.path, x.units = v.Node, v.Path, d.Units
	}
	x.adapter, _ = r.ix.Adapter(d)
	r.cache.definitions[d] = x
	return x
}

// Cache holds what the variants of a configuration share, so that it is
// computed once: how each definition merges, and which configs are valid.
type Cache struct {
	definitions map[*model.PolicyDefinition]*definition
	configs     map[configKey]*entryConfig
}

// NewCache returns an empty cache.
func NewCache() *Cache {
	return &Cache{definitions: map[*model.PolicyDefinition]*definition{}, configs: map[configKey]*entryConfig{}}
}

type configKey struct {
	entry      *model.Entry
	definition *model.PolicyDefinition
}

// Resolver resolves the APIs of one variant.
type Resolver struct {
	ix       *index.Index
	know     Knowledge
	cache    *Cache
	regions  []Region
	bindings []*Binding
	// exemptions are those from policies, in the order of the levels and
	// names.
	exemptions []*Exemption
	lists      map[*Binding]*entryList
	// contracts are those of each API that do not depend on the date.
	contracts map[*model.API][]*Contract
	seq       int
}

// New returns a resolver for the variant of an environment. regions say
// where a resource may be that cannot be read.
func New(ix *index.Index, know Knowledge, cache *Cache, regions []Region) *Resolver {
	bindings := Bindings(ix)
	slices.SortStableFunc(bindings, compareBindings)
	return &Resolver{ix: ix, know: know, cache: cache, regions: regions, bindings: bindings, exemptions: Exemptions(ix), lists: map[*Binding]*entryList{}}
}
