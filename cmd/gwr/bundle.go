package main

import (
	"errors"
	"fmt"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/pack"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/outdir"
	"github.com/andreaseri/gatewright/internal/report"
)

type bundleFlags struct {
	revision, output, format   string
	revisionGiven, outputGiven bool
}

func newBundleCommand() *cobra.Command {
	var fl bundleFlags
	cmd := &cobra.Command{
		Use:   "bundle <dir> --revision <rev> -o <dir> [--format text|json|junit]",
		Short: "Pack a rendered directory as an OCI image layout",
		Args: func(_ *cobra.Command, args []string) error {
			switch {
			case len(args) == 0 || args[0] == "":
				return errors.New("bundle needs the directory that gwr render wrote")
			case len(args) > 1:
				return fmt.Errorf("unexpected argument %q", args[1])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fl.revisionGiven, fl.outputGiven = cmd.Flags().Changed("revision"), cmd.Flags().Changed("output")
			return runBundle(cmd, args[0], fl)
		},
	}
	f := cmd.Flags()
	f.StringVar(&fl.revision, "revision", "", "the hash of the commit that was rendered, at least its first 12 characters")
	f.StringVarP(&fl.output, "output", "o", "", "the directory to write the OCI image layout to; it must be empty or not exist")
	f.StringVar(&fl.format, "format", "text", "output format of the findings: text, json or junit")
	return cmd
}

// options checks the command line in the order of spec 005, Command.
func (fl bundleFlags) options() (reportWriter, error) {
	write, err := reportFormat(fl.format, "gwr bundle")
	switch {
	case err != nil:
		return nil, err
	case !fl.revisionGiven:
		return nil, errors.New("--revision is required: name the commit that was rendered")
	case !bundle.ValidRevision(fl.revision):
		return nil, fmt.Errorf("invalid value %q for --revision: want the hash of a commit, 12 to 64 of the characters 0-9 and a-f", fl.revision)
	case !fl.outputGiven:
		return nil, errors.New("-o is required: name the directory to write to")
	case fl.output == "":
		return nil, errors.New(`invalid value "" for -o: want a directory`)
	}
	return write, nil
}

func runBundle(cmd *cobra.Command, from string, fl bundleFlags) error {
	write, err := fl.options()
	if err != nil {
		return err
	}
	dir, err := pack.Open(from)
	if err != nil {
		return err
	}
	out, err := outdir.Check("-o", fl.output)
	if err != nil {
		return err
	}
	if outdir.Within(fl.output, from) {
		return fmt.Errorf("-o %s lies in %s", fl.output, from)
	}
	b, err := dir.Read(fl.revision)
	if err != nil {
		return err
	}
	found := finding.Sort(b.Findings)
	s := report.NewSummary(found, b.Paths, nil)
	if len(found) > 0 { // each is an error
		if err := write(cmd.OutOrStdout(), found, s); err != nil {
			return err
		}
		return errFindings
	}
	m := b.Manifest
	p, err := ocilayout.Pack(m, b.Files)
	if err != nil {
		return err
	}
	s.Rendered = &report.Rendered{
		Gateway: m.Gateway, Bundle: m.Bundle, Environment: m.Environment, Partial: m.Partial,
		Revision: m.Revision, Digest: p.Digest(),
	}
	signal.Ignore(syscall.SIGPIPE) // see runRender
	// The name stands for the tag that an agent follows by default.
	if err = p.Write(m.Environment, out.Write); err == nil {
		err = write(cmd.OutOrStdout(), nil, s)
	}
	if err != nil {
		out.Undo()
	}
	return err
}
