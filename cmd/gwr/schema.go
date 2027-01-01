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
	cmd.AddCommand(newSchemaExportCommand())
	return cmd
}

func newSchemaExportCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "export -o <dir>",
		Short: "Write the JSON Schemas of the kinds and of the policy adapters into a directory",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unexpected argument %q: name the directory with -o", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case !cmd.Flags().Changed("output"):
				return errors.New("-o is required: name the directory to write to")
			case output == "":
				return errors.New(`invalid value "" for -o: want a directory`)
			}
			return exportSchemas(output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "the directory to write the schemas to; created if missing, other files in it stay")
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
