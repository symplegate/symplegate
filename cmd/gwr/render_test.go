package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/validate"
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
		{"--wasm-dir", append(ok, "--wasm-dir="), `gwr: invalid value "" for --wasm-dir: want a directory`},
		{"--wasm-dir alone", append(ok, "--wasm-dir", "nope"), "gwr: --wasm-dir is given without --validation-dir"},
		{"an input before -o", append(ok, "--platform", "nope", "-o", "full"), "gwr: cannot read --platform nope: no such file or directory"},
		{"-o is not empty", append(ok, "-o", "full", "--validation-dir", "file"), "gwr: cannot write -o full: the directory is not empty"},
		{"-o is a file", append(ok, "-o", "file", "--group", "nope"), "gwr: cannot write -o file: not a directory"},
		{"--validation-dir is not empty", append(ok, "--validation-dir", "full", "--group", "nope"), "gwr: cannot write --validation-dir full: the directory is not empty"},
		{"--validation-dir in -o", append(ok, "--validation-dir", "out/check"), "gwr: --validation-dir out/check lies in -o out"},
		{"--validation-dir is -o", append(ok, "--validation-dir", "./out"), "gwr: --validation-dir ./out lies in -o out"},
		{"--validation-dir in another letter case", append(ok, "--validation-dir", "Out"), "gwr: --validation-dir Out lies in -o out"},
		{"-o in --validation-dir", append(ok, "-o", "check/out", "--validation-dir", "check"), "gwr: --validation-dir check holds -o check/out"},
		{"--wasm-dir is no layout", append(ok, "--validation-dir", "check", "--wasm-dir", "full", "--group", "nope"), "gwr: cannot read --wasm-dir full: it is no OCI image layout"},
		{"--wasm-dir does not exist", append(ok, "--validation-dir", "check", "--wasm-dir", "nope"), "gwr: cannot read --wasm-dir nope: no such file or directory"},
		{"an -f input", append(ok, "-f", "nope", "--changed-files", "nope2"), "gwr: cannot read -f nope: no such file or directory"},
		{"the list of changed files", append(ok, "--changed-files", "nope2", "--group", "nope"), "gwr: cannot read --changed-files nope2: no such file or directory"},
		{"standard input twice", append(ok, "-f", "-", "--changed-files", "-"), "gwr: --changed-files - and -f - are both given: standard input can be read only once"},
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

// TestMain is gwr itself if the variable holds its arguments, so a test can
// run it as a process without a program besides the test binary.
func TestMain(m *testing.M) {
	if args := os.Getenv("GWR_TEST_ARGS"); args != "" {
		os.Args = append([]string{"gwr"}, strings.Split(args, "\n")...)
		main()
	}
	os.Exit(m.Run())
}

// If nobody reads the report, e.g. because of "| head", the files are removed
// again.
func TestRenderBrokenPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signal ends a process there")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"core", "agent-version"} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(renderRoot+"/"+name+"/repo")); err != nil {
			t.Fatal(err)
		}
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		reader.Close()
		cmd := exec.Command(binary)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GWR_TEST_ARGS="+strings.Join(slices.Concat(scopeInputs, []string{"--env", "prod", "-o", "out", "--validation-dir", "check"}), "\n"))
		var stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = writer, &stderr
		err = cmd.Run()
		writer.Close()
		if cmd.ProcessState.ExitCode() != exitUsage || !strings.HasPrefix(stderr.String(), "gwr: write ") || strings.Count(stderr.String(), "\n") != 1 {
			t.Errorf("%s: %v, stderr %q", name, err, stderr.String())
		}
		for _, left := range []string{"/out", "/check"} {
			if exists(dir + left) {
				t.Errorf("%s: %s is left", name, left)
			}
		}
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

