// Package trust holds the checks of an environment's trust configuration
// that need no index (spec 001, Trust; spec 007): whether a public key is
// one an agent can verify with, whether a subject regexp is anchored, and
// which classes of artifacts this release verifies.
// It uses only the standard library; spg has no Sigstore library.
package trust

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"regexp"
	"regexp/syntax"
	"slices"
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
	// KeyType is a block that holds no ECDSA P-256 or P-384 key and no RSA
	// key, or no key that can be parsed. An Ed25519 key is one: cosign
	// cannot verify what it signs with it (spec 007, What cosign writes).
	KeyType
	// RSASize is an RSA key whose modulus has fewer than 2048 bits.
	RSASize
	// RSAUnusable is an RSA key that Go's crypto/rsa verifies with no
	// signature: an even modulus, or an exponent that is even or outside
	// 3 to 2³¹−1.
	RSAUnusable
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

// verified are the classes of artifacts that a component of this release
// verifies (spec 007, Who reads a class). Whatever builds the reader of
// another class adds it here.
var verified = []string{"bundle"}

// Verified reports whether a component of this release verifies the
// artifacts of a class.
func Verified(class string) bool { return slices.Contains(verified, class) }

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
