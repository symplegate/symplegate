package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/outdir"
	"github.com/andreaseri/gatewright/internal/render"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
	"github.com/andreaseri/gatewright/internal/version"
)

type renderFlags struct {
	validateFlags
	target        validate.Target
	output        string
	validationDir string
	// given holds the names of the options on the command line.
	given map[string]bool
}

func newRenderCommand() *cobra.Command {
	var fl renderFlags
	cmd := &cobra.Command{
		Use:   "render --platform <path>... [--source [<group-path>=]<path>]... [--gateway <name>] [--bundle <name>] --env <env> -o <dir> [--now YYYY-MM-DD] [--format text|json|junit] [--validation-dir <dir>] [--group <path>[,<path>]...]... [--changed-files <file> | --changed-files -] [-f <file> | -f -]... [--context repository|platform]",
		Short: "Render the Envoy configuration of a gateway in an environment",
		Args:  noInputArguments,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.given = map[string]bool{}
			for _, name := range []string{"now", "gateway", "bundle", "output", "validation-dir"} {
				fl.given[name] = cmd.Flags().Changed(name)
			}
			return runRender(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "a file or directory with groups, overrides and contracts, as [<group-path>=]<path>; repeatable")
	f.StringArrayVarP(&fl.piped, "file", "f", nil, "a file with resources to render in place of those with the same identity, or - for standard input; repeatable; the result is a preview")
	f.StringVar(&fl.target.Gateway, "gateway", "", "the Gateway to render (default: the only one)")
	f.StringVar(&fl.target.Bundle, "bundle", "", "the bundle of the gateway to render (default: the only one)")
	f.StringArrayVar(&fl.envs, "env", nil, "the environment to render")
	f.StringVarP(&fl.output, "output", "o", "", "the directory to write the bundle to; it must be empty or not exist")
	f.StringVar(&fl.validationDir, "validation-dir", "", "a directory for files that envoy --mode validate can check, one per time slice; it must be empty or not exist")
	f.StringArrayVar(&fl.groups, "group", nil, "render only the APIs of a group and its subgroups; comma-separated, repeatable; the result is a preview")
	f.StringArrayVar(&fl.changed, "changed-files", nil, "a file with the changed paths, one per line, or - for standard input; render only the groups that they affect; the result is a preview")
	f.StringVar(&fl.context, "context", "repository", "repository, or platform if the inputs hold only part of the groups; the result is then a preview")
	f.StringVar(&fl.format, "format", "text", "output format of the findings: text, json or junit")
	f.StringVar(&fl.now, "now", "", "reference date as YYYY-MM-DD (default: today in UTC)")
	return cmd
}

// options checks the command line in the order of spec 003, Command.
func (fl renderFlags) options() (validate.Options, reportWriter, error) {
	var o validate.Options
	fail := func(err error) (validate.Options, reportWriter, error) { return o, nil, err }
	write, err := reportFormat(fl.format, "gwr render")
	if err != nil {
		return fail(err)
	}
	if o.Now, err = validationDate(fl.now, fl.given["now"], time.Now()); err != nil {
		return fail(err)
	}
	if o.Inputs, err = parseInputs(fl.platforms, fl.sources); err != nil {
		return fail(err)
	}
	if o.Groups, err = splitList("--group", fl.groups, true); err != nil {
		return fail(err)
	}
	if o.Envs, err = splitList("--env", fl.envs, false); err != nil {
		return fail(err)
	}
	switch len(o.Envs) {
	case 0:
		return fail(errors.New("--env is required: name the environment to render"))
	case 1:
	default:
		return fail(errors.New("--env names several environments: render works on exactly one"))
	}
	if err := checkPiped(fl.piped); err != nil {
		return fail(err)
	}
	o.Piped = fl.piped
	if err := checkChanged(fl.changed, fl.piped); err != nil {
		return fail(err)
	}
	if len(fl.changed) > 0 {
		o.Changed, o.HasChanged = fl.changed[0], true
	}
	if err := checkContext(fl.context); err != nil {
		return fail(err)
	}
	o.Platform = fl.context == "platform"
	for _, x := range []struct{ option, name, value, want string }{
		{"--gateway", "gateway", fl.target.Gateway, "the name of a Gateway"},
		{"--bundle", "bundle", fl.target.Bundle, "the name of a bundle"},
		{"-o", "output", fl.output, "a directory"},
		{"--validation-dir", "validation-dir", fl.validationDir, "a directory"},
	} {
		if fl.given[x.name] && x.value == "" {
			return fail(fmt.Errorf("invalid value \"\" for %s: want %s", x.option, x.want))
		}
		if x.name == "output" && !fl.given[x.name] {
			return fail(errors.New("-o is required: name the directory to write to"))
		}
	}
	return o, write, nil
}

// directories checks the directories to write to and returns them, checks
// nil without --validation-dir.
func (fl renderFlags) directories() (out, checks *outdir.Dir, err error) {
	if out, err = outdir.Check("-o", fl.output); err != nil || fl.validationDir == "" {
		return out, nil, err
	}
	if checks, err = outdir.Check("--validation-dir", fl.validationDir); err != nil {
		return nil, nil, err
	}
	switch {
	case outdir.Within(fl.validationDir, fl.output):
		return nil, nil, fmt.Errorf("--validation-dir %s lies in -o %s", fl.validationDir, fl.output)
	case outdir.Within(fl.output, fl.validationDir):
		return nil, nil, fmt.Errorf("--validation-dir %s holds -o %s", fl.validationDir, fl.output)
	}
	return out, checks, nil
}

func runRender(cmd *cobra.Command, fl renderFlags) error {
	o, write, err := fl.options()
	if err != nil {
		return err
	}
	o.Stdin = cmd.InOrStdin()
	if err := load.Check(o.Inputs); err != nil {
		return err
	}
	out, checks, err := fl.directories()
	if err != nil {
		return err
	}
	r, err := validate.Render(o, fl.target)
	if err != nil {
		return err
	}
	finish := func() error {
		s := report.NewSummary(r.Findings, r.Files, nil)
		s.Rendered = &report.Rendered{Gateway: r.Gateway, Bundle: r.Bundle, Environment: r.Environment, Partial: r.Partial}
		if err := write(cmd.OutOrStdout(), r.Findings, s); err != nil {
			return err
		}
		if fails(finding.Count(r.Findings), false) {
			return errFindings
		}
		return nil
	}
	if r.Slices == nil {
		return finish()
	}
	if err = writeBundle(r, out, checks, finish); err != nil {
		out.Undo()
		if checks != nil {
			checks.Undo()
		}
	}
	return err
}

// writeBundle renders the slices and writes their files, those of the
// bundle after every check, bundle.json as the last of them, and then the
// report.
func writeBundle(r *validate.Rendering, out, checks *outdir.Dir, finish func() error) error {
	var each func(int, *render.State) error
	if checks != nil {
		each = func(slice int, s *render.State) error {
			data, err := s.Bootstrap()
			if err != nil {
				return err
			}
			return checks.Write(fmt.Sprintf("slice-%d.yaml", slice), data)
		}
	}
	release, _ := version.Release()
	b, err := render.Assemble(r.Slices, render.Target{Bundle: r.Bundle, Partial: r.Partial, Version: release}, each)
	if err != nil {
		return err
	}
	size := 0
	for _, data := range b.Files {
		size += len(data)
	}
	r.Findings = finding.Sort(append(r.Findings, r.Limits(validate.Finished{
		Files: len(b.Files), Bytes: size, Watched: b.Watched, Needs: bundle.MinAgent(b.Manifest), Version: release,
	})...))
	if fails(finding.Count(r.Findings), false) {
		return finish()
	}
	for _, path := range slices.Sorted(maps.Keys(b.Files)) {
		if err := out.Write(path, b.Files[path]); err != nil {
			return err
		}
	}
	if err := out.Write(bundle.ManifestFile, b.Manifest.Encode()); err != nil {
		return err
	}
	return finish()
}