// The modules of the bundle are taken from a layout, and what is wrong with
// one of them is said only if no finding is an error.
func TestRenderWasmDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/wasm/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	put := func(content string) string {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		write(t, "modules/blobs/sha256/"+hash, content)
		return hash
	}
	artifact := func(layers ...string) string {
		for i, hash := range layers {
			layers[i] = `{"mediaType":"application/wasm","digest":"sha256:` + hash + `"}`
		}
		return put(`{"layers":[` + strings.Join(layers, ",") + `]}`)
	}
	write(t, "modules/oci-layout", `{"imageLayoutVersion":"1.0.0"}`)

	args := []string{"--gateway", "main", "--env", "prod"}
	if exit, got := gwrRender(t, "", append(args, "-o", "plain", "--validation-dir", "plain-check")...); exit != exitOK {
		t.Fatal(got)
	}
	// Give every definition with a module one of its own in the layout.
	var definitions []string
	err := filepath.WalkDir("platform", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(text), "type: wasm") {
			definitions = append(definitions, path)
		}
		return err
	})
	if err != nil || len(definitions) == 0 {
		t.Fatal(definitions, err)
	}
	digest := regexp.MustCompile(`sha256:[0-9a-f]{64}`)
	use := func(hash string) {
		for _, path := range definitions {
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(t, path, digest.ReplaceAllString(string(text), "sha256:"+hash))
		}
	}

	modules := map[string]string{} // by the name of the definition
	for _, path := range definitions {
		name := filepath.Base(filepath.Dir(path))
		modules[name] = put("the module of " + name)
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, digest.ReplaceAllString(string(text), "sha256:"+artifact(modules[name])))
	}
	exit, got := gwrRender(t, "", append(args, "-o", "out", "--validation-dir", "check", "--wasm-dir", "./modules/")...)
	if exit != exitOK {
		t.Fatal(got)
	}
	if exit, got := gwrRender(t, "", append(args, "-o", "without", "--validation-dir", "without-check")...); exit != exitOK {
		t.Fatal(got)
	}
	if !maps.EqualFunc(readDir(t, "out"), readDir(t, "without"), bytes.Equal) {
		t.Error("--wasm-dir changes the bundle")
	}
	check, without := readDir(t, "check"), readDir(t, "without-check")
	if len(check) != len(without) || len(check) < 2 {
		t.Errorf("%d and %d check files", len(check), len(without))
	}
	filter := regexp.MustCompile(`(?s)\\"definition\\":\\"([a-z-]+)@.*?"filename": "modules/blobs/sha256/([0-9a-f]+)"`)
	for name, data := range check {
		filters := filter.FindAllSubmatch(data, -1)
		if len(filters) == 0 || len(filters) != bytes.Count(without[name], []byte(`"inline_bytes": `)) || bytes.Contains(data, []byte(`"inline_bytes": `)) {
			t.Errorf("%s names %d modules", name, len(filters))
		}
		for _, m := range filters {
			if want := modules[string(m[1])]; string(m[2]) != want {
				t.Errorf("%s: %s has the module %s, want %s", name, m[1], m[2], want)
			}
		}
	}

	module := put("the module")
	changed := put("before")
	write(t, "modules/blobs/sha256/"+changed, "after")
	absent := strings.Repeat("0", 64)
	const at = `platform/[a-z0-9./-]+:\d+:\d+`
	for _, c := range []struct{ name, hash, want string }{
		{"no artifact", absent, "the module named at " + at + " is not in --wasm-dir modules"},
		{"no layer", artifact(absent), "the module named at " + at + " is not in --wasm-dir modules"},
		{"another module", artifact(changed), "the module named at " + at + " has another digest in --wasm-dir modules"},
		{"two layers", artifact(module, module), "the artifact named at " + at + " is no Wasm module in --wasm-dir modules"},
	} {
		use(c.hash)
		exit, got := gwrRender(t, "", append(args, "-o", "x", "--validation-dir", "x-check", "--wasm-dir", "modules")...)
		if exit != exitUsage || !regexp.MustCompile("^gwr: "+c.want+"$").MatchString(got) {
			t.Errorf("%s: exit code %d, %s", c.name, exit, got)
		}
		if exists("x") || exists("x-check") {
			t.Errorf("%s: a directory is left", c.name)
		}
	}

	// A finding counts first, also one that needs the finished bundle.
	use(absent)
	gateway := "platform/gateways/main.yaml"
	text, err := os.ReadFile(gateway)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "gateway-agent:0.1.0") {
		t.Fatalf("%s names another agent", gateway)
	}
	write(t, gateway, strings.Replace(string(text), "gateway-agent:0.1.0", "gateway-agent:0.0.9", 1))
	exit, got = gwrRender(t, "", append(args, "-o", "x", "--validation-dir", "x-check", "--wasm-dir", "modules")...)
	if exit != exitFindings || !strings.Contains(got, " error BUNDLE_AGENT_VERSION ") || exists("x") || exists("x-check") {
		t.Errorf("exit code %d, %s", exit, got)
	}
}

