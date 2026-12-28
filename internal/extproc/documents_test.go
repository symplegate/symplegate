package extproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// The document of the tests, as a configuration names it.
const (
	docDir  = "billing/@0123456789ab"
	docPath = FilesDir + docDir + "/openapi.yaml"
)

// loader is a loader for the tests. A file that starts with "doc" is a
// document whose version follows; "bad" fails with a place, "long" with a
// long reason, "panic" panics, and Is panics for "is-panic". "bad" may name
// the file and the line of its place, "-" for no file. A line "ref:<path>"
// reads another file. gate, if set, holds every load after it has read its
// file, until the gate is closed; gates does so for the loads of a name.
type loader struct {
	mu    sync.Mutex
	loads map[string]int
	read  map[string]int // the loads that have read their file
	gate  chan struct{}
	gates map[string]chan struct{}
	size  int64
}

type loaded struct {
	version string
	size    int64
}

func (d loaded) Version() string { return d.version }
func (d loaded) Bytes() int64    { return d.size }

type placed struct {
	file string
	line int
}

func (placed) Error() string                    { return "a reference cannot be resolved" }
func (p placed) Position() (file string, l int) { return p.file, p.line }

func (l *loader) Is(dir fs.FS, name string) bool {
	b, err := fs.ReadFile(dir, name)
	if bytes.HasPrefix(b, []byte("is-panic")) {
		panic("the file " + string(b))
	}
	return err == nil && !bytes.HasPrefix(b, []byte("ref"))
}

func (l *loader) Load(dir fs.FS, name string) (Document, error) {
	l.mu.Lock()
	if l.loads == nil {
		l.loads, l.read = map[string]int{}, map[string]int{}
	}
	l.loads[name]++
	gate := l.gate
	if g, ok := l.gates[name]; ok {
		gate = g
	}
	l.mu.Unlock()
	b, err := fs.ReadFile(dir, name)
	l.mu.Lock()
	l.read[name]++
	l.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	first, rest, _ := strings.Cut(string(b), "\n")
	for line := range strings.Lines(rest) {
		if ref, ok := strings.CutPrefix(strings.TrimSpace(line), "ref:"); ok {
			if _, err := fs.ReadFile(dir, ref); err != nil {
				return nil, err
			}
		}
	}
	switch {
	case strings.HasPrefix(first, "bad"):
		if f := strings.Fields(first); len(f) == 3 {
			n, _ := strconv.Atoi(f[2])
			return nil, placed{strings.TrimPrefix(f[1], "-"), n}
		}
		return nil, placed{"openapi.yaml", 3}
	case strings.HasPrefix(first, "long"):
		return nil, errors.New(strings.Repeat("€", maxReason))
	case strings.HasPrefix(first, "panic"):
		panic("the document " + first)
	case !strings.HasPrefix(first, "doc"):
		return nil, errors.New("no document")
	}
	return loaded{version: strings.TrimSpace(strings.TrimPrefix(first, "doc")), size: l.size}, nil
}

func (l *loader) count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads[name]
}

// hasRead counts the loads of a name that have read their file.
func (l *loader) hasRead(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.read[name]
}

// clock is the clock of the cache, which the tests move.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// withDocument is a policy that names a document.
type withDocument struct {
	*policy
	path string
}

func (p withDocument) DocumentPath() string { return p.path }

// documented gives a tested server a cache over a directory of its own,
// whose instances name the document of their configuration. It returns the
// directory and the clock of the cache.
func documented(t *testing.T, ts *tested, l *loader, limit int64) (string, *clock) {
	t.Helper()
	files := t.TempDir()
	c := &clock{t: time.Now()}
	ts.documents = newDocuments(l, files, limit, c.now, ts.event)
	ts.configs.configure = func(d *policylog.Document) (Instance, error) {
		var config struct {
			Document string `json:"document"`
		}
		if err := json.Unmarshal(d.Config, &config); err != nil {
			return nil, err
		}
		return withDocument{ts.policy, config.Document}, nil
	}
	return files, c
}

// configFor is the document of an instance whose configuration names this
// path.
func configFor(path string, edit func(*policylog.Context)) string {
	c := testContext()
	if edit != nil {
		edit(&c)
	}
	config, _ := json.Marshal(map[string]string{"document": path})
	out, err := json.Marshal(policylog.Document{Context: c, Config: config})
	if err != nil {
		panic(err)
	}
	return string(out)
}

