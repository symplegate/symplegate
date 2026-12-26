package resolve

import (
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/model"
)

// Route returns the declared route of an API that a request uses, nil for the
// default route (spec 002, Route selection): of those that match the method
// and the path, the first in the order of the resolved model, which has the
// longest path and, for one path, those with methods first. A route that a
// SCHEMA finding leaves out is passed over.
func Route(a *model.API, method, path string) *model.Route {
	routes := slices.DeleteFunc(slices.Clone(a.Routes.V), func(r *model.Route) bool { return r.Unknown })
	var best *model.Route
	var key RouteKey
	for i, k := range routeKeys(routes) {
		if serves(routes[i], method, path) && (best == nil || k.Compare(key) < 0) {
			best, key = routes[i], k
		}
	}
	return best
}

// serves reports whether a route matches a request, as Envoy's
// path_separated_prefix does: the path of the route is that of the request or
// is followed there by "/".
func serves(r *model.Route, method, path string) bool {
	rest, ok := strings.CutPrefix(path, r.RoutePath.V)
	if !ok || rest != "" && rest[0] != '/' && r.RoutePath.V != "/" {
		return false
	}
	methods, _ := Strings(r.Methods)
	return len(methods) == 0 || slices.Contains(methods, method)
}
