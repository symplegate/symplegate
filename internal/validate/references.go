package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// The codes of the rules on references (spec 001, References).
var (
	codeRefNotFound   = finding.Define("REF_NOT_FOUND", finding.Error, "A reference names something that does not exist, such as a group, an API, an environment or a policy definition.")
	codeRefCrossGroup = finding.Define("REF_CROSS_GROUP", finding.Error, "A reference reaches into another group with `<group-path>:<name>`, which only a contract and the scope of an exemption may do.")
	codeRefVersion    = finding.Define("REF_VERSION", finding.Error, "A reference asks for a version of a policy definition that does not exist.")
	codeRefForm       = finding.Define("REF_FORM", finding.Error, "A reference has a form that its field does not allow, such as a version where only a name may stand.")
)

// forms are the definition-reference forms a field allows (spec 001,
// Definition references), with what REF_FORM says otherwise.
type forms struct {
	allowed []model.DefinitionForm
	message string
}

var (
	versioned   = forms{[]model.DefinitionForm{model.FormMajor, model.FormExact}, "needs a version, name@MAJOR or name@MAJOR.MINOR.PATCH"}
	nameOnly    = forms{[]model.DefinitionForm{model.FormName}, "must be a definition name without version"}
	nameOrMajor = forms{[]model.DefinitionForm{model.FormName, model.FormMajor}, "must be name or name@MAJOR"}
)

// contractReferences checks the client and the API of every contract.
func contractReferences(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, c := range ix.Contracts {
		out = append(out, groupMember(ix, ctx, c.Client, c.Units, "client", index.Client)...)
		out = append(out, groupMember(ix, ctx, c.API, c.Units, "api", index.APIIn)...)
	}
	return out
}

// groupMember checks a reference <group-path>:<name> to a client or an API
// in a group: REF_FORM if it has another form, REF_NOT_FOUND if the group
// or the name in it does not exist.
func groupMember(ix *index.Index, ctx *index.RuleContext, v model.Value[string], units []finding.Unit, what string, lookup func(*model.Group, string) index.Status) []finding.Finding {
	if !v.Set() {
		return nil
	}
	path, name, ok := model.ParseReference(v.V)
	if !ok {
		return []finding.Finding{at(codeRefForm, v.Node, units, "%s: must have the form <group-path>:<name>", v.Path)}
	}
	return member(ix, ctx, v, units, what, path, name, lookup)
}

// member checks that a group exists and holds a name. With --context
// platform, a group that is not loaded is SCOPE_UNCHECKED instead, and the
// checks that depend on the reference are skipped (spec 001, --context
// platform).
func member(ix *index.Index, ctx *index.RuleContext, v model.Value[string], units []finding.Unit, what, path, name string, lookup func(*model.Group, string) index.Status) []finding.Finding {
	g, st := ix.Group(path)
	switch {
	case st == index.NotFound && ctx != nil && ctx.Platform:
		return []finding.Finding{at(codeScopeUnchecked, v.Node, units, "%s: group %q is not loaded, so %s %q is not checked", v.Path, path, what, name)}
	case st == index.NotFound:
		return []finding.Finding{at(codeRefNotFound, v.Node, units, "%s: group %q does not exist", v.Path, path)}
	case st == index.Unknown:
		return nil
	}
	if lookup(g, name) == index.NotFound {
		return []finding.Finding{at(codeRefNotFound, v.Node, units, "%s: %s %q does not exist in group %s", v.Path, what, name, path)}
	}
	return nil
}

// groupReferences checks the references of every group: the policy entries
// of its APIs that exist in the variant and of their routes, its named
// policies, bindings, exemptions and rulesets.
func groupReferences(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		r := refs{ix: ix, ctx: ctx, units: g.Units, group: g}
		for _, a := range apis(ix, g) {
			out = append(out, r.entries(a.Policies)...)
			if !a.Routes.Set() {
				continue
			}
			for _, rt := range a.Routes.V {
				if !rt.Unknown {
					out = append(out, r.entries(rt.Policies)...)
				}
			}
		}
		for _, e := range sortedValues(g.Policies) {
			out = append(out, r.entry(e)...)
		}
		for _, b := range sortedValues(g.PolicyBindings) {
			out = append(out, r.binding(b)...)
		}
		for _, e := range sortedValues(g.Exemptions) {
			out = append(out, r.exemption(e)...)
		}
		for _, rs := range sortedValues(g.Rulesets) {
			if !rs.Unknown {
				out = append(out, r.environments(rs.Environments)...)
			}
		}
	}
	return out
}

