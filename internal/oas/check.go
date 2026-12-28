// Package oas checks requests against an OpenAPI 3.0 or 3.1 document (spec
// 010, Checking OpenAPI requests). It knows nothing about ext_proc:
// cmd/gwr-oas-validation wires it into internal/extproc, and gwr validate
// uses its loader.
package oas

// The codes of the OpenAPI validator (spec 010, Errors).
const (
	CodeNotFound   = "operation_not_found"    // 404
	CodeMethod     = "method_not_allowed"     // 405
	CodeMediaType  = "media_type_unsupported" // 415
	CodeInvalid    = "request_invalid"        // 400
	CodeTooComplex = "request_too_complex"    // 400
)

// The parts of a request that a violation can be in.
const (
	InPath   = "path"
	InQuery  = "query"
	InHeader = "header"
	InCookie = "cookie"
	InBody   = "body"
)

// Violation is what a check found: the code and status of the answer, and
// the place and rule for its detail. In is the part of the request, At a
// JSON pointer into the body or the name of a parameter. Neither holds a
// value of the request or a name that the document does not declare.
type Violation struct {
	Code   string
	Status int
	In, At string
	Rule   string
}
