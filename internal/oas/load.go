package oas

import (
	"io/fs"
	"sync"

	"github.com/andreaseri/gatewright/internal/oasload"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
)

// The codes of a finding about a document (spec 010, The same check in the
// pipeline).
const (
	CodeDocumentInvalid     = oasload.CodeDocumentInvalid
	CodeDocumentUnsupported = oasload.CodeDocumentUnsupported
	CodeDocumentUnchecked   = oasload.CodeDocumentUnchecked
)

// Finding is a problem of a document, for gwr validate and for the line of a
// load that failed.
type Finding = oasload.Finding

// LoadError is a document that cannot be used. Findings holds every error
// that the load found, then its warnings.
type LoadError = oasload.LoadError

// Document is a loaded OpenAPI document with its compiled bodies and its
// checkers. It never changes after Load and is safe for concurrent use.
type Document struct {
	*oasload.Document

	// The checkers by base path. A request reads one without a lock; a
	// build holds up only the requests of its own base path (Checker).
	checkers sync.Map // string to *checkerOnce
}

// checkerOnce is the checker of one base path, built once.
type checkerOnce struct {
	once sync.Once
	c    *Checker
	err  error
}

// buildHook, if set, runs at the start of each build of a checker: a test
// holds a build up with it.
var buildHook func(basePath string)

// Is reports whether a file is an OpenAPI document: a JSON or YAML file whose
// top level has the key openapi. It reads only files named .json, .yaml or
// .yml; Load reads any name.
func Is(dir fs.FS, name string) bool { return oasload.Is(dir, name) }

// Load reads a document and the files it refers to from dir, which is the
// @<digest> directory and nothing else, as oasload.Load does. A document
// that cannot be used gives a *LoadError.
//
// It then builds the router for the servers of the document: most
// configurations use it, and its errors belong to the load.
func Load(dir fs.FS, name string) (*Document, error) {
	loaded, err := oasload.Load(dir, name)
	if err != nil {
		return nil, err
	}
	d := &Document{Document: loaded}
	if _, err := d.Checker(""); err != nil {
		findings := []Finding{{Code: CodeDocumentInvalid, File: name, Message: oasload.Sentence("The paths of the document cannot be routed: " + err.Error())}}
		return nil, &LoadError{Findings: append(findings, loaded.Warnings()...)}
	}
	return d, nil
}

// ---- the checker ----

// Checker checks requests against a document with one base path. It is
// safe for concurrent use.
type Checker struct {
	doc      *openapi3.T // the copy that the router reads
	router   routers.Router
	folded   routers.Router    // the routes in the case of FoldCase
	foldOf   map[string]string // the folded route of each route, its variables unnamed
	bodies   *bodies
	patterns oasload.Patterns  // of the parameters, compiled at the load
	names    map[string]string // the path as the document writes it, by its route where they differ
	options  Options
}

// Options are the switches of rules in a configuration (spec 010, rules),
// one field for each. The zero value of each is the default of its switch.
type Options struct {
	AllowAlias            bool // rules.alias: allow
	AllowCharset          bool // rules.charset: allow
	AllowCharsetMissing   bool // rules.charsetMissing: allow
	AllowMethodOverride   bool // rules.methodOverride: allow
	AllowNameCase         bool // rules.nameCase: allow
	AllowPathCase         bool // rules.pathCase: allow
	AllowRepeated         bool // rules.repeated: allow
	RejectUndeclaredField bool // rules.undeclaredField: reject
}

// With gives the checker with these options. It shares its routers and
// bodies with c.
func (c *Checker) With(o Options) *Checker {
	cp := *c
	cp.options = o
	return &cp
}

// documentPath gives the path of a route as the document writes it, for the
// name of an operation.
func (c *Checker) documentPath(route string) string {
	if name, ok := c.names[route]; ok {
		return name
	}
	return route
}

// Checker gives the checker for a base path, built once per base path. ""
// means the servers of the document; any other base path replaces them
// (spec 010, Finding the operation). A request takes no lock once its
// checker is built, and a build holds up only the calls for the same base
// path. The result of a build stays, a failure too: the same document
// and base path fail again.
func (d *Document) Checker(basePath string) (*Checker, error) {
	e, ok := d.checkers.Load(basePath)
	if !ok {
		e, _ = d.checkers.LoadOrStore(basePath, &checkerOnce{})
	}
	built := e.(*checkerOnce)
	built.once.Do(func() {
		if buildHook != nil {
			buildHook(basePath)
		}
		built.c, built.err = d.newChecker(basePath)
	})
	return built.c, built.err
}