// platformReferences checks the references of the platform's Policy,
// PolicyBinding, Exemption and Ruleset resources.
func platformReferences(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Policies)) {
		p := ix.Policies[name]
		out = append(out, refs{ix: ix, ctx: ctx, units: p.Units}.entry(p.Spec)...)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.PolicyBindings)) {
		b := ix.PolicyBindings[name]
		out = append(out, refs{ix: ix, ctx: ctx, units: b.Units}.binding(b.Spec)...)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Exemptions)) {
		e := ix.Exemptions[name]
		out = append(out, refs{ix: ix, ctx: ctx, units: e.Units}.exemption(e.Spec)...)
	}
	for _, name := range slices.Sorted(maps.Keys(ix.Rulesets)) {
		rs := ix.Rulesets[name]
		if !rs.Spec.Unknown {
			out = append(out, refs{ix: ix, ctx: ctx, units: rs.Units}.environments(rs.Spec.Environments)...)
		}
	}
	return out
}

// refs checks the references written in one resource: in a group, or on the
// platform if group is nil.
type refs struct {
	ix    *index.Index
	ctx   *index.RuleContext
	units []finding.Unit
	group *model.Group
}

func (r refs) entries(v model.Value[[]*model.Entry]) []finding.Finding {
	if !v.Set() {
		return nil
	}
	var out []finding.Finding
	for _, e := range v.V {
		out = append(out, r.entry(e)...)
	}
	return out
}

// entry checks a policy entry: its ref, the items of its oneOf and its
// named policy. An entry that another code reports, such as
// POLICY_ENTRY_FORM, is checked as well.
func (r refs) entry(e *model.Entry) []finding.Finding {
	if e == nil || e.Unknown {
		return nil
	}
	out := r.definition(e.Ref, versioned)
	if e.OneOf.Set() {
		for _, v := range e.OneOf.V {
			out = append(out, r.definition(v, versioned)...)
		}
	}
	return append(out, r.policy(e.Policy)...)
}

func (r refs) binding(b *model.Binding) []finding.Finding {
	if b == nil || b.Unknown {
		return nil
	}
	out := r.environments(b.Environments)
	out = append(out, r.entries(b.Require)...)
	if b.Forbid.Set() && b.Forbid.V.Definitions.Set() {
		for _, v := range b.Forbid.V.Definitions.V {
			out = append(out, r.definition(v, nameOrMajor)...)
		}
	}
	if b.Place.Set() {
		for _, p := range b.Place.V {
			if !p.Unknown {
				out = append(out, r.definition(p.Ref, nameOrMajor)...)
			}
		}
	}
	return out
}

// exemption checks an exemption with ref; one without gets no reference
// check here (spec 008).
func (r refs) exemption(e *model.ExemptionSpec) []finding.Finding {
	if e == nil || e.Unknown || e.Ref.Node == nil {
		return nil
	}
	out := r.definition(e.Ref, nameOnly)
	out = append(out, r.bindingRef(e.Binding)...)
	if e.Scope.Set() {
		out = append(out, r.scopeAPI(e.Scope.V.API)...)
	}
	out = append(out, r.environments(e.Environments)...)
	if e.Replacement.Set() {
		out = append(out, r.entry(e.Replacement.V)...)
	}
	return out
}

// definition checks a definition reference: REF_CROSS_GROUP for a prefix,
// REF_FORM for a form the field does not allow, then REF_NOT_FOUND or
// REF_VERSION.
func (r refs) definition(v model.Value[string], f forms) []finding.Finding {
	if !v.Set() {
		return nil
	}
	d, ok := model.ParseDefinitionRef(v.V)
	switch {
	case !ok: // the schema reports it
		return nil
	case d.Prefixed:
		return r.crossGroup(v)
	case !slices.Contains(f.allowed, d.Form):
		return []finding.Finding{at(codeRefForm, v.Node, r.units, "%s: %s", v.Path, f.message)}
	}
	switch _, st := r.ix.Definition(d); st {
	case index.NotFound:
		return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: definition %q does not exist", v.Path, d.Name)}
	case index.NoVersion:
		return []finding.Finding{at(codeRefVersion, v.Node, r.units, "%s: definition %q has no version that matches %s", v.Path, d.Name, v.V)}
	}
	return nil
}

func (r refs) crossGroup(v model.Value[string]) []finding.Finding {
	return []finding.Finding{at(codeRefCrossGroup, v.Node, r.units, "%s: a reference across groups (<group-path>:<name>) is not allowed here", v.Path)}
}

