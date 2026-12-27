package render

import (
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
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
		VirtualHosts: virtualHosts(apis, func(a *resolve.API, h *route.VirtualHost) {
			var soap *core.Metadata
			if soapFaults(a.Chains[len(a.Chains)-1]) {
				soap = routeMetadata(map[string]*structpb.Value{"soap": structpb.NewBoolValue(true)})
			}
			h.Routes = []*route.Route{{
				Metadata: soap,
				Match:    &route.RouteMatch{PathSpecifier: &route.RouteMatch_Prefix{Prefix: "/"}},
				Action: &route.Route_Route{Route: &route.RouteAction{
					ClusterSpecifier: &route.RouteAction_Cluster{Cluster: resourceName(hairpin, a.Group.Path)},
					Timeout:          seconds(0),
				}},
			}}
		}),
	}
}
