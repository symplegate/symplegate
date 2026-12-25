//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The cases of spec 001, --changed-files, Reading the list, that a golden
// case cannot hold: forms of lines, links, FIFOs, directories that cannot
// be listed, and lists that cannot be read.

// changedGroup is a Group whose owner has a display name, so that each
// group in scope shows one GROUP_OWNER.
func changedGroup(name string) string {
	return "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata:\n  name: " + name + "\nspec:\n  owner: Team <team@example.com>\n"
}

// changedRepo writes groups billing, sales and sales/orders, each with an
// error, a platform Policy with an error, the given files, and changes into
// it.
func changedRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	all := map[string]string{
		"groups/billing/group.yaml":      changedGroup("billing"),
		"groups/sales/group.yaml":        changedGroup("sales"),
		"groups/sales/orders/group.yaml": changedGroup("sales/orders"),
		"platform/policies/p.yaml":       "apiVersion: gatewright.org/v1alpha1\nkind: Policy\nmetadata:\n  name: p\nspec:\n  ref: missing@1\n",
		"groups/billing/README.md":       "# billing\n",
	}
	for name, text := range files {
		all[name] = text
	}
	scopeRepo(t, all)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// changedRun runs gwr validate with the list on stdin and returns the files
// the findings point to, each once and sorted, and the exit code.
func changedRun(t *testing.T, list string, args ...string) []string {
	t.Helper()
	if !slices.Contains(args, "--platform") {
		args = append([]string{"--platform", "platform/", "--source", "groups/"}, args...)
	}
	all := append([]string{"validate", "--format", "json", "--now", goldenNow, "--changed-files", "-"}, args...)
	var stdout, stderr bytes.Buffer
	exit := run(all, strings.NewReader(list), &stdout, &stderr)
	if exit == exitUsage || stderr.Len() > 0 {
		t.Fatalf("%q: exit %d, stderr %q", list, exit, stderr.String())
	}
	var r struct{ Findings []fileFinding }
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, f := range r.Findings {
		if !slices.Contains(out, f.File) {
			out = append(out, f.File)
		}
	}
	slices.Sort(out)
	return out
}

const (
	billing = "groups/billing/group.yaml"
	sales   = "groups/sales/group.yaml"
	orders  = "groups/sales/orders/group.yaml"
	policy  = "platform/policies/p.yaml"
)

var allGroups = []string{billing, sales, orders}

func wantFiles(t *testing.T, list string, got, want []string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q selects %q, want %q", list, got, want)
	}
}

// Lines are taken as written: a byte-order mark and a carriage return are
// removed, . and .. segments and doubled / are resolved, and Git quoting is
// decoded. Spaces belong to the path, an absolute path, a file nothing
// reads and a path outside all inputs select nothing, and a path in another
// letter case, or with a trailing / after a file, does not exist.
func TestChangedLineForms(t *testing.T) {
	for _, tt := range []struct {
		name, list string
		want       []string
	}{
		{"byte-order mark and carriage return", "\xef\xbb\xbfgroups/billing/group.yaml\r\n", []string{billing}},
		{"dot segments and doubled slashes", "./groups//billing/./group.yaml\n", []string{billing}},
		{"dot-dot segment", "groups/sales/../billing/group.yaml\n", []string{billing}},
		{"Git quoting", `"groups/caf\303\251/group.yaml"` + "\n", []string{"groups/café/group.yaml"}},
		{"leading space", " groups/billing/group.yaml\n", nil},
		{"file nothing reads", "groups/billing/README.md\n", nil},
		{"outside all inputs", "docs/notes.md\n", nil},
		{"other letter case", "groups/Billing/group.yaml\n", append(slices.Clone(allGroups), "groups/café/group.yaml")},
		{"trailing slash after a file", "groups/billing/group.yaml/\n", append(slices.Clone(allGroups), "groups/café/group.yaml")},
		{"directory below an input", "groups/billing\n", append(slices.Clone(allGroups), "groups/café/group.yaml")},
		{"directory of all inputs", ".\n", append(slices.Clone(allGroups), "groups/café/group.yaml", policy)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, map[string]string{"groups/café/group.yaml": changedGroup("cafe")})
			want := tt.want
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list), want)
		})
	}
	t.Run("absolute path", func(t *testing.T) {
		dir := changedRepo(t, nil)
		list := filepath.Join(dir, billing) + "\n"
		wantFiles(t, list, changedRun(t, list), nil)
	})
}