// Whatever the inputs are: gwr render reports nothing that gwr validate does
// not report for the environment, prints no credential, and writes a bundle
// exactly if it reports no error.
func TestRenderOfEveryValidateCase(t *testing.T) {
	if testing.Short() {
		t.Skip("renders every bundle of every case")
	}
	names := regexp.MustCompile(`^gwr: --(gateway|bundle) is required: .* the (?:gateways|bundles) (.*)$`)
	rendered := 0
	for _, c := range goldenCases(t) {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.workDir())
			stdin, _ := c.optional(t, "stdin")
			inputs, now, piped := explainOptions(defaultInputs(t, ".", c.args(t)), c.args(t))
			_, _, envs := named(t, inputs, stdin)
			found := func(out string) (all []string) {
				var r findingsOf
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatal(err)
				}
				for _, f := range r.Findings {
					all = append(all, fmt.Sprintf("%s:%d:%d %s %s %s", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message))
				}
				return all
			}
			for _, env := range envs {
				_, report := gwrRun(t, stdin, slices.Concat([]string{"validate", "--format=json", now, "--env=" + env}, inputs)...)
				all := found(report)
				var visit func(target ...string)
				visit = func(target ...string) {
					dir := filepath.Join(t.TempDir(), "out")
					exit, out := gwrRun(t, stdin, slices.Concat([]string{"render", "--format=json", now, "--env=" + env, "-o", dir, "--validation-dir", dir + "-check"}, inputs, target)...)
					if exit == exitUsage {
						if m := names.FindStringSubmatch(out); m != nil {
							for _, name := range strings.Split(m[2], ", ") {
								visit(append(slices.Clip(target), "--"+m[1]+"="+name)...)
							}
						} else if out != "gwr: no Gateway is among the inputs, so there is nothing to render" {
							t.Errorf("%s %q: %s", env, target, out)
						}
						return
					}
					if (exit == exitOK) != exists(dir+"/bundle.json") || (exit == exitOK) != exists(dir+"-check") || exit != exitOK && exists(dir) {
						t.Errorf("%s %q: exit code %d, and -o exists: %t", env, target, exit, exists(dir))
					}
					if exit == exitOK {
						rendered++
					}
					if strings.Contains(credentialPath.ReplaceAllString(out, ""), leakMarker) && !strings.Contains(report, leakMarker) {
						t.Errorf("%s %q: prints a credential", env, target)
					}
					for _, f := range found(out) {
						if !piped && !slices.Contains(all, f) {
							t.Errorf("%s %q: gwr validate does not report %s", env, target, f)
						}
					}
				}
				visit()
			}
		})
	}
	if rendered < 100 {
		t.Errorf("only %d bundles were rendered", rendered)
	}
}

