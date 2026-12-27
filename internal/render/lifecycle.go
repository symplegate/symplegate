package render

import (
	"strconv"
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// httpDate is the form of a date in a header (RFC 9110). Go has a constant
// for it in net/http, which gwr validate must not import.
const httpDate = "Mon, 02 Jan 2006 15:04:05 GMT"

// lifecycleHeaders returns the headers that announce the end of an API (spec
// 008, API lifecycle). They do not depend on the slice.
func (b *builder) lifecycleHeaders(a *resolve.API) []*core.HeaderValueOption {
	if !a.API.Lifecycle.Set() {
		return nil
	}
	l := a.API.Lifecycle.V
	var out []*core.HeaderValueOption
	add := func(name, value string, action core.HeaderValueOption_HeaderAppendAction) {
		out = append(out, header(name, value, action))
	}
	if at, err := time.Parse(time.DateOnly, l.Deprecated.V); err == nil {
		add("deprecation", "@"+strconv.FormatInt(at.Unix(), 10), core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD)
	}
	if at, ok := resolve.Expiry(l.Sunset); ok {
		add("sunset", at.Format(httpDate), core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD)
	}
	// The backend may send links of its own.
	if a.API.Docs.Set() {
		add("link", "<"+literal(a.API.Docs.V)+`>; rel="deprecation"; type="text/html"`, core.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD)
	}
	if next := a.Group.APIs.V[l.Successor.V]; next != nil && next.In(b.environment.ID.Name) {
		add("link", "<https://"+next.Host.V+`/>; rel="successor-version"`, core.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD)
	}
	return out
}

// sunsetAnswer is what an API answers that is gone.
func sunsetAnswer() *route.Route_DirectResponse {
	return &route.Route_DirectResponse{DirectResponse: &route.DirectResponseAction{Status: 410, Body: inline("api_sunset")}}
}

// served returns the APIs that are not gone: only the public listener still
// answers for the others.
func served(apis []*resolve.API) []*resolve.API {
	var out []*resolve.API
	for _, a := range apis {
		if !a.Gone {
			out = append(out, a)
		}
	}
	return out
}
