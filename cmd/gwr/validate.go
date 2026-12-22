package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
)

// errFindings ends a run whose report is written and whose findings fail it:
// exit code 1, nothing more on stderr.
var errFindings = errors.New("findings fail the run")

type validateFlags struct {
	platforms []string
	sources   []string
	format    string
	now       string
	nowSet    bool
	strict    bool
}

// runValidation runs the pipeline; tests replace it.
var runValidation = validate.Run

func newValidateCommand() *cobra.Command {
	var fl validateFlags
	cmd := &cobra.Command{
		Use:   "validate --platform <path>... [--source [<group-path>=]<path>]...",
		Short: "Check a configuration against the resource model",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unexpected argument %q: name the inputs with --platform and --source", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.nowSet = cmd.Flags().Changed("now")
			return runValidate(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "a file or directory with groups, overrides and contracts, as [<group-path>=]<path>; repeatable")
	f.StringVar(&fl.format, "format", "text", "output format: text or json")
	f.StringVar(&fl.now, "now", "", "validation date as YYYY-MM-DD (default: today in UTC)")
	f.BoolVar(&fl.strict, "strict", false, "treat warnings as errors for the exit code")
	return cmd
}

func runValidate(cmd *cobra.Command, fl validateFlags) error {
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
	inputs, err := parseInputs(fl.platforms, fl.sources)
	if err != nil {
		return err
	}
	res, err := runValidation(validate.Options{Inputs: inputs, Now: now})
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

// parseInputs reads the values of --platform and --source. Whether the
// inputs can be read is checked by the pipeline.
func parseInputs(platforms, sources []string) ([]load.Input, error) {
	var inputs []load.Input
	for _, v := range platforms {
		in, err := load.ParsePlatform(v)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	for _, v := range sources {
		in, err := load.ParseSource(v)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	return inputs, nil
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
