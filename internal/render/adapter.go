package render

import (
	"encoding/json"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cors "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/cors/v3"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
)

// The adapters that are more than a filter in a slot.
const (
	corsAdapter     = "envoy.filters.http.cors"
	routeAdapter    = "spg.route"
	logAdapter      = "spg.access_log"
	soapAdapter     = "spg.soap_fault"
	contractAdapter = "spg.contract_rate_limit"
	limitAdapter    = "envoy.filters.http.local_ratelimit"
	sizeAdapter     = "envoy.filters.http.buffer"
)

// input is what an adapter builds the filter of an instance from.
type input struct {
	id string
	// directions are those in which the filter acts.
	directions []string
	api        *resolve.API
	instance   *resolve.Instance
	chain      *resolve.Chain
	// config is merged, and the schema of the adapter accepts it.
	config *resolve.Value
	// pack puts a message into a field for any type, and document returns the
	// JSON document of a custom policy. remote adds the cluster of a host that
	// the filter calls itself. service adds that of the service of a definition
	// and returns how the filter calls it. module returns the path of the module
	// of a definition.
	pack     func(message) *anypb.Any
	remote   func(upstream)
	service  func(*model.PolicyDefinition) *core.GrpcService_EnvoyGrpc
	module   func(*model.PolicyDefinition) string
	document func(input) string
}

// builds are the functions that build the message of a filter, by the name of
// the adapter. They depend on nothing but their input. Whatever the schema of
// the adapter accepts can be built, and Envoy accepts it.
var builds = map[string]func(input) message{
	sizeAdapter:                          buildBuffer,
	"envoy.filters.http.header_mutation": buildHeaders,
	"envoy.filters.http.jwt_authn":       buildJWT,
	limitAdapter:                         buildRateLimit,
	"envoy.filters.http.rbac":            buildRBAC,
	corsAdapter:                          func(input) message { return &cors.Cors{} },
	soapAdapter:                          buildSOAP,
	contractAdapter:                      buildContractLimit,
	model.TypeWasm:                       buildWasm,
	model.TypeExtProc:                    buildExtProc,
}

// decode reads configurations that the schema of the adapter accepts into
// one value. They have no field in common.
func decode[T any](vs ...*resolve.Value) T {
	var out T
	for _, v := range vs {
		data, err := json.Marshal(v.Plain())
		if err == nil {
			err = json.Unmarshal(data, &out)
		}
		if err != nil {
			panic(err)
		}
	}
	return out
}

// text returns a format of Envoy that gives text.
func text(format string) *core.SubstitutionFormatString {
	return &core.SubstitutionFormatString{Format: &core.SubstitutionFormatString_TextFormatSource{TextFormatSource: inline(format)}}
}

func inline(s string) *core.DataSource {
	return &core.DataSource{Specifier: &core.DataSource_InlineString{InlineString: s}}
}

// header returns a header to add, or to put in place of others.
func header(name, value string, action core.HeaderValueOption_HeaderAppendAction) *core.HeaderValueOption {
	return &core.HeaderValueOption{Header: &core.HeaderValue{Key: name, Value: value}, AppendAction: action}
}
