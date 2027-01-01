package validate

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/gateway"
	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
)

// GatewayList returns the bundles of every gateway in the environments of o,
// or in every one without any (spec 011, List for the pipeline). With hosts
// it reads the groups as well, for the hosts of the bundles. The findings are
// the errors that can change the list, which is nil then. An error means that
// the run could not be done, which is exit code 2.
func GatewayList(o Options, hosts bool) (gateway.List, []finding.Finding, error) {
	loaded, err := loadFor(o, func(l *load.Result) error {
		if !named(l, model.KindGateway) {
			return errors.New("no Gateway is among the inputs, so there is nothing to list")
		}
		if !named(l, model.KindEnvironment) {
			return errors.New("no Environment is among the inputs, so there is nothing to list")
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	a, err := analyse(o, loaded, withoutLoads)
	if err != nil {
		return nil, nil, err
	}
	envs := o.Envs
	if envs == nil {
		envs = a.built.Base.EnvironmentNames()
	}
	concerns := &listConcerns{explained: newExplained(a.built, envs), every: o.Envs == nil}
	if hosts {
		concerns.groups = &bindingConcerns{explained: concerns.explained, binding: memberKey{platform: true}}
	}
	if found := a.listed(concerns.counts, nil); len(found) > 0 {
		return nil, found, nil
	}
	list := gateway.List{}
	for _, name := range slices.Sorted(maps.Keys(a.built.Base.Gateways)) {
		for _, env := range slices.Sorted(slices.Values(envs)) {
			list = append(list, entries(variant(a.built, env), name)...)
		}
	}
	return list, nil, nil
}

// named reports whether a resource of a kind with a name that can be read is
// among the inputs, also one that the load stage leaves out.
func named(l *load.Result, kind model.Kind) bool {
	return slices.ContainsFunc(l.Resources, func(r *load.Resource) bool { return !r.Replaced && r.Known && r.HasID && r.Kind == kind })
}

// entries returns the bundles of a gateway in an environment, sorted by
// name, or one entry without bundles.
func entries(ix *index.Index, name string) []gateway.Entry {
	g := ix.Gateways[name]
	entry := func(bundle string, b *model.Bundle) gateway.Entry {
		hosts := []string{}
		for _, a := range gateway.APIs(ix, g, b) {
			hosts = append(hosts, a.API.Host.V)
		}
		slices.Sort(hosts)
		return gateway.Entry{Gateway: name, Environment: ix.Env, Bundle: bundle, Hosts: slices.Compact(hosts)}
	}
	if g.Bundles.Node == nil {
		return []gateway.Entry{entry("", nil)}
	}
	var out []gateway.Entry
	for _, bundle := range slices.Sorted(maps.Keys(g.Bundles.V)) {
		out = append(out, entry(bundle, g.Bundles.V[bundle]))
	}
	return out
}

// listConcerns decides which errors can change the list of gateways.
type listConcerns struct {
	explained
	// every is true without --env: then an Environment that cannot be read
	// would be in the list.
	every bool
	// groups decides about label definitions and groups, nil if no hosts are
	// listed.
	groups *bindingConcerns
}

func (c *listConcerns) counts(p place, x seen) bool {
	if p.file != nil {
		return holdsPlatform(p.file) || c.groups != nil && c.groups.counts(p, x)
	}
	r := p.res
	switch {
	case !r.Known:
		return holdsPlatform(r.File) || c.groups != nil && c.groups.counts(p, x)
	case r.Kind == model.KindGateway:
		return c.inGateway(p, x.Code)
	case r.Kind == model.KindEnvironment && !r.HasID:
		return c.every
	case r.Kind == model.KindEnvironment:
		_, used := c.built.Base.Environments[r.ID.Name]
		return c.shown[r.ID.Name] && (x.Code == load.CodeLoadName || !used && leavesOut(p, x.Code))
	case r.Kind == model.KindLabelDefinition, r.Kind == model.KindGroup, r.Kind == model.KindGroupOverride:
		return c.groups != nil && c.groups.counts(p, x)
	}
	return false
}

// inGateway reports whether an error in a Gateway counts.
func (c *listConcerns) inGateway(p place, code finding.Code) bool {
	if strings.HasPrefix(string(code), "LOAD_") || code == load.CodeSourceKind || code == schema.CodeSchema {
		return true
	}
	return c.groups != nil && (has(p.at, "spec", "apis") || has(p.at, "spec", "bundles")) &&
		(code == codeRefNotFound || code == resolve.CodeLabelReserved || strings.HasPrefix(string(code), "SELECTOR_"))
}
