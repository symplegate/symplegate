package oas

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	counted "github.com/andreaseri/gatewright/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// bodiesURL names the one resource that holds the schemas of all request
// bodies. Nothing is read from it: the compiler gets the resource itself,
// and its loader refuses every URL.
const bodiesURL = "https://bodies.gatewright.invalid/oas.json"

// The names of the entries of $defs that this file makes. A component name
// cannot start with ~, so they never meet one.
const (
	defBody          = "~body"
	defRef           = "~ref"
	defDiscriminator = "~discriminator"
	defTop           = "~top"
)

// bodies checks request bodies against their schemas (spec 010, Checking
// OpenAPI requests). The schemas of both versions are converted to JSON
// Schema 2020-12 and compiled once, when the document is loaded, so both
// versions check alike.
type bodies struct {
	schemas map[*openapi3.MediaType]*jsonschema.Schema // of JSON bodies
	// forms and parts hold each media type whose key names
	// application/x-www-form-urlencoded or multipart/form-data, also one
	// without a schema; texts each one whose key names text/plain, with
	// nil for one without a schema (spec 010, Forms, multipart and text).
	forms, parts map[*openapi3.MediaType]*fieldsBody
	texts        map[*openapi3.MediaType]*jsonschema.Schema
	declared     map[string]bool // every property name that a body schema declares
	// added counts the schemas that the conversion adds to those of the
	// document: the if and then of nullable, the copies for readOnly and
	// those of the top of a form or a multipart body. Bytes counts them as
	// schemas of the document.
	added int
}

// newBodies converts and compiles the schema of every request body that a
// JSON request can meet: application/json, every +json type, and wildcards
// such as */* or application/*. It does the same for the forms, the
// multipart and the text/plain bodies that a key names, each on its own: a
// key such as "application/json, multipart/form-data" gets two. A schema
// that cannot be compiled gives a finding; then bodies is nil and the
// document cannot be used. The error is a failure of newBodies itself.
//
// Every schema that a $ref reaches is an entry of $defs, named after the
// schema it reaches, not after the $ref: the loader has resolved every
// reference, also into other files, so doc needs no InternalizeRefs. The
// File of a finding is the file of the schema's Origin as the loader names
// it, and empty without IncludeOrigin.
//
// schemas is the number of schemas of the document; the copies for readOnly
// may add as many, and at least minCopies (spec 010, DOCUMENT_UNSUPPORTED).
func newBodies(doc *openapi3.T, schemas int) (*bodies, []Finding, error) {
	c := &converter{
		doc:      doc,
		maxAdded: max(schemas, minCopies),
		is31:     strings.HasPrefix(doc.OpenAPI, "3.1"),
		defs:     map[string]any{},
		names:    map[*openapi3.Schema]string{},
		places:   map[string]string{},
		sources:  map[string]*openapi3.Schema{},
		declared: map[string]bool{},
		open:     map[*openapi3.Schema]bool{},
		readOnly: map[*openapi3.Schema]map[string]bool{},
		required: map[*openapi3.Schema]map[string]bool{},
		contexts: map[string]string{},
		onValue:  map[*openapi3.Schema][]string{},
		tops:     map[topDefKey]string{},
		once:     map[*openapi3.Schema]bool{},
	}
	type body struct {
		mt   *openapi3.MediaType
		kind bodyKind
		name string // the entry of $defs, "" for a key without a schema
	}
	var list []body
	seen := map[*openapi3.MediaType]bool{}
	if doc.Paths != nil {
		paths := doc.Paths.Map()
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			if paths[path] == nil {
				continue
			}
			operations := paths[path].Operations()
			for _, method := range slices.Sorted(maps.Keys(operations)) {
				rb := operations[method].RequestBody
				if rb == nil || rb.Value == nil {
					continue
				}
				content := rb.Value.Content
				for _, key := range slices.Sorted(maps.Keys(content)) {
					mt := content[key]
					if mt == nil || seen[mt] {
						continue
					}
					seen[mt] = true
					jsonName := ""
					for _, kind := range keyKinds(key) {
						switch {
						case mt.Schema == nil:
							if kind != kindJSON {
								list = append(list, body{mt, kind, ""})
							}
							continue
						case kind == kindText && jsonName != "":
							// A string checks alike as JSON and as text.
							list = append(list, body{mt, kind, jsonName})
							continue
						}
						name := defBody + strconv.Itoa(len(list))
						c.places[name] = fmt.Sprintf("the request body of %s %s for %s", method, path, key)
						c.top = kind
						if kind == kindMultipart {
							c.unread = presenceOnly(mt)
						}
						c.defs[name] = c.schemaRef(mt.Schema, "/$defs/"+escapeToken(name), nil)
						c.top, c.unread = kindJSON, nil
						if kind == kindJSON {
							jsonName = name
						}
						list = append(list, body{mt, kind, name})
					}
				}
			}
		}
	}
	c.sameValueCycles()
	if len(c.findings) > 0 {
		return nil, c.findings, nil
	}

	comp := jsonschema.NewCompiler()
	comp.DefaultDraft(jsonschema.Draft2020)
	comp.UseLoader(refuseLoader{})
	comp.UseRegexpEngine(countedPattern)
	comp.AssertFormat()
	for _, f := range bodyFormats {
		comp.RegisterFormat(f)
	}
	// The library runs a vocabulary of draft 2020-12 only if it is told to.
	comp.RegisterVocabulary(nameCaseVocabulary)
	comp.AssertVocabs()
	if err := comp.AddResource(bodiesURL, map[string]any{"$defs": c.defs}); err != nil {
		return nil, nil, err
	}
	b := &bodies{
		schemas:  make(map[*openapi3.MediaType]*jsonschema.Schema, len(list)),
		forms:    map[*openapi3.MediaType]*fieldsBody{},
		parts:    map[*openapi3.MediaType]*fieldsBody{},
		texts:    map[*openapi3.MediaType]*jsonschema.Schema{},
		declared: c.declared,
		added:    c.added + c.again,
	}
	for _, body := range list {
		var sch *jsonschema.Schema
		if body.name != "" {
			var err error
			if sch, err = comp.Compile(bodiesURL + "#/$defs/" + escapeToken(body.name)); err != nil {
				findings, whole, ok := c.compileFindings(err)
				if !ok {
					return nil, nil, err
				}
				c.findings = append(c.findings, findings...)
				if whole { // the resource as a whole is invalid: every Compile fails alike
					break
				}
				continue
			}
		}
		switch body.kind {
		case kindJSON:
			b.schemas[body.mt] = sch
		case kindForm:
			b.forms[body.mt] = newFieldsBody(body.mt, sch, kindForm)
		case kindMultipart:
			b.parts[body.mt] = newFieldsBody(body.mt, sch, kindMultipart)
		case kindText:
			b.texts[body.mt] = sch
		}
	}
	if len(c.findings) > 0 {
		return nil, c.findings, nil
	}
	return b, nil, nil
}

