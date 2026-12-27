package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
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
	wasmDir       string
	// given holds the names of the options on the command line.
	given map[string]bool
}

func newRenderCommand() *cobra.Command {
	var fl renderFlags
	cmd := &cobra.Command{
		Use:   "render --platform <path>... [--source [<group-path>=]<path>]... [--gateway <name>] [--bundle <name>] --env <env> -o <dir> [--now YYYY-MM-DD] [--format text|json|junit] [--validation-dir <dir>] [--wasm-dir <dir>] [--group <path>[,<path>]...]... [--changed-files <file> | --changed-files -] [-f <file> | -f -]... [--context repository|platform]",
		Short: "Render the Envoy configuration of a gateway in an environment",
		Args:  noInputArguments,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.given = map[string]bool{}
			for _, name := range []string{"now", "gateway", "bundle", "output", "validation-dir", "wasm-dir"} {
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
	f.StringVar(&fl.wasmDir, "wasm-dir", "", "an OCI image layout with the Wasm modules of the bundle, which the files of --validation-dir then name")
	f.StringArrayVar(&fl.groups, "group", nil, "render only the APIs of a group and its subgroups; comma-separated, repeatable; the result is a preview")
	f.StringArrayVar(&fl.changed, "changed-files", nil, "a file with the changed paths, one per line, or - for standard input; render only the groups that they affect; the result is a preview")
	f.StringVar(&fl.context, "context", "repository", "repository, or platform if the inputs hold only part of the groups; the result is then a preview")
	f.StringVar(&fl.format, "format", "text", "output format of the findings: text, json or junit")
	f.StringVar(&fl.now, "now", "", "reference date as YYYY-MM-DD (default: today in UTC)")
	once(f, "env", "changed-files")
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
		{"--wasm-dir", "wasm-dir", fl.wasmDir, "a directory"},
	} {
		if fl.given[x.name] && x.value == "" {
			return fail(fmt.Errorf("invalid value \"\" for %s: want %s", x.option, x.want))
		}
		if x.name == "output" && !fl.given[x.name] {
			return fail(errors.New("-o is required: name the directory to write to"))
		}
	}
	if fl.given["wasm-dir"] && !fl.given["validation-dir"] {
		return fail(errors.New("--wasm-dir is given without --validation-dir"))
	}
	return o, write, nil
}

// directories are those that the options name.
type directories struct {
	out *outdir.Dir
	// checks is nil without --validation-dir, and modules without --wasm-dir.
	checks  *outdir.Dir
	modules render.Modules
}

func (fl renderFlags) directories() (d directories, err error) {
	if d.out, err = outdir.Check("-o", fl.output); err != nil || fl.validationDir == "" {
		return d, err
	}
	if d.checks, err = outdir.Check("--validation-dir", fl.validationDir); err != nil {
		return d, err
	}
	switch {
	case outdir.Within(fl.validationDir, fl.output):
		return d, fmt.Errorf("--validation-dir %s lies in -o %s", fl.validationDir, fl.output)
	case outdir.Within(fl.output, fl.validationDir):
		return d, fmt.Errorf("--validation-dir %s holds -o %s", fl.validationDir, fl.output)
	case fl.wasmDir == "":
		return d, nil
	}
	layout, err := ocilayout.Open(fl.wasmDir)
	if err != nil {
		return d, fmt.Errorf("cannot read --wasm-dir %s: %w", fl.wasmDir, err)
	}
	d.modules = modulesOf(layout, fl.wasmDir)
	return d, nil
}

// modulesOf finds the modules in a layout, each of them once. An error names
// the place of the digest, because it must not hold a value of a resource.
func modulesOf(layout *ocilayout.Layout, dir string) render.Modules {
	paths := map[string]string{}
	return func(d *model.PolicyDefinition) (string, error) {
		digest := d.Implementation.V.Digest
		if path, ok := paths[digest.V]; ok {
			return path, nil
		}
		path, err := layout.Module(digest.V)
		at := fmt.Sprintf("named at %s:%d:%d", digest.Node.File, digest.Node.Line, digest.Node.Column)
		switch err {
		case nil:
			paths[digest.V] = path
			return path, nil
		case ocilayout.ErrMissing:
			return "", fmt.Errorf("the module %s is not in --wasm-dir %s", at, dir)
		case ocilayout.ErrDigest:
			return "", fmt.Errorf("the module %s has another digest in --wasm-dir %s", at, dir)
		case ocilayout.ErrNoModule:
			return "", fmt.Errorf("the artifact %s is no Wasm module in --wasm-dir %s", at, dir)
		}
		return "", fmt.Errorf("cannot read the module %s in --wasm-dir %s: %w", at, dir, err)
	}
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
	dirs, err := fl.directories()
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
	// If nobody reads the report any more, writing it fails and the files are
	// removed; without this line the signal would end the run before.
	signal.Ignore(syscall.SIGPIPE)
	if err = writeBundle(r, dirs, finish); err != nil {
		dirs.out.Undo()
		if dirs.checks != nil {
			dirs.checks.Undo()
		}
	}
	return err
}

// writeBundle renders the slices and writes their files, those of the
// bundle after every check, bundle.json as the last of them, and then the
// report.
func writeBundle(r *validate.Rendering, dirs directories, finish func() error) error {
	var each func(int, *render.State) error
	// The first module that is missing and the first check file that cannot
	// be written count only if no finding is an error.
	var missing, unwritten error
	if dirs.checks != nil {
		modules := dirs.modules
		if modules != nil {
			modules = func(d *model.PolicyDefinition) (path string, err error) {
				path, err = dirs.modules(d)
				missing = cmp.Or(missing, err)
				return path, err
			}
		}
		each = func(slice int, s *render.State) error {
			data, err := s.Bootstrap(modules)
			if missing != nil {
				return nil
			}
			if err == nil && unwritten == nil {
				unwritten = dirs.checks.Write(fmt.Sprintf("slice-%d.yaml", slice), data)
			}
			return err
		}
	}
	release, _ := version.Release()
	b, err := render.Assemble(r.Slices, render.Target{Bundle: r.Bundle, Partial: r.Partial, Version: release}, each)
	if err != nil {
		return err
	}
	r.Findings = finding.Sort(append(r.Findings, r.Limits(finished(b, release))...))
	if fails(finding.Count(r.Findings), false) {
		return finish()
	}
	if err := cmp.Or(missing, unwritten); err != nil {
		return err
	}
	for _, path := range slices.Sorted(maps.Keys(b.Files)) {
		if err := dirs.out.Write(path, b.Files[path]); err != nil {
			return err
		}
	}
	if err := dirs.out.Write(bundle.ManifestFile, b.Manifest.Encode()); err != nil {
		return err
	}
	return finish()
}

// finished returns what the limits need to know of a bundle.
func finished(b *render.Bundle, release string) validate.Finished {
	size := 0
	for _, data := range b.Files {
		size += len(data)
	}
	return validate.Finished{Files: len(b.Files), Bytes: size, Watched: b.Watched, Needs: bundle.MinAgent(b.Manifest), Version: release}
}
