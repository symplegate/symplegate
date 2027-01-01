//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The cases of spec 001, Files, that a golden case cannot hold: a symbolic
// link, a FIFO and a file that cannot be read. Each builds its repository
// in a temporary directory.

const filesEnv = `apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata:
  name: prod
spec:
  secretStore:
    type: vault
    address: https://vault.internal:8200
    auth: { method: kubernetes, role: gateway-agent }
    pathPrefix: kv/gateway
`

const filesOpenAPI = "openapi: 3.1.0\ninfo: { title: Invoices, version: 1.0.0 }\npaths: {}\n"

// filesGroup is a group billing whose API invoices names openapi.
func filesGroup(openapi string) string {
	return `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: billing
spec:
  owner: team-billing@example.com
  apis:
    invoices:
      host: invoices.example.com
      upstream: https://invoices.internal
      openapi: ` + openapi + "\n"
}

// filesRepo writes the files into a new directory, with the environment
// prod, and changes into it.
func filesRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["platform/environments/prod.yaml"] = filesEnv
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

type fileFinding struct {
	Code, File, Message string
	Line, Column        int
}

// validateFiles runs spg validate with the given inputs and returns the
// findings as "<code> <file>:<line>:<column> <message>".
func validateFiles(t *testing.T, inputs ...string) []string {
	t.Helper()
	if len(inputs) == 0 {
		inputs = []string{"--platform", "platform/", "--source", "groups/"}
	}
	var stdout, stderr bytes.Buffer
	args := append([]string{"validate", "--format", "json", "--now", goldenNow}, inputs...)
	exit := run(args, strings.NewReader(""), &stdout, &stderr)
	if exit == exitUsage || stderr.Len() > 0 {
		t.Fatalf("exit %d, stderr %q", exit, stderr.String())
	}
	var r struct{ Findings []fileFinding }
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.Code+" "+f.File+":"+itoa(f.Line)+":"+itoa(f.Column)+" "+f.Message)
	}
	return out
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func equalFindings(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A segment below the input that is a symbolic link is FILE_LOCATION, also
// if it points inside the input; the file it reaches is still used. A ".."
// after the link is resolved in the text, so the link is never touched.
func TestFilesSymbolicLink(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":               filesGroup("specs/current/openapi.yaml"),
		"groups/billing/specs/1.4.2/openapi.yaml": filesOpenAPI,
		"groups/billing/specs/x.yaml":             filesOpenAPI,
		"groups/sales/group.yaml": strings.ReplaceAll(strings.ReplaceAll(filesGroup("specs/current/../x.yaml"),
			"billing", "sales"), "invoices", "quotes"),
		"groups/sales/specs/x.yaml": filesOpenAPI,
	})
	symlink(t, "1.4.2", "groups/billing/specs/current")
	symlink(t, "missing", "groups/sales/specs/current")
	equalFindings(t, validateFiles(t), []string{
		`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/specs/current/openapi.yaml" goes through the symbolic link "groups/billing/specs/current"`,
		// The billing x.yaml is named by nothing.
		"FILE_UNUSED groups/billing/specs/x.yaml:1:1 no resource names this file, and no document it names refers to it",
	})
}

// Links in the path of the input itself are allowed.
func TestFilesLinkAboveTheInput(t *testing.T) {
	dir := filesRepo(t, map[string]string{
		"real/billing/group.yaml":         filesGroup("specs/openapi.yaml"),
		"real/billing/specs/openapi.yaml": filesOpenAPI,
	})
	symlink(t, filepath.Join(dir, "real"), "groups")
	equalFindings(t, validateFiles(t), nil)
}

// A reference that goes through a link, leaves the input or names a
// directory uses its file if it is one of the inventory, and is not
// followed; a FIFO is never opened.
func TestFilesReferences(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml": filesGroup("specs/openapi.yaml"),
		"groups/billing/specs/openapi.yaml": filesOpenAPI + `components:
  schemas:
    Linked: { $ref: "linked/a.yaml" }
    Outside: { $ref: "../../../platform/files/b.yaml" }
    Directory: { $ref: "schemas" }
    Pipe: { $ref: "pipe.yaml" }
`,
		"groups/billing/specs/real/a.yaml":    "$ref: c.yaml\n",
		"groups/billing/specs/real/c.yaml":    "type: string\n",
		"groups/billing/specs/schemas/d.yaml": "type: string\n",
		"platform/files/b.yaml":               "$ref: e.yaml\n",
		"platform/files/e.yaml":               "type: string\n",
	})
	symlink(t, "real", "groups/billing/specs/linked")
	if err := syscall.Mkfifo("groups/billing/specs/pipe.yaml", 0o644); err != nil {
		t.Fatal(err)
	}
	// a.yaml is used through the link but not followed, so c.yaml is not
	// used; b.yaml is used although it lies outside the input, and not
	// followed, so e.yaml is not used.
	equalFindings(t, validateFiles(t), []string{
		"FILE_UNUSED groups/billing/specs/real/c.yaml:1:1 no resource names this file, and no document it names refers to it",
		"FILE_UNUSED groups/billing/specs/schemas/d.yaml:1:1 no resource names this file, and no document it names refers to it",
		"FILE_UNUSED platform/files/e.yaml:1:1 no resource names this file, and no document it names refers to it",
	})
}

// A name that a bundle cannot hold is FILE_LOCATION in a value and names
// nothing in a reference (spec 001, Files). Such a file cannot lie in the
// repository of spg, since no Go module may hold it.
func TestFilesNamesNoBundleHolds(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":       filesGroup(`"specs/a\nb.yaml"`),
		"groups/billing/specs/a\nb.yaml":  filesOpenAPI + "x-a: { $ref: money.yaml }\n",
		"groups/billing/specs/money.yaml": "type: string\n",
		"groups/sales/group.yaml":         strings.NewReplacer("name: billing", "name: sales", "invoices.", "orders.").Replace(filesGroup("specs/ok.yaml")),
		"groups/sales/specs/ok.yaml":      filesOpenAPI + "components:\n  schemas:\n    A: { $ref: \"c%0Ad.yaml\" }\n    B: { $ref: \"e%5Cf.yaml\" }\n    C: { $ref: \"g%FF.yaml\" }\n",
		"groups/sales/specs/c\nd.yaml":    "$ref: h.yaml\n",
		"groups/sales/specs/e\\f.yaml":    "type: string\n",
		"groups/sales/specs/h.yaml":       "type: string\n",
	})
	unused := ":1:1 no resource names this file, and no document it names refers to it"
	equalFindings(t, validateFiles(t), []string{
		`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/specs/a\nb.yaml" goes through a name with a control character or a backslash`,
		"FILE_UNUSED groups/billing/specs/money.yaml" + unused,
		"FILE_UNUSED groups/sales/specs/c\nd.yaml" + unused,
		`FILE_UNUSED groups/sales/specs/e\f.yaml` + unused,
		"FILE_UNUSED groups/sales/specs/h.yaml" + unused,
	})
}

