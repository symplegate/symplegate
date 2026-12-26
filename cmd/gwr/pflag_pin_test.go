package main

// These tests pin the behaviour of github.com/spf13/pflag that the options of
// gwr validate rely on: --group, --env and -f are repeatable string arrays
// that keep each value as given, an empty one included, so that gwr splits
// --group and --env at "," itself and rejects empty items (spec 001, Scope
// and context, Lists); "-" is a value, also after the shorthand -f, and
// --file is the long form of -f.

import (
	"slices"
	"testing"

	"github.com/spf13/pflag"
)

func TestPflagListFlags(t *testing.T) {
	fs := pflag.NewFlagSet("pin", pflag.ContinueOnError)
	group := fs.StringArray("group", nil, "")
	files := fs.StringArrayP("file", "f", nil, "")
	changed := fs.String("changed-files", "", "")
	err := fs.Parse([]string{"--group", "sales/orders,billing", "--group", "/sales", "-f", "a,b.yaml", "-f", "-", "--file", "c.yaml", "--changed-files", "-"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sales/orders,billing", "/sales"}; !slices.Equal(*group, want) {
		t.Errorf("--group: got %q, want %q", *group, want)
	}
	if want := []string{"a,b.yaml", "-", "c.yaml"}; !slices.Equal(*files, want) {
		t.Errorf("-f: got %q, want %q", *files, want)
	}
	if *changed != "-" {
		t.Errorf("--changed-files: got %q, want -", *changed)
	}
}

// An empty value survives, also next to another one, and quotes and spaces
// are kept: a StringSlice would drop the first and read the others as CSV.
func TestPflagStringArrayKeepsValues(t *testing.T) {
	fs := pflag.NewFlagSet("pin", pflag.ContinueOnError)
	env := fs.StringArray("env", nil, "")
	if err := fs.Parse([]string{"--env", "", "--env", "prod", "--env", `"test", prod`}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"", "prod", `"test", prod`}; !slices.Equal(*env, want) {
		t.Errorf("got %q, want %q", *env, want)
	}
	if !fs.Changed("env") {
		t.Error("--env is not marked as given")
	}
	empty := pflag.NewFlagSet("pin", pflag.ContinueOnError)
	none := empty.StringArray("env", nil, "")
	if err := empty.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if *none != nil {
		t.Errorf("without --env: got %q, want nil", *none)
	}
}
