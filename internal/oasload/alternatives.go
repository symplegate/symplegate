package oasload

import (
	"github.com/getkin/kin-openapi/openapi3"
)

// ChosenMember gives the member that a value of the discriminator chooses
// through the mapping, which the load fills with the component name of
// each member (parameterSchemas), or nil.
func ChosenMember(d *openapi3.Discriminator, members openapi3.SchemaRefs, value string) *openapi3.SchemaRef {
	m, ok := d.Mapping[value]
	if !ok {
		return nil
	}
	if i := branchIndex(members, (*openapi3.SchemaRef)(&m)); i >= 0 {
		return members[i]
	}
	if m.Value != nil {
		return (*openapi3.SchemaRef)(&m) // a schema outside the members
	}
	return nil
}
