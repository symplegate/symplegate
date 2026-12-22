package model

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for _, s := range []string{"a", "billing", "orders-app", "team--x", "a1", strings.Repeat("a", 63)} {
		if !ValidName(s) {
			t.Errorf("%q: invalid, want valid", s)
		}
	}
	for _, s := range []string{"", "-a", "a-", "A", "a_b", "a.b", "a/b", strings.Repeat("a", 64)} {
		if ValidName(s) {
			t.Errorf("%q: valid, want invalid", s)
		}
	}
}

func TestParseGroupPath(t *testing.T) {
	for in, want := range map[string]string{
		"sales":          "sales",
		"/sales":         "sales",
		"sales/orders":   "sales/orders",
		"/sales/orders":  "sales/orders",
		"a/b/c/d/e":      "a/b/c/d/e",
		"team--x/orders": "team--x/orders",
	} {
		if got, ok := ParseGroupPath(in); !ok || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "/", "//sales", "sales/", "sales//orders", "Sales", "sales orders", "sales/orders.yaml"} {
		if got, ok := ParseGroupPath(in); ok {
			t.Errorf("%q: got %q, want invalid", in, got)
		}
	}
}
