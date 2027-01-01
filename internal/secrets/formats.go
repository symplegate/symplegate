package secrets

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/trust"
)

// Fault is a credential without a usable value.
type Fault struct {
	// Missing says that there is none, not that it is malformed.
	Missing bool
	Text    string
}

func (f *Fault) Error() string { return f.Text }

// Of returns what stands in the place of the placeholder of a credential, a
// string or a list of strings. For a certificate it also returns when that ends.
func (v Values) Of(c bundle.Credential) (content any, end time.Time, f *Fault) {
	x, ok := v[keyOf(c)]
	at := fmt.Sprintf("the value at %q", c.Path)
	if c.Version != nil {
		at = fmt.Sprintf("the version %d of the value at %q", *c.Version, c.Path)
	}
	bad := func(text string) (any, time.Time, *Fault) {
		return nil, time.Time{}, &Fault{Text: at + " is malformed: " + text}
	}
	switch {
	case !ok || x.missing:
		return nil, time.Time{}, &Fault{Missing: true, Text: at + " is missing"}
	case x.wrong != "":
		return bad(x.wrong)
	}
	var wrong string
	switch c.Format {
	case bundle.FormatHashes:
		content, wrong = x.hashes()
	case bundle.FormatString:
		content, wrong = x.required("value")
	case bundle.FormatCertificate, bundle.FormatPrivateKey:
		var p pair
		if p, wrong = x.pair(); c.Format == bundle.FormatCertificate {
			content, end = p.chain, p.end
		} else {
			content = p.key
		}
	default:
		wrong = "this agent does not know its format"
	}
	if wrong != "" {
		return bad(wrong)
	}
	return content, end, nil
}

// text returns the text of a field, "" if there is none.
func (x value) text(name string) (text, wrong string) {
	raw := x.fields[name]
	if raw == nil || raw.Kind() == 'n' {
		return "", ""
	}
	if json.Unmarshal(raw, &text) != nil {
		return "", name + " is no text"
	}
	return text, ""
}

func (x value) required(name string) (text, wrong string) {
	text, wrong = x.text(name)
	if text == "" && wrong == "" {
		wrong = name + " is missing"
	}
	return text, wrong
}

var hash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (x value) hashes() (list []any, wrong string) {
	now, wrong := x.required("sha256")
	if wrong != "" {
		return nil, wrong
	}
	before, wrong := x.text("sha256Previous")
	if wrong != "" {
		return nil, wrong
	}
	for i, h := range []string{now, before} {
		if h != "" && !hash.MatchString(h) {
			return nil, []string{"sha256", "sha256Previous"}[i] + " is not 64 characters 0-9 and a-f"
		}
		if h != "" {
			list = append(list, h)
		}
	}
	return list, ""
}

// pair is a certificate with its key in the form in which Envoy takes them.
type pair struct {
	chain, key string
	end        time.Time
}

func (x value) pair() (p pair, wrong string) {
	chain, wrong := x.required("certificate")
	if wrong != "" {
		return p, wrong
	}
	key, wrong := x.required("privateKey")
	if wrong != "" {
		return p, wrong
	}
	if problem := trust.CheckCertificates([]byte(chain)); problem != trust.CertificatesOK {
		return p, "certificate must hold certificates in PEM, and " + problem.String()
	}
	p.chain = trust.Certificates([]byte(chain))
	both, err := tls.X509KeyPair([]byte(p.chain), []byte(key))
	if err != nil {
		return pair{}, "privateKey is no key in PEM without a password, or it does not belong to the first certificate"
	}
	if text := refused(both.Leaf); text != "" {
		return pair{}, text
	}
	der, err := x509.MarshalPKCS8PrivateKey(both.PrivateKey)
	if err != nil {
		return pair{}, "privateKey has a kind that cannot be written"
	}
	p.key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	p.end = both.Leaf.NotAfter
	return p, ""
}

// keyUsage is the extension that says what a key is for.
var keyUsage = asn1.ObjectIdentifier{2, 5, 29, 15}

// refused says why Envoy does not take a certificate of its own, "" if it does.
func refused(c *x509.Certificate) string {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return "the RSA key of the certificate has less than 2048 bits"
		}
		return ""
	case ed25519.PublicKey:
		return ""
	case *ecdsa.PublicKey:
		if !slices.Contains([]elliptic.Curve{elliptic.P256(), elliptic.P384(), elliptic.P521()}, k.Curve) {
			return "the curve of the certificate is not P-256, P-384 or P-521"
		}
		stated := slices.ContainsFunc(c.Extensions, func(e pkix.Extension) bool { return e.Id.Equal(keyUsage) })
		if stated && c.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
			return "the key usage of the certificate lacks digitalSignature"
		}
		return ""
	}
	return "the certificate has a key of a kind that Envoy does not take"
}
