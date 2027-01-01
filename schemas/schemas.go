// Package schemas holds the JSON Schemas of the resource kinds of spec 001,
// one file per kind, named by the kind in lower case. They are the source of
// truth: spg validate checks resources against them, and spg schema export
// writes them out for editors. The files refer to each other with relative
// $ref and have no $id.
//
// The adapters directory holds the schemas of the configuration that the
// adapters of the renderer accept, one file per implementation.filter (spec
// 003, Adapters).
package schemas

import "embed"

// FS holds the files below Dir and AdapterDir.
//
//go:embed v1alpha1/*.json adapters/*.json
var FS embed.FS

// Dir is the directory of the schemas of the kinds in FS, AdapterDir that of
// the adapters.
const (
	Dir        = "v1alpha1"
	AdapterDir = "adapters"
)
