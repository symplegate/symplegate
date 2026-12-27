package render

import (
	"strings"

	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
)

// failedCondition returns the CEL expression that is true if Envoy could not
// run a custom policy in one of the slots: it rejected the request, or the
// call of a service failed and the request went on.
func failedCondition(slots int) string {
	terms := []string{policyFailures.expression()}
	for i := range slots {
		state := "filter_state['" + slotName(i) + "']"
		// The check in front saves Envoy most of the time that the rest takes.
		terms = append(terms, "'"+slotName(i)+"' in filter_state && ("+state+".failed_open == 1 || "+
			state+".request_header_call_status > 0 || "+state+".request_body_last_call_status > 0 || "+
			state+".response_header_call_status > 0 || "+state+".response_body_last_call_status > 0)")
	}
	return strings.Join(terms, " || ")
}

// policyFailed returns what writes the line for a custom policy that could
// not run and therefore cannot write one itself. It holds no text of the
// client: a trace ID instead of the header, and of the details only what
// Envoy itself wrote.
func (b *builder) policyFailed(listener, group string, slots int) *accesslog.AccessLog {
	open, calls := map[string]any{}, map[string]any{}
	for i := range slots {
		open[slotName(i)] = "%FILTER_STATE(" + slotName(i) + ":FIELD:failed_open)%"
		calls[slotName(i)] = "%FILTER_STATE(" + slotName(i) + ":PLAIN)%"
	}
	return b.logLine(listener, group, failedCondition(slots), map[string]any{
		"level":      "error",
		"event":      "policy_failed",
		"traceId":    `%CEL(re.extract(request.headers['traceparent'], '^[0-9a-f]{2}-([0-9a-f]{32})-', '\\1'))%`,
		"policies":   "%METADATA(ROUTE:gatewright:policies)%",
		"details":    `%CEL(re.extract(response.code_details, '^([^{]*)', '\\1'))%`,
		"failedOpen": open,
		"calls":      calls,
	})
}
