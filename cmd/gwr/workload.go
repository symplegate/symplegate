package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
	"github.com/andreaseri/gatewright/internal/workload"
)

type workloadFlags struct {
	platforms, sources []string
	target             validate.Target
	envs               []string
	format, findings   string
	output             string
	// given holds the names of the options on the command line.
	given map[string]bool
}

func newWorkloadCommand() *cobra.Command {
	cmd := newParentCommand("workload", "Build what a cluster or Docker Compose needs to run a gateway")
	cmd.AddCommand(newWorkloadRenderCommand())
	return cmd
}

func newWorkloadRenderCommand() *cobra.Command {
	var fl workloadFlags
	cmd := &cobra.Command{
		Use:   "render --platform <path>... [--source [<group-path>=]<path>]... [--gateway <name>] --env <env> [--bundle <name>] --format " + strings.Join(workload.Formats, "|") + " [-o <file>] [--findings text|json|junit]",
		Short: "Render the pods of a gateway in an environment, or its containers for Docker Compose, with volumes, probes and the Envoy bootstrap",
		Args:  noInputArguments,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl.given = map[string]bool{}
			for _, name := range []string{"gateway", "bundle", "output", "format"} {
				fl.given[name] = cmd.Flags().Changed(name)
			}
			return runWorkloadRender(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&fl.platforms, "platform", nil, "a file or directory with platform resources; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "accepted as by the other commands, so that a pipeline can pass the same inputs, but not read")
	f.StringVar(&fl.target.Gateway, "gateway", "", "the Gateway to render (default: the only one)")
	f.StringVar(&fl.target.Bundle, "bundle", "", "the bundle of the gateway whose pods to render (default: the only one)")
	f.StringArrayVar(&fl.envs, "env", nil, "the environment to render")
	f.StringVar(&fl.format, "format", "", "the output format: "+strings.Join(workload.Formats, ", "))
	f.StringVarP(&fl.output, "output", "o", "", "the file to write to (default: standard output)")
	f.StringVar(&fl.findings, "findings", "text", "output format of the findings on standard error: text, json or junit")
	once(f, "env")
	return cmd
}

// options checks the command line in the order of spec 011, Command line:
// --findings and then --format take the place of --format in spec 001. Only
// the --platform inputs are kept; --source is checked for its form only.
func (fl workloadFlags) options() (validate.Options, reportWriter, error) {
	var o validate.Options
	fail := func(err error) (validate.Options, reportWriter, error) { return o, nil, err }
	write, err := reportFormat(fl.findings, "gwr workload render")
	if err != nil {
		return fail(fmt.Errorf("invalid value %q for --findings: want text, json or junit", fl.findings))
	}
	switch {
	case !fl.given["format"]:
		return fail(errors.New("--format is required: name the output format, " + strings.Join(workload.Formats, ", ")))
	case !slices.Contains(workload.Formats, fl.format):
		return fail(fmt.Errorf("invalid value %q for --format: want %s", fl.format, strings.Join(workload.Formats, ", ")))
	}
	inputs, err := parseInputs(fl.platforms, fl.sources)
	if err != nil {
		return fail(err)
	}
	o.Inputs = slices.DeleteFunc(inputs, func(in load.Input) bool { return !in.Platform })
	if o.Envs, err = splitList("--env", fl.envs, false); err != nil {
		return fail(err)
	}
	switch len(o.Envs) {
	case 0:
		return fail(errors.New("--env is required: name the environment to render"))
	case 1:
	default:
		return fail(errors.New("--env names several environments: workload render works on exactly one"))
	}
	for _, x := range []struct{ option, name, value, want string }{
		{"--gateway", "gateway", fl.target.Gateway, "the name of a Gateway"},
		{"--bundle", "bundle", fl.target.Bundle, "the name of a bundle"},
		{"-o", "output", fl.output, "a file"},
	} {
		if fl.given[x.name] && x.value == "" {
			return fail(fmt.Errorf("invalid value \"\" for %s: want %s", x.option, x.want))
		}
	}
	// No rule that the command runs depends on the date, so the day of the
	// run serves.
	o.Now = time.Now().UTC().Truncate(24 * time.Hour)
	return o, write, nil
}

func runWorkloadRender(cmd *cobra.Command, fl workloadFlags) error {
	o, write, err := fl.options()
	if err != nil {
		return err
	}
	if err := load.Check(o.Inputs); err != nil {
		return err
	}
	if err := checkOutputFile(fl.output); err != nil {
		return err
	}
	r, err := validate.Workload(o, fl.target, fl.format)
	if err != nil {
		return err
	}
	s := report.NewSummary(r.Findings, r.Files, nil)
	s.Rendered = &report.Rendered{Gateway: r.Gateway, Bundle: r.Bundle, Environment: r.Environment, Overrides: r.Overrides}
	var out *pendingFile
	if r.Workload != nil {
		data, err := r.Workload.Write(fl.format)
		if err != nil {
			return fmt.Errorf("internal error: the output cannot be written: %w", err)
		}
		// If nobody reads the report any more, writing it fails and -o stays
		// as it was; without this line the signal would end the run before.
		signal.Ignore(syscall.SIGPIPE)
		if fl.output == "" {
			if _, err := cmd.OutOrStdout().Write(data); err != nil {
				return err
			}
		} else if out, err = prepareFile(fl.output, data); err != nil {
			return err
		}
	}
	if err := write(cmd.ErrOrStderr(), r.Findings, s); err != nil {
		out.undo()
		return err
	}
	if err := out.commit(); err != nil {
		return err
	}
	if fails(finding.Count(r.Findings), false) {
		return errFindings
	}
	return nil
}

// checkOutputFile refuses an -o that is a directory, before a file below an
// input is read. Its directory need not exist.
func checkOutputFile(path string) error {
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("cannot write -o %s: it is a directory", path)
	}
	return nil
}

// pendingFile is the new content of -o, written next to it, and the
// directories created for it. nil stands for no file.
type pendingFile struct {
	path, tmp, target string
	created           []string // the outermost last
}

// prepareFile writes the content of -o into a new file next to its target:
// the file itself, or the one a link at it names. It creates the missing
// directories above it.
func prepareFile(path string, data []byte) (*pendingFile, error) {
	p := &pendingFile{path: path, target: path}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		p.target = resolved
	}
	for dir := filepath.Dir(p.target); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err == nil || dir == filepath.Dir(dir) {
			break
		}
		p.created = append(p.created, dir)
	}
	if err := os.MkdirAll(filepath.Dir(p.target), 0o755); err != nil {
		p.undo()
		return nil, p.fail(err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.target), "."+filepath.Base(p.target)+".*")
	if err != nil {
		p.undo()
		return nil, p.fail(err)
	}
	p.tmp = tmp.Name()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(p.tmp, 0o644)
	}
	if err != nil {
		p.undo()
		return nil, p.fail(err)
	}
	return p, nil
}

// commit replaces the target with the new file.
func (p *pendingFile) commit() error {
	if p == nil {
		return nil
	}
	if err := os.Rename(p.tmp, p.target); err != nil {
		p.undo()
		return p.fail(err)
	}
	return nil
}

// undo removes the new file and the directories created for it, so that
// -o is as it was.
func (p *pendingFile) undo() {
	if p == nil {
		return
	}
	if p.tmp != "" {
		_ = os.Remove(p.tmp)
	}
	for _, dir := range p.created {
		_ = os.Remove(dir)
	}
}

func (p *pendingFile) fail(err error) error {
	return fmt.Errorf("cannot write -o %s: %w", p.path, unwrapPath(err))
}

// unwrapPath returns the reason of an error about a path, without the path.
func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}
