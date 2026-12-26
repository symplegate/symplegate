package validate

import (
	"cmp"
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/trust"
)

// The codes of the rules on a gateway itself (spec 011, Findings); those on
// the APIs behind it are in gatewayapis.go.
var (
	codeGatewayAgentVersion        = finding.Define("GATEWAY_AGENT_VERSION")
	codeGatewayPort                = finding.Define("GATEWAY_PORT")
	codeGatewayRepositoryDuplicate = finding.Define("GATEWAY_REPOSITORY_DUPLICATE")
	codeGatewayPolicyContainer     = finding.Define("GATEWAY_POLICY_CONTAINER")
	codeGatewayBundleExcept        = finding.Define("GATEWAY_BUNDLE_EXCEPT")
	codeGatewayServiceUnknown      = finding.Define("GATEWAY_SERVICE_UNKNOWN")
	codeGatewayEnvoyMemory         = finding.Define("GATEWAY_ENVOY_MEMORY")
	codeGatewayCA                  = finding.Define("GATEWAY_CA")
	codeRenderEnvoyVersion         = finding.Define("RENDER_ENVOY_VERSION")
)

// The ports that the agent and the local services take in a pod (spec 011,
// Containers).
const (
	agentPort        = 8081
	drainPort        = 8082
	firstServicePort = 8091
)

// certificateProblems are the messages of GATEWAY_CA. They are gwr's own and
// quote nothing of the file.
var certificateProblems = map[trust.CertificatesProblem]string{
	trust.CertificatesNone:    "it holds no PEM block",
	trust.CertificatesBroken:  "it holds a PEM block that does not start, does not end or cannot be read",
	trust.CertificatesType:    "it holds a PEM block of another type than CERTIFICATE",
	trust.CertificatesInvalid: "it holds a certificate that cannot be parsed",
	trust.CertificatesHeaders: "it holds a certificate with header lines",
}

// sortedGateways returns the gateways by name, as they are.
func sortedGateways(ix *index.Index) []*model.Gateway {
	var out []*model.Gateway
	for _, name := range slices.Sorted(maps.Keys(ix.Gateways)) {
		out = append(out, ix.Gateways[name])
	}
	return out
}

// gatewayOverrides checks the gateway and the bundle that every
// GatewayOverride names. The bundle is not looked up in a Gateway that is not
// known. OVERRIDE_ENVIRONMENT is reported where the overrides are merged.
func gatewayOverrides(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, o := range ix.GatewayOverrides {
		units := []finding.Unit{o.Unit()}
		g, st := ix.GatewayNamed(o.ID.Gateway)
		switch {
		case st == index.NotFound:
			out = append(out, at(codeRefNotFound, o.IDNode, units, "metadata.gateway: gateway %q does not exist", o.ID.Gateway))
		case st != index.Found || !o.ID.HasBundle || g.Bundles.Unknown:
		case g.Bundles.V[o.ID.Bundle] == nil:
			n := o.Doc.Root.Get("metadata").Get("bundle")
			out = append(out, at(codeRefNotFound, n, units, "metadata.bundle: bundle %q does not exist in gateway %s", o.ID.Bundle, o.ID.Gateway))
		}
	}
	return out
}

// gatewayGroups checks the groups that apis and the bundles of every gateway
// name, and that every item of except lies strictly below an item of groups
// of its bundle (GATEWAY_BUNDLE_EXCEPT). An item whose group does not exist
// gets no second finding, and one in groups hides the check of its bundle.
func gatewayGroups(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGateways(ix) {
		// check reports the items without a group and returns the others.
		check := func(items model.Value[[]model.Value[string]]) (found []model.Value[string]) {
			for _, v := range items.V {
				if !v.Set() {
					continue
				}
				_, st := ix.Group(v.V)
				switch {
				case st == index.NotFound && ctx.Platform:
					out = append(out, info(codeScopeUnchecked, v.Node, g.Units, "%s: group %q is not loaded, so it is not checked", v.Path, v.V))
				case st == index.NotFound:
					out = append(out, at(codeRefNotFound, v.Node, g.Units, "%s: group %q does not exist", v.Path, v.V))
					continue
				}
				found = append(found, v)
			}
			return found
		}
		check(g.APIs.V.Groups)
		for _, b := range sortedValues(g.Bundles) {
			if b.Unknown {
				continue
			}
			groups, except := check(b.Groups), check(b.Except)
			if len(groups) < len(b.Groups.V) {
				continue
			}
			for _, x := range except {
				below := func(v model.Value[string]) bool { return x.V != v.V && model.Within(x.V, v.V) }
				if !slices.ContainsFunc(groups, below) {
					out = append(out, at(codeGatewayBundleExcept, x.Node, g.Units, "%s: group %q lies below none of the groups of the bundle", x.Path, x.V))
				}
			}
		}
	}
	return out
}

