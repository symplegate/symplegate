package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
)

// errFindings ends a run whose report is written and whose findings fail it:
// exit code 1, nothing more on stderr.
var errFindings = errors.New("findings fail the run")

type validateFlags struct {
	format string
	now    string
	nowSet bool
	strict bool
}

// runValidation runs the pipeline; tests replace it.
var runValidation = validate.Run

func newValidateCommand() *cobra.Command {
	var fl validateFlags
	cmd := &cobra.Command{
		Use:   "validate [path]",
		Short: "Check a configuration repository against the resource model",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			fl.nowSet = cmd.Flags().Changed("now")
			return runValidate(cmd, path, fl)
		},
	}
	f := cmd.Flags()
	f.StringVar(&fl.format, "format", "text", "output format: text or json")
	f.StringVar(&fl.now, "now", "", "validation date as YYYY-MM-DD (default: today in UTC)")
	f.BoolVar(&fl.strict, "strict", false, "treat warnings as errors for the exit code")
	return cmd
}

func runValidate(cmd *cobra.Command, path string, fl validateFlags) error {
	var write func(*cobra.Command, []finding.Finding, report.Summary) error
	switch fl.format {
	case "text":
		write = func(c *cobra.Command, fs []finding.Finding, s report.Summary) error {
			return report.WriteText(c.OutOrStdout(), fs, s)
		}
	case "json":
		write = func(c *cobra.Command, fs []finding.Finding, s report.Summary) error {
			return report.WriteJSON(c.OutOrStdout(), fs, s)
		}
	default: // junit follows with the report milestone of specs/001-resource-model/tasks.md
		return fmt.Errorf("invalid value %q for --format: want text or json", fl.format)
	}
	now, err := validationDate(fl.now, fl.nowSet, time.Now())
	if err != nil {
		return err
	}
	res, err := runValidation(validate.Options{Path: path, Now: now})
	if err != nil {
		return err
	}
	if err := write(cmd, res.Findings, report.NewSummary(res.Findings, res.Files)); err != nil {
		return err
	}
	if fails(finding.Count(res.Findings), fl.strict) {
		return errFindings
	}
	return nil
}

// validationDate is the value of --now, or the current date in UTC if the
// flag is not given. An empty value is invalid, so that an unset variable in
// a pipeline does not silently fall back to the clock.
func validationDate(flag string, set bool, clock time.Time) (time.Time, error) {
	if !set {
		y, m, d := clock.UTC().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
	}
	t, err := time.Parse(time.DateOnly, flag)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid value %q for --now: want an existing date as YYYY-MM-DD", flag)
	}
	return t, nil
}

// fails reports whether findings give exit code 1: an error, or with
// --strict a warning. Info findings never fail a run.
func fails(c finding.Counts, strict bool) bool {
	return c.Errors > 0 || strict && c.Warnings > 0
}
