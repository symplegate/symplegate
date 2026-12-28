package extproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// output keeps what the buffer writes.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

// logged is a tested server whose lines go to out. lines empties its
// buffer and returns them, decoded.
func logged(t *testing.T, p *policy) (*tested, func() []map[string]any) {
	t.Helper()
	ts := newTested(p, limit)
	out := &output{}
	ts.service, ts.logs = "gwr-test-1-0-0", newLogBuffer(out, logSize)
	return ts, func() []map[string]any {
		t.Helper()
		if !ts.logs.close(time.Now().Add(5 * time.Second)) {
			t.Fatal("the buffer was not emptied")
		}
		out.mu.Lock()
		defer out.mu.Unlock()
		var lines []map[string]any
		for raw := range bytes.Lines(out.buf.Bytes()) {
			line := map[string]any{}
			if err := json.Unmarshal(raw, &line); err != nil {
				t.Fatalf("no JSON: %s", raw)
			}
			lines = append(lines, line)
		}
		return lines
	}
}

// decoded returns the lines that an output holds.
func decoded(t *testing.T, out *output) []map[string]any {
	t.Helper()
	out.mu.Lock()
	defer out.mu.Unlock()
	var lines []map[string]any
	for raw := range bytes.Lines(out.buf.Bytes()) {
		line := map[string]any{}
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("no JSON: %s", raw)
		}
		lines = append(lines, line)
	}
	return lines
}

// events returns the events of the lines, in order.
func events(lines []map[string]any) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l["event"].(string))
	}
	return out
}

