package main

// Golden tests of spg catalog import. Each directory below testdata/catalog
// is one test catalog and one repository with any number of runs:
//
//	catalog/      the definitions that spg carries in the runs
//	repo/         the working directory of the runs, before each of them
//	<run>.args    the arguments behind catalog import, one per line
//	<run>.txt     the text output
//	<run>.json    the JSON output
//	<run>.added/  the files that the run adds, none if it adds nothing
//
// SPG_UPDATE_GOLDEN=1 rewrites the expected files.

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/symplegate/symplegate/catalog"
	"github.com/symplegate/symplegate/internal/catalogimport"
)

const catalogRoot = "../../testdata/catalog"

// carry lets spg carry other definitions during a test.
func carry(t *testing.T, files fs.FS) {
	t.Helper()
	before := definitions
	definitions = files
	t.Cleanup(func() { definitions = before })
}

// catalogRuns returns the runs as the paths of their files without the ends.
func catalogRuns(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs(catalogRoot)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "*", "*.args"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no runs in %s: %v", root, err)
	}
	for i, f := range files {
		files[i] = strings.TrimSuffix(f, ".args")
	}
	return files
}

// enter goes to a new copy of a directory and returns the files in it.
func enter(t *testing.T, from string) map[string][]byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return readDir(t, dir)
}

// added returns the files of the working directory that before does not hold.
// Each file of before must be there as it was.
func added(t *testing.T, before map[string][]byte) map[string][]byte {
	t.Helper()
	now := readDir(t, ".")
	for name, data := range before {
		if got, ok := now[name]; !ok || !bytes.Equal(got, data) {
			t.Errorf("%s has changed or is gone", name)
		}
		delete(now, name)
	}
	return now
}

