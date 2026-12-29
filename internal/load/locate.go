package load

import (
	"io/fs"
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
	// Spellings are the path as the line writes it, with each link that is
	// resolved, and written from the directory of every input it lies in,
	// at every depth, so that a value that names it in the spelling of any
	// input finds it.
	Spellings []string
}

// level is an input directory on a changed path: its areas and the
// segments of the path below it. A level of the path before a link that is
// resolved only gives a spelling.
type level struct {
	areas    []*area
	rest     []string
	spelling bool
}

// Locate finds what abs names, the absolute and lexically cleaned path of
// a line of --changed-files; dir is true if the line ends with "/", which
// only a directory may (spec 001, --changed-files, Matching). The input a
// line lies in is the one whose directory lies deepest on the line, found
// by the identity of each directory on the way. Up to the first input
// directory, links and, on a file system that ignores case, another letter
// case do not matter. Below it, each segment must equal what its directory
// lists, and a link is resolved only if the path of an input as written
// runs through it.
func (r *Result) Locate(abs string, dir bool) Located {
	t := r.tree
	var spellings []string
	all := t.match(abs, abs, &spellings)
	var levels []level
	for _, l := range all {
		if !l.spelling {
			levels = append(levels, l)
		}
		for _, a := range l.areas {
			sp := filepath.Join(append([]string{a.abs}, l.rest...)...)
			if !slices.Contains(spellings, sp) {
				spellings = append(spellings, sp)
			}
		}
	}
	if len(levels) == 0 {
		if inner := t.within(abs); len(inner) > 0 {
			return Located{Where: Directory, Inputs: inner}
		}
		return Located{Where: Outside}
	}
	deepest := levels[len(levels)-1]
	// Every area of a level names the same directory, so any of them
	// walks the same entries.
	areas, rest, from := deepest.areas, deepest.rest, deepest.areas[0]
	// The file that a file input names, also if it is a link or its name
	// starts with "." (Directories and links, Dot names).
	if len(rest) == 1 {
		for _, a := range areas {
			if !a.dir && filepath.Base(a.file) == rest[0] {
				if dir {
					return Located{Where: Missing, Inputs: []*Input{a.in}, Spellings: spellings}
				}
				return Located{Where: Regular, File: t.byKey[a.named], Spellings: spellings}
			}
		}
	}
	rel := strings.Join(rest, "/")
	abs = from.abs
	if rel != "" {
		abs = filepath.Join(from.abs, filepath.FromSlash(rel))
	}
	// Names that start with "." are judged below the directory input the
	// line belongs to, as the walk of that input skips them (Dot names).
	below := rest
	for i := len(levels) - 1; i >= 0; i-- {
		if slices.ContainsFunc(levels[i].areas, func(a *area) bool { return a.dir }) {
			below = levels[i].rest
			break
		}
	}
	if slices.ContainsFunc(below, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		if inner := t.within(abs); len(inner) > 0 {
			return Located{Where: Directory, Inputs: inner, Spellings: spellings}
		}
		return Located{Where: Skipped, Spellings: spellings}
	}
	w, _ := t.walk(from.abs, rest, lenient)
	switch {
	case w.link >= 0:
		return Located{Where: Special, Spellings: spellings}
	case w.missing || dir && !w.mode.IsDir():
		return Located{Where: Missing, Inputs: t.owners(*from, rel, nil), Spellings: spellings}
	case !w.mode.IsDir() && !w.mode.IsRegular():
		return Located{Where: Special, Spellings: spellings}
	case w.mode.IsDir():
		ins := t.owners(*from, rel, nil)
		for _, in := range t.within(abs) {
			if !slices.Contains(ins, in) {
				ins = append(ins, in)
			}
		}
		return Located{Where: Directory, Inputs: ins, Spellings: spellings}
	}
	return Located{Where: Regular, File: t.key(abs), Spellings: spellings}
}