// The same holds for a resource that -f adds, whose paths may lead anywhere.
func TestFilesPipedNamesNoBundleHolds(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/sales/group.yaml":  "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
		"drafts/a\tb/openapi.yaml": filesOpenAPI,
		"drafts/new.yaml":          strings.Replace(filesGroup(`"a\tb/openapi.yaml"`), "name: billing", "name: support", 1),
		"drafts/refers.yaml":       strings.Replace(filesGroup("openapi.yaml"), "name: billing", "name: support", 1),
		"drafts/openapi.yaml":      filesOpenAPI + "x-a: { $ref: \"n%0Am.yaml\" }\n",
		"drafts/n\nm.yaml":         "",
	})
	piped := func(file string) []string {
		return validateFiles(t, "--platform", "platform/", "--source", "groups/", "-f", file)
	}
	equalFindings(t, piped("drafts/new.yaml"), []string{
		`FILE_LOCATION drafts/new.yaml:11:16 apis.invoices.openapi: "drafts/a\tb/openapi.yaml" goes through a name with a control character or a backslash`,
	})
	// A file without permission to read it stops the run once spg opens it.
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	if err := os.Chmod("drafts/n\nm.yaml", 0); err != nil {
		t.Fatal(err)
	}
	equalFindings(t, piped("drafts/refers.yaml"), nil)
}

// A FIFO that a resource names is POLICY_FILE_NOT_FOUND, and spg does not
// open it, which would block.
func TestFilesFIFO(t *testing.T) {
	filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("specs/pipe.yaml")})
	if err := os.Mkdir("groups/billing/specs", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo("groups/billing/specs/pipe.yaml", 0o644); err != nil {
		t.Fatal(err)
	}
	equalFindings(t, validateFiles(t), []string{
		`POLICY_FILE_NOT_FOUND groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/specs/pipe.yaml" is not a regular file`,
	})
}

// File inputs in the same directory share the files next to them.
func TestFilesSharedDirectoryOfFileInputs(t *testing.T) {
	sales := strings.ReplaceAll(strings.ReplaceAll(filesGroup("x.yaml"), "billing", "sales"), "invoices", "quotes")
	filesRepo(t, map[string]string{
		"dir/billing.yaml": filesGroup("x.yaml"),
		"dir/sales.yaml":   sales,
		"dir/x.yaml":       filesOpenAPI,
	})
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "billing=dir/billing.yaml", "--source", "sales=dir/sales.yaml"), nil)
}

// A named file, or a file that a used document refers to, that cannot be
// read is exit code 2, with the position of the value that names it. A YAML
// file below a directory input is read by the load stage first, which names
// its path; JSON and XML are read only because a resource names them.
func TestFilesUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	for _, tt := range []struct {
		name, locked, stderr string
		anchor               bool
	}{
		{name: "named", locked: "groups/billing/specs/openapi.json",
			stderr: "spg: cannot read the file named at groups/billing/group.yaml:11:16: permission denied\n"},
		{name: "referred to", locked: "groups/billing/specs/types.xsd",
			stderr: "spg: cannot read a file that the file named at groups/billing/group.yaml:11:16 refers to: permission denied\n"},
		{name: "YAML below an input", locked: "groups/billing/specs/common.yaml",
			stderr: "spg: cannot read groups/billing/specs/common.yaml: permission denied\n"},
		{name: "named by a document that is left out", locked: "groups/billing/specs/openapi.json", anchor: true,
			stderr: "spg: cannot read the file named at groups/billing/group.yaml:11:16: permission denied\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			group := filesGroup("specs/openapi.json")
			if tt.anchor {
				// LOAD_YAML leaves the group out; it still names its files.
				group = strings.Replace(group, "owner: team-billing@example.com", "owner: &o team-billing@example.com", 1)
			}
			filesRepo(t, map[string]string{
				"groups/billing/group.yaml":         group,
				"groups/billing/specs/openapi.json": `{"openapi": "3.1.0", "components": {"schemas": {"T": {"$ref": "types.xsd"}, "C": {"$ref": "common.yaml"}}}}` + "\n",
				"groups/billing/specs/types.xsd":    "<schema/>\n",
				"groups/billing/specs/common.yaml":  "type: string\n",
			})
			if err := os.Chmod(tt.locked, 0o000); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/"}, strings.NewReader(""), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || stderr.String() != tt.stderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), tt.stderr)
			}
		})
	}
}

// A path whose last segment is a link to a file is FILE_LOCATION and uses the
// file the link points to, as a named value and as a reference.
func TestFilesLinkToAFile(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":            filesGroup("specs/current.yaml"),
		"groups/billing/specs/invoices.yaml":   filesOpenAPI + "components:\n  schemas:\n    T: { $ref: real/types.yaml }\n",
		"groups/billing/specs/real/types.yaml": "type: string\n",
		"groups/sales/group.yaml":              strings.ReplaceAll(strings.ReplaceAll(filesGroup("specs/openapi.yaml"), "billing", "sales"), "invoices", "quotes"),
		"groups/sales/specs/openapi.yaml":      filesOpenAPI + "components:\n  schemas:\n    T: { $ref: types.yaml }\n",
		"groups/sales/specs/real/types.yaml":   "type: string\n",
	})
	symlink(t, "invoices.yaml", "groups/billing/specs/current.yaml")
	symlink(t, "real/types.yaml", "groups/sales/specs/types.yaml")
	equalFindings(t, validateFiles(t), []string{
		`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/specs/current.yaml" goes through the symbolic link "groups/billing/specs/current.yaml"`,
		// invoices.yaml is used through the link but not followed, so the
		// billing types.yaml is not used; the sales one is used through the
		// link that a reference names.
		"FILE_UNUSED groups/billing/specs/real/types.yaml:1:1 no resource names this file, and no document it names refers to it",
	})
}