// A path that does not exist, or a directory, selects by the inputs it
// belongs to: the group of a bound source with its subgroups, the inputs
// that lie in a directory, and under nested inputs the innermost one. The
// Group support in the source of sales (SOURCE_GROUP) belongs to support,
// which only all groups bring into scope.
func TestChangedInputsOfAPath(t *testing.T) {
	bound := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
	nested := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
	for _, tt := range []struct {
		name string
		args []string
		list string
		want []string
	}{
		{"directory that holds bound sources", bound, "groups/\n", allGroups},
		{"directory of a bound source", bound, "groups/billing\n", []string{billing}},
		{"path below a bound source", bound, "groups/sales/orders/gone.yaml\n", []string{sales, orders}},
		{"path below the inner of nested inputs", nested, "groups/sales/gone.yaml\n", []string{sales, orders}},
		{"path below the outer of nested inputs", nested, "groups/gone.yaml\n", append(slices.Clone(allGroups), "groups/sales/extra.yaml")},
		{"path below the shared directory of file inputs", []string{"--platform", "platform/", "--source", "groups/sales/group.yaml", "--source", "groups/sales/extra.yaml"}, "groups/sales/gone.yaml\n", []string{"groups/sales/extra.yaml", sales}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, nil)
			if err := os.WriteFile("groups/sales/extra.yaml", []byte(changedGroup("support")), 0o644); err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(tt.want)
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
}

// A line that names a symbolic link, a path through one or a FIFO selects
// the resources whose values name that path in their text, and otherwise
// nothing; a line that reaches an input through a link selects as the path
// the input names.
func TestChangedLinks(t *testing.T) {
	named := changedGroup("billing") + "  apis:\n    a:\n      host: a.example.com\n      upstream: https://a.internal\n      openapi: link.json\n"
	for _, tt := range []struct {
		name, list string
		want       []string
	}{
		{"link that a value names", "groups/billing/link.json\n", []string{billing}},
		{"link that nothing names", "groups/sales/alias.yaml\n", nil},
		{"path through a linked directory", "groups/sales/specs/x.json\n", nil},
		{"FIFO", "groups/sales/pipe\n", nil},
		{"input reached through a link", "linked/sales/group.yaml\n", []string{sales, orders}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, map[string]string{
				billing:                       named,
				"groups/billing/files/x.json": "{}\n",
				"groups/sales/files/x.json":   "{}\n",
			})
			symlink(t, "files/x.json", "groups/billing/link.json")
			symlink(t, "group.yaml", "groups/sales/alias.yaml")
			symlink(t, "files", "groups/sales/specs")
			symlink(t, "groups", "linked")
			if err := syscall.Mkfifo("groups/sales/pipe", 0o644); err != nil {
				t.Fatal(err)
			}
			wantFiles(t, tt.list, changedRun(t, tt.list), tt.want)
		})
	}
}

// A path below a directory that cannot be listed counts as a path that does
// not exist. Only next to a file input can it occur: below a directory
// input such a directory stops the walk (exit code 2).
func TestChangedUnlistable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists every directory")
	}
	for _, tt := range []struct {
		name string
		args []string
		want []string
	}{
		{"unbound file input", []string{"--platform", "platform/", "--source", billing}, []string{billing}},
		{"bound file input", []string{"--platform", "platform/", "--source", "billing=" + billing, "--source", "sales=groups/sales/"}, []string{billing}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, nil)
			if err := os.Mkdir("groups/billing/locked", 0o311); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod("groups/billing/locked", 0o755) })
			list := "groups/billing/locked/x.yaml\n"
			wantFiles(t, list, changedRun(t, list, tt.args...), tt.want)
		})
	}
}

