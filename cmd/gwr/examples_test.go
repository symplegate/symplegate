package main

// The examples of the documentation site (spec 012). Each directory below
// site/examples is one example, which pages show with the shortcodes example
// and output:
//
//	commands.yaml  the commands of the example
//	<name>.txt     standard output followed by standard error of the
//	               command <name>
//	<file>         standard input of a command that names it in stdin
//	<directory>/   the configuration, e.g. platform/ and groups/
//
// Any other file at the top level of an example fails the test, and so does
// a file below that no validate command of the example reads: one outside
// its inputs, or below an input directory one whose name does not end in
// .yaml or .yml or whose path holds a name that starts with ".". A command
// with --group, --env or --changed-files checks only part of its inputs and
// does not count. An excerpt that passes no check belongs in the text of its
// page. A file or an output that holds {{< or {{% fails too, because Hugo
// would read a shortcode in it.
// commands.yaml lists the commands; name and args are required:
//
//	commands:
//	  - name: validate            # the output is in validate.txt
//	    args: [validate, --platform, platform/, --source, groups/]
//	    exit: 0                   # the exit code, default 0
//	    stdin: change.yaml        # standard input, e.g. for -f -
//	    in: render                # start in the files that render left
//
// An unknown key fails, and so does an argument that YAML reads as anything
// but a string, such as a date: Hugo might show it in another form. Every
// example with a directory has a command that runs gwr validate on all of
// it: one that exits with 0 or 1, does not ask for --help and names no
// --group, --env or --changed-files.
//
// Each run of a command starts in a fresh copy of its example, so a command
// that writes files, such as gwr render, leaves the example as it is. A
// command with in starts in a fresh copy of the files that an earlier
// command left, so that gwr bundle can pack what gwr render wrote. The
// earlier command has to name --now if it accepts it, because the files that
// it leaves would otherwise depend on the date.
//
// A command that accepts --now and names none runs twice, with --now
// 2027-01-01 and with --now 2030-12-31 behind its arguments. Both runs must
// give the same output and exit code, so a reader who runs the command on
// another day gets what the page shows. Otherwise the command has to name
// --now, and the page shows it.
//
// gwr push reaches a registry at registry.example.com in the process of the
// test. Each example that pushes starts with an empty registry, which its
// commands share in their order, and without a login of the user.
//
// A command fails if -run leaves out an earlier command that it needs: the
// one whose files it starts in, and for gwr push every earlier push.
//
// GWR_UPDATE_GOLDEN=1 writes the .txt files and removes those of commands
// that no longer exist. make site-data does not run this test.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/andreaseri/gatewright/internal/registry/registrytest"
)

const examplesRoot = "../../site/examples"

// exampleDates are the dates of the two runs of a command that names no
// --now.
var exampleDates = []string{"2027-01-01", "2030-12-31"}

const exampleUpdate = "GWR_UPDATE_GOLDEN=1 go test -run TestSiteExamples ./cmd/gwr writes the outputs; make site-data does not"

var exampleName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// exampleStdin is the form of a file for standard input: a name that the
// shortcode output can show without quotes.
var exampleStdin = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// exampleEntry is a command as commands.yaml holds it. The arguments are
// nodes, so that their YAML types can be checked.
type exampleEntry struct {
	Name  string      `yaml:"name"`
	Args  []yaml.Node `yaml:"args"`
	Exit  int         `yaml:"exit"`
	Stdin string      `yaml:"stdin"`
	In    string      `yaml:"in"`
}

// exampleCommand is a command of commands.yaml.
type exampleCommand struct {
	name  string
	args  []string
	exit  int
	stdin string
	in    string // the command in whose files this one starts, or ""
}

func TestSiteExamples(t *testing.T) {
	root, err := filepath.Abs(examplesRoot)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	examples := 0
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("%s is no directory: %s holds only examples", e.Name(), root)
			continue
		}
		examples++
		t.Run(e.Name(), func(t *testing.T) {
			testExample(t, filepath.Join(root, e.Name()))
		})
	}
	if examples == 0 {
		t.Fatalf("no examples in %s", root)
	}
}

