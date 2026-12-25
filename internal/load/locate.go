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
	// ".", which the walk skips, so no file there is read (Dot names).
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
	// Special is a symbolic link, also one whose target does not exist, a
	// path through one, or a file that is not regular, such as a FIFO.
	Special
)

// Located is what a changed path names.
type Located struct {
	Where  Where
	File   *File
	Inputs []*Input
	// Abs is the path, absolute and lexically cleaned. Below an input it
	// is written from the directory of that input as the option names it,
	// so that it compares with the paths that resources name.
	Abs string
}

// Locate finds what abs names, the absolute and lexically cleaned path of
// a line of --changed-files; dir is true if the line ends with "/", which
// only a directory may (spec 001, --changed-files, Matching). The input a
// line lies in is the one whose directory lies deepest on the line, found
// by the identity of each directory on the way, so that links up to that
// directory and, on a file system that ignores case, another letter case
// do not matter. Below it, each segment must equal what its directory
// lists, and links are not followed.
func (r *Result) Locate(abs string, dir bool) Located {
	t := r.tree
	areas, rest := t.match(abs)
	if areas == nil {
		if inner := t.within(abs); len(inner) > 0 {
			return Located{Where: Directory, Inputs: inner, Abs: abs}
		}
		return Located{Where: Outside, Abs: abs}
	}
	from := areas[0]
	for _, a := range areas {
		if a.dir {
			from = a
			break
		}
	}
	// The file that a file input names, also if it is a link.
	if len(rest) == 1 {
		for _, a := range areas {
			if !a.dir && filepath.Base(a.file) == rest[0] {
				if dir {
					return Located{Where: Missing, Inputs: []*Input{a.in}, Abs: a.file}
				}
				return Located{Where: Regular, File: t.key(a.file), Abs: a.file}
			}
		}
	}
	rel := strings.Join(rest, "/")
	abs = from.abs
	if rel != "" {
		abs = filepath.Join(from.abs, filepath.FromSlash(rel))
	}
	if slices.ContainsFunc(rest, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		if inner := t.within(abs); len(inner) > 0 {
			return Located{Where: Directory, Inputs: inner, Abs: abs}
		}
		return Located{Where: Skipped, Abs: abs}
	}
	w, _ := t.walk(from.abs, rest, lenient)
	switch {
	case w.link >= 0:
		return Located{Where: Special, Abs: abs}
	case w.missing || dir && !w.mode.IsDir():
		return Located{Where: Missing, Inputs: t.owners(*from, rel, nil), Abs: abs}
	case !w.mode.IsDir() && !w.mode.IsRegular():
		return Located{Where: Special, Abs: abs}
	case w.mode.IsDir():
		ins := t.owners(*from, rel, nil)
		for _, in := range t.within(abs) {
			if !slices.Contains(ins, in) {
				ins = append(ins, in)
			}
		}
		return Located{Where: Directory, Inputs: ins, Abs: abs}
	}
	return Located{Where: Regular, File: t.key(abs), Abs: abs}
}

// match returns the areas whose directory is the directory on the path abs
// that lies deepest, compared by identity, and the segments of abs below
// it. Up to the first such directory, links are followed; below it, a
// symbolic link ends the search, so that a link below an input does not
// lead into another input, unless the path of an input as written runs
// through it (spec 001, --changed-files, Matching).
func (t *tree) match(abs string) ([]*area, []string) {
	ids := t.identities()
	vol := filepath.VolumeName(abs)
	sep := string(filepath.Separator)
	var segs []string
	if s := strings.TrimPrefix(abs[len(vol):], sep); s != "" {
		segs = strings.Split(s, sep)
	}
	var areas []*area
	var rest []string
	p := vol + sep
	if info, err := os.Stat(p); err == nil {
		if as := ids[dirID(info, p)]; as != nil {
			areas, rest = as, segs
		}
	}
	for k, seg := range segs {
		p = filepath.Join(p, seg)
		stat := os.Lstat
		if areas == nil || t.writtenThrough(p) {
			stat = os.Stat
		}
		info, err := stat(p)
		if err != nil || !info.IsDir() {
			break
		}
		if as := ids[dirID(info, p)]; as != nil {
			areas, rest = as, segs[k+1:]
		}
	}
	return areas, rest
}

// identities returns the areas by the identity of their directory.
func (t *tree) identities() map[any][]*area {
	if t.areaIDs == nil {
		t.areaIDs = map[any][]*area{}
		for i := range t.areas {
			a := &t.areas[i]
			if info, err := os.Stat(a.abs); err == nil {
				id := dirID(info, a.abs)
				t.areaIDs[id] = append(t.areaIDs[id], a)
			}
		}
	}
	return t.areaIDs
}

// writtenThrough reports whether the path of an input as written runs
// through p, or is p.
func (t *tree) writtenThrough(p string) bool {
	for _, a := range t.areas {
		if _, ok := below(p, a.abs); ok {
			return true
		}
	}
	return false
}

// within returns the inputs that lie in the directory p: those whose path,
// the file itself for a file input, lies below p, as written or with its
// links resolved. Nothing lies in a path that is no directory.
func (t *tree) within(p string) []*Input {
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return nil
	}
	id := dirID(info, p)
	if t.above == nil {
		t.above = map[*Input]map[any]bool{}
		for _, a := range t.areas {
			own := a.abs
			if !a.dir {
				own = a.file
			}
			chains := []string{own}
			if real, err := filepath.EvalSymlinks(own); err == nil {
				chains = append(chains, real)
			}
			ids := map[any]bool{}
			for _, c := range chains {
				for q := filepath.Dir(c); ; q = filepath.Dir(q) {
					if st, err := os.Stat(q); err == nil {
						ids[dirID(st, q)] = true
					}
					if q == filepath.Dir(q) {
						break
					}
				}
			}
			t.above[a.in] = ids
		}
	}
	var out []*Input
	for _, a := range t.areas {
		if t.above[a.in][id] && !slices.Contains(out, a.in) {
			out = append(out, a.in)
		}
	}
	return out
}
