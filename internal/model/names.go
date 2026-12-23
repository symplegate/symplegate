// Package model holds the resource model of spec 001: names and group
// paths, the kind registry, identities and the reference grammar
// <group-path>:<name>, and the typed resources that Decode reads.
package model

import (
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

var namePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// MaxNameLength is the longest name spec 001 allows.
const MaxNameLength = 63

// ValidName reports whether s matches the name pattern of spec 001 and is
// at most 63 characters long.
func ValidName(s string) bool {
	return len(s) <= MaxNameLength && namePattern.MatchString(s)
}

// ParseGroupPath strips one leading "/" and reports whether every segment of
// the rest is a valid name. It accepts any depth and "--" inside a segment,
// because GROUP_DEPTH and GROUP_SEGMENT report those as findings.
func ParseGroupPath(s string) (string, bool) {
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return "", false
	}
	for _, seg := range strings.Split(s, "/") {
		if !ValidName(seg) {
			return "", false
		}
	}
	return s, true
}

// CompareVersions orders two versions MAJOR.MINOR.PATCH. A version of
// another form sorts before every valid one, and two such versions by
// their text.
func CompareVersions(a, b string) int {
	va, vb := "v"+a, "v"+b
	okA, okB := ValidVersion(a), ValidVersion(b)
	switch {
	case okA && okB:
		return semver.Compare(va, vb)
	case okA:
		return 1
	case okB:
		return -1
	}
	return strings.Compare(a, b)
}

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// ValidVersion reports whether s is a version MAJOR.MINOR.PATCH without
// leading zeros.
func ValidVersion(s string) bool {
	return versionPattern.MatchString(s)
}
