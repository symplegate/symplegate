package secrets

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/bundle"
)

// of returns the values of a store that has an object at the path a.
func of(t *testing.T, fields map[string]any) Values {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return Values{key{path: "a"}: object(data)}
}

func TestFormats(t *testing.T) {
	const at = `the value at "a" is malformed: `
	upper := strings.ToUpper(hashA)
	for _, tt := range []struct {
		format string
		fields map[string]any
		want   string
	}{
		{bundle.FormatHashes, map[string]any{"sha256": hashA}, "[]interface {}[" + hashA + "]"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA, "sha256Previous": hashB, "value": 5}, "[]interface {}[" + hashA + " " + hashB + "]"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA, "sha256Previous": nil}, "[]interface {}[" + hashA + "]"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA, "sha256Previous": ""}, "[]interface {}[" + hashA + "]"},
		{bundle.FormatHashes, map[string]any{"sha256Previous": hashA}, at + "sha256 is missing"},
		{bundle.FormatHashes, map[string]any{"sha256": nil}, at + "sha256 is missing"},
		{bundle.FormatHashes, map[string]any{"sha256": ""}, at + "sha256 is missing"},
		{bundle.FormatHashes, map[string]any{"sha256": []any{hashA}}, at + "sha256 is no text"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA, "sha256Previous": 1}, at + "sha256Previous is no text"},
		{bundle.FormatHashes, map[string]any{"sha256": upper}, at + "sha256 is not 64 characters 0-9 and a-f"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA + "\n"}, at + "sha256 is not 64 characters 0-9 and a-f"},
		{bundle.FormatHashes, map[string]any{"sha256": hashA, "sha256Previous": hashB[1:]}, at + "sha256Previous is not 64 characters 0-9 and a-f"},
		{bundle.FormatString, map[string]any{"value": " a\nb "}, "string a\nb "},
		{bundle.FormatString, map[string]any{"value": ""}, at + "value is missing"},
		{bundle.FormatString, map[string]any{"value": 1}, at + "value is no text"},
		{bundle.FormatString, map[string]any{"sha256": hashA}, at + "value is missing"},
		{bundle.FormatCertificate, map[string]any{"privateKey": "x"}, at + "certificate is missing"},
		{bundle.FormatPrivateKey, map[string]any{"certificate": "x"}, at + "privateKey is missing"},
		{"another", map[string]any{"value": "x"}, at + "this agent does not know its format"},
	} {
		content, end, f := of(t, tt.fields).Of(bundle.Credential{Path: "a", Format: tt.format})
		got := fmt.Sprintf("%T%v", content, content)
		if f != nil {
			got = f.Text
			if f.Missing || content != nil {
				t.Errorf("%s %v: %+v, %v", tt.format, tt.fields, f, content)
			}
		}
		if got != tt.want || !end.IsZero() {
			t.Errorf("%s %v: got %q, want %q", tt.format, tt.fields, got, tt.want)
		}
	}
	// Whatever is wrong, the text does not hold the value.
	for _, format := range []string{bundle.FormatHashes, bundle.FormatString, bundle.FormatCertificate, bundle.FormatPrivateKey} {
		for _, v := range []any{"hidden", []string{"hidden"}, map[string]any{"hidden": "hidden"}} {
			_, _, f := of(t, map[string]any{"sha256": v, "certificate": v, "privateKey": v}).Of(bundle.Credential{Path: "a", Format: format})
			if f == nil || strings.Contains(f.Text, "hidden") {
				t.Errorf("%s: %v", format, f)
			}
		}
	}
	if _, _, f := (Values{}).Of(client("b")); f == nil || !f.Missing || f.Error() != `the value at "b" is missing` {
		t.Errorf("got %v", f)
	}
	if _, _, f := (Values{}).Of(pinned("b", 7)); f == nil || f.Text != `the version 7 of the value at "b" is missing` {
		t.Errorf("got %v", f)
	}
}