// A file input that is a symbolic link resolves its paths from the
// directory of the path the option names, which is its area, also when the
// link points into a directory input.
func TestFilesLinkedFileInput(t *testing.T) {
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":   filesGroup("specs/x.json"),
		"groups/billing/specs/x.json": `{"openapi": "3.1.0"}`,
		"groups/sales/group.yaml":     strings.ReplaceAll(strings.ReplaceAll(filesGroup("specs/q.yaml"), "billing", "sales"), "invoices", "quotes"),
		"groups/sales/specs/q.yaml":   filesOpenAPI,
	})
	if err := os.MkdirAll("inputs", 0o755); err != nil {
		t.Fatal(err)
	}
	symlink(t, "../groups/billing/group.yaml", "inputs/billing.yaml")
	inputs := []string{"--platform", "platform/", "--source", "groups/", "--source", "billing=inputs/billing.yaml"}
	equalFindings(t, validateFiles(t, inputs...), []string{
		`POLICY_FILE_NOT_FOUND inputs/billing.yaml:11:16 apis.invoices.openapi: "inputs/specs/x.json" does not exist`,
	})
	if err := os.MkdirAll("inputs/specs", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("inputs/specs/x.json", []byte(`{"openapi": "3.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	equalFindings(t, validateFiles(t, inputs...), nil)
}

// A directory on the path that cannot be listed is exit code 2, also next to
// a file input where the file itself could be opened.
func TestFilesUnlistableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":         filesGroup("specs/openapi.json"),
		"groups/billing/specs/openapi.json": `{"openapi": "3.1.0"}`,
	})
	if err := os.Chmod("groups/billing/specs", 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod("groups/billing/specs", 0o755) })
	var stdout, stderr bytes.Buffer
	exit := run([]string{"validate", "--platform", "platform/", "--source", "billing=groups/billing/group.yaml"}, strings.NewReader(""), &stdout, &stderr)
	want := "spg: cannot read the file named at groups/billing/group.yaml:11:16: permission denied\n"
	if exit != exitUsage || stdout.Len() > 0 || stderr.String() != want {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), want)
	}
}

// A reference with a leading "/" and one into another input use their files
// but are not followed.
func TestFilesReferencesNotFollowed(t *testing.T) {
	dir := filesRepo(t, map[string]string{
		"groups/sales/group.yaml":             "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
		"groups/sales/orders/group.yaml":      "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales/orders\nspec:\n  clients:\n    orders-app: {}\n",
		"groups/sales/orders/files/x.yaml":    "$ref: y.yaml\n",
		"groups/sales/orders/files/y.yaml":    "type: string\n",
		"groups/billing/specs/abs.yaml":       "$ref: abs-child.yaml\n",
		"groups/billing/specs/abs-child.yaml": "type: string\n",
	})
	abs := filepath.Join(dir, "groups/billing/specs/abs.yaml")
	files := map[string]string{
		"groups/billing/group.yaml":         filesGroup("specs/openapi.yaml"),
		"groups/billing/specs/openapi.yaml": filesOpenAPI + "components:\n  schemas:\n    A: { $ref: \"" + abs + "\" }\n    O: { $ref: ../../sales/orders/files/x.yaml }\n",
	}
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "groups/", "--source", "sales/orders=groups/sales/orders/"), []string{
		"FILE_UNUSED groups/billing/specs/abs-child.yaml:1:1 no resource names this file, and no document it names refers to it",
		"FILE_UNUSED groups/sales/orders/files/y.yaml:1:1 no resource names this file, and no document it names refers to it",
	})
}

// A named file with FILE_LOCATION is never read: one through a link, one in
// another input and one outside the input, each of them a file that cannot
// be read. Reading any of them would be exit code 2.
func TestFilesLocationIsNotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	group := `apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: billing
spec:
  owner: team-billing@example.com
  apis:
    linked:
      host: linked.example.com
      upstream: https://linked.internal
      openapi: specs/linked/x.json
    owner:
      host: owner.example.com
      upstream: https://owner.internal
      openapi: ../sales/x.json
    outside:
      host: outside.example.com
      upstream: https://outside.internal
      openapi: ../../outside/x.json
`
	sales := "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n"
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":        group,
		"groups/billing/specs/real/x.json": `{"openapi": "3.1.0"}`,
		"groups/sales/group.yaml":          sales,
		"groups/sales/x.json":              `{"openapi": "3.1.0"}`,
		"outside/x.json":                   `{"openapi": "3.1.0"}`,
	})
	symlink(t, "real", "groups/billing/specs/linked")
	for _, name := range []string{"groups/billing/specs/real/x.json", "groups/sales/x.json", "outside/x.json"} {
		if err := os.Chmod(name, 0); err != nil {
			t.Fatal(err)
		}
	}
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"), []string{
		`FILE_LOCATION groups/billing/group.yaml:11:16 apis.linked.openapi: "groups/billing/specs/linked/x.json" goes through the symbolic link "groups/billing/specs/linked"`,
		`FILE_LOCATION groups/billing/group.yaml:15:16 apis.owner.openapi: "groups/sales/x.json" belongs to --source sales=groups/sales/`,
		`FILE_LOCATION groups/billing/group.yaml:19:16 apis.outside.openapi: "outside/x.json" lies outside --source groups/`,
	})
}

// A path into the directory of another input is FILE_LOCATION also through
// a directory there that cannot be listed: the input a path belongs to is
// decided from the directories of the inputs, before anything is listed.
func TestFilesUnlistableInAnotherInput(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	filesRepo(t, map[string]string{
		"x/a.yaml":            filesGroup("sub/locked/f.json"),
		"x/sub/b.yaml":        strings.ReplaceAll(strings.ReplaceAll(filesGroup("q.json"), "billing", "sales"), "invoices", "quotes"),
		"x/sub/q.json":        `{"openapi": "3.1.0"}`,
		"x/sub/locked/f.json": `{"openapi": "3.1.0"}`,
	})
	if err := os.Chmod("x/sub/locked", 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod("x/sub/locked", 0o755) })
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "billing=x/a.yaml", "--source", "sales=x/sub/b.yaml"), []string{
		`FILE_LOCATION x/a.yaml:11:16 apis.invoices.openapi: "x/sub/locked/f.json" belongs to --source sales=x/sub/b.yaml`,
	})
}

// A path into another directory input through a directory that cannot be
// listed still uses the file that input lists, so the mistake gives one
// finding, for a named value and for a reference.
func TestFilesUnlistableIntoADirectoryInput(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	for _, named := range []bool{true, false} {
		t.Run(map[bool]string{true: "named", false: "referred to"}[named], func(t *testing.T) {
			files := map[string]string{
				"x/locked/sales/group.yaml": "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
				"x/locked/sales/q.yaml":     filesOpenAPI,
			}
			want := []string{`FILE_LOCATION x/a.yaml:11:16 apis.invoices.openapi: "x/locked/sales/q.yaml" belongs to --source sales=x/locked/sales/`}
			if named {
				files["x/a.yaml"] = filesGroup("locked/sales/q.yaml")
			} else {
				files["x/a.yaml"] = filesGroup("spec.yaml")
				files["x/spec.yaml"] = filesOpenAPI + "components:\n  schemas:\n    Q: { $ref: locked/sales/q.yaml }\n"
				want = nil
			}
			filesRepo(t, files)
			if err := os.Chmod("x/locked", 0o311); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod("x/locked", 0o755) })
			inputs := []string{"--platform", "platform/", "--source", "billing=x/a.yaml", "--source", "sales=x/locked/sales/"}
			equalFindings(t, validateFiles(t, inputs...), want)
			if named {
				// The line for the used file passes x/locked, the
				// directory of billing, by its stored name on the way to
				// sales, and selects billing (spec 001, --changed-files,
				// Matching).
				wantFiles(t, "x/locked/sales/q.yaml", changedRun(t, "x/locked/sales/q.yaml\n", inputs...), []string{"x/a.yaml"})
			}
		})
	}
}

// Below a directory that cannot be listed, a segment leads into another
// input only in the letter case the file system stores, so a repository
// gives the same result on file systems that ignore case and on those that
// do not: the path stays in its own input, where the directory is exit
// code 2, or outside it, where the file of the other input is not used.
func TestFilesUnlistableLetterCase(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	sales := "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n"
	lock := func(t *testing.T, dir string) {
		if err := os.Chmod(dir, 0o311); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
	}
	for _, named := range []bool{true, false} {
		t.Run(map[bool]string{true: "named", false: "referred to"}[named]+" next to a file input", func(t *testing.T) {
			files := map[string]string{"x/locked/sales/group.yaml": sales, "x/locked/sales/q.yaml": filesOpenAPI}
			want := "spg: cannot read the file named at x/a.yaml:11:16: permission denied\n"
			if named {
				files["x/a.yaml"] = filesGroup("locked/Sales/q.yaml")
			} else {
				files["x/a.yaml"] = filesGroup("spec.yaml")
				files["x/spec.yaml"] = filesOpenAPI + "components:\n  schemas:\n    Q: { $ref: locked/Sales/q.yaml }\n"
				want = "spg: cannot read a file that the file named at x/a.yaml:11:16 refers to: permission denied\n"
			}
			filesRepo(t, files)
			if _, err := os.Stat("x/locked/Sales/q.yaml"); err != nil {
				t.Skip("the file system compares letter case")
			}
			lock(t, "x/locked")
			var stdout, stderr bytes.Buffer
			exit := run([]string{"validate", "--platform", "platform/", "--source", "billing=x/a.yaml", "--source", "sales=x/locked/sales/"}, strings.NewReader(""), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || stderr.String() != want {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), want)
			}
		})
	}
	// The name of a link at the end of the path is its own, not that of its
	// target; the link's name holds no letter, so this needs no file system
	// that ignores case.
	t.Run("outside the input, through a link", func(t *testing.T) {
		filesRepo(t, map[string]string{
			"groups/billing/group.yaml": filesGroup("../../locked/1/files/x.yaml"),
			"locked/sales/group.yaml":   sales,
			"locked/sales/files/x.yaml": filesOpenAPI,
		})
		symlink(t, "sales", "locked/1")
		lock(t, "locked")
		equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=locked/sales/"), []string{
			`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "locked/1/files/x.yaml" lies outside --source billing=groups/billing/`,
		})
	})
	for _, spelling := range []string{"sales", "Sales"} {
		t.Run("outside the input, written "+spelling, func(t *testing.T) {
			filesRepo(t, map[string]string{
				"groups/billing/group.yaml": filesGroup("../../locked/" + spelling + "/files/x.yaml"),
				"locked/sales/group.yaml":   sales,
				"locked/sales/files/x.yaml": filesOpenAPI,
			})
			if _, err := os.Stat("locked/" + spelling + "/files/x.yaml"); err != nil {
				t.Skip("the file system compares letter case")
			}
			lock(t, "locked")
			want := []string{`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "locked/` + spelling + `/files/x.yaml" lies outside --source billing=groups/billing/`}
			if spelling == "Sales" {
				want = append(want, "FILE_UNUSED locked/sales/files/x.yaml:1:1 no resource names this file, and no document it names refers to it")
			}
			equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=locked/sales/"), want)
		})
	}
}

// A path through a symbolic link is FILE_LOCATION and is not listed past the
// link, so a directory there that cannot be listed is no exit code 2, for a
// named value and for a reference of a used document.
func TestFilesLinkToAnUnlistableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	for _, mode := range []os.FileMode{0o311, 0o000} {
		for _, tt := range []struct {
			name, openapi string
			want          []string
		}{
			{name: "named", openapi: "specs/locked/x.json", want: []string{
				`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/specs/locked/x.json" goes through the symbolic link "groups/billing/specs/locked"`,
			}},
			{name: "referred to", openapi: "specs/openapi.json"},
		} {
			t.Run(tt.name+" "+mode.String(), func(t *testing.T) {
				filesRepo(t, map[string]string{
					"groups/billing/group.yaml":         filesGroup(tt.openapi),
					"groups/billing/specs/openapi.json": `{"openapi": "3.1.0", "components": {"schemas": {"T": {"$ref": "locked/x.json"}}}}`,
					"shared/real/x.json":                `{"openapi": "3.1.0"}`,
				})
				symlink(t, "../../../shared/real", "groups/billing/specs/locked")
				if err := os.Chmod("shared/real", mode); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod("shared/real", 0o755) })
				equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "groups/"), tt.want)
			})
		}
	}
}

