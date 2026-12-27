//go:build unix

package extproc

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestNamedPipe checks that a named pipe fails the load at once: opening
// one for reading would wait for a writer (acceptance criterion 23).
func TestNamedPipe(t *testing.T) {
	ts := newTested(&policy{}, limit)
	files, _ := documented(t, ts, &loader{}, limit)
	writeFile(t, files, docDir+"/other.yaml", "doc")
	if err := syscall.Mkfifo(filepath.Join(files, docDir, "openapi.yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ts.documents.poll() // the preload asks the loader about the pipe
		d := ts.documents.use(docDir+"/openapi.yaml", docDir, "openapi.yaml")
		<-d.done
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the load waits for the pipe")
	}
	rejected(t, ts.request(t, configFor(docPath, nil)), 503, "policy_unavailable", "")
}