func TestLogBuffer(t *testing.T) {
	t.Run("in order", func(t *testing.T) {
		out := &output{}
		b := newLogBuffer(out, logSize)
		for i := range 1000 {
			b.write(policylog.Info, []byte(strings.Repeat("x", i%7)+"|"))
		}
		if !b.close(time.Now().Add(5 * time.Second)) {
			t.Fatal("not emptied")
		}
		var want strings.Builder
		for i := range 1000 {
			want.WriteString(strings.Repeat("x", i%7) + "|\n")
		}
		if out.buf.String() != want.String() || b.dropped.Load() != 0 {
			t.Errorf("%d lines dropped, or the output differs", b.dropped.Load())
		}
	})
	t.Run("blocked output", func(t *testing.T) {
		blocked := make(chan struct{})
		b := newLogBuffer(writerFunc(func(p []byte) (int, error) { <-blocked; return len(p), nil }), 100)
		start := time.Now()
		for range 1000 {
			b.write(policylog.Info, []byte(strings.Repeat("x", 9))) // 10 bytes with the line feed
		}
		if took := time.Since(start); took > 200*time.Millisecond {
			t.Errorf("writing took %v", took)
		}
		// The writer holds the first line; nine more fit around it.
		if d := b.dropped.Load(); d < 1000-10 || d > 1000-9 {
			t.Errorf("%d lines dropped", d)
		}
		if b.close(time.Now().Add(50 * time.Millisecond)) {
			t.Error("a blocked output was emptied")
		}
		b.write(policylog.Info, []byte("late"))
		close(blocked)
		<-b.done
	})
	t.Run("after close", func(t *testing.T) {
		out := &output{}
		b := newLogBuffer(out, logSize)
		if !b.close(time.Now().Add(5 * time.Second)) {
			t.Fatal("not emptied")
		}
		b.write(policylog.Info, []byte("late"))
		if b.dropped.Load() != 1 || out.buf.Len() != 0 {
			t.Errorf("a line after close: %d dropped, %q written", b.dropped.Load(), out.buf.String())
		}
	})
	t.Run("while it runs", func(t *testing.T) {
		out := &output{}
		b := newLogBuffer(out, logSize)
		defer b.close(time.Now().Add(5 * time.Second))
		for _, line := range []string{"one", "two"} {
			b.write(policylog.Info, []byte(line))
			eventually(t, "the line "+line+" is written", func() bool {
				out.mu.Lock()
				defer out.mu.Unlock()
				return strings.HasSuffix(out.buf.String(), line+"\n")
			})
		}
	})
	t.Run("too large", func(t *testing.T) {
		out := &output{}
		b := newLogBuffer(out, 10)
		b.write(policylog.Info, []byte(strings.Repeat("x", 10)))
		b.write(policylog.Info, []byte("ok"))
		b.close(time.Now().Add(5 * time.Second))
		if out.buf.String() != "ok\n" || b.dropped.Load() != 1 {
			t.Errorf("%q, %d dropped", out.buf.String(), b.dropped.Load())
		}
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestRequestLine checks the line of a request and its steps: the library's
// own and the policy's, in order before the line.
func TestRequestLine(t *testing.T) {
	p := &policy{counting: func(r *Request) { r.Step("counted the values", map[string]int{"values": 2}) }}
	ts, lines := logged(t, p)
	call := ts.open(t, document(func(x *policylog.Context) { x.LogLevel = policylog.Debug }))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	call.close()
	if _, err := call.wait(); err != nil {
		t.Fatal(err)
	}
	got := lines()
	if e := strings.Join(events(got), " "); e != "config_loaded policy_step policy_step policy_step policy" {
		t.Fatalf("events %s", e)
	}
	var messages []string
	for _, l := range got[1:4] {
		messages = append(messages, l["message"].(string))
	}
	if m := strings.Join(messages, "|"); m != "counted the values|scanned the request|checked the request" {
		t.Errorf("steps %s", m)
	}
	line := got[4]
	for name, want := range map[string]any{
		"level": "info", "result": "passed", "type": "extProc", "runtime": "gwr-test-1-0-0", "policy": "gwr-oas-validation", "version": "1.0.0",
		"id": "gwr-oas-validation", "group": "billing", "api": "billing:invoices", "route": "billing:invoices POST /invoices", "direction": "request",
		"requestId": "1e639755-0000-4000-8000-000000000000", "correlationId": "order-4711", "clientId": "orders-app",
	} {
		if line[name] != want {
			t.Errorf("%s is %v, want %v", name, line[name], want)
		}
	}
	if _, ok := line["durationMs"].(float64); !ok {
		t.Error("durationMs is missing")
	}
	for _, l := range got[1:4] {
		if l["level"] != "debug" || l["requestId"] != line["requestId"] {
			t.Errorf("a step %v", l)
		}
	}
}

// TestLateSteps checks that a step after the line of its request is
// dropped: the check outlived its time limit.
func TestLateSteps(t *testing.T) {
	release, stepped := make(chan struct{}), make(chan struct{})
	p := &policy{check: func(_ context.Context, r *Request) (Outcome, error) {
		<-release // ignores ctx, as kin-openapi does
		r.Step("late", nil)
		close(stepped)
		return Outcome{}, nil
	}}
	ts, lines := logged(t, p)
	call := ts.open(t, document(func(x *policylog.Context) { x.LogLevel, x.TimeoutMs = policylog.Debug, 50 }))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "")
	close(release)
	select {
	case <-stepped:
	case <-time.After(5 * time.Second):
		t.Fatal("the check did not end")
	}
	for _, l := range lines() {
		if l["message"] == "late" {
			t.Error("a step after the line")
		}
	}
}

// TestDuration checks durationMs and the histogram: from the end of the
// body, with the wait for memory as the time limit counts it, and from the
// headers for an answer before the body is complete.
func TestDuration(t *testing.T) {
	const pause = 300 * time.Millisecond
	large := body(2 << 20)
	for _, c := range []struct {
		name     string
		send     func(*call)
		min, max time.Duration
	}{
		{"from the end of the body", func(c *call) {
			c.send(requestHeaders(false))
			time.Sleep(pause)
			c.send(requestBody([]byte("{}"), true))
		}, 0, pause - 50*time.Millisecond},
		{"too large with the end", func(c *call) {
			c.send(requestHeaders(false))
			time.Sleep(pause)
			c.send(requestBody(large, true))
		}, 0, pause - 50*time.Millisecond},
		{"too large before the end", func(c *call) {
			c.send(requestHeaders(false))
			time.Sleep(pause)
			c.send(requestBody(large, false))
		}, pause - 50*time.Millisecond, time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			call := ts.open(t, document(nil))
			c.send(call)
			call.close()
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
			r := ts.recorded()
			if len(r) != 1 || r[0].took < c.min || r[0].took > c.max {
				t.Fatalf("took %v, want between %v and %v", r[0].took, c.min, c.max)
			}
			if sum := histogramSum(t, ts.metrics.duration); sum != r[0].took.Seconds() {
				t.Errorf("the histogram observed %v, the line %v", sum, r[0].took.Seconds())
			}
		})
	}
	t.Run("with the wait for memory", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		if ts.bodies.reserve(context.Background(), ts.bodies.size) != nil {
			t.Fatal("the budget cannot be filled")
		}
		call := ts.open(t, document(nil))
		call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
		call.close()
		waiting(t, ts.bodies)
		time.Sleep(100 * time.Millisecond)
		ts.bodies.release(ts.bodies.size)
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
		if took := ts.recorded()[0].took; took < 100*time.Millisecond {
			t.Errorf("took %v without the wait", took)
		}
	})
}

