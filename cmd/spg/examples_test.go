package main

// The examples of the documentation site (spec 012). Each directory below
// site/examples is one example, which pages show with the shortcodes
// example, output, written and change:
//
//	commands.yaml  the commands of the example
//	<name>.txt     standard output followed by standard error of the
//	               command <name>
//	<name>.<base>  the file that the command <name> wrote and names in
//	               files, by its last name <base>
//	<file>         standard input of a command that names it in stdin, or
//	               a file that a command puts in place with change
//	<directory>/   the configuration, e.g. platform/ and groups/
//
// Any other file at the top level of an example fails the test, and so does
// a file below that no validate command of the example reads: one outside
// its inputs, or below an input directory one whose name does not end in
// .yaml or .yml or whose path holds a name that starts with ".". A command
// with --group, --env or --changed-files checks only part of its inputs and
// does not count. Nor does one with in or change, which reads other files in
// place of those of the example. A change that puts a file where spg
// validate reads needs a validate command with the same change. An excerpt that passes no check belongs in the text of its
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
//	    files: [push-receipt.json] # compare a file that it writes
//	    change:                   # put new.yaml in place before it runs
//	      groups/billing/group.prod.yaml: new.yaml
//	    sign: bundle/             # sign the bundle of this layout first
//
// An unknown key fails, and so does an argument that YAML reads as anything
// but a string, such as a date: Hugo might show it in another form. Every
// example with a directory has a command that runs spg validate on all of
// it: one that exits with 0 or 1, does not ask for --help, names no
// --group, --env or --changed-files, and has no in or change.
//
// Each run of a command starts in a fresh copy of its example, so a command
// that writes files, such as spg render, leaves the example as it is. A
// command with in starts in a fresh copy of the files that an earlier
// command left, so that spg bundle can pack what spg render wrote. The
// earlier command has to name --now if it accepts it, because the files that
// it leaves would otherwise depend on the date.
//
// A command that accepts --now and names none runs twice, with --now
// 2027-01-01 and with --now 2030-12-31 behind its arguments. Both runs must
// give the same output and exit code, so a reader who runs the command on
// another day gets what the page shows. Otherwise the command has to name
// --now, and the page shows it.
//
// spg push reaches a registry at registry.example.com in the process of the
// test. Each example that pushes starts with an empty registry, which its
// commands share in their order, and without a login of the user.
//
// A command fails if -run leaves out an earlier command that it needs: the
// one whose files it starts in, and for spg push every earlier push.
//
// files names the files that a command leaves, by their paths in its
// directory, and the test compares each one with <name>.<base>. The command
// has to name --now if it accepts it, and it has to write each file: one
// that is as it was before the run fails. The test writes a JSON file indented
// by two spaces, because spg writes some on one line. A time in a file such
// as 2027-01-15T10:42:07Z becomes exampleRunTime if it falls within the
// run, so that the file does not depend on the hour of the test. The
// shortcode written shows the file.
//
// change puts files of the example in place before the command runs, in its
// fresh copy: a page shows what a change does without a second copy of the
// configuration. Each key is a path in that copy, each value a file at the
// top level of the example. A command with in can name a change too. The
// shortcode change shows the file in its place.
//
// sign names an OCI layout in the directory of an spg push command, such as
// bundle/ that spg bundle wrote. Before the command runs, the test signs the
// bundle of the layout in the registry of --to, as cosign sign does, with the
// key in testdata/examples-signing-key.pem. The environment of the example
// names its public key, so that spg push --existing finds a valid signature.
//
// Two keys can stand at the top of commands.yaml, next to commands:
//
//	source: examples/policies   # a directory of the repository
//	recorded: [trial/]          # directories that another test writes
//
// source is copied into each fresh copy of the example, before the files of
// the example, so that its commands read files that lie outside site/, as
// the pages of spec 019 show them. The copy leaves out what the .gitignore
// at the top of source names, in the form /<glob>, because a build leaves
// large files there. recorded names directories of the example whose files
// another test writes, such as the answers that the trial of spec 019
// records. This test neither refuses nor deletes them, and they count as
// read.
//
// SPG_UPDATE_GOLDEN=1 writes the .txt files and those of files, and removes
// the .txt files of commands that no longer exist. make site-data does not
// run this test.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/symplegate/symplegate/internal/bundle/sign/signtest"
	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

