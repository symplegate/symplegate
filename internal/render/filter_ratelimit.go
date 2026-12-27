package render

import (
	"strconv"
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	ratelimit "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/local_ratelimit/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/schema"
)

func buildRateLimit(in input) message {
	config := decode[struct {
		Requests uint32
		Per      string
		Burst    *uint32
	}](in.config)
	per, _ := schema.ParseDuration(config.Per)
	burst := config.Requests
	if config.Burst != nil {
		burst = *config.Burst
	}
	return &ratelimit.LocalRateLimit{
		StatPrefix: resourceName(in.api.Group.Path, in.api.API.Name),
		TokenBucket: &typev3.TokenBucket{
			MaxTokens:     burst,
			TokensPerFill: wrapperspb.UInt32(config.Requests),
			FillInterval:  durationpb.New(per),
		},
		// Without these Envoy counts, but never rejects.
		FilterEnabled:  always(),
		FilterEnforced: always(),
		ResponseHeadersToAdd: []*core.HeaderValueOption{{
			Header:       &core.HeaderValue{Key: "retry-after", Value: strconv.FormatInt(retryAfter(config.Requests, per), 10)},
			AppendAction: core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		}},
	}
}

// retryAfter returns the seconds until a bucket gets its next token, rounded
// up.
func retryAfter(requests uint32, per time.Duration) int64 {
	seconds := int64(per / time.Second)
	return (seconds + int64(requests) - 1) / int64(requests)
}

func always() *core.RuntimeFractionalPercent {
	return &core.RuntimeFractionalPercent{DefaultValue: &typev3.FractionalPercent{Numerator: 100, Denominator: typev3.FractionalPercent_HUNDRED}}
}
