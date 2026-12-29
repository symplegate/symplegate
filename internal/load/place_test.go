package load

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// input reads a value as "gwr" does: a platform input, or a source behind
// "source:".
func input(t *testing.T, value string) Input {
	t.Helper()
	parse := ParsePlatform
	if v, ok := strings.CutPrefix(value, "source:"); ok {
		value, parse = v, ParseSource
	}
	in, err := parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestPlace(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"repo/platform/env.yaml":             env,
		"repo/platform/definitions/a.yaml":   "a: 1\n",
		"repo/platform/teams/billing/x.yaml": "a: 1\n",
		"repo/platform/teams/billing/own/x":  "",
		"repo/platform/.cache/x":             "",
		"repo/groups/x.yaml":                 "a: 1\n",
		"shared/definitions/x.yaml":          "a: 1\n",
		"repo/other/platform/x.yaml":         "a: 1\n",
		"repo/other/x/y.yaml":                "a: 1\n",
		"repo/other/loop/x.yaml":             "a: 1\n",
	})
	for link, target := range map[string]string{
		"repo/link":             "platform",
		"repo/platform/link":    "definitions",
		"repo/platform/shared":  "../../shared",
		"repo/x":                "other/x",
		"repo/alias":            "x/../platform", // other/platform for the system
		"repo/loop":             "x/../loop",     // other/loop for the system
		"repo/platform/nowhere": "nothing",
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(dir, "repo"))
	abs, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, to string
		inputs   []string
		// want is the directory, or a part of the error behind "!".
		want string
	}{
		{"the input itself", "platform", []string{"platform/"}, "platform"},
		{"below it", "platform/definitions", []string{"platform"}, "platform/definitions"},
		{"new directories", "platform/a/b", []string{"platform"}, "platform/a/b"},
		{"written in another way", ".//platform/x/../definitions/", []string{"./platform/"}, "platform/definitions"},
		{"an absolute path, written as the input is", abs + "/platform/definitions", []string{"platform"}, "platform/definitions"},
		{"below an absolute input", "platform/definitions", []string{abs + "/platform"}, abs + "/platform/definitions"},
		{"below the working directory", "platform/definitions", []string{"."}, "platform/definitions"},
		{"the working directory", ".", []string{"."}, "."},
		{"from another directory", "../repo/platform/definitions", []string{"../repo/platform"}, "../repo/platform/definitions"},
		{"an input that is a link", "link/definitions", []string{"link"}, "link/definitions"},
		{"the input behind a link to it", "platform/definitions", []string{"link"}, "link/definitions"},
		{"a link to the input", "link/definitions", []string{"platform"}, "platform/definitions"},
		{"an input that is a link below another one", "platform/shared/definitions", []string{"platform", "platform/shared"}, "platform/shared/definitions"},
		{"two platform inputs", "platform/teams/new", []string{"platform", "platform/teams"}, "platform/teams/new"},
		{"below a source that lies above the platform", "platform/definitions", []string{"platform", "source:."}, "platform/definitions"},
		{"next to a source", "platform/teams/new", []string{"platform", "source:billing=platform/teams/billing"}, "platform/teams/new"},
		{"next to a file of a source", "platform/teams/billing", []string{"platform", "source:platform/teams/billing/x.yaml"}, "platform/teams/billing"},
		{"a platform input inside a source", "platform/teams/billing/own/new", []string{"platform", "source:platform/teams", "platform/teams/billing/own"}, "platform/teams/billing/own/new"},

		{"a link whose target leads out of another link", "alias/definitions", []string{"other/platform"}, "other/platform/definitions"},
		{"a link whose target reads like itself", "loop/new", []string{"other"}, "other/loop/new"},

		{"a link beside the one it reads like", "alias/definitions", []string{"platform"}, "!it lies in no directory that --platform names"},
		{"a link whose target reads like itself, outside", "loop/new", []string{"platform"}, "!it lies in no directory that --platform names"},
		{"outside", "groups", []string{"platform"}, "!it lies in no directory that --platform names"},
		{"above", ".", []string{"platform"}, "!it lies in no directory that --platform names"},
		{"a name that only begins like the input", "platform-x", []string{"platform"}, "!it lies in no directory that --platform names"},
		{"next to a file input", "platform/definitions", []string{"platform/env.yaml"}, "!it lies in no directory that --platform names"},
		{"a file input", "platform/env.yaml", []string{"platform/env.yaml"}, "!it lies in no directory that --platform names"},
		{"a source", "groups", []string{"platform", "source:groups"}, "!its files belong to --source groups"},
		{"below a source", "platform/teams/billing/new", []string{"platform", "source:billing=platform/teams/billing"}, "!its files belong to --source billing=platform/teams/billing"},
		{"a dot name", "platform/.cache", []string{"platform"}, "!gwr does not read platform/.cache, because its name starts with a dot"},
		{"below a new dot name", "platform/a/.new/b", []string{"platform"}, "!gwr does not read platform/a/.new, because its name starts with a dot"},
		{"a link", "platform/link", []string{"platform"}, "!gwr does not read platform/link, because it is a symbolic link"},
		{"below a link", "platform/link/new", []string{"platform"}, "!gwr does not read platform/link, because it is a symbolic link"},
		{"a link to nothing", "platform/nowhere", []string{"platform"}, "!gwr does not read platform/nowhere, because it is a symbolic link"},
		{"a link that another input runs through", "platform/link/new", []string{"platform", "platform/link/a.yaml"}, "!it goes through a symbolic link below --platform platform"},
		{"a name that is not UTF-8", "platform/caf\xe9/x", []string{"platform"}, "!gwr cannot read platform/caf\xe9, because its name is not UTF-8"},
		{"a file", "platform/env.yaml", []string{"platform"}, "!platform/env.yaml is not a directory"},
		{"below a file", "platform/env.yaml/x", []string{"platform"}, "!platform/env.yaml is not a directory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var inputs []Input
			for _, v := range c.inputs {
				inputs = append(inputs, input(t, v))
			}
			dir, got, err := Place(inputs, c.to)
			if err != nil {
				got = "!" + err.Error()
			} else if want, err := filepath.Abs(got); err != nil || dir != want {
				t.Errorf("Place(%q, %q) names the directory %s, want %s", c.inputs, c.to, dir, want)
			}
			if got != c.want {
				t.Errorf("Place(%q, %q) = %q, want %q", c.inputs, c.to, got, c.want)
			}
		})
	}

	// On a file system that ignores letter case, the directory exists in
	// another spelling; on any other, it is a new one.
	_, got, err := Place([]Input{input(t, "platform")}, "platform/Definitions/x")
	if _, statErr := os.Stat("platform/Definitions"); statErr != nil {
		if err != nil || got != "platform/Definitions/x" {
			t.Errorf("a new directory in another letter case: %q, %v", got, err)
		}
	} else if err == nil || err.Error() != "platform/Definitions exists in another spelling, such as another letter case" {
		t.Errorf("another letter case: %q, %v", got, err)
	}
}