const examplesRoot = "../../site/examples"

// exampleDates are the dates of the two runs of a command that names no
// --now.
var exampleDates = []string{"2027-01-01", "2030-12-31"}

const exampleUpdate = "SPG_UPDATE_GOLDEN=1 go test -run TestSiteExamples ./cmd/spg writes the outputs; make site-data does not"

var exampleName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// exampleStdin is the form of a file for standard input or a change: a name
// that the shortcode output can show without quotes.
var exampleStdin = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// exampleRunTime stands for a time of the run in a file that a command
// writes: 10:42:07 UTC on the reference date of most examples.
const exampleRunTime = "2027-01-15T10:42:07Z"

// exampleTime finds a time as spg writes it into a file.
var exampleTime = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z\b`)

// exampleEntry is a command as commands.yaml holds it. The arguments are
// nodes, so that their YAML types can be checked.
type exampleEntry struct {
	Name   string            `yaml:"name"`
	Args   []yaml.Node       `yaml:"args"`
	Exit   int               `yaml:"exit"`
	Stdin  string            `yaml:"stdin"`
	In     string            `yaml:"in"`
	Files  []string          `yaml:"files"`
	Change map[string]string `yaml:"change"`
	Sign   string            `yaml:"sign"`
}

// exampleCommand is a command of commands.yaml.
type exampleCommand struct {
	name   string
	args   []string
	exit   int
	stdin  string
	in     string            // the command in whose files this one starts, or ""
	files  []string          // the files that it writes and the test compares
	change map[string]string // path in the copy -> file of the example
	sign   string            // the layout whose bundle the test signs first, or ""
}

// exampleSetup holds the keys at the top of commands.yaml besides commands.
type exampleSetup struct {
	source   string   // a directory of the repository, relative to its root, or ""
	recorded []string // directories of the example that another test writes, with a final /
}

// recordedBy reports whether rel, relative to the example, lies below a
// directory of recorded.
func (s exampleSetup) recordedBy(rel string) bool {
	return slices.ContainsFunc(s.recorded, func(d string) bool { return strings.HasPrefix(rel, d) })
}

// fileOutput is the name of the file that holds the file path that command
// name writes.
func fileOutput(name, file string) string {
	return name + "." + path.Base(file)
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
	setup, commands := readExampleFile(t, dir)
	known := map[string]bool{"commands.yaml": true}
	validates := false
	for _, c := range commands {
		known[c.name+".txt"] = true
		if c.stdin != "" {
			known[c.stdin] = true
		}
		for _, f := range c.files {
			known[fileOutput(c.name, f)] = true
		}
		for _, source := range c.change {
			known[source] = true
		}
		validates = validates || c.validates()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !validates && slices.ContainsFunc(entries, fs.DirEntry.IsDir) {
		t.Error("no command runs spg validate on the whole configuration: one that exits with 0 or 1, " +
			"does not ask for --help, names no --group, --env or --changed-files, and has no in or change")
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
	for _, c := range commands {
		if problem := changeProblem(commands, c, inputs); problem != "" {
			t.Error(problem)
		}
	}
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
		if !strings.Contains(rel, "/") || setup.recordedBy(rel) {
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
	var registry *registrytest.Registry
	if slices.ContainsFunc(commands, func(c exampleCommand) bool { return c.args[0] == "push" }) {
		registry = serveExampleRegistry(t)
	}
	// key signs bundles. The commands change the directory, so it is read here.
	var key []byte
	if slices.ContainsFunc(commands, func(c exampleCommand) bool { return c.sign != "" }) {
		if key, err = os.ReadFile(exampleSigningKey); err != nil {
			t.Fatal(err)
		}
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
			if c.sign != "" {
				signExample(t, registry, key, from, c)
			}
			// before holds what each file of files holds before the run.
			before := map[string][]byte{}
			for _, f := range c.files {
				source := filepath.Join(from, filepath.FromSlash(f))
				if s, ok := c.change[f]; ok {
					source = filepath.Join(dir, s)
				}
				if data, err := os.ReadFile(source); err == nil {
					before[f] = data
				}
			}
			var got string
			var exit int
			start := time.Now().UTC().Truncate(time.Second)
			if acceptsNow(c.args) && !namesNow(c.args) {
				got, exit = runExample(t, dir, from, work, setup, c, slices.Concat(c.args, []string{"--now", exampleDates[0]}))
				later, laterExit := runExample(t, dir, from, t.TempDir(), setup, c, slices.Concat(c.args, []string{"--now", exampleDates[1]}))
				if later != got || laterExit != exit {
					t.Fatalf("the output depends on the date: add --now to args, so that the page shows it.\n"+
						"With --now %s, exit code %d:\n%s\nWith --now %s, exit code %d:\n%s",
						exampleDates[0], exit, got, exampleDates[1], laterExit, later)
				}
			} else {
				got, exit = runExample(t, dir, from, work, setup, c, c.args)
			}
			end := time.Now().UTC()
			if exit != c.exit {
				t.Errorf("exit code %d, want %d", exit, c.exit)
			}
			if shortcode.MatchString(got) {
				t.Errorf("the output holds {{< or {{%%, which Hugo reads as a shortcode: the site cannot show it")
			}
			compareExample(t, filepath.Join(dir, c.name+".txt"), got)
			for _, f := range c.files {
				data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(f)))
				if err != nil {
					t.Errorf("files: %s wrote no file %s: %v", c.name, f, err)
					continue
				}
				if was, ok := before[f]; ok && bytes.Equal(was, data) {
					t.Errorf("files: %s did not write %s, which is as it was before the run", c.name, f)
					continue
				}
				written, err := exampleFile(f, data, start, end)
				if err != nil {
					t.Errorf("files: %s: %v", f, err)
					continue
				}
				if shortcode.MatchString(written) {
					t.Errorf("%s holds {{< or {{%%, which Hugo reads as a shortcode: the site cannot show it", f)
				}
				compareExample(t, filepath.Join(dir, fileOutput(c.name, f)), written)
			}
			if !t.Failed() {
				left[c.name] = work
			}
		})
	}
}

// notRun returns why command i of an example cannot run, because -run left
// out an earlier command that it needs, or "". It needs the command whose
// files it starts in, and spg push needs every earlier push, because the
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

// exampleRegistry is the host of the registry that spg push reaches in the
// examples.
const exampleRegistry = "registry.example.com"

// serveExampleRegistry starts an empty registry at exampleRegistry for the
// commands of one example, in the process, and hides the login of the user.
func serveExampleRegistry(t *testing.T) *registrytest.Registry {
	t.Helper()
	t.Setenv("DOCKER_CONFIG", filepath.Join(t.TempDir(), "none"))
	net := registrytest.NewNet(t)
	registry := registrytest.New()
	net.Serve(exampleRegistry+":443", net.Trusted, registry)
	return registry
}

// exampleSigningKey is the key with which the examples sign bundles.
const exampleSigningKey = "testdata/examples-signing-key.pem"

// signExample signs the bundle of the layout c.sign in the directory from
// with key, in the repository that --to of c names, as cosign sign does: a
// Sigstore bundle as a manifest whose subject is the bundle.
func signExample(t *testing.T, registry *registrytest.Registry, key []byte, from string, c exampleCommand) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(c.sign), "index.json"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	var index struct {
		Manifests []struct {
			Digest string `json:"digest"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(data, &index); err != nil || len(index.Manifests) != 1 {
		t.Fatalf("sign: %s holds no layout with one bundle: %v", c.sign, err)
	}
	digest := index.Manifests[0].Digest
	repository := strings.TrimPrefix(c.to(), exampleRegistry+"/")
	signature := signtest.ParseKey(t, key).Sign(t, digest)
	registry.PutBlob(repository, []byte(signature))
	registry.Put(repository, "", "application/vnd.oci.image.manifest.v1+json", []byte(signtest.Manifest(digest, signature, "")))
}

