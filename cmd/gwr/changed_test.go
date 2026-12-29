//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The cases of spec 001, --changed-files and --context platform, that a
// golden case cannot hold: forms of lines, links, FIFOs, directories that
// cannot be listed, lists that cannot be read, and rows checked over many
// variants of one repository.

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
		for _, list := range []string{filepath.Join(dir, billing) + "\n", "/" + billing + "\n"} {
			wantFiles(t, list, changedRun(t, list), nil)
		}
	})
	// A trailing / after the path of a file input names a directory that
	// does not exist below that input, not the resource file.
	t.Run("trailing slash after a file input", func(t *testing.T) {
		changedRepo(t, nil)
		list := billing + "/\n"
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", billing, "--source", "groups/sales/"), []string{billing, sales, orders})
	})
}

// A path that does not exist, or a directory, selects by the inputs it
// belongs to: the group of a bound source with its subgroups, the inputs
// that lie in a directory, also a file input whose file lies directly in
// it, and under nested inputs the innermost one. Below a name that starts
// with ".", nothing is read, so such a path selects nothing unless an
// input lies in it. The Group support in the source of sales
// (SOURCE_GROUP) belongs to support, which only all groups bring into
// scope.
func TestChangedInputsOfAPath(t *testing.T) {
	bound := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
	nested := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
	fileInDir := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "support=groups/billing/extra/support.yaml"}
	dotPlatform := []string{"--platform", "groups/.config/platform/", "--source", "groups/"}
	unbound := append(slices.Clone(allGroups), "groups/sales/extra.yaml")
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
		{"directory under nested inputs", nested, "groups/sales\n", []string{sales, orders}},
		{"directory below the outer of nested inputs", nested, "groups/billing\n", unbound},
		{"directory of a file input in a directory input", fileInDir, "groups/billing/extra\n", []string{billing, "groups/billing/extra/support.yaml"}},
		{"directory of a file input, with a slash", fileInDir, "groups/billing/extra/\n", []string{billing, "groups/billing/extra/support.yaml"}},
		{"path next to a file input in a directory input", fileInDir, "groups/billing/extra/gone.yaml\n", []string{billing}},
		{"directory whose name starts with a dot", nil, "groups/.hidden\n", nil},
		{"file below a dot directory", nil, "groups/.hidden/a.yaml\n", nil},
		{"missing path through a dot name", nil, "groups/billing/.old/group.yaml\n", nil},
		{"missing path with a dot name below a bound source", bound, "groups/billing/.old/group.yaml\n", nil},
		{"dot directory that holds an input", dotPlatform, "groups/.config\n", append(slices.Clone(unbound), "groups/.config/platform/policies/p.yaml")},
		{"directory above a dot directory that holds an input", dotPlatform, "groups\n", append(slices.Clone(unbound), "groups/.config/platform/policies/p.yaml")},
		{"file in an input below a dot directory", dotPlatform, "groups/.config/platform/policies/p.yaml\n", append(slices.Clone(unbound), "groups/.config/platform/policies/p.yaml")},
		{"missing path in an input below a dot directory", dotPlatform, "groups/.config/platform/gone.yaml\n", append(slices.Clone(unbound), "groups/.config/platform/policies/p.yaml")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, map[string]string{
				"groups/billing/extra/support.yaml":       changedGroup("support"),
				"groups/.hidden/a.yaml":                   changedGroup("hidden"),
				"groups/.config/platform/policies/p.yaml": "apiVersion: gatewright.org/v1alpha1\nkind: Policy\nmetadata:\n  name: p\nspec:\n  ref: missing@1\n",
			})
			if err := os.WriteFile("groups/sales/extra.yaml", []byte(changedGroup("support")), 0o644); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(tt.args, fileInDir) {
				// Only an input of its own keeps groups/billing/extra
				// apart from the second Group support.
				if err := os.RemoveAll("groups/billing/extra"); err != nil {
					t.Fatal(err)
				}
			}
			want := slices.Clone(tt.want)
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
}

