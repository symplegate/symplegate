package render_test

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/internal/document"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/trust"
	"github.com/andreaseri/gatewright/internal/validate"
)

const renderRoot = "../../testdata/render"

var updateGolden = os.Getenv("GWR_UPDATE_GOLDEN") != ""

// named is the knowledge of the files that configurations name, relative to
// the file that holds them. It collects their absolute paths. No case has a
// credential where its definition marks none.
type named map[string]bool

func (n named) File(v *source.Node) (string, bool) {
	text, _ := v.Text()
	abs, err := filepath.Abs(filepath.Join(filepath.Dir(v.File), text))
	if err != nil {
		panic(err)
	}
	n[abs] = true
	return abs, true
}

func (named) Credential(*source.Node) bool { return false }

// packed returns where the files lie below those of their group. None of them
// refers to another one.
func (n named) packed(t *testing.T) func(*resolve.Value) (string, map[string][]byte) {
	return func(v *resolve.Value) (string, map[string][]byte) {
		if !n[v.File] {
			return "", nil
		}
		data, err := os.ReadFile(v.File)
		if err != nil {
			t.Fatal(err)
		}
		return document.Pack(filepath.ToSlash(v.File), map[string][]byte{filepath.ToSlash(v.File): data})
	}
}

// trusted returns the certificates of the file that upstreamTls.ca names.
func trusted(t *testing.T) func(*model.API) string {
	return func(a *model.API) string {
		ca := a.UpstreamTLS.V.CA
		data, err := os.ReadFile(filepath.Join(filepath.Dir(ca.Node.File), ca.V))
		if err != nil {
			t.Fatal(err)
		}
		return trust.Certificates(data)
	}
}

// TestGolden renders every run below testdata/render, <case>/<run>.args, and
// compares the files with <run>.out and the bootstrap for the check with
// Envoy with <run>.check.yaml (spec 003, plan, Testing).
func TestGolden(t *testing.T) {
	runs, err := filepath.Glob(renderRoot + "/*/*.args")
	if err != nil || len(runs) == 0 {
		t.Fatalf("no runs in %s: %v", renderRoot, err)
	}
	known := map[string]bool{}
	for _, args := range runs {
		stem := strings.TrimSuffix(args, ".args")
		known[stem+".args"], known[stem+".out"], known[stem+".check.yaml"] = true, true, true
		known[filepath.Join(filepath.Dir(stem), "repo")] = true
		t.Run(filepath.Base(filepath.Dir(stem))+"/"+filepath.Base(stem), func(t *testing.T) {
			state := slice(t, stem)
			files, err := state.Encode()
			if err != nil {
				t.Fatal(err)
			}
			checkReferences(t, files)
			got := map[string][]byte{}
			for name, data := range files {
				got["envoy/"+name] = data
			}
			compareDir(t, stem+".out", got)
			bootstrap, err := state.Bootstrap()
			if err != nil {
				t.Fatal(err)
			}
			compareFile(t, stem+".check.yaml", bootstrap)
		})
	}
	all, err := filepath.Glob(renderRoot + "/*/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if !known[f] {
			t.Errorf("%s belongs to no run", f)
		}
	}
}

// slice renders the first slice of a run, twice, from a repository that has
// no error.
func slice(t *testing.T, stem string) *render.State {
	t.Helper()
	text, err := os.ReadFile(stem + ".args")
	if err != nil {
		t.Fatal(err)
	}
	var name, env, bundle, date string
	flags := pflag.NewFlagSet(stem, pflag.ContinueOnError)
	flags.StringVar(&name, "gateway", "", "")
	flags.StringVar(&env, "env", "", "")
	flags.StringVar(&bundle, "bundle", "", "")
	flags.StringVar(&date, "now", "2027-06-01", "")
	if err := flags.Parse(strings.Fields(string(text))); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.DateOnly, date)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(filepath.Dir(stem), "repo")
	platform, err := load.ParsePlatform(filepath.Join(repo, "platform"))
	if err != nil {
		t.Fatal(err)
	}
	groups, err := load.ParseSource(filepath.Join(repo, "groups"))
	if err != nil {
		t.Fatal(err)
	}
	inputs := []load.Input{platform, groups}
	result, err := validate.Run(validate.Options{Inputs: inputs, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Findings {
		if f.Severity == finding.Error {
			t.Errorf("the repository has an error: %s:%d %s %s", f.File, f.Line, f.Code, f.Message)
		}
	}
	var states []*render.State
	for range 2 {
		built, _, err := index.Build(inputs)
		if err != nil {
			t.Fatal(err)
		}
		ix := variant(t, built, env)
		g := ix.Gateways[name]
		if g == nil {
			t.Fatalf("no gateway %q", name)
		}
		b := g.Bundles.V[bundle]
		if (b == nil) != (bundle == "") {
			t.Fatalf("no bundle %q", bundle)
		}
		files := named{}
		first := resolve.New(ix, files, resolve.NewCache(), nil).Slices(now, gateway.APIs(ix, g, b)...)[0]
		s, err := render.Slice(render.Model{Gateway: g, Environment: ix.Environments[env], APIs: first.APIs, File: files.packed(t), CA: trusted(t)})
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, s)
	}
	x, errX := states[0].Encode()
	y, errY := states[1].Encode()
	if errX != nil || errY != nil || !maps.EqualFunc(x, y, bytes.Equal) {
		t.Errorf("two runs give different files (%v, %v)", errX, errY)
	}
	return states[0]
}

