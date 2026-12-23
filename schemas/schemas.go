// Package schemas holds the JSON Schemas of the resource kinds of spec 001,
// one file per kind, named by the kind in lower case. They are the source of
// truth: gwr validate checks resources against them, and gwr schema export
// writes them out for editors. The files refer to each other with relative
// $ref and have no $id.
package schemas

import "embed"

// FS holds the files below Dir.
//
//go:embed v1alpha1/*.json
var FS embed.FS

// Dir is the directory of the schema files in FS.
const Dir = "v1alpha1"