// A line that names a symbolic link, also one whose target does not exist,
// a path through one, or a FIFO selects the resources whose values name
// that path in their text, and otherwise nothing; a link below an input
// does not lead into another input unless the input's path as written runs
// through it. A line that reaches an input through links up to its
// directory selects as the path the input names, whatever the names of the
// links, and a line that names a file input selects it, also if it is a
// link.
func TestChangedLinks(t *testing.T) {
	named := changedGroup("billing") + "  apis:\n    a:\n      host: a.example.com\n      upstream: https://a.internal\n      openapi: link.json\n"
	bound := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
	nested := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
	throughAlias := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/alias/"}
	linkInput := []string{"--platform", "platform/", "--source", "billing=inputs/billing.yaml"}
	short := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=s/"}
	long := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=sales-through-a-long-link/"}
	linkedPlatform := []string{"--platform", "pl/", "--source", "groups/"}
	throughOrders := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales/orders=groups/alias/orders/"}
	throughCurrent := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales/orders=groups/current/orders/"}
	for _, tt := range []struct {
		name, list string
		args       []string
		want       []string
	}{
		{"link that a value names", "groups/billing/link.json\n", nil, []string{billing}},
		{"link that nothing names", "groups/sales/alias.yaml\n", nil, nil},
		{"link whose target does not exist", "groups/sales/dangling.json\n", nil, nil},
		{"path through a linked directory", "groups/sales/specs/x.json\n", nil, nil},
		{"missing path through a linked directory", "groups/sales/specs/gone.json\n", nil, nil},
		{"FIFO", "groups/sales/pipe\n", nil, nil},
		{"input reached through a link", "linked/sales/group.yaml\n", nil, []string{sales, orders}},
		{"missing path reached through a link", "linked/sales/gone.yaml\n", bound, []string{sales, orders}},
		{"link below an input into a nested input", "groups/alias/group.yaml\n", nested, nil},
		{"missing path through a link into a nested input", "groups/alias/gone.yaml\n", nested, nil},
		{"link below an input that a nested input names", "groups/alias/gone.yaml\n", throughAlias, []string{"groups/alias/group.yaml", "groups/alias/orders/group.yaml"}},
		{"file input that is a link", "inputs/billing.yaml\n", linkInput, []string{"inputs/billing.yaml"}},
		{"target of a file input that is a link", "groups/billing/group.yaml\n", linkInput, nil},
		{"input through a link with a short name", "groups/sales/gone.yaml\n", short, []string{"s/group.yaml", "s/orders/group.yaml"}},
		{"directory that an input lies in through a link", "groups\n", short, []string{billing, "s/group.yaml", "s/orders/group.yaml"}},
		{"directory above the target of a file input that is a link", "groups/billing\n", linkInput, nil},
		{"link that an input's path runs through, to no input directory", "groups/alias\n", throughOrders, []string{billing, sales, "groups/alias/orders/group.yaml"}},
		{"missing path through a link that an input's path runs through", "groups/alias/gone.yaml\n", throughOrders, []string{billing, sales, "groups/alias/orders/group.yaml"}},
		// archive/sales/orders/group.yaml holds the Group sales/orders as
		// well, so the row selects both copies.
		{"link that an input's path runs through, out of the outer input", "groups/current\n", throughCurrent, []string{"groups/current/orders/group.yaml", orders}},
		{"missing path through a link that an input's path runs through, out of the outer input", "groups/current/gone.yaml\n", throughCurrent, nil},
		{"link outside the inputs to below an input", "s/group.yaml\n", nil, []string{sales, orders}},
		{"missing path through a link outside the inputs to below an input", "s/gone.yaml\n", nil, allGroups},
		{"link outside the inputs to a directory below an input", "s\n", nil, allGroups},
		{"link whose target leads out of another link to an input", "out/group.yaml\n", nil, []string{billing}},
		{"path through a link whose target reads like itself", "loop/group.yaml\n", nil, nil},
		{"input through a link with a long name", "groups/sales/gone.yaml\n", long, []string{"sales-through-a-long-link/group.yaml", "sales-through-a-long-link/orders/group.yaml"}},
		{"platform through a link", "platform/policies/p.yaml\n", linkedPlatform, append(slices.Clone(allGroups), "pl/policies/p.yaml")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, map[string]string{
				billing:                       named,
				"groups/billing/files/x.json": "{}\n",
				"groups/sales/files/x.json":   "{}\n",
			})
			symlink(t, "files/x.json", "groups/billing/link.json")
			symlink(t, "group.yaml", "groups/sales/alias.yaml")
			symlink(t, "../../shared/none.json", "groups/sales/dangling.json")
			symlink(t, "files", "groups/sales/specs")
			symlink(t, "sales", "groups/alias")
			symlink(t, "groups", "linked")
			// For the system, out is groups/billing, and loop is deep/loop.
			write(t, "deep/x/y", "")
			write(t, "deep/loop/group.yaml", "")
			symlink(t, "deep/x", "x")
			symlink(t, "x/../loop", "loop")
			symlink(t, "groups/sales", "gs")
			symlink(t, "gs/../billing", "out")
			symlink(t, "groups/sales", "s")
			symlink(t, "groups/sales", "sales-through-a-long-link")
			symlink(t, "platform", "pl")
			if err := os.MkdirAll("archive/sales/orders", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("archive/sales/orders/group.yaml", []byte(changedGroup("sales/orders")), 0o644); err != nil {
				t.Fatal(err)
			}
			symlink(t, "../archive/sales", "groups/current")
			if err := os.Mkdir("inputs", 0o755); err != nil {
				t.Fatal(err)
			}
			symlink(t, "../groups/billing/group.yaml", "inputs/billing.yaml")
			if err := syscall.Mkfifo("groups/sales/pipe", 0o644); err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(tt.want)
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
}

// A data file that is used selects the resources that name it: a
// contract whose overrides name it; a platform resource and all groups,
// also for a document of a platform kind in a source; the group of a
// group.<env>.yaml without its subgroups. It does so also when the value
// that names it has a location problem, when the document that names it
// is left out by the load stage, and when the file is a .yaml file that
// is not valid YAML. Such a file that nothing uses selects as a resource
// file that LOAD_YAML leaves out.
func TestChangedDataFiles(t *testing.T) {
	const (
		contract = "groups/billing/contracts/c.yaml"
		legacy   = "groups/legacy/group.yaml"
		inSource = "groups/sales/waf.yaml"
		env      = "platform/environments/prod.yaml"
		waf      = "platform/policies/waf.yaml"
	)
	// All groups: every Group and Contract, not the Policy in a source.
	groups := []string{billing, sales, orders, legacy, contract}
	h := "apiVersion: gatewright.org/v1alpha1\n"
	def := func(name, props string) string {
		return h + "kind: PolicyDefinition\nmetadata:\n  name: " + name + "\n  version: 1.0.0\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema:\n      type: object\n      additionalProperties: false\n      properties:\n" + props + "  implementation:\n    type: extProc\n    service: " + name + "\n    timeout: 200ms\n    onFailure: deny\n    needs: [requestHeaders]\n    local:\n      image: registry.internal/policy:1.0.0\n      digest: sha256:0000000000000000000000000000000000000000000000000000000000000000\n"
	}
	api := func(name, extra string) string {
		return "    " + name + ":\n      host: " + name + ".example.com\n      upstream: https://" + name + ".internal\n" + extra
	}
	files := map[string]string{
		"platform/policy-definitions/gwr-rate-limit/1.0.0.yaml": def("gwr-rate-limit", "        requests: { type: integer }\n        per: { type: string }\n        allowList: { type: string, x-type: file }\n"),
		"platform/policy-definitions/waf/1.0.0.yaml":            def("waf", "        rules: { type: string, x-type: file, default: ../../files/default.conf }\n"),
		"platform/files/default.conf":                           "default\n",
		"platform/files/policy.conf":                            "policy\n",
		"platform/files/root.json":                              "{}\n",
		env:                                                     h + "kind: Environment\nmetadata:\n  name: prod\nspec:\n  secretStore: { type: env }\n  trust:\n    signers:\n      - name: ci\n        keyless:\n          issuer: https://token.actions.githubusercontent.com\n          subject: https://github.com/org/repo/.github/workflows/release.yaml@refs/heads/main\n          trustedRoot: ../files/root.json\n",
		waf:                                                     h + "kind: Policy\nmetadata:\n  name: waf\nspec:\n  ref: waf@1\n  config: { rules: ../files/policy.conf, bogus: 1 }\n",
		inSource:                                                h + "kind: Policy\nmetadata:\n  name: inline\nspec:\n  ref: waf@1\n  config: { rules: files/inline.conf }\n",
		"groups/sales/files/inline.conf":                        "inline\n",
		billing: changedGroup("billing") + "  apis:\n" +
			api("invoices", "      plans: { gold: { rateLimit: { requests: 1, per: 1s } } }\n") +
			api("bad", "      openapi: files/bad.yaml\n") +
			api("escape", "      openapi: ../sales/files/out.json\n") +
			api("dot", "      openapi: .hidden/x.json\n"),
		"groups/billing/files/bad.yaml":        "a: [\n",
		"groups/billing/files/unused-bad.yaml": "a: [\n",
		"groups/billing/.hidden/x.json":        "{}\n",
		"groups/sales/files/out.json":          "{}\n",
		contract:                               h + "kind: Contract\nspec:\n  client: sales/orders:app\n  api: billing:invoices\n  plan: platinum\n  overrides: { allowList: ../files/allow.txt }\n",
		"groups/billing/files/allow.txt":       "allow\n",
		sales:                                  changedGroup("sales") + "  policies:\n    named: { ref: waf@1, config: { rules: files/base.conf } }\n",
		"groups/sales/files/base.conf":         "base\n",
		"groups/sales/group.prod.yaml":         h + "kind: GroupOverride\nmetadata:\n  group: sales\n  environment: prod\nspec:\n  policies:\n    named: { config: { rules: files/prod.conf } }\n",
		"groups/sales/files/prod.conf":         "prod\n",
		orders:                                 changedGroup("sales/orders") + "  clients: { app: {} }\n",
		legacy:                                 strings.Replace(changedGroup("legacy"), "v1alpha1", "v1", 1) + "  apis:\n" + api("legacy", "      openapi: files/l.json\n"),
		"groups/legacy/files/l.json":           "{}\n",
	}
	bound := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
	nested := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
	for _, tt := range []struct {
		name, list string
		args       []string
		want       []string
	}{
		{"named by the overrides of a contract", "groups/billing/files/allow.txt\n", nil, []string{contract}},
		{"named by a trusted root", "platform/files/root.json\n", nil, append(slices.Clone(groups), env)},
		{"named by the default of a definition", "platform/files/default.conf\n", nil, groups},
		{"named by the config of a Policy", "platform/files/policy.conf\n", nil, append(slices.Clone(groups), waf)},
		{"named by a Policy in a source", "groups/sales/files/inline.conf\n", nil, append(slices.Clone(groups), inSource)},
		{"named by a group.<env>.yaml", "groups/sales/files/prod.conf\n", nil, []string{sales}},
		{"used and not valid YAML", "groups/billing/files/bad.yaml\n", nil, []string{billing, contract}},
		{"named from outside its bound source", "groups/sales/files/out.json\n", bound, []string{billing, contract, "groups/billing/files/unused-bad.yaml"}},
		{"named in a nested input", "groups/sales/files/out.json\n", nested, []string{billing, contract}},
		{"named through a dot name", "groups/billing/.hidden/x.json\n", nil, []string{billing, contract}},
		{"named by a document the load stage leaves out", "groups/legacy/files/l.json\n", nil, []string{legacy}},
		{"unused and not valid YAML", "groups/billing/files/unused-bad.yaml\n", nil, append(slices.Clone(groups), "groups/billing/files/unused-bad.yaml")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, files)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
}

// Documents whose identity cannot be read, also those in a file that
// LOAD_YAML leaves out for anything but a syntax error, take part as
// written and select the unit of their file: in a bound source the group of
// the source without its subgroups, otherwise the file itself. A listed
// file brings its own findings into scope next to the rows of its readable
// resources: the Group in two.yaml has no finding, its second document
// lacks kind. All groups bring the findings of the files in bound sources.
func TestChangedUnreadableDocuments(t *testing.T) {
	const (
		extra    = "groups/billing/extra.yaml"
		override = "groups/billing/group.prod.yaml"
		reports  = "groups/billing/reports/group.yaml"
		anon     = "platform/environments/anon.yaml"
		two      = "groups/sales/two.yaml"
		left     = "groups/sales/orders/legacy.yaml"
		noClient = "groups/sales/c2.yaml"
		anchored = "groups/sales/ly.yaml"
		broken   = "groups/billing/broken.yaml"
		unused   = "groups/billing/files/unused.yaml"
	)
	h := "apiVersion: gatewright.org/v1alpha1\n"
	files := map[string]string{
		"platform/environments/prod.yaml":                       h + "kind: Environment\nmetadata:\n  name: prod\nspec:\n  secretStore: { type: env }\n",
		"platform/policy-definitions/gwr-rate-limit/1.0.0.yaml": h + "kind: PolicyDefinition\nmetadata:\n  name: gwr-rate-limit\n  version: 1.0.0\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema: { type: object }\n  implementation:\n    type: wasm\n    image: registry.internal/policy:1.0.0\n    digest: sha256:0000000000000000000000000000000000000000000000000000000000000000\n",
		anon:                             h + "kind: Environment\nmetadata: {}\nspec:\n  secretStore: { type: env }\n  trust:\n    signers:\n      - name: ci\n        keyless:\n          issuer: https://token.actions.githubusercontent.com\n          subject: https://github.com/org/repo/.github/workflows/release.yaml@refs/heads/main\n          trustedRoot: ../files/anon-root.json\n",
		"platform/files/anon-root.json":  "{}\n",
		extra:                            h + "kind: Group\nmetadata: {}\nspec:\n  owner: team@example.com\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      openapi: files/spec.json\n",
		"groups/billing/files/spec.json": "{}\n",
		override:                         h + "kind: GroupOverride\nmetadata:\n  group: &g billing\n  environment: prod\nspec:\n  apis:\n    x:\n      openapi: files/ov.json\n",
		"groups/billing/files/ov.json":   "{}\n",
		reports:                          changedGroup("billing/reports"),
		two:                              h + "kind: Group\nmetadata:\n  name: sales/two\nspec: {}\n---\n" + h + "metadata:\n  name: x\n",
		left:                             "apiVersion: gatewright.org/v1\nkind: Contract\nspec:\n  client: billing:batch\n  api: sales/orders:orders\n  plan: gold\n",
		noClient:                         h + "kind: Contract\nspec:\n  api: billing:invoices\n  plan: gold\n",
		anchored:                         h + "kind: Contract\nspec:\n  client: billing:batch\n  api: far:x\n  plan: gold\n  reason: a\n  reason: b\n  overrides: { requests: 1 }\n",
		broken:                           "a: [\n",
		unused:                           "a: 1\n",
	}
	bound := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
	for _, tt := range []struct {
		name, list string
		args       []string
		want       []string
	}{
		{"data file named by a Group without name, bound", "groups/billing/files/spec.json\n", bound, []string{billing, extra, override, broken, unused}},
		{"data file named by a Group without name", "groups/billing/files/spec.json\n", nil, []string{extra}},
		{"data file named by an Environment without name", "platform/files/anon-root.json\n", nil, []string{anon}},
		{"data file named in a file LOAD_YAML leaves out, bound", "groups/billing/files/ov.json\n", bound, []string{billing, extra, override, broken, unused}},
		{"data file named in a file LOAD_YAML leaves out", "groups/billing/files/ov.json\n", nil, []string{override}},
		{"listed file with a document without kind", two + "\n", nil, []string{two}},
		{"group referenced by contracts the load stage leaves out", billing + "\n", nil, []string{billing, reports, left, noClient, anchored}},
		{"group referenced by a contract LOAD_YAML leaves out, bound", billing + "\n", bound, []string{billing, extra, override, reports, broken, unused, sales, anchored, two, noClient, left}},
		{"gwr-rate-limit and a contract LOAD_YAML leaves out", "platform/policy-definitions/gwr-rate-limit/1.0.0.yaml\n", nil, []string{anchored}},
		{"gwr-rate-limit and a contract LOAD_YAML leaves out, bound", "platform/policy-definitions/gwr-rate-limit/1.0.0.yaml\n", bound, []string{sales, anchored, two, noClient}},
		{"resource file LOAD_YAML leaves out for an anchor, bound", override + "\n", bound, []string{billing, extra, override, reports, broken, unused, sales, anchored, two, noClient, left}},
		{"resource file LOAD_YAML leaves out for a duplicate key", anchored + "\n", nil, []string{billing, extra, override, reports, broken, sales, orders, two, left, noClient, anchored, unused}},
		{"all groups with bound sources", "platform/environments/prod.yaml\n", bound, []string{billing, extra, override, reports, broken, unused, sales, orders, two, left, noClient, anchored}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, files)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			want = slices.Compact(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
}

// Which file a value names, and which input a path belongs to, are decided
// by directory identity, so a used data file selects the resources that
// name it however the inputs spell their directories: next to a file
// input, from another bound source, also written through a link or in
// another letter case, and through a reference that leaves the input.
func TestChangedNamedAcrossInputs(t *testing.T) {
	api := func(name, value string) string {
		return "  apis:\n    " + name + ":\n      host: " + name + ".example.com\n      upstream: https://" + name + ".internal\n      openapi: " + value + "\n"
	}
	t.Run("used file next to a file input", func(t *testing.T) {
		changedRepo(t, map[string]string{billing: changedGroup("billing") + api("a", "specs/x.json"), "groups/billing/specs/x.json": "{}\n"})
		list := "groups/billing/specs/x.json\n"
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing="+billing, "--source", "sales=groups/sales/"), []string{billing})
	})
	for _, spelling := range []string{"groups/sales/", "s/", "Groups/sales/"} {
		t.Run("value into a bound source written as "+spelling, func(t *testing.T) {
			changedRepo(t, map[string]string{billing: changedGroup("billing") + api("a", "../sales/files/x.yaml"), "groups/sales/files/x.yaml": filesOpenAPI})
			symlink(t, "groups/sales", "s")
			if _, err := os.Stat("Groups/sales/group.yaml"); err != nil && spelling == "Groups/sales/" {
				t.Skip("the file system compares letter case")
			}
			list := "groups/sales/files/x.yaml\n"
			wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales="+spelling), []string{billing})
		})
	}
	// A link, a dot name and a file next to a file input are found only
	// by their path, which the value writes from its own input.
	for _, spelling := range []string{"groups/sales/", "s/", "Groups/sales/"} {
		t.Run("path the inventory does not hold, in a bound source written as "+spelling, func(t *testing.T) {
			changedRepo(t, map[string]string{
				billing:                       changedGroup("billing") + api("a", "../sales/link.json") + "    b:\n      host: b.example.com\n      upstream: https://b.internal\n      openapi: ../sales/.hidden/x.json\n",
				"groups/sales/files/x.json":   "{}\n",
				"groups/sales/.hidden/x.json": "{}\n",
			})
			symlink(t, "files/x.json", "groups/sales/link.json")
			symlink(t, "groups/sales", "s")
			if _, err := os.Stat("Groups/sales/group.yaml"); err != nil && spelling == "Groups/sales/" {
				t.Skip("the file system compares letter case")
			}
			args := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=" + spelling}
			for _, line := range []string{"groups/sales/link.json", "groups/sales/.hidden/x.json"} {
				wantFiles(t, line, changedRun(t, line+"\n", args...), []string{billing})
			}
		})
	}
	t.Run("file next to a file input written through a link", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                   changedGroup("billing") + api("a", "../sales/data.json"),
			"groups/sales/extra.yaml": changedGroup("extra"),
			"groups/sales/data.json":  "{}\n",
		})
		symlink(t, "groups/sales", "s")
		list := "groups/sales/data.json\n"
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "extra=s/extra.yaml"), []string{billing})
	})
	// The text of a value that leaves its input may run through a link
	// above every input directory; it still uses the file it names.
	t.Run("value through a link above every input directory", func(t *testing.T) {
		changedRepo(t, map[string]string{
			orders:                      changedGroup("sales/orders") + api("c", "../files/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		symlink(t, "groups/sales", "s")
		args := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales/orders=s/orders/"}
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				t.Errorf("unexpected %s", f)
			}
		}
		list := "groups/sales/files/x.yaml\n"
		wantFiles(t, list, changedRun(t, list, args...), []string{"s/orders/group.yaml"})
	})
	// A path into another input must match its entries exactly: one in
	// another letter case uses no file, which stays unused.
	t.Run("value into another input in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../sales/Files/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		if _, err := os.Stat("groups/sales/Files/x.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		list := "groups/sales/files/x.yaml\n"
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"), []string{"groups/sales/files/x.yaml"})
	})
	// Letter case never leads into another input: a segment in another
	// case between the naming input and the other input uses no file.
	t.Run("value whose segment to another input is in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../Sales/files/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		if _, err := os.Stat("groups/Sales/files/x.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		args := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
		var unused []string
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				unused = append(unused, strings.SplitN(f, " ", 3)[1])
			}
		}
		equalFindings(t, unused, []string{"groups/sales/files/x.yaml:1:1"})
		for _, line := range []string{"groups/sales/files/x.yaml", "groups/Sales/files/x.yaml"} {
			list := line + "\n"
			wantFiles(t, list, changedRun(t, list, args...), []string{"groups/sales/files/x.yaml"})
		}
	})
	// The retry with links resolved checks the letter case that the value
	// writes before the link is resolved.
	t.Run("value through a link in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../../F/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		symlink(t, "groups/sales/files", "f")
		if _, err := os.Stat("F/x.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		args := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
		var unused []string
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				unused = append(unused, strings.SplitN(f, " ", 3)[1])
			}
		}
		equalFindings(t, unused, []string{"groups/sales/files/x.yaml:1:1"})
		for _, line := range []string{"groups/sales/files/x.yaml", "f/x.yaml", "F/x.yaml"} {
			list := line + "\n"
			wantFiles(t, list, changedRun(t, list, args...), []string{"groups/sales/files/x.yaml"})
		}
	})
	t.Run("value through a file link in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../../XL.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		symlink(t, "groups/sales/files/x.yaml", "xl.yaml")
		if _, err := os.Stat("XL.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		args := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"}
		var unused []string
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				unused = append(unused, strings.SplitN(f, " ", 3)[1])
			}
		}
		equalFindings(t, unused, []string{"groups/sales/files/x.yaml:1:1"})
		list := "groups/sales/files/x.yaml\n"
		wantFiles(t, list, changedRun(t, list, args...), []string{"groups/sales/files/x.yaml"})
	})
	t.Run("value through a link from an input written in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../l2/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		symlink(t, "sales/files", "groups/l2")
		if _, err := os.Stat("Groups/billing/group.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		args := []string{"--platform", "platform/", "--source", "billing=Groups/billing/", "--source", "sales=groups/sales/"}
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				t.Errorf("got %s, want the file used", f)
			}
		}
		list := "groups/sales/files/x.yaml\n"
		wantFiles(t, list, changedRun(t, list, args...), []string{"Groups/billing/group.yaml"})
	})
	// Only the segments that the value writes below the directory it shares
	// with its resource's directory must match: the spelling of the input
	// itself does not count.
	t.Run("value from an input written in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                     changedGroup("billing") + api("a", "../sales/files/x.yaml"),
			"groups/sales/files/x.yaml": filesOpenAPI,
		})
		if _, err := os.Stat("Groups/billing/group.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		args := []string{"--platform", "platform/", "--source", "billing=Groups/billing/", "--source", "sales=groups/sales/"}
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_UNUSED") {
				t.Errorf("got %s, want the file used", f)
			}
		}
		list := "groups/sales/files/x.yaml\n"
		wantFiles(t, list, changedRun(t, list, args...), []string{"Groups/billing/group.yaml"})
	})
	t.Run("value into a nested input in another letter case", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                            changedGroup("billing") + api("a", "../sales/Orders/files/y.yaml"),
			"groups/sales/orders/files/y.yaml": filesOpenAPI,
		})
		if _, err := os.Stat("groups/sales/Orders/files/y.yaml"); err != nil {
			t.Skip("the file system compares letter case")
		}
		var got []string
		for _, f := range validateFiles(t, "--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/", "--source", "sales/orders=groups/sales/orders/") {
			if strings.HasPrefix(f, "FILE_") {
				got = append(got, f)
			}
		}
		equalFindings(t, got, []string{
			`FILE_LOCATION groups/billing/group.yaml:11:16 apis.a.openapi: "groups/sales/Orders/files/y.yaml" belongs to --source sales=groups/sales/`,
			"FILE_UNUSED groups/sales/orders/files/y.yaml:1:1 no resource names this file, and no document it names refers to it",
		})
	})
	t.Run("reference that leaves the input", func(t *testing.T) {
		changedRepo(t, map[string]string{
			billing:                             changedGroup("billing") + api("a", "files/openapi.yaml"),
			"groups/billing/files/openapi.yaml": filesOpenAPI + "components:\n  schemas:\n    M: { $ref: ../../sales/files/common.yaml }\n",
			"groups/sales/files/common.yaml":    "type: object\n",
		})
		list := "groups/sales/files/common.yaml\n"
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"), []string{billing})
	})
	t.Run("file input written through a link in a directory input", func(t *testing.T) {
		changedRepo(t, map[string]string{"groups/sales/extra.yaml": changedGroup("extra") + api("a", "files/gone.json")})
		symlink(t, "groups/sales", "s")
		args := []string{"--platform", "platform/", "--source", "groups/", "--source", "extra=s/extra.yaml"}
		var got []string
		for _, f := range validateFiles(t, args...) {
			if strings.HasPrefix(f, "FILE_LOCATION") || strings.HasPrefix(f, "POLICY_FILE_NOT_FOUND") {
				got = append(got, f)
			}
		}
		equalFindings(t, got, []string{`FILE_LOCATION s/extra.yaml:11:16 apis.a.openapi: "s/files/gone.json" belongs to --source groups/`})
		list := "groups/sales/gone.yaml\n"
		wantFiles(t, list, changedRun(t, list, args...), []string{billing, sales, orders, "s/extra.yaml"})
	})
	// A contract in a file that LOAD_YAML leaves out is read as for
	// masking: an alias of a scalar and a scalar with a tag count.
	t.Run("contracts in a file LOAD_YAML leaves out", func(t *testing.T) {
		h := "apiVersion: gatewright.org/v1alpha1\n"
		changedRepo(t, map[string]string{
			"groups/sales/lya.yaml": h + "kind: Contract\nspec:\n  reason: &r billing:batch\n  client: *r\n  api: far:x\n  plan: gold\n",
			"groups/sales/lyt.yaml": h + "kind: Contract\nspec:\n  client: !x billing:batch\n  api: far:x\n  plan: gold\n",
		})
		list := billing + "\n"
		wantFiles(t, list, changedRun(t, list), []string{billing, "groups/sales/lya.yaml", "groups/sales/lyt.yaml"})
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"), []string{billing, sales, "groups/sales/lya.yaml", "groups/sales/lyt.yaml"})
	})
}

