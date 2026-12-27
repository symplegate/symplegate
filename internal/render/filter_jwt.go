package render

import (
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	jwt "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/jwt_authn/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
)

func buildJWT(in input) message {
	config := decode[struct {
		Issuer    string
		Audiences []string
		JwksURI   string
		Forward   bool
	}](in.config)
	host, uri := parseRemote(config.JwksURI)
	in.remote(host)
	keys := &core.HttpUri{
		Uri:              uri,
		HttpUpstreamType: &core.HttpUri_Cluster{Cluster: host.remoteName()},
		Timeout:          seconds(5),
	}
	return &jwt.JwtAuthentication{
		Providers: map[string]*jwt.JwtProvider{
			"jwt": {
				Issuer:    config.Issuer,
				Audiences: config.Audiences,
				JwksSourceSpecifier: &jwt.JwtProvider_RemoteJwks{RemoteJwks: &jwt.RemoteJwks{
					HttpUri:       keys,
					CacheDuration: seconds(300),
					// Otherwise requests fetch the keys and wait for them whenever
					// the cache runs out. While there are no keys they still do.
					AsyncFetch: &jwt.JwksAsyncFetch{FailedRefetchDuration: seconds(5)},
				}},
				// Without it Envoy also takes a token from the query, which is in
				// the logs of every proxy.
				FromHeaders:       []*jwt.JwtHeader{{Name: "authorization", ValuePrefix: "Bearer "}},
				RequireExpiration: true,
				ClockSkewSeconds:  60,
				Forward:           config.Forward,
			},
			// No client can send this header, so the answer is 401. Envoy does
			// not accept a provider without keys, but never fetches these.
			"none": {
				JwksSourceSpecifier: &jwt.JwtProvider_RemoteJwks{RemoteJwks: &jwt.RemoteJwks{HttpUri: keys}},
				FromHeaders:         []*jwt.JwtHeader{{Name: ":none"}},
			},
		},
		// Envoy finds "Bearer " anywhere in the header, so the backend could
		// read another token than the one that was checked. A request that no
		// rule fits would pass.
		Rules: []*jwt.RequirementRule{
			requirement("jwt", &route.HeaderMatcher{Name: "authorization", HeaderMatchSpecifier: &route.HeaderMatcher_StringMatch{StringMatch: &matcher.StringMatcher{
				MatchPattern: &matcher.StringMatcher_SafeRegex{SafeRegex: &matcher.RegexMatcher{Regex: `Bearer +[A-Za-z0-9_.-]+`}},
			}}}),
			requirement("none"),
		},
		// Envoy would repeat the URL of the request in WWW-Authenticate.
		StripFailureResponse: true,
	}
}

// requirement asks for a token of a provider if the headers match.
func requirement(provider string, headers ...*route.HeaderMatcher) *jwt.RequirementRule {
	return &jwt.RequirementRule{
		Match: &route.RouteMatch{PathSpecifier: &route.RouteMatch_Prefix{Prefix: "/"}, Headers: headers},
		RequirementType: &jwt.RequirementRule_Requires{Requires: &jwt.JwtRequirement{
			RequiresType: &jwt.JwtRequirement_ProviderName{ProviderName: provider},
		}},
	}
}