// A value or a reference that goes through a link below its input into the
// directory of an input still uses the file its text names when a directory
// on the way after the link can be searched but not listed (spec 001, Files,
// A wrong path still uses its file), also through a second link in that
// directory into a subdirectory of an input, and next to a file input whose
// directory is the one that cannot be listed: the mistake is one
// FILE_LOCATION or none, without FILE_UNUSED, and a --changed-files line for
// the file selects the group that names it, shown by its GROUP_OWNER. A
// value that ends in "/", or a link whose target is written in another
// letter case, names no file (Links and dot names), so the file is unused
// and its line selects only itself, on every file system.
func TestFilesLinkIntoAnUnlistableInput(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	group := func(name string) string {
		return "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: " + name + "\nspec:\n  owner: team-" + name + "@example.com\n"
	}
	owner := `GROUP_OWNER groups/billing/group.yaml:6:10 owner: must be a single e-mail address without display name`
	unused := `FILE_UNUSED locked/sales/files/x.yaml:1:1 no resource names this file, and no document it names refers to it`
	through := func(p string) string {
		return `FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/` + p + `" goes through the symbolic link "groups/billing/lk"`
	}
	mid := [][2]string{{"locked/mid", "sales/files"}}
	for _, tt := range []struct {
		// openapi is the value; with ref, it is files/spec.yaml, which
		// refers to ref. links are links in locked, lk the target of
		// groups/billing/lk, and o adds a file input in locked.
		name, openapi, ref, file, lk string
		links                        [][2]string
		listable, o                  bool
		want                         []string
	}{
		{name: "named", openapi: "lk/sales/files/x.yaml", file: "locked/sales/files/x.yaml",
			want: []string{owner, through("lk/sales/files/x.yaml")}},
		{name: "referred to", ref: "../lk/sales/files/x.yaml", file: "locked/sales/files/x.yaml",
			want: []string{owner}},
		{name: "named through a second link into another input", openapi: "lk/mid/x.yaml", file: "locked/sales/files/x.yaml",
			links: mid, want: []string{owner, through("lk/mid/x.yaml")}},
		{name: "named through a second link into its own input", openapi: "lk/back/x.yaml", file: "groups/billing/files/x.yaml",
			links: [][2]string{{"locked/back", "../groups/billing/files"}}, want: []string{owner, through("lk/back/x.yaml")}},
		{name: "referred to through a second link", ref: "../lk/mid/x.yaml", file: "locked/sales/files/x.yaml",
			links: mid, want: []string{owner}},
		{name: "named next to a file input in the unlistable directory", openapi: "lk/mid/x.yaml", file: "locked/sales/files/x.yaml",
			links: mid, o: true, want: []string{owner, through("lk/mid/x.yaml")}},
		{name: "named through a second link in another letter case", openapi: "lk/MID/x.yaml", file: "locked/sales/files/x.yaml",
			links: mid, want: []string{owner, through("lk/MID/x.yaml"), unused}},
		{name: "named with a trailing slash", openapi: "lk/mid/x.yaml/", file: "locked/sales/files/x.yaml",
			links: mid, want: []string{owner, through("lk/mid/x.yaml"), unused}},
		{name: "named through a link whose target is in another letter case", openapi: "lk/mid/x.yaml", file: "locked/sales/files/x.yaml",
			links: [][2]string{{"locked/mid", "SALES/files"}}, want: []string{owner, through("lk/mid/x.yaml"), unused}},
		{name: "named through a link to a link in another letter case", openapi: "lk/mid/x.yaml", file: "locked/sales/files/x.yaml",
			links: [][2]string{{"locked/mid", "M2"}, {"locked/m2", "sales/files"}}, want: []string{owner, through("lk/mid/x.yaml"), unused}},
		{name: "named through a listable link whose target is in another letter case", openapi: "lk/sales/files/x.yaml", file: "locked/sales/files/x.yaml",
			lk: "../../LOCKED", listable: true, want: []string{owner, through("lk/sales/files/x.yaml"), unused}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			openapi := tt.openapi
			files := map[string]string{
				"locked/sales/group.yaml": group("sales"),
				tt.file:                   filesOpenAPI,
			}
			if tt.ref != "" {
				openapi = "files/spec.yaml"
				files["groups/billing/files/spec.yaml"] = "openapi: 3.1.0\ninfo: { title: Invoices, version: 1.0.0 }\npaths: {}\ncomponents:\n  schemas:\n    T: { $ref: " + tt.ref + " }\n"
			}
			if tt.o {
				files["locked/o.yaml"] = group("o")
			}
			files["groups/billing/group.yaml"] = strings.Replace(filesGroup(openapi), "owner: team-billing@example.com", "owner: Team <team-billing@example.com>", 1)
			filesRepo(t, files)
			lk := tt.lk
			if lk == "" {
				lk = "../../locked"
			}
			symlink(t, lk, "groups/billing/lk")
			for _, l := range tt.links {
				symlink(t, l[1], l[0])
			}
			if !tt.listable {
				if err := os.Chmod("locked", 0o311); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod("locked", 0o755) })
			}
			inputs := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=locked/sales/"}
			if tt.o {
				inputs = append(inputs, "--source", "o=locked/o.yaml")
			}
			equalFindings(t, validateFiles(t, inputs...), tt.want)
			selects := []string{"groups/billing/group.yaml"}
			if slices.Contains(tt.want, unused) {
				selects = []string{tt.file}
			}
			wantFiles(t, tt.file, changedRun(t, tt.file+"\n", inputs...), selects)
		})
	}
}