// A document whose identity cannot be read references a definition for the
// unit of its file: in a bound source its group without subgroups,
// otherwise the file itself. A named policy it uses is looked up from the
// group its metadata states, or among the platform's only. A platform Policy
// that references the definition also selects all groups.
func TestChangedDefinitionReferencesWithoutIdentity(t *testing.T) {
	const (
		noEnv   = "groups/billing/noenv.yaml"
		noName  = "groups/sales/noname.yaml"
		viaNP   = "groups/sales/viapolicy.yaml"
		reports = "groups/billing/reports/group.yaml"
		def     = "platform/policy-definitions/target/1.0.0.yaml"
	)
	h := "apiVersion: gatewright.org/v1alpha1\n"
	files := map[string]string{
		def:     h + "kind: PolicyDefinition\nmetadata:\n  name: target\n  version: 1.0.0\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema: { type: object }\n  implementation:\n    type: wasm\n    image: registry.internal/policy:1.0.0\n    digest: sha256:0000000000000000000000000000000000000000000000000000000000000000\n",
		noEnv:   h + "kind: GroupOverride\nmetadata:\n  group: billing\nspec:\n  policies:\n    p: { ref: target@1 }\n",
		noName:  h + "kind: Group\nmetadata: {}\nspec:\n  policies:\n    p: { ref: target@1 }\n",
		reports: changedGroup("billing/reports"),
	}
	list := def + "\n"
	t.Run("bound", func(t *testing.T) {
		changedRepo(t, files)
		want := []string{billing, noEnv, sales, noName}
		slices.Sort(want)
		wantFiles(t, list, changedRun(t, list, "--platform", "platform/", "--source", "billing=groups/billing/", "--source", "sales=groups/sales/"), want)
	})
	t.Run("unbound", func(t *testing.T) {
		changedRepo(t, files)
		wantFiles(t, list, changedRun(t, list), []string{noEnv, noName})
	})
	t.Run("named policy of the platform", func(t *testing.T) {
		with := maps.Clone(files)
		with["platform/policies/np.yaml"] = h + "kind: Policy\nmetadata:\n  name: np\nspec:\n  ref: target@1\n"
		with[viaNP] = h + "kind: Group\nmetadata: {}\nspec:\n  apis:\n    x:\n      host: x.example.com\n      upstream: https://x.internal\n      policies:\n        - policy: np\n"
		changedRepo(t, with)
		want := []string{billing, noEnv, reports, sales, noName, orders, viaNP}
		slices.Sort(want)
		wantFiles(t, list, changedRun(t, list), want)
	})
	t.Run("named policy of the stated group, and plans", func(t *testing.T) {
		const (
			usesNP  = "groups/billing/usesnp.yaml"
			planned = "groups/sales/planned.yaml"
			rate    = "platform/policy-definitions/gwr-rate-limit/1.0.0.yaml"
		)
		changedRepo(t, map[string]string{
			def:     files[def],
			rate:    strings.ReplaceAll(files[def], "target", "gwr-rate-limit"),
			billing: changedGroup("billing") + "  policies:\n    mine: { ref: target@1 }\n",
			usesNP:  h + "kind: GroupOverride\nmetadata:\n  group: billing\nspec:\n  apis:\n    x:\n      policies:\n        - policy: mine\n",
			planned: h + "kind: Group\nmetadata: {}\nspec:\n  apis:\n    y:\n      host: y.example.com\n      upstream: https://y.internal\n      plans: { gold: {} }\n",
		})
		wantFiles(t, list, changedRun(t, list), []string{billing, usesNP})
		wantFiles(t, rate, changedRun(t, rate+"\n"), []string{planned})
	})
}

