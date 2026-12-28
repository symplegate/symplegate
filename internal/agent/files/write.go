// Package files writes what Envoy and the validators read (spec 004, Applying
// a bundle).
package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// temporary is the name of a file that is being written. The agent writes one
// file at a time, so a crash leaves at most one in a directory, which the next
// write there replaces.
const temporary = ".gwr-tmp"

// The modes of files that hold credentials: Envoy reads them as a member of the
// group of the agent, and nobody else does (spec 004, Security).
const (
	Mode    fs.FileMode = 0o640
	DirMode fs.FileMode = 0o750
)

// MakeDir makes a directory with those above it that are missing. The umask takes
// no rights away, or Envoy could not pass.
func MakeDir(dir string) error {
	err := os.Mkdir(dir, DirMode)
	if errors.Is(err, fs.ErrNotExist) {
		if err = MakeDir(filepath.Dir(dir)); err == nil {
			err = os.Mkdir(dir, DirMode)
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Chmod(dir, DirMode)
}

// Write puts a content under a path by a rename in its directory, so that a
// reader finds the old file or the new one, and never a part.
func Write(path string, data []byte, mode fs.FileMode) (err error) {
	name := filepath.Join(filepath.Dir(path), temporary)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(name)
		}
	}()
	// The umask can take rights away, and a file that a crash left has its own.
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
