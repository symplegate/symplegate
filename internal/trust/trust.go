// Package trust holds the checks of an environment's trust configuration
// that need no index (spec 001, Trust; spec 007): whether a public key is
// one an agent can verify with, and whether a subject regexp is anchored.
// It uses only the standard library; gwr has no Sigstore library.
package trust

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"regexp"
	"regexp/syntax"
	"strings"
)

// KeyProblem is what is wrong with a public key, None if nothing is.
type KeyProblem int

const (
	// None means the key is valid.
	None KeyProblem = iota
	// NotOneBlock is a value that is not one PEM block of type PUBLIC KEY
	// with nothing but whitespace around it and no header lines.
	NotOneBlock
	// KeyType is a block that holds no ECDSA P-256 or P-384, Ed25519 or
	// RSA key, or no key that can be parsed.
	KeyType
	// RSASize is an RSA key whose modulus has fewer than 2048 bits.
	RSASize
	// RSAUnusable is an RSA key that Go's crypto/rsa verifies with no
	// signature: an even modulus, or an exponent that is even or outside
	// 3 to 2³¹−1.
	RSAUnusable
	// Ed25519Point is an Ed25519 key that is not the canonical encoding of
	// a point on the curve, or one of small order (as sigstore checks).
	Ed25519Point
)

// space is what may stand before and after the PEM block.
const space = " \t\r\n"

// CheckPublicKey checks a signer's publicKey (spec 001, Trust).
func CheckPublicKey(s string) KeyProblem {
	t := strings.Trim(s, space)
	if strings.Count(t, "-----BEGIN") != 1 || !strings.HasPrefix(t, "-----BEGIN PUBLIC KEY-----") {
		return NotOneBlock
	}
	b, rest := pem.Decode([]byte(t))
	if b == nil || b.Type != "PUBLIC KEY" || len(b.Headers) > 0 || len(bytes.Trim(rest, space)) > 0 {
		return NotOneBlock
	}
	key, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return KeyType // the key may be a typed nil, so it is not looked at
	}
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return KeyType
		}
	case ed25519.PublicKey:
		if !ed25519Valid(k) {
			return Ed25519Point
		}
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return RSASize
		}
		if k.N.Bit(0) == 0 || k.E < 3 || k.E%2 == 0 || k.E > 1<<31-1 {
			return RSAUnusable
		}
	default:
		return KeyType
	}
	return None
}

// The field of Ed25519 and its curve -x² + y² = 1 + d·x²·y² (RFC 8032).
var (
	fieldP = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	curveD = func() *big.Int {
		d := new(big.Int).ModInverse(big.NewInt(121666), fieldP)
		d.Mul(d, big.NewInt(-121665))
		return d.Mod(d, fieldP)
	}()
)

// ed25519Valid reports whether a key is the canonical encoding of a point
// on the curve whose order is not a divisor of the cofactor 8: decoded as
// RFC 8032, section 5.1.3, says, with y below p, and multiplied by 8, which
// must not give the neutral point. A point with x = 0 is (0, 1) or (0, -1),
// of small order, so a sign bit on x = 0 needs no check of its own.
func ed25519Valid(k ed25519.PublicKey) bool {
	if len(k) != ed25519.PublicKeySize {
		return false
	}
	le := bytes.Clone(k)
	sign := le[31] >> 7
	le[31] &= 0x7f
	for i, j := 0, len(le)-1; i < j; i, j = i+1, j-1 {
		le[i], le[j] = le[j], le[i]
	}
	y := new(big.Int).SetBytes(le)
	if y.Cmp(fieldP) >= 0 {
		return false
	}
	yy := mod(new(big.Int).Mul(y, y))
	u := mod(new(big.Int).Sub(yy, big.NewInt(1)))
	v := mod(new(big.Int).Add(new(big.Int).Mul(curveD, yy), big.NewInt(1)))
	xx := mod(new(big.Int).Mul(u, new(big.Int).ModInverse(v, fieldP)))
	x := new(big.Int).ModSqrt(xx, fieldP)
	if x == nil {
		return false // not on the curve
	}
	if x.Bit(0) != uint(sign) {
		x.Sub(fieldP, x)
	}
	px, py := x, y
	for range 3 {
		px, py = add(px, py, px, py)
	}
	return px.Sign() != 0 || py.Cmp(big.NewInt(1)) != 0
}