// A changed PolicyDefinition selects the groups that reference its name as
// written, in every place an entry or a name of a definition can stand,
// also in documents or parts that the load stage or SCHEMA leaves out, and
// whatever --env selects; their subgroups if one of their bindings
// references it, and otherwise only if they reference it themselves. A
// contract with overrides references gwr-rate-limit.
func TestChangedDefinitionReferences(t *testing.T) {
	h := "apiVersion: gatewright.org/v1alpha1\n"
	def := func(name string) string {
		return h + "kind: PolicyDefinition\nmetadata:\n  name: " + name + "\n  version: 1.0.0\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema: { type: object }\n  implementation:\n    type: wasm\n    image: registry.internal/policy:1.0.0\n    digest: sha256:0000000000000000000000000000000000000000000000000000000000000000\n"
	}
	group := func(name, body string) string { return changedGroup(name) + body }
	api := func(name, policies string) string {
		return "  apis:\n    " + name + ":\n      host: " + name + ".example.com\n      upstream: https://" + name + ".internal\n" + policies
	}
	override := func(g, body string) string {
		return h + "kind: GroupOverride\nmetadata:\n  group: " + g + "\n  environment: prod\nspec:\n" + body
	}
	path := func(g string) string { return "groups/" + g + "/group.yaml" }
	env := func(name string) string {
		return h + "kind: Environment\nmetadata:\n  name: " + name + "\nspec:\n  secretStore: { type: env }\n"
	}
	exemption := func(fields string) string {
		return "  exemptions:\n    x:\n" + fields + "      scope: { api: \"*\" }\n      reason: r\n      expires: 2027-06-30\n"
	}
	files := map[string]string{
		"platform/environments/prod.yaml":                       env("prod"),
		"platform/environments/test.yaml":                       env("test"),
		"platform/policy-definitions/target/1.0.0.yaml":         def("target"),
		"platform/policy-definitions/other/1.0.0.yaml":          def("other"),
		"platform/policy-definitions/gwr-rate-limit/1.0.0.yaml": def("gwr-rate-limit"),
		path("entry"):                               group("entry", api("entry", "      policies:\n        - ref: target@1\n")),
		path("entry/sub"):                           group("entry/sub", ""),
		path("route"):                               group("route", api("route", "      routes:\n        - path: /x\n          policies:\n            - ref: target@1\n")),
		path("oneof"):                               group("oneof", "  policyBindings:\n    b:\n      require:\n        - category: traffic\n          oneOf: [other@1, target@1]\n"),
		path("oneof/sub"):                           group("oneof/sub", ""),
		path("bindingnamed"):                        group("bindingnamed", "  policyBindings:\n    b:\n      require:\n        - policy: mine\n  policies:\n    mine: { ref: target@1 }\n"),
		path("bindingnamed/sub"):                    group("bindingnamed/sub", ""),
		path("oneofentry"):                          group("oneofentry", "  policyBindings:\n    b:\n      require:\n        - oneOf: [{ ref: target@1 }]\n"),
		path("forbid"):                              group("forbid", "  policyBindings:\n    b:\n      forbid: { definitions: [target] }\n"),
		path("place"):                               group("place", "  policyBindings:\n    b:\n      place:\n        - ref: target\n          phase: custom\n"),
		path("place/sub"):                           group("place/sub", ""),
		path("exemption/sub"):                       group("exemption/sub", ""),
		path("exemption"):                           group("exemption", exemption("      ref: target\n      mode: skip\n")),
		path("replacement"):                         group("replacement", exemption("      ref: other\n      mode: replace\n      replacement: { ref: target@1 }\n")),
		path("groupnamed"):                          group("groupnamed", "  policies:\n    mine: { ref: target@1 }\n"),
		path("ovnamed"):                             group("ovnamed", "  policies:\n    ov: { ref: other@1 }\n"),
		"groups/ovnamed/group.prod.yaml":            override("ovnamed", "  policies:\n    ov: { ref: target@1 }\n"),
		path("ovnamed/sub"):                         group("ovnamed/sub", api("ovnamedsub", "      policies:\n        - policy: ov\n")),
		path("groupnamed/sub"):                      group("groupnamed/sub", api("groupnamedsub", "      policies:\n        - policy: mine\n")),
		path("prodonly"):                            group("prodonly", ""),
		"groups/prodonly/group.prod.yaml":           override("prodonly", "  policies:\n    p: { ref: target@1 }\n"),
		path("leftout"):                             strings.Replace(group("leftout", "  policies:\n    p: { ref: target@1 }\n"), "v1alpha1", "v1", 1),
		path("alias"):                               group("alias", ""),
		"groups/alias/group.prod.yaml":              override("alias", "  apis:\n    a: { docs: &v target@1 }\n  policies:\n    p: { ref: *v }\n"),
		path("tag"):                                 group("tag", ""),
		"groups/tag/group.prod.yaml":                override("tag", "  policies:\n    p: { ref: !x target@1 }\n"),
		path("schemapart"):                          group("schemapart", "  policies:\n    p: { ref: target@1, bogus: 1 }\n"),
		path("nonstring"):                           group("nonstring", "  policies:\n    p: { ref: 42 }\n"),
		"platform/policy-definitions/42/1.0.0.yaml": strings.Replace(def("n42"), "name: n42", `name: "42"`, 1),
		path("others"):                              group("others", "  policies:\n    p: { ref: other@1 }\n"),
		path("plans"):                               group("plans", api("plans", "      plans: { gold: {} }\n")),
		path("plain"):                               group("plain", api("plain", "")),
		"groups/plain/contracts/c.yaml":             h + "kind: Contract\nspec:\n  client: plain:app\n  api: plain:plain\n  plan: gold\n  overrides: { requests: x }\n",
		"groups/plain/contracts/d.yaml":             h + "kind: Contract\nspec:\n  client: plain:app\n  api: plain:nope\n  plan: gold\n",
	}
	referencing := []string{path("entry"), path("route"), path("oneof"), path("oneof/sub"), path("bindingnamed"), path("bindingnamed/sub"), path("oneofentry"), path("forbid"), path("place"), path("place/sub"), path("exemption"), path("replacement"), path("groupnamed"), path("groupnamed/sub"), path("ovnamed"), path("ovnamed/sub"), path("prodonly"), path("leftout"), "groups/alias/group.prod.yaml", "groups/tag/group.prod.yaml", path("schemapart")}
	for _, tt := range []struct {
		name, list string
		args       []string
		want       []string
	}{
		// The override of prodonly adds a named policy (OVERRIDE_STRUCTURE),
		// reported only for prod.
		{"every form of reference", "platform/policy-definitions/target/1.0.0.yaml\n", nil, append(slices.Clone(referencing), "groups/prodonly/group.prod.yaml")},
		{"whatever --env selects", "platform/policy-definitions/target/1.0.0.yaml\n", []string{"--env", "test"}, referencing},
		{"gwr-rate-limit", "platform/policy-definitions/gwr-rate-limit/1.0.0.yaml\n", nil, []string{path("plans"), "groups/plain/contracts/c.yaml"}},
		// A ref that SCHEMA rejects, as a number, names the definition
		// whose name it reads as.
		{"ref that is not a string", "platform/policy-definitions/42/1.0.0.yaml\n", nil, []string{path("nonstring")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, files)
			for _, f := range []string{billing, sales, orders} {
				if err := os.Remove(f); err != nil {
					t.Fatal(err)
				}
			}
			want := slices.Clone(tt.want)
			slices.Sort(want)
			got := changedRun(t, tt.list, append([]string{"--platform", "platform/", "--source", "groups/"}, tt.args...)...)
			wantFiles(t, tt.list, got, want)
		})
	}
}