// dirsBelow returns the directories below the working directory.
func dirsBelow(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCatalogGolden(t *testing.T) {
	known := map[string]bool{}
	for _, stem := range catalogRuns(t) {
		dir := filepath.Dir(stem)
		for _, end := range []string{".args", ".txt", ".json"} {
			known[stem+end] = true
		}
		known[filepath.Join(dir, "catalog")], known[filepath.Join(dir, "repo")] = true, true
		t.Run(filepath.Base(dir)+"/"+filepath.Base(stem), func(t *testing.T) {
			carry(t, os.DirFS(filepath.Join(dir, "catalog")))
			text, err := os.ReadFile(stem + ".args")
			if err != nil {
				t.Fatal(err)
			}
			args := append([]string{"catalog", "import"}, strings.Fields(string(text))...)

			before := enter(t, filepath.Join(dir, "repo"))
			dirs := dirsBelow(t)
			exit, out := spgRun(t, "", args...)
			compareFile(t, stem+".txt", []byte(out))
			files := added(t, before)
			want := exitOK
			if strings.Contains(out, ": error ") {
				want = exitFindings
			}
			if exit != want {
				t.Errorf("exit code %d, want %d", exit, want)
			}
			if now := dirsBelow(t); exit != exitOK && (len(files) > 0 || !slices.Equal(now, dirs)) {
				t.Errorf("exit code %d, but the run wrote %q in the directories %q", exit, slices.Sorted(maps.Keys(files)), now)
			}
			if len(files) > 0 {
				known[stem+".added"] = true
				compareDir(t, stem+".added", files)
			}

			// A second run adds nothing.
			before = readDir(t, ".")
			again, out := spgRun(t, "", args...)
			if again != exit || !strings.Contains("\n"+out, "\n0 definitions added, ") || len(added(t, before)) > 0 {
				t.Errorf("a second run: exit code %d, want %d and no definition\n%s", again, exit, out)
			}

			before = enter(t, filepath.Join(dir, "repo"))
			asJSON, out := spgRun(t, "", append(args, "--format", "json")...)
			compareFile(t, stem+".json", []byte(out))
			if asJSON != exit || !maps.EqualFunc(added(t, before), files, bytes.Equal) {
				t.Errorf("with --format json, exit code %d and other files than in text, where it is %d", asJSON, exit)
			}
		})
	}
	all, err := filepath.Glob(filepath.Join(catalogRoot, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if abs, err := filepath.Abs(f); err != nil || !known[abs] {
			t.Errorf("%s belongs to no run", f)
		}
	}
}

// Into a platform without definitions, spg writes its own catalog, byte for
// byte (spec 014, acceptance criteria 1 and 14).
func TestCatalogEmbedded(t *testing.T) {
	want := readDir(t, "../../catalog/policy-definitions")
	if len(want) == 0 || len(want) != len(catalogNames(t)) {
		t.Fatalf("the catalog holds %d files for %d policies, want one each", len(want), len(catalogNames(t)))
	}
	t.Chdir(t.TempDir())
	write(t, "platform/environments/prod.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n")
	args := []string{"catalog", "import", "--platform", "platform/", "--to", "platform/policy-definitions"}
	if exit, out := spgRun(t, "", args...); exit != exitOK {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	if got := readDir(t, "platform/policy-definitions"); !maps.EqualFunc(got, want, bytes.Equal) {
		t.Errorf("wrote %q, want the files of the catalog", slices.Sorted(maps.Keys(got)))
	}
	if exit, out := spgRun(t, "", args...); exit != exitOK || out != "0 definitions added, 0 errors, 0 warnings (catalog of this version of spg)\n" {
		t.Errorf("a second run: exit code %d\n%s", exit, out)
	}
}

func catalogNames(t *testing.T) []string {
	t.Helper()
	entries, err := fs.ReadDir(catalog.Definitions, ".")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// catalogRepo goes to a new repository with a platform and a group, for which
// spg carries five policies.
func catalogRepo(t *testing.T) {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{"spg-access-log", "spg-cors", "spg-header-mutation", "spg-jwt", "spg-size-limit"} {
		data, err := fs.ReadFile(catalog.Definitions, name+"/1.0.0.yaml")
		if err != nil {
			t.Fatal(err)
		}
		files[name+"/1.0.0.yaml"] = &fstest.MapFile{Data: data}
	}
	files["spg-cors/0.9.0.yaml"] = &fstest.MapFile{Data: bytes.Replace(files["spg-cors/1.0.0.yaml"].Data, []byte("version: 1.0.0"), []byte("version: 0.9.0"), 1)}
	carry(t, files)
	t.Chdir(t.TempDir())
	write(t, "platform/environments/prod.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n")
	write(t, "platform/.cache/x", "")
	write(t, "platform/file.yaml", "a: 1\n")
	write(t, "groups/billing/group.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: { name: billing }\n")
	write(t, "outside/x", "")
	for link, target := range map[string]string{"platform/link": "../outside", "platform/linked/spg-jwt": "../../outside", "platform/dangling": "nowhere"} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	write(t, "platform/taken/spg-jwt/1.0.0.yaml", "apiVersion: symplegate.org/v1alpha1\nkind: Environment\nmetadata: { name: test }\nspec: { secretStore: { type: env } }\n")
	write(t, "platform/both/spg-jwt/1.0.0.yaml", "a: 1\n")
	write(t, "platform/both/spg-access-log", "a file\n")
	write(t, "platform/half/spg-jwt/x.yaml", "a: 1\n")
	write(t, "platform/half/spg-size-limit", "a file\n")
}

// The cases of exit code 2 in the order of spec 014, Exit codes: with two
// mistakes in a row, the first one is named, and no file changes.
func TestCatalogExitCode2(t *testing.T) {
	catalogRepo(t)
	write(t, "broken/x.yaml", "a: [\n")
	const names = "want one of spg-access-log, spg-cors, spg-header-mutation, spg-jwt, spg-size-limit"
	const mirror = "want a host with an optional port and path, without tag and digest"
	ok := []string{"--platform", "platform/", "--to", "platform/definitions"}
	to := func(dir string, more ...string) []string {
		return append([]string{"--platform", "platform/", "--to", dir}, more...)
	}
	before := readDir(t, ".")
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"an unknown option", append(ok, "x", "--env", "prod", "--format=xml"), "spg: unknown flag: --env"},
		{"--group", append(ok, "--group", "billing"), "spg: unknown flag: --group"},
		{"--now", append(ok, "--now", "2027-01-01"), "spg: unknown flag: --now"},
		{"a file input", append(ok, "-f", "x"), "spg: unknown shorthand flag: 'f' in -f"},
		{"a positional argument", append(ok, "x", "--format=xml"), `spg: unexpected argument "x": name the inputs with --platform and --source`},
		{"--format", append(ok, "--format=junit", "--platform="), `spg: invalid value "junit" for --format: want text or json`},
		{"an empty --platform", []string{"--platform=", "--source="}, `spg: invalid value "" for --platform: want a path`},
		{"an empty --source", append(ok, "--source=", "--to="), `spg: invalid value "" for --source: want a path`},
		{"no --to", []string{"--platform", "nope", "--policy="}, "spg: --to is required: name the directory for the definitions"},
		{"an empty --to", append(ok, "--to=", "--policy="), `spg: invalid value "" for --to: want a directory`},
		{"an empty --policy", append(ok, "--policy=", "--mirror="), `spg: invalid value "" for --policy: an item is empty`},
		{"an empty item", append(ok, "--policy=spg-geo", "--policy=spg-jwt,,spg-cors"), `spg: invalid value "spg-jwt,,spg-cors" for --policy: an item is empty`},
		{"a policy with a version", append(ok, "--policy=spg-jwt@1", "--mirror="), `spg: unknown value "spg-jwt@1" for --policy: ` + names},
		{"an unknown policy", append(ok, "--policy=spg-jwt,spg-geo,spg-x"), `spg: unknown value "spg-geo" for --policy: ` + names},
		{"an empty --mirror", append(ok, "--mirror=", "--source=nope"), `spg: invalid value "" for --mirror: ` + mirror},
		{"--mirror with a tag", append(ok, "--mirror=r.io/a:1.0.0"), `spg: invalid value "r.io/a:1.0.0" for --mirror: ` + mirror},
		{"--mirror with a scheme", append(ok, "--mirror=https://r.io"), `spg: invalid value "https://r.io" for --mirror: ` + mirror},
		{"--mirror without a host", append(ok, "--mirror=gateway/mirror"), `spg: invalid value "gateway/mirror" for --mirror: ` + mirror},
		{"--mirror with a port that does not exist", append(ok, "--mirror=r.io:99999"), `spg: invalid value "r.io:99999" for --mirror: ` + mirror},
		{"--mirror with two slashes", append(ok, "--mirror=r.io//"), `spg: invalid value "r.io//" for --mirror: ` + mirror},
		{"an input before --to", to("outside", "--source=nope"), "spg: cannot read --source nope: no such file or directory"},
		{"no --platform", []string{"--to", "platform"}, "spg: --platform is required"},
		{"outside every platform input", to("outside/x"), "spg: cannot use --to outside/x: it lies in no directory that --platform names"},
		{"below a source", to("groups/billing/x", "--source=groups/"), "spg: cannot use --to groups/billing/x: its files belong to --source groups/"},
		{"a source inside the platform", to("platform/half/x", "--source=billing=platform/half"), "spg: cannot use --to platform/half/x: its files belong to --source billing=platform/half"},
		{"a dot name", to("platform/.cache/x"), "spg: cannot use --to platform/.cache/x: spg does not read platform/.cache, because its name starts with a dot"},
		{"a link", to("./platform/link/"), "spg: cannot use --to ./platform/link/: spg does not read platform/link, because it is a symbolic link"},
		{"a file", to("platform/file.yaml"), "spg: cannot use --to platform/file.yaml: platform/file.yaml is not a directory"},
		{"--to before a broken file", to("outside", "--platform=broken"), "spg: cannot use --to outside: it lies in no directory that --platform names"},
		{"a file that exists", to("platform/taken"), "spg: cannot write platform/taken/spg-jwt/1.0.0.yaml: it exists already"},
		{"a file that exists before a file in place of a policy", to("platform/both"), "spg: cannot write platform/both/spg-jwt/1.0.0.yaml: it exists already"},
		{"a link in place of a policy", to("platform/linked"), "spg: cannot write platform/linked/spg-jwt/1.0.0.yaml: spg does not read platform/linked/spg-jwt, because it is a symbolic link"},
		{"a file in place of a policy", to("platform/half"), "spg: cannot write platform/half/spg-size-limit/1.0.0.yaml: platform/half/spg-size-limit is not a directory"},
		{"a source in place of a policy", to("platform/half", "--source=platform/half/spg-jwt"), "spg: cannot write platform/half/spg-jwt/1.0.0.yaml: its files belong to --source platform/half/spg-jwt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, format := range []string{"text", "json"} {
				args := append([]string{"catalog", "import", "--format", format}, c.args...)
				if exit, got := spgRun(t, "", args...); exit != exitUsage || got != c.want {
					t.Errorf("exit code %d, got\n%s\nwant\n%s", exit, got, c.want)
				}
			}
			if files := added(t, before); len(files) > 0 {
				t.Errorf("files were added: %q", slices.Sorted(maps.Keys(files)))
			}
			if exists("platform/definitions") {
				t.Error("the directory of --to was created")
			}
		})
	}
}

