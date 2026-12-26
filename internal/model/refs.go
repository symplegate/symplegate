package model

import (
	"regexp"
	"strings"
)

// DefinitionForm is the form of a definition reference (spec 001,
// Definition references).
type DefinitionForm int

const (
	// FormName is name: the definition, any version.
	FormName DefinitionForm = iota + 1
	// FormMajor is name@MAJOR: the highest version with that major.
	FormMajor
	// FormExact is name@MAJOR.MINOR.PATCH: exactly that version.
	FormExact
)

// DefinitionRef is a parsed definition reference.
type DefinitionRef struct {
	// Prefixed is true for a reference with a <group-path>: prefix, which
	// REF_CROSS_GROUP reports.
	Prefixed bool
	Name     string
	Form     DefinitionForm
	// Version is "" for FormName, the major for FormMajor and the whole
	// version for FormExact.
	Version string
}

var majorPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// RefName returns the definition name a reference names: without a
// <group-path>: prefix, which is REF_CROSS_GROUP, and without its version,
// also if the reference is malformed.
func RefName(ref string) string {
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		ref = ref[i+1:]
	}
	name, _, _ := strings.Cut(ref, "@")
	return name
}

// ParseDefinitionRef parses a definition reference: an optional
// <group-path>: prefix, a name and an optional @MAJOR or
// @MAJOR.MINOR.PATCH. It reports false for any other value, which the
// schema reports.
func ParseDefinitionRef(s string) (DefinitionRef, bool) {
	var r DefinitionRef
	if g, rest, ok := strings.Cut(s, ":"); ok {
		if strings.HasPrefix(g, "/") {
			return r, false
		}
		if _, ok := ParseGroupPath(g); !ok {
			return r, false
		}
		r.Prefixed, s = true, rest
	}
	name, version, versioned := strings.Cut(s, "@")
	if !ValidName(name) {
		return DefinitionRef{}, false
	}
	r.Name, r.Version = name, version
	switch {
	case !versioned:
		r.Form = FormName
	case majorPattern.MatchString(version):
		r.Form = FormMajor
	case ValidVersion(version):
		r.Form = FormExact
	default:
		return DefinitionRef{}, false
	}
	return r, true
}

// Matches reports whether a version matches the reference: any version for
// FormName, a valid version with the major for FormMajor, the version
// itself for FormExact.
func (r DefinitionRef) Matches(version string) bool {
	switch r.Form {
	case FormName:
		return true
	case FormMajor:
		major, _, _ := strings.Cut(version, ".")
		return ValidVersion(version) && major == r.Version
	case FormExact:
		return version == r.Version
	}
	return false
}

// ParentGroup returns the group directly above a group path, false at the
// top.
func ParentGroup(path string) (string, bool) {
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return "", false
	}
	return path[:i], true
}
