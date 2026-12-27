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

	"github.com/andreaseri/gatewright/internal/bundle"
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

// packed returns where the files lie below those of their group, with every
// file that they refer to. No case has a reference that leads nowhere.
func (n named) packed(t *testing.T) func(*resolve.Value) (string, map[string][]byte) {
	return func(v *resolve.Value) (string, map[string][]byte) {
		if !n[v.File] {
			return "", nil
		}
		all := map[string][]byte{}
		var follow func(path string)
		follow = func(path string) {
			name := filepath.ToSlash(path)
			if all[name] != nil {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			all[name] = data
			for _, ref := range document.References(data) {
				follow(filepath.Join(filepath.Dir(path), filepath.FromSlash(ref)))
			}
		}
		follow(v.File)
		return document.Pack(filepath.ToSlash(v.File), all)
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
// compares the bundle with <run>.out and the bootstrap for the check of its
// first slice with Envoy with <run>.check/slice-0.yaml (spec 003, plan, Testing).
func TestGolden(t *testing.T) {
	known := map[string]bool{}
	for _, stem := range stems(t) {
		known[stem+".args"], known[stem+".out"], known[stem+".check"] = true, true, true
		known[filepath.Join(filepath.Dir(stem), "repo")] = true
		t.Run(nameOf(stem), func(t *testing.T) {
			r := readRun(t, stem)
			var bootstrap []byte
			got := assemble(t, r, r.now, func(n int, s *render.State) error {
				checkReferences(t, s.Encode())
				if n > 0 {
					return nil
				}
				var err error
				bootstrap, err = s.Bootstrap()
				return err
			})
			if !maps.EqualFunc(got, assemble(t, r, r.now, nil), bytes.Equal) {
				t.Error("two runs give different files")
			}
			compareDir(t, stem+".out", got)
			compareFile(t, filepath.Join(stem+".check", "slice-0.yaml"), bootstrap)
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

// TestSlices renders every run again at each of its boundaries: the bundle of
// today has to bring the gateway into the state of a later one (spec 005,
// criterion 11).
func TestSlices(t *testing.T) {
	entries := 0
	for _, stem := range stems(t) {
		t.Run(nameOf(stem), func(t *testing.T) {
			r := readRun(t, stem)
			files := assemble(t, r, r.now, nil)
			m := manifestOf(t, files)
			models := r.models(t, r.now)
			if len(models) != len(m.Schedule)+1 {
				t.Fatalf("%d entries for %d slices", len(m.Schedule), len(models))
			}
			entries += len(m.Schedule)
			for n, model := range models {
				later := assemble(t, r, model.From, nil)
				lm := manifestOf(t, later)
				slice, at, err := m.Effective(model.From)
				if err != nil || slice != n {
					t.Fatalf("slice %d at %v, want %d (%v)", slice, model.From, n, err)
				}
				if n > 0 {
					if before, _, _ := m.Effective(model.From.Add(-1)); before != n-1 {
						t.Errorf("slice %d before %v, want %d", before, model.From, n-1)
					}
				}
				state, err := render.Slice(model)
				if err != nil {
					t.Fatal(err)
				}
				alone := state.Encode()
				if len(at) != len(alone) {
					t.Errorf("slice %d has %d files, want %d", n, len(at), len(alone))
				}
				for target, path := range at {
					if !bytes.Equal(files[path], later[target]) || !bytes.Equal(files[path], alone[strings.TrimPrefix(target, "envoy/")]) {
						t.Errorf("slice %d: %s is not %s of a run on that date", n, path, target)
					}
				}
				// What is left of the schedule, with other numbers.
				if len(lm.Schedule) != len(m.Schedule)-n {
					t.Fatalf("%d entries are left at slice %d of %d", len(lm.Schedule), n, len(m.Schedule))
				}
				for i, e := range lm.Schedule {
					old := m.Schedule[n+i]
					same := e.At == old.At && slices.Equal(e.Remove, old.Remove) && slices.EqualFunc(e.Files, old.Files, func(a, b bundle.File) bool {
						return strings.TrimPrefix(a.Path, bundle.Prefix(e.Slice)) == strings.TrimPrefix(b.Path, bundle.Prefix(old.Slice)) && a.SHA256 == b.SHA256
					})
					if !same {
						t.Errorf("entry %d of the run at slice %d differs: %+v, want %+v", i+1, n, e, old)
					}
				}
			}
		})
	}
	if entries < 5 {
		t.Errorf("only %d boundaries in all runs", entries)
	}
}

// stems returns the runs, without .args.
func stems(t *testing.T) []string {
	t.Helper()
	runs, err := filepath.Glob(renderRoot + "/*/*.args")
	if err != nil || len(runs) == 0 {
		t.Fatalf("no runs in %s: %v", renderRoot, err)
	}
	for i := range runs {
		runs[i] = strings.TrimSuffix(runs[i], ".args")
	}
	return runs
}

func nameOf(stem string) string {
	return filepath.Base(filepath.Dir(stem)) + "/" + filepath.Base(stem)
}

// run is what the options of a run say.
type run struct {
	gateway, env, bundle string
	now                  time.Time
	inputs               []load.Input
}

// readRun reads a run and makes sure that its repository has no error.
func readRun(t *testing.T, stem string) run {
	t.Helper()
	text, err := os.ReadFile(stem + ".args")
	if err != nil {
		t.Fatal(err)
	}
	var r run
	var date string
	flags := pflag.NewFlagSet(stem, pflag.ContinueOnError)
	flags.StringVar(&r.gateway, "gateway", "", "")
	flags.StringVar(&r.env, "env", "", "")
	flags.StringVar(&r.bundle, "bundle", "", "")
	flags.StringVar(&date, "now", "2027-06-01", "")
	if err := flags.Parse(strings.Fields(string(text))); err != nil {
		t.Fatal(err)
	}
	if r.now, err = time.Parse(time.DateOnly, date); err != nil {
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
	r.inputs = []load.Input{platform, groups}
	result, err := validate.Run(validate.Options{Inputs: r.inputs, Now: r.now})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Findings {
		if f.Severity == finding.Error {
			t.Errorf("the repository has an error: %s:%d %s %s", f.File, f.Line, f.Code, f.Message)
		}
	}
	return r
}

// models reads the repository and resolves the slices from a date on.
func (r run) models(t *testing.T, now time.Time) []render.Model {
	t.Helper()
	built, _, err := index.Build(r.inputs)
	if err != nil {
		t.Fatal(err)
	}
	ix := variant(t, built, r.env)
	g := ix.Gateways[r.gateway]
	if g == nil {
		t.Fatalf("no gateway %q", r.gateway)
	}
	b := g.Bundles.V[r.bundle]
	if (b == nil) != (r.bundle == "") {
		t.Fatalf("no bundle %q", r.bundle)
	}
	files := named{}
	var out []render.Model
	for _, s := range resolve.New(ix, files, resolve.NewCache(), nil).Slices(now, gateway.APIs(ix, g, b)...) {
		out = append(out, render.Model{Gateway: g, Environment: ix.Environments[r.env], APIs: s.APIs, From: s.From, File: files.packed(t), CA: trusted(t)})
	}
	return out
}

// assemble returns the files of the bundle of a run with its manifest.
func assemble(t *testing.T, r run, now time.Time, each func(int, *render.State) error) map[string][]byte {
	t.Helper()
	b, err := render.Assemble(r.models(t, now), render.Target{Bundle: r.bundle}, each)
	if err != nil {
		t.Fatal(err)
	}
	b.Files[bundle.ManifestFile] = b.Manifest.Encode()
	return b.Files
}

func manifestOf(t *testing.T, files map[string][]byte) *bundle.Manifest {
	t.Helper()
	m, unknown, err := bundle.Decode(files[bundle.ManifestFile])
	if err != nil || len(unknown) > 0 || !bytes.Equal(m.Encode(), files[bundle.ManifestFile]) {
		t.Fatalf("the manifest does not read back: %v, unknown %v", err, unknown)
	}
	return m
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