// policy checks the named policy of an entry, looked up from the group
// where the entry is written, or on the platform.
func (r refs) policy(v model.Value[string]) []finding.Finding {
	if !v.Set() {
		return nil
	}
	if _, _, ok := model.ParseReference(v.V); ok {
		return r.crossGroup(v)
	}
	if r.group == nil {
		if _, _, st := r.ix.NamedPolicy("", false, v.V); st == index.NotFound {
			return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: policy %q does not exist on the platform", v.Path, v.V)}
		}
		return nil
	}
	if _, _, st := r.ix.NamedPolicy(r.group.Path, true, v.V); st != index.NotFound {
		return nil
	}
	where := "group " + r.group.Path + " or on the platform"
	if strings.Contains(r.group.Path, "/") {
		where = "group " + r.group.Path + ", the groups above it or on the platform"
	}
	return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: policy %q does not exist in %s", v.Path, v.V, where)}
}

// bindingRef checks the binding an exemption names, a binding of its level.
func (r refs) bindingRef(v model.Value[string]) []finding.Finding {
	if !v.Set() {
		return nil
	}
	if _, _, ok := model.ParseReference(v.V); ok {
		return r.crossGroup(v)
	}
	if r.ix.Binding(r.group, v.V) != index.NotFound {
		return nil
	}
	if r.group == nil {
		return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: binding %q does not exist on the platform", v.Path, v.V)}
	}
	return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: binding %q does not exist in group %s", v.Path, v.V, r.group.Path)}
}

// scopeAPI checks the scope.api of an exemption with ref. A value with *
// is left to EXEMPTION_WILDCARD, and in a group exemption a group path
// outside the group's subtree to EXEMPTION_SCOPE (spec 002).
func (r refs) scopeAPI(v model.Value[string]) []finding.Finding {
	if !v.Set() || strings.Contains(v.V, "*") {
		return nil
	}
	if r.group == nil {
		return groupMember(r.ix, r.ctx, v, r.units, "api", index.APIIn)
	}
	if !strings.Contains(v.V, ":") {
		if index.APIIn(r.group, v.V) == index.NotFound {
			return []finding.Finding{at(codeRefNotFound, v.Node, r.units, "%s: api %q does not exist in group %s", v.Path, v.V, r.group.Path)}
		}
		return nil
	}
	path, name, ok := model.ParseReference(v.V)
	switch {
	case !ok:
		return []finding.Finding{at(codeRefForm, v.Node, r.units, "%s: must be <name> or have the form <group-path>:<name>", v.Path)}
	case !model.Within(path, r.group.Path):
		return nil
	}
	return member(r.ix, r.ctx, v, r.units, "api", path, name, index.APIIn)
}

// environments checks the environments of a binding, an exemption or a
// ruleset.
func (r refs) environments(v model.Value[[]model.Value[string]]) []finding.Finding {
	if !v.Set() {
		return nil
	}
	var out []finding.Finding
	for _, e := range v.V {
		if e.Set() && r.ix.EnvironmentNamed(e.V) == index.NotFound {
			out = append(out, at(codeRefNotFound, e.Node, r.units, "%s: environment %q does not exist", e.Path, e.V))
		}
	}
	return out
}

// sortedGroups returns the groups of a variant by path.
func sortedGroups(ix *index.Index) []*model.Group {
	out := make([]*model.Group, 0, len(ix.Groups))
	for _, p := range slices.Sorted(maps.Keys(ix.Groups)) {
		out = append(out, ix.Groups[p])
	}
	return out
}

// apis returns the known APIs of a group by name; in an environment only
// those that exist in it (spec 001, Overrides).
func apis(ix *index.Index, g *model.Group) []*model.API {
	var out []*model.API
	for _, a := range sortedValues(g.APIs) {
		if !a.Unknown && (ix.Base || a.In(ix.Env)) {
			out = append(out, a)
		}
	}
	return out
}

// clients returns the known clients of a group by name.
func clients(g *model.Group) []*model.Client {
	var out []*model.Client
	for _, c := range sortedValues(g.Clients) {
		if !c.Unknown {
			out = append(out, c)
		}
	}
	return out
}

// sortedValues returns the entries of a known map by key, nil for an
// unknown one.
func sortedValues[T any](v model.Value[map[string]T]) []T {
	if !v.Set() {
		return nil
	}
	out := make([]T, 0, len(v.V))
	for _, k := range slices.Sorted(maps.Keys(v.V)) {
		out = append(out, v.V[k])
	}
	return out
}
