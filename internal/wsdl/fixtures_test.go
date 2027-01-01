package wsdl

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures of design 7.1 are written by hand from the published shapes
// of each family of generators. Each directory holds a table.txt: one
// section per document, which starts with "load <file>" and lists the
// operation tables, the warnings and the identity count, or the findings.
// SPG_UPDATE_GOLDEN=1 rewrites the tables; review every change by hand.

// TestFixtures loads every fixture and compares its table.
func TestFixtures(t *testing.T) {
	dirs, err := filepath.Glob("testdata/families/*")
	if err != nil || len(dirs) < 12 {
		t.Fatalf("fixtures: %v %v", dirs, err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join(dir, "table.txt"))
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			for _, line := range strings.Split(string(want), "\n") {
				if name, ok := strings.CutPrefix(line, "load "); ok {
					got.WriteString(line + "\n")
					got.WriteString(fixtureText(t, dir, name))
				}
			}
			if os.Getenv("SPG_UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(filepath.Join(dir, "table.txt"), []byte(got.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if got.String() != string(want) {
				t.Errorf("table.txt:\n%s\nwant:\n%s", got.String(), want)
			}
		})
	}
}

// fixtureText loads one document of a fixture and writes what table.txt
// expects of it.
func fixtureText(t *testing.T, dir, name string) string {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d, err := Load(root.FS(), name)
	var b strings.Builder
	if err != nil {
		le, ok := errors.AsType[*LoadError](err)
		if !ok {
			t.Fatalf("Load failed: %v", err) // a loader failure in a fixture
		}
		for _, f := range le.Findings {
			fmt.Fprintf(&b, "finding %s %s:%d %s\n", f.Code, f.File, f.Line, f.Message)
		}
		return b.String()
	}
	b.WriteString(tableText(d))
	for _, f := range d.Warnings() {
		fmt.Fprintf(&b, "warning %s %s:%d %s\n", f.Code, f.File, f.Line, f.Message)
	}
	fmt.Fprintf(&b, "identity %d\n", d.identityK)
	return b.String()
}

// TestSamples loads real documents from the directory SPG_WSDL_SAMPLES
// names (P168): every WSDL file of every directory below it. It only logs
// the findings: the samples have no expected table.
func TestSamples(t *testing.T) {
	dir := os.Getenv("SPG_WSDL_SAMPLES")
	if dir == "" {
		t.Skip("SPG_WSDL_SAMPLES is not set")
	}
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.EqualFold(filepath.Ext(path), ".wsdl") {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		d, err := Load(root.FS(), filepath.ToSlash(rel))
		if err != nil {
			if _, ok := errors.AsType[*LoadError](err); !ok {
				t.Errorf("%s: a loader failure: %v", rel, err)
				return nil
			}
			t.Logf("%s: %v", rel, err)
			return nil
		}
		t.Logf("%s: %d bytes\n%s", rel, d.Bytes(), tableText(d))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
