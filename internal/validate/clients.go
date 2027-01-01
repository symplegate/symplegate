package validate

import (
	"slices"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/source"
)

var (
	codeClientIDDuplicate       = finding.Define("CLIENT_ID_DUPLICATE", finding.Error, "Two clients have the same client ID.")
	codeClientCredentialVersion = finding.Define("CLIENT_CREDENTIAL_VERSION", finding.Error, "The credential version of a client is below 1, or is set for an environment whose secret store has no versions.")
)

// occurrence is one side of a finding that involves two resources: the node
// the finding points to, the units of its resource, the field path and the
// reference that names it in messages.
type occurrence struct {
	node  *source.Node
	units []finding.Unit
	path  string
	ref   string
	// defaulted is true for a clientId that defaults to the client's name.
	defaulted bool
}

// duplicates compares every occurrence of a value with the first one in
// sort order and reports one finding per later occurrence, at it, naming
// the first; Other is the same finding at the first, naming the later one
// (spec 001, Findings that involve two resources).
func duplicates(code finding.Code, byValue map[string][]occurrence, message func(at, other occurrence) string) []finding.Finding {
	var out []finding.Finding
	for _, occs := range byValue {
		slices.SortStableFunc(occs, func(a, b occurrence) int { return finding.ComparePosition(pos(a.node), pos(b.node)) })
		first := occs[0]
		for _, o := range occs[1:] {
			f := at(code, o.node, o.units, "%s", message(o, first))
			other := at(code, first.node, first.units, "%s", message(first, o))
			f.Other = &other
			out = append(out, f)
		}
	}
	return out
}

// clientIDDuplicate reports two clients with the same effective clientId,
// across all groups, at the clientId or at the client's key if the clientId
// defaults to the name.
func clientIDDuplicate(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	byID := map[string][]occurrence{}
	for _, g := range sortedGroups(ix) {
		for _, c := range clients(g) {
			o := occurrence{node: c.Key, units: g.Units, path: c.Path, ref: g.Path + ":" + c.Name, defaulted: true}
			if c.ClientID.Set() {
				o.node, o.path, o.defaulted = c.ClientID.Node, c.ClientID.Path, false
			}
			byID[c.EffectiveID()] = append(byID[c.EffectiveID()], o)
		}
	}
	return duplicates(codeClientIDDuplicate, byID, func(o, other occurrence) string {
		if o.defaulted {
			return o.path + ": its clientId defaults to the name, and client " + other.ref + " has the same clientId"
		}
		return o.path + ": client " + other.ref + " has the same clientId"
	})
}

// credentialVersion reports a credential version below 1.
func credentialVersion(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, c := range clients(g) {
			if !c.Credential.Set() {
				continue
			}
			if v := c.Credential.V.Version; v.Set() && v.V < 1 {
				out = append(out, at(codeClientCredentialVersion, v.Node, g.Units, "%s: must be 1 or more", v.Path))
			}
		}
	}
	return out
}

// credentialVersionStore reports a credential version of 1 or more in an
// environment whose secret store has no versions.
func credentialVersionStore(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	if !versionless(ix.Environment) {
		return nil
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, c := range clients(g) {
			if !c.Credential.Set() {
				continue
			}
			if v := c.Credential.V.Version; v.Set() && v.V >= 1 {
				out = append(out, at(codeClientCredentialVersion, v.Node, g.Units, "%s: only a vault secret store has versions", v.Path))
			}
		}
	}
	return out
}

// versionless reports whether the secret store of an environment is known and
// not vault, the only store with versions.
func versionless(e *model.Environment) bool {
	if e == nil || !e.SecretStore.Set() {
		return false
	}
	t := e.SecretStore.V.Type
	return t.Set() && t.V != "vault"
}
