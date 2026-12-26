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

// ingressRoutes returns the routes of the public listener: one virtual host
// per API, which passes everything on to the listener of its group. No host
// fits a request for any other API.
func ingressRoutes(apis []*resolve.API) *route.RouteConfiguration {
	return &route.RouteConfiguration{
		Name:                   ingressName,
		RequestHeadersToRemove: []string{"x-forwarded-host"},
		VirtualHosts: virtualHosts(apis, func(a *resolve.API) []*route.Route {
			return []*route.Route{{
				Match: &route.RouteMatch{PathSpecifier: &route.RouteMatch_Prefix{Prefix: "/"}},
				Action: &route.Route_Route{Route: &route.RouteAction{
					ClusterSpecifier: &route.RouteAction_Cluster{Cluster: resourceName(hairpin, a.Group.Path)},
					Timeout:          seconds(0),
				}},
			}}
		}),
	}
}

// groupRoutes returns the routes of the APIs of a group.
func groupRoutes(name string, apis []*resolve.API) *route.RouteConfiguration {
	return &route.RouteConfiguration{
		Name: name,
		// Many backends treat /admin;x=1 like /admin, so it must use the same
		// route.
		IgnorePathParametersInPathMatching: true,
		VirtualHosts: virtualHosts(apis, func(a *resolve.API) []*route.Route {
			var out []*route.Route
			for _, c := range a.Chains {
				out = append(out, apiRoute(a, c))
			}
			return out
		}),
	}
}

// virtualHosts returns one virtual host per API, sorted by name.
func virtualHosts(apis []*resolve.API, routes func(*resolve.API) []*route.Route) []*route.VirtualHost {
	var out []*route.VirtualHost
	for _, a := range apis {
		out = append(out, &route.VirtualHost{Name: resourceName(a.Group.Path, a.API.Name), Domains: []string{a.API.Host.V}, Routes: routes(a)})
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