// exampleCase enters a copy of the repository of testdata/render/example, that
// of spec 001 with two gateways.
func exampleCase(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/example/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

// renderInto renders a bundle of the example in prod and returns its files.
func renderInto(t *testing.T, dir string, args ...string) map[string][]byte {
	t.Helper()
	if exit, got := gwrRender(t, "", slices.Concat([]string{"--env", "prod", "-o", dir}, args)...); exit != exitOK {
		t.Fatal(got)
	}
	return readDir(t, dir)
}

// differing returns the paths of the files that only one of two bundles has
// or that differ, sorted.
func differing(a, b map[string][]byte) []string {
	var out []string
	for path, data := range a {
		if other, ok := b[path]; !ok || !bytes.Equal(data, other) {
			out = append(out, path)
		}
	}
	for path := range b {
		if _, ok := a[path]; !ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// The names of files and directories mean nothing (spec 003, criterion 1).
func TestRenderFileNames(t *testing.T) {
	exampleCase(t)
	want := renderInto(t, "out", "--gateway", "main")
	join := func(to string, from ...string) {
		var all []string
		for _, dir := range from {
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") || strings.Contains(path, "/files/") {
					return err
				}
				text, err := os.ReadFile(path)
				all = append(all, string(text))
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		slices.Reverse(all)
		write(t, to, strings.Join(all, "\n---\n"))
	}
	join("p/x.yaml", "platform")
	join("g/one/two/x.yaml", "groups")
	if err := os.CopyFS("g/one/two/files", os.DirFS("groups/billing/files")); err != nil {
		t.Fatal(err)
	}
	exit, got := gwrRun(t, "", "render", "--now", goldenNow, "--platform", "p", "--source", "g", "--gateway", "main", "--env", "prod", "-o", "moved")
	if exit != exitOK {
		t.Fatal(got)
	}
	if d := differing(want, readDir(t, "moved")); len(want) == 0 || d != nil {
		t.Errorf("%q differ", d)
	}
}

// What a small change changes (spec 003, criterion 5; spec 011, criteria 20
// and 21).
func TestRenderSmallChanges(t *testing.T) {
	exampleCase(t)
	main := renderInto(t, "main", "--gateway", "main")
	finance := renderInto(t, "finance", "--gateway", "teams", "--bundle", "finance")
	sales := renderInto(t, "sales", "--gateway", "teams", "--bundle", "sales")

	if err := os.Remove("platform/gateways/teams.finance.yaml"); err != nil {
		t.Fatal(err)
	}
	if d := differing(finance, renderInto(t, "finance-2", "--gateway", "teams", "--bundle", "finance")); !slices.Equal(d, []string{"bundle.json", "envoy/lds.yaml"}) {
		t.Errorf("without its override, %q differ in finance", d)
	}
	if d := differing(sales, renderInto(t, "sales-2", "--gateway", "teams", "--bundle", "sales")); d != nil {
		t.Errorf("without the override for finance, %q differ in sales", d)
	}

	// A group has the same files in the bundle for everything and in its own.
	const gateway = "platform/gateways/main.yaml"
	whole, err := os.ReadFile(gateway)
	if err != nil {
		t.Fatal(err)
	}
	write(t, gateway, string(whole)+"  bundles: { finance: { groups: [billing] }, sales: { groups: [sales] } }\n")
	parts := []map[string][]byte{
		renderInto(t, "main-finance", "--gateway", "main", "--bundle", "finance"),
		renderInto(t, "main-sales", "--gateway", "main", "--bundle", "sales"),
	}
	write(t, gateway, string(whole))
	groups := 0
	for _, part := range parts {
		for path, data := range part {
			if strings.HasPrefix(path, "envoy/rds/") && path != "envoy/rds/gwr---ingress.yaml" || strings.HasPrefix(path, "files/") {
				groups++
				if !bytes.Equal(data, main[path]) {
					t.Errorf("%s differs between the bundles", path)
				}
			}
		}
	}
	if groups != 3 {
		t.Errorf("%d files of groups in the two bundles, want 3", groups)
	}

	const contract = "groups/billing/contracts/new.yaml"
	text := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec: { client: billing:billing-batch, api: billing:invoices, plan: gold }\n"
	write(t, contract, text)
	if d := differing(main, renderInto(t, "main-2", "--gateway", "main")); !slices.Equal(d, []string{"bundle.json", "envoy/rds/billing.yaml", "schedule/1/envoy/rds/billing.yaml"}) {
		t.Errorf("with a contract, %q differ", d)
	}
	write(t, contract, strings.Replace(text, "gold", "gold, expires: 2027-08-31", 1))
	dated := renderInto(t, "main-3", "--gateway", "main")
	if d := differing(main, dated); !slices.Equal(d, []string{"bundle.json", "envoy/rds/billing.yaml", "schedule/1/envoy/rds/billing.yaml", "schedule/2/envoy/rds/billing.yaml"}) {
		t.Errorf("with a contract that expires, %q differ", d)
	}
	later := renderInto(t, "sales-3", "--gateway", "teams", "--bundle", "sales")
	if d := differing(sales, later); !slices.Equal(d, []string{"bundle.json"}) || len(manifestOf(t, later).Schedule) != len(manifestOf(t, sales).Schedule)+1 {
		t.Errorf("with a contract that expires, %q differ in sales", d)
	}
}

func TestFinished(t *testing.T) {
	b := &render.Bundle{
		Files: map[string][]byte{"a": []byte("12"), "b": []byte("345")}, Watched: 7,
		Manifest: &bundle.Manifest{},
	}
	got := finished(b, "1.2.3")
	if want := (validate.Finished{Files: 2, Bytes: 5, Watched: 7, Needs: bundle.MinAgent(b.Manifest), Version: "1.2.3"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The files that Envoy watches at once are those of a slice, not those of the
// whole bundle.
func TestRenderSubscriptions(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/schedule/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	const gateway = "platform/gateways/main.yaml"
	text, err := os.ReadFile(gateway)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		most   int
		bundle string
		exit   int
		want   string
	}{
		{5, "billing", exitOK, ""},
		{4, "billing", exitFindings, "envoy.maxSubscriptions: too low for the 5 xDS files that Envoy reads (in prod/billing)\n"},
		{4, "sales", exitOK, ""},
	} {
		write(t, gateway, strings.Replace(string(text), "  envoy: { ", fmt.Sprintf("  envoy: { maxSubscriptions: %d, ", c.most), 1))
		out := fmt.Sprintf("out-%s-%d", c.bundle, c.most)
		exit, got := gwrRender(t, "", "--gateway", "main", "--bundle", c.bundle, "--env", "prod", "-o", out)
		if exit != c.exit || !strings.Contains(got, c.want) || strings.Contains(got, "RENDER_SUBSCRIPTIONS") != (c.want != "") {
			t.Errorf("%s with %d: exit code %d, got\n%s", c.bundle, c.most, exit, got)
		}
	}
}

// A file that a resource names and that cannot be read ends the run.
func TestRenderUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file without the right to read")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(renderRoot+"/example/repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	const group, specs = "groups/billing/group.yaml", "groups/billing/files/api-specs/invoices/1.4.2/"
	text, err := os.ReadFile(group)
	if err != nil {
		t.Fatal(err)
	}
	write(t, group, strings.Replace(string(text), "1.4.2/openapi.yaml", "1.4.2/openapi.json", 1))
	if err := errors.Join(os.Rename(specs+"openapi.yaml", specs+"openapi.json"), os.Chmod(specs+"openapi.json", 0)); err != nil {
		t.Fatal(err)
	}
	if exit, got := gwrRender(t, "", "--gateway", "main", "--env", "prod", "-o", "out"); exit != exitUsage || !strings.HasPrefix(got, "gwr: cannot read the file named at "+group) || exists("out") {
		t.Errorf("exit code %d, got %s", exit, got)
	}
}

// A directory in which nothing can be written ends the run with nothing left.
func TestRenderReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory without the right to write")
	}
	root, err := filepath.Abs(renderRoot)
	if err != nil {
		t.Fatal(err)
	}
	scopeCase(t)
	if err := os.Mkdir("ro", 0o555); err != nil {
		t.Fatal(err)
	}
	args := []string{"--gateway", "internal", "--env", "prod"}
	for want, dirs := range map[string][]string{
		"gwr: cannot write ro/x/envoy/cds.yaml: permission denied": {"-o", "ro/x", "--validation-dir", "check"},
		"gwr: cannot write ro/y/slice-0.yaml: permission denied":   {"-o", "out", "--validation-dir", "ro/y"},
	} {
		if exit, got := gwrRender(t, "", append(args, dirs...)...); exit != exitUsage || got != want {
			t.Errorf("exit code %d, got %s, want %s", exit, got, want)
		}
		if exists("out") || exists("check") {
			t.Errorf("%s: a directory is left", want)
		}
	}

	// A finding comes before a check file that cannot be written, and so does
	// a module that is missing, also if only a later slice needs it. Of
	// several files the first one is named.
	for _, c := range []struct {
		name string
		args []string
		edit func()
		want string
	}{
		{"agent-version", nil, func() {}, " error BUNDLE_AGENT_VERSION "},
		{"schedule", []string{"--bundle", "billing"}, func() {}, "gwr: cannot write ro/y/slice-0.yaml: permission denied"},
		{"wasm", []string{"--wasm-dir", "layout"}, func() { lateModule(t) }, " is not in --wasm-dir layout"},
	} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(root+"/"+c.name+"/repo")); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		if err := os.Mkdir("ro", 0o555); err != nil {
			t.Fatal(err)
		}
		c.edit()
		if _, got := gwrRender(t, "", append(c.args, "--env", "prod", "-o", "out", "--validation-dir", "ro/y")...); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s", c.name, got)
		}
	}
}

