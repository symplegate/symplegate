package validate

import (
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

var (
	codeAPIHostDuplicate  = finding.Define("API_HOST_DUPLICATE", finding.Error, "Two APIs use the same host.")
	codeAPIRouteDuplicate = finding.Define("API_ROUTE_DUPLICATE", finding.Error, "Two routes of an API have the same path and share a method.")
	codeAPIRoutePath      = finding.Define("API_ROUTE_PATH", finding.Error, "A route path has a form that the gateway could never match or that lets a client avoid the policies of the route, or has more than 200 characters.")
	codeAPIEnvironment    = finding.Define("API_ENVIRONMENT", finding.Error, "An API lists an environment that does not exist.")
	codeAPIUpstreamTLS    = finding.Define("API_UPSTREAM_TLS", finding.Error, "An API sets `upstreamTls` although its backend uses `http`, gives its client certificate a version that the secret store cannot have, or names a file in `ca` that is no file of CA certificates.")
)

// apiHostDuplicate reports two APIs with the same host, across all groups:
// on the base whatever their environments, in an environment among the
// APIs that exist in it.
func apiHostDuplicate(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	byHost := map[string][]occurrence{}
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if a.Host.Set() {
				byHost[a.Host.V] = append(byHost[a.Host.V], occurrence{node: a.Host.Node, units: g.Units, path: a.Host.Path, ref: g.Path + ":" + a.Name})
			}
		}
	}
	return duplicates(codeAPIHostDuplicate, byHost, func(o, other occurrence) string {
		return o.path + ": api " + other.ref + " has the same host"
	})
}

// apiRouteDuplicate reports a route with the same path as an earlier route
// of its API and an overlapping method, at its path, naming the first such
// route. A route without methods overlaps every route of its path.
func apiRouteDuplicate(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if !a.Routes.Set() {
				continue
			}
			for i, r := range a.Routes.V {
				if n := duplicated(a.Routes.V, i); n >= 0 {
					out = append(out, at(codeAPIRouteDuplicate, r.RoutePath.Node, g.Units, "%s: the same path as %s, with an overlapping method", r.RoutePath.Path, a.Routes.V[n].Path))
				}
			}
		}
	}
	return out
}

// duplicated returns the index of the first route that the route at i
// duplicates, -1 if there is none.
func duplicated(routes []*model.Route, i int) int {
	r := routes[i]
	if r.Unknown || !r.RoutePath.Set() {
		return -1
	}
	return slices.IndexFunc(routes[:i], func(earlier *model.Route) bool {
		return !earlier.Unknown && earlier.RoutePath.Set() && earlier.RoutePath.V == r.RoutePath.V && overlap(earlier, r)
	})
}

func overlap(a, b *model.Route) bool {
	if a.Methods.Node == nil || b.Methods.Node == nil {
		return true
	}
	for _, m := range a.Methods.V {
		if slices.ContainsFunc(b.Methods.V, func(n model.Value[string]) bool { return n.V == m.V }) {
			return true
		}
	}
	return false
}

// apiRoutePath reports a route whose path has a form that Envoy could never
// match or that lets a client avoid the policies of the route (spec 003,
// Routes).
func apiRoutePath(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			for _, r := range a.Routes.V {
				if r.Unknown || !r.RoutePath.Set() {
					continue
				}
				if fault := pathFault(r.RoutePath.V); fault != "" {
					out = append(out, at(codeAPIRoutePath, r.RoutePath.Node, g.Units, "%s: %s", r.RoutePath.Path, fault))
				}
			}
		}
	}
	return out
}

// pathFault returns what is wrong with the path of a route, the first fault
// from the left, "" if nothing is. The path starts with "/".
func pathFault(path string) string {
	if path == "/" {
		return ""
	}
	segments := strings.Split(path[1:], "/")
	for i, s := range segments {
		switch {
		case s == "" && i == len(segments)-1:
			return `must not end with "/"`
		case s == "":
			return `must not hold "//"`
		case s == "." || s == "..":
			return "must not hold the segment " + quote(s)
		}
		for _, c := range s {
			switch {
			case c == '{' || c == '}':
				return "must not hold " + quote(string(c)) + ": a path is a prefix without templates"
			case c == '*':
				return `must not hold "*": a path is a prefix without wildcards`
			case !unreserved(c):
				return "must not hold " + quote(string(c)) + "; a path holds only letters, digits and - . _ ~ between its slashes"
			}
		}
	}
	if len(path) > 200 {
		return "must have at most 200 characters"
	}
	return ""
}

// unreserved reports whether a character is one that RFC 3986 calls
// unreserved: Envoy compares it in one form only, however a client sends it.
func unreserved(c rune) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.ContainsRune("-._~", c)
}

// apiEnvironment reports an environment of an API that does not exist.
func apiEnvironment(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if !a.Environments.Set() {
				continue
			}
			for _, e := range a.Environments.V {
				if e.Set() && ix.EnvironmentNamed(e.V) == index.NotFound {
					out = append(out, at(codeAPIEnvironment, e.Node, g.Units, "%s: environment %q does not exist", e.Path, e.V))
				}
			}
		}
	}
	return out
}

// upstreamTLS reports upstreamTls with an http upstream, at the key
// upstreamTls, with the upstream as the part that may come from an
// override, and a client certificate version below 1.
func upstreamTLS(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			tls := a.UpstreamTLS
			if !tls.Set() {
				continue
			}
			if a.Upstream.Set() && strings.HasPrefix(a.Upstream.V, "http://") {
				f := at(codeAPIUpstreamTLS, tls.Key, g.Units, "%s: needs an https upstream", tls.Path)
				f.Parts = []finding.Position{pos(a.Upstream.Node)}
				out = append(out, f)
			}
			if v, ok := certificateVersion(tls); ok && v.V < 1 {
				out = append(out, at(codeAPIUpstreamTLS, v.Node, g.Units, "%s: must be 1 or more", v.Path))
			}
		}
	}
	return out
}

// upstreamTLSStore reports a client certificate version of 1 or more in an
// environment whose secret store has no versions.
func upstreamTLSStore(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	if !versionless(ix.Environment) {
		return nil
	}
	var out []finding.Finding
	for _, g := range sortedGroups(ix) {
		for _, a := range apis(ix, g) {
			if v, ok := certificateVersion(a.UpstreamTLS); ok && v.V >= 1 {
				out = append(out, at(codeAPIUpstreamTLS, v.Node, g.Units, "%s: only a vault secret store has versions", v.Path))
			}
		}
	}
	return out
}

func certificateVersion(tls model.Value[*model.UpstreamTLS]) (model.Value[int64], bool) {
	if !tls.Set() || !tls.V.ClientCertificate.Set() {
		return model.Value[int64]{}, false
	}
	v := tls.V.ClientCertificate.V.Version
	return v, v.Set()
}