// waiting waits until a request waits for the budget.
func waiting(t *testing.T, b *budget) {
	t.Helper()
	eventually(t, "a request waits for the budget", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.waiting) > 0
	})
}

func histogramSum(t *testing.T, h *prometheus.HistogramVec) float64 {
	t.Helper()
	r := prometheus.NewRegistry()
	r.MustRegister(h)
	families, err := r.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, f := range families {
		for _, m := range f.GetMetric() {
			sum += m.GetHistogram().GetSampleSum()
			var bounds []float64
			for _, b := range m.GetHistogram().GetBucket() {
				bounds = append(bounds, b.GetUpperBound())
			}
			if !slices.Equal(bounds, prometheus.DefBuckets) {
				t.Errorf("the buckets are %v", bounds)
			}
		}
	}
	return sum
}

// TestConfigLines checks config_loaded and config_failed: once per read of a
// document, at the level of its instance, and nothing for a document that
// is none of gwr.
func TestConfigLines(t *testing.T) {
	for _, c := range []struct {
		name      string
		configure Configure
		level     policylog.Level
		want      string
	}{
		{"loaded at debug", func(*policylog.Document) (Instance, error) { return &policy{}, nil }, policylog.Debug, "config_loaded policy policy"},
		{"loaded at info", func(*policylog.Document) (Instance, error) { return &policy{}, nil }, policylog.Info, "policy policy"},
		{"failed at error", func(*policylog.Document) (Instance, error) { return nil, errors.New("mode is no string") }, policylog.Error, "config_failed policy policy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts, lines := logged(t, &policy{})
			ts.configs.configure = c.configure
			for range 2 {
				call := ts.open(t, document(func(x *policylog.Context) { x.LogLevel = c.level }))
				call.send(requestHeaders(true))
				call.close()
				if _, err := call.wait(); err != nil {
					t.Fatal(err)
				}
			}
			var got []map[string]any
			for _, l := range lines() {
				if l["event"] != "policy_step" {
					got = append(got, l)
				}
			}
			if e := strings.Join(events(got), " "); e != c.want {
				t.Errorf("events %s, want %s", e, c.want)
			}
			if got[0]["event"] == "config_failed" && (got[0]["level"] != "error" || got[0]["message"] != "invalid configuration: mode is no string") {
				t.Errorf("the line %v", got[0])
			}
		})
	}
	t.Run("none of gwr", func(t *testing.T) {
		ts, lines := logged(t, &policy{})
		call := ts.open(t, `{"context":{}}`)
		call.send(requestHeaders(true))
		if _, err := call.wait(); err == nil {
			t.Fatal("the stream ended without an error")
		}
		if got := lines(); len(got) != 0 {
			t.Errorf("lines %v", got)
		}
	})
}