func writeFile(t *testing.T, files, name, content string) {
	t.Helper()
	p := filepath.Join(files, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// request sends a request with a body on a new stream and returns the
// answers.
func (ts *tested) request(t *testing.T, doc string) []*procv3.ProcessingResponse {
	t.Helper()
	call := ts.open(t, doc)
	call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// metric returns the value of a gauge with these labels, or the count of
// a histogram.
func metric(t *testing.T, ts *tested, name string, labels map[string]string) float64 {
	t.Helper()
	r := prometheus.NewRegistry()
	ts.register(r, Options{Service: "gwr-test-1-0-0"})
	families, err := r.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			match := true
			for _, l := range m.GetLabel() {
				if want, ok := labels[l.GetName()]; ok && want != l.GetValue() {
					match = false
				}
			}
			if !match {
				continue
			}
			if h := m.GetHistogram(); h != nil {
				return float64(h.GetSampleCount())
			}
			return m.GetGauge().GetValue()
		}
	}
	t.Fatalf("no %s %v", name, labels)
	return 0
}

// within waits until a channel is closed.
func within(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

// cached returns the entry of a path in the cache.
func cached(ts *tested, p string) *docEntry {
	ts.documents.mu.Lock()
	defer ts.documents.mu.Unlock()
	return ts.documents.byPath[p]
}

// eventsOf returns the lines of an event.
func eventsOf(lines []map[string]any, event string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["event"] == event {
			out = append(out, l)
		}
	}
	return out
}

func TestSplitPath(t *testing.T) {
	for _, c := range []struct{ path, dir, name string }{
		{docPath, docDir, "openapi.yaml"},
		{FilesDir + "sales/orders/@0123456789ab/specs/a.yaml", "sales/orders/@0123456789ab", "specs/a.yaml"},
		{FilesDir + "a/@0123456789ab/@x", "a/@0123456789ab", "@x"},
	} {
		dir, name, ok := splitPath(c.path)
		if !ok || dir != c.dir || name != c.name {
			t.Errorf("%s: %q %q %v", c.path, dir, name, ok)
		}
	}
	for _, p := range []string{
		"",
		"billing/@0123456789ab/openapi.yaml",
		"/etc/gwr/other/billing/@0123456789ab/openapi.yaml",
		FilesDir + "@0123456789ab/openapi.yaml",
		FilesDir + "billing/@0123456789AB/openapi.yaml",
		FilesDir + "billing/@0123456789a/openapi.yaml",
		FilesDir + "billing/@0123456789abc/openapi.yaml",
		FilesDir + "billing/@0123456789ab",
		FilesDir + "billing/@0123456789ab/",
		FilesDir + "billing/@0123456789ab/.",
		FilesDir + "billing/@0123456789ab/../x.yaml",
		FilesDir + "billing/@0123456789ab/./x.yaml",
		FilesDir + "billing/@0123456789ab//x.yaml",
		FilesDir + "Billing/@0123456789ab/x.yaml",
		FilesDir + "billing/../@0123456789ab/x.yaml",
		FilesDir + "-billing/@0123456789ab/x.yaml",
		FilesDir + "billing",
		FilesDir + strings.Repeat("a", 64) + "/@0123456789ab/x.yaml",
	} {
		if dir, name, ok := splitPath(p); ok {
			t.Errorf("%q is accepted: %q %q", p, dir, name)
		}
	}
}

// TestOneLoad checks that many requests for a document that is not loaded
// yet wait for one load, and that a configuration with another level loads
// nothing again (acceptance criterion 22).
func TestOneLoad(t *testing.T) {
	ts, lines := logged(t, &policy{check: func(context.Context, *Request) (Outcome, error) { return Outcome{}, nil }})
	l := &loader{gate: make(chan struct{})}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.4.2")
	var calls []*call
	for i := range 10 {
		level := policylog.Info
		if i%2 == 1 {
			level = policylog.Debug
		}
		call := ts.open(t, configFor(docPath, func(c *policylog.Context) { c.LogLevel = level }))
		call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
		call.close()
		calls = append(calls, call)
	}
	time.Sleep(50 * time.Millisecond) // every request waits now
	close(l.gate)
	for _, call := range calls {
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		passed(t, out, []byte("{}"), true, false)
	}
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
	for _, r := range ts.policy.requests() {
		if r.Document != (loaded{version: "1.4.2"}) {
			t.Errorf("the policy got the document %v", r.Document)
		}
	}
	got := lines()
	loads := eventsOf(got, "document_loaded")
	if len(loads) != 1 {
		t.Fatalf("%d lines document_loaded", len(loads))
	}
	data := loads[0]["data"].(map[string]any)
	if loads[0]["level"] != "info" || data["path"] != docPath || data["document"] != "1.4.2" || data["bytes"] != 9.0 {
		t.Errorf("the line %v", loads[0])
	}
	if took, ok := data["ms"].(float64); !ok || took <= 0 { // the gate held the load
		t.Errorf("data.ms is %v", data["ms"])
	}
	for _, line := range eventsOf(got, "policy") {
		if d := line["data"].(map[string]any)["document"]; d != "1.4.2" {
			t.Errorf("data.document is %v", d)
		}
	}
	waited := 0
	for _, line := range eventsOf(got, "policy_step") {
		if line["message"] == "waited for the document" {
			waited++
		}
	}
	if waited != 5 {
		t.Errorf("%d steps for the wait at debug, want 5", waited)
	}
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); n != 1 {
		t.Errorf("gwr_proc_documents{state=loaded} is %v", n)
	}
	if n := metric(t, ts, "gwr_proc_document_load_seconds", nil); n != 1 {
		t.Errorf("gwr_proc_document_load_seconds counted %v", n)
	}
	ts.documents.poll()
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("the poll loaded a document in the cache again: %d loads", n)
	}
}

