package oas

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	counted "github.com/andreaseri/gatewright/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The rules of a parameter that are not keywords of JSON Schema.
const (
	// RuleRepeated is a parameter sent more than once where the validator
	// and the backend could pick different values.
	RuleRepeated = "repeated"
	// RuleStyle is a value that does not have the form of its style, e.g.
	// a matrix parameter without its prefix.
	RuleStyle = "style"
	// RuleAllowEmptyValue is an empty value of a parameter that does not
	// allow one.
	RuleAllowEmptyValue = "allowEmptyValue"
	// RuleAlias is a name that a backend may read as a declared parameter
	// although the request spells it otherwise, e.g. PAGE_SIZE or page.size
	// for page_size, or a query name that it may read as a property of the
	// body.
	RuleAlias = "alias"
	// RuleMethodOverride is a POST that asks the backend to run it as
	// another method.
	RuleMethodOverride = "methodOverride"
)

const ruleAdditionalProperties = "additionalProperties"

// paramOptions are the options of the library's check of a parameter: no
// defaults are set, the check stops at the first violation, and the value
// is part of a request, in which a required readOnly property may be
// missing (spec 010, readOnly). The library checks a parameter of a 3.1
// document with its own validator, because the check gets no route.
//
// The text of each error is a fixed sentence (errorText), because the
// check never reads it (violation). Else the library writes the schema and
// the value as JSON into the text of each error, and a failed oneOf copies
// the texts of all its members into its own: a string of 40 KB against a
// oneOf of 98 members of 100 members each took 1.4 to 1.9 s and 3 GB
// (spec 010, Memory).
var paramOptions = &openapi3filter.Options{
	SkipSettingDefaults: true,
	SchemaValidationOptions: []openapi3.SchemaValidationOption{
		openapi3.VisitAsRequest(), openapi3.DisableReadOnlyValidation(),
		openapi3.SetSchemaErrorMessageCustomizer(func(*openapi3.SchemaError) string { return errorText }),
	},
}

// errorText is the text of each error of the library's check of a
// parameter.
const errorText = "oas: the value of a parameter breaks its schema"

// patterns holds the patterns of the schemas of the parameters, compiled
// once at the load with the copy of Go's matcher whose match counts its
// steps (third_party/regexp), by the pattern as the library hands it over.
type patterns map[string]*counted.Regexp

// parameterPatterns compiles the pattern of every schema that the check of
// a parameter reads, as the library compiles it (kinPattern).
func parameterPatterns(doc *openapi3.T) patterns {
	out := patterns{}
	seen := map[*openapi3.Schema]bool{}
	for _, p := range parameters(operations(doc)) {
		for _, root := range checkedSchemas(p.p) {
			eachSchema(root, seen, func(s *openapi3.Schema) {
				if _, done := out[s.Pattern]; s.Pattern == "" || done {
					return
				}
				if re, err := counted.Compile(kinPattern(s.Pattern)); err == nil {
					out[s.Pattern] = re
				}
			})
		}
	}
	return out
}

// kinRewrite is the rewrite of the escape \uXXXX that the library applies
// to a pattern before it compiles it (intoGoRegexp, openapi3/schema_pattern.go
// of kin-openapi v0.154.0).
var kinRewrite = regexp.MustCompile(`(?P<replaced_with_slash_x>\\u)(?P<code>[0-9A-F]{4})`)

// kinPattern gives a pattern as the library compiles it.
func kinPattern(p string) string { return kinRewrite.ReplaceAllString(p, `\x{${code}}`) }

// compiler gives the compiler of patterns for the library's check of the
// parameters of one request: each match charges its steps to b, and stops
// once b is spent (spec 010, Memory). A pattern that the load did not
// compile, which no document has, is compiled now, as the library would.
func (ps patterns) compiler(b *schemaBudget) openapi3.RegexCompilerFunc {
	return func(expr string) (openapi3.RegexMatcher, error) {
		re := ps[expr]
		if re == nil {
			var err error
			if re, err = counted.Compile(kinPattern(expr)); err != nil {
				return nil, err
			}
		}
		return boundPattern{re, b}, nil
	}
}

// boundPattern is a pattern whose match charges its steps to the budget of
// the parameters of a request. A match that the budget stops does not
// match; parameters then gives request_too_complex for the parameter.
type boundPattern struct {
	re *counted.Regexp
	b  *schemaBudget
}

func (p boundPattern) MatchString(s string) bool {
	if p.b.left < 0 {
		return false
	}
	matched, ok := p.re.MatchStringCounted(s, p.b)
	return matched && ok
}

// errParameter is a failure of the check of a parameter; it never names the
// error of the library, whose text can quote the request.
var errParameter = errors.New("oas: the check of a parameter ended with an error the validator does not know")

// sent holds the parameters of a request as the library reads them.
type sent struct {
	path    map[string]string // decoded
	query   url.Values
	header  http.Header
	cookies []*http.Cookie
	folded  []queryName // the names of the query, folded once for alias
	options Options
}

