package validate

import (
	"maps"
	"path"
	"path/filepath"
	"strings"

	"github.com/andreaseri/gatewright/internal/changed"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// selection adds to a scope what the lines of --changed-files select (spec
// 001, Scope and context, --changed-files).
type selection struct {
	s      *scope
	loaded *load.Result
	built  *index.Built
	files  *files
	// contractsOf holds the units of the contracts whose client or api, in
	// the form <group-path>:<name>, names a group, by that group path.
	contractsOf map[string][]finding.Unit
	// definitions holds the definition names that groups and platform
	// resources reference.
	definitions references
	// contracts holds the contracts of the base by their unit key.
	contracts map[string]*model.Contract
	// rateLimited are the units of the contracts with overrides, which
	// reference gwr-rate-limit.
	rateLimited []finding.Unit
}

// selectChanged adds the scope that lines select. dir is the working
// directory the lines are relative to.
func (s *scope) selectChanged(lines []changed.Line, dir string, b *index.Built, f *files) {
	sel := &selection{
		s:           s,
		loaded:      b.Loaded,
		built:       b,
		files:       f,
		contractsOf: map[string][]finding.Unit{},
		contracts:   map[string]*model.Contract{},
	}
	sel.definitions = referencedDefinitions(walkDocs(b))
	// The contracts as written, also those the load stage leaves out, read
	// as masking reads them (Referencing contracts, Referencing a
	// definition). One in a file that LOAD_YAML leaves out states no
	// identity and has the unit of its file.
	for _, d := range walkDocs(b) {
		if d.kind != model.KindContract {
			continue
		}
		u := d.file.Unit()
		if d.res != nil {
			u = d.res.Unit()
		}
		spec := d.root.Get("spec")
		for _, field := range []string{"client", "api"} {
			text, _ := scalar(spec.Get(field))
			if g, _, ok := model.ParseReference(text); ok {
				sel.contractsOf[g] = append(sel.contractsOf[g], u)
			}
		}
		if spec.Get("overrides") != nil {
			sel.rateLimited = append(sel.rateLimited, u)
		}
	}
	for _, c := range b.Base.Contracts {
		if len(c.Units) > 0 {
			sel.contracts[c.Units[0].Key] = c
		}
	}
	for _, l := range lines {
		sel.line(l.Path, dir)
	}
}

// line adds what one line selects. An absolute path selects nothing.
func (sel *selection) line(p, dir string) {
	if strings.HasPrefix(p, "/") {
		return
	}
	trailing := strings.HasSuffix(p, "/")
	abs := filepath.Join(dir, filepath.FromSlash(path.Clean(p)))
	loc := sel.loaded.Locate(abs, trailing)
	switch loc.Where {
	case load.Outside:
	case load.Skipped, load.Special:
		sel.namers(loc.Spellings, nil)
	case load.Missing, load.Directory:
		for _, in := range loc.Inputs {
			sel.deleted(in)
		}
	case load.Regular:
		if loc.File == nil {
			sel.namers(loc.Spellings, nil)
			return
		}
		sel.file(loc.File)
	}
}

// file adds what a listed file of the inventory selects: the rows of its
// resources, or of the documents that use it as a data file, and the file
// itself. A value that names the file's path but does not use it, such as
// one in another letter case, selects nothing through it.
func (sel *selection) file(f *load.File) {
	used := sel.files.used[f]
	named := sel.namers(nil, f)
	resourceFile := f.Resource || f.Unparsable && (!f.Syntax || !used)
	if !resourceFile {
		if named || used || f.YAMLData() {
			sel.unit(f.Unit(), allEnvs())
		}
		return
	}
	sel.unit(f.Unit(), allEnvs())
	readable := false
	if !f.Unparsable {
		for _, r := range sel.loaded.Resources {
			if r.File != f || !r.Known || !r.HasID {
				continue
			}
			readable = true
			sel.resource(r)
		}
	}
	if !readable && f.Input != nil {
		sel.deleted(f.Input)
	}
}

// resource adds the row of a listed resource file for one of its resources.
func (sel *selection) resource(r *load.Resource) {
	s := sel.s
	u := r.Unit()
	switch r.ID.Kind {
	case model.KindGroup:
		sel.group(u.Group, allEnvs())
	case model.KindGroupOverride:
		sel.group(u.Group, envsOf(r.ID.Environment))
	case model.KindContract:
		sel.unit(u, sel.contractEnvs(u))
	case model.KindEnvironment:
		e := envsOf(r.ID.Name)
		addTo(s.platform, keyOfUnit(u), e)
		sel.gateways(nil, e)
		sel.allGroups(e)
	case model.KindGatewayOverride:
		e := allEnvs()
		if r.ID.HasEnvironment {
			e = envsOf(r.ID.Environment)
		}
		sel.gateways(&r.ID.Gateway, e)
		sel.allGroups(e)
	case model.KindPolicyDefinition:
		addTo(s.platform, keyOfUnit(u), allEnvs())
		sel.gateways(nil, allEnvs())
		sel.serviceEnvironments()
		for g, names := range sel.definitions.groups {
			if names[r.ID.Name] {
				addTo(s.exact, g, allEnvs())
			}
		}
		for g, names := range sel.definitions.bindings {
			if names[r.ID.Name] { // the APIs of its subgroups inherit them
				addTo(s.subtree, g, allEnvs())
			}
		}
		for u, names := range sel.definitions.units {
			switch {
			case !names[r.ID.Name]:
			case u.Kind == finding.UnitPlatform:
				sel.platform(u)
			default:
				sel.document(u, allEnvs())
			}
		}
		if r.ID.Name == rateLimitName {
			for _, c := range sel.rateLimited {
				sel.document(c, sel.contractEnvs(c))
			}
		}
	case model.KindGateway:
		sel.gateways(&r.ID.Name, allEnvs())
		sel.allGroups(allEnvs())
	default:
		sel.platform(u)
	}
}

// gateways selects the Gateway of a name, or every one if name is nil, with
// its overrides, also overrides whose Gateway is not among the inputs.
func (sel *selection) gateways(name *string, e envSet) {
	for _, r := range sel.loaded.Resources {
		if !r.HasID {
			continue
		}
		of := r.ID.Name
		switch r.Kind {
		case model.KindGateway:
		case model.KindGatewayOverride:
			of = r.ID.Gateway
		default:
			continue
		}
		if name == nil || of == *name {
			addTo(sel.s.platform, keyOfUnit(r.Unit()), e)
		}
	}
}

// serviceEnvironments selects every Environment with services: the definitions
// decide which of them is used.
func (sel *selection) serviceEnvironments() {
	for _, r := range sel.loaded.Resources {
		if r.HasID && r.Kind == model.KindEnvironment && r.Doc.Root.Get("spec").Get("services") != nil {
			addTo(sel.s.platform, keyOfUnit(r.Unit()), envsOf(r.ID.Name))
		}
	}
}

// platform selects a platform resource with all groups.
func (sel *selection) platform(u finding.Unit) {
	addTo(sel.s.platform, keyOfUnit(u), allEnvs())
	sel.allGroups(allEnvs())
}

// group selects a group, its subgroups and the contracts that reference
// one of their clients or APIs.
func (sel *selection) group(g string, e envSet) {
	addTo(sel.s.subtree, g, e)
	for ref, units := range sel.contractsOf {
		if model.Within(ref, g) {
			for _, u := range units {
				sel.document(u, e)
			}
		}
	}
}

// document selects the unit of a document: a contract, or for one whose
// identity cannot be read the unit of its file, which in a bound source is
// the group of the source without its subgroups (Data files).
func (sel *selection) document(u finding.Unit, e envSet) {
	sel.unit(u, e)
	if u.Kind == finding.UnitFile && u.Grouped {
		addTo(sel.s.exact, u.Group, e)
	}
}

// unit selects a contract or the unit of a file.
func (sel *selection) unit(u finding.Unit, e envSet) {
	switch u.Kind {
	case finding.UnitContract:
		addTo(sel.s.contracts, u.Key, e)
	case finding.UnitFile:
		addTo(sel.s.fileUnits, u.Key, e)
	}
}

func (sel *selection) allGroups(e envSet) {
	if sel.s.allGroups == nil {
		sel.s.allGroups = &envSet{}
	}
	sel.s.allGroups.add(e)
}

// deleted adds what a path that does not exist selects below an input:
// the group of a bound source with its subgroups and their contracts;
// below another input all groups and the files of that input, and below a
// platform input every platform resource as well.
func (sel *selection) deleted(in *load.Input) {
	if in.Group != "" {
		sel.group(in.Group, allEnvs())
		return
	}
	sel.allGroups(allEnvs())
	for _, f := range sel.loaded.Files {
		if f.Input == in {
			sel.unit(f.Unit(), allEnvs())
		}
	}
	if in.Platform {
		if sel.s.allPlatform == nil {
			sel.s.allPlatform = &envSet{}
		}
		sel.s.allPlatform.add(allEnvs())
	}
}

// namers adds the rows of the documents that name a file, directly or
// through documents, by its file of the inventory or its absolute path in
// any of its spellings, and reports whether there is one. A piped resource
// names none.
func (sel *selection) namers(spellings []string, f *load.File) bool {
	var docs []walkDoc
	for _, sp := range spellings {
		for _, d := range sel.files.namedAt[sp] {
			docs = appendDoc(docs, d)
		}
	}
	if f != nil {
		for _, d := range sel.files.namedBy[f] {
			docs = appendDoc(docs, d)
		}
	}
	for _, d := range docs {
		sel.namer(d)
	}
	return len(docs) > 0
}

// namer adds the row of a document that names a used data file: its group
// without subgroups, its contract, or a platform resource with all groups;
// a document whose identity cannot be read selects the unit of its file.
func (sel *selection) namer(d walkDoc) {
	r := d.res
	if r == nil || !r.Known || !r.HasID {
		sel.document(d.file.Unit(), allEnvs())
		return
	}
	u := r.Unit()
	if r.Kind == model.KindGateway {
		sel.resource(r)
		return
	}
	switch u.Kind {
	case finding.UnitGroup:
		addTo(sel.s.exact, u.Group, allEnvs())
	case finding.UnitContract:
		sel.unit(u, allEnvs())
	default:
		sel.platform(u)
	}
}

// contractEnvs returns the environments in which a contract applies: those
// its environments names that exist or, without a list, those in which its
// API exists; every environment if either list is unknown or the API does
// not exist (spec 001, --changed-files, All of the contract).
func (sel *selection) contractEnvs(u finding.Unit) envSet {
	c := sel.contracts[u.Key]
	if c == nil {
		return allEnvs()
	}
	existing := sel.s.existing
	names := func(list model.Value[[]model.Value[string]]) envSet {
		e := envsOf()
		for _, n := range list.V {
			if existing[n.V] {
				e.names[n.V] = true
			}
		}
		return e
	}
	switch {
	case c.Environments.Unknown:
		return allEnvs()
	case c.Environments.Node != nil:
		return names(c.Environments)
	}
	api, status := sel.built.Base.API(c.API.V)
	switch {
	case !c.API.Set() || status != index.Found || api.Environments.Unknown || api.Environments.Node == nil:
		return allEnvs()
	}
	return names(api.Environments)
}

// references are the definition names that resources reference as written.
type references struct {
	// groups are those of each group, by its path, and bindings those that
	// its policyBindings reference.
	groups, bindings map[string]map[string]bool
	// units are those of each platform resource, and of documents whose
	// identity cannot be read, by the unit of their file.
	units map[finding.Unit]map[string]bool
}

// referencedDefinitions returns the definition names that each group, in its
// Group and its GroupOverrides, and each platform Policy, PolicyBinding and
// Exemption references as written, also in a document that the load stage
// leaves out: every ref of an entry, oneOf, forbid.definitions and
// place[].ref of a binding, ref and replacement of an exemption, the
// definitions of the named policies an entry uses, in the group, the groups
// above it and the platform, and gwr-rate-limit for plans. A document whose
// identity cannot be read references for the unit of its file; the named
// policies it uses are looked up from the group its metadata states, or
// among the platform's only (spec 001, --changed-files, Referencing a
// definition).
func referencedDefinitions(docs []walkDoc) references {
	// A referrer is a group, by its path, or a unit; group is where the
	// named policies it uses are looked up.
	type referrer struct {
		unit     finding.Unit
		byUnit   bool
		group    string
		hasGroup bool
		// binding is true for what the policyBindings of a group reference.
		binding bool
	}
	refs := map[referrer]map[string]bool{}
	uses := map[referrer]map[string]bool{}
	named := map[string]map[string][]string{}
	platform := map[string][]string{}
	add := func(m map[referrer]map[string]bool, r referrer, name string) {
		if m[r] == nil {
			m[r] = map[string]bool{}
		}
		m[r][name] = true
	}
	for _, d := range docs {
		spec := d.root.Get("spec")
		if d.res != nil && d.res.Replaced || spec == nil || spec.Kind != source.Mapping {
			continue // a replaced document has left the context
		}
		g := d.group.path
		r := referrer{group: g, hasGroup: d.group.ok}
		if d.res == nil || !d.res.Known || !d.res.HasID {
			r.unit, r.byUnit = d.file.Unit(), true
		}
		walk := func(r referrer) refWalk {
			return refWalk{
				ref: func(ref string) { add(refs, r, model.RefName(ref)) },
				use: func(name string) { add(uses, r, name) },
			}
		}
		switch d.kind {
		case model.KindPolicy, model.KindPolicyBinding, model.KindExemption:
			if !r.byUnit {
				r.unit, r.byUnit = d.res.Unit(), true
			}
			r.group, r.hasGroup = "", false
			w := walk(r)
			switch d.kind {
			case model.KindPolicy:
				w.refOf(spec)
				name, ok := scalar(d.root.Get("metadata").Get("name"))
				if ref, isRef := scalar(spec.Get("ref")); ok && isRef {
					platform[name] = append(platform[name], model.RefName(ref))
				}
			case model.KindPolicyBinding:
				w.binding(spec)
			default:
				w.exemption(spec)
			}
			continue
		case model.KindGroup, model.KindGroupOverride:
		default:
			continue
		}
		if !r.byUnit && !d.group.ok {
			continue
		}
		w := walk(r)
		each(spec.Get("apis"), func(_ string, api *source.Node) {
			w.entries(api.Get("policies"))
			if routes := api.Get("routes"); routes != nil && routes.Kind == source.Sequence {
				for _, rt := range routes.Content {
					w.entries(rt.Get("policies"))
				}
			}
			if plans := api.Get("plans"); plans != nil && plans.Kind == source.Mapping && len(plans.Content) > 0 {
				add(refs, r, rateLimitName)
			}
		})
		each(spec.Get("policies"), func(name string, e *source.Node) {
			w.entry(e)
			if ref, ok := scalar(e.Get("ref")); ok && d.group.ok {
				if named[g] == nil {
					named[g] = map[string][]string{}
				}
				named[g][name] = append(named[g][name], model.RefName(ref))
			}
		})
		inherited := r
		inherited.binding = true
		each(spec.Get("policyBindings"), func(_ string, b *source.Node) { walk(inherited).binding(b) })
		each(spec.Get("exemptions"), func(_ string, e *source.Node) { w.exemption(e) })
	}
	for r, names := range uses {
		for name := range names {
			if r.hasGroup {
				for above, policies := range named {
					if model.Within(r.group, above) {
						for _, def := range policies[name] {
							add(refs, r, def)
						}
					}
				}
			}
			for _, def := range platform[name] {
				add(refs, r, def)
			}
		}
	}
	out := references{groups: map[string]map[string]bool{}, bindings: map[string]map[string]bool{}, units: map[finding.Unit]map[string]bool{}}
	for r, names := range refs {
		if r.byUnit {
			addAll(out.units, r.unit, names)
			continue
		}
		addAll(out.groups, r.group, names)
		if r.binding {
			addAll(out.bindings, r.group, names)
		}
	}
	return out
}

func addAll[K comparable](m map[K]map[string]bool, k K, names map[string]bool) {
	if m[k] == nil {
		m[k] = map[string]bool{}
	}
	maps.Copy(m[k], names)
}

// refWalk reads the definition names of entries as written.
type refWalk struct {
	ref func(string)
	use func(string)
}

func (w refWalk) entries(n *source.Node) {
	if n = n.Resolved(); n != nil && n.Kind == source.Sequence {
		for _, e := range n.Content {
			w.entry(e)
		}
	}
}

// entry reads an entry's ref, its oneOf and the named policy it uses.
func (w refWalk) entry(e *source.Node) {
	if e == nil || e.Kind != source.Mapping {
		return
	}
	w.refOf(e)
	if name, ok := scalar(e.Get("policy")); ok {
		w.use(name)
	}
	if one := e.Get("oneOf").Resolved(); one != nil && one.Kind == source.Sequence {
		for _, o := range one.Content {
			if ref, ok := scalar(o); ok {
				w.ref(ref)
			} else {
				w.entry(o)
			}
		}
	}
}

// binding reads what a binding requires, forbids and places.
func (w refWalk) binding(b *source.Node) {
	w.entries(b.Get("require"))
	w.strings(b.Get("forbid").Get("definitions"))
	if place := b.Get("place"); place != nil && place.Kind == source.Sequence {
		for _, p := range place.Content {
			w.refOf(p)
		}
	}
}

// exemption reads the ref of an exemption and its replacement.
func (w refWalk) exemption(e *source.Node) {
	w.refOf(e)
	w.entry(e.Get("replacement"))
}

func (w refWalk) refOf(n *source.Node) {
	if ref, ok := scalar(n.Get("ref")); ok {
		w.ref(ref)
	}
}

func (w refWalk) strings(n *source.Node) {
	if n = n.Resolved(); n != nil && n.Kind == source.Sequence {
		for _, x := range n.Content {
			if ref, ok := scalar(x); ok {
				w.ref(ref)
			}
		}
	}
}

// scalar reads a value as masking does (spec 001, Messages and secrets):
// a scalar whatever its tag, and the scalar an alias names.
func scalar(n *source.Node) (string, bool) {
	if n = n.Resolved(); n != nil && n.Kind == source.Scalar {
		return n.Value, true
	}
	return "", false
}