// TestDocumentFailure checks a document that cannot be loaded: 503 at once
// for 60 seconds, then a new load, which counts no second failure
// (acceptance criterion 22).
func TestDocumentFailure(t *testing.T) {
	ts, lines := logged(t, &policy{})
	l := &loader{}
	files, clock := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "bad")
	doc := configFor(docPath, nil)
	failed := func() float64 { return metric(t, ts, "gwr_proc_documents", map[string]string{"state": "failed"}) }
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "")
	if n := metric(t, ts, "gwr_proc_document_load_seconds", nil); n != 1 {
		t.Errorf("gwr_proc_document_load_seconds counted %v for a failed load", n)
	}

	call := ts.open(t, doc)
	call.send(requestHeaders(false, length(2)...))
	rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "") // at the headers
	clock.add(failurePause - time.Second)
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "")
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads within the pause", n)
	}
	if n := failed(); n != 1 {
		t.Errorf("gwr_proc_documents{state=failed} is %v", n)
	}

	clock.add(time.Second)
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "") // fails again
	if n := l.count("openapi.yaml"); n != 2 {
		t.Errorf("%d loads after the pause", n)
	}
	if n := failed(); n != 1 {
		t.Errorf("gwr_proc_documents{state=failed} is %v after a second failure", n)
	}

	writeFile(t, files, docDir+"/openapi.yaml", "doc 2.0.0")
	clock.add(failurePause)
	passed(t, ts.request(t, doc), []byte("{}"), true, false)
	if n := l.count("openapi.yaml"); n != 3 {
		t.Errorf("%d loads after the second pause", n)
	}
	if f, ok := failed(), metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); f != 0 || ok != 1 {
		t.Errorf("failed %v, loaded %v", f, ok)
	}

	got := lines()
	failures := eventsOf(got, "document_failed")
	if len(failures) != 2 {
		t.Fatalf("%d lines document_failed", len(failures))
	}
	data := failures[0]["data"].(map[string]any)
	if failures[0]["level"] != "error" || failures[0]["message"] != "a reference cannot be resolved" || len(data) != 3 || data["path"] != docPath || data["file"] != "openapi.yaml" || data["line"] != 3.0 {
		t.Errorf("the line %v", failures[0])
	}
	for _, line := range eventsOf(got, "policy")[:4] {
		if line["message"] != documentFailure || line["data"].(map[string]any)["document"] != "0123456789ab" {
			t.Errorf("the line of a request %v", line)
		}
	}
}

// TestFailedRemoval checks that a failed document whose directory is gone
// no longer counts as failed.
func TestFailedRemoval(t *testing.T) {
	ts := newTested(&policy{}, limit)
	files, clock := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "bad")
	rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
	if err := os.RemoveAll(filepath.Join(files, "billing")); err != nil {
		t.Fatal(err)
	}
	clock.add(removalGrace)
	ts.documents.poll()
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "failed"}); n != 0 {
		t.Errorf("gwr_proc_documents{state=failed} is %v", n)
	}
}

// TestDocumentFailureByOnFailure checks the effect of a failed document:
// onFailure: allow and report mode let the request pass.
func TestDocumentFailureByOnFailure(t *testing.T) {
	for _, c := range []struct {
		name   string
		report bool
		edit   func(*policylog.Context)
	}{
		{"allow", false, func(c *policylog.Context) { c.OnFailure = "allow" }},
		{"report", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{report: c.report}, limit)
			files, _ := documented(t, ts, &loader{}, limit)
			writeFile(t, files, docDir+"/openapi.yaml", "bad")
			passed(t, ts.request(t, configFor(docPath, c.edit)), []byte("{}"), true, false)
			if r := ts.recorded(); len(r) != 1 || r[0].verdict.Result != policylog.Failed || r[0].effect != policylog.EffectPassed {
				t.Errorf("records %v", r)
			}
		})
	}
}

// TestDocumentTimeout checks a load that takes longer than the time limit:
// policy_unavailable, and the load goes on.
func TestDocumentTimeout(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{gate: make(chan struct{})}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	doc := configFor(docPath, func(c *policylog.Context) { c.TimeoutMs = 50 })
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "")
	if r := ts.recorded(); r[0].verdict.Message != "the document was not loaded within the time limit" {
		t.Errorf("the message %q", r[0].verdict.Message)
	}
	close(l.gate)
	passed(t, ts.request(t, doc), []byte("{}"), true, false)
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
}

// TestLongReason checks that a reason is cut to maxReason bytes of valid
// UTF-8. A rune of 3 bytes makes the cut fall inside one.
func TestLongReason(t *testing.T) {
	ts, lines := logged(t, &policy{})
	files, _ := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "long")
	rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
	failed := eventsOf(lines(), "document_failed")
	if len(failed) != 1 {
		t.Fatalf("lines %v", failed)
	}
	if m := failed[0]["message"].(string); len(m) <= maxReason-3 || len(m) > maxReason || !utf8.ValidString(m) {
		t.Errorf("a reason of %d bytes", len(m))
	}
	if data := failed[0]["data"].(map[string]any); len(data) != 1 {
		t.Errorf("data %v for an error without a place", data)
	}
}

