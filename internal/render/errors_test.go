package render

import (
	"slices"
	"strings"
	"testing"
)

// The code that the table gives for response code details of Envoy, "body"
// for one that the body already holds (spec 003, Error format).
func TestErrorRows(t *testing.T) {
	code := func(details string) (string, uint32) {
		for _, r := range errorRows {
			if len(r.exact)+len(r.prefixes) > 0 && !slices.Contains(r.exact, details) &&
				!slices.ContainsFunc(r.prefixes, func(p string) bool { return strings.HasPrefix(details, p) }) {
				continue
			}
			if r.code == "" {
				return "body", r.status
			}
			return r.code, r.status
		}
		return "", 0
	}
	for _, c := range []struct {
		code    string
		status  uint32
		details []string
	}{
		{"unknown_host", 0, []string{"route_not_found"}},
		{"policy_unavailable", 503, []string{"wasm_fail_stream", "ext_authz_error", "ext_authz_invalid", "ext_proc_error_gRPC_error_14", "ext_proc_error_per-message_timeout_exceeded", "jwt_authn_access_denied{Jwks_remote_fetch_is_failed}"}},
		{"token_invalid", 401, []string{"jwt_authn_access_denied{Jwt_is_missing}", "jwt_authn_access_denied{Audiences_in_Jwt_are_not_allowed}"}},
		{"access_denied", 0, []string{"rbac_access_denied_matched_policy[deny]"}},
		{"rate_limited", 0, []string{"local_rate_limited"}},
		{"request_too_large", 0, []string{"request_payload_too_large"}},
		{"upstream_unavailable", 0, []string{"upstream_reset_before_response_started{connection_timeout}", "no_healthy_upstream", "cluster_not_found"}},
		{"upstream_timeout", 0, []string{"response_timeout", "upstream_per_try_timeout"}},
		{"idle_timeout", 0, []string{"stream_idle_timeout"}},
		{"gateway_overloaded", 0, []string{"overload"}},
		{"body", 0, []string{"direct_response", "ext_authz_denied", "", "gwr.api_key_missing"}},
		{"gateway_error", 0, []string{"route_configuration_not_found", "path_normalization_failed", "missing_host_header", "request_header_timeout", "maintenance_mode", "wasm_close_stream", "gwrx", "filter_chain_not_found", "response_payload_too_large"}},
	} {
		for _, d := range c.details {
			if got, status := code(d); got != c.code || status != c.status {
				t.Errorf("%q gives %q with the status %d, want %q with %d", d, got, status, c.code, c.status)
			}
		}
	}
	last := errorRows[len(errorRows)-1]
	if last.code != "gateway_error" || last.expression() != "true" {
		t.Errorf("the last row is %+v", last)
	}
	for _, r := range errorRows {
		if strings.ContainsAny(strings.Join(append(slices.Clone(r.exact), r.prefixes...), ""), `'\`) {
			t.Errorf("the details of %s hold a character that CEL reads in another way", r.code)
		}
	}
}

func TestExpression(t *testing.T) {
	for want, r := range map[string]errorRow{
		"true":                                  {},
		"response.code_details == 'a'":          {exact: []string{"a"}},
		"response.code_details in ['', 'b']":    {exact: []string{"", "b"}},
		"response.code_details.startsWith('a')": {prefixes: []string{"a"}},
		"response.code_details in ['a', 'b'] || response.code_details.startsWith('c')":   {exact: []string{"a", "b"}, prefixes: []string{"c"}},
		"response.code_details.startsWith('c') || response.code_details.startsWith('d')": {prefixes: []string{"c", "d"}},
	} {
		if got := r.expression(); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
