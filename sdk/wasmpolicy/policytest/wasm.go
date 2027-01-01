package policytest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/proxytest"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"

	"github.com/andreaseri/gatewright/sdk/policylog"
	"github.com/andreaseri/gatewright/sdk/policylog/logtest"
)

// CheckWasm runs the cases as Check does, against the built file of a policy. All
// cases run in one VM, as each worker of Envoy keeps one for all instances of a
// module. So the package variables of the policy outlive a case, as in Check, but
// the metrics, the shared data and the queues of the host do not.
//
// Build the file before the test, and keep it inside the module: go test does not
// notice that a file outside has changed, and repeats its old result. A relative
// path starts at the directory of the package under test.
//
// The clock of the module starts at 2022-01-01 and moves by a millisecond each
// time the policy reads it. What the module writes to standard output and
// standard error is not checked. It appears in the output of the test.
func CheckWasm(t *testing.T, file string, results []policylog.Result, cases []logtest.Case) {
	t.Helper()
	m := &module{file: file}
	defer m.close()
	if err := m.open(); err != nil { // once, not for every case
		t.Fatal(err)
	}
	logtest.Check(t, results, cases, sender(m.start))
}

// StartWasm loads an instance as Start does, from the built file of a policy. What
// CheckWasm says about the file and the clock holds here too. Each call compiles
// the file, which takes about a second, and more than ten with the race detector:
// one host can take many requests.
//
// It returns an error if the file cannot be a policy, or if the module ends while
// it reads its document. If the policy refuses the document, Started reports that.
// A later call of the host panics if it ends the module, as os.Exit in the policy
// does.
//
// The emulator does not copy what it takes from the memory of the module. The host
// keeps the lines, the answers, the headers and the properties. A body, a callout,
// a queue and the name of a metric can be lost with the next call. A header or a
// property can be lost in the same call, if the policy needs several MB after it
// has set it.
func StartWasm(file string, document []byte, r policylog.Request) (*Host, error) {
	m := &module{file: file}
	h, err := m.start(document, r)
	if err != nil {
		m.close()
		return nil, err
	}
	release := h.Close
	h.Close = func() {
		release()
		m.close()
	}
	return h, nil
}

// module is a built file, with the VM that runs it. The methods below stand
// between the emulator and the VM.
type module struct {
	file string
	vm   proxytest.WasmVMContext // nil before the start, and once the module has ended
	host *Host
	said *said // what the host has logged since its start
	err  error // why the module or the instance could not be loaded
}

// stopped is the end of a module in the middle of a call.
type stopped struct{ reason any }

func (s *stopped) Error() string { return fmt.Sprintf("the module has ended: %v", s.reason) }

// open starts the VM. It takes about a second, because the runtime compiles the file.
func (m *module) open() error {
	if m.vm != nil {
		return nil
	}
	if path, err := filepath.Abs(m.file); err == nil {
		m.file = path // for the errors: the test runs in the directory of its package
	}
	data, err := os.ReadFile(m.file)
	if err != nil {
		return m.unusable(err)
	}
	// The init functions of the module can already call the host.
	_, release := proxytest.NewHostEmulator(proxytest.NewEmulatorOption())
	vm, err := proxytest.NewWasmVMContext(data)
	release()
	if err != nil {
		return m.unusable(err)
	}
	m.vm = vm
	// A program has run to its end by now, and only the first instance shows that.
	m.host = &Host{}
	m.host.HostEmulator, release = proxytest.NewHostEmulator(proxytest.NewEmulatorOption().WithVMContext(m))
	if m.err == nil {
		if status := m.host.StartVM(); m.err == nil && status != types.OnVMStartStatusOK {
			m.err = errors.New("its VM context refuses to start")
		}
	}
	m.said.stop()
	release()
	if m.err != nil {
		m.close()
		return m.unusable(m.err)
	}
	return nil
}

func (m *module) close() {
	if m.vm != nil {
		_ = m.vm.Close()
		m.vm = nil
	}
}

func (m *module) unusable(err error) error {
	return fmt.Errorf("%s does not start as a Wasm policy: %w\nEnvoy loads what this command builds, if an init function calls wasmpolicy.Register: GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o %s", m.file, err, m.file)
}

// start loads an instance into the VM.
func (m *module) start(document []byte, r policylog.Request) (*Host, error) {
	if err := m.open(); err != nil {
		return nil, err
	}
	m.host, m.err = &Host{}, nil
	m.host.load(proxytest.NewEmulatorOption().WithVMContext(m), document, r)
	release := m.host.Close
	m.host.Close = func() {
		m.said.stop()
		release()
	}
	if m.err != nil {
		m.host.Close()
		return nil, fmt.Errorf("%s does not read its document to the end: %w", m.file, m.err)
	}
	return m.host, nil
}

// attempt calls the module. If the call ends it, the VM is of no more use.
func (m *module) attempt(call func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			m.close()
			err = &stopped{r}
		}
	}()
	call()
	return nil
}

// call is an attempt for a host that runs, and keeps what the module leaves
// there. stream is 0 for a call that belongs to none.
func call[T any](m *module, stream uint32, f func() T) (out T) {
	if err := m.attempt(func() { out = f() }); err != nil {
		panic(err)
	}
	m.keep(stream)
	return out
}

