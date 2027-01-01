package render

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	cors "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/cors/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
)

// corsPolicy returns what the filter reads from every route itself: what a
// route leaves out Envoy would take from the virtual host.
func corsPolicy(config *resolve.Value) *cors.CorsPolicy {
	c := decode[struct {
		AllowOrigins, AllowMethods, AllowHeaders, ExposeHeaders []string
		MaxAge                                                  string
		AllowCredentials                                        bool
	}](config)
	out := &cors.CorsPolicy{
		AllowMethods:     strings.Join(c.AllowMethods, ","),
		AllowHeaders:     strings.Join(c.AllowHeaders, ","),
		ExposeHeaders:    strings.Join(c.ExposeHeaders, ","),
		AllowCredentials: wrapperspb.Bool(c.AllowCredentials),
		// Envoy itself answers a preflight that asks for another origin.
		ForwardNotMatchingPreflights: wrapperspb.Bool(false),
	}
	if c.MaxAge != "" {
		age, _ := schema.ParseDuration(c.MaxAge)
		out.MaxAge = strconv.FormatInt(int64(age/time.Second), 10)
	}
	for _, origin := range c.AllowOrigins {
		out.AllowOriginStringMatch = append(out.AllowOriginStringMatch, originMatcher(origin))
	}
	return out
}

// originMatcher fits an origin, or with "*" as its first label every one with
// another label there.
func originMatcher(origin string) *matcher.StringMatcher {
	scheme, host, wildcard := strings.Cut(origin, "://*.")
	if !wildcard {
		return &matcher.StringMatcher{MatchPattern: &matcher.StringMatcher_Exact{Exact: origin}}
	}
	return &matcher.StringMatcher{MatchPattern: &matcher.StringMatcher_SafeRegex{SafeRegex: &matcher.RegexMatcher{
		Regex: regexp.QuoteMeta(scheme) + `://[a-z0-9_-]+\.` + regexp.QuoteMeta(host),
	}}}
}
