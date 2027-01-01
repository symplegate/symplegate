package sign_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/bundle/sign"
	"github.com/symplegate/symplegate/internal/bundle/sign/signtest"
)

// digests are those of the artifacts that cosign 3.1.7 signed for the files
// below testdata, once with each kind of key.
var digests = map[string]string{
	"ecdsa-p256": "sha256:58a4de763a855e72ed860deebbf4742a475b32f13696895aa84f144752eec3f8",
	"ecdsa-p384": "sha256:9e763ac8c64d25f34275db3416f0144bf245b7449d9cee045c2b34bf6651f52e",
	"rsa-2048":   "sha256:460bde81bf3079eb0996ee81a4845e45d49c3095fd507dd212c79b09520c4ab6",
	"ed25519":    "sha256:8da8e9f678a9e26e770f911da68ddd5adefed661947412f0cd6ac62b83488421",
}

func read(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func signer(t testing.TB, name, publicKey string) sign.Signer {
	t.Helper()
	s, err := sign.NewSigner(name, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCosign(t *testing.T) {
	var all []sign.Signer
	for name := range digests {
		all = append(all, signer(t, name, read(t, name+".pub")))
	}
	for name, digest := range digests {
		data := []byte(read(t, name+".sigstore.json"))
		want, wantErr, wantOther := name, error(nil), sign.ErrDigest
		if name == "ed25519" { // cosign refuses it, too
			want, wantErr, wantOther = "", sign.ErrKey, sign.ErrKey
		}
		if got, err := sign.Verify(data, digest, all); got != want || err != wantErr {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
		if got, err := sign.Verify(data, "sha256:"+strings.Repeat("0", 64), all); got != "" || err != wantOther {
			t.Errorf("%s with another digest: got %q, %v", name, got, err)
		}
	}
}

// A maker signs messages with a key and an algorithm.
type maker struct {
	key  crypto.Signer
	opts crypto.SignerOpts
}

func (m maker) sign(t *testing.T, message []byte) []byte {
	t.Helper()
	if h := m.opts.HashFunc(); h != 0 {
		w := h.New()
		w.Write(message)
		message = w.Sum(nil)
	}
	s, err := m.key.Sign(rand.Reader, message, m.opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerify(t *testing.T) {
	must := func(key crypto.Signer, err error) crypto.Signer {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	p256 := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	p384 := must(ecdsa.GenerateKey(elliptic.P384(), rand.Reader))
	p521 := must(ecdsa.GenerateKey(elliptic.P521(), rand.Reader))
	other := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	rs := must(rsa.GenerateKey(rand.Reader, 2048))
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var list []sign.Signer
	for i, k := range []crypto.Signer{p256, p384, rs, p521, ed} {
		list = append(list, signer(t, string(rune('a'+i)), signtest.Public(t, k.Public())))
	}

	const (
		typ       = "https://in-toto.io/Statement/v1"
		predicate = "https://sigstore.dev/cosign/sign/v1"
	)
	statement := func(typ, predicate, subjects string) string {
		return fmt.Sprintf(`{"_type":%q,"subject":[%s],"predicateType":%q,"predicate":{}}`, typ, subjects, predicate)
	}
	hexa := strings.Repeat("ab", 32)
	mine, theirs := `{"digest":{"sha256":"`+hexa+`"}}`, `{"digest":{"sha256":"`+strings.Repeat("0", 64)+`"}}`
	good := statement(typ, predicate, mine)
	by := func(m maker, payload string) string {
		return signtest.Bundle(signtest.PayloadType, payload, m.sign(t, signtest.Message(signtest.PayloadType, payload)))
	}
	k := maker{p256, crypto.SHA256}
	valid := by(k, good)
	sig := k.sign(t, signtest.Message(signtest.PayloadType, good))
	in := func(old, text string) string { // a change of what is signed
		if !strings.Contains(good, old) {
			t.Fatalf("no %s in the statement", old)
		}
		return by(k, strings.Replace(good, old, text, 1))
	}
	around := func(old, text string) string { // a change of what is not signed
		if !strings.Contains(valid, old) {
			t.Fatalf("no %s in the bundle", old)
		}
		return strings.Replace(valid, old, text, 1)
	}
	for _, c := range []struct {
		name, data, signer string
		err                error
	}{
		{"ECDSA P-256", valid, "a", nil},
		{"ECDSA P-384", by(maker{p384, crypto.SHA384}, good), "b", nil},
		{"RSA PKCS #1 v1.5", by(maker{rs, crypto.SHA256}, good), "c", nil},
		{"annotations and a predicate", in(`"predicate":{}`, `"annotations":{"run":"7"},"predicate":{"a":1}`), "a", nil},
		{"two subjects", by(k, statement(typ, predicate, theirs+","+mine)), "a", nil},
		{"two hashes", in(`"sha256":`, `"sha512":"00","sha256":`), "a", nil},
		{"the hint of another key", around(`"hint":"x"`, `"hint":"y"`), "a", nil},
		{"a certificate, a timestamp and a log entry", around(`"publicKey":{"hint":"x"}`, `"certificate":{"rawBytes":"AAAA"},"tlogEntries":[{"logIndex":"1"}],"timestampVerificationData":{"rfc3161Timestamps":[{"signedTimestamp":"AAAA"}]}`), "a", nil},
		{"no verification material", around(`"verificationMaterial":{"publicKey":{"hint":"x"}},`, ""), "a", nil},

		{"another key", by(maker{other, crypto.SHA256}, good), "", sign.ErrKey},
		{"ECDSA P-384 with SHA-256", by(maker{p384, crypto.SHA256}, good), "", sign.ErrKey},
		{"ECDSA P-256 with SHA-384", by(maker{p256, crypto.SHA384}, good), "", sign.ErrKey},
		{"ECDSA P-521", by(maker{p521, crypto.SHA512}, good), "", sign.ErrKey},
		{"RSA with SHA-512", by(maker{rs, crypto.SHA512}, good), "", sign.ErrKey},
		{"RSA PSS", by(maker{rs, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}}, good), "", sign.ErrKey},
		{"Ed25519", by(maker{ed, crypto.Hash(0)}, good), "", sign.ErrKey},
		{"Ed25519ph", by(maker{ed, &ed25519.Options{Hash: crypto.SHA512}}, good), "", sign.ErrKey},
		{"the payload without its type", signtest.Bundle(signtest.PayloadType, good, k.sign(t, []byte(good))), "", sign.ErrKey},
		{"a changed payload", signtest.Bundle(signtest.PayloadType, strings.Replace(good, "ab", "ac", 1), sig), "", sign.ErrKey},
		{"an empty signature", signtest.Bundle(signtest.PayloadType, good, nil), "", sign.ErrKey},

		{"another digest", by(k, statement(typ, predicate, theirs)), "", sign.ErrDigest},
		{"upper case", in(hexa, strings.ToUpper(hexa)), "", sign.ErrDigest},
		{"no subject", by(k, statement(typ, predicate, "")), "", sign.ErrDigest},
		{"another hash", in("sha256", "sha512"), "", sign.ErrDigest},
		{"an attestation", by(k, statement(typ, "https://slsa.dev/provenance/v1", mine)), "", sign.ErrStatement},
		{"another version of the statement", by(k, statement("https://in-toto.io/Statement/v0.1", predicate, mine)), "", sign.ErrStatement},
		{"a name twice in the statement", in(`"subject"`, `"subject":[`+theirs+`],"subject"`), "", sign.ErrStatement},
		{"a name in other letters", in(`"_type"`, `"_Type"`), "", sign.ErrStatement},
		{"no statement", by(k, "x"), "", sign.ErrStatement},

		{"another payload type", signtest.Bundle("text/plain", good, k.sign(t, signtest.Message("text/plain", good))), "", sign.ErrFormat},
		{"two signatures", signtest.Bundle(signtest.PayloadType, good, sig, sig), "", sign.ErrFormat},
		{"no signature", signtest.Bundle(signtest.PayloadType, good), "", sign.ErrFormat},
		{"version 0.4", around("v0.3", "v0.4"), "", sign.ErrFormat},
		{"a signed file", `{"mediaType":"` + sign.BundleType + `","messageSignature":{"messageDigest":{"algorithm":"SHA2_256","digest":"qg=="},"signature":"qg=="}}`, "", sign.ErrFormat},
		{"the payload twice", around(`"payload":`, `"payload":"e30=","payload":`), "", sign.ErrFormat},
		{"a second value", valid + "{}", "", sign.ErrFormat},
		{"base64 with a line break", around(`"payload":"`, `"payload":"\n`), "", sign.ErrFormat},
		{"nothing", "", "", sign.ErrFormat},
	} {
		if got, err := sign.Verify([]byte(c.data), "sha256:"+hexa, list); got != c.signer || err != c.err {
			t.Errorf("%s: got %q, %v, want %q, %v", c.name, got, err, c.signer, c.err)
		}
	}
	// Every artifact has a digest, and a statement without one names none.
	for _, subject := range []string{`{"digest":{"sha512":"00"}}`, `{"digest":{"sha256":""}}`, `{}`, "null"} {
		for _, digest := range []string{"sha256:", "", ":"} {
			if got, err := sign.Verify([]byte(by(k, statement(typ, predicate, subject))), digest, list); err != sign.ErrDigest {
				t.Errorf("%s for %q: got %q, %v", subject, digest, got, err)
			}
		}
	}
	if _, err := sign.Verify([]byte(valid), "sha256:"+hexa, nil); err != sign.ErrKey {
		t.Errorf("no signers: %v", err)
	}
}

func TestNewSigner(t *testing.T) {
	for _, key := range []string{"", "x", "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"} {
		if _, err := sign.NewSigner("a", key); err == nil {
			t.Errorf("%q: no error", key)
		}
	}
	signer(t, "a", "\n "+read(t, "ecdsa-p256.pub")+"\n")
}