// match returns the input directories on the path abs, compared by
// identity, outermost first, each with the segments of abs below it, and
// adds abs and each path with a link resolved to paths. written is the
// line as written, abs with no link resolved: the system decides what it
// names, so the number of links it follows is bounded too. Below
// the first of them, each segment must equal an entry of its directory
// exactly. A symbolic link is resolved, and the path matched again with it
// resolved, if no input directory lies on the path before it or if the path
// of an input as written runs through that link, compared by the link's
// identity; another link ends the search, so that a link below an input
// does not lead into another input (spec 001, --changed-files, Matching).
func (t *tree) match(abs, written string, paths *[]string) []level {
	if slices.Contains(*paths, abs) {
		return nil // a cycle, which the check of the system below rules out
	}
	*paths = append(*paths, abs)
	ids := t.identities()
	vol := filepath.VolumeName(abs)
	sep := string(filepath.Separator)
	var segs []string
	if s := strings.TrimPrefix(abs[len(vol):], sep); s != "" {
		segs = strings.Split(s, sep)
	}
	var levels []level
	p := vol + sep
	if info, err := os.Stat(p); err == nil {
		if as := ids[dirID(info, p)]; as != nil {
			levels = append(levels, level{areas: as, rest: segs})
		}
	}
	for k, seg := range segs {
		parent := p
		p = filepath.Join(p, seg)
		// On the way to a deeper input, a directory that cannot be listed
		// is passed by the name the file system stores; below the deepest,
		// the caller's walk makes it a path that does not exist (spec 001,
		// --changed-files, Matching).
		if len(levels) > 0 && !t.entry(parent, seg) {
			break
		}
		info, err := os.Lstat(p)
		if err != nil {
			break
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if len(levels) > 0 && !t.linkIDs[linkID(info, p)] {
				break
			}
			// The system decides what the line names up to here, with
			// every link on it: filepath.EvalSymlinks follows more links
			// than it does, and an empty target.
			upTo := written
			for range segs[k+1:] {
				upTo = filepath.Dir(upTo)
			}
			if _, err := os.Stat(upTo); err != nil {
				break
			}
			// A link that the path of an input runs through is followed as
			// the system resolves it, its target spelled as stored. Another
			// link is replaced by its target as written, and the path is
			// matched again, so that each link on the target is matched in
			// turn and a segment of it below the directory of an input is
			// compared exactly (spec 001, Files, Links and dot names).
			var next string
			if t.linkIDs[linkID(info, p)] {
				real, err := filepath.EvalSymlinks(p)
				if err != nil {
					break
				}
				next = t.stored(real)
			} else {
				to, err := os.Readlink(p)
				if err != nil {
					break
				}
				if next, err = target(parent, to); err != nil {
					break
				}
			}
			for i := range levels {
				levels[i].spelling = true
			}
			return append(levels, t.match(filepath.Join(append([]string{next}, segs[k+1:]...)...), written, paths)...)
		}
		if !info.IsDir() {
			break
		}
		if as := ids[dirID(info, p)]; as != nil {
			levels = append(levels, level{areas: as, rest: segs[k+1:]})
		}
	}
	return levels
}

// target returns the path that a link in dir names, whose target is to. A
// ".." behind another link leads out of the directory that this link names,
// as the system resolves it. Any other link stays in the path. dir has no
// link on it.
func target(dir, to string) (string, error) {
	sep := string(filepath.Separator)
	if filepath.IsAbs(to) {
		dir = filepath.VolumeName(to) + sep
		to = to[len(dir):]
	}
	for _, seg := range strings.Split(filepath.ToSlash(to), "/") {
		if seg != ".." {
			dir = filepath.Join(dir, seg)
			continue
		}
		info, err := os.Lstat(dir)
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			dir, err = filepath.EvalSymlinks(dir)
		}
		if err != nil {
			return "", err
		}
		dir = filepath.Dir(dir)
	}
	return dir, nil
}

// identities returns the areas by the identity of their directory, and
// records the identities of the links the paths of the inputs as written
// run through.
func (t *tree) identities() map[any][]*area {
	if t.areaIDs == nil {
		t.areaIDs = map[any][]*area{}
		t.linkIDs = map[any]bool{}
		for i := range t.areas {
			a := &t.areas[i]
			if info, err := os.Stat(a.abs); err == nil {
				id := dirID(info, a.abs)
				t.areaIDs[id] = append(t.areaIDs[id], a)
			}
			for q := a.abs; q != filepath.Dir(q); q = filepath.Dir(q) {
				if info, err := os.Lstat(q); err == nil && info.Mode()&fs.ModeSymlink != 0 {
					t.linkIDs[linkID(info, q)] = true
				}
			}
		}
	}
	return t.areaIDs
}

// within returns the inputs that lie in the directory p: those whose path,
// the file itself for a file input, lies below p, as written or with the
// links resolved up to the directory of the input, not those of a file
// input that is a link (Directories and links). Nothing lies in a path
// that is no directory.
func (t *tree) within(p string) []*Input {
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return nil
	}
	id := dirID(info, p)
	if t.above == nil {
		t.above = map[*Input]map[any]bool{}
		for _, a := range t.areas {
			// The directories above each chain start at its directory: the
			// input's own for a file input, the one above it for a
			// directory input.
			starts := []string{filepath.Dir(a.abs), filepath.Dir(a.real)}
			if !a.dir {
				starts = []string{a.abs, a.real}
			}
			ids := map[any]bool{}
			for _, q := range starts {
				for ; ; q = filepath.Dir(q) {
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