func variant(t *testing.T, built *index.Built, env string) *index.Index {
	t.Helper()
	for _, ix := range built.Environments {
		if ix.Env == env {
			return ix
		}
	}
	t.Fatalf("no environment %q", env)
	return nil
}

// checkReferences checks what holds for every state: the form of the names,
// and that every name that a resource refers to exists.
func checkReferences(t *testing.T, files map[string][]byte) {
	t.Helper()
	valid := regexp.MustCompile(`^[a-z0-9-]{1,200}$`)
	names := map[string][]string{}
	refs := map[string][]string{}
	var secrets []string
	for file, data := range files {
		var doc map[string][]map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(doc) != 1 || doc["resources"] == nil {
			t.Errorf("%s holds something besides resources", file)
		}
		for _, r := range doc["resources"] {
			name, _ := r["name"].(string)
			if !valid.MatchString(name) {
				t.Errorf("%s: name %q", file, name)
			}
			names[file] = append(names[file], name)
			walk(r, func(key string, v any) {
				if s, ok := v.(string); ok {
					refs[key] = append(refs[key], s)
				}
				if key == "tls_certificate_sds_secret_configs" {
					secrets = append(secrets, name)
					if s := v.([]any)[0].(map[string]any); len(v.([]any)) != 1 || s["name"] != name {
						t.Errorf("%s: cluster %s names the secrets %v", file, name, v)
					}
				}
			})
		}
		if !slices.IsSorted(names[file]) || len(slices.Compact(slices.Clone(names[file]))) != len(names[file]) {
			t.Errorf("%s: the names %q are not sorted, or one occurs twice", file, names[file])
		}
	}
	for _, key := range []string{"cluster", "cluster_name"} {
		for _, name := range refs[key] {
			if !slices.Contains(names["cds.yaml"], name) {
				t.Errorf("%s names %q, which is no cluster", key, name)
			}
		}
	}
	for _, name := range refs["server_listener_name"] {
		if !slices.Contains(names["lds.yaml"], name) {
			t.Errorf("a cluster leads to %q, which is no listener", name)
		}
	}
	for _, name := range refs["route_config_name"] {
		if file := "rds/" + name + ".yaml"; !slices.Equal(names[file], []string{name}) || !slices.Contains(refs["path"], "/etc/envoy/generated/"+file) {
			t.Errorf("%s does not hold only the routes %s, but %q", file, name, names[file])
		}
	}
	for _, name := range secrets {
		if file := "sds/" + name + ".yaml"; !slices.Equal(names[file], []string{name}) || !slices.Contains(refs["path"], "/etc/envoy/generated/"+file) {
			t.Errorf("%s does not hold only the secret %s, but %q", file, name, names[file])
		}
	}
	for _, name := range names["lds.yaml"] {
		more := regexp.MustCompile("^" + name + "(---[0-9]+)?$")
		if !slices.ContainsFunc(refs["route_config_name"], more.MatchString) {
			t.Errorf("listener %q does not use its routes", name)
		}
	}
	if len(files) != 2+len(names["lds.yaml"])+len(secrets) {
		t.Errorf("%d files for %d listeners and %d secrets", len(files), len(names["lds.yaml"]), len(secrets))
	}
}

func walk(v any, visit func(key string, v any)) {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			visit(k, y)
			walk(y, visit)
		}
	case []any:
		for _, y := range x {
			walk(y, visit)
		}
	}
}

func compareFile(t *testing.T, path string, got []byte) {
	t.Helper()
	if updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs; run with GWR_UPDATE_GOLDEN=1 and compare. Got:\n%s", path, got)
	}
}

// compareDir compares files with those of a directory: none may be missing
// or left over.
func compareDir(t *testing.T, dir string, got map[string][]byte) {
	t.Helper()
	if updateGolden {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		compareFile(t, filepath.Join(dir, filepath.FromSlash(name)), got[name])
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if _, ok := got[filepath.ToSlash(rel)]; !ok {
			t.Errorf("%s is not rendered any more", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
