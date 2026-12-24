package trust

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
)

func der(t *testing.T, key any) []byte {
	t.Helper()
	b, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func block(typ string, b []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}))
}

func ecKey(t *testing.T, c elliptic.Curve) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(c, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return block("PUBLIC KEY", der(t, &k.PublicKey))
}

// rsaKey builds an RSA public key with a modulus of the given bit length,
// odd unless even, and the exponent e. Its modulus needs no factors for
// these checks.
func rsaKey(t *testing.T, bits int, even bool, e int) string {
	t.Helper()
	n := new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
	n.Add(n, big.NewInt(12345))
	if even {
		n.Add(n, big.NewInt(1))
	}
	return block("PUBLIC KEY", der(t, &rsa.PublicKey{N: n, E: e}))
}

func edKey(t *testing.T, b []byte) string {
	t.Helper()
	return block("PUBLIC KEY", der(t, ed25519.PublicKey(b)))
}

func TestCheckPublicKey(t *testing.T) {
	ed, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	valid := edKey(t, ed)
	x25519, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(valid, "-----BEGIN PUBLIC KEY-----\n"), "-----END PUBLIC KEY-----\n")
	tests := []struct {
		name string
		key  string
		want KeyProblem
	}{
		{"P-256", ecKey(t, elliptic.P256()), None},
		{"P-384", ecKey(t, elliptic.P384()), None},
		{"Ed25519", valid, None},
		{"RSA 2048", rsaKey(t, 2048, false, 65537), None},
		{"RSA 4096 with exponent 3", rsaKey(t, 4096, false, 3), None},
		{"RSA exponent 2^31-1", rsaKey(t, 2048, false, 1<<31-1), None},
		{"whitespace around the block", " \n\t" + valid + "\n\n", None},
		{"CRLF line ends", strings.ReplaceAll(valid, "\n", "\r\n"), None},
		{"no final line break", strings.TrimSuffix(valid, "\n"), None},

		{"empty", "", NotOneBlock},
		{"no PEM", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA", NotOneBlock},
		{"text before the block", "# prod key 2026\n" + valid, NotOneBlock},
		{"text after the block", valid + "rotated 2026\n", NotOneBlock},
		{"header line", "-----BEGIN PUBLIC KEY-----\nComment: prod\n\n" + body + "-----END PUBLIC KEY-----\n", NotOneBlock},
		{"two blocks", valid + valid, NotOneBlock},
		{"a private key after the block", valid + block("EC PRIVATE KEY", []byte("secret")), NotOneBlock},
		{"PKCS#1 RSA PUBLIC KEY", block("RSA PUBLIC KEY", []byte{0x30, 0}), NotOneBlock},
		{"lower-case type", strings.ReplaceAll(valid, "PUBLIC KEY", "public key"), NotOneBlock},
		{"CERTIFICATE", block("CERTIFICATE", []byte{0x30, 0}), NotOneBlock},
		{"folded into one line", strings.ReplaceAll(valid, "\n", " "), NotOneBlock},
		{"bad base64", "-----BEGIN PUBLIC KEY-----\n!!!!\n-----END PUBLIC KEY-----\n", NotOneBlock},
		{"mismatched END", strings.Replace(valid, "END PUBLIC KEY", "END PRIVATE KEY", 1), NotOneBlock},
		{"a type with dashes after it", strings.ReplaceAll(valid, "PUBLIC KEY-----", "PUBLIC KEY----------"), NotOneBlock},
		{"a malformed block before a valid one", "-----BEGIN PUBLIC KEY-----\n!!!!\n-----END PUBLIC KEY-----\n" + valid, NotOneBlock},

		{"truncated DER", block("PUBLIC KEY", der(t, ed)[:20]), KeyType},
		{"P-224", ecKey(t, elliptic.P224()), KeyType},
		{"P-521", ecKey(t, elliptic.P521()), KeyType},
		{"X25519", block("PUBLIC KEY", der(t, x25519.PublicKey())), KeyType},

		{"RSA 2047", rsaKey(t, 2047, false, 65537), RSASize},
		{"RSA 1024", rsaKey(t, 1024, false, 65537), RSASize},
		{"RSA even modulus", rsaKey(t, 2048, true, 65537), RSAUnusable},
		{"RSA exponent 1", rsaKey(t, 2048, false, 1), RSAUnusable},
		{"RSA even exponent", rsaKey(t, 2048, false, 4), RSAUnusable},
		{"RSA exponent 2^31+1", rsaKey(t, 2048, false, 1<<31+1), RSAUnusable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckPublicKey(tt.key); got != tt.want {
				t.Errorf("CheckPublicKey = %d, want %d", got, tt.want)
			}
		})
	}
}

