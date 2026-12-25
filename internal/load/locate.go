package load

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Where tells what a changed path names (spec 001, Scope and context,
// --changed-files).
type Where int

const (
	// Outside is a path that lies below no input.
	Outside Where = iota
	// Skipped is a path below an input through a name that starts with
	// ".", which the walk skips, so no file there is read.
	Skipped
	// Regular is a regular file; File is its file of the inventory, if the
	// inventory holds it.
	Regular
	// Missing is a path that names nothing, also in another letter case or
	// below a directory that cannot be listed; Inputs are the inputs a
	// file there would belong to.
	Missing
	// Directory is a directory; Inputs are the inputs it lies in and those
	// that lie in it.
	Directory
	// Special is a symbolic link, a path through one, or a file that is
	// not regular, such as a FIFO.
	Special
)

// Located is what a changed path names.
type Located struct {
	Where  Where
	File   *File
	Inputs []*Input
	// Abs is the path, absolute and lexically cleaned. Below an input it
	// is written from the directory of that input as the walk reads it,
	// so that it compares with the paths that resources name.
	Abs string
}

// Locate finds what abs names, the absolute and lexically cleaned path of
// a line of --changed-files; dir is true if the line ends with "/", which
// only a directory may. The input a path lies in is found by the path as
// written and with its links resolved, up to the directory of the input;
// below it, each segment must equal what its directory lists, and links
// are not followed (spec 001, --changed-files, Matching).
func (r *Result) Locate(abs string, dir bool) Located {
	t := r.tree
	real := existingReal(abs)
	var from *area
	var rel string
	for i := range t.areas {
		a := &t.areas[i]
		x, ok := below(a.abs, abs)
		if !ok {
			x, ok = below(a.real, real)
		}
		if ok && (from == nil || len(a.abs) > len(from.abs)) {
			from, rel = a, x
		}
	}
	inner := t.within(abs, real)
	if from == nil {
		if info, err := os.Stat(abs); err == nil && info.IsDir() && len(inner) > 0 {
			return Located{Where: Directory, Inputs: inner, Abs: abs}
		}
		return Located{Where: Outside, Abs: abs}
	}
	abs = from.abs
	if rel != "" {
		abs = filepath.Join(from.abs, filepath.FromSlash(rel))
	}
	segs := segments(rel)
	if slices.ContainsFunc(segs, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		return Located{Where: Skipped, Abs: abs}
	}
	w, _ := t.walk(from.abs, segs, lenient)
	switch {
	case w.missing || dir && !w.mode.IsDir() && w.link < 0:
		return Located{Where: Missing, Inputs: t.owners(*from, rel, nil), Abs: abs}
	case w.link >= 0 || !w.mode.IsDir() && !w.mode.IsRegular():
		return Located{Where: Special, Abs: abs}
	case w.mode.IsDir():
		ins := t.owners(*from, rel, nil)
		for _, in := range inner {
			if !slices.Contains(ins, in) {
				ins = append(ins, in)
			}
		}
		return Located{Where: Directory, Inputs: ins, Abs: abs}
	}
	return Located{Where: Regular, File: t.key(abs), Abs: abs}
}

// within returns the inputs whose directory lies below p, lexically or
// with links resolved, not at p itself.
func (t *tree) within(p, real string) []*Input {
	var out []*Input
	for _, a := range t.areas {
		rel, ok := below(p, a.abs)
		if !ok || rel == "" {
			rel, ok = below(real, a.real)
		}
		if ok && rel != "" && !slices.Contains(out, a.in) {
			out = append(out, a.in)
		}
	}
	return out
}

// existingReal resolves the links in the part of p that exists.
func existingReal(p string) string {
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}
