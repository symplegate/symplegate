package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on definitions (spec 001, Policies and
// definitions; spec 002, Bindings and definitions). They run once, because
// definitions are platform resources.
var (
	codeDefWhen                 = finding.Define("DEF_WHEN")
	codeDefPhase                = finding.Define("DEF_PHASE")
	codeDefServiceImageConflict = finding.Define("DEF_SERVICE_IMAGE_CONFLICT")
	codeDefMerge                = finding.Define("DEF_MERGE")
	codeDefFactUnprovided       = finding.Define("DEF_FACT_UNPROVIDED")
)

// definitions returns every active definition by name and version.
func definitions(ix *index.Index) []*model.PolicyDefinition {
	var out []*model.PolicyDefinition
	for _, name := range slices.Sorted(maps.Keys(ix.Definitions)) {
		out = append(out, ix.Definitions[name]...)
	}
	return out
}

// definitionSchema reports every configSchema that is no valid JSON Schema
// of draft 2020-12, refers outside itself or uses an extension wrongly
// (DEF_SCHEMA_INVALID).
func definitionSchema(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		_, problems, err := ix.ConfigSchema(d)
		if err != nil {
			panic(err) // the embedded vocabulary is broken; its tests rule that out
		}
		for _, p := range problems {
			out = append(out, p.Finding)
		}
	}
	return out
}

// definitionMerge reports every x-merge and x-from of a configSchema that
// has no effect or does not fit the type, and every keyword that merging
// reads and that contradicts another one (DEF_MERGE). It is skipped if the configSchema is unknown or invalid.
func definitionMerge(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		cs, _, err := ix.ConfigSchema(d)
		if err != nil {
			panic(err) // the embedded vocabulary is broken; its tests rule that out
		}
		if cs == nil {
			continue
		}
		f := d.Interface.V.ConfigSchema
		for _, p := range cs.MergeProblems(f.Node, f.Key, f.Path, d.Units, codeDefMerge) {
			out = append(out, p.Finding)
		}
	}
	return out
}

// definitionFacts warns about every fact a definition requires that no
// version of any definition provides (DEF_FACT_UNPROVIDED). It is skipped
// while the facts of a definition are not known, because it may be the one
// that provides them.
func definitionFacts(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	if ix.DefinitionLeftOut() {
		return nil
	}
	provided := map[string]bool{}
	for _, d := range definitions(ix) {
		if !d.Interface.Set() {
			return nil
		}
		if d.Interface.V.Provides.Node == nil && !d.Interface.V.Provides.Unknown {
			continue
		}
		facts, ok := resolve.Strings(d.Interface.V.Provides)
		if !ok {
			return nil
		}
		for _, fact := range facts {
			provided[fact] = true
		}
	}
	var out []finding.Finding
	for _, d := range definitions(ix) {
		if !d.Interface.V.Requires.Set() {
			continue
		}
		for _, fact := range d.Interface.V.Requires.V {
			if fact.Set() && !provided[fact.V] {
				out = append(out, warning(codeDefFactUnprovided, fact.Node, d.Units, "%s: no definition provides the fact %q", fact.Path, fact.V))
			}
		}
	}
	return out
}

// definitionPhase checks the defaultPhase of every definition: a phase that
// does not exist for its direction, or a direction the definition does not
// list (DEF_PHASE).
func definitionPhase(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		if !d.Interface.Set() || !d.Interface.V.DefaultPhase.Set() {
			continue
		}
		in := d.Interface.V
		for _, p := range []struct {
			direction string
			v         model.Value[string]
		}{{model.Request, in.DefaultPhase.V.Request}, {model.Response, in.DefaultPhase.V.Response}} {
			if !p.v.Set() {
				continue
			}
			if ds, ok := resolve.Strings(in.Directions); ok && !slices.Contains(ds, p.direction) {
				out = append(out, at(codeDefPhase, p.v.Key, d.Units, "%s: the definition has no direction %s", p.v.Path, p.direction))
				continue
			}
			if !model.PhaseExists(p.direction, p.v.V) {
				out = append(out, at(codeDefPhase, p.v.Node, d.Units, "%s: must be a %s phase: %s", p.v.Path, p.direction, strings.Join(model.Phases(p.direction), ", ")))
			}
		}
	}
	return out
}