func testExample(t *testing.T, dir string) {
	commands := readExampleCommands(t, dir)
	known := map[string]bool{"commands.yaml": true}
	validates := false
	for _, c := range commands {
		known[c.name+".txt"] = true
		if c.stdin != "" {
			known[c.stdin] = true
		}
		validates = validates || c.validates()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !validates && slices.ContainsFunc(entries, fs.DirEntry.IsDir) {
		t.Error("no command runs gwr validate on the whole configuration: one that exits with 0 or 1, " +
			"does not ask for --help and names no --group, --env or --changed-files")
	}
	for _, e := range entries {
		switch {
		case e.IsDir() || known[e.Name()]:
		case updateGolden && strings.HasSuffix(e.Name(), ".txt"):
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				t.Fatal(err)
			}
		default:
			t.Errorf("%s is neither commands.yaml nor the output or input of a command", e.Name())
		}
	}
	inputs := validateInputs(commands)
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if data, err := os.ReadFile(path); err != nil {
			return err
		} else if shortcode.Match(data) {
			t.Errorf("%s holds {{< or {{%%, which Hugo reads as a shortcode: the site cannot show it", rel)
		}
		if !strings.Contains(rel, "/") {
			return nil
		}
		if problem := readBy(inputs, rel); problem != "" {
			t.Errorf("%s %s, or show it as an excerpt in the text of the page", rel, problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(commands, func(c exampleCommand) bool { return c.args[0] == "push" }) {
		serveExampleRegistry(t)
	}
	// ran holds the commands that ran, and left the files that each command
	// left once it passed. -run can leave out a command.
	ran := map[string]bool{}
	left := map[string]string{}
	for i, c := range commands {
		work := t.TempDir()
		t.Run(c.name, func(t *testing.T) {
			ran[c.name] = true
			if problem := notRun(commands, i, ran); problem != "" {
				t.Fatalf("%s: run the whole example, -run 'TestSiteExamples/%s$'", problem, filepath.Base(dir))
			}
			from := dir
			if c.in != "" {
				if from = left[c.in]; from == "" {
					t.Fatalf("starts in the files that %s left, but %s failed", c.in, c.in)
				}
			}
			var got string
			var exit int
			if acceptsNow(c.args) && !namesNow(c.args) {
				got, exit = runExample(t, from, work, slices.Concat(c.args, []string{"--now", exampleDates[0]}), c.stdin)
				later, laterExit := runExample(t, from, t.TempDir(), slices.Concat(c.args, []string{"--now", exampleDates[1]}), c.stdin)
				if later != got || laterExit != exit {
					t.Fatalf("the output depends on the date: add --now to args, so that the page shows it.\n"+
						"With --now %s, exit code %d:\n%s\nWith --now %s, exit code %d:\n%s",
						exampleDates[0], exit, got, exampleDates[1], laterExit, later)
				}
			} else {
				got, exit = runExample(t, from, work, c.args, c.stdin)
			}
			if exit != c.exit {
				t.Errorf("exit code %d, want %d", exit, c.exit)
			}
			if shortcode.MatchString(got) {
				t.Errorf("the output holds {{< or {{%%, which Hugo reads as a shortcode: the site cannot show it")
			}
			compareExample(t, filepath.Join(dir, c.name+".txt"), got)
			if !t.Failed() {
				left[c.name] = work
			}
		})
	}
}

// notRun returns why command i of an example cannot run, because -run left
// out an earlier command that it needs, or "". It needs the command whose
// files it starts in, and gwr push needs every earlier push, because the
// registry holds what that one pushed.
func notRun(commands []exampleCommand, i int, ran map[string]bool) string {
	c := commands[i]
	if c.in != "" && !ran[c.in] {
		return fmt.Sprintf("starts in the files that %s left, but %s did not run", c.in, c.in)
	}
	if c.args[0] != "push" {
		return ""
	}
	for _, e := range commands[:i] {
		if e.args[0] == "push" && !ran[e.name] {
			return fmt.Sprintf("%s did not run, and the registry holds what it pushed", e.name)
		}
	}
	return ""
}

// chainProblem returns what is wrong with the in of the commands of an
// example, or "". A command starts in the files of an earlier one, and that
// one names --now if it accepts it, so that the files do not depend on the
// date.
func chainProblem(commands []exampleCommand) string {
	for i, c := range commands {
		if c.in == "" {
			continue
		}
		j := slices.IndexFunc(commands[:i], func(e exampleCommand) bool { return e.name == c.in })
		switch {
		case j < 0:
			return fmt.Sprintf("in of %s is %q: want the name of an earlier command", c.name, c.in)
		case acceptsNow(commands[j].args) && !namesNow(commands[j].args):
			return fmt.Sprintf("%s starts in the files that %s left, which depend on the date: add --now to the args of %s", c.name, c.in, c.in)
		}
	}
	return ""
}

// exampleRegistry is the host of the registry that gwr push reaches in the
// examples.
const exampleRegistry = "registry.example.com"

// serveExampleRegistry starts an empty registry at exampleRegistry for the
// commands of one example, in the process, and hides the login of the user.
func serveExampleRegistry(t *testing.T) {
	t.Helper()
	t.Setenv("DOCKER_CONFIG", filepath.Join(t.TempDir(), "none"))
	net := registrytest.NewNet(t)
	net.Serve(exampleRegistry+":443", net.Trusted, registrytest.New())
}

// readExampleCommands reads commands.yaml of an example and checks what it
// names.
func readExampleCommands(t *testing.T, dir string) []exampleCommand {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "commands.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Commands []exampleEntry `yaml:"commands"`
	}
	if err := yaml.Load(data, &file, yaml.WithKnownFields()); err != nil {
		t.Fatalf("commands.yaml: %v", err)
	}
	var commands []exampleCommand
	outputs := map[string]bool{}
	for i, c := range file.Commands {
		if !exampleName.MatchString(c.Name) {
			t.Fatalf("commands.yaml: command %d has the name %q: want lower-case letters, digits and hyphens", i+1, c.Name)
		}
		if outputs[c.Name+".txt"] {
			t.Fatalf("commands.yaml: two commands have the name %s", c.Name)
		}
		outputs[c.Name+".txt"] = true
		if len(c.Args) == 0 {
			t.Fatalf("commands.yaml: %s has no args", c.Name)
		}
		var args []string
		for _, a := range c.Args {
			if a.Kind != yaml.ScalarNode || a.ShortTag() != "!!str" {
				t.Fatalf("commands.yaml: line %d: YAML reads an argument of %s as %s, not as a string; quote it", a.Line, c.Name, a.ShortTag())
			}
			args = append(args, a.Value)
		}
		commands = append(commands, exampleCommand{c.Name, args, c.Exit, c.Stdin, c.In})
	}
	if problem := chainProblem(commands); problem != "" {
		t.Fatal("commands.yaml: " + problem)
	}
	for _, c := range commands {
		if c.stdin == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, c.stdin))
		switch {
		case !exampleStdin.MatchString(c.stdin) || c.stdin == "commands.yaml" || outputs[c.stdin]:
			t.Fatalf("commands.yaml: stdin of %s is %q: want a file at the top level, named with letters, digits, dots, "+
				"hyphens and underscores, that is neither commands.yaml nor an output", c.name, c.stdin)
		case err != nil || !info.Mode().IsRegular():
			t.Fatalf("commands.yaml: stdin of %s is %s, which is no file", c.name, c.stdin)
		}
	}
	return commands
}

