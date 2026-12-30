package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/imageref"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on the APIs behind a gateway (spec 003, Selecting
// the APIs and Findings, and spec 011, Findings).
var (
	codeGatewayGroupNotListed = finding.Define("GATEWAY_GROUP_NOT_LISTED", finding.Error, "A gateway's selector matches an API, but its `apis.groups` lists neither the group of the API nor a group above it.")
	codeGatewayAPIUnserved    = finding.Define("GATEWAY_API_UNSERVED", finding.Warning, "No gateway selects the API in any environment.")
	codeGatewayBundleMissing  = finding.Define("GATEWAY_BUNDLE_MISSING", finding.Error, "A gateway serves an API that none of its bundles contains.")
	codeGatewayBundleOverlap  = finding.Define("GATEWAY_BUNDLE_OVERLAP", finding.Warning, "The APIs of a group are in several bundles of one gateway.")
	codeGatewayServiceMissing = finding.Define("GATEWAY_SERVICE_MISSING", finding.Error, "An API uses a policy whose service has a `local` block but does not run in the pods of its bundle.")
	codeGatewaySource         = finding.Define("GATEWAY_SOURCE", finding.Error, "An API uses a Wasm module from outside the repository of its bundle and `bundle.allowedSources`, so the agent would refuse it.")
	codeRenderConfigSize      = finding.Define("RENDER_CONFIG_SIZE", finding.Error, "The document that a gateway passes to a policy that runs as a service is longer than 16 KiB, for example because of large settings or many contracts.")
	codeRenderServiceBudget   = finding.Define("RENDER_SERVICE_BUDGET", finding.Error, "A route lets through larger request bodies than the service of a policy that reads them can hold.")
)

// servingGateway is a gateway that selects a known set of APIs, in one
// environment.
type servingGateway struct {
	*model.Gateway
	ix       *index.Index
	selector resolve.Selector
	// groupsKnown is false while an item of apis.groups has a finding, and
	// bundlesKnown while bundles or one of its entries has one.
	groupsKnown, bundlesKnown bool
	pods                      []*pods
}

// pods are what runs one bundle of a gateway, or all of it without bundles.
type pods struct {
	*index.GatewayVariant
	// services are the local services, nil if they are not known, and
	// sources the repositories that the agent loads modules from.
	services, sources []string
	// found are the problems of the instances judged so far. One mistake may
	// be in every route chain of every API.
	found map[instanceKey][]*resolve.Problem
}

// instanceKey is what the problems of an instance depend on.
type instanceKey struct {
	first      *resolve.Entry
	definition *model.PolicyDefinition
}

// servingGateways returns the gateways of an environment, except those whose
// selector is not known.
func servingGateways(ix *index.Index, ctx *index.RuleContext) []*servingGateway {
	var out []*servingGateway
	for _, g := range sortedGateways(ix) {
		s, ok := gateway.Selector(ix, g)
		if !ok {
			continue
		}
		known := func(items model.Value[[]model.Value[string]]) bool {
			return !items.Unknown && !slices.ContainsFunc(items.V, func(v model.Value[string]) bool {
				if !v.Set() {
					return true
				}
				_, st := ix.Group(v.V)
				return st == index.NotFound && !ctx.Platform // REF_NOT_FOUND
			})
		}
		entryKnown := func(b *model.Bundle) bool { return !b.Unknown && known(b.Groups) && known(b.Except) }
		x := &servingGateway{Gateway: g, ix: ix, selector: s, groupsKnown: known(g.APIs.V.Groups), bundlesKnown: !g.Bundles.Unknown}
		for _, b := range g.Bundles.V {
			x.bundlesKnown = x.bundlesKnown && entryKnown(b)
		}
		for _, v := range ix.GatewayVariants {
			if v.ID.Name != g.ID.Name || v.Unsure || g.Bundles.Unknown || v.HasBundle && !entryKnown(g.Bundles.V[v.BundleName]) {
				continue
			}
			p := &pods{GatewayVariant: v, found: map[instanceKey][]*resolve.Problem{}}
			if containersKnown(ix, v.PolicyContainers) {
				p.services = append([]string{}, gateway.Services(ix, v.Gateway)...)
			}
			p.sources = sources(v)
			x.pods = append(x.pods, p)
		}
		out = append(out, x)
	}
	return out
}

