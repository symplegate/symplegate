package wsdl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/jacoelho/xsd"
	"github.com/jacoelho/xsd/pkg/xmlstream"
	"github.com/jacoelho/xsd/xsderrors"
)

// This file is the only one that knows the XSD library: the narrow
// interface of open decision 10. Nothing of the library leaves it, neither a
// type nor a code nor a message, so another implementation could stand
// behind Schemas.

// Source is one schema document of a compile.
type Source struct {
	// Name is the path in the directory of the document; "<path>#<n>" for
	// the n-th inline schema of a file; "spg:<name>" for embedded and
	// generated schemas.
	Name string
	Data []byte
	// Refs maps a schemaLocation of the document, as the library passes it
	// (trimmed, inner runs of white space as one space), to the Name of a
	// Source, or to ByNamespace.
	Refs map[string]string
}

// ByNamespace as a value of Refs makes the resolver answer "not found" for
// that location. The library then takes the namespace from another source
// of the compile or from its built-in types of XML Schema.
const ByNamespace = "\x00namespace"

// CompileError is one error of a compile, as the library reports it.
type CompileError struct {
	Source      string // a Source Name, "" if the library names none
	Line        int    // in Source.Data, 0 if unknown
	Code        string // the library's code, e.g. "schema.duplicate"
	Unsupported bool   // a feature the library does not support, such as xs:redefine
	Limit       bool   // a compile limit
	// Failure says that the error blames the caller or the library, not the
	// schemas: a location the resolver does not hold (schema.read), an
	// option, no source, or an internal fault.
	Failure bool
	Message string // the library's message: text of the schemas, never of a request
}

// CompileErrors holds every error of a compile in the library's order.
type CompileErrors []CompileError

func (e CompileErrors) Error() string {
	if len(e) == 0 {
		return "the schemas do not compile"
	}
	first := e[0]
	return fmt.Sprintf("%s line %d: %s: %s", first.Source, first.Line, first.Code, first.Message)
}

// compileOptions raise four limits above the library's defaults, which
// refuse moderate inheritance: 150 chains of 20 extensions on a base of 100
// elements and 30 attributes, 0.66 MB, exceed the default of 1,000,000
// dependency steps (TestCompileLimitsRaised). The defaults of 64 MiB per
// source and 256 MiB in all stay.
var compileOptions = xsd.CompileOptions{
	MaxSchemaSources:             maxSchemaSources,
	MaxSchemaDependencySteps:     1 << 26,
	MaxSchemaInstantiatedNodes:   1 << 24,
	MaxContentModelAnalysisSteps: 1 << 28,
}

// embedded holds the library's source of every embedded schema, built once:
// xsd.Bytes copies and hashes its data on every call.
var embedded = sync.OnceValue(func() map[string]xsd.SchemaSource {
	m := make(map[string]xsd.SchemaSource, len(wellKnownSchemas))
	for _, w := range wellKnownSchemas {
		m[w.name] = xsd.Bytes(w.name, w.data)
	}
	return m
})

// errNotHeld is what the resolver answers for a location that the loader
// did not resolve. It is a plain error, never xsderrors.ErrSchemaNotFound,
// so the library refuses the compile with schema.read and leaves no gap.
var errNotHeld = errors.New("the location is not one of the document")

// CompileSchemas compiles every source in one set. Its error is
// CompileErrors if the library refuses the schemas, and a plain error if the
// sources themselves are wrong.
func CompileSchemas(sources []Source) (Schemas, error) {
	byName := make(map[string]*Source, len(sources))
	for i := range sources {
		s := &sources[i]
		if _, ok := byName[s.Name]; ok {
			return nil, fmt.Errorf("two schema sources are named %q", s.Name)
		}
		byName[s.Name] = s
	}
	// One library source per Source, and the resolver returns that same
	// value for every reference to it: a source built again is charged
	// against MaxSchemaTotalBytes again (go doc xsd.Resolver).
	built := make(map[string]xsd.SchemaSource, len(sources))
	resolve := func(base, location string) (xsd.SchemaSource, error) {
		from, ok := byName[base]
		if !ok {
			return xsd.SchemaSource{}, errNotHeld
		}
		to, ok := from.Refs[location]
		switch {
		case !ok:
			return xsd.SchemaSource{}, errNotHeld
		case to == ByNamespace:
			return xsd.SchemaSource{}, xsderrors.ErrSchemaNotFound
		}
		target, ok := built[to]
		if !ok {
			return xsd.SchemaSource{}, errNotHeld
		}
		return target, nil
	}
	for i := range sources {
		s := &sources[i]
		var src xsd.SchemaSource
		if w := embeddedSource(*s); w != nil {
			src = embedded()[w.name]
		} else {
			src = xsd.Bytes(s.Name, s.Data)
		}
		built[s.Name] = src.WithResolver(resolve)
	}
	start := rootSources(sources)
	roots := make([]xsd.SchemaSource, 0, len(start))
	for _, i := range start {
		roots = append(roots, built[sources[i].Name])
	}
	engine, err := xsd.CompileWithOptions(compileOptions, roots...)
	if err != nil {
		return nil, compileErrors(err)
	}
	return &schemas{engine: engine}, nil
}

