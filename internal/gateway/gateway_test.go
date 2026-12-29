package gateway

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

func TestBytes(t *testing.T) {
	for _, tt := range []struct {
		v    any
		want int64
	}{
		{"1", 1}, {"128Mi", 128 << 20}, {"1Gi", 1 << 30}, {"1024Mi", 1 << 30}, {"0.5Gi", 512 << 20}, {".5Ki", 512}, {"1.Ki", 1024},
		{"1k", 1000}, {"1M", 1000000}, {"1G", 1000000000}, {"1T", 1000000000000}, {"1P", 1000000000000000}, {"1E", 1000000000000000000},
		{"1Ki", 1 << 10}, {"1Ti", 1 << 40}, {"1Pi", 1 << 50}, {"1Ei", 1 << 60},
		{"1e3", 1000}, {"1E3", 1000}, {"1e+3", 1000}, {"1000e-2", 10}, {"1.5e1", 15},
		{"500m", 1}, {"1500m", 2}, {"2000m", 2}, {"1u", 1}, {"1n", 1}, {"1000000001n", 2},
		{int64(5), 5}, {1.5, 2}, {2.0, 2}, {json.Number("1e3"), 1000}, {json.Number("9223372036854775808"), math.MaxInt64},
		{"8Ei", math.MaxInt64}, {"9223372036854775807", math.MaxInt64}, {"1e999999999", math.MaxInt64}, {"1e99999999999999999999", math.MaxInt64},
		{"1e-999999999", 1}, {"1e-99999999999999999999", 1}, {strings.Repeat("9", 200) + "e-200", 1}, {"0." + strings.Repeat("0", 200) + "1e201", 1},
	} {
		if got, ok := Bytes(tt.v); !ok || got != tt.want {
			t.Errorf("Bytes(%v) = %d, %t, want %d", tt.v, got, ok, tt.want)
		}
	}
	for _, v := range []any{"", ".", "0", "0Mi", "0e5", "-1", "1Kb", "1x5", "1e", "1ee3", "1e1.5", "Mi", "none", "1 Gi", int64(0), int64(-1), -0.5, math.NaN(), math.Inf(1), nil, true} {
		if got, ok := Bytes(v); ok {
			t.Errorf("Bytes(%v) = %d", v, got)
		}
	}
}

func TestReleaseTag(t *testing.T) {
	for image, want := range map[string]bool{
		"gateway-agent:0.1.0": true, "registry.internal:5000/a/gateway-agent:10.20.30": true,
		"gateway-agent:0.1.0-rc.1": true, "registry.internal:5000/gateway-agent:0.1.0-rc1": true, "gateway-agent:0.1.0-alpha": true,
		"gateway-agent": false, "registry.internal:5000/gateway-agent": false, "gateway-agent:latest": false, "gateway-agent:v0.1.0": false,
		"gateway-agent:0.1": false, "gateway-agent:0.1-rc.1": false, "gateway-agent:v0.1.0-rc.1": false, "gateway-agent:0.1.0-": false, "gateway-agent:0.1.0-rc.01": false,
		"gateway-agent:0.1.0-rc..1": false, "gateway-agent:0.1.0rc1": false, "gateway-agent:0.1.0_rc1": false, "gateway-agent:0.1.0.1": false, "gateway-agent:0.01.0": false, "registry:1.2.3/gateway-agent": false,
	} {
		if got := ReleaseTag(image); got != want {
			t.Errorf("ReleaseTag(%q) = %t", image, got)
		}
	}
}

