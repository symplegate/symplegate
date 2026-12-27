package sign_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
)

// store is a source in memory. fail is the error for one digest, "" for the
// list.
type store struct {
	list     []sign.Referrer
	contents map[string]string
	fail     map[string]error
	limit    int
	read     []string
}

func hash(data string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(data))) }

func (s *store) Referrers(_ context.Context, digest, artifactType string, limit int) ([]sign.Referrer, error) {
	s.limit = limit
	if digest != artifact || artifactType != sign.BundleType {
		return nil, errors.New("asked for something else")
	}
	return slices.Clone(s.list), s.fail[""]
}

func (s *store) get(digest string, limit int64) ([]byte, error) {
	s.read = append(s.read, digest)
	if err := s.fail[digest]; err != nil {
		return nil, err
	}
	data, ok := s.contents[digest]
	if !ok || int64(len(data)) > limit {
		return nil, sign.ErrContent
	}
	return []byte(data), nil
}

func (s *store) Manifest(_ context.Context, digest string, limit int64) ([]byte, error) {
	return s.get(digest, limit)
}

func (s *store) Blob(_ context.Context, digest string, limit int64) ([]byte, error) {
	return s.get(digest, limit)
}

// attach adds a Sigstore bundle and returns the digest of its manifest.
func (s *store) attach(bundle, created string) string {
	m := signtest.Manifest(artifact, bundle, created)
	if s.contents == nil {
		s.contents = map[string]string{}
	}
	s.contents[hash(m)], s.contents[hash(bundle)] = m, bundle
	s.list = append(s.list, sign.Referrer{Digest: hash(m), Created: created, Predicate: "https://sigstore.dev/cosign/sign/v1"})
	return hash(m)
}

var artifact = hash("the artifact")

func at(second int) string { return fmt.Sprintf("2027-06-01T00:00:%02dZ", second) }

func TestFind(t *testing.T) {
	key, other := signtest.NewKey(t), signtest.NewKey(t)
	signers := []sign.Signer{signer(t, "old", other.Public(t)), signer(t, "ci", key.Public(t))}[1:]
	lost := errors.New("no answer")
	good, foreign, elsewhere := key.Sign(t, artifact), other.Sign(t, artifact), key.Sign(t, hash("another artifact"))
	for _, c := range []struct {
		name   string
		fill   func(s *store)
		signer string
		check  int
		why    error
		err    error
	}{
		{"none", func(*store) {}, "", 0, nil, nil},
		{"one", func(s *store) { s.attach(good, at(0)) }, "ci", 1, nil, nil},
		{"another key", func(s *store) { s.attach(foreign, at(0)) }, "", 1, sign.ErrKey, nil},
		{"the signature of another artifact", func(s *store) { s.attach(elsewhere, at(0)) }, "", 1, sign.ErrDigest, nil},
		{"the reason is that of the newest", func(s *store) { s.attach(foreign, at(1)); s.attach(elsewhere, at(2)); s.attach("x", at(0)) }, "", 3, sign.ErrDigest, nil},
		{"rotation: 20 of the old key, then the new one", func(s *store) {
			for i := range 20 {
				s.attach(foreign, at(i))
			}
			s.attach(good, at(30))
		}, "ci", 1, nil, nil},
		{"16 newer ones hide it", func(s *store) {
			s.attach(good, at(0))
			for i := range 16 {
				s.attach(foreign, at(i+1))
			}
		}, "", 16, sign.ErrKey, nil},
		{"the last of 16", func(s *store) {
			s.attach(good, at(0))
			for i := range 15 {
				s.attach(foreign, at(i+1))
			}
		}, "ci", 16, nil, nil},
		{"without a time it is the oldest", func(s *store) { s.attach(good, ""); s.attach(foreign, at(0)) }, "ci", 2, nil, nil},
		{"attestations do not count", func(s *store) {
			for i := range 20 {
				s.attach(foreign, at(i+1))
				s.list[i].Predicate = "https://slsa.dev/provenance/v1"
			}
			s.attach(good, at(0))
		}, "ci", 1, nil, nil},
		{"no annotations", func(s *store) { s.attach(good, ""); s.list[0].Predicate = "" }, "ci", 1, nil, nil},

		{"no manifest", func(s *store) { delete(s.contents, s.attach(good, at(0))) }, "", 1, sign.ErrContent, nil},
		{"no Sigstore bundle", func(s *store) { s.attach(good, at(0)); delete(s.contents, hash(good)) }, "", 1, sign.ErrContent, nil},
		{"a manifest that is too long", func(s *store) {
			d := s.attach(good, at(0))
			s.contents[d] += strings.Repeat(" ", 64<<10)
		}, "", 1, sign.ErrContent, nil},
		{"a Sigstore bundle that is too long", func(s *store) { s.attach(good+strings.Repeat(" ", 64<<10), at(0)) }, "", 1, sign.ErrContent, nil},
		{"a manifest that is no JSON", func(s *store) { s.contents[s.attach(good, at(0))] = "x" }, "", 1, sign.ErrFormat, nil},
		{"two layers", func(s *store) {
			d := s.attach(good, at(0))
			s.contents[d] = strings.Replace(s.contents[d], `"layers":[`, `"layers":[{"mediaType":"`+sign.BundleType+`","digest":"`+hash(good)+`"},`, 1)
		}, "", 1, sign.ErrFormat, nil},
		{"a layer of another type", func(s *store) {
			d := s.attach(good, at(0))
			s.contents[d] = strings.Replace(s.contents[d], `"layers":[{"mediaType":"`+sign.BundleType, `"layers":[{"mediaType":"text/plain`, 1)
		}, "", 1, sign.ErrFormat, nil},

		{"no list", func(s *store) { s.attach(good, at(0)); s.fail = map[string]error{"": lost} }, "", 0, nil, lost},
		{"no answer for a manifest", func(s *store) { s.attach(good, at(0)); s.fail = map[string]error{s.attach(foreign, at(1)): lost} }, "", 0, nil, lost},
		{"no answer for a Sigstore bundle", func(s *store) { s.attach(good, at(0)); s.fail = map[string]error{hash(good): lost} }, "", 0, nil, lost},
	} {
		s := new(store)
		c.fill(s)
		r, err := sign.Find(t.Context(), s, artifact, signers)
		if err != c.err || r != (sign.Result{Signer: c.signer, Checked: c.check, Err: c.why}) || s.limit != 1000 {
			t.Errorf("%s: got %+v, %v, asked for %d entries", c.name, r, err, s.limit)
		}
		if n := len(s.read); n > 32 {
			t.Errorf("%s: %d contents read", c.name, n)
		}
	}
}
