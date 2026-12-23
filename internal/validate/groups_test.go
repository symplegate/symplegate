package validate

import (
	"strings"
	"testing"
)

// The owner grammar of spec 001, Groups and references.
func TestValidOwner(t *testing.T) {
	local64 := strings.Repeat("a", 64)
	label63 := strings.Repeat("b", 63)
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"team-billing@example.com", true},
		{"Team.Billing@Example.COM", true},
		{"a!#$%&'*+/=?^_`{|}~-b@example.com", true},
		{"first.last@mail.example.co.uk", true},
		{"team@x-1.example", true},
		{"team@123.example.com", true},
		{"team@example.x1", true},
		{"team@example.xn--p1ai", true},
		{local64 + "@example.com", true},
		{"a@" + label63 + ".com", true},
		{"a@" + strings.Repeat(label63+".", 3) + strings.Repeat("c", 60), true}, // 254 characters
		{"a@" + strings.Repeat(label63+".", 3) + strings.Repeat("c", 61), false},
		{strings.Repeat("a", 65) + "@example.com", false},
		{"a@" + strings.Repeat("b", 64) + ".com", false},
		{"Team Billing <team-billing@example.com>", false},
		{"<team-billing@example.com>", false},
		{"team-billing@example.com (Billing)", false},
		{"\"team billing\"@example.com", false},
		{"team-billing@example.com, oncall@example.com", false},
		{"team-billing@example.com ", false},
		{" team-billing@example.com", false},
		{"team-billing", false},
		{"@example.com", false},
		{"team-billing@", false},
		{"team@@example.com", false},
		{"team@billing@example.com", false},
		{"team..billing@example.com", false},
		{".team@example.com", false},
		{"team.@example.com", false},
		{"team@localhost", false},
		{"team@[192.0.2.1]", false},
		{"team@192.0.2.1", false},
		{"team@-example.com", false},
		{"team@example-.com", false},
		{"team@example..com", false},
		{"team@example.com.", false},
		{"team@example.123", false},
		{"tëam@example.com", false},
		{"team@exämple.com", false},
		{"team@example_x.com", false},
		{"", false},
	} {
		if got := validOwner(c.in); got != c.want {
			t.Errorf("validOwner(%q) = %t, want %t", c.in, got, c.want)
		}
	}
}
