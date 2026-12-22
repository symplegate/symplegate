package main

// These tests pin the behaviour of github.com/spf13/pflag that the options of
// gwr validate rely on: --group and --env are comma-separated and repeatable,
// -f is repeatable without splitting, and "-" is a value.

import (
	"slices"
	"testing"

	"github.com/spf13/pflag"
)

func TestPflagListFlags(t *testing.T) {
	fs := pflag.NewFlagSet("pin", pflag.ContinueOnError)
	group := fs.StringSlice("group", nil, "")
	files := fs.StringArrayP("file", "f", nil, "")
	changed := fs.String("changed-files", "", "")
	err := fs.Parse([]string{"--group", "sales/orders,billing", "--group", "/sales", "-f", "a,b.yaml", "-f", "-", "--changed-files", "-"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sales/orders", "billing", "/sales"}; !slices.Equal(*group, want) {
		t.Errorf("--group: got %q, want %q", *group, want)
	}
	if want := []string{"a,b.yaml", "-"}; !slices.Equal(*files, want) {
		t.Errorf("-f: got %q, want %q", *files, want)
	}
	if *changed != "-" {
		t.Errorf("--changed-files: got %q, want -", *changed)
	}
}

// An empty item survives, so gwr rejects it itself.
func TestPflagStringSliceKeepsEmptyItems(t *testing.T) {
	fs := pflag.NewFlagSet("pin", pflag.ContinueOnError)
	env := fs.StringSlice("env", nil, "")
	if err := fs.Parse([]string{"--env", "test,,prod"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"test", "", "prod"}; !slices.Equal(*env, want) {
		t.Errorf("got %q, want %q", *env, want)
	}
}
