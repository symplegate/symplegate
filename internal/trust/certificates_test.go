package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"math/big"
	"strings"
	"testing"
)

const caPEM = `-----BEGIN CERTIFICATE-----
MIIBWjCCAQGgAwIBAgIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDEwpFeGFtcGxl
IENBMB4XDTI2MDEwMTAwMDAwMFoXDTQ2MDEwMTAwMDAwMFowFTETMBEGA1UEAxMK
RXhhbXBsZSBDQTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABOzqYDzClU5zBX8j
rAc9jxhVRMKUQde203YeFSjKK9b9Z4wt/lZrPxU4JcAkXkL2WhgD72u3K6w1mGEL
ZgWNQGqjQjBAMA4GA1UdDwEB/wQEAwICBDAPBgNVHRMBAf8EBTADAQH/MB0GA1Ud
DgQWBBR+A2vUqGBdhRGOghYW3biyCaFpZDAKBggqhkjOPQQDAgNHADBEAiATvj6x
OKUKadMQgUq2LN9toAJ+iW06N6BShFUblA6gdwIgUjGKr3/MavIsQdC+JDfSdq0Y
OjfahFsE5lyIWEjubUs=
-----END CERTIFICATE-----
`

func TestCheckCertificates(t *testing.T) {
	const key = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n"
	tests := []struct {
		name string
		data string
		want CertificatesProblem
	}{
		{"one", caPEM, CertificatesOK},
		{"two with text around them", "# old\n" + caPEM + "\nnew\n" + caPEM + "end\n", CertificatesOK},
		{"line endings of Windows", strings.ReplaceAll(caPEM, "\n", "\r\n"), CertificatesOK},
		{"without a line break at the end", strings.TrimSpace(caPEM), CertificatesOK},
		{"empty", "", CertificatesNone},
		{"text", "no certificate\n", CertificatesNone},
		{"only an end", "-----END CERTIFICATE-----\n", CertificatesBroken},
		{"a private key whose first line is damaged", caPEM + key[1:], CertificatesBroken},
		{"a second certificate whose first line is damaged", caPEM + caPEM[1:], CertificatesBroken},
		{"a private key", key, CertificatesType},
		{"a private key after a certificate", caPEM + key, CertificatesType},
		{"a private key before a certificate", key + caPEM, CertificatesType},
		{"a certificate of another type name", strings.ReplaceAll(caPEM, "CERTIFICATE", "TRUSTED CERTIFICATE"), CertificatesType},
		{"a block that does not end", strings.Replace(caPEM, "-----END CERTIFICATE-----\n", "", 1), CertificatesBroken},
		{"a block that does not end before another", strings.Replace(caPEM, "-----END CERTIFICATE-----\n", "", 1) + caPEM, CertificatesBroken},
		{"a key that does not end after a certificate", caPEM + "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n", CertificatesBroken},
		{"no base64", "-----BEGIN CERTIFICATE-----\n!!!!\n-----END CERTIFICATE-----\n", CertificatesBroken},
		{"another end", strings.Replace(caPEM, "END CERTIFICATE", "END KEY", 1), CertificatesBroken},
		{"indented", "  " + strings.ReplaceAll(caPEM, "\n", "\n  "), CertificatesBroken},
		{"no X.509", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", CertificatesInvalid},
		{"an empty block", "-----BEGIN CERTIFICATE-----\n-----END CERTIFICATE-----\n", CertificatesInvalid},
		{"the second no X.509", caPEM + "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", CertificatesInvalid},
		{"with header lines", strings.Replace(caPEM, "-----\n", "-----\nPassword: secret\n\n", 1), CertificatesHeaders},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckCertificates([]byte(tt.data)); got != tt.want {
				t.Errorf("CheckCertificates = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCertificates(t *testing.T) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1)}
	other, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	first := block("CERTIFICATE", other)
	for name, data := range map[string]string{
		"only blocks":           first + caPEM,
		"text around them":      "old ${gwr:credential:x}\n" + first + "\nnew\n" + caPEM + "end\n",
		"line endings":          strings.ReplaceAll(first+caPEM, "\n", "\r\n"),
		"no line break at end":  strings.TrimSpace(first + caPEM),
		"lines of other widths": strings.Replace(first, first[28:92], first[28:60]+"\n"+first[60:92], 1) + caPEM,
	} {
		if CheckCertificates([]byte(data)) != CertificatesOK {
			t.Fatalf("%s: no certificates in\n%s", name, data)
		}
		if got := Certificates([]byte(data)); got != first+caPEM {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, first+caPEM)
		}
	}
}
