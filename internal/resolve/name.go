package resolve

import (
	"fmt"
	"slices"
	"strings"
)

// Name is how the text of a finding names something: a binding or an
// exemption by its name, with its reason, and anything else, such as a path
// in the same resource, without one. A finding that names a binding or an
// exemption ends with its reason (spec 002, Reporting, Reasons).
//
// Name has no String method, and its last field is no text, so go vet
// reports a Name that a text gets through fmt instead of Say, which would
// lose its reason.
type Name struct {
	text, reason string
	_            [0]chan struct{}
}

// unnamed is a name without a reason.
func unnamed(s string) Name { return Name{text: s} }

// Named is the binding as a text names it, with its reason.
func (b *Binding) Named() Name {
	return Name{text: "binding " + b.FullName(), reason: b.Reason.V}
}

// Named is the exemption as a text names it, with its reason.
func (x *Exemption) Named() Name {
	return Name{text: "exemption " + x.FullName(), reason: x.Reason.V}
}

// Said is a text of a finding with the reasons of the bindings and
// exemptions that it names, in the order of the names, each once.
type Said struct {
	Text    string
	Reasons []string
}

// Say formats a text as fmt.Sprintf does, with every Name as its text, and
// collects the reasons of the names. The verbs take the names in the order
// of the arguments.
func Say(format string, args ...any) Said {
	var out Said
	plainArgs := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case Name:
			plainArgs[i] = v.text
			out.Reasons = addReason(out.Reasons, v.reason)
		case Said:
			plainArgs[i] = v.Text
			for _, r := range v.Reasons {
				out.Reasons = addReason(out.Reasons, r)
			}
		default:
			plainArgs[i] = a
		}
	}
	out.Text = fmt.Sprintf(format, plainArgs...)
	return out
}

// addReason adds a reason with its whitespace as single spaces, as gwr
// explain shows it, unless it is empty or already there.
func addReason(reasons []string, r string) []string {
	r = strings.Join(strings.Fields(r), " ")
	if r == "" || slices.Contains(reasons, r) {
		return reasons
	}
	return append(reasons, r)
}

// with is the place with a said text.
func (pl Place) with(s Said) Place {
	pl.Text, pl.Reasons = s.Text, s.Reasons
	return pl
}
