package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var errNotImplemented = errors.New("not implemented")

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:                "gwr",
		Short:              "Check Gatewright configuration repositories",
		SilenceUsage:       true,
		SilenceErrors:      true,
		DisableSuggestions: true, // suggestions would add lines to the error
		CompletionOptions:  cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetHelpCommand(newHelpCommand())
	root.AddCommand(newValidateCommand(), newSchemaCommand())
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
