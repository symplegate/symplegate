package main

// Golden tests of gwr explain. Each directory below testdata/explain is one
// repository with any number of runs:
//
//	repo/        the working directory of the runs, holding the inputs
//	<run>.args   the arguments behind explain, one per line
//	<run>.stdin  standard input (optional)
//	<run>.txt    the text output
//	<run>.json   the JSON output
//
// Every run is made in both formats, inside repo/, as
//
//	gwr explain <args> <inputs> --now 2027-01-15 --format <format>
//
// <inputs> are those of golden_test.go. --now is left out if args names it or
// --binding. The exit code must be 1 if the JSON output holds an error, else
// 0. GWR_UPDATE_GOLDEN=1 rewrites the expected files.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

const explainRoot = "../../testdata/explain"

type explainRun struct{ dir, name string }

func explainRuns(t *testing.T) []explainRun {
	t.Helper()
	root, err := filepath.Abs(explainRoot)
	if err != nil {
		t.Fatal(err)
	}
	var runs []explainRun
	used := map[string]bool{}
	args, err := filepath.Glob(filepath.Join(root, "*", "*.args"))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range args {
		stem := strings.TrimSuffix(a, ".args")
		runs = append(runs, explainRun{filepath.Dir(a), filepath.Base(stem)})
		for _, ext := range []string{".args", ".stdin", ".txt", ".json"} {
			used[stem+ext] = true
		}
	}
	files, err := filepath.Glob(filepath.Join(root, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !used[f] && filepath.Base(f) != "repo" {
			t.Errorf("unknown file %s", f)
		}
	}
	if len(runs) == 0 {
		t.Fatalf("no runs in %s", root)
	}
	return runs
}

// run runs gwr explain in the working directory and returns stdout and the
// exit code.
func (r explainRun) run(t *testing.T, format string) (string, int) {
	t.Helper()
	c := goldenCase{dir: r.dir}
	stdin, _ := c.optional(t, r.name+".stdin")
	text, _ := c.optional(t, r.name+".args")
	args := []string{"explain"}
	args = append(args, strings.Split(strings.TrimSuffix(text, "\n"), "\n")...)
	args = append(args, defaultInputs(t, ".", args)...)
	if !slices.ContainsFunc(args, func(a string) bool { return a == "--now" || a == "--binding" }) {
		args = append(args, "--now", "2027-01-15")
	}
	var stdout, stderr bytes.Buffer
	exit := run(append(args, "--format", format), strings.NewReader(stdin), &stdout, &stderr)
	if stderr.Len() > 0 {
		t.Errorf("%s: stderr %q, want nothing", format, stderr.String())
	}
	return stdout.String(), exit
}

func TestExplainGolden(t *testing.T) {
	for _, r := range explainRuns(t) {
		t.Run(filepath.Base(r.dir)+"/"+r.name, func(t *testing.T) {
			t.Chdir(filepath.Join(r.dir, "repo"))
			got, exit := r.run(t, "json")
			goldenCase{dir: r.dir}.compare(t, r.name+".json", got)
			var out struct {
				Findings []struct{ Severity string }
			}
			if err := json.Unmarshal([]byte(got), &out); err != nil {
				t.Fatal(err)
			}
			want := 0
			if slices.ContainsFunc(out.Findings, func(f struct{ Severity string }) bool { return f.Severity == "error" }) {
				want = 1
			}
			text, textExit := r.run(t, "text")
			goldenCase{dir: r.dir}.compare(t, r.name+".txt", text)
			if exit != want || textExit != want {
				t.Errorf("exit codes %d (json) and %d (text), want %d", exit, textExit, want)
			}
			if again, _ := r.run(t, "json"); again != got {
				t.Error("a second run writes another JSON output")
			}
			// Every value of a credential in the repositories holds this,
			// except for the path in a reference to one.
			if strings.Contains(credentialPath.ReplaceAllString(got+text, ""), leakMarker) {
				t.Error("the output holds the value of a credential")
			}
			for _, line := range strings.Split(text, "\n") {
				if strings.TrimRight(line, " ") != line {
					t.Errorf("spaces at the end of the line %q", line)
				}
			}
		})
	}
}

// findingsOf are the findings of a JSON output.
type findingsOf struct {
	Findings []struct {
		Code, Severity, File, Message string
		Line, Column                  int
	}
}

var credentialPath = regexp.MustCompile(`"credential": "[^"]*"`)

// Every case of gwr validate is explained as well: each API and each binding
// in every environment, as text, as JSON and with --slices. None panics or
// prints a credential. What is listed for an API is among the findings of gwr
// validate, and each finding of resolution there is listed for an API.
func TestExplainOfEveryValidateCase(t *testing.T) {
	if testing.Short() {
		t.Skip("explains every API of every case")
	}
	for _, c := range goldenCases(t) {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.workDir())
			stdin, _ := c.optional(t, "stdin")
			gwr := func(want []int, args ...string) string {
				var stdout, stderr bytes.Buffer
				exit := run(args, strings.NewReader(stdin), &stdout, &stderr)
				if !slices.Contains(want, exit) {
					t.Fatalf("gwr %q: exit code %d, stderr %q", args, exit, stderr.String())
				}
				return stdout.String()
			}
			found := func(out string) []string {
				var r findingsOf
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatal(err)
				}
				var all []string
				for _, f := range r.Findings {
					all = append(all, fmt.Sprintf("%s:%d:%d %s %s %s", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message))
				}
				return all
			}
			inputs, now, piped := explainOptions(defaultInputs(t, ".", c.args(t)), c.args(t))
			apis, bindings, envs := named(t, inputs, stdin)
			if len(envs) == 0 {
				return
			}
			env := "--env=" + strings.Join(envs, ",")
			report := gwr([]int{0, 1}, slices.Concat([]string{"validate", "--format=json", now, env}, inputs)...)
			all := found(report)
			explain := func(args ...string) string {
				out := gwr([]int{0, 1}, args...)
				// The path in a reference to a credential is no secret, and a
				// name that gwr validate prints in the same run is none.
				if strings.Contains(credentialPath.ReplaceAllString(out, ""), leakMarker) && !strings.Contains(report, leakMarker) {
					t.Errorf("gwr %q prints a credential", args)
				}
				return out
			}
			listed := map[string]bool{}
			for _, api := range apis {
				args := slices.Concat([]string{"explain", api, now, env}, inputs)
				one := found(explain(append(args, "--format=json")...))
				every := found(explain(append(args, "--format=json", "--slices")...))
				if !slices.Equal(one, every) {
					t.Errorf("%s: other findings with --slices: %q and %q", api, one, every)
				}
				explain(args...)
				explain(append(args, "--slices")...)
				for _, f := range one {
					listed[f] = true
					if !piped && !slices.Contains(all, f) {
						t.Errorf("%s: gwr validate does not report %s", api, f)
					}
				}
			}
			for _, b := range bindings {
				for _, f := range found(explain(slices.Concat([]string{"explain", "--binding", b, env, "--format=json"}, inputs)...)) {
					if !piped && !slices.Contains(all, f) {
						t.Errorf("--binding %s: gwr validate does not report %s", b, f)
					}
				}
				explain(slices.Concat([]string{"explain", "--binding", b}, inputs)...)
			}
			for _, f := range all {
				if !piped && strings.Contains(f, " RESOLVE_") && !listed[f] {
					t.Errorf("explained for no API: %s", f)
				}
			}
		})
	}
}

