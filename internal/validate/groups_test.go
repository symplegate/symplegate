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

// Every ASCII character in the middle of a segment, one that is not ASCII,
// and the order of the faults.
func TestPathFault(t *testing.T) {
	const good = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~/"
	for c := rune(0); c <= 0x80; c++ {
		path := "/a" + string(c) + "b"
		if got, want := pathFault(path) == "", strings.ContainsRune(good, c); got != want {
			t.Errorf("pathFault(%q) = %q", path, pathFault(path))
		}
	}
	for path, want := range map[string]string{
		"/": "", "/a": "", "/a/b": "", "/...": "", "/.a/a.": "",
		"/" + strings.Repeat("a", 199): "",
		"/" + strings.Repeat("a", 200): "must have at most 200 characters",
		"/a/":                          `must not end with "/"`,
		"//":                           `must not hold "//"`,
		"/a//":                         `must not hold "//"`,
		"/./{x}":                       `must not hold the segment "."`,
		"/{x}/..":                      `must not hold "{": a path is a prefix without templates`,
		"/a}":                          `must not hold "}": a path is a prefix without templates`,
		"/a*/ ":                        `must not hold "*": a path is a prefix without wildcards`,
		"/\u00a0":                      `must not hold "\u00a0"; a path holds only letters, digits and - . _ ~ between its slashes`,
	} {
		if got := pathFault(path); got != want {
			t.Errorf("pathFault(%q) = %q, want %q", path, got, want)
		}
	}
}
