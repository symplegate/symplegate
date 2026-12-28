// Package push checks a bundle, uploads it to a registry and moves its tags
// (spec 005, Tags and Command: gwr push).
package push

import (
	"context"
	"errors"
	"fmt"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/pack"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/registry"
)

var (
	codePartial   = finding.Define("BUNDLE_PARTIAL", finding.Error, "The bundle is a preview, such as one rendered with `--group`, and cannot be pushed.")
	codeRevision  = finding.Define("BUNDLE_REVISION_MISSING", finding.Error, "The bundle names no revision, the commit it was rendered from.")
	codeConflict  = finding.Define("PUSH_TAG_CONFLICT", finding.Error, "The registry already holds another bundle under the tag of this revision.")
	codeSignature = finding.Define("PUSH_SIGNATURE_REQUIRED", finding.Error, "The environment requires a signed bundle, but gwr push runs without `--hold`.")
)

// at returns a finding about a bundle as a whole. file is what the command line
// names it.
func at(file string, code finding.Code, text string) finding.Finding {
	return finding.Finding{Code: code, Severity: code.Severity(), Message: text, Position: finding.Position{File: file, Line: 1, Column: 1}}
}

// Check reads the manifest of a bundle and returns why it cannot be pushed.
// hold says that only the immutable tag is set, so that the bundle can be
// signed. Without a finding the manifest has a valid revision.
func Check(file string, config []byte, hold bool) (*bundle.Manifest, []finding.Finding) {
	m, problems := bundle.Read(config)
	if len(problems) == 0 {
		problems = bundle.CheckFields(m)
	}
	found := formatted(file, problems)
	if len(found) > 0 {
		return nil, found
	}
	found = complete(file, m)
	if m.Signature.Required && !hold {
		found = append(found, at(file, codeSignature, fmt.Sprintf("the environment %s requires a signature: push with --hold, sign the digest and move the tag with --existing", m.Environment)))
	}
	return m, found
}

func formatted(file string, problems []bundle.Problem) (found []finding.Finding) {
	for _, p := range problems {
		found = append(found, at(file, pack.CodeFormat, p.Text))
	}
	return found
}

// complete returns what keeps a bundle out of every environment.
func complete(file string, m *bundle.Manifest) (found []finding.Finding) {
	if m.Partial {
		found = append(found, at(file, codePartial, "a preview cannot be pushed"))
	}
	if m.Revision == "" {
		found = append(found, at(file, codeRevision, "the manifest has no revision"))
	}
	return found
}

// maxManifest is the longest manifest of an artifact that is read, as in a
// layout.
const maxManifest = 4 << 20

// Upload puts a bundle under its immutable tag, unless it is there. A finding
// says that the tag has another bundle.
func Upload(ctx context.Context, r *registry.Repository, file string, m *bundle.Manifest, p *ocilayout.Packed) ([]finding.Finding, error) {
	err := upload(ctx, r, m.ImmutableTag(), p)
	if taken := (*registry.TakenError)(nil); errors.As(err, &taken) {
		return []finding.Finding{at(file, codeConflict, fmt.Sprintf("the tag %s has the digest %s, this bundle has %s: check --to, or commit again if the revision was pushed before with another content", m.ImmutableTag(), taken.Digest, p.Digest()))}, nil
	}
	return nil, err
}

func upload(ctx context.Context, r *registry.Repository, tag string, p *ocilayout.Packed) error {
	// Look first: a run that is repeated has nothing to upload, and a conflict
	// is found before a blob is sent.
	switch old, err := r.Manifest(ctx, tag, maxManifest); {
	case err == nil && registry.Digest(old) == p.Digest():
		return nil
	case err == nil:
		return &registry.TakenError{Digest: registry.Digest(old)}
	case !errors.Is(err, registry.ErrNotFound):
		return err
	}
	if err := r.PushBlob(ctx, ocilayout.ConfigType, p.Config); err != nil {
		return err
	}
	if err := r.PushBlob(ctx, ocilayout.LayerType, p.Layer); err != nil {
		return err
	}
	return r.Tag(ctx, tag, ocilayout.ManifestType, p.Manifest, true)
}