// shortcode finds what Hugo reads as the start of a shortcode.
var shortcode = regexp.MustCompile(`\{\{[<%]`)

// validates reports whether a command checks all its inputs with gwr
// validate: it runs validate, does not ask for --help and is expected to
// exit with 0 or 1, not with 2 for a command line that gwr refuses. It names
// no --group, --env or --changed-files, which leave the files outside their
// scope unchecked.
func (c exampleCommand) validates() bool {
	return c.args[0] == "validate" && (c.exit == 0 || c.exit == 1) &&
		!slices.ContainsFunc(c.args, func(a string) bool {
			name, _, _ := strings.Cut(a, "=")
			return name == "-h" || name == "--help" || name == "--group" || name == "--env" || name == "--changed-files"
		})
}

// validateInputs returns the inputs that the validate commands of an
// example read: the values of --platform, --source without a group path in
// front, and -f other than standard input.
func validateInputs(commands []exampleCommand) []string {
	var inputs []string
	for _, c := range commands {
		if !c.validates() {
			continue
		}
		for i := 1; i < len(c.args); i++ {
			name, value, inline := strings.Cut(c.args[i], "=")
			if name != "--platform" && name != "--source" && name != "-f" && name != "--file" {
				continue
			}
			if !inline {
				if i+1 == len(c.args) {
					break
				}
				i++
				value = c.args[i]
			}
			if _, path, ok := strings.Cut(value, "="); ok && name == "--source" {
				value = path
			}
			if value != "-" {
				inputs = append(inputs, filepath.Clean(value))
			}
		}
	}
	return inputs
}

