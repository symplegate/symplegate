package validate

import (
	"regexp"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/source"
)

// The codes of the rules on groups, clients and APIs (spec 001, Groups,
// clients and APIs).
var codeGroupOwner = finding.Define("GROUP_OWNER", finding.Error, "The owner of a group is not a single e-mail address without a display name, or a top-level group has no owner.")

// groupOwner reports an owner that is not a single e-mail address without
// display name, and a top-level group without owner, at its key spec. A
// subgroup inherits the owner of the group above it, so only an owner it
// sets itself is checked.
func groupOwner(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		o := g.Owner
		switch {
		case o.Unknown:
		case o.Node != nil:
			if !validOwner(o.V) {
				out = append(out, at(codeGroupOwner, o.Node, g.Units, "%s: must be a single e-mail address without display name", o.Path))
			}
		case !strings.Contains(g.Path, "/"):
			if k, spec := g.Root.Entry("spec"); k != nil && spec.Kind == source.Mapping {
				out = append(out, at(codeGroupOwner, k, g.Units, "spec: owner is missing on a top-level group"))
			}
		}
	}
	return out
}

var (
	ownerLocal = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(?:\\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$")
	ownerLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[-A-Za-z0-9]{0,61}[A-Za-z0-9])?$`)
)

// validOwner reports whether s has the form of an owner (spec 001, Groups
// and references): an ASCII dot-atom local part of at most 64 characters,
// "@", and a domain of two or more labels, the last with a letter, at most
// 254 characters in all.
func validOwner(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || len(s) > 254 || len(local) > 64 || !ownerLocal.MatchString(local) {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !ownerLabel.MatchString(l) {
			return false
		}
	}
	return strings.ContainsFunc(labels[len(labels)-1], func(r rune) bool { return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' })
}
