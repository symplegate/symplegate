package validate

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the rules on exemptions (spec 001, Exemptions).
var (
	codeExemptionExpiresMissing = finding.Define("EXEMPTION_EXPIRES_MISSING")
	codeExemptionTooLong        = finding.Define("EXEMPTION_TOO_LONG")
	codeExemptionWildcard       = finding.Define("EXEMPTION_WILDCARD")
	codeExemptionReplacement    = finding.Define("EXEMPTION_REPLACEMENT")
	codeExemptionExpired        = finding.Define("EXEMPTION_EXPIRED")
	codeExemptionExpiring       = finding.Define("EXEMPTION_EXPIRING")
)

// platformExemptions checks the platform's Exemption resources. They are
// the same in every variant.
func platformExemptions(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Exemptions)) {
		e := ix.Exemptions[name]
		out = append(out, exemptionChecks(e.Spec, e.Units, ctx.Now)...)
	}
	return out
}

// groupExemptions checks the exemptions of every group. An override cannot
// hold exemptions, so every variant reports what the base reports.
func groupExemptions(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, e := range sortedValues(g.Exemptions) {
			out = append(out, exemptionChecks(e, g.Units, ctx.Now)...)
		}
	}
	return out
}

// exemptionChecks checks one exemption. A SCHEMA finding anywhere in it
// outside its replacement leaves it out as a whole, an item of
// scope.routes included. An expired exemption is still checked by every
// rule. EXEMPTION_REPLACEMENT applies only to an exemption with ref; one
// with rule, or with neither, gets the other five codes (spec 008 checks
// the rest).
func exemptionChecks(e *model.ExemptionSpec, units []finding.Unit, now time.Time) []finding.Finding {
	if e == nil || e.Unknown {
		return nil
	}
	var out []finding.Finding
	if e.Expires.Node == nil {
		out = append(out, at(codeExemptionExpiresMissing, e.Key, units, "%s: expires is missing", e.Path))
	} else if date, ok := expiryDate(e.Expires); ok {
		switch {
		case tooLong(date, now):
			out = append(out, at(codeExemptionTooLong, e.Expires.Node, units, "%s: more than %d days after the validation date; the latest allowed is %s", e.Expires.Path, maxExemptionDays, now.AddDate(0, 0, maxExemptionDays).Format(time.DateOnly)))
		case expiryOf(date, now) == expired:
			out = append(out, warning(codeExemptionExpired, e.Expires.Node, units, "%s: the exemption expired at the end of %s and no longer applies", e.Expires.Path, e.Expires.V))
		case expiryOf(date, now) == expiresSoon:
			out = append(out, warning(codeExemptionExpiring, e.Expires.Node, units, "%s: the exemption expires at the end of %s, %s", e.Expires.Path, e.Expires.V, until(now, date)))
		}
	}
	out = append(out, wildcards(e, units)...)
	if e.Ref.Node != nil {
		out = append(out, replacement(e, units)...)
	}
	return out
}

// wildcards reports each of scope.api, scope.client and the path of each
// item of scope.routes that holds *, at the value; the methods of a scope
// route are not checked. The message names the field, not the value.
func wildcards(e *model.ExemptionSpec, units []finding.Unit) []finding.Finding {
	if !e.Scope.Set() {
		return nil
	}
	s := e.Scope.V
	var out []finding.Finding
	check := func(v model.Value[string], what string) {
		if v.Set() && strings.Contains(v.V, "*") {
			out = append(out, at(codeExemptionWildcard, v.Node, units, "%s: no wildcard; an exemption names one %s", v.Path, what))
		}
	}
	check(s.API, "api")
	check(s.Client, "client")
	if s.Routes.Set() {
		for _, r := range s.Routes.V {
			if r != nil && !r.Unknown {
				check(r.RoutePath, "route")
			}
		}
	}
	return out
}

// replacement reports mode: replace without a replacement, at the value of
// mode, and a replacement next to another mode, at its key if its value is
// a map and else at its value. A replacement counts by its key, whatever
// its value, also one that SCHEMA reports.
func replacement(e *model.ExemptionSpec, units []finding.Unit) []finding.Finding {
	if !e.Mode.Set() {
		return nil
	}
	r := e.Replacement
	switch {
	case e.Mode.V == "replace" && r.Node == nil:
		return []finding.Finding{at(codeExemptionReplacement, e.Mode.Node, units, "%s: replacement is missing; mode: replace needs one", e.Path)}
	case e.Mode.V != "replace" && r.Node != nil:
		n := r.Node
		if n.Kind == source.Mapping {
			n = r.Key
		}
		return []finding.Finding{at(codeExemptionReplacement, n, units, "%s: allowed only with mode: replace, not with mode: %s", r.Path, e.Mode.V)}
	}
	return nil
}
