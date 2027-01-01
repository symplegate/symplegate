// Package wasmpolicy is the frame of every Wasm policy: it reads the document of
// an instance, writes one log line for every message that the policy handles,
// answers for the policy and catches its crashes (spec 003, Logging of custom
// policies).
//
// A policy starts no goroutine and never ends the program: a panic in another
// goroutine cannot be caught, and Envoy lets a request pass after os.Exit.
//
// Its main function stays empty, because Envoy calls the module and never runs
// it as a program. So the module is built as a library:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o policy.wasm .
package wasmpolicy

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"

	"github.com/symplegate/symplegate/sdk/internal/logline"
	"github.com/symplegate/symplegate/sdk/policylog"
)

// The directions of a message.
const (
	request  = "request"
	response = "response"
)

// Handler decides about a message by its headers.
type Handler func(*Message) policylog.Verdict

// Policy is what a module does for one instance.
type Policy struct {
	// Request and Response handle the messages of their direction. An
	// instance that acts in a direction without a handler does not start.
	Request, Response Handler
	// Identifies is true for a policy that calls Message.Identify, which is
	// the capability client-identity of its definition.
	Identifies bool
}

// Configure turns the document of an instance into a policy. An error rejects
// the configuration, and Envoy keeps the previous one. Its text is logged, so
// it holds no value of the document.
type Configure func(*policylog.Document) (Policy, error)

// Register makes the module a policy. It is called once, from an init
// function; configure is called for every instance that Envoy loads.
func Register(configure Configure) { proxywasm.SetPluginContext(Plugin(configure)) }

// Plugin returns what Register gives to the proxy-wasm SDK, for tests without
// Envoy.
func Plugin(configure Configure) types.PluginContextFactory {
	return func(uint32) types.PluginContext { return &plugin{configure: configure} }
}

// Message is a request or a response on its way through the policy.
type Message struct {
	plugin    *plugin
	direction string
	ids       ids
}

// Headers returns every value of a header, in the order of the message.
func (m *Message) Headers(name string) []string {
	get := proxywasm.GetHttpRequestHeaders
	if m.direction == response {
		get = proxywasm.GetHttpResponseHeaders
	}
	var out []string
	all, _ := get()
	for _, h := range all {
		if strings.EqualFold(h[0], name) {
			out = append(out, h[1])
		}
	}
	return out
}

// Header returns a header of the message, "" without one. If the header is
// there more than once, it is the first value, while the backend gets all of
// them: a policy that decides by the header reads Headers.
func (m *Message) Header(name string) string {
	get := proxywasm.GetHttpRequestHeader
	if m.direction == response {
		get = proxywasm.GetHttpResponseHeader
	}
	v, _ := get(name)
	return v
}

// RemoveHeader removes a header of the message.
func (m *Message) RemoveHeader(name string) {
	remove := proxywasm.RemoveHttpRequestHeader
	if m.direction == response {
		remove = proxywasm.RemoveHttpResponseHeader
	}
	if remove(name) != nil {
		panic(failure("a header cannot be removed"))
	}
}

// The properties with the client of a request, which the limits, the access
// log and later policies read (spec 003, Identity).
const (
	clientProperty = "client_id"
	planProperty   = "plan"
)

// Identify states the client of the request and its plan. The policy fails if
// a policy in front of it has already stated one of them.
func (m *Message) Identify(clientID, plan string) {
	if !m.plugin.policy.Identifies {
		panic(failure("the module does not declare that it identifies clients"))
	}
	for _, p := range [][2]string{{clientProperty, clientID}, {planProperty, plan}} {
		if _, err := proxywasm.GetProperty(p[:1]); err == nil {
			panic(failure("another policy has already set " + p[0]))
		}
		if proxywasm.SetProperty(p[:1], []byte(p[1])) != nil {
			panic(failure(p[0] + " cannot be set"))
		}
	}
}

// Step logs a step on the way to the verdict, at the level debug. Like the
// verdict it holds no value of the message.
func (m *Message) Step(text string, data any) { m.plugin.log.Step(m.facts(), text, data) }

// facts returns what the lines say about the message.
func (m *Message) facts() policylog.Request {
	return policylog.Request{
		Route: m.ids.route, Direction: m.direction,
		ClientID: property(clientProperty), Plan: property(planProperty),
		RequestID: m.ids.request, CorrelationID: m.ids.correlation, Traceparent: m.ids.traceparent,
	}
}

// failure is a panic that ends the policy with a reason for its line. The
// text holds no value of the message.
type failure string

// property returns a property of Envoy, "" without one.
func property(path ...string) string {
	v, _ := proxywasm.GetProperty(path)
	return string(v)
}

