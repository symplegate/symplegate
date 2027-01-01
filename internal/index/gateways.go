package index

import (
	"maps"
	"slices"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/merge"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// GatewayVariant is a Gateway as it is or, in an environment, merged with
// its overrides for one of its bundles (spec 011, Values per environment).
type GatewayVariant struct {
	*model.Gateway
	// BundleName is the bundle, if HasBundle: neither the Gateway as it is
	// nor one without bundles has one.
	BundleName string
	HasBundle  bool
	// Of is the number of bundles of the gateway, 0 without HasBundle.
	Of int
	// Unsure is true if the merged values are not known, because the load
	// stage or a SCHEMA finding leaves out an override that applies. No rule
	// judges them (spec 011, Follow-up findings).
	Unsure bool
	// Merged are the overrides merged into it, in the order of merging.
	Merged []*load.Resource
	// overridden holds the position of every node of the overrides merged
	// into it with the unit of its override.
	overridden map[finding.Position]finding.Unit
}

// ForGateway returns the variant for a rule that judges one of its gateways.
func (ix *Index) ForGateway(v *GatewayVariant) *Index {
	out := *ix
	out.Gateway = v
	return &out
}

// GatewayNamed looks up a Gateway by name. One that the load stage leaves
// out exists, but is unknown.
func (ix *Index) GatewayNamed(name string) (*model.Gateway, Status) {
	if g, ok := ix.Gateways[name]; ok {
		return g, Found
	}
	if ix.targets[model.Identity{Kind: model.KindGateway, Name: name}] {
		return nil, Unknown
	}
	return nil, NotFound
}

// UnmergedGateways returns the variant of an environment with every Gateway
// as it is, also for its bundles: what holds in the environment without any
// GatewayOverride.
func (ix *Index) UnmergedGateways() *Index {
	out := *ix
	out.GatewayVariants = nil
	for _, v := range ix.GatewayVariants {
		out.GatewayVariants = append(out.GatewayVariants, &GatewayVariant{Gateway: ix.Gateways[v.ID.Name], BundleName: v.BundleName, HasBundle: v.HasBundle, Of: v.Of})
	}
	return &out
}

// Override returns the unit of the override merged into the variant of a
// gateway in which a position lies, false if it lies in none.
func (v *GatewayVariant) Override(p finding.Position) (finding.Unit, bool) {
	u, ok := v.overridden[p]
	return u, ok
}

// gatewayVariants merges every gateway with its overrides for an
// environment, once per bundle, in the order Gateway, override for the
// environment, for the bundle, for both. It adds the nodes of the overrides
// that name no bundle to overridden. An override for a bundle that the
// Gateway does not have is not merged.
func (bl *builder) gatewayVariants(env string, overridden map[finding.Position]finding.Unit) []*GatewayVariant {
	var out []*GatewayVariant
	for _, name := range slices.Sorted(maps.Keys(bl.base.Gateways)) {
		var used []*load.Resource // that apply in the environment
		for _, o := range bl.base.GatewayOverrides {
			if o.ID.Gateway == name && (!o.ID.HasEnvironment || o.ID.Environment == env) {
				used = append(used, o)
			}
		}
		slices.SortStableFunc(used, func(a, b *load.Resource) int { return rank(a.ID) - rank(b.ID) })
		var lost []model.Identity // left out, with no other document of their identity
		for id := range bl.base.targets {
			if id.Kind == model.KindGatewayOverride && id.Gateway == name && (!id.HasEnvironment || id.Environment == env) &&
				!slices.ContainsFunc(used, func(o *load.Resource) bool { return o.ID == id }) {
				lost = append(lost, id)
			}
		}
		for _, o := range used {
			if model.Unknown(bl.leftOut(o, []string{"spec"}))([]string{"spec"}) {
				lost = append(lost, o.ID)
			}
		}
		variant := func(applies func(model.Identity) bool) *GatewayVariant {
			v := &GatewayVariant{overridden: map[finding.Position]finding.Unit{}, Unsure: slices.ContainsFunc(lost, applies)}
			merged := slices.DeleteFunc(slices.Clone(used), func(o *load.Resource) bool { return !applies(o.ID) })
			v.Gateway, v.Merged = bl.mergeGateway(bl.gateways[name], merged), merged
			for _, o := range merged {
				mark(o.Doc.Root.Get("spec"), o.Unit(), v.overridden)
			}
			return v
		}
		all := variant(func(id model.Identity) bool { return !id.HasBundle })
		maps.Copy(overridden, all.overridden)
		bundles := bl.base.Gateways[name].Bundles
		if len(bundles.V) == 0 || bundles.Unknown {
			// Which bundles there are is not known then, so neither is what an
			// override for one of them changes.
			named := func(id model.Identity) bool { return id.HasBundle }
			all.Unsure = all.Unsure || bundles.Unknown && (slices.ContainsFunc(lost, named) || slices.ContainsFunc(used, func(o *load.Resource) bool { return named(o.ID) }))
			out = append(out, all)
			continue
		}
		for _, bundle := range slices.Sorted(maps.Keys(bundles.V)) {
			own := func(id model.Identity) bool { return id.HasBundle && id.Bundle == bundle }
			v := *all
			if slices.ContainsFunc(lost, own) || slices.ContainsFunc(used, func(o *load.Resource) bool { return own(o.ID) }) {
				v = *variant(func(id model.Identity) bool { return !id.HasBundle || own(id) })
			}
			v.BundleName, v.HasBundle, v.Of = bundle, true, len(bundles.V)
			out = append(out, &v)
		}
	}
	return out
}

// rank orders the overrides of a gateway as they are merged: the later one
// wins.
func rank(id model.Identity) int {
	n := 0
	if id.HasEnvironment {
		n++
	}
	if id.HasBundle {
		n += 2
	}
	return n
}

// mergeGateway merges overrides into their Gateway one after the other and
// decodes the result. A part that a SCHEMA finding leaves out of one of the
// documents is unknown in the result, unless it lies in a list or another
// value that a later one replaces as a whole.
func (bl *builder) mergeGateway(g *load.Resource, overrides []*load.Resource) *model.Gateway {
	out := bl.leftOut(g, nil)
	spec := g.Doc.Root.Get("spec")
	for _, o := range overrides {
		over := bl.leftOut(o, []string{"spec"})
		merged, replaced := merge.Values(spec, o.Doc.Root.Get("spec"), merge.Options{
			BaseUnknown:     model.Unknown(out),
			OverrideUnknown: model.Unknown(over),
		})
		spec = merged
		out = slices.DeleteFunc(out, func(l []string) bool {
			return slices.ContainsFunc(replaced, func(r []string) bool { return len(l) > len(r) && slices.Equal(l[:len(r)], r) })
		})
		out = append(out, over...)
	}
	s := bl.source(g)
	s.Root = withSpec(g.Doc.Root, without(spec, "apis", "bundles"))
	s.Unknown = model.Unknown(out)
	v := model.Decode(s).(*model.Gateway)
	// No override can change these two. Decoding the bundles again for every
	// bundle with an override would take time and memory in the square of
	// their number.
	base := bl.base.Gateways[g.ID.Name]
	v.APIs, v.Bundles = base.APIs, base.Bundles
	return v
}

// without returns a copy of a map without some of its keys.
func without(n *source.Node, keys ...string) *source.Node {
	if n == nil || n.Kind != source.Mapping {
		return n
	}
	out := *n
	out.Content = nil
	for i := 0; i+1 < len(n.Content); i += 2 {
		if !slices.Contains(keys, n.Content[i].Value) {
			out.Content = append(out.Content, n.Content[i], n.Content[i+1])
		}
	}
	return &out
}
