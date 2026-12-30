package oas

import (
	"context"
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
)

// RuleNameCase is a name of a body or of the JSON value of a parameter that
// matches a property declared on its object only under Unicode case folding
// (spec 010, Names in another case).
const RuleNameCase = oasload.RuleNameCase

// nameCaseAllowed is the key of the value that the check puts into the
// context of a body for rules.nameCase: allow. The compiled schemas carry
// the keyword nameCase for every configuration of a document, so the
// switch reaches it through the context of the check.
type nameCaseAllowed struct{}

// allowNameCase gives the context of the check of a body under
// rules.nameCase: allow.
func allowNameCase(ctx context.Context) context.Context {
	return context.WithValue(ctx, nameCaseAllowed{}, true)
}

// withCaseCheck gives the context of the check of value against the
// schemas top, and the CaseCheck in it; nil under rules.nameCase: allow
// and for a body without schemas, as a text body.
func withCaseCheck(ctx context.Context, top []*openapi3.Schema, value any, declared map[string]bool) (context.Context, *oasload.CaseCheck) {
	if len(top) == 0 || ctx.Value(nameCaseAllowed{}) != nil {
		return ctx, nil
	}
	cc := &oasload.CaseCheck{Top: top, Value: value, Declared: declared}
	return context.WithValue(ctx, oasload.CaseCheckKey{}, cc), cc
}

// clash reports whether an object has a name that is not declared but
// matches a declared one once folded.
func clash(e *oasload.NameCase, obj map[string]any) bool {
	found := false
	e.Clashes(obj, func(string) bool {
		found = true
		return false
	})
	return found
}

// caseClash reports whether the JSON value of a parameter holds, at any
// depth, a name that matches a property declared on its object only under
// case folding, as the vocabulary checks a body. set holds the schemas of
// the value. It follows properties, additionalProperties and items, which
// the load bounds as it bounds the schemas on one value (maxExpansion), so
// SchemasOnValue leaves none out.
func caseClash(set []*openapi3.Schema, v any, depth int) bool {
	if len(set) == 0 || depth > MaxDepth {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		on, _ := oasload.SchemasOnValue(set, x)
		names := oasload.DeclaredOn(on)
		e := oasload.NewNameCase(len(names))
		for _, name := range names {
			e.Declare(name)
		}
		if clash(e, x) {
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
		on, _ := oasload.SchemasOnValue(set, nil)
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
