package oas

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// bodies checks request bodies against the schemas that the load compiled
// (spec 010, Checking OpenAPI requests).
type bodies struct{ *oasload.Bodies }

// jsonKey reports whether a JSON request can meet the media type key of a
// content map (lookupContent): one of its media ranges is JSON.
func jsonKey(key string) bool {
	return slices.ContainsFunc(oasload.MediaRanges(key), oasload.JSONRange)
}

// check decodes a JSON body, which ScanJSON has accepted, and checks it
// against the schema of its media type. The violation names no value and no
// property that the document does not declare. A check that would do more
// work than bodyWork allows is request_too_complex. The error is a failure
// of the check itself, never a violation, also once ctx ends: the check
// stops then, so that it gives back its memory and its CPU.
func (b *bodies) check(ctx context.Context, mt *openapi3.MediaType, body []byte) (*Violation, error) {
	sch := b.Schemas[mt]
	if sch == nil {
		if mt == nil || mt.Schema == nil {
			return nil, nil
		}
		return nil, errors.New("oas: the media type has no compiled schema")
	}
	v, err := decodeJSON(body)
	if err != nil {
		// Never the text of err: it can quote the body.
		return nil, errors.New("oas: a body that ScanJSON accepted does not decode")
	}
	work := bodyWork(v, len(body))
	return b.validate(ctx, sch, []*openapi3.Schema{mt.Schema.Value}, v, &work)
}

// validate checks a decoded body against its compiled schema within the
// units of *work, as check does, and leaves in *work the units that the
// check left, for the next check of the same body on the same bound. top
// holds the schemas on the value of the body, from which the check of names
// in another case reads what an object declares (CaseCheck); none for a
// body that has no objects.
func (b *bodies) validate(ctx context.Context, sch *jsonschema.Schema, top []*openapi3.Schema, v any, work *int64) (*Violation, error) {
	ctx, cc := withCaseCheck(ctx, top, v, b.Declared)
	left, err := sch.ValidateFirstLeft(ctx, v, *work)
	*work = left
	if cc != nil && cc.At != nil {
		// The place is the object, or the parent of a name above it that
		// the document does not declare; the rule stays nameCase.
		return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: oasload.Pointer(cc.At[:b.declaredPrefix(cc.At, v)]), Rule: RuleNameCase}, nil
	}
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, jsonschema.ErrTooManySchemas):
		return tooManySchemas(InBody, ""), nil
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return nil, errors.New("oas: the check of the body ended at the time limit")
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return nil, errors.New("oas: the check of the body failed")
	}
	return b.violation(ve, v)
}

// violation maps the error of ValidateFirst to the place and rule of a
// Violation (spec 010, Errors). It walks the error by the types of its
// kinds and reads no field that can hold a value of the request. It descends
// through the kinds that only group others and stops at those whose causes
// are alternatives (oneOf, anyOf, not, propertyNames, contains): the rule is
// then that keyword at that place.
func (b *bodies) violation(root *jsonschema.ValidationError, value any) (*Violation, error) {
	path := []*jsonschema.ValidationError{root}
	e := root
	for descend(e.ErrorKind) && len(e.Causes) > 0 {
		e = firstCause(e.Causes)
		path = append(path, e)
	}
	loc := e.InstanceLocation
	var rule string
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		rule = "required"
		if len(k.Missing) > 0 { // a name from required, hence one the document declares
			loc = append(slices.Clip(loc), k.Missing[0])
		}
	case *kind.Enum:
		rule = "enum"
		if t := oasload.PointerTokens(e.SchemaURL); len(t) >= 2 && t[0] == "$defs" && strings.HasPrefix(t[1], oasload.DefDiscriminator) {
			rule = "discriminator"
		}
	default:
		var ok bool
		if rule, ok = ruleOf(e.ErrorKind); !ok {
			return nil, fmt.Errorf("oas: the check of the body ended with %T", e.ErrorKind)
		}
	}
	keep := b.declaredPrefix(loc, value)
	if keep < len(loc) {
		rule = undeclaredRule(path, keep)
	}
	return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: oasload.Pointer(loc[:keep]), Rule: rule}, nil
}

// descend reports whether the violation of an error is one of its causes.
func descend(k jsonschema.ErrorKind) bool {
	switch k.(type) {
	case *kind.Schema, *kind.Group, *kind.Reference, *kind.AllOf:
		return true
	}
	return false
}

