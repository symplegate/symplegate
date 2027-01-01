package render

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/symplegate/symplegate/internal/resolve"
)

// groupRoutes returns the routes of the APIs of a group with their policies,
// the number of slots that its listener needs, and for the self-check the
// chains by the names of the virtual host and of the route, without copies.
func (b *builder) groupRoutes(apis []*resolve.API) (rc *route.RouteConfiguration, slots int, want map[string]map[string]chain) {
	needed := 0
	for _, a := range apis {
		var routes [][]part
		for _, c := range a.Chains {
			routes = append(routes, sequence(c))
		}
		count, _ := assign(routes)
		needed = max(needed, count)
	}
	slots = slotCount(needed)
	name := groupRoutesName(apis[0].Group.Path, slots)
	file := routesFile(name)
	want = map[string]map[string]chain{}
	hosts := virtualHosts(apis, func(a *resolve.API, h *route.VirtualHost) {
		chains := b.chains(file, a)
		byDefault := chains[len(chains)-1]
		var routes []*route.Route
		for _, c := range chains {
			routes = append(routes, apiRoute(a, c))
		}
		b.fill(file, h, routes, chains)
		h.Routes = []*route.Route{emptySegment(routes[len(routes)-1])}
		// A preflight uses the chain of the method that it asks for, also if a
		// route lists OPTIONS or has no policy for CORS itself.
		if slices.ContainsFunc(chains, func(c chain) bool { return len(c.settings) > 0 }) {
			for i, r := range routes {
				h.Routes = append(h.Routes, preflight(r, chains[i].Chain))
			}
		}
		byDefault.settings = nil // see emptySegment
		named := map[string]chain{"": byDefault}
		for i, r := range routes {
			named[r.Name] = chains[i]
		}
		h.Routes = append(h.Routes, routes...)
		want[h.Name] = named
	})
	return &route.RouteConfiguration{
		Name: name,
		// Many backends treat /admin;x=1 like /admin, so it must use the same
		// route.
		IgnorePathParametersInPathMatching: true,
		VirtualHosts:                       hosts,
	}, slots, want
}

// emptySegment refuses a path with a segment that holds only path parameters:
// many backends read /;x/admin as /admin, but Envoy compares it as //admin. A
// path of nothing but slashes is no such one: Envoy leaves two of them.
// The policies of the default route run before it answers. What a filter reads
// from the route itself is left out, because Envoy reads none of it for an
// answer of its own.
func emptySegment(byDefault *route.Route) *route.Route {
	out := &route.Route{
		Match:    &route.RouteMatch{PathSpecifier: &route.RouteMatch_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: ".*//.+|.+//"}}},
		Metadata: byDefault.Metadata,
		Action: &route.Route_DirectResponse{DirectResponse: &route.DirectResponseAction{
			Status: 400, Body: inline("gateway_error"),
		}},
	}
	for name, config := range byDefault.TypedPerFilterConfig {
		if _, off, ok := filtersOf(config); ok && off {
			set(&out.TypedPerFilterConfig, name, config)
		}
	}
	return out
}

// preflightSuffix ends the name of the copy of a route for the question of a
// browser whether it may send a request to the route.
const preflightSuffix = " preflight"

// preflight returns the copy of a route for a preflight, which asks for one of
// its methods.
func preflight(r *route.Route, c *resolve.Chain) *route.Route {
	// The filter for CORS takes a request with an empty header for no
	// preflight, so it would pass here without the policies of its own route.
	filled := func(name string) *route.HeaderMatcher {
		return &route.HeaderMatcher{Name: name, HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
			MatchPattern: &matcher.StringMatcher_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: ".+"}},
		}}}
	}
	asked := filled("access-control-request-method")
	if len(r.Match.Headers) > 0 {
		methods, _ := resolve.Strings(c.Route.Methods)
		asked = oneOf(asked.Name, methods)
	}
	out := proto.CloneOf(r)
	out.Name += preflightSuffix
	out.Match.Headers = []*route.HeaderMatcher{
		{Name: ":method", HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
			MatchPattern: &matcher.StringMatcher_Exact{Exact: "OPTIONS"},
		}}},
		filled("origin"),
		asked,
	}
	return out
}

