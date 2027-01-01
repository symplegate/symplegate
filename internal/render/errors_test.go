package render

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	cel "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/filters/cel/v3"
)

// The code that the table gives for response code details of Envoy, "body"
// for one that the body already holds (spec 003, Error format).
func TestErrorRows(t *testing.T) {
	code := func(details string) (string, uint32) {
		for _, r := range errorRows {
			if r.onlySOAP {
				continue
			}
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
		{"upstream_unavailable", 503, []string{"request_payload_exceeded_retry_buffer_limit"}},
		{"upstream_timeout", 0, []string{"response_timeout", "upstream_per_try_timeout"}},
		{"idle_timeout", 0, []string{"stream_idle_timeout"}},
		{"gateway_overloaded", 0, []string{"overload"}},
		{"body", 0, []string{"direct_response", "ext_authz_denied", "", "spg.api_key_missing"}},
		{"gateway_error", 0, []string{"route_configuration_not_found", "path_normalization_failed", "missing_host_header", "request_header_timeout", "maintenance_mode", "wasm_close_stream", "spgx", "filter_chain_not_found", "response_payload_too_large"}},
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

// The mappers hold every row in every form, in one order, and every fault is
// well-formed.
func TestErrorMappers(t *testing.T) {
	b := &builder{}
	mappers := b.errorMappers("l")
	if b.err != nil {
		t.Fatal(b.err)
	}
	command := regexp.MustCompile(`%[A-Z_]+(\([^)]*\))?%`)
	var got, conditions []string
	for i, m := range mappers {
		e := &cel.ExpressionFilter{}
		if err := m.Filter.GetExtensionFilter().GetTypedConfig().UnmarshalTo(e); err != nil {
			t.Fatal(err)
		}
		conditions = append(conditions, e.Expression)
		if i == 0 {
			continue
		}
		format := m.BodyFormatOverride
		if format == nil {
			got = append(got, fmt.Sprintf("%s %d", m.Body.GetInlineString(), m.StatusCode.GetValue()))
			continue
		}
		body := format.GetTextFormatSource().GetInlineString()
		var fault struct {
			Code   string `xml:"Body>Fault>faultcode"`
			Text   string `xml:"Body>Fault>faultstring"`
			Code2  string `xml:"Body>Fault>Code>Value"`
			Text2  string `xml:"Body>Fault>Reason>Text"`
			Error  string `xml:"Body>Fault>detail>error>code"`
			Error2 string `xml:"Body>Fault>Detail>error>code"`
		}
		// Texts from outside spg stand in CDATA sections.
		body = strings.ReplaceAll(body, "<![CDATA[%", "<![CDATA[<&>%")
		if err := xml.Unmarshal([]byte(command.ReplaceAllString(body, "body")), &fault); err != nil {
			t.Errorf("%v in %s", err, body)
		}
		if text := fault.Text + fault.Text2; text != fault.Error+fault.Error2 || format.ContentType != map[bool]string{true: "text/xml", false: "application/soap+xml"}[fault.Code != ""]+"; charset=utf-8" {
			t.Errorf("%s is sent as %s", body, format.ContentType)
		}
		got = append(got, fmt.Sprintf("%s%s %s%s %d", fault.Code, fault.Code2, strings.TrimPrefix(fault.Text, "<&>"), strings.TrimPrefix(fault.Text2, "<&>"), m.StatusCode.GetValue()))
	}
	want := []string{}
	for _, v := range [][3]string{{"s:Sender", "s:Receiver", "400"}, {"s:Client", "s:Server", "500"}} {
		for _, code := range []string{"policy_unavailable", "token_invalid", "access_denied", "rate_limited", "request_too_large", "upstream_unavailable", "upstream_timeout", "idle_timeout", "gateway_overloaded", "upstream_error", "body", "gateway_error"} {
			if code != "policy_unavailable" {
				want = append(want, v[0]+" "+code+" "+v[2])
			}
			if code != "token_invalid" {
				want = append(want, v[1]+" "+code+" 500")
			}
			if code == "upstream_unavailable" { // a body that is too large for another attempt
				want = append(want, v[1]+" "+code+" 500")
			}
		}
	}
	want = append(want, "unknown_host 0", "policy_unavailable 503", "token_invalid 401", "access_denied 0", "rate_limited 0", "request_too_large 0", "upstream_unavailable 0", "upstream_unavailable 503", "upstream_timeout 0", "idle_timeout 0", "gateway_overloaded 0", " 0", "gateway_error 0")
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	soap := "xds.route_metadata.filter_metadata['symplegate']['soap']"
	for i, want := range map[int]string{
		0:  "response.code < 400",
		1:  soap + " && request.headers['content-type'].contains('application/soap+xml') && (" + errorRows[1].expression() + ")",
		3:  soap + " && request.headers['content-type'].contains('application/soap+xml') && response.code < 500 && " + errorRows[3].expression(),
		46: soap + " && response.code >= 500",
		59: "true",
	} {
		if conditions[i] != want {
			t.Errorf("the condition of mapper %d is %s, want %s", i, conditions[i], want)
		}
	}
	for i, m := range mappers {
		if (len(m.HeadersToAdd) > 0) != (i == 49) {
			t.Errorf("mapper %d adds %v", i, m.HeadersToAdd)
		}
	}
}