// containersKnown reports whether every item of policyContainers names
// definitions with known services. Without the field every service runs.
func containersKnown(ix *index.Index, list model.Value[[]model.Value[string]]) bool {
	return !list.Unknown && !slices.ContainsFunc(list.V, func(v model.Value[string]) bool {
		return noLocal(ix, v.V) || ix.VersionLeftOut(v.V) || slices.ContainsFunc(ix.Definitions[v.V], gateway.ServiceUnknown)
	})
}

// sources returns the repositories from which the agent of a bundle loads
// modules: that of the bundle and bundle.allowedSources (spec 011, Agent
// configuration). It returns nil if one of them is not known.
func sources(v *index.GatewayVariant) []string {
	b := v.Bundle.V
	if !b.Repository.Set() || b.AllowedSources.Unknown {
		return nil
	}
	own := b.Repository.V
	if v.HasBundle {
		own += "/" + v.BundleName
	}
	out := []string{own}
	for _, s := range b.AllowedSources.V {
		if !s.Set() {
			return nil
		}
		out = append(out, s.V)
	}
	return out
}

// gatewayProblems judges the gateways that select an API of an environment:
// whether they serve it and in which bundles, at the validation date, and in
// every slice whether their pods run the services and may load the modules
// of its route chains, and whether the services get what they need (spec 011,
// When a rule runs). packed returns where the file that a value of a config
// names lies below those of its group.
func gatewayProblems(ix *index.Index, ctx *index.RuleContext, visits []visit, packed func(*resolve.Value) (string, map[string][]byte)) []chainProblem {
	gateways := servingGateways(ix, ctx)
	if len(gateways) == 0 {
		return nil
	}
	var out []chainProblem
	var add func(chainProblem)
	for _, v := range visits {
		if v.from == "" {
			add = newRecord(&out).add
		}
		a := v.api.API
		labels := resolve.Labels(v.group.Path, a)
		for _, x := range gateways {
			if !x.selector.Matches(labels) {
				continue
			}
			if v.from == "" {
				for _, p := range x.placement(v.group.Path) {
					add(chainProblem{Problem: p, group: v.group, api: a, selector: x.selector})
				}
			}
			if v.api.Gone || !gateway.Serves(x.Gateway, v.group.Path) {
				continue
			}
			for _, p := range x.pods {
				if p.HasBundle && !gateway.Contains(x.Bundles.V[p.BundleName], v.group.Path) {
					continue
				}
				for _, c := range v.api.Chains {
					for _, i := range c.Instances {
						for _, problem := range slices.Concat(p.problems(i), p.serviceProblems(ix, v.api, c, i, packed)) {
							add(chainProblem{Problem: problem, group: v.group, api: a, chain: c, from: v.from, ended: v.ended(c), selector: x.selector, gateway: p.GatewayVariant})
						}
					}
				}
			}
		}
	}
	return out
}

// placement judges whether the gateway serves the APIs of a group that it
// selects, and in which of its bundles they are.
func (x *servingGateway) placement(group string) []*resolve.Problem {
	problem := func(code finding.Code, place resolve.Place, api string) *resolve.Problem {
		return &resolve.Problem{Code: code, Places: []resolve.Place{place}, About: func(*model.Group) resolve.Said { return resolve.Said{Text: api} }}
	}
	if !gateway.Serves(x.Gateway, group) {
		if !x.groupsKnown {
			return nil
		}
		groups := x.APIs.V.Groups
		return []*resolve.Problem{problem(codeGatewayGroupNotListed,
			resolve.Place{Node: groups.Key, Text: groups.Path + ": does not list group " + quote(group) + ", of which the selector matches an API", Units: x.Units},
			"gateway "+x.ID.Name+" selects this API, but its apis.groups does not list group "+quote(group))}
	}
	if x.Bundles.Node == nil || !x.bundlesKnown {
		return nil
	}
	var in []string
	last := finding.Position{}
	var item model.Value[string]
	for _, name := range slices.Sorted(maps.Keys(x.Bundles.V)) {
		b := x.Bundles.V[name]
		if !gateway.Contains(b, group) {
			continue
		}
		in = append(in, name)
		if finding.ComparePosition(pos(b.Key), last) > 0 {
			last, item = pos(b.Key), b.Groups.V[gateway.ListsGroup(b.Groups, group)]
		}
	}
	switch len(in) {
	case 0:
		return []*resolve.Problem{problem(codeGatewayBundleMissing,
			resolve.Place{Node: x.Bundles.Key, Text: x.Bundles.Path + ": no bundle contains group " + quote(group) + ", of which the gateway serves an API", Units: x.Units},
			"gateway "+x.ID.Name+" serves this API, but none of its bundles contains group "+quote(group))}
	case 1:
		return nil
	}
	return []*resolve.Problem{{Code: codeGatewayBundleOverlap, Places: []resolve.Place{
		{Node: item.Node, Text: item.Path + ": the APIs of group " + quote(group) + " are in several bundles: " + strings.Join(in, ", "), Units: x.Units},
	}}}
}

