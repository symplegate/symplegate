package finding

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestSeverityComesFromTheCode checks that no code of gwr outside this
// package chooses a severity (spec 001, The registry of codes). A severity
// constant may stand only in a call of Define, where a code gets its
// severity, and in a comparison or a case, which only reads one. The
// severity of a Finding, in a literal or an assignment, is always
// <code>.Severity() or <code>.Lowered(). Package finding is imported by its
// name, so that no alias hides it.
func TestSeverityComesFromTheCode(t *testing.T) {
	fset := token.NewFileSet()
	files := 0
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && path == filepath.Join("..", "..", "internal", "finding"):
				return fs.SkipDir
			case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files++
			for _, at := range chosenSeverities(f) {
				t.Errorf("%s chooses a severity; take it from the code with Severity or Lowered", fset.Position(at))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("read %d files of gwr, expected more than 100", files)
	}
}

func TestChosenSeverities(t *testing.T) {
	const src = `package p

import (
	"github.com/andreaseri/gatewright/internal/finding"
	f "github.com/andreaseri/gatewright/internal/finding"
	. "github.com/andreaseri/gatewright/internal/finding"
)

var (
	a = finding.Define("A", finding.Error, "A code.")
	b = finding.Define("B", finding.Error, "B code.", finding.Lower{Severity: finding.Warning, When: "if x"})
)

func g(x finding.Finding, s finding.Severity) {
	_ = x.Severity == finding.Error
	switch x.Severity {
	case finding.Info:
	}
	_ = finding.Finding{Severity: a.Severity()}
	x.Severity = b.Lowered()
	_ = []finding.Finding{{Code: a, Severity: a.Severity()}}
	_ = finding.Finding{Severity: finding.Warning}
	x.Severity = finding.Error
	_ = []finding.Severity{finding.Info}
	_ = finding.Finding{Severity: 2}
	_ = finding.Finding{Severity: finding.Severity(2)}
	_ = []finding.Finding{{Code: a, Severity: s}}
	x.Severity = s
	x.Severity++
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, at := range chosenSeverities(file) {
		lines = append(lines, fset.Position(at).Line)
	}
	// A line can hold two faults, such as a constant in a literal.
	lines = slices.Compact(lines)
	if want := []int{5, 6, 22, 23, 24, 25, 26, 27, 28, 29}; !slices.Equal(lines, want) {
		t.Errorf("got lines %v, want %v", lines, want)
	}
}

// findingPath is the import path of this package.
const findingPath = "github.com/andreaseri/gatewright/internal/finding"

// chosenSeverities returns, in order, where a file imports this package
// under another name, names a severity constant or converts to Severity
// outside a call of Define, a comparison and a case, or gives a Finding a
// severity that is not <code>.Severity() or <code>.Lowered().
func chosenSeverities(f *ast.File) []token.Pos {
	var out []token.Pos
	for _, imp := range f.Imports {
		if path, err := strconv.Unquote(imp.Path.Value); err == nil && path == findingPath && imp.Name != nil && imp.Name.Name != "finding" {
			out = append(out, imp.Pos())
		}
	}
	allowed := map[ast.Expr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if isFinding(n.Fun, "Define") {
				for _, arg := range n.Args {
					ast.Inspect(arg, func(m ast.Node) bool {
						if e, ok := m.(ast.Expr); ok {
							allowed[e] = true
						}
						return true
					})
				}
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
				allowed[n.X], allowed[n.Y] = true, true
			}
		case *ast.CaseClause:
			for _, e := range n.List {
				allowed[e] = true
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if !allowed[n] && (isFinding(n, "Error") || isFinding(n, "Warning") || isFinding(n, "Info")) {
				out = append(out, n.Pos())
			}
		case *ast.CallExpr:
			if !allowed[n] && isFinding(n.Fun, "Severity") {
				out = append(out, n.Pos())
				return false
			}
		case *ast.CompositeLit:
			if isFinding(n.Type, "Finding") {
				out = append(out, findingSeverity(n)...)
			}
			if a, ok := n.Type.(*ast.ArrayType); ok && isFinding(a.Elt, "Finding") {
				for _, e := range n.Elts {
					if c, ok := e.(*ast.CompositeLit); ok && c.Type == nil {
						out = append(out, findingSeverity(c)...)
					}
				}
			}
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				if s, ok := l.(*ast.SelectorExpr); ok && s.Sel.Name == "Severity" && (len(n.Rhs) != len(n.Lhs) || !fromCode(n.Rhs[i])) {
					out = append(out, l.Pos())
				}
			}
		case *ast.IncDecStmt:
			if s, ok := n.X.(*ast.SelectorExpr); ok && s.Sel.Name == "Severity" {
				out = append(out, n.Pos())
			}
		}
		return true
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// findingSeverity returns where a literal of a Finding gives it a severity
// that does not come from a code.
func findingSeverity(c *ast.CompositeLit) []token.Pos {
	var out []token.Pos
	for _, e := range c.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Severity" && !fromCode(kv.Value) {
				out = append(out, kv.Pos())
			}
		}
	}
	return out
}

// fromCode reports whether e is a call of Severity or Lowered on a code.
func fromCode(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	s, ok := call.Fun.(*ast.SelectorExpr)
	return ok && (s.Sel.Name == "Severity" || s.Sel.Name == "Lowered") && !isFinding(s, "Severity")
}

// isFinding reports whether e is finding.<name>.
func isFinding(e ast.Expr, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != name {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	return ok && x.Name == "finding"
}
