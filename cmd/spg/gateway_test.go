package main

// Golden tests of spg gateway list. Each directory below testdata/gateway-list
// is one repository with any number of runs:
//
//	repo/       the working directory of the runs, holding the inputs
//	<run>.args  the arguments behind gateway list, one per line
//	<run>.txt   the text output, or <run>.txt.err the findings on standard
//	            error, with which the exit code is 1
//	<run>.json  the same for JSON
//
// The inputs are those of golden_test.go. SPG_UPDATE_GOLDEN=1 rewrites the
// expected files.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const gatewayListRoot = "../../testdata/gateway-list"

func TestGatewayListGolden(t *testing.T) {
	root, err := filepath.Abs(gatewayListRoot)
	if err != nil {
		t.Fatal(err)
	}
	all, err := filepath.Glob(filepath.Join(root, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	unused := map[string]bool{}
	var runs []string
	for _, f := range all {
		if stem, ok := strings.CutSuffix(f, ".args"); ok {
			runs = append(runs, stem)
		} else if filepath.Base(f) != "repo" {
			unused[f] = true
		}
	}
	if len(runs) == 0 {
		t.Fatalf("no runs in %s", root)
	}
	for _, stem := range runs {
		c := goldenCase{dir: filepath.Dir(stem)}
		t.Run(filepath.Base(c.dir)+"/"+filepath.Base(stem), func(t *testing.T) {
			t.Chdir(filepath.Join(c.dir, "repo"))
			c.name = filepath.Base(stem)
			text, _ := c.optional(t, c.name+".args")
			for format, ext := range map[string]string{"text": ".txt", "json": ".json"} {
				args := append([]string{"gateway", "list", "--format", format}, strings.Fields(text)...)
				args = append(args, defaultInputs(t, ".", args)...)
				var stdout, stderr bytes.Buffer
				exit := run(args, strings.NewReader(""), &stdout, &stderr)
				name, out, other := c.name+ext, stdout, stderr
				if exit == exitFindings {
					name, out, other = name+".err", stderr, stdout
				} else if exit != exitOK {
					t.Fatalf("%s: exit code %d: %s", format, exit, stderr.String())
				}
				if other.Len() > 0 {
					t.Errorf("%s: exit code %d with output on both streams, or on the wrong one: %q", format, exit, other.String())
				}
				c.compare(t, name, out.String())
				delete(unused, filepath.Join(c.dir, name))
			}
		})
	}
	for f := range unused {
		t.Errorf("unknown file %s", f)
	}
}

func TestGatewayListExitCode2(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join(gatewayListRoot, "example", "repo"))
	if err != nil {
		t.Fatal(err)
	}
	const v1 = "apiVersion: symplegate.org/v1alpha1\n"
	other := t.TempDir()
	for name, text := range map[string]string{
		"none/x.yaml":     v1 + "kind: LabelDefinition\nmetadata: { name: x }\nspec: { description: x }\n",
		"gateway/x.yaml":  v1 + "kind: Gateway\nmetadata: { name: main }\nspec: {}\n",
		"env/x.yaml":      v1 + "kind: Environment\nmetadata: { name: prod }\nspec: { secretStore: { type: env } }\n",
		"broken/x.yaml":   "apiVersion: [\n",
		"unnamed/x.yaml":  v1 + "kind: Gateway\nmetadata: {}\nspec: {}\n",
		"override/x.yaml": v1 + "kind: GatewayOverride\nmetadata: { gateway: main }\nspec: {}\n",
	} {
		f := filepath.Join(other, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	const noGateway, noEnvironment = "no Gateway is among the inputs", "no Environment is among the inputs"
	for _, tt := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{"argument", []string{"main", "--platform=platform"}, `unexpected argument "main": name the inputs with --platform and --source`},
		{"format before the inputs", []string{"--format=junit"}, `invalid value "junit" for --format: want text or json`},
		{"no platform", nil, "--platform is required"},
		{"empty platform", []string{"--platform="}, `invalid value "" for --platform`},
		{"empty source", []string{"--platform=platform", "--source="}, `invalid value "" for --source`},
		{"empty environment", []string{"--platform=platform", "--env="}, `invalid value "" for --env`},
		{"input that does not exist", []string{"--platform=nope", "--env=nope"}, "cannot read --platform nope"},
		{"unknown environment", []string{"--platform=platform", "--env=prod,nope,nada"}, `unknown value "nope" for --env: no Environment of that name is among the inputs`},
		{"no gateway", []string{"--platform", other + "/none", "--platform", other + "/env"}, noGateway},
		{"no gateway before no environment", []string{"--platform", other + "/none"}, noGateway},
		{"an unnamed gateway", []string{"--platform", other + "/unnamed", "--platform", other + "/env"}, noGateway},
		{"an override", []string{"--platform", other + "/override", "--platform", other + "/env"}, noGateway},
		{"a broken file", []string{"--platform", other + "/broken", "--platform", other + "/env"}, noGateway},
		{"no environment before an unknown one", []string{"--platform", other + "/gateway", "--env=nope"}, noEnvironment},
		{"file", []string{"--platform=platform", "-f=x"}, "unknown shorthand flag: 'f'"},
		{"group", []string{"--platform=platform", "--group=billing"}, "unknown flag: --group"},
		{"context", []string{"--platform=platform", "--context=platform"}, "unknown flag: --context"},
		{"date", []string{"--platform=platform", "--now=2027-01-01"}, "unknown flag: --now"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range []string{"text", "json"} {
				args := append([]string{"gateway", "list", "--format", format}, tt.args...)
				var stdout, stderr bytes.Buffer
				if exit := run(args, strings.NewReader(""), &stdout, &stderr); exit != exitUsage || stdout.Len() > 0 {
					t.Errorf("exit code %d and stdout %q, want 2 and nothing", exit, stdout.String())
				}
				if got := stderr.String(); !strings.HasPrefix(got, "spg: "+tt.stderr) || strings.Count(got, "\n") != 1 {
					t.Errorf("stderr %q, want one line starting with %q", got, tt.stderr)
				}
			}
		})
	}
}
