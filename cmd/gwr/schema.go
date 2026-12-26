package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/schema"
)

func newSchemaCommand() *cobra.Command {
	cmd := newParentCommand("schema", "Work with the JSON Schemas of the resource kinds")
	cmd.AddCommand(&cobra.Command{
		Use:   "export <dir>",
		Short: "Write the JSON Schemas of the kinds and of the policy adapters into a directory",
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

// exportSchemas writes the schemas of the kinds into dir and those of the
// adapters into its directory adapters, creating both if needed. Files of
// these names are overwritten; other files stay.
func exportSchemas(dir string) error {
	kinds, err := schema.Files()
	if err != nil {
		return err
	}
	adapters, err := schema.AdapterFiles()
	if err != nil {
		return err
	}
	if err := writeFiles(dir, kinds); err != nil {
		return err
	}
	return writeFiles(filepath.Join(dir, "adapters"), adapters)
}

func writeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot write %s: %w", dir, reason(err))
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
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
