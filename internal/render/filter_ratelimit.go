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

// limit is what a rate limit states, that of a policy as well as that of a
// plan or a contract.
type limit struct {
	Requests uint32
	Per      string
	Burst    *uint32
}

func (l limit) period() time.Duration {
	per, _ := schema.ParseDuration(l.Per)
	return per
}

func (l limit) bucket() *typev3.TokenBucket {
	burst := l.Requests
	if l.Burst != nil {
		burst = *l.Burst
	}
	return &typev3.TokenBucket{MaxTokens: burst, TokensPerFill: wrapperspb.UInt32(l.Requests), FillInterval: durationpb.New(l.period())}
}

func buildRateLimit(in input) message {
	config := decode[limit](in.config)
	return &ratelimit.LocalRateLimit{
		StatPrefix:  resourceName(in.api.Group.Path, in.api.API.Name),
		TokenBucket: config.bucket(),
		// Without these Envoy counts, but never rejects.
		FilterEnabled:  always(),
		FilterEnforced: always(),
		ResponseHeadersToAdd: []*core.HeaderValueOption{{
			Header:       &core.HeaderValue{Key: "retry-after", Value: strconv.FormatInt(retryAfter(config.Requests, config.period()), 10)},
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
