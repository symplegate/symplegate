// Package catalog holds the definitions of the standard policies, one file
// per version. spg embeds them for spg catalog import, which copies them into
// a configuration repository; no other command reads them (spec 014).
package catalog

import (
	"embed"
	"io/fs"
)

// ImagePrefix begins every image that a definition names, before a "/". It is
// the home of the images of a release, which spg catalog import --mirror
// replaces (spec 014, The catalog and Mirror).
const ImagePrefix = "ghcr.io/symplegate"

//go:embed policy-definitions
var files embed.FS

// Definitions holds the definitions as <name>/<version>.yaml.
var Definitions = definitions()

func definitions() fs.FS {
	sub, err := fs.Sub(files, "policy-definitions")
	if err != nil {
		panic(err) // the name is a valid path
	}
	return sub
}
