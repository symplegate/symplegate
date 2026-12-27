package render_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// issuer signs tokens. Its keys stand behind login.example.com.
type issuer struct {
	key    *ecdsa.PrivateKey
	server *backend
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	set, err := json.Marshal(map[string]any{"keys": []any{map[string]any{
		"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": "k", "x": enc(point[1:33]), "y": enc(point[33:])}}})
	if err != nil {
		t.Fatal(err)
	}
	return &issuer{key, serveTLS(t, "login.example.com", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(set) }, nil)}
}

// token returns the header with a token for an audience.
func (i *issuer) token(t *testing.T, audience string) [2]string {
	t.Helper()
	part := func(v map[string]any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	text := part(map[string]any{"alg": "ES256", "kid": "k"}) + "." +
		part(map[string]any{"iss": "https://login.example.com", "aud": audience, "sub": "someone", "exp": time.Now().Add(time.Hour).Unix()})
	sum := sha256.Sum256([]byte(text))
	r, s, err := ecdsa.Sign(rand.Reader, i.key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return [2]string{"authorization", "Bearer " + text + "." + base64.RawURLEncoding.EncodeToString(signature)}
}