// An input may be written in another letter case on a file system that
// ignores case. A value that leaves it for an outer input still uses the
// file its text names there, in the letter case the value writes (spec 001,
// Files, A wrong path still uses its file, and Nested inputs), and the
// line for that file selects the group.
func TestFilesInputInAnotherLetterCaseUsesAnOuterFile(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        []string
	}{
		{name: "same letter case", value: "../specs/x.yaml", want: []string{
			`FILE_LOCATION groups/Teams/billing/group.yaml:11:16 apis.invoices.openapi: "groups/Teams/specs/x.yaml" lies outside --source billing=groups/Teams/billing/`,
		}},
		{name: "another letter case", value: "../Specs/x.yaml", want: []string{
			`FILE_LOCATION groups/Teams/billing/group.yaml:11:16 apis.invoices.openapi: "groups/Teams/Specs/x.yaml" lies outside --source billing=groups/Teams/billing/`,
			`FILE_UNUSED groups/teams/specs/x.yaml:1:1 no resource names this file, and no document it names refers to it`,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filesRepo(t, map[string]string{
				"groups/teams/billing/group.yaml": strings.Replace(filesGroup(tt.value), "owner: team-billing@example.com", "owner: Team <team-billing@example.com>", 1),
				"groups/teams/specs/x.yaml":       filesOpenAPI,
			})
			if _, err := os.Stat("groups/Teams/billing/group.yaml"); err != nil {
				t.Skip("the file system compares letter case")
			}
			inputs := []string{"--platform", "platform/", "--source", "groups/", "--source", "billing=groups/Teams/billing/"}
			owner := `GROUP_OWNER groups/Teams/billing/group.yaml:6:10 owner: must be a single e-mail address without display name`
			equalFindings(t, validateFiles(t, inputs...), append([]string{owner}, tt.want...))
			selects := []string{"groups/Teams/billing/group.yaml"}
			if len(tt.want) > 1 {
				selects = []string{"groups/teams/specs/x.yaml"}
			}
			wantFiles(t, "groups/teams/specs/x.yaml", changedRun(t, "groups/teams/specs/x.yaml\n", inputs...), selects)
		})
	}
}