// add adds two points of the curve. The formula is complete for Ed25519,
// so it holds for doubling and the neutral point too.
func add(x1, y1, x2, y2 *big.Int) (*big.Int, *big.Int) {
	xy := mod(new(big.Int).Mul(new(big.Int).Mul(x1, x2), new(big.Int).Mul(y1, y2)))
	dxy := mod(new(big.Int).Mul(curveD, xy))
	nx := mod(new(big.Int).Add(new(big.Int).Mul(x1, y2), new(big.Int).Mul(y1, x2)))
	ny := mod(new(big.Int).Add(new(big.Int).Mul(y1, y2), new(big.Int).Mul(x1, x2)))
	dx := new(big.Int).ModInverse(mod(new(big.Int).Add(big.NewInt(1), dxy)), fieldP)
	dy := new(big.Int).ModInverse(mod(new(big.Int).Sub(big.NewInt(1), dxy)), fieldP)
	return mod(nx.Mul(nx, dx)), mod(ny.Mul(ny, dy))
}

func mod(n *big.Int) *big.Int { return n.Mod(n, fieldP) }

// RegexpProblem is what is wrong with a subjectRegexp, RegexpOK if
// nothing is.
type RegexpProblem int

const (
	// RegexpOK means the regexp is valid.
	RegexpOK RegexpProblem = iota
	// RegexpSyntax is a regexp that Go's regexp package does not compile.
	RegexpSyntax
	// RegexpAnchor is a regexp that does not start with ^ and end with an
	// unescaped $, or that is not anchored at both ends as parsed.
	RegexpAnchor
)

// CheckSubjectRegexp checks a keyless signer's subjectRegexp (spec 001,
// Trust): Go's regexp syntax, RE2 with Perl flags; written with ^ first
// and an unescaped $ last; and anchored as parsed, so that every
// alternative at the top level starts at the beginning of the text and
// ends at its end, which rules out ^a|b$, ^\Qa$ and ^(?m)a$.
func CheckSubjectRegexp(s string) RegexpProblem {
	if _, err := regexp.Compile(s); err != nil {
		return RegexpSyntax
	}
	// A $ that a backslash escapes, or that \Q quotes, is a literal, so the
	// parsed check refuses it.
	if !strings.HasPrefix(s, "^") || !strings.HasSuffix(s, "$") {
		return RegexpAnchor
	}
	re, err := syntax.Parse(s, syntax.Perl)
	if err != nil {
		return RegexpSyntax
	}
	re = re.Simplify()
	if !anchored(re, true) || !anchored(re, false) {
		return RegexpAnchor
	}
	return RegexpOK
}

// anchored reports whether every match of re starts at the beginning of
// the text (start) or ends at its end (not start). Simplify has turned a
// repetition with a minimum into a concatenation and a +, so ^+ and ^{1,}
// count; * and ? do not.
func anchored(re *syntax.Regexp, start bool) bool {
	switch re.Op {
	case syntax.OpBeginText:
		return start
	case syntax.OpEndText:
		return !start
	case syntax.OpCapture, syntax.OpPlus:
		return anchored(re.Sub[0], start)
	case syntax.OpConcat:
		if len(re.Sub) == 0 {
			return false
		}
		if start {
			return anchored(re.Sub[0], start)
		}
		return anchored(re.Sub[len(re.Sub)-1], start)
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if !anchored(sub, start) {
				return false
			}
		}
		return len(re.Sub) > 0
	}
	return false
}
