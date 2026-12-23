package index

import (
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
)

type compiledConfig struct {
	schema   *schema.ConfigSchema
	problems []schema.Violation
	err      error
}

// ConfigSchema returns the compiled configSchema of a definition, compiled
// once for all variants. It is nil if the configSchema is unknown, because
// a SCHEMA finding leaves it out, or invalid; problems are then its
// DEF_SCHEMA_INVALID findings. An error means the extension vocabulary is
// broken.
func (ix *Index) ConfigSchema(d *model.PolicyDefinition) (*schema.ConfigSchema, []schema.Violation, error) {
	if c, ok := ix.configSchemas[d]; ok {
		return c.schema, c.problems, c.err
	}
	c := &compiledConfig{}
	if d.Interface.Set() && d.Interface.V.ConfigSchema.Set() {
		cs := d.Interface.V.ConfigSchema
		c.schema, c.problems, c.err = schema.CompileConfig(cs.Node, cs.Key, cs.Path, d.Units, schema.CodeDefSchemaInvalid)
	}
	ix.configSchemas[d] = c
	return c.schema, c.problems, c.err
}