// A platform Policy, PolicyBinding or Exemption that references a changed
// definition, itself or through a platform Policy, is selected as if its
// file were listed: with all groups, but no other platform resource.
func TestChangedDefinitionReferencedByPlatform(t *testing.T) {
	h := "apiVersion: gatewright.org/v1alpha1\n"
	def := func(name string) string {
		return h + "kind: PolicyDefinition\nmetadata:\n  name: " + name + "\n  version: 1.0.0\nspec:\n  interface:\n    category: traffic\n    directions: [request]\n    capabilities: [can-reject]\n    configSchema: { type: object }\n  implementation:\n    type: wasm\n    image: registry.internal/policy:1.0.0\n    digest: sha256:0000000000000000000000000000000000000000000000000000000000000000\n"
	}
	binding := func(spec string) string {
		return h + "kind: PolicyBinding\nmetadata:\n  name: x\nspec:\n  reason: r\n  selector: {}\n" + spec
	}
	exemption := func(spec string) string {
		return h + "kind: Exemption\nmetadata:\n  name: x\nspec:\n  scope: { api: \"*\" }\n  reason: r\n  expires: 2027-06-30\n" + spec
	}
	const (
		target = "platform/policy-definitions/target/1.0.0.yaml"
		x      = "platform/x.yaml"
		np     = "platform/np.yaml"
	)
	policy := func(name, ref string) string {
		return h + "kind: Policy\nmetadata:\n  name: " + name + "\nspec:\n  ref: " + ref + "\n"
	}
	for _, tt := range []struct {
		name, text string
		selected   bool
	}{
		{"policy", policy("x", "target@9"), true},
		{"require", binding("  require: [{ ref: target@9 }]\n"), true},
		{"oneOf", binding("  require: [{ category: traffic, oneOf: [target@9] }]\n"), true},
		{"forbid", binding("  forbid: { definitions: [target@9] }\n"), true},
		{"place", binding("  place: [{ ref: target@9, phase: custom }]\n"), true},
		{"exemption", exemption("  ref: target\n  mode: skip\n"), true},
		{"replacement", exemption("  ref: other\n  mode: replace\n  replacement: { ref: target@9 }\n"), true},
		{"another definition", binding("  require: [{ ref: other@9 }]\n"), false},
		{"another definition of a policy", policy("x", "other@9"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, map[string]string{target: def("target"), "platform/other.yaml": def("other"), x: tt.text, np: policy("np", "nowhere@1")})
			var want []string
			if tt.selected {
				want = []string{billing, sales, orders, x}
			}
			wantFiles(t, target, changedRun(t, target+"\n"), want)
		})
	}
	t.Run("through a policy", func(t *testing.T) {
		changedRepo(t, map[string]string{
			target: def("target"), "platform/other.yaml": def("other"),
			np: policy("np", "target@1"),
			x:  binding("  require: [{ policy: np }, { ref: other@9 }]\n"),
		})
		wantFiles(t, target, changedRun(t, target+"\n"), []string{billing, sales, orders, x})
	})
}