// The letter case of a link's target counts only below where a path
// starts; what a link names is still what the operating system resolves
// (spec 001, Files, Links and dot names). A target that the system cannot
// resolve names nothing, so spg never opens it: no exit code 2. A cycle
// ends. A link in the path of an input itself is followed as the system
// resolves it, also in another letter case. An absolute target is
// compared like a relative one.
func TestFilesLinkTargets(t *testing.T) {
	draft := func(openapi string) string {
		return strings.NewReplacer("name: billing", "name: draft", "invoices.example.com", "draft.example.com").Replace(filesGroup(openapi))
	}
	run := func(t *testing.T, stdin string, args ...string) (string, int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		exit := run(append([]string{"validate", "--now", goldenNow}, args...), strings.NewReader(stdin), &stdout, &stderr)
		if stderr.Len() > 0 {
			t.Fatalf("exit %d, stderr %q", exit, stderr.String())
		}
		return stdout.String(), exit
	}
	t.Run("-f value through a target that is no directory", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("files/a.yaml"), "groups/billing/files/a.yaml": filesOpenAPI, "drafts/x.yaml": filesOpenAPI, "drafts/b.yaml": draft("lk")})
		for _, target := range []string{"x.yaml/", "x.yaml/.", "x.yaml/../x.yaml"} {
			os.Remove("drafts/lk")
			symlink(t, target, "drafts/lk")
			got, exit := run(t, "", "--platform", "platform/", "--source", "groups/", "-f", "drafts/b.yaml")
			if want := "drafts/b.yaml:11:16: error POLICY_FILE_NOT_FOUND apis.invoices.openapi: \"drafts/lk\" does not exist\n"; exit != exitFindings || !strings.HasPrefix(got, want) {
				t.Errorf("%s: exit %d, output\n%s\nwant 1 and %q", target, exit, got, want)
			}
		}
	})
	t.Run("-f reference through a target that is no directory", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("files/a.yaml"), "groups/billing/files/a.yaml": filesOpenAPI, "drafts/x.yaml": filesOpenAPI, "drafts/b.yaml": draft("spec.yaml"), "drafts/spec.yaml": filesOpenAPI + "components:\n  schemas:\n    T: { $ref: lk }\n"})
		symlink(t, "x.yaml/", "drafts/lk")
		if got, exit := run(t, "", "--platform", "platform/", "--source", "groups/", "-f", "drafts/b.yaml"); exit != exitOK {
			t.Errorf("exit %d, output\n%s\nwant 0", exit, got)
		}
	})
	t.Run("value through a target that is no directory", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("files/lk/x.yaml"), "groups/billing/files/f.txt": "", "groups/billing/files/x.yaml": filesOpenAPI})
		symlink(t, "f.txt/..", "groups/billing/files/lk")
		equalFindings(t, validateFiles(t), []string{
			`FILE_UNUSED groups/billing/files/x.yaml:1:1 no resource names this file, and no document it names refers to it`,
			`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/files/lk/x.yaml" goes through the symbolic link "groups/billing/files/lk"`,
		})
	})
	// chain links <prefix>0 to <prefix>n-1 in dir in a row, the last to
	// target. 41 links are more than macOS (32) and Linux (40) follow, and
	// fewer than filepath.EvalSymlinks does.
	chain := func(t *testing.T, dir, prefix string, n int, target string) {
		t.Helper()
		for i := 0; i < n; i++ {
			next := fmt.Sprintf("%s%d", prefix, i+1)
			if i == n-1 {
				next = target
			}
			symlink(t, next, filepath.Join(dir, fmt.Sprintf("%s%d", prefix, i)))
		}
	}
	t.Run("-f value through more links than the system follows", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("files/a.yaml"), "groups/billing/files/a.yaml": filesOpenAPI, "drafts/x.yaml": filesOpenAPI, "drafts/b.yaml": draft("c0")})
		chain(t, "drafts", "c", 41, "x.yaml")
		got, exit := run(t, "", "--platform", "platform/", "--source", "groups/", "-f", "drafts/b.yaml")
		if want := "drafts/b.yaml:11:16: error POLICY_FILE_NOT_FOUND apis.invoices.openapi: \"drafts/c0\" does not exist\n"; exit != exitFindings || !strings.HasPrefix(got, want) {
			t.Errorf("exit %d, output\n%s\nwant 1 and %q", exit, got, want)
		}
	})
	t.Run("value into another input through more links than the system follows", func(t *testing.T) {
		sales := strings.NewReplacer("name: billing", "name: sales", "invoices.example.com", "sales.example.com").Replace(filesGroup("../c0/files/x.yaml"))
		filesRepo(t, map[string]string{"x/billing/group.yaml": filesGroup("files/a.yaml"), "x/billing/files/a.yaml": filesOpenAPI, "x/billing/files/x.yaml": filesOpenAPI, "x/sales/group.yaml": sales})
		chain(t, "x", "c", 41, "billing")
		inputs := []string{"--platform", "platform/", "--source", "billing=x/billing/", "--source", "sales=x/sales/"}
		equalFindings(t, validateFiles(t, inputs...), []string{
			`FILE_UNUSED x/billing/files/x.yaml:1:1 no resource names this file, and no document it names refers to it`,
			`FILE_LOCATION x/sales/group.yaml:11:16 apis.invoices.openapi: "x/c0/files/x.yaml" lies outside --source sales=x/sales/`,
		})
	})
	t.Run("value into another input through links above and below its directory", func(t *testing.T) {
		sales := strings.NewReplacer("name: billing", "name: sales", "invoices.example.com", "sales.example.com").Replace(filesGroup("../c0/files/l0"))
		filesRepo(t, map[string]string{"x/billing/group.yaml": filesGroup("files/a.yaml"), "x/billing/files/a.yaml": filesOpenAPI, "x/billing/files/x.yaml": filesOpenAPI, "x/sales/group.yaml": sales})
		chain(t, "x", "c", 21, "billing")
		chain(t, "x/billing/files", "l", 20, "x.yaml")
		inputs := []string{"--platform", "platform/", "--source", "billing=x/billing/", "--source", "sales=x/sales/"}
		equalFindings(t, validateFiles(t, inputs...), []string{
			`FILE_UNUSED x/billing/files/x.yaml:1:1 no resource names this file, and no document it names refers to it`,
			`FILE_LOCATION x/sales/group.yaml:11:16 apis.invoices.openapi: "x/c0/files/l0" lies outside --source sales=x/sales/`,
		})
		wantFiles(t, "x/billing/files/x.yaml", changedRun(t, "x/billing/files/x.yaml\n", inputs...), []string{"x/billing/files/x.yaml"})
	})
	t.Run("-f value back into its own linked directory", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("files/a.yaml"), "groups/billing/files/a.yaml": filesOpenAPI, "drafts/x.yaml": filesOpenAPI,
			"drafts/b1.yaml": draft("x.yaml"), "drafts/b2.yaml": draft("../dlnk/x.yaml"), "drafts/sub/b3.yaml": draft("../../dlnk/x.yaml")})
		symlink(t, "Drafts", "dlnk")
		if _, err := os.Stat("dlnk/x.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		for _, f := range []string{"dlnk/b1.yaml", "dlnk/b2.yaml", "dlnk/sub/b3.yaml"} {
			if got, exit := run(t, "", "--platform", "platform/", "--source", "groups/", "-f", f); exit != exitOK {
				t.Errorf("-f %s: exit %d, output\n%s\nwant 0", f, exit, got)
			}
		}
	})
	t.Run("lines through links the system does not resolve", func(t *testing.T) {
		owner := func(s string) string {
			return strings.Replace(s, "owner: team-billing@example.com", "owner: Team <team-billing@example.com>", 1)
		}
		filesRepo(t, map[string]string{"groups/billing/group.yaml": owner(filesGroup("files/a.yaml")), "groups/billing/files/a.yaml": filesOpenAPI, "lnk/.keep": "", "a/.keep": "", "d/.keep": "", "ok/.keep": ""})
		chain(t, "lnk", "c", 41, "../groups/billing")
		chain(t, "a", "c", 21, "../d")
		chain(t, "d", "b", 20, "../groups/billing")
		chain(t, "ok", "c", 29, "../groups/billing")
		wantFiles(t, "ok/c0/group.yaml", changedRun(t, "ok/c0/group.yaml\n"), []string{"groups/billing/group.yaml"})
		lines := []string{"lnk/c0/group.yaml", "a/c0/b0/group.yaml"}
		if err := os.Symlink("", "e"); err == nil {
			lines = append(lines, "e/groups/billing/group.yaml")
		}
		for _, l := range lines {
			wantFiles(t, l, changedRun(t, l+"\n"), nil)
		}
	})
	t.Run("lines through an input's link in another letter case", func(t *testing.T) {
		group := func(name, openapi string) string {
			return strings.NewReplacer("name: billing", "name: "+name, "invoices.example.com", name+".example.com", "owner: team-billing@example.com", "owner: Team <team-"+name+"@example.com>").Replace(filesGroup(openapi))
		}
		filesRepo(t, map[string]string{"teams/billing/group.yaml": group("billing", "files/x.yaml"), "teams/billing/files/x.yaml": filesOpenAPI, "teams/billing/files/y.yaml": filesOpenAPI, "teams/sales/group.yaml": group("sales", "files/a.yaml"), "teams/sales/files/a.yaml": filesOpenAPI})
		symlink(t, "teams/Billing", "lnk")
		if _, err := os.Stat("lnk/group.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		// Links that no input runs through, to the input's link or through
		// it, lead where it does.
		os.Mkdir("docs", 0o755)
		symlink(t, "../lnk", "docs/b")
		symlink(t, "../lnk/files/x.yaml", "docs/api.yaml")
		symlink(t, "lnk/files", "shared")
		inputs := []string{"--platform", "platform/", "--source", "teams/", "--source", "billing=lnk/"}
		billing := []string{"lnk/files/y.yaml", "lnk/group.yaml"}
		for _, tt := range []struct {
			line string
			want []string
		}{
			{"lnk/group.yaml", billing},
			{"lnk/files/x.yaml", billing},
			{"lnk/files/y.yaml", []string{"lnk/files/y.yaml"}},
			{"lnk/files/gone.yaml", billing},
			{"docs/b/group.yaml", billing},
			{"docs/api.yaml", billing},
			{"shared/x.yaml", billing},
			{"shared/y.yaml", []string{"lnk/files/y.yaml"}},
		} {
			wantFiles(t, tt.line, changedRun(t, tt.line+"\n", inputs...), tt.want)
		}
	})
	t.Run("line through a link whose target names an input's link in another letter case", func(t *testing.T) {
		group := func(name string) string {
			return strings.NewReplacer("name: billing", "name: "+name, "invoices.example.com", name+".example.com", "owner: team-billing@example.com", "owner: Team <team@example.com>").Replace(filesGroup("files/a.yaml"))
		}
		filesRepo(t, map[string]string{"teams/billing/group.yaml": group("billing"), "teams/billing/files/a.yaml": filesOpenAPI, "teams/sales/group.yaml": group("sales"), "teams/sales/files/a.yaml": filesOpenAPI, "docs/.keep": ""})
		symlink(t, "billing", "teams/current")
		symlink(t, "../teams/Current", "docs/cur")
		if _, err := os.Stat("docs/cur/group.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		inputs := []string{"--platform", "platform/", "--source", "teams/", "--source", "billing=teams/current/"}
		for _, l := range []string{"docs/cur/group.yaml", "docs/cur"} {
			target := strings.Replace(l, "docs/cur", "teams/Current", 1)
			wantFiles(t, l, changedRun(t, l+"\n", inputs...), changedRun(t, target+"\n", inputs...))
		}
		if got := changedRun(t, "docs/cur/group.yaml\n", inputs...); !slices.Contains(got, "teams/sales/group.yaml") {
			t.Errorf("docs/cur/group.yaml selects %q, want every group, as a path that does not exist below teams/", got)
		}
	})
	t.Run("lines through a link outside the inputs' paths, target in another letter case", func(t *testing.T) {
		group := func(name, openapi string) string {
			return strings.NewReplacer("name: billing", "name: "+name, "invoices.example.com", strings.ReplaceAll(name, "/", "-")+".example.com", "owner: team-billing@example.com", "owner: Team <team@example.com>").Replace(filesGroup(openapi))
		}
		filesRepo(t, map[string]string{"groups/billing/group.yaml": group("billing", "files/a.yaml"), "groups/billing/files/a.yaml": filesOpenAPI,
			"groups/sales/group.yaml": group("sales", "files/openapi.yaml"), "groups/sales/files/openapi.yaml": filesOpenAPI,
			"groups/sales/orders/group.yaml": group("sales/orders", "files/a.yaml"), "groups/sales/orders/files/a.yaml": filesOpenAPI, "docs/.keep": ""})
		symlink(t, "../groups/sales/files/Openapi.yaml", "docs/api.yaml")
		symlink(t, "groups/sales/Files", "sales-files")
		symlink(t, "groups/Sales", "S2")
		if _, err := os.Stat("docs/api.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		inputs := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
		for _, tt := range [][2]string{
			{"docs/api.yaml", "groups/sales/files/Openapi.yaml"},
			{"sales-files/openapi.yaml", "groups/sales/Files/openapi.yaml"},
			{"S2/gone.yaml", "groups/Sales/gone.yaml"},
		} {
			wantFiles(t, tt[0], changedRun(t, tt[0]+"\n", inputs...), changedRun(t, tt[1]+"\n", inputs...))
		}
		if got := changedRun(t, "docs/api.yaml\n", inputs...); !slices.Contains(got, "groups/sales/orders/group.yaml") {
			t.Errorf("docs/api.yaml selects %q, want sales with its subgroup, as a path that does not exist below the bound source", got)
		}
	})
	t.Run("cycle", func(t *testing.T) {
		filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("c0/x.yaml")})
		symlink(t, "c1", "groups/billing/c0")
		symlink(t, "c0", "groups/billing/c1")
		equalFindings(t, validateFiles(t), []string{
			`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/c0/x.yaml" goes through the symbolic link "groups/billing/c0"`,
		})
	})
	t.Run("absolute target", func(t *testing.T) {
		dir := filesRepo(t, map[string]string{"groups/billing/group.yaml": filesGroup("abs/x.yaml"), "groups/billing/files/x.yaml": filesOpenAPI})
		symlink(t, filepath.Join(dir, "groups", "billing", "files"), "groups/billing/abs")
		equalFindings(t, validateFiles(t), []string{
			`FILE_LOCATION groups/billing/group.yaml:11:16 apis.invoices.openapi: "groups/billing/abs/x.yaml" goes through the symbolic link "groups/billing/abs"`,
		})
		wantFiles(t, "groups/billing/files/x.yaml", changedRun(t, "groups/billing/files/x.yaml\n"), []string{"groups/billing/group.yaml"})
	})
	t.Run("line through a link outside the inputs' paths with an absolute target", func(t *testing.T) {
		owner := strings.Replace(filesGroup("files/a.yaml"), "owner: team-billing@example.com", "owner: Team <team-billing@example.com>", 1)
		dir := filesRepo(t, map[string]string{"groups/billing/group.yaml": owner, "groups/billing/files/a.yaml": filesOpenAPI})
		symlink(t, filepath.Join(dir, "groups", "billing"), "cur")
		for _, l := range []string{"cur/group.yaml", "cur/files/a.yaml", "cur"} {
			wantFiles(t, l, changedRun(t, l+"\n"), []string{"groups/billing/group.yaml"})
		}
	})
	t.Run("input path through a link in another letter case", func(t *testing.T) {
		sales := strings.NewReplacer("name: billing", "name: sales", "invoices.example.com", "sales.example.com", "owner: team-billing@example.com", "owner: Team <team-sales@example.com>").Replace(filesGroup("../../lnk/files/x.yaml"))
		filesRepo(t, map[string]string{
			"teams/billing/group.yaml":   filesGroup("files/a.yaml"),
			"teams/billing/files/a.yaml": filesOpenAPI,
			"teams/billing/files/x.yaml": filesOpenAPI,
			"groups/sales/group.yaml":    sales,
			"drafts/b.yaml":              draft("../lnk/files/x.yaml"),
		})
		symlink(t, "Teams/billing", "lnk")
		if _, err := os.Stat("lnk/group.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		inputs := []string{"--platform", "platform/", "--source", "billing=lnk/", "--source", "sales=groups/sales/"}
		equalFindings(t, validateFiles(t, inputs...), []string{
			`GROUP_OWNER groups/sales/group.yaml:6:10 owner: must be a single e-mail address without display name`,
			`FILE_LOCATION groups/sales/group.yaml:11:16 apis.invoices.openapi: "lnk/files/x.yaml" lies outside --source sales=groups/sales/`,
		})
		wantFiles(t, "lnk/files/x.yaml", changedRun(t, "lnk/files/x.yaml\n", inputs...), []string{"groups/sales/group.yaml"})
		if got, exit := run(t, "", append(inputs, "-f", "drafts/b.yaml")...); exit != exitOK {
			t.Errorf("-f through the link: exit %d, output\n%s\nwant 0", exit, got)
		}
	})
}

// A resource that -f adds reads the files it names wherever they lie, so
// one that cannot be read is exit code 2, with the position in the -f
// input. An unknown --env is found before any named file is read.
func TestFilesUnreadableNamedByAPipedResource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	filesRepo(t, map[string]string{
		"groups/sales/group.yaml":   "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
		"drafts/specs/openapi.yaml": filesOpenAPI,
	})
	if err := os.Chmod("drafts/specs/openapi.yaml", 0o000); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, stderr string
		args         []string
	}{
		{name: "standard input", args: []string{"-f", "-"},
			stderr: "spg: cannot read the file named at <stdin>:11:16: permission denied\n"},
		{name: "unknown env first", args: []string{"-f", "-", "--env", "staging"},
			stderr: `spg: unknown value "staging" for --env: no Environment of that name is among the inputs` + "\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"validate", "--platform", "platform/", "--source", "groups/"}, tt.args...)
			exit := run(args, strings.NewReader(filesGroup("drafts/specs/openapi.yaml")), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || stderr.String() != tt.stderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), tt.stderr)
			}
		})
	}
}

