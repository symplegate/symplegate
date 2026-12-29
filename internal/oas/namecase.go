package oas

import (
	"maps"
	"slices"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/message"
)

// RuleNameCase is a name of a body or of the JSON value of a parameter that
// matches a property declared on its object only under Unicode case folding
// (spec 010, Names in another case).
const RuleNameCase = "nameCase"

// nameCaseVocabulary adds the check of RuleNameCase to every converted
// schema with the keyword nameCase, which lists the names that the schema
// and the schemas on its value declare (schemasOnValue). It is a vocabulary of
// the library, so the compiler hands it each schema. ASP.NET Core and
// Jackson can bind such a name to the declared property, whose check the
// body would then pass by.
var nameCaseVocabulary = &jsonschema.Vocabulary{
	URL: "https://bodies.gatewright.invalid/vocab/name-case",
	Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
		names, _ := obj[RuleNameCase].([]any)
		if len(names) == 0 {
			return nil, nil
		}
		e := newNameCase(len(names))
		for _, n := range names {
			name, _ := n.(string)
			e.declare(name)
		}
		return e, nil
	},
}

// nameCase checks the names of an object against the names declared on it.
type nameCase struct {
	declared map[string]bool // the names of the properties
	folded   map[string]bool // the same, folded
	longest  int             // the bytes of the longest name that can fold to one of folded
}

// newNameCase gives a nameCase for about n names.
func newNameCase(n int) *nameCase {
	return &nameCase{declared: make(map[string]bool, n), folded: make(map[string]bool, n)}
}

// declare adds a declared name. Folding makes a letter at most three times
// shorter, as the Kelvin sign of 3 bytes becomes K (TestFoldShrinks), so a
// name more than three times as long as the longest folded name folds to
// none of them.
func (e *nameCase) declare(name string) {
	f := foldCase(name)
	e.declared[name] = true
	e.folded[f] = true
	e.longest = max(e.longest, maxFoldShrink*len(f))
}

// maxFoldShrink is the most that appendFold shortens a letter: from 3
// bytes to 1.
const maxFoldShrink = 3

func (e *nameCase) Validate(ctx *jsonschema.ValidatorContext, v any) {
	obj, ok := v.(map[string]any)
	if !ok || !ctx.Take(e.foldUnits(obj)) {
		return
	}
	if e.clash(obj) {
		ctx.AddError(nameCaseKind{})
	}
}

// foldUnits gives the units of work of folding the names of an object that
// clash may fold, before it folds them, whatever name it stops at (spec
// 010, Memory): one for each foldBytesPerUnit bytes, where a byte outside
// ASCII counts foldWeight, because foldRune looks each such letter up in
// the tables of Unicode. The check counts one unit for each name already.
func (e *nameCase) foldUnits(obj map[string]any) int {
	n := 0
	for name := range obj {
		if len(name) > e.longest {
			continue
		}
		n += len(name)
		for i := range len(name) {
			if name[i] >= utf8.RuneSelf {
				n += foldWeight - 1
			}
		}
	}
	return n / foldBytesPerUnit
}

// A byte of ASCII took about 0.6 ns to fold, a byte of Cyrillic 10.7 and
// of Chinese 5, so 64 bytes of ASCII or 4 of Cyrillic take about as long as
// a unit of other work (tested, 2026-12-29).
const (
	foldBytesPerUnit = 64
	foldWeight       = 16
)

// clash reports whether an object has a name that is not declared but
// matches a declared one once folded.
func (e *nameCase) clash(obj map[string]any) bool {
	var buf [64]byte
	for name := range obj {
		// A longer name is neither declared nor folds to a declared one,
		// and is neither hashed nor folded: a long name costs nothing.
		if len(name) > e.longest || e.declared[name] {
			continue
		}
		// A map lookup with a converted slice copies nothing.
		if e.folded[string(appendFold(buf[:0], name))] {
			return true
		}
	}
	return false
}

// nameCaseKind is the error of nameCase. It holds no name: the place is
// the object, and the name is one that the document does not declare.
type nameCaseKind struct{}

func (nameCaseKind) KeywordPath() []string { return []string{RuleNameCase} }

func (nameCaseKind) LocalizedString(*message.Printer) string {
	return "a name matches a property only in another case"
}

// maxSameValue bounds the schemas that schemasOnValue gathers for one value; the
// load refuses a schema whose members expand to more (maxExpansion).
const maxSameValue = maxExpansion