// The encodings of small-order points that libsodium 1.0.18 refused, in
// ge25519_has_small_order, whatever the sign bit: points of order 1, 2, 4
// and 8, and the non-canonical encodings p and p+1 of 0 and 1.
var smallOrder = []string{
	"0000000000000000000000000000000000000000000000000000000000000000",
	"0100000000000000000000000000000000000000000000000000000000000000",
	"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05",
	"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a",
	"ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
	"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
	"eeffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
}

func TestEd25519Points(t *testing.T) {
	for _, h := range smallOrder {
		b, err := hex.DecodeString(h)
		if err != nil {
			t.Fatal(err)
		}
		for _, sign := range []byte{0, 0x80} {
			k := append([]byte(nil), b...)
			k[31] |= sign
			if got := CheckPublicKey(edKey(t, k)); got != Ed25519Point {
				t.Errorf("%x: got %d, want Ed25519Point", k, got)
			}
		}
	}
	// y = 2 gives no point of the curve; such a key parses but never
	// verifies a signature.
	off := make([]byte, 32)
	off[0] = 2
	if got := CheckPublicKey(edKey(t, off)); got != Ed25519Point {
		t.Errorf("y = 2: got %d, want Ed25519Point", got)
	}
	// y + p encodes the same point as y, but not canonically; it fits in
	// 255 bits for y < 19.
	found := 0
	for y := range 19 {
		k := make([]byte, 32)
		k[0] = byte(y)
		if CheckPublicKey(edKey(t, k)) != None {
			continue
		}
		found++
		le := new(big.Int).Add(big.NewInt(int64(y)), fieldP).FillBytes(make([]byte, 32))
		for i, j := 0, 31; i < j; i, j = i+1, j-1 {
			le[i], le[j] = le[j], le[i]
		}
		if got := CheckPublicKey(edKey(t, le)); got != Ed25519Point {
			t.Errorf("y = %d + p: got %d, want Ed25519Point", y, got)
		}
	}
	if found == 0 {
		t.Error("no y below 19 gives a point of large order")
	}
	// Generated keys and their negations are of large order.
	for range 50 {
		k, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		neg := append([]byte(nil), k...)
		neg[31] ^= 0x80
		for _, key := range [][]byte{k, neg} {
			if got := CheckPublicKey(edKey(t, key)); got != None {
				t.Errorf("%x: got %d, want None", key, got)
			}
		}
	}
}

// The facts of the standard library that the checks rely on (plan.md,
// Library facts). If one changes, plan.md and the checks are reviewed.
func TestLibraryFacts(t *testing.T) {
	ed, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	valid := edKey(t, ed)

	// encoding/pem skips text before a block, skips a malformed block and
	// returns the next one, and accepts header lines.
	if b, _ := pem.Decode([]byte("# prod key\n" + valid)); b == nil {
		t.Error("pem.Decode refuses text before a block")
	}
	if b, rest := pem.Decode([]byte("-----BEGIN PUBLIC KEY-----\n!!!!\n-----END PUBLIC KEY-----\n" + valid)); b == nil || len(rest) > 0 {
		t.Error("pem.Decode does not skip a malformed block")
	}
	body := strings.TrimSuffix(strings.TrimPrefix(valid, "-----BEGIN PUBLIC KEY-----\n"), "-----END PUBLIC KEY-----\n")
	if b, _ := pem.Decode([]byte("-----BEGIN PUBLIC KEY-----\nComment: prod\n\n" + body + "-----END PUBLIC KEY-----\n")); b == nil || b.Headers["Comment"] != "prod" {
		t.Error("pem.Decode refuses header lines")
	}

	// crypto/rsa verifies with no key that CheckPublicKey reports as
	// RSAUnusable, whatever the signature.
	n := new(big.Int).Lsh(big.NewInt(1), 2047)
	for _, k := range []*rsa.PublicKey{
		{N: new(big.Int).Add(n, big.NewInt(2)), E: 65537},
		{N: new(big.Int).Add(n, big.NewInt(1)), E: 1},
		{N: new(big.Int).Add(n, big.NewInt(1)), E: 4},
		{N: new(big.Int).Add(n, big.NewInt(1)), E: 1<<31 + 1},
	} {
		if err := rsa.VerifyPKCS1v15(k, 0, make([]byte, 32), make([]byte, 256)); err == nil || !strings.Contains(err.Error(), "public") {
			t.Errorf("N even %v, E %d: crypto/rsa gives %v, want a refused key", k.N.Bit(0) == 0, k.E, err)
		}
	}

	// crypto/ed25519 accepts a forged signature for a small-order key.
	if !ed25519.Verify(make([]byte, 32), []byte("x"), make([]byte, 64)) {
		t.Error("crypto/ed25519 refuses a small-order key")
	}
}

