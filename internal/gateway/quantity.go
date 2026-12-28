// Package gateway reads the values of a Gateway: the local services that run
// in the pods of a bundle and what they need, quantities and versions (spec
// 011). It has no types of Kubernetes or Envoy, so that
// validate, render and workload render can share it.
package gateway

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// mebi is one MiB in bytes.
const mebi = 1 << 20

// Bytes returns a memory quantity as Plain gives it, a string such as 1Gi or
// a number, in bytes, rounded up; one above the largest int64 counts as
// that. It returns false for a value that is no quantity greater than 0.
func Bytes(v any) (int64, bool) { return scaled(v, 1) }

// Millicores returns a CPU quantity in thousandths of a CPU, rounded up, as
// Kubernetes rounds it; one above the largest int64 counts as that. It
// returns false for a value that is no quantity greater than 0.
func Millicores(v any) (int64, bool) { return scaled(v, 1000) }

// scaled returns a quantity times a factor, rounded up.
func scaled(v any, factor int64) (int64, bool) {
	r, ok := quantity(v)
	if !ok || r.Sign() <= 0 {
		return 0, false
	}
	r.Mul(r, new(big.Rat).SetInt64(factor))
	n := new(big.Int)
	if _, rest := n.QuoRem(r.Num(), r.Denom(), new(big.Int)); rest.Sign() > 0 {
		n.Add(n, big.NewInt(1))
	}
	if !n.IsInt64() {
		return math.MaxInt64, true
	}
	return n.Int64(), true
}

// quantity reads a Kubernetes quantity as an exact number.
func quantity(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(x), true
	case float64:
		r := new(big.Rat).SetFloat64(x)
		return r, r != nil
	case json.Number:
		return decimal(x.String())
	case string:
		return decimal(x)
	}
	return nil, false
}

// suffixes are the factors of a quantity's suffix.
var suffixes = map[string]*big.Rat{
	"n": pow(10, -9), "u": pow(10, -6), "m": pow(10, -3), "": pow(10, 0),
	"k": pow(10, 3), "M": pow(10, 6), "G": pow(10, 9), "T": pow(10, 12), "P": pow(10, 15), "E": pow(10, 18),
	"Ki": pow(2, 10), "Mi": pow(2, 20), "Gi": pow(2, 30), "Ti": pow(2, 40), "Pi": pow(2, 50), "Ei": pow(2, 60),
}

func pow(base, exp int64) *big.Rat {
	n := new(big.Int).Exp(big.NewInt(base), big.NewInt(max(exp, -exp)), nil)
	r := new(big.Rat).SetInt(n)
	if exp < 0 {
		r.Inv(r)
	}
	return r
}

// decimal reads digits with an optional point, followed by a suffix or an
// exponent, the forms that the schema allows.
func decimal(s string) (*big.Rat, bool) {
	end := strings.IndexFunc(s, func(c rune) bool { return c != '.' && (c < '0' || c > '9') })
	if end < 0 {
		end = len(s)
	}
	r, ok := new(big.Rat).SetString(s[:end])
	if !ok {
		return nil, false
	}
	if f, ok := suffixes[s[end:]]; ok {
		return r.Mul(r, f), true
	}
	if s[end] != 'e' && s[end] != 'E' {
		return nil, false
	}
	digits := s[end+1:]
	exp, err := strconv.ParseInt(digits, 10, 64)
	if err != nil && exp == 0 {
		return nil, false // no number; one out of range is the largest or smallest
	}
	// Beyond this limit the number is larger than every int64 or rounds up
	// to 1, whatever its digits are, so its exact value is not needed.
	limit := int64(len(s) + 100)
	return r.Mul(r, pow(10, min(max(exp, -limit), limit))), true
}
