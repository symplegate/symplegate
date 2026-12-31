package validate

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/semver"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/oasload"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/wsdl"
)

// The checks of the documents that the validators load (spec 010, The same
// check in the pipeline), and of the version of every document that an API
// names (spec 009, Validation rules).

var (
	codeAPIDocumentInvalid  = finding.Define("API_DOCUMENT_INVALID", finding.Error, "A document that a validator loads is no valid OpenAPI or WSDL document, or an OpenAPI document refers to something outside the input of the resource that names it.")
	codeDocumentUnsupported = finding.Define("DOCUMENT_UNSUPPORTED", finding.Error, "The document is valid, but it uses something that the validator cannot check, such as a pattern with look-ahead or SOAP encoding.")
	codeDocumentUnchecked   = finding.Define("DOCUMENT_UNCHECKED", finding.Warning, "The validator loads the document, but it leaves a part of it unchecked, such as the schema of a body in a media type that it does not read.")
	codeDocumentVersion     = finding.Define("DOCUMENT_VERSION", finding.Error, "`info.version` of an OpenAPI document or `wsdlVersion` is no semantic version, or an API with `wsdl` has no `wsdlVersion`.")
)

// loadCodes are the codes of a load as the loaders write them. Both loaders
// use the same three (TestLoadCodes).
var loadCodes = map[string]finding.Code{
	wsdl.CodeDocumentInvalid:     codeAPIDocumentInvalid,
	wsdl.CodeDocumentUnsupported: codeDocumentUnsupported,
	wsdl.CodeDocumentUnchecked:   codeDocumentUnchecked,
}

// documentCode reports whether gwr validate alone reports a code, and gwr
// explain lists none of its findings (spec 010, The same check in the
// pipeline).
func documentCode(c finding.Code) bool {
	switch c {
	case codeAPIDocumentInvalid, codeDocumentUnsupported, codeDocumentUnchecked, codeDocumentVersion:
		return true
	}
	return false
}

// loadFinding is a finding of a loader: its code as the loader writes it,
// the file below the directory of the pack, and the line, 0 if the loader
// names none.
type loadFinding struct {
	Code, File string
	Line       int
	Message    string
}

// loaders load a document with the code of a validator, chosen by the x-from
// of the property that names it, not by the name of the definition. Each
// returns the findings of the load, and an error only if the loader fails
// without one. Tests replace them.
var loaders = map[string]func(dir fs.FS, name string) ([]loadFinding, error){
	"api.openapi": loadOpenAPI,
	"api.wsdl":    loadWSDL,
}

// loadOpenAPI loads a document with the load of gwr-oas-validation, which
// builds the router but checks no request: internal/oas checks requests,
// which needs net/http, and oasload refuses an operation that no request
// reaches (spec 010, The same check in the pipeline).
func loadOpenAPI(dir fs.FS, name string) ([]loadFinding, error) {
	d, err := oasload.Load(dir, name)
	var found []oasload.Finding
	if le, ok := errors.AsType[*oasload.LoadError](err); ok {
		found = le.Findings
	} else if err != nil {
		return nil, err
	} else {
		found = d.Warnings()
	}
	out := make([]loadFinding, 0, len(found))
	for _, x := range found {
		out = append(out, loadFinding(x))
	}
	return out, nil
}

// loadWSDL loads a document with the loader of gwr-wsdl-validation.
func loadWSDL(dir fs.FS, name string) ([]loadFinding, error) {
	d, err := wsdl.Load(dir, name)
	var found []wsdl.Finding
	if le, ok := errors.AsType[*wsdl.LoadError](err); ok {
		found = le.Findings
	} else if err != nil {
		return nil, err
	} else {
		found = d.Warnings()
	}
	out := make([]loadFinding, 0, len(found))
	for _, x := range found {
		out = append(out, loadFinding(x))
	}
	return out, nil
}

// documentUse is a value that an instance loads: one at a property whose
// x-from is api.openapi or api.wsdl, in a route chain of an API. units are
// those of the group of the API, in every slice that has the use.
type documentUse struct {
	value *resolve.Value
	units []finding.Unit
	api   loadingAPI
}

