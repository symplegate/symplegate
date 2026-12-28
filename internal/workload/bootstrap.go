package workload

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"time"

	bootstrapv3 "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	overload "github.com/envoyproxy/go-control-plane/envoy/config/overload/v3"
	internal "github.com/envoyproxy/go-control-plane/envoy/extensions/bootstrap/internal_listener/v3"
	cares "github.com/envoyproxy/go-control-plane/envoy/extensions/network/dns_resolver/cares/v3"
	connections "github.com/envoyproxy/go-control-plane/envoy/extensions/resource_monitors/downstream_connections/v3"
	heap "github.com/envoyproxy/go-control-plane/envoy/extensions/resource_monitors/fixed_heap/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/canonical"
)

// The bootstrap of spec 011, Envoy bootstrap.
const (
	adminSocket = adminPath + "/admin.sock"
	adminMode   = 0o660
	ldsFile     = generatedPath + "/lds.yaml"
	cdsFile     = generatedPath + "/cds.yaml"

	heapMonitor = "envoy.resource_monitors.fixed_heap"
	// heapShare is the part of the memory limit that counts as the most heap,
	// in tenths; shrinkAt and rejectAll are parts of the heap, in tenths too.
	heapShare = 9
	shrinkAt  = 0.7
	rejectAll = 0.9

	// re2Limit is the largest compiled size of a regular expression that
	// Envoy accepts.
	re2Limit = 1000
)

// bootstrap returns the Envoy bootstrap of a workload as JSON on one line,
// which is valid YAML (spec 011, Envoy bootstrap). memory is the memory limit
// of Envoy.
func bootstrap(in Input, memory int64) (string, error) {
	g := in.Gateway
	id := g.ID.Name
	if g.HasBundle {
		id += "/" + g.BundleName
	}
	static, err := structpb.NewStruct(map[string]any{"re2.max_program_size.error_level": re2Limit})
	if err != nil {
		return "", err
	}
	b := &bootstrapv3.Bootstrap{
		Node: &core.Node{Id: id, Cluster: id + "-" + in.Index.Env},
		Admin: &bootstrapv3.Admin{Address: &core.Address{Address: &core.Address_Pipe{
			Pipe: &core.Pipe{Path: adminSocket, Mode: adminMode},
		}}},
		BootstrapExtensions: []*core.TypedExtensionConfig{
			typed("envoy.bootstrap.internal_listener", &internal.InternalListener{}),
		},
		TypedDnsResolverConfig: typed("envoy.network.dns_resolver.cares", &cares.CaresDnsResolverConfig{
			QueryTimeoutSeconds: wrapperspb.UInt64(2), QueryTries: wrapperspb.UInt32(2),
		}),
		LayeredRuntime: &bootstrapv3.LayeredRuntime{Layers: []*bootstrapv3.RuntimeLayer{{
			Name: "gwr", LayerSpecifier: &bootstrapv3.RuntimeLayer_StaticLayer{StaticLayer: static},
		}}},
		DynamicResources: &bootstrapv3.Bootstrap_DynamicResources{
			LdsConfig: fileSource(ldsFile),
			CdsConfig: fileSource(cdsFile),
		},
		OverloadManager: &overload.OverloadManager{
			RefreshInterval: durationpb.New(250 * time.Millisecond),
			ResourceMonitors: []*overload.ResourceMonitor{
				monitor(heapMonitor, &heap.FixedHeapConfig{MaxHeapSizeBytes: maxHeap(memory)}),
				monitor("envoy.resource_monitors.global_downstream_max_connections", &connections.DownstreamConnectionsConfig{
					MaxActiveDownstreamConnections: maxConnections(in),
				}),
			},
			Actions: []*overload.OverloadAction{
				{Name: "envoy.overload_actions.shrink_heap", Triggers: []*overload.Trigger{{
					Name: heapMonitor, TriggerOneof: &overload.Trigger_Threshold{Threshold: &overload.ThresholdTrigger{Value: shrinkAt}},
				}}},
				{Name: "envoy.overload_actions.stop_accepting_requests", Triggers: []*overload.Trigger{{
					Name: heapMonitor, TriggerOneof: &overload.Trigger_Scaled{Scaled: &overload.ScaledTrigger{ScalingThreshold: shrinkAt, SaturationThreshold: rejectAll}},
				}}},
			},
		},
	}
	if err := b.ValidateAll(); err != nil {
		return "", errors.New("the bootstrap breaks a rule of Envoy's API")
	}
	text, err := oneLine(b)
	if err != nil {
		return "", err
	}
	if err := config.CheckBootstrap(text); err != nil {
		return "", errors.New("the agent would refuse the bootstrap: " + err.Error())
	}
	return text, nil
}

// maxHeap is 90 % of the memory limit, rounded down.
func maxHeap(memory int64) uint64 {
	n := new(big.Int).Mul(big.NewInt(memory), big.NewInt(heapShare))
	return n.Div(n, big.NewInt(10)).Uint64()
}

func maxConnections(in Input) int64 {
	if l := in.Gateway.Listener.V; l != nil && l.MaxConnections.Set() {
		return l.MaxConnections.V
	}
	return 10000
}

func fileSource(path string) *core.ConfigSource {
	return &core.ConfigSource{
		ResourceApiVersion: core.ApiVersion_V3,
		ConfigSourceSpecifier: &core.ConfigSource_PathConfigSource{
			PathConfigSource: &core.PathConfigSource{Path: path},
		},
	}
}

func typed(name string, m proto.Message) *core.TypedExtensionConfig {
	return &core.TypedExtensionConfig{Name: name, TypedConfig: pack(m)}
}

func monitor(name string, m proto.Message) *overload.ResourceMonitor {
	return &overload.ResourceMonitor{Name: name, ConfigType: &overload.ResourceMonitor_TypedConfig{TypedConfig: pack(m)}}
}

func pack(m proto.Message) *anypb.Any {
	out, err := anypb.New(m)
	if err != nil {
		panic(err) // a message of go-control-plane always packs
	}
	return out
}

// oneLine writes a message as canonical JSON, with the field names of the
// proto files. The Protobuf library varies the text of its JSON on purpose,
// but not what it says.
func oneLine(m proto.Message) (string, error) {
	data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return "", errors.New("the bootstrap cannot be written")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var tree map[string]any
	if err := d.Decode(&tree); err != nil {
		return "", errors.New("the bootstrap cannot be read back")
	}
	return canonical.JSON(tree), nil
}