// firstCause picks the cause with the first place, and among causes at the
// same place the one with the first schema location. ValidateFirst gives
// several causes only where it checks the keywords of one schema, or the
// entries of a map of the schema such as patternProperties; the order of a
// map is random, so the pick must not depend on the order of the causes.
func firstCause(causes []*jsonschema.ValidationError) *jsonschema.ValidationError {
	return slices.MinFunc(causes, func(a, b *jsonschema.ValidationError) int {
		if c := slices.CompareFunc(a.InstanceLocation, b.InstanceLocation, compareTokens); c != 0 {
			return c
		}
		return strings.Compare(a.SchemaURL, b.SchemaURL)
	})
}

// compareTokens orders array indexes by number and other tokens as strings.
func compareTokens(a, b string) int {
	i, errA := strconv.Atoi(a)
	j, errB := strconv.Atoi(b)
	if errA == nil && errB == nil {
		return cmp.Compare(i, j)
	}
	return strings.Compare(a, b)
}

// ruleOf names the keyword of a kind that is its own violation.
func ruleOf(k jsonschema.ErrorKind) (string, bool) {
	switch k.(type) {
	case *kind.FalseSchema:
		return "false", true
	case *kind.Not:
		return "not", true
	case *kind.Type, *kind.Const, *kind.Format,
		*kind.MinProperties, *kind.MaxProperties, *kind.AdditionalProperties, *kind.PropertyNames,
		*kind.MinItems, *kind.MaxItems, *kind.UniqueItems, *kind.AdditionalItems,
		*kind.Contains, *kind.MinContains, *kind.MaxContains,
		*kind.MinLength, *kind.MaxLength, *kind.Pattern,
		*kind.ContentEncoding, *kind.ContentMediaType, *kind.ContentSchema,
		*kind.Minimum, *kind.Maximum, *kind.ExclusiveMinimum, *kind.ExclusiveMaximum, *kind.MultipleOf,
		*kind.AnyOf, *kind.OneOf:
		// The first token of these is a fixed keyword; none holds a value.
		return k.KeywordPath()[0], true
	case *kind.DependentRequired:
		return "dependentRequired", true // its second token is a property name
	case *kind.Dependency:
		return "dependencies", true
	}
	return "", false
}

// declaredPrefix gives the number of tokens of loc that can be named: it
// stops at the first token that is neither an index of an array of the
// value nor a property name that the document declares.
func (b *bodies) declaredPrefix(loc []string, value any) int {
	for i, tok := range loc {
		switch v := value.(type) {
		case []any:
			if n, err := strconv.Atoi(tok); err == nil && n >= 0 && n < len(v) && strconv.Itoa(n) == tok {
				value = v[n]
				continue
			}
		case map[string]any:
			if b.Declared[tok] {
				value = v[tok]
				continue
			}
		}
		return i
	}
	return len(loc)
}

// undeclaredRule names the keyword that took the check into the property
// at loc[keep], whose name the document does not declare: additionalProperties,
// patternProperties or unevaluatedProperties. It finds in path the first
// error below that property and reads the keywords between the schema of
// the error above it and the schema of that error.
func undeclaredRule(path []*jsonschema.ValidationError, keep int) string {
	const fallback = "additionalProperties"
	for i := 1; i < len(path); i++ {
		if len(path[i].InstanceLocation) <= keep {
			continue
		}
		above := path[i-1]
		base := above.SchemaURL
		if r, ok := above.ErrorKind.(*kind.Reference); ok {
			base = r.URL // the causes of a $ref are in the schema it refers to
		}
		top, below := oasload.PointerTokens(base), oasload.PointerTokens(path[i].SchemaURL)
		if len(below) < len(top) || !slices.Equal(below[:len(top)], top) {
			return fallback
		}
		at := len(above.InstanceLocation)
		steps := below[len(top):]
		for j := 0; j < len(steps); j++ {
			switch kw := steps[j]; kw {
			case "properties", "patternProperties", "prefixItems":
				if at == keep {
					if kw == "patternProperties" {
						return kw
					}
					return fallback
				}
				at++
				j++ // the name, pattern or index
			case "additionalProperties", "unevaluatedProperties", "items", "unevaluatedItems", "contains", "additionalItems":
				if at == keep {
					if kw == "unevaluatedProperties" {
						return kw
					}
					return fallback
				}
				at++
			case "allOf", "anyOf", "oneOf", "dependentSchemas", "$defs":
				j++ // the index or name; the value stays the same
			case "not", "if", "then", "else", "propertyNames", "contentSchema":
			default:
				return fallback
			}
		}
		return fallback
	}
	return fallback
}
