package extproc

import (
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/structpb"
)

// retryAfter is the value of Retry-After on policy_overloaded, in seconds: a
// check takes well below a second (spec 010, Policies).
const retryAfter = "1"

// rejection is the answer of the library to a request that it rejects:
// status, the code as the body, details gwr.<code>, and the detail as
// dynamic metadata (spec 003, Custom policies and Error format). The only
// header is Retry-After, which the renderer allows for every service that
// may reject.
func rejection(status int, code, detail string, retry bool) *procv3.ProcessingResponse {
	r := &procv3.ImmediateResponse{
		Status:  &typev3.HttpStatus{Code: typev3.StatusCode(status)},
		Body:    []byte(code),
		Details: "gwr." + code,
	}
	if retry {
		r.Headers = &procv3.HeaderMutation{SetHeaders: []*corev3.HeaderValueOption{{
			Header:       &corev3.HeaderValue{Key: "retry-after", RawValue: []byte(retryAfter)},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		}}}
	}
	out := &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ImmediateResponse{ImmediateResponse: r}}
	if detail != "" {
		// A detail is valid UTF-8 (validDetail), so this cannot fail.
		out.DynamicMetadata, _ = structpb.NewStruct(map[string]any{"gatewright": map[string]any{"detail": detail}})
	}
	return out
}