// schemasOnValue gives the schemas that check the value of the schemas in set
// itself, the set included, each once: their allOf, anyOf, oneOf, not, if,
// then, else and dependentSchemas, through every $ref. A property counts
// as declared on an object if one of them declares it (spec 010, Names in
// another case): a member of a oneOf or not that fails would otherwise
// swallow the check. Of the branches that a discriminator chooses from,
// only the one that obj chooses counts, and none for a nil obj: the branch
// that a body chooses checks its own names.
func schemasOnValue(set []*openapi3.Schema, obj map[string]any) []*openapi3.Schema {
	seen := make(map[*openapi3.Schema]bool, len(set))
	out := make([]*openapi3.Schema, 0, len(set))
	add := func(s *openapi3.Schema) {
		if s != nil && !seen[s] && len(out) < maxSameValue {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range set {
		add(s)
	}
	for i := 0; i < len(out); i++ {
		s := out[i]
		oneOf, anyOf := s.OneOf, s.AnyOf
		switch keyword, branches := discriminated(s); keyword {
		case "oneOf":
			oneOf = nil
			if m := chosenBranch(s.Discriminator, branches, obj); m != nil {
				add(m.Value)
			}
		case "anyOf":
			anyOf = nil
			if m := chosenBranch(s.Discriminator, branches, obj); m != nil {
				add(m.Value)
			}
		}
		for _, list := range []openapi3.SchemaRefs{s.AllOf, anyOf, oneOf, {s.Not, s.If, s.Then, s.Else}} {
			for _, m := range list {
				if m != nil {
					add(m.Value)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(s.DependentSchemas)) {
			if m := s.DependentSchemas[name]; m != nil {
				add(m.Value)
			}
		}
	}
	return out
}

// discriminated gives the keyword and the branches that the discriminator
// of s chooses from, as the conversion of bodies takes them: the oneOf, or
// else the anyOf, if the mapping or the component name of a branch names
// one. The keyword is "" for none.
func discriminated(s *openapi3.Schema) (string, openapi3.SchemaRefs) {
	d := s.Discriminator
	if d == nil || d.PropertyName == "" {
		return "", nil
	}
	branches, keyword := s.OneOf, "oneOf"
	if len(branches) == 0 {
		branches, keyword = s.AnyOf, "anyOf"
	}
	if len(branches) > 0 && (len(d.Mapping) > 0 || slices.ContainsFunc(branches, func(b *openapi3.SchemaRef) bool { return b != nil && componentName(b.Ref) != "" })) {
		return keyword, branches
	}
	return "", nil
}

// chosenBranch gives the schema that the discriminator property of obj
// chooses through the mapping, which the load fills with the component name
// of each branch (chosenMember), or nil.
func chosenBranch(d *openapi3.Discriminator, branches openapi3.SchemaRefs, obj map[string]any) *openapi3.SchemaRef {
	value, ok := obj[d.PropertyName].(string)
	if !ok {
		return nil
	}
	return chosenMember(d, branches, value)
}

// declaredOn gives, sorted, the names of the properties that the schemas on
// one value declare, with the property of each discriminator.
func declaredOn(on []*openapi3.Schema) []string {
	names := map[string]bool{}
	for _, s := range on {
		for name := range s.Properties {
			names[name] = true
		}
		if d := s.Discriminator; d != nil && d.PropertyName != "" {
			names[d.PropertyName] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// caseClash reports whether the JSON value of a parameter holds, at any
// depth, a name that matches a property declared on its object only under
// case folding, as the vocabulary checks a body. set holds the schemas of
// the value.
func caseClash(set []*openapi3.Schema, v any, depth int) bool {
	if len(set) == 0 || depth > MaxDepth {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		on := schemasOnValue(set, x)
		names := declaredOn(on)
		e := newNameCase(len(names))
		for _, name := range names {
			e.declare(name)
		}
		if e.clash(x) {
			return true
		}
		for _, name := range slices.Sorted(maps.Keys(x)) {
			var next []*openapi3.Schema
			for _, s := range on {
				switch {
				case s.Properties[name] != nil:
					next = append(next, s.Properties[name].Value)
				case s.AdditionalProperties.Schema != nil:
					next = append(next, s.AdditionalProperties.Schema.Value)
				}
			}
			if caseClash(next, x[name], depth+1) {
				return true
			}
		}
	case []any:
		on := schemasOnValue(set, nil)
		var next []*openapi3.Schema
		for _, s := range on {
			if s.Items != nil {
				next = append(next, s.Items.Value)
			}
		}
		for _, item := range x {
			if caseClash(next, item, depth+1) {
				return true
			}
		}
	}
	return false
}
