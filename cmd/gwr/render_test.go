package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// scopeCase enters a copy of the repository of testdata/render/scope: the
// gateway external has the bundles finance and trade, internal has none.
func scopeCase(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/scope/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

var scopeInputs = []string{"render", "--platform", "platform", "--source", "groups", "--now", goldenNow}

// gwrRender runs gwr render on both inputs and returns what it prints: its
// one line for exit code 2, and otherwise its report.
func gwrRender(t *testing.T, stdin string, args ...string) (int, string) {
	t.Helper()
	return gwrRun(t, stdin, slices.Concat(scopeInputs, args)...)
}

func gwrRun(t *testing.T, stdin string, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := run(args, strings.NewReader(stdin), &stdout, &stderr)
	if exit == exitUsage {
		if stdout.Len() > 0 || strings.Count(stderr.String(), "\n") != 1 {
			t.Errorf("gwr %q: stdout %q, stderr %q, want one line on stderr", args, stdout.String(), stderr.String())
		}
		return exit, strings.TrimSuffix(stderr.String(), "\n")
	}
	if stderr.Len() > 0 {
		t.Errorf("gwr %q: stderr %q, want nothing", args, stderr.String())
	}
	return exit, stdout.String()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The cases of exit code 2 in the order of spec 003, Command: with two
// mistakes in a row, the first one is named.
func TestRenderExitCode2(t *testing.T) {
	scopeCase(t)
	write(t, "full/x", "")
	write(t, "file", "")
	ok := []string{"--gateway", "internal", "--env", "prod", "-o", "out"}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a positional argument", append(ok, "x"), `gwr: unexpected argument "x": name the inputs with --platform and --source`},
		{"--strict", append(ok, "--strict"), "gwr: unknown flag: --strict"},
		{"--base", append(ok, "--base", "x"), "gwr: unknown flag: --base"},
		{"--format", append(ok, "--format", "xml", "--env", "a,b"), `gwr: invalid value "xml" for --format: want text, json or junit`},
		{"--now", append(ok, "--now", "", "--group", ""), `gwr: invalid value "" for --now: want an existing date as YYYY-MM-DD`},
		{"--group", []string{"--group", "a,", "-o", ""}, `gwr: invalid value "a," for --group: an item is empty`},
		{"no --env", []string{"--gateway", "internal", "-f", ""}, "gwr: --env is required: name the environment to render"},
		{"an empty --env", []string{"--env", "", "-f", ""}, `gwr: invalid value "" for --env: an item is empty`},
		{"two environments", []string{"--env", "prod,test", "-f", ""}, "gwr: --env names several environments: render works on exactly one"},
		{"two --env", []string{"--env", "prod", "--env", "test"}, "gwr: --env names several environments: render works on exactly one"},
		{"-f", append(ok, "-f", "", "--changed-files", ""), `gwr: invalid value "" for -f: want a file, or - for standard input`},
		{"--changed-files", append(ok, "--changed-files", "", "--context", "x"), `gwr: invalid value "" for --changed-files: want a file, or - for standard input`},
		{"--context", append(ok, "--context", "x", "--gateway="), `gwr: invalid value "x" for --context: want repository or platform`},
		{"--gateway", append(ok, "--gateway=", "--bundle="), `gwr: invalid value "" for --gateway: want the name of a Gateway`},
		{"--bundle", append(ok, "--bundle=", "-o", ""), `gwr: invalid value "" for --bundle: want the name of a bundle`},
		{"an empty -o", append(ok, "-o", "", "--validation-dir="), `gwr: invalid value "" for -o: want a directory`},
		{"an empty --output", append(ok, "--output="), `gwr: invalid value "" for -o: want a directory`},
		{"no -o", []string{"--env", "prod", "--validation-dir="}, "gwr: -o is required: name the directory to write to"},
		{"--validation-dir", append(ok, "--validation-dir="), `gwr: invalid value "" for --validation-dir: want a directory`},
		{"an input before -o", append(ok, "--platform", "nope", "-o", "full"), "gwr: cannot read --platform nope: no such file or directory"},
		{"-o is not empty", append(ok, "-o", "full", "--validation-dir", "file"), "gwr: cannot write -o full: the directory is not empty"},
		{"-o is a file", append(ok, "-o", "file", "--group", "nope"), "gwr: cannot write -o file: not a directory"},
		{"--validation-dir is not empty", append(ok, "--validation-dir", "full", "--group", "nope"), "gwr: cannot write --validation-dir full: the directory is not empty"},
		{"--validation-dir in -o", append(ok, "--validation-dir", "out/check"), "gwr: --validation-dir out/check lies in -o out"},
		{"--validation-dir is -o", append(ok, "--validation-dir", "./out"), "gwr: --validation-dir ./out lies in -o out"},
		{"--validation-dir in another letter case", append(ok, "--validation-dir", "Out"), "gwr: --validation-dir Out lies in -o out"},
		{"-o in --validation-dir", append(ok, "-o", "check/out", "--validation-dir", "check"), "gwr: --validation-dir check holds -o check/out"},
		{"an -f input", append(ok, "-f", "nope", "--changed-files", "nope2"), "gwr: cannot read -f nope: no such file or directory"},
		{"the list of changed files", append(ok, "--changed-files", "nope2", "--group", "nope"), "gwr: cannot read --changed-files nope2: no such file or directory"},
		{"an unknown group", append(ok, "--group", "nope", "--env", "prod", "--gateway", "nope"), `gwr: unknown value "nope" for --group: no Group of that name is among the inputs`},
		{"an unknown environment", []string{"--env", "nope", "--gateway", "nope", "-o", "out"}, `gwr: unknown value "nope" for --env: no Environment of that name is among the inputs`},
		{"an unknown gateway", append(ok, "--gateway", "nope", "--bundle", "nope"), `gwr: unknown value "nope" for --gateway: the inputs hold the gateways external, internal`},
		{"an unknown bundle", append(ok, "--gateway", "external", "--bundle", "nope"), `gwr: unknown value "nope" for --bundle: gateway external has the bundles finance, trade`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if exit, got := gwrRender(t, "", c.args...); exit != exitUsage || got != c.want {
				t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
			}
			for _, dir := range []string{"out", "check"} {
				if exists(dir) {
					t.Errorf("%s exists", dir)
				}
			}
		})
	}
	if exit, got := gwrRun(t, "", "render", "--env", "prod", "-o", "full"); exit != exitUsage || got != "gwr: --platform is required" {
		t.Errorf("without inputs: exit code %d, %s", exit, got)
	}
}

