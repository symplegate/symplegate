// Package source gets bundles for the agent, from a registry or from an OCI
// image layout, and checks them before anything of them is used (spec 005,
// Applying a bundle, steps 1 to 5; spec 004, Checks before writing).
package source

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle/ocilayout"
	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/registry"
)

// source is where artifacts lie. Its errors are those below or an answer.
type source interface {
	// Manifest returns the manifest of an artifact.
	Manifest(ctx context.Context, digest string, limit int64) ([]byte, error)
	// Download writes a blob to w. An error of w comes back as it is.
	Download(ctx context.Context, digest string, limit int64, w io.Writer) error
	Signatures() sign.Source
	// reason puts another error than those below into words.
	reason(err error) string
}

var (
	errMissing = errors.New("it is missing")
	errDigest  = errors.New("what arrived has another digest")
	errLong    = errors.New("it is too long")
)

// layout is an OCI image layout.
type layout struct{ *ocilayout.Layout }

func (l layout) Manifest(ctx context.Context, digest string, limit int64) ([]byte, error) {
	data, err := l.Layout.Manifest(ctx, digest, limit)
	return data, l.known(err)
}

func (l layout) Download(ctx context.Context, digest string, limit int64, w io.Writer) error {
	return l.known(l.Layout.Download(ctx, digest, limit, w))
}

func (layout) known(err error) error {
	switch err {
	case ocilayout.ErrMissing:
		return errMissing
	case ocilayout.ErrDigest:
		return errDigest
	case ocilayout.ErrLong:
		return errLong
	}
	return err
}

func (layout) reason(err error) string { return err.Error() }

// remote is a repository of a registry.
type remote struct {
	r     *registry.Repository
	hosts *hosts
	host  string
}

func (r remote) Resolve(ctx context.Context, tag string) (digest string, err error) {
	err = r.ask(func() (err error) {
		digest, err = r.r.Resolve(ctx, tag)
		return err
	})
	return digest, err
}

func (r remote) Manifest(ctx context.Context, digest string, limit int64) (data []byte, err error) {
	err = r.ask(func() (err error) {
		data, err = r.r.Manifest(ctx, digest, limit)
		return err
	})
	return data, err
}

func (r remote) Download(ctx context.Context, digest string, limit int64, w io.Writer) error {
	return r.ask(func() error { return r.r.Download(ctx, digest, limit, w) })
}

func (r remote) Signatures() sign.Source { return remoteSignatures{r, r.r.Signatures()} }

func (r remote) reason(err error) string {
	if w := (waiting{}); errors.As(err, &w) && w.answer == nil {
		return "the registry has asked to wait"
	}
	return r.r.Reason(err)
}

// ask sends a request, unless the host has asked to wait.
func (r remote) ask(request func() error) error {
	if err := r.hosts.waits(r.host); err != nil {
		return err
	}
	err := r.hosts.note(r.host, request())
	switch {
	case errors.Is(err, registry.ErrNotFound):
		return errMissing
	case errors.Is(err, registry.ErrDigest):
		return errDigest
	case errors.Is(err, registry.ErrLimit):
		return errLong
	}
	return err
}

type remoteSignatures struct {
	remote
	sign.Source
}

func (s remoteSignatures) Referrers(ctx context.Context, digest, artifactType string, limit int) (found []sign.Referrer, err error) {
	err = s.ask(func() (err error) {
		found, err = s.Source.Referrers(ctx, digest, artifactType, limit)
		return err
	})
	return found, err
}

func (s remoteSignatures) Manifest(ctx context.Context, digest string, limit int64) (data []byte, err error) {
	err = s.ask(func() (err error) {
		data, err = s.Source.Manifest(ctx, digest, limit)
		return err
	})
	return data, err
}

func (s remoteSignatures) Blob(ctx context.Context, digest string, limit int64) (data []byte, err error) {
	err = s.ask(func() (err error) {
		data, err = s.Source.Blob(ctx, digest, limit)
		return err
	})
	return data, err
}

// kept is the volume of the agent, which holds every part of the applied bundle.
// The loader looks there before it asks a source, so what is missing there is
// missing here.
type kept struct {
	blobs *state.Blobs
	// signature is the digest of its manifest, "" if there is none.
	signature string
}

func (kept) Manifest(context.Context, string, int64) ([]byte, error)  { return nil, errMissing }
func (kept) Download(context.Context, string, int64, io.Writer) error { return errMissing }
func (k kept) Signatures() sign.Source                                { return keptSignature(k) }
func (kept) reason(err error) string                                  { return err.Error() }

type keptSignature kept

func (k keptSignature) Referrers(context.Context, string, string, int) ([]sign.Referrer, error) {
	if k.signature == "" {
		return nil, nil
	}
	return []sign.Referrer{{Digest: k.signature}}, nil
}

func (k keptSignature) Manifest(ctx context.Context, digest string, limit int64) ([]byte, error) {
	return k.Blob(ctx, digest, limit)
}

func (k keptSignature) Blob(_ context.Context, digest string, limit int64) ([]byte, error) {
	data, err := k.blobs.Read(digest, limit)
	if err != nil {
		return nil, sign.ErrContent
	}
	return data, nil
}

// longestWait is the most that a host can make the agent wait: a wrong value
// would silence it for good.
const longestWait = time.Hour

// hosts are the registries that have asked the agent to wait, and until when. A
// registry stands also for its token service, its storage and the proxy before it.
type hosts struct {
	until  map[string]time.Time
	report *status.Reporter
}

// waiting is the error of a registry that has asked to wait.
type waiting struct {
	until time.Time
	// answer is the error of the request that it answered so, nil if the request
	// was not sent.
	answer error
}

func (w waiting) Error() string { return "waits" }
func (w waiting) Unwrap() error { return w.answer }

func (h *hosts) waits(host string) error {
	if until := h.until[host]; time.Until(until) > 0 {
		return waiting{until, nil}
	}
	return nil
}

// note returns the error of a request, as a waiting if a time comes with it.
func (h *hosts) note(host string, err error) error {
	busy := (*registry.BusyError)(nil)
	if !errors.As(err, &busy) {
		return err
	}
	if busy.Throttled {
		h.report.Throttled.Inc()
	}
	if busy.After == 0 {
		return err
	}
	h.until[host] = time.Now().Add(min(busy.After, longestWait))
	return waiting{h.until[host], err}
}
