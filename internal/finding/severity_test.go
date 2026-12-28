package finding

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestSeverityComesFromTheCode checks that no code of gwr outside this
// package chooses a severity (spec 001, The registry of codes). A severity
// constant may stand only in a call of Define, where a code gets its
// severity, and in a comparison or a case, which only reads one. Every
// other place takes the severity from the code, with Severity or Lowered.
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

var (
	a = finding.Define("A", finding.Error, "A code.")
	b = finding.Define("B", finding.Error, "B code.", finding.Lower{Severity: finding.Warning, When: "if x"})
)

func f(x finding.Finding) {
	_ = x.Severity == finding.Error
	switch x.Severity {
	case finding.Info:
	}
	_ = finding.Finding{Severity: finding.Warning}
	x.Severity = finding.Error
	_ = []finding.Severity{finding.Info}
	_ = finding.Finding{Severity: a.Severity()}
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, at := range chosenSeverities(f) {
		lines = append(lines, fset.Position(at).Line)
	}
	if want := []int{13, 14, 15}; len(lines) != len(want) || lines[0] != want[0] || lines[1] != want[1] || lines[2] != want[2] {
		t.Errorf("got lines %v, want %v", lines, want)
	}
}

// chosenSeverities returns where a file names a severity constant of this
// package outside a call of Define, a comparison and a case.
func chosenSeverities(f *ast.File) []token.Pos {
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
	var out []token.Pos
	ast.Inspect(f, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && !allowed[e] && (isFinding(e, "Error") || isFinding(e, "Warning") || isFinding(e, "Info")) {
			out = append(out, e.Pos())
		}
		return true
	})
	return out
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
