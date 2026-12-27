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
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/push"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/registry"
	"github.com/andreaseri/gatewright/internal/report"
	"github.com/andreaseri/gatewright/internal/validate"
)

// pushLimit is the time that a run may take (spec 005, Registry access).
const pushLimit = 10 * time.Minute

type pushFlags struct {
	layout, existing, to, format string
	platforms, sources           []string
	hold                         bool
	given                        func(option string) bool
}

func newPushCommand() *cobra.Command {
	var fl pushFlags
	cmd := &cobra.Command{
		Use: "push <layout> --to <repository> [--hold] [--format text|json|junit]\n" +
			"  gwr push --existing <tag> --to <repository> --platform <path>... [--format text|json|junit]",
		Short: "Upload a bundle to a registry and move the tag of its environment",
		Args: func(cmd *cobra.Command, args []string) error {
			switch existing := cmd.Flags().Changed("existing"); {
			case existing && len(args) > 0:
				return errors.New("unexpected argument: --existing takes the bundle from the registry that --to names")
			case !existing && (len(args) == 0 || args[0] == ""):
				return errors.New("push needs the directory that gwr bundle wrote, or --existing with a tag")
			case len(args) > 1:
				return errors.New("unexpected second argument: name the repository with --to")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fl.given = cmd.Flags().Changed
			if len(args) > 0 {
				fl.layout = args[0]
			}
			return runPush(cmd, fl)
		},
	}
	f := cmd.Flags()
	f.StringVar(&fl.to, "to", "", "the repository, <host>[:<port>]/<path>")
	f.StringVar(&fl.existing, "existing", "", "move the tag of the environment to the bundle with this immutable tag, after a check of its signature")
	f.StringArrayVar(&fl.platforms, "platform", nil, "with --existing: a file or directory with platform resources, for the signers of the environment; repeatable, at least one")
	f.StringArrayVar(&fl.sources, "source", nil, "with --existing: accepted, but not read")
	f.BoolVar(&fl.hold, "hold", false, "set only the immutable tag, so that the bundle can be signed")
	f.StringVar(&fl.format, "format", "text", "output format of the findings: text, json or junit")
	return cmd
}

// validTag is the form of a tag in a registry.
var validTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// options checks the command line in the order of spec 005, Command: gwr push.
func (fl pushFlags) options() (write reportWriter, inputs []load.Input, err error) {
	if write, err = reportFormat(fl.format, "gwr push"); err != nil {
		return nil, nil, err
	}
	switch {
	case !fl.given("to"):
		return nil, nil, errors.New("--to is required: name the repository")
	case !registry.Valid(fl.to):
		return nil, nil, errors.New("invalid value for --to: want <host>[:<port>]/<path> without a tag or a login")
	}
	if inputs, err = parseInputs(fl.platforms, fl.sources); err != nil {
		return nil, nil, err
	}
	switch existing := fl.given("existing"); {
	case !existing && fl.given("platform"):
		return nil, nil, errors.New("--platform is given without --existing")
	case !existing && fl.given("source"):
		return nil, nil, errors.New("--source is given without --existing")
	case existing && !validTag.MatchString(fl.existing):
		return nil, nil, errors.New("invalid value for --existing: want a tag")
	case existing && fl.given("hold"):
		return nil, nil, errors.New("--hold is given with --existing")
	}
	return write, inputs[:len(fl.platforms)], nil
}

// pushing is a run of gwr push.
type pushing struct {
	pushFlags
	// file is what findings call the bundle.
	file    string
	report  func(found []finding.Finding, done *report.Pushed) error
	receipt *push.ReceiptFile // nil with --hold
	*registry.Repository
}

func runPush(cmd *cobra.Command, fl pushFlags) error {
	write, inputs, err := fl.options()
	if err != nil {
		return err
	}
	// If nobody reads the report, writing it fails; without this line the signal
	// would end the run without a word.
	signal.Ignore(syscall.SIGPIPE)
	p := &pushing{pushFlags: fl}
	p.report = func(found []finding.Finding, done *report.Pushed) error {
		found = finding.Sort(found)
		s := report.NewSummary(found, []string{p.file}, nil)
		s.Pushed = done
		if err := write(cmd.OutOrStdout(), found, s); err != nil {
			return err
		}
		if finding.Count(found).Errors > 0 {
			return errFindings
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), pushLimit)
	defer cancel()
	if fl.given("existing") {
		return p.runExisting(ctx, inputs)
	}
	return p.runLayout(ctx)
}

func (p *pushing) runLayout(ctx context.Context) error {
	l, err := ocilayout.Open(p.layout)
	var b *ocilayout.Packed
	if err == nil {
		b, err = l.Bundle("", bundle.MaxBytes, bundle.MaxFiles)
	}
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", p.layout, err)
	}
	p.file = finding.Path(p.layout, "")
	m, found := push.Check(p.file, b.Config, p.hold)
	if len(found) > 0 {
		return p.report(found, nil)
	}
	if err := p.fits(m); err != nil {
		return err
	}
	if err := p.open(filepath.Join(filepath.Clean(p.layout), "..")); err != nil {
		return err
	}
	switch found, err = push.Upload(ctx, p.Repository, p.file, m, b); {
	case err != nil:
		return p.failed(m.ImmutableTag(), err)
	case len(found) > 0:
		return p.report(found, nil)
	case p.hold:
		return p.report(nil, &report.Pushed{Digest: b.Digest(), Tags: []string{m.ImmutableTag()}})
	}
	return p.move(ctx, m, b.Manifest, nil)
}