// to returns the value of --to of a command, or "".
func (c exampleCommand) to() string {
	for i, a := range c.args {
		if value, ok := strings.CutPrefix(a, "--to="); ok {
			return value
		}
		if a == "--to" && i+1 < len(c.args) {
			return c.args[i+1]
		}
	}
	return ""
}

// readExampleCommands reads commands.yaml of an example and checks what it
// names.
func readExampleCommands(t *testing.T, dir string) []exampleCommand {
	t.Helper()
	_, commands := readExampleFile(t, dir)
	return commands
}

// readExampleFile reads commands.yaml of the example dir, with its keys
// source and recorded.
func readExampleFile(t *testing.T, dir string) (exampleSetup, []exampleCommand) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "commands.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Source   string         `yaml:"source"`
		Recorded []string       `yaml:"recorded"`
		Commands []exampleEntry `yaml:"commands"`
	}
	if err := yaml.Load(data, &file, yaml.WithKnownFields()); err != nil {
		t.Fatalf("commands.yaml: %v", err)
	}
	setup := exampleSetup{source: file.Source, recorded: file.Recorded}
	if setup.source != "" {
		if !fs.ValidPath(setup.source) || setup.source == "." {
			t.Fatalf("commands.yaml: source is %q: want a directory of the repository, relative to its root, with /", setup.source)
		}
		if info, err := os.Stat(filepath.Join(exampleRepository(dir), filepath.FromSlash(setup.source))); err != nil || !info.IsDir() {
			t.Fatalf("commands.yaml: source %s is no directory of the repository", setup.source)
		}
	}
	for _, d := range setup.recorded {
		name, ok := strings.CutSuffix(d, "/")
		if !ok || !fs.ValidPath(name) || name == "." {
			t.Fatalf("commands.yaml: recorded holds %q: want a directory of the example, with a final /", d)
		}
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil || !info.IsDir() {
			t.Fatalf("commands.yaml: recorded %s is no directory of the example", d)
		}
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
		for _, f := range c.Files {
			switch {
			case !fs.ValidPath(f) || f == ".":
				t.Fatalf("commands.yaml: files of %s holds %q: want a path below the directory of the command, with /", c.Name, f)
			case fileOutput(c.Name, f) == "commands.yaml":
				t.Fatalf("commands.yaml: files of %s holds %q, whose output would be commands.yaml", c.Name, f)
			case outputs[fileOutput(c.Name, f)]:
				t.Fatalf("commands.yaml: files of %s holds two files with the name %s", c.Name, path.Base(f))
			}
			outputs[fileOutput(c.Name, f)] = true
		}
		for target := range c.Change {
			if !fs.ValidPath(target) || target == "." {
				t.Fatalf("commands.yaml: change of %s has the key %q: want a path below the directory of the command, with /", c.Name, target)
			}
		}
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
		commands = append(commands, exampleCommand{
			name: c.Name, args: args, exit: c.Exit, stdin: c.Stdin, in: c.In, files: c.Files, change: c.Change, sign: c.Sign,
		})
	}
	if problem := chainProblem(commands); problem != "" {
		t.Fatal("commands.yaml: " + problem)
	}
	for _, c := range commands {
		if c.sign != "" && (c.args[0] != "push" || !strings.HasPrefix(c.to(), exampleRegistry+"/") || !fs.ValidPath(strings.TrimSuffix(c.sign, "/"))) {
			t.Fatalf("commands.yaml: %s has sign %q: want an spg push to %s and the path of a layout in its directory", c.name, c.sign, exampleRegistry)
		}
		if len(c.files) > 0 && acceptsNow(c.args) && !namesNow(c.args) {
			t.Fatalf("commands.yaml: the files that %s writes depend on the date: add --now to its args", c.name)
		}
		if c.stdin != "" {
			checkInputFile(t, dir, "stdin of "+c.name, c.stdin, outputs)
		}
		for _, target := range slices.Sorted(maps.Keys(c.change)) {
			checkInputFile(t, dir, fmt.Sprintf("change of %s for %s", c.name, target), c.change[target], outputs)
		}
	}
	return setup, commands
}