// If a file cannot be written, the import removes what it has written, also
// the directories, and nothing else (spec 014, acceptance criterion 11).
func TestCatalogUndo(t *testing.T) {
	catalogRepo(t)
	args := []string{"catalog", "import", "--platform", "platform", "--to", "platform/definitions/new"}
	write(t, "platform/definitions/new/spg-cors/README.md", "stays\n")
	before := readDir(t, ".")
	if os.Getuid() != 0 { // root can write everywhere
		third := "platform/definitions/new/spg-header-mutation"
		if err := os.Mkdir(third, 0o555); err != nil {
			t.Fatal(err)
		}
		dirs := dirsBelow(t)
		if exit, got := spgRun(t, "", args...); exit != exitUsage || got != "spg: cannot write "+third+"/1.0.0.yaml: permission denied" {
			t.Errorf("exit code %d: %s", exit, got)
		}
		if files, now := added(t, before), dirsBelow(t); len(files) > 0 || !slices.Equal(now, dirs) {
			t.Errorf("after the failed run there are new files %q and the directories %q", slices.Sorted(maps.Keys(files)), now)
		}
		if err := os.Remove(third); err != nil {
			t.Fatal(err)
		}
	}

	// The same if nobody can read what the import did.
	var stderr bytes.Buffer
	if exit := run(args, strings.NewReader(""), fullWriter{}, &stderr); exit != exitUsage || strings.Count(stderr.String(), "\n") != 1 {
		t.Errorf("with a full output: exit code %d, %q", exit, stderr.String())
	}
	if files := added(t, before); len(files) > 0 {
		t.Errorf("with a full output, files stay: %q", slices.Sorted(maps.Keys(files)))
	}

	if exit, got := spgRun(t, "", args...); exit != exitOK || !strings.Contains(got, "\n5 definitions added, ") {
		t.Errorf("exit code %d\n%s", exit, got)
	}
}