// keep copies what the emulator holds after a call: the lines, the properties, and
// the answer and the headers of a stream. They lie in the memory of the module,
// which uses it again.
func (m *module) keep(stream uint32) {
	h := m.host
	for level, lines := range h.logs() {
		for i, line := range lines {
			lines[i] = m.said.line(level, i, line)
		}
	}
	// The emulator has no list of its properties.
	for all := reflect.ValueOf(h.HostEmulator).Elem().FieldByName("properties").MapRange(); all.Next(); {
		_ = h.SetProperty(strings.Split(all.Key().String(), "\x00"), bytes.Clone(all.Value().Bytes()))
	}
	if stream == 0 {
		return
	}
	headers := [][][2]string{h.GetCurrentRequestHeaders(stream), h.GetCurrentResponseHeaders(stream)}
	if sent := h.GetSentLocalResponse(stream); sent != nil {
		sent.StatusCodeDetail, sent.Data = strings.Clone(sent.StatusCodeDetail), bytes.Clone(sent.Data)
		headers = append(headers, sent.Headers)
	}
	for _, list := range headers {
		for i, header := range list {
			list[i] = [2]string{strings.Clone(header[0]), strings.Clone(header[1])}
		}
	}
}

// said is what the module has logged, by level. A line can be lost before the call
// returns, if the module logs it early and then needs much memory. But the emulator
// prints each line at once, with the package log, and said reads it there.
type said struct {
	next  io.Writer
	lines [len(levels)][]string
}

// levels are the names of the levels in the output of the emulator, in the order of
// Host.logs.
var levels = [...]string{"trace", "debug", "info", "warn", "error", "critical"}

// listen starts to read the lines of a host. Only one host exists at a time.
func listen() *said {
	s := &said{next: log.Writer()}
	log.SetOutput(s)
	return s
}

func (s *said) stop() {
	if log.Writer() == io.Writer(s) {
		log.SetOutput(s.next)
	}
}

func (s *said) Write(p []byte) (int, error) {
	_, text, _ := strings.Cut(string(p), "proxy_")
	name, line, _ := strings.Cut(text, "_log: ")
	if level := slices.Index(levels[:], name); level >= 0 {
		s.lines[level] = append(s.lines[level], line)
	}
	return s.next.Write(p)
}

// line returns a copy of the line i of a level. held is what the emulator still
// has: its length is right, and its text unless the module has used the memory.
func (s *said) line(level, i int, held string) string {
	if i < len(s.lines[level]) && len(s.lines[level][i]) >= len(held) {
		return s.lines[level][i][:len(held)]
	}
	return strings.Clone(held) // the test has given the package log another output
}

// A panic in the next three methods would leave the emulator locked for every later
// host, so open and start read the error.

func (m *module) OnVMStart(size int) (status types.OnVMStartStatus) {
	m.err = m.attempt(func() { status = m.vm.OnVMStart(size) })
	return status
}

func (m *module) NewPluginContext(id uint32) types.PluginContext {
	m.said = listen()
	p := &instance{&types.DefaultPluginContext{}, m}
	m.err = m.attempt(func() { p.PluginContext = m.vm.NewPluginContext(id) })
	return p
}

// instance is the policy with a document.
type instance struct {
	types.PluginContext
	*module
}

func (p *instance) OnPluginStart(size int) (status types.OnPluginStartStatus) {
	if p.err != nil {
		return types.OnPluginStartStatusFailed
	}
	if p.err = p.attempt(func() { status = p.PluginContext.OnPluginStart(size) }); p.err == nil {
		p.keep(0)
	}
	return status
}

func (p *instance) OnPluginDone() bool { return call(p.module, 0, p.PluginContext.OnPluginDone) }

func (p *instance) OnQueueReady(id uint32) {
	call(p.module, 0, func() any { p.PluginContext.OnQueueReady(id); return nil })
}

func (p *instance) OnTick() {
	call(p.module, 0, func() any { p.PluginContext.OnTick(); return nil })
}

func (p *instance) NewHttpContext(id uint32) types.HttpContext {
	return call(p.module, 0, func() types.HttpContext { return &stream{p.PluginContext.NewHttpContext(id), p.module, id} })
}

// stream is a request with its response.
type stream struct {
	types.HttpContext
	*module
	id uint32
}

func (s *stream) OnHttpRequestHeaders(n int, end bool) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpRequestHeaders(n, end) })
}

func (s *stream) OnHttpRequestBody(size int, end bool) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpRequestBody(size, end) })
}

func (s *stream) OnHttpRequestTrailers(n int) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpRequestTrailers(n) })
}

func (s *stream) OnHttpResponseHeaders(n int, end bool) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpResponseHeaders(n, end) })
}

func (s *stream) OnHttpResponseBody(size int, end bool) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpResponseBody(size, end) })
}

func (s *stream) OnHttpResponseTrailers(n int) types.Action {
	return s.action(func() types.Action { return s.HttpContext.OnHttpResponseTrailers(n) })
}

func (s *stream) OnHttpStreamDone() {
	s.action(func() types.Action { s.HttpContext.OnHttpStreamDone(); return types.ActionContinue })
}

func (s *stream) action(f func() types.Action) types.Action { return call(s.module, s.id, f) }
