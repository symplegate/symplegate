package render

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extproc "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	upstreams "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	"google.golang.org/protobuf/proto"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/canonical"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// serviceInstance returns an instance of a policy of type extProc. Its
// capabilities are "<name>[/<direction>][?<property>]".
func serviceInstance(t *testing.T, needs, capabilities []string, configuration string) *resolve.Instance {
	t.Helper()
	impl := &model.Implementation{Type: value(model.TypeExtProc), Service: value("acme"), Timeout: value("2s"), OnFailure: value("deny"), Local: value(&model.Local{})}
	for _, n := range needs {
		impl.Needs.V = append(impl.Needs.V, value(n))
	}
	face := &model.Interface{}
	for _, text := range capabilities {
		text, when, conditional := strings.Cut(text, "?")
		name, direction, limited := strings.Cut(text, "/")
		c := &model.Capability{CapabilityName: value(name)}
		if limited {
			c.Directions = value([]model.Value[string]{value(direction)})
		}
		if conditional {
			c.When = value("config." + when)
		}
		face.Capabilities.V = append(face.Capabilities.V, c)
	}
	d := &model.PolicyDefinition{Interface: value(face), Implementation: value(impl)}
	d.ID.Name, d.ID.Version = "acme", "1.0.0"
	return &resolve.Instance{
		ID: "acme", Definition: d, Adapter: schema.AdapterOf(model.TypeExtProc, ""),
		Directions: []string{model.Request, model.Response}, Config: config(t, configuration),
	}
}

// serviceFilter returns the filter for the parts of an instance that act in
// some directions.
func serviceFilter(i *resolve.Instance, directions ...string) *extproc.ExternalProcessor {
	b := testBuilder()
	in := b.input("f", api(func(*resolve.API) {}), &resolve.Chain{}, part{instance: i})
	in.directions = directions
	return buildExtProc(in).(*extproc.ExternalProcessor)
}

func TestExtProcModes(t *testing.T) {
	mode := func(m *extproc.ProcessingMode) string {
		return strings.Join([]string{m.RequestHeaderMode.String(), m.RequestBodyMode.String(), m.RequestTrailerMode.String(),
			m.ResponseHeaderMode.String(), m.ResponseBodyMode.String(), m.ResponseTrailerMode.String()}, " ")
	}
	const none, streamed = " NONE DEFAULT ", " FULL_DUPLEX_STREAMED SEND "
	headers, all := []string{"requestHeaders", "responseHeaders"}, []string{"requestHeaders", "requestBody", "responseHeaders", "responseBody"}
	for _, test := range []struct {
		needs, capabilities, directions []string
		mode                            string
		attributes                      string // of the request and of the response
		length                          bool
	}{
		{headers, nil, []string{model.Request}, "SEND" + none + "SKIP NONE DEFAULT", "6 0", false},
		{headers, nil, []string{model.Response}, "SKIP" + none + "SEND NONE DEFAULT", "0 6", false},
		{headers, nil, []string{model.Request, model.Response}, "SEND" + none + "SEND NONE DEFAULT", "6 6", false},
		{all, nil, []string{model.Request, model.Response}, "SEND" + streamed + "SEND" + strings.TrimSuffix(streamed, " "), "6 6", true},
		{append([]string{"responseBody"}, headers...), nil, []string{model.Request, model.Response}, "SEND" + none + "SEND" + strings.TrimSuffix(streamed, " "), "6 6", true},
		{all, nil, []string{model.Request}, "SEND" + streamed + "SKIP NONE DEFAULT", "6 0", true},
		{all, []string{"modifies-body"}, []string{model.Response}, "SKIP" + none + "SEND" + strings.TrimSuffix(streamed, " "), "0 6", false},
		{all, []string{"modifies-body/request"}, []string{model.Response}, "SKIP" + none + "SEND" + strings.TrimSuffix(streamed, " "), "0 6", true},
	} {
		f := serviceFilter(serviceInstance(t, test.needs, test.capabilities, "{}"), test.directions...)
		got := strconv.Itoa(len(f.RequestAttributes)) + " " + strconv.Itoa(len(f.ResponseAttributes))
		if mode(f.ProcessingMode) != test.mode || got != test.attributes || f.AllowContentLengthHeader != test.length || f.FailureModeAllow {
			t.Errorf("%v %v on %v: got %s, attributes %s, length %t", test.needs, test.capabilities, test.directions, mode(f.ProcessingMode), got, f.AllowContentLengthHeader)
		}
	}
	i := serviceInstance(t, headers, nil, "{}")
	i.Definition.Implementation.V.OnFailure = value("allow")
	if !serviceFilter(i, model.Request).FailureModeAllow {
		t.Error("onFailure: allow has no effect")
	}
}

