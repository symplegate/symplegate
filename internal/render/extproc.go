package render

import (
	"math"
	"slices"
	"time"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	mutation "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extproc "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	upstreams "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
)

const (
	// defaultMaxBytes is the most that a service collects of a body where no
	// size limit says otherwise.
	defaultMaxBytes = 1 << 20
	// maxMetadata is the longest value of gRPC metadata that Envoy accepts.
	maxMetadata = 16 << 10
)

// protectedHeaders are those that no service may change: the names that
// header_mutation refuses, without the ones that Envoy protects itself.
const protectedHeaders = "connection|content-length|keep-alive|proxy-connection|te|trailer|transfer-encoding|upgrade|x-forwarded-host|x-request-id"

// attributes are what a service learns next to the message.
var attributes = []string{
	"xds.route_name", "request.id", "request.headers['x-correlation-id']", "request.headers['traceparent']",
	"filter_state['wasm." + clientProperty + "']", "filter_state['wasm." + planProperty + "']",
}

// buildExtProc calls a service in the pod (spec 003, Custom policies).
func buildExtProc(in input) message {
	d := in.instance.Definition
	i := d.Implementation.V
	in.service(d)
	mode := &extproc.ProcessingMode{RequestHeaderMode: extproc.ProcessingMode_SKIP, ResponseHeaderMode: extproc.ProcessingMode_SKIP}
	out := &extproc.ExternalProcessor{
		GrpcService: &core.GrpcService{
			TargetSpecifier: &core.GrpcService_EnvoyGrpc_{EnvoyGrpc: &core.GrpcService_EnvoyGrpc{ClusterName: serviceName(i.Service.V)}},
			InitialMetadata: []*core.HeaderValue{{Key: "x-gwr-config", Value: metadata(in.document(in))}},
		},
		FailureModeAllow: i.OnFailure.V == "allow",
		ProcessingMode:   mode,
		MessageTimeout:   durationpb.New(timeoutOf(d)),
		StatusOnError:    &typev3.HttpStatus{Code: typev3.StatusCode_ServiceUnavailable},
		RouteCacheAction: extproc.ExternalProcessor_RETAIN,
	}
	body := false
	if slices.Contains(in.directions, model.Request) {
		mode.RequestHeaderMode, out.RequestAttributes = extproc.ProcessingMode_SEND, attributes
		if needs(d, "requestBody") {
			body = true
			mode.RequestBodyMode, mode.RequestTrailerMode = extproc.ProcessingMode_FULL_DUPLEX_STREAMED, extproc.ProcessingMode_SEND
		}
	}
	if slices.Contains(in.directions, model.Response) {
		mode.ResponseHeaderMode, out.ResponseAttributes = extproc.ProcessingMode_SEND, attributes
		if needs(d, "responseBody") {
			body = true
			mode.ResponseBodyMode, mode.ResponseTrailerMode = extproc.ProcessingMode_FULL_DUPLEX_STREAMED, extproc.ProcessingMode_SEND
		}
	}
	can := func(capability string) bool { return in.instance.Can(capability, in.directions) }
	// Envoy keeps the header of a body that the service returns unchanged.
	out.AllowContentLengthHeader = body && !can("modifies-body")
	regex := func(s string) *matcher.RegexMatcher { return &matcher.RegexMatcher{Regex: s} }
	if can("modifies-headers") {
		out.MutationRules = &mutation.HeaderMutationRules{DisallowSystem: wrapperspb.Bool(true), DisallowExpression: regex(protectedHeaders)}
	} else {
		out.MutationRules = &mutation.HeaderMutationRules{DisallowAll: wrapperspb.Bool(true)}
	}
	if !can("can-reject") {
		out.DisableImmediateResponse = true
		return out
	}
	out.MetadataOptions = &extproc.MetadataOptions{ReceivingNamespaces: &extproc.MetadataOptions_MetadataNamespaces{Untyped: []string{"gatewright"}}}
	if out.MutationRules.DisallowAll != nil {
		// The rules hold for the headers of a rejection as well.
		out.MutationRules.AllowExpression = regex("retry-after")
	}
	return out
}

func timeoutOf(d *model.PolicyDefinition) time.Duration {
	out, _ := schema.ParseDuration(d.Implementation.V.Timeout.V)
	return out
}