// Lines are looked up among the files of the inputs: an -f input selects
// nothing more unless an input reaches the same file, and a resource that
// -f pipes does not name files.
func TestChangedPiped(t *testing.T) {
	invoices := "  apis:\n    invoices:\n      host: invoices.example.com\n      upstream: https://invoices.internal\n      plans: { gold: {} }\n"
	contract := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: sales/orders:app\n  api: billing:invoices\n  plan: platinum\n"
	piped := changedGroup("billing") + invoices + "      openapi: files/x.json\n"
	for _, tt := range []struct {
		name  string
		files map[string]string
		list  string
		args  []string
		want  []string
	}{
		{"-f input", nil, "drafts/support.yaml\n", []string{"-f", "drafts/support.yaml"}, []string{"drafts/support.yaml"}},
		{"-f of a file of an input", nil, "groups/sales/group.yaml\n", []string{"-f", "groups/sales/group.yaml"}, []string{"groups/billing/contracts/c.yaml", sales, orders}},
		{"file only a piped resource names", nil, "groups/billing/files/x.json\n", []string{"-f", "drafts/billing.yaml"}, []string{"drafts/billing.yaml"}},
		{"file a loaded resource names", map[string]string{billing: piped}, "groups/billing/files/x.json\n", nil, []string{"groups/billing/contracts/c.yaml", billing}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				billing:                           changedGroup("billing") + invoices,
				"groups/billing/files/x.json":     "{}\n",
				"groups/billing/contracts/c.yaml": contract,
				"groups/sales/orders/group.yaml":  changedGroup("sales/orders") + "  clients: { app: {} }\n",
				"drafts/support.yaml":             changedGroup("support"),
				"drafts/billing.yaml":             piped,
			}
			for k, v := range tt.files {
				files[k] = v
			}
			changedRepo(t, files)
			args := append([]string{"--platform", "platform/", "--source", "groups/"}, tt.args...)
			wantFiles(t, tt.list, changedRun(t, tt.list, args...), tt.want)
		})
	}
}

// A list that cannot be read or holds content that is not a list of paths
// is exit code 2; a FIFO is read like a file.
func TestChangedListExitCode2(t *testing.T) {
	changedRepo(t, nil)
	if err := os.WriteFile("locked.txt", nil, 0o000); err != nil {
		t.Fatal(err)
	}
	inputs := []string{"validate", "--platform", "platform/", "--source", "groups/"}
	tests := []struct{ name, file, stdin, stderr string }{
		{"NUL byte", "-", "groups/billing/group.yaml\nx\x00y\n", "gwr: cannot read --changed-files -: line 2 holds a NUL byte\n"},
		{"quoted line that does not decode", "-", `"a\qb"` + "\n", "gwr: cannot read --changed-files -: line 1 is quoted but does not decode as Git quotes paths\n"},
	}
	if os.Geteuid() != 0 {
		tests = append(tests, struct{ name, file, stdin, stderr string }{"unreadable", "locked.txt", "", "gwr: cannot read --changed-files locked.txt: permission denied\n"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(append(slices.Clone(inputs), "--changed-files", tt.file), strings.NewReader(tt.stdin), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || stderr.String() != tt.stderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), tt.stderr)
			}
		})
	}
	t.Run("FIFO", func(t *testing.T) {
		if err := syscall.Mkfifo("list", 0o644); err != nil {
			t.Fatal(err)
		}
		go func() {
			f, err := os.OpenFile("list", os.O_WRONLY, 0)
			if err == nil {
				f.WriteString(billing + "\n")
				f.Close()
			}
		}()
		var stdout, stderr bytes.Buffer
		exit := run(append(slices.Clone(inputs), "--format", "json", "--now", goldenNow, "--changed-files", "list"), strings.NewReader(""), &stdout, &stderr)
		if exit != exitFindings || !strings.Contains(stdout.String(), `"file": "groups/billing/group.yaml"`) || strings.Contains(stdout.String(), sales) {
			t.Errorf("exit %d, stdout %s, stderr %q; want billing only", exit, stdout.String(), stderr.String())
		}
	})
}

