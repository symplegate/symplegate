package render

import (
	"bytes"
	"crypto/tls"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	router "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	hcm "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

func value[T any](v T) model.Value[T] { return model.Value[T]{V: v, Node: &source.Node{}} }

// api returns an API of the group g with one default route.
func api(change func(*resolve.API)) *resolve.API {
	a := &resolve.API{
		Group:  &model.Group{Path: "g"},
		API:    &model.API{Host: value("a.example.com"), Upstream: value("http://a.internal")},
		Chains: []*resolve.Chain{{Key: resolve.RouteKey{Default: true}}},
	}
	a.API.Name = "a"
	change(a)
	return a
}

// testBuilder returns the builder for the gateway main in prod.
func testBuilder() *builder {
	b := newBuilder(Model{Gateway: &model.Gateway{}, Environment: &model.Environment{}})
	b.gateway.ID.Name, b.environment.ID.Name = "main", "prod"
	return b
}

// Slice returns an error for an API that has one, so that nothing is left out
// silently.
func TestSliceRefuses(t *testing.T) {
	for want, change := range map[string]func(*resolve.API){
		"": func(*resolve.API) {},
		"internal error: api g:a cannot be rendered: the policy acme-geo of route default has an error": func(a *resolve.API) {
			a.Chains[0].Instances = []*resolve.Instance{{ID: "acme-geo", Config: &resolve.Value{}}}
		},
		"internal error: api g:a cannot be rendered: the policy gwr-size-limit of route default has an error": func(a *resolve.API) {
			a.Chains[0].Instances = []*resolve.Instance{{ID: "gwr-size-limit", Adapter: schema.AdapterOf(model.TypeEnvoy, "envoy.filters.http.buffer")}}
		},
		"internal error: api g:a cannot be rendered: the policy gwr-jwt of route default has an error": func(a *resolve.API) {
			a.Chains[0].Instances = []*resolve.Instance{{ID: "gwr-jwt", Adapter: schema.AdapterOf(model.TypeEnvoy, "envoy.filters.http.jwt_authn"), Config: &resolve.Value{}, ConfigFault: true}}
		},
		"internal error: api g:a cannot be rendered: the service of the policy acme of route default has no address": func(a *resolve.API) {
			acme := serviceInstance(t, nil, nil, "{}")
			acme.Definition.Implementation.V.Local = model.Value[*model.Local]{V: &model.Local{}}
			a.Chains[0].Instances = []*resolve.Instance{acme}
		},
		"internal error: api g:a cannot be rendered: the policies of route default are not known": func(a *resolve.API) { a.Chains[0].Incomplete = true },
		"internal error: api g:a cannot be rendered: the plan gold has an error":                  func(a *resolve.API) { a.Plans = []*resolve.Plan{{Name: "gold"}} },
		"internal error: api g:a cannot be rendered: the contract of g:client has an error": func(a *resolve.API) {
			a.Contracts = []*resolve.Contract{{Contract: &model.Contract{Client: value("g:client")}}}
		},
		"internal error: api g:a cannot be rendered: the policies of route default exclude each other": func(a *resolve.API) {
			a.Chains[0] = policies(t, "", "web cors { allowOrigins: ['*'] }", "pages cors { allowOrigins: ['*'] }")
		},
		"internal error: api g:a cannot be rendered: the policies of route /request exclude each other": func(a *resolve.API) {
			one := policies(t, "/request", "web cors { allowOrigins: ['*'] }")
			one.Instances[0].Directions, one.Response = []string{model.Request}, nil
			a.Chains = append([]*resolve.Chain{one}, a.Chains...)
		},
		"internal error: api g:a cannot be rendered: the policies of route /x exclude each other": func(a *resolve.API) {
			a.Chains = append([]*resolve.Chain{policies(t, "/x", "a gwr.route { timeout: 1s }", "b gwr.route { timeout: 1s }")}, a.Chains...)
		},
	} {
		gateway := &model.Gateway{Listener: value(&model.Listener{})}
		s, err := Slice(Model{Gateway: gateway, Environment: &model.Environment{}, APIs: []*resolve.API{api(change)}})
		if got := errorText(err); got != want || (s == nil) != (want != "") {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Every adapter that gwr validate knows can be rendered.
func TestAdaptersRendered(t *testing.T) {
	for _, name := range append(schema.Filters(), model.TypeWasm, model.TypeExtProc) {
		if (builds[name] != nil) == slices.Contains(routeFeatures, name) {
			t.Errorf("%s has no code that renders it, or two", name)
		}
	}
}

// What only a bug can cause stops the run instead of reaching a file.
func TestBuilderErrors(t *testing.T) {
	good := func(name string) *cluster.Cluster { return newCluster(name, socket("10.0.0.1", 80)) }
	for want, build := range map[string]func(*builder){
		"": func(b *builder) {
			b.add(clustersFile, good("a"))
			b.add(clustersFile, good("a"))
			b.add(clustersFile, good("b"))
		},
		"internal error: envoy/cds.yaml: resource a occurs twice with different content": func(b *builder) {
			b.add(clustersFile, good("a"))
			b.add(clustersFile, newCluster("a", socket("10.0.0.2", 80)))
			b.add(clustersFile, newCluster("b", socket("10.0.0.3", 65536)))
		},
		"internal error: envoy/cds.yaml: resource a breaks a rule of Envoy's API at LoadAssignment.Endpoints[0].LbEndpoints[0].Endpoint.Address.SocketAddress.PortValue": func(b *builder) {
			b.add(clustersFile, newCluster("a", socket("10.0.0.1", 65536)))
		},
		"internal error: envoy/lds.yaml: resource l breaks a rule of Envoy's API at Router.StrictCheckHeaders[0]": func(b *builder) {
			b.pack(listenersFile, "l", &router.Router{StrictCheckHeaders: []string{"x"}})
		},
		"internal error: envoy/cds.yaml: resource upstream---g---a has no certificates for the file in ca": func(b *builder) {
			b.ca = func(model.Value[string]) string { return "" }
			b.upstreamCluster(api(func(a *resolve.API) { a.API.UpstreamTLS = value(&model.UpstreamTLS{CA: value("ca.pem")}) }))
		},
		"internal error: envoy/lds.yaml: resource l holds a Address that cannot be written": func(b *builder) {
			b.pack(listenersFile, "l", socket("\xff", 80))
		},
		"internal error: two containers have the name acme": func(b *builder) {
			for _, digest := range []string{"sha256:1", "sha256:1", "sha256:2"} {
				b.need(&State{services: map[string]bundle.Service{"acme": {Name: "acme", Digest: digest}}})
			}
		},
		"internal error: two files have the path sales/@0123456789ab/a.yaml": func(b *builder) {
			for _, content := range []string{"a", "a", "b"} {
				b.need(&State{data: map[string][]byte{"sales/@0123456789ab/a.yaml": []byte(content)}})
			}
		},
	} {
		b := testBuilder()
		build(b)
		if got := errorText(b.err); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
		if want == "" && len(b.Files[clustersFile]) != 2 {
			t.Errorf("%d clusters, want 2", len(b.Files[clustersFile]))
		}
	}
}

// Slice returns the first error of the builder and no files.
func TestSliceReturnsErrors(t *testing.T) {
	gateway := &model.Gateway{Listener: value(&model.Listener{Port: value(int64(65536))})}
	s, err := Slice(Model{Gateway: gateway, Environment: &model.Environment{}})
	if want := "internal error: envoy/lds.yaml: resource gwr---ingress breaks a rule of Envoy's API at Address.SocketAddress.PortValue"; s != nil || errorText(err) != want {
		t.Errorf("got %v, %v, want %q", s, err, want)
	}
}

// The same input always gives the same error, whatever else is wrong.
func TestSliceReturnsTheFirstError(t *testing.T) {
	var apis []*resolve.API
	for _, name := range []string{"g", "h", "i", "j"} {
		apis = append(apis, api(func(a *resolve.API) {
			a.Group.Path = name
			a.API.Host = value(name + bundle.Placeholder("x"))
		}))
	}
	for range 20 {
		_, err := Slice(Model{Gateway: &model.Gateway{Listener: value(&model.Listener{})}, Environment: &model.Environment{}, APIs: apis})
		if want := "internal error: envoy/rds/g.yaml: resource g has text that looks like a placeholder"; errorText(err) != want {
			t.Fatalf("got %q, want %q", errorText(err), want)
		}
	}
}

// The same message always gives the same bytes, also one with a map.
func TestPackIsDeterministic(t *testing.T) {
	labels := map[string]*structpb.Value{}
	for i := range 20 {
		labels[strings.Repeat("k", i+1)] = structpb.NewNumberValue(float64(i))
	}
	b := &builder{}
	first := b.pack(clustersFile, "a", &core.Metadata{FilterMetadata: map[string]*structpb.Struct{"x": {Fields: labels}}})
	for range 20 {
		if next := b.pack(clustersFile, "a", &core.Metadata{FilterMetadata: map[string]*structpb.Struct{"x": {Fields: labels}}}); !bytes.Equal(first.Value, next.Value) {
			t.Fatal("two packed messages differ")
		}
	}
}

// Envoy refuses a certificate and a key that do not belong together.
func TestTestCertificate(t *testing.T) {
	pair, err := tls.X509KeyPair([]byte(testCertificate), []byte(testKey))
	if err != nil {
		t.Fatal(err)
	}
	c := pair.Leaf
	if len(pair.Certificate) != 1 || c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) != nil {
		t.Error("the test certificate is not one self-signed certificate")
	}
	if c.Subject.String() != "CN=gwr-test" || !c.NotBefore.Equal(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) || !c.NotAfter.Equal(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)) {
		t.Errorf("%s from %s to %s", c.Subject, c.NotBefore, c.NotAfter)
	}
}

// The chain of an API that is gone decides only about the form of its answer,
// also if a policy in it has an error.
func TestSliceOfGoneAPI(t *testing.T) {
	broken := &resolve.Instance{ID: "acme-geo"}
	for _, soap := range []bool{false, true} {
		a := api(func(a *resolve.API) {
			a.Gone, a.Chains[0].Instances = true, []*resolve.Instance{broken}
			if soap {
				a.Chains[0].Instances = append(a.Chains[0].Instances, &resolve.Instance{ID: "faults", Adapter: schema.AdapterOf(model.TypeEnvoy, soapAdapter)})
			}
		})
		s, err := Slice(Model{Gateway: &model.Gateway{Listener: value(&model.Listener{})}, Environment: &model.Environment{}, APIs: []*resolve.API{a}})
		if err != nil {
			t.Fatal(err)
		}
		r := s.Files[routesFile(ingressName)][0].(*route.RouteConfiguration).VirtualHosts[0].Routes[0]
		if r.GetDirectResponse().GetStatus() != 410 || (r.Metadata != nil) != soap || len(s.Files) != 3 || len(s.Files[listenersFile]) != 1 || len(s.Files[clustersFile]) != 0 {
			t.Errorf("soap %v: route %v, files %v", soap, r, s.Files)
		}
	}
}

func TestFieldOf(t *testing.T) {
	// The cause of a wrong host name is an error without a field.
	err := (&fieldError{field: "A", cause: &fieldError{field: "B", cause: errors.New("text")}})
	if got := fieldOf(err); got != "A.B" {
		t.Errorf("fieldOf: %q", got)
	}
}

type fieldError struct {
	field string
	cause error
}

func (e *fieldError) Error() string { return e.field }
func (e *fieldError) Field() string { return e.field }
func (e *fieldError) Cause() error  { return e.cause }

func TestEncodeErrors(t *testing.T) {
	for name, want := range map[string]string{
		"\xff":                    "internal error: envoy/cds.yaml: resource \xff cannot be written",
		strings.Repeat("a", 1023): "",
	} {
		b := testBuilder()
		b.Files[clustersFile] = []Resource{&cluster.Cluster{Name: name}}
		if s, err := b.finish(nil); errorText(err) != want || (s == nil) != (want != "") {
			t.Errorf("%q: %v", name, err)
		}
	}
	b := testBuilder()
	b.Files[clustersFile] = []Resource{&cluster.Cluster{Name: "c", TypedExtensionProtocolOptions: map[string]*anypb.Any{strings.Repeat("a", 1023): {}}}}
	if _, err := b.finish(nil); errorText(err) != "internal error: envoy/cds.yaml: resource c cannot be written: canonical YAML: a key is longer than a line may hold" {
		t.Errorf("a long key: %v", err)
	}
	s := &State{Files: map[string][]Resource{listenersFile: {&listener.Listener{Name: "l", FilterChains: []*listener.FilterChain{{Filters: []*listener.Filter{{Name: "x"}}}}}}}}
	if _, err := s.Bootstrap(nil); err == nil || err.Error() != "internal error: listener l holds a filter that is no connection manager" {
		t.Errorf("Bootstrap with another filter: %v", err)
	}
	s = &State{Files: map[string][]Resource{listenersFile: {b.publicListener(8080, 1)}}}
	if _, err := s.Bootstrap(nil); err == nil || err.Error() != "internal error: listener gwr---ingress has no routes" {
		t.Errorf("Bootstrap without the routes: %v", err)
	}
	s = &State{Files: map[string][]Resource{clustersFile: {&cluster.Cluster{Name: "c", TransportSocket: &core.TransportSocket{ConfigType: &core.TransportSocket_TypedConfig{
		TypedConfig: &anypb.Any{TypeUrl: typePrefix + "envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext", Value: []byte{0xff}},
	}}}}}}
	if _, err := s.Bootstrap(nil); err == nil || err.Error() != "internal error: envoy/cds.yaml: resource c holds a TLS context that cannot be read" {
		t.Errorf("Bootstrap with a broken TLS context: %v", err)
	}
	manager, err := anypb.New(&hcm.HttpConnectionManager{RouteSpecifier: &hcm.HttpConnectionManager_Rds{Rds: &hcm.Rds{RouteConfigName: "l"}}})
	if err != nil {
		t.Fatal(err)
	}
	s = &State{Files: map[string][]Resource{
		listenersFile:   {&listener.Listener{Name: "l", FilterChains: []*listener.FilterChain{{Filters: []*listener.Filter{{Name: "x", ConfigType: &listener.Filter_TypedConfig{TypedConfig: manager}}}}}}},
		routesFile("l"): {&route.RouteConfiguration{Name: "l"}},
	}}
	if _, err := s.Bootstrap(nil); err == nil || err.Error() != "internal error: envoy/lds.yaml: resource l breaks a rule of Envoy's API at HttpConnectionManager.StatPrefix" {
		t.Errorf("Bootstrap with a manager that breaks a rule: %v", err)
	}
}