// --base must be a directory that can be read; a FIFO is never opened. The
// checks of exit code 2 below an input come after --base and before the -f
// inputs (spec 001, Exit codes).
func TestScopeBase(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	filesRepo(t, map[string]string{
		"groups/billing/group.yaml":         filesGroup("specs/openapi.yaml"),
		"groups/billing/specs/openapi.yaml": filesOpenAPI,
		"old/groups/billing/group.yaml":     filesGroup("specs/openapi.yaml"),
		"locked/groups/locked.yaml":         "a: 1\n",
	})
	if err := syscall.Mkfifo("fifo", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("unreadable", 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod("unreadable", 0o755) })
	if err := os.Symlink("old", "linked"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod("locked/groups/locked.yaml", 0o000); err != nil {
		t.Fatal(err)
	}
	inputs := []string{"validate", "--platform", "platform/", "--source", "groups/"}
	for _, tt := range []struct {
		name   string
		args   []string
		exit   int
		stderr string
	}{
		{name: "readable directory", args: []string{"--base", "old"}, exit: exitOK},
		{name: "link to a directory", args: []string{"--base", "linked"}, exit: exitOK},
		{name: "FIFO", args: []string{"--base", "fifo"}, exit: exitUsage, stderr: "spg: --base fifo is not a directory\n"},
		{name: "unreadable directory", args: []string{"--base", "unreadable"}, exit: exitUsage, stderr: "spg: cannot read --base unreadable: permission denied\n"},
		{name: "base before a file below an input", args: []string{"--source", "locked/groups/", "--base", "missing"}, exit: exitUsage, stderr: "spg: cannot read --base missing: no such file or directory\n"},
		{name: "file below an input before -f", args: []string{"--source", "locked/groups/", "-f", "missing.yaml"}, exit: exitUsage, stderr: "spg: cannot read locked/groups/locked.yaml: permission denied\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(append(append([]string{}, inputs...), tt.args...), strings.NewReader(""), &stdout, &stderr)
			if exit != tt.exit || stderr.String() != tt.stderr || (exit == exitUsage) != (stdout.Len() == 0) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q", exit, stdout.String(), stderr.String(), tt.exit, tt.stderr)
			}
		})
	}
}

