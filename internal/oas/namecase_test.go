package oas

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Folding makes no letter more than three times shorter: the Kelvin sign
// of 3 bytes becomes K, and no letter of 4 bytes folds to one of 1. So
// nameCase can skip a name more than three times as long as the longest
// folded name it declares (maxFoldShrink).
func TestFoldShrinks(t *testing.T) {
	most := 0.0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(r)
		f := appendFold(nil, s)
		if len(s) > maxFoldShrink*len(f) {
			t.Fatalf("%U folds from %d to %d bytes", r, len(s), len(f))
		}
		most = max(most, float64(len(s))/float64(len(f)))
	}
	if most != maxFoldShrink {
		t.Errorf("folding shrinks a letter at most %v times, want %d", most, maxFoldShrink)
	}
	// A byte that is no UTF-8 folds to U+FFFD, which is longer.
	if f := appendFold(nil, "\xff"); len(f) < 1 {
		t.Errorf("an invalid byte folds to %q", f)
	}
}

// nameCase finds a name that folds to a declared one also at three times
// its length, and neither hashes nor folds a longer name: a body of one
// long name costs no copy of it (spec 010, Memory).
func TestNameCaseLongNames(t *testing.T) {
	e := newNameCase(1)
	e.declare("k")
	for _, c := range []struct {
		name string
		want bool
	}{
		{"k", false},
		{"K", true},
		{"\u212a", true}, // the Kelvin sign, 3 bytes
		{"kk", false},
		{strings.Repeat("\u212a", 2), false},
	} {
		if got := e.clash(map[string]any{c.name: 0.0}); got != c.want {
			t.Errorf("%q against k: %v, want %v", c.name, got, c.want)
		}
	}
	long := map[string]any{strings.Repeat("a", 1<<16): 0.0}
	if n := testing.AllocsPerRun(10, func() { e.clash(long) }); n != 0 {
		t.Errorf("a name of 64 KiB: %v allocations, want none", n)
	}
}