// TestLoaderPanic checks that a panic of the loader is a failure whose line
// names no value.
func TestLoaderPanic(t *testing.T) {
	ts, lines := logged(t, &policy{})
	files, _ := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "panic "+strings.Repeat("x", 10))
	rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
	failed := eventsOf(lines(), "document_failed")
	if len(failed) != 1 || failed[0]["message"] != "internal error: string" || len(failed[0]["data"].(map[string]any)) != 1 {
		t.Errorf("lines %v", failed)
	}
}

// TestPlace checks file and line in document_failed: each only if the
// loader knows it, and the file cut to maxReason bytes of valid UTF-8.
func TestPlace(t *testing.T) {
	long := strings.Repeat("€", maxReason)
	for _, c := range []struct {
		content    string
		file, line any // nil for none
	}{
		{"bad", "openapi.yaml", 3.0},
		{"bad common.yaml 0", "common.yaml", nil},
		{"bad - 7", nil, 7.0},
		{"no document", nil, nil},
		{"bad " + long + " 3", long[:maxReason-1], 3.0},
	} {
		ts, lines := logged(t, &policy{})
		files, _ := documented(t, ts, &loader{}, limit)
		writeFile(t, files, docDir+"/openapi.yaml", c.content)
		rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
		failed := eventsOf(lines(), "document_failed")
		if len(failed) != 1 {
			t.Fatalf("%.20q: lines %v", c.content, failed)
		}
		data := failed[0]["data"].(map[string]any)
		if data["file"] != c.file || data["line"] != c.line {
			t.Errorf("%.20q: file %.20q, line %v", c.content, data["file"], data["line"])
		}
		for _, name := range []string{"file", "line"} {
			if v, ok := data[name]; ok && v == nil {
				t.Errorf("%.20q: %s without a value", c.content, name)
			}
		}
	}
}

// TestLongVersion checks that the version is cut to maxVersion bytes of
// valid UTF-8, in document_loaded and in the line of a request.
func TestLongVersion(t *testing.T) {
	ts, lines := logged(t, &policy{check: func(context.Context, *Request) (Outcome, error) { return Outcome{}, nil }})
	files, _ := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc "+strings.Repeat("€", maxVersion))
	passed(t, ts.request(t, configFor(docPath, nil)), []byte("{}"), true, false)
	got := lines()
	named := append(eventsOf(got, "document_loaded"), eventsOf(got, "policy")...)
	if len(named) != 2 {
		t.Fatalf("lines %v", got)
	}
	for _, line := range named {
		d, _ := line["data"].(map[string]any)["document"].(string)
		if len(d) <= maxVersion-3 || len(d) > maxVersion || !utf8.ValidString(d) || !strings.HasPrefix(d, "€") {
			t.Errorf("%s: data.document of %d bytes", line["event"], len(d))
		}
	}
}

// TestNoLoader checks an instance that names a document in a service
// without a loader.
func TestNoLoader(t *testing.T) {
	ts := newTested(&policy{}, limit)
	documented(t, ts, nil, limit)
	ts.documents.loader = nil
	rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
	if r := ts.recorded(); r[0].verdict.Message != "the service loads no documents" {
		t.Errorf("the message %q", r[0].verdict.Message)
	}
}

// TestDocumentName checks data.document: info.version from the document,
// the digest for one without a version, in the line of the request and in
// document_loaded.
func TestDocumentName(t *testing.T) {
	for _, c := range []struct{ content, want string }{{"doc 1.4.2", "1.4.2"}, {"doc", "0123456789ab"}} {
		ts, lines := logged(t, &policy{check: func(context.Context, *Request) (Outcome, error) { return Outcome{}, nil }})
		files, _ := documented(t, ts, &loader{}, limit)
		writeFile(t, files, docDir+"/openapi.yaml", c.content)
		ts.request(t, configFor(docPath, nil))
		if d := ts.recorded()[0].verdict.Data.(data).Document; d != c.want {
			t.Errorf("%q: data.document is %q", c.content, d)
		}
		loads := eventsOf(lines(), "document_loaded")
		if len(loads) != 1 || loads[0]["data"].(map[string]any)["document"] != c.want {
			t.Errorf("%q: lines %v", c.content, loads)
		}
	}
}