func TestExtProcCapabilities(t *testing.T) {
	const (
		nothing = "no rejection, no headers"
		reject  = "rejection, only retry-after"
		headers = "no rejection, headers"
		both    = "rejection, headers"
	)
	for _, test := range []struct {
		capabilities []string
		config       string
		directions   []string
		want         string
	}{
		{[]string{"reads-body"}, "{}", []string{model.Request}, nothing},
		{[]string{"can-reject"}, "{}", []string{model.Request}, reject},
		{[]string{"can-reject", "modifies-headers"}, "{}", []string{model.Request}, both},
		{[]string{"modifies-headers?add"}, "{ add: false }", []string{model.Request}, nothing},
		{[]string{"modifies-headers?add"}, "{ add: true }", []string{model.Request}, headers},
		{[]string{"modifies-headers?add"}, "{}", []string{model.Request}, nothing},
		{[]string{"modifies-headers?add", "modifies-headers/response"}, "{}", []string{model.Response}, headers},
		{[]string{"can-reject/request"}, "{}", []string{model.Request, model.Response}, reject},
		{[]string{"can-reject/request"}, "{}", []string{model.Response}, nothing},
	} {
		f := serviceFilter(serviceInstance(t, nil, test.capabilities, test.config), test.directions...)
		got := "rejection"
		if f.DisableImmediateResponse {
			got = "no rejection"
		}
		if f.DisableImmediateResponse != (f.MetadataOptions == nil) {
			t.Errorf("%v: a filter that cannot reject may set metadata, or the other way round", test.capabilities)
		}
		switch r := f.MutationRules; {
		case r.DisallowSystem.GetValue() && r.DisallowExpression.GetRegex() == protectedHeaders && r.AllowExpression == nil && r.DisallowAll == nil:
			got += ", headers"
		case r.DisallowAll.GetValue() && r.AllowExpression.GetRegex() == "retry-after":
			got += ", only retry-after"
		case r.DisallowAll.GetValue() && r.AllowExpression == nil:
			got += ", no headers"
		}
		if got != test.want {
			t.Errorf("%v with %s on %v: got %s, want %s", test.capabilities, test.config, test.directions, got, test.want)
		}
	}
}

// The names are those that header_mutation refuses in requests, but for the
// ones that Envoy itself protects.
func TestProtectedHeaders(t *testing.T) {
	names := strings.Split(protectedHeaders, "|")
	if !slices.IsSorted(names) {
		t.Errorf("%v is not sorted", names)
	}
	adapter := schema.AdapterOf(model.TypeEnvoy, "envoy.filters.http.header_mutation")
	accepted := func(name string) bool {
		docs, _ := source.Parse("config", []byte("{ request: { set: { "+name+": x } } }"))
		found, err := adapter.Config.CheckConfig(docs[0].Root, nil, "config", nil, schema.ConfigCheck{Config: testCodeConfig, Credential: schema.CodeCredentialLiteral})
		if err != nil {
			t.Fatal(err)
		}
		return len(found) == 0
	}
	for _, name := range names {
		if accepted(name) {
			t.Errorf("header_mutation accepts %s", name)
		}
	}
	if !accepted("x-other") {
		t.Error("header_mutation refuses x-other")
	}
}