// exampleRepository is the root of the repository that holds the example dir,
// which lies in site/examples.
func exampleRepository(dir string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(dir)))
}

// checkInputFile fails the test unless name is a file at the top level of
// the example dir that no command writes, for standard input or a change.
func checkInputFile(t *testing.T, dir, what, name string, outputs map[string]bool) {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, name))
	switch {
	case !exampleStdin.MatchString(name) || name == "commands.yaml" || outputs[name]:
		t.Fatalf("commands.yaml: %s is %q: want a file at the top level, named with letters, digits, dots, "+
			"hyphens and underscores, that is neither commands.yaml nor an output", what, name)
	case err != nil || !info.Mode().IsRegular():
		t.Fatalf("commands.yaml: %s is %s, which is no file", what, name)
	}
}

// shortcode finds what Hugo reads as the start of a shortcode.
var shortcode = regexp.MustCompile(`\{\{[<%]`)

// checks reports whether a command checks all the inputs that it names
// with spg validate: it runs validate, does not ask for --help and is
// expected to exit with 0 or 1, not with 2 for a command line that spg
// refuses. It names no --group, --env or --changed-files, which leave the
// files outside their scope unchecked.
func (c exampleCommand) checks() bool {
	return c.args[0] == "validate" && (c.exit == 0 || c.exit == 1) &&
		!slices.ContainsFunc(c.args, func(a string) bool {
			name, _, _ := strings.Cut(a, "=")
			return name == "-h" || name == "--help" || name == "--group" || name == "--env" || name == "--changed-files"
		})
}