// TestServiceLines checks that stopped is written whatever the level of the
// instances, without fields of an instance.
func TestServiceLines(t *testing.T) {
	out := &output{}
	s, err := NewService(Options{Service: "gwr-test-1-0-0", MemoryLimit: limit, Log: out}, func(*policylog.Document) (Instance, error) { return &policy{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	s.s.configs.get(document(func(x *policylog.Context) { x.LogLevel = policylog.Error }))
	s.Stop()
	line := map[string]any{}
	if err := json.Unmarshal(bytes.TrimSpace(out.buf.Bytes()), &line); err != nil {
		t.Fatalf("%s: %v", out.buf.Bytes(), err)
	}
	if line["event"] != "stopped" || line["level"] != "info" || line["type"] != "extProc" || line["runtime"] != "gwr-test-1-0-0" {
		t.Errorf("the line %v", line)
	}
	for _, name := range []string{"gateway", "environment", "group", "api", "policy", "version", "id"} {
		if _, ok := line[name]; ok {
			t.Errorf("a line of the service has %s", name)
		}
	}
}

// TestServiceStop checks Service.Stop: it waits for a running check, and
// for one that never ends it gives up in time to write stopped.
func TestServiceStop(t *testing.T) {
	start := func(t *testing.T, release chan struct{}) (*Service, *output) {
		out := &output{}
		p := &policy{check: func(context.Context, *Request) (Outcome, error) { <-release; return Outcome{}, nil }}
		s, err := NewService(Options{Service: "gwr-test-1-0-0", MemoryLimit: limit, Log: out}, func(*policylog.Document) (Instance, error) { return p, nil })
		if err != nil {
			t.Fatal(err)
		}
		ts := &tested{server: s.s, policy: p}
		call := ts.open(t, document(func(c *policylog.Context) { c.TimeoutMs = 50 }))
		call.send(requestHeaders(true))
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
		return s, out
	}
	t.Run("a check that ends", func(t *testing.T) {
		release := make(chan struct{})
		s, out := start(t, release)
		stopped := make(chan struct{})
		go func() {
			s.Stop()
			close(stopped)
		}()
		select {
		case <-stopped:
			t.Fatal("Stop returned while a check was running")
		case <-time.After(100 * time.Millisecond):
		}
		close(release)
		<-stopped
		if e := strings.Join(events(decoded(t, out)), " "); e != "policy stopped" {
			t.Errorf("events %s", e)
		}
	})
	t.Run("a check that never ends", func(t *testing.T) {
		old := stopTime
		stopTime = 300 * time.Millisecond
		t.Cleanup(func() { stopTime = old })
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		s, out := start(t, release)
		begin := time.Now()
		s.Stop()
		if took := time.Since(begin); took > stopTime+200*time.Millisecond {
			t.Errorf("Stop took %v", took)
		}
		if e := strings.Join(events(decoded(t, out)), " "); e != "policy stopped" {
			t.Errorf("events %s", e)
		}
	})
	t.Run("standard output", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		s, err := NewService(Options{Service: "gwr-test-1-0-0", MemoryLimit: limit}, func(*policylog.Document) (Instance, error) { return &policy{}, nil })
		os.Stdout = old
		if err != nil {
			t.Fatal(err)
		}
		s.Stop()
		_ = w.Close()
		got, _ := io.ReadAll(r)
		if !bytes.Contains(got, []byte(`"event":"stopped"`)) {
			t.Errorf("standard output got %q", got)
		}
	})
}

// TestMetrics checks the counter and the histogram per request, with the
// code of a failure that lets the request pass.
func TestMetrics(t *testing.T) {
	fails := &policy{check: func(context.Context, *Request) (Outcome, error) { return Outcome{}, errFixed }}
	violates := &policy{report: true, check: func(context.Context, *Request) (Outcome, error) {
		return Outcome{Violations: []Violation{{Code: "request_invalid", Status: 400}}, Total: 1}, nil
	}}
	for _, c := range []struct {
		name   string
		p      *policy
		edit   func(*policylog.Context)
		labels []string
	}{
		{"passed", &policy{}, nil, []string{"gwr-oas-validation", "billing:invoices", "reject", "passed", ""}},
		{"failed and passed", fails, func(x *policylog.Context) { x.OnFailure = "allow" }, []string{"gwr-oas-validation", "billing:invoices", "reject", "failed", "policy_unavailable"}},
		{"reported", violates, nil, []string{"gwr-oas-validation", "billing:invoices", "report", "reported", "request_invalid"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(c.p, limit)
			call := ts.open(t, document(c.edit))
			call.send(requestHeaders(false), requestBody([]byte("{}"), true))
			call.close()
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
			if got := counted(t, ts.metrics.requests); len(got) != 1 || got[strings.Join(c.labels, "|")] != 1 {
				t.Errorf("the counter is %v", got)
			}
			if n := histogramCount(t, ts.metrics.duration); n != 1 {
				t.Errorf("the histogram counted %d", n)
			}
		})
	}
	t.Run("refused configuration", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		ts.configs.configure = func(*policylog.Document) (Instance, error) { return nil, errors.New("no") }
		call := ts.open(t, document(nil))
		call.send(requestHeaders(true))
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
		if got := counted(t, ts.metrics.requests); got["gwr-oas-validation|billing:invoices||failed|policy_unavailable"] != 1 {
			t.Errorf("the counter is %v", got)
		}
		if mode := ts.recorded()[0].verdict.Data.(data).Mode; mode != "" {
			t.Errorf("the line has the mode %q", mode)
		}
	})
}

// counted returns the values of a counter by its labels policy, api, mode,
// result and code, joined with |.
func counted(t *testing.T, c *prometheus.CounterVec) map[string]float64 {
	t.Helper()
	r := prometheus.NewRegistry()
	r.MustRegister(c)
	families, err := r.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			values := map[string]string{}
			for _, l := range m.GetLabel() {
				values[l.GetName()] = l.GetValue()
			}
			out[strings.Join([]string{values["policy"], values["api"], values["mode"], values["result"], values["code"]}, "|")] = m.GetCounter().GetValue()
		}
	}
	return out
}