// On a file system that ignores letter case, a line lies in an input whose
// directory it names in another letter case, as the inputs match each
// other, and inputs that spell a directory in another case share it as
// they do on disk; below the directory of an input, the case must match.
func TestChangedLetterCase(t *testing.T) {
	changedRepo(t, map[string]string{
		"groups/sales/extra.yaml":           changedGroup("extra"),
		"groups/billing/extra/support.yaml": changedGroup("support") + "  apis:\n    a:\n      host: a.example.com\n      upstream: https://a.internal\n      openapi: gone.json\n",
	})
	if _, err := os.Stat("GROUPS/billing/group.yaml"); err != nil {
		t.Skip("the file system compares letter case")
	}
	symlink(t, "sales", "groups/alias")
	every := []string{billing, sales, orders, "groups/sales/extra.yaml", "groups/billing/extra/support.yaml"}
	nested := []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/sales/"}
	shared := []string{"--platform", "platform/", "--source", "sales=groups/sales/group.yaml", "--source", "extra=GROUPS/sales/extra.yaml"}
	fileInDir := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "support=GROUPS/billing/extra/support.yaml"}
	for _, tt := range []struct {
		name, list string
		args       []string
		want       []string
	}{
		{"input in another case than the line", "groups/billing/group.yaml\n", []string{"--platform", "platform/", "--source", "Groups/"}, []string{"Groups/billing/group.yaml"}},
		{"line in another case than the input", "Groups/billing/group.yaml\n", nil, []string{billing}},
		{"missing path in another case than the input", "Groups/gone.yaml\n", nil, every},
		{"case below the input directory", "groups/Billing/group.yaml\n", nil, every},
		{"case below the outer of nested inputs", "groups/Sales/gone.yaml\n", nested, every},
		{"file inputs that share a directory in another case", "groups/sales/gone.yaml\n", shared, []string{sales, "GROUPS/sales/extra.yaml"}},
		{"file input in another case in a directory input", "groups/billing/extra/gone.yaml\n", fileInDir, []string{billing}},
		{"directory of a file input in another case", "groups/billing/extra\n", fileInDir, []string{billing, "GROUPS/billing/extra/support.yaml"}},
		{"file input named in another case", "groups/billing/GROUP.yaml\n", []string{"--platform", "platform/", "--source", "billing=groups/billing/GROUP.yaml", "--source", "sales=groups/sales/"}, []string{"groups/billing/GROUP.yaml"}},
		{"link in another case that an input runs through", "GROUPS/alias/gone.yaml\n", []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=groups/alias/"}, []string{"groups/alias/group.yaml", "groups/alias/orders/group.yaml"}},
		{"input written in another case through a link", "groups/alias/gone.yaml\n", []string{"--platform", "platform/", "--source", "groups/", "--source", "sales=GROUPS/alias/"}, []string{"GROUPS/alias/group.yaml", "GROUPS/alias/orders/group.yaml"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := slices.Clone(tt.want)
			slices.Sort(want)
			wantFiles(t, tt.list, changedRun(t, tt.list, tt.args...), want)
		})
	}
	// The input a named file belongs to is decided in the same way.
	t.Run("named file below a file input in another case", func(t *testing.T) {
		var got []string
		for _, f := range validateFiles(t, fileInDir...) {
			if strings.HasPrefix(f, "FILE_LOCATION") || strings.HasPrefix(f, "POLICY_FILE_NOT_FOUND") {
				got = append(got, f)
			}
		}
		equalFindings(t, got, []string{`FILE_LOCATION GROUPS/billing/extra/support.yaml:11:16 apis.a.openapi: "GROUPS/billing/extra/gone.json" belongs to --source billing=groups/billing/`})
	})
}

