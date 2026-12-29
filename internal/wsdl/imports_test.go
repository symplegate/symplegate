package wsdl

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestImports keeps the package narrow (spec 010, plan): only xsd.go knows
// the XSD library, only the readers of XML use its token reader, no file
// opens files, sockets or programs itself, and nothing calls xsd.File or
// xsd.Open, which read files the loader did not check. The rule is on direct
// imports: mime imports os and net/textproto imports net.
func TestImports(t *testing.T) {
	const (
		library   = "github.com/jacoelho/xsd"
		xmlstream = "github.com/jacoelho/xsd/pkg/xmlstream"
	)
	streamReaders := []string{"definitions.go", "schemadocs.go", "message.go", "xsd.go"}
	forbidden := []string{"os", "os/exec", "net", "net/http", "syscall", "unsafe"}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		libraryName := ""
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case slices.Contains(forbidden, p):
				t.Errorf("%s imports %s", name, p)
			case p == xmlstream:
				if !slices.Contains(streamReaders, name) {
					t.Errorf("%s imports %s", name, p)
				}
			case p == library || strings.HasPrefix(p, library+"/"):
				if name != "xsd.go" {
					t.Errorf("%s imports %s", name, p)
				}
				if p == library {
					libraryName = "xsd"
					if imp.Name != nil {
						libraryName = imp.Name.Name
					}
				}
			}
		}
		if libraryName == "" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == libraryName && (sel.Sel.Name == "File" || sel.Sel.Name == "Open") {
				t.Errorf("%s calls %s.%s", name, libraryName, sel.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no file checked")
	}
}
