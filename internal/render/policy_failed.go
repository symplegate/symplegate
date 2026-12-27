package render

import (
	"slices"
	"strings"

	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
)

// maxTerms is how many terms one expression holds. Envoy refuses one of more
// than 100,000 characters, and with it the listener.
const maxTerms = 128

// failed returns the filter that is true if Envoy could not run a custom
// policy in one of the slots.
func (b *builder) failed(listener string, slots int) *accesslog.AccessLogFilter {
	var filters []*accesslog.AccessLogFilter
	for terms := range slices.Chunk(failedTerms(slots), maxTerms) {
		filters = append(filters, b.condition(listener, strings.Join(terms, " || ")))
	}
	if len(filters) == 1 { // an or_filter needs two
		return filters[0]
	}
	return &accesslog.AccessLogFilter{FilterSpecifier: &accesslog.AccessLogFilter_OrFilter{OrFilter: &accesslog.OrFilter{Filters: filters}}}
}

// failedTerms returns the CEL expressions of which one is true if Envoy
// rejected a request because of a custom policy, or the call of a service
// failed and the request went on.
func failedTerms(slots int) []string {
	terms := []string{policyFailures.expression()}
	for i := range slots {
		state := "filter_state['" + slotName(i) + "']"
		// The check in front saves Envoy most of the time that the rest takes.
		terms = append(terms, "'"+slotName(i)+"' in filter_state && ("+state+".failed_open == 1 || "+
			state+".request_header_call_status > 0 || "+state+".request_body_last_call_status > 0 || "+
			state+".response_header_call_status > 0 || "+state+".response_body_last_call_status > 0)")
	}
	return terms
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
	return b.logLine(listener, group, b.failed(listener, slots), map[string]any{
		"level":      "error",
		"event":      "policy_failed",
		"traceId":    `%CEL(re.extract(request.headers['traceparent'], '^[0-9a-f]{2}-([0-9a-f]{32})-', '\\1'))%`,
		"policies":   "%METADATA(ROUTE:gatewright:policies)%",
		"details":    `%CEL(re.extract(response.code_details, '^([^{]+)', '\\1'))%`,
		"failedOpen": open,
		"calls":      calls,
	})
}
