package sign

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
)

// Referrer is an entry in the list of manifests that name an artifact as
// their subject.
type Referrer struct {
	Digest string
	// Created is the annotation org.opencontainers.image.created, and Predicate
	// dev.sigstore.bundle.predicateType, "" if there is none.
	Created, Predicate string
}

// Source is where an artifact and its signatures lie: a repository of a
// registry, or an OCI image layout.
type Source interface {
	// Referrers returns the entries with an artifact type. More than limit are
	// an error, because their order says nothing.
	Referrers(ctx context.Context, digest, artifactType string, limit int) ([]Referrer, error)
	// Manifest and Blob return a content that has the digest and at most
	// limit bytes. One that is missing, has another digest or is longer gives
	// ErrContent.
	Manifest(ctx context.Context, digest string, limit int64) ([]byte, error)
	Blob(ctx context.Context, digest string, limit int64) ([]byte, error)
}

// ErrContent is a content that cannot be used. Any other error of a Source
// means that it does not answer.
var ErrContent = errors.New("it is missing, too long or has another digest")

const (
	maxReferrers = 1000
	maxChecked   = 16
	maxBytes     = 64 << 10
)

// Result is what Find found.
type Result struct {
	// Signer made the first valid signature, "" if there is none.
	Signer string
	// Checked says how many signatures were checked, 0 if there is none.
	Checked int
	// Err says why the newest one is not valid, if none is.
	Err error
}

// Find looks for a valid signature of an artifact, the newest first. An error
// means that the source did not answer.
func Find(ctx context.Context, src Source, digest string, signers []Signer) (Result, error) {
	list, err := src.Referrers(ctx, digest, BundleType, maxReferrers)
	if err != nil {
		return Result{}, err
	}
	// An attestation has the same artifact type. It does not count towards
	// the limit.
	list = slices.DeleteFunc(list, func(x Referrer) bool {
		return x.Predicate != "" && x.Predicate != predicateType
	})
	slices.SortStableFunc(list, func(a, b Referrer) int {
		return strings.Compare(b.Created, a.Created)
	})
	var r Result
	for _, x := range list[:min(len(list), maxChecked)] {
		r.Checked++
		data, err := attached(ctx, src, x.Digest)
		if err == nil {
			r.Signer, err = Verify(data, digest, signers)
		}
		switch err {
		case nil:
			r.Err = nil
			return r, nil
		case ErrContent, ErrFormat, ErrKey, ErrStatement, ErrDigest:
			r.Err = cmp.Or(r.Err, err)
		default:
			return Result{}, err
		}
	}
	return r, nil
}

// attached returns the Sigstore bundle that a manifest attaches to its
// subject. The subject is not signed, so it is not looked at.
func attached(ctx context.Context, src Source, manifest string) ([]byte, error) {
	data, err := src.Manifest(ctx, manifest, maxBytes)
	if err != nil {
		return nil, err
	}
	var m struct {
		Layers []struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"layers"`
	}
	if json.Unmarshal(data, &m) != nil || len(m.Layers) != 1 || m.Layers[0].MediaType != BundleType {
		return nil, ErrFormat
	}
	return src.Blob(ctx, m.Layers[0].Digest, maxBytes)
}
