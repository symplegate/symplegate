package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The cases of spec 001, Scope and context, that a golden case cannot hold:
// exit code 2, the order of its checks, and runs whose outputs are compared.

const scopeEnv = `apiVersion: symplegate.org/v1alpha1
kind: Environment
metadata:
  name: %s
spec:
  secretStore:
    type: vault
    address: https://vault.internal:8200
    auth: { method: kubernetes, role: gateway-agent }
    pathPrefix: kv/gateway
`

// scopeRepo writes environments test and prod, groups billing and sales and
// the given files into a new directory and changes into it.
func scopeRepo(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{
		"platform/environments/prod.yaml": strings.Replace(scopeEnv, "%s", "prod", 1),
		"platform/environments/test.yaml": strings.Replace(scopeEnv, "%s", "test", 1),
		"groups/billing/group.yaml":       "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: billing\nspec:\n  owner: team-billing@example.com\n",
		"groups/sales/group.yaml":         "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: sales\nspec:\n  owner: team-sales@example.com\n",
	}
	for name, text := range files {
		all[name] = text
	}
	for name, text := range all {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

// Every value of --group, --env, -f and --base that cannot be used is exit
// code 2, with nothing on stdout and one line on stderr.
func TestScopeExitCode2(t *testing.T) {
	scopeRepo(t, map[string]string{
		// LOAD_YAML leaves these files out, so the names they state are
		// unknown.
		"groups/broken/group.yaml":         "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: broken\nspec: [\n",
		"platform/environments/stage.yaml": strings.Replace(scopeEnv, "%s", "stage", 1) + "  x: &a 1\n",
		// a Group whose name cannot be read states none
		"groups/listed/group.yaml": "apiVersion: symplegate.org/v1alpha1\nkind: Group\nmetadata:\n  name: [listed]\nspec:\n  owner: team-listed@example.com\n",
	})
	inputs := []string{"validate", "--platform", "platform/", "--source", "groups/"}
	for _, tt := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{name: "empty group", args: []string{"--group", ""}, stderr: `spg: invalid value "" for --group: an item is empty`},
		{name: "empty group item", args: []string{"--group", "sales,"}, stderr: `spg: invalid value "sales," for --group: an item is empty`},
		{name: "group of only a slash", args: []string{"--group", "/"}, stderr: `spg: invalid value "/" for --group: an item is empty`},
		{name: "empty group next to another", args: []string{"--group", "", "--group", "sales"}, stderr: `spg: invalid value "" for --group: an item is empty`},
		{name: "empty env", args: []string{"--env", ""}, stderr: `spg: invalid value "" for --env: an item is empty`},
		{name: "empty env item", args: []string{"--env", "test,,prod"}, stderr: `spg: invalid value "test,,prod" for --env: an item is empty`},
		{name: "empty env next to another", args: []string{"--env", "", "--env", "prod"}, stderr: `spg: invalid value "" for --env: an item is empty`},
		{name: "env with a space", args: []string{"--env", "test, prod"}, stderr: `spg: unknown value " prod" for --env: no Environment of that name is among the inputs`},
		{name: "env in quotes", args: []string{"--env", `"prod"`}, stderr: `spg: unknown value "\"prod\"" for --env: no Environment of that name is among the inputs`},
		{name: "unknown group", args: []string{"--group", "suport"}, stderr: `spg: unknown value "suport" for --group: no Group of that name is among the inputs`},
		{name: "unknown subgroup", args: []string{"--group", "sales/orders"}, stderr: `spg: unknown value "sales/orders" for --group: no Group of that name is among the inputs`},
		{name: "group of a broken file", args: []string{"--group", "broken"}, stderr: `spg: unknown value "broken" for --group: no Group of that name is among the inputs`},
		{name: "group whose name cannot be read", args: []string{"--group", "listed"}, stderr: `spg: unknown value "listed" for --group: no Group of that name is among the inputs`},
		{name: "unknown env", args: []string{"--env", "dev"}, stderr: `spg: unknown value "dev" for --env: no Environment of that name is among the inputs`},
		{name: "env of a broken file", args: []string{"--env", "stage"}, stderr: `spg: unknown value "stage" for --env: no Environment of that name is among the inputs`},
		{name: "env in other letter case", args: []string{"--env", "Prod"}, stderr: `spg: unknown value "Prod" for --env: no Environment of that name is among the inputs`},
		{name: "empty -f", args: []string{"-f", ""}, stderr: `spg: invalid value "" for -f: want a file, or - for standard input`},
		{name: "empty --file", args: []string{"--file="}, stderr: `spg: invalid value "" for -f: want a file, or - for standard input`},
		{name: "standard input twice", args: []string{"-f", "-", "--file", "-"}, stderr: "spg: -f - is given twice: standard input can be read only once"},
		{name: "missing -f", args: []string{"-f", "drafts/missing.yaml"}, stderr: "spg: cannot read -f drafts/missing.yaml: "},
		{name: "-f of a directory", args: []string{"-f", "groups"}, stderr: "spg: cannot read -f groups: "},
		{name: "empty base", args: []string{"--base", ""}, stderr: `spg: invalid value "" for --base: want a directory`},
		{name: "missing base", args: []string{"--base", "old"}, stderr: "spg: cannot read --base old: "},
		{name: "base of a file", args: []string{"--base", "groups/billing/group.yaml"}, stderr: "spg: --base groups/billing/group.yaml is not a directory"},
		{name: "empty changed files", args: []string{"--changed-files", ""}, stderr: `spg: invalid value "" for --changed-files: want a file, or - for standard input`},
		{name: "changed files twice", args: []string{"--changed-files", "a.txt", "--changed-files", "a.txt"}, stderr: "spg: --changed-files is given twice: name all changed paths in one list"},
		{name: "standard input for -f and changed files", args: []string{"-f", "-", "--changed-files", "-"}, stderr: "spg: --changed-files - and -f - are both given: standard input can be read only once"},
		{name: "standard input for changed files and -f", args: []string{"--changed-files", "-", "-f", "-"}, stderr: "spg: --changed-files - and -f - are both given: standard input can be read only once"},
		{name: "missing changed files", args: []string{"--changed-files", "missing.txt"}, stderr: "spg: cannot read --changed-files missing.txt: "},
		{name: "changed files of a directory", args: []string{"--changed-files", "groups"}, stderr: "spg: cannot read --changed-files groups: "},
		{name: "unknown context", args: []string{"--context", "group"}, stderr: `spg: invalid value "group" for --context: want repository or platform`},
		{name: "empty context", args: []string{"--context", ""}, stderr: `spg: invalid value "" for --context: want repository or platform`},
		{name: "context in other letter case", args: []string{"--context", "Platform"}, stderr: `spg: invalid value "Platform" for --context: want repository or platform`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(append(append([]string{}, inputs...), tt.args...), strings.NewReader(""), &stdout, &stderr)
			got := stderr.String()
			if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(got, tt.stderr) || strings.Count(got, "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line starting with %q", exit, stdout.String(), got, tt.stderr)
			}
		})
	}
}