// virtualHosts returns one virtual host per API, sorted by name. fill gives
// each its routes.
func virtualHosts(apis []*resolve.API, fill func(*resolve.API, *route.VirtualHost)) []*route.VirtualHost {
	var out []*route.VirtualHost
	for _, a := range apis {
		h := &route.VirtualHost{Name: resourceName(a.Group.Path, a.API.Name), Domains: []string{a.API.Host.V}}
		fill(a, h)
		out = append(out, h)
	}
	slices.SortFunc(out, func(x, y *route.VirtualHost) int { return cmp.Compare(x.Name, y.Name) })
	return out
}

// apiRoute returns the route of a route chain, to the backend of its API or
// to another address.
func apiRoute(a *resolve.API, c chain) *route.Route {
	from := "/"
	if c.Route != nil {
		from = c.Route.RoutePath.V
	}
	out := &route.Route{Name: apiRef(a) + " " + c.Name(), Match: match(c.Chain), Metadata: chainMetadata(a, c.Chain)}
	o := options(c.Chain)
	if r := o.redirect(from); r != nil {
		out.Action = &route.Route_Redirect{Redirect: r}
	} else {
		out.Action = &route.Route_Route{Route: backend(a, from, o)}
	}
	for _, name := range slices.Sorted(maps.Keys(c.settings)) {
		set(&out.TypedPerFilterConfig, name, c.settings[name])
		// The answer depends on the origin of the page.
		out.ResponseHeadersToAdd = []*core.HeaderValueOption{header("vary", "origin", core.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD)}
		// Envoy replaces only the headers that the policy sets, so those of the
		// backend could allow more than the policy.
		out.ResponseHeadersToRemove = []string{"access-control-allow-credentials", "access-control-allow-origin", "access-control-expose-headers"}
	}
	return out
}

// backend returns the action of a route with the path from that leads to the
// backend of its API.
func backend(a *resolve.API, from string, o routeOptions) *route.RouteAction {
	u := parseUpstream(a.API.Upstream.V)
	out := &route.RouteAction{
		ClusterSpecifier: &route.RouteAction_Cluster{Cluster: upstreamName(a)},
		Timeout:          seconds(15),
	}
	if a.API.HostHeader.V != "preserve" {
		out.HostRewriteSpecifier = &route.RouteAction_HostRewriteLiteral{HostRewriteLiteral: u.hostHeader()}
		out.AppendXForwardedHost = true
	}
	if u.path != "" || o.Rewrite.Path != "" {
		out.RegexRewrite = rewrite(from, o.Rewrite.Path, u.path)
	}
	o.apply(out)
	return out
}

// chainMetadata returns what the listener of the group reads from a route.
func chainMetadata(a *resolve.API, c *resolve.Chain) *core.Metadata {
	fields := map[string]*structpb.Value{"api": structpb.NewStringValue(apiRef(a))}
	if headers, ok := logged(c); ok {
		fields["log"] = structpb.NewStringValue(headers)
	}
	if soapFaults(c) {
		fields["soap"] = structpb.NewBoolValue(true)
	}
	return routeMetadata(fields)
}

// metadataKey is the name under which spg keeps metadata of its own.
const metadataKey = "symplegate"

func routeMetadata(fields map[string]*structpb.Value) *core.Metadata {
	return &core.Metadata{FilterMetadata: map[string]*structpb.Struct{metadataKey: {Fields: fields}}}
}

// match returns which requests use a route.
func match(c *resolve.Chain) *route.RouteMatch {
	m := &route.RouteMatch{PathSpecifier: &route.RouteMatch_Prefix{Prefix: "/"}}
	if c.Route == nil {
		return m
	}
	if path := c.Route.RoutePath.V; path != "/" {
		m.PathSpecifier = &route.RouteMatch_PathSeparatedPrefix{PathSeparatedPrefix: path}
	}
	if methods, _ := resolve.Strings(c.Route.Methods); len(methods) > 0 {
		m.Headers = []*route.HeaderMatcher{oneOf(":method", methods)}
	}
	return m
}

// oneOf fits a header with one of the methods as its value.
func oneOf(name string, methods []string) *route.HeaderMatcher {
	return &route.HeaderMatcher{Name: name, HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
		MatchPattern: &matcher.StringMatcher_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: strings.Join(methods, "|")}},
	}}}
}
