package validate

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/oas"
	"github.com/andreaseri/gatewright/internal/wsdl"
)

// goldenRepos are the repositories of the golden cases of gwr validate,
// explain and render whose definitions name x-from, so that an instance can
// load a document. The others load nothing.
func goldenRepos(t *testing.T) []string {
	t.Helper()
	var repos []string
	for _, pattern := range []string{"validate/*/repo", "explain/*/repo", "render/*/repo"} {
		dirs, err := filepath.Glob(filepath.Join("..", "..", "testdata", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			loads := false
			err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() || loads {
					return err
				}
				data, err := os.ReadFile(path)
				loads = bytes.Contains(data, []byte("x-from"))
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if loads {
				repos = append(repos, dir)
			}
		}
	}
	return repos
}

func isDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
}

// The validators load what gwr validate accepts (spec 010, acceptance
// criterion 15): gwr runs every golden case that can load a document, and
// each pack whose load has no error is written to a directory and loaded
// again through os.OpenRoot, as on the gateway, with the loader of its
// validator: oas.Load, which builds the router as well, or wsdl.Load. Both
// must accept it with the warnings that gwr reported. The rows of
// DOCUMENT_UNSUPPORTED are the golden case document-unsupported; the rows
// of the WSDL limits that no case can reach hold on the shared code
// (plan of spec 010, Testing).
func TestAcceptedDocumentsLoad(t *testing.T) {
	validators := map[string]func(fs.FS, string) ([]loadFinding, error){
		"api.openapi": func(dir fs.FS, name string) ([]loadFinding, error) {
			d, err := oas.Load(dir, name)
			if err != nil {
				return nil, err
			}
			var out []loadFinding
			for _, x := range d.Warnings() {
				out = append(out, loadFinding(x))
			}
			return out, nil
		},
		"api.wsdl": func(dir fs.FS, name string) ([]loadFinding, error) {
			d, err := wsdl.Load(dir, name)
			if err != nil {
				return nil, err
			}
			var out []loadFinding
			for _, x := range d.Warnings() {
				out = append(out, loadFinding(x))
			}
			return out, nil
		},
	}
	accepted := map[string]int{}
	// cur is the subtest that runs gwr, which the loaders below report to.
	cur := t
	for from, validator := range validators {
		gwr := loaders[from]
		swapLoader(t, from, func(dir fs.FS, name string) ([]loadFinding, error) {
			found, err := gwr(dir, name)
			if err != nil || slices.ContainsFunc(found, func(x loadFinding) bool { return loadCodes[x.Code].Severity() == finding.Error }) {
				return found, err
			}
			accepted[from]++
			out := cur.TempDir()
			for file, data := range dir.(packFS) {
				path := filepath.Join(out, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					cur.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o644); err != nil {
					cur.Fatal(err)
				}
			}
			root, err := os.OpenRoot(out)
			if err != nil {
				cur.Fatal(err)
			}
			defer root.Close()
			got, err := validator(root.FS(), name)
			if le, ok := errors.AsType[*oas.LoadError](err); ok {
				cur.Errorf("%s: gwr accepts %s, its validator refuses it: %+v", from, name, le.Findings)
			} else if le, ok := errors.AsType[*wsdl.LoadError](err); ok {
				cur.Errorf("%s: gwr accepts %s, its validator refuses it: %+v", from, name, le.Findings)
			} else if err != nil {
				cur.Errorf("%s: gwr accepts %s, its validator fails: %v", from, name, err)
			} else if !slices.Equal(got, found) {
				cur.Errorf("%s: %s gives the warnings %+v, gwr %+v", from, name, got, found)
			}
			return found, nil
		})
	}
	repos := goldenRepos(t)
	for _, repo := range repos {
		t.Run(filepath.Base(filepath.Dir(repo)), func(t *testing.T) {
			cur = t
			// The inputs of golden_test.go in cmd/gwr: platform/, or an
			// empty directory, and groups/ if there is one.
			platform := t.TempDir()
			t.Chdir(repo)
			if isDir("platform") {
				platform = "platform"
			}
			in, err := load.ParsePlatform(platform)
			if err != nil {
				t.Fatal(err)
			}
			o := Options{Inputs: []load.Input{in}}
			if isDir("groups") {
				in, err := load.ParseSource("groups")
				if err != nil {
					t.Fatal(err)
				}
				o.Inputs = append(o.Inputs, in)
			}
			if _, err := Run(o); err != nil {
				t.Fatal(err)
			}
		})
	}
	// The cases hold dozens of OpenAPI documents that load, and a few WSDL
	// documents; a run that reaches none must not pass.
	t.Logf("%d repositories, %d OpenAPI and %d WSDL documents accepted", len(repos), accepted["api.openapi"], accepted["api.wsdl"])
	if len(repos) < 50 || accepted["api.openapi"] < 10 || accepted["api.wsdl"] < 3 {
		t.Errorf("%d repositories, %d OpenAPI and %d WSDL documents accepted; the cases are missed", len(repos), accepted["api.openapi"], accepted["api.wsdl"])
	}
}