func serviceName(service string) string { return resourceName("service", service) }

// service adds the cluster of the service of a definition, and records it.
func (b *builder) service(d *model.PolicyDefinition) {
	i := d.Implementation.V
	s := bundle.Service{Name: i.Service.V}
	if local := i.Local.V; local != nil {
		s.Image, s.Digest = local.Image.V, local.Digest.V
	}
	record(b, b.services, s.Name, s, "containers have the name")
	b.add(clustersFile, b.serviceCluster(s.Name))
}

// serviceCluster returns the cluster of a service in the pod. It limits
// nothing: the service does that itself.
func (b *builder) serviceCluster(service string) *cluster.Cluster {
	c := newCluster(serviceName(service), &core.Address{Address: &core.Address_Pipe{Pipe: &core.Pipe{Path: "/var/run/gwr/proc/" + service + ".sock"}}})
	c.CircuitBreakers = unlimited()
	c.TypedExtensionProtocolOptions = map[string]*anypb.Any{
		"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": b.pack(clustersFile, c.Name, &upstreams.HttpProtocolOptions{
			UpstreamProtocolOptions: &upstreams.HttpProtocolOptions_ExplicitHttpConfig_{ExplicitHttpConfig: &upstreams.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &upstreams.HttpProtocolOptions_ExplicitHttpConfig_Http2ProtocolOptions{Http2ProtocolOptions: &core.Http2ProtocolOptions{}},
			}},
		}),
	}
	return c
}

// unlimited lifts Envoy's default limits of 1024 connections and requests.
func unlimited() *cluster.CircuitBreakers {
	most := wrapperspb.UInt32(math.MaxUint32)
	return &cluster.CircuitBreakers{Thresholds: []*cluster.CircuitBreakers_Thresholds{{
		MaxConnections: most, MaxPendingRequests: most, MaxRequests: most,
	}}}
}

// SizeLimit returns the largest body that a route lets through to a policy
// that reads it, and the instance that sets it: the smallest of the size
// limits of the route, wherever they stand, else 1 MiB and nil. One whose
// config is unknown or has a finding does not count.
func SizeLimit(c *resolve.Chain) (int64, *resolve.Instance) {
	least, by := int64(defaultMaxBytes), (*resolve.Instance)(nil)
	for _, i := range c.Instances {
		if i.Adapter == nil || i.Adapter.Name != sizeAdapter || i.Config == nil || i.ConfigFault {
			continue
		}
		if n := decode[struct{ MaxRequestBytes int64 }](i.Config).MaxRequestBytes; by == nil || n < least {
			least, by = n, i
		}
	}
	return least, by
}

// SizeLimitKnown reports whether SizeLimit sees every size limit of a route:
// none is left out or has a finding, and no other policy could be one.
func SizeLimitKnown(c *resolve.Chain) bool {
	return !c.Incomplete && !slices.ContainsFunc(c.Instances, func(i *resolve.Instance) bool {
		im := i.Definition.Implementation.V
		a := schema.AdapterOf(im.Type.V, im.Filter.V)
		return a == nil || a.Name == sizeAdapter && (i.Adapter == nil || i.Config == nil || i.ConfigFault)
	})
}

// ReadsRequests reports whether the service of an instance collects the
// bodies of requests.
func ReadsRequests(i *resolve.Instance) bool {
	return i.Definition.Implementation.V.Type.V == model.TypeExtProc && slices.Contains(i.Directions, model.Request) && needs(i.Definition, "requestBody")
}

// DocumentTooLong reports whether Envoy would refuse the document that the
// service of an instance gets on a route. It is false for a chain whose
// filters cannot be put in order: one with RENDER_ORDER or with a policy whose
// adapter is not known.
func DocumentTooLong(m Model, a *resolve.API, c *resolve.Chain, i *resolve.Instance) bool {
	if i.Definition.Implementation.V.Type.V != model.TypeExtProc || i.Config == nil || len(orderClashes(c)) > 0 ||
		slices.ContainsFunc(c.Instances, func(x *resolve.Instance) bool { return x.Adapter == nil }) {
		return false
	}
	b := newBuilder(m)
	return slices.ContainsFunc(sequence(c), func(p part) bool {
		return p.instance == i && len(metadata(b.document(b.input(clustersFile, a, c, p)))) > maxMetadata
	})
}
