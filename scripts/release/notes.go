package main

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/catalogimport"
)

// artifact is a module or an image that a definition of the catalog names.
type artifact struct {
	name, version, image, digest string
	// service says that it is the image of a local service, not a module.
	service bool
}

// artifacts returns what the definitions of a catalog name, sorted by name and
// version.
func artifacts(files fs.FS) ([]artifact, error) {
	all, err := catalogimport.Read(files)
	if err != nil {
		return nil, err
	}
	var out []artifact
	for _, d := range all {
		type pinned struct{ Image, Digest string }
		var file struct {
			Spec struct {
				Implementation struct {
					pinned `yaml:",inline"`
					Local  pinned
				}
			}
		}
		if err := yaml.Unmarshal(d.Data, &file); err != nil {
			return nil, fmt.Errorf("%s: %w", path.Join(d.Name, d.Version), err)
		}
		i := file.Spec.Implementation
		if i.Image != "" {
			out = append(out, artifact{d.Name, d.Version, i.Image, i.Digest, false})
		}
		if i.Local.Image != "" {
			out = append(out, artifact{d.Name, d.Version, i.Local.Image, i.Local.Digest, true})
		}
	}
	return out, nil
}

// notes writes the notes of a release of gwr (spec 015, The release of gwr).
func notes(w io.Writer, agent, digest string, named []artifact, oldest string, newer []bundle.Feature) error {
	var b strings.Builder
	fmt.Fprintf(&b, "## Agent\n\n`%s@%s`\n\n", agent, digest)
	fmt.Fprintf(&b, "The bundles of this `gwr` need an agent of version %s or newer.", oldest)
	if len(newer) > 0 {
		b.WriteString(" A bundle that uses one of these needs a newer one:\n\n")
	}
	for _, f := range newer {
		fmt.Fprintf(&b, "- %s: %s\n", f.Name, f.Since)
	}
	if len(newer) == 0 {
		b.WriteString("\n")
	}
	b.WriteString("\n## Catalog\n\n")
	if len(named) == 0 {
		b.WriteString("No definition of the catalog names a module or an image.\n")
	} else {
		b.WriteString("The definitions of the catalog name these modules and images:\n\n| Definition | Version | Image | Digest |\n| --- | --- | --- | --- |\n")
		for _, a := range named {
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` |\n", a.name, a.version, a.image, a.digest)
		}
	}
	b.WriteString("\n## Checksums\n\n`sha256sum --ignore-missing -c checksums.txt` checks a downloaded archive.\n")
	_, err := io.WriteString(w, b.String())
	return err
}