func (p *pushing) runExisting(ctx context.Context, inputs []load.Input) error {
	envs, err := validate.LoadEnvironments(inputs)
	if err != nil {
		return err
	}
	if err := p.open("."); err != nil {
		return err
	}
	tag := p.existing
	p.file = p.to + ":" + tag
	m, oci, found, err := push.Existing(ctx, p.Repository, p.file, tag)
	switch {
	case err != nil:
		return p.failed("", err)
	case len(found) > 0:
		return p.report(found, nil)
	}
	if err := p.fits(m); err != nil {
		return err
	}
	env, found, err := envs.Get(m.Environment)
	switch {
	case err != nil:
		return fmt.Errorf("cannot move %s to %s: %w", m.Environment, tag, err)
	case env == nil:
		return p.report(found, nil)
	}
	unsigned, err := push.Signed(ctx, p.Repository, env, tag, registry.Digest(oci))
	if err != nil {
		return fmt.Errorf("cannot push to %s: the signatures of %s cannot be read: %s", p.to, tag, p.Reason(err))
	}
	found = append(found, unsigned...)
	if finding.Count(found).Errors > 0 {
		return p.report(found, nil)
	}
	return p.move(ctx, m, oci, found)
}

// fits checks the repository. The manifest holds no more of it than the name of
// the bundle.
func (p *pushing) fits(m *bundle.Manifest) error {
	if m.Bundle != "" && path.Base(p.to) != m.Bundle {
		return fmt.Errorf("--to %s must end with /%s, the name of the bundle", p.to, m.Bundle)
	}
	return nil
}

// open checks everything that a request needs. The receipt will lie in dir.
func (p *pushing) open(dir string) (err error) {
	if !p.hold {
		if p.receipt, err = push.NewReceiptFile(dir); err != nil {
			return err
		}
	}
	host, _, _ := strings.Cut(p.to, "/")
	auth := registry.DefaultFile()
	cred, err := registry.ReadCredentials(auth, host)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", auth, err)
	}
	p.Repository, err = registry.Open(p.to, cred)
	return err
}

// failed returns the line for a run that ended early. tag is the one that the
// last request was about to move.
func (p *pushing) failed(tag string, err error) error {
	if m := push.Mismatch(""); errors.As(err, &m) {
		return fmt.Errorf("cannot push to %s: %w", p.to, m)
	}
	if errors.As(err, new(*registry.UnsureError)) {
		return fmt.Errorf("cannot push to %s: %s may point to the bundle already: %s", p.to, tag, p.Reason(err))
	}
	return fmt.Errorf("cannot push to %s: %s", p.to, p.Reason(err))
}

// move moves the tag of the environment to a bundle, whose manifest as an
// artifact is oci, and writes the receipt.
func (p *pushing) move(ctx context.Context, m *bundle.Manifest, oci []byte, warnings []finding.Finding) error {
	if err := p.Tag(ctx, m.Environment, ocilayout.ManifestType, oci, false); err != nil {
		return p.failed(m.Environment, err)
	}
	done := &report.Pushed{Digest: registry.Digest(oci), Tags: []string{m.ImmutableTag(), m.Environment}}
	err := p.receipt.Write(&push.Receipt{
		Repository: p.to, Digest: done.Digest, Tags: done.Tags, Gateway: m.Gateway, Bundle: m.Bundle,
		Environment: m.Environment, Revision: m.Revision, PushedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("%s points to the bundle now, but %s cannot be written: %w", m.Environment, p.receipt, err)
	}
	return p.report(warnings, done)
}
