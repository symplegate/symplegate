package extproc

import (
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// TestConfigs checks the cache of documents: the policy reads each document
// once, also if several requests bring it at the same time, and the cache
// keeps only the most recently used.
func TestConfigs(t *testing.T) {
	var calls atomic.Int32
	configure := func(*policylog.Document) (Instance, error) {
		calls.Add(1)
		return &policy{}, nil
	}
	a, b := document(nil), document(func(c *policylog.Context) { c.TimeoutMs = 400 })

	cs := newConfigs(configure, 2, noLog)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if cs.get(a) == nil {
				t.Error("no config")
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("the policy read the document %d times", calls.Load())
	}
	if cs.get(b).timeout.Milliseconds() != 400 || calls.Load() != 2 {
		t.Errorf("a second document: %d calls", calls.Load())
	}

	calls.Store(0)
	cs = newConfigs(configure, 1, noLog)
	for _, doc := range []string{a, b, a, a} {
		cs.get(doc)
	}
	if calls.Load() != 3 {
		t.Errorf("with room for one document the policy read %d times, want 3", calls.Load())
	}
}

// TestServerKeepsDocuments checks that the server keeps the documents: three
// streams with the same document configure the policy once.
func TestServerKeepsDocuments(t *testing.T) {
	ts := newTested(&policy{}, limit)
	var calls atomic.Int32
	configure := ts.configs.configure
	ts.configs.configure = func(d *policylog.Document) (Instance, error) {
		calls.Add(1)
		return configure(d)
	}
	for range 3 {
		call := ts.open(t, document(nil))
		call.send(requestHeaders(true))
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the policy read the document %d times", n)
	}
}

// TestOneDocument checks that a stream with two values of x-gwr-config ends
// with an error: the library cannot know which one Envoy meant.
func TestOneDocument(t *testing.T) {
	ts := newTested(&policy{}, limit)
	call := ts.openWith(t, metadata.Pairs(configKey, document(nil), configKey, document(nil)))
	call.send(requestHeaders(true))
	if out, err := call.wait(); status.Code(err) != codes.InvalidArgument || len(out) != 0 {
		t.Errorf("%v, %v", err, out)
	}
}