// A name with a control character stays in the one line.
func TestRenderNameWithControlCharacters(t *testing.T) {
	scopeCase(t)
	text, err := os.ReadFile("platform/gateways/internal.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, "platform/gateways/x.yaml", strings.Replace(string(text), "name: internal", `name: "in\e[31mternal\nx"`, 1))
	want := `gwr: --gateway is required: the inputs hold the gateways external, in\x1b[31mternal\nx, internal`
	if exit, got := gwrRender(t, "", "--env", "prod", "-o", "out"); exit != exitUsage || got != want {
		t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, want)
	}
}

// Which directories a run takes, and what is left of them.
func TestRenderDirectories(t *testing.T) {
	scopeCase(t)
	ok := []string{"--gateway", "internal", "--env", "prod"}
	summary := "0 errors, 0 warnings in 5 files (gateway: internal; environment: prod)\n"
	if err := os.MkdirAll("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("empty", "link"); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("nowhere", "dangling"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		out, at string // at is where the files lie
	}{{"new", "new"}, {"a/b/c", "a/b/c"}, {"link", "empty"}, {"missing/../up", "up"}} {
		if exit, got := gwrRender(t, "", append(ok, "--output", c.out, "--validation-dir", c.at+"-check")...); exit != exitOK || got != summary {
			t.Errorf("-o %s: exit code %d, %s", c.out, exit, got)
		}
		for _, file := range []string{"/bundle.json", "/envoy/lds.yaml", "-check/slice-0.yaml"} {
			info, err := os.Lstat(c.at + file)
			if err != nil || !info.Mode().IsRegular() {
				t.Errorf("-o %s: %v", c.out, err)
			} else if runtime.GOOS != "windows" && info.Mode().Perm()&^0o644 != 0 {
				t.Errorf("-o %s: %s has the mode %v", c.out, file, info.Mode())
			}
		}
	}
	if exists("missing") {
		t.Error("missing exists")
	}
	want := "gwr: cannot write -o dangling: the target of the link does not exist"
	if exit, got := gwrRender(t, "", append(ok, "-o", "dangling")...); exit != exitUsage || got != want {
		t.Errorf("exit code %d, got %s, want %s", exit, got, want)
	}
	// Exit code 1 and a report that cannot be written leave nothing behind.
	if exit, _ := gwrRender(t, "", "--gateway", "external", "--bundle", "trade", "--env", "prod", "-o", "x/y", "--validation-dir", "z"); exit != exitFindings || exists("x") || exists("z") {
		t.Errorf("exit code %d, x exists: %t, z exists: %t", exit, exists("x"), exists("z"))
	}
	var stderr bytes.Buffer
	args := slices.Concat(scopeInputs, ok, []string{"-o", "x/y", "--validation-dir", "z"})
	if exit := run(args, strings.NewReader(""), fullWriter{}, &stderr); exit != exitUsage || stderr.String() != "gwr: no space\n" || exists("x") || exists("z") {
		t.Errorf("exit code %d, %q, x exists: %t, z exists: %t", exit, stderr.String(), exists("x"), exists("z"))
	}
}

type fullWriter struct{}

func (fullWriter) Write([]byte) (int, error) { return 0, errors.New("no space") }

// Two gateways need a name; the only one, and the only bundle, are taken, and
// the files are the same as with their names.
func TestRenderOnlyOne(t *testing.T) {
	scopeCase(t)
	edit := func(name, old, text string) {
		data, err := os.ReadFile(name)
		if err != nil || strings.Count(string(data), old) != 1 {
			t.Fatalf("%s: %q: %v", name, old, err)
		}
		write(t, name, strings.Replace(string(data), old, text, 1))
	}
	if err := os.Remove("platform/gateways/internal.yaml"); err != nil {
		t.Fatal(err)
	}
	edit("platform/gateways/external.yaml", "    trade: { groups: [sales] }\n", "")
	edit("platform/gateways/external.yaml", "groups: [billing, sales]", "groups: [billing]")
	want := "0 errors, 0 warnings in 5 files (gateway: external; bundle: finance; environment: prod)\n"
	for dir, args := range map[string][]string{"a": {"--gateway", "external", "--bundle", "finance"}, "b": nil} {
		if exit, got := gwrRender(t, "", append(args, "--env", "prod", "--env", "prod", "-o", dir)...); exit != exitOK || got != want {
			t.Errorf("exit code %d, %s", exit, got)
		}
	}
	a, b := readDir(t, "a"), readDir(t, "b")
	if len(a) == 0 || len(a) != len(b) {
		t.Errorf("%d and %d files", len(a), len(b))
	}
	for name := range a {
		if !bytes.Equal(a[name], b[name]) {
			t.Errorf("%s differs", name)
		}
	}
	if m := manifestOf(t, b); m.Bundle != "finance" || m.Partial {
		t.Errorf("bundle %q, partial %t", m.Bundle, m.Partial)
	}
}

// What a preview writes: the files of a group are the same as in the whole
// bundle.
func TestRenderPreviewFiles(t *testing.T) {
	scopeCase(t)
	piped, err := os.ReadFile("groups/ops/group.yaml")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--gateway", "external", "--bundle", "finance", "--env", "prod"}
	if exit, got := gwrRender(t, "", append(args, "-o", "all")...); exit != exitOK {
		t.Fatal(got)
	}
	all := readDir(t, "all")
	for _, c := range []struct {
		dir, stdin string
		args       []string
		routes     []string
	}{
		{"group", "", []string{"--group", "billing"}, []string{"billing", "gwr---ingress"}},
		{"other", "", []string{"--group", "sales"}, []string{"gwr---ingress"}},
		{"changed", "groups/billing/group.yaml\n", []string{"--changed-files", "-"}, []string{"billing", "gwr---ingress"}},
		{"nothing", "", []string{"--changed-files", "-"}, []string{"gwr---ingress"}},
		{"piped", string(piped), []string{"-f", "-"}, []string{"billing", "gwr---ingress"}},
	} {
		exit, got := gwrRender(t, c.stdin, slices.Concat(args, c.args, []string{"-o", c.dir})...)
		if exit != exitOK || !strings.HasSuffix(got, "; environment: prod; partial)\n") {
			t.Errorf("%s: exit code %d, %s", c.dir, exit, got)
			continue
		}
		files := readDir(t, c.dir)
		if m := manifestOf(t, files); !m.Partial || m.Bundle != "finance" {
			t.Errorf("%s: partial %t, bundle %q", c.dir, m.Partial, m.Bundle)
		}
		var routes []string
		for _, path := range under(files, "envoy/rds/") {
			routes = append(routes, strings.TrimSuffix(filepath.Base(path), ".yaml"))
		}
		slices.Sort(routes)
		if !slices.Equal(routes, c.routes) {
			t.Errorf("%s: routes %q, want %q", c.dir, routes, c.routes)
		}
		if b := files["envoy/rds/billing.yaml"]; b != nil && !bytes.Equal(b, all["envoy/rds/billing.yaml"]) {
			t.Errorf("%s: the routes of billing differ", c.dir)
		}
	}
}

// A bundle that no agent accepts is not written, and one mistake more is
// reported before.
func TestRenderSize(t *testing.T) {
	if testing.Short() {
		t.Skip("reads 68 MiB")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/schedule/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	document, err := os.ReadFile("groups/billing/api/pfade.yaml")
	if err != nil {
		t.Fatal(err)
	}
	line := "# " + strings.Repeat("x", 1021) + "\n"
	write(t, "groups/billing/api/pfade.yaml", string(document)+strings.Repeat(line, 68<<10))
	exit, got := gwrRender(t, "", "--gateway", "main", "--bundle", "billing", "--env", "prod", "-o", "out", "--validation-dir", "check")
	if exit != exitFindings || !strings.Contains(got, ": error BUNDLE_SIZE bundles.billing: the files of the bundle have 71") ||
		!strings.Contains(got, " bytes, the agent accepts 67108864 (in prod/billing)\n1 error, ") {
		t.Errorf("exit code %d, got\n%s", exit, got)
	}
	if exists("out") || exists("check") {
		t.Errorf("out exists: %t, check exists: %t", exists("out"), exists("check"))
	}
}
