package validate

import (
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/andreaseri/gatewright/internal/changed"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// Which findings gwr render reports, and which groups a preview holds (spec
// 003, Command, Checks and Preview).

// groupSelection are the groups whose APIs a run renders.
type groupSelection struct {
	all bool
	// subtree selects a group with those below it, exact a group alone.
	subtree, exact map[string]bool
}

func (g groupSelection) has(group string) bool {
	if g.all || g.exact[group] {
		return true
	}
	for path := range g.subtree {
		if model.Within(group, path) {
			return true
		}
	}
	return false
}

// selectGroups returns the groups that --group and --changed-files select,
// and every group without them. A changed file selects a group if it brings
// the group, its override for the environment or a contract for one of its
// APIs into the scope of gwr validate.
func selectGroups(o Options, lines []changed.Line, a *analysis) (groupSelection, error) {
	if o.Groups == nil && !o.HasChanged {
		return groupSelection{all: true}, nil
	}
	s := newScope(Options{Groups: o.Groups, HasChanged: o.HasChanged, Envs: o.Envs}, a.built.Loaded)
	if o.HasChanged {
		dir, err := workingDirectory()
		if err != nil {
			return groupSelection{}, err
		}
		s.selectChanged(lines, dir, a.built, a.files)
	}
	env := o.Envs[0]
	out := groupSelection{all: s.allGroups != nil && s.allGroups.has(env), subtree: map[string]bool{}, exact: map[string]bool{}}
	for path, envs := range s.subtree {
		if envs.has(env) {
			out.subtree[path] = true
		}
	}
	for path, envs := range s.exact {
		if envs.has(env) {
			out.exact[path] = true
		}
	}
	for _, r := range a.built.Loaded.Resources {
		if r.Kind == model.KindContract && r.HasID && r.HasGroup && s.contracts[r.Unit().Key].has(env) {
			out.exact[r.Group] = true
		}
	}
	return out, nil
}

// renderConcerns decides which findings count for what a run renders.
type renderConcerns struct {
	explained
	a        *analysis
	r        *Rendering
	selected groupSelection
	// apis are those that are rendered, and rendered their names.
	apis     []*resolve.API
	rendered map[[2]string]bool
	// each decides like gwr explain for one API: every one that is rendered,
	// and every one that could be without an error.
	each   []*apiConcerns
	places *placeIndex
	// bundles are the names of the bundles of every gateway, and groups those
	// of the groups, each also of one that a finding leaves out.
	bundles map[string]map[string]bool
	groups  map[string]bool
}

func newRenderConcerns(a *analysis, r *Rendering, ix *index.Index, selected groupSelection) *renderConcerns {
	c := &renderConcerns{
		explained: newExplained(a.built, []string{r.Environment}), a: a, r: r, selected: selected, rendered: map[[2]string]bool{},
		places: newPlaceIndex(a.built, a.dropped, a.masked), bundles: map[string]map[string]bool{}, groups: a.built.Loaded.GroupNames(),
	}
	for _, x := range a.built.Loaded.Resources {
		if x.Replaced || !x.Known || !x.HasID || x.Kind != model.KindGateway {
			continue
		}
		names := map[string]bool{}
		for _, b := range bundleNames(x) {
			names[b] = true
		}
		c.bundles[x.ID.Name] = names
	}
	g := r.gateway
	if g == nil {
		return c // an error leaves it out, and all that could count does
	}
	explain := func(group, api string) {
		c.each = append(c.each, newAPIConcerns(c.explained, a, group, api, nil))
	}
	for _, x := range gateway.APIs(ix, g.Gateway, g.Bundles.V[g.BundleName]) {
		if selected.has(x.Group.Path) {
			c.apis = append(c.apis, x)
			c.rendered[[2]string{x.Group.Path, x.API.Name}] = true
			explain(x.Group.Path, x.API.Name)
		}
	}
	selector, known := gateway.Selector(ix, g.Gateway)
	for _, group := range sortedGroups(ix) {
		if !selected.has(group.Path) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(group.APIs.V)) {
			x := group.APIs.V[name]
			if resolve.Resolvable(ix, group, x) || !x.Unknown && !x.In(r.Environment) {
				continue
			}
			if c.contains(group.Path) || !g.HasBundle && known && selector.Matches(c.labels(group.Path, x)) {
				explain(group.Path, name)
			}
		}
	}
	return c
}