func TestEnvoyVersion(t *testing.T) {
	for image, want := range map[string]string{
		"envoyproxy/envoy:v1.40.2": "1.40.2", "registry:5000/envoy:v1.40.0": "1.40.0", "envoy:v10.0.0": "10.0.0",
		"envoyproxy/envoy:1.40.2": "", "envoyproxy/envoy:vv1.40.2": "", "envoyproxy/envoy:v1.40": "", "envoyproxy/envoy:v1.40.2-latest": "",
		"envoyproxy/envoy:v01.40.2": "", "envoyproxy/envoy:latest": "", "envoyproxy/envoy": "", "registry:5000/envoy": "", "v1.40.2/envoy": "",
	} {
		if got, ok := EnvoyVersion(image); ok != (want != "") || ok && got != want {
			t.Errorf("EnvoyVersion(%q) = %q, %t, want %q", image, got, ok, want)
		}
	}
	for v, want := range map[string]bool{"1.40.0": true, "1.40.2": true, "1.40.10": true, "1.41.0": true, "2.0.0": true, "1.39.4": false, "1.39.10": false, "1.38.9": false, "1.9.1": false, "0.99.9": false} {
		if SupportedEnvoy(v) != want {
			t.Errorf("SupportedEnvoy(%q) != %t", v, want)
		}
	}
}

const (
	header = "apiVersion: gatewright.org/v1alpha1\n"
	digest = "digest: \"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\""
)

// definition writes a PolicyDefinition whose implementation ends with rest.
func definition(name, version, implementation string) string {
	return header + "kind: PolicyDefinition\nmetadata: { name: " + name + ", version: " + version + " }\nspec:\n" +
		"  interface: { category: traffic, directions: [request], capabilities: [], configSchema: true }\n  implementation: { " + implementation + " }\n"
}

func extProc(service, local string) string {
	return "type: extProc, service: " + service + ", timeout: 1s, onFailure: deny" + local
}

func local(resources string) string {
	return ", local: { image: \"r.io/x:1.0.0\", " + digest + resources + " }"
}

func memoryOf(v string) string { return ", resources: { memory: " + v + " }" }