// sameValueCycles finds the entries of $defs that contain themselves on the
// same value: through $ref, allOf, anyOf, oneOf, not, if, then, else or
// dependentSchemas, with no property or item between. JSON Schema leaves
// the check of such a schema undefined (2020-12, section 9.4.1), and the
// library fails every check that meets one.
func (c *converter) sameValueCycles() {
	const (
		unseen = iota
		open
		done
	)
	state := map[string]int{}
	reported := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		state[name] = open
		for _, next := range sameValueRefs(c.defs[name], nil) {
			switch state[next] {
			case open:
				if !reported[next] {
					reported[next] = true
					ptr := "/$defs/" + escapeToken(next)
					c.finding(CodeDocumentUnsupported, c.sources[ptr], "", fmt.Sprintf(
						"The schema %s contains itself on the same value, with no property or item between, and JSON Schema leaves its check undefined: remove the cycle.", c.place(ptr)))
				}
			case unseen:
				visit(next)
			}
		}
		state[name] = done
	}
	for _, name := range slices.Sorted(maps.Keys(c.defs)) {
		if state[name] == unseen {
			visit(name)
		}
	}
}

// sameValueRefs adds the entries of $defs that s refers to for the value it
// checks itself.
func sameValueRefs(s any, out []string) []string {
	m, ok := s.(map[string]any)
	if !ok {
		return out
	}
	if ref, ok := m["$ref"].(string); ok {
		out = append(out, unescaper.Replace(strings.TrimPrefix(ref, "#/$defs/")))
	}
	for _, kw := range []string{"not", "if", "then", "else"} {
		out = sameValueRefs(m[kw], out)
	}
	for _, kw := range []string{"allOf", "anyOf", "oneOf"} {
		list, _ := m[kw].([]any)
		for _, sub := range list {
			out = sameValueRefs(sub, out)
		}
	}
	if ds, ok := m["dependentSchemas"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(ds)) {
			out = sameValueRefs(ds[name], out)
		}
	}
	return out
}

// jsonKey reports whether a JSON request can meet the media type key of a
// content map (lookupContent): one of its media ranges is JSON.
func jsonKey(key string) bool {
	return slices.ContainsFunc(mediaRanges(key), jsonRange)
}

// jsonRange reports whether a JSON request can meet a media range:
// application/json, text/json, a +json type, */*, application/* or text/*.
// Other wildcards such as image/* never meet one.
func jsonRange(r string) bool {
	return jsonType(r) || r == "*/*" || r == "application/*" || r == "text/*"
}

