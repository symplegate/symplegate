package main

import "github.com/spf13/cobra"

func newSchemaCommand() *cobra.Command {
	schema := &cobra.Command{
		Use:   "schema",
		Short: "Work with the JSON Schemas of the resource kinds",
		// Runnable with no arguments, so that cobra rejects unknown subcommands.
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return c.Help()
		},
	}
	schema.AddCommand(&cobra.Command{
		Use:   "export <dir>",
		Short: "Write one JSON Schema file per kind into a directory",
		RunE: func(*cobra.Command, []string) error {
			return errNotImplemented
		},
	})
	return schema
}