// TestPreload checks the poll: documents of the type are loaded in
// advance, a failed preload gives no line and is tried again once the files
// of its directory change.
func TestPreload(t *testing.T) {
	ts, lines := logged(t, &policy{})
	l := &loader{}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	writeFile(t, files, docDir+"/common.yaml", "ref: no document")
	writeFile(t, files, "sales/orders/@aaaaaaaaaaaa/openapi.yaml", "bad")
	writeFile(t, files, "@bbbbbbbbbbbb/openapi.yaml", "doc 1.0.0") // no group
	writeFile(t, files, "billing/@cccccccccccc/a.yaml", "is-panic")
	ts.documents.poll()
	ts.documents.poll()
	if n, m, k := l.count("openapi.yaml"), l.count("common.yaml"), metric(t, ts, "gwr_proc_documents", map[string]string{"state": "failed"}); n != 2 || m != 0 || k != 0 {
		t.Errorf("%d loads of openapi.yaml, %d of common.yaml, %v failed", n, m, k)
	}
	writeFile(t, files, "sales/orders/@aaaaaaaaaaaa/openapi.yaml", "doc 2.0.0")
	ts.documents.poll()
	if n, m := l.count("openapi.yaml"), metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); n != 3 || m != 2 {
		t.Errorf("after the poll %d loads, %v loaded", n, m)
	}
	passed(t, ts.request(t, configFor(docPath, nil)), []byte("{}"), true, false)
	passed(t, ts.request(t, configFor(FilesDir+"sales/orders/@aaaaaaaaaaaa/openapi.yaml", nil)), []byte("{}"), true, false)
	if n := l.count("openapi.yaml"); n != 3 {
		t.Errorf("%d loads", n)
	}
	got := lines()
	if n, m := len(eventsOf(got, "document_loaded")), len(eventsOf(got, "document_failed")); n != 2 || m != 0 {
		t.Errorf("%d lines document_loaded, %d document_failed", n, m)
	}
	if n := metric(t, ts, "gwr_proc_document_load_seconds", nil); n != 2 {
		t.Errorf("gwr_proc_document_load_seconds counted %v", n)
	}
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "failed"}); n != 0 {
		t.Errorf("gwr_proc_documents{state=failed} is %v", n)
	}
}

// TestPreloadNamed checks a preload that fails while a request waits for
// it: the request loads the document again.
func TestPreloadNamed(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{gate: make(chan struct{})}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "half")
	polled := make(chan struct{})
	go func() {
		ts.documents.poll()
		close(polled)
	}()
	eventually(t, "the preload reads the file", func() bool { return l.hasRead("openapi.yaml") == 1 })
	call := ts.open(t, configFor(docPath, nil))
	call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
	call.close()
	eventually(t, "the request names the path", func() bool {
		ts.documents.mu.Lock()
		defer ts.documents.mu.Unlock()
		return ts.documents.byPath[docDir+"/openapi.yaml"].named
	})
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0") // the agent is done
	close(l.gate)
	within(t, "the poll", polled)
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
	if n := l.count("openapi.yaml"); n != 2 {
		t.Errorf("%d loads", n)
	}
}

// TestRemoval checks that a document whose directory is gone stays while a
// request uses it and removalGrace after (acceptance criterion 23).
func TestRemoval(t *testing.T) {
	release := make(chan struct{})
	ts := newTested(&policy{check: func(context.Context, *Request) (Outcome, error) {
		<-release
		return Outcome{}, nil
	}}, limit)
	l := &loader{}
	files, clock := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	ts.documents.poll()
	doc := configFor(docPath, func(c *policylog.Context) { c.TimeoutMs = 50 })
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "") // the check outlives its answer
	if err := os.RemoveAll(filepath.Join(files, "billing")); err != nil {
		t.Fatal(err)
	}
	clock.add(time.Hour)
	ts.documents.poll()
	if metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}) != 1 {
		t.Fatal("a document in use was dropped")
	}
	close(release)
	checked := make(chan struct{})
	go func() {
		ts.running.Wait()
		close(checked)
	}()
	within(t, "the end of the check", checked)
	clock.add(removalGrace - time.Second)
	ts.documents.poll()
	passed(t, ts.request(t, configFor(docPath, nil)), []byte("{}"), true, false) // a request on the old route
	clock.add(removalGrace - time.Second)
	ts.documents.poll()
	if metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}) != 1 {
		t.Fatal("the document was dropped within the grace time")
	}
	clock.add(time.Second)
	ts.documents.poll()
	if metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}) != 0 {
		t.Error("the document was not dropped")
	}
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
}

// TestRemovalAfterSlowPreload checks that the removal uses a fresh walk: a
// document whose directory appeared during a slow preload stays loaded.
func TestRemovalAfterSlowPreload(t *testing.T) {
	ts := newTested(&policy{}, limit)
	slow := make(chan struct{})
	l := &loader{gates: map[string]chan struct{}{"slow.yaml": slow}}
	files, clock := documented(t, ts, l, limit)
	writeFile(t, files, "slow/@aaaaaaaaaaaa/slow.yaml", "doc 1.0.0")
	polled := make(chan struct{})
	go func() {
		ts.documents.poll()
		close(polled)
	}()
	eventually(t, "the preload reads its file", func() bool { return l.hasRead("slow.yaml") == 1 })
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0") // after the walk
	passed(t, ts.request(t, configFor(docPath, nil)), []byte("{}"), true, false)
	clock.add(removalGrace + time.Second)
	close(slow)
	within(t, "the poll", polled)
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); n != 2 {
		t.Errorf("%v loaded after the slow preload", n)
	}
	ts.documents.poll()
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
}

// TestUnreadableFiles checks that a poll that cannot read the files removes
// nothing, so that no document needs a new load once it can read them.
func TestUnreadableFiles(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{}
	files, clock := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	ts.documents.poll()
	moved := files + ".moved"
	if err := os.Rename(files, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files, []byte("x"), 0o644); err != nil { // no directory: ReadDir fails
		t.Fatal(err)
	}
	clock.add(time.Hour)
	ts.documents.poll()
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); n != 1 {
		t.Errorf("%v loaded after a poll that could not read the files", n)
	}
	if err := os.Remove(files); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, files); err != nil {
		t.Fatal(err)
	}
	ts.documents.poll()
	if n := l.count("openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
}

