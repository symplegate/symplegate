// Command gwr-oas-validation checks requests against an OpenAPI 3.0 or 3.1
// document before they reach the backend (spec 010, V-01). It runs as a
// local ext_proc service in the gateway pod: internal/extproc does the
// protocol, the budgets, the documents and the lines, internal/oas the
// check.
package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/getkin/kin-openapi/openapi3filter"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/oas"
	"github.com/andreaseri/gatewright/internal/policylog"
)

// version is the version of the image, set when it is built:
// go build -ldflags "-X main.version=1.0.0".
var version = "dev"

func main() {
	setup()
	os.Exit(extproc.Main(version, configure, loader{}))
}

// setup sets the global state of kin-openapi before the service checks a
// request: the formats of the spec, and no decoders for YAML and CSV bodies,
// which a multipart part could otherwise name. gwr links internal/oas and
// does not run it.
func setup() {
	oas.SetFormats()
	for _, mediaType := range []string{"application/x-yaml", "application/yaml", "text/csv"} {
		openapi3filter.UnregisterBodyDecoder(mediaType)
	}
}

// bytesPerValue and bytesPerByte are what the check of a JSON body holds
// live per value that the scan counts and per byte of the body (spec 010,
// Memory): the decoded body and the check together. Both apply at once,
// because a body can hold many values and a long string. A long string with
// an escape costs two copies of its bytes while it is decoded, and the
// third byte leaves room for the collector next to many values. The soft
// memory limit covers the rest of the garbage.
const (
	bytesPerValue = 128
	bytesPerByte  = 3
)

// loader reads OpenAPI documents for internal/extproc.
type loader struct{}

func (loader) Is(dir fs.FS, name string) bool { return oas.Is(dir, name) }

// Load returns the document, or the *oas.LoadError, whose Position names the
// place of its first finding.
func (loader) Load(dir fs.FS, name string) (extproc.Document, error) {
	d, err := oas.Load(dir, name)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// config is the configuration of an instance (catalog definition
// gwr-oas-validation 1.0.0).
type config struct {
	Spec           string `json:"spec"`
	Mode           string `json:"mode"`
	BasePath       string `json:"basePath"`
	AliasNames     string `json:"aliasNames"`
	PathCase       string `json:"pathCase"`
	MethodOverride string `json:"methodOverride"`
}

// The texts of a refused configuration: they are logged, so they quote
// nothing of it.
var (
	errConfig         = errors.New("the configuration must be an object with spec, mode, basePath, aliasNames, pathCase and methodOverride only")
	errSpec           = errors.New("the configuration names no document in spec")
	errMode           = errors.New("mode must be reject or report")
	errBasePath       = errors.New("basePath must be a path that starts with exactly one /, without a query")
	errAlias          = errors.New("aliasNames must be allow or reject")
	errPathCase       = errors.New("pathCase must be allow or reject")
	errMethodOverride = errors.New("methodOverride must be allow or reject")
	errDocument       = errors.New("the instance has no OpenAPI document")
)

// configure reads the configuration of an instance strictly: an unknown key
// is refused, so a misspelt option does not silently switch something off.
// Without a mode, aliasNames, pathCase or methodOverride, reject applies
// (spec 010, Policies).
func configure(d *policylog.Document) (extproc.Instance, error) {
	var c config
	if err := json.Unmarshal(d.Config, &c, json.RejectUnknownMembers(true)); err != nil {
		return nil, errConfig
	}
	if c.Spec == "" {
		return nil, errSpec
	}
	switch c.Mode {
	case "", "reject", "report":
	default:
		return nil, errMode
	}
	if c.BasePath != "" {
		u, err := url.Parse(c.BasePath)
		// //host/api would name a host, not a path.
		if err != nil || !strings.HasPrefix(c.BasePath, "/") || strings.HasPrefix(c.BasePath, "//") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, errBasePath
		}
	}
	switch c.AliasNames {
	case "", "reject", "allow":
	default:
		return nil, errAlias
	}
	switch c.PathCase {
	case "", "reject", "allow":
	default:
		return nil, errPathCase
	}
	switch c.MethodOverride {
	case "", "reject", "allow":
	default:
		return nil, errMethodOverride
	}
	return &instance{
		spec:     c.Spec,
		basePath: c.BasePath,
		report:   c.Mode == "report",
		options: oas.Options{
			AllowAliases:        c.AliasNames == "allow",
			AllowPathCase:       c.PathCase == "allow",
			AllowMethodOverride: c.MethodOverride == "allow",
		},
	}, nil
}

// instance checks the requests of one configuration against its document.
type instance struct {
	spec, basePath string
	report         bool
	options        oas.Options
}

func (i *instance) DocumentPath() string { return i.spec }

func (i *instance) Report() bool { return i.report }

func (i *instance) checker(r *extproc.Request) (*oas.Checker, error) {
	d, ok := r.Document.(*oas.Document)
	if !ok || d == nil {
		return nil, errDocument
	}
	c, err := d.Checker(i.basePath)
	if err != nil {
		return nil, err
	}
	return c.With(i.options), nil
}

// Cost scans a JSON body and reserves memory for its values and its bytes.
// A violation of an earlier step is left to Check, which finds it again;
// only the scan, which Check does not repeat, answers here. The line names
// the operation in both cases.
func (i *instance) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	c, err := i.checker(r)
	if err != nil {
		return 0, nil // Check reports it
	}
	operation, values, v := c.Cost(request(r))
	r.SetOperation(operation)
	if v != nil {
		if !scanned(v) {
			return 0, nil
		}
		return 0, violation(v)
	}
	r.Step("counted the values of the body", map[string]int64{"values": values})
	if values == 0 {
		return 0, nil // the body is not parsed
	}
	return values*bytesPerValue + bytesPerByte*int64(len(r.Body)), nil
}

// scanned reports whether a violation comes from the scan of a JSON body.
func scanned(v *oas.Violation) bool {
	if v.In != oas.InBody || v.At != "" {
		return false
	}
	switch v.Rule {
	case oas.RuleSyntax, oas.RuleDuplicateName, oas.RuleUTF8, oas.RuleByteOrderMark, oas.RuleTrailingData, oas.RuleNumber, oas.RuleDepth:
		return true
	}
	return false
}

// Check checks the request; the check of a body stops when ctx ends at the
// time limit, so that it gives back its memory.
func (i *instance) Check(ctx context.Context, r *extproc.Request) (extproc.Outcome, error) {
	c, err := i.checker(r)
	if err != nil {
		return extproc.Outcome{}, err
	}
	operation, v, err := c.Check(ctx, request(r))
	o := extproc.Outcome{Operation: operation}
	if err != nil {
		return o, err
	}
	if v != nil {
		o.Violations, o.Total = []extproc.Violation{*violation(v)}, 1
	}
	return o, nil
}

func request(r *extproc.Request) *oas.Request {
	headers := make([]oas.Header, len(r.Headers))
	for i, h := range r.Headers {
		headers[i] = oas.Header{Name: h.Name, Value: h.Value}
	}
	return &oas.Request{Method: r.Method, Path: r.Path, Headers: headers, Body: r.Body}
}

func violation(v *oas.Violation) *extproc.Violation {
	return &extproc.Violation{Code: v.Code, Status: v.Status, In: v.In, At: v.At, Rule: v.Rule}
}
