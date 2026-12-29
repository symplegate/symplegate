// Package outdir writes new files into a directory, and removes them again
// if the command cannot finish (spec 003, Command; spec 014, Where the files
// go).
package outdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Dir is a directory into which a command writes.
type Dir struct {
	path string   // without "." and ".."
	name string   // the path in messages
	made []string // what this Dir created, in this order
}

// Check returns the directory that an option names, or an error if it can
// not be written to: it must not exist or be empty. It creates nothing. "."
// and ".." are resolved in the text, here as in Write, so that a missing
// directory in front of ".." does not hide what the path leads to.
func Check(option, path string) (*Dir, error) {
	d := &Dir{path: filepath.Clean(path), name: filepath.Clean(path)}
	entries, err := os.ReadDir(d.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// The first segment that exists can be a link without a target.
		p := d.path
		for ; p != filepath.Dir(p); p = filepath.Dir(p) {
			if _, err := os.Lstat(p); err == nil {
				break
			}
		}
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("cannot write %s %s: the target of the link does not exist", option, path)
		}
	case err != nil:
		return nil, fmt.Errorf("cannot write %s %s: %w", option, path, reason(err))
	case len(entries) > 0:
		return nil, fmt.Errorf("cannot write %s %s: the directory is not empty", option, path)
	}
	return d, nil
}

// Existing returns a directory that may exist and hold files. Write adds to
// them and replaces none. Its messages write the directory as name.
func Existing(path, name string) *Dir { return &Dir{path: filepath.Clean(path), name: name} }

// Within reports whether a path is a directory or lies below it. Neither has
// to exist. Links are resolved, and names that differ only in the letter
// case count as the same, because some file systems do not tell them apart.
func Within(path, dir string) bool {
	path, dir = resolved(path), resolved(dir)
	at, err := os.Stat(dir)
	for p := path; ; p = filepath.Dir(p) {
		if strings.EqualFold(p, dir) {
			return true
		}
		// One directory can have several names, e.g. composed and decomposed.
		if err == nil {
			if x, err := os.Stat(p); err == nil && os.SameFile(x, at) {
				return true
			}
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// resolved returns an absolute path with the links resolved in the part of
// it that exists.
func resolved(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	rest := ""
	for p := abs; ; p = filepath.Dir(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		if p == filepath.Dir(p) {
			return abs
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// Write creates a file below the directory, and the directories that it
// needs. name has "/" between its segments on every system.
func (d *Dir) Write(name string, data []byte) error {
	if err := d.create(filepath.Join(d.path, filepath.FromSlash(name)), data); err != nil {
		return fmt.Errorf("cannot write %s: %w", filepath.ToSlash(filepath.Join(d.name, name)), reason(err))
	}
	return nil
}

func (d *Dir) create(target string, data []byte) error {
	if err := d.mkdir(filepath.Dir(target)); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	d.made = append(d.made, target)
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func (d *Dir) mkdir(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := d.mkdir(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		// Another run can have created it since: then it is not of this Dir.
		if info, e := os.Stat(dir); e == nil && info.IsDir() {
			return nil
		}
		return err
	}
	d.made = append(d.made, dir)
	return nil
}

// Undo removes every file and directory that this Dir created, and nothing
// else: a directory that holds something of somebody else stays.
func (d *Dir) Undo() {
	for i := len(d.made) - 1; i >= 0; i-- {
		os.Remove(d.made[i])
	}
	d.made = nil
}

// reason returns what the system says without the path, which the line names
// as the option writes it.
func reason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}
