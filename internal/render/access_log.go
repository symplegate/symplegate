package render

import (
	"maps"
	"slices"
	"strings"

	accesslog "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	stream "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/stream/v3"
	filterstate "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/set_filter_state/v3"
	setfilterstate "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/set_filter_state/v3"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/symplegate/symplegate/internal/resolve"
)

// pathFilter keeps the path of the request for the access log, because the
// router replaces it.
const pathFilter = "spg-path"

// logged returns the headers in the access log line of a route chain, as its
// metadata names them, false without a line.
func logged(c *resolve.Chain) (string, bool) {
	for _, i := range c.Instances {
		if i.Adapter.Name != logAdapter {
			continue
		}
		config := decode[struct {
			IncludeHeaders bool
			Headers        []string
		}](i.Config)
		if !config.IncludeHeaders {
			return "", true
		}
		slices.Sort(config.Headers)
		return strings.Join(config.Headers, ","), true
	}
	return "", false
}

// logLists returns the lists of headers that the APIs of a group log, first
// the empty one: switching the log on must not change the listener.
func logLists(apis []*resolve.API) []string {
	lists := []string{""}
	for _, a := range apis {
		for _, c := range a.Chains {
			list, _ := logged(c)
			lists = append(lists, list)
		}
	}
	slices.Sort(lists)
	return slices.Compact(lists)
}

// logCondition returns the CEL expression that is true for the routes with a
// line with these headers. The line without headers also stands for a list
// that the listener does not have yet: the agent writes the routes first.
func logCondition(headers string, lists []string) string {
	const list = "xds.route_metadata.filter_metadata['symplegate']['log']"
	if headers != "" {
		return list + " == '" + headers + "'"
	}
	var others []string
	for _, l := range lists {
		if l != "" {
			others = append(others, "'"+l+"'")
		}
	}
	return "!(" + list + " in [" + strings.Join(others, ", ") + "])"
}

// accessLog returns what writes the line for the routes that log these
// headers, one of the lists of the group.
func (b *builder) accessLog(listener, group, headers string, lists []string) *accesslog.AccessLog {
	fields := map[string]any{
		"level":      "info",
		"event":      "access",
		"method":     "%REQ(:METHOD)%",
		"path":       "%FILTER_STATE(spg.path:PLAIN)%",
		"details":    "%RESPONSE_CODE_DETAILS%",
		"durationMs": "%DURATION%",
		"clientIp":   "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%",
		"clientId":   "%FILTER_STATE(wasm.client_id:PLAIN)%",
	}
	if headers != "" {
		values := map[string]any{}
		for _, name := range strings.Split(headers, ",") {
			values[name] = "%REQ(" + name + "):256%"
		}
		fields["headers"] = values
	}
	return b.logLine(listener, group, b.condition(listener, logCondition(headers, lists)), fields)
}

// logLine returns what writes a JSON line for the requests for which a filter
// is true. A value is a format string of Envoy or a map of them;
// a field that has no value for a request is left out.
func (b *builder) logLine(listener, group string, filter *accesslog.AccessLogFilter, values map[string]any) *accesslog.AccessLog {
	maps.Copy(values, map[string]any{
		"time":        "%START_TIME%",
		"gateway":     b.gateway.ID.Name,
		"environment": b.environment.ID.Name,
		"group":       group,
		"api":         "%METADATA(ROUTE:symplegate:api)%",
		"route":       "%ROUTE_NAME%",
		"status":      "%RESPONSE_CODE%",
		"requestId":   "%REQ(x-request-id)%",
	})
	fields, err := structpb.NewStruct(values)
	if err != nil {
		b.fail(listenersFile, listener, "has a log line that is no text")
	}
	return &accesslog.AccessLog{
		Name:   "envoy.access_loggers.stdout",
		Filter: filter,
		ConfigType: &accesslog.AccessLog_TypedConfig{TypedConfig: b.pack(listenersFile, listener, &stream.StdoutAccessLog{
			AccessLogFormat: &stream.StdoutAccessLog_LogFormat{LogFormat: &core.SubstitutionFormatString{
				Format:          &core.SubstitutionFormatString_JsonFormat{JsonFormat: fields},
				OmitEmptyValues: true,
			}},
		})},
	}
}

// keepPath returns the settings of the filter that keeps the path without
// its query.
func keepPath() *setfilterstate.Config {
	return &setfilterstate.Config{OnRequestHeaders: []*filterstate.FilterStateValue{{
		Key:        &filterstate.FilterStateValue_ObjectKey{ObjectKey: "spg.path"},
		FactoryKey: "envoy.string",
		Value:      &filterstate.FilterStateValue_FormatString{FormatString: text("%PATH(NQ:PATH):1024%")},
	}}}
}
