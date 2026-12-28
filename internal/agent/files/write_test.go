//go:build unix

package files

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestWrite(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	v := Volume{Dir: filepath.Join(t.TempDir(), "etc", "volume"), Mode: Mode, DirMode: DirMode}
	path := filepath.Join(v.Dir, "a", "b", "c.yaml")
	check := func(want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Errorf("got %q, %v, want %q", data, err, want)
		}
		for name, mode := range map[string]fs.FileMode{path: 0o640, filepath.Dir(path): 0o750, filepath.Join(v.Dir, "a"): 0o750, v.Dir: 0o750, filepath.Dir(v.Dir): 0o750} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s: mode %v, %v, want %v", name, info.Mode(), err, mode)
			}
		}
		if entries, _ := os.ReadDir(v.Dir); len(entries) != 1 {
			t.Errorf("files %v", entries)
		}
	}
	if err := v.Write("a/b/c.yaml", Bytes([]byte("one"))); err != nil {
		t.Fatal(err)
	}
	check("one")

	// A reader keeps the file that it has opened, and what a crash left behind,
	// with rights of its own, is replaced.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := os.WriteFile(filepath.Join(v.Dir, Temporary), []byte("a longer rest"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.Write("a/b/c.yaml", Bytes([]byte("two"))); err != nil {
		t.Fatal(err)
	}
	check("two")
	b := make([]byte, 10)
	if n, _ := reader.Read(b); string(b[:n]) != "one" {
		t.Errorf("the reader has %q", b[:n])
	}
}

// A write that fails leaves the old file and nothing else, and its error tells
// the volume from whoever writes.
func TestWriteFails(t *testing.T) {
	v := Volume{Dir: t.TempDir(), Mode: Mode, DirMode: DirMode}
	if err := v.Write("file", Bytes([]byte("old"))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(v.Dir, "directory", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	for _, c := range []struct {
		name, path string
		content    func(io.Writer) error
		volume     error // nil if the error is that of the content
	}{
		{"the content ends early", "file", func(w io.Writer) error { _, _ = w.Write([]byte("ne")); return stop }, nil},
		{"a directory has the name", "directory", Bytes(nil), syscall.EEXIST},
		{"a file stands where a directory has to be", "file/x/y", Bytes(nil), syscall.ENOTDIR},
		{"the file is closed", "file", func(w io.Writer) error {
			_ = w.(*writer).f.Close()
			_, _ = w.Write([]byte("new"))
			return stop
		}, os.ErrClosed},
	} {
		err := v.Write(c.path, c.content)
		own := (*Error)(nil)
		if c.volume == nil && err != stop || c.volume != nil && (!errors.As(err, &own) || !errors.Is(err, c.volume)) {
			t.Errorf("%s: got %v", c.name, err)
		}
		if own != nil && errors.As(err, new(*fs.PathError)) {
			t.Errorf("%s: %v holds a path", c.name, err)
		}
		if data, err := os.ReadFile(filepath.Join(v.Dir, "file")); string(data) != "old" {
			t.Errorf("%s: the file holds %q, %v", c.name, data, err)
		}
		if entries, _ := os.ReadDir(v.Dir); len(entries) != 2 {
			t.Errorf("%s: files %v", c.name, entries)
		}
	}
}

// A large file goes to the disk in steps, no matter how it is written.
func TestWriteInSteps(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), (2*unwritten+unwritten/2)/16)
	for name, write := range map[string]func(io.Writer) error{
		"in one piece": Bytes(content),
		"in many": func(w io.Writer) error {
			_, err := io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{bytes.NewReader(content)}, make([]byte, 30_000))
			return err
		},
	} {
		f, err := os.Create(filepath.Join(t.TempDir(), "file"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var at []int64
		w := &writer{f: f, sync: func() error {
			info, err := f.Stat()
			at = append(at, info.Size())
			return err
		}}
		if err := write(w); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !slices.Equal(at, []int64{unwritten, 2 * unwritten}) {
			t.Errorf("%s: it waited for the disk at %d", name, at)
		}
		if got, err := os.ReadFile(f.Name()); !bytes.Equal(got, content) {
			t.Errorf("%s: the file has %d bytes, %v", name, len(got), err)
		}
		w.sync = func() error { return syscall.EIO }
		if err := write(w); err != syscall.EIO || w.err != syscall.EIO {
			t.Errorf("%s: got %v and %v", name, err, w.err)
		}
	}
}
