package oasload

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// TestKinOpenAPICopy pins the two changes of the copy of kin-openapi
// (third_party/README.md): the default readers refuse every URI, also for a
// Loader without a reader of its own, and no file of openapi3 or of the
// internal packages of the copy, which openapi3 imports, imports net/http or
// crypto/tls. If this test fails, a change is missing, or a new release
// needs another one.
func TestKinOpenAPICopy(t *testing.T) {
	const self = "kinopenapi_test.go"
	abs, err := filepath.Abs(self)
	if err != nil {
		t.Fatal(err)
	}
	readers := []struct {
		name string
		read openapi3.ReadFromURIFunc
	}{
		{"DefaultReadFromURI", openapi3.DefaultReadFromURI},
		{"ReadFromURIPerLoader", openapi3.ReadFromURIPerLoader},
	}
	for _, u := range []*url.URL{
		{Scheme: "http", Host: "127.0.0.1:1", Path: "/openapi.yaml"},
		{Scheme: "file", Path: filepath.ToSlash(abs)},
		{Path: filepath.ToSlash(abs)},
		{Path: self},
	} {
		for _, r := range readers {
			if _, err := r.read(openapi3.NewLoader(), u); !errors.Is(err, openapi3.ErrURINotSupported) {
				t.Errorf("%s(%s) = %v, want ErrURINotSupported", r.name, u, err)
			}
		}
	}
	if _, err := openapi3.NewLoader().LoadFromFile(self); !errors.Is(err, openapi3.ErrURINotSupported) {
		t.Errorf("LoadFromFile(%s) = %v, want ErrURINotSupported", self, err)
	}

	copied := filepath.Join("..", "..", "third_party", "kin-openapi")
	var files []string
	for _, dir := range []string{"openapi3", "internal"} {
		err := filepath.WalkDir(filepath.Join(copied, dir), func(f string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
				files = append(files, f)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.ContainsFunc(files, func(f string) bool { return filepath.Base(f) == "path_item.go" }) {
		t.Fatalf("openapi3 of the copy has no path_item.go: %q", files)
	}
	for _, f := range files {
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "net/http" || p == "crypto/tls" {
				t.Errorf("%s imports %s", f, p)
			}
		}
	}
}
