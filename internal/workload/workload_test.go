package workload

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/source"
)

// root is testdata/workload, found before a test changes the working
// directory.
var root = func() string {
	p, err := filepath.Abs("../../testdata/workload")
	if err != nil {
		panic(err)
	}
	return p
}()

// built builds the workload of a gateway in a repository below testdata,
// for an environment and a bundle, "" for none.
func built(t *testing.T, repo, gw, env, bundle string) *Workload {
	t.Helper()
	t.Chdir(filepath.Join(root, repo, "repo"))
	b, fs, err := index.Build([]load.Input{{Value: "platform/", Path: "platform", Platform: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) > 0 {
		t.Fatalf("findings: %v", fs)
	}
	in := input(t, b, gw, env, bundle)
	w, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// input finds what Build needs in an index.
func input(t *testing.T, b *index.Built, gw, env, bundle string) Input {
	t.Helper()
	for _, ix := range b.Variants() {
		if ix.Env != env {
			continue
		}
		for _, v := range ix.GatewayVariants {
			if v.ID.Name == gw && v.BundleName == bundle {
				return Input{Gateway: v, Index: ix, Environment: ix.Environments[env], File: readFile}
			}
		}
	}
	t.Fatalf("no gateway %s for %s in %s", gw, bundle, env)
	return Input{}
}

// readFile reads a file that a value names, relative to the file of the
// value.
func readFile(n *source.Node) ([]byte, bool) {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(n.File), n.Value))
	return data, err == nil
}

// golden compares data with a file below testdata/workload, or writes it
// with GWR_UPDATE_GOLDEN=1.
func golden(t *testing.T, name string, data []byte) {
	t.Helper()
	path := filepath.Join(root, name)
	if os.Getenv("GWR_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, want) {
		t.Errorf("%s differs; GWR_UPDATE_GOLDEN=1 rewrites it. Got:\n%s", name, data)
	}
}

// The example of spec 011, criterion 1: the sidecars in their order, and the
// values of the override for prod.
func TestExample(t *testing.T) {
	w := built(t, "example", "main", "prod", "")
	data, err := w.Containers()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "example/prod.containers.yaml", data)
}
