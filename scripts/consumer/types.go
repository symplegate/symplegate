package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// internalTypes returns every exported name of the module in dir that has a type
// from a package below internal/. An author can call such a name but cannot write
// its type, and Go refuses the import that would name it.
func internalTypes(dir string) ([]string, error) {
	c := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Name,Export,Module", "./...")
	c.Dir, c.Stderr = dir, os.Stderr
	data, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("go list in %s: %w", dir, err)
	}
	files := map[string]string{}
	var public []string
	w := walk{seen: map[*types.TypeName]bool{}}
	for d := json.NewDecoder(bytes.NewReader(data)); ; {
		var p struct {
			ImportPath, Name, Export string
			Module                   *struct {
				Path string
				Main bool
			}
		}
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		files[p.ImportPath] = p.Export
		if p.Module != nil && p.Module.Main {
			w.module = p.Module.Path
			if !w.internal(p.ImportPath) && p.Name != "main" {
				public = append(public, p.ImportPath)
			}
		}
	}
	if len(public) == 0 {
		return nil, fmt.Errorf("%s has no package for an author", dir)
	}
	imports := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) { return os.Open(files[path]) })
	for _, path := range public {
		p, err := imports.Import(path)
		if err != nil {
			return nil, err
		}
		for _, name := range p.Scope().Names() {
			if o := p.Scope().Lookup(name); o.Exported() {
				w.object(strings.TrimPrefix(path, w.module+"/")+"."+name, o)
			}
		}
	}
	slices.Sort(w.found)
	return slices.Compact(w.found), nil
}

// walk visits the types that an author meets.
type walk struct {
	module string
	seen   map[*types.TypeName]bool
	found  []string
}

func (w *walk) internal(path string) bool {
	return strings.HasPrefix(path, w.module+"/internal/") || strings.HasPrefix(path, w.module+"/") && (strings.Contains(path, "/internal/") || strings.HasSuffix(path, "/internal"))
}

func (w *walk) object(at string, o types.Object) {
	if t, ok := o.(*types.TypeName); ok && t.IsAlias() {
		// The type of an alias declaration is the alias itself.
		w.visit(at, types.Unalias(t.Type()))
		return
	}
	w.visit(at, o.Type())
}

// visit looks at a type and at all that an author reaches through it.
func (w *walk) visit(at string, t types.Type) {
	switch t := t.(type) {
	case *types.Alias:
		if w.reports(at, t.Obj()) {
			return
		}
		w.visit(at, types.Unalias(t))
	case *types.Named:
		for a := range t.TypeArgs().Types() {
			w.visit(at, a)
		}
		o := t.Obj()
		if w.reports(at, o) || w.seen[o] || o.Pkg() == nil || !strings.HasPrefix(o.Pkg().Path()+"/", w.module+"/") {
			return
		}
		w.seen[o] = true
		at = strings.TrimPrefix(o.Pkg().Path(), w.module+"/") + "." + o.Name()
		for p := range t.TypeParams().TypeParams() {
			w.visit(at, p.Constraint())
		}
		for m := range t.Methods() {
			if m.Exported() {
				w.visit(at+"."+m.Name(), m.Type())
			}
		}
		w.visit(at, t.Underlying())
	case *types.Pointer:
		w.visit(at, t.Elem())
	case *types.Slice:
		w.visit(at, t.Elem())
	case *types.Array:
		w.visit(at, t.Elem())
	case *types.Chan:
		w.visit(at, t.Elem())
	case *types.Map:
		w.visit(at, t.Key())
		w.visit(at, t.Elem())
	case *types.Signature:
		for v := range t.Params().Variables() {
			w.visit(at, v.Type())
		}
		for v := range t.Results().Variables() {
			w.visit(at, v.Type())
		}
		for p := range t.TypeParams().TypeParams() {
			w.visit(at, p.Constraint())
		}
	case *types.Struct:
		for f := range t.Fields() {
			if f.Exported() || f.Embedded() {
				w.visit(at+"."+f.Name(), f.Type())
			}
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			if m.Exported() {
				w.visit(at+"."+m.Name(), m.Type())
			}
		}
		for e := range t.EmbeddedTypes() {
			w.visit(at, e)
		}
	case *types.Union:
		for e := range t.Terms() {
			w.visit(at, e.Type())
		}
	}
}

// reports notes a type of an internal package.
func (w *walk) reports(at string, o *types.TypeName) bool {
	if o.Pkg() == nil || !w.internal(o.Pkg().Path()) {
		return false
	}
	w.found = append(w.found, fmt.Sprintf("%s has the internal type %s.%s", at, strings.TrimPrefix(o.Pkg().Path(), w.module+"/"), o.Name()))
	return true
}