func TestSizeLimit(t *testing.T) {
	const limit = " buffer { maxRequestBytes: "
	for _, test := range []struct {
		texts []string
		want  int64
		by    string
	}{
		{nil, 1 << 20, ""},
		{[]string{"a" + limit + "5242880 }", "b" + limit + "6291456 }"}, 5242880, "a"},
		{[]string{"a" + limit + "6291456 }", "ip rbac { deny: [10.0.0.0/8] }", "b" + limit + "5242880 }"}, 5242880, "b"},
		{[]string{"a" + limit + "10 }", "b" + limit + "10 }"}, 10, "a"},
	} {
		c := policies(t, "", test.texts...)
		c.Instances = append(c.Instances, &resolve.Instance{ID: "unknown"}, &resolve.Instance{ID: "broken", Adapter: schema.AdapterOf(model.TypeEnvoy, sizeAdapter)})
		got, by := SizeLimit(c)
		if got != test.want || (by == nil) != (test.by == "") || by != nil && by.ID != test.by {
			t.Errorf("%v: got %d by %v, want %d by %s", test.texts, got, by, test.want, test.by)
		}
	}
}

// The document of a service states the limits of the parts that it reads.
func TestServiceDocument(t *testing.T) {
	limits := []string{"size buffer { maxRequestBytes: 10 }"}
	for _, test := range []struct {
		needs, directions, limits []string
		want                      string
	}{
		{[]string{"requestHeaders"}, []string{model.Request}, limits, `"onFailure":"deny","timeoutMs":2000}`},
		{[]string{"requestBody", "responseBody"}, []string{model.Request, model.Response}, limits, `"maxRequestBytes":10,"maxResponseBytes":1048576,"onFailure":"deny","timeoutMs":2000}`},
		{[]string{"requestHeaders", "responseHeaders", "responseBody"}, []string{model.Request, model.Response}, limits, `"maxResponseBytes":1048576,"onFailure":"deny","timeoutMs":2000}`},
		{[]string{"requestBody", "responseBody"}, []string{model.Request}, nil, `"maxRequestBytes":1048576,"onFailure":"deny","timeoutMs":2000}`},
		{[]string{"requestBody", "responseBody"}, []string{model.Response}, limits, `"maxResponseBytes":1048576,"onFailure":"deny","timeoutMs":2000}`},
	} {
		b := testBuilder()
		in := b.input("f", api(func(*resolve.API) {}), policies(t, "", test.limits...), part{instance: serviceInstance(t, test.needs, nil, "{}")})
		in.directions = test.directions
		if got := b.document(in); !strings.Contains(got, `"logLevel":"info",`+test.want) {
			t.Errorf("%v on %v: got %s, want %s", test.needs, test.directions, got, test.want)
		}
	}
}

func TestDocumentFiles(t *testing.T) {
	b := testBuilder()
	b.file = func(v *resolve.Value) (string, map[string][]byte) {
		if v.File != "/repo/a.yaml" {
			return "", nil
		}
		return "@0123456789ab/a.yaml", map[string][]byte{"@0123456789ab/a.yaml": []byte("a"), "@0123456789ab/b.yaml": []byte("b")}
	}
	v := config(t, "{ spec: a.yaml, other: b.yaml }")
	v.Props["spec"].File = "/repo/a.yaml"
	if got := canonical.JSON(b.plain(v, "sales/orders")); got != `{"other":"b.yaml","spec":"/etc/gwr/files/sales/orders/@0123456789ab/a.yaml"}` || b.err != nil {
		t.Errorf("got %s, %v", got, b.err)
	}
	if want := map[string][]byte{"sales/orders/@0123456789ab/a.yaml": []byte("a"), "sales/orders/@0123456789ab/b.yaml": []byte("b")}; !reflect.DeepEqual(b.data, want) {
		t.Errorf("recorded %q", b.data)
	}
	v.Props["other"].File = "/repo/b.yaml"
	if b.plain(v, "sales/orders"); errorText(b.err) != "internal error: a policy needs a file that was not read" {
		t.Errorf("a file that is not known: %v", b.err)
	}
}

