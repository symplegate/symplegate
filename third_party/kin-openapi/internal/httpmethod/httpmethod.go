// Package httpmethod holds the nine method names that openapi3 took from
// net/http. A change of this copy: openapi3 imports this package instead, so
// that a program that links openapi3 links no function that opens a socket
// (third_party/README.md).
package httpmethod

// The method names, as in net/http.
const (
	MethodGet     = "GET"
	MethodHead    = "HEAD"
	MethodPost    = "POST"
	MethodPut     = "PUT"
	MethodPatch   = "PATCH"
	MethodDelete  = "DELETE"
	MethodConnect = "CONNECT"
	MethodOptions = "OPTIONS"
	MethodTrace   = "TRACE"
)