// The import writes where the load stage reads: a ".." behind a link, and a
// working directory that is itself a link, are resolved in the text for both.
func TestCatalogThroughLinks(t *testing.T) {
	catalogRepo(t)
	write(t, "a/platform/new/spg-jwt/1.0.0.yaml", "a: 1\n")
	write(t, "a/ci/x", "")
	write(t, "b/platform/x.yaml", "a: 1\n")
	if err := os.Symlink("../a/ci", "b/ci"); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(wd, "b/ci")) // an absolute path sets PWD as a shell does
	args := []string{"catalog", "import", "--platform", "../platform", "--to", "../platform/new", "--policy", "spg-jwt"}
	if exit, got := spgRun(t, "", args...); exit != exitOK || !strings.HasPrefix(got, "added ../platform/new/spg-jwt/1.0.0.yaml\n") {
		t.Errorf("exit code %d\n%s", exit, got)
	}
	if exit, got := spgRun(t, "", args...); exit != exitOK || !strings.HasPrefix(got, "0 definitions added") {
		t.Errorf("a second run: exit code %d\n%s", exit, got)
	}
	if !exists(filepath.Join(wd, "b/platform/new/spg-jwt/1.0.0.yaml")) {
		t.Error("the file does not lie in b/platform, which spg reads")
	}
}

