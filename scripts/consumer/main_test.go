package main

import (
	"archive/zip"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/module"
)

// TestCheckModule checks sdk/go.mod of this tree, and then the same file with each
// mistake.
func TestCheckModule(t *testing.T) {
	ours, err := os.ReadFile("../../sdk/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	theirs := map[string][]byte{}
	for _, name := range []string{"go.mod", "wasm/go.mod"} {
		if theirs[name], err = os.ReadFile("../../" + name); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"this tree", "", "", ""},
		{"another module", "module " + sdk, "module example.com/sdk", "sdk/go.mod: the module is not " + sdk},
		{"a newer Go", "go 1.26.0", "go 1.27.0", "sdk/go.mod: the go line is not 1.26.0, which every author needs"},
		{"no go line", "go 1.26.0\n", "", "sdk/go.mod: the go line is not 1.26.0, which every author needs"},
		{"a tool chain", "go 1.26.0", "go 1.26.0\n\ntoolchain go1.27.5", "sdk/go.mod: it names the tool chain go1.27.5"},
		{"a replace", "go 1.26.0", "go 1.26.0\n\nreplace golang.org/x/net => ../net", "sdk/go.mod: it replaces golang.org/x/net"},
		{"the root module", "go 1.26.0", "go 1.26.0\n\nrequire " + root + " v0.0.0", "sdk/go.mod: it requires " + root},
		{"the module of the Wasm policies", "go 1.26.0", "go 1.26.0\n\nrequire " + root + "/wasm v0.0.0", "sdk/go.mod: it requires " + root + "/wasm"},
		{"another version", "google.golang.org/grpc v", "google.golang.org/grpc v1.0.0 // v", "sdk/go.mod: google.golang.org/grpc has the version v1.0.0, and "},
		{"another version than wasm/go.mod", "github.com/tetratelabs/wazero v", "github.com/tetratelabs/wazero v1.0.0 // v", "sdk/go.mod: github.com/tetratelabs/wazero has the version v1.0.0, and "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changed := strings.Replace(string(ours), tt.old, tt.new, 1)
			if tt.old != "" && changed == string(ours) {
				t.Fatalf("sdk/go.mod does not hold %q", tt.old)
			}
			got, err := checkModule([]byte(changed), theirs)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" && len(got) > 0 || tt.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tt.want)) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestInternalTypes looks through a small module, whose internal types an author
// can reach in every way that the walk knows.
func TestInternalTypes(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.26.0\n",
		"internal/in/in.go":      "package in\n\ntype T struct{ A int }\n\ntype E struct{}\n\nconst C = 1\n\nfunc F() int { return 1 }\n",
		"b/internal/deep/x.go":   "package deep\n\ntype D int\n",
		"b/b.go":                 "package b\n\nimport \"example.com/m/b/internal/deep\"\n\nvar Deep deep.D\n",
		"cmd/main.go":            "package main\n\nimport \"example.com/m/internal/in\"\n\nvar X in.T\n\nfunc main() { _ = X }\n",
		"internal/in/in_test.go": "package in\n",
		"a/a.go": `package a

import (
	"io"

	"example.com/m/internal/in"
)

// Clean names, which use the internal package inside.
const Size = in.C

type Good struct {
	hidden in.T
	W      io.Writer
}

func (g *Good) unexported() in.T { return g.hidden }

func Use() int { g := &Good{}; return in.F() + g.unexported().A }

// Names with an internal type.
type Field struct{ X map[string][]*in.T }

type Embedded struct{ *in.E }

type Method struct{}

func (Method) Get() (int, in.T) { return 0, in.T{} }

type inner struct{ Y in.T }

func Through() inner { return inner{} }

type Alias = in.T

type Func func(chan in.T, ...[2]in.T)

type Interface interface{ Do(in.T) }

type Generic[P in.T | int] struct{ P P }

type List[P any] []P

var Listed List[in.E]
`,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := internalTypes(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a.Alias has the internal type internal/in.T",
		"a.Embedded.E has the internal type internal/in.E",
		"a.Field.X has the internal type internal/in.T",
		"a.Func has the internal type internal/in.T",
		"a.Generic has the internal type internal/in.T",
		"a.Interface.Do has the internal type internal/in.T",
		"a.Listed has the internal type internal/in.E",
		"a.Method.Get has the internal type internal/in.T",
		"a.inner.Y has the internal type internal/in.T",
		"b.Deep has the internal type b/internal/deep.D",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestPack checks the form of the proxy, and that the archive holds the SDK alone.
func TestPack(t *testing.T) {
	t.Chdir("../..")
	proxy := t.TempDir()
	if err := pack(proxy, module.Version{Path: sdk, Version: "v0.1.0-test"}, []byte("module x\n")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(proxy, "github.com/andreaseri/gatewright/sdk/@v")
	if b, err := os.ReadFile(filepath.Join(dir, "v0.1.0-test.mod")); err != nil || string(b) != "module x\n" {
		t.Errorf("%q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "v0.1.0-test.info")); err != nil || !strings.HasPrefix(string(b), `{"Version":"v0.1.0-test","Time":"`) {
		t.Errorf("%q, %v", b, err)
	}
	z, err := zip.OpenReader(filepath.Join(dir, "v0.1.0-test.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, name := range []string{"go.mod", "NOTICE", "policylog/verdict.go", "extproc/server.go"} {
		if _, err := fs.Stat(z, sdk+"@v0.1.0-test/"+name); err != nil {
			t.Error(err)
		}
	}
}
