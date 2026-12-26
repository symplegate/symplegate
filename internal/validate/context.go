package validate

import (
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/source"
)

// codeScopeUnchecked marks a check that --context platform cannot run,
// because it needs resources outside the context (spec 001, --context
// platform).
var codeScopeUnchecked = finding.Define("SCOPE_UNCHECKED")

// info builds a finding with severity info at a node.
func info(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	f := at(code, n, units, format, args...)
	f.Severity = finding.Info
	return f
}

// scopeUnchecked reports, with --context platform, every client and every
// API host that CLIENT_ID_DUPLICATE and API_HOST_DUPLICATE compare, at the
// same occurrences: those rules compare only the context, so the
// comparison with the groups outside it is not done. The message names the
// client or API by reference, never its clientId or host.
func scopeUnchecked(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	if !ctx.Platform {
		return nil
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, c := range clients(g) {
			n, p := c.Key, c.Path
			if c.ClientID.Set() {
				n, p = c.ClientID.Node, c.ClientID.Path
			}
			out = append(out, info(codeScopeUnchecked, n, g.Units, "%s: client %s:%s is not compared with the clients of the groups that are not loaded", p, g.Path, c.Name))
		}
		for _, a := range apis(ix, g) {
			if a.Host.Set() {
				out = append(out, info(codeScopeUnchecked, a.Host.Node, g.Units, "%s: api %s:%s is not compared with the hosts of the groups that are not loaded", a.Host.Path, g.Path, a.Name))
			}
		}
	}
	return out
}
