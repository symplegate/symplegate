package render

import (
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	jwt "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/jwt_authn/v3"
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
	return &jwt.JwtAuthentication{
		Providers: map[string]*jwt.JwtProvider{"jwt": {
			Issuer:    config.Issuer,
			Audiences: config.Audiences,
			JwksSourceSpecifier: &jwt.JwtProvider_RemoteJwks{RemoteJwks: &jwt.RemoteJwks{
				HttpUri: &core.HttpUri{
					Uri:              uri,
					HttpUpstreamType: &core.HttpUri_Cluster{Cluster: host.remoteName()},
					Timeout:          seconds(5),
				},
				CacheDuration: seconds(300),
				// Otherwise requests fetch the keys and wait for them.
				AsyncFetch: &jwt.JwksAsyncFetch{FailedRefetchDuration: seconds(5)},
			}},
			// Without it Envoy also takes a token from the query, which is in
			// the logs of every proxy.
			FromHeaders:       []*jwt.JwtHeader{{Name: "authorization", ValuePrefix: "Bearer "}},
			RequireExpiration: true,
			ClockSkewSeconds:  60,
			Forward:           config.Forward,
		}},
		Rules: []*jwt.RequirementRule{{
			Match: &route.RouteMatch{PathSpecifier: &route.RouteMatch_Prefix{Prefix: "/"}},
			RequirementType: &jwt.RequirementRule_Requires{Requires: &jwt.JwtRequirement{
				RequiresType: &jwt.JwtRequirement_ProviderName{ProviderName: "jwt"},
			}},
		}},
		// Envoy would repeat the URL of the request in WWW-Authenticate.
		StripFailureResponse: true,
	}
}