// loadingAPI is an API in an environment whose route chains load a
// document.
type loadingAPI struct {
	env   string
	group string // the path of the group
	name  string
}

// documentUses collects the values that instances load, each once per
// property, file, input and API in an environment.
type documentUses struct {
	all []*documentUse
	by  map[documentKey]*documentUse
}

// documentKey tells the uses apart.
type documentKey struct {
	from, file string
	in         *load.Input
	api        loadingAPI
}

// add collects the values that the instances of every route chain of the
// visits load (spec 010, The same check in the pipeline). An instance
// whose config cannot be resolved loads nothing: the finding that keeps it
// from resolving fails the run already.
func (d *documentUses) add(f *files, env string, visits []visit) {
	if d.by == nil {
		d.by = map[documentKey]*documentUse{}
	}
	for _, v := range visits {
		api := loadingAPI{env, v.group.Path, v.api.API.Name}
		for _, c := range v.api.Chains {
			for _, i := range c.Instances {
				eachLoaded(i.Config, func(x *resolve.Value) {
					k := documentKey{x.From(), x.File, f.origin(x.Node).Input, api}
					u, ok := d.by[k]
					if !ok {
						u = &documentUse{value: x, api: api}
						d.by[k] = u
						d.all = append(d.all, u)
					}
					u.units = union(u.units, v.group.Units)
				})
			}
		}
	}
}

// eachLoaded calls use for every value of a config at a property whose
// x-from is api.openapi or api.wsdl and that names a file.
func eachLoaded(v *resolve.Value, use func(*resolve.Value)) {
	if v == nil {
		return
	}
	if _, ok := loaders[v.From()]; ok {
		if v.File != "" {
			use(v)
		}
		return
	}
	for _, name := range slices.Sorted(maps.Keys(v.Props)) {
		eachLoaded(v.Props[name], use)
	}
	for _, x := range v.Items {
		eachLoaded(x, use)
	}
}

// loadDocuments loads the pack of every use once per loader, one after
// another, and returns the findings of the loads (spec 010, Findings of a
// load). A finding holds wherever the document is used, so it names no
// environment and no route, and it keeps the APIs that load the document,
// for gwr render. An error means that a loader failed without a finding,
// which is exit code 2.
func loadDocuments(f *files, uses []*documentUse) ([]seen, error) {
	type loadKey struct{ from, at string }
	loads := map[loadKey][]loadFinding{}
	var out []*seen
	byKey := map[seenKey]*seen{}
	for _, u := range uses {
		from := u.value.From()
		p := f.document(u.value)
		if p.at == "" {
			continue // POLICY_FILE_NOT_FOUND or FILE_LOCATION says why
		}
		k := loadKey{from, p.at}
		found, ok := loads[k]
		if !ok {
			var err error
			if found, err = loaders[from](p.fsys, p.name); err != nil {
				return nil, fmt.Errorf("cannot load the document named at %s: %w", where(u.value.Node), err)
			}
			loads[k] = found
		}
		for _, x := range found {
			code, ok := loadCodes[x.Code]
			if !ok {
				panic(fmt.Sprintf("validate: the loader of %s reports the unknown code %q", from, x.Code))
			}
			fd := finding.Finding{Code: code, Severity: code.Severity(), Position: p.position(x), Message: clipMessage(x.Message)}
			s, ok := byKey[keyOf(fd)]
			if !ok {
				s = &seen{Finding: fd, base: true}
				byKey[keyOf(fd)] = s
				out = append(out, s)
			}
			s.Units = union(s.Units, u.units)
			if !slices.Contains(s.loadedBy, u.api) {
				s.loadedBy = append(s.loadedBy, u.api)
			}
		}
	}
	all := make([]seen, 0, len(out))
	for _, s := range out {
		all = append(all, *s)
	}
	return all, nil
}

