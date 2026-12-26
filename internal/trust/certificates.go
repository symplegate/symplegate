package trust

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
)

// CertificatesProblem is what is wrong with a file of CA certificates.
type CertificatesProblem int

const (
	CertificatesOK CertificatesProblem = iota
	// CertificatesNone is a file without a PEM block.
	CertificatesNone
	// CertificatesBroken is a block that does not end or is not PEM.
	CertificatesBroken
	// CertificatesType is a block of another type, such as a private key.
	CertificatesType
	// CertificatesInvalid is a certificate that cannot be parsed or has
	// header lines, which Go's certificate pool passes over.
	CertificatesInvalid
)

// CheckCertificates checks a file of CA certificates (spec 011, Findings):
// one or more PEM blocks, each of type CERTIFICATE with one X.509
// certificate, and other text between them. Whether a certificate has
// expired or belongs to a CA is not checked.
func CheckCertificates(data []byte) CertificatesProblem {
	begin := []byte("-----BEGIN ")
	started := bytes.Count(data, begin)
	if started == 0 {
		return CertificatesNone
	}
	var blocks []*pem.Block
	for rest := data; ; {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			break
		}
		blocks = append(blocks, b)
	}
	// Decode passes over a block that is broken, so that it would not be
	// noticed.
	if len(blocks) != started {
		return CertificatesBroken
	}
	for _, b := range blocks {
		if b.Type != "CERTIFICATE" {
			return CertificatesType
		}
	}
	for _, b := range blocks {
		if _, err := x509.ParseCertificate(b.Bytes); err != nil || len(b.Headers) > 0 {
			return CertificatesInvalid
		}
	}
	return CertificatesOK
}
