package workload

import "go.yaml.in/yaml/v4"

// yamlOptions write every value on one line, however long, so that a line
// break never stands inside a value of an environment variable.
var yamlOptions = []yaml.Option{yaml.WithIndent(2), yaml.WithLineWidth(-1), yaml.WithUniqueKeys(true)}

// Containers writes the format containers (spec 011, Output formats): the
// pod settings, the sidecars, the Envoy container without its name, the
// volumes and the replicas.
func (w *Workload) Containers() ([]byte, error) {
	out := *w
	out.Envoy.Name = ""
	return yaml.Dump(&out, yamlOptions...)
}
