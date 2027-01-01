package oas

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
)

// queryName is a name of the query, folded as a backend may read it: the
// whole name up to its first index and with that index (NameParts.Keys),
// and the part before its first [ for a deepObject.
type queryName struct {
	name, base                        string
	foldedName, foldIndexed, foldBase string
}

// queryNames folds the names of the query once per request.
func (s *sent) queryNames() []queryName {
	if s.folded == nil && len(s.query) > 0 {
		s.folded = make([]queryName, 0, len(s.query))
		for key := range s.query {
			base, _, _ := strings.Cut(key, "[")
			folded, indexed := oasload.PartsOf(key).Keys()
			s.folded = append(s.folded, queryName{name: key, base: base, foldedName: folded, foldIndexed: indexed, foldBase: oasload.FoldQuery(base)})
		}
	}
	return s.folded
}

// alias finds a name of the request that a backend may read as the
// parameter p although the request spells it otherwise (spec 010,
// Parameters): ASP.NET Core reads query names in any case, PHP reads ., a
// space and [ in a name as _, qs and others read name[] as name, and CGI
// and WSGI read - and _ in a header name alike. A name that the operation
// declares is no alias. Sent alone, an alias breaks the rule alias at p;
// next to the name of p, repeated. Each switch turns off only its own
// rule: under rules.repeated: allow, an alias next to the name of p breaks
// alias, and under rules.alias: allow it still breaks repeated there. With
// both, an alias is an undeclared name.
func (s *sent) alias(p *openapi3.Parameter, params []*openapi3.Parameter) *Violation {
	if s.options.AllowAlias && s.options.AllowRepeated {
		return nil
	}
	var own, other bool
	switch p.In {
	case openapi3.ParameterInQuery:
		own, other = s.queryAlias(p, params)
	case openapi3.ParameterInHeader:
		want := foldHeader(p.Name)
		for name := range s.header {
			switch {
			case strings.EqualFold(name, p.Name):
				own = true
			case foldHeader(name) == want && !declaredIn(params, openapi3.ParameterInHeader, name):
				other = true
			}
		}
	case openapi3.ParameterInCookie:
		want := foldCookie(p.Name)
		for _, c := range s.cookies {
			switch {
			case c.Name == p.Name:
				own = true
			case foldCookie(c.Name) == want && !declaredIn(params, openapi3.ParameterInCookie, c.Name):
				other = true
			}
		}
	}
	switch {
	case other && own && !s.options.AllowRepeated:
		return at(p, nil, RuleRepeated)
	case other && !s.options.AllowAlias:
		return at(p, nil, RuleAlias)
	}
	return nil
}

// queryAlias reports whether the query holds a name of p, and whether it
// holds an alias of one. The names of p are its own; for a query object
// with style form and explode true, those of its properties; a deepObject
// writes its name before a [. A name meets a declared name by DeclaredKey.
func (s *sent) queryAlias(p *openapi3.Parameter, params []*openapi3.Parameter) (own, other bool) {
	sm, err := p.SerializationMethod()
	if err != nil {
		return false, false
	}
	names := []string{p.Name}
	deep := sm.Style == openapi3.SerializationDeepObject
	if p.Content == nil && oasload.ShapeOf(p.Schema) == openapi3.TypeObject && sm.Style == openapi3.SerializationForm && sm.Explode {
		names = declaredNames(p.Schema, nil)
	}
	for _, name := range names {
		want := oasload.DeclaredKey(name)
		mine, alias := false, false
		for _, q := range s.queryNames() {
			key, meets := q.name, q.foldedName == want || q.foldIndexed == want
			if deep {
				key, meets = q.base, q.foldBase == want || q.foldedName == want
			}
			switch {
			case key == name:
				mine = true
			case meets && !declaredQuery(params, q.name):
				alias = true
			}
		}
		own, other = own || mine && alias, other || alias
	}
	return own, other
}

// declaredIn reports whether the operation declares a header or a cookie
// of this name; header names are compared without regard to case.
func declaredIn(params []*openapi3.Parameter, in, name string) bool {
	for _, o := range params {
		switch {
		case o.In != in:
		case in == openapi3.ParameterInHeader && strings.EqualFold(o.Name, name), in != openapi3.ParameterInHeader && o.Name == name:
			return true
		}
	}
	return false
}

