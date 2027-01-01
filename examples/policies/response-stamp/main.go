// Command response-stamp is a Wasm policy that sets the header x-demo-stamp of every
// response to the value of its settings. It uses nothing of Symplegate, so this file
// and log.go show all that a module has to do.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"
)

// main stays empty: Envoy calls the module and never runs it as a program.
func main() {}

func init() {
	proxywasm.SetPluginContext(func(uint32) types.PluginContext { return &instance{} })
}

// instance is the policy with the settings of one API or route.
type instance struct {
	types.DefaultPluginContext
	document document
	value    string
}

// OnPluginStart reads the document. An instance that cannot use it does not start, and
// Envoy keeps the configuration it has.
func (p *instance) OnPluginStart(int) types.OnPluginStartStatus {
	p.document.Context.LogLevel = "error" // until the document names another
	if err := caught(p.configure); err != nil {
		l := p.document.line("error", "config_failed")
		l.Message = err.Error()
		p.write(l)
		return types.OnPluginStartStatusFailed
	}
	p.write(p.document.line("debug", "config_loaded"))
	return types.OnPluginStartStatusOK
}

func (p *instance) configure() error {
	raw, err := proxywasm.GetPluginConfiguration()
	if err != nil {
		return errors.New("there is no document")
	}
	var d document
	if json.Unmarshal(raw, &d) != nil || levels[d.Context.LogLevel] == 0 {
		return errors.New("the document is none of spg") // the error of Go could name a value
	}
	p.document = d
	if !slices.Equal(d.Context.Directions, []string{"response"}) {
		return errors.New("the module acts on the response only")
	}
	var settings struct{ Value string }
	if json.Unmarshal(d.Config, &settings) != nil || settings.Value == "" {
		return errors.New("value is no text")
	}
	p.value = settings.Value
	return nil
}

func (p *instance) NewHttpContext(uint32) types.HttpContext { return &stream{instance: p} }

// stream is one request with its response.
type stream struct {
	types.DefaultHttpContext
	instance *instance
	request  request
	// answered is true after an answer of the policy itself, which passes through
	// OnHttpResponseHeaders as well.
	answered bool
}

// OnHttpRequestHeaders keeps the IDs. Envoy no longer has them when the response comes.
func (s *stream) OnHttpRequestHeaders(int, bool) types.Action {
	s.request = request{
		route: property("xds", "route_name"), id: property("request", "id"),
		correlation: property("request", "headers", "x-correlation-id"), traceparent: property("request", "headers", "traceparent"),
	}
	return types.ActionContinue
}

func (s *stream) OnHttpResponseHeaders(int, bool) types.Action {
	if s.answered {
		return types.ActionContinue
	}
	start := time.Now()
	err := caught(func() error {
		if proxywasm.ReplaceHttpResponseHeader("x-demo-stamp", s.instance.value) != nil {
			return errors.New("the header cannot be set")
		}
		return nil
	})
	// A policy in front may have named the client only after the request headers.
	s.request.client, s.request.plan = property("client_id"), property("plan")
	s.instance.write(s.instance.document.verdict("response", s.request, err, time.Since(start)))
	if err == nil {
		return types.ActionContinue
	}
	// The body of a rejection is its code. The gateway writes the answer around it.
	s.answered = true
	if err := proxywasm.SendHttpResponse(503, nil, []byte("policy_unavailable"), -1); err != nil {
		panic(err) // Envoy then ends the request itself
	}
	return types.ActionPause
}

// caught turns a crash into an error with the type of the crash. Its text could hold a
// value of the message.
func caught(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %T", r)
		}
	}()
	return f()
}

// property returns a property of Envoy, "" without one.
func property(path ...string) string {
	v, _ := proxywasm.GetProperty(path)
	return string(v)
}

// write hands a line to the log of Envoy, which drops what is below its own level info.
// So a line at debug goes out as info. The field level is what counts.
func (p *instance) write(l line) {
	l.Type, l.Runtime = "wasm", property("plugin_vm_id") // the digest of the module
	out := string(l.encode(p.document.Context.LogLevel))
	switch {
	case out == "":
	case l.Level == "error":
		proxywasm.LogError(out)
	default:
		proxywasm.LogInfo(out)
	}
}
