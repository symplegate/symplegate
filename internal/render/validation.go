package render

import (
	_ "embed"
	"errors"
	"maps"
	"slices"

	bootstrap "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	internal "github.com/envoyproxy/go-control-plane/envoy/extensions/bootstrap/internal_listener/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	wasmfilter "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/wasm/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tls "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/canonical"
)

// noopModule is the policy of noop.wat.
//
//go:embed noop.wasm
var noopModule []byte

// testCertificate and testKey stand for every client certificate, since Envoy
// reads both and compares them when it checks a configuration.
//
//go:embed test-certificate.pem
var testCertificate string

//go:embed test-key.pem
var testKey string

// withTestCertificate returns a secret with the test certificate.
func withTestCertificate(s *tls.Secret) *tls.Secret {
	return &tls.Secret{Name: s.Name, Type: &tls.Secret_TlsCertificate{TlsCertificate: &tls.TlsCertificate{
		CertificateChain: inline(testCertificate), PrivateKey: inline(testKey),
	}}}
}

// withStaticSecrets returns a cluster that takes its client certificate from
// the bootstrap instead of a file.
func (b *builder) withStaticSecrets(c *cluster.Cluster) *cluster.Cluster {
	context := &tls.UpstreamTlsContext{}
	if !c.GetTransportSocket().GetTypedConfig().MessageIs(context) {
		return c
	}
	if c.GetTransportSocket().GetTypedConfig().UnmarshalTo(context) != nil {
		b.fail(clustersFile, c.Name, "holds a TLS context that cannot be read")
		return c
	}
	for _, s := range context.GetCommonTlsContext().GetTlsCertificateSdsSecretConfigs() {
		s.SdsConfig = nil
	}
	c = proto.CloneOf(c)
	c.TransportSocket.ConfigType = &core.TransportSocket_TypedConfig{TypedConfig: b.pack(clustersFile, c.Name, context)}
	return c
}

// withoutModules puts noopModule in the place of every module and test values
// in that of every placeholder. The modules are not at hand, and Envoy loads
// them when it checks a configuration.
func (b *builder) withoutModules(listener string, configs map[string]*anypb.Any) {
	for name, config := range configs {
		filters, off, ok := filtersOf(config)
		if !ok || off {
			continue // the settings that a filter reads from the route
		}
		for _, f := range filters {
			w := &wasmfilter.Wasm{}
			if !f.GetTypedConfig().MessageIs(w) {
				continue
			}
			document := &wrapperspb.StringValue{}
			if f.GetTypedConfig().UnmarshalTo(w) != nil || w.GetConfig().GetConfiguration().UnmarshalTo(document) != nil {
				b.fail(listenersFile, listener, "holds a Wasm filter that cannot be read")
				return
			}
			w.Config.GetVmConfig().Code = moduleCode(&core.DataSource{Specifier: &core.DataSource_InlineBytes{InlineBytes: noopModule}})
			w.Config.Configuration = b.pack(listenersFile, listener, stringValue{wrapperspb.String(withTestValues(document.Value))})
			f.TypedConfig = b.pack(listenersFile, listener, w)
		}
		configs[name] = b.pack(listenersFile, listener, &filterchain.FilterChainConfigPerRoute{FilterChain: &filterchain.FilterChain{Filters: filters}})
	}
}

// Bootstrap returns a bootstrap that holds the whole state, as canonical
// YAML: envoy --mode validate does not read the files that a listener refers
// to (spec 003, Validation with Envoy).
func (s *State) Bootstrap() ([]byte, error) {
	b := &builder{}
	static := &bootstrap.Bootstrap_StaticResources{}
	for _, r := range s.Files[clustersFile] {
		static.Clusters = append(static.Clusters, b.withStaticSecrets(r.(*cluster.Cluster)))
	}
	for _, file := range slices.Sorted(maps.Keys(s.Files)) {
		for _, r := range s.Files[file] {
			if secret, ok := r.(*tls.Secret); ok {
				static.Secrets = append(static.Secrets, withTestCertificate(secret))
			}
		}
	}
	for _, r := range s.Files[listenersFile] {
		l := proto.Clone(r).(*listener.Listener)
		for _, chain := range l.FilterChains {
			for _, f := range chain.Filters {
				m := &hcm.HttpConnectionManager{}
				if err := f.GetTypedConfig().UnmarshalTo(m); err != nil {
					return nil, errors.New("internal error: listener " + l.Name + " holds a filter that is no connection manager")
				}
				for _, routes := range s.Files[routesFile(m.GetRds().GetRouteConfigName())] {
					rc := proto.Clone(routes).(*route.RouteConfiguration)
					for _, host := range rc.VirtualHosts {
						b.withoutModules(l.Name, host.TypedPerFilterConfig)
						for _, r := range host.Routes {
							b.withoutModules(l.Name, r.TypedPerFilterConfig)
						}
					}
					m.RouteSpecifier = &hcm.HttpConnectionManager_RouteConfig{RouteConfig: rc}
				}
				if m.GetRouteConfig() == nil {
					return nil, errors.New("internal error: listener " + l.Name + " has no routes")
				}
				f.ConfigType = &listener.Filter_TypedConfig{TypedConfig: b.pack(listenersFile, l.Name, m)}
			}
		}
		static.Listeners = append(static.Listeners, l)
	}
	out := &bootstrap.Bootstrap{
		StaticResources: static,
		LayeredRuntime: &bootstrap.LayeredRuntime{Layers: []*bootstrap.RuntimeLayer{{
			Name: "gwr",
			LayerSpecifier: &bootstrap.RuntimeLayer_StaticLayer{StaticLayer: &structpb.Struct{Fields: map[string]*structpb.Value{
				// The methods of a route can need more than Envoy's 100.
				"re2.max_program_size.error_level": structpb.NewNumberValue(1000),
			}}},
		}}},
		BootstrapExtensions: []*core.TypedExtensionConfig{{
			Name:        "envoy.bootstrap.internal_listener",
			TypedConfig: b.pack("bootstrap", "envoy.bootstrap.internal_listener", &internal.InternalListener{}),
		}},
	}
	if b.err != nil {
		return nil, b.err
	}
	t, err := tree(out)
	if err != nil {
		return nil, errors.New("internal error: the bootstrap for the check cannot be written")
	}
	return canonical.YAML(t)
}
