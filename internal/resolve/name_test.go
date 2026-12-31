package resolve

import (
	"slices"
	"testing"
)

// TestSay checks the reasons of a text: in the order of the names, each
// once, with single spaces, and none for a name without one (spec 002,
// Reporting, Reasons).
func TestSay(t *testing.T) {
	a := Name{text: "binding a", reason: "Keep\tbodies\n  out"}
	b := Name{text: "exemption b", reason: "Incident INC-4711"}
	same := Name{text: "binding c", reason: "Keep bodies out"}
	blank := Name{text: "binding d", reason: " \n "}
	for _, tt := range []struct {
		name    string
		got     Said
		text    string
		reasons []string
	}{
		{"none", Say("%s: no name", "x"), "x: no name", nil},
		{"unnamed", Say("%s sets it", unnamed("an API")), "an API sets it", nil},
		{"order of the arguments", Say("%s and %s", b, a), "exemption b and binding a", []string{"Incident INC-4711", "Keep bodies out"}},
		{"an equal reason once", Say("%s, %s", a, same), "binding a, binding c", []string{"Keep bodies out"}},
		{"a blank reason", Say("%s", blank), "binding d", nil},
		{"a said text", Say("%s: %s", "x", Say("%s requires it", b)), "x: exemption b requires it", []string{"Incident INC-4711"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got.Text != tt.text || !slices.Equal(tt.got.Reasons, tt.reasons) {
				t.Errorf("got %q %q, want %q %q", tt.got.Text, tt.got.Reasons, tt.text, tt.reasons)
			}
		})
	}
}