// build loads one gateway with a rest and definitions.
func build(t *testing.T, rest string, definitions ...string) *index.Index {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("platform", 0o755); err != nil {
		t.Fatal(err)
	}
	files := append([]string{header + "kind: Gateway\nmetadata: { name: main }\nspec:\n  apis: { selector: {} }\n  bundle: { repository: r.io/b }\n" +
		"  envoy: { image: \"e:v1.40.2\", " + digest + " }\n  agent: { image: \"a:0.1.0\", " + digest + " }\n" + rest}, definitions...)
	for i, text := range files {
		if err := os.WriteFile(filepath.Join("platform", fmt.Sprintf("%d.yaml", i)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, _, err := index.Build([]load.Input{{Value: "platform/", Path: "platform", Platform: true}})
	if err != nil {
		t.Fatal(err)
	}
	if b.Base.Gateways["main"] == nil {
		t.Fatal("the gateway is not loaded")
	}
	return b.Base
}

func TestServicesAndMemory(t *testing.T) {
	oas := definition("oas", "1.0.0", extProc("oas-1", local("")))
	oas2 := definition("oas", "2.0.0", extProc("oas-2", local(memoryOf("1Gi"))))
	wsdl := definition("wsdl", "1.0.0", extProc("wsdl", local(memoryOf("256Mi"))))
	same := definition("own", "1.0.0", extProc("wsdl", local(memoryOf("768Mi"))))
	external := definition("geo", "1.0.0", extProc("geo", ""))
	wasm := definition("guard", "1.0.0", "type: wasm, image: \"r.io/g:1.0.0\", "+digest)
	// an implementation that a SCHEMA finding leaves out
	unknown := strings.Replace(definition("own", "1.0.0", "x"), "{ x }", "5", 1)
	const own = 256
	for _, tt := range []struct {
		name        string
		rest        string
		definitions []string
		services    []string
		memory      int64 // in MiB
	}{
		{"none", "", []string{external, wasm}, nil, own},
		{"every one with local", "", []string{oas, oas2, wsdl, same, external, wasm}, []string{"oas-1", "oas-2", "wsdl"}, own + 128 + 256 + 192},
		{"every version of a named one", "  policyContainers: [oas, oas]\n", []string{oas, oas2, wsdl}, []string{"oas-1", "oas-2"}, own + 128 + 256},
		{"the largest also of a definition that is not named", "  policyContainers: [wsdl]\n", []string{wsdl, same}, []string{"wsdl"}, own + 192},
		{"an empty list", "  policyContainers: []\n", []string{oas}, nil, own},
		{"a list of another type", "  policyContainers: oas\n", []string{oas}, nil, own},
		{"an item that is not known", "  policyContainers: [oas, 5]\n", []string{oas, wsdl}, []string{"oas-1"}, own + 128},
		{"of the gateway", "  resources: { services: { wsdl: { memory: 2Gi } } }\n", []string{wsdl, same}, []string{"wsdl"}, own + 512},
		{"smaller of the gateway", "  resources: { services: { wsdl: { memory: 4Mi } } }\n", []string{wsdl, same}, []string{"wsdl"}, own + 1},
		{"only the CPU of the gateway", "  resources: { services: { wsdl: { cpu: 1 } } }\n", []string{wsdl}, []string{"wsdl"}, own + 64},
		{"of the gateway not known", "  resources: { services: { wsdl: { memory: none } } }\n", []string{oas, wsdl}, []string{"oas-1", "wsdl"}, own + 128},
		{"service of the gateway not known", "  resources: { services: { wsdl: 5 } }\n", []string{oas, wsdl}, []string{"oas-1", "wsdl"}, own + 128},
		{"services of the gateway not known", "  resources: { services: 5 }\n", []string{oas, wsdl}, []string{"oas-1", "wsdl"}, own},
		{"resources of the gateway not known", "  resources: 5\n", []string{oas, wsdl}, []string{"oas-1", "wsdl"}, own},
		{"of one definition not known", "", []string{wsdl, definition("own", "1.0.0", extProc("wsdl", local(memoryOf("none"))))}, []string{"wsdl"}, own},
		{"resources of one definition not known", "", []string{wsdl, definition("own", "1.0.0", extProc("wsdl", local(", resources: 5")))}, []string{"wsdl"}, own},
		{"another definition without a known service", "", []string{oas, wsdl, definition("own", "1.0.0", extProc("5", local("")))}, []string{"oas-1", "wsdl"}, own + 64},
		{"another definition without a known implementation", "", []string{oas, wsdl, unknown}, []string{"oas-1", "wsdl"}, own + 64},
		{"another definition without a known local block", "", []string{oas, wsdl, definition("own", "1.0.0", extProc("x", ", local: 5"))}, []string{"oas-1", "wsdl"}, own + 64},
		{"another definition left out", "", []string{oas, wsdl, strings.Replace(same, "v1alpha1", "v1", 1)}, []string{"oas-1", "wsdl"}, own + 64},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ix := build(t, tt.rest, tt.definitions...)
			g := ix.Gateways["main"]
			if got := Services(ix, g); !slices.Equal(got, tt.services) {
				t.Errorf("services %q, want %q", got, tt.services)
			}
			if got := MinimumEnvoyMemory(ix, g); got != tt.memory<<20 {
				t.Errorf("memory %d MiB, want %d", got>>20, tt.memory)
			}
		})
	}
	t.Run("too much for a number", func(t *testing.T) {
		big := memoryOf("8Ei")
		var defs []string
		for _, n := range []string{"a", "b", "c", "d", "e"} {
			defs = append(defs, definition(n, "1.0.0", extProc(n, local(big))))
		}
		ix := build(t, "", defs...)
		if got := MinimumEnvoyMemory(ix, ix.Gateways["main"]); got != math.MaxInt64 {
			t.Errorf("memory %d", got)
		}
	})
}

func TestAllServices(t *testing.T) {
	oas := definition("oas", "1.0.0", extProc("oas", local("")))
	for _, tt := range []struct {
		name  string
		other string
		all   bool
	}{
		{"external", definition("geo", "1.0.0", extProc("geo", "")), true},
		{"envoy", definition("geo", "1.0.0", "type: envoy, filter: f"), true},
		{"service missing", definition("geo", "1.0.0", "type: extProc, timeout: 1s, onFailure: deny"+local("")), false},
		{"local not known", definition("geo", "1.0.0", extProc("geo", ", local: 5")), false},
		{"implementation not known", strings.Replace(definition("geo", "1.0.0", "x"), "{ x }", "5", 1), false},
		{"left out", strings.Replace(definition("geo", "1.0.0", extProc("geo", "")), "v1alpha1", "v1", 1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			services, all := AllServices(build(t, "", oas, tt.other))
			if len(services) != 1 || !services["oas"] || all != tt.all {
				t.Errorf("services %v, all %t", services, all)
			}
		})
	}
}

func TestMaxSubscriptions(t *testing.T) {
	g := &model.Gateway{}
	if got := MaxSubscriptions(g); got != 60 {
		t.Errorf("without envoy: %d", got)
	}
	g.Envoy.V = &model.Envoy{}
	if got := MaxSubscriptions(g); got != 60 {
		t.Errorf("without maxSubscriptions: %d", got)
	}
	g.Envoy.V.MaxSubscriptions = model.Value[int64]{V: 61, Node: &source.Node{}}
	if got := MaxSubscriptions(g); got != 61 {
		t.Errorf("with 61: %d", got)
	}
}

// An exception for a definition stays in force under another level.
func TestLogLevel(t *testing.T) {
	text := func(s string) model.Value[string] { return model.Value[string]{V: s, Node: &source.Node{}} }
	logging := func(l *model.Logging) *model.Gateway {
		return &model.Gateway{Logging: model.Value[*model.Logging]{V: l, Node: &source.Node{}}}
	}
	policies := model.Value[map[string]model.Value[string]]{V: map[string]model.Value[string]{"probe": text("debug")}, Node: &source.Node{}}
	for _, test := range []struct {
		g            *model.Gateway
		probe, other string
	}{
		{&model.Gateway{}, "info", "info"},
		{logging(&model.Logging{Level: text("error")}), "error", "error"},
		{logging(&model.Logging{Policies: policies}), "debug", "info"},
		{logging(&model.Logging{Level: text("error"), Policies: policies}), "debug", "error"},
	} {
		if probe, other := LogLevel(test.g, "probe"), LogLevel(test.g, "other"); probe != test.probe || other != test.other {
			t.Errorf("got %s and %s, want %s and %s", probe, other, test.probe, test.other)
		}
	}
	// A value that a finding leaves out leaves the level open, but not for a
	// definition with a level of its own.
	unknown := model.Value[string]{Node: &source.Node{}, Unknown: true}
	entry := model.Value[map[string]model.Value[string]]{V: map[string]model.Value[string]{"probe": unknown}, Node: &source.Node{}}
	for name, test := range map[string]struct {
		g            *model.Gateway
		probe, other bool
	}{
		"nothing stated":     {&model.Gateway{}, true, true},
		"logging":            {&model.Gateway{Logging: model.Value[*model.Logging]{Unknown: true}}, false, false},
		"the level":          {logging(&model.Logging{Level: unknown, Policies: policies}), true, false},
		"an entry":           {logging(&model.Logging{Level: text("error"), Policies: entry}), false, true},
		"the map of entries": {logging(&model.Logging{Level: text("error"), Policies: model.Value[map[string]model.Value[string]]{Unknown: true}}), false, false},
	} {
		_, probe := StatedLogLevel(test.g, "probe")
		_, other := StatedLogLevel(test.g, "other")
		if probe != test.probe || other != test.other {
			t.Errorf("%s: known = %v and %v, want %v and %v", name, probe, other, test.probe, test.other)
		}
	}
}

func TestMillicores(t *testing.T) {
	for v, want := range map[any]int64{
		"1": 1000, "100m": 100, "1500m": 1500, "0.5": 500, ".25": 250, "0.0001": 1, "1500u": 2, "1n": 1, "1e-3": 1, "2e0": 2000,
		"1k": 1000000, "1Ki": 1024000, int64(2): 2000, 0.5: 500, json.Number("3"): 3000, "8E": math.MaxInt64, "9223372036854775807m": math.MaxInt64,
	} {
		if got, ok := Millicores(v); !ok || got != want {
			t.Errorf("Millicores(%v) = %d, %t, want %d", v, got, ok, want)
		}
	}
	for _, v := range []any{"", "0", "0m", "-1", "1x", "m", int64(0), nil, true} {
		if got, ok := Millicores(v); ok {
			t.Errorf("Millicores(%v) = %d", v, got)
		}
	}
}

// Each value of a container has its default on its own, and those of a
// service come from the gateway, then from the largest that a definition
// states.
func TestResources(t *testing.T) {
	oas := definition("oas", "1.0.0", extProc("oas", local(", resources: { cpu: 500m, memory: 256Mi }")))
	wsdl := definition("wsdl", "1.0.0", extProc("wsdl", local("")))
	same := definition("own", "1.0.0", extProc("wsdl", local(", resources: { cpu: 300m }")))
	const mi = 1 << 20
	for _, tt := range []struct {
		name            string
		rest            string
		envoy, agent    Quantities
		services        []string
		oas, wsdlValues Quantities
	}{
		{"defaults", "", Quantities{1000, (512 + 64 + 128) * mi}, Quantities{100, 320 * mi}, []string{"oas", "wsdl"}, Quantities{500, 256 * mi}, Quantities{300, 512 * mi}},
		{"the CPU of Envoy", "  resources: { envoy: { cpu: 1500m } }\n", Quantities{1500, (512 + 64 + 128) * mi}, Quantities{100, 320 * mi}, []string{"oas", "wsdl"}, Quantities{500, 256 * mi}, Quantities{300, 512 * mi}},
		{"the memory of Envoy", "  resources: { envoy: { memory: 1Gi } }\n", Quantities{1000, 1024 * mi}, Quantities{100, 320 * mi}, []string{"oas", "wsdl"}, Quantities{500, 256 * mi}, Quantities{300, 512 * mi}},
		{"the agent", "  resources: { agent: { cpu: \"1\", memory: 400Mi } }\n", Quantities{1000, (512 + 64 + 128) * mi}, Quantities{1000, 400 * mi}, []string{"oas", "wsdl"}, Quantities{500, 256 * mi}, Quantities{300, 512 * mi}},
		{"the memory of a service", "  resources: { services: { wsdl: { memory: 1Gi } } }\n", Quantities{1000, (512 + 64 + 256) * mi}, Quantities{100, 320 * mi}, []string{"oas", "wsdl"}, Quantities{500, 256 * mi}, Quantities{300, 1024 * mi}},
		{"the CPU of a service", "  resources: { services: { oas: { cpu: \"2\" } } }\n", Quantities{1000, (512 + 64 + 128) * mi}, Quantities{100, 320 * mi}, []string{"oas", "wsdl"}, Quantities{2000, 256 * mi}, Quantities{300, 512 * mi}},
		{"only the services that run", "  policyContainers: [oas]\n", Quantities{1000, (512 + 64) * mi}, Quantities{100, 320 * mi}, []string{"oas"}, Quantities{500, 256 * mi}, Quantities{300, 512 * mi}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ix := build(t, tt.rest, oas, wsdl, same)
			g := ix.Gateways["main"]
			if got := EnvoyResources(ix, g); got != tt.envoy {
				t.Errorf("Envoy %+v, want %+v", got, tt.envoy)
			}
			if got := AgentResources(g); got != tt.agent {
				t.Errorf("agent %+v, want %+v", got, tt.agent)
			}
			if got := Services(ix, g); !slices.Equal(got, tt.services) {
				t.Errorf("services %q, want %q", got, tt.services)
			}
			if got := ServiceResources(ix, g, "oas"); got != tt.oas {
				t.Errorf("oas %+v, want %+v", got, tt.oas)
			}
			if got := ServiceResources(ix, g, "wsdl"); got != tt.wsdlValues {
				t.Errorf("wsdl %+v, want %+v", got, tt.wsdlValues)
			}
		})
	}
}