// An -f file that is a symbolic link resolves the paths of an added
// resource from the directory of the path as given, as a file input does.
func TestFilesPipedLink(t *testing.T) {
	filesRepo(t, map[string]string{
		"elsewhere/new.yaml":           strings.Replace(filesGroup("specs/openapi.yaml"), "name: billing", "name: alpha", 1),
		"elsewhere/specs/openapi.yaml": filesOpenAPI,
	})
	if err := os.Mkdir("links", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../elsewhere/new.yaml", "links/new.yaml"); err != nil {
		t.Fatal(err)
	}
	equalFindings(t, validateFiles(t, "--platform", "platform/", "-f", "elsewhere/new.yaml"), nil)
	equalFindings(t, validateFiles(t, "--platform", "platform/", "-f", "links/new.yaml"),
		[]string{`POLICY_FILE_NOT_FOUND links/new.yaml:11:16 apis.invoices.openapi: "links/specs/openapi.yaml" does not exist`})
}

// The files an added -f resource names are read on the same terms as any
// named file: a directory on the path that cannot be listed is exit code
// 2, and a reference with a leading / or through a dot name is not
// followed, so the unreadable files they name are never opened.
func TestFilesPipedOpenOrigin(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	dir := filesRepo(t, map[string]string{
		"groups/sales/group.yaml":    "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
		"drafts/locked/openapi.yaml": filesOpenAPI,
		"drafts/specs/.cache/a.yaml": "type: string\n",
		"drafts/secret/abs.yaml":     "type: string\n",
		"drafts/new.yaml":            strings.Replace(filesGroup("specs/openapi.yaml"), "name: billing", "name: support", 1),
	})
	abs := filepath.Join(dir, "drafts/secret/abs.yaml")
	if err := os.WriteFile("drafts/specs/openapi.yaml", []byte(filesOpenAPI+"components:\n  schemas:\n    A: { $ref: \""+abs+"\" }\n    D: { $ref: .cache/a.yaml }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"drafts/specs/.cache/a.yaml", "drafts/secret/abs.yaml"} {
		if err := os.Chmod(p, 0o000); err != nil {
			t.Fatal(err)
		}
	}
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "groups/", "-f", "drafts/new.yaml"), nil)

	if err := os.Chmod("drafts/locked", 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "drafts/locked"), 0o755) })
	var stdout, stderr bytes.Buffer
	exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "-f", "-"},
		strings.NewReader(filesGroup("drafts/locked/openapi.yaml")), &stdout, &stderr)
	want := "spg: cannot read the file named at <stdin>:11:16: permission denied\n"
	if exit != exitUsage || stdout.Len() > 0 || stderr.String() != want {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), want)
	}
}

// An -f input is a file of its own, also when an input reaches the same
// file: only its own findings are in scope, so the FILE_UNUSED of the file
// as the input reaches it is not, and one syntax error is one finding in
// one file, however -f writes the path (spec 001, -f).
func TestScopePipedDataFile(t *testing.T) {
	dir := filesRepo(t, map[string]string{
		"groups/billing/group.yaml":         filesGroup("specs/openapi.yaml"),
		"groups/billing/specs/openapi.yaml": filesOpenAPI,
		"groups/billing/files/unused.yaml":  "type: object\n",
		"groups/billing/broken.yaml":        "a: [\n",
	})
	symlink(t, "groups", "link")
	abs := filepath.ToSlash(filepath.Join(dir, "groups/billing/files/unused.yaml"))
	for _, tt := range []struct{ source, piped, written string }{
		{"groups/", "groups/billing/files/unused.yaml", "groups/billing/files/unused.yaml"},
		{"groups/", abs, abs},
		{"groups/", "link/billing/files/unused.yaml", "link/billing/files/unused.yaml"},
		{"billing=groups/billing/", abs, abs},
	} {
		equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", tt.source, "-f", tt.piped), []string{
			"SCHEMA " + tt.written + ":1:1 apiVersion is missing",
			"SCHEMA " + tt.written + ":1:1 kind is missing",
		})
	}
	broken := filepath.ToSlash(filepath.Join(dir, "groups/billing/broken.yaml"))
	for _, piped := range []string{"groups/billing/broken.yaml", broken} {
		var stdout, stderr bytes.Buffer
		exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "--now", goldenNow, "-f", piped}, strings.NewReader(""), &stdout, &stderr)
		want := piped + ":2:1: error LOAD_YAML the file is not valid YAML\n1 error, 0 warnings in 1 file (scope: files " + piped + "; environments: none)\n"
		if exit != 1 || stdout.String() != want || stderr.Len() > 0 {
			t.Errorf("-f %s: exit %d, stdout %q, stderr %q; want 1, %q", piped, exit, stdout.String(), stderr.String(), want)
		}
	}
}

// A file input is no -f input: under -f, its file findings stay out of
// scope like those of any file of the inventory. Where --group also brings
// the copy an input reads, both copies are reported, each at its own path
// (spec 001, -f).
func TestScopePipedFileInputs(t *testing.T) {
	dir := filesRepo(t, map[string]string{
		"groups/billing/group.yaml":         filesGroup("specs/openapi.yaml"),
		"groups/billing/specs/openapi.yaml": filesOpenAPI,
		"groups/billing/extra.yaml":         "a: [\n",
		"groups/billing/noname.yaml":        "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata: {}\nspec: {}\n",
		"drafts/sales.yaml":                 strings.NewReplacer("name: billing", "name: sales", "invoices.example.com", "sales.example.com").Replace(filesGroup("../groups/billing/specs/openapi.yaml")),
	})
	equalFindings(t, validateFiles(t, "--platform", "platform/", "--source", "groups/billing/group.yaml",
		"--source", "groups/billing/extra.yaml", "--source", "groups/billing/noname.yaml", "-f", "drafts/sales.yaml"), nil)

	abs := filepath.ToSlash(filepath.Join(dir, "groups/billing/extra.yaml"))
	for _, tt := range []struct {
		piped string
		want  []string
	}{
		{"groups/billing/extra.yaml", []string{"LOAD_YAML groups/billing/extra.yaml:2:1 the file is not valid YAML"}},
		{abs, []string{
			"LOAD_YAML " + abs + ":2:1 the file is not valid YAML",
			"LOAD_YAML groups/billing/extra.yaml:2:1 the file is not valid YAML",
		}},
	} {
		got := validateFiles(t, "--platform", "platform/", "--source", "billing=groups/billing/", "--group", "billing", "-f", tt.piped)
		var loadYAML []string
		for _, f := range got {
			if strings.HasPrefix(f, "LOAD_YAML ") {
				loadYAML = append(loadYAML, f)
			}
		}
		equalFindings(t, loadYAML, tt.want)
	}
}
