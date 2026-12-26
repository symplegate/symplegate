package validate

import (
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/merge"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// Which findings gwr explain lists (spec 002, Findings in explain). Those of
// resolution are chosen by the route chain in which they occur. All others
// are chosen here by where they lie: a finding counts if what is shown was
// resolved from that place, or would be without the error.

// explained are the environments for which gwr explain shows something.
type explained struct {
	built *index.Built
	// shown are the chosen environments, and existing every one whose name
	// can be read.
	shown, existing map[string]bool
}

func newExplained(b *index.Built, envs []string) explained {
	e := explained{built: b, shown: map[string]bool{}, existing: b.Loaded.EnvironmentNames()}
	for _, name := range envs {
		e.shown[name] = true
	}
	return e
}

// variants returns the shown environments that the load stage does not leave
// out.
func (e explained) variants() []*index.Index {
	return slices.DeleteFunc(slices.Clone(e.built.Environments), func(ix *index.Index) bool { return !e.shown[ix.Env] })
}

// maybe reports whether a name can mean a shown environment: it is one, or
// no Environment has it.
func (e explained) maybe(env string) bool { return e.shown[env] || !e.existing[env] }

// applies reports whether a resource with this list of environments, as it
// is written, can apply in a shown one.
func (e explained) applies(list *source.Node) bool {
	list = list.Resolved()
	return list == nil || list.Kind != source.Sequence || slices.ContainsFunc(list.Content, func(n *source.Node) bool {
		env, ok := n.Text()
		return !ok || e.maybe(env)
	})
}

// holdsGroup reports whether an input could hold a resource of a group that
// counts: only one bound to a group is limited to it and the groups below.
// within reports whether one of these groups counts.
func holdsGroup(f *load.File, within func(bound string) bool) bool {
	return f.Input == nil || f.Input.Group == "" || within(f.Input.Group)
}

// holdsPlatform reports whether an input could hold a platform resource.
func holdsPlatform(f *load.File) bool { return f.Input == nil || f.Input.Platform }

// leavesOut reports whether a finding of the load stage or of the schema
// stage leaves out the whole document it lies in.
func leavesOut(p place, code finding.Code) bool {
	if !p.res.Left {
		return false
	}
	switch code {
	case load.CodeSourceKind, load.CodeSourceGroup, load.CodeLoadDuplicate:
		return true
	}
	return code == schema.CodeSchema && len(p.at) > 0 && (p.at[0] == "apiVersion" || p.at[0] == "kind")
}

// field returns a value of a document as it is written, nil if there is
// none.
func field(r *load.Resource, path ...string) *source.Node {
	_, n, ok := r.Doc.Root.At(path)
	if !ok {
		return nil
	}
	return n
}

// has reports whether a location begins with some tokens.
func has(at []string, prefix ...string) bool {
	return len(at) >= len(prefix) && slices.Equal(at[:len(prefix)], prefix)
}

// memberKey names an entry of a group or a resource of the platform.
type memberKey struct {
	platform    bool
	group, name string
}

func memberOf(g *model.Group, name string) memberKey {
	if g == nil {
		return memberKey{platform: true, name: name}
	}
	return memberKey{group: g.Path, name: name}
}

// apiConcerns decides which findings count for an API.
type apiConcerns struct {
	explained
	group, api string
	// routes holds the indexes of the shown routes, nil if all are.
	routes map[int]bool
	// clients are the clients of the contracts of the API, by group.
	clients map[string]map[string]bool
	// chains is true if the API is resolved in a shown environment. Only then
	// do the bindings, policies and definitions below count.
	chains   bool
	bindings map[memberKey]bool
	policies map[memberKey]bool
	// definitions are the versions that count, by name.
	definitions map[string]map[string]bool
	// versions are those of each definition name, used or left out.
	versions map[string][]string
}

// newAPIConcerns collects what an API is resolved from. chosen returns the
// route that the request uses, nil for the default route; it is nil if every
// route is shown.
func newAPIConcerns(e explained, a *analysis, group, api string, chosen func(*model.API) *model.Route) *apiConcerns {
	c := &apiConcerns{
		explained: e, group: group, api: api, clients: map[string]map[string]bool{},
		bindings: map[memberKey]bool{}, policies: map[memberKey]bool{},
		definitions: map[string]map[string]bool{}, versions: map[string][]string{},
	}
	if chosen != nil {
		c.routes = map[int]bool{}
	}
	for _, r := range e.built.Loaded.Resources {
		if r.Replaced || !r.Known || !r.HasID {
			continue
		}
		switch r.Kind {
		case model.KindContract:
			if c.contract(r) {
				client, _ := field(r, "spec", "client").Text()
				if g, name, ok := model.ParseReference(client); ok {
					if c.clients[g] == nil {
						c.clients[g] = map[string]bool{}
					}
					c.clients[g][name] = true
				}
			}
		case model.KindPolicyDefinition:
			c.versions[r.ID.Name] = append(c.versions[r.ID.Name], r.ID.Version)
		}
	}
	for _, ix := range append([]*index.Index{e.built.Base}, e.variants()...) {
		g := ix.Groups[group]
		if g == nil || g.APIs.V[api] == nil {
			continue
		}
		x := g.APIs.V[api]
		if chosen != nil {
			c.showRoutes(x, chosen)
		}
		if !ix.Base && resolve.Resolvable(ix, g, x) {
			c.chains = true
			c.collect(ix, a.resolved.resolvers[ix.Env], g, x)
		}
	}
	return c
}

// showRoutes adds the route that a request uses, and those that a SCHEMA
// finding leaves out, because the request might use them.
func (c *apiConcerns) showRoutes(a *model.API, chosen func(*model.API) *model.Route) {
	var route *model.Route
	if !a.Unknown {
		route = chosen(a)
	}
	for i, r := range a.Routes.V {
		if r.Unknown || r == route {
			c.routes[i] = true
		}
	}
}

// collect adds what the shown route chains of an API are built from in an
// environment, before exemptions and drop leave anything out.
func (c *apiConcerns) collect(ix *index.Index, r *resolve.Resolver, g *model.Group, a *model.API) {
	entry := func(from *model.Group, e *model.Entry) {
		if e.Ref.Set() {
			c.define(e.Ref.V, false)
		}
		if e.Policy.Set() {
			c.policy(ix, from, e.Policy.V)
		}
	}
	entries := func(from *model.Group, all []*model.Entry) {
		for _, e := range all {
			entry(from, e)
			for _, item := range e.OneOf.V {
				c.define(item.V, true)
			}
		}
	}
	for _, b := range r.Bindings() {
		if r.Concerns(b, g.Path, a) {
			c.bindings[memberOf(b.Group, b.Name)] = true
		}
		if !r.Matches(b, g.Path, a) {
			continue
		}
		entries(b.Group, b.Require.V)
		if b.Forbid.V != nil {
			for _, d := range b.Forbid.V.Definitions.V {
				c.define(d.V, true)
			}
		}
		for _, p := range b.Place.V {
			c.define(p.Ref.V, true)
		}
	}
	entries(g, a.Policies.V)
	for i, route := range a.Routes.V {
		if c.routes == nil || c.routes[i] {
			entries(g, route.Policies.V)
		}
	}
	for _, x := range r.Exemptions() {
		if x.Path == g.Path && x.API == a.Name && x.In(ix.Env) && x.Replacement.Set() && c.covers(x, a) {
			entry(x.Group, x.Replacement.V)
		}
	}
	if a.Plans.Node != nil {
		c.version(resolve.RateLimitName, model.ValidVersion)
	}
}

// covers reports whether an exemption covers a shown route of the API.
func (c *apiConcerns) covers(x *resolve.Exemption, a *model.API) bool {
	if x.OnRoute(nil) {
		return true
	}
	for i, route := range a.Routes.V {
		if (c.routes == nil || c.routes[i]) && x.OnRoute(route) {
			return true
		}
	}
	return false
}

// define adds the definitions that a reference names: the version to which
// it resolves or, for one without a version, every one if bare is allowed.
func (c *apiConcerns) define(ref string, bare bool) {
	r, ok := model.ParseDefinitionRef(ref)
	switch {
	case !ok || r.Prefixed:
	case r.Form != model.FormName:
		c.version(r.Name, r.Matches)
	case bare:
		for _, v := range c.versions[r.Name] {
			c.add(r.Name, v)
		}
	}
}

// version adds the highest version of a definition that matches, also one
// that the load stage leaves out. Without one, a version of another form
// counts, because it may be the one that is meant.
func (c *apiConcerns) version(name string, matches func(string) bool) {
	best := ""
	for _, v := range c.versions[name] {
		if model.ValidVersion(v) && matches(v) && (best == "" || model.CompareVersions(v, best) > 0) {
			best = v
		}
	}
	for _, v := range c.versions[name] {
		if v == best || best == "" && !model.ValidVersion(v) {
			c.add(name, v)
		}
	}
}

func (c *apiConcerns) add(name, version string) {
	if c.definitions[name] == nil {
		c.definitions[name] = map[string]bool{}
	}
	c.definitions[name][version] = true
}

// policy adds the named policy that an entry in a group uses, or on the
// platform with from nil, and the definition that it names.
func (c *apiConcerns) policy(ix *index.Index, from *model.Group, name string) {
	path, ok := "", from != nil
	if ok {
		path = from.Path
	}
	for ; ok; path, ok = model.ParentGroup(path) {
		g := ix.Groups[path]
		if g == nil || g.Policies.V[name] == nil {
			continue
		}
		c.policies[memberKey{group: path, name: name}] = true
		c.define(g.Policies.V[name].Ref.V, false)
		return
	}
	c.policies[memberKey{platform: true, name: name}] = true
	if p := ix.Policies[name]; p != nil {
		c.define(p.Spec.Ref.V, false)
	}
}

// contract reports whether a Contract is one for the API that can apply in a
// shown environment. One whose api cannot be read could be.
func (c *apiConcerns) contract(r *load.Resource) bool {
	api, ok := field(r, "spec", "api").Text()
	return (!ok || api == c.group+":"+c.api) && c.applies(field(r, "spec", "environments"))
}

// exemption reports whether an exemption is one for the API that can apply
// in a shown environment, read as it is written: of the platform, or of a
// group on the group path of the API. value returns a field of it.
func (c *apiConcerns) exemption(group string, platform bool, value func(...string) *source.Node) bool {
	if value("rule") != nil || !c.applies(value("environments")) {
		return false
	}
	api, ok := value("scope", "api").Text()
	if !ok || strings.Contains(api, "*") {
		return true
	}
	if !platform && !strings.Contains(api, ":") {
		return group == c.group && api == c.api
	}
	g, name, ok := model.ParseReference(api)
	return !ok || g == c.group && name == c.api
}

// groupExemption reads an exemption of a group in each shown environment,
// where the override may set a field anew.
func (c *apiConcerns) groupExemption(group, name string) bool {
	in := func(kind model.Kind, env string) *load.Resource {
		for _, r := range c.built.Loaded.Resources {
			if !r.Replaced && !r.Left && r.Known && r.HasID && r.Kind == kind && r.Group == group && r.ID.Environment == env {
				return r
			}
		}
		return nil
	}
	base := in(model.KindGroup, "")
	for env := range c.shown {
		over := in(model.KindGroupOverride, env)
		value := func(path ...string) *source.Node {
			path = append([]string{"spec", "exemptions", name}, path...)
			if over != nil {
				if n := field(over, path...); n != nil {
					return n
				}
			}
			if base == nil {
				return nil
			}
			return field(base, path...)
		}
		if c.exemption(group, false, value) {
			return true
		}
	}
	return false
}

// counts reports whether a finding at a place counts.
func (c *apiConcerns) counts(p place, x seen) bool {
	if p.file != nil {
		return c.holds(p.file)
	}
	r := p.res
	if !r.Known || !r.HasID {
		return c.unread(r)
	}
	switch r.Kind {
	case model.KindGroup, model.KindGroupOverride:
		if r.Kind == model.KindGroupOverride && !c.maybe(r.ID.Environment) {
			return false
		}
		return model.Within(c.group, r.Group) && c.inGroup(r.Group, p.at, x) || c.client(p, x.Code)
	case model.KindContract:
		return c.contract(r)
	case model.KindEnvironment:
		return c.shown[r.ID.Name]
	case model.KindLabelDefinition:
		return true
	case model.KindPolicyBinding:
		return c.bindings[memberKey{platform: true, name: r.ID.Name}] || c.chains && c.built.Base.Binding(nil, r.ID.Name) == index.Unknown
	case model.KindExemption:
		return c.exemption("", true, func(path ...string) *source.Node { return field(r, append([]string{"spec"}, path...)...) })
	case model.KindPolicyDefinition:
		return c.definitions[r.ID.Name][r.ID.Version]
	case model.KindPolicy:
		return c.policies[memberKey{platform: true, name: r.ID.Name}]
	}
	return false
}

// inGroup reports whether a place in a group on the group path, or in an
// override of it, counts.
func (c *apiConcerns) inGroup(group string, at []string, x seen) bool {
	if len(at) < 3 || at[0] != "spec" {
		return !has(at, "spec", "clients")
	}
	name := at[2]
	switch at[1] {
	case "clients", "rulesets":
		return false
	case "apis":
		return group == c.group && name == c.api && c.inRoutes(at[3:], x)
	case "policies":
		return c.policies[memberKey{group: group, name: name}]
	case "policyBindings":
		return c.bindings[memberKey{group: group, name: name}]
	case "exemptions":
		return c.groupExemption(group, name)
	}
	return true
}

// inRoutes reports whether a place in the API lies outside the routes that
// are not shown. A route with the path of an earlier one counts if either of
// them is shown.
func (c *apiConcerns) inRoutes(at []string, x seen) bool {
	if c.routes == nil || len(at) < 2 || at[0] != "routes" {
		return true
	}
	i, err := strconv.Atoi(at[1])
	if err != nil || c.routes[i] {
		return true
	}
	if x.Code != codeAPIRouteDuplicate {
		return false
	}
	for _, ix := range c.built.Variants() {
		if ix.Base != x.base || !x.base && !slices.Contains(x.envs, ix.Env) {
			continue
		}
		if g := ix.Groups[c.group]; g != nil && g.APIs.V[c.api] != nil {
			if routes := g.APIs.V[c.api].Routes.V; i < len(routes) && c.routes[duplicated(routes, i)] {
				return true
			}
		}
	}
	return false
}

// client reports whether a finding in a group, or in an override of it, is
// about the client of a contract of the API, or leaves it out.
func (c *apiConcerns) client(p place, code finding.Code) bool {
	names := c.clients[p.res.Group]
	switch {
	case names == nil:
		return false
	case code == merge.CodeEnvironment:
		return true
	case p.res.Kind == model.KindGroupOverride && !c.shown[p.res.ID.Environment]:
		return false
	case has(p.at, "spec", "clients") && len(p.at) > 2:
		return names[p.at[2]]
	}
	return has(p.at, "spec") && (len(p.at) == 1 || len(p.at) == 2 && p.at[1] == "clients") || leavesOut(p, code)
}

// within reports whether a group in the subtree of another one counts: the
// group of the API or one above it, or the group of a client.
func (c *apiConcerns) within(bound string) bool {
	if model.Within(c.group, bound) {
		return true
	}
	for g := range c.clients {
		if model.Within(g, bound) {
			return true
		}
	}
	return false
}

// holds reports whether a file that cannot be read could hold something that
// counts.
func (c *apiConcerns) holds(f *load.File) bool { return holdsGroup(f, c.within) }

// unread reports whether a document whose kind or identity cannot be read
// could hold something that counts. What can be read limits it.
func (c *apiConcerns) unread(r *load.Resource) bool {
	if !r.Known {
		return c.holds(r.File)
	}
	platform := holdsPlatform(r.File)
	switch r.Kind {
	case model.KindGroup:
		return c.holds(r.File)
	case model.KindGroupOverride:
		if env, ok := field(r, "metadata", "environment").Text(); ok && !c.maybe(env) {
			return false
		}
		if !r.HasGroup {
			return c.holds(r.File)
		}
		return (model.Within(c.group, r.Group) || c.clients[r.Group] != nil) && holdsGroup(r.File, func(bound string) bool { return model.Within(r.Group, bound) })
	case model.KindContract:
		return c.contract(r) && holdsGroup(r.File, func(bound string) bool { return model.Within(c.group, bound) })
	case model.KindEnvironment, model.KindLabelDefinition:
		return platform
	case model.KindPolicyDefinition:
		name, ok := field(r, "metadata", "name").Text()
		return platform && c.chains && (!ok || c.definitions[name] != nil)
	case model.KindPolicy:
		return platform && c.chains
	case model.KindPolicyBinding:
		return platform && c.chains && c.applies(field(r, "spec", "environments"))
	case model.KindExemption:
		return platform && c.exemption("", true, func(path ...string) *source.Node { return field(r, append([]string{"spec"}, path...)...) })
	}
	return false
}

// bindingCode reports whether an error with the code can change which APIs a
// binding matches.
func bindingCode(code finding.Code) bool {
	for _, prefix := range []string{"LOAD_", "SOURCE_", "OVERRIDE_", "LABEL_", "SELECTOR_"} {
		if strings.HasPrefix(string(code), prefix) {
			return true
		}
	}
	return code == schema.CodeSchema || code == load.CodeGroupMissing || code == codeAPIEnvironment
}

// bindingConcerns decides which findings count for the APIs that a binding
// matches.
type bindingConcerns struct {
	explained
	binding memberKey
}

func (c *bindingConcerns) counts(p place, x seen) bool {
	inBinding := func(at []string) bool {
		return bindingCode(x.Code) || x.Code == codeRefNotFound && has(at, "environments")
	}
	if p.file != nil {
		return bindingCode(x.Code) && holdsGroup(p.file, c.within)
	}
	r := p.res
	if !r.Known || !r.HasID {
		return bindingCode(x.Code) && c.unread(r)
	}
	switch r.Kind {
	case model.KindPolicyBinding:
		return c.binding == memberKey{platform: true, name: r.ID.Name} && inBinding(p.at[min(1, len(p.at)):])
	case model.KindLabelDefinition:
		return bindingCode(x.Code)
	case model.KindEnvironment:
		_, used := c.built.Base.Environments[r.ID.Name]
		return c.shown[r.ID.Name] && !used && leavesOut(p, x.Code)
	case model.KindGroup, model.KindGroupOverride:
		if r.Kind == model.KindGroupOverride && !c.maybe(r.ID.Environment) {
			return false
		}
		if !c.binding.platform && r.Group == c.binding.group {
			if own := []string{"spec", "policyBindings", c.binding.name}; has(p.at, own...) {
				return inBinding(p.at[len(own):])
			}
		}
		return bindingCode(x.Code) && (c.reaches(r.Group) && !inPart(p.at) || c.above(p, x.Code))
	}
	return false
}

// reaches reports whether the binding applies to the APIs of a group.
func (c *bindingConcerns) reaches(group string) bool {
	return c.binding.platform || model.Within(group, c.binding.group)
}

// inPart reports whether a place in a group lies in a part whose errors
// leave the labels and environments of the APIs alone.
func inPart(at []string) bool {
	if len(at) < 3 || at[0] != "spec" {
		return false
	}
	switch at[1] {
	case "clients", "policies", "policyBindings", "exemptions", "rulesets":
		return true
	case "apis":
		return len(at) >= 5 && slices.Contains([]string{"plans", "routes", "policies"}, at[3])
	}
	return false
}

// above reports whether a finding in a group above that of the binding, or
// in an override of it for a shown environment, leaves the group of the
// binding unresolved.
func (c *bindingConcerns) above(p place, code finding.Code) bool {
	group := p.res.Group
	if c.binding.platform || group == c.binding.group || !model.Within(c.binding.group, group) {
		return false
	}
	if p.res.Kind == model.KindGroup {
		g, st := c.built.Base.Group(group)
		return code == load.CodeGroupMissing || leavesOut(p, code) && st != index.Found || holdsAPIs(p.at) && st == index.Found && g.APIs.Unknown
	}
	return slices.ContainsFunc(c.variants(), func(ix *index.Index) bool {
		if ix.Env != p.res.ID.Environment {
			return false
		}
		g := ix.Groups[group]
		return leavesOut(p, code) && ix.OverrideLeftOut(group) || holdsAPIs(p.at) && g != nil && g.APIs.Unknown
	})
}

// holdsAPIs reports whether a location in a group is that of its APIs or of
// what holds them.
func holdsAPIs(at []string) bool {
	return slices.Equal(at, []string{"spec"}) || slices.Equal(at, []string{"spec", "apis"})
}

// within reports whether the subtree of a group holds a group in the reach
// of the binding or above its group.
func (c *bindingConcerns) within(bound string) bool {
	return c.reaches(bound) || model.Within(c.binding.group, bound)
}

func (c *bindingConcerns) unread(r *load.Resource) bool {
	switch {
	case !r.Known || r.Kind == model.KindGroup:
		return holdsGroup(r.File, c.within)
	case r.Kind == model.KindGroupOverride:
		if env, ok := field(r, "metadata", "environment").Text(); ok && !c.maybe(env) {
			return false
		}
		if !r.HasGroup {
			return holdsGroup(r.File, c.within)
		}
		return c.within(r.Group) && holdsGroup(r.File, func(bound string) bool { return model.Within(r.Group, bound) })
	case r.Kind == model.KindLabelDefinition:
		return holdsPlatform(r.File)
	case r.Kind == model.KindPolicyBinding:
		return c.binding.platform && holdsPlatform(r.File)
	}
	return false
}
