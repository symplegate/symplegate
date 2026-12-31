//go:build unix

package extproc

import (
	"errors"
	"os"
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

// TestOpenPipe checks the open of a named pipe that replaced a file after
// Lstat: it returns at once, and the pipe is refused.
func TestOpenPipe(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "openapi.yaml")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan error, 1)
	go func() {
		f, err := openFile(root, "openapi.yaml")
		if f != nil {
			_ = f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegular) {
			t.Errorf("the open gave %v", err)
		}
	case <-time.After(2 * time.Second):
		if w, err := os.OpenFile(pipe, os.O_WRONLY, 0); err == nil { // lets the open return
			_ = w.Close()
		}
		t.Fatal("the open waits for a writer")
	}
}

// TestUnreadableDirectory checks that a poll that cannot read the directory
// of a group, or one inside @<digest>, removes nothing.
func TestUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	for _, c := range []struct {
		name, file, locked string
		loaded             float64
	}{
		{"the files", "openapi.yaml", ".", 2},
		{"a group", "openapi.yaml", "billing", 1},
		{"inside @<digest>", "specs/openapi.yaml", docDir + "/specs", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			l := &loader{}
			files, clock := documented(t, ts, l, limit)
			writeFile(t, files, docDir+"/"+c.file, "doc 1.0.0")
			writeFile(t, files, "orders/@0123456789ab/orders.yaml", "doc 1.0.0")
			ts.documents.poll()
			if err := os.RemoveAll(filepath.Join(files, "orders")); err != nil {
				t.Fatal(err)
			}
			locked := filepath.Join(files, filepath.FromSlash(c.locked))
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
			clock.add(time.Hour)
			ts.documents.poll()
			// The document below the locked directory stays, and so does
			// its directory; the one of the removed group goes, unless the
			// poll could not see that it went.
			if n := metric(t, ts, "gwr_proc_documents", map[string]string{"state": "loaded"}); n != c.loaded {
				t.Errorf("%v loaded after a poll that could not read %s", n, c.locked)
			}
			ts.documents.mu.Lock()
			_, ok := ts.documents.dirs[docDir]
			ts.documents.mu.Unlock()
			if !ok {
				t.Errorf("%s forgotten", docDir)
			}
			if err := os.Chmod(locked, 0o755); err != nil {
				t.Fatal(err)
			}
			ts.documents.poll()
			if n := l.count(c.file); n != 1 {
				t.Errorf("%d loads", n)
			}
		})
	}
}
