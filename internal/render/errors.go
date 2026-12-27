package render

import (
	"strings"

	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cel "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/filters/cel/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// The codes with a role of their own.
const (
	tokenInvalid  = "token_invalid"
	upstreamError = "upstream_error" // an error of the backend that became a fault
)

// detailFormat gives what a policy says about an error.
const detailFormat = "%DYNAMIC_METADATA(gatewright:detail)%"

// errorRow maps response code details of Envoy to the code of an error
// answer (spec 003, Error format).
type errorRow struct {
	// code is empty for a reply whose body already is the code.
	code string
	// exact and prefixes are the details that the row fits. Without any it
	// fits all.
	exact, prefixes []string
	// status replaces that of Envoy, unless it is 0.
	status uint32
	// notSOAP is true for an error without a route, which could ask for a
	// fault, and onlySOAP for one that exists only as a fault.
	notSOAP, onlySOAP bool
}

// policyFailures has the details of an answer that Envoy gives because a
// custom policy did not run or its service answered what it may not.
var policyFailures = errorRow{
	exact: []string{"wasm_fail_stream", "ext_authz_error", "ext_authz_invalid", "unhandled_message",
		"unhandled_immediate_response_due_to_config_disabled_it", "mismatch_between_content_length_and_the_length_of_the_mutated_body"},
	prefixes: []string{"ext_proc_error", "spurious_message", "header_mutation_"},
}

// errorRows are in the order in which Envoy tries them. The details are those
// in the source of the pinned Envoy version.
var errorRows = []errorRow{
	{code: "unknown_host", exact: []string{"route_not_found"}, notSOAP: true},
	{code: "policy_unavailable", status: 503,
		exact:    append([]string{"jwt_authn_access_denied{Jwks_remote_fetch_is_failed}"}, policyFailures.exact...),
		prefixes: policyFailures.prefixes},
	{code: tokenInvalid, prefixes: []string{"jwt_authn_access_denied"}, status: 401},
	{code: "access_denied", prefixes: []string{"rbac_access_denied_matched_policy"}},
	{code: "rate_limited", exact: []string{"local_rate_limited"}},
	{code: "request_too_large", exact: []string{"request_payload_too_large"}},
	{code: "upstream_unavailable", exact: []string{"no_healthy_upstream", "cluster_not_found"}, prefixes: []string{"upstream_reset_before_response_started"}},
	// With retries Envoy answers 507 if it cannot keep the whole body for
	// another attempt.
	{code: "upstream_unavailable", exact: []string{"request_payload_exceeded_retry_buffer_limit"}, status: 503},
	{code: "upstream_timeout", exact: []string{"response_timeout", "upstream_per_try_timeout"}},
	{code: "idle_timeout", exact: []string{"stream_idle_timeout"}},
	{code: "gateway_overloaded", exact: []string{"overload"}},
	{code: upstreamError, exact: []string{upstreamError + "_4xx", upstreamError + "_5xx"}, onlySOAP: true},
	{exact: []string{"", "direct_response", "ext_authz_denied"}, prefixes: []string{"gwr."}},
	{code: "gateway_error"},
}

// expression returns the CEL expression that is true for the details of the
// row. The details hold neither quotes nor backslashes.
func (r errorRow) expression() string {
	const details = "response.code_details"
	var terms []string
	if len(r.exact) == 1 {
		terms = append(terms, details+" == '"+r.exact[0]+"'")
	} else if len(r.exact) > 1 {
		terms = append(terms, details+" in ['"+strings.Join(r.exact, "', '")+"']")
	}
	for _, p := range r.prefixes {
		terms = append(terms, details+".startsWith('"+p+"')")
	}
	if len(terms) == 0 {
		return "true"
	}
	return strings.Join(terms, " || ")
}

// localReply gives every answer that Envoy creates itself the same form.
func (b *builder) localReply(listener string) *hcm.LocalReplyConfig {
	if b.mappers == nil {
		b.mappers = b.errorMappers(listener)
	}
	return &hcm.LocalReplyConfig{Mappers: b.mappers, BodyFormat: &core.SubstitutionFormatString{
		Format: &core.SubstitutionFormatString_JsonFormat{JsonFormat: &structpb.Struct{Fields: map[string]*structpb.Value{
			"status":    structpb.NewStringValue("%RESPONSE_CODE%"),
			"code":      structpb.NewStringValue("%LOCAL_REPLY_BODY%"),
			"requestId": structpb.NewStringValue("%REQ(x-request-id)%"),
			"detail":    structpb.NewStringValue(detailFormat),
		}}},
		OmitEmptyValues: true,
		ContentType:     "application/problem+json",
	}}
}

// errorMappers returns the table in the order in which Envoy tries it: what
// is no error, the faults of every version of SOAP, and JSON.
func (b *builder) errorMappers(listener string) []*hcm.ResponseMapper {
	// A redirect is an answer of Envoy as well.
	unchanged := text("%LOCAL_REPLY_BODY%")
	unchanged.OmitEmptyValues = true
	out := []*hcm.ResponseMapper{{Filter: b.condition(listener, "response.code < 400"), BodyFormatOverride: unchanged}}
	for _, v := range soapVersions {
		for _, r := range errorRows {
			if r.notSOAP {
				continue
			}
			if r.status != 0 {
				out = append(out, v.mapper(r, r.status < 500, b.condition(listener, v.condition, r.expression())))
				continue
			}
			out = append(out,
				v.mapper(r, true, b.condition(listener, v.condition, "response.code < 500", r.expression())),
				v.mapper(r, false, b.condition(listener, v.condition, "response.code >= 500", r.expression())))
		}
	}
	for _, r := range errorRows {
		if r.onlySOAP {
			continue
		}
		m := &hcm.ResponseMapper{Filter: b.condition(listener, r.expression())}
		if r.code != "" {
			m.Body = inline(r.code)
		}
		if r.status != 0 {
			m.StatusCode = wrapperspb.UInt32(r.status)
		}
		if r.code == tokenInvalid {
			// RFC 9110 requires the header for the status 401.
			m.HeadersToAdd = []*core.HeaderValueOption{header("www-authenticate", `Bearer realm="gateway"`, core.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD)}
		}
		out = append(out, m)
	}
	return out
}

// condition returns a filter for the requests for which all these CEL
// expressions are true.
func (b *builder) condition(listener string, terms ...string) *accesslog.AccessLogFilter {
	if len(terms) > 1 {
		terms = without(terms, func(t string) bool { return t == "true" })
		for i, t := range terms {
			if strings.Contains(t, " || ") {
				terms[i] = "(" + t + ")"
			}
		}
	}
	return &accesslog.AccessLogFilter{FilterSpecifier: &accesslog.AccessLogFilter_ExtensionFilter{ExtensionFilter: &accesslog.ExtensionFilter{
		Name:       "envoy.access_loggers.extension_filters.cel",
		ConfigType: &accesslog.ExtensionFilter_TypedConfig{TypedConfig: b.pack(listenersFile, listener, &cel.ExpressionFilter{Expression: strings.Join(terms, " && ")})},
	}}}
}
