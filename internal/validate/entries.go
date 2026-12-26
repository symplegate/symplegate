package validate

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on policy entries (spec 001, Policy entries).
var (
	codePolicyEntryForm     = finding.Define("POLICY_ENTRY_FORM")
	codePolicyConfig        = finding.Define("POLICY_CONFIG")
	codePolicyDirection     = finding.Define("POLICY_DIRECTION")
	codePolicyPhaseOutside  = finding.Define("POLICY_PHASE_OUTSIDE_BINDING")
	codePolicyCredential    = finding.Define("POLICY_CREDENTIAL_LITERAL")
	codePolicyDuplicateList = finding.Define("POLICY_DUPLICATE_IN_CHAIN")
)

// groupEntries checks the policy entries of every group of the variant, and
// the place of its bindings, which only a platform PolicyBinding may have.
func groupEntries(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	out := entryLists(ix, ix.GroupEntries())
	for _, g := range sortedGroups(ix) {
		for _, b := range sortedValues(g.PolicyBindings) {
			if !b.Unknown && b.Place.Node != nil {
				out = append(out, at(codePolicyPhaseOutside, b.Place.Key, g.Units, "%s: allowed only in a platform PolicyBinding", b.Place.Path))
			}
		}
	}
	return out
}

// platformEntries checks the policy entries of the platform's resources.
func platformEntries(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	return entryLists(ix, ix.PlatformEntries())
}

// entryLists checks each entry for its form and its phase. An entry with
// POLICY_ENTRY_FORM is checked for nothing else, because what its fields
// mean depends on its form; it is not counted for POLICY_DUPLICATE_IN_CHAIN
// either. Its references are still checked, by the reference rules. The
// replacement of an exemption without ref is checked only for
// POLICY_CREDENTIAL_LITERAL, whatever its form.
func entryLists(ix *index.Index, lists []index.EntryList) []finding.Finding {
	var out []finding.Finding
	for _, l := range lists {
		if l.CredentialsOnly {
			for _, e := range l.Entries {
				out = append(out, entryConfig(ix, l, e, true)...)
			}
			continue
		}
		var formed []*model.Entry
		for _, e := range l.Entries {
			form := entryForm(l, e)
			out = append(out, form...)
			out = append(out, phaseOutside(l, e)...)
			if len(form) > 0 {
				continue
			}
			formed = append(formed, e)
			out = append(out, reservedID(l, e)...)
			out = append(out, entryDirections(ix, l, e)...)
			out = append(out, entryConfig(ix, l, e, false)...)
		}
		if l.Place == index.APIPolicies || l.Place == index.RoutePolicies || l.Place == index.Require {
			out = append(out, duplicatesInList(l, formed)...)
		}
	}
	return out
}

// field is a field of an entry that is set, for POLICY_ENTRY_FORM.
type field struct {
	name       string
	key, value *source.Node
}

// at returns where a finding about the field points: its value, or its key
// if the value is a map.
func (f field) at() *source.Node {
	if f.value.Kind == source.Mapping {
		return f.key
	}
	return f.value
}

// later returns the field written after the other.
func later(a, b field) field {
	if finding.ComparePosition(pos(a.key), pos(b.key)) > 0 {
		return a
	}
	return b
}

// notAllowed says for each form which fields it does not take: config and
// id only with ref, oneOf only with category, and nothing but oneOf with
// category.
var notAllowed = map[string][]string{
	"ref":      {"oneOf"},
	"policy":   {"config", "id", "oneOf"},
	"category": {"config", "id", "directions", "phase"},
}