func histogramCount(t *testing.T, h *prometheus.HistogramVec) uint64 {
	t.Helper()
	r := prometheus.NewRegistry()
	r.MustRegister(h)
	families, err := r.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	for _, f := range families {
		for _, m := range f.GetMetric() {
			n += m.GetHistogram().GetSampleCount()
		}
	}
	return n
}

// TestBlockedOutput checks that a standard output that blocks delays no
// request, and that the counter counts the dropped lines (acceptance
// criterion 21).
func TestBlockedOutput(t *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)
	ts := newTested(&policy{}, limit)
	ts.logs = newLogBuffer(writerFunc(func(p []byte) (int, error) { <-blocked; return len(p), nil }), logSize)
	doc := document(func(x *policylog.Context) { x.LogLevel = policylog.Debug })
	start := time.Now()
	const requests = 2000 // with debug 3 lines of about 500 bytes each: about 3 MB
	free := newTested(&policy{}, limit)
	free.logs = newLogBuffer(io.Discard, logSize)
	for range requests {
		call := free.open(t, doc)
		call.send(requestHeaders(false), requestBody([]byte("{}"), true))
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
	}
	baseline := time.Since(start)
	start = time.Now()
	for range requests {
		call := ts.open(t, doc)
		call.send(requestHeaders(false), requestBody([]byte("{}"), true))
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took > 2*baseline+500*time.Millisecond {
		t.Errorf("%d requests took %v, %v with an output that does not block", requests, took, baseline)
	}
	if ts.logs.dropped.Load() == 0 {
		t.Error("no line was dropped")
	}
	r := prometheus.NewRegistry()
	ts.register(r, Options{Service: "gwr-test-1-0-0"})
	if got := gathered(t, r, "gwr_proc_log_dropped_total"); got != float64(ts.logs.dropped.Load()) || got == 0 {
		t.Errorf("gwr_proc_log_dropped_total is %v", got)
	}
}

func gathered(t *testing.T, r *prometheus.Registry, name string) float64 {
	t.Helper()
	families, err := r.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() == name {
			return f.GetMetric()[0].GetCounter().GetValue()
		}
	}
	t.Fatalf("no %s", name)
	return 0
}

