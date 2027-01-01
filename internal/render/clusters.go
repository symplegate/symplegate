package render

import (
	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpoint "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	tls "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	upstreams "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	matcher "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// hairpin starts the names of the clusters that lead from the public
// listener to those of the groups.
const hairpin = "hcm"

// caBundle holds the certificates of the public CAs in the Envoy image.
const caBundle = "/etc/ssl/certs/ca-certificates.crt"

func upstreamName(a *resolve.API) string { return resourceName("upstream", a.Group.Path, a.API.Name) }

// groupCluster returns the cluster that leads to the listener of a group. It
// limits nothing, so that only the limits of the upstreams count.
func (b *builder) groupCluster(path string) *cluster.Cluster {
	c := newCluster(resourceName(hairpin, path), &core.Address{Address: &core.Address_EnvoyInternalAddress{EnvoyInternalAddress: &core.EnvoyInternalAddress{
		AddressNameSpecifier: &core.EnvoyInternalAddress_ServerListenerName{ServerListenerName: groupName(path)},
	}}})
	c.CircuitBreakers = unlimited()
	c.TypedExtensionProtocolOptions = map[string]*anypb.Any{
		"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": b.pack(clustersFile, c.Name, &upstreams.HttpProtocolOptions{
			// The group adds headers to an answer that it has accepted.
			CommonHttpProtocolOptions: &core.HttpProtocolOptions{MaxHeadersCount: wrapperspb.UInt32(1000), MaxResponseHeadersKb: wrapperspb.UInt32(8192)},
			UpstreamProtocolOptions: &upstreams.HttpProtocolOptions_ExplicitHttpConfig_{ExplicitHttpConfig: &upstreams.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &upstreams.HttpProtocolOptions_ExplicitHttpConfig_HttpProtocolOptions{HttpProtocolOptions: &core.Http1ProtocolOptions{}},
			}},
		}),
	}
	return c
}

// upstreamCluster returns the cluster of the backend of an API.
func (b *builder) upstreamCluster(a *resolve.API) *cluster.Cluster {
	name, u := upstreamName(a), parseUpstream(a.API.Upstream.V)
	return b.hostCluster(name, u, b.tlsContext(name, u, a.API.UpstreamTLS.V))
}

// tlsContext returns how Envoy connects to the host of a cluster, with what t,
// which may be nil, changes: the CAs it trusts and the certificate it presents.
func (b *builder) tlsContext(cluster string, u upstream, t *model.UpstreamTLS) *tls.UpstreamTlsContext {
	context := u.tlsContext()
	if t == nil {
		return context
	}
	if t.CA.Set() {
		certificates := b.ca(t.CA)
		if certificates == "" {
			b.fail(clustersFile, cluster, "has no certificates for the file in ca")
		}
		context.CommonTlsContext.GetValidationContext().TrustedCa = inline(certificates)
	}
	if t.ClientCertificate.Set() {
		context.CommonTlsContext.TlsCertificateSdsSecretConfigs = []*tls.SdsSecretConfig{{Name: cluster, SdsConfig: fileSource(secretsFile(cluster))}}
	}
	return context
}

// addClientCertificate adds the secret with the certificate that Envoy
// presents to the host of a cluster, if t names one. It has the name of the
// cluster, and the agent fills it in. id starts the ids of its two parts.
func (b *builder) addClientCertificate(cluster, id string, t *model.UpstreamTLS) {
	if t == nil || !t.ClientCertificate.Set() {
		return
	}
	c := t.ClientCertificate.V
	part := func(name, format string) *core.DataSource {
		return inline(b.placeholder(bundle.Credential{ID: id + "/" + name, Path: c.Credential.V, Version: versionOf(c.Version), Format: format}))
	}
	b.add(secretsFile(cluster), &tls.Secret{Name: cluster, Type: &tls.Secret_TlsCertificate{TlsCertificate: &tls.TlsCertificate{
		CertificateChain: part("certificate", bundle.FormatCertificate),
		PrivateKey:       part("private-key", bundle.FormatPrivateKey),
	}}})
}

// hostCluster returns the cluster of a host outside the gateway. context
// counts only with https.
func (b *builder) hostCluster(name string, u upstream, context *tls.UpstreamTlsContext) *cluster.Cluster {
	c := newCluster(name, socket(u.host, u.port))
	if !u.ip {
		c.ClusterDiscoveryType = &cluster.Cluster_Type{Type: cluster.Cluster_STRICT_DNS}
		c.DnsLookupFamily = cluster.Cluster_V4_PREFERRED
	}
	if u.tls {
		c.TransportSocket = &core.TransportSocket{
			Name:       "envoy.transport_sockets.tls",
			ConfigType: &core.TransportSocket_TypedConfig{TypedConfig: b.pack(clustersFile, name, context)},
		}
	}
	return c
}

// tlsContext checks the certificate of the host against the public CAs and the
// host, which it also sends as SNI unless it is an IP address.
func (u upstream) tlsContext() *tls.UpstreamTlsContext {
	kind, sni := tls.SubjectAltNameMatcher_DNS, u.host
	if u.ip {
		kind, sni = tls.SubjectAltNameMatcher_IP_ADDRESS, ""
	}
	return &tls.UpstreamTlsContext{Sni: sni, CommonTlsContext: &tls.CommonTlsContext{
		// Envoy's own maximum towards a backend is TLS 1.2.
		TlsParams: &tls.TlsParameters{TlsMaximumProtocolVersion: tls.TlsParameters_TLSv1_3},
		ValidationContextType: &tls.CommonTlsContext_ValidationContext{ValidationContext: &tls.CertificateValidationContext{
			TrustedCa: &core.DataSource{Specifier: &core.DataSource_Filename{Filename: caBundle}},
			MatchTypedSubjectAltNames: []*tls.SubjectAltNameMatcher{{
				SanType: kind,
				Matcher: &matcher.StringMatcher{MatchPattern: &matcher.StringMatcher_Exact{Exact: u.host}},
			}},
		}},
	}}
}

// newCluster returns a cluster with one fixed address.
func newCluster(name string, a *core.Address) *cluster.Cluster {
	return &cluster.Cluster{
		Name:                 name,
		ClusterDiscoveryType: &cluster.Cluster_Type{Type: cluster.Cluster_STATIC},
		ConnectTimeout:       seconds(5),
		LoadAssignment: &endpoint.ClusterLoadAssignment{ClusterName: name, Endpoints: []*endpoint.LocalityLbEndpoints{{
			LbEndpoints: []*endpoint.LbEndpoint{{HostIdentifier: &endpoint.LbEndpoint_Endpoint{Endpoint: &endpoint.Endpoint{Address: a}}}},
		}}},
	}
}