// TestTemporaryFile checks a preload that caught the temporary file of the
// agent before its rename (spec 004): the copy goes once it is unused.
// TestMissingFile checks that a failed document whose file does not exist
// keeps its pause while its directory stays.
func TestMissingFile(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{}
	files, clock := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/other.yaml", "ref")
	doc := configFor(docPath, nil)
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "")
	loads := l.count("openapi.yaml")
	clock.add(removalGrace)
	ts.documents.poll()
	if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "failed"}); n != 1 {
		t.Errorf("gwr_proc_documents{state=failed} is %v after a poll", n)
	}
	clock.add(time.Second)
	rejected(t, ts.request(t, doc), 503, "policy_unavailable", "")
	if n := l.count("openapi.yaml"); n != loads {
		t.Errorf("%d loads within the pause, %d before", n, loads)
	}
}

func TestUnder(t *testing.T) {
	for _, c := range []struct {
		dir   string
		blind []string
		want  bool
	}{
		{"billing/@0123456789ab", nil, false},
		{"billing/@0123456789ab", []string{""}, true},
		{"billing/@0123456789ab", []string{"billing"}, true},
		{"billing/@0123456789ab", []string{"billing/@0123456789ab"}, true},
		{"billing2/@0123456789ab", []string{"billing"}, false},
		{"billing", []string{"billing/@0123456789ab"}, false},
	} {
		blind := map[string]bool{}
		for _, b := range c.blind {
			blind[b] = true
		}
		if got := under(c.dir, blind); got != c.want {
			t.Errorf("under(%q, %q) is %v", c.dir, c.blind, got)
		}
	}
}

// TestRestrictedErrors checks that an error of the restricted directory
// names the whole path, not the component that failed.
func TestRestrictedErrors(t *testing.T) {
	ts := newTested(&policy{}, limit)
	files, _ := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/a/b/openapi.yaml", "doc 1.0.0")
	r, err := ts.documents.open(docDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	for _, name := range []string{"a/b/missing.yaml", "a/missing/openapi.yaml", "a/b/openapi.yaml/x"} {
		_, err := fs.ReadFile(r, name)
		var p *fs.PathError
		if !errors.As(err, &p) || p.Op != "open" || p.Path != name {
			t.Errorf("%s: %#v", name, err)
		}
	}
}

func TestTemporaryFile(t *testing.T) {
	ts := newTested(&policy{}, limit)
	files, clock := documented(t, ts, &loader{size: 100}, limit)
	writeFile(t, files, docDir+"/.openapi.yaml.tmp", "doc 1.0.0")
	ts.documents.poll()
	if err := os.Rename(filepath.Join(files, docDir, ".openapi.yaml.tmp"), filepath.Join(files, docDir, "openapi.yaml")); err != nil {
		t.Fatal(err)
	}
	ts.documents.poll()
	clock.add(removalGrace)
	ts.documents.poll()
	ds := ts.documents
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if paths := slices.Collect(maps.Keys(ds.byPath)); len(paths) != 1 || paths[0] != docDir+"/openapi.yaml" || ds.loaded != 1 || ds.sum != 100 {
		t.Errorf("cache %v, %d loaded, sum %d", paths, ds.loaded, ds.sum)
	}
}

// TestRemovalOfARunningLoad checks a load whose directory went while it
// ran: it stays until it has ended, so that the counts stay right.
func TestRemovalOfARunningLoad(t *testing.T) {
	for _, content := range []string{"doc 1.0.0", "bad"} {
		ts := newTested(&policy{}, limit)
		l := &loader{gate: make(chan struct{}), size: 100}
		files, clock := documented(t, ts, l, limit)
		writeFile(t, files, docDir+"/openapi.yaml", content)
		rejected(t, ts.request(t, configFor(docPath, func(c *policylog.Context) { c.TimeoutMs = 20 })), 503, "policy_unavailable", "")
		eventually(t, "the load reads the file", func() bool { return l.hasRead("openapi.yaml") == 1 })
		d := cached(ts, docDir+"/openapi.yaml")
		if err := os.RemoveAll(filepath.Join(files, "billing")); err != nil {
			t.Fatal(err)
		}
		clock.add(time.Hour)
		ts.documents.poll()
		close(l.gate)
		within(t, "the end of the load", d.done)
		clock.add(removalGrace)
		ts.documents.poll()
		ds := ts.documents
		ds.mu.Lock()
		if ds.loaded != 0 || ds.failed != 0 || ds.sum != 0 || len(ds.byPath) != 0 {
			t.Errorf("%q: %d loaded, %d failed, sum %d, %d in the cache", content, ds.loaded, ds.failed, ds.sum, len(ds.byPath))
		}
		ds.mu.Unlock()
	}
}

// TestRestricted checks that a loader reads nothing outside the document's
// @<digest> directory (acceptance criterion 23).
func TestRestricted(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside, "secret.yaml", "doc 9.9.9")
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, files string)
		path  string
	}{
		{"a reference out of the directory", func(t *testing.T, files string) {
			writeFile(t, files, "billing/common.yaml", "doc")
			writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0\nref:../common.yaml")
		}, docPath},
		{"a link to a file", func(t *testing.T, files string) {
			writeFile(t, files, docDir+"/other.yaml", "doc")
			if err := os.Symlink(filepath.Join(outside, "secret.yaml"), filepath.Join(files, docDir, "openapi.yaml")); err != nil {
				t.Fatal(err)
			}
		}, docPath},
		{"a link to a directory", func(t *testing.T, files string) {
			writeFile(t, files, docDir+"/other.yaml", "doc")
			if err := os.Symlink(outside, filepath.Join(files, docDir, "specs")); err != nil {
				t.Fatal(err)
			}
		}, FilesDir + docDir + "/specs/secret.yaml"},
		{"a link as the group", func(t *testing.T, files string) {
			writeFile(t, outside, "@0123456789ab/openapi.yaml", "doc 1.0.0")
			if err := os.Symlink(outside, filepath.Join(files, "billing")); err != nil {
				t.Fatal(err)
			}
		}, docPath},
		// os.Root follows a link that stays inside it, so only the library
		// refuses these.
		{"a link to a file in the directory", func(t *testing.T, files string) {
			writeFile(t, files, docDir+"/other.yaml", "doc")
			if err := os.Symlink("other.yaml", filepath.Join(files, docDir, "openapi.yaml")); err != nil {
				t.Fatal(err)
			}
		}, docPath},
		{"a link to a directory in the directory", func(t *testing.T, files string) {
			writeFile(t, files, docDir+"/real/openapi.yaml", "doc")
			if err := os.Symlink("real", filepath.Join(files, docDir, "specs")); err != nil {
				t.Fatal(err)
			}
		}, FilesDir + docDir + "/specs/openapi.yaml"},
		{"a group that links to another group", func(t *testing.T, files string) {
			writeFile(t, files, "sales/@0123456789ab/openapi.yaml", "doc")
			if err := os.Symlink("sales", filepath.Join(files, "billing")); err != nil {
				t.Fatal(err)
			}
		}, docPath},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			files, _ := documented(t, ts, &loader{}, limit)
			c.setup(t, files)
			rejected(t, ts.request(t, configFor(c.path, nil)), 503, "policy_unavailable", "")
		})
	}
	for _, report := range []bool{false, true} {
		t.Run(fmt.Sprintf("a path of another form, report %v", report), func(t *testing.T) {
			ts := newTested(&policy{report: report}, limit)
			l := &loader{}
			documented(t, ts, l, limit)
			rejected(t, ts.request(t, configFor(FilesDir+"billing/@0123456789ab/../../etc/passwd", nil)), 503, "policy_unavailable", "")
			r := ts.recorded()[0]
			if r.config.instance != nil || !strings.HasPrefix(r.verdict.Message, "the path of the document has another form") || r.effect != policylog.EffectDenied || len(l.loads) != 0 {
				t.Errorf("record %v %s, loads %v", r.verdict, r.effect, l.loads)
			}
		})
	}
}

