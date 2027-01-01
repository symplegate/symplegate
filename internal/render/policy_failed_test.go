package render

import (
	"regexp"
	"strings"
	"testing"

	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	cel "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/filters/cel/v3"
	stream "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/stream/v3"

	"github.com/symplegate/symplegate/internal/model"
)

// The condition names every slot, each behind the check that it has a state.
func TestFailedCondition(t *testing.T) {
	terms := strings.Split(strings.Join(failedTerms(40), " || "), " || '")
	if len(terms) != 41 || terms[0] != policyFailures.expression() {
		t.Fatalf("got %d terms, the first one %s", len(terms), terms[0])
	}
	want := "slot-40' in filter_state && (filter_state['slot-40'].failed_open == 1 || filter_state['slot-40'].request_header_call_status > 0 || filter_state['slot-40'].request_body_last_call_status > 0 || filter_state['slot-40'].response_header_call_status > 0 || filter_state['slot-40'].response_body_last_call_status > 0)"
	if terms[40] != want {
		t.Errorf("got %s, want %s", terms[40], want)
	}
	// A token that is not valid and other answers of built-in filters have no
	// line, although some of them share the row of the error table.
	for _, details := range []string{"jwt_authn", "rate_limited", "rbac", "spg."} {
		if strings.Contains(terms[0], details) {
			t.Errorf("the condition names %s", details)
		}
	}
}

// Envoy takes an expression of at most 100,000 characters, however many slots
// a listener has.
func TestPolicyFailedExpressionLength(t *testing.T) {
	b := &builder{gateway: &model.Gateway{}, environment: &model.Environment{}}
	for slots, want := range map[int]int{32: 1, 120: 1, 128: 2, 320: 3, 1000: 8} {
		filter := b.policyFailed("l", "g", slots).Filter
		filters := filter.GetOrFilter().GetFilters()
		if filters == nil {
			filters = []*accesslog.AccessLogFilter{filter}
		}
		named := 0
		for i, f := range filters {
			e := &cel.ExpressionFilter{}
			if err := f.GetExtensionFilter().GetTypedConfig().UnmarshalTo(e); err != nil {
				t.Fatal(err)
			}
			if len(e.Expression) > 100_000 {
				t.Errorf("%d slots: an expression has %d characters", slots, len(e.Expression))
			}
			if i == 0 != strings.HasPrefix(e.Expression, policyFailures.expression()) {
				t.Errorf("%d slots: expression %d starts with %.60s", slots, i, e.Expression)
			}
			named += strings.Count(e.Expression, " in filter_state && ")
		}
		if len(filters) != want || named != slots {
			t.Errorf("%d slots: %d expressions name %d slots, want %d", slots, len(filters), named, want)
		}
	}
	if b.err != nil {
		t.Error(b.err)
	}
}

// What a client or a service writes into a header or an error is not in the
// line: the two patterns let only the IDs and the words of Envoy through.
func TestPolicyFailedHasNoText(t *testing.T) {
	b := &builder{gateway: &model.Gateway{}, environment: &model.Environment{}}
	line := &stream.StdoutAccessLog{}
	if err := b.policyFailed("l", "g", 32).GetTypedConfig().UnmarshalTo(line); err != nil || b.err != nil {
		t.Fatal(err, b.err)
	}
	fields := line.GetLogFormat().GetJsonFormat().Fields
	cel := regexp.MustCompile(`^%CEL\(re\.extract\((.*), '(.*)', '\\\\1'\)\)%$`)
	for field, values := range map[string]map[string]string{
		"traceId": {
			"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01": "4bf92f3577b34da6a3ce929d0e0e4736",
			"MARKER": "", "00-MARKER7f3a": "", "00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01": "", "x00-4bf92f3577b34da6a3ce929d0e0e4736-": "",
		},
		"details": {
			"wasm_fail_stream": "wasm_fail_stream",
			"ext_proc_error_gRPC_error_13{MARKER{a}_text}": "ext_proc_error_gRPC_error_13",
		},
	} {
		parts := cel.FindStringSubmatch(fields[field].GetStringValue())
		if parts == nil {
			t.Fatalf("%s is %s", field, fields[field])
		}
		if regexp.MustCompile(parts[2]).MatchString("") {
			t.Errorf("%s is an empty text instead of missing if there is no value", field)
		}
		for text, want := range values {
			got := ""
			if m := regexp.MustCompile(parts[2]).FindStringSubmatch(text); m != nil {
				got = m[1]
			}
			if got != want {
				t.Errorf("%s of %q is %q, want %q", field, text, got, want)
			}
		}
	}
	for name, f := range fields {
		if s := f.GetStringValue(); strings.Contains(s, "REQ(") && name != "requestId" || strings.Contains(s, "RESPONSE_CODE_DETAILS") {
			t.Errorf("the field %s holds %s", name, s)
		}
	}
	if n := len(fields["calls"].GetStructValue().Fields); n != 32 {
		t.Errorf("got the calls of %d slots", n)
	}
}
