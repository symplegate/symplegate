package oas

import (
	"strings"

	"github.com/symplegate/symplegate/internal/oasload"

	counted "github.com/symplegate/symplegate/third_party/regexp"
)

// takesOf gives what a name of the body takes (spec 010, Field or file):
// what every schema of properties and of patternProperties in the schemas
// on the value that covers it takes, or, where none covers it, other. match
// matches a key of patternProperties with a name that no schema declares,
// so that the check can count its steps.
func takesOf(f *oasload.FieldsBody, name string, match func(re *counted.Regexp, name string) bool) oasload.Takes {
	if t, ok := f.Fields[name]; ok {
		return t
	}
	covered, t := false, oasload.TakesEither
	for _, p := range f.Patterns {
		if match(p.Regexp, name) {
			covered, t = true, t.And(p.Takes)
		}
	}
	if covered {
		return t
	}
	return f.Other
}

// meets reports whether the media type of a part meets one of the media
// ranges of an encoding.contentType, as a request meets a key of the
// document: by type and subtype, or by a range such as image/* or */*.
func meets(typ string, ranges []string) bool {
	for _, r := range ranges {
		if r == typ || r == "*/*" || strings.HasSuffix(r, "/*") && strings.HasPrefix(typ, r[:len(r)-1]) {
			return true
		}
	}
	return false
}