// --context platform: a reference into a group that is not loaded is
// SCOPE_UNCHECKED, also into a subgroup of a loaded group, while a Group
// that the load stage leaves out counts as loaded and a missing name in a
// loaded group stays REF_NOT_FOUND. Every client and host in scope gets a
// SCOPE_UNCHECKED, also next to a duplicate, but not one that SCHEMA
// leaves out. The last --context given counts.
func TestContextPlatform(t *testing.T) {
	src := caseRepo(t, "exemption-expired-still-checked")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	group, err := os.ReadFile("groups/billing/group.yaml")
	if err != nil {
		t.Fatal(err)
	}
	contract := "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: %s\n  api: billing:invoices\n  plan: gold\n"
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text := strings.NewReplacer(
		"    billing-app: {}\n", "    billing-app: {}\n    dup: { clientId: billing-app }\n    bad: { clientId: 5 }\n",
		`scope: { api: "*" }`, `scope: { api: "billing/reports:reports" }`,
		"expires: 2027-05-31", "expires: 2027-06-30",
	).Replace(string(group))
	write("groups/billing/group.yaml", text)
	write("groups/billing/contracts/a.yaml", strings.Replace(contract, "%s", "sales/orders:app", 1))
	write("groups/billing/contracts/b.yaml", strings.Replace(contract, "%s", "billing:missing", 1))
	write("groups/billing/contracts/c.yaml", strings.Replace(contract, "%s", "left:app", 1))
	write("groups/left/group.yaml", "apiVersion: gatewright.org/v1\nkind: Group\nmetadata:\n  name: left\nspec:\n  owner: team-left@example.com\n")
	only := func(got []string) []string {
		var out []string
		for _, f := range got {
			code, _, _ := strings.Cut(f, " ")
			if code == "SCOPE_UNCHECKED" || code == "REF_NOT_FOUND" || code == "CLIENT_ID_DUPLICATE" {
				out = append(out, f)
			}
		}
		return out
	}
	inputs := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "groups/left/"}
	equalFindings(t, only(validateFiles(t, append([]string{"--context", "platform"}, inputs...)...)), []string{
		`SCOPE_UNCHECKED groups/billing/contracts/a.yaml:4:11 client: group "sales/orders" is not loaded, so client "app" is not checked`,
		`REF_NOT_FOUND groups/billing/contracts/b.yaml:4:11 client: client "missing" does not exist in group billing`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:8:5 clients.billing-app: client billing:billing-app is not compared with the clients of the groups that are not loaded`,
		`CLIENT_ID_DUPLICATE groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:billing-app has the same clientId`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:dup is not compared with the clients of the groups that are not loaded`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:13:13 apis.invoices.host: api billing:invoices is not compared with the hosts of the groups that are not loaded`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:26:21 exemptions.slow.scope.api: group "billing/reports" is not loaded, so api "reports" is not checked`,
	})
	equalFindings(t, only(validateFiles(t, append([]string{"--context", "platform", "--context", "repository"}, inputs...)...)), []string{
		`REF_NOT_FOUND groups/billing/contracts/a.yaml:4:11 client: group "sales/orders" does not exist`,
		`REF_NOT_FOUND groups/billing/contracts/b.yaml:4:11 client: client "missing" does not exist in group billing`,
		`CLIENT_ID_DUPLICATE groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:billing-app has the same clientId`,
		`REF_NOT_FOUND groups/billing/group.yaml:26:21 exemptions.slow.scope.api: group "billing/reports" does not exist`,
	})
}
