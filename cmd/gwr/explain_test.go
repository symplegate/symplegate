package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplainExitCode2(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join(explainRoot, "example", "repo"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	inputs := []string{"--platform", "platform", "--source", "groups"}
	const api, env = "billing:invoices", "--env=prod"
	// A Group with lists where maps belong, whose items have no name.
	const lists = "apiVersion: gatewright.org/v1alpha1\nkind: Group\nmetadata: { name: lists }\nspec: { apis: [{}], policyBindings: [{}] }\n"
	tests := []struct {
		name   string
		args   []string // without the inputs if they hold --platform
		stderr string
	}{
		{"nothing", nil, "nothing to explain: name an API as <group-path>:<api>, or --binding"},
		{"API and binding", []string{api, "--binding", "prod-baseline"}, `unexpected argument "billing:invoices": name either an API or --binding`},
		{"method without path", []string{api, "GET", env}, `unexpected argument "GET": a request needs both a method and a path`},
		{"four arguments", []string{api, "GET", "/", "/", env}, `unexpected argument "/": want <group-path>:<api> [<method> <path>]`},
		{"API without group", []string{"invoices", env}, `invalid API "invoices": want <group-path>:<api>`},
		{"API with an empty group", []string{"/:invoices", env}, `invalid API "/:invoices"`},
		{"API with an empty name", []string{"billing:", env}, `invalid API "billing:"`},
		{"empty API", []string{"", env}, `invalid API ""`},
		{"method in lower case", []string{api, "get", "/", env}, `invalid method "get": want one that Envoy accepts, in upper case, such as POST`},
		{"method that Envoy does not know", []string{api, "M-SEARCH", "/", env}, `invalid method "M-SEARCH"`},
		{"empty method", []string{api, "", "/", env}, `invalid method ""`},
		{"path without slash", []string{api, "GET", "invoices", env}, `invalid path "invoices": want one that starts with "/"`},
		{"path that is only a query", []string{api, "GET", "?a=/", env}, `invalid path "?a=/"`},
		{"escape in the path", []string{api, "GET", "/a%2Fb", env}, `invalid path "/a%2Fb": want a normalized path, without "%"`},
		{"fragment in the path", []string{api, "GET", "/a#b", env}, `invalid path "/a#b": want a normalized path, without "#"`},
		{"path parameter", []string{api, "GET", "/a;x=1", env}, `invalid path "/a;x=1": want a normalized path, without ";"`},
		{"backslash in the path", []string{api, "GET", `/a\b`, env}, `invalid path "/a\\b": want a normalized path, without "\\"`},
		{"two slashes in the path", []string{api, "GET", "/a//b", env}, `invalid path "/a//b": want a normalized path, without "//"`},
		{"dot in the path", []string{api, "GET", "/a/./b", env}, `invalid path "/a/./b": want a normalized path, without the segment "."`},
		{"two dots in the path", []string{api, "GET", "/a/..?b", env}, `invalid path "/a/..?b": want a normalized path, without the segment ".."`},
		{"no environment", []string{api}, "--env is required"},
		{"empty environment", []string{api, "--env="}, `invalid value "" for --env`},
		{"empty item", []string{api, "--env=prod,,test"}, `invalid value "prod,,test" for --env`},
		{"format", []string{api, env, "--format=junit"}, `invalid value "junit" for --format: want text or json`},
		{"date", []string{api, env, "--now=today"}, `invalid value "today" for --now`},
		{"context", []string{api, env, "--context=group"}, `invalid value "group" for --context: want repository or platform`},
		{"date with binding", []string{"--binding=prod-baseline", "--now=today"}, "--now is given with --binding"},
		{"slices with binding", []string{"--binding=prod-baseline", "--slices=false"}, "--slices is given with --binding"},
		{"empty binding", []string{"--binding="}, `invalid value "" for --binding: want <name> or <group-path>:<name>`},
		{"last binding is empty", []string{"--binding=prod-baseline", "--binding="}, `invalid value "" for --binding`},
		{"binding with an empty group", []string{"--binding=/:networks"}, `invalid value "/:networks" for --binding`},
		{"binding with an empty name", []string{"--binding=sales:"}, `invalid value "sales:" for --binding`},
		{"standard input twice", []string{api, env, "-f-", "-f-"}, "-f - is given twice"},
		{"group", []string{api, env, "--group=billing"}, "unknown flag: --group"},
		{"changed files", []string{api, env, "--changed-files=-"}, "unknown flag: --changed-files"},
		{"base", []string{api, env, "--base=x"}, "unknown flag: --base"},
		{"strict", []string{api, env, "--strict"}, "unknown flag: --strict"},

		{"unknown group", []string{"nobody:invoices", env}, `unknown API "nobody:invoices": no Group "nobody" among the inputs lists it`},
		{"unknown API", []string{"billing:orders", env}, `unknown API "billing:orders": no Group "billing" among the inputs lists it`},
		{"name split at the first colon", []string{"billing:invoices:v2", env}, `unknown API "billing:invoices:v2": no Group "billing"`},
		{"API in a list", []string{"lists:0", env, "-f-"}, `unknown API "lists:0": no Group "lists"`},
		{"binding in a list", []string{"--binding=lists:0", "-f-"}, `unknown value "lists:0" for --binding: no Group "lists"`},
		{"environment with a leading slash", []string{api, "--env=/prod"}, `unknown value "/prod" for --env`},
		{"environment that only an override and an exemption name", []string{api, "--env=prod,dev"}, `unknown value "dev" for --env`},
		{"platform binding of a group", []string{"--binding=sales-networks"}, `unknown value "sales-networks" for --binding: no PolicyBinding of that name is among the inputs`},
		{"group binding of the platform", []string{"--binding=sales:prod-baseline"}, `unknown value "sales:prod-baseline" for --binding: no Group "sales" among the inputs lists it`},
		{"environment with binding", []string{"--binding=prod-baseline", "--env=dev"}, `unknown value "dev" for --env`},

		// The first in the order of the spec counts, whatever the order given.
		{"number of arguments before their form", []string{"x", "y"}, `unexpected argument "y"`},
		{"API before method", []string{"x", "y", "z"}, `invalid API "x"`},
		{"method before path", []string{api, "y", "z"}, `invalid method "y"`},
		{"arguments before options", []string{"x", "--format=xml"}, `invalid API "x"`},
		{"format before date", []string{"--now=x", "--format=x", "--binding=a"}, `invalid value "x" for --format`},
		{"date before source", []string{api, "--source=", "--now=x"}, `invalid value "x" for --now`},
		{"date with binding before source", []string{"--source=", "--binding=", "--now=2027-01-15"}, "--now is given with --binding"},
		{"platform before environment", []string{api, "--platform="}, `invalid value "" for --platform`},
		{"environment before -f", []string{api, "-f", ""}, "--env is required"},
		{"-f before context", []string{api, env, "--context=x", "-f", ""}, `invalid value "" for -f`},
		{"context before binding", []string{"--binding=", "--context=x"}, `invalid value "x" for --context`},
		{"binding before slices", []string{"--slices", "--binding="}, `invalid value "" for --binding`},
		{"options before inputs", []string{"--slices", "--binding=x", "--platform=missing"}, "--slices is given with --binding"},
		{"inputs before names", []string{"x:y", "--env=x", "--platform=missing"}, "cannot read --platform missing: "},
		{"-f before names", []string{"x:y", "--env=x", "-f=missing"}, "cannot read -f missing: "},
		{"API before environment", []string{"x:y", "--env=x"}, `unknown API "x:y"`},
		{"binding before environment", []string{"--binding=x", "--env=x"}, `unknown value "x" for --binding`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"explain"}, tt.args...)
			if !strings.Contains(strings.Join(tt.args, " "), "--platform") {
				args = append(args, inputs...)
			}
			var stdout, stderr bytes.Buffer
			exit := run(args, strings.NewReader(lists), &stdout, &stderr)
			got := stderr.String()
			if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(got, "gwr: "+tt.stderr) || strings.Count(got, "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, one line starting with %q", exit, stdout.String(), got, "gwr: "+tt.stderr)
			}
		})
	}
	t.Run("no platform", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if exit := run([]string{"explain", "x:y", "--env=x"}, strings.NewReader(""), &stdout, &stderr); exit != exitUsage || stderr.String() != "gwr: --platform is required\n" {
			t.Errorf("exit %d, stderr %q", exit, stderr.String())
		}
	})
}

// A file that a resource names and that cannot be read is exit code 2, as
// with gwr validate, with nothing on standard output.
func TestExplainUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(explainRoot, "example", "repo"))); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := os.Chmod("groups/billing/files/api-specs/invoices/1.4.2/openapi.yaml", 0); err != nil {
		t.Fatal(err)
	}
	for _, what := range [][]string{{"billing:invoices", "--env=prod"}, {"--binding=prod-baseline"}} {
		var stdout, stderr bytes.Buffer
		exit := run(append(append([]string{"explain"}, what...), "--platform=platform", "--source=groups"), strings.NewReader(""), &stdout, &stderr)
		if exit != exitUsage || stdout.Len() > 0 || !strings.HasPrefix(stderr.String(), "gwr: cannot read ") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", what, exit, stdout.String(), stderr.String())
		}
	}
}