// TestNestedPath checks a document and a reference below directories of
// their own inside @<digest>.
func TestNestedPath(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/specs/v1/openapi.yaml", "doc 1.0.0\nref:common/schemas/a.yaml")
	writeFile(t, files, docDir+"/common/schemas/a.yaml", "ref")
	passed(t, ts.request(t, configFor(FilesDir+docDir+"/specs/v1/openapi.yaml", nil)), []byte("{}"), true, false)
	ts.documents.poll()
	if n := l.count("specs/v1/openapi.yaml"); n != 1 {
		t.Errorf("%d loads", n)
	}
}

// TestMemoryWarning checks the warning once the documents take more than a
// quarter of the limit, and again after the sum fell to a quarter or less
// (acceptance criterion 24).
func TestMemoryWarning(t *testing.T) {
	ts, lines := logged(t, &policy{})
	files, clock := documented(t, ts, &loader{size: 50}, 400) // warns above 100 bytes
	for _, dir := range []string{"a/@aaaaaaaaaaaa", "b/@bbbbbbbbbbbb", "c/@cccccccccccc"} {
		writeFile(t, files, dir+"/openapi.yaml", "doc 1.0.0") // 50, 100, 150 bytes
		ts.documents.poll()
	}
	if err := os.RemoveAll(filepath.Join(files, "c")); err != nil {
		t.Fatal(err)
	}
	clock.add(time.Hour)
	ts.documents.poll() // 100 bytes
	ts.documents.mu.Lock()
	_, kept := ts.documents.dirs["c/@cccccccccccc"]
	ts.documents.mu.Unlock()
	if kept {
		t.Error("the poll keeps a directory that is gone")
	}
	writeFile(t, files, "d/@dddddddddddd/openapi.yaml", "doc 1.0.0")
	ts.documents.poll() // 150 bytes
	var levels []string
	for _, l := range eventsOf(lines(), "document_loaded") {
		levels = append(levels, l["level"].(string))
	}
	if got := strings.Join(levels, " "); got != "info info warning warning" {
		t.Errorf("levels %s", got)
	}
}

