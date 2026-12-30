package oas

import (
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
)

// level is where the check of a parameter stands in its schema. depth
// counts the members it went into; alt is false inside a member of a oneOf
// or anyOf, whose own oneOf and anyOf are left to the library, so that the
// work grows with the members and not with their product; inner is true
// below the parameter itself, whose presence is known; passed holds the
// allOf members that the value has passed.
type level struct {
	depth  int
	alt    bool
	inner  bool
	passed map[passedKey]bool
}

type passedKey struct {
	s   *openapi3.Schema
	alt bool
}

// top is the level of a parameter itself.
var top = level{alt: true}

// alternatives checks an object parameter whose schema has a oneOf, an anyOf
// or an allOf against each member as a parameter of its own (spec 010,
// Parameters). The library decodes a oneOf or an anyOf with the first member
// that reads it, and an allOf with each member in turn, keeping only the
// last; each time it drops the keys that the member does not declare. So it
// lets a value pass that no member accepts, calls it missing, or refuses one
// that a member accepts. A value that no member of a oneOf or anyOf accepts
// breaks that keyword at the parameter, and a oneOf also breaks if two
// members accept it. A oneOf or anyOf with a discriminator is checked
// against the member that the sent property chooses, as a body is; an anyOf
// then breaks anyOf at the parameter, as the library reports it for a JSON
// parameter. Each member of an allOf is checked with its own violations, at
// the same level, so that a oneOf in it is checked too. The keywords next to
// the members are checked as a schema of their own, at the same level. done
// is false for every other parameter.
func (s *sent) alternatives(in *openapi3filter.RequestValidationInput, p *openapi3.Parameter, lv level) (done bool, v *Violation, err error) {
	if lv.depth > maxDecodeDepth || p.Content != nil || p.Schema == nil || p.Schema.Value == nil || shapeOf(p.Schema) != openapi3.TypeObject {
		return false, nil, nil
	}
	sch := p.Schema.Value
	var members openapi3.SchemaRefs
	var keyword string
	switch {
	case lv.alt && len(sch.OneOf) > 0:
		members, keyword = sch.OneOf, "oneOf"
	case lv.alt && len(sch.AnyOf) > 0:
		members, keyword = sch.AnyOf, "anyOf"
	case len(sch.AllOf) > 0:
		members, keyword = sch.AllOf, "allOf"
	default:
		return false, nil, nil
	}
	if !lv.inner {
		if !s.objectSent(p) {
			if p.Required {
				return true, at(p, nil, RuleRequired), nil
			}
			return true, nil, nil
		}
		lv.inner, lv.passed = true, map[passedKey]bool{}
	}
	rest := *sch
	switch keyword {
	case "oneOf":
		rest.OneOf, rest.Discriminator = nil, nil
	case "anyOf":
		rest.AnyOf, rest.Discriminator = nil, nil
	case "allOf":
		rest.AllOf = nil
	}
	if v, err := s.check(in, withSchema(p, &rest), lv); v != nil || err != nil {
		return true, v, err
	}
	member := lv
	member.depth++
	if keyword == "allOf" {
		for _, m := range members {
			if m == nil || m.Value == nil || lv.passed[passedKey{m.Value, lv.alt}] {
				continue // a member that the value has passed passes again
			}
			if v, err := s.check(in, withSchema(p, m.Value), member); v != nil || err != nil {
				return true, v, err
			}
			lv.passed[passedKey{m.Value, lv.alt}] = true
		}
		return true, nil, nil
	}
	member.alt = false
	if d := sch.Discriminator; d != nil && d.PropertyName != "" {
		value, ok := s.property(p, d.PropertyName)
		if !ok {
			return true, at(p, []string{d.PropertyName}, RuleRequired), nil
		}
		m := chosenMember(d, members, value)
		if m == nil || m.Value == nil {
			return true, at(p, []string{d.PropertyName}, "discriminator"), nil
		}
		v, err := s.check(in, withSchema(p, m.Value), member)
		if v != nil && keyword == "anyOf" {
			v = at(p, nil, keyword)
		}
		return true, v, err
	}
	accepted := 0
	for _, m := range members {
		if m == nil || m.Value == nil {
			continue
		}
		v, err := s.check(in, withSchema(p, m.Value), member)
		if err != nil {
			return true, nil, err
		}
		if v == nil {
			accepted++
		}
	}
	if accepted == 0 || keyword == "oneOf" && accepted > 1 {
		return true, at(p, nil, keyword), nil
	}
	return true, nil, nil
}

// withSchema gives p with a copy of a schema as its own. The copy is an
// object, as p is, and keeps every name the request sends unless it says
// otherwise: the library then hands a member's required the names that
// only the schema around it declares, instead of dropping them.
func withSchema(p *openapi3.Parameter, s *openapi3.Schema) *openapi3.Parameter {
	cp := *s
	if cp.Type == nil {
		cp.Type = &openapi3.Types{openapi3.TypeObject}
	}
	if cp.AdditionalProperties.Has == nil && cp.AdditionalProperties.Schema == nil {
		keep := true
		cp.AdditionalProperties.Has = &keep
	}
	q := *p
	q.Schema = &openapi3.SchemaRef{Value: &cp}
	return &q
}

// objectSent reports whether the request sends an object parameter: a key
// of a deepObject, a declared property of a query object with style form
// and explode true, or else the parameter itself.
func (s *sent) objectSent(p *openapi3.Parameter) bool {
	sm, err := p.SerializationMethod()
	if err != nil || p.In != openapi3.ParameterInQuery {
		return s.present(p)
	}
	switch {
	case sm.Style == openapi3.SerializationDeepObject:
		for key := range s.query {
			if strings.HasPrefix(key, p.Name+"[") {
				return true
			}
		}
		return false
	case sm.Style == openapi3.SerializationForm && sm.Explode:
		for key := range s.query {
			if declares(p.Schema, key) {
				return true
			}
		}
		return false
	}
	return s.present(p)
}

// property gives the sent value of a property of an object parameter, and
// whether the request sends it.
func (s *sent) property(p *openapi3.Parameter, name string) (string, bool) {
	sm, err := p.SerializationMethod()
	if err != nil {
		return "", false
	}
	first := func(vs []string) (string, bool) {
		if len(vs) == 0 {
			return "", false
		}
		return vs[0], true
	}
	switch {
	case p.In != openapi3.ParameterInQuery:
	case sm.Style == openapi3.SerializationDeepObject:
		return first(s.query[p.Name+"["+name+"]"])
	case sm.Style == openapi3.SerializationForm && sm.Explode:
		return first(s.query[name])
	}
	keys, vals, _ := s.objectPairs(p, sm)
	for i, k := range keys {
		if k == name {
			return vals[i], true
		}
	}
	return "", false
}

// chosenMember gives the member that a value of the discriminator chooses
// through the mapping, which the load fills with the component name of
// each member (parameterSchemas), or nil.
func chosenMember(d *openapi3.Discriminator, members openapi3.SchemaRefs, value string) *openapi3.SchemaRef {
	m, ok := d.Mapping[value]
	if !ok {
		return nil
	}
	if i := branchIndex(members, (*openapi3.SchemaRef)(&m)); i >= 0 {
		return members[i]
	}
	if m.Value != nil {
		return (*openapi3.SchemaRef)(&m) // a schema outside the members
	}
	return nil
}