// definitionWhen checks that the when of every capability names a boolean
// property of the configSchema: a key of properties at its root whose
// schema has type boolean or [boolean] (DEF_WHEN). It is skipped if the
// configSchema is unknown or invalid.
func definitionWhen(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, d := range definitions(ix) {
		if !d.Interface.Set() || !d.Interface.V.Capabilities.Set() {
			continue
		}
		cs, _, err := ix.ConfigSchema(d)
		if err != nil {
			panic(err) // the embedded vocabulary is broken; its tests rule that out
		}
		if cs == nil {
			continue
		}
		value, _ := d.Interface.V.ConfigSchema.Node.Plain()
		properties, _ := mapAt(value, "properties")
		for _, c := range d.Interface.V.Capabilities.V {
			if c.Unknown || !c.When.Set() {
				continue
			}
			name := strings.TrimPrefix(c.When.V, "config.")
			p, present := properties[name]
			schema, _ := p.(map[string]any)
			switch {
			case !present:
				out = append(out, at(codeDefWhen, c.When.Node, d.Units, "%s: the configSchema has no property %q", c.When.Path, name))
			case !boolean(schema["type"]):
				out = append(out, at(codeDefWhen, c.When.Node, d.Units, "%s: property %q of the configSchema is not boolean", c.When.Path, name))
			}
		}
	}
	return out
}

// mapAt returns the map under key in a map, false if there is none.
func mapAt(v any, key string) (map[string]any, bool) {
	m, _ := v.(map[string]any)
	out, ok := m[key].(map[string]any)
	return out, ok
}

// boolean reports whether a type is boolean or [boolean].
func boolean(t any) bool {
	if l, ok := t.([]any); ok && len(l) == 1 {
		t = l[0]
	}
	return t == "boolean"
}

// serviceImageConflict compares the definitions that use the same service,
// whatever their names, versions and types, with the first one in sort
// order (DEF_SERVICE_IMAGE_CONFLICT): whether they have local, then
// local.image, then local.digest. A definition whose service is unknown, or
// whose local, image or digest is, takes no part.
func serviceImageConflict(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	byService := map[string][]*model.PolicyDefinition{}
	for _, d := range definitions(ix) {
		if !d.Implementation.Set() || !d.Implementation.V.Service.Set() {
			continue
		}
		im := d.Implementation.V
		if l := im.Local; l.Node != nil && (!l.Set() || !l.V.Image.Set() || !l.V.Digest.Set()) {
			continue
		}
		byService[im.Service.V] = append(byService[im.Service.V], d)
	}
	var out []finding.Finding
	for _, service := range slices.Sorted(maps.Keys(byService)) {
		ds := byService[service]
		slices.SortStableFunc(ds, func(a, b *model.PolicyDefinition) int {
			return finding.ComparePosition(pos(a.Implementation.V.Service.Node), pos(b.Implementation.V.Service.Node))
		})
		first := ds[0]
		for _, d := range ds[1:] {
			later, earlier, ok := conflict(d, first, service)
			if !ok {
				continue
			}
			f := at(codeDefServiceImageConflict, later.node, d.Units, "%s: %s", later.path, later.message(first))
			other := at(codeDefServiceImageConflict, earlier.node, first.Units, "%s: %s", earlier.path, earlier.message(d))
			f.Other = &other
			out = append(out, f)
		}
	}
	return out
}

// side is where a DEF_SERVICE_IMAGE_CONFLICT points in one of the two
// definitions, and how it names the other.
type side struct {
	node    *source.Node
	path    string
	message func(other *model.PolicyDefinition) string
}

// conflict returns where the finding points in a definition and in the
// first one with the same service, false if they agree.
func conflict(d, first *model.PolicyDefinition, service string) (side, side, bool) {
	a, b := first.Implementation.V, d.Implementation.V
	ref := func(o *model.PolicyDefinition) string { return o.ID.Name + "@" + o.ID.Version }
	withLocal := func(has bool) func(*model.PolicyDefinition) string {
		return func(o *model.PolicyDefinition) string {
			if has {
				return "definition " + ref(o) + " runs service " + service + " in the gateway pod, and this one does not"
			}
			return "definition " + ref(o) + " runs service " + service + " outside the gateway pod, and this one does not"
		}
	}
	switch {
	case (a.Local.Node == nil) != (b.Local.Node == nil):
		return side{b.Service.Node, b.Service.Path, withLocal(a.Local.Node != nil)},
			side{a.Service.Node, a.Service.Path, withLocal(b.Local.Node != nil)}, true
	case a.Local.Node == nil:
		return side{}, side{}, false
	}
	la, lb := a.Local.V, b.Local.V
	field := func(va, vb model.Value[string], what string) (side, side, bool) {
		message := func(o *model.PolicyDefinition) string {
			return "definition " + ref(o) + " runs service " + service + " with another " + what
		}
		return side{vb.Node, vb.Path, message}, side{va.Node, va.Path, message}, true
	}
	switch {
	case la.Image.V != lb.Image.V:
		return field(la.Image, lb.Image, "image")
	case la.Digest.V != lb.Digest.V:
		return field(la.Digest, lb.Digest, "digest")
	}
	return side{}, side{}, false
}
