package resolve

import (
	"slices"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// Fault is an error in a part of a resource: where it points and what the
// finding says, with the path of the field.
type Fault struct {
	Node *source.Node
	Text string
}

// Field is a field that is set, for a rule on which fields go together.
type Field struct {
	Name       string
	Key, Value *source.Node
}

// At returns where a finding about the field points: its value, or its key
// if the value is a map.
func (f Field) At() *source.Node {
	if f.Value.Kind == source.Mapping {
		return f.Key
	}
	return f.Value
}

// Later returns the field written after the other.
func Later(a, b Field) Field {
	if finding.ComparePosition(position(a.Key), position(b.Key)) > 0 {
		return a
	}
	return b
}

func position(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}

// notAllowed says for each form which fields it does not take: config and
// id only with ref, oneOf only with category, and nothing but oneOf with
// category.
var notAllowed = map[string][]string{
	"ref":      {"oneOf"},
	"policy":   {"config", "id", "oneOf"},
	"category": {"config", "id", "directions", "phase"},
}

// WellFormed reports whether an entry has no POLICY_ENTRY_FORM.
func WellFormed(place index.Place, e *model.Entry) bool { return len(EntryForm(place, e)) == 0 }

// EntryForm checks that an entry has exactly one of ref, policy and
// category, and only the fields of that form (POLICY_ENTRY_FORM). An entry
// with none gets one fault at its start; with two or three, one per form
// field after the first, and nothing else; with one, one per field its form
// does not take, and for category one if oneOf is missing or empty.
func EntryForm(place index.Place, e *model.Entry) []Fault {
	fields := map[string]Field{}
	set := func(name string, key, value *source.Node) {
		if value != nil {
			fields[name] = Field{name, key, value}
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
	var forms []Field
	for _, name := range []string{"ref", "policy", "category"} {
		if f, ok := fields[name]; ok {
			forms = append(forms, f)
		}
	}
	slices.SortFunc(forms, func(a, b Field) int { return finding.ComparePosition(position(a.Key), position(b.Key)) })
	switch len(forms) {
	case 0:
		needs := "ref or policy"
		if place == index.Require {
			needs = "ref, policy or category"
		}
		return []Fault{{Start(e), e.Path + ": needs " + needs}}
	case 1:
	default:
		var out []Fault
		for _, f := range forms[1:] {
			out = append(out, Fault{f.At(), e.Path + ": " + f.Name + " is not allowed with " + forms[0].Name})
		}
		return out
	}
	form := forms[0]
	var out []Fault
	for _, name := range notAllowed[form.Name] {
		if f, ok := fields[name]; ok {
			out = append(out, Fault{Later(form, f).At(), e.Path + ": " + name + " is not allowed with " + form.Name})
		}
	}
	if form.Name == "category" {
		switch {
		case e.OneOf.Node == nil:
			out = append(out, Fault{form.Value, e.Path + ": oneOf is required with category"})
		case e.OneOf.Set() && len(e.OneOf.V) == 0:
			out = append(out, Fault{e.OneOf.Node, e.OneOf.Path + ": must list at least one definition, as oneOf is required with category"})
		}
	}
	return out
}

// Start is where a finding about an entry as a whole points: the key of an
// entry in a map, such as replacement, or the first key of a list item, or
// the item itself if it is empty.
func Start(e *model.Entry) *source.Node {
	switch {
	case e.Key != nil:
		return e.Key
	case e.Node.Kind == source.Mapping && len(e.Node.Content) > 0:
		return e.Node.Content[0]
	}
	return e.Node
}