// readBy returns why gwr validate may not read a file of an example with
// these inputs, or "". gwr reads a file that an input names. Below an input
// directory it reads the files that end in .yaml or .yml, and skips every
// name that starts with ".". A file with another ending it reads only if a
// resource names it, which this test cannot tell. rel and the inputs are
// relative to the example.
func readBy(inputs []string, rel string) string {
	problem := "lies in no input of a validate command: name it in one"
	for _, in := range inputs {
		in = filepath.ToSlash(in)
		below, ok := strings.CutPrefix(rel, in+"/")
		switch {
		case rel == in:
			return ""
		case in == ".":
			below, ok = rel, true
		}
		if !ok {
			continue
		}
		if slices.ContainsFunc(strings.Split(below, "/"), func(s string) bool { return strings.HasPrefix(s, ".") }) {
			problem = "has a name in its path that starts with \".\", which gwr validate skips: rename it"
			continue
		}
		if !strings.HasSuffix(below, ".yaml") && !strings.HasSuffix(below, ".yml") {
			problem = "does not end in .yaml or .yml, so gwr validate may not read it: rename it"
			continue
		}
		return ""
	}
	return problem
}

// acceptsNow reports whether a command takes --now with these arguments.
// gwr explain --binding refuses it, because which APIs a binding matches
// does not depend on the date.
func acceptsNow(args []string) bool {
	cmd, _, err := newRootCommand().Find(args)
	if err != nil || cmd.Flags().Lookup("now") == nil {
		return false
	}
	return !slices.ContainsFunc(args, func(a string) bool {
		return a == "--binding" || strings.HasPrefix(a, "--binding=")
	})
}

func namesNow(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return a == "--now" || strings.HasPrefix(a, "--now=")
	})
}