// lateModule changes the case wasm so that no slice but a later one uses
// acme-audit, and writes a layout with every module except that one.
func lateModule(t *testing.T) {
	t.Helper()
	put := func(content string) string {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		write(t, "layout/blobs/sha256/"+hash, content)
		return hash
	}
	write(t, "layout/oci-layout", `{"imageLayoutVersion":"1.0.0"}`)
	artifact := put(`{"layers":[{"mediaType":"application/wasm","digest":"sha256:` + put("a module") + `"}]}`)
	edit := func(path string, change func(string) string) {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		changed := change(string(text))
		if changed == string(text) {
			t.Fatalf("%s does not change", path)
		}
		write(t, path, changed)
	}
	for _, name := range []string{"acme-hmac", "acme-seal", "gwr-client-contract"} {
		edit("platform/policy-definitions/"+name+"/1.0.0.yaml", func(text string) string {
			return regexp.MustCompile(`sha256:[0-9a-f]{64}`).ReplaceAllString(text, "sha256:"+artifact)
		})
	}
	edit("groups/billing/group.yaml", func(text string) string {
		return regexp.MustCompile(`(?m)^ *- \{ ref: acme-audit@1 \}\n|, \{ ref: acme-audit@1 \}`).ReplaceAllString(text, "")
	})
	const head = "apiVersion: gatewright.org/v1alpha1\n"
	write(t, "platform/audit.yaml", head+"kind: PolicyBinding\nmetadata: { name: audit }\nspec: { selector: { gatewright.org/api: invoices }, reason: x, require: [{ ref: acme-audit@1 }] }\n---\n"+
		head+"kind: Exemption\nmetadata: { name: audit }\nspec: { ref: acme-audit, mode: skip, scope: { api: \"billing:invoices\" }, expires: 2027-07-31, reason: x }\n")
}
