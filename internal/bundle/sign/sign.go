// Package sign verifies the signatures of OCI artifacts that cosign writes
// with a key (spec 007). gwr and the agent use it. It depends on nothing but
// the standard library, asks no service of Sigstore and signs nothing.
package sign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// BundleType is the media type of a Sigstore bundle, and the artifact type of
// the manifest that attaches it to an artifact.
const BundleType = "application/vnd.dev.sigstore.bundle.v0.3+json"

const (
	payloadType   = "application/vnd.in-toto+json"
	statementType = "https://in-toto.io/Statement/v1"
	// predicateType is what cosign sign writes, and no attestation.
	predicateType = "https://sigstore.dev/cosign/sign/v1"
)

// The reasons why a Sigstore bundle is no signature of an artifact.
var (
	ErrFormat    = errors.New("it is no Sigstore bundle with one signed statement")
	ErrKey       = errors.New("no listed key made it")
	ErrStatement = errors.New("it is no signature of cosign but another statement")
	ErrDigest    = errors.New("it signs another digest")
)

// Signer is a public key and its name.
type Signer struct {
	Name string
	key  crypto.PublicKey
}

// NewSigner returns a signer with a key that trust.CheckPublicKey accepts.
func NewSigner(name, publicKey string) (Signer, error) {
	b, _ := pem.Decode([]byte(strings.TrimSpace(publicKey)))
	if b == nil {
		return Signer{}, errors.New("no PEM block")
	}
	key, err := x509.ParsePKIXPublicKey(b.Bytes)
	return Signer{name, key}, err
}

// Verify returns the name of the signer whose key made the signature, if data
// is a Sigstore bundle with a signature of cosign for the artifact with the
// digest. The hint of the bundle, a certificate, a timestamp and the entry of
// a log are not looked at: the key does not sign them.
func Verify(data []byte, digest string, signers []Signer) (string, error) {
	var b struct {
		MediaType    string `json:"mediaType"`
		DSSEEnvelope struct {
			Payload     []byte `json:"payload"`
			PayloadType string `json:"payloadType"`
			Signatures  []struct {
				Sig []byte `json:"sig"`
			} `json:"signatures"`
		} `json:"dsseEnvelope"`
	}
	// This package of encoding/json compares names exactly and refuses a name
	// that occurs twice and anything after the value.
	e := &b.DSSEEnvelope
	if json.Unmarshal(data, &b) != nil || b.MediaType != BundleType || e.PayloadType != payloadType || len(e.Signatures) != 1 {
		return "", ErrFormat
	}
	message := fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(e.PayloadType), e.PayloadType, len(e.Payload), e.Payload)
	for _, s := range signers {
		if !signed(s.key, message, e.Signatures[0].Sig) {
			continue
		}
		if err := statement(e.Payload, digest); err != nil {
			return "", err
		}
		return s.Name, nil
	}
	return "", ErrKey
}

// signed reports whether the key made the signature. The key alone decides
// the hash, as in cosign; no field of the bundle does. An Ed25519 key makes no
// signature (spec 007, What cosign writes).
func signed(key crypto.PublicKey, message, sig []byte) bool {
	h256, h384 := sha256.Sum256(message), sha512.Sum384(message)
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			return ecdsa.VerifyASN1(k, h256[:], sig)
		case elliptic.P384():
			return ecdsa.VerifyASN1(k, h384[:], sig)
		}
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, h256[:], sig) == nil
	}
	return false
}

// statement checks what was signed: the statement of cosign sign, with the
// digest as one of its subjects.
func statement(payload []byte, digest string) error {
	type subject struct {
		Digest map[string]string `json:"digest"`
	}
	var s struct {
		Type          string    `json:"_type"`
		PredicateType string    `json:"predicateType"`
		Subject       []subject `json:"subject"`
	}
	if json.Unmarshal(payload, &s) != nil || s.Type != statementType || s.PredicateType != predicateType {
		return ErrStatement
	}
	if !slices.ContainsFunc(s.Subject, func(x subject) bool {
		hash := x.Digest["sha256"]
		return hash != "" && "sha256:"+hash == digest
	}) {
		return ErrDigest
	}
	return nil
}
