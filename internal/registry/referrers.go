package registry

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
)

const (
	indexType = "application/vnd.oci.image.index.v1+json"
	// maxPages is the longest list that the client reads, and maxPage the
	// longest page of it.
	maxPages = 100
	maxPage  = 4 << 20
	// maxValue is the longest value of an entry that is kept. Whoever pushes
	// chooses the values, and no digest, time or type is longer.
	maxValue = 100
)

var (
	// errList is a list of referrers that is not read to its end.
	errList = refused("the list of the registry is too long")
	// errNoList is the answer of a registry without the referrers API.
	errNoList = refused("the registry has no list of referrers")
)

// Signatures returns the repository as a source of signatures.
func (r *Repository) Signatures() sign.Source { return signatures{r} }

type signatures struct{ r *Repository }

func (s signatures) Manifest(ctx context.Context, digest string, limit int64) ([]byte, error) {
	if !validDigest.MatchString(digest) {
		return nil, sign.ErrContent // it would be a tag
	}
	return usable(s.r.Manifest(ctx, digest, limit))
}

func (s signatures) Blob(ctx context.Context, digest string, limit int64) ([]byte, error) {
	return usable(s.r.Blob(ctx, digest, limit))
}

func usable(data []byte, err error) ([]byte, error) {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrLimit) || errors.Is(err, ErrDigest) {
		return nil, sign.ErrContent
	}
	return data, err
}

// Referrers asks the referrers API of OCI 1.1. For a registry without it, it
// reads the list that cosign keeps under a tag.
func (s signatures) Referrers(ctx context.Context, digest, artifactType string, limit int) ([]sign.Referrer, error) {
	var found []sign.Referrer
	page := digest + "?artifactType=" + url.QueryEscape(artifactType)
	for i := range maxPages {
		var list []listed
		var next string
		err := s.r.try(ctx, func(ctx context.Context, _ *note, _ bool) (err error) {
			list, next, err = s.r.referrers(ctx, digest, page)
			return err
		})
		if i == 0 && err == errNoList {
			list, err = s.tagged(ctx, digest)
		}
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			// A registry may ignore the filter.
			if x.ArtifactType != artifactType {
				continue
			}
			if len(found) == limit {
				return nil, errList
			}
			found = append(found, sign.Referrer{Digest: short(x.Digest), Created: short(x.Annotations.Created), Predicate: short(x.Annotations.Predicate)})
		}
		if next == "" {
			return found, nil
		}
		page = next
	}
	return nil, errList
}

// listed is an entry of the list.
type listed struct {
	Digest       string
	ArtifactType string
	Annotations  struct {
		Created   string `json:"org.opencontainers.image.created"`
		Predicate string `json:"dev.sigstore.bundle.predicateType"`
	}
}

func short(value string) string {
	if len(value) > maxValue {
		return strings.Clone(value[:maxValue])
	}
	return value
}

// referrers returns a page of the list and the address of the next one, "" if
// there is none.
func (r *Repository) referrers(ctx context.Context, digest, page string) ([]listed, string, error) {
	resp, err := r.send(ctx, http.MethodGet, "referrers", page)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest, http.StatusNotAcceptable:
		return nil, "", errNoList
	default:
		return nil, "", r.answered(resp.StatusCode, codeOf(resp))
	}
	// A registry without the API may answer with something else, such as a page
	// for people.
	if t, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || t != indexType {
		return nil, "", errNoList
	}
	data, err := readAll(resp, maxPage)
	if err == ErrLimit {
		err = errList
	}
	if err != nil {
		return nil, "", err
	}
	list, err := entries(data)
	if err != nil {
		return nil, "", err
	}
	next, err := r.following(resp, digest)
	return list, next, err
}

// tagged returns the list under the tag of the referrers tag schema of OCI
// 1.1. Without the tag there is no referrer. Whoever pushes chooses what is
// there, so something else is not a fault of the registry.
func (s signatures) tagged(ctx context.Context, digest string) ([]listed, error) {
	data, err := s.r.Manifest(ctx, strings.Replace(digest, ":", "-", 1), maxPage)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, nil
	case errors.Is(err, ErrLimit):
		return nil, errList
	case err != nil:
		return nil, err
	}
	list, _ := entries(data)
	return list, nil
}

func entries(data []byte) ([]listed, error) {
	var index struct{ Manifests []listed }
	if json.Unmarshal(data, &index) != nil {
		return nil, errInvalid
	}
	return index.Manifests, nil
}

// link and param match a link in a header and its parameters (RFC 8288).
var (
	link  = regexp.MustCompile(`<([^>]*)>((?:[^",]|"(?:[^"\\]|\\.)*")*)`)
	param = regexp.MustCompile(`;\s*([^\s=;"]+)\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^\s;"]*))`)
)

// nextLink returns the address of the next page, "" if no header names one.
func nextLink(headers []string) string {
	for _, l := range link.FindAllStringSubmatch(strings.Join(headers, ","), -1) {
		for _, p := range param.FindAllStringSubmatch(l[2], -1) {
			if !strings.EqualFold(p[1], "rel") {
				continue
			}
			if slices.ContainsFunc(strings.Fields(p[2]+p[3]), func(kind string) bool { return strings.EqualFold(kind, "next") }) {
				return l[1]
			}
			break // the first rel counts
		}
	}
	return ""
}

// following returns the address of the next page, "" if this is the last one.
// It has to be another page of the same list. The host does not matter: a
// registry may know itself by another name, and only the query is used.
func (r *Repository) following(resp *http.Response, digest string) (string, error) {
	to := nextLink(resp.Header.Values("Link"))
	if to == "" {
		return "", nil
	}
	u, err := resp.Request.URL.Parse(to)
	if err != nil || u.Path != "/v2/"+r.repo.Reference.Repository+"/referrers/"+digest || u.RawQuery == "" {
		return "", errInvalid
	}
	return digest + "?" + u.RawQuery, nil
}