// parameters checks the parameters of the operation in its order: those
// of the path unless the operation overrides them, then its own (spec 010,
// What counts as a violation). The query and the cookies must first have a
// syntax that Go reads completely: Go drops a pair it cannot read without
// an error, so the check would see another request than the backend. With
// onlyPath, only the parameters of the path are checked.
func (c *Checker) parameters(route *routers.Route, path map[string]string, u *url.URL, header http.Header, onlyPath bool) (*Violation, error) {
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return &Violation{Code: CodeInvalid, Status: 400, In: InQuery, Rule: queryRule(u.RawQuery)}, nil
	}
	req := &http.Request{Method: route.Method, URL: u, Header: header}
	cookies, ok := readCookies(req)
	if !ok {
		return &Violation{Code: CodeInvalid, Status: 400, In: InCookie, Rule: RuleSyntax}, nil
	}
	s := &sent{path: path, query: query, header: header, cookies: cookies, options: c.options}
	params := effective(route)
	b := &schemaBudget{left: maxParameterSchemas}
	options := *paramOptions
	options.RegexCompiler = c.patterns.compiler(b)
	in := &openapi3filter.RequestValidationInput{
		Request: req, PathParams: path, QueryParams: query,
		Options: &options,
		ParamDecoder: func(p *openapi3.Parameter, values []string) (any, *openapi3.Schema, error) {
			return decodeContent(p, values, b)
		},
	}
	if !onlyPath && route.Method == http.MethodPost && !c.options.AllowMethodOverride {
		if v := overridden(params, query, header); v != nil {
			return v, nil
		}
	}
	for _, p := range params {
		if ignoredHeader(p) || onlyPath && p.In != openapi3.ParameterInPath {
			continue
		}
		if !c.options.AllowRepeated {
			if v := s.repeated(p, params); v != nil {
				return v, nil
			}
		}
		if v := s.alias(p, params); v != nil {
			return v, nil
		}
		// Under rules.repeated: allow, each value of a repeated name or
		// key of p is checked (eachValue).
		v, err := s.eachValue(p, params, b, header, func() (*Violation, error) {
			if !b.parameter(s, p, params) {
				return tooManySchemas(p.In, p.Name), nil
			}
			v, err := s.check(in, p, top)
			// A pattern match that the budget stopped did not match, and
			// a not or an anyOf can turn that into a pass.
			if b.left < 0 {
				return tooManySchemas(p.In, p.Name), nil
			}
			return v, err
		})
		if v != nil || err != nil {
			return v, err
		}
	}
	if !onlyPath && !c.options.AllowAlias {
		return bodyAlias(route.Operation, params, query), nil
	}
	return nil, nil
}

// check checks the value of one parameter: its keys, then the library's
// check, which an object of alternatives replaces.
func (s *sent) check(in *openapi3filter.RequestValidationInput, p *openapi3.Parameter, lv level) (*Violation, error) {
	if v := s.undeclared(p); v != nil {
		return v, nil
	}
	// The library reports a missing content parameter with an error of no
	// type.
	if p.Content != nil && p.Required && !s.present(p) {
		return at(p, nil, RuleRequired), nil
	}
	if done, v, err := s.alternatives(in, p, lv); done {
		return v, err
	}
	if err := openapi3filter.ValidateParameter(context.Background(), in, sentAsRequired(s, p)); err != nil {
		return s.violation(p, s.firstParse(in, p, err))
	}
	return s.contentCase(p), nil
}

// firstParse gives, for a value of an object parameter that the library
// cannot decode, the error of the first property by name that it cannot
// decode. The library walks the properties of an object in the order of a
// Go map, so with two such properties its error would name either, and
// the same request could get two verdicts. Each try keeps one declared
// property on the way down and lets the others pass undecoded; the walk
// stops at the first property that decodes and at the end of the chain.
func (s *sent) firstParse(in *openapi3filter.RequestValidationInput, p *openapi3.Parameter, err error) error {
	var parse *openapi3filter.ParseError
	if !errors.As(err, &parse) || len(parse.Path()) == 0 || p.Content != nil || p.Schema == nil || p.Schema.Value == nil {
		return err
	}
	var chain []string
	for at := p.Schema.Value; at != nil && len(at.Properties) > 0 && len(chain) < maxDecodeDepth; {
		found := false
		for _, name := range slices.Sorted(maps.Keys(at.Properties)) {
			try := openapi3filter.ValidateParameter(context.Background(), in, sentAsRequired(s, withChain(p, append(chain, name))))
			if errors.As(try, &parse) {
				err, found, chain = try, true, append(chain, name)
				break
			}
		}
		if !found {
			break
		}
		at = nil
		if next := p.Schema.Value; next != nil {
			for _, name := range chain {
				if next = next.Properties[name].Value; next == nil {
					break
				}
			}
			at = next
		}
	}
	return err
}

// withChain gives p with a copy of its schema that, along chain, declares
// only the next property of the chain and lets every other property pass
// undecoded.
func withChain(p *openapi3.Parameter, chain []string) *openapi3.Parameter {
	keep := true
	var only func(s *openapi3.Schema, chain []string) *openapi3.Schema
	only = func(s *openapi3.Schema, chain []string) *openapi3.Schema {
		cp := *s
		cp.AdditionalProperties = openapi3.AdditionalProperties{Has: &keep}
		if len(chain) > 0 {
			if ref := s.Properties[chain[0]]; ref != nil && ref.Value != nil {
				cp.Properties = openapi3.Schemas{chain[0]: &openapi3.SchemaRef{Value: only(ref.Value, chain[1:])}}
			}
		}
		return &cp
	}
	q := *p
	q.Schema = &openapi3.SchemaRef{Value: only(p.Schema.Value, chain)}
	return &q
}

// contentCase checks the names of the JSON value of a content parameter, as
// a body is checked, once the rest of its check has passed (spec 010, Names
// in another case): ASP.NET Core, Jackson and Go's encoding/json can bind a
// name in another case to the declared property.
func (s *sent) contentCase(p *openapi3.Parameter) *Violation {
	key, mt := onlyEntry(p.Content)
	if mt == nil || !jsonContent(key) || mt.Schema == nil || mt.Schema.Value == nil {
		return nil
	}
	raw := s.primitive(p)
	var value any
	if raw == "" || json.Unmarshal([]byte(raw), &value) != nil {
		return nil // no value, or one that decodeContent has refused
	}
	if !s.options.AllowNameCase && caseClash([]*openapi3.Schema{mt.Schema.Value}, value, 0) {
		return at(p, nil, RuleNameCase)
	}
	return nil
}

// readCookies reads the cookies as the library does, and reports false if
// a line holds a pair that Go refuses or drops.
func readCookies(req *http.Request) ([]*http.Cookie, bool) {
	n := 0
	for _, line := range req.Header.Values("Cookie") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cs, err := http.ParseCookie(line)
		if err != nil {
			return nil, false
		}
		n += len(cs)
	}
	cookies := req.Cookies()
	// Go drops all cookies of a request that has more than it allows.
	return cookies, len(cookies) == n
}

