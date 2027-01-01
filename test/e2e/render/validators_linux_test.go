package render_test

import (
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// watcher reports through inotify what happens to the files and directories
// that a test watches: which are opened, read and closed. A test that waits
// for an event learns that the service has done something, whatever the
// speed of the machine.
type watcher struct {
	t     *testing.T
	file  *os.File
	mu    sync.Mutex
	paths map[int32]string // the watched path of each watch descriptor
	got   []event
	done  chan struct{}
	own   string // a directory of the watcher for upToNow
	n     int    // the files that upToNow has created
}

// event is one event of inotify: the path that it concerns, the watched
// path joined with the name of an entry if the event names one, and its mask.
type event struct {
	path string
	mask uint32
}

// isDir says that the event concerns a directory.
func (e event) isDir() bool { return e.mask&syscall.IN_ISDIR != 0 }

// watch returns a watcher that watches nothing yet.
func watch(t *testing.T) *watcher {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	w := &watcher{t: t, file: os.NewFile(uintptr(fd), "inotify"), paths: map[int32]string{}, done: make(chan struct{})}
	go w.read()
	t.Cleanup(func() {
		w.file.Close()
		<-w.done
	})
	return w
}

// read collects the events until the watcher is closed.
func (w *watcher) read() {
	defer close(w.done)
	buf := make([]byte, 64<<10)
	for {
		n, err := w.file.Read(buf)
		if err != nil {
			return
		}
		for rest := buf[:n]; len(rest) >= syscall.SizeofInotifyEvent; {
			wd := int32(binary.NativeEndian.Uint32(rest[0:]))
			mask := binary.NativeEndian.Uint32(rest[4:])
			size := int(binary.NativeEndian.Uint32(rest[12:]))
			name := strings.TrimRight(string(rest[syscall.SizeofInotifyEvent:syscall.SizeofInotifyEvent+size]), "\x00")
			rest = rest[syscall.SizeofInotifyEvent+size:]
			w.mu.Lock()
			path := w.paths[wd]
			if name != "" {
				path = filepath.Join(path, name)
			}
			w.got = append(w.got, event{path, mask})
			w.mu.Unlock()
		}
	}
}

// add watches a file or a directory for the events of mask.
func (w *watcher) add(path string, mask uint32) {
	w.t.Helper()
	wd, err := syscall.InotifyAddWatch(int(w.file.Fd()), path, mask)
	if err != nil {
		w.t.Fatalf("watch %s: %v", path, err)
	}
	w.mu.Lock()
	w.paths[int32(wd)] = path
	w.mu.Unlock()
}

// tree watches a directory and every directory below it.
func (w *watcher) tree(dir string, mask uint32) {
	w.t.Helper()
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			w.add(path, mask)
		}
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
}

// mark returns how many events have come so far.
func (w *watcher) mark() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.got)
}

// since returns the events that came after a mark. It fails the test if the
// kernel has lost events.
func (w *watcher) since(mark int) []event {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	out := append([]event(nil), w.got[mark:]...)
	for _, e := range out {
		if e.mask&syscall.IN_Q_OVERFLOW != 0 {
			w.t.Fatal("inotify lost events")
		}
	}
	return out
}

// await waits up to 20 seconds for an event after a mark that matches, and
// returns it.
func (w *watcher) await(what string, mark int, match func(event) bool) event {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		for _, e := range w.since(mark) {
			if match(e) {
				return e
			}
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no event within 20 seconds: %s", what)
		}
	}
}

// upToNow returns the events after a mark, with every event that happened
// before the call. It creates a file in a directory of its own and waits for
// that event: the kernel queues the events of a watcher in the order they
// happen. The events of its own directory are left out.
func (w *watcher) upToNow(mark int) []event {
	w.t.Helper()
	if w.own == "" {
		w.own = w.t.TempDir()
		w.add(w.own, syscall.IN_CREATE)
	}
	w.n++
	name := filepath.Join(w.own, strconv.Itoa(w.n))
	if err := os.WriteFile(name, nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.await("the events up to now", mark, func(e event) bool { return e.path == name })
	return slices.DeleteFunc(w.since(mark), func(e event) bool { return filepath.Dir(e.path) == w.own })
}

// TestWatcher checks the watcher on its own: it sees a file opened in a
// subdirectory, at once with upToNow, and a directory read and closed, and
// nothing that happens outside what it watches.
func TestWatcher(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sub/a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := watch(t)
	w.tree(filepath.Join(dir, "sub"), syscall.IN_OPEN|syscall.IN_CLOSE_NOWRITE)
	mark := w.mark()
	if _, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(dir, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}
	isOpen := func(e event) bool { return e.path == filepath.Join(dir, "sub", "a.txt") && e.mask&syscall.IN_OPEN != 0 }
	if !slices.ContainsFunc(w.upToNow(mark), isOpen) {
		t.Error("upToNow does not hold the open of a.txt")
	}
	opened := w.await("a.txt opened", mark, isOpen)
	if opened.isDir() {
		t.Errorf("%+v names a directory", opened)
	}
	if _, err := os.ReadDir(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	closed := w.await("sub read", mark, func(e event) bool { return e.mask&syscall.IN_CLOSE_NOWRITE != 0 && e.isDir() })
	if closed.path != filepath.Join(dir, "sub") {
		t.Errorf("the directory read is %s", closed.path)
	}
	for _, e := range w.since(mark) {
		if strings.HasSuffix(e.path, "b.txt") {
			t.Errorf("an event outside the watched tree: %+v", e)
		}
	}
}
