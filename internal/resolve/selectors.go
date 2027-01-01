package resolve

import (
	"maps"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/selector"
	"github.com/symplegate/symplegate/internal/source"
)

// The codes of a selector with an error (spec 002, Labels and selectors),
// which leaves the resource out that it stands in.
var (
	// CodeLabelReserved is also the code of an API that sets a built-in
	// label.
	CodeLabelReserved  = finding.Define("LABEL_RESERVED", finding.Error, "A label key of an API starts with `symplegate.org/`, or a selector names a key with this prefix that is no built-in label.")
	CodeSelectorSyntax = finding.Define("SELECTOR_SYNTAX", finding.Error, "An expression in a selector has a form that spg does not accept.")
	CodeSelectorValue  = finding.Define("SELECTOR_VALUE", finding.Error, "A selector names a label value that the label definition does not allow.")
)

// SelectorProblem is an error in one expression of a selector.
type SelectorProblem struct {
	Code finding.Code
	// Node is the expression, or the key for LABEL_RESERVED.
	Node *source.Node
	Text string
}

// Selector holds the expressions of a selector by label key. All of them
// must match, so an empty one matches every API.
type Selector map[string]selector.Expression

// Matches reports whether the selector selects an API with these labels.
func (s Selector) Matches(labels map[string]string) bool {
	for key, e := range s {
		v, set := labels[key]
		if !e.Matches(v, set) {
			return false
		}
	}
	return true
}

// ReadSelector reads the expressions of a selector that is set and known. An
// expression with a problem, or one that a SCHEMA finding leaves out, is left
// out of the result, and a selector with one selects nothing reliably.
func ReadSelector(ix *index.Index, v model.Value[map[string]model.Value[string]]) (Selector, []SelectorProblem) {
	s := Selector{}
	var problems []SelectorProblem
	for _, key := range slices.Sorted(maps.Keys(v.V)) {
		x := v.V[key]
		if x.Unknown {
			continue
		}
		if strings.HasPrefix(key, selector.Prefix) && !selector.BuiltIn(key) {
			problems = append(problems, SelectorProblem{CodeLabelReserved, x.Key, v.Path + ": key " + quote(key) + " has the prefix " + selector.Prefix + ", and no built-in label has this name"})
			continue
		}
		e, ok := selector.Parse(key, x.V)
		if !ok {
			problems = append(problems, SelectorProblem{CodeSelectorSyntax, x.Node, x.Path + ": " + syntax(key, x.V)})
			continue
		}
		if allowed, restricted := AllowedValues(ix, key); restricted && slices.ContainsFunc(e.Values, func(v string) bool { return !slices.Contains(allowed, v) }) {
			problems = append(problems, SelectorProblem{CodeSelectorValue, x.Node, x.Path + ": may name only values of the LabelDefinition: " + ValueList(allowed)})
			continue
		}
		s[key] = e
	}
	return s, problems
}

// syntax says what an expression for a label key must be.
func syntax(key, text string) string {
	if key == selector.Group {
		return "must be a group path, In [<path>, ...], NotIn [<path>, ...], Under [<path>, ...], Exists or DoesNotExist"
	}
	if e, ok := selector.Parse(selector.Group, text); ok && e.Op == selector.Under {
		return "Under is allowed only for " + selector.Group
	}
	return "must be a value, In [<value>, ...], NotIn [<value>, ...], Exists or DoesNotExist"
}

// AllowedValues returns the values that the LabelDefinition of a label
// allows, false if any value is allowed or the values are not known.
func AllowedValues(ix *index.Index, label string) ([]string, bool) {
	d := LabelDefinition(ix, label)
	if d == nil || !d.Values.Set() {
		return nil, false
	}
	out := make([]string, 0, len(d.Values.V))
	for _, v := range d.Values.V {
		if !v.Set() {
			return nil, false
		}
		out = append(out, v.V)
	}
	return out, true
}

// LabelDefinition returns the definition of a label, nil if it has none. One
// whose name is no name (LOAD_NAME) defines no label.
func LabelDefinition(ix *index.Index, label string) *model.LabelDefinition {
	if !model.ValidName(label) {
		return nil
	}
	return ix.LabelDefinitions[label]
}

// ValueList writes the values that a LabelDefinition allows.
func ValueList(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func quote(s string) string { return `"` + s + `"` }
