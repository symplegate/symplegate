// Package registry is the client for one repository of an OCI registry (spec
// 005, Registry access). Of the packages behind gwr only this one imports
// net/http or oras-go.
package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// maxManifest is the longest manifest that the client reads to compare it.
const maxManifest = 16 << 20

// Repository is a repository of a registry. Its methods return errors for
// Reason: the texts of oras-go can hold an address with a secret in it.
type Repository struct {
	repo  *remote.Repository
	cred  *Credentials
	sleep func(context.Context, time.Duration) error
}

// form is that of Gateway.spec.bundle.repository (spec 011), with a host.
var form = regexp.MustCompile(`^([A-Za-z0-9](?:[-A-Za-z0-9]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[-A-Za-z0-9]*[A-Za-z0-9])?)*)(?::([0-9]+))?/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)

// Valid reports whether a text names a repository with its host. As for Docker
// and cosign, a first segment without a dot or a port is no host.
func Valid(name string) bool {
	m := form.FindStringSubmatch(name)
	if m == nil || m[2] == "" && !strings.Contains(m[1], ".") && m[1] != "localhost" {
		return false
	}
	port, err := strconv.ParseUint(m[2], 10, 16)
	return m[2] == "" || err == nil && port > 0
}

// Open returns the repository with a valid name. It sends nothing.
func Open(name string, cred *Credentials) (*Repository, error) {
	repo, err := remote.NewRepository(name)
	if err != nil {
		return nil, err
	}
	host, _, _ := strings.Cut(name, "/")
	repo.PlainHTTP = loopback(host)
	if !repo.PlainHTTP {
		if err := checkProxy(); err != nil {
			return nil, err
		}
	}
	repo.Client = client(repo.Reference.Host(), repo.Reference.Repository, repo.PlainHTTP, cred)
	r := &Repository{repo, cred, sleep}
	if Testing.Sleep != nil {
		r.sleep = Testing.Sleep
	}
	return r, nil
}

// Digest returns the digest of a content.
func Digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

// Manifest returns the manifest that a tag or a digest names, or ErrLimit if it
// is longer than limit.
func (r *Repository) Manifest(ctx context.Context, ref string, limit int64) (data []byte, err error) {
	err = r.try(ctx, func(ctx context.Context, _ *note, _ bool) error {
		data, err = r.manifest(ctx, ref, limit)
		return err
	})
	return data, err
}

func (r *Repository) manifest(ctx context.Context, ref string, limit int64) ([]byte, error) {
	return r.get(ctx, "manifests", ref, limit)
}

// Blob returns the blob with a digest, or ErrLimit if it is longer than limit.
func (r *Repository) Blob(ctx context.Context, digest string, limit int64) (data []byte, err error) {
	err = r.try(ctx, func(ctx context.Context, _ *note, _ bool) error {
		data, err = r.get(ctx, "blobs", digest, limit)
		return err
	})
	return data, err
}

// send sends a request without a body for something in the repository. ref may
// end with a query.
func (r *Repository) send(ctx context.Context, method, kind, ref string) (*http.Response, error) {
	ref, query, _ := strings.Cut(ref, "?")
	u := url.URL{Scheme: "https", Host: r.repo.Reference.Host(), Path: "/v2/" + r.repo.Reference.Repository + "/" + kind + "/" + ref, RawQuery: query}
	if r.repo.PlainHTTP {
		u.Scheme = "http"
	}
	q, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "manifests":
		q.Header.Set("Accept", manifestTypes)
	case "referrers":
		q.Header.Set("Accept", indexType)
	}
	return r.repo.Client.Do(q)
}

// manifestTypes are what a tag can hold.
const manifestTypes = "application/vnd.oci.image.manifest.v1+json, application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json"

var (
	validDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	validTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
)

// get reads a content. It does so without oras-go, which needs headers that a
// registry may leave out, and which asks a second time if they are missing.
func (r *Repository) get(ctx context.Context, kind, ref string, limit int64) ([]byte, error) {
	byDigest := kind == "blobs" || strings.Contains(ref, ":")
	switch {
	case byDigest && !validDigest.MatchString(ref):
		return nil, ErrDigest
	case !byDigest && !validTag.MatchString(ref):
		return nil, ErrNotFound
	}
	resp, err := r.send(ctx, http.MethodGet, kind, ref)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, r.answered(resp.StatusCode, codeOf(resp))
	}
	data, err := readAll(resp, limit)
	if err != nil {
		return nil, err
	}
	digest, named := Digest(data), resp.Header.Get("Docker-Content-Digest")
	switch {
	case kind == "manifests" && !isJSON(resp.Header.Get("Content-Type")) && digest != ref && digest != named:
		return nil, errInvalid // such as the page of a login
	case validDigest.MatchString(named) && digest != named:
		return nil, errChanged
	case byDigest && digest != ref:
		return nil, ErrDigest
	}
	return data, nil
}

// readAll returns the content of an answer, or ErrLimit.
func readAll(resp *http.Response, limit int64) ([]byte, error) {
	if resp.ContentLength > limit {
		return nil, ErrLimit
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, ErrLimit
	}
	return data, err
}

func isJSON(contentType string) bool {
	t, _, err := mime.ParseMediaType(contentType)
	return err == nil && (t == "application/json" || strings.HasSuffix(t, "+json"))
}

func describe(mediaType string, data []byte) ocispec.Descriptor {
	return ocispec.Descriptor{MediaType: mediaType, Digest: digest.Digest(Digest(data)), Size: int64(len(data))}
}

// PushBlob uploads a blob unless the repository has it.
func (r *Repository) PushBlob(ctx context.Context, mediaType string, data []byte) error {
	d := describe(mediaType, data)
	return r.try(ctx, func(ctx context.Context, _ *note, _ bool) error {
		if there, err := r.has(ctx, d); err != nil || there {
			return err
		}
		return r.repo.Blobs().Push(ctx, d, bytes.NewReader(data))
	})
}

// has looks for a blob. An answer without its length can be about something
// else, such as the page of a login.
func (r *Repository) has(ctx context.Context, d ocispec.Descriptor) (bool, error) {
	resp, err := r.send(ctx, http.MethodHead, "blobs", string(d.Digest))
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return false, nil
	case resp.StatusCode != http.StatusOK:
		return false, r.answered(resp.StatusCode, "")
	}
	return resp.ContentLength == d.Size, nil
}

// TakenError says that a tag that must not move has another digest.
type TakenError struct{ Digest string }

func (e *TakenError) Error() string { return "the tag has the digest " + e.Digest }

// UnsureError says that no answer of the registry tells whether the tag has
// moved.
type UnsureError struct{ Err error }

func (e *UnsureError) Error() string { return e.Err.Error() }
func (e *UnsureError) Unwrap() error { return e.Err }

// Tag puts a manifest under a tag. With keep it leaves a tag that has another
// manifest and returns a TakenError.
func (r *Repository) Tag(ctx context.Context, tag, mediaType string, data []byte, keep bool) error {
	unsure := false
	err := r.try(ctx, func(ctx context.Context, n *note, again bool) error {
		if keep || again {
			old, err := r.manifest(ctx, tag, maxManifest)
			if err != nil && err != ErrNotFound {
				return err
			}
			unsure = false
			switch {
			case err != nil:
			case bytes.Equal(old, data):
				return nil
			case keep:
				return &TakenError{Digest(old)}
			}
		}
		err := r.repo.Manifests().PushReference(ctx, describe(mediaType, data), bytes.NewReader(data), tag)
		unsure = err != nil && n.moved
		return err
	})
	if unsure {
		return &UnsureError{err}
	}
	return err
}

// try runs a step, and up to five times more while the registry is busy or
// does not answer. A step that is tried again looks first what is there,
// because an attempt without an answer can have worked.
func (r *Repository) try(ctx context.Context, step func(ctx context.Context, n *note, again bool) error) error {
	// One token for everything that a run does.
	ctx = auth.AppendRepositoryScope(ctx, r.repo.Reference, auth.ActionPull, auth.ActionPush)
	for i, wait := 0, time.Second; ; i, wait = i+1, wait*2 {
		n := new(note)
		err := step(context.WithValue(ctx, noteKey{}, n), n, i > 0)
		switch {
		case err == nil:
			return nil
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return errTime
		case ctx.Err() != nil:
			return errCanceled
		case i == 5 || !r.fault(err).again || r.sleep(ctx, max(wait, n.asked)) != nil:
			return err
		}
	}
}

// sleep waits, unless the context ends before.
func sleep(ctx context.Context, d time.Duration) error {
	if end, ok := ctx.Deadline(); ok && time.Until(end) < d {
		return context.DeadlineExceeded
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
