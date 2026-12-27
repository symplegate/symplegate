package sitedata

import (
	"maps"
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

func run(*cobra.Command, []string) error { return nil }

func TestCommands(t *testing.T) {
	root := &cobra.Command{Use: "gwr"}
	root.SetHelpCommand(&cobra.Command{Use: "help [command]", RunE: run})
	check := &cobra.Command{
		Use:   "check --platform <path>...\n  gwr check --binding <name>",
		Short: "Check something",
		RunE:  run,
	}
	f := check.Flags()
	f.StringArrayP("file", "f", nil, "a file; repeatable")
	f.StringArray("platform", []string{"platform/"}, "a platform")
	f.String("format", "text", "output format")
	f.StringArray("changed", nil, "a list of changed paths, given once")
	_ = f.SetAnnotation("changed", OnceAnnotation, []string{"true"})
	f.String("now", "", "the date")
	f.Bool("strict", false, "treat warnings as errors")
	f.Bool("color", true, "color the output")
	f.String("secret", "", "hidden")
	_ = f.MarkHidden("secret")
	f.String("old", "", "deprecated")
	_ = f.MarkDeprecated("old", "use --new")
	group := &cobra.Command{Use: "gateway", RunE: run}
	group.AddCommand(&cobra.Command{Use: "list", Short: "List the gateways", RunE: run})
	hidden := &cobra.Command{Use: "debug", Hidden: true, RunE: run}
	idle := &cobra.Command{Use: "idle"}
	root.AddCommand(check, group, hidden, idle)
	root.InitDefaultHelpCmd()

	files, err := Commands(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, []string{"gwr-check.yaml", "gwr-gateway-list.yaml"}) {
		t.Fatalf("got files %v", got)
	}
	expect(t, string(files["gwr-check.yaml"]), `
command: gwr check
use:
- gwr check --platform <path>...
- gwr check --binding <name> [flags]
short: Check something
options:
- name: changed
  type: string
  repeatable: false
  usage: a list of changed paths, given once
- name: color
  type: bool
  repeatable: false
  default: 'true'
  usage: color the output
- name: file
  shorthand: f
  type: string
  repeatable: true
  usage: a file; repeatable
- name: format
  type: string
  repeatable: false
  default: text
  usage: output format
- name: now
  type: string
  repeatable: false
  usage: the date
- name: platform
  type: string
  repeatable: true
  default: '[platform/]'
  usage: a platform
- name: strict
  type: bool
  repeatable: false
  usage: treat warnings as errors
`)
	expect(t, string(files["gwr-gateway-list.yaml"]), `
command: gwr gateway list
use:
- gwr gateway list [flags]
short: List the gateways
options: []
`)
}