// Where several cases of exit code 2 apply, the first in the order of spec
// 001, Exit codes, is printed: the command line, the inputs, --base, the
// -f inputs in the order given, unknown --group values, then unknown --env
// values.
func TestScopeOrderOfExitCode2(t *testing.T) {
	scopeRepo(t, nil)
	for _, tt := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{name: "empty item before no platform", args: []string{"--group", "sales,"}, stderr: `spg: invalid value "sales," for --group`},
		{name: "standard input twice before no platform", args: []string{"-f", "-", "-f", "-"}, stderr: "spg: -f - is given twice"},
		{name: "empty base before an unreadable input", args: []string{"--platform", "missing/", "--base", ""}, stderr: `spg: invalid value "" for --base`},
		{name: "empty -f before an unreadable input", args: []string{"--platform", "missing/", "-f", ""}, stderr: `spg: invalid value "" for -f`},
		{name: "empty platform before no platform", args: []string{"--platform", "", "--base", "old"}, stderr: `spg: invalid value "" for --platform`},
		{name: "no platform before base", args: []string{"--source", "groups/", "--base", "old"}, stderr: "spg: --platform is required"},
		{name: "unreadable input before base", args: []string{"--platform", "missing/", "--base", "old"}, stderr: "spg: cannot read --platform missing/: "},
		{name: "base before -f", args: []string{"--platform", "platform/", "--base", "old", "-f", "drafts/a.yaml"}, stderr: "spg: cannot read --base old: "},
		{name: "-f in the order given", args: []string{"--platform", "platform/", "-f", "drafts/b.yaml", "-f", "drafts/a.yaml"}, stderr: "spg: cannot read -f drafts/b.yaml: "},
		{name: "-f before unknown group", args: []string{"--platform", "platform/", "--group", "suport", "-f", "drafts/a.yaml"}, stderr: "spg: cannot read -f drafts/a.yaml: "},
		{name: "unknown group before unknown env", args: []string{"--platform", "platform/", "--source", "groups/", "--env", "dev", "--group", "suport"}, stderr: `spg: unknown value "suport" for --group`},
		{name: "first unknown group", args: []string{"--platform", "platform/", "--source", "groups/", "--group", "sales,suport", "--group", "biling"}, stderr: `spg: unknown value "suport" for --group`},
		{name: "first unknown env", args: []string{"--platform", "platform/", "--source", "groups/", "--env", "prod,stage", "--env", "dev"}, stderr: `spg: unknown value "stage" for --env`},
		{name: "-f before changed files", args: []string{"--changed-files", "", "-f", ""}, stderr: `spg: invalid value "" for -f`},
		{name: "changed files before context", args: []string{"--context", "x", "--changed-files", ""}, stderr: `spg: invalid value "" for --changed-files`},
		{name: "context before base", args: []string{"--base", "", "--context", "x"}, stderr: `spg: invalid value "x" for --context`},
		{name: "changed files before no platform", args: []string{"--changed-files", "a.txt", "--changed-files", "b.txt"}, stderr: "spg: --changed-files is given twice"},
		{name: "standard input twice counts at changed files", args: []string{"--context", "x", "--changed-files", "-", "-f", "-"}, stderr: "spg: --changed-files - and -f - are both given"},
		{name: "env before standard input at changed files", args: []string{"--env", "", "-f", "-", "--changed-files", "-"}, stderr: `spg: invalid value "" for --env`},
		{name: "base before changed files", args: []string{"--platform", "platform/", "--base", "old", "--changed-files", "missing.txt"}, stderr: "spg: cannot read --base old: "},
		{name: "-f input before changed files", args: []string{"--platform", "platform/", "--changed-files", "missing.txt", "-f", "drafts/a.yaml"}, stderr: "spg: cannot read -f drafts/a.yaml: "},
		{name: "changed files before unknown group", args: []string{"--platform", "platform/", "--source", "groups/", "--group", "suport", "--changed-files", "missing.txt"}, stderr: "spg: cannot read --changed-files missing.txt: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := run(append([]string{"validate"}, tt.args...), strings.NewReader(""), &stdout, &stderr)
			got := stderr.String()
			if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(got, tt.stderr) || strings.Count(got, "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line starting with %q", exit, stdout.String(), got, tt.stderr)
			}
		})
	}
}