// position returns where a finding of a load points: to the file and the
// line that the loader names, at column 1. Without a line it points to line
// 1, and without a file of the pack to the start of the document.
func (p docPack) position(x loadFinding) finding.Position {
	file, ok := p.written[x.File]
	if !ok {
		return finding.Position{File: p.written[p.name], Line: 1, Column: 1}
	}
	return finding.Position{File: file, Line: max(x.Line, 1), Column: 1}
}

// maxMessage is the most bytes of a loader's message that a finding keeps.
const maxMessage = 1024

// clipMessage cuts the message of a loader to maxMessage bytes of valid
// UTF-8. It may quote the document, but never a value of a resource (spec
// 001, Messages and secrets).
func clipMessage(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= maxMessage {
		return s
	}
	cut := maxMessage
	for !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// documentVersions checks the version of every document that an API of the
// variant names, with or without a validator (spec 009, DOCUMENT_VERSION):
// info.version of an OpenAPI document, and wsdlVersion, which an API with
// wsdl needs. A wsdl with FILE_LOCATION gets no finding for its missing
// wsdlVersion, because such a value gets only that one (spec 001, Files).
func (f *files) documentVersions(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if a.OpenAPI.Set() {
				if n := f.infoVersion(a.OpenAPI.Node); n != nil {
					if v, _ := n.Text(); !semanticVersion(v) {
						out = append(out, at(codeDocumentVersion, n, g.Units, "info.version: %q is no semantic version, such as 1.0.0", v))
					}
				}
			}
			if a.WSDL.Set() {
				out = append(out, f.wsdlVersion(a, g.Units)...)
			}
		}
	}
	return out
}

// wsdlVersion checks the wsdlVersion of an API with wsdl.
func (f *files) wsdlVersion(a *model.API, units []finding.Unit) []finding.Finding {
	v := a.WSDLVersion
	switch {
	case v.Node == nil:
		if res, ok := f.lookup(a.WSDL.Node); ok && res.Problem.Location() {
			return nil
		}
		return []finding.Finding{at(codeDocumentVersion, a.WSDL.Node, units, "%s: the API has no wsdlVersion, the semantic version of its WSDL document", a.WSDL.Path)}
	case v.Set() && !semanticVersion(v.V):
		return []finding.Finding{at(codeDocumentVersion, v.Node, units, "%s: %q is no semantic version, such as 1.0.0", v.Path, v.V)}
	}
	return nil
}

// infoVersion returns the value of info.version in the OpenAPI document that
// a value names, nil if the file was not read, cannot be parsed, or its
// info.version is missing or no string: such a document gets no
// DOCUMENT_VERSION (spec 009, No version to read). Each file is parsed once.
//
// The document is read as the loader of the validator reads it: the first
// YAML document of the file, with anchors, aliases, explicit tags and merge
// keys, and an alias at info followed. A syntax error, or a duplicate or
// non-scalar key, which the loader refuses, leaves nothing to read. So does
// a version that only a merge key brings in.
func (f *files) infoVersion(n *source.Node) *source.Node {
	res, ok := f.lookup(n)
	if !ok || res.Problem != load.PathOK {
		return nil
	}
	if v, ok := f.versions[res.Abs]; ok {
		return v
	}
	var v *source.Node
	if data, ok := f.data(res, n); ok {
		docs, problems := source.Parse(res.Written, data)
		if len(docs) > 0 && !slices.ContainsFunc(problems, func(p source.Problem) bool { return !p.Valid }) {
			info := docs[0].Root.Get("info")
			if info != nil && info.Alias != nil {
				info = info.Alias
			}
			if at := info.Get("version"); at != nil {
				if _, ok := at.Text(); ok {
					v = at
				}
			}
		}
	}
	f.versions[res.Abs] = v
	return v
}

// semanticVersion reports whether s is a semantic version as semver.org
// defines it, without a leading v (spec 009, Form). semver.Canonical drops
// the build part and fills in a missing minor or patch, so it gives the
// core of s back only if s has all three numbers.
func semanticVersion(s string) bool {
	v := "v" + s
	core, _, _ := strings.Cut(v, "+")
	return semver.IsValid(v) && semver.Canonical(v) == core
}
