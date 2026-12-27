package render

import (
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	filterchain "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/filter_chain/v3"
	router "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	customheader "github.com/envoyproxy/go-control-plane/envoy/extensions/http/original_ip_detection/custom_header/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// generatedDir is the directory in which the agent writes the files.
const generatedDir = "/etc/envoy/generated/"

// The names under which Envoy knows its extensions.
const (
	managerFilter    = "envoy.filters.network.http_connection_manager"
	routerFilter     = "envoy.filters.http.router"
	addressExtension = "envoy.http.original_ip_detection.custom_header"
)

// publicListener returns the listener for the clients. It has no policies:
// it selects the group by the host.
func (b *builder) publicListener(port, proxies uint32) *listener.Listener {
	m := b.manager(ingressName, ingressName)
	m.UseRemoteAddress = wrapperspb.Bool(true)
	m.XffNumTrustedHops = proxies
	m.RequestHeadersTimeout = seconds(10)
	m.StreamIdleTimeout = seconds(0)
	m.StreamFlushTimeout = seconds(300)
	m.CommonHttpProtocolOptions = &core.HttpProtocolOptions{IdleTimeout: seconds(3600)}
	m.Http2ProtocolOptions = &core.Http2ProtocolOptions{
		MaxConcurrentStreams:        wrapperspb.UInt32(100),
		InitialStreamWindowSize:     wrapperspb.UInt32(64 << 10),
		InitialConnectionWindowSize: wrapperspb.UInt32(1 << 20),
		// One malformed request must not end those of other clients.
		OverrideStreamErrorOnInvalidHttpMessage: wrapperspb.Bool(true),
	}
	l := b.listener(ingressName, m)
	l.Address = socket("0.0.0.0", port)
	l.PerConnectionBufferLimitBytes = wrapperspb.UInt32(32 << 10)
	return l
}

// groupListener returns the internal listener for the APIs of a group. Its
// slots are empty until a route fills them.
func (b *builder) groupListener(apis []*resolve.API, routes string, count int) *listener.Listener {
	path := apis[0].Group.Path
	name := groupName(path)
	m := b.manager(name, routes)
	lists := logLists(apis)
	for _, headers := range lists {
		m.AccessLog = append(m.AccessLog, b.accessLog(name, path, headers, lists))
	}
	m.AccessLog = append(m.AccessLog, b.policyFailed(name, path, count))
	m.UseRemoteAddress = wrapperspb.Bool(false)
	m.OriginalIpDetectionExtensions = []*core.TypedExtensionConfig{{
		Name: addressExtension,
		// The public listener replaces what the client sent in this header.
		TypedConfig: b.pack(listenersFile, name, &customheader.CustomHeaderConfig{HeaderName: "x-envoy-external-address", AllowExtensionToSetAddressAsTrusted: true}),
	}}
	m.StreamIdleTimeout = seconds(300)
	// The public listener adds a few headers and alone decides whether a
	// request is too large.
	m.CommonHttpProtocolOptions = &core.HttpProtocolOptions{MaxHeadersCount: wrapperspb.UInt32(110)}
	m.MaxRequestHeadersKb = wrapperspb.UInt32(64)
	filters := []*hcm.HttpFilter{b.filter(name, pathFilter, keepPath())}
	for i := range count {
		filters = append(filters, b.filter(name, slotName(i), &filterchain.FilterChainConfig{}))
	}
	m.HttpFilters = append(filters, m.HttpFilters...)
	l := b.listener(name, m)
	l.ListenerSpecifier = &listener.Listener_InternalListener{InternalListener: &listener.Listener_InternalListenerConfig{}}
	return l
}

// manager returns what the connection managers of both kinds of listeners
// have in common.
func (b *builder) manager(name, routes string) *hcm.HttpConnectionManager {
	return &hcm.HttpConnectionManager{
		StatPrefix: name,
		RouteSpecifier: &hcm.HttpConnectionManager_Rds{Rds: &hcm.Rds{
			RouteConfigName: routes,
			ConfigSource:    fileSource(routesFile(routes)),
		}},
		HttpFilters:                  []*hcm.HttpFilter{b.filter(name, routerFilter, &router.Router{SuppressEnvoyHeaders: true})},
		NormalizePath:                wrapperspb.Bool(true),
		MergeSlashes:                 true,
		PathWithEscapedSlashesAction: hcm.HttpConnectionManager_REJECT_REQUEST,
		StripPortMode:                &hcm.HttpConnectionManager_StripAnyHostPort{StripAnyHostPort: true},
		ServerHeaderTransformation:   hcm.HttpConnectionManager_PASS_THROUGH,
		LocalReplyConfig:             b.localReply(name),
	}
}

// fileSource lets Envoy read a resource from a file that the agent writes.
func fileSource(file string) *core.ConfigSource {
	return &core.ConfigSource{
		ResourceApiVersion:    core.ApiVersion_V3,
		ConfigSourceSpecifier: &core.ConfigSource_PathConfigSource{PathConfigSource: &core.PathConfigSource{Path: generatedDir + file}},
	}
}

func (b *builder) filter(listener, name string, config message) *hcm.HttpFilter {
	return &hcm.HttpFilter{Name: name, ConfigType: &hcm.HttpFilter_TypedConfig{TypedConfig: b.pack(listenersFile, listener, config)}}
}

func (b *builder) listener(name string, m *hcm.HttpConnectionManager) *listener.Listener {
	return &listener.Listener{Name: name, FilterChains: []*listener.FilterChain{{Filters: []*listener.Filter{{
		Name:       managerFilter,
		ConfigType: &listener.Filter_TypedConfig{TypedConfig: b.pack(listenersFile, name, m)},
	}}}}}
}

func socket(address string, port uint32) *core.Address {
	return &core.Address{Address: &core.Address_SocketAddress{SocketAddress: &core.SocketAddress{
		Address:       address,
		PortSpecifier: &core.SocketAddress_PortValue{PortValue: port},
	}}}
}

func seconds(n int64) *durationpb.Duration { return durationpb.New(time.Duration(n) * time.Second) }
