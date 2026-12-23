package model

// These tests pin the behaviour of golang.org/x/mod/semver that definition
// references (name@1, name@1.2.3) will rely on.

import (
	"testing"

	"golang.org/x/mod/semver"
)

func TestSemverNeedsThePrefixAndAcceptsShorthands(t *testing.T) {
	if semver.IsValid("1.2.3") {
		t.Error("1.2.3 without v is valid; gwr must add the prefix itself")
	}
	for _, v := range []string{"v1", "v1.2", "v1.2.3"} {
		if !semver.IsValid(v) {
			t.Errorf("%s is invalid", v)
		}
	}
	if semver.Canonical("v1") != "v1.0.0" {
		t.Error("v1 is not a shorthand for v1.0.0; gwr checks the full form itself")
	}
}

func TestSemverOrder(t *testing.T) {
	if semver.Compare("v1.10.0", "v1.9.0") <= 0 {
		t.Error("v1.10.0 does not sort after v1.9.0")
	}
	if semver.Major("v1.4.2") != "v1" {
		t.Error("Major(v1.4.2) != v1")
	}
	if semver.Compare("v1.0.0-rc.1", "v1.0.0") >= 0 {
		t.Error("a pre-release does not sort before its release")
	}
}
