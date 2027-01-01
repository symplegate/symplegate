package validate

import (
	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
)

// The codes of the lifecycle of an API (spec 008).
var (
	codeAPILifecycleDates = finding.Define("API_LIFECYCLE_DATES", finding.Error, "The sunset date of an API lies before its deprecation date.")
	codeAPISunsetPassed   = finding.Define("API_SUNSET_PASSED", finding.Warning, "The sunset date of an API has passed, but the API still exists.")
)

// lifecycle checks the dates and the successor of every API. No environment
// can change them, so it runs once.
func lifecycle(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if !a.Lifecycle.Set() {
				continue
			}
			l := a.Lifecycle.V
			if last, ok := expiryDate(l.Sunset); ok {
				if first, ok := expiryDate(l.Deprecated); ok && last.Before(first) {
					out = append(out, at(codeAPILifecycleDates, l.Sunset.Node, g.Units, "%s: %s lies before %s, the first day on which the API is deprecated", l.Sunset.Path, l.Sunset.V, l.Deprecated.V))
				}
				if expiryOf(last, ctx.Now) == expired {
					out = append(out, at(codeAPISunsetPassed, l.Sunset.Node, g.Units, "%s: the last day of the API was %s, but it still exists", l.Sunset.Path, l.Sunset.V))
				}
			}
			if s := l.Successor; s.Set() && index.APIIn(g, s.V) == index.NotFound {
				out = append(out, at(codeRefNotFound, s.Node, g.Units, "%s: api %q does not exist in group %s", s.Path, s.V, g.Path))
			}
		}
	}
	return out
}
