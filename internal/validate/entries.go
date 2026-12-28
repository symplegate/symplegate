package validate

import (
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on policy entries (spec 001, Policy entries).
var (
	codePolicyEntryForm     = finding.Define("POLICY_ENTRY_FORM", finding.Error, "A policy entry has none or more than one of `ref`, `policy` and `category`, a field that its form does not take, or `category` without `oneOf`.")
	codePolicyConfig        = finding.Define("POLICY_CONFIG", finding.Error, "A setting of a policy entry breaks the `configSchema` of its policy definition.")
	codePolicyDirection     = finding.Define("POLICY_DIRECTION", finding.Error, "A policy entry lists a direction in which its policy does not run.")
	codePolicyPhaseOutside  = finding.Define("POLICY_PHASE_OUTSIDE_BINDING", finding.Error, "A policy entry sets `phase`, or a group binding sets `place`, which only a platform binding may do.")
	codePolicyCredential    = schema.CodeCredentialLiteral
	codePolicyDuplicateList = finding.Define("POLICY_DUPLICATE_IN_CHAIN", finding.Warning, "One list of policy entries names the same policy definition twice without an `id`, whatever the version, or two entries share an `id`.")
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
			form := resolve.EntryForm(l.Place, e)
			for _, f := range form {
				out = append(out, at(codePolicyEntryForm, f.Node, l.Units, "%s", f.Text))
			}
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

// phaseOutside reports a phase outside a platform PolicyBinding, at its
// key; a phase next to category is left to POLICY_ENTRY_FORM.
func phaseOutside(l index.EntryList, e *model.Entry) []finding.Finding {
	if e.Phase.Node == nil || e.Category.Node != nil || (l.Place == index.Require && l.Platform()) {
		return nil
	}
	return []finding.Finding{at(codePolicyPhaseOutside, e.Phase.Key, l.Units, "%s: allowed only in a platform PolicyBinding", e.Phase.Path)}
}

// entryDirections checks that each direction of an entry is one of the
// definition's directions, or for a policy entry one of the named
// policy's: its own if it lists them, else its definition's. Each direction
// that is not is one finding, at it.
func entryDirections(ix *index.Index, l index.EntryList, e *model.Entry) []finding.Finding {
	if !e.Directions.Set() {
		return nil
	}
	target, p, g, ok := resolve.Allowed(ix, l.Group, e)
	if !ok {
		return nil
	}
	var what string
	var parts []finding.Position
	switch {
	case p == nil:
		d := resolve.Definition(ix, e.Ref)
		what = "definition " + d.ID.Name + "@" + d.ID.Version
		if l.Place == index.NamedPolicy && l.Group != nil {
			parts = []finding.Position{pos(e.Ref.Node)}
		}
	case g == nil:
		what = "policy " + quote(e.Policy.V) + " on the platform"
	default:
		what = "policy " + quote(e.Policy.V) + " in group " + g.Path
		if l.Group != nil && g.Path == l.Group.Path {
			// The named policy is part of the same group, so an override may
			// change it while the entry stays in group.yaml (spec 001,
			// Overrides).
			part := p.Ref.Node
			if len(p.Directions.V) > 0 {
				part = p.Directions.Node
			}
			parts = []finding.Position{pos(part)}
		}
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
	d := resolve.Definition(ix, e.Ref)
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
				out = append(out, at(codePolicyDuplicateList, e.ID.Node, l.Units, "%s: %s has the same id", e.ID.Path, first.Path))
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
			out = append(out, at(codePolicyDuplicateList, e.Ref.Node, l.Units, "%s: definition %q is also in %s, and neither has an id", e.Ref.Path, r.Name, first.Path))
			continue
		}
		byName[r.Name] = e
	}
	return out
}
