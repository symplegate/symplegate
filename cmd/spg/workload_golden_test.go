package main

// Golden tests of spg workload render. Each directory below testdata/workload
// is one repository with any number of runs:
//
//	repo/                 the working directory of the runs, holding the inputs
//	<run>.args            the arguments besides the inputs and --format, with
//	                      spaces or line breaks between them
//	<run>.err             standard error, the same with every format for
//	                      Kubernetes
//	<run>.compose.err     standard error of the format compose, if it differs
//	<run>.<format>.yaml   standard output of each format; none after an error
//
// The inputs are those of golden_test.go. SPG_UPDATE_GOLDEN=1 rewrites the
// expected files.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/workload"
)

const workloadRoot = "../../testdata/workload"

// workloadRun is a run of a repository.
type workloadRun struct {
	stem string // the path of its files without their ends
	args []string
}

func workloadRuns(t *testing.T) []workloadRun {
	t.Helper()
	root, err := filepath.Abs(workloadRoot)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "*", "*.args"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no runs in %s: %v", root, err)
	}
	var out []workloadRun
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, workloadRun{strings.TrimSuffix(f, ".args"), strings.Fields(string(text))})
	}
	return out
}

func (r workloadRun) name() string {
	return filepath.Base(filepath.Dir(r.stem)) + "/" + filepath.Base(r.stem)
}

// run runs spg workload render in the repository with a format and more
// arguments behind those of the run.
func (r workloadRun) run(t *testing.T, format string, more ...string) (exit int, stdout, stderr string) {
	t.Helper()
	t.Chdir(filepath.Join(filepath.Dir(r.stem), "repo"))
	args := slices.Concat([]string{"workload", "render"}, defaultInputs(t, ".", r.args), r.args, []string{"--format", format}, more)
	var o, e bytes.Buffer
	exit = run(args, strings.NewReader(""), &o, &e)
	if exit == exitUsage {
		t.Fatalf("spg %q: exit code 2: %s", args, e.String())
	}
	if (exit == exitOK) != (o.Len() > 0) {
		t.Fatalf("spg %q: exit code %d with %d bytes of output", args, exit, o.Len())
	}
	return exit, o.String(), e.String()
}

func TestWorkloadGolden(t *testing.T) {
	known := map[string]bool{}
	for _, r := range workloadRuns(t) {
		known[r.stem+".args"], known[r.stem+".err"] = true, true
		known[filepath.Join(filepath.Dir(r.stem), "repo")] = true
		t.Run(r.name(), func(t *testing.T) {
			var stderr string
			for i, format := range workload.Formats {
				exit, stdout, e := r.run(t, format)
				if _, again, e2 := r.run(t, format); again != stdout || e2 != e {
					t.Errorf("%s: two runs give different bytes", format)
				}
				if i == 0 {
					stderr = e
					compareFile(t, r.stem+".err", []byte(e))
				} else if format == workload.Compose {
					if e != stderr {
						path := r.stem + ".compose.err"
						known[path] = true
						compareFile(t, path, []byte(e))
					}
				} else if e != stderr {
					t.Errorf("%s: standard error differs from that of %s:\n%s", format, workload.Formats[0], e)
				}
				if exit != exitOK {
					continue
				}
				path := r.stem + "." + format + ".yaml"
				known[path] = true
				compareFile(t, path, []byte(stdout))
			}
		})
	}
	all, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(workloadRuns(t)[0].stem)), "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if !known[f] {
			t.Errorf("%s belongs to no run", f)
		}
	}
}
