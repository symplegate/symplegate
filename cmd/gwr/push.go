package main

// Everything that needs the network is reached only from this file: make
// guard-imports builds gwr without it (spec 005, plan, Network).

import (
	"context"
	"errors"
	"fmt"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/push"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/report"
)

// pushLimit is the time that a run may take (spec 005, Registry access).
const pushLimit = 10 * time.Minute

type pushFlags struct {
	to, format string
	toGiven    bool
	hold       bool
}

func newPushCommand() *cobra.Command {
	var fl pushFlags
	cmd := &cobra.Command{
		Use:   "push <layout> --to <repository> [--hold] [--format text|json|junit]",
		Short: "Upload a bundle to a registry and move the tag of its environment",
		Args: func(_ *cobra.Command, args []string) error {
			switch {
			case len(args) == 0 || args[0] == "":
				return errors.New("push needs the directory that gwr bundle wrote")
			case len(args) > 1:
				return errors.New("unexpected second argument: name the repository with --to")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fl.toGiven = cmd.Flags().Changed("to")
			return runPush(cmd, args[0], fl)
		},
	}
	f := cmd.Flags()
	f.StringVar(&fl.to, "to", "", "the repository, <host>[:<port>]/<path>")
	f.BoolVar(&fl.hold, "hold", false, "set only the immutable tag, so that the bundle can be signed")
	f.StringVar(&fl.format, "format", "text", "output format of the findings: text, json or junit")
	return cmd
}

// options checks the command line in the order of spec 005, Command: gwr push.
func (fl pushFlags) options() (reportWriter, error) {
	write, err := reportFormat(fl.format, "gwr push")
	switch {
	case err != nil:
		return nil, err
	case !fl.toGiven:
		return nil, errors.New("--to is required: name the repository")
	case !registry.Valid(fl.to):
		return nil, errors.New("invalid value for --to: want <host>[:<port>]/<path> without a tag or a login")
	}
	return write, nil
}

func runPush(cmd *cobra.Command, name string, fl pushFlags) error {
	write, err := fl.options()
	if err != nil {
		return err
	}
	l, err := ocilayout.Open(name)
	var b *ocilayout.Packed
	if err == nil {
		b, err = l.Bundle("", bundle.MaxBytes, bundle.MaxFiles)
	}
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", name, err)
	}
	// If nobody reads the report, writing it fails; without this line the signal
	// would end the run without a word.
	signal.Ignore(syscall.SIGPIPE)
	file := finding.Path(name, "")
	finish := func(found []finding.Finding, done *report.Pushed) error {
		found = finding.Sort(found)
		s := report.NewSummary(found, []string{file}, nil)
		s.Pushed = done
		if err := write(cmd.OutOrStdout(), found, s); err != nil {
			return err
		}
		if len(found) > 0 { // each is an error
			return errFindings
		}
		return nil
	}
	m, found := push.Check(file, b.Config, fl.hold)
	if len(found) > 0 {
		return finish(found, nil)
	}
	if m.Bundle != "" && path.Base(fl.to) != m.Bundle {
		return fmt.Errorf("--to %s must end with /%s, the name of the bundle", fl.to, m.Bundle)
	}
	var receipt *push.ReceiptFile
	if !fl.hold {
		if receipt, err = push.NewReceiptFile(filepath.Join(filepath.Clean(name), "..")); err != nil {
			return err
		}
	}
	host, _, _ := strings.Cut(fl.to, "/")
	auth := registry.DefaultFile()
	cred, err := registry.ReadCredentials(auth, host)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", auth, err)
	}
	r, err := registry.Open(fl.to, cred)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), pushLimit)
	defer cancel()
	failed := func(tag string, err error) error {
		if errors.As(err, new(*registry.UnsureError)) {
			return fmt.Errorf("cannot push to %s: %s may point to the bundle already: %s", fl.to, tag, r.Reason(err))
		}
		return fmt.Errorf("cannot push to %s: %s", fl.to, r.Reason(err))
	}
	switch found, err = push.Upload(ctx, r, file, m, b); {
	case err != nil:
		return failed(m.ImmutableTag(), err)
	case len(found) > 0:
		return finish(found, nil)
	case fl.hold:
		return finish(nil, &report.Pushed{Digest: b.Digest(), Tags: []string{m.ImmutableTag()}})
	}
	if err := r.Tag(ctx, m.Environment, ocilayout.ManifestType, b.Manifest, false); err != nil {
		return failed(m.Environment, err)
	}
	tags := []string{m.ImmutableTag(), m.Environment}
	err = receipt.Write(&push.Receipt{
		Repository: fl.to, Digest: b.Digest(), Tags: tags, Gateway: m.Gateway, Bundle: m.Bundle,
		Environment: m.Environment, Revision: m.Revision, PushedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("%s points to the bundle now, but %s cannot be written: %w", m.Environment, receipt, err)
	}
	return finish(nil, &report.Pushed{Digest: b.Digest(), Tags: tags})
}