// gatewayDefinitions checks the definitions that policyContainers and
// logging.policies of a gateway name, and that one in policyContainers has a
// local block (GATEWAY_POLICY_CONTAINER).
func gatewayDefinitions(ix *index.Index, ctx *index.RuleContext) []finding.Finding {
	g := ix.Gateway
	r := refs{ix: ix, ctx: ctx, units: g.Units}
	var out []finding.Finding
	for _, v := range g.PolicyContainers.V {
		fs := r.definition(v, nameOnly)
		out = append(out, fs...)
		if v.Set() && len(fs) == 0 && noLocal(ix, v.V) {
			out = append(out, at(codeGatewayPolicyContainer, v.Node, g.Units, "%s: definition %q has no local block, so no container runs it", v.Path, v.V))
		}
	}
	policies := g.Logging.V.Policies
	for _, name := range slices.Sorted(maps.Keys(policies.V)) {
		v := policies.V[name]
		out = append(out, r.definition(model.Value[string]{V: name, Node: v.Key, Path: policies.Path, Unknown: v.Unknown}, nameOnly)...)
	}
	return out
}

// noLocal reports whether no version of a definition has a local block, and
// none can have one that is not known.
func noLocal(ix *index.Index, name string) bool {
	return !ix.VersionLeftOut(name) && !slices.ContainsFunc(ix.Definitions[name], func(d *model.PolicyDefinition) bool {
		return gateway.LocalUnknown(d) || d.Implementation.V.Local.Node != nil
	})
}

// gatewayAgentVersion checks that the tag of agent.image is a release
// version.
func gatewayAgentVersion(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	image := ix.Gateway.Agent.V.Image
	if !image.Set() || gateway.ReleaseTag(image.V) {
		return nil
	}
	return []finding.Finding{at(codeGatewayAgentVersion, image.Node, ix.Gateway.Units, "%s: the tag must be a release version MAJOR.MINOR.PATCH", image.Path)}
}

// gatewayEnvoyVersion checks that the tag of envoy.image is a version that
// the renderer supports (spec 003, Envoy version).
func gatewayEnvoyVersion(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	image := ix.Gateway.Envoy.V.Image
	if !image.Set() {
		return nil
	}
	v, ok := gateway.EnvoyVersion(image.V)
	switch {
	case !ok:
		return []finding.Finding{at(codeRenderEnvoyVersion, image.Node, ix.Gateway.Units, "%s: the tag must be v and a release version, such as v1.40.2", image.Path)}
	case !gateway.SupportedEnvoy(v):
		return []finding.Finding{at(codeRenderEnvoyVersion, image.Node, ix.Gateway.Units, "%s: Envoy %s is too old, at least %s is needed", image.Path, v, gateway.MinimumEnvoy)}
	}
	return nil
}

// gatewayPort checks that no other container of the pod listens on
// listener.port. The messages do not name the ports of the services, because
// their number differs between bundles.
func gatewayPort(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	port := ix.Gateway.Listener.V.Port
	if !port.Set() {
		return nil
	}
	var who string
	switch n := int64(len(gateway.Services(ix, ix.Gateway.Gateway))); {
	case port.V == agentPort || port.V == drainPort:
		who = "the agent"
	case port.V >= firstServicePort && port.V < firstServicePort+n:
		who = "a local service"
	default:
		return nil
	}
	f := at(codeGatewayPort, port.Node, ix.Gateway.Units, "%s: %s listens on this port", port.Path, who)
	if list := ix.Gateway.PolicyContainers; list.Set() {
		f.Parts = []finding.Position{pos(list.Node)}
	}
	return []finding.Finding{f}
}