// plugin is one instance of the policy in one worker.
type plugin struct {
	types.DefaultPluginContext
	configure Configure
	log       logline.Log
	policy    Policy
	acts      map[string]bool // by direction
}

// OnPluginStart reads the document. Whatever goes wrong, the instance does
// not start.
func (p *plugin) OnPluginStart(int) (status types.OnPluginStartStatus) {
	p.log = logline.Log{Type: "wasm", Runtime: property("plugin_vm_id"), Now: time.Now, Write: write}
	p.log.Context.LogLevel = policylog.Error
	defer func() {
		why := ""
		switch r := recover().(type) {
		case nil:
			return
		case failure:
			why = string(r)
		default:
			why = logline.Crash(r)
		}
		p.log.Event(policylog.Error, "config_failed", why, nil)
		status = types.OnPluginStartStatusFailed
	}()
	raw, _ := proxywasm.GetPluginConfiguration()
	d := &policylog.Document{}
	if json.Unmarshal(raw, d) != nil || !d.Context.LogLevel.Valid() || len(d.Context.Directions) == 0 {
		panic(failure("the document is none of spg")) // the error could name a value
	}
	p.log.Context = d.Context
	policy, err := p.configure(d)
	if err != nil {
		panic(failure(err.Error()))
	}
	p.policy, p.acts = policy, map[string]bool{}
	handlers := map[string]Handler{request: policy.Request, response: policy.Response}
	for _, direction := range d.Context.Directions {
		handler, known := handlers[direction]
		if !known {
			panic(failure("the module does not know a direction of the document"))
		}
		if handler == nil {
			panic(failure("the module does not act on the " + direction))
		}
		p.acts[direction] = true
	}
	if policy.Identifies {
		declare(clientProperty)
		declare(planProperty)
	}
	p.log.Event(policylog.Debug, "config_loaded", "", nil)
	return types.OnPluginStartStatusOK
}

// declare makes a property read-only: the first value then stays, whatever a
// later policy sets.
func declare(name string) {
	// The message DeclarePropertyArguments of Envoy: the name as field 1, and
	// true as field 2, readonly.
	args := append([]byte{1<<3 | 2, byte(len(name))}, name...)
	if _, err := proxywasm.CallForeignFunction("declare_property", append(args, 2<<3, 1)); err != nil {
		panic(failure(name + " cannot be declared"))
	}
}

func (p *plugin) NewHttpContext(uint32) types.HttpContext { return &stream{plugin: p} }

// stream is a request with its response. The proxy-wasm SDK never calls two of
// its methods at the same time.
type stream struct {
	types.DefaultHttpContext
	plugin *plugin
	ids    ids
	// answered is true after an answer of the policy itself, which Envoy also
	// passes through the callback for the response.
	answered bool
}

// ids are read while the request passes. Envoy no longer has them when the
// response passes.
type ids struct{ route, request, correlation, traceparent string }

func (s *stream) OnHttpRequestHeaders(int, bool) types.Action {
	s.ids = ids{
		route: property("xds", "route_name"), request: property("request", "id"),
		correlation: property("request", "headers", "x-correlation-id"), traceparent: property("request", "headers", "traceparent"),
	}
	return s.run(request, s.plugin.policy.Request)
}

func (s *stream) OnHttpResponseHeaders(int, bool) types.Action {
	return s.run(response, s.plugin.policy.Response)
}

// run lets the policy decide, writes its line and answers for it. Envoy calls
// it also for a direction in which the instance does not act.
func (s *stream) run(direction string, h Handler) types.Action {
	if !s.plugin.acts[direction] || s.answered {
		return types.ActionContinue
	}
	start := time.Now()
	m := &Message{plugin: s.plugin, direction: direction, ids: s.ids}
	v := decide(h, m).Checked()
	s.plugin.log.Verdict(m.facts(), v, policylog.EffectDenied, time.Since(start))
	if v.Status == 0 {
		return types.ActionContinue
	}
	s.answered = true
	if err := proxywasm.SendHttpResponse(uint32(v.Status), nil, []byte(v.Code), -1); err != nil {
		panic(err) // Envoy then ends the request itself
	}
	return types.ActionPause
}

// decide calls the policy and turns a panic into a failure.
func decide(h Handler, m *Message) (v policylog.Verdict) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case failure:
			v = policylog.Fail(string(r))
		default:
			v = policylog.Fail(logline.Crash(r))
		}
	}()
	return h(m)
}

// write hands a line to the log of Envoy, which by default drops what is below
// its own level info. The field level of the line is what counts.
func write(l policylog.Level, line []byte) {
	switch l {
	case policylog.Error:
		proxywasm.LogError(string(line))
	case policylog.Warning:
		proxywasm.LogWarn(string(line))
	default:
		proxywasm.LogInfo(string(line))
	}
}