// caseRepo is the absolute path of the repository of a golden case.
func caseRepo(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "validate", name, "repo"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// runCase runs spg validate in a repository of a golden case and returns
// stdout and the exit code.
func runCase(t *testing.T, repo string, stdin string, args ...string) (string, int) {
	t.Helper()
	return runCaseIn(t, "json", repo, stdin, args...)
}

// runCaseIn is runCase with the output format.
func runCaseIn(t *testing.T, format, repo string, stdin string, args ...string) (string, int) {
	t.Helper()
	t.Chdir(repo)
	var stdout, stderr bytes.Buffer
	all := append([]string{"validate", "--platform", "platform/", "--source", "groups/", "--format", format, "--now", goldenNow}, args...)
	exit := run(all, strings.NewReader(stdin), &stdout, &stderr)
	if stderr.Len() > 0 {
		t.Fatalf("%q: stderr %q", args, stderr.String())
	}
	return stdout.String(), exit
}

// Criterion 13: the error in sales/orders that the golden case scope-group
// hides with --group billing is there without it.
func TestScopeGroupHidesOtherGroups(t *testing.T) {
	got, exit := runCase(t, caseRepo(t, "scope-group"), "")
	if exit != exitFindings || !strings.Contains(got, `"code": "GROUP_OWNER"`) || !strings.Contains(got, "groups/sales/orders/group.yaml") {
		t.Errorf("without --group: exit %d, output %s; want the GROUP_OWNER of sales/orders", exit, got)
	}
}

// Criterion 20: lists can be given with commas or by repeating the option, a
// leading / of a group is optional, and an item given twice counts once, in
// the findings and in the scope of the text summary. Selecting every
// environment with --env reads "environments: all".
func TestScopeListForms(t *testing.T) {
	repo := caseRepo(t, "scope-group-env")
	for _, format := range []string{"json", "text"} {
		want, exit := runCaseIn(t, format, repo, "", "--group", "sales", "--env", "test,prod")
		if exit != exitFindings {
			t.Fatalf("exit %d, want 1", exit)
		}
		for _, args := range [][]string{
			{"--group", "/sales", "--env", "test", "--env", "prod"},
			{"--group=sales,/sales", "--env", "prod,test,prod"},
			{"--group", "sales", "--group", "sales", "--env=prod", "--env", "test"},
		} {
			if got, _ := runCaseIn(t, format, repo, "", args...); got != want {
				t.Errorf("%s %q: output\n%s\nwant\n%s", format, args, got, want)
			}
		}
	}
	got, _ := runCaseIn(t, "text", repo, "", "--group", "sales", "--env", "dev,test,prod")
	if want := "(scope: groups sales; environments: all)\n"; !strings.HasSuffix(got, want) {
		t.Errorf("every environment: output\n%s\nwant it to end with %q", got, want)
	}
}

// An -f value is cleaned like other paths: written the same, two values are
// one input, read once. A ".." stays, so drafts/../drafts/contract.yaml is
// another input, whose document replaces the earlier one with its identity;
// the earlier file then holds nothing in scope and is not counted.
func TestScopePipedFileTwice(t *testing.T) {
	repo := caseRepo(t, "scope-pipe-path-clean")
	for _, format := range []string{"json", "text"} {
		once, _ := runCaseIn(t, format, repo, "", "-f", "drafts/contract.yaml")
		for _, args := range [][]string{
			{"-f", "drafts/contract.yaml", "-f", "./drafts//contract.yaml"},
			{"-f", "./drafts//contract.yaml", "-f", "drafts/contract.yaml"},
		} {
			if twice, _ := runCaseIn(t, format, repo, "", args...); twice != once {
				t.Errorf("%s %q:\n%s\nwant\n%s", format, args, twice, once)
			}
		}
	}
	once, _ := runCase(t, repo, "", "-f", "drafts/contract.yaml")
	other, _ := runCase(t, repo, "", "-f", "drafts/contract.yaml", "-f", "drafts/../drafts/contract.yaml")
	if want := strings.ReplaceAll(once, `"drafts/contract.yaml"`, `"drafts/../drafts/contract.yaml"`); other != want {
		t.Errorf("with ..:\n%s\nwant\n%s", other, want)
	}
	// The repeated value is read at the place of the first, so the valid
	// contract, given after it, replaces it.
	valid, _ := runCase(t, repo, "", "-f", "drafts/valid.yaml")
	if got, _ := runCase(t, repo, "", "-f", "drafts/contract.yaml", "-f", "drafts/valid.yaml", "-f", "./drafts/contract.yaml"); got != valid {
		t.Errorf("repeated after another:\n%s\nwant\n%s", got, valid)
	}
}

// Criterion 14 of spec 001 without --strict: the command of the criterion
// exits with code 0 and reports what the golden case context-platform
// reports with --strict.
func TestContextPlatformWithoutStrict(t *testing.T) {
	t.Chdir(caseRepo(t, "context-platform"))
	want, err := os.ReadFile("../expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := run([]string{"validate", "--context", "platform", "--platform", "platform/", "--source", "groups/billing/", "--format", "json", "--now", goldenNow}, strings.NewReader(""), &stdout, &stderr)
	if exit != exitOK || stdout.String() != string(want) || stderr.Len() > 0 {
		t.Errorf("exit %d, stderr %q, stdout\n%s\nwant 0, nothing, expected.json of context-platform", exit, stderr.String(), stdout.String())
	}
}

// The scope of the text summary lists the -f inputs in the order given, each
// once at its first place, and the environments checked for them: for a
// PolicyBinding and an Exemption those they name, and none for a resource
// that no finding of an environment points to (spec 001, Output).
func TestScopeSummaryOfPipedInputs(t *testing.T) {
	h := "apiVersion: symplegate.org/v1alpha1\n"
	piped := func(kind, spec string) string {
		return h + "kind: " + kind + "\nmetadata:\n  name: piped\nspec:\n  reason: r\n" + spec
	}
	binding := func(environments string) string {
		return piped("PolicyBinding", "  selector: {}\n  forbid: { capabilities: [logs-body] }\n"+environments)
	}
	exemption := func(fields string) string {
		return piped("Exemption", "  scope: { api: billing:invoices }\n  expires: 2027-06-30\n"+fields)
	}
	gateway := h + "kind: Gateway\nmetadata:\n  name: piped\nspec: {}\n"
	override := func(names string) string {
		return h + "kind: GatewayOverride\nmetadata: { gateway: main, " + names + " }\nspec: {}\n"
	}
	stdin := map[string]string{
		"a LabelDefinition":                          h + "kind: LabelDefinition\nmetadata:\n  name: tier\nspec:\n  description: Service tier\n  values: [gold, silver]\n",
		"a PolicyBinding for prod":                   binding("  environments: [prod]\n"),
		"a PolicyBinding for prod and none":          binding("  environments: [prod, nowhere]\n"),
		"a PolicyBinding for prod, with --env":       binding("  environments: [prod]\n"),
		"a PolicyBinding for nothing":                binding("  environments: []\n"),
		"a Gateway":                                  gateway,
		"a Gateway, with --env":                      gateway,
		"a GatewayOverride for prod":                 override("environment: prod"),
		"a GatewayOverride for prod, with --env":     override("environment: prod"),
		"a GatewayOverride for a bundle":             override("bundle: finance"),
		"a GatewayOverride for a bundle, with --env": override("bundle: finance"),
		"an Exemption for test":                      exemption("  ref: spg-jwt\n  mode: skip\n  environments: [test]\n"),
		"an Exemption from a rule":                   exemption("  rule: style:paths\n"),
		"an Exemption from a rule and from a policy": exemption("  rule: style:paths\n  ref: spg-jwt\n  mode: skip\n"),
	}
	for _, tt := range []struct {
		name, repo string
		args       []string
		want       string
	}{
		{"order given, first place", "scope-pipe-written-dir", []string{"-f", "drafts/a.yaml", "-f", "../repo/drafts/b.yaml", "-f", "drafts/a.yaml"},
			"(scope: files drafts/a.yaml, ../repo/drafts/b.yaml; environments: all)\n"},
		{"order given, reversed", "scope-pipe-written-dir", []string{"-f", "../repo/drafts/b.yaml", "-f", "drafts/a.yaml"},
			"(scope: files ../repo/drafts/b.yaml, drafts/a.yaml; environments: all)\n"},
		{"a PolicyDefinition", "valid-examples", []string{"-f", "platform/policy-definitions/spg-jwt/1.0.0.yaml"},
			"(scope: files platform/policy-definitions/spg-jwt/1.0.0.yaml; environments: all)\n"},
		{"an Environment", "valid-examples", []string{"-f", "platform/environments/prod.yaml"},
			"(scope: files platform/environments/prod.yaml; environments: none)\n"},
		{"a Policy", "changed-definition", []string{"-f", "platform/policies/strict-jwt.yaml"},
			"(scope: files platform/policies/strict-jwt.yaml; environments: all)\n"},
		{"a PolicyBinding", "scope-group-contracts", []string{"-f", "platform/policy-bindings/all.yaml"},
			"(scope: files platform/policy-bindings/all.yaml; environments: all)\n"},
		{"an Exemption", "exemption-replacement", []string{"-f", "platform/exemptions/swap.yaml"},
			"(scope: files platform/exemptions/swap.yaml; environments: all)\n"},
		{"a Ruleset", "file-references", []string{"-f", "platform/rulesets/api-style.yaml"},
			"(scope: files platform/rulesets/api-style.yaml; environments: none)\n"},
		{"a LabelDefinition", "valid-examples", []string{"-f", "-"},
			"(scope: files <stdin>; environments: none)\n"},
		{"a PolicyBinding for prod", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: prod)\n"},
		{"a PolicyBinding for prod and none", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: prod)\n"},
		{"a PolicyBinding for prod, with --env", "valid-examples", []string{"-f", "-", "--env", "test"}, "(scope: files <stdin>; environments: none)\n"},
		{"a PolicyBinding for nothing", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: none)\n"},
		{"a Gateway", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: all)\n"},
		{"a Gateway, with --env", "valid-examples", []string{"-f", "-", "--env", "test"}, "(scope: files <stdin>; environments: test)\n"},
		{"a GatewayOverride for prod", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: prod)\n"},
		{"a GatewayOverride for prod, with --env", "valid-examples", []string{"-f", "-", "--env", "test"}, "(scope: files <stdin>; environments: none)\n"},
		{"a GatewayOverride for a bundle", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: all)\n"},
		{"a GatewayOverride for a bundle, with --env", "valid-examples", []string{"-f", "-", "--env", "test"}, "(scope: files <stdin>; environments: test)\n"},
		{"an Exemption for test", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: test)\n"},
		{"an Exemption from a rule", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: none)\n"},
		{"an Exemption from a rule and from a policy", "valid-examples", []string{"-f", "-"}, "(scope: files <stdin>; environments: none)\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := runCaseIn(t, "text", caseRepo(t, tt.repo), stdin[tt.name], tt.args...)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("%q: output\n%s\nwant it to end with %q", tt.args, got, tt.want)
			}
		})
	}
}