// x509 parses an X25519 key into an *ecdh.PublicKey and P-521 and P-224
// keys into an *ecdsa.PublicKey without an error, so the type and curve
// are checked after parsing.
func TestX509ParsesKeysOutsideTheAllowedSet(t *testing.T) {
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.ParsePKIXPublicKey(der(t, x.PublicKey()))
	if _, ok := k.(*ecdh.PublicKey); err != nil || !ok {
		t.Errorf("X25519: got %T, %v; want *ecdh.PublicKey", k, err)
	}
	e, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err = x509.ParsePKIXPublicKey(der(t, &e.PublicKey))
	if _, ok := k.(*ecdsa.PublicKey); err != nil || !ok {
		t.Errorf("P-521: got %T, %v; want *ecdsa.PublicKey", k, err)
	}
}

func TestCheckSubjectRegexp(t *testing.T) {
	tests := []struct {
		re   string
		want RegexpProblem
	}{
		{`^a$`, RegexpOK},
		{`^$`, RegexpOK},
		{`^a\\$`, RegexpOK},
		{`^a[$]$`, RegexpOK},
		{`^a$|^b$`, RegexpOK},
		{`^ab$|^ac$`, RegexpOK},
		{`^(?:a|b)$`, RegexpOK},
		{`^(a|b)$`, RegexpOK},
		{`^(?:a|b$)$`, RegexpOK},
		{`^a$$`, RegexpOK},
		{`^(?i)a$`, RegexpOK},
		{`^\Qa$\E$`, RegexpOK},
		{`^.+$`, RegexpOK},
		{`^a{2}$`, RegexpOK},
		{`^+a$`, RegexpOK},
		{`^{1,}a$`, RegexpOK},
		{`^{2,}a$`, RegexpOK},
		{`^a$+$`, RegexpOK},
		{`^https://github\.com/org/repo/\.github/workflows/release\.yaml@refs/tags/v.+$`, RegexpOK},

		{``, RegexpAnchor},
		{`^`, RegexpAnchor},
		{`$`, RegexpAnchor},
		{`a$`, RegexpAnchor},
		{`^a`, RegexpAnchor},
		{`^a\$`, RegexpAnchor},
		{`^a\\\$`, RegexpAnchor},
		{`^[$]`, RegexpAnchor},
		{`(?i)^a$`, RegexpAnchor},
		{`\Aa\z`, RegexpAnchor},
		{`^(a$)`, RegexpAnchor},
		{`^a|b$`, RegexpAnchor},
		{`^a|^b$`, RegexpAnchor},
		{`^a$|b$`, RegexpAnchor},
		{`^\Qa$`, RegexpAnchor},
		{`^(?m)a$`, RegexpAnchor},
		{`^*a$`, RegexpAnchor},
		{`^?a$`, RegexpAnchor},
		{`^{0,}a$`, RegexpAnchor},
		{`^a$*`, RegexpAnchor},

		{`^a($`, RegexpSyntax},
		{`^a{1001}$`, RegexpSyntax},
		{`^(?=a)$`, RegexpSyntax},
		{`^\1$`, RegexpSyntax},
		{`^a++$`, RegexpSyntax},
		{`a(`, RegexpSyntax},
	}
	for _, tt := range tests {
		if got := CheckSubjectRegexp(tt.re); got != tt.want {
			t.Errorf("CheckSubjectRegexp(%q) = %d, want %d", tt.re, got, tt.want)
		}
	}
}