// validates reports whether a command checks all its inputs as the example
// holds them. It has no in or change, with which it would read other files.
func (c exampleCommand) validates() bool {
	return c.checks() && c.in == "" && len(c.change) == 0
}

// changeProblem returns why a change of c is not checked, or "". A change
// that puts a file where the validate commands of the example read, in
// their inputs, needs a command that checks it there: one with the same
// change, no in, and the target in its inputs.
func changeProblem(commands []exampleCommand, c exampleCommand, inputs []string) string {
	for _, target := range slices.Sorted(maps.Keys(c.change)) {
		source := c.change[target]
		if readBy(inputs, target) != "" {
			continue
		}
		if !slices.ContainsFunc(commands, func(v exampleCommand) bool {
			return v.checks() && v.in == "" && v.change[target] == source && readBy(commandInputs(v), target) == ""
		}) {
			return fmt.Sprintf("change of %s puts %s at %s, where spg validate reads: add a validate command with this change", c.name, source, target)
		}
	}
	return ""
}

// validateInputs returns the inputs that the validate commands of an
// example read, as validates counts them.
func validateInputs(commands []exampleCommand) []string {
	var inputs []string
	for _, c := range commands {
		if c.validates() {
			inputs = append(inputs, commandInputs(c)...)
		}
	}
	return inputs
}

// commandInputs returns the inputs that a command names: the values of
// --platform, --source without a group path in front, and -f other than
// standard input.
func commandInputs(c exampleCommand) []string {
	var inputs []string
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
	return inputs
}

// readBy returns why spg validate may not read a file of an example with
// these inputs, or "". spg reads a file that an input names. Below an input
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
			problem = "has a name in its path that starts with \".\", which spg validate skips: rename it"
			continue
		}
		if !strings.HasSuffix(below, ".yaml") && !strings.HasSuffix(below, ".yml") {
			problem = "does not end in .yaml or .yml, so spg validate may not read it: rename it"
			continue
		}
		return ""
	}
	return problem
}

// acceptsNow reports whether a command takes --now with these arguments.
// spg explain --binding refuses it, because which APIs a binding matches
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

