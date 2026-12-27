package render

import (
	"cmp"
	"slices"
	"strings"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// groupRoutes returns the routes of the APIs of a group with their policies,
// the number of slots that its listener needs, and for the self-check the
// chains by the names of the virtual host and of the route.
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
		// The route without a name has what the virtual host states.
		named := map[string]chain{"": chains[len(chains)-1]}
		var routes []*route.Route
		for _, c := range chains {
			r := apiRoute(a, c.Chain)
			routes = append(routes, r)
			named[r.Name] = c
		}
		b.fill(file, h, routes, chains)
		h.Routes = append([]*route.Route{emptySegment()}, routes...)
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
// many backends read /;x/admin as /admin, but Envoy compares it as //admin.
func emptySegment() *route.Route {
	return &route.Route{
		Match: &route.RouteMatch{PathSpecifier: &route.RouteMatch_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: ".*//.*"}}},
		Action: &route.Route_DirectResponse{DirectResponse: &route.DirectResponseAction{
			Status: 400, Body: &core.DataSource{Specifier: &core.DataSource_InlineString{InlineString: "gateway_error"}},
		}},
	}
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

// apiRoute returns the route of a route chain to the backend of its API.
func apiRoute(a *resolve.API, c *resolve.Chain) *route.Route {
	u := parseUpstream(a.API.Upstream.V)
	action := &route.RouteAction{
		ClusterSpecifier: &route.RouteAction_Cluster{Cluster: upstreamName(a)},
		Timeout:          seconds(15),
	}
	if a.API.HostHeader.V != "preserve" {
		action.HostRewriteSpecifier = &route.RouteAction_HostRewriteLiteral{HostRewriteLiteral: u.hostHeader()}
		action.AppendXForwardedHost = true
	}
	if u.path != "" {
		action.RegexRewrite = &matcher.RegexMatchAndSubstitute{Pattern: &matcher.RegexMatcher{Regex: "^/"}, Substitution: u.path + "/"}
	}
	return &route.Route{
		Name:   apiRef(a) + " " + c.Name(),
		Match:  match(c),
		Action: &route.Route_Route{Route: action},
		Metadata: &core.Metadata{FilterMetadata: map[string]*structpb.Struct{
			"gatewright": {Fields: map[string]*structpb.Value{"api": structpb.NewStringValue(apiRef(a))}},
		}},
	}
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
		m.Headers = []*route.HeaderMatcher{{
			Name: ":method",
			HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
				MatchPattern: &matcher.StringMatcher_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: strings.Join(methods, "|")}},
			}},
		}}
	}
	return m
}
