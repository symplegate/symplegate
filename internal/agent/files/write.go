// Package files writes what the agent leaves on a disk: the files for Envoy and
// the validators, and its own state (spec 004, Applying a bundle, Artifacts and
// state).
package files

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Volume is a directory that only the agent writes to, one file at a time.
type Volume struct {
	Dir string
	// Mode is that of the files, DirMode that of the directories below Dir.
	Mode, DirMode fs.FileMode
	// Space is for tests: the volume is full with so many bytes. 0 leaves that to
	// the disk.
	Space int64
}

// The modes of files that hold credentials: Envoy reads them as a member of the
// group of the agent, and nobody else does (spec 004, Security).
const (
	Mode    fs.FileMode = 0o640
	DirMode fs.FileMode = 0o750
)

// unwritten is how much of a file may wait for the disk. It counts as memory of
// the agent, and a kernel can end a container that is full of it instead of
// writing it (spec 004, Memory).
const unwritten = 4 << 20

// Temporary is the name of the file that is being written, at the top of the
// volume. A crash leaves at most this one, which the next write replaces.
const Temporary = ".tmp"

// Error is what the system says if the volume does not take a file. The text
// has no path.
type Error struct{ Err error }

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func failed(err error) error {
	if p := (*fs.PathError)(nil); errors.As(err, &p) {
		err = p.Err
	}
	if l := (*os.LinkError)(nil); errors.As(err, &l) {
		err = l.Err
	}
	return &Error{err}
}

// Write puts what content writes under a path in the volume by a rename, so
// that a reader finds the old file or the new one, and never a part. An error
// of content comes back as it is; one of the volume is an Error.
func (v Volume) Write(path string, content func(io.Writer) error) (err error) {
	path = filepath.Join(v.Dir, path)
	if err := makeDir(filepath.Dir(path), v.DirMode); err != nil {
		return failed(err)
	}
	name := filepath.Join(v.Dir, Temporary)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, v.Mode)
	if err != nil {
		return failed(err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(name)
		}
	}()
	// The umask can take rights away, and a file that a crash left has its own.
	if err := f.Chmod(v.Mode); err != nil {
		return failed(err)
	}
	w := &writer{f: f, sync: f.Sync}
	if v.Space > 0 {
		w.full, w.left = true, v.Space-used(v.Dir)
	}
	err = content(w)
	if w.err != nil {
		return failed(w.err)
	}
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return failed(err)
	}
	if err := f.Close(); err != nil {
		return failed(err)
	}
	if err := os.Rename(name, path); err != nil {
		return failed(err)
	}
	return nil
}

// Clean removes the file that a crash left behind.
func (v Volume) Clean() error {
	if err := os.Remove(filepath.Join(v.Dir, Temporary)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return failed(err)
	}
	return nil
}

// makeDir makes a directory with those above it that are missing. The umask takes
// no rights away, or Envoy could not pass.
func makeDir(dir string, mode fs.FileMode) error {
	err := os.Mkdir(dir, mode)
	if errors.Is(err, fs.ErrNotExist) {
		if err = makeDir(filepath.Dir(dir), mode); err == nil {
			err = os.Mkdir(dir, mode)
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Chmod(dir, mode)
}

// writer keeps the first error of the file, to tell it from those of whoever
// writes.
type writer struct {
	f    *os.File
	sync func() error
	err  error
	// full says that only the bytes left fit.
	full bool
	left int64
	// waiting is the number of bytes since the last Sync.
	waiting int
}

func (w *writer) Write(p []byte) (n int, err error) {
	for n < len(p) && err == nil {
		var k int
		k, err = w.f.Write(p[n:min(len(p), n+unwritten-w.waiting)])
		n += k
		if w.left -= int64(k); w.full && w.left < 0 {
			err = syscall.ENOSPC
		}
		if w.waiting += k; err == nil && w.waiting == unwritten {
			err, w.waiting = w.sync(), 0
		}
	}
	if w.err == nil {
		w.err = err
	}
	return n, err
}

// used returns the bytes in the files below a directory.
func used(dir string) (sum int64) {
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if info, err := e.Info(); err == nil {
				sum += info.Size()
			}
		}
		return nil
	})
	return sum
}

// Bytes returns a content for Write.
func Bytes(data []byte) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}
}
