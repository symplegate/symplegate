package render

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// chain is a route chain with the filters of its policies.
type chain struct {
	*resolve.Chain
	parts   []part
	filters []*core.TypedExtensionConfig // one per part
	// settings are the messages that a filter, by its name, reads from the
	// route itself.
	settings map[string]*anypb.Any
}

// chains builds the filters of the route chains of an API, for a route file.
func (b *builder) chains(file string, a *resolve.API) []chain {
	var out []chain
	for _, c := range a.Chains {
		r := chain{Chain: c, parts: sequence(c)}
		for _, p := range r.parts {
			i, in := p.instance, b.input(file, a, c, p)
			r.filters = append(r.filters, &core.TypedExtensionConfig{Name: p.name(), TypedConfig: in.pack(builds[i.Adapter.Name](in))})
			if i.Adapter.Name == corsAdapter {
				set(&r.settings, p.name(), in.pack(corsPolicy(i.Config)))
			}
		}
		out = append(out, r)
	}
	return out
}

// input returns what the adapter of a part of a route chain works with.
func (b *builder) input(file string, a *resolve.API, c *resolve.Chain, p part) input {
	return input{
		id: p.instance.ID, directions: p.directions(), api: a, instance: p.instance, chain: c, config: p.instance.Config,
		pack:     func(m message) *anypb.Any { return b.pack(file, apiRef(a), m) },
		remote:   func(u upstream) { b.add(clustersFile, b.hostCluster(u.remoteName(), u, u.tlsContext())) },
		service:  func(name string) { b.add(clustersFile, b.serviceCluster(name)) },
		document: b.document,
	}
}

// fill writes the chains into the virtual host of an API and returns how many
// slots they need. The virtual host gets the chain of the default route, the
// last one, and every route, in the order of the chains, only what differs
// from it. A route that states nothing therefore has the policies of the API.
// The limit of the clients stands at the virtual host whichever route has it:
// a filter that a route states has counters of its own, but a client has one
// quota for all routes together.
func (b *builder) fill(file string, host *route.VirtualHost, routes []*route.Route, chains []chain) int {
	parts := make([][]part, len(chains))
	for i, c := range chains {
		parts[i] = c.parts
	}
	count, at := assign(parts)
	// configs holds what a chain has in each slot, nil for nothing.
	configs := make([][]*anypb.Any, len(chains))
	for i, c := range chains {
		configs[i] = make([]*anypb.Any, count)
		for k, f := range c.filters {
			if c.parts[k].instance.Adapter.Name == model.TypeExtProc {
				// Envoy keeps how the calls of a service went under the name of
				// its filter, where the line of a policy that fails looks.
				f.Name = slotName(at[i][k])
			}
			configs[i][at[i][k]] = b.pack(file, host.Name, &filterchain.FilterChainConfigPerRoute{
				FilterChain: &filterchain.FilterChain{Filters: []*core.TypedExtensionConfig{f}},
			})
		}
	}
	for i, c := range chains {
		namePolicies(routes[i], c.parts, at[i])
	}
	base := slices.Clone(configs[len(chains)-1])
	for i, c := range chains {
		for k, p := range c.parts {
			if slot := at[i][k]; base[slot] == nil && p.instance.Adapter.Name == contractAdapter {
				base[slot] = configs[i][slot]
			}
		}
	}
	for slot := range count {
		name := slotName(slot)
		if base[slot] != nil {
			set(&host.TypedPerFilterConfig, name, base[slot])
		}
		for i, r := range routes {
			switch own := configs[i][slot]; {
			case own == nil && base[slot] != nil:
				set(&r.TypedPerFilterConfig, name, b.pack(file, host.Name, &route.FilterConfig{Disabled: true}))
			case own != nil && (base[slot] == nil || !bytes.Equal(own.Value, base[slot].Value)):
				set(&r.TypedPerFilterConfig, name, own)
			}
		}
	}
	return count
}

// namePolicies writes into the metadata of a route which custom policy runs
// in which slot, for the line of a policy that fails. It names the whole
// chain, because Envoy does not add what the virtual host states.
func namePolicies(r *route.Route, parts []part, slots []int) {
	policies := map[string]*structpb.Value{}
	for i, p := range parts {
		if name := p.instance.Adapter.Name; name == model.TypeWasm || name == model.TypeExtProc {
			policies[slotName(slots[i])] = structpb.NewStringValue(versioned(p.instance.Definition))
		}
	}
	if len(policies) > 0 {
		r.Metadata.FilterMetadata[metadataKey].Fields["policies"] = structpb.NewStructValue(&structpb.Struct{Fields: policies})
	}
}

func set(configs *map[string]*anypb.Any, name string, config *anypb.Any) {
	if *configs == nil {
		*configs = map[string]*anypb.Any{}
	}
	(*configs)[name] = config
}

// slotName returns the name of a slot, counted from 0.
func slotName(slot int) string { return fmt.Sprintf("slot-%02d", slot+1) }

// groupRoutesName returns the name of the routes of a group. A group with
// more slots than others has another one: the agent writes the routes before
// the listener, and the old listener, which lacks the new slots, must keep
// its old routes until it is replaced.
func groupRoutesName(path string, slots int) string {
	if slots == minSlots {
		return groupName(path)
	}
	return resourceName(path, strconv.Itoa(slots))
}
