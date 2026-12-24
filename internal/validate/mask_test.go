package validate

import (
	"testing"

	"github.com/andreaseri/gatewright/internal/finding"
)

// TestMaskTakesTheLongerPathOverTheNodesOwn checks that a message starting
// with a path below the node a finding is at keeps the masked form of that
// longer path: the node's own, shorter form would leave the rest of the
// path, a key below a credential, in the message.
func TestMaskTakesTheLongerPathOverTheNodesOwn(t *testing.T) {
	at := func(line, column int) finding.Position {
		return finding.Position{File: "g.yaml", Line: line, Column: column}
	}
	idx := maskIndex{
		starts: map[string][]finding.Position{"g.yaml": {at(1, 1)}},
		docs: map[finding.Position][]maskedPath{at(1, 1): {
			{"c.k.s.t", "c.k.<key>.<key>"},
			{"c.k.s", "c.k.<key>"},
		}},
		recorded: map[finding.Position]map[string]bool{at(1, 1): {"c.k.s.t": true, "c.k.s": true}},
		at: map[finding.Position][]maskedPath{
			at(5, 3): {{"c.k.s", "c.k.<key>"}},
			at(6, 5): {{"c.k.s.t", "c.k.<key>.<key>"}},
		},
	}
	f := mask(finding.Finding{Position: at(5, 3), Message: "c.k.s.t: must be a string"}, idx)
	if want := "c.k.<key>.<key>: must be a string"; f.Message != want {
		t.Errorf("got %q, want %q", f.Message, want)
	}
}

// TestHidesMore checks which of two masked forms of one path is kept: the
// one that starts to mask first, since everything after that is masked,
// then the one that shows fewer characters, then the one that sorts first,
// so that the output does not depend on the order of a map.
func TestHidesMore(t *testing.T) {
	for _, c := range []struct{ name, more, less string }{
		{"an earlier start, although it shows more", "a.<key>.<key>.<key>.<key>", "a.b.<key>"},
		{"the same start, fewer shown", "a.<key>", "a.<key>[0]"},
		{"a tie", "a.<key>.<key>[0]", "a.<key>[0].<key>"},
	} {
		if !hidesMore(c.more, c.less) || hidesMore(c.less, c.more) {
			t.Errorf("%s: hidesMore(%q, %q) = %v, hidesMore(%q, %q) = %v, want true, false", c.name, c.more, c.less, hidesMore(c.more, c.less), c.less, c.more, hidesMore(c.less, c.more))
		}
	}
	if hidesMore("a.<key>", "a.<key>") {
		t.Error("a form hides more than itself")
	}
}
