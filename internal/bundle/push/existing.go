package push

import (
	"context"
	"errors"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/ocilayout"
	"github.com/symplegate/symplegate/internal/bundle/pack"
	"github.com/symplegate/symplegate/internal/bundle/sign"
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/registry"
)

var codeInvalid = finding.Define("PUSH_SIGNATURE_INVALID", finding.Error, "The bundle has no valid signature from a signer that its environment lists under `trust.verify.bundle`, or the registry does not give its signatures and the mode is `warn`.",
	finding.Lower{Severity: finding.Warning, When: "if `trust.verify.bundle.mode` is `warn`"})

// Mismatch says why a tag cannot be used, as a reason next to those of
// registry.Repository.
type Mismatch string

func (m Mismatch) Error() string { return string(m) }

// Existing reads the bundle that an immutable tag names. OCI is its manifest as
// an artifact: whoever goes on with it asks for the tag no second time. file is
// what findings call the bundle.
func Existing(ctx context.Context, r *registry.Repository, file, tag string) (m *bundle.Manifest, oci []byte, found []finding.Finding, err error) {
	fail := func(err error) (*bundle.Manifest, []byte, []finding.Finding, error) { return nil, nil, nil, err }
	oci, err = r.Manifest(ctx, tag, maxManifest)
	switch {
	case errors.Is(err, registry.ErrNotFound):
		return fail(Mismatch("there is no tag " + tag))
	case err != nil:
		return fail(err)
	}
	digest, err := ocilayout.ConfigDigest(oci)
	if err != nil {
		return fail(Mismatch("the tag " + tag + " names no bundle"))
	}
	config, err := r.Blob(ctx, digest, bundle.MaxManifest)
	switch {
	case errors.Is(err, registry.ErrNotFound):
		return fail(Mismatch("the registry lacks the manifest of the bundle " + tag))
	case err != nil:
		return fail(err)
	}
	// An older or a newer spg may have written it, so a field that is not known
	// does not matter, and neither do the order of the fields and the spaces.
	m, _, err = bundle.Decode(config)
	if err != nil {
		return nil, nil, []finding.Finding{at(file, pack.CodeFormat, err.Error())}, nil
	}
	if found = formatted(file, bundle.CheckNames(m)); len(found) == 0 {
		found = complete(file, m)
	}
	if len(found) > 0 {
		return nil, nil, found, nil
	}
	if m.ImmutableTag() != tag {
		return fail(Mismatch("the immutable tag of this bundle is " + m.ImmutableTag()))
	}
	return m, oci, nil, nil
}

// Signed looks for the signature that an Environment demands of a bundle. The
// finding is a warning if the tag may move without one.
func Signed(ctx context.Context, r *registry.Repository, env *model.Environment, tag, digest string) ([]finding.Finding, error) {
	c := env.Trust.V.Verify.V["bundle"] // nil also without trust
	if c == nil {
		return nil, nil
	}
	class := sign.Class{Mode: c.Mode.V}
	listed := map[string]bool{}
	for _, name := range c.Signers.V {
		listed[name.V] = true
	}
	for _, s := range env.Trust.V.Signers.V {
		switch name := s.SignerName.V; {
		case !listed[name]:
		case s.PublicKey.Set():
			k, err := sign.NewSigner(name, s.PublicKey.V)
			if err != nil {
				panic(err) // TRUST_SIGNER_INVALID
			}
			class.Signers = append(class.Signers, k)
		default:
			class.Keyless = append(class.Keyless, name)
		}
	}
	p, err := class.Check(ctx, r.Signatures(), tag, digest)
	if err != nil || p == nil {
		return nil, err
	}
	f := finding.Finding{Code: codeInvalid, Severity: codeInvalid.Lowered(), Message: c.Path + ": " + p.Text, Position: finding.Position{File: c.Key.File, Line: c.Key.Line, Column: c.Key.Column}}
	if p.Err != nil {
		f.Message += ": " + r.Reason(p.Err)
	}
	if p.Refused {
		f.Severity = codeInvalid.Severity()
	}
	return []finding.Finding{f}, nil
}
