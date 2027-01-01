// Package signtest signs artifacts as cosign does, for tests. No other package
// makes a signature.
package signtest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/bundle/sign"
)

// PayloadType is the type of what cosign signs.
const PayloadType = "application/vnd.in-toto+json"

// Key is a private key.
type Key struct{ private *ecdsa.PrivateKey }

// NewKey returns a new ECDSA P-256 key.
func NewKey(t testing.TB) Key {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return Key{k}
}

// ParseKey returns the ECDSA key in the first PEM block of data, of the type
// PRIVATE KEY (PKCS #8). Text before the block is allowed.
func ParseKey(t testing.TB, data []byte) Key {
	t.Helper()
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatal("no PEM block of the type PRIVATE KEY")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatalf("the key is a %T, want an ECDSA key", k)
	}
	return Key{ec}
}

// Public returns the public key as an Environment holds it.
func (k Key) Public(t testing.TB) string { return Public(t, k.private.Public()) }

// Public returns a public key as an Environment holds it.
func Public(t testing.TB, key crypto.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// Message returns the bytes that a signature covers.
func Message(payloadType, payload string) []byte {
	return fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload)
}

// Bundle returns a Sigstore bundle.
func Bundle(payloadType, payload string, signatures ...[]byte) string {
	var list []string
	for _, s := range signatures {
		list = append(list, fmt.Sprintf(`{"sig":%q}`, base64.StdEncoding.EncodeToString(s)))
	}
	return fmt.Sprintf(`{"mediaType":%q,"verificationMaterial":{"publicKey":{"hint":"x"}},"dsseEnvelope":{"payload":%q,"payloadType":%q,"signatures":[%s]}}`,
		sign.BundleType, base64.StdEncoding.EncodeToString([]byte(payload)), payloadType, strings.Join(list, ","))
}

// Sign returns the Sigstore bundle of the artifact with a digest.
func (k Key) Sign(t testing.TB, digest string) string {
	t.Helper()
	payload := fmt.Sprintf(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":%q}}],"predicateType":"https://sigstore.dev/cosign/sign/v1","predicate":{}}`, strings.TrimPrefix(digest, "sha256:"))
	h := sha256.Sum256(Message(PayloadType, payload))
	s, err := ecdsa.SignASN1(rand.Reader, k.private, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return Bundle(PayloadType, payload, s)
}

// Manifest returns the manifest that attaches a Sigstore bundle to the artifact
// with a digest. created is a time like 2027-06-01T00:00:00Z, or "".
func Manifest(digest, bundle, created string) string {
	annotations := `"dev.sigstore.bundle.content":"dsse-envelope","dev.sigstore.bundle.predicateType":"https://sigstore.dev/cosign/sign/v1"`
	if created != "" {
		annotations += fmt.Sprintf(`,"org.opencontainers.image.created":%q`, created)
	}
	return fmt.Sprintf(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","artifactType":%q,`+
		`"config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2},`+
		`"layers":[{"mediaType":%q,"digest":"sha256:%x","size":%d}],"annotations":{%s},`+
		`"subject":{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":%q,"size":1}}`,
		sign.BundleType, sign.BundleType, sha256.Sum256([]byte(bundle)), len(bundle), annotations, digest)
}