// issue returns a certificate for a key, and changes it before.
func issue(t *testing.T, public any, change func(*x509.Certificate)) string {
	t.Helper()
	ca, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC), KeyUsage: x509.KeyUsageDigitalSignature}
	if change != nil {
		change(c)
	}
	der, err := x509.CreateCertificate(rand.Reader, c, &x509.Certificate{SerialNumber: big.NewInt(2)}, public, ca)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func pemOf(t *testing.T, kind string, der []byte, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

func pkcs8(t *testing.T, key any) string {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	return pemOf(t, "PRIVATE KEY", der, err)
}

func TestCertificates(t *testing.T) {
	curve := func(c elliptic.Curve) *ecdsa.PrivateKey {
		key, err := ecdsa.GenerateKey(c, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	long, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GODEBUG", "rsa1024min=0")
	short, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	_, edwards, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p256, p384, p521, p224 := curve(elliptic.P256()), curve(elliptic.P384()), curve(elliptic.P521()), curve(elliptic.P224())
	public := func(k crypto.Signer) any { return k.Public() }
	agreement := func(c *x509.Certificate) { c.KeyUsage = x509.KeyUsageKeyAgreement }
	silent := func(c *x509.Certificate) { c.KeyUsage = 0 }
	strange := func(c *x509.Certificate) { // the extension is there and names nothing
		c.KeyUsage, c.ExtraExtensions = 0, []pkix.Extension{{Id: keyUsage, Critical: true, Value: []byte{3, 2, 7, 0}}}
	}
	sec1, sec1Err := x509.MarshalECPrivateKey(p256)
	leaf, second := issue(t, public(p256), nil), issue(t, public(p384), nil)
	const at = `the value at "a" is malformed: `
	const noPair = at + "privateKey is no key in PEM without a password, or it does not belong to the first certificate"
	const noChain = at + "certificate must hold certificates in PEM, and it holds "
	for name, tt := range map[string]struct {
		certificate, key string
		// want is "" for a pair that is good.
		want string
	}{
		"P-256":                 {leaf, pkcs8(t, p256), ""},
		"P-384":                 {second, pkcs8(t, p384), ""},
		"P-521":                 {issue(t, public(p521), nil), pkcs8(t, p521), ""},
		"RSA":                   {issue(t, public(long), nil), pkcs8(t, long), ""},
		"RSA for encryption":    {issue(t, public(long), agreement), pkcs8(t, long), ""},
		"Ed25519":               {issue(t, public(edwards), nil), pkcs8(t, edwards), ""},
		"a chain":               {"text\n" + leaf + "text\n" + second, "text\n" + pkcs8(t, p256), ""},
		"SEC 1":                 {leaf, pemOf(t, "EC PRIVATE KEY", sec1, sec1Err), ""},
		"PKCS 1":                {issue(t, public(long), nil), pemOf(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(long), nil), ""},
		"PKCS 1, another block": {issue(t, public(long), nil), pemOf(t, "PRIVATE KEY", x509.MarshalPKCS1PrivateKey(long), nil), ""},
		"no key usage":          {issue(t, public(p256), silent), pkcs8(t, p256), ""},
		"for key agreement":     {issue(t, public(p256), agreement), pkcs8(t, p256), at + "the key usage of the certificate lacks digitalSignature"},
		"P-224":                 {issue(t, public(p224), nil), pkcs8(t, p224), at + "the curve of the certificate is not P-256, P-384 or P-521"},
		"a short key":           {issue(t, public(short), nil), pkcs8(t, short), at + "the RSA key of the certificate has less than 2048 bits"},
		"another key":           {leaf, pkcs8(t, p384), noPair},
		"the leaf at the end":   {second + leaf, pkcs8(t, p256), noPair},
		"a password":            {leaf, pemOf(t, "ENCRYPTED PRIVATE KEY", []byte("x"), nil), noPair},
		"no PEM":                {leaf, "x", noPair},
		"the key is a request":  {leaf, leaf, noPair},
		"a use of its own":      {issue(t, public(p256), strange), pkcs8(t, p256), at + "the key usage of the certificate lacks digitalSignature"},
		"no certificate":        {"x", pkcs8(t, p256), noChain + "no PEM block"},
		"a key in the chain":    {leaf + pkcs8(t, p256), pkcs8(t, p256), noChain + "a PEM block of another type than CERTIFICATE"},
		"half a certificate":    {leaf[:len(leaf)/2], pkcs8(t, p256), noChain + "a PEM block that does not start, does not end or cannot be read"},
		"a broken certificate":  {leaf + pemOf(t, "CERTIFICATE", []byte("x"), nil), pkcs8(t, p256), noChain + "a certificate that cannot be parsed"},
		"with header lines":     {strings.Replace(leaf, "-----\n", "-----\nA: b\n\n", 1), pkcs8(t, p256), noChain + "a certificate with header lines"},
	} {
		v := of(t, map[string]any{"certificate": tt.certificate, "privateKey": tt.key})
		chain, end, f := v.Of(bundle.Credential{Path: "a", Format: bundle.FormatCertificate})
		key, keyEnd, f2 := v.Of(bundle.Credential{Path: "a", Format: bundle.FormatPrivateKey})
		if tt.want != "" {
			if f == nil || f2 == nil || f.Text != tt.want || f2.Text != tt.want {
				t.Errorf("%s: got %v and %v, want %s", name, f, f2, tt.want)
			}
			continue
		}
		if f != nil || f2 != nil {
			t.Errorf("%s: %v, %v", name, f, f2)
			continue
		}
		if !end.Equal(time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)) || !keyEnd.IsZero() {
			t.Errorf("%s: ends at %s and %s", name, end, keyEnd)
		}
		if strings.Contains(chain.(string), "text") || !strings.HasPrefix(key.(string), "-----BEGIN PRIVATE KEY-----\n") || strings.Contains(key.(string), "text") {
			t.Errorf("%s: got %s%s", name, chain, key)
		}
		if strings.Count(chain.(string), "BEGIN CERTIFICATE") != strings.Count(tt.certificate, "BEGIN CERTIFICATE") {
			t.Errorf("%s: the chain has another length", name)
		}
		if _, err := tls.X509KeyPair([]byte(chain.(string)), []byte(key.(string))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := refused(&x509.Certificate{PublicKey: "x"}); got != "the certificate has a key of a kind that Envoy does not take" {
		t.Error(got)
	}
}
