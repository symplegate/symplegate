// Package catalogimport copies the definitions of the standard policies from
// the catalog that spg carries into a configuration repository, for spg
// catalog import (spec 014).
package catalogimport

import (
	"cmp"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

// Definition is one version of a policy in the catalog.
type Definition struct {
	Name, Version string
	// Data is the content of its file.
	Data []byte
	root *source.Node
}

// Catalog holds the definitions sorted by name and version.
type Catalog []Definition

// Read reads a catalog whose files are named <name>/<version>.yaml. A test of
// the tool repository checks that the names are those in the files (spec 014,
// The catalog).
func Read(files fs.FS) (Catalog, error) {
	var out Catalog
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		docs, problems := source.Parse(name, data)
		if len(docs) != 1 || len(problems) > 0 {
			return fmt.Errorf("%s is no definition", name)
		}
		out = append(out, Definition{
			Name: path.Dir(name), Version: strings.TrimSuffix(path.Base(name), ".yaml"),
			Data: data, root: docs[0].Root,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("cannot read the catalog: %w", err)
	}
	slices.SortFunc(out, func(a, b Definition) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), model.CompareVersions(a.Version, b.Version))
	})
	return out, nil
}

// Names returns the names of the policies, sorted, each once.
func (c Catalog) Names() []string {
	var out []string
	for _, d := range c {
		out = append(out, d.Name)
	}
	return slices.Compact(out)
}

// find returns the definition with a name and version, nil if there is none.
func (c Catalog) find(name, version string) *Definition {
	for i := range c {
		if c[i].Name == name && c[i].Version == version {
			return &c[i]
		}
	}
	return nil
}
