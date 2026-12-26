package render

import (
	"slices"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// selfCheck computes from the messages which filters Envoy runs on every
// route of a group and compares them with the resolved chains (spec 003,
// Self-check). It knows nothing of how the slots were assigned. want holds
// the chains by the names of the virtual host and of the route.
func (b *builder) selfCheck(l *listener.Listener, rc *route.RouteConfiguration, want map[string]map[string]chain) {
	file := routesFile(rc.Name)
	slots, ok := slotsOf(l, rc.Name)
	if !ok {
		b.fail(listenersFile, l.Name, "does not use the routes "+rc.Name)
	}
	for _, host := range rc.VirtualHosts {
		chains := want[host.Name]
		for _, r := range host.Routes {
			c, known := chains[r.Name]
			if !known || !runs(slots, host.TypedPerFilterConfig, r.TypedPerFilterConfig, c) {
				b.fail(file, rc.Name, "does not run the policies of the route "+r.Name+" of "+host.Name+" as resolved")
			}
		}
		if len(host.Routes) != len(chains) {
			b.fail(file, rc.Name, "does not hold every route of "+host.Name+" once")
		}
	}
	if len(rc.VirtualHosts) != len(want) {
		b.fail(file, rc.Name, "does not hold every API once")
	}
}

// slotsOf returns the names of the slots of the listener of a group in their
// order, false if it does not use the routes.
func slotsOf(l *listener.Listener, routes string) ([]string, bool) {
	m := &hcm.HttpConnectionManager{}
	if err := l.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(m); err != nil || m.GetRds().GetRouteConfigName() != routes {
		return nil, false
	}
	var out []string
	for _, f := range m.HttpFilters {
		if f.GetTypedConfig().MessageIs(&filterchain.FilterChainConfig{}) {
			out = append(out, f.Name)
		}
	}
	return out, true
}

// runs reports whether Envoy runs exactly the filters of a chain, each once
// and in the order of each direction, with these configurations per slot of
// the virtual host and of the route.
func runs(slots []string, host, own map[string]*anypb.Any, c chain) bool {
	var run []*core.TypedExtensionConfig
	for _, slot := range slots {
		below, off, ok := filtersOf(host[slot])
		if !ok || off {
			return false // nothing disables a slot for the whole API
		}
		above, off, ok := filtersOf(own[slot])
		switch {
		case !ok:
			return false
		case off:
			continue
		}
		for _, f := range below {
			if !slices.ContainsFunc(above, func(o *core.TypedExtensionConfig) bool { return o.Name == f.Name }) {
				run = append(run, f)
			}
		}
		run = append(run, above...)
	}
	for _, configs := range []map[string]*anypb.Any{host, own} {
		for name := range configs {
			if !slices.Contains(slots, name) {
				return false // Envoy would ignore it
			}
		}
	}
	if len(run) != len(c.filters) {
		return false
	}
	acts := map[string][]string{} // the names of the filters by direction
	for _, f := range run {
		i := slices.IndexFunc(c.filters, func(o *core.TypedExtensionConfig) bool { return proto.Equal(o, f) })
		if i < 0 {
			return false
		}
		for _, d := range c.parts[i].directions() {
			acts[d] = append(acts[d], f.Name)
		}
	}
	slices.Reverse(acts[model.Response])
	return slices.Equal(acts[model.Request], c.names(c.Request, model.Request)) &&
		slices.Equal(acts[model.Response], c.names(c.Response, model.Response))
}

// filtersOf returns the filters that a virtual host or a route states for a
// slot, and whether it disables the slot. ok is false for anything else.
func filtersOf(config *anypb.Any) (filters []*core.TypedExtensionConfig, off, ok bool) {
	if config == nil {
		return nil, false, true
	}
	list, disabled := &filterchain.FilterChainConfigPerRoute{}, &route.FilterConfig{}
	if config.UnmarshalTo(list) == nil {
		return list.GetFilterChain().GetFilters(), false, true
	}
	return nil, true, config.UnmarshalTo(disabled) == nil && disabled.Disabled
}

// names returns the names of the filters that act for the instances of a
// direction, in their order.
func (c chain) names(order []*resolve.Instance, direction string) []string {
	var out []string
	for _, i := range order {
		for k, p := range c.parts {
			if p.instance == i && slices.Contains(p.directions(), direction) {
				out = append(out, c.filters[k].Name)
			}
		}
	}
	return out
}
