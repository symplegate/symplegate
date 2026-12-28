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
	// CertificatesBroken is a block that does not start, does not end or is
	// not PEM.
	CertificatesBroken
	// CertificatesType is a block of another type, such as a private key.
	CertificatesType
	// CertificatesInvalid is a certificate that cannot be parsed.
	CertificatesInvalid
	// CertificatesHeaders is a certificate with header lines, which Go's
	// certificate pool passes over.
	CertificatesHeaders
)

// String says what is wrong. It quotes nothing of the file.
func (p CertificatesProblem) String() string {
	return [...]string{
		CertificatesOK:      "it holds certificates",
		CertificatesNone:    "it holds no PEM block",
		CertificatesBroken:  "it holds a PEM block that does not start, does not end or cannot be read",
		CertificatesType:    "it holds a PEM block of another type than CERTIFICATE",
		CertificatesInvalid: "it holds a certificate that cannot be parsed",
		CertificatesHeaders: "it holds a certificate with header lines",
	}[p]
}

// CheckCertificates checks a file of CA certificates (spec 011, Findings):
// one or more PEM blocks, each of type CERTIFICATE with one X.509
// certificate, and other text between them. Whether a certificate has
// expired or belongs to a CA is not checked.
func CheckCertificates(data []byte) CertificatesProblem {
	started, ended := bytes.Count(data, []byte("-----BEGIN ")), bytes.Count(data, []byte("-----END "))
	if started+ended == 0 {
		return CertificatesNone
	}
	blocks := pemBlocks(data)
	// Decode passes over a block that is broken, so that it would not be
	// noticed, nor would a private key whose first line is damaged.
	if len(blocks) != started || len(blocks) != ended {
		return CertificatesBroken
	}
	for _, b := range blocks {
		if b.Type != "CERTIFICATE" {
			return CertificatesType
		}
	}
	for _, b := range blocks {
		if _, err := x509.ParseCertificate(b.Bytes); err != nil {
			return CertificatesInvalid
		}
		if len(b.Headers) > 0 {
			return CertificatesHeaders
		}
	}
	return CertificatesOK
}

// Certificates returns the certificates of a file for which CheckCertificates
// returns CertificatesOK, each as a PEM block, without the text between them
// (spec 003, Clusters).
func Certificates(data []byte) string {
	var out []byte
	for _, b := range pemBlocks(data) {
		out = append(out, pem.EncodeToMemory(b)...)
	}
	return string(out)
}

func pemBlocks(data []byte) []*pem.Block {
	var out []*pem.Block
	for {
		b, rest := pem.Decode(data)
		if b == nil {
			return out
		}
		out, data = append(out, b), rest
	}
}