// The value of a release (spec 014, acceptance criterion 13). A test binary is
// none.
func TestCatalogRelease(t *testing.T) {
	var out bytes.Buffer
	r := &catalogimport.Result{Added: []catalogimport.Added{{Name: "spg-jwt", Version: "1.1.0", File: "platform/policy-definitions/spg-jwt/1.1.0.yaml"}}}
	if err := writeImportJSON(&out, r, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	const want = `{
  "catalog": "0.2.0",
  "added": [
    {
      "name": "spg-jwt",
      "version": "1.1.0",
      "file": "platform/policy-definitions/spg-jwt/1.1.0.yaml"
    }
  ],
  "findings": [],
  "summary": {
    "added": 1,
    "errors": 0,
    "warnings": 0
  }
}
`
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}

// A file below an input that cannot be read ends the run, after the check of
// --to (spec 014, Exit codes).
func TestCatalogUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	catalogRepo(t)
	write(t, "platform/locked.yaml", "a: 1\n")
	if err := os.Chmod("platform/locked.yaml", 0); err != nil {
		t.Fatal(err)
	}
	for to, want := range map[string]string{
		"platform/new": "spg: cannot read platform/locked.yaml: permission denied",
		"outside":      "spg: cannot use --to outside: it lies in no directory that --platform names",
	} {
		if exit, got := spgRun(t, "", "catalog", "import", "--platform", "platform", "--to", to); exit != exitUsage || got != want {
			t.Errorf("--to %s: exit code %d, %s, want %s", to, exit, got, want)
		}
	}
	if exists("platform/new") {
		t.Error("the directory of --to was created")
	}
}

