package main

// Golden tests of gwr render. Each directory below testdata/render is one
// repository with any number of runs:
//
//	repo/        the working directory of the runs, holding the inputs
//	<run>.args   the arguments besides the inputs, -o and --validation-dir,
//	             with spaces or line breaks between them
//	<run>.txt    standard output
//	<run>.out/   the directory of -o
//	<run>.check/ the directory of --validation-dir
//
// The inputs are those of golden_test.go. A run with an error has only
// <run>.txt. GWR_UPDATE_GOLDEN=1 rewrites the expected files.

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/internal/bundle"
)

const renderRoot = "../../testdata/render"

// renderRun is a run of a repository.
type renderRun struct {
	stem string // the path of its files without their ends
	args []string
}

func renderRuns(t *testing.T) []renderRun {
	t.Helper()
	root, err := filepath.Abs(renderRoot)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "*", "*.args"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no runs in %s: %v", root, err)
	}
	var out []renderRun
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, renderRun{strings.TrimSuffix(f, ".args"), strings.Fields(string(text))})
	}
	return out
}

func (r renderRun) name() string {
	return filepath.Base(filepath.Dir(r.stem)) + "/" + filepath.Base(r.stem)
}

// run runs gwr render in the repository, with more arguments behind those of
// the run, and returns the files of both directories, nil for one that does
// not exist.
func (r renderRun) run(t *testing.T, more ...string) (stdout string, out, check map[string][]byte) {
	t.Helper()
	t.Chdir(filepath.Join(filepath.Dir(r.stem), "repo"))
	dir := t.TempDir()
	args := slices.Concat([]string{"render", "--now", goldenNow}, defaultInputs(t, ".", r.args), r.args, more,
		[]string{"-o", filepath.Join(dir, "out"), "--validation-dir", filepath.Join(dir, "check")})
	var o, e bytes.Buffer
	exit := run(args, strings.NewReader(""), &o, &e)
	if e.Len() > 0 {
		t.Fatalf("gwr %q: exit code %d: %s", args, exit, e.String())
	}
	out, check = readDir(t, filepath.Join(dir, "out")), readDir(t, filepath.Join(dir, "check"))
	if (exit == exitOK) != (out != nil) || (exit == exitOK) != (check != nil) {
		t.Fatalf("gwr %q: exit code %d with %d files in -o and %d in --validation-dir\n%s", args, exit, len(out), len(check), o.String())
	}
	return o.String(), out, check
}

// readDir returns the files below a directory by their paths, a symbolic link
// as its target, nil if the directory does not exist.
func readDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		read := os.ReadFile
		if d.Type()&fs.ModeSymlink != 0 {
			read = func(name string) ([]byte, error) {
				target, err := os.Readlink(name)
				return []byte("-> " + target), err
			}
		}
		files[filepath.ToSlash(rel)], err = read(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func manifestOf(t *testing.T, files map[string][]byte) *bundle.Manifest {
	t.Helper()
	m, unknown, err := bundle.Decode(files[bundle.ManifestFile])
	if err != nil || len(unknown) > 0 || !bytes.Equal(m.Encode(), files[bundle.ManifestFile]) {
		t.Fatalf("the manifest does not read back: %v, unknown %v", err, unknown)
	}
	return m
}

func TestRenderGolden(t *testing.T) {
	known := map[string]bool{}
	for _, r := range renderRuns(t) {
		known[r.stem+".args"], known[r.stem+".txt"] = true, true
		known[filepath.Join(filepath.Dir(r.stem), "repo")] = true
		t.Run(r.name(), func(t *testing.T) {
			stdout, out, check := r.run(t)
			again, out2, check2 := r.run(t)
			if stdout != again || !maps.EqualFunc(out, out2, bytes.Equal) || !maps.EqualFunc(check, check2, bytes.Equal) {
				t.Error("two runs give different files")
			}
			compareFile(t, r.stem+".txt", []byte(stdout))
			if out == nil {
				return
			}
			known[r.stem+".out"], known[r.stem+".check"] = true, true
			compareDir(t, r.stem+".out", out)
			compareDir(t, r.stem+".check", check)
			if n := len(manifestOf(t, out).Schedule) + 1; len(check) != n {
				t.Errorf("%d check files for %d slices", len(check), n)
			}
		})
	}
	all, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(renderRuns(t)[0].stem)), "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if !known[f] {
			t.Errorf("%s belongs to no run", f)
		}
	}
}

// TestRenderSlices renders every run again at each of its boundaries: the
// bundle of today has to bring the gateway into the state of a later one
// (spec 005, criterion 11). It also checks the names in every state.
func TestRenderSlices(t *testing.T) {
	entries := 0
	for _, r := range renderRuns(t) {
		t.Run(r.name(), func(t *testing.T) {
			_, files, _ := r.run(t)
			if files == nil {
				return
			}
			m := manifestOf(t, files)
			dates := []string{m.ReferenceTime}
			for _, e := range m.Schedule {
				dates = append(dates, e.At)
			}
			entries += len(m.Schedule)
			for n, date := range dates {
				from, err := time.Parse(time.RFC3339, date)
				if err != nil {
					t.Fatal(err)
				}
				slice, at, err := m.Effective(from)
				if err != nil || slice != n {
					t.Fatalf("slice %d at %v, want %d (%v)", slice, from, n, err)
				}
				if n > 0 {
					if before, _, _ := m.Effective(from.Add(-1)); before != n-1 {
						t.Errorf("slice %d before %v, want %d", before, from, n-1)
					}
				}
				state := map[string][]byte{}
				for target, path := range at {
					state[strings.TrimPrefix(target, "envoy/")] = files[path]
				}
				checkReferences(t, state)

				_, later, _ := r.run(t, "--now", from.Format(time.DateOnly))
				lm := manifestOf(t, later)
				if len(at) != len(under(later, "envoy/")) {
					t.Errorf("slice %d has %d files, want %d", n, len(at), len(under(later, "envoy/")))
				}
				for target, path := range at {
					if !bytes.Equal(files[path], later[target]) {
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

// under returns the paths of the files below a directory.
func under(files map[string][]byte, dir string) []string {
	var out []string
	for path := range files {
		if strings.HasPrefix(path, dir) {
			out = append(out, path)
		}
	}
	return out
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
