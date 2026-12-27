// Package policytest runs the log test of all custom policies for a Wasm
// policy, in the emulator of the SDK.
package policytest

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/proxytest"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"

	"github.com/andreaseri/gatewright/internal/policylog"
	"github.com/andreaseri/gatewright/internal/policylog/logtest"
	"github.com/andreaseri/gatewright/wasm/policy"
)

// Check runs the cases, which must have all the results that the policy can
// give.
func Check(t *testing.T, configure policy.Configure, results []policylog.Result, cases []logtest.Case) {
	logtest.Check(t, results, cases, sender(configure))
}

func sender(configure policy.Configure) logtest.Send {
	return func(document []byte, c logtest.Case, r policylog.Request) ([]byte, logtest.Answer, error) {
		if c.Body != "" {
			return nil, logtest.Answer{}, errors.New("a Wasm policy does not read bodies")
		}
		headers := map[string]string{
			":path": "/invoices/" + logtest.Marker + "?q=" + logtest.Marker, ":method": "POST", ":authority": logtest.Marker,
			"x-correlation-id": r.CorrelationID, "traceparent": r.Traceparent, "cookie": logtest.Marker, "x-other": logtest.Marker,
		}
		maps.Copy(headers, c.Headers)
		var list [][2]string
		for name, value := range headers {
			list = append(list, [2]string{name, value})
		}
		host := Start(configure, document, r)
		defer host.Close()
		if host.Status != types.OnPluginStartStatusOK {
			return nil, logtest.Answer{}, errors.New("the policy does not start: " + host.Lines())
		}
		id := host.InitializeHttpContext()
		host.CallOnRequestHeaders(id, list, true)
		if c.Direction == "response" && host.GetSentLocalResponse(id) == nil {
			// Envoy no longer has them.
			if err := proxywasm.ReplaceHttpRequestHeaders(nil); err != nil {
				return nil, logtest.Answer{}, err
			}
			for _, path := range [][]string{{"request", "id"}, {"request", "headers", "x-correlation-id"}, {"request", "headers", "traceparent"}} {
				if err := host.SetProperty(path, []byte(logtest.Marker)); err != nil {
					return nil, logtest.Answer{}, err
				}
			}
			host.CallOnResponseHeaders(id, list, true)
		}
		answer := logtest.Answer{}
		if sent := host.GetSentLocalResponse(id); sent != nil {
			answer = logtest.Answer{Status: int(sent.StatusCode), Code: string(sent.Data)}
		}
		return []byte(host.Lines()), answer, nil
	}
}

// Host is an emulated Envoy with one instance of a policy.
type Host struct {
	proxytest.HostEmulator
	Close  func()
	Status types.OnPluginStartStatus
	// Declared are the arguments of the calls of declare_property.
	Declared [][]byte
}

// Start loads an instance with a document. Only one host can exist at a time.
func Start(configure policy.Configure, document []byte, r policylog.Request) *Host {
	options := proxytest.NewEmulatorOption().WithPluginContext(policy.Plugin(configure)).WithPluginConfiguration(document)
	for _, p := range []struct {
		value string
		path  []string
	}{
		{"sha256:0000", []string{"plugin_vm_id"}},
		{r.Route, []string{"xds", "route_name"}},
		{r.RequestID, []string{"request", "id"}},
		{r.CorrelationID, []string{"request", "headers", "x-correlation-id"}},
		{r.Traceparent, []string{"request", "headers", "traceparent"}},
	} {
		if p.value != "" { // the emulator cannot return an empty value
			options.WithProperty(p.path, []byte(p.value))
		}
	}
	h := &Host{}
	h.HostEmulator, h.Close = proxytest.NewHostEmulator(options)
	h.RegisterForeignFunction("declare_property", func(args []byte) []byte {
		h.Declared = append(h.Declared, append([]byte(nil), args...))
		return []byte{0} // the emulator cannot return nothing
	})
	h.Status = h.StartPlugin()
	return h
}

// Lines returns all that the policy has logged.
func (h *Host) Lines() string {
	var out []string
	for _, lines := range [][]string{h.GetTraceLogs(), h.GetDebugLogs(), h.GetInfoLogs(), h.GetWarnLogs(), h.GetErrorLogs(), h.GetCriticalLogs()} {
		out = append(out, lines...)
	}
	return strings.Join(out, "\n")
}
