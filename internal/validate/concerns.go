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
// stage leaves out the whole document it lies in, whose kind is known.
func leavesOut(p place, code finding.Code) bool {
	switch code {
	case load.CodeSourceKind, load.CodeSourceGroup, load.CodeLoadDuplicate:
		return true
	}
	return code == schema.CodeSchema && has(p.at, "apiVersion")
}

// field returns a value of a document as it is written, given the keys that
// lead to it, nil if there is none.
func field(r *load.Resource, path ...string) *source.Node {
	n := r.Doc.Root
	for _, key := range path {
		if n.Kind != source.Mapping {
			return nil
		}
		if _, n, _ = n.At([]string{key}); n == nil {
			return nil
		}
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
	// routes holds the indexes of the shown routes for each list of routes
	// that is used, by its position; empty if every route is shown.
	routes map[finding.Position]map[int]bool
	// clients are the clients of the contracts of the API, by group.
	clients map[string]map[string]bool
	// chains is true if the API is resolved in a shown environment. Only then
	// do the bindings, policies and definitions below count.
	chains   bool
	bindings map[memberKey]bool
	// policies are the named policies that count, with the environments in
	// which a chain uses them.
	policies map[memberKey]map[string]bool
	// definitions are the versions that count, by the names that an entry or
	// an item of a binding refers to.
	definitions map[string]map[string]bool
	// versions are those of each definition name, used or left out.
	versions map[string][]string
}

// newAPIConcerns collects what an API is resolved from. chosen returns the
// route that the request uses, nil for the default route; it is nil if every
// route is shown.
func newAPIConcerns(e explained, a *analysis, group, api string, chosen func(*model.API) *model.Route) *apiConcerns {
	c := &apiConcerns{
		explained: e, group: group, api: api, routes: map[finding.Position]map[int]bool{}, clients: map[string]map[string]bool{},
		bindings: map[memberKey]bool{}, policies: map[memberKey]map[string]bool{},
		definitions: map[string]map[string]bool{}, versions: map[string][]string{},
	}
	for _, r := range e.built.Loaded.Resources {
		if r.Replaced || !r.HasID {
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
		routes := x.Routes.V
		if chosen != nil {
			routes = c.show(x, chosen(x))
		}
		if !ix.Base && resolve.Resolvable(ix, g, x) {
			c.chains = true
			c.collect(ix, a.resolved.resolvers[ix.Env], g, x, routes)
		}
	}
	return c
}

// show adds the route that a request uses, nil for the default route, and
// those that a SCHEMA finding leaves out, because the request might use them.
// It returns them. An override can leave out the API and with it all routes in
// one environment only, so a list shows what it does in any of them.
func (c *apiConcerns) show(a *model.API, route *model.Route) []*model.Route {
	if a.Routes.Node == nil {
		return nil
	}
	list := pos(a.Routes.Node)
	if c.routes[list] == nil {
		c.routes[list] = map[int]bool{}
	}
	var out []*model.Route
	for i, r := range a.Routes.V {
		if r.Unknown || r == route {
			c.routes[list][i] = true
			out = append(out, r)
		}
	}
	return out
}

// collect adds what the shown route chains of an API, that of the default
// route and those of routes, are built from in an environment, before
// exemptions and drop leave anything out.
func (c *apiConcerns) collect(ix *index.Index, r *resolve.Resolver, g *model.Group, a *model.API, routes []*model.Route) {
	entry := func(from *model.Group, e *model.Entry) {
		c.define(e.Ref.V, false)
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
		for _, d := range b.Forbid.V.Definitions.V {
			c.define(d.V, true)
		}
		for _, p := range b.Place.V {
			c.define(p.Ref.V, true)
		}
	}
	entries(g, a.Policies.V)
	for _, route := range routes {
		entries(g, route.Policies.V)
	}
	for _, x := range r.Exemptions() {
		if x.Path == g.Path && x.API == a.Name && !x.Outside() && x.In(ix.Env) && x.Replacement.Set() &&
			(x.OnRoute(nil) || slices.ContainsFunc(routes, x.OnRoute)) {
			entry(x.Group, x.Replacement.V)
		}
	}
	if len(a.Plans.V) > 0 {
		c.version(index.RateLimitName, model.ValidVersion)
	}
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
		c.version(r.Name, nil)
	}
}

// version adds the highest version of a definition that matches, also one
// that the load stage leaves out. Without one, a version of another form
// counts, because it may be the one that is meant. With matches nil, every
// version does.
func (c *apiConcerns) version(name string, matches func(string) bool) {
	best := ""
	for _, v := range c.versions[name] {
		if matches != nil && model.ValidVersion(v) && matches(v) && model.CompareVersions(v, best) > 0 {
			best = v
		}
	}
	if c.definitions[name] == nil {
		c.definitions[name] = map[string]bool{}
	}
	for _, v := range c.versions[name] {
		if matches == nil || v == best || best == "" && !model.ValidVersion(v) {
			c.definitions[name][v] = true
		}
	}
}

// policy adds the named policy that an entry in a group uses, or on the
// platform with from nil, in an environment, and the definition that it names.
func (c *apiConcerns) policy(ix *index.Index, from *model.Group, name string) {
	add := func(k memberKey) {
		if c.policies[k] == nil {
			c.policies[k] = map[string]bool{}
		}
		c.policies[k][ix.Env] = true
	}
	path, ok := "", from != nil
	if ok {
		path = from.Path
	}
	for ; ok; path, ok = model.ParentGroup(path) {
		g := ix.Groups[path]
		if g == nil || g.Policies.V[name] == nil {
			continue
		}
		add(memberKey{group: path, name: name})
		c.define(g.Policies.V[name].Ref.V, false)
		return
	}
	add(memberKey{platform: true, name: name})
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
// in a shown environment, read as it is written at a place in a resource:
// one of the platform, or of a group on the group path of the API.
func (c *apiConcerns) exemption(r *load.Resource, at ...string) bool {
	value := func(path ...string) *source.Node { return field(r, slices.Concat(at, path)...) }
	if value("rule") != nil || !c.applies(value("environments")) {
		return false
	}
	api, ok := value("scope", "api").Text()
	if !ok || strings.Contains(api, "*") {
		return true
	}
	if r.HasGroup && !strings.Contains(api, ":") {
		return r.Group == c.group && api == c.api
	}
	g, name, ok := model.ParseReference(api)
	return !ok || g == c.group && name == c.api
}

// used returns the resource that is used in place of a copy that the load
// stage leaves out, and r itself if there is none.
func (e explained) used(r *load.Resource) *load.Resource {
	for _, o := range e.built.Loaded.Resources {
		if r.Left && !o.Left && !o.Replaced && o.HasID && o.ID == r.ID {
			return o
		}
	}
	return r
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
		return model.Within(c.group, r.Group) && c.inGroup(r, p.at, x) || c.client(p, x.Code)
	case model.KindContract:
		return c.contract(c.used(r))
	case model.KindEnvironment:
		return c.shown[r.ID.Name]
	case model.KindLabelDefinition:
		return true
	case model.KindPolicyBinding:
		return c.bindings[memberKey{platform: true, name: r.ID.Name}] || c.chains && c.built.Base.Binding(nil, r.ID.Name) == index.Unknown
	case model.KindExemption:
		return c.exemption(c.used(r), "spec")
	case model.KindPolicyDefinition:
		return c.definitions[r.ID.Name][r.ID.Version]
	case model.KindPolicy:
		return c.policies[memberKey{platform: true, name: r.ID.Name}] != nil
	}
	return false
}

// inGroup reports whether a place in a group on the group path, or in an
// override of it, counts.
func (c *apiConcerns) inGroup(r *load.Resource, at []string, x seen) bool {
	if len(at) < 3 || at[0] != "spec" {
		return !has(at, "spec", "clients")
	}
	name := at[2]
	switch at[1] {
	case "clients", "rulesets":
		return false
	case "apis":
		return r.Group == c.group && name == c.api && c.inRoutes(r, at[3:], x) && !ofLifecycle(at[3:], x.Code)
	case "policies":
		// What an override changes applies in its environment only.
		envs := c.policies[memberKey{group: r.Group, name: name}]
		return envs != nil && (r.Kind == model.KindGroup || !c.shown[r.ID.Environment] || envs[r.ID.Environment])
	case "policyBindings":
		return c.bindings[memberKey{group: r.Group, name: name}]
	}
	return c.exemption(r, at[:3]...)
}

// ofLifecycle reports whether an error at a place in an API is one of spec
// 008, which only gwr validate lists: the dates or the successor.
func ofLifecycle(at []string, code finding.Code) bool {
	return has(at, "lifecycle") && (code == codeAPILifecycleDates || code == codeRefNotFound)
}

// inRoutes reports whether a place in the API lies outside the routes that
// are not shown. A route with the path of an earlier one counts if either of
// them is shown. Of a document that is not used, every route is, because it
// is not known which one the request would use.
func (c *apiConcerns) inRoutes(r *load.Resource, at []string, x seen) bool {
	if len(at) < 2 || at[0] != "routes" {
		return true
	}
	list := pos(field(r, "spec", "apis", c.api, "routes"))
	i, err := strconv.Atoi(at[1])
	if err != nil || c.routes[list] == nil || c.routes[list][i] {
		return true
	}
	return x.Code == codeAPIRouteDuplicate && slices.ContainsFunc(c.built.Variants(), func(ix *index.Index) bool {
		g := ix.Groups[c.group]
		if g == nil || g.APIs.V[c.api] == nil {
			return false
		}
		routes := g.APIs.V[c.api].Routes
		return routes.Node != nil && pos(routes.Node) == list && c.routes[list][duplicated(routes.V, i)]
	})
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
	return code == schema.CodeSchema && (slices.Equal(p.at, []string{"spec"}) || slices.Equal(p.at, []string{"spec", "clients"})) || leavesOut(p, code)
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
		return platform && c.chains
	case model.KindExemption:
		return platform && c.exemption(r, "spec")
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
		inGroup := r.Kind == model.KindGroup || r.Kind == model.KindGroupOverride
		return bindingCode(x.Code) && c.unread(r) && !(inGroup && inPart(p.at))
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
	if len(at) < 3 || at[0] != "spec" || at[1] != "apis" {
		return len(at) >= 3 && at[0] == "spec"
	}
	return len(at) >= 5 && slices.Contains([]string{"plans", "routes", "policies"}, at[3])
}

// above reports whether a finding in a group above that of the binding, or
// in an override of it for a shown environment, leaves the group of the
// binding unresolved.
func (c *bindingConcerns) above(p place, code finding.Code) bool {
	group := p.res.Group
	if !model.Within(c.binding.group, group) {
		return false
	}
	// lost reports whether a finding at the APIs of the group or at what holds
	// them leaves these out.
	lost := func(g *model.Group) bool {
		return (slices.Equal(p.at, []string{"spec"}) || slices.Equal(p.at, []string{"spec", "apis"})) && g != nil && g.APIs.Unknown
	}
	if p.res.Kind == model.KindGroup {
		g, st := c.built.Base.Group(group)
		return code == load.CodeGroupMissing || leavesOut(p, code) && st != index.Found || lost(g)
	}
	ix := variant(c.built, p.res.ID.Environment)
	return ix != nil && (leavesOut(p, code) && ix.OverrideLeftOut(group) || lost(ix.Groups[group]))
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
		return c.reaches(r.Group) && holdsGroup(r.File, func(bound string) bool { return model.Within(r.Group, bound) })
	case r.Kind == model.KindLabelDefinition:
		return holdsPlatform(r.File)
	case r.Kind == model.KindPolicyBinding:
		return c.binding.platform && holdsPlatform(r.File)
	}
	return false
}
