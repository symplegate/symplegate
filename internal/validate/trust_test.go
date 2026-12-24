package validate

import (
	"maps"
	"slices"
	"testing"

	"github.com/andreaseri/gatewright/internal/source"
)

// Below an unknown key of trust or of a class, a string counts as a use
// of a signer only as an item of a list (spec 001, Trust, Classes).
func TestListedBelowUnknownKeys(t *testing.T) {
	for _, tt := range []struct {
		yaml string
		want []string
	}{
		{"verfy: { bundle: { signers: [a, 5, [b]] } }", []string{"a", "b"}},
		{"signer: [a, { name: b }]", []string{"a"}},
		{"signer: a", nil},
		{"verfy: { image: { signers: a, mode: b } }", nil},
		{"signers: [a]\nverify: { bundle: { signers: [b] } }\nmode: [c]", []string{"c"}},
	} {
		docs, problems := source.Parse("trust.yaml", []byte(tt.yaml))
		if len(problems) > 0 || len(docs) != 1 {
			t.Fatalf("%q: %v", tt.yaml, problems)
		}
		used := map[string]bool{}
		listedBelowUnknownKeys(docs[0].Root, used, "signers", "verify")
		if got := slices.Sorted(maps.Keys(used)); !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.yaml, got, tt.want)
		}
	}
}
