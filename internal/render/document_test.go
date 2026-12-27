package render

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	route "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/resolve"
)

// documentOf returns the document of a policy on the API g:a.
func documentOf(b *builder, needs []string, config *resolve.Value, change func(*resolve.API)) string {
	d := &model.PolicyDefinition{}
	d.ID.Name, d.ID.Version = "acme", "1.2.3"
	impl := &model.Implementation{}
	for _, n := range needs {
		impl.Needs.V = append(impl.Needs.V, value(n))
	}
	d.Implementation = value(impl)
	return b.document(input{id: "check", directions: []string{"request"}, api: api(change), instance: &resolve.Instance{Definition: d}, config: config})
}

func TestDocumentForm(t *testing.T) {
	const context = `"context":{"api":"g:a","definition":"acme@1.2.3","directions":["request"],"environment":"prod","gateway":"main","group":"g","id":"check","logLevel":"info"}`
	for text, want := range map[string]string{
		"{}": `{}`,
		"{ a: 1e3, b: 1e-7, c: 2.50, d: 9007199254740993, e: null, f: true, g: -0.0 }": `{"a":1000,"b":0.0000001,"c":2.5,"d":9007199254740993,"e":null,"f":true,"g":0}`,
		`{ x: "Zürich <b> & \"x\" 😀" }`:                                                `{"x":"Z\u00fcrich <b> & \"x\" \ud83d\ude00"}`,
		`{ x: "\0\b\f\n\r\t\x1F\x7F\u2028 \\ / %" }`:                                   `{"x":"\u0000\b\f\n\r\t\u001f\u007f\u2028 \\ / %"}`,
		"{ b: 1, a: [2, 1], ä: 3, B: 4 }":                                              `{"B":4,"a":[2,1],"b":1,"\u00e4":3}`,
		"{ on: 2027-06-01, off: yes, n: 0x10 }":                                        `{"n":16,"off":"yes","on":"2027-06-01"}`,
	} {
		if got := documentOf(testBuilder(), nil, config(t, text), func(*resolve.API) {}); got != `{"config":`+want+`,`+context+`}` {
			t.Errorf("%s: got %s, want the config %s", text, got, want)
		}
	}
	// A definition that takes no configuration.
	if got := documentOf(testBuilder(), nil, config(t, "null"), func(*resolve.API) {}); !strings.HasPrefix(got, `{"config":{},`) {
		t.Errorf("without a configuration: %s", got)
	}
}

func TestDocumentContracts(t *testing.T) {
	contracts := func(a *resolve.API) {
		a.Contracts = []*resolve.Contract{
			{Contract: &model.Contract{Client: value("sales/orders:app"), Plan: value("gold")}, ClientKnown: true, ClientID: "app 1", Credential: "shared/app"},
			{Contract: &model.Contract{Client: value("sales:gone"), Plan: value("gold")}},
			{Contract: &model.Contract{Client: value("sales:late"), Plan: value("basic"), Suspended: value(true), Reason: value("unpaid"), Expires: value("2028-01-01")}, ClientKnown: true, ClientID: "late"},
		}
	}
	for _, test := range []struct {
		needs  []string
		change func(*resolve.API)
		want   string
	}{
		{nil, contracts, `}}`},
		{[]string{"contracts"}, func(*resolve.API) {}, `},"contracts":[]}`},
		{[]string{"contracts"}, contracts, `},"contracts":[{"client":"sales/orders:app","clientId":"app 1","plan":"gold","status":"active"},{"client":"sales:late","clientId":"late","plan":"basic","status":"suspended"}]}`},
		{[]string{"credentialHashes", "contracts"}, contracts, `},"contracts":[{"client":"sales/orders:app","clientId":"app 1","plan":"gold","secretHashes":"${gwr:credential:sales.orders.app}","status":"active"},` +
			`{"client":"sales:late","clientId":"late","plan":"basic","secretHashes":"${gwr:credential:sales.late}","status":"suspended"}]}`},
	} {
		b := testBuilder()
		if got := documentOf(b, test.needs, config(t, "{}"), test.change); !strings.HasSuffix(got, test.want) || b.err != nil {
			t.Errorf("needs %v: got %s, want %s at the end, %v", test.needs, got, test.want, b.err)
		}
	}
}