// queryRule gives the rule of a query that url.ParseQuery refuses (spec
// 010, Query and cookie syntax). Go refuses a query of more pieces than it
// reads before it reads a pair, which is syntax. Else the first pair with
// a fault counts, as in a form (formReader.scan): a ; is semicolon, an
// invalid escape syntax.
func queryRule(raw string) string {
	if _, err := url.ParseQuery(strings.Repeat("&", strings.Count(raw, "&"))); err != nil {
		return RuleSyntax
	}
	for piece := range strings.SplitSeq(raw, "&") {
		switch {
		case strings.Contains(piece, ";"):
			return RuleSemicolon
		case !validEscapes(piece):
			return RuleSyntax
		}
	}
	return RuleSyntax
}

// validEscapes reports whether every % of a pair of the query starts an
// escape of two hexadecimal digits, as url.QueryUnescape wants it. No
// escape holds the = between name and value, so the pair counts as a
// whole.
func validEscapes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && (i+2 >= len(s) || !hexByte(s[i+1]) || !hexByte(s[i+2])) {
			return false
		}
	}
	return true
}

// effective gives the parameters of an operation in its order.
func effective(route *routers.Route) []*openapi3.Parameter {
	var out []*openapi3.Parameter
	op := route.Operation
	if route.PathItem != nil {
		for _, pr := range route.PathItem.Parameters {
			if pr != nil && pr.Value != nil && op.Parameters.GetByInAndName(pr.Value.In, pr.Value.Name) == nil {
				out = append(out, pr.Value)
			}
		}
	}
	for _, pr := range op.Parameters {
		if pr != nil && pr.Value != nil {
			out = append(out, pr.Value)
		}
	}
	return out
}

// ignoredHeader reports whether OpenAPI requires a header parameter to be
// ignored: Accept, Content-Type and Authorization.
func ignoredHeader(p *openapi3.Parameter) bool {
	if p.In != openapi3.ParameterInHeader {
		return false
	}
	switch http.CanonicalHeaderKey(p.Name) {
	case "Accept", "Content-Type", "Authorization":
		return true
	}
	return false
}

// at makes the violation of a parameter at a place inside its value. The
// place starts with the name of the parameter as the document writes it.
func at(p *openapi3.Parameter, tokens []string, rule string) *Violation {
	return &Violation{Code: CodeInvalid, Status: 400, In: p.In, At: p.Name + pointer(tokens), Rule: rule}
}

// present reports whether the request carries a parameter, as the library
// looks for it.
func (s *sent) present(p *openapi3.Parameter) bool {
	switch p.In {
	case openapi3.ParameterInPath:
		_, ok := s.path[p.Name]
		return ok
	case openapi3.ParameterInQuery:
		_, ok := s.query[p.Name]
		return ok
	case openapi3.ParameterInHeader:
		return len(s.header.Values(p.Name)) > 0
	case openapi3.ParameterInCookie:
		return s.cookieCount(p.Name) > 0
	}
	return false
}

// sentAsRequired gives the parameter that the library checks. A value that
// fits no alternative of an anyOf or oneOf decodes to nothing, which the
// library takes for an empty value, or lets pass with allowEmptyValue,
// unless the parameter is required. A primitive parameter that is sent with
// a value is therefore checked as required.
func sentAsRequired(s *sent, p *openapi3.Parameter) *openapi3.Parameter {
	if p.Required || p.Content != nil || shapeOf(p.Schema) != "" || alternative(p.Schema) == "" || s.primitive(p) == "" {
		return p
	}
	q := *p
	q.Required = true
	return &q
}

// primitive gives the value of a primitive parameter as the library reads
// it, "" for none.
func (s *sent) primitive(p *openapi3.Parameter) string {
	switch p.In {
	case openapi3.ParameterInPath:
		return s.path[p.Name]
	case openapi3.ParameterInQuery:
		if vs := s.query[p.Name]; len(vs) > 0 {
			return vs[0]
		}
	case openapi3.ParameterInHeader:
		return strings.Join(s.header.Values(p.Name), ",")
	case openapi3.ParameterInCookie:
		for _, c := range s.cookies {
			if c.Name == p.Name {
				return c.Value
			}
		}
	}
	return ""
}

func (s *sent) cookieCount(name string) int {
	n := 0
	for _, c := range s.cookies {
		if c.Name == name {
			n++
		}
	}
	return n
}

// ---- repeated parameters and undeclared keys ----

// repeated finds a parameter that is sent more than once where the library
// silently takes one value (spec 010, What counts as a violation): a query
// parameter unless it is an array with explode true, a key of a deepObject
// or of an exploded object, a header that is no array on several lines,
// and a cookie.
func (s *sent) repeated(p *openapi3.Parameter, params []*openapi3.Parameter) *Violation {
	sm, err := p.SerializationMethod()
	if err != nil {
		return nil
	}
	twice := len(s.repeats(p, params)) > 0
	if !twice && p.Content == nil && shapeOf(p.Schema) == openapi3.TypeObject {
		keys, _ := s.objectKeys(p, sm)
		twice = mostOften(keys) > 1
	}
	if twice {
		return at(p, nil, RuleRepeated)
	}
	return nil
}

