package sign_test

import (
	"context"
	"errors"
	"testing"

	"github.com/andreaseri/gatewright/internal/bundle/sign"
	"github.com/andreaseri/gatewright/internal/bundle/sign/signtest"
)

// One function decides for gwr and the agent what a signature, a missing one
// and a source without an answer mean under each mode.
func TestClass(t *testing.T) {
	key, other := signtest.NewKey(t), signtest.NewKey(t)
	none := "the bundle has no signature; it needs one from ci or old for " + artifact
	const wrong = "the bundle has no valid signature from ci or old; checked 1, the newest: no listed key made it"
	down := errors.New("down")
	for _, c := range []struct {
		name   string
		mode   string
		by     *signtest.Key
		source error
		want   string
		err    error
	}{
		{"valid", "enforce", &key, nil, "", nil},
		{"valid", "warn", &key, nil, "", nil},
		{"valid", "off", &key, nil, "", nil},
		{"none", "enforce", nil, nil, "refused: " + none, nil},
		{"none", "", nil, nil, "refused: " + none, nil},
		{"none", "warn", nil, nil, none, nil},
		{"none", "off", nil, nil, "", nil},
		{"wrong", "enforce", &other, nil, "refused: " + wrong, nil},
		{"wrong", "warn", &other, nil, wrong, nil},
		{"wrong", "off", &other, nil, "", nil},
		{"no answer", "enforce", &key, down, "", down},
		{"no answer", "warn", &key, down, "the signatures of the bundle cannot be read", nil},
		{"no answer", "off", &key, down, "", nil},
	} {
		s := &store{fail: map[string]error{"": c.source}}
		if c.by != nil {
			s.attach(c.by.Sign(t, artifact), "")
		}
		class := sign.Class{Mode: c.mode, Signers: []sign.Signer{signer(t, "ci", key.Public(t)), signer(t, "old", signtest.NewKey(t).Public(t))}}
		p, err := class.Check(context.Background(), s, "the bundle", artifact)
		got := ""
		if p != nil {
			got = p.Text
			if p.Refused {
				got = "refused: " + got
			}
		}
		if got != c.want || err != c.err || p != nil && (p.Err != nil) != (c.source != nil) {
			t.Errorf("%s under %q: got %q, %v, want %q, %v", c.name, c.mode, got, err, c.want, c.err)
		}
	}
	s := &store{}
	s.attach(other.Sign(t, artifact), "")
	p, err := sign.Class{Signers: []sign.Signer{signer(t, "ci", key.Public(t))}, Keyless: []string{"github", "gitlab"}}.Check(context.Background(), s, "x", artifact)
	if want := "x has no valid signature from ci or github or gitlab; checked 1, the newest: no listed key made it; keyless signers cannot be verified yet: github, gitlab"; err != nil || p == nil || p.Text != want {
		t.Errorf("got %+v, %v, want %s", p, err, want)
	}
}
