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
// a file below that no validate command of the example reads: an excerpt
// that passes no check belongs in the text of its page.
// commands.yaml lists the commands; name and args are required:
//
//	commands:
//	  - name: validate            # the output is in validate.txt
//	    args: [validate, --platform, platform/, --source, groups/]
//	    exit: 0                   # the exit code, default 0
//	    stdin: change.yaml        # standard input, e.g. for -f -
//
// An unknown key fails, and so does an argument that YAML reads as anything
// but a string, such as a date: Hugo might show it in another form. Every
// example has a command that runs gwr validate.
//
// Each run of a command starts in a fresh copy of its example, so a command
// that writes files, such as gwr render, leaves the example as it is. A
// command that accepts --now and names none runs twice, with --now
// 2027-01-01 and with --now 2030-12-31 behind its arguments. Both runs must
// give the same output and exit code, so a reader who runs the command on
// another day gets what the page shows. Otherwise the command has to name
// --now, and the page shows it.
//
// GWR_UPDATE_GOLDEN=1 writes the .txt files and removes those of commands
// that no longer exist. make site-data does not run this test.

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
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
}

// exampleCommand is a command of commands.yaml.
type exampleCommand struct {
	name  string
	args  []string
	exit  int
	stdin string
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
		validates = validates || c.args[0] == "validate"
	}
	if !validates {
		t.Error("no command runs gwr validate")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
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
		if err != nil || !strings.Contains(filepath.ToSlash(rel), "/") {
			return err
		}
		if !slices.ContainsFunc(inputs, func(in string) bool {
			return in == "." || rel == in || strings.HasPrefix(rel, in+string(filepath.Separator))
		}) {
			t.Errorf("%s lies in no input of a validate command: name it in one, or show it as an excerpt in the text of the page", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			var got string
			var exit int
			if acceptsNow(c.args) && !namesNow(c.args) {
				got, exit = runExample(t, dir, slices.Concat(c.args, []string{"--now", exampleDates[0]}), c.stdin)
				later, laterExit := runExample(t, dir, slices.Concat(c.args, []string{"--now", exampleDates[1]}), c.stdin)
				if later != got || laterExit != exit {
					t.Fatalf("the output depends on the date: add --now to args, so that the page shows it.\n"+
						"With --now %s, exit code %d:\n%s\nWith --now %s, exit code %d:\n%s",
						exampleDates[0], exit, got, exampleDates[1], laterExit, later)
				}
			} else {
				got, exit = runExample(t, dir, c.args, c.stdin)
			}
			if exit != c.exit {
				t.Errorf("exit code %d, want %d", exit, c.exit)
			}
			compareExample(t, filepath.Join(dir, c.name+".txt"), got)
		})
	}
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
		commands = append(commands, exampleCommand{c.Name, args, c.Exit, c.Stdin})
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

// validateInputs returns the inputs that the validate commands of an
// example read: the values of --platform, --source without a group path in
// front, and -f other than standard input.
func validateInputs(commands []exampleCommand) []string {
	var inputs []string
	for _, c := range commands {
		if c.args[0] != "validate" {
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

// runExample runs gwr with args in a fresh copy of an example and returns
// standard output followed by standard error, and the exit code.
func runExample(t *testing.T, dir string, args []string, stdin string) (string, int) {
	t.Helper()
	work := t.TempDir()
	if err := os.CopyFS(work, os.DirFS(dir)); err != nil {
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
		{name: "validate", args: []string{"validate", "--platform", "platform/", "--source", "billing=teams/billing/", "--source=groups/sales", "-f", "-", "--file=change.yaml", "--group", "billing"}},
		{name: "explain", args: []string{"explain", "billing:invoices", "--platform", "other/"}},
	}
	want := []string{"platform", filepath.Join("teams", "billing"), filepath.Join("groups", "sales"), "change.yaml"}
	if got := validateInputs(commands); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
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
