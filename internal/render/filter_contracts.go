package render

import (
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	commonlimit "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	ratelimit "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/local_ratelimit/v3"
	expr "github.com/envoyproxy/go-control-plane/envoy/extensions/rate_limit_descriptors/expr/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/symplegate/symplegate/internal/resolve"
)

// The properties that the policy in front of others keeps about the client of
// a request (spec 003, Contracts).
const (
	planProperty   = "plan"
	clientProperty = "client_id"
)

// buildContractLimit counts the requests of every client in the bucket of its
// plan, or in its own one if its contract has overrides. A request that none
// of them fits finds the default bucket, which never holds a token.
func buildContractLimit(in input) message {
	out := &ratelimit.LocalRateLimit{
		StatPrefix:     resourceName("contracts", in.api.Group.Path, in.api.API.Name),
		TokenBucket:    &typev3.TokenBucket{FillInterval: seconds(1)},
		FilterEnabled:  always(),
		FilterEnforced: always(),
		RateLimits:     []*route.RateLimit{{Actions: []*route.RateLimit_Action{stateDescriptor(in, planProperty), stateDescriptor(in, clientProperty)}}},
		// By default every request would take a token from the default bucket
		// as well.
		AlwaysConsumeDefaultTokenBucket: wrapperspb.Bool(false),
		MaxDynamicDescriptors:           wrapperspb.UInt32(uint32(max(1024, 2*len(in.api.Contracts)))),
		EnableRetryAfterHeader:          true,
	}
	add := func(plan, client string, l *resolve.Limit) {
		out.Descriptors = append(out.Descriptors, &commonlimit.LocalRateLimitDescriptor{
			Entries:     []*commonlimit.RateLimitDescriptor_Entry{{Key: planProperty, Value: plan}, {Key: clientProperty, Value: client}},
			TokenBucket: decode[limit](l.Value).bucket(),
		})
	}
	for _, p := range in.api.Plans {
		add(p.Name, "", p.Limit) // without a value, every client has a counter of its own
	}
	for _, c := range in.api.Contracts {
		if c.ClientKnown && c.Overrides.Set() && len(c.Overrides.Node.Resolved().Content) > 0 {
			add(c.Plan.V, c.ClientID, c.Limit)
		}
	}
	return out
}

// stateDescriptor adds a property to the descriptor of a request. A request without
// the property gets no descriptor.
func stateDescriptor(in input, property string) *route.RateLimit_Action {
	return &route.RateLimit_Action{ActionSpecifier: &route.RateLimit_Action_Extension{Extension: &core.TypedExtensionConfig{
		Name: "envoy.rate_limit_descriptors.expr",
		TypedConfig: in.pack(&expr.Descriptor{
			DescriptorKey: property,
			ExprSpecifier: &expr.Descriptor_Text{Text: "filter_state['wasm." + property + "']"},
		}),
	}}}
}
