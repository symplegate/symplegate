// Package model holds the resource model of spec 001: names and group
// paths, the kind registry, identities and the reference grammar
// <group-path>:<name>. The typed resources follow with the section Merge,
// model and index of tasks.md.
package model

import (
	"regexp"
	"strings"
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
