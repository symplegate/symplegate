package workload

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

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

// The example of spec 011, criterion 1: the sidecars in their order, and the
// values of the override for prod. TestWorkloadGolden in cmd/gwr compares
// its bytes.
func TestExample(t *testing.T) {
	w := built(t, "example", "main", "prod", "")
	var names []string
	for _, c := range w.InitContainers {
		names = append(names, c.Name)
	}
	want := []string{"service-gwr-oas-validation-1-0-0", "service-gwr-wsdl-validation-1-0-0", "gateway-agent"}
	if !slices.Equal(names, want) {
		t.Errorf("sidecars %q, want %q", names, want)
	}
	if w.Replicas == nil || *w.Replicas != 4 {
		t.Errorf("replicas %v, want 4", w.Replicas)
	}
	if c := agentConfigOf(t, w); time.Duration(c.Bundle.PollInterval) != 10*time.Second {
		t.Errorf("pollInterval %v, want 10s", c.Bundle.PollInterval)
	}
}