// A file input whose name starts with "." is read, so a line that names it
// selects as that resource file; another such name next to it names
// nothing an input reads.
func TestChangedDotFileInput(t *testing.T) {
	const draft = "groups/sales/.draft.yaml"
	changedRepo(t, map[string]string{draft: changedGroup("drafts"), "groups/sales/.other.yaml": changedGroup("other")})
	args := []string{"--platform", "platform/", "--source", "groups/", "--source", draft}
	wantFiles(t, draft, changedRun(t, draft+"\n", args...), []string{draft})
	wantFiles(t, "groups/sales/.other.yaml", changedRun(t, "groups/sales/.other.yaml\n", args...), nil)
	// A file input in a dot directory below a directory input: the dot name
	// is judged below groups/, whose walk skips it.
	const hidden = "groups/.drafts/drafts.yaml"
	changedRepo(t, map[string]string{hidden: changedGroup("drafts")})
	args = []string{"--platform", "platform/", "--source", "groups/", "--source", "drafts=" + hidden}
	wantFiles(t, "groups/.drafts/gone.yaml", changedRun(t, "groups/.drafts/gone.yaml\n", args...), nil)
	wantFiles(t, "groups/.drafts", changedRun(t, "groups/.drafts\n", args...), []string{hidden})
	wantFiles(t, hidden, changedRun(t, hidden+"\n", args...), []string{hidden})
}