// explainOptions returns the options of a case that gwr explain has as well,
// --now on its own, and whether -f is one of them.
func explainOptions(inputs, args []string) (out []string, now string, piped bool) {
	out, now = inputs, "--now="+goldenNow
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if !joined && name != "--strict" {
			i++
			value = args[i]
		}
		switch name {
		case "--now":
			now = "--now=" + value
		case "--platform", "--source", "--context":
			out = append(out, name+"="+value)
		case "-f", "--file":
			out, piped = append(out, "--file="+value), true
		}
	}
	return out, now, piped
}

// named returns the names of the APIs, bindings and environments that the
// inputs state, as gwr explain takes them.
func named(t *testing.T, args []string, stdin string) (apis, bindings, envs []string) {
	t.Helper()
	var platforms, sources, piped []string
	args = slices.Clone(args)
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if !joined {
			i++
			value = args[i]
		}
		switch name {
		case "--platform":
			platforms = append(platforms, value)
		case "--source":
			sources = append(sources, value)
		case "--file":
			piped = append(piped, value)
		}
	}
	inputs, err := parseInputs(platforms, sources)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := load.LoadWith(inputs, piped, strings.NewReader(stdin))
	if err != nil {
		t.Fatal(err)
	}
	keys := func(n *source.Node) []string {
		var out []string
		for i := 0; n != nil && n.Kind == source.Mapping && i+1 < len(n.Content); i += 2 {
			out = append(out, n.Content[i].Value)
		}
		return out
	}
	for _, r := range loaded.Resources {
		switch {
		case r.Replaced || !r.Known:
		case r.Kind == model.KindGroup && r.HasGroup && r.Group != "" && !strings.Contains(r.Group, ":"):
			for _, a := range keys(r.Doc.Root.Get("spec").Get("apis")) {
				apis = append(apis, "/"+r.Group+":"+a)
			}
			for _, b := range keys(r.Doc.Root.Get("spec").Get("policyBindings")) {
				bindings = append(bindings, "/"+r.Group+":"+b)
			}
		case r.Kind == model.KindPolicyBinding && r.HasID && r.ID.Name != "" && !strings.Contains(r.ID.Name, ":"):
			bindings = append(bindings, r.ID.Name)
		}
	}
	for env := range loaded.EnvironmentNames() {
		if env != "" && !strings.Contains(env, ",") {
			envs = append(envs, env)
		}
	}
	slices.Sort(envs)
	return apis, bindings, envs
}