// labels returns the labels of an API as the documents state them, also if an
// error leaves the API out.
func (c *renderConcerns) labels(group string, x *model.API) map[string]string {
	out := map[string]string{}
	for _, kind := range []model.Kind{model.KindGroup, model.KindGroupOverride} {
		for _, r := range c.a.built.Loaded.Resources {
			if r.Replaced || r.Kind != kind || r.Group != group || kind == model.KindGroupOverride && r.ID.Environment != c.r.Environment {
				continue
			}
			if n := field(r, "spec", "apis", x.Name, "labels"); n != nil && n.Kind == source.Mapping {
				for i := 0; i+1 < len(n.Content); i += 2 {
					out[n.Content[i].Value], _ = n.Content[i+1].Text()
				}
			}
		}
	}
	maps.Copy(out, resolve.Labels(group, x)) // the built-in ones win
	return out
}

// contains reports whether the run can render APIs of a group, judged by
// its path.
func (c *renderConcerns) contains(group string) bool {
	g := c.r.gateway
	return c.selected.has(group) && (g == nil || gateway.Serves(g.Gateway, group) && (!g.HasBundle || gateway.Contains(g.Bundles.V[g.BundleName], group)))
}

// within reports whether an input bound to a group can hold a part of a
// group whose APIs the run can render. Each list and each selection holds
// whole subtrees or single groups, so if there is such a group, the bound
// one or one of those that they name is one as well.
func (c *renderConcerns) within(bound string) bool {
	paths := append(slices.Collect(maps.Keys(c.selected.subtree)), slices.Collect(maps.Keys(c.selected.exact))...)
	if g := c.r.gateway; g != nil {
		lists := slices.Clone(g.APIs.V.Groups.V)
		if g.HasBundle {
			lists = append(lists, g.Bundles.V[g.BundleName].Groups.V...)
		}
		for _, v := range lists {
			paths = append(paths, v.V)
		}
	}
	return slices.ContainsFunc(append(paths, bound), func(path string) bool { return model.Within(path, bound) && c.contains(path) })
}

// counts reports whether a finding at a place counts.
func (c *renderConcerns) counts(p place, x seen) bool {
	if p.res != nil && p.res.Kind == model.KindGroup && has(p.at, "spec", "rulesets") {
		return false // also the field as a whole, which gwr explain lists
	}
	return c.holds(p) || x.Severity == finding.Error && slices.ContainsFunc(c.each, func(a *apiConcerns) bool { return a.counts(p, x) })
}

// holds reports whether every finding at a place counts.
func (c *renderConcerns) holds(p place) bool {
	if p.file != nil {
		return c.holdsFile(p.file)
	}
	r := p.res
	if !r.Known {
		return c.holdsFile(r.File)
	}
	switch r.Kind {
	case model.KindGateway:
		return !r.HasID || r.ID.Name == c.r.Gateway
	case model.KindGatewayOverride:
		return c.overrides(r)
	case model.KindGroup, model.KindGroupOverride, model.KindContract:
		return c.inGroup(r, p.at)
	case model.KindEnvironment:
		return !r.HasID || c.shown[r.ID.Name]
	case model.KindRuleset:
		return false
	case model.KindExemption:
		return field(r, "spec", "rule") == nil
	}
	return true
}

// holdsFile reports whether a file that cannot be read as a whole could hold
// something whose findings count.
func (c *renderConcerns) holdsFile(f *load.File) bool {
	return holdsPlatform(f) || holdsGroup(f, c.within)
}

// overrides reports whether a GatewayOverride is one for what is rendered,
// or could be, because it names something that does not exist or because a
// part of its identity cannot be read. What can be read limits it.
func (c *renderConcerns) overrides(r *load.Resource) bool {
	gateway, hasGateway := field(r, "metadata", "gateway").Text()
	env, hasEnv := field(r, "metadata", "environment").Text()
	bundle, hasBundle := field(r, "metadata", "bundle").Text()
	bundles, exists := c.bundles[gateway]
	switch {
	case hasEnv && !c.maybe(env):
		return false
	case !hasGateway:
		return true
	case gateway != c.r.Gateway:
		return !exists
	}
	return !hasBundle || bundle == c.r.Bundle || !bundles[bundle]
}

// inGroup reports whether a place in a group, in an override of one or in a
// contract counts.
func (c *renderConcerns) inGroup(r *load.Resource, at []string) bool {
	group, known := r.Group, r.HasGroup
	env, hasEnv := field(r, "metadata", "environment").Text()
	switch {
	case has(at, "spec", "rulesets"):
		return false
	case r.Kind == model.KindGroupOverride && hasEnv && !c.maybe(env):
		return false
	case r.Kind == model.KindContract:
		api, _ := field(r, "spec", "api").Text()
		group, _, known = model.ParseReference(api)
	}
	// The misspelt name of an override can mean a group that is rendered.
	if !known || r.Kind == model.KindGroupOverride && !c.groups[group] {
		return c.holdsFile(r.File)
	}
	return c.contains(group)
}