// runExample copies the files of from into the empty directory work, runs
// gwr with args there and returns standard output followed by standard
// error, and the exit code.
func runExample(t *testing.T, from, work string, args []string, stdin string) (string, int) {
	t.Helper()
	if err := os.CopyFS(work, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	var in []byte
	if stdin != "" {
		var err error
		if in, err = os.ReadFile(stdin); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	exit := run(args, bytes.NewReader(in), &stdout, &stderr)
	return stdout.String() + stderr.String(), exit
}

func compareExample(t *testing.T, path, got string) {
	t.Helper()
	if updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v. %s", err, exampleUpdate)
	}
	if got != string(want) {
		t.Errorf("%s differs. %s.\ngot:\n%s\nwant:\n%s", filepath.Base(path), exampleUpdate, got, want)
	}
}

func TestExampleInputs(t *testing.T) {
	commands := []exampleCommand{
		{name: "validate", args: []string{"validate", "--platform", "platform/", "--source", "billing=teams/billing/", "--source=groups/sales", "-f", "-", "--file=change.yaml", "--strict"}},
		{name: "explain", args: []string{"explain", "billing:invoices", "--platform", "other/"}},
		{name: "usage", args: []string{"validate", "--platform", "refused/"}, exit: 2},
		{name: "help", args: []string{"validate", "--help", "--platform", "help/"}},
		{name: "group", args: []string{"validate", "--platform", "group/", "--group", "billing"}},
		{name: "env", args: []string{"validate", "--platform", "env/", "--env=prod"}},
		{name: "changed", args: []string{"validate", "--platform", "changed/", "--changed-files", "-"}},
	}
	want := []string{"platform", filepath.Join("teams", "billing"), filepath.Join("groups", "sales"), "change.yaml"}
	if got := validateInputs(commands); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExampleReads(t *testing.T) {
	inputs := []string{"platform", "groups", filepath.Join("teams", "billing.yaml"), filepath.Join("data", "ca.pem")}
	for _, tt := range []struct {
		rel  string
		read bool
	}{
		{"platform/environments/prod.yaml", true},
		{"groups/billing/group.yml", true},
		{"teams/billing.yaml", true},
		{"data/ca.pem", true},
		{"groups/billing/notes.md", false},
		{"groups/billing/group.yaml.bak", false},
		{"groups/billing/.draft.yaml", false},
		{"groups/.billing/group.yaml", false},
		{"teams/sales.yaml", false},
		{"other/group.yaml", false},
	} {
		if got := readBy(inputs, tt.rel) == ""; got != tt.read {
			t.Errorf("%s: read %v, want %v (%s)", tt.rel, got, tt.read, readBy(inputs, tt.rel))
		}
	}
}

func TestAcceptsNow(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{[]string{"validate", "--platform", "platform/"}, true},
		{[]string{"explain", "billing:invoices", "--env", "prod"}, true},
		{[]string{"explain", "--binding", "client-contract"}, false},
		{[]string{"explain", "--binding=client-contract"}, false},
		{[]string{"render", "--env", "prod", "-o", "out/"}, true},
		{[]string{"gateway", "list", "--platform", "platform/"}, false},
		{[]string{"schema", "export", "schemas/"}, false},
		{[]string{"help", "validate"}, false},
		{[]string{"bundle"}, false},
	} {
		if got := acceptsNow(tt.args); got != tt.want {
			t.Errorf("%q: got %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestChainProblem(t *testing.T) {
	render := exampleCommand{name: "render", args: []string{"render", "--env", "prod", "-o", "out/", "--now", "2027-01-01"}}
	undated := exampleCommand{name: "undated", args: []string{"render", "--env", "prod", "-o", "out/"}}
	list := exampleCommand{name: "list", args: []string{"gateway", "list", "--platform", "platform/"}}
	bundle := func(in string) exampleCommand {
		return exampleCommand{name: "bundle", args: []string{"bundle", "out/"}, in: in}
	}
	for _, tt := range []struct {
		name     string
		commands []exampleCommand
		want     string
	}{
		{"none", []exampleCommand{render, list}, ""},
		{"dated", []exampleCommand{render, bundle("render")}, ""},
		{"no --now accepted", []exampleCommand{list, bundle("list")}, ""},
		{"undated", []exampleCommand{undated, bundle("undated")}, "add --now to the args of undated"},
		{"later", []exampleCommand{bundle("render"), render}, `in of bundle is "render": want the name of an earlier command`},
		{"itself", []exampleCommand{bundle("bundle")}, `in of bundle is "bundle": want the name of an earlier command`},
		{"unknown", []exampleCommand{render, bundle("rendr")}, `in of bundle is "rendr"`},
	} {
		got := chainProblem(tt.commands)
		if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestNotRun(t *testing.T) {
	commands := []exampleCommand{
		{name: "render", args: []string{"render", "-o", "out/", "--now", "2027-01-01"}},
		{name: "bundle", args: []string{"bundle", "out/", "-o", "bundle/"}, in: "render"},
		{name: "push", args: []string{"push", "bundle/", "--to", "registry.example.com/a"}, in: "bundle"},
		{name: "list", args: []string{"gateway", "list", "--platform", "platform/"}},
		{name: "existing", args: []string{"push", "--existing", "prod-3f2c1ab9e0d4", "--to", "registry.example.com/a"}},
	}
	for _, tt := range []struct {
		i    int
		ran  []string
		want string
	}{
		{1, []string{"render", "bundle"}, ""},
		{1, []string{"bundle"}, "starts in the files that render left, but render did not run"},
		{2, []string{"push"}, "starts in the files that bundle left, but bundle did not run"},
		{3, []string{"list"}, ""},
		{4, []string{"render", "bundle", "push", "existing"}, ""},
		{4, []string{"existing"}, "push did not run, and the registry holds what it pushed"},
	} {
		ran := map[string]bool{}
		for _, name := range tt.ran {
			ran[name] = true
		}
		if got := notRun(commands, tt.i, ran); got != tt.want {
			t.Errorf("%s after %q: got %q, want %q", commands[tt.i].name, tt.ran, got, tt.want)
		}
	}
}