// A value names a path from the directory of its own input, as that input
// spells it. A line finds it in its own spelling, with its links resolved,
// and in the spelling of every input the line lies in, also when one input
// writes a directory through a link and another does not.
func TestChangedSpellings(t *testing.T) {
	api := func(name, value string) string {
		return "    " + name + ":\n      host: " + name + ".example.com\n      upstream: https://" + name + ".internal\n      openapi: " + value + "\n"
	}
	for _, tt := range []struct {
		name  string
		files map[string]string
		links [][2]string
		args  []string
		lines []string
		want  []string
	}{
		{
			"input written through a link",
			map[string]string{billing: changedGroup("billing") + "  apis:\n" + api("a", "link.json")},
			[][2]string{{"groups/billing", "b"}, {"files/x.json", "groups/billing/link.json"}},
			[]string{"--platform", "platform/", "--source", "billing=b/"},
			[]string{"groups/billing/link.json", "b/link.json"},
			[]string{"b/group.yaml"},
		},
		{
			"value of an outer input into an inner input written through a link",
			map[string]string{billing: changedGroup("billing") + "  apis:\n" + api("a", "../sales/slink.json")},
			[][2]string{{"groups/sales", "s"}, {"files/x.json", "groups/sales/slink.json"}},
			[]string{"--platform", "platform/", "--source", "groups/", "--source", "sales=s/"},
			[]string{"groups/sales/slink.json"},
			[]string{billing},
		},
		{
			"file input written through a link next to a directory input",
			map[string]string{"groups/billing/extra.yaml": changedGroup("extra") + "  apis:\n" + api("a", "link.json")},
			[][2]string{{"groups/billing", "b"}, {"files/x.json", "groups/billing/link.json"}},
			[]string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "extra=b/extra.yaml"},
			[]string{"groups/billing/link.json", "b/link.json"},
			[]string{"b/extra.yaml"},
		},
		{
			"dot name in an input written through a link",
			map[string]string{billing: changedGroup("billing") + "  apis:\n" + api("a", ".hidden/x.json"), "groups/billing/.hidden/x.json": "{}\n"},
			[][2]string{{"groups/billing", "b"}},
			[]string{"--platform", "platform/", "--source", "billing=b/"},
			[]string{"groups/billing/.hidden/x.json"},
			[]string{"b/group.yaml"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"groups/billing/files/x.json": "{}\n", "groups/sales/files/x.json": "{}\n"}
			for k, v := range tt.files {
				files[k] = v
			}
			changedRepo(t, files)
			for _, l := range tt.links {
				symlink(t, l[0], l[1])
			}
			for _, line := range tt.lines {
				wantFiles(t, line, changedRun(t, line+"\n", tt.args...), tt.want)
			}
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

// The list is read after the walk of the inputs and before the files that
// resources name: a file below an input that cannot be read wins over a
// list that cannot be read, and the list wins over a named file that
// cannot be read.
func TestChangedOrderOfExitCode2(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	named := changedGroup("billing") + "  apis:\n    a:\n      host: a.example.com\n      upstream: https://a.internal\n      openapi: files/locked.json\n"
	for _, tt := range []struct {
		name, locked, stderr string
		files                map[string]string
	}{
		{"walk before the list", "groups/sales/locked.yaml", "gwr: cannot read groups/sales/locked.yaml: permission denied\n", map[string]string{"groups/sales/locked.yaml": changedGroup("locked")}},
		{"list before a named file", "groups/billing/files/locked.json", "gwr: cannot read --changed-files missing.txt: no such file or directory\n", map[string]string{billing: named, "groups/billing/files/locked.json": "{}\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedRepo(t, tt.files)
			if err := os.Chmod(tt.locked, 0o000); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			exit := run([]string{"validate", "--platform", "platform/", "--source", "groups/", "--changed-files", "missing.txt"}, strings.NewReader(""), &stdout, &stderr)
			if exit != exitUsage || stdout.Len() > 0 || stderr.String() != tt.stderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, %q", exit, stdout.String(), stderr.String(), tt.stderr)
			}
		})
	}
}

// --context platform: a reference into a group that is not loaded is
// SCOPE_UNCHECKED, also into a subgroup of a loaded group, while a Group
// that the load stage leaves out counts as loaded and a missing name in a
// loaded group stays REF_NOT_FOUND. Every client and host in scope gets a
// SCOPE_UNCHECKED, also next to a duplicate, but not one that SCHEMA
// leaves out, and not one of an API in an environment it does not exist
// in; a clientId or host that an override sets gets one of its own, with
// the suffix. A contract's api into a group that is not loaded skips the
// checks that depend on it, and so does a scope.api of a platform
// Exemption. The last --context given counts.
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
		"      upstream: https://invoices.internal\n", "      upstream: https://invoices.internal\n    testonly:\n      host: testonly.example.com\n      upstream: https://testonly.internal\n      environments: [test]\n    broken:\n      host: broken.example.com\n      upstream: 5\n",
	).Replace(string(group))
	write("groups/billing/group.yaml", text)
	write("groups/billing/contracts/a.yaml", strings.Replace(contract, "%s", "sales/orders:app", 1))
	write("groups/billing/contracts/b.yaml", strings.Replace(contract, "%s", "billing:missing", 1))
	write("groups/billing/contracts/c.yaml", strings.Replace(contract, "%s", "left:app", 1))
	write("groups/left/group.yaml", "apiVersion: gatewright.org/v1\nkind: Group\nmetadata:\n  name: left\nspec:\n  owner: team-left@example.com\n")
	write("groups/left/contracts/e.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Contract\nspec:\n  client: billing:billing-app\n  api: far:invoices\n  plan: platinum\n")
	write("groups/billing/group.prod.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: GroupOverride\nmetadata:\n  group: billing\n  environment: prod\nspec:\n  clients:\n    dup: { clientId: dup-prod }\n  apis:\n    testonly: { host: testonly-prod.example.com }\n")
	write("platform/environments/test.yaml", "apiVersion: gatewright.org/v1alpha1\nkind: Environment\nmetadata:\n  name: test\nspec:\n  secretStore: { type: env }\n")
	exemption := "apiVersion: gatewright.org/v1alpha1\nkind: Exemption\nmetadata:\n  name: %s\nspec:\n  ref: rate-limit\n  binding: baseline\n  mode: skip\n  scope: { api: \"%s\" }\n  reason: Load test\n  expires: 2027-06-30\n"
	write("platform/exemptions/far.yaml", fmt.Sprintf(exemption, "far", "far:invoices"))
	write("platform/exemptions/near.yaml", fmt.Sprintf(exemption, "near", "billing:missing"))
	only := func(got []string) []string {
		var out []string
		for _, f := range got {
			code, _, _ := strings.Cut(f, " ")
			if code == "SCOPE_UNCHECKED" || code == "REF_NOT_FOUND" || code == "CLIENT_ID_DUPLICATE" || strings.Contains(f, "contracts/e.yaml") {
				out = append(out, f)
			}
		}
		return out
	}
	inputs := []string{"--platform", "platform/", "--source", "billing=groups/billing/", "--source", "groups/left/"}
	equalFindings(t, only(validateFiles(t, append([]string{"--context", "platform"}, inputs...)...)), []string{
		`SCOPE_UNCHECKED groups/billing/contracts/a.yaml:4:11 client: group "sales/orders" is not loaded, so client "app" is not checked`,
		`REF_NOT_FOUND groups/billing/contracts/b.yaml:4:11 client: client "missing" does not exist in group billing`,
		`SCOPE_UNCHECKED groups/billing/group.prod.yaml:8:22 clients.dup.clientId: client billing:dup is not compared with the clients of the groups that are not loaded (in prod)`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:8:5 clients.billing-app: client billing:billing-app is not compared with the clients of the groups that are not loaded`,
		`CLIENT_ID_DUPLICATE groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:billing-app has the same clientId`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:dup is not compared with the clients of the groups that are not loaded`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:13:13 apis.invoices.host: api billing:invoices is not compared with the hosts of the groups that are not loaded`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:16:13 apis.testonly.host: api billing:testonly is not compared with the hosts of the groups that are not loaded`,
		`SCOPE_UNCHECKED groups/billing/group.yaml:33:21 exemptions.slow.scope.api: group "billing/reports" is not loaded, so api "reports" is not checked`,
		`SCOPE_UNCHECKED groups/left/contracts/e.yaml:5:8 api: group "far" is not loaded, so api "invoices" is not checked`,
		`SCOPE_UNCHECKED platform/exemptions/far.yaml:9:17 scope.api: group "far" is not loaded, so api "invoices" is not checked`,
		`REF_NOT_FOUND platform/exemptions/near.yaml:9:17 scope.api: api "missing" does not exist in group billing`,
	})
	equalFindings(t, only(validateFiles(t, append([]string{"--context", "platform", "--context", "repository"}, inputs...)...)), []string{
		`REF_NOT_FOUND groups/billing/contracts/a.yaml:4:11 client: group "sales/orders" does not exist`,
		`REF_NOT_FOUND groups/billing/contracts/b.yaml:4:11 client: client "missing" does not exist in group billing`,
		`CLIENT_ID_DUPLICATE groups/billing/group.yaml:9:22 clients.dup.clientId: client billing:billing-app has the same clientId`,
		`REF_NOT_FOUND groups/billing/group.yaml:33:21 exemptions.slow.scope.api: group "billing/reports" does not exist`,
		`REF_NOT_FOUND groups/left/contracts/e.yaml:5:8 api: group "far" does not exist`,
		`REF_NOT_FOUND platform/exemptions/far.yaml:9:17 scope.api: group "far" does not exist`,
		`REF_NOT_FOUND platform/exemptions/near.yaml:9:17 scope.api: api "missing" does not exist in group billing`,
	})
}
