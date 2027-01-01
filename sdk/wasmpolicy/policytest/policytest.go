// Package policytest runs the log test of all custom policies for a Wasm
// policy, in the emulator of the proxy-wasm SDK.
//
// Start and Check run the Go code of the policy. StartWasm and CheckWasm run
// the file that Envoy loads, which only then is tested as well.
package policytest

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/proxytest"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"

	"github.com/symplegate/symplegate/sdk/policylog"
	"github.com/symplegate/symplegate/sdk/policylog/logtest"
	"github.com/symplegate/symplegate/sdk/wasmpolicy"
)

// Check runs the cases, which must have all the results that the policy can
// give.
func Check(t *testing.T, configure wasmpolicy.Configure, results []policylog.Result, cases []logtest.Case) {
	logtest.Check(t, results, cases, sender(native(configure)))
}

// start loads an instance, of the Go code or of a file.
type start func(document []byte, r policylog.Request) (*Host, error)

func native(configure wasmpolicy.Configure) start {
	return func(document []byte, r policylog.Request) (*Host, error) { return Start(configure, document, r), nil }
}

func sender(start start) logtest.Send {
	return func(document []byte, c logtest.Case, r policylog.Request) (log []byte, answer logtest.Answer, err error) {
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
		host, err := start(document, r)
		if err != nil {
			return nil, logtest.Answer{}, err
		}
		defer host.Close()
		defer func() {
			switch r := recover().(type) {
			case nil:
			case *stopped:
				err = r
			default:
				panic(r)
			}
		}()
		if !host.Started() {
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
		if sent := host.GetSentLocalResponse(id); sent != nil {
			answer = logtest.Answer{Status: int(sent.StatusCode), Code: string(sent.Data)}
		}
		return []byte(host.Lines()), answer, nil
	}
}

// Host is an emulated Envoy with one instance of a policy.
type Host struct {
	proxytest.HostEmulator
	Close func()
	// Declared are the arguments of the calls of declare_property.
	Declared [][]byte
	started  bool
}

// Started reports whether the policy took its document. If not, Lines says why.
func (h *Host) Started() bool { return h.started }

// Start loads an instance with a document. r is the request as Envoy and the
// policies in front describe it, with the client that they have identified; its
// Direction does not count. Only one host can exist at a time.
func Start(configure wasmpolicy.Configure, document []byte, r policylog.Request) *Host {
	h := &Host{}
	h.load(proxytest.NewEmulatorOption().WithPluginContext(wasmpolicy.Plugin(configure)), document, r)
	return h
}

// load starts the instance that the options name.
func (h *Host) load(options *proxytest.EmulatorOption, document []byte, r policylog.Request) {
	options.WithPluginConfiguration(document)
	for _, p := range []struct {
		value string
		path  []string
	}{
		{"sha256:0000", []string{"plugin_vm_id"}},
		{r.Route, []string{"xds", "route_name"}},
		{r.RequestID, []string{"request", "id"}},
		{r.CorrelationID, []string{"request", "headers", "x-correlation-id"}},
		{r.Traceparent, []string{"request", "headers", "traceparent"}},
		{r.ClientID, []string{"client_id"}},
		{r.Plan, []string{"plan"}},
	} {
		if p.value != "" { // the emulator cannot return an empty value
			options.WithProperty(p.path, []byte(p.value))
		}
	}
	h.HostEmulator, h.Close = proxytest.NewHostEmulator(options)
	h.RegisterForeignFunction("declare_property", func(args []byte) []byte {
		h.Declared = append(h.Declared, append([]byte(nil), args...))
		return []byte{0} // the emulator cannot return nothing
	})
	h.started = h.StartPlugin() == types.OnPluginStartStatusOK
}

// Lines returns all that the policy has logged.
func (h *Host) Lines() string {
	return strings.Join(slices.Concat(h.logs()...), "\n")
}

// logs returns the lines by level, as the emulator holds them.
func (h *Host) logs() [][]string {
	return [][]string{h.GetTraceLogs(), h.GetDebugLogs(), h.GetInfoLogs(), h.GetWarnLogs(), h.GetErrorLogs(), h.GetCriticalLogs()}
}