func TestPlaceholders(t *testing.T) {
	app := func(path string, version model.Value[int64]) *resolve.Contract {
		return &resolve.Contract{Contract: &model.Contract{Client: value("sales/orders:app")}, Credential: path, CredentialVersion: version}
	}
	eight, again := int64(8), int64(8)
	b := testBuilder()
	for got, want := range map[string]string{
		b.credential("billing/hmac"):                    "${gwr:credential:path/e89590c6a388}",
		b.clientHashes(app("shared/app", value(eight))): "${gwr:credential:sales.orders.app}",
		b.credential("billing/hmac") + "2":              "${gwr:credential:path/e89590c6a388}2",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if want := map[string]bundle.Credential{
		"path/e89590c6a388": {ID: "path/e89590c6a388", Path: "billing/hmac", Format: "string"},
		"sales.orders.app":  {ID: "sales.orders.app", Path: "shared/app", Version: &again, Format: "sha256-hex-list"},
	}; b.err != nil || !reflect.DeepEqual(b.credentials, want) {
		t.Errorf("%v, recorded %+v", b.err, b.credentials)
	}
	for _, other := range []*resolve.Contract{app("another/app", value(eight)), app("shared/app", value(int64(7))), app("shared/app", model.Value[int64]{})} {
		b := testBuilder()
		b.clientHashes(app("shared/app", value(eight)))
		if b.clientHashes(other); errorText(b.err) != "internal error: two credentials have the id sales.orders.app" {
			t.Errorf("%s: %v", other.Credential, b.err)
		}
	}
}

// The package that the policies use knows every field of the documents in the
// golden files, and reads them.
func TestDocumentRoundTrip(t *testing.T) {
	files, err := filepath.Glob("../../testdata/render/*/*.out/envoy/rds/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{} // the fields that only some have
	quoted := regexp.MustCompile(`"value": ("\{\\"config\\":.*")`)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range quoted.FindAllSubmatch(data, -1) {
			var text string
			if err := json.Unmarshal(m[1], &text); err != nil {
				t.Fatalf("%s: %v in %s", file, err, m[1])
			}
			d := json.NewDecoder(strings.NewReader(withTestValues(strings.ReplaceAll(text, "%%", "%"))))
			d.DisallowUnknownFields()
			var doc policylog.Document
			if err := d.Decode(&doc); err != nil {
				t.Errorf("%s: %v in %s", file, err, text)
				continue
			}
			c := doc.Context
			if c.Gateway == "" || c.Environment == "" || c.Group == "" || c.API == "" || !strings.Contains(c.Definition, "@") || c.ID == "" || len(c.Directions) == 0 || !c.LogLevel.Valid() || len(doc.Config) == 0 {
				t.Errorf("%s: a field is missing in %s", file, text)
			}
			for field, there := range map[string]bool{
				"timeoutMs": c.TimeoutMs > 0, "onFailure": c.OnFailure != "", "maxRequestBytes": c.MaxRequestBytes > 0, "maxResponseBytes": c.MaxResponseBytes > 0,
				"contracts": len(doc.Contracts) > 0, "secretHashes": len(doc.Contracts) > 0 && len(doc.Contracts[0].SecretHashes) > 0,
			} {
				seen[field] = seen[field] || there
			}
		}
	}
	for field, there := range seen {
		if !there {
			t.Errorf("no document has the field %s", field)
		}
	}
	if len(seen) == 0 {
		t.Error("no document was found")
	}
}

// The agent replaces only whole values, so a placeholder anywhere else, or
// one that nothing recorded, must not leave gwr.
func TestCheckPlaceholders(t *testing.T) {
	const good, unknown = "${gwr:credential:g.app}", "${gwr:credential:g.other}"
	const problem = "internal error: envoy/f: resource r has text that looks like a placeholder"
	named := func(text string) *route.RouteConfiguration {
		return &route.RouteConfiguration{Name: "r", ResponseHeadersToRemove: []string{text}}
	}
	metadata := func(m map[string]any) Resource {
		s, err := structpb.NewStruct(m)
		if err != nil {
			t.Fatal(err)
		}
		return &route.RouteConfiguration{Name: "r", Metadata: &core.Metadata{FilterMetadata: map[string]*structpb.Struct{"x": s}}}
	}
	packed := func(text string) Resource {
		b := &builder{}
		h := &route.VirtualHost{}
		set(&h.TypedPerFilterConfig, "x", b.pack("", "", stringValue{wrapperspb.String(text)}))
		return &route.RouteConfiguration{Name: "r", VirtualHosts: []*route.VirtualHost{h}}
	}
	for _, test := range []struct {
		r    Resource
		want string
	}{
		{named("x"), ""},
		{named(good), ""},
		{named(unknown), problem},
		{named(good + " "), problem},
		{named(good + good), problem},
		{named("${gwr:credential:"), problem},
		{metadata(map[string]any{"a": good}), ""},
		{metadata(map[string]any{good: "a"}), "internal error: envoy/f: resource r has a placeholder in a key"},
		{packed(good), ""},
		{packed(`{"a":["` + good + `",1]}`), ""},
		{packed(`{"a":"x` + good + `"}`), problem},
		{packed(`{"a":["` + unknown + `"]}`), problem},
		{packed(`{"` + good + `":1}`), problem},
		{packed(`{"a":"` + good + `"`), problem},
	} {
		b := testBuilder()
		b.clientHashes(&resolve.Contract{Contract: &model.Contract{Client: value("g:app")}})
		if b.checkPlaceholders("f", test.r); errorText(b.err) != test.want {
			t.Errorf("%v: got %q, want %q", test.r, errorText(b.err), test.want)
		}
	}
}

func TestWithTestValues(t *testing.T) {
	const document = `{"a":9007199254740993,"b":["${gwr:credential:path/e89590c6a388}"],"c":"${gwr:credential:sales.app}","d":"x"}`
	want := `{"a":9007199254740993,"b":["test"],"c":["` + strings.Repeat("0", 64) + `"],"d":"x"}`
	if got := withTestValues(document); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Envoy refuses a module that lacks one of the first three.
func TestNoopModule(t *testing.T) {
	if !bytes.HasPrefix(noopModule, []byte("\x00asm\x01\x00\x00\x00")) {
		t.Fatal("noop.wasm is no module")
	}
	var got []string
	for at := 8; at < len(noopModule); {
		id, size := noopModule[at], int(noopModule[at+1]) // every section is short
		if id == 7 {
			for p := at + 3; p < at+2+size; {
				n := int(noopModule[p])
				got = append(got, string(noopModule[p+1:p+1+n]))
				p += n + 3 // the length, the name, its kind and its index
			}
		}
		at += 2 + size
	}
	want := []string{"memory", "proxy_abi_version_0_2_1", "proxy_on_vm_start", "proxy_on_configure", "proxy_on_memory_allocate"}
	if !slices.Equal(got, want) {
		t.Errorf("noop.wasm exports %q, want %q", got, want)
	}
}
