// Package sitedata turns the commands of gwr and the schemas of the kinds
// into the data files of the documentation site (spec 012, Generated pages).
// The shortcodes of the site make tables of them. Tests write and compare
// the files, as golden files: gwr itself does not link this package.
package sitedata

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v4"
)

// dump writes v as YAML without wrapping lines, so that the same value
// always gives the same bytes and a change shows as a change of one line.
func dump(v any) ([]byte, error) {
	return yaml.Dump(v, yaml.WithIndent(2), yaml.WithLineWidth(-1))
}

// Check compares the files in dir with files, by name: it returns one line
// per file that differs, is missing or is not in files.
func Check(dir string, files map[string][]byte) ([]string, error) {
	have, err := existing(dir)
	if err != nil {
		return nil, err
	}
	var diffs []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			diffs = append(diffs, name+" is missing")
		case err != nil:
			return nil, err
		case !bytes.Equal(data, files[name]):
			diffs = append(diffs, name+" differs")
		}
	}
	for _, name := range have {
		if _, ok := files[name]; !ok {
			diffs = append(diffs, name+" is not generated")
		}
	}
	return diffs, nil
}

// Write writes files into dir, which it creates if needed, and removes every
// other file there.
func Write(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	have, err := existing(dir)
	if err != nil {
		return err
	}
	for _, name := range have {
		if _, ok := files[name]; !ok {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// existing returns the names of the entries in dir, none if dir does not
// exist. A directory in it is an error, because Write would not remove it.
func existing(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			return nil, fmt.Errorf("%s holds a directory, %s", dir, e.Name())
		}
		names = append(names, e.Name())
	}
	return names, nil
}