// The sample of the site passes with the imported definitions in place of its
// own (spec 014, acceptance criterion 2).
func TestCatalogSample(t *testing.T) {
	enter(t, "../../site/examples/sample")
	own, err := filepath.Glob("platform/policy-definitions/spg-*")
	if err != nil || len(own) == 0 {
		t.Fatalf("the sample has no definitions: %v", err)
	}
	for _, dir := range own {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	if exit, out := spgRun(t, "", "catalog", "import", "--platform", "platform/", "--to", "platform/policy-definitions"); exit != exitOK {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	if exit, out := spgRun(t, "", "validate", "--platform", "platform/", "--source", "groups/", "--now", goldenNow); exit != exitOK || !strings.HasPrefix(out, "0 errors, 0 warnings in ") {
		t.Errorf("exit code %d\n%s", exit, out)
	}
}

// The tutorials with a gateway import definitions of the catalog and run released
// images. So both examples hold what the import writes, both gateways name the
// same images, and the page copies the module that the definition names. The page
// reads the digest from the definition and names none itself, because the spg of a
// reader can carry another one (spec 012, Checks). TestModuleDigest in test/site
// runs the command that reads it: the tests of this package start no program (CI,
// test-offline).
func TestCatalogTutorials(t *testing.T) {
	site, err := filepath.Abs("../../site")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(site, "content/docs/get-started/local-gateway.md"))
	if err != nil {
		t.Fatal(err)
	}
	var gateway []byte
	for _, example := range []string{"local-gateway", "kubernetes"} {
		files := enter(t, filepath.Join(site, "examples", example))
		if err := os.RemoveAll("platform/policy-definitions"); err != nil {
			t.Fatal(err)
		}
		if exit, out := spgRun(t, "", "catalog", "import", "--platform", "platform/", "--to", "platform/policy-definitions", "--policy", "spg-client-contract,spg-contract-rate-limit,spg-rate-limit"); exit != exitOK {
			t.Fatalf("exit code %d\n%s", exit, out)
		}
		if !maps.EqualFunc(files, readDir(t, "."), bytes.Equal) {
			t.Errorf("%s does not hold the definitions that spg catalog import writes", example)
		}
		// The second gateway is the first with a block more.
		if !bytes.HasPrefix(files["platform/gateways/main.yaml"], gateway) {
			t.Errorf("%s: the gateway is not that of the tutorial before", example)
		}
		gateway = files["platform/gateways/main.yaml"]
	}
	names, err := filepath.Glob("platform/policy-definitions/spg-client-contract/*.yaml")
	if err != nil || len(names) != 1 {
		t.Fatalf("definitions of spg-client-contract: %v, %v", names, err)
	}
	definition, err := os.ReadFile(names[0])
	if err != nil {
		t.Fatal(err)
	}
	module := regexp.MustCompile(`(?m)^    image: (\S+):\S+\n    digest: (\S+)$`).FindSubmatch(definition)
	if module == nil {
		t.Fatal("spg-client-contract names no module")
	}
	image, digest := string(module[1]), string(module[2])
	command := fmt.Sprintf(`oras cp "%s@$digest" --to-oci-layout `, image)
	if !regexp.MustCompile(`(?m)^digest=.*\n` + regexp.QuoteMeta(command)).Match(page) {
		t.Errorf("the page does not hold a line digest=... and below it %s", command)
	}
	if fixed := regexp.MustCompile(regexp.QuoteMeta(image) + `\S*@sha256:\S*|` + digest).Find(page); fixed != nil {
		t.Errorf("the page names %s: a reader whose spg carries another definition would copy the wrong module", fixed)
	}
}

// The adapters take the definitions of the catalog: with them in place of its
// own, a repository renders the same files. TestCatalogClientContract covers
// the policies that this one does not use.
func TestCatalogRenders(t *testing.T) {
	root, err := filepath.Abs(filepath.Join(renderRoot, "all-adapters"))
	if err != nil {
		t.Fatal(err)
	}
	enter(t, filepath.Join(root, "repo"))
	names := catalogNames(t)
	for name := range readDir(t, ".") {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "kind: PolicyDefinition") && slices.ContainsFunc(names, func(n string) bool { return strings.Contains(string(text), "name: "+n) }) {
			if strings.Contains(string(text), "\n---") {
				t.Fatalf("%s holds more than the definition", name)
			}
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	if exit, out := spgRun(t, "", "catalog", "import", "--platform", "platform", "--to", "platform/catalog", "--policy", strings.Join(names, ",")); exit != exitOK || !strings.HasSuffix(out, fmt.Sprintf("\n%d definitions added, 0 errors, 0 warnings (catalog of this version of spg)\n", len(names))) {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	text, err := os.ReadFile(filepath.Join(root, "prod.args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Fields(string(text))
	args = slices.Concat([]string{"render", "--now", goldenNow}, defaultInputs(t, ".", args), args, []string{"-o", "out"})
	if exit, out := spgRun(t, "", args...); exit != exitOK {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	got, want := readDir(t, "out"), readDir(t, filepath.Join(root, "prod.out"))
	for name := range want {
		if !bytes.Equal(got[name], want[name]) {
			t.Errorf("%s differs from that with the definitions of the case", name)
		}
	}
	if len(want) == 0 || len(got) != len(want) {
		t.Errorf("%d files, want %d", len(got), len(want))
	}
}

// The module of spg-client-contract gets from the definition of the catalog
// what it gets from that of the render case: the same document, with the ID
// header and the hashes of the secrets. A binding can forbid the same
// capabilities.
func TestCatalogClientContract(t *testing.T) {
	root, err := filepath.Abs(filepath.Join(renderRoot, "custom-policies"))
	if err != nil {
		t.Fatal(err)
	}
	enter(t, filepath.Join(root, "repo"))
	const own = "platform/policy-definitions/spg.yaml"
	text, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	const capabilities = "\n    capabilities: [can-reject, modifies-headers, reads-secrets]\n"
	names := []string{"spg-client-contract", "spg-contract-rate-limit"}
	var kept []string
	for _, doc := range strings.Split(string(text), "\n---\n") {
		if !slices.ContainsFunc(names, func(n string) bool { return strings.Contains(doc, "{ name: "+n+",") }) {
			kept = append(kept, doc)
		} else if strings.Contains(doc, names[0]) && !strings.Contains(doc, capabilities) {
			t.Errorf("the case gives %s other capabilities than%s", names[0], capabilities)
		}
	}
	write(t, own, strings.Join(kept, "\n---\n"))
	if exit, out := spgRun(t, "", "catalog", "import", "--platform", "platform", "--to", "platform/catalog", "--mirror", "registry.internal/gateway", "--policy", strings.Join(names, ",")); exit != exitOK || !strings.Contains(out, "\n2 definitions added, ") {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	definition, err := os.ReadFile("platform/catalog/spg-client-contract/1.0.0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(definition), capabilities) {
		t.Errorf("the catalog gives %s other capabilities than%s", names[0], capabilities)
	}
	if exit, out := spgRun(t, "", "render", "--platform", "platform", "--source", "groups", "--gateway", "main", "--env", "prod", "--now", goldenNow, "-o", "out"); exit != exitOK {
		t.Fatalf("exit code %d\n%s", exit, out)
	}
	documents := func(file string) (out []string) {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(text)) {
			if strings.Contains(line, "secretHashes") {
				out = append(out, line)
			}
		}
		return out
	}
	got, want := documents("out/envoy/rds/billing.yaml"), documents(filepath.Join(root, "prod.out/envoy/rds/billing.yaml"))
	for i := range want {
		want[i] = strings.ReplaceAll(want[i], "spg-client-contract@1.3.0", "spg-client-contract@1.0.0")
	}
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
