package oasload

import (
	"github.com/getkin/kin-openapi/openapi3"
)

// Member is a schema that checks the value of another, with the times that
// the library checks it for each check of the other.
type Member struct {
	Schema *openapi3.Schema
	Times  int64
}
