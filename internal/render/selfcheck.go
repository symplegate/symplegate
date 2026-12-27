package render

import (
	"maps"
	"slices"
	"strings"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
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
		count := map[string]int{}
		copies := 0 // of every route for a preflight, in front of all routes
		for _, c := range chains {
			if len(c.settings) > 0 {
				copies = 1
			}
		}
		others := false // whether one of the routes themselves came already
		for _, r := range host.Routes {
			name, preflight := strings.CutSuffix(r.Name, preflightSuffix)
			if preflight && others {
				b.fail(file, rc.Name, "holds the route "+r.Name+" of "+host.Name+" behind another one that could fit")
			}
			c, known := chains[name]
			if !known || !runs(slots, host.TypedPerFilterConfig, r.TypedPerFilterConfig, c) {
				b.fail(file, rc.Name, "does not run the policies of the route "+r.Name+" of "+host.Name+" as resolved")
			}
			others = others || !preflight && name != ""
			count[r.Name]++
		}
		for name := range chains {
			if count[name] != 1 || name != "" && count[name+preflightSuffix] != copies {
				b.fail(file, rc.Name, "does not hold every route of "+host.Name+" once")
			}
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
// and in the order of each direction, with these configurations of the
// virtual host and of the route: the filters by slot, and on the route what
// a filter reads from it.
func runs(slots []string, host, own map[string]*anypb.Any, c chain) bool {
	var run []*core.TypedExtensionConfig
	var at []string // the slot of each
	for _, slot := range slots {
		below, _, ok := filtersOf(host[slot])
		if !ok {
			return false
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
		for len(at) < len(run) {
			at = append(at, slot)
		}
	}
	settings := map[string]*anypb.Any{}
	for name, config := range own {
		if !slices.Contains(slots, name) {
			settings[name] = config
		}
	}
	if !maps.EqualFunc(settings, c.settings, func(a, b *anypb.Any) bool { return proto.Equal(a, b) }) {
		return false
	}
	for name := range host {
		if !slices.Contains(slots, name) {
			return false // Envoy would ignore it, or take it for every route
		}
	}
	acts := map[string][]string{} // the names of the filters by direction
	for k, f := range run {
		i := slices.IndexFunc(c.filters, func(o *core.TypedExtensionConfig) bool { return proto.Equal(o, f) })
		if i < 0 {
			return false
		}
		p := c.parts[i]
		if p.instance.Adapter.Name == model.TypeExtProc && f.Name != at[k] {
			return false // the line of a policy that fails would miss it
		}
		for _, d := range p.directions() {
			acts[d] = append(acts[d], p.name())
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
// direction, in their order, and "" for an instance that lacks its filter.
func (c chain) names(order []*resolve.Instance, direction string) []string {
	var out []string
	for _, i := range filtered(order) {
		name := ""
		for _, p := range c.parts {
			if p.instance == i && slices.Contains(p.directions(), direction) {
				name = p.name()
			}
		}
		out = append(out, name)
	}
	return out
}

// checkClusters makes sure that every cluster that a resource names is there.
// Envoy accepts a filter that names a missing one. The groups of the slice have
// checked their own.
func (b *builder) checkClusters(groups []*State) {
	known := map[string]bool{}
	for _, s := range append([]*State{&b.State}, groups...) {
		for _, c := range s.Files[clustersFile] {
			known[c.GetName()] = true
		}
	}
	for _, file := range slices.Sorted(maps.Keys(b.Files)) {
		for _, r := range b.Files[file] {
			b.walk(file, r, func(at protopath.Values) {
				last := at.Index(-1)
				if f := last.Step.FieldDescriptor(); last.Step.Kind() == protopath.FieldAccessStep && f.Kind() == protoreflect.StringKind &&
					(f.Name() == "cluster" || f.Name() == "cluster_name") && !known[last.Value.String()] {
					b.fail(file, r.GetName(), "names the missing cluster "+last.Value.String())
				}
			})
		}
	}
}

// walk calls f for every value in a resource, also for those of the messages
// in fields for any type.
func (b *builder) walk(file string, r Resource, f func(protopath.Values)) {
	err := protorange.Options{Stable: true}.Range(r.ProtoReflect(), func(at protopath.Values) error {
		f(at)
		return nil
	}, nil)
	if err != nil {
		b.fail(file, r.GetName(), "cannot be read")
	}
}
