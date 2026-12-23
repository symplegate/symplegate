// Package validate runs gwr validate: it builds the indexes of a
// configuration, runs the rules over them and returns the findings in
// report order.
package validate

import (
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
)

// Options configure a run.
type Options struct {
	// Inputs are the --platform options, then the --source options, each in
	// the order given.
	Inputs []load.Input
	// Now is the validation date, at midnight UTC.
	Now time.Time
}

// Result is what a run found.
type Result struct {
	// Findings are sorted, without duplicates.
	Findings []finding.Finding
	// Files counts the resource files and -f inputs in scope.
	Files int
}

// rule checks one index and reports its findings.
type rule func(*index.Index, *index.RuleContext) []finding.Finding

// rules run on the base index; the indexes per environment follow with the
// merge. The rule groups of spec 001 are added here milestone by milestone.
var rules []rule

// Run validates the configuration. An error means the run could not be done at
// all, which is exit code 2.
func Run(o Options) (Result, error) {
	built, fs, err := index.Build(o.Inputs)
	if err != nil {
		return Result{}, err
	}
	ctx := &index.RuleContext{Now: o.Now}
	for _, r := range rules {
		fs = append(fs, r(built.Base, ctx)...)
	}
	return Result{Findings: finding.Sort(fs), Files: built.Files}, nil
}
