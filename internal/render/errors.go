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
}

// errorRows are in the order in which Envoy tries them. The details are those
// in the source of the pinned Envoy version.
var errorRows = []errorRow{
	{code: "unknown_host", exact: []string{"route_not_found"}},
	{code: "policy_unavailable", status: 503,
		exact:    []string{"wasm_fail_stream", "ext_authz_error", "ext_authz_invalid", "jwt_authn_access_denied{Jwks_remote_fetch_is_failed}"},
		prefixes: []string{"ext_proc_error"}},
	{code: "token_invalid", prefixes: []string{"jwt_authn_access_denied"}, status: 401},
	{code: "access_denied", prefixes: []string{"rbac_access_denied_matched_policy"}},
	{code: "rate_limited", exact: []string{"local_rate_limited"}},
	{code: "request_too_large", exact: []string{"request_payload_too_large"}},
	{code: "upstream_unavailable", exact: []string{"no_healthy_upstream", "cluster_not_found"}, prefixes: []string{"upstream_reset_before_response_started"}},
	{code: "upstream_timeout", exact: []string{"response_timeout", "upstream_per_try_timeout"}},
	{code: "idle_timeout", exact: []string{"stream_idle_timeout"}},
	{code: "gateway_overloaded", exact: []string{"overload"}},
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
	out := &hcm.LocalReplyConfig{BodyFormat: &core.SubstitutionFormatString{
		Format: &core.SubstitutionFormatString_JsonFormat{JsonFormat: &structpb.Struct{Fields: map[string]*structpb.Value{
			"status":    structpb.NewStringValue("%RESPONSE_CODE%"),
			"code":      structpb.NewStringValue("%LOCAL_REPLY_BODY%"),
			"requestId": structpb.NewStringValue("%REQ(x-request-id)%"),
		}}},
		OmitEmptyValues: true,
		ContentType:     "application/problem+json",
	}}
	for _, r := range errorRows {
		m := &hcm.ResponseMapper{Filter: &accesslog.AccessLogFilter{FilterSpecifier: &accesslog.AccessLogFilter_ExtensionFilter{
			ExtensionFilter: &accesslog.ExtensionFilter{
				Name:       "envoy.access_loggers.extension_filters.cel",
				ConfigType: &accesslog.ExtensionFilter_TypedConfig{TypedConfig: b.pack(listenersFile, listener, &cel.ExpressionFilter{Expression: r.expression()})},
			},
		}}}
		if r.code != "" {
			m.Body = &core.DataSource{Specifier: &core.DataSource_InlineString{InlineString: r.code}}
		}
		if r.status != 0 {
			m.StatusCode = wrapperspb.UInt32(r.status)
		}
		out.Mappers = append(out.Mappers, m)
	}
	return out
}
