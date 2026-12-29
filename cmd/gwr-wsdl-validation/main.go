// Command gwr-wsdl-validation checks SOAP requests against a WSDL document
// and its XSD schemas before they reach the backend (spec 010, Checking SOAP
// requests). It runs as a local ext_proc service in the gateway pod and
// wires internal/wsdl into internal/extproc.
package main

import (
	"context"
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

// config is the configuration of an instance (spec 010, Policies).
type config struct {
	Spec         string `json:"spec"`
	Mode         string `json:"mode"`         // reject or report; reject if empty
	WSDLRequests string `json:"wsdlRequests"` // allow or reject; allow if empty
}

// configure reads the configuration strictly: an unknown or repeated
// option, another type and trailing data are refused. The library logs the
// error, so its text is fixed and names no value. The library checks the
// form of the path.
func configure(doc *policylog.Document) (extproc.Instance, error) {
	var c config
	if json.Unmarshal(doc.Config, &c, json.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("the configuration is no object of the options spec, mode and wsdlRequests as strings")
	}
	if c.Spec == "" {
		return nil, errors.New("spec is missing")
	}
	i := &instance{spec: c.Spec}
	switch c.Mode {
	case "", "reject":
	case "report":
		i.report = true
	default:
		return nil, errors.New("mode is neither reject nor report")
	}
	switch c.WSDLRequests {
	case "", "allow":
		i.opts.AllowWSDLRequests = true
	case "reject":
	default:
		return nil, errors.New("wsdlRequests is neither allow nor reject")
	}
	return i, nil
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
