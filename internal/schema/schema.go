// Package schema compiles the JSON Schemas of the resource kinds and the
// configSchema of policy definitions. It is the only package that imports the
// JSON Schema library.
//
// The kind schemas check structure only (spec 001, Common envelope): every
// constraint that has a finding code of its own is checked by that rule, so
// that each problem is reported once. Check reports what they find as
// SCHEMA, with messages that spg writes itself, because the library's texts
// contain values.
package schema

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/schemas"
)

// base is the URL under which the embedded files are added to the compiler,
// so that their relative $ref resolve between them. Nothing is loaded from
// it.
const base = "https://spg.invalid/v1alpha1/"

var errRefused = errors.New("spg loads no schema from outside")

// refusingLoader is the loader of every spg compiler: the default loader
// reads local files, and a schema must never make spg read anything.
type refusingLoader struct{}

func (refusingLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("%s: %w", url, errRefused)
}

// newCompiler returns a compiler for draft 2020-12 that loads nothing.
func newCompiler() *jsonschema.Compiler {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(refusingLoader{})
	return c
}

// kindSchemas are the compiled kind schemas and the parsed files, which
// Check reads to find the field an if tests.
type kindSchemas struct {
	byKind map[model.Kind]*jsonschema.Schema
	raw    map[string]any
}

// compiled compiles the embedded kind schemas once. An error means the
// embedded files are broken, which the tests of this package rule out.
var compiled = sync.OnceValues(func() (*kindSchemas, error) {
	files, err := Files()
	if err != nil {
		return nil, err
	}
	c := newCompiler()
	c.AssertFormat()
	ks := &kindSchemas{byKind: map[model.Kind]*jsonschema.Schema{}, raw: map[string]any{}}
	for name, data := range files {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		ks.raw[name] = doc
		if err := c.AddResource(base+name, doc); err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
	}
	for _, k := range model.Kinds() {
		info, _ := model.Lookup(string(k))
		s, err := c.Compile(base + info.Schema)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", info.Schema, err)
		}
		ks.byKind[k] = s
	}
	return ks, nil
})

// Files returns the embedded schemas of the kinds by file name, e.g.
// group.json, and AdapterFiles those of the adapters, e.g. spg.route.json.
func Files() (map[string][]byte, error)        { return files(schemas.Dir) }
func AdapterFiles() (map[string][]byte, error) { return files(schemas.AdapterDir) }

func files(dir string) (map[string][]byte, error) {
	entries, err := fs.ReadDir(schemas.FS, dir)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, e := range entries {
		if out[e.Name()], err = fs.ReadFile(schemas.FS, path.Join(dir, e.Name())); err != nil {
			return nil, err
		}
	}
	return out, nil
}