// rootSources returns the indexes of the sources a compile starts from:
// those that no other source names in its Refs. The library reaches the
// others through the resolver, in the context of the reference. A schema
// without a target namespace that is only included thus takes the namespace
// of its includer; compiled on its own as well, its references to the
// includer's components would not resolve (tested). A cycle of references
// that no such source reaches starts at its first source.
func rootSources(sources []Source) []int {
	index := make(map[string]int, len(sources))
	for i := range sources {
		index[sources[i].Name] = i
	}
	named := make([]bool, len(sources))
	for i := range sources {
		for _, to := range sources[i].Refs {
			if j, ok := index[to]; ok && j != i {
				named[j] = true
			}
		}
	}
	reached := make([]bool, len(sources))
	visit := func(i int) {
		stack := []int{i}
		reached[i] = true
		for len(stack) > 0 {
			k := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, to := range sources[k].Refs {
				if j, ok := index[to]; ok && !reached[j] {
					reached[j] = true
					stack = append(stack, j)
				}
			}
		}
	}
	var out []int
	for i := range sources {
		if !named[i] {
			out = append(out, i)
			visit(i)
		}
	}
	for i := range sources {
		if !reached[i] {
			out = append(out, i)
			visit(i)
		}
	}
	return out
}

// compileErrors turns the library's error into CompileErrors.
func compileErrors(err error) CompileErrors {
	var out CompileErrors
	for _, e := range xsderrors.Flatten(err) {
		d, ok := errors.AsType[*xsderrors.Error](e)
		if !ok {
			out = append(out, CompileError{Code: string(xsderrors.CodeInternalInvariant), Failure: true, Message: "the XSD library returned an error of an unknown type"})
			continue
		}
		code := d.Code()
		out = append(out, CompileError{
			Source:      d.Path(),
			Line:        int(d.Line()),
			Code:        string(code),
			Unsupported: code.Category() == xsderrors.CategoryUnsupported,
			Limit:       code == xsderrors.CodeSchemaLimit,
			Failure: code == xsderrors.CodeSchemaRead || code == xsderrors.CodeSchemaOption ||
				code == xsderrors.CodeSchemaNoSources || code.Category() == xsderrors.CategoryInternal,
			Message: d.Message(),
		})
	}
	if len(out) == 0 {
		out = append(out, CompileError{Code: string(xsderrors.CodeInternalInvariant), Failure: true, Message: "the XSD library returned an empty error"})
	}
	return out
}

// Schemas checks one envelope against a compiled set of schemas.
type Schemas interface {
	// Validate reads one envelope from r. nil, nil: valid. *SchemaError: the
	// first violation, or a fatal error later in the message that replaced
	// it. error: the check could not end, because ctx is done or r failed;
	// errors.Is(err, context.DeadlineExceeded) works.
	Validate(ctx context.Context, r io.Reader, lim Limits) (*SchemaError, error)
}

// Limits are the measures of one message that pass 1 found.
type Limits struct {
	StreamBytes  int64 // what r yields
	LongestToken int64 // the longest text run, start tag or base64 part that r yields
	// IdentityEntries is MaxIdentityEntries: what Cost reserved for, or 16
	// if the schemas use neither ID nor identity constraints.
	IdentityEntries int
}

// ErrorKind tells what a SchemaError is.
type ErrorKind uint8

const (
	Invalid    ErrorKind = iota + 1 // the schemas refuse the message
	Malformed                       // XML that the reader refuses
	TooComplex                      // a limit
)

// SchemaError is the first violation of a message.
type SchemaError struct {
	Kind ErrorKind
	Rule string // a rule of spec 010, e.g. "facet"
	// Path holds the local names of the elements from the root down to the
	// place of the violation; "" stands where the library names an element
	// in its namespace, which only an element the schemas do not know gets.
	// Empty for Malformed and for the reader's limits: what the reader
	// refuses has no place.
	Path []string
}

// The bounds of pass 2. tokenFloor keeps small messages with many namespace
// declarations valid: the reader caps the attributes of a tag at
// MaxInstanceTokenBytes/176, and a SOAP envelope with 17 declarations is
// 456 bytes (tested, 2026-12-28).
//
// The work on one value outside patterns, every union member and list item
// the check tries, costs the bytes of each attempt: a plain value its
// bytes, a list about twice as many. Without a bound a list of a union of
// 100 members in 4 MiB held a check for 11 s after its time limit; with it
// the check refuses it after 0.6 s, and after 2 s in 16 MiB. A list of a
// union of two passes in 16 MiB (tested, 2026-12-28).
const (
	maxDepth        = 100
	maxAttributes   = 256
	tokenFloor      = 64 << 10
	patternWork     = 1 << 25 // per value: about 90 ms at the library's worst rate
	patternPerByte  = 8       // table patterns cost at most 2 units per byte, so 4 facets per value fit
	patternWorkBase = 1 << 25
	valueWorkBase   = 1 << 25
	valuePerByte    = 8 // of the longest token, as for the total pattern work
)