// TestStopDuringPreload checks that a stop ends the preloads of a directory
// after the load that runs.
func TestStopDuringPreload(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{gate: make(chan struct{})}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/a.yaml", "doc 1.0.0")
	writeFile(t, files, docDir+"/b.yaml", "doc 1.0.0")
	polled := make(chan struct{})
	go func() {
		ts.documents.poll()
		close(polled)
	}()
	eventually(t, "the preload of a.yaml reads it", func() bool { return l.hasRead("a.yaml") == 1 })
	ts.documents.close()
	close(l.gate)
	within(t, "the end of the poll", polled)
	if n := l.count("b.yaml"); n != 0 {
		t.Errorf("%d loads of b.yaml after the stop", n)
	}
}

// TestLineBeforeTheAnswer checks that the line of a load is written before
// the requests that waited for it get their answers.
func TestLineBeforeTheAnswer(t *testing.T) {
	for _, c := range []struct{ content, event string }{{"doc 1.0.0", "document_loaded"}, {"bad", "document_failed"}} {
		ts, lines := logged(t, &policy{})
		files, _ := documented(t, ts, &loader{}, limit)
		event := ts.documents.event
		ts.documents.event = func(level policylog.Level, name, message string, data any) {
			time.Sleep(20 * time.Millisecond) // a slow line
			event(level, name, message, data)
		}
		writeFile(t, files, docDir+"/openapi.yaml", c.content)
		ts.request(t, configFor(docPath, nil))
		if n := len(eventsOf(lines(), c.event)); n != 1 {
			t.Errorf("%d lines %s at the answer", n, c.event)
		}
	}
}

// TestLoadAtTheHeaders checks that the load starts when the headers arrive,
// so that it runs during the upload.
func TestLoadAtTheHeaders(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	call := ts.open(t, configFor(docPath, nil))
	call.send(requestHeaders(false, length(2)...))
	eventually(t, "the load before the body", func() bool { return l.count("openapi.yaml") == 1 })
	call.send(requestBody([]byte("{}"), true))
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
}

// TestDocumentTimeLimit checks that the wait for the document and the check
// share the time limit of the request: 300 ms of wait and 200 ms of check
// pass 400 ms.
func TestDocumentTimeLimit(t *testing.T) {
	ts := newTested(&policy{check: func(context.Context, *Request) (Outcome, error) {
		time.Sleep(200 * time.Millisecond) // ignores ctx, as kin-openapi does
		return Outcome{}, nil
	}}, limit)
	l := &loader{gate: make(chan struct{})}
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	time.AfterFunc(300*time.Millisecond, func() { close(l.gate) })
	rejected(t, ts.request(t, configFor(docPath, func(c *policylog.Context) { c.TimeoutMs = 400 })), 503, "policy_unavailable", "")
	if r := ts.recorded(); r[0].verdict.Message != "the check took longer than the time limit" {
		t.Errorf("the message %q", r[0].verdict.Message)
	}
}

// TestEndedWhileLoading checks a stream that Envoy ends while it waits for
// its document: no line and no count (spec 010, Logs and metrics).
func TestEndedWhileLoading(t *testing.T) {
	ts := newTested(&policy{}, limit)
	l := &loader{gate: make(chan struct{})}
	t.Cleanup(func() { close(l.gate) })
	files, _ := documented(t, ts, l, limit)
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	call := ts.open(t, configFor(docPath, func(c *policylog.Context) { c.TimeoutMs = 5000 }))
	call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
	eventually(t, "the body is read", func() bool { return len(call.stream.in) == 0 && l.hasRead("openapi.yaml") == 1 })
	time.Sleep(20 * time.Millisecond) // the request waits for its document
	call.cancel()
	if _, err := call.wait(); err == nil {
		t.Error("the stream ended without an error")
	}
	if r := ts.recorded(); len(r) != 0 {
		t.Errorf("records %v", r)
	}
}

// TestPollLoop checks that a service with a loader polls until it stops.
func TestPollLoop(t *testing.T) {
	old := pollEvery
	pollEvery = 10 * time.Millisecond
	t.Cleanup(func() { pollEvery = old })
	files := t.TempDir()
	out := &output{}
	s, err := NewService(Options{Service: "gwr-test-1-0-0", MemoryLimit: limit, Log: out, Loader: &loader{}, Files: files}, func(*policylog.Document) (Instance, error) { return &policy{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	deadline := time.Now().Add(5 * time.Second)
	for metricOf(s.s) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the document was not loaded in advance")
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Stop()
	time.Sleep(20 * time.Millisecond) // a poll that was running ends
	writeFile(t, files, "billing/@aaaaaaaaaaaa/openapi.yaml", "doc 1.0.0")
	time.Sleep(100 * time.Millisecond)
	if n := metricOf(s.s); n != 1 {
		t.Errorf("the poll goes on after the stop: %d documents", n)
	}
}

func metricOf(s *server) int {
	s.documents.mu.Lock()
	defer s.documents.mu.Unlock()
	return s.documents.loaded
}
