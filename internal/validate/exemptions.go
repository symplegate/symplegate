package validate

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/source"
)

// The codes of the rules on exemptions (spec 001, Exemptions).
var (
	codeExemptionExpiresMissing = finding.Define("EXEMPTION_EXPIRES_MISSING", finding.Error, "An exemption has no `expires` date.")
	codeExemptionTooLong        = finding.Define("EXEMPTION_TOO_LONG", finding.Error, "An exemption expires more than 180 days after the reference date.")
	codeExemptionWildcard       = finding.Define("EXEMPTION_WILDCARD", finding.Error, "An exemption uses `*` in its API, client or route path instead of naming one.")
	codeExemptionReplacement    = finding.Define("EXEMPTION_REPLACEMENT", finding.Error, "An exemption with `mode: replace` has no `replacement`, or an exemption with another mode has one.")
	codeExemptionExpired        = finding.Define("EXEMPTION_EXPIRED", finding.Warning, "An exemption has expired and no longer applies.")
	codeExemptionExpiring       = finding.Define("EXEMPTION_EXPIRING", finding.Warning, "An exemption expires on the reference date or in the 30 days after it.")
)

// The codes of spec 002, Exemptions, that are judged here: the first one
// needs no route chain, the others are judged over all environments of an
// exemption. internal/resolve reports the rest.
var (
	codeExemptionScope  = finding.Define("EXEMPTION_SCOPE", finding.Error, "A group's exemption names an API outside the group and the groups below it.")
	codeExemptionLevel  = finding.Define("EXEMPTION_LEVEL", finding.Error, "A group's exemption covers a policy that only a binding of the platform or of another group requires or forbids.")
	codeExemptionUnused = finding.Define("EXEMPTION_UNUSED", finding.Warning, "An active exemption matches nothing in any of its environments.")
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

// exemptionScope reports an exemption of a group for an API outside the
// subtree of the group. It compares only the paths.
func exemptionScope(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, x := range resolve.Exemptions(ix) {
		if x.Outside() {
			v := x.Scope.V.API
			out = append(out, at(codeExemptionScope, v.Node, x.Units, "%s: API %s:%s is not in the subtree of group %s", v.Path, x.Path, x.API, x.Group.Path))
		}
	}
	return out
}

// exemptionUse judges each exemption over all its environments together:
// whether only bindings of other levels require or forbid its policy in one
// of the slices (EXEMPTION_LEVEL), and whether an active one matches nothing
// in any (EXEMPTION_UNUSED). It says nothing if one of the environments is not
// checked, or if something that it could match is not known.
func exemptionUse(b *index.Built, resolved *resolution, now time.Time) []finding.Finding {
	envs := environmentsOf(b)
	if envs == nil {
		return nil
	}
	var out []finding.Finding
	for _, x := range resolve.Exemptions(b.Base) {
		checked, ok := envs.of(x.Environments)
		if ok && x.Effect {
			out = append(out, oneExemptionUse(b.Base, x, checked, resolved, now)...)
		}
	}
	return out
}

func oneExemptionUse(base *index.Index, x *resolve.Exemption, checked []*index.Index, resolved *resolution, now time.Time) []finding.Finding {
	g, st := base.Group(x.Path)
	if st != index.Found || index.APIIn(g, x.API) != index.Found {
		return nil
	}
	var uses [][]datedUse // by environment
	var days []string
	idle := x.ActiveAt(now)
	for _, ix := range checked {
		k := useKey{pos(x.Ref.Node), ix.Env}
		if resolved.noEffect[k] {
			return nil
		}
		if !g.APIs.V[x.API].In(ix.Env) {
			continue
		}
		in := resolved.uses[k]
		if len(in) == 0 { // the API is not resolved
			return nil
		}
		for _, u := range in {
			if u.Uncertain {
				return nil
			}
			idle = idle && !u.Matched && !u.Reported
			days = append(days, u.from)
		}
		uses = append(uses, in)
	}
	if b := resolve.Foreign(bySliceOf(uses, days)); b != nil && x.Group != nil {
		does, where := "requires", "on the platform"
		if x.Mode.V == "allow" {
			does = "forbids"
		}
		if b.Group != nil {
			where = "in group " + b.Group.Path
		}
		said := resolve.Say("%s: no binding of the group %s the policy, but %s does; an exemption from it belongs %s", x.Ref.Path, does, b.Named(), where)
		f := at(codeExemptionLevel, x.Ref.Node, x.Units, "%s", said.Text)
		f.Reasons = said.Reasons
		return []finding.Finding{f}
	}
	if !idle {
		return nil
	}
	return []finding.Finding{at(codeExemptionUnused, x.Ref.Node, x.Units, "%s: the exemption matches nothing in any of its environments", x.Ref.Path)}
}

// bySliceOf returns, for each day on which a slice begins in one of the
// environments, the uses of an exemption on this day in all of them. The uses
// of an environment are in the order of its slices, from the validation date
// on.
func bySliceOf(uses [][]datedUse, days []string) [][]*resolve.Use {
	slices.Sort(days)
	var out [][]*resolve.Use
	for _, day := range slices.Compact(days) {
		var on []*resolve.Use
		for _, in := range uses {
			n := len(in) - 1
			for in[n].from > day {
				n--
			}
			on = append(on, in[n].Use)
		}
		out = append(out, on)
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
			out = append(out, at(codeExemptionExpired, e.Expires.Node, units, "%s: the exemption expired at the end of %s and no longer applies", e.Expires.Path, e.Expires.V))
		case expiryOf(date, now) == expiresSoon:
			out = append(out, at(codeExemptionExpiring, e.Expires.Node, units, "%s: the exemption expires at the end of %s, %s", e.Expires.Path, e.Expires.V, until(now, date)))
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
