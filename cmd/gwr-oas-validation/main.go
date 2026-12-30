// Command gwr-oas-validation checks requests against an OpenAPI 3.0 or 3.1
// document before they reach the backend (spec 010, V-01). It runs as a
// local ext_proc service in the gateway pod: internal/extproc does the
// protocol, the budgets, the documents and the lines, internal/oas the
// check.
package main

import (
	"context"
	"encoding/json/jsontext"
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
	Spec     text  `json:"spec"`
	Mode     mode  `json:"mode"`
	BasePath path  `json:"basePath"`
	Rules    rules `json:"rules"`
}

// rules holds the switches of the strict rules (spec 010, rules). A
// switch that the configuration leaves out keeps its default.
type rules struct {
	Alias           choice `json:"alias"`
	Charset         choice `json:"charset"`
	CharsetMissing  choice `json:"charsetMissing"`
	MethodOverride  choice `json:"methodOverride"`
	NameCase        choice `json:"nameCase"`
	PathCase        choice `json:"pathCase"`
	Repeated        choice `json:"repeated"`
	UndeclaredField choice `json:"undeclaredField"`
}

// choice is the value of a switch: allow or reject, "" where the
// configuration leaves it out.
type choice string

const (
	allow  choice = "allow"
	reject choice = "reject"
)

// text is an option that holds a string.
type text string

// mode is the value of mode: reject or report, "" where the configuration
// leaves it out.
type mode string

// path is the value of basePath, "" where the configuration leaves it out.
type path string

// The texts of a refused configuration: they are logged, so they quote
// nothing of it.
var (
	errConfig   = errors.New("the configuration must be an object with spec, mode, basePath and rules only")
	errSpec     = errors.New("the configuration names no document in spec")
	errMode     = errors.New("mode must be reject or report")
	errBasePath = errors.New("basePath must be a path that starts with exactly one /, without a query")
	errRules    = errors.New("rules must be an object with alias, charset, charsetMissing, methodOverride, nameCase, pathCase, repeated and undeclaredField only")
	errDocument = errors.New("the instance has no OpenAPI document")

	// errChoice and errText are what a value that is no switch, no string
	// or no mode gives; refused turns them into one of the texts.
	errChoice = errors.New("no allow or reject")
	errText   = errors.New("no string")
)

// errSwitch gives the text of a wrong value for each switch.
var errSwitch = map[string]error{}

func init() {
	for _, name := range []string{"alias", "charset", "charsetMissing", "methodOverride", "nameCase", "pathCase", "repeated", "undeclaredField"} {
		errSwitch[name] = errors.New("rules." + name + " must be allow or reject")
	}
}

// errMember gives the text of a wrong value of an option.
var errMember = map[jsontext.Pointer]error{"/spec": errSpec, "/mode": errMode, "/basePath": errBasePath, "/rules": errRules}

// UnmarshalJSON takes "allow" and "reject" only. encoding/json/v2 reads
// null as the empty string, which is neither.
func (c *choice) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil || s != string(allow) && s != string(reject) {
		return errChoice
	}
	*c = choice(s)
	return nil
}

// UnmarshalJSON takes a string only, and refuses null.
func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if string(b) == "null" || json.Unmarshal(b, &s) != nil {
		return errText
	}
	*t = text(s)
	return nil
}

// UnmarshalJSON takes "reject" and "report" only, as the enum of the
// definition does; "" is neither.
func (m *mode) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil || s != "reject" && s != "report" {
		return errText
	}
	*m = mode(s)
	return nil
}

// UnmarshalJSON takes a string that is not empty: the pattern of the
// definition refuses "", which would leave the base path of the document
// in place.
func (p *path) UnmarshalJSON(b []byte) error {
	var s string
	if string(b) == "null" || json.Unmarshal(b, &s) != nil || s == "" {
		return errText
	}
	*p = path(s)
	return nil
}

// UnmarshalJSON takes an object of known switches only, and refuses null,
// which encoding/json/v2 would read as an empty object. The options of the
// outer call do not reach a method, so it refuses unknown switches itself.
func (r *rules) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errRules
	}
	type plain rules // without this method
	err := json.Unmarshal(b, (*plain)(r), json.RejectUnknownMembers(true))
	var se *json.SemanticError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errChoice) && errors.As(err, &se) && errSwitch[se.JSONPointer.LastToken()] != nil:
		return errSwitch[se.JSONPointer.LastToken()]
	}
	return errRules
}

// refused gives the text of a configuration that does not read: the text
// of the option or switch that holds a wrong value, else errConfig.
func refused(err error) error {
	for _, e := range errSwitch {
		if errors.Is(err, e) {
			return e
		}
	}
	var se *json.SemanticError
	if errors.As(err, &se) && !errors.Is(err, json.ErrUnknownName) {
		if e := errMember[se.JSONPointer]; e != nil {
			return e
		}
	}
	return errConfig
}

// configure reads the configuration of an instance strictly: an unknown
// option or switch, a value of another type and null are refused, so a
// misspelt option does not silently switch something off (spec 010,
// rules, Strict). Without a mode, reject applies, and each switch left out
// takes its default: reject, and allow for undeclaredField.
func configure(d *policylog.Document) (extproc.Instance, error) {
	var c config
	if err := json.Unmarshal(d.Config, &c, json.RejectUnknownMembers(true)); err != nil {
		return nil, refused(err)
	}
	if c.Spec == "" {
		return nil, errSpec
	}
	if base := string(c.BasePath); base != "" {
		u, err := url.Parse(base)
		// //host/api would name a host, not a path.
		if err != nil || !strings.HasPrefix(base, "/") || strings.HasPrefix(base, "//") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, errBasePath
		}
	}
	r := c.Rules
	return &instance{
		spec:     string(c.Spec),
		basePath: string(c.BasePath),
		report:   c.Mode == "report",
		options: oas.Options{
			AllowAlias:            r.Alias == allow,
			AllowCharset:          r.Charset == allow,
			AllowCharsetMissing:   r.CharsetMissing == allow,
			AllowMethodOverride:   r.MethodOverride == allow,
			AllowNameCase:         r.NameCase == allow,
			AllowPathCase:         r.PathCase == allow,
			AllowRepeated:         r.Repeated == allow,
			RejectUndeclaredField: r.UndeclaredField == reject,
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

// Cost reads the body and reserves what its check will hold, by the
// Memory table of spec 010 (oas.Checker.Cost). A violation of an earlier
// step is left to Check, which finds it again. A fault with a rule of the
// scan answers here, because Check does not scan a JSON body again. The
// line names the operation in both cases.
func (i *instance) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	c, err := i.checker(r)
	if err != nil {
		return 0, nil // Check reports it
	}
	operation, reserve, v := c.Cost(request(r))
	r.SetOperation(operation)
	if v != nil {
		if !scanned(v) {
			return 0, nil
		}
		return 0, violation(v)
	}
	r.Step("counted the values of the body", map[string]int64{"values": reserve.Values})
	return reserve.Bytes, nil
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
