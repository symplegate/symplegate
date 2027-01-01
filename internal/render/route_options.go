package render

import (
	"regexp"
	"strings"
	"time"

	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
)

// routeOptions are the options of spg.route, together for all policies of a
// chain. No two of them set the same one.
type routeOptions struct {
	Timeout, IdleTimeout string
	Retries              *struct {
		Max           uint32
		On            []string
		PerTryTimeout string
	}
	Rewrite  struct{ Path, Host string }
	Redirect *struct {
		Scheme, Host, Path string
		Status             int
	}
}

// groupIdle is how long a listener of a group waits for a byte on a route
// without an idle timeout.
const groupIdle = 5 * time.Minute

// options returns those of a route chain.
func options(c *resolve.Chain) routeOptions {
	var configs []*resolve.Value
	for _, i := range c.Instances {
		if i.Adapter.Name == routeAdapter {
			configs = append(configs, i.Config)
		}
	}
	return decode[routeOptions](configs...)
}

// apply writes the options into the action of a route to a backend.
func (o routeOptions) apply(a *route.RouteAction) {
	if o.Timeout != "" {
		timeout, _ := schema.ParseDuration(o.Timeout)
		a.Timeout = durationpb.New(timeout)
		if timeout > groupIdle {
			// The listener would end the request of a silent backend earlier.
			a.IdleTimeout = a.Timeout
		}
	}
	if o.IdleTimeout != "" {
		idle, _ := schema.ParseDuration(o.IdleTimeout)
		a.IdleTimeout = durationpb.New(idle)
	}
	if o.Rewrite.Host != "" {
		a.HostRewriteSpecifier = &route.RouteAction_HostRewriteLiteral{HostRewriteLiteral: o.Rewrite.Host}
		a.AppendXForwardedHost = true
	}
	if r := o.Retries; r != nil {
		a.RetryPolicy = &route.RetryPolicy{NumRetries: wrapperspb.UInt32(r.Max), RetryOn: "connect-failure"}
		if len(r.On) > 0 {
			a.RetryPolicy.RetryOn = strings.Join(r.On, ",")
		}
		if r.PerTryTimeout != "" {
			perTry, _ := schema.ParseDuration(r.PerTryTimeout)
			a.RetryPolicy.PerTryTimeout = durationpb.New(perTry)
		}
	}
}

// redirectCodes are the names of Envoy for the status of a redirect.
var redirectCodes = map[int]route.RedirectAction_RedirectResponseCode{
	0:   route.RedirectAction_TEMPORARY_REDIRECT, // not configured
	301: route.RedirectAction_MOVED_PERMANENTLY,
	302: route.RedirectAction_FOUND,
	303: route.RedirectAction_SEE_OTHER,
	307: route.RedirectAction_TEMPORARY_REDIRECT,
	308: route.RedirectAction_PERMANENT_REDIRECT,
}

// redirect returns the answer of a route with the path from that has no
// backend, nil for any other route.
func (o routeOptions) redirect(from string) *route.RedirectAction {
	r := o.Redirect
	if r == nil {
		return nil
	}
	out := &route.RedirectAction{
		// Without it Envoy keeps the scheme it sees, which is http behind a
		// load balancer that ends TLS.
		SchemeRewriteSpecifier: &route.RedirectAction_SchemeRedirect{SchemeRedirect: "https"},
		HostRedirect:           r.Host,
		ResponseCode:           redirectCodes[r.Status],
	}
	if r.Scheme != "" {
		out.SchemeRewriteSpecifier = &route.RedirectAction_SchemeRedirect{SchemeRedirect: r.Scheme}
	}
	if r.Path != "" {
		out.PathRewriteSpecifier = &route.RedirectAction_RegexRewrite{RegexRewrite: rewrite(from, r.Path, "")}
	}
	return out
}

// rewrite replaces the path of a route, with the parameters in its segments,
// by another one behind the path of the upstream. to is empty to only put
// base in front. The rest of the path stays.
func rewrite(from, to, base string) *matcher.RegexMatchAndSubstitute {
	pattern := "^/"
	if to == "" {
		from, to = "/", "/"
	}
	if from == "/" {
		// What follows is the first segment.
		if to != "/" {
			to += "/"
		}
	} else {
		pattern = "^"
		for _, segment := range strings.Split(from[1:], "/") {
			pattern += "/" + regexp.QuoteMeta(segment) + "(;[^/]*)?"
		}
		if to == "/" {
			pattern += "/?"
		}
	}
	return &matcher.RegexMatchAndSubstitute{Pattern: &matcher.RegexMatcher{Regex: pattern}, Substitution: base + to}
}