// explodedKeys gives the keys of the query that the library reads into an
// object parameter with style form and explode true: its properties, and
// for an object that allows other properties every key that names no other
// parameter.
func (s *sent) explodedKeys(p *openapi3.Parameter, params []*openapi3.Parameter) []string {
	var keys []string
	for key := range s.query {
		switch {
		case declares(p.Schema, key):
		case !open(p.Schema):
			continue
		case slices.ContainsFunc(params, func(o *openapi3.Parameter) bool {
			return o != p && o.In == openapi3.ParameterInQuery && o.Name == key
		}):
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

// deepKey is how the library reads the keys of a deepObject parameter.
var deepKey = regexp.MustCompile(`\[(.*?)\]`)

// undeclared finds a key of an object parameter that its schema does not
// declare and does not allow (spec 010, Undeclared parameters and headers):
// the library drops such keys before it checks the value. It names the
// place of the object that holds the key, not the key. A query object with
// style form and explode true has no keys of its own: its properties are
// parameters of the query, and an undeclared one is an undeclared
// parameter.
func (s *sent) undeclared(p *openapi3.Parameter) *Violation {
	if p.Content != nil || p.Schema == nil {
		return nil
	}
	sm, err := p.SerializationMethod()
	if err != nil {
		return nil
	}
	if p.In == openapi3.ParameterInQuery && sm.Style == openapi3.SerializationDeepObject {
		return s.deepKeys(p)
	}
	if shapeOf(p.Schema) != openapi3.TypeObject {
		return nil
	}
	// The library splits the names of an object at U+001F into a path and
	// builds every array on it up to the largest index; a query object
	// with style form and explode true reads every name of the query.
	if p.In == openapi3.ParameterInQuery && sm.Style == openapi3.SerializationForm && sm.Explode {
		for key := range s.query {
			if control(key) {
				return at(p, nil, RuleStyle)
			}
		}
		return nil
	}
	keys, _ := s.objectKeys(p, sm)
	if slices.ContainsFunc(keys, control) {
		return at(p, nil, RuleStyle)
	}
	for _, k := range keys {
		if place, ok := undeclaredAt(p.Schema, []string{k}); ok {
			return at(p, place, ruleAdditionalProperties)
		}
	}
	return nil
}

// deepKeys checks the keys of a deepObject parameter before the library
// reads them (spec 010, Parameters). The library reads text after a ] as
// nothing, an index such as 00 or +0 as 0, and U+001F as a bracket, so two
// different keys could name one place, of which it checks only one while a
// backend may read the other. It also builds every array up to its largest
// index, which the request chooses, before it checks maxItems. So each key
// must be the name with its tokens in brackets and nothing else, a token
// must hold no control character, a token of an array must be an index in
// its plain form, and the indexes of an array must run from 0 without a
// gap: otherwise the rule is style. The walk follows every allOf, anyOf and
// oneOf member that declares a token, because the library may decode the
// value with any of them. An undeclared key of an object that allows no
// other properties is additionalProperties. The place stops before the
// first name or index that the request chose.
func (s *sent) deepKeys(p *openapi3.Parameter) *Violation {
	style := func(place []string) *Violation {
		place = place[:declaredPrefix(p.Schema, place)]
		return at(p, beforeIndex(p.Schema, place), RuleStyle)
	}
	// The indexes of each array, by the tokens of its place joined with
	// U+001F, which no token holds.
	indexes := map[string]map[string]bool{}
	places := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(s.query)) {
		if !strings.HasPrefix(key, p.Name+"[") {
			continue
		}
		var tokens []string
		for _, m := range deepKey.FindAllStringSubmatch(key, -1) {
			tokens = append(tokens, m[1])
		}
		if len(tokens) == 0 {
			continue // the library reads no key from it
		}
		if key != p.Name+"["+strings.Join(tokens, "][")+"]" {
			return style(tokens)
		}
		set := []*openapi3.SchemaRef{p.Schema}
		for i, tok := range tokens {
			if control(tok) {
				return style(tokens[:i])
			}
			if len(set) == 0 {
				continue
			}
			var items []*openapi3.SchemaRef
			named := false
			for _, sr := range set {
				items = allItems(sr, items)
				named = named || hasProperty(sr, tok)
			}
			if len(items) > 0 && !named {
				if !index(tok) {
					return style(tokens[:i])
				}
				place := strings.Join(tokens[:i], urlDecoderDelimiter)
				if indexes[place] == nil {
					indexes[place], places[place] = map[string]bool{}, tokens[:i]
				}
				indexes[place][tok] = true
				set = items
				continue
			}
			var next []*openapi3.SchemaRef
			for _, sr := range set {
				next = allChildren(sr, tok, next)
			}
			if len(next) == 0 {
				for _, sr := range set {
					next = allAdditional(sr, next)
				}
			}
			set = next
		}
		if place, ok := undeclaredAt(p.Schema, tokens); ok {
			return at(p, beforeIndex(p.Schema, place), ruleAdditionalProperties)
		}
	}
	for _, place := range slices.Sorted(maps.Keys(indexes)) {
		set := indexes[place]
		for tok := range set {
			// Distinct indexes that are all below their number run from 0
			// without a gap.
			if n, err := strconv.Atoi(tok); err != nil || n >= len(set) {
				return style(places[place])
			}
		}
	}
	return nil
}

// urlDecoderDelimiter is how the library joins the tokens of a deepObject
// key (openapi3filter/req_resp_decoder.go).
const urlDecoderDelimiter = "\x1f"

// allItems adds the items of a schema that the library may read as an
// array: of the schema itself and of each of its allOf, anyOf and oneOf
// members.
func allItems(sr *openapi3.SchemaRef, out []*openapi3.SchemaRef) []*openapi3.SchemaRef {
	eachMember(sr, func(m *openapi3.Schema) bool {
		if m.Items != nil && m.Type != nil && m.Type.Permits(openapi3.TypeArray) && !m.Type.Permits(openapi3.TypeObject) {
			out = appendNew(out, m.Items)
		}
		return false
	})
	return out
}

// allChildren adds the schemas of a token inside a value, as childOf finds
// them, of the schema and of each of its members.
func allChildren(sr *openapi3.SchemaRef, tok string, out []*openapi3.SchemaRef) []*openapi3.SchemaRef {
	eachMember(sr, func(m *openapi3.Schema) bool {
		if p := m.Properties[tok]; p != nil {
			out = appendNew(out, p)
		}
		if m.Items != nil && m.Type != nil && m.Type.Permits(openapi3.TypeArray) && !m.Type.Permits(openapi3.TypeObject) && index(tok) {
			out = appendNew(out, m.Items)
		}
		return false
	})
	return out
}

// allAdditional adds the schemas of additionalProperties that the library
// may read an undeclared key with: of the schema and of its members.
func allAdditional(sr *openapi3.SchemaRef, out []*openapi3.SchemaRef) []*openapi3.SchemaRef {
	eachMember(sr, func(m *openapi3.Schema) bool {
		if m.AdditionalProperties.Schema != nil {
			out = appendNew(out, m.AdditionalProperties.Schema)
		}
		return false
	})
	return out
}

// eachMember calls fn for a schema and for each schema that its allOf,
// anyOf and oneOf reach, depth first in their order, each once, until fn
// returns true; it reports whether fn did. A schema that two members reach
// is met once, so that the walk takes no longer than the schemas it meets.
func eachMember(sr *openapi3.SchemaRef, fn func(*openapi3.Schema) bool) bool {
	var seen map[*openapi3.Schema]bool
	var walk func(sr *openapi3.SchemaRef, depth int) bool
	walk = func(sr *openapi3.SchemaRef, depth int) bool {
		if sr == nil || sr.Value == nil || depth > maxDecodeDepth || seen[sr.Value] {
			return false
		}
		s := sr.Value
		if fn(s) {
			return true
		}
		if len(s.AllOf)+len(s.AnyOf)+len(s.OneOf) == 0 {
			return false
		}
		if seen == nil {
			seen = map[*openapi3.Schema]bool{}
		}
		seen[s] = true
		for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, m := range list {
				if walk(m, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(sr, 0)
}

// appendNew appends a schema that the list does not hold yet, so that a
// schema that several members reach is walked once.
func appendNew(out []*openapi3.SchemaRef, sr *openapi3.SchemaRef) []*openapi3.SchemaRef {
	if slices.ContainsFunc(out, func(o *openapi3.SchemaRef) bool { return o.Value == sr.Value }) {
		return out
	}
	return append(out, sr)
}

// objectKeys gives the keys of an object parameter that is written in its
// value, split as the library splits them; ok is false for a value that the
// library refuses, or for a style without keys of its own.
func (s *sent) objectKeys(p *openapi3.Parameter, sm *openapi3.SerializationMethod) (keys []string, ok bool) {
	keys, _, ok = s.objectPairs(p, sm)
	return keys, ok
}

// objectPairs gives the keys of an object parameter that is written in its
// value with their values, as objectKeys does.
func (s *sent) objectPairs(p *openapi3.Parameter, sm *openapi3.SerializationMethod) (keys, vals []string, ok bool) {
	f, ok := s.objectForm(p, sm)
	if !ok {
		return nil, nil, false
	}
	return f.split()
}

// objectValue is the value of an object parameter that is written in its
// value, with the form of its style: the prefix, the separator between two
// pairs, and the one between a key and its value. Where the two separators
// are the same, keys and values alternate.
type objectValue struct{ raw, prefix, props, values string }

// objectForm gives the value of an object parameter that is written in its
// value, as the library reads it: the value of the path, the first value
// of the query, the lines of a header joined with commas, or the first
// cookie of the name.
func (s *sent) objectForm(p *openapi3.Parameter, sm *openapi3.SerializationMethod) (objectValue, bool) {
	var f objectValue
	switch p.In {
	case openapi3.ParameterInPath:
		if f.raw = s.path[p.Name]; f.raw == "" {
			return f, false
		}
		switch {
		case sm.Style == openapi3.SerializationSimple:
			f.props, f.values = ",", ","
		case sm.Style == openapi3.SerializationLabel && !sm.Explode:
			f.prefix, f.props, f.values = ".", ",", ","
		case sm.Style == openapi3.SerializationLabel:
			f.prefix, f.props, f.values = ".", ".", "="
		case sm.Style == openapi3.SerializationMatrix && !sm.Explode:
			f.prefix, f.props, f.values = ";"+p.Name+"=", ",", ","
		case sm.Style == openapi3.SerializationMatrix:
			f.prefix, f.props, f.values = ";", ";", "="
		default:
			return f, false
		}
		if sm.Style == openapi3.SerializationSimple && sm.Explode {
			f.values = "="
		}
	case openapi3.ParameterInQuery:
		vs := s.query[p.Name]
		if len(vs) == 0 {
			return f, false
		}
		f.raw = vs[0]
		switch {
		case sm.Style == openapi3.SerializationForm && !sm.Explode:
			f.props, f.values = ",", ","
		case sm.Style == openapi3.SerializationSpaceDelimited && !sm.Explode:
			f.props, f.values = " ", " "
		case sm.Style == openapi3.SerializationPipeDelimited && !sm.Explode:
			f.props, f.values = "|", "|"
		default:
			return f, false
		}
	case openapi3.ParameterInHeader:
		vs := s.header.Values(p.Name)
		if len(vs) == 0 || sm.Style != openapi3.SerializationSimple {
			return f, false
		}
		f.raw, f.props, f.values = strings.Join(vs, ","), ",", ","
		if sm.Explode {
			f.values = "="
		}
	case openapi3.ParameterInCookie:
		if sm.Style != openapi3.SerializationForm || sm.Explode {
			return f, false
		}
		for _, c := range s.cookies {
			if c.Name == p.Name {
				f.raw, f.props, f.values = c.Value, ",", ","
				break
			}
		}
		if f.raw == "" {
			return f, false
		}
	default:
		return f, false
	}
	return f, strings.HasPrefix(f.raw, f.prefix)
}

// split gives the keys of the value with their values; ok is false for a
// value that the library refuses.
func (f objectValue) split() (keys, vals []string, ok bool) {
	pairs := strings.Split(strings.TrimPrefix(f.raw, f.prefix), f.props)
	if f.props == f.values {
		if len(pairs)%2 != 0 {
			return nil, nil, false
		}
		for i := 0; i < len(pairs); i += 2 {
			keys, vals = append(keys, pairs[i]), append(vals, pairs[i+1])
		}
		return keys, vals, true
	}
	for _, pair := range pairs {
		if strings.Count(pair, f.values) != 1 {
			return nil, nil, false
		}
		k, v, _ := strings.Cut(pair, f.values)
		keys, vals = append(keys, k), append(vals, v)
	}
	return keys, vals, true
}

// join writes keys and their values in the form of f, as split reads them.
func (f objectValue) join(keys, vals []string) string {
	var b strings.Builder
	b.WriteString(f.prefix)
	for i, k := range keys {
		if i > 0 {
			b.WriteString(f.props)
		}
		b.WriteString(k)
		b.WriteString(f.values)
		b.WriteString(vals[i])
	}
	return b.String()
}

// undeclaredAt walks the tokens of a key through the schema. At the first
// token that the schema declares neither as a property nor as an index of
// an array, it reports the tokens before it if the schema there allows no
// other properties.
func undeclaredAt(sr *openapi3.SchemaRef, tokens []string) ([]string, bool) {
	for i, tok := range tokens {
		if next := childOf(sr, tok); next != nil {
			sr = next
			continue
		}
		return tokens[:i], closed(sr)
	}
	return nil, false
}

// ---- the schema of a parameter ----

// shapeOf gives the type that the library decodes a parameter as: array,
// object, or "" for a primitive. Like the library, it looks at allOf, anyOf
// and oneOf before the type.
func shapeOf(sr *openapi3.SchemaRef) string {
	seen := map[*openapi3.Schema]bool{}
	var shape func(sr *openapi3.SchemaRef, depth int) string
	shape = func(sr *openapi3.SchemaRef, depth int) string {
		if sr == nil || sr.Value == nil || depth > maxDecodeDepth || seen[sr.Value] {
			return ""
		}
		s := sr.Value
		seen[s] = true // a schema met again gives "" again
		for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
			for _, m := range list {
				if k := shape(m, depth+1); k != "" {
					return k
				}
			}
		}
		// soleType, because unsupported calls this before parameterSchemas has
		// made a 3.1 [X, "null"] the nullable X of 3.0.
		switch t := soleType(s); t {
		case openapi3.TypeArray, openapi3.TypeObject:
			return t
		}
		return ""
	}
	return shape(sr, 0)
}

// childOf gives the schema of a token inside a value: a property that the
// schema or one of its allOf, anyOf or oneOf members declares, or the items
// of an array. A token that names neither gives nil: it is a name that the
// request chose.
func childOf(sr *openapi3.SchemaRef, tok string) *openapi3.SchemaRef {
	var child *openapi3.SchemaRef
	eachMember(sr, func(s *openapi3.Schema) bool {
		if p := s.Properties[tok]; p != nil {
			child = p
			return true
		}
		// Only a schema that allows no object can hold an index: in an object
		// the same token would be a name.
		if s.Items != nil && s.Type != nil && s.Type.Permits(openapi3.TypeArray) && !s.Type.Permits(openapi3.TypeObject) && index(tok) {
			child = s.Items
			return true
		}
		return false
	})
	return child
}

// index reports whether a token is an index of an array.
func index(tok string) bool {
	if tok == "" || len(tok) > 1 && tok[0] == '0' {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return false
		}
	}
	return true
}

// declares reports whether a schema or one of its members declares a
// property.
func declares(sr *openapi3.SchemaRef, name string) bool {
	return eachMember(sr, func(s *openapi3.Schema) bool { return s.Properties[name] != nil })
}

// closed reports whether a schema, or one of its allOf members, allows no
// properties but those it declares.
func closed(sr *openapi3.SchemaRef) bool {
	found := false
	seen := map[*openapi3.Schema]bool{}
	var walk func(sr *openapi3.SchemaRef, depth int)
	walk = func(sr *openapi3.SchemaRef, depth int) {
		if found || sr == nil || sr.Value == nil || depth > maxDecodeDepth || seen[sr.Value] {
			return
		}
		seen[sr.Value] = true
		if ap := sr.Value.AdditionalProperties; ap.Schema == nil && ap.Has != nil && !*ap.Has {
			found = true
			return
		}
		for _, m := range sr.Value.AllOf {
			walk(m, depth+1)
		}
	}
	walk(sr, 0)
	return found
}

// open reports whether the library reads every key into an object: its
// additionalProperties is true or a schema.
func open(sr *openapi3.SchemaRef) bool {
	if sr == nil || sr.Value == nil {
		return false
	}
	ap := sr.Value.AdditionalProperties
	return ap.Schema != nil || ap.Has != nil && *ap.Has
}

// beforeIndex cuts a place inside a deepObject before its first index of an
// array. The request writes that index in a key, so it may be any number,
// e.g. a card number; the index of an item in any other value is its
// position (spec 010, Errors: no values).
func beforeIndex(sr *openapi3.SchemaRef, loc []string) []string {
	for i, tok := range loc {
		next := childOf(sr, tok)
		if next == nil {
			return loc // a name from required, which the document declares
		}
		if index(tok) && !hasProperty(sr, tok) {
			return loc[:i]
		}
		sr = next
	}
	return loc
}

// hasProperty reports whether a schema or one of its allOf, anyOf or oneOf
// members declares a property.
func hasProperty(sr *openapi3.SchemaRef, name string) bool { return declares(sr, name) }

// deepObject reports whether a parameter has the style deepObject.
func deepObject(p *openapi3.Parameter) bool {
	sm, err := p.SerializationMethod()
	return err == nil && sm.Style == openapi3.SerializationDeepObject
}

// declaredPrefix gives the number of tokens of a place inside a value that
// can be named: the walk through the schema stops at the first name that
// the request chose.
func declaredPrefix(sr *openapi3.SchemaRef, loc []string) int {
	for i, tok := range loc {
		if sr = childOf(sr, tok); sr == nil {
			return i
		}
	}
	return len(loc)
}

// schemaAt gives the schema at a place inside a value whose tokens the
// schema declares.
func schemaAt(sr *openapi3.SchemaRef, loc []string) *openapi3.SchemaRef {
	for _, tok := range loc {
		sr = childOf(sr, tok)
	}
	return sr
}

// intFormat reports whether a schema or one of its members is an integer
// with the format int32 or int64.
func intFormat(sr *openapi3.SchemaRef) bool {
	return eachMember(sr, func(s *openapi3.Schema) bool {
		return (s.Format == "int32" || s.Format == "int64") && s.Type.Permits(openapi3.TypeInteger)
	})
}

// alternative names the first anyOf or oneOf that the library meets when it
// decodes a value, for its errors that have no type: a value that decodes
// with none of the alternatives. A schema met again names none again.
func alternative(sr *openapi3.SchemaRef) string {
	seen := map[*openapi3.Schema]bool{}
	var find func(sr *openapi3.SchemaRef, depth int) string
	find = func(sr *openapi3.SchemaRef, depth int) string {
		if sr == nil || sr.Value == nil || depth > maxDecodeDepth || seen[sr.Value] {
			return ""
		}
		s := sr.Value
		seen[s] = true
		switch {
		case len(s.AnyOf) > 0:
			return "anyOf"
		case len(s.OneOf) > 0:
			return "oneOf"
		}
		for _, m := range s.AllOf {
			if r := find(m, depth+1); r != "" {
				return r
			}
		}
		if r := find(s.Items, depth+1); r != "" {
			return r
		}
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			if r := find(s.Properties[name], depth+1); r != "" {
				return r
			}
		}
		return ""
	}
	return find(sr, 0)
}

// schemaOf gives the schema that a parameter's value is checked against.
func schemaOf(p *openapi3.Parameter) *openapi3.SchemaRef {
	if p.Content == nil {
		return p.Schema
	}
	if _, mt := onlyEntry(p.Content); mt != nil {
		return mt.Schema
	}
	return nil
}

// ---- the errors of the library ----

// violation maps an error of the library's check of a parameter to its
// place and rule (spec 010, Errors). It walks the error by its types and
// never reads its text, Reason or Value, which can hold values of the
// request.
func (s *sent) violation(p *openapi3.Parameter, err error) (*Violation, error) {
	var re *openapi3filter.RequestError
	if !errors.As(err, &re) {
		return nil, errParameter
	}
	var (
		scan  *scanError
		parse *openapi3filter.ParseError
		se    *openapi3.SchemaError
	)
	switch cause := re.Err; {
	case errors.Is(cause, openapi3filter.ErrInvalidRequired):
		return at(p, nil, RuleRequired), nil
	case errors.Is(cause, openapi3filter.ErrInvalidEmptyValue):
		return at(p, nil, RuleAllowEmptyValue), nil
	case errors.As(cause, &scan):
		v := *scan.v
		v.In, v.At = p.In, p.Name
		return &v, nil
	case errors.As(cause, &parse):
		return parseViolation(p, parse), nil
	case errors.As(cause, &se):
		return s.schemaViolation(p, se)
	}
	// Errors of no type: a value that decodes with no alternative of an
	// anyOf or oneOf, or a schema that the library cannot decode with.
	if rule := alternative(p.Schema); rule != "" {
		return at(p, nil, rule), nil
	}
	return nil, errParameter
}

// parseViolation maps a value that the library cannot decode: one that is
// not of its type, an integer out of the range of its format, or one that
// does not have the form of its style.
func parseViolation(p *openapi3.Parameter, pe *openapi3filter.ParseError) *Violation {
	var loc []string
	for _, t := range pe.Path() {
		switch t := t.(type) {
		case string:
			loc = append(loc, t)
		case int:
			loc = append(loc, strconv.Itoa(t))
		default:
			loc = append(loc, "")
		}
	}
	keep := declaredPrefix(p.Schema, loc)
	rule := RuleStyle
	switch {
	case keep < len(loc):
		rule = ruleAdditionalProperties
	case errors.Is(pe, strconv.ErrRange) && intFormat(schemaAt(p.Schema, loc)):
		rule = "format"
	case pe.RootCause() != nil || pe.Kind == openapi3filter.KindOther:
		rule = "type"
	}
	if loc = loc[:keep]; deepObject(p) {
		loc = beforeIndex(p.Schema, loc)
	}
	return at(p, loc, rule)
}

// schemaRules names the rule of each field of the library's errors.
var schemaRules = map[string]string{
	"type": "type", "enum": "enum", "format": "format", "not": "not",
	"oneOf": "oneOf", "anyOf": "anyOf", "allOf": "allOf", "discriminator": "discriminator",
	"minimum": "minimum", "maximum": "maximum", "exclusiveMinimum": "exclusiveMinimum",
	"exclusiveMaximum": "exclusiveMaximum", "multipleOf": "multipleOf",
	"minLength": "minLength", "maxLength": "maxLength", "pattern": "pattern",
	"minItems": "minItems", "maxItems": "maxItems", "uniqueItems": "uniqueItems",
	"minProperties": "minProperties", "maxProperties": "maxProperties", "required": "required",
	"readOnly": "readOnly", "writeOnly": "writeOnly",
	// The library's names that JSON Schema 2020-12 calls otherwise, as the
	// body check does.
	"properties": ruleAdditionalProperties, "nullable": "type", "boolean": "false",
}

// schemaViolation maps a value that does not match the schema. The library
// stops at the first violation; it nests the violations of allOf, and of
// those the first place counts. A oneOf with a discriminator nests the
// violation of the one schema it chose, which the body check names too.
func (s *sent) schemaViolation(p *openapi3.Parameter, se *openapi3.SchemaError) (*Violation, error) {
	for depth := 0; depth < maxDecodeDepth; depth++ {
		chosen := se.SchemaField == "oneOf" && se.Schema != nil && se.Schema.Discriminator != nil
		if se.SchemaField != "allOf" && se.SchemaField != "" && !chosen {
			break
		}
		causes := schemaErrors(se.Origin, nil)
		if len(causes) == 0 || chosen && len(causes) != 1 {
			break
		}
		se = slices.MinFunc(causes, func(a, b *openapi3.SchemaError) int {
			return slices.CompareFunc(a.JSONPointer(), b.JSONPointer(), compareTokens)
		})
	}
	rule, ok := schemaRules[se.SchemaField]
	if !ok {
		return nil, errParameter
	}
	loc := se.JSONPointer()
	// The library names the object of a discriminator; the body check names
	// its property, which the document declares, and a missing one breaks
	// required (spec 010, discriminator).
	named := rule == RuleRequired
	if rule == "discriminator" && se.Schema != nil && se.Schema.Discriminator != nil {
		name := se.Schema.Discriminator.PropertyName
		if !s.jsonHas(p, loc, name) {
			rule = RuleRequired
		}
		loc, named = append(slices.Clip(loc), name), true
	}
	schema := schemaOf(p)
	keep := declaredPrefix(schema, loc)
	// The library names a missing property after its object; the name
	// comes from required, so the document declares it.
	if named && len(loc) > 0 && declaredPrefix(schema, loc[:len(loc)-1]) == len(loc)-1 {
		keep = len(loc)
	}
	if keep < len(loc) {
		rule = ruleAdditionalProperties
	}
	if loc = loc[:keep]; p.Content == nil && deepObject(p) {
		loc = beforeIndex(schema, loc)
	}
	return at(p, loc, rule), nil
}

// jsonHas reports whether the JSON value of a content parameter has a
// property at a place. The library tells a missing discriminator property
// from a wrong one only in the text of its error, which can quote the
// request, so the check looks at the value itself.
func (s *sent) jsonHas(p *openapi3.Parameter, loc []string, name string) bool {
	var v any
	if json.Unmarshal([]byte(s.primitive(p)), &v) != nil {
		return true
	}
	for _, tok := range loc {
		switch x := v.(type) {
		case map[string]any:
			v = x[tok]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(x) {
				return true
			}
			v = x[i]
		default:
			return true
		}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return true
	}
	_, ok = m[name]
	return ok
}

// schemaErrors gives the violations that an error of the library holds.
func schemaErrors(err error, out []*openapi3.SchemaError) []*openapi3.SchemaError {
	for depth := 0; err != nil && depth < maxDecodeDepth; depth++ {
		switch e := err.(type) {
		case *openapi3.SchemaError:
			return append(out, e)
		case openapi3.MultiError:
			for _, x := range e {
				out = schemaErrors(x, out)
			}
			return out
		}
		err = errors.Unwrap(err)
	}
	return out
}

// ---- content parameters ----

// scanError is the value of a JSON content parameter that is no strict
// JSON.
type scanError struct{ v *Violation }

func (e *scanError) Error() string { return "oas: the value of a parameter is no strict JSON" }

// decodeContent decodes a parameter with content, in place of the library's
// decoder: a JSON value must be strict JSON as a body must (spec 010, JSON
// syntax), and its numbers become float64 as in a body. A value of another
// media type is only declared, as a body of such a type. The schemas that
// the check of a JSON value meets are counted in b before the library
// checks it (spec 010, Memory).
func decodeContent(p *openapi3.Parameter, values []string, b *schemaBudget) (any, *openapi3.Schema, error) {
	if len(values) == 0 {
		return nil, nil, nil
	}
	key, mt := onlyEntry(p.Content)
	if !jsonContent(key) || mt == nil || mt.Schema == nil || mt.Schema.Value == nil {
		return values[0], nil, nil
	}
	// An empty value is no value, as in a styled parameter: the library
	// then applies allowEmptyValue.
	if values[0] == "" {
		return nil, nil, nil
	}
	raw := []byte(values[0])
	if _, v := ScanJSON(raw); v != nil {
		return nil, nil, &scanError{v}
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, nil, &scanError{&Violation{Code: CodeInvalid, Status: 400, Rule: RuleSyntax}}
	}
	if !b.value(paths{mt.Schema.Value: 1}, value) {
		return nil, nil, &scanError{tooManySchemas("", "")}
	}
	// The library takes a nil value for an empty one, so a JSON null is
	// checked here, as the library checks every other value.
	if value == nil {
		if err := mt.Schema.Value.VisitJSON(nil, paramOptions.SchemaValidationOptions...); err != nil {
			return nil, nil, err
		}
		return jsonNull{}, nil, nil
	}
	return value, mt.Schema.Value, nil
}

// jsonContent reports whether the value of a content parameter with this
// key is checked: as JSON, for application/json or a +json type.
func jsonContent(key string) bool {
	base, _, err := mime.ParseMediaType(key)
	return err == nil && jsonType(base)
}

// checkedSchemas gives the schemas that the check of a parameter reads: its
// schema, or that of its content if the value is JSON.
func checkedSchemas(p *openapi3.Parameter) []*openapi3.SchemaRef {
	out := []*openapi3.SchemaRef{p.Schema}
	if key, mt := onlyEntry(p.Content); mt != nil && jsonContent(key) {
		out = append(out, mt.Schema)
	}
	return out
}

// jsonNull stands for a JSON null that its schema allows; the library
// checks no value whose schema is nil.
type jsonNull struct{}

// onlyEntry gives the entry of a content map, which has one.
func onlyEntry(content openapi3.Content) (string, *openapi3.MediaType) {
	if len(content) == 0 {
		return "", nil
	}
	key := slices.Min(slices.Collect(maps.Keys(content)))
	return key, content[key]
}

// ---- formats ----

// SetFormats sets the formats that the library checks in parameters to
// those of the spec, checked as in bodies: byte, date, date-time, int32 and
// int64 (spec 010, format). The library keeps them in global maps, so only
// the service calls it, at its start and before it checks a request; gwr
// loads documents and checks no request.
func SetFormats() {
	date, dateTime := jsonSchemaFormat("date"), jsonSchemaFormat("date-time")
	clear(openapi3.SchemaStringFormats)
	clear(openapi3.SchemaNumberFormats)
	clear(openapi3.SchemaIntegerFormats)
	openapi3.DefineStringFormatValidator("byte", openapi3.NewCallbackValidator(func(s string) error { return validateByte(s) }))
	openapi3.DefineStringFormatValidator("date", openapi3.NewCallbackValidator(func(s string) error { return date.Validate(s) }))
	openapi3.DefineStringFormatValidator("date-time", openapi3.NewCallbackValidator(func(s string) error { return dateTime.Validate(s) }))
	openapi3.DefineIntegerFormatValidator("int32", openapi3.NewRangeFormatValidator[int64](math.MinInt32, math.MaxInt32))
	openapi3.DefineIntegerFormatValidator("int64", openapi3.NewRangeFormatValidator[int64](math.MinInt64, math.MaxInt64))
}

// jsonSchemaFormat compiles a schema that asserts a format of the JSON
// Schema library, which checks the bodies.
func jsonSchemaFormat(name string) *jsonschema.Schema {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(refuseLoader{})
	c.AssertFormat()
	const url = "https://formats.gatewright.invalid/format.json"
	if err := c.AddResource(url, map[string]any{"format": name}); err != nil {
		panic(err)
	}
	return c.MustCompile(url)
}
