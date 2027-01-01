package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/proxytest"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"
)

const marker = "MARKER<7f3a>"

// start loads the policy in the emulator of the proxy-wasm SDK, with the properties that
// Envoy has.
func start(t *testing.T, directions, config string) (proxytest.HostEmulator, types.OnPluginStartStatus) {
	t.Helper()
	option := proxytest.NewEmulatorOption().
		WithPluginContext(func(uint32) types.PluginContext { return &instance{} }).
		WithPluginConfiguration([]byte(`{"context": {"gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices",
			"definition": "response-stamp@1.0.0", "directions": ` + directions + `, "id": "stamp", "logLevel": "debug", "later": 1}, "config": ` + config + `}`))
	for name, value := range map[string]string{
		"plugin_vm_id": "sha256:1", "xds/route_name": "billing:invoices", "request/id": "r-1", "client_id": "app", "plan": "gold",
		"request/headers/x-correlation-id": marker, "request/headers/traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	} {
		option = option.WithProperty(strings.Split(name, "/"), []byte(value))
	}
	host, reset := proxytest.NewHostEmulator(option)
	t.Cleanup(reset)
	return host, host.StartPlugin()
}

func TestStamp(t *testing.T) {
	host, status := start(t, `["response"]`, `{"value": "seen"}`)
	if status != types.OnPluginStartStatusOK {
		t.Fatal("the policy did not start")
	}
	id := host.InitializeHttpContext()
	host.CallOnRequestHeaders(id, [][2]string{{"x-secret", marker}}, true)
	host.CallOnResponseHeaders(id, [][2]string{{":status", "200"}, {"x-demo-stamp", marker}}, true)
	if got, want := host.GetCurrentResponseHeaders(id), [][2]string{{":status", "200"}, {"x-demo-stamp", "seen"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the response has %v, want %v", got, want)
	}

	lines := host.GetInfoLogs()
	if len(lines) != 2 || strings.Contains(strings.Join(lines, ""), marker) {
		t.Fatalf("want config_loaded and one line without the marker, got %q", lines)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &got); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"time", "durationMs"} {
		if got[field] == nil {
			t.Errorf("the line has no %s", field)
		}
		delete(got, field)
	}
	want := map[string]any{
		"level": "info", "event": "policy", "result": "passed", "gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices",
		"route": "billing:invoices", "direction": "response", "policy": "response-stamp", "version": "1.0.0", "id": "stamp", "type": "wasm", "runtime": "sha256:1",
		"clientId": "app", "plan": "gold", "requestId": "r-1", "correlationId": "r-1", "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the line is %v, want %v", got, want)
	}
}

func TestRefused(t *testing.T) {
	for _, c := range []struct{ directions, config, reason string }{
		{`["response"]`, `{"value": 1}`, "value is no text"},
		{`["response"]`, `{}`, "value is no text"},
		{`["request", "response"]`, `{"value": "seen"}`, "the module acts on the response only"},
		{`[]`, `{"value": "seen"}`, "the module acts on the response only"},
		{`1`, `{"value": "seen"}`, "the document is none of spg"},
	} {
		t.Run(c.directions+" "+c.config, func(t *testing.T) { // only one host can exist at a time
			host, status := start(t, c.directions, c.config)
			lines := strings.Join(host.GetErrorLogs(), "")
			if status != types.OnPluginStartStatusFailed || !strings.Contains(lines, `"config_failed"`) || !strings.Contains(lines, c.reason) {
				t.Errorf("status %v, lines %s", status, lines)
			}
		})
	}
}