// problems judges an instance in a route chain of an API that the pods serve.
func (p *pods) problems(i *resolve.Instance) []*resolve.Problem {
	k := instanceKey{i.Entries[0], i.Definition}
	out, ok := p.found[k]
	if !ok {
		out = p.judge(k.first, k.definition)
		p.found[k] = out
	}
	return out
}

// judge judges an instance by its first entry and its definition. The places
// in the gateway hold the list last among their parts.
func (p *pods) judge(first *resolve.Entry, d *model.PolicyDefinition) []*resolve.Problem {
	problem := func(code finding.Code, at, about string, in resolve.Place) *resolve.Problem {
		in.Units = p.Units
		out := &resolve.Problem{Code: code, Places: []resolve.Place{first.ReferencePlace(at), in}, About: func(*model.Group) resolve.Said { return resolve.Said{Text: about} }}
		if first.Binding != nil {
			out.Bindings = []*resolve.Binding{first.Binding}
		}
		return out
	}
	var out []*resolve.Problem
	if s, ok := gateway.Service(d); ok && p.services != nil && !slices.Contains(p.services, s) {
		list := p.PolicyContainers
		missing := "needs the service " + quote(s) + ", which gateway " + p.ID.Name + " does not run"
		out = append(out, problem(codeGatewayServiceMissing, missing, "a policy "+missing, resolve.Place{
			Node: list.Key, Text: list.Path + ": names no definition with the service " + quote(s) + ", which a policy of an API needs", Parts: []*source.Node{list.Node},
		}))
	}
	image := d.Implementation.V.Image
	if d.Implementation.V.Type.V != model.TypeWasm || !image.Set() || p.sources == nil ||
		slices.ContainsFunc(p.sources, func(s string) bool { return imageref.Covers(s, imageref.Repository(image.V)) }) {
		return out
	}
	name := d.ID.Name + "@" + d.ID.Version
	at := resolve.Place{Node: p.Bundle.Key, Text: p.Bundle.Path + ": the module of definition " + name + " lies outside the repository of the bundle", Parts: []*source.Node{p.Bundle.V.Repository.Node}}
	if list := p.Bundle.V.AllowedSources; list.Node != nil {
		at.Node, at.Text = list.Key, list.Path+": the module of definition "+name+" lies outside these sources and the repository of the bundle"
		at.Parts = append(at.Parts, list.Node)
	}
	outside := "the module of definition " + name + " lies outside the sources of gateway " + p.ID.Name
	return append(out, problem(codeGatewaySource, outside, outside, at))
}

