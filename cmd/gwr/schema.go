package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/schema"
)

func newSchemaCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schema",
		Short: "Work with the JSON Schemas of the resource kinds",
		// Runnable with no arguments, so that cobra rejects unknown subcommands.
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return c.Help()
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "export <dir>",
		Short: "Write one JSON Schema file per kind into a directory",
		Args: func(_ *cobra.Command, args []string) error {
			switch {
			case len(args) == 0 || args[0] == "":
				return fmt.Errorf("schema export needs the directory to write to")
			case len(args) > 1:
				return fmt.Errorf("unexpected argument %q", args[1])
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			return exportSchemas(args[0])
		},
	})
	return cmd
}

// exportSchemas writes the schema files into dir, creating it if needed.
// Files of these names are overwritten; other files stay.
func exportSchemas(dir string) error {
	files, err := schema.Files()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot write %s: %w", dir, reason(err))
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		target := filepath.Join(dir, name)
		if err := os.WriteFile(target, files[name], 0o644); err != nil {
			return fmt.Errorf("cannot write %s: %w", target, reason(err))
		}
	}
	return nil
}

// reason is the operating system's reason without the path, which the
// message names already.
func reason(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