// runExample copies the files of from into the empty directory work, puts
// the files of the change of c from the example dir in place, runs spg with
// args there and returns standard output followed by standard error, and the
// exit code.
func runExample(t *testing.T, dir, from, work string, setup exampleSetup, c exampleCommand, args []string) (string, int) {
	t.Helper()
	// The files that an earlier command left hold the source already.
	if setup.source != "" && from == dir {
		copySource(t, filepath.Join(exampleRepository(dir), filepath.FromSlash(setup.source)), work)
	}
	if err := os.CopyFS(work, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	for _, target := range slices.Sorted(maps.Keys(c.change)) {
		data, err := os.ReadFile(filepath.Join(dir, c.change[target]))
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(work, filepath.FromSlash(target))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, data, 0o644); err != nil {
			t.Fatalf("change: %s: %v", target, err)
		}
	}
	t.Chdir(work)
	var in []byte
	if c.stdin != "" {
		var err error
		if in, err = os.ReadFile(c.stdin); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	exit := run(args, bytes.NewReader(in), &stdout, &stderr)
	return stdout.String() + stderr.String(), exit
}

// copySource copies the directory source into work, without what its
// .gitignore names. The file may hold comments, empty lines and patterns of
// the form /<glob>, which match a path below source; any other form fails,
// because the copy would not know what to leave out.
func copySource(t *testing.T, source, work string) {
	t.Helper()
	var ignored []string
	if data, err := os.ReadFile(filepath.Join(source, ".gitignore")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			glob, ok := strings.CutPrefix(line, "/")
			if _, err := path.Match(glob, ""); !ok || err != nil || strings.ContainsAny(glob, "!\\") {
				t.Fatalf("%s/.gitignore: %q: the copy of the source knows only patterns of the form /<glob>", source, line)
			}
			ignored = append(ignored, glob)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	err := filepath.WalkDir(source, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if slices.ContainsFunc(ignored, func(glob string) bool { ok, _ := path.Match(glob, rel); return ok }) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		to := filepath.Join(work, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// exampleFile returns a file that a command wrote in the form that the test
// compares: a JSON file indented by two spaces, and every time between start
// and end as exampleRunTime.
func exampleFile(name string, data []byte, start, end time.Time) (string, error) {
	if strings.HasSuffix(name, ".json") {
		var indented bytes.Buffer
		if err := json.Indent(&indented, data, "", "  "); err != nil {
			return "", fmt.Errorf("no JSON: %w", err)
		}
		data = append(bytes.TrimRight(indented.Bytes(), "\n"), '\n')
	}
	return exampleTime.ReplaceAllStringFunc(string(data), func(s string) string {
		at, err := time.Parse(time.RFC3339, s)
		if err != nil || at.Before(start) || at.After(end) {
			return s
		}
		return exampleRunTime
	}), nil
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
		{name: "chained", args: []string{"validate", "--platform", "chained/"}, in: "explain"},
		{name: "swapped", args: []string{"validate", "--platform", "swapped/"}, change: map[string]string{"swapped/a.yaml": "a.yaml"}},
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
		{[]string{"schema", "export", "-o", "schemas/"}, false},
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

func TestExampleFile(t *testing.T) {
	start := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	end := start.Add(2*time.Second + 300*time.Millisecond)
	for _, tt := range []struct{ name, data, want string }{
		{"push-receipt.json", `{"pushedAt":"2026-12-29T09:00:01Z","referenceTime":"2027-01-15T00:00:00Z","tags":["prod"]}`,
			"{\n  \"pushedAt\": \"2027-01-15T10:42:07Z\",\n  \"referenceTime\": \"2027-01-15T00:00:00Z\",\n  \"tags\": [\n    \"prod\"\n  ]\n}\n"},
		{"indented.json", "{\n    \"a\": 1\n}\n\n", "{\n  \"a\": 1\n}\n"},
		{"start.yaml", "at: 2026-12-29T09:00:00Z\n", "at: 2027-01-15T10:42:07Z\n"},
		{"end.yaml", "at: 2026-12-29T09:00:02Z\n", "at: 2027-01-15T10:42:07Z\n"},
		{"before.yaml", "at: 2026-12-29T08:59:59Z\n", "at: 2026-12-29T08:59:59Z\n"},
		{"after.yaml", "at: 2026-12-29T09:00:03Z\n", "at: 2026-12-29T09:00:03Z\n"},
		{"offset.yaml", "at: 2026-12-29T09:00:01+01:00\n", "at: 2026-12-29T09:00:01+01:00\n"},
	} {
		got, err := exampleFile(tt.name, []byte(tt.data), start, end)
		if err != nil || got != tt.want {
			t.Errorf("%s: got %q, %v, want %q", tt.name, got, err, tt.want)
		}
	}
	if _, err := exampleFile("broken.json", []byte("{"), start, end); err == nil {
		t.Error("broken.json: no error")
	}
}

func TestChangeProblem(t *testing.T) {
	change := map[string]string{"groups/billing/group.prod.yaml": "next.yaml"}
	validate := exampleCommand{name: "validate", args: []string{"validate", "--platform", "platform/", "--source", "groups/"}}
	next := exampleCommand{name: "validate-next", args: validate.args, change: change}
	render := exampleCommand{name: "render-next", args: []string{"render", "--platform", "platform/", "--source", "groups/", "-o", "out/"}, change: change}
	other := exampleCommand{name: "validate-other", args: validate.args, change: map[string]string{"groups/billing/group.prod.yaml": "other.yaml"}}
	chained := exampleCommand{name: "validate-chained", args: validate.args, change: change, in: "validate"}
	narrow := exampleCommand{name: "validate-narrow", args: []string{"validate", "--platform", "platform/"}, change: change}
	unlisted := exampleCommand{name: "bundle", args: []string{"bundle", "out/"}, change: map[string]string{"out/.DS_Store": "ds-store"}}
	for _, tt := range []struct {
		name     string
		commands []exampleCommand
		c        exampleCommand
		want     string
	}{
		{"checked", []exampleCommand{validate, next, render}, render, ""},
		{"by itself", []exampleCommand{validate, next}, next, ""},
		{"unchecked", []exampleCommand{validate, render}, render, "change of render-next puts next.yaml at groups/billing/group.prod.yaml, where spg validate reads"},
		{"other source", []exampleCommand{validate, other, render}, render, "add a validate command with this change"},
		{"chained", []exampleCommand{validate, chained, render}, render, "add a validate command with this change"},
		{"not in its inputs", []exampleCommand{validate, narrow, render}, render, "add a validate command with this change"},
		{"where spg validate does not read", []exampleCommand{validate, unlisted}, unlisted, ""},
	} {
		got := changeProblem(tt.commands, tt.c, validateInputs(tt.commands))
		if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestExampleTo(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"push", "bundle/", "--to", "registry.example.com/a"}, "registry.example.com/a"},
		{[]string{"push", "--to=registry.example.com/b", "bundle/"}, "registry.example.com/b"},
		{[]string{"push", "bundle/", "--to"}, ""},
		{[]string{"push", "bundle/"}, ""},
	} {
		if got := (exampleCommand{args: tt.args}).to(); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.args, got, tt.want)
		}
	}
}

// TestExampleSigningKey checks that each example that signs names the public
// key of exampleSigningKey in the environment prod, the signer that its pages
// call config-pipeline-prod.
func TestExampleSigningKey(t *testing.T) {
	data, err := os.ReadFile(exampleSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	public := signtest.ParseKey(t, data).Public(t)
	entries, err := os.ReadDir(examplesRoot)
	if err != nil {
		t.Fatal(err)
	}
	signing := 0
	for _, e := range entries {
		dir := filepath.Join(examplesRoot, e.Name())
		if !e.IsDir() || !slices.ContainsFunc(readExampleCommands(t, dir), func(c exampleCommand) bool { return c.sign != "" }) {
			continue
		}
		signing++
		env, err := os.ReadFile(filepath.Join(dir, "platform", "environments", "prod.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(public), "\n") {
			if !strings.Contains(string(env), line) {
				t.Errorf("%s: prod does not hold the public key of %s:\n%s", e.Name(), exampleSigningKey, public)
				break
			}
		}
	}
	if signing == 0 {
		t.Fatal("no example signs")
	}
}