// serviceProblems judges what a service gets from the pods on a route: its
// document and the bodies that it reads.
func (p *pods) serviceProblems(ix *index.Index, a *resolve.API, c *resolve.Chain, i *resolve.Instance, packed func(*resolve.Value) (string, map[string][]byte)) []*resolve.Problem {
	if i.Definition.Implementation.V.Type.V != model.TypeExtProc {
		return nil
	}
	problem := func(code finding.Code, first *resolve.Entry, text string, in resolve.Place) *resolve.Problem {
		in.Units = p.Units
		return &resolve.Problem{
			Code: code, Bindings: bindingsOf(first),
			Places: []resolve.Place{first.ReferencePlace(text), in}, About: func(*model.Group) resolve.Said { return resolve.Said{Text: text} },
		}
	}
	apis := func(text string) resolve.Place {
		return resolve.Place{Node: p.APIs.Key, Text: p.APIs.Path + ": " + text, Parts: []*source.Node{p.APIs.Node}}
	}
	var out []*resolve.Problem
	m := render.Model{Gateway: p.Gateway, Environment: ix.Environments[ix.Env], File: packed}
	if level, known := gateway.StatedLogLevel(p.Gateway, i.Definition.ID.Name); known && m.Environment != nil && render.DocumentTooLong(m, a, c, i) {
		at := apis("the document for definition " + i.Definition.ID.Name + "@" + i.Definition.ID.Version + " is longer than 16 KiB")
		if level.Set() {
			at.Parts = append(at.Parts, level.Node)
		}
		out = append(out, problem(codeRenderConfigSize, i.Entries[0], "the document that gateway "+p.ID.Name+" passes to policy "+i.ID+" is longer than 16 KiB", at))
	}
	s, ok := gateway.Service(i.Definition)
	if !ok || !slices.Contains(p.services, s) || !render.ReadsRequests(i) {
		return out
	}
	budget, known := gateway.Budget(ix, p.Gateway, s)
	limit, by := render.SizeLimit(c)
	if !known || limit <= budget || !render.SizeLimitKnown(c) {
		return out
	}
	first, than := i.Entries[0], "the 1 MiB that a route without a size limit lets through"
	if by != nil {
		first, than = by.Entries[0], "the size limit of the route"
		if v := by.Config.Props["maxRequestBytes"]; v != nil && v.Entry != nil {
			first = v.Entry
		}
	}
	const large = "a policy of an API lets through larger bodies than the service "
	at := apis(large + quote(s) + " can hold")
	if own := p.Resources.V.Services.V[s]; own.V != nil && own.V.Memory.Node != nil {
		at = resolve.Place{Node: own.V.Memory.Node, Text: own.V.Memory.Path + ": " + large + "can hold", Parts: []*source.Node{own.V.Memory.Node}}
	}
	return append(out, problem(codeRenderServiceBudget, first,
		"the service "+quote(s)+" of gateway "+p.ID.Name+" can hold a quarter of its memory, which is less than "+than, at))
}

// apiUnserved warns about an API that no gateway selects in any environment
// in which it exists. It looks at all environments at once, like
// BINDING_NO_MATCH, and says nothing if a gateway that is not known might
// select the API, or if the API is not checked in one of its environments.
// dropped are the files that are used as data files and have no LOAD_YAML.
func apiUnserved(b *index.Built, dropped map[*load.File]bool) []finding.Finding {
	envs := environmentsOf(b)
	if envs == nil || len(b.Base.Gateways) == 0 || unreadGateway(b) {
		return nil
	}
	var selectors []resolve.Selector
	for _, g := range b.Base.Gateways {
		s, ok := gateway.Selector(b.Base, g)
		if !ok {
			return nil
		}
		selectors = append(selectors, s)
	}
	unread := unreadGroups(b.Loaded, dropped)
	var out []finding.Finding
	for _, g := range sortedGroups(b.Base) {
		for _, a := range apis(b.Base, g) {
			checked, known := envs.of(a.Environments)
			// open is true if the API is not known in an environment, or if a
			// gateway selects it there.
			open := func(ix *index.Index) bool {
				in := ix.Groups[g.Path]
				x := in.APIs.V[a.Name]
				if x == nil || !resolve.Resolvable(ix, in, x) || slices.ContainsFunc(unread, func(r resolve.Region) bool { return r.Holds(g.Path, ix.Env) }) {
					return true
				}
				labels := resolve.Labels(g.Path, x)
				return slices.ContainsFunc(selectors, func(s resolve.Selector) bool { return s.Matches(labels) })
			}
			if known && len(checked) > 0 && !slices.ContainsFunc(checked, open) {
				out = append(out, at(codeGatewayAPIUnserved, a.Key, g.Units, "%s: no gateway selects this API", a.Path))
			}
		}
	}
	return out
}

// unreadGateway reports whether a Gateway may select APIs that is not known:
// one that the load stage leaves out, unless another of its name is used, or
// one whose name cannot be read. A file or document of the platform that
// cannot be read could hold a Group as well, which apiUnserved looks at.
func unreadGateway(b *index.Built) bool {
	return slices.ContainsFunc(b.Loaded.Resources, func(r *load.Resource) bool {
		return r.Known && r.Kind == model.KindGateway && (!r.HasID || r.Left && b.Base.Gateways[r.ID.Name] == nil)
	})
}
