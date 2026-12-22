// Package index builds what the rules of gwr validate look at: it loads a
// configuration repository, checks the resources against their schemas,
// merges the overrides and indexes the result, once for the base and once
// per environment. It reports the findings of these stages but runs no rule,
// so that validate, explain, render and the second load for --base can all
// call it.
//
// The stages are added milestone by milestone (specs/001-resource-model/
// tasks.md); for now Build only checks that the repository can be read.
package index

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
)

// Inputs are what Build reads.
type Inputs struct {
	// Root is the root of the configuration repository.
	Root string
}

// Index holds the resources of one variant: the base group.yaml files, or
// their merge with the overrides of one environment.
type Index struct{}

// Built is the result of Build.
type Built struct {
	// Base is the index of the base variant.
	Base *Index
	// Files counts the resource files and -f inputs that were read.
	Files int
}

// RuleContext is what a rule needs besides the index.
type RuleContext struct {
	// Now is the validation date, at midnight UTC.
	Now time.Time
	// Environment is the environment of the variant, empty for the base.
	Environment string
}

// Build reads the inputs. An error means the inputs cannot be read at all,
// which is exit code 2; problems in the repository are findings.
func Build(in Inputs) (*Built, []finding.Finding, error) {
	if err := readableDir(in.Root); err != nil {
		return nil, nil, fmt.Errorf("cannot read the repository: %w", err)
	}
	return &Built{Base: &Index{}}, nil, nil
}

func readableDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	if err != nil && !errors.Is(err, io.EOF) { // io.EOF: the directory is empty
		return err
	}
	return nil
}
