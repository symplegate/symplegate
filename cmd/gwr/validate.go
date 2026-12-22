package main

import "github.com/spf13/cobra"

func newValidateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [path]",
		Short: "Check a configuration repository against the resource model",
		RunE: func(*cobra.Command, []string) error {
			return errNotImplemented
		},
	}
}
