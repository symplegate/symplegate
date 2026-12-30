// Command gwr-wsdl-validation checks SOAP requests against a WSDL document
// and its XSD schemas before they reach the backend (spec 010, Checking SOAP
// requests). It runs as a local ext_proc service in the gateway pod and
// wires internal/wsdl into internal/extproc.
package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"

	"github.com/andreaseri/gatewright/internal/extproc"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/wsdl"
)

// version is the version of the image, set with -ldflags "-X main.version=…".
var version = "dev"

func main() { os.Exit(extproc.Main(version, configure, loader{})) }

// config is the configuration of an instance (catalog definition
// gwr-wsdl-validation 1.0.0).
type config struct {
	Spec  text  `json:"spec"`
	Mode  mode  `json:"mode"`
	Rules rules `json:"rules"`
}

// rules holds the switches of the strict rules (spec 010, rules). A
// switch that the configuration leaves out keeps its default.
type rules struct {
	CharsetMissing  choice `json:"charsetMissing"`
	EncryptedHeader choice `json:"encryptedHeader"`
	SchemaLocation  choice `json:"schemaLocation"`
	TargetAction    choice `json:"targetAction"`
	WSDLRequests    choice `json:"wsdlRequests"`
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

// The texts of a refused configuration: they are logged, so they quote
// nothing of it.
var (
	errConfig = errors.New("the configuration must be an object with spec, mode and rules only")
	errSpec   = errors.New("the configuration names no document in spec")
	errMode   = errors.New("mode must be reject or report")
	errRules  = errors.New("rules must be an object with charsetMissing, encryptedHeader, schemaLocation, targetAction and wsdlRequests only")

	// errChoice and errText are what a value that is no switch, no string
	// or no mode gives; refused turns them into one of the texts.
	errChoice = errors.New("no allow or reject")
	errText   = errors.New("no string")
)

// errSwitch gives the text of a wrong value for each switch.
var errSwitch = map[string]error{}

func init() {
	for _, name := range []string{"charsetMissing", "encryptedHeader", "schemaLocation", "targetAction", "wsdlRequests"} {
		errSwitch[name] = errors.New("rules." + name + " must be allow or reject")
	}
}

// errMember gives the text of a wrong value of an option.
var errMember = map[jsontext.Pointer]error{"/spec": errSpec, "/mode": errMode, "/rules": errRules}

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
// option or switch, a value of another type, null and trailing data are
// refused, so a misspelt option does not silently switch something off
// (spec 010, rules, Strict). The library logs the error, so its text is
// fixed and names no value. Without a mode, reject applies, and each switch
// left out takes its default: reject, and allow for wsdlRequests. The
// library checks the form of the path.
func configure(doc *policylog.Document) (extproc.Instance, error) {
	var c config
	if err := json.Unmarshal(doc.Config, &c, json.RejectUnknownMembers(true)); err != nil {
		return nil, refused(err)
	}
	if c.Spec == "" {
		return nil, errSpec
	}
	r := c.Rules
	return &instance{
		spec:   string(c.Spec),
		report: c.Mode == "report",
		opts: wsdl.Options{
			AllowCharsetMissing:  r.CharsetMissing == allow,
			AllowEncryptedHeader: r.EncryptedHeader == allow,
			AllowSchemaLocation:  r.SchemaLocation == allow,
			AllowTargetAction:    r.TargetAction == allow,
			RejectWSDLRequests:   r.WSDLRequests == reject,
		},
	}, nil
}

// instance checks the requests of one configuration. It keeps nothing of
// the document: a Checker derives nothing from it, so a configuration that
// differs only in other values loads nothing again.
type instance struct {
	spec   string
	report bool
	opts   wsdl.Options
}

func (i *instance) DocumentPath() string { return i.spec }
func (i *instance) Report() bool         { return i.report }

// Cost returns what the check of the request reserves. Without a document it
// returns 0, and Check fails.
func (i *instance) Cost(r *extproc.Request) (int64, *extproc.Violation) {
	d, ok := r.Document.(*wsdl.Document)
	if !ok {
		return 0, nil
	}
	n, v := d.Checker(i.opts).Cost(request(r))
	if v != nil {
		return 0, violation(v)
	}
	return n, nil
}

// Check checks the request against the document. Pass 2 stops at the first
// violation, so Total is 1.
func (i *instance) Check(ctx context.Context, r *extproc.Request) (extproc.Outcome, error) {
	d, ok := r.Document.(*wsdl.Document)
	if !ok {
		return extproc.Outcome{}, errors.New("no document")
	}
	op, v, err := d.Checker(i.opts).Check(ctx, request(r))
	if err != nil {
		return extproc.Outcome{}, err
	}
	o := extproc.Outcome{Operation: op}
	if v != nil {
		o.Violations, o.Total = []extproc.Violation{*violation(v)}, 1
	}
	return o, nil
}

// request is the request as internal/wsdl takes it. The body is shared: the
// check never writes it.
func request(r *extproc.Request) *wsdl.Request {
	headers := make([]wsdl.Header, len(r.Headers))
	for i, h := range r.Headers {
		headers[i] = wsdl.Header{Name: h.Name, Value: h.Value}
	}
	return &wsdl.Request{Method: r.Method, Path: r.Path, Headers: headers, Body: r.Body, Step: r.Step}
}

func violation(v *wsdl.Violation) *extproc.Violation {
	return &extproc.Violation{Code: v.Code, Status: v.Status, In: v.In, At: v.At, Rule: v.Rule}
}

// loader reads WSDL documents. The library loads different documents at
// the same time, as it does for every policy (decided, Andreas, 2026-12-28).
type loader struct{}

func (loader) Is(dir fs.FS, name string) bool { return wsdl.Is(dir, name) }

func (loader) Load(dir fs.FS, name string) (extproc.Document, error) {
	d, err := wsdl.Load(dir, name)
	if err != nil {
		return nil, err // never a nil *wsdl.Document as a Document
	}
	return d, nil
}