// TestWaitSteps checks the steps for the waits for memory.
func TestWaitSteps(t *testing.T) {
	for _, c := range []struct {
		name, step string
		fill       func(*tested) *budget
	}{
		{"body budget", "waited for the body budget", func(ts *tested) *budget { return ts.bodies }},
		{"check budget", "waited for the check budget", func(ts *tested) *budget { return ts.checks }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts, lines := logged(t, &policy{cost: 100})
			b := c.fill(ts)
			if b.reserve(context.Background(), b.size) != nil {
				t.Fatal("the budget cannot be filled")
			}
			call := ts.open(t, document(func(x *policylog.Context) { x.LogLevel, x.TimeoutMs = policylog.Debug, 2000 }))
			call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
			call.close()
			waiting(t, b)
			time.Sleep(50 * time.Millisecond)
			b.release(b.size)
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
			for _, l := range lines() {
				if l["message"] == c.step {
					if ms := l["data"].(map[string]any)["ms"].(float64); ms < 50 {
						t.Errorf("the wait took %vms", ms)
					}
					if l["level"] != "debug" || l["requestId"] != "1e639755-0000-4000-8000-000000000000" || l["route"] != "billing:invoices POST /invoices" {
						t.Errorf("the step %v", l)
					}
					return
				}
			}
			t.Errorf("no step %q", c.step)
		})
	}
}

// TestLineCannotFailARequest checks that a line or a metric that fails
// changes nothing for the request.
func TestLineCannotFailARequest(t *testing.T) {
	ts := newTested(&policy{}, limit)
	ts.metrics = &metrics{} // counting panics
	call := ts.open(t, document(nil))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
}

// slowData takes a second to encode; with nested it writes a step itself.
type slowData struct {
	r      *Request
	nested bool
}

func (d slowData) MarshalJSON() ([]byte, error) {
	if d.nested {
		d.r.Step("nested", nil)
	} else {
		time.Sleep(time.Second)
	}
	return []byte(`{}`), nil
}

// TestSlowStep checks that a step whose data is slow to encode, or writes
// a step itself, holds no answer.
func TestSlowStep(t *testing.T) {
	for _, nested := range []bool{false, true} {
		p := &policy{check: func(_ context.Context, r *Request) (Outcome, error) {
			r.Step("slow", slowData{r: r, nested: nested})
			time.Sleep(200 * time.Millisecond)
			return Outcome{}, nil
		}}
		ts, lines := logged(t, p)
		call := ts.open(t, document(func(c *policylog.Context) { c.LogLevel, c.TimeoutMs = policylog.Debug, 50 }))
		call.send(requestHeaders(false), requestBody([]byte("{}"), true))
		start := time.Now()
		rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "")
		if took := time.Since(start); took > 500*time.Millisecond {
			t.Errorf("nested %v: the answer took %v", nested, took)
		}
		ts.running.Wait()
		for _, l := range lines() {
			if !nested && l["message"] == "slow" {
				t.Error("a step that was encoded after the line of its request")
			}
		}
	}
}

// TestStepsAfterEnvoyEnds checks that a check whose stream Envoy ended
// writes no more steps.
func TestStepsAfterEnvoyEnds(t *testing.T) {
	release, entered := make(chan struct{}), make(chan struct{})
	p := &policy{check: func(_ context.Context, r *Request) (Outcome, error) {
		close(entered)
		<-release // ignores ctx, as kin-openapi does
		r.Step("after the end of the stream", nil)
		return Outcome{}, nil
	}}
	ts, lines := logged(t, p)
	call := ts.open(t, document(func(c *policylog.Context) { c.LogLevel = policylog.Debug }))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	<-entered
	call.cancel()
	if _, err := call.wait(); err == nil {
		t.Fatal("the stream ended without an error")
	}
	close(release)
	ts.running.Wait()
	for _, l := range lines() {
		if l["event"] == "policy" || l["message"] == "after the end of the stream" || l["message"] == "checked the request" {
			t.Errorf("a line after the end of the stream: %v", l)
		}
	}
}

// TestFailedStart checks that a start that fails leaves no goroutine of
// the buffer behind.
func TestFailedStart(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 20 {
		if err := Run(context.Background(), Options{Service: "gwr-test-1-0-0", MemoryLimit: limit, Listen: "no address", Log: &output{}}, nil); err == nil {
			t.Fatal("Run started without an address")
		}
	}
	eventually(t, "the writers end", func() bool { return runtime.NumGoroutine() < before+5 })
}