// declaredQuery reports whether a name of the query belongs to a declared
// parameter: its name, a key of a deepObject, or a property of a query
// object with style form and explode true.
func declaredQuery(params []*openapi3.Parameter, key string) bool {
	for _, o := range params {
		if o.In != openapi3.ParameterInQuery {
			continue
		}
		if o.Name == key || deepObject(o) && strings.HasPrefix(key, o.Name+"[") {
			return true
		}
		if sm, err := o.SerializationMethod(); err == nil && o.Content == nil && sm.Style == openapi3.SerializationForm && sm.Explode &&
			oasload.ShapeOf(o.Schema) == openapi3.TypeObject && declares(o.Schema, key) {
			return true
		}
	}
	return false
}

// declaredNames adds the names of the properties that a schema or one of
// its allOf, anyOf or oneOf members declares.
func declaredNames(sr *openapi3.SchemaRef, out []string) []string {
	oasload.EachMember(sr, func(s *openapi3.Schema) bool {
		for name := range s.Properties {
			out = append(out, name)
		}
		return false
	})
	return out
}

// bodyAlias finds a query name that the operation does not declare and
// that a backend may read as a property at the top of a JSON, a form or a
// multipart body of the operation (spec 010, Undeclared parameters and
// headers): Laravel's input() fills the names that the body lacks from the
// query, so the value would reach the backend unchecked. It breaks alias at
// that property.
func bodyAlias(op *openapi3.Operation, params []*openapi3.Parameter, query url.Values) *Violation {
	if len(query) == 0 || op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	sent := map[string]bool{}
	for key := range query {
		if !declaredQuery(params, key) {
			base, _, _ := strings.Cut(key, "[")
			sent[oasload.FoldQuery(base)] = true
			if _, indexed := oasload.PartsOf(key).Keys(); indexed != "" {
				sent[indexed] = true
			}
		}
	}
	if len(sent) == 0 {
		return nil
	}
	var names []string
	for key, mt := range op.RequestBody.Value.Content {
		if mt != nil && mt.Schema != nil && (oasload.JSONType(strings.ToLower(key)) || fieldsKey(key)) {
			names = declaredNames(mt.Schema, names)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if sent[oasload.DeclaredKey(name)] {
			return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: "/" + oasload.EscapeToken(name), Rule: RuleAlias}
		}
	}
	return nil
}

// fieldsKey reports whether a key of a content map reads a form or a
// multipart body (KeyKinds).
func fieldsKey(key string) bool {
	return slices.ContainsFunc(oasload.KeyKinds(key), func(k oasload.BodyKind) bool { return k == oasload.KindForm || k == oasload.KindMultipart })
}

// overrideHeaders are the headers with which a client can ask a backend to
// run a POST as another method: Symfony, Express, ASP.NET Core and Rack
// read the first, OData the second, others the third.
var overrideHeaders = []string{"X-HTTP-Method-Override", "X-HTTP-Method", "X-Method-Override"}

// overridden finds, in a POST, a header of overrideHeaders or a query name
// _method that names another method and that the operation does not
// declare (spec 010, Method override). Symfony and Laravel would run the
// operation of that method, whose check never ran. A name that a backend
// may read as one of them counts as it.
func overridden(params []*openapi3.Parameter, query url.Values, header http.Header) *Violation {
	other := func(values []string) bool {
		return slices.ContainsFunc(values, func(v string) bool {
			m := strings.TrimSpace(v)
			return m != "" && !strings.EqualFold(m, http.MethodPost)
		})
	}
	for _, name := range overrideHeaders {
		if declaredIn(params, openapi3.ParameterInHeader, name) {
			continue
		}
		want := foldHeader(name)
		for h, values := range header {
			if foldHeader(h) == want && other(values) {
				return &Violation{Code: CodeInvalid, Status: 400, In: InHeader, At: name, Rule: RuleMethodOverride}
			}
		}
	}
	const field = "_method"
	if declaredQuery(params, field) {
		return nil
	}
	for key, values := range query {
		if oasload.FoldQuery(key) == oasload.FoldQuery(field) && other(values) {
			return &Violation{Code: CodeInvalid, Status: 400, In: InQuery, At: field, Rule: RuleMethodOverride}
		}
	}
	return nil
}