// Envoy refuses a longer value, and reads the value as a format.
func TestDocumentTooLong(t *testing.T) {
	m := Model{Gateway: &model.Gateway{}, Environment: &model.Environment{}}
	a := api(func(*resolve.API) {})
	tooLong := func(change func(*resolve.Chain), text string) bool {
		i := serviceInstance(t, nil, nil, "{ text: '"+text+"' }")
		i.Directions = []string{model.Request}
		c := &resolve.Chain{Instances: []*resolve.Instance{i}, Request: []*resolve.Instance{i}}
		change(c)
		return DocumentTooLong(m, a, c, i)
	}
	same := func(*resolve.Chain) {}
	cors := func(c *resolve.Chain, directions ...string) {
		i := &resolve.Instance{ID: "cors", Adapter: schema.AdapterOf(model.TypeEnvoy, corsAdapter), Directions: directions}
		c.Instances, c.Request = append(c.Instances, i), append(c.Request, i)
		if len(directions) > 1 {
			c.Response = append([]*resolve.Instance{i}, c.Response...)
		}
	}
	in := newBuilder(m).input("f", a, &resolve.Chain{}, part{instance: serviceInstance(t, nil, nil, "{ text: '' }"), direction: model.Request})
	rest := maxMetadata - len(newBuilder(m).document(in))
	for _, test := range []struct {
		name   string
		change func(*resolve.Chain)
		text   string
		want   bool
	}{
		{"16 KiB", same, strings.Repeat("x", rest), false},
		{"one byte more", same, strings.Repeat("x", rest+1), true},
		{"doubled", same, strings.Repeat("%", rest/2), false},
		{"doubled, more", same, strings.Repeat("%", rest/2+1), true},
		{"escaped", same, strings.Repeat("ä", rest/6+1), true},
		{"another policy with an error", func(c *resolve.Chain) { c.Instances = append(c.Instances, &resolve.Instance{}) }, strings.Repeat("x", rest+1), false},
		{"a policy for CORS", func(c *resolve.Chain) { cors(c, model.Request, model.Response) }, strings.Repeat("x", rest+1), true},
		{"a policy for CORS in one direction", func(c *resolve.Chain) { cors(c, model.Request) }, strings.Repeat("x", rest+1), false},
		{"two policies for CORS", func(c *resolve.Chain) {
			cors(c, model.Request, model.Response)
			cors(c, model.Request, model.Response)
		}, strings.Repeat("x", rest+1), false},
		{"without a configuration", func(c *resolve.Chain) { c.Instances[0].Config = nil }, strings.Repeat("x", rest+1), false},
		{"another type", func(c *resolve.Chain) { c.Instances[0].Definition.Implementation.V.Type = value(model.TypeWasm) }, strings.Repeat("x", rest+1), false},
	} {
		if got := tooLong(test.change, test.text); got != test.want {
			t.Errorf("%s: got %t", test.name, got)
		}
	}
}

func TestServiceCluster(t *testing.T) {
	b := testBuilder()
	in := b.input("f", api(func(*resolve.API) {}), &resolve.Chain{}, part{instance: serviceInstance(t, nil, nil, "{}")})
	define := func(name, digest string) *model.PolicyDefinition {
		d := &model.PolicyDefinition{Implementation: value(&model.Implementation{Service: value("acme"), Local: value(&model.Local{Image: value("r.io/acme"), Digest: value(digest)})})}
		d.ID.Name = name
		return d
	}
	in.service(define("a", "sha256:1"))
	in.service(define("b", "sha256:1"))
	if len(b.Files[clustersFile]) != 1 || b.err != nil {
		t.Fatalf("%v, %v", b.Files[clustersFile], b.err)
	}
	c := b.Files[clustersFile][0].(*cluster.Cluster)
	if got := c.LoadAssignment.Endpoints[0].LbEndpoints[0].GetEndpoint().Address.GetPipe().GetPath(); got != "/var/run/gwr/proc/acme.sock" {
		t.Errorf("got the socket %s", got)
	}
	if want := map[string]bundle.Service{"acme": {Name: "acme", Image: "r.io/acme", Digest: "sha256:1"}}; !reflect.DeepEqual(b.services, want) {
		t.Errorf("recorded %v", b.services)
	}
	if in.service(define("c", "sha256:2")); errorText(b.err) != "internal error: two containers have the name acme" {
		t.Errorf("another digest: %v", b.err)
	}
}