// entryForm checks that an entry has exactly one of ref, policy and
// category, and only the fields of that form. An entry with none gets one
// finding at its start; with two or three, one finding per form field after
// the first, and nothing else; with one, one finding per field its form
// does not take, and for category one if oneOf is missing or empty.
func entryForm(l index.EntryList, e *model.Entry) []finding.Finding {
	fields := map[string]field{}
	set := func(name string, key, value *source.Node) {
		if value != nil {
			fields[name] = field{name, key, value}
		}
	}
	set("ref", e.Ref.Key, e.Ref.Node)
	set("policy", e.Policy.Key, e.Policy.Node)
	set("category", e.Category.Key, e.Category.Node)
	set("config", e.Config.Key, e.Config.Node)
	set("id", e.ID.Key, e.ID.Node)
	set("directions", e.Directions.Key, e.Directions.Node)
	set("phase", e.Phase.Key, e.Phase.Node)
	set("oneOf", e.OneOf.Key, e.OneOf.Node)
	var forms []field
	for _, name := range []string{"ref", "policy", "category"} {
		if f, ok := fields[name]; ok {
			forms = append(forms, f)
		}
	}
	slices.SortFunc(forms, func(a, b field) int { return finding.ComparePosition(pos(a.key), pos(b.key)) })
	switch len(forms) {
	case 0:
		needs := "ref or policy"
		if l.Place == index.Require {
			needs = "ref, policy or category"
		}
		return []finding.Finding{at(codePolicyEntryForm, entryStart(e), l.Units, "%s: needs %s", e.Path, needs)}
	case 1:
	default:
		var out []finding.Finding
		for _, f := range forms[1:] {
			out = append(out, at(codePolicyEntryForm, f.at(), l.Units, "%s: %s is not allowed with %s", e.Path, f.name, forms[0].name))
		}
		return out
	}
	form := forms[0]
	var out []finding.Finding
	for _, name := range notAllowed[form.name] {
		if f, ok := fields[name]; ok {
			out = append(out, at(codePolicyEntryForm, later(form, f).at(), l.Units, "%s: %s is not allowed with %s", e.Path, name, form.name))
		}
	}
	if form.name == "category" {
		switch {
		case e.OneOf.Node == nil:
			out = append(out, at(codePolicyEntryForm, form.value, l.Units, "%s: oneOf is required with category", e.Path))
		case e.OneOf.Set() && len(e.OneOf.V) == 0:
			out = append(out, at(codePolicyEntryForm, e.OneOf.Node, l.Units, "%s: must list at least one definition, as oneOf is required with category", e.OneOf.Path))
		}
	}
	return out
}

// entryStart is where a finding about an entry as a whole points: the key
// of an entry in a map, such as replacement, or the first key of a list
// item, or the item itself if it is empty.
func entryStart(e *model.Entry) *source.Node {
	switch {
	case e.Key != nil:
		return e.Key
	case e.Node.Kind == source.Mapping && len(e.Node.Content) > 0:
		return e.Node.Content[0]
	}
	return e.Node
}

// phaseOutside reports a phase outside a platform PolicyBinding, at its
// key; a phase next to category is left to POLICY_ENTRY_FORM.
func phaseOutside(l index.EntryList, e *model.Entry) []finding.Finding {
	if e.Phase.Node == nil || e.Category.Node != nil || (l.Place == index.Require && l.Platform()) {
		return nil
	}
	return []finding.Finding{at(codePolicyPhaseOutside, e.Phase.Key, l.Units, "%s: allowed only in a platform PolicyBinding", e.Phase.Path)}
}

// resolved returns the definition a reference in an entry resolves to, or
// nil if it has a finding of its own or its target is unknown, so that the
// checks that depend on it are skipped.
func resolved(ix *index.Index, v model.Value[string]) *model.PolicyDefinition {
	if !v.Set() {
		return nil
	}
	r, ok := model.ParseDefinitionRef(v.V)
	if !ok || r.Prefixed || !slices.Contains(versioned.allowed, r.Form) {
		return nil
	}
	d, st := ix.Definition(r)
	if st != index.Found {
		return nil
	}
	return d
}

// directionsOf returns the directions of a definition, false if they are
// not known.
func directionsOf(d *model.PolicyDefinition) ([]string, bool) {
	if d == nil || !d.Interface.Set() {
		return nil, false
	}
	return names(d.Interface.V.Directions)
}

// names returns the values of a list of strings, false if it or one of its
// items is not known.
func names(v model.Value[[]model.Value[string]]) ([]string, bool) {
	if !v.Set() {
		return nil, false
	}
	out := make([]string, 0, len(v.V))
	for _, item := range v.V {
		if !item.Set() {
			return nil, false
		}
		out = append(out, item.V)
	}
	return out, true
}

// entryDirections checks that each direction of an entry is one of the
// definition's directions, or for a policy entry one of the named
// policy's: its own if it lists them, else its definition's. Each direction
// that is not is one finding, at it.
func entryDirections(ix *index.Index, l index.EntryList, e *model.Entry) []finding.Finding {
	if !e.Directions.Set() {
		return nil
	}
	var target []string
	var what string
	var parts []finding.Position
	switch {
	case e.Ref.Set():
		d := resolved(ix, e.Ref)
		ds, ok := directionsOf(d)
		if !ok {
			return nil
		}
		target, what = ds, "definition "+d.ID.Name+"@"+d.ID.Version
		if l.Place == index.NamedPolicy && l.Group != nil {
			parts = []finding.Position{pos(e.Ref.Node)}
		}
	case e.Policy.Set():
		if _, _, ok := model.ParseReference(e.Policy.V); ok {
			return nil
		}
		from := ""
		if l.Group != nil {
			from = l.Group.Path
		}
		p, g, st := ix.NamedPolicy(from, l.Group != nil, e.Policy.V)
		if st != index.Found {
			return nil
		}
		var ok bool
		if p.Directions.Node != nil {
			target, ok = names(p.Directions)
		} else {
			target, ok = directionsOf(resolved(ix, p.Ref))
		}
		if !ok {
			return nil
		}
		what = "policy " + quote(e.Policy.V) + " on the platform"
		if g != nil {
			what = "policy " + quote(e.Policy.V) + " in group " + g.Path
			if l.Group != nil && g.Path == l.Group.Path {
				// The named policy is part of the same group, so an
				// override may change it while the entry stays in
				// group.yaml (spec 001, Overrides).
				part := p.Ref.Node
				if p.Directions.Node != nil {
					part = p.Directions.Node
				}
				parts = []finding.Position{pos(part)}
			}
		}
	default:
		return nil
	}
	var out []finding.Finding
	for _, item := range e.Directions.V {
		if item.Set() && !slices.Contains(target, item.V) {
			f := at(codePolicyDirection, item.Node, l.Units, "%s: not a direction of %s", item.Path, what)
			f.Parts = parts
			out = append(out, f)
		}
	}
	return out
}