type schemas struct {
	engine *xsd.Engine
}

func (s *schemas) Validate(ctx context.Context, r io.Reader, lim Limits) (*SchemaError, error) {
	opts := xsd.ValidateOptions{
		MaxErrors:                   1,
		MaxInstanceDepth:            maxDepth,
		MaxInstanceAttributes:       maxAttributes,
		MaxInstanceBytes:            max(lim.StreamBytes, 1),
		MaxInstanceTextBytes:        max(lim.LongestToken, tokenFloor),
		MaxInstanceTokenBytes:       max(lim.LongestToken, tokenFloor),
		MaxInstanceValueWork:        max(valueWorkBase, valuePerByte*uint64(max(lim.LongestToken, tokenFloor))),
		MaxInstancePatternWork:      patternWork,
		MaxInstanceTotalPatternWork: max(patternWorkBase, patternPerByte*uint64(max(lim.StreamBytes, 0))),
		// Zero would mean the library's default of 100,000.
		MaxIdentityEntries: max(lim.IdentityEntries, 1),
	}
	return validationResult(s.engine.ValidateWithOptions(ctxReader{ctx, r}, opts))
}

// validationResult maps the library's answer. Only Code, Path and Cause are
// read: Message and Error hold values of the request.
func validationResult(err error) (*SchemaError, error) {
	if err == nil {
		return nil, nil
	}
	all := xsderrors.Flatten(err)
	if len(all) == 0 {
		return nil, errors.New("the XSD check failed without a diagnostic")
	}
	d, ok := errors.AsType[*xsderrors.Error](all[0])
	if !ok {
		return nil, errors.New("the XSD check failed with an error of an unknown type")
	}
	code := d.Code()
	switch code {
	case xsderrors.CodeValidationRoot, xsderrors.CodeValidationElement, xsderrors.CodeValidationAttribute,
		xsderrors.CodeValidationText, xsderrors.CodeValidationType, xsderrors.CodeValidationFacet,
		xsderrors.CodeValidationContent, xsderrors.CodeValidationNil, xsderrors.CodeValidationIdentity:
		return &SchemaError{Kind: Invalid, Rule: strings.TrimPrefix(string(code), "validation."), Path: splitPath(d.Path())}, nil
	case xsderrors.CodeUnsupportedEntity:
		// A value of type xs:ENTITY, which only xsi:type can bring: the
		// loader refuses schemas that use the type.
		return &SchemaError{Kind: Invalid, Rule: "type", Path: splitPath(d.Path())}, nil
	case xsderrors.CodeValidationXML:
		return &SchemaError{Kind: Malformed, Rule: "syntax"}, nil
	case xsderrors.CodeUnsupportedDTD:
		return &SchemaError{Kind: Malformed, Rule: "doctype"}, nil
	case xsderrors.CodeUnsupportedExternalEntity:
		return &SchemaError{Kind: Malformed, Rule: "entity"}, nil
	case xsderrors.CodeUnsupportedNonUTF8:
		return &SchemaError{Kind: Malformed, Rule: "encoding"}, nil
	case xsderrors.CodeUnsupportedXMLVersion:
		return &SchemaError{Kind: Malformed, Rule: "xmlVersion"}, nil
	case xsderrors.CodeValidationLimit:
		if l, ok := xmlstream.LimitOf(d.Cause()); ok {
			return &SchemaError{Kind: TooComplex, Rule: readerLimitRule(l)}, nil
		}
		return &SchemaError{Kind: TooComplex, Rule: "limit", Path: splitPath(d.Path())}, nil
	case xsderrors.CodeValidationRead:
		if cause := d.Cause(); cause != nil {
			return nil, cause
		}
		return nil, errors.New("the XSD check failed: " + string(code))
	}
	if code.Category() == xsderrors.CategoryUnsupported {
		return &SchemaError{Kind: Malformed, Rule: "syntax"}, nil
	}
	return nil, errors.New("the XSD check failed: " + string(code))
}

// readerLimitRule names a limit of the XML reader.
func readerLimitRule(l xmlstream.Limit) string {
	switch l {
	case xmlstream.LimitDepth:
		return "depth"
	case xmlstream.LimitAttrs:
		return "attributes"
	default: // LimitTokenBytes, LimitInputBytes
		return "size"
	}
}

// splitPath splits the library's path into local names. The library writes
// "{namespace}local" for an element the schemas do not know; that segment
// becomes "" and ends the path, because a namespace may hold "/" and "}",
// so nothing after it can be split for sure. The cut of the place stops at
// the first "" anyway.
func splitPath(p string) []string {
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return nil
	}
	var out []string
	for p != "" {
		if strings.HasPrefix(p, "{") {
			return append(out, "")
		}
		segment, rest, _ := strings.Cut(p, "/")
		out = append(out, segment)
		p = rest
	}
	return out
}