// The cluster of a service outside the pod gets a new name if its content
// changes, and only then: Envoy ends the calls that are open on a cluster whose
// content changes.
func TestServiceOutsideCluster(t *testing.T) {
	d := &model.PolicyDefinition{Implementation: value(&model.Implementation{Service: value("acme")})}
	render := func(url, ca, certificate string, version int64) (*core.GrpcService_EnvoyGrpc, *cluster.Cluster, *builder) {
		b := testBuilder()
		b.ca = func(model.Value[string]) string { return ca }
		tls := &model.UpstreamTLS{}
		if ca != "" {
			tls.CA = value("ca.pem")
		}
		if certificate != "" {
			tls.ClientCertificate = value(&model.ClientCertificate{Credential: value(certificate), Version: value(version)})
		}
		b.environment.Services = value(map[string]model.Value[*model.Service]{"acme": value(&model.Service{URL: value(url), TLS: value(tls)})})
		call := b.service(d)
		if again := b.service(d); b.err != nil || again.ClusterName != call.ClusterName || len(b.Files[clustersFile]) != 1 || len(b.services) != 0 {
			t.Fatalf("%s: %v, %v, recorded %v", url, b.err, b.Files[clustersFile], b.services)
		}
		return call, b.Files[clustersFile][0].(*cluster.Cluster), b
	}

	call, c, b := render("https://acme.internal:8443", "A", "tls/acme", 1)
	if name, ok := strings.CutPrefix(call.ClusterName, "service---acme---"); !ok || len(name) != 12 || c.Name != call.ClusterName || call.Authority != "acme.internal:8443" {
		t.Errorf("the call goes to %s as %s, the cluster is %s", call.ClusterName, call.Authority, c.Name)
	}
	if len(b.Files[secretsFile(c.Name)]) != 1 {
		t.Errorf("no secret for the cluster, only %v", slices.Collect(maps.Keys(b.Files)))
	}
	var options upstreams.HttpProtocolOptions
	if err := c.TypedExtensionProtocolOptions["envoy.extensions.upstreams.http.v3.HttpProtocolOptions"].UnmarshalTo(&options); err != nil {
		t.Fatal(err)
	}
	k := options.GetExplicitHttpConfig().GetHttp2ProtocolOptions().GetConnectionKeepalive()
	if k.GetInterval() != nil || k.GetConnectionIdleInterval().AsDuration() != 10*time.Second || k.GetTimeout().AsDuration() != 5*time.Second {
		t.Errorf("the keepalive is %v", k)
	}

	for _, test := range []struct {
		name, url, ca, certificate string
		version                    int64
		same                       bool
	}{
		{"another version of the certificate", "https://acme.internal:8443", "A", "tls/acme", 2, true},
		{"another path of the certificate", "https://acme.internal:8443", "A", "tls/other", 1, true},
		{"the host in upper case", "https://ACME.internal:8443", "A", "tls/acme", 1, true},
		{"another host", "https://other.internal:8443", "A", "tls/acme", 1, false},
		{"another port", "https://acme.internal", "A", "tls/acme", 1, false},
		{"another CA", "https://acme.internal:8443", "B", "tls/acme", 1, false},
		{"the public CAs", "https://acme.internal:8443", "", "tls/acme", 1, false},
		{"no certificate", "https://acme.internal:8443", "A", "", 0, false},
		{"without TLS", "http://acme.internal:8443", "", "", 0, false},
	} {
		if _, got, _ := render(test.url, test.ca, test.certificate, test.version); (got.Name == c.Name) != test.same || proto.Equal(got, c) != test.same {
			t.Errorf("%s: the cluster is %s, before %s", test.name, got.Name, c.Name)
		}
	}
}

// The newest version of a definition with the same module names the image.
func TestModule(t *testing.T) {
	b := testBuilder()
	for _, version := range []string{"1.9.0", "1.10.0", "1.2.0"} {
		d := &model.PolicyDefinition{Implementation: value(&model.Implementation{Digest: value("sha256:1a")})}
		d.ID.Name, d.ID.Version = "acme", version
		if got := b.module(d); got != "wasm/acme-1a.wasm" {
			t.Errorf("got %s", got)
		}
	}
	if d := b.modules["wasm/acme-1a.wasm"]; len(b.modules) != 1 || d.ID.Version != "1.10.0" {
		t.Errorf("recorded %v", b.modules)
	}
}