// findings returns those that count, as gwr validate reports them.
func (c *renderConcerns) findings() []finding.Finding {
	var found []seen
	for _, x := range c.a.found {
		if x.Code == codeGatewayAPIUnserved || c.ofOtherBundles(x) {
			continue
		}
		at := func(f finding.Finding) bool {
			switch {
			case x.Code == codeFileUnused: // it lies in no resource
				file := c.a.built.Loaded.File(f.File)
				return file != nil && c.holdsFile(file)
			case x.loadedBy != nil: // it lies in a document and occurs in the route chains that load it
				return slices.ContainsFunc(x.loadedBy, func(a loadingAPI) bool {
					return a.env == c.r.Environment && c.rendered[[2]string{a.group, a.name}]
				})
			}
			places := c.places.of(f)
			if x.Code == codeDocumentVersion && len(places) == 0 {
				// It lies in the document, and in the group of each API that names it.
				return slices.ContainsFunc(f.Units, func(u finding.Unit) bool { return u.Kind == finding.UnitGroup && c.contains(u.Key) })
			}
			return slices.ContainsFunc(places, func(p place) bool { return c.counts(p, x) })
		}
		if at(x.Finding) || x.Other != nil && at(*x.Other) {
			found = append(found, x)
		}
	}
	everything := &scope{all: true}
	out := everything.report(found)
	for _, r := range everything.reported(slices.Concat(c.a.resolved.findings, c.a.resolved.rendering)) {
		out = append(out, r.bySlice(func(f chainFinding) bool { return c.occurs(r, f) })...)
	}
	return finding.Sort(out)
}

// ofOtherBundles reports whether a finding about the merged gateway occurs
// only for bundles that are not rendered, e.g. a port that only a service of
// another bundle takes.
func (c *renderConcerns) ofOtherBundles(x seen) bool {
	some := x.bundles[c.r.Environment]
	return !x.base && some != nil && !slices.Contains(some, c.r.Bundle) && slices.ContainsFunc(c.places.of(x.Finding), c.inGateway)
}

// occurs reports whether a finding of resolution counts where it occurs: in
// an API that is rendered and, if it is about a gateway, for this one and its
// bundle.
func (c *renderConcerns) occurs(r *reported, f chainFinding) bool {
	switch f.code {
	case codeGatewayBundleMissing, codeGatewayBundleOverlap:
		return false
	case codeGatewayGroupNotListed:
		g := c.r.gateway
		return c.selected.has(f.chain.group) && slices.ContainsFunc(c.places.of(r.Finding), c.inGateway) &&
			(g == nil || !g.HasBundle || gateway.Contains(g.Bundles.V[g.BundleName], f.chain.group))
	}
	return c.rendered[[2]string{f.chain.group, f.chain.api}] && (f.gateway == "" || f.gateway == c.r.Gateway && f.bundle == c.r.Bundle)
}

// inGateway reports whether a place lies in the Gateway that is rendered, or
// in an override of it.
func (c *renderConcerns) inGateway(p place) bool {
	if p.res == nil {
		return false
	}
	switch id := p.res.ID; p.res.Kind {
	case model.KindGateway:
		return id.Name == c.r.Gateway
	case model.KindGatewayOverride:
		return id.Gateway == c.r.Gateway
	}
	return false
}

// files returns the paths of the resource files that hold something whose
// findings count, and of every -f input, sorted.
func (c *renderConcerns) files() []string {
	loaded := c.a.built.Loaded
	counted := map[string]bool{}
	for _, f := range loaded.Piped {
		if f.Resource || f.Unparsable {
			counted[f.Path] = true
		}
	}
	for _, f := range loaded.Files {
		if f.Unparsable && !c.a.dropped[f] && c.holdsFile(f) {
			counted[f.Path] = true
		}
	}
	for _, r := range loaded.Resources {
		if !r.Replaced && !counted[r.File.Path] && c.holds(place{res: r}) {
			counted[r.File.Path] = true
		}
	}
	return slices.Sorted(maps.Keys(counted))
}

func workingDirectory() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("cannot read the working directory: %w", err)
	}
	return dir, nil
}
