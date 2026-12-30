package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/andreaseri/gatewright/internal/version"
)

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:                "gwr",
		Short:              "Check Gatewright configurations, render them for Envoy, pack and push them",
		SilenceUsage:       true,
		SilenceErrors:      true,
		DisableSuggestions: true, // suggestions would add lines to the error
		CompletionOptions:  cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	// The --version that cobra adds itself prints another text and has a short form.
	show := root.Flags().Bool("version", false, "print the version of gwr")
	root.RunE = func(c *cobra.Command, args []string) error {
		if err := cobra.NoArgs(c, args); err != nil { // cobra lets those after "--" through
			return err
		}
		if *show {
			_, err := fmt.Fprintln(c.OutOrStdout(), version.Line("gwr"))
			return err
		}
		return c.Help()
	}
	root.SetHelpCommand(newHelpCommand())
	root.AddCommand(newValidateCommand(), newExplainCommand(), newGatewayCommand(), newRenderCommand(), newBundleCommand(), newPushCommand(), newWorkloadCommand(), newCatalogCommand(), newSchemaCommand())
	return root
}

// newHelpCommand replaces cobra's help command, which prints an unknown topic
// on stdout and exits with 0.
func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		RunE: func(c *cobra.Command, args []string) error {
			target, rest, err := c.Root().Find(args)
			if err != nil || len(rest) > 0 {
				return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
			}
			return target.Help()
		},
	}
}

// newParentCommand returns a command that only holds subcommands. An unknown
// one is reported as such, also with options behind it, which cobra would
// reject first (spec 001, Exit codes).
func newParentCommand(use, short string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		// Runnable with no arguments, so that cobra rejects unknown subcommands.
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return c.Help()
		},
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		if c == cmd && c.Flags().NArg() > 0 {
			return cobra.NoArgs(c, c.Flags().Args())
		}
		return err
	})
	return cmd
}

// onceAnnotation is sitedata.OnceAnnotation, which gwr does not link.
const onceAnnotation = "gatewright.org/once"

// once marks options of a list type that may be given only once: gwr takes
// a list only to refuse a second value. The command pages of the
// documentation site show them as not repeatable.
func once(f *pflag.FlagSet, names ...string) {
	for _, name := range names {
		if err := f.SetAnnotation(name, onceAnnotation, []string{"true"}); err != nil {
			panic(err)
		}
	}
}
