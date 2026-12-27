package render

import (
	"strings"
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	wasmfilter "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/wasm/v3"
	wasm "github.com/envoyproxy/go-control-plane/envoy/extensions/wasm/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/model"
)

// modulePath returns the path of the module of a definition, below the
// directory with the generated files.
func modulePath(d *model.PolicyDefinition) string {
	return "wasm/" + d.ID.Name + "-" + strings.TrimPrefix(d.Implementation.V.Digest.V, "sha256:") + ".wasm"
}

// buildWasm runs the module of the definition, in one VM per digest and
// worker for all instances (spec 003, Custom policies).
func buildWasm(in input) message {
	return &wasmfilter.Wasm{Config: &wasm.PluginConfig{
		Name: in.id,
		Vm: &wasm.PluginConfig_VmConfig{VmConfig: &wasm.VmConfig{
			VmId:    in.instance.Definition.Implementation.V.Digest.V,
			Runtime: "envoy.wasm.runtime.v8",
			Code:    moduleCode(&core.DataSource{Specifier: &core.DataSource_Filename{Filename: generatedDir + modulePath(in.instance.Definition)}}),
		}},
		// As a Struct the document would reach the module in the binary form of
		// Protobuf.
		Configuration: in.pack(stringValue{wrapperspb.String(in.document(in))}),
		FailurePolicy: wasm.FailurePolicy_FAIL_RELOAD,
		// With Envoy's default of a second, a client that crashes the module
		// again and again blocks it for all others.
		ReloadConfig: &wasm.ReloadConfig{Backoff: &core.BackoffStrategy{BaseInterval: durationpb.New(100 * time.Millisecond)}},
	}}
}

func moduleCode(s *core.DataSource) *core.AsyncDataSource {
	return &core.AsyncDataSource{Specifier: &core.AsyncDataSource_Local{Local: s}}
}

// stringValue is a text that checks itself as the messages of Envoy do.
type stringValue struct{ *wrapperspb.StringValue }

func (stringValue) ValidateAll() error { return nil }
