// Package extproc is the service side of the ext_proc filter, for a service in
// the gateway pod or outside it (spec 010, Library for local services; spec
// 019, A service of its own on the library; spec 003, Request bodies and
// Custom policies). A policy decides about one complete
// request; the library collects the body, holds the answer to the headers
// until the verdict, returns the body unchanged, keeps the budgets and the
// time limit, and answers for the policy.
//
// A policy never sees the gRPC stream. It can therefore neither send
// StreamedImmediateResponse, nor end a stream early, nor change the length
// of a body. It must not write the bytes of Request.Body, which the library
// returns.
package extproc

import (
	"context"
	"strings"
	"unicode"

	"github.com/andreaseri/gatewright/sdk/policylog"
)

// Configure turns the document of an instance into an instance of the
// policy. The library calls it once per document. An error makes every
// request of the instance a failure; its text is logged, so it holds no value
// of the document.
type Configure func(*policylog.Document) (Instance, error)

// Instance checks the requests of one configuration. The library calls it
// from many goroutines at once.
type Instance interface {
	// Report is true if a violation is only logged and the request passes
	// (mode report, spec 010).
	Report() bool
	// Cost returns the bytes that the check will hold, which the library
	// reserves before Check, or a violation found while counting.
	Cost(*Request) (int64, *Violation)
	// Check decides about a request once Cost is reserved. ctx ends when the
	// time limit has passed. An error means that the policy could not check;
	// its text is logged, so it holds no value of the request.
	Check(context.Context, *Request) (Outcome, error)
}

// Request is a complete request as the client sent it.
type Request struct {
	Method string // :method
	Path   string // :path, with the query
	// Headers have lower-case names, in the order of the request, pseudo
	// headers such as :authority included.
	Headers []Header
	// Body is nil for a request without one. The library returns these
	// bytes to Envoy, so the policy must not write them.
	Body []byte
	// Document is the loaded document of an instance that names one
	// (WithDocument), nil for none.
	Document Document

	steps     *steps
	operation string
}

// SetOperation names the operation that the request was checked against,
// for its line, e.g. from Cost before a violation of the scan: the line of
// an Outcome that names no operation names this one.
func (r *Request) SetOperation(name string) { r.operation = name }

// Operation gives the name that SetOperation set.
func (r *Request) Operation() string { return r.operation }

// Step writes a step on the way to the verdict at the level debug, from Cost
// or Check: what the policy found, e.g. the media type, never a value of the
// request (spec 010, Logs and metrics). A step after the line of the request
// is dropped.
func (r *Request) Step(message string, data any) {
	if r.steps != nil {
		r.steps.add(message, data)
	}
}

// Header is one line of a header.
type Header struct{ Name, Value string }

// Values returns every value of a header, in the order of the request.
func (r *Request) Values(name string) []string {
	name = strings.ToLower(name)
	var out []string
	for _, h := range r.Headers {
		if h.Name == name {
			out = append(out, h.Value)
		}
	}
	return out
}

// Outcome is what a check found.
type Outcome struct {
	// Violations are in the order found. The first one decides the answer.
	Violations []Violation
	// Total counts every violation found, at least len(Violations).
	Total int
	// Document and Operation name what the request was checked against,
	// e.g. 1.4.2 and POST /invoices, never a value of the request.
	Document, Operation string
}

// Violation is a rule that a request breaks.
type Violation struct {
	// Code and Status are the answer to the client, as in policylog.Reject: a
	// code such as request_invalid and a status from 400 to 599. Without a
	// valid pair the request fails with 503.
	Code   string
	Status int
	// In is the part of the request: body, query, header, cookie, path,
	// message, or part for a MIME part of the body. At is the place inside
	// it: a JSON pointer, an element path, or the number of the part.
	// Neither holds a value of the request or a name that the document does
	// not declare.
	In, At string
	Rule   string // e.g. enum
}

// The codes that the library answers itself (spec 003, Error format).
const (
	tooLargeStatus = 413
	tooLargeCode   = "request_too_large"
	// TooComplexCode is the answer to a request whose check needs more than
	// the whole budget of the checks (spec 010, Memory).
	TooComplexCode   = "request_too_complex"
	tooComplexStatus = 400
)

// Detail returns the place and the rule for the field detail of the answer,
// e.g. "body /amount/currency: enum", or "" if a place or rule cannot go
// there: it would end a CDATA section of a SOAP fault, or break the XML or
// the line (spec 003, SOAP faults; spec 010, Errors).
func (v Violation) Detail() string {
	var parts []string
	if v.In != "" && v.In != "message" {
		parts = append(parts, v.In)
	}
	if v.At != "" {
		parts = append(parts, v.At)
	}
	out := strings.Join(parts, " ")
	if v.Rule != "" {
		if out != "" {
			out += ": "
		}
		out += v.Rule
	}
	if !validDetail(out) {
		return ""
	}
	return out
}

// maxDetail is the length of a detail in characters (spec 003, SOAP faults).
const maxDetail = 512

func validDetail(s string) bool {
	if len([]rune(s)) > maxDetail || strings.ContainsAny(s, "<>&\ufffe\uffff") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

// verdict turns what a check found into the verdict of the request.
func verdict(o Outcome, report bool, bodyBytes int64) policylog.Verdict {
	d := data{Mode: "reject", Document: o.Document, Operation: o.Operation, BodyBytes: bodyBytes}
	if report {
		d.Mode = "report"
	}
	if len(o.Violations) == 0 {
		return policylog.Pass("", d)
	}
	first := o.Violations[0]
	for _, v := range o.Violations[:min(len(o.Violations), maxViolations)] {
		if v.In != "" || v.At != "" || v.Rule != "" {
			d.Violations = append(d.Violations, violation{In: v.In, At: v.At, Rule: v.Rule})
		}
	}
	d.ViolationsTotal = max(o.Total, len(o.Violations))
	message := first.Detail()
	if message == "" {
		message = first.Code
	}
	if report {
		return policylog.Report(first.Code, message, d)
	}
	return policylog.Reject(first.Status, first.Code, message, d)
}

// maxViolations are those that a line names (spec 010, Logs and metrics).
const maxViolations = 10

// data is the field data of the line of a request.
type data struct {
	Mode            string      `json:"mode,omitempty"`
	Document        string      `json:"document,omitempty"`
	Operation       string      `json:"operation,omitempty"`
	BodyBytes       int64       `json:"bodyBytes"`
	Violations      []violation `json:"violations,omitempty"`
	ViolationsTotal int         `json:"violationsTotal,omitempty"`
}

type violation struct {
	In   string `json:"in,omitempty"`
	At   string `json:"at,omitempty"`
	Rule string `json:"rule,omitempty"`
}
