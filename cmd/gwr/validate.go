package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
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
	piped     []string
	groups    []string
	envs      []string
	changed   []string
	context   string
	base      string
	baseSet   bool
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
		Use:   "validate --platform <path>... [--source [<group-path>=]<path>]... [-f <file> | -f -]... [--group <path>[,<path>]...]... [--env <env>[,<env>]...]... [--changed-files <file> | --changed-files -] [--context repository|platform] [--base <dir>]",
		Short: "Check a configuration against the resource model",
		Args:  noInputArguments,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.nowSet = cmd.Flags().Changed("now")
			fl.baseSet = cmd.Flags().Changed("base")
			return runValidate(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "a file or directory with groups, overrides and contracts, as [<group-path>=]<path>; repeatable")
	f.StringArrayVarP(&fl.piped, "file", "f", nil, "a file with resources to check in place of those with the same identity, or - for standard input; repeatable")
	f.StringArrayVar(&fl.groups, "group", nil, "check the resources of a group, its subgroups and the contracts for their APIs; comma-separated, repeatable")
	f.StringArrayVar(&fl.envs, "env", nil, "merge and check only this environment; comma-separated, repeatable")
	f.StringArrayVar(&fl.changed, "changed-files", nil, "a file with the changed paths, one per line, or - for standard input; check what they affect")
	f.StringVar(&fl.context, "context", "repository", "repository, or platform if the inputs hold only part of the groups")
	f.StringVar(&fl.base, "base", "", "a directory with the state before the change")
	f.StringVar(&fl.format, "format", "text", "output format: text, json or junit")
	f.StringVar(&fl.now, "now", "", "validation date as YYYY-MM-DD (default: today in UTC)")
	f.BoolVar(&fl.strict, "strict", false, "treat warnings as errors for the exit code")
	once(f, "changed-files")
	return cmd
}

// noInputArguments refuses every positional argument.
func noInputArguments(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q: name the inputs with --platform and --source", args[0])
	}
	return nil
}

// reportWriter writes the report of a run.
type reportWriter func(io.Writer, []finding.Finding, report.Summary) error

// reportFormat returns what writes the --format of a command.
func reportFormat(format, command string) (reportWriter, error) {
	switch format {
	case "text":
		return report.WriteText, nil
	case "json":
		return report.WriteJSON, nil
	case "junit":
		return func(w io.Writer, fs []finding.Finding, s report.Summary) error {
			return report.WriteJUnit(w, command, fs, s)
		}, nil
	}
	return nil, fmt.Errorf("invalid value %q for --format: want text, json or junit", format)
}

// checkContext checks the --context value.
func checkContext(value string) error {
	if value != "repository" && value != "platform" {
		return fmt.Errorf("invalid value %q for --context: want repository or platform", value)
	}
	return nil
}

func runValidate(cmd *cobra.Command, fl validateFlags) error {
	write, err := reportFormat(fl.format, "gwr validate")
	if err != nil {
		return err
	}
	now, err := validationDate(fl.now, fl.nowSet, time.Now())
	if err != nil {
		return err
	}
	inputs, err := parseInputs(fl.platforms, fl.sources)
	if err != nil {
		return err
	}
	groups, err := splitList("--group", fl.groups, true)
	if err != nil {
		return err
	}
	envs, err := splitList("--env", fl.envs, false)
	if err != nil {
		return err
	}
	if err := checkPiped(fl.piped); err != nil {
		return err
	}
	if err := checkChanged(fl.changed, fl.piped); err != nil {
		return err
	}
	if err := checkContext(fl.context); err != nil {
		return err
	}
	if fl.baseSet && fl.base == "" {
		return errors.New(`invalid value "" for --base: want a directory`)
	}
	opts := validate.Options{
		Inputs:   inputs,
		Piped:    fl.piped,
		Stdin:    cmd.InOrStdin(),
		Groups:   groups,
		Envs:     envs,
		Platform: fl.context == "platform",
		Base:     fl.base,
		Now:      now,
	}
	if len(fl.changed) > 0 {
		opts.Changed, opts.HasChanged = fl.changed[0], true
	}
	res, err := runValidation(opts)
	if err != nil {
		return err
	}
	var scope *report.Scope
	if groups != nil || len(fl.piped) > 0 || opts.HasChanged || envs != nil {
		scope = &report.Scope{
			Groups:          groups,
			Files:           res.Piped,
			Changed:         opts.HasChanged,
			Environments:    res.Environments,
			AllEnvironments: res.AllEnvironments,
		}
	}
	if err := write(cmd.OutOrStdout(), res.Findings, report.NewSummary(res.Findings, res.Files, scope)); err != nil {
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

// splitList splits the values of --group or --env at "," and takes each
// item as written, without spaces removed or quotes read; a leading "/" of a
// group is optional, and an item given twice counts once (spec 001, Scope
// and context, Lists). An empty value or item is invalid, so that an unset
// variable in a pipeline does not silently change what is checked. nil
// means the option is not given.
func splitList(option string, values []string, group bool) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	out := []string{}
	for _, v := range values {
		for _, item := range strings.Split(v, ",") {
			if group {
				item = strings.TrimPrefix(item, "/")
			}
			if item == "" {
				return nil, fmt.Errorf("invalid value %q for %s: an item is empty", v, option)
			}
			if !slices.Contains(out, item) {
				out = append(out, item)
			}
		}
	}
	return out, nil
}

// checkPiped checks the -f values: none is empty, and standard input is read
// at most once (spec 001, Scope and context, Combining).
func checkPiped(values []string) error {
	stdin := false
	for _, v := range values {
		switch {
		case v == "":
			return errors.New(`invalid value "" for -f: want a file, or - for standard input`)
		case v == "-" && stdin:
			return errors.New("-f - is given twice: standard input can be read only once")
		case v == "-":
			stdin = true
		}
	}
	return nil
}

// checkChanged checks the --changed-files values: given at most once, not
// empty, and not standard input when -f reads it too, which counts at
// --changed-files (spec 001, Exit codes).
func checkChanged(values, piped []string) error {
	for i, v := range values {
		switch {
		case i > 0:
			return errors.New("--changed-files is given twice: name all changed paths in one list")
		case v == "":
			return errors.New(`invalid value "" for --changed-files: want a file, or - for standard input`)
		case v == "-" && slices.Contains(piped, "-"):
			return errors.New("--changed-files - and -f - are both given: standard input can be read only once")
		}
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