// gatewayServiceUnknown checks that every key of resources.services is the
// service of a definition with a local block. It is skipped while one that is
// not known might be meant, and for a key whose value has a SCHEMA finding.
func gatewayServiceUnknown(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	services := ix.Gateway.Resources.V.Services
	known, all := gateway.AllServices(ix)
	if !services.Set() || !all {
		return nil
	}
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(services.V)) {
		if v := services.V[name]; !v.Unknown && !known[name] {
			out = append(out, at(codeGatewayServiceUnknown, v.Key, ix.Gateway.Units, "%s: %q is the service of no definition with a local block", services.Path, name))
		}
	}
	return out
}

// gatewayEnvoyMemory checks a resources.envoy.memory against what Envoy needs
// next to the local services of the bundle. The message does not name the
// least value, because it differs between bundles.
func gatewayEnvoyMemory(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	g := ix.Gateway
	m := g.Resources.V.Envoy.V.Memory
	n, ok := gateway.Bytes(m.V)
	if !ok || n >= gateway.MinimumEnvoyMemory(ix, g.Gateway) {
		return nil
	}
	f := at(codeGatewayEnvoyMemory, m.Node, g.Units, "%s: must be at least 256Mi plus a quarter of the memory of each local service of the pod", m.Path)
	if g.PolicyContainers.Set() {
		f.Parts = append(f.Parts, pos(g.PolicyContainers.Node))
	}
	for _, name := range gateway.Services(ix, g.Gateway) {
		if s := g.Resources.V.Services.V[name]; s.Set() && s.V.Memory.Set() {
			f.Parts = append(f.Parts, pos(s.V.Memory.Node))
		}
	}
	return []finding.Finding{f}
}

// gatewayRepositoryDuplicate reports every pair of gateways of which one has
// the bundle.repository of the other or one below it, at the later gateway.
// An override for a bundle cannot change it, so it is the same in
// every bundle of the environment.
func gatewayRepositoryDuplicate(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	type use struct {
		occurrence
		name, repository string
	}
	var uses []use
	for _, v := range ix.GatewayVariants {
		r := v.Bundle.V.Repository
		if v.Unsure || !r.Set() || slices.ContainsFunc(uses, func(u use) bool { return u.name == v.ID.Name }) {
			continue
		}
		uses = append(uses, use{occurrence{node: r.Node, units: v.Units, path: r.Path}, v.ID.Name, r.V})
	}
	slices.SortStableFunc(uses, func(a, b use) int { return finding.ComparePosition(pos(a.node), pos(b.node)) })
	message := func(o, other use) finding.Finding {
		var how string
		switch cmp.Compare(len(o.repository), len(other.repository)) {
		case 0:
			how = "gateway " + other.name + " has the same repository"
		case 1:
			how = "it lies below the repository of gateway " + other.name
		default:
			how = "the repository of gateway " + other.name + " lies below it"
		}
		return at(codeGatewayRepositoryDuplicate, o.node, o.units, "%s: %s", o.path, how)
	}
	var out []finding.Finding
	for i, u := range uses {
		for _, e := range uses[:i] {
			if gateway.Covers(e.repository, u.repository) || gateway.Covers(u.repository, e.repository) {
				f, other := message(u, e), message(e, u)
				f.Other = &other
				out = append(out, f)
			}
		}
	}
	return out
}

// gatewayCA checks the file that agent.ca of a gateway names.
func (f *files) gatewayCA(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	ca, units := ix.Gateway.Agent.V.CA, ix.Gateway.Units
	if !ca.Set() {
		return nil
	}
	if out := f.check(ca.Node, ca.Path, units, codePolicyFileNotFound); len(out) > 0 {
		return out
	}
	res, ok := f.lookup(ca.Node)
	if !ok || res.Problem != load.PathOK {
		return nil
	}
	p, ok := f.certificates[res.Abs]
	if !ok {
		data, ok := f.data(res, ca.Node)
		if !ok {
			return nil
		}
		p = trust.CheckCertificates(data)
		f.certificates[res.Abs] = p
	}
	if p != trust.CertificatesOK {
		return []finding.Finding{at(codeGatewayCA, ca.Node, units, "%s: %q is no file of CA certificates: %s", ca.Path, res.Written, certificateProblems[p])}
	}
	return nil
}