// entryConfig checks the config of a ref entry against its definition's
// configSchema, without required (POLICY_CONFIG), and that every value of a
// credential property is { credential: <path> } (POLICY_CREDENTIAL_LITERAL),
// only the latter if credentialsOnly. It is skipped if the reference has a
// finding or its target is unknown, and if the configSchema is invalid
// (DEF_SCHEMA_INVALID).
func entryConfig(ix *index.Index, l index.EntryList, e *model.Entry, credentialsOnly bool) []finding.Finding {
	if !e.Config.Set() {
		return nil
	}
	d := resolved(ix, e.Ref)
	if d == nil {
		return nil
	}
	cs, _, err := ix.ConfigSchema(d)
	if err != nil {
		panic(err) // the embedded vocabulary is broken; its tests rule that out
	}
	if cs == nil {
		return nil
	}
	vs, err := cs.CheckConfig(e.Config.Node, e.Config.Key, e.Config.Path, l.Units, schema.ConfigCheck{Config: codePolicyConfig, Credential: codePolicyCredential})
	if err != nil {
		panic(err)
	}
	if len(vs) == 0 {
		return nil
	}
	// An override may change the ref of a named policy or a value of its
	// config, which makes another value of group.yaml wrong. The values
	// that take part are the ref, the value at fault with the maps and
	// lists around it, and the values below it.
	out := make([]finding.Finding, 0, len(vs))
	for _, v := range vs {
		f := v.Finding
		if credentialsOnly && f.Code != codePolicyCredential {
			continue
		}
		f.Parts = append([]finding.Position{pos(e.Ref.Node)}, configParts(e.Config.Node, v.Location)...)
		out = append(out, f)
	}
	return out
}

// configParts returns the positions of the nodes from a config down to the
// node at loc, and of every node below that one; for the location of a
// missing property, down to the map that lacks it.
func configParts(n *source.Node, loc []string) []finding.Position {
	out := []finding.Position{pos(n)}
	for _, token := range loc {
		_, next, ok := n.At([]string{token})
		if !ok {
			// A missing property: the map that lacks it is at fault, and
			// the values below it take part.
			break
		}
		n = next
		out = append(out, pos(n))
	}
	return append(out, positions(n)[1:]...)
}

// positions returns the position of every node of a tree.
func positions(n *source.Node) []finding.Position {
	out := []finding.Position{pos(n)}
	for _, c := range n.Content {
		out = append(out, positions(c)...)
	}
	return out
}

// duplicatesInList warns about two ref entries without id with the same
// definition name, whatever their versions, and two entries with the same
// id, in one list: one finding per later occurrence, at its ref or its id,
// naming the first.
func duplicatesInList(l index.EntryList, entries []*model.Entry) []finding.Finding {
	byName, byID := map[string]*model.Entry{}, map[string]*model.Entry{}
	var out []finding.Finding
	for _, e := range entries {
		if !e.Ref.Set() {
			continue
		}
		if e.ID.Node != nil {
			if !e.ID.Set() {
				continue
			}
			if first, ok := byID[e.ID.V]; ok {
				out = append(out, warning(codePolicyDuplicateList, e.ID.Node, l.Units, "%s: %s has the same id", e.ID.Path, first.Path))
				continue
			}
			byID[e.ID.V] = e
			continue
		}
		r, ok := model.ParseDefinitionRef(e.Ref.V)
		if !ok {
			continue
		}
		if first, ok := byName[r.Name]; ok {
			out = append(out, warning(codePolicyDuplicateList, e.Ref.Node, l.Units, "%s: definition %q is also in %s, and neither has an id", e.Ref.Path, r.Name, first.Path))
			continue
		}
		byName[r.Name] = e
	}
	return out
}