// mediaRanges gives the media ranges of a key of a content map, without
// their parameters, in lower case.
func mediaRanges(key string) []string {
	var out []string
	for _, r := range strings.Split(key, ",") {
		r, _, _ = strings.Cut(r, ";")
		if r = strings.ToLower(strings.TrimSpace(r)); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// check decodes a JSON body, which ScanJSON has accepted, and checks it
// against the schema of its media type. The violation names no value and no
// property that the document does not declare. A check that would do more
// work than bodyWork allows is request_too_complex. The error is a failure
// of the check itself, never a violation, also once ctx ends: the check
// stops then, so that it gives back its memory and its CPU.
func (b *bodies) check(ctx context.Context, mt *openapi3.MediaType, body []byte) (*Violation, error) {
	sch := b.schemas[mt]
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
// in another case reads what an object declares (caseCheck); none for a
// body that has no objects.
func (b *bodies) validate(ctx context.Context, sch *jsonschema.Schema, top []*openapi3.Schema, v any, work *int64) (*Violation, error) {
	ctx, cc := withCaseCheck(ctx, top, v, b.declared)
	left, err := sch.ValidateFirstLeft(ctx, v, *work)
	*work = left
	if cc != nil && cc.at != nil {
		// The place is the object, or the parent of a name above it that
		// the document does not declare; the rule stays nameCase.
		return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: pointer(cc.at[:b.declaredPrefix(cc.at, v)]), Rule: RuleNameCase}, nil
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
		if t := pointerTokens(e.SchemaURL); len(t) >= 2 && t[0] == "$defs" && strings.HasPrefix(t[1], defDiscriminator) {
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
	return &Violation{Code: CodeInvalid, Status: 400, In: InBody, At: pointer(loc[:keep]), Rule: rule}, nil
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
			if b.declared[tok] {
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
		top, below := pointerTokens(base), pointerTokens(path[i].SchemaURL)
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

// pointerTokens gives the tokens of the JSON pointer in the fragment of a
// schema location.
func pointerTokens(location string) []string {
	_, frag, _ := strings.Cut(location, "#")
	frag, err := url.PathUnescape(frag)
	if err != nil || !strings.HasPrefix(frag, "/") {
		return nil
	}
	tokens := strings.Split(frag[1:], "/")
	for i, t := range tokens {
		tokens[i] = unescaper.Replace(t)
	}
	return tokens
}

// pointer writes tokens as a JSON pointer; no tokens give the empty pointer
// of the whole body.
func pointer(tokens []string) string {
	var sb strings.Builder
	for _, t := range tokens {
		sb.WriteByte('/')
		sb.WriteString(escapeToken(t))
	}
	return sb.String()
}

func escapeToken(t string) string {
	return escaper.Replace(t)
}

var (
	escaper   = strings.NewReplacer("~", "~0", "/", "~1")
	unescaper = strings.NewReplacer("~1", "/", "~0", "~")
)

// converter turns the schemas of a document into one JSON Schema 2020-12
// resource.
type converter struct {
	doc      *openapi3.T
	is31     bool
	defs     map[string]any                       // the entries of $defs
	names    map[*openapi3.Schema]string          // the entry of a schema that a $ref reaches
	places   map[string]string                    // where an entry comes from, for findings
	sources  map[string]*openapi3.Schema          // the schema at each pointer of the resource
	declared map[string]bool                      // property names
	open     map[*openapi3.Schema]bool            // inline schemas being converted
	readOnly map[*openapi3.Schema]map[string]bool // readOnly properties of a schema and its allOf
	required map[*openapi3.Schema]map[string]bool // required names of a schema and the schemas on its value
	contexts map[string]string                    // the entry of a schema for readOnly names, by entry and names
	onValue  map[*openapi3.Schema][]string        // the names that nameCase checks on the value of a schema
	refs     int
	discs    int
	findings []Finding
	// converted counts the schemas converted, added those beyond the
	// schemas of the document (bodies.added). copying is the depth of the
	// readOnly copies being converted, and copyStart the count of converted
	// schemas when the outermost began: a copy inside a copy is counted with
	// the outer one, once.
	converted, added   int
	copying, copyStart int
	maxAdded           int  // the bound of added with copies
	tooManyCopies      bool // reported
	// top is kindForm or kindMultipart while the converter is on the value
	// of a form or a multipart body, and kindJSON elsewhere. The schemas on
	// that value are converted as copies of their own, the entries of tops
	// by schema and kind: they get no nameCase, and in a multipart body the
	// schema of a file becomes true (assertions).
	top  bodyKind
	tops map[topDefKey]string
	// unread holds, while the converter is on the value of a multipart
	// body, the properties whose schemas become true because their
	// encoding.contentType names a type that the check does not read
	// (presenceOnly).
	unread map[string]bool
	// trueItems is an array of files whose items become true (part).
	trueItems *openapi3.Schema
	// once holds the schemas converted outside the readOnly copies, and
	// again counts those converted there once more, mostly for the top of
	// a body. Bytes counts them; the bound of the readOnly copies does not.
	once  map[*openapi3.Schema]bool
	again int
}

// topDefKey names the copy of a schema for the top of a body. Two
// multipart bodies whose encodings make other properties true (unread)
// need copies of their own.
type topDefKey struct {
	s      *openapi3.Schema
	kind   bodyKind
	unread string
}

// minCopies is the least number of schemas that the readOnly copies may add.
const minCopies = 10_000

// addedNow gives the schemas added so far, with the copies being converted.
func (c *converter) addedNow() int {
	if c.copying > 0 {
		return c.added + c.converted - c.copyStart
	}
	return c.added
}

// schemaRef converts a schema or a $ref to it. readOnly holds the names of
// properties that a schema around it declares readOnly for the same value.
// A $ref whose target requires one of them on that value gets an entry of
// its own that lets them miss (readOnlyDef).
func (c *converter) schemaRef(sr *openapi3.SchemaRef, ptr string, readOnly map[string]bool) any {
	if sr == nil || sr.Value == nil {
		ref := ""
		if sr != nil {
			ref = sr.Ref
		}
		c.finding(CodeDocumentInvalid, nil, "", fmt.Sprintf("The schema at %s is missing or a reference %q that names none.", c.place(ptr), ref))
		return false
	}
	if sr.Ref == "" && !c.open[sr.Value] {
		return c.schema(sr.Value, ptr, readOnly)
	}
	// A $ref, or an inline schema that contains itself.
	var name string
	if c.top == kindJSON {
		name = c.def(sr.Value, sr.Ref)
	} else {
		name = c.topDef(sr.Value, sr.Ref)
	}
	if names := c.requiredReadOnly(sr.Value, readOnly); len(names) > 0 {
		name = c.readOnlyDef(sr.Value, name, names)
	}
	return map[string]any{"$ref": "#/$defs/" + escapeToken(name)}
}

// requiredReadOnly gives, sorted, the names of readOnly that s requires on
// its value: itself, or a schema of its allOf, anyOf, oneOf, then or else.
func (c *converter) requiredReadOnly(s *openapi3.Schema, readOnly map[string]bool) []string {
	if len(readOnly) == 0 {
		return nil
	}
	req, ok := c.required[s]
	if !ok {
		req = map[string]bool{}
		seen := map[*openapi3.Schema]bool{}
		var visit func(*openapi3.Schema)
		visit = func(s *openapi3.Schema) {
			if s == nil || seen[s] {
				return
			}
			seen[s] = true
			for _, name := range s.Required {
				req[name] = true
			}
			for _, l := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf, {s.Then, s.Else}} {
				for _, m := range l {
					if m != nil {
						visit(m.Value)
					}
				}
			}
		}
		visit(s)
		c.required[s] = req
	}
	var out []string
	for name := range readOnly {
		if req[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// readOnlyDef gives the entry of $defs for the schema of the entry base on a
// value whose properties names are readOnly: a copy that lets them miss,
// converted once per entry and names (spec 010, readOnly). Its findings
// name the place of base. Copies inside copies can multiply with each
// level, so they may add no more than maxAdded schemas: beyond that the
// document is DOCUMENT_UNSUPPORTED, and base stands for the copy.
func (c *converter) readOnlyDef(s *openapi3.Schema, base string, names []string) string {
	key := base + "\x00" + strings.Join(names, "\x00")
	if name, ok := c.contexts[key]; ok {
		return name
	}
	if c.addedNow() >= c.maxAdded {
		if !c.tooManyCopies {
			c.tooManyCopies = true
			c.finding(CodeDocumentUnsupported, s, "", fmt.Sprintf(
				"The readOnly properties of the request bodies need more than %d copies of schemas, one for each schema and set of required readOnly names on its value: declare fewer required properties readOnly where schemas nest, such as %s.", c.maxAdded, c.place("/$defs/"+escapeToken(base))))
		}
		return base
	}
	name := defRef + strconv.Itoa(c.refs)
	c.refs++
	c.contexts[key] = name
	c.places[name] = c.places[base]
	readOnly := make(map[string]bool, len(names))
	for _, n := range names {
		readOnly[n] = true
	}
	c.defs[name] = true // reserved, as in def
	if c.copying == 0 {
		c.copyStart = c.converted
	}
	c.copying++
	c.defs[name] = c.schema(s, "/$defs/"+escapeToken(name), readOnly)
	if c.copying--; c.copying == 0 {
		c.added += c.converted - c.copyStart
	}
	return name
}

// def gives the entry of $defs for a schema, and converts it the first time.
func (c *converter) def(s *openapi3.Schema, ref string) string {
	if name, ok := c.names[s]; ok {
		return name
	}
	name := componentName(ref)
	if _, taken := c.defs[name]; name == "" || taken {
		name = defRef + strconv.Itoa(c.refs)
		c.refs++
	}
	c.names[s] = name
	c.places[name] = ref
	if ref == "" {
		c.places[name] = "a schema that contains itself"
	}
	c.defs[name] = true // reserved: a cycle meets the name before the schema is done
	c.defs[name] = c.schema(s, "/$defs/"+escapeToken(name), nil)
	return name
}

// topDef gives the entry of $defs for a schema on the value of a form or a
// multipart body, and converts it the first time. It holds a copy of the
// schema with the changes of that value (assertions), apart from the entry
// that def gives the schema elsewhere, e.g. in a JSON body.
func (c *converter) topDef(s *openapi3.Schema, ref string) string {
	key := topDefKey{s, c.top, strings.Join(slices.Sorted(maps.Keys(c.unread)), "\x00")}
	if name, ok := c.tops[key]; ok {
		return name
	}
	name := defTop + strconv.Itoa(len(c.tops))
	c.tops[key] = name
	c.places[name] = ref
	if ref == "" {
		c.places[name] = "a schema that contains itself"
	}
	c.defs[name] = true // reserved, as in def
	c.defs[name] = c.schema(s, "/$defs/"+escapeToken(name), nil)
	return name
}

// part converts the schema of a name of the top of a multipart body: the
// schema of a file becomes true, and an array of files keeps its keywords
// with true for its items, so that required, minItems and maxItems still
// count (spec 010, Files). A file puts a placeholder into the object, and
// the check does not read its content. So does a part of a property whose
// encoding.contentType names a type that the check does not read (unread),
// whose schema becomes true too.
func (c *converter) part(sr *openapi3.SchemaRef, ptr string, unread bool) any {
	if sr != nil && sr.Value != nil {
		switch s := sr.Value; {
		case binarySchema(s) || unread:
			c.sources[ptr] = s
			return true
		case binaryItems(s) && !c.open[s]:
			c.trueItems = s
			out := c.schema(s, ptr, nil)
			c.trueItems = nil
			return out
		}
	}
	return c.schemaRef(sr, ptr, nil)
}

var componentNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// componentName gives Name for a $ref to #/components/schemas/Name in any
// file, and "" otherwise.
func componentName(ref string) string {
	_, frag, ok := strings.Cut(ref, "#")
	name, found := strings.CutPrefix(frag, "/components/schemas/")
	if !ok || !found || !componentNameRE.MatchString(name) {
		return ""
	}
	return name
}

// schema converts one schema. It keeps the keywords that assert something
// and drops the annotations. 3.0 differs in nullable only: the loader has
// already dropped the fields next to a 3.0 $ref, and doc.Validate refuses the
// keywords of 3.1 in a 3.0 document.
//
// nullable: true allows null whether or not type stands next to it, and an
// enum still applies (spec 010, nullable). A schema with a type and without
// allOf, anyOf, oneOf or not gets null in its type, as 3.1 writes it: every
// other keyword of 3.0 applies only to values of its own type, and the
// enum, which applies to null too, stays. Any other schema becomes if null
// then the enum, else the rest, so that any other value meets the rest and
// its violations; an anyOf would name only itself. The if fails for every
// value that is not null and costs the check of a large body twice its
// time, which a type list does not. 3.0 has no if, then or else, so the
// else that this adds is no place of the document (place).
func (c *converter) schema(s *openapi3.Schema, ptr string, inherited map[string]bool) any {
	c.sources[ptr] = s
	if s.Always != nil {
		return *s.Always
	}
	if c.is31 || !s.Nullable || s.Type.IncludesNull() {
		return c.assertions(s, ptr, inherited)
	}
	if s.Type != nil && len(s.Type.Slice()) > 0 && len(s.AllOf)+len(s.AnyOf)+len(s.OneOf) == 0 && s.Not == nil {
		out := c.assertions(s, ptr, inherited)
		out["type"] = toAny(append(slices.Clone(s.Type.Slice()), openapi3.TypeNull))
		return out
	}
	c.sources[ptr+"/else"] = s
	c.added += 2 // if and then
	rest := c.assertions(s, ptr+"/else", inherited)
	var null any = true
	if enum, ok := rest["enum"]; ok {
		null = map[string]any{"enum": enum}
	}
	return map[string]any{"if": map[string]any{"type": openapi3.TypeNull}, "then": null, "else": rest}
}

// assertions converts the keywords of a schema that assert something.
//
// On the value of a form or a multipart body (c.top), the schema gets no
// nameCase: the names of such a body get alias instead (spec 010, Forms,
// multipart and text). In a multipart body, the schemas of its names that
// are binary become true (part). The values below it are no longer the top
// of a body, and the schemas on its value are.
func (c *converter) assertions(s *openapi3.Schema, ptr string, inherited map[string]bool) map[string]any {
	c.converted++
	if c.copying == 0 {
		if c.once[s] {
			c.again++
		}
		c.once[s] = true
	}
	c.open[s] = true
	defer delete(c.open, s)
	top, trueItems := c.top, c.trueItems == s
	c.top, c.trueItems = kindJSON, nil
	defer func() { c.top = top }()
	child := c.schemaRef
	if top == kindMultipart {
		child = func(sr *openapi3.SchemaRef, ptr string, _ map[string]bool) any { return c.part(sr, ptr, false) }
	}
	out := map[string]any{}

	var types []string
	if s.Type != nil {
		types = slices.Clone(s.Type.Slice())
	}
	switch len(types) {
	case 0:
	case 1:
		out["type"] = types[0]
	default:
		out["type"] = toAny(types)
	}
	if len(s.Enum) > 0 {
		out["enum"] = c.value(s.Enum, ptr+"/enum")
	}
	switch {
	case s.Const != nil:
		out["const"] = c.value(s.Const, ptr+"/const")
	case c.is31 && constNull(s):
		out["const"] = nil
	}
	switch f := s.Format; f {
	case "date", "date-time", "byte":
		out["format"] = f
	case "int32", "int64":
		if slices.Contains(types, openapi3.TypeInteger) {
			out["format"] = f
		}
	}

	// Numbers. The boolean exclusiveMinimum of 3.0 turns minimum into the
	// number of 2020-12.
	if s.Min != nil {
		if s.ExclusiveMin.IsTrue() {
			out["exclusiveMinimum"] = number(*s.Min)
		} else {
			out["minimum"] = number(*s.Min)
		}
	}
	if v := s.ExclusiveMin.Value; v != nil {
		out["exclusiveMinimum"] = number(*v)
	}
	if s.Max != nil {
		if s.ExclusiveMax.IsTrue() {
			out["exclusiveMaximum"] = number(*s.Max)
		} else {
			out["maximum"] = number(*s.Max)
		}
	}
	if v := s.ExclusiveMax.Value; v != nil {
		out["exclusiveMaximum"] = number(*v)
	}
	if s.MultipleOf != nil {
		out["multipleOf"] = number(*s.MultipleOf)
	}

	// Strings.
	if s.MinLength > 0 {
		out["minLength"] = count(s.MinLength)
	}
	if s.MaxLength != nil {
		out["maxLength"] = count(*s.MaxLength)
	}
	if s.Pattern != "" {
		out["pattern"] = goPattern(s.Pattern)
	}

	// Arrays.
	if s.MinItems > 0 {
		out["minItems"] = count(s.MinItems)
	}
	if s.MaxItems != nil {
		out["maxItems"] = count(*s.MaxItems)
	}
	if s.UniqueItems {
		out["uniqueItems"] = true
	}
	switch {
	case trueItems:
		out["items"] = true
	case s.Items != nil:
		out["items"] = c.schemaRef(s.Items, ptr+"/items", nil)
	}
	if len(s.PrefixItems) > 0 {
		out["prefixItems"] = c.list(s.PrefixItems, ptr+"/prefixItems", nil)
	}
	if s.Contains != nil {
		out["contains"] = c.schemaRef(s.Contains, ptr+"/contains", nil)
	}
	if s.MinContains != nil {
		out["minContains"] = count(*s.MinContains)
	}
	if s.MaxContains != nil {
		out["maxContains"] = count(*s.MaxContains)
	}
	if v, ok := c.boolSchema(s.UnevaluatedItems, ptr+"/unevaluatedItems", c.schemaRef); ok {
		out["unevaluatedItems"] = v
	}

	// Objects. A required property that is readOnly may be missing in a
	// request (spec 010, readOnly).
	if len(s.Properties) > 0 {
		if top == kindMultipart {
			out["properties"] = c.partProperties(s.Properties, ptr+"/properties")
		} else {
			out["properties"] = c.schemas(s.Properties, ptr+"/properties", true, child)
		}
	}
	readOnly := inherited
	if len(s.Required) > 0 || len(s.AllOf)+len(s.AnyOf)+len(s.OneOf) > 0 || s.Then != nil || s.Else != nil {
		readOnly = c.readOnlyNames(s, inherited)
	}
	if len(s.Required) > 0 {
		var required []any
		for _, name := range s.Required {
			c.declared[name] = true
			if !readOnly[name] {
				required = append(required, name)
			}
		}
		if len(required) > 0 {
			out["required"] = required
		}
	}
	if s.MinProps > 0 {
		out["minProperties"] = count(s.MinProps)
	}
	if s.MaxProps != nil {
		out["maxProperties"] = count(*s.MaxProps)
	}
	if v, ok := c.boolSchema(s.AdditionalProperties, ptr+"/additionalProperties", child); ok {
		out["additionalProperties"] = v
	}
	if len(s.PatternProperties) > 0 {
		pp := map[string]any{}
		for _, p := range slices.Sorted(maps.Keys(s.PatternProperties)) {
			pp[goPattern(p)] = child(s.PatternProperties[p], ptr+"/patternProperties/"+escapeToken(p), nil)
		}
		out["patternProperties"] = pp
	}
	if len(s.DependentSchemas) > 0 {
		c.top = top // they check the same value
		out["dependentSchemas"] = c.schemas(s.DependentSchemas, ptr+"/dependentSchemas", false, c.schemaRef)
		c.top = kindJSON
	}
	if len(s.DependentRequired) > 0 {
		dr := map[string]any{}
		for name, names := range s.DependentRequired {
			c.declared[name] = true
			for _, n := range names {
				c.declared[n] = true
			}
			dr[name] = toAny(names)
		}
		out["dependentRequired"] = dr
	}
	if s.PropertyNames != nil {
		out["propertyNames"] = c.schemaRef(s.PropertyNames, ptr+"/propertyNames", nil)
	}
	if v, ok := c.boolSchema(s.UnevaluatedProperties, ptr+"/unevaluatedProperties", child); ok {
		out["unevaluatedProperties"] = v
	}
	c.top = top // the combinations check the same value

	// Combinations. The schemas of allOf, anyOf and oneOf check the same
	// value, so they inherit its readOnly properties. A discriminator takes
	// the place of the oneOf, or else the anyOf, that it chooses from.
	var allOf []any
	if len(s.AllOf) > 0 {
		allOf = c.list(s.AllOf, ptr+"/allOf", readOnly)
	}
	chosen := ""
	if d := s.Discriminator; d != nil && d.PropertyName != "" {
		branches, keyword := s.OneOf, "oneOf"
		if len(branches) == 0 {
			branches, keyword = s.AnyOf, "anyOf"
		}
		if len(branches) > 0 {
			if parts := c.discriminator(d, branches, ptr, keyword, readOnly); parts != nil {
				chosen = keyword
				allOf = append(allOf, parts...)
			}
		}
	}
	if len(s.AnyOf) > 0 && chosen != "anyOf" {
		out["anyOf"] = c.list(s.AnyOf, ptr+"/anyOf", readOnly)
	}
	if len(s.OneOf) > 0 && chosen != "oneOf" {
		out["oneOf"] = c.list(s.OneOf, ptr+"/oneOf", readOnly)
	}
	if s.Not != nil {
		out["not"] = c.schemaRef(s.Not, ptr+"/not", nil)
	}
	if s.If != nil {
		out["if"] = c.schemaRef(s.If, ptr+"/if", nil)
	}
	if s.Then != nil {
		out["then"] = c.schemaRef(s.Then, ptr+"/then", readOnly)
	}
	if s.Else != nil {
		out["else"] = c.schemaRef(s.Else, ptr+"/else", readOnly)
	}
	if len(allOf) > 0 {
		out["allOf"] = allOf
	}
	if top != kindJSON {
		return out
	}
	if names := c.caseNames(s); len(names) > 0 {
		out[RuleNameCase] = toAny(names)
	}
	return out
}

// caseNames gives the names that the vocabulary nameCase checks on the
// value of s: those that s and the schemas on its value declare, without
// the branches of a discriminator (schemasOnValue).
func (c *converter) caseNames(s *openapi3.Schema) []string {
	names, ok := c.onValue[s]
	if !ok {
		// The load bounds the schemas on one value (maxExpansion), so
		// none is left out.
		on, _ := schemasOnValue([]*openapi3.Schema{s}, nil)
		names = declaredOn(on)
		c.onValue[s] = names
	}
	return names
}

// constNull reports whether a schema has const: null, which the library
// reads as no const. Only the lines of the elements keep a trace of it, so
// load reads a 3.1 document whose files hold one with its lines.
func constNull(s *openapi3.Schema) bool {
	if s.Const != nil || s.Origin == nil {
		return false
	}
	_, ok := s.Origin.Fields.Lookup("const")
	return ok
}

// discriminator turns the branches of oneOf or anyOf into a choice by the
// value of the property (spec 010, discriminator): the property must be
// there, its value must name a branch through mapping or the component name
// of the branch, and only that branch is checked. It gives the entries for
// allOf, or nil if no value names a branch: the branches then stay a plain
// oneOf or anyOf.
func (c *converter) discriminator(d *openapi3.Discriminator, branches openapi3.SchemaRefs, schemaPtr, keyword string, readOnly map[string]bool) []any {
	ptr := schemaPtr + "/" + keyword
	type choice struct {
		values []any
		schema any
	}
	var choices []*choice
	byBranch := map[int]*choice{}
	taken := map[string]bool{}
	var all []any
	choose := func(value string, branch int, schema func() any) {
		ch := byBranch[branch]
		if branch < 0 || ch == nil {
			ch = &choice{schema: schema()}
			choices = append(choices, ch)
			if branch >= 0 {
				byBranch[branch] = ch
			}
		}
		ch.values = append(ch.values, value)
		all = append(all, value)
		taken[value] = true
	}
	branchSchema := func(i int) func() any {
		return func() any { return c.schemaRef(branches[i], ptr+"/"+strconv.Itoa(i), readOnly) }
	}
	for _, value := range slices.Sorted(maps.Keys(d.Mapping)) {
		m := d.Mapping[value]
		if i := branchIndex(branches, (*openapi3.SchemaRef)(&m)); i >= 0 {
			choose(value, i, branchSchema(i))
			continue
		}
		target := c.mappingTarget((*openapi3.SchemaRef)(&m))
		if target == nil {
			c.finding(CodeDocumentInvalid, c.sources[schemaPtr], "discriminator",
				fmt.Sprintf("The discriminator mapping %q at %s names no schema.", m.Ref, c.place(schemaPtr)))
			continue
		}
		choose(value, -1, func() any { return c.schemaRef(target, ptr, nil) })
	}
	for i, b := range branches {
		if b == nil {
			continue
		}
		if name := componentName(b.Ref); name != "" && !taken[name] {
			choose(name, i, branchSchema(i))
		}
	}
	if len(all) == 0 {
		return nil
	}
	name := defDiscriminator + strconv.Itoa(c.discs)
	c.discs++
	c.defs[name] = map[string]any{"enum": all}
	c.places[name] = "the discriminator at " + c.place(schemaPtr)
	c.declared[d.PropertyName] = true
	parts := []any{map[string]any{
		"required":   []any{d.PropertyName},
		"properties": map[string]any{d.PropertyName: map[string]any{"$ref": "#/$defs/" + escapeToken(name)}},
	}}
	for _, ch := range choices {
		parts = append(parts, map[string]any{
			"if": map[string]any{
				"required":   []any{d.PropertyName},
				"properties": map[string]any{d.PropertyName: map[string]any{"enum": ch.values}},
			},
			"then": ch.schema,
		})
	}
	return parts
}

// branchIndex finds the branch that a mapping names: by its $ref, by its
// component name, or by the schema it reaches.
func branchIndex(branches openapi3.SchemaRefs, m *openapi3.SchemaRef) int {
	for i, b := range branches {
		switch {
		case b == nil:
		case b.Ref != "" && b.Ref == m.Ref,
			!strings.Contains(m.Ref, "/") && componentName(b.Ref) == m.Ref,
			m.Value != nil && b.Value == m.Value:
			return i
		}
	}
	return -1
}

// mappingTarget resolves a mapping that names no branch. The loader resolves
// a mapping only in another file; a name or a #/components/schemas/ $ref is
// looked up here.
func (c *converter) mappingTarget(m *openapi3.SchemaRef) *openapi3.SchemaRef {
	if m.Value != nil {
		return m
	}
	name, value := localComponent(c.doc, m.Ref)
	if value == nil {
		return nil
	}
	return &openapi3.SchemaRef{Ref: "#/components/schemas/" + name, Value: value}
}

// localComponent gives the schema of the document's components that a
// mapping names by its name or by a #/components/schemas/ $ref.
func localComponent(doc *openapi3.T, ref string) (string, *openapi3.Schema) {
	name := ref
	if strings.Contains(name, "/") {
		name = componentName(ref)
		if !strings.HasPrefix(ref, "#") {
			name = ""
		}
	}
	if name == "" || doc.Components == nil || doc.Components.Schemas[name] == nil {
		return "", nil
	}
	return name, doc.Components.Schemas[name].Value
}

// readOnlyNames gives inherited and the properties that s, or a schema that
// its allOf reaches, declares readOnly.
func (c *converter) readOnlyNames(s *openapi3.Schema, inherited map[string]bool) map[string]bool {
	own, ok := c.readOnly[s]
	if !ok {
		own = map[string]bool{}
		seen := map[*openapi3.Schema]bool{}
		var visit func(*openapi3.Schema)
		visit = func(s *openapi3.Schema) {
			if s == nil || seen[s] {
				return
			}
			seen[s] = true
			for name, p := range s.Properties {
				if p != nil && p.Value != nil && p.Value.ReadOnly {
					own[name] = true
				}
			}
			for _, m := range s.AllOf {
				if m != nil {
					visit(m.Value)
				}
			}
		}
		visit(s)
		c.readOnly[s] = own
	}
	if len(inherited) == 0 {
		return own
	}
	out := maps.Clone(inherited)
	maps.Copy(out, own)
	return out
}

func (c *converter) list(l openapi3.SchemaRefs, ptr string, readOnly map[string]bool) []any {
	out := make([]any, len(l))
	for i, sr := range l {
		out[i] = c.schemaRef(sr, ptr+"/"+strconv.Itoa(i), readOnly)
	}
	return out
}

// converts is a way to convert a schema: schemaRef, or part for the names
// of the top of a multipart body.
type converts func(sr *openapi3.SchemaRef, ptr string, readOnly map[string]bool) any

func (c *converter) schemas(m openapi3.Schemas, ptr string, declare bool, convert converts) map[string]any {
	out := make(map[string]any, len(m))
	for _, name := range slices.Sorted(maps.Keys(m)) {
		if declare {
			c.declared[name] = true
		}
		out[name] = convert(m[name], ptr+"/"+escapeToken(name), nil)
	}
	return out
}

// partProperties converts the properties of a schema on the value of a
// multipart body (part).
func (c *converter) partProperties(m openapi3.Schemas, ptr string) map[string]any {
	out := make(map[string]any, len(m))
	for _, name := range slices.Sorted(maps.Keys(m)) {
		c.declared[name] = true
		out[name] = c.part(m[name], ptr+"/"+escapeToken(name), c.unread[name])
	}
	return out
}

func (c *converter) boolSchema(b openapi3.BoolSchema, ptr string, convert converts) (any, bool) {
	switch {
	case b.Has != nil:
		return *b.Has, true
	case b.Schema != nil:
		return convert(b.Schema, ptr, nil), true
	}
	return nil, false
}

// value turns a value of the document, as enum or const hold it, into the
// form the compiler reads, with exact numbers.
func (c *converter) value(v any, ptr string) any {
	raw, err := json.Marshal(v)
	if err == nil {
		var out any
		if out, err = jsonschema.UnmarshalJSON(bytes.NewReader(raw)); err == nil {
			return out
		}
	}
	c.finding(CodeDocumentInvalid, c.sources[ptr[:strings.LastIndexByte(ptr, '/')]], "", fmt.Sprintf("The value at %s is not JSON.", c.place(ptr)))
	return nil
}

// number writes a number of the document as the shortest decimal that
// reads back as the same float64, so that 0.1 stays 1/10 for multipleOf.
func number(f float64) json.Number {
	return json.Number(strconv.FormatFloat(f, 'g', -1, 64))
}

func count(n uint64) json.Number {
	return json.Number(strconv.FormatUint(n, 10))
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// goPattern rewrites the escape \uXXXX of ECMA-262, which Go lacks, as
// \x{XXXX}, in either case of the hex digits. An escaped backslash stays.
func goPattern(p string) string {
	if !strings.Contains(p, `\u`) {
		return p
	}
	var sb strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '\\' || i+1 == len(p) {
			sb.WriteByte(p[i])
			continue
		}
		if p[i+1] == 'u' && i+6 <= len(p) && isHex(p[i+2:i+6]) {
			sb.WriteString(`\x{` + p[i+2:i+6] + `}`)
			i += 5
			continue
		}
		sb.WriteString(p[i : i+2])
		i++
	}
	return sb.String()
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i] | 0x20; !('0' <= s[i] && s[i] <= '9') && !('a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// place describes a pointer of the resource as a place of the document.
func (c *converter) place(ptr string) string {
	rest, ok := strings.CutPrefix(ptr, "/$defs/")
	if !ok {
		return ptr
	}
	name, rest, _ := strings.Cut(rest, "/")
	name = unescaper.Replace(name)
	if !c.is31 {
		rest = withoutElse(rest)
	}
	where := c.places[name]
	if rest == "" {
		return where
	}
	if strings.HasPrefix(name, defBody) {
		return where + " at /" + rest
	}
	return where + "/" + rest
}

// withoutElse drops from the tokens of a pointer into a converted 3.0 schema
// the else of nullable, which stands where a keyword stands: 3.0 has no else
// of its own. A token after properties and the like is a name or an index,
// and the value of enum or const is no schema.
func withoutElse(rest string) string {
	if rest == "" {
		return rest
	}
	tokens := strings.Split(rest, "/")
	out := tokens[:0:0]
	for i := 0; i < len(tokens); i++ {
		switch tok := tokens[i]; tok {
		case "else":
			continue
		case "properties", "patternProperties", "dependentSchemas", "allOf", "anyOf", "oneOf", "prefixItems", "$defs":
			out = append(out, tokens[i:min(i+2, len(tokens))]...)
			i++
			continue
		case "enum", "const":
			out = append(out, tokens[i:]...)
			i = len(tokens)
			continue
		}
		out = append(out, tokens[i])
	}
	return strings.Join(out, "/")
}

// finding adds a finding; s, if known, gives its line through its Origin.
func (c *converter) finding(code string, s *openapi3.Schema, field, message string) {
	c.findings = append(c.findings, newFinding(code, s, field, message))
}

func newFinding(code string, s *openapi3.Schema, field, message string) Finding {
	f := Finding{Code: code, Message: message}
	if s != nil && s.Origin != nil {
		loc := s.Origin.Key
		if l, ok := s.Origin.Fields.Lookup(field); field != "" && ok {
			loc = &l
		}
		if loc != nil {
			f.File, f.Line = loc.File, loc.Line
		}
	}
	return f
}

// compileFindings turns an error of Compile into findings. whole reports
// that the resource as a whole was refused; ok is false for an error that is
// no fault of the document.
func (c *converter) compileFindings(err error) (findings []Finding, whole, ok bool) {
	var re *jsonschema.InvalidRegexError
	var se *jsonschema.SchemaValidationError
	switch {
	case errors.As(err, &re):
		tokens := pointerTokens(re.URL)
		if len(tokens) == 0 {
			return nil, false, false
		}
		return []Finding{c.patternFinding(pointer(tokens))}, false, true
	case errors.As(err, &se):
		var ve *jsonschema.ValidationError
		if !errors.As(se.Err, &ve) {
			return nil, true, false
		}
		base := pointerTokens(se.URL) // the schema that was validated
		seen := map[string]bool{}
		var walk func(*jsonschema.ValidationError)
		walk = func(e *jsonschema.ValidationError) {
			_, names := e.ErrorKind.(*kind.PropertyNames) // the causes are at the names
			if len(e.Causes) > 0 && !names {
				for _, cause := range e.Causes {
					walk(cause)
				}
				return
			}
			ptr := pointer(append(slices.Clip(base), e.InstanceLocation...))
			if seen[ptr] || len(findings) == 100 {
				return
			}
			seen[ptr] = true
			if isRegex(e) {
				findings = append(findings, c.patternFinding(ptr))
				return
			}
			findings = append(findings, newFinding(CodeDocumentInvalid, c.schemaAt(ptr), "",
				fmt.Sprintf("The schema at %s is not valid JSON Schema.", c.place(ptr))))
		}
		walk(ve)
		return findings, true, true
	}
	return nil, false, false
}

// isRegex reports whether an error of the meta-schema is about the format
// regex. Want of Format is the name of the format in the meta-schema.
func isRegex(e *jsonschema.ValidationError) bool {
	if f, ok := e.ErrorKind.(*kind.Format); ok && f.Want == "regex" {
		return true
	}
	return slices.ContainsFunc(e.Causes, isRegex)
}

// patternFinding reports a pattern, or a key of patternProperties, at ptr
// that Go cannot compile (spec 010, DOCUMENT_UNSUPPORTED).
func (c *converter) patternFinding(ptr string) Finding {
	field := ptr[strings.LastIndexByte(ptr, '/')+1:]
	what := "the pattern"
	if field == "patternProperties" {
		what = "a key of patternProperties"
	}
	return newFinding(CodeDocumentUnsupported, c.schemaAt(ptr), field, fmt.Sprintf(
		"Go cannot compile %s at %s: its expressions take linear time and have no look-ahead, look-behind or back-reference.", what, c.place(ptr)))
}

// schemaAt gives the schema of the document that holds ptr, if known.
func (c *converter) schemaAt(ptr string) *openapi3.Schema {
	for ptr != "" && c.sources[ptr] == nil {
		ptr = ptr[:strings.LastIndexByte(ptr, '/')]
	}
	return c.sources[ptr]
}

// countedPattern compiles a pattern with the copy of Go's matcher whose
// match counts its steps (third_party/regexp). The check of a body charges
// them to its bound, and a match stops once the bound is spent or the
// context has ended (spec 010, Memory).
func countedPattern(p string) (jsonschema.Regexp, error) {
	re, err := counted.Compile(p)
	if err != nil {
		return nil, err
	}
	return re, nil
}

// refuseLoader loads nothing: the resource holds every schema, and a
// reference that leaves it is a fault.
type refuseLoader struct{}

func (refuseLoader) Load(string) (any, error) {
	return nil, errors.New("oas: the bodies resource refers to nothing outside itself")
}

// The formats that spec 010 checks, besides date and date-time, which the
// library defines as RFC 3339 does. Every other format is dropped when the
// schemas are converted.
var bodyFormats = []*jsonschema.Format{
	{Name: "byte", Validate: validateByte},
	{Name: "int32", Validate: integerFormat(math.MinInt32, math.MaxInt32)},
	{Name: "int64", Validate: integerFormat(math.MinInt64, math.MaxInt64)},
}

var errFormat = errors.New("oas: the value does not have the format") // never the value

// validateByte accepts standard base64 with padding (RFC 4648, section 4).
func validateByte(v any) error {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	if len(s)%4 != 0 {
		return errFormat
	}
	padding := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '=':
			if i < len(s)-2 {
				return errFormat
			}
			padding++
		case padding > 0:
			return errFormat
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '+', c == '/':
		default:
			return errFormat
		}
	}
	return nil
}

// integerFormat accepts a number without a fraction from min to max. The
// body is read with float64 numbers, so max of int64 is 2^63, which it
// accepts: that float64 also stands for 2^63-1, a common sentinel such as
// Long.MAX_VALUE (spec 010, JSON numbers).
func integerFormat(min, max int64) func(any) error {
	lo, hi := float64(min), float64(max)
	return func(v any) error {
		var f float64
		switch n := v.(type) {
		case float64:
			f = n
		case json.Number:
			var err error
			if f, err = strconv.ParseFloat(string(n), 64); err != nil {
				return errFormat
			}
		default:
			return nil
		}
		if f != math.Trunc(f) || f < lo || f > hi {
			return errFormat
		}
		return nil
	}
}