// LoadPlatform reads what belongs to a platform input and nothing else: a
// source takes its files also out of a platform input around it.
func TestLoadPlatform(t *testing.T) {
	const broken = "a: ["
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"platform/env.yaml":               env,
		"platform/teams/a.yaml":           broken,
		"platform/teams/own/b.yaml":       env,
		"platform/teams/secret/c.yaml":    broken,
		"platform/billing.yaml":           broken,
		"platform/teams/own/.hidden.yaml": broken,
		"groups/x.yaml":                   broken,
		"platform/linked/x.yaml":          broken,
	})
	t.Chdir(dir)
	if err := os.Symlink("platform/linked", "link"); err != nil {
		t.Fatal(err)
	}
	// A directory that cannot be listed ends the run only in an input that is
	// read.
	secret := filepath.Join(dir, "platform/teams/secret")
	if err := os.Chmod(secret, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secret, 0o700) })
	inputs := []Input{input(t, "platform"), input(t, "source:platform/teams"), input(t, "platform/teams/own"), input(t, "source:platform/billing.yaml"), input(t, "source:groups"), input(t, "source:link")}
	r, err := LoadPlatform(inputs)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range r.Files {
		files = append(files, f.Path)
	}
	if want := []string{"platform/env.yaml", "platform/teams/own/b.yaml"}; !slices.Equal(files, want) {
		t.Errorf("files %q, want %q", files, want)
	}
	if got := codes(r); !slices.Equal(got, []string{"LOAD_DUPLICATE platform/teams/own/b.yaml:4:9"}) {
		t.Errorf("findings %q, want only that of the second environment", got)
	}
}
