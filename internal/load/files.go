package load

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/andreaseri/gatewright/internal/finding"
)

// This file resolves the paths that resources and documents name (spec
// 001, Files): from the directory of the file that names them, inside the
// input of its resource, with the names that the directories list, so that
// letter case counts on every file system.

// area is where the files of an input lie: the directory it names, or the
// directory of the file it names.
type area struct {
	in *Input
	// abs is the directory, lexically cleaned; real is the same directory
	// with links resolved.
	abs, real string
	// written is the directory as findings write it.
	written string
	// dir is true for an input that names a directory; file is the file a
	// file input names, absolute and lexically cleaned, and named its key
	// in the inventory.
	dir   bool
	file  string
	named entryKey
}

// newArea returns the area of an input. The area of a file input is the
// directory of the path the option names, also if the file is a symbolic
// link into another directory (spec 001, Files, Links and dot names); real
// is that directory with links resolved, not the directory of the link's
// target.
func newArea(in *Input, abs, real string, dir bool) area {
	a := area{in: in, abs: abs, real: real, written: finding.Path(in.Path, ""), dir: dir}
	if !dir {
		a.file = abs
		a.abs, a.written = filepath.Dir(abs), path.Dir(a.written)
		a.real = a.abs
		if r, err := filepath.EvalSymlinks(a.abs); err == nil {
			a.real = r
		}
	}
	return a
}

// tree is what the walk knows about the inputs.
type tree struct {
	files []*File
	areas []area
	byKey map[entryKey]*File
	// lists caches the entries of each directory listed, by its absolute
	// path; listErr the error of one that cannot be listed.
	lists   map[string][]fs.DirEntry
	listErr map[string]error
	byPath  map[string]*File
	// areaIDs holds the areas by the identity of their directory, linkIDs
	// the identities of the symbolic links that the paths of the inputs as
	// written run through, and above the identities of the directories above
	// the path of each input, all built when first needed.
	areaIDs map[any][]*area
	linkIDs map[any]bool
	above   map[*Input]map[any]bool
}

// Origin is where a path is resolved from: a directory and the input whose
// area the path must stay in. An origin without an input is open: that of a
// resource that -f adds, whose paths may lead anywhere (spec 001, -f).
type Origin struct {
	// Dir is the directory, absolute and lexically cleaned; Written is the
	// same directory as findings write it, "" for the working directory.
	Dir, Written string
	Input        *Input
}

// Origin returns where the paths that the file names are resolved from:
// its directory, inside its input; for an -f input, its directory or the
// working directory for standard input, without an input.
func (f *File) Origin() Origin {
	if f.Piped {
		o := Origin{Dir: f.dir}
		if f.Abs != "" {
			o.Written = path.Dir(f.Path)
		}
		return o
	}
	return Origin{Dir: filepath.Dir(f.Abs), Written: path.Dir(f.Path), Input: f.Input}
}

// Origin returns where the paths of a resource are resolved from: for a
// piped one that replaces a loaded one, the file of that one, inside its
// input; else its own file (spec 001, -f).
func (r *Resource) Origin() Origin {
	if r.Takes != nil {
		return r.Takes.File.Origin()
	}
	return r.File.Origin()
}

// File returns the file of the inventory that findings write as p, or nil.
func (r *Result) File(p string) *File {
	t := r.tree
	if t.byPath == nil {
		t.byPath = map[string]*File{}
		for _, f := range t.files {
			t.byPath[f.Path] = f
		}
	}
	return t.byPath[p]
}

// Problem is what is wrong with a named path, PathOK if nothing is.
type Problem int

const (
	// PathOK is a regular file inside the input that belongs to it.
	PathOK Problem = iota
	// PathAbsolute is a value that starts with "/".
	PathAbsolute
	// PathURL is a value that contains "://".
	PathURL
	// PathBackslash is a value that holds a backslash.
	PathBackslash
	// PathOutside is a path that leads outside the area of the input.
	PathOutside
	// PathDotName is a path with a segment below the area whose name
	// starts with ".".
	PathDotName
	// PathControl is a path with a segment below the area that holds a
	// control character or a backslash or is not UTF-8.
	PathControl
	// PathLink is a path with a segment below the area that is a symbolic
	// link.
	PathLink
	// PathOwner is a path to a file that belongs to another input.
	PathOwner
	// PathNoFile is a value that names no file: "", or one whose last
	// segment is empty, "." or "..".
	PathNoFile
	// PathNotFound is a path that names nothing that exists, with the
	// names the directories list.
	PathNotFound
	// PathDirectory is a path that names a directory.
	PathDirectory
	// PathNotRegular is a path that names a FIFO, a device or the like.
	PathNotRegular
)

// Location reports whether the problem is one of FILE_LOCATION.
func (p Problem) Location() bool { return p >= PathAbsolute && p <= PathOwner }

// Resolved is a resolved path.
type Resolved struct {
	Problem Problem
	// Abs is the path, absolute and lexically cleaned; empty for a value
	// that names no path, such as a URL.
	Abs string
	// Written is the path as findings write it, from the directory of the
	// file that names it.
	Written string
	// Link is the first segment that is a link, as findings write it
	// (PathLink).
	Link string
	// Owners are the inputs the file belongs to (PathOwner).
	Owners []*Input
	// Case is a name that the directory lists in another letter case than
	// the path, at the segment where it names nothing (PathNotFound).
	Case string
	// File is the file of the inventory that the text names, nil if none,
	// also for a path with a problem of FILE_LOCATION: it is used (spec
	// 001, Files).
	File *File
}

// Resolve resolves value, a path that a resource or a document names, from
// o. The checks run in this order, and the first that fails decides: the
// form of the value, the area of the input, the names of its segments, the
// links among them, the input the file belongs to, and what the path names.
// An error means a directory on a path into the input's own directory
// cannot be listed, which is exit code 2. A text whose last segment is
// empty, "." or ".." names no file, so it uses none, also with a location
// problem (spec 001, Files, The file must exist).
func (r *Result) Resolve(o Origin, value string) (Resolved, error) {
	res, err := r.resolve(o, value)
	if last := value[strings.LastIndex(value, "/")+1:]; last == "" || last == "." || last == ".." {
		res.File = nil
	}
	return res, err
}

func (r *Result) resolve(o Origin, value string) (Resolved, error) {
	t := r.tree
	res := Resolved{}
	switch {
	case value == "":
		res.Problem = PathNoFile
		return res, nil
	case strings.HasPrefix(value, "/"):
		res.Problem, res.Abs, res.Written = PathAbsolute, filepath.Clean(value), path.Clean(value)
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	case strings.Contains(value, "://"):
		res.Problem = PathURL
		return res, nil
	case strings.ContainsRune(value, '\\'):
		res.Problem = PathBackslash
		return res, nil
	}
	res.Abs = filepath.Join(o.Dir, filepath.FromSlash(value))
	res.Written = path.Join(o.Written, value)
	if o.Input == nil {
		return t.resolveOpen(o, value, res)
	}
	a := t.area(o.Input)
	rel, inside := below(a.abs, res.Abs)
	if !inside {
		res.Problem = PathOutside
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	}
	segs := segments(rel)
	if slices.ContainsFunc(segs, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		// The walk skips such names, but an input may lie below one.
		res.Problem = PathDotName
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	}
	if slices.ContainsFunc(segs, noBundleName) {
		res.Problem = PathControl
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	}
	// The input a path belongs to is decided from the directories of the
	// inputs, so only a path into the input's own directory is listed
	// strictly: one into the directory of another input is FILE_LOCATION
	// also through a directory there that cannot be listed (spec 001,
	// Files, The file must exist).
	mode := lenient
	if slices.Contains(t.owners(a, rel, nil), o.Input) {
		mode = strictUntilLink
	}
	w, err := t.walk(a.abs, segs, mode)
	if err != nil {
		return res, err
	}
	if w.regular() {
		res.File = t.key(res.Abs)
	} else if mode == lenient || w.link >= 0 {
		// The lenient walk, and a strict one after a link, stops at a
		// directory it cannot list; the input that lists the file decides
		// whether the text uses it (spec 001, Files, A wrong path still
		// uses its file).
		res.File = t.lookup(o.Dir, res.Abs)
	}
	if w.link >= 0 {
		res.Problem = PathLink
		res.Link = path.Join(append([]string{a.written}, segs[:w.link+1]...)...)
		return res, nil
	}
	owners := t.owners(a, rel, res.File)
	if !slices.Contains(owners, o.Input) {
		res.Problem, res.Owners = PathOwner, owners
		return res, nil
	}
	return named(res, value, w), nil
}

// noBundleName reports whether a name cannot stand in the paths of a bundle
// (spec 005, Rendered directory).
func noBundleName(name string) bool {
	return !utf8.ValidString(name) || strings.ContainsRune(name, '\\') || strings.ContainsFunc(name, unicode.IsControl)
}

// named sets what a path without a location problem names.
func named(res Resolved, value string, w walked) Resolved {
	last := value[strings.LastIndex(value, "/")+1:]
	switch {
	case last == "" || last == "." || last == "..":
		// The text names no file, so it uses none.
		res.Problem, res.File = PathNoFile, nil
	case w.missing:
		res.Problem, res.Case = PathNotFound, w.fold
	case w.mode.IsDir():
		res.Problem = PathDirectory
	case !w.mode.IsRegular():
		res.Problem = PathNotRegular
	}
	return res
}

// resolveOpen resolves a path from an open origin, after the checks of its
// form (spec 001, -f): only a segment of its text, once "." and ".." are
// resolved, whose name starts with "." or cannot stand in a bundle is
// FILE_LOCATION; links and inputs are not checked. Each segment it names below the leading ".." is matched against
// what its directory lists; a directory there that cannot be listed is an
// error, exit code 2.
func (t *tree) resolveOpen(o Origin, value string, res Resolved) (Resolved, error) {
	segs := segments(path.Clean(value))
	start := o.Dir
	for len(segs) > 0 && segs[0] == ".." {
		start, segs = filepath.Dir(start), segs[1:]
	}
	if len(segs) == 1 && segs[0] == "." {
		segs = nil
	}
	if slices.ContainsFunc(segs, func(s string) bool { return strings.HasPrefix(s, ".") }) {
		res.Problem = PathDotName
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	}
	if slices.ContainsFunc(segs, noBundleName) {
		res.Problem = PathControl
		res.File = t.lookup(o.Dir, res.Abs)
		return res, nil
	}
	// The walk starts at the directory that the path shares with the -f
	// file, so a path back into it does not pass the links on the way to
	// it again.
	if anchor := common(o.Dir, res.Abs); anchor != start {
		rel, _ := below(anchor, res.Abs)
		start, segs = anchor, segments(rel)
	}
	w, err := t.walk(start, segs, strict)
	if err != nil {
		return res, err
	}
	if w.regular() {
		res.File = t.key(res.Abs)
	}
	return named(res, value, w), nil
}

// Read reads a resolved path. The error holds the reason the operating
// system gives, without the path.
func (r *Result) Read(res Resolved) ([]byte, error) {
	data, err := os.ReadFile(res.Abs)
	if err != nil {
		return nil, reason(err)
	}
	return data, nil
}

// area returns the area of an input.
func (t *tree) area(in *Input) area {
	for _, a := range t.areas {
		if a.in == in {
			return a
		}
	}
	panic(fmt.Sprintf("load: no area for input %s", in.Option()))
}

// below returns p relative to dir, with "/", and whether p lies at or below
// dir.
func below(dir, p string) (string, bool) {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	return filepath.ToSlash(rel), true
}

func segments(rel string) []string {
	if rel == "" {
		return nil
	}
	return strings.Split(rel, "/")
}

// walked is what walk found.
type walked struct {
	// link is the index of the first segment that is a symbolic link, -1
	// if none is.
	link int
	// missing is true if a segment names nothing, or a segment before the
	// last names no directory; fold is a name the directory lists for it in
	// another letter case. unlisted is true if a lenient walk stopped at a
	// directory it cannot list.
	missing  bool
	fold     string
	unlisted bool
	// mode is the type of what the last segment names.
	mode fs.FileMode
}

func (w walked) regular() bool { return !w.missing && w.mode.IsRegular() }

// walkMode says what walk does with a directory that cannot be listed.
type walkMode int

const (
	// lenient lets such a directory name nothing.
	lenient walkMode = iota
	// strictUntilLink makes it an error until a link is met, after which
	// the path is FILE_LOCATION anyway.
	strictUntilLink
	// strict makes it an error.
	strict
)

// walk follows segs from the directory start, matching each segment
// exactly against the names its directory lists, and follows the links it
// meets; mode decides about a directory that cannot be listed.
func (t *tree) walk(start string, segs []string, mode walkMode) (walked, error) {
	w := walked{link: -1, mode: fs.ModeDir}
	dir := start
	for i, seg := range segs {
		entries, err := t.list(dir)
		if err != nil {
			if mode == strict || mode == strictUntilLink && w.link < 0 {
				return w, err
			}
			w.missing, w.unlisted = true, true
			return w, nil
		}
		var entry fs.DirEntry
		for _, e := range entries {
			if e.Name() == seg {
				entry = e
				break
			}
		}
		if entry == nil {
			w.missing = true
			for _, e := range entries {
				if strings.EqualFold(e.Name(), seg) {
					w.fold = e.Name()
					break
				}
			}
			return w, nil
		}
		p := filepath.Join(dir, seg)
		mode := entry.Type()
		if mode&fs.ModeSymlink != 0 {
			if w.link < 0 {
				w.link = i
			}
			// follow judges the letter case of the target; what the link
			// names is what the system resolves.
			ok := false
			if base, err := filepath.EvalSymlinks(dir); err == nil {
				_, ok = t.follow(base, []string{seg})
			}
			info, err := os.Stat(p)
			if !ok || err != nil {
				w.missing = true
				return w, nil
			}
			mode = info.Mode().Type()
		}
		if i < len(segs)-1 && !mode.IsDir() {
			w.missing = true
			return w, nil
		}
		w.mode = mode
		dir = p
	}
	return w, nil
}

// list returns the entries of a directory, each directory listed once.
func (t *tree) list(dir string) ([]fs.DirEntry, error) {
	if entries, ok := t.lists[dir]; ok {
		return entries, nil
	}
	if err, ok := t.listErr[dir]; ok {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if t.listErr == nil {
			t.listErr = map[string]error{}
		}
		t.listErr[dir] = reason(err)
		return nil, t.listErr[dir]
	}
	t.lists[dir] = entries
	return entries, nil
}

// key returns the file of the inventory at p, a path that walk found to be
// a regular file, or nil. Links are resolved first, so that a path whose last
// segment is a link finds the file it points to: the inventory lists no
// links.
func (t *tree) key(p string) *File {
	// The system decides what p names: filepath.EvalSymlinks follows more
	// links than it does.
	if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	dir := filepath.Dir(p)
	info, err := os.Stat(dir)
	if err != nil {
		return nil
	}
	return t.byKey[entryKey{dirID(info, dir), filepath.Base(p)}]
}

// lookup returns the file of the inventory that p names, a path that a
// value written from the directory from names outside the area of its
// input: walked from the area whose directory lies deepest on p, compared
// by identity with the links resolved, nil if none does. The segments that
// p writes below the directory it shares with from must equal the entries
// of their directories exactly, so that letter case never leads into
// another input (spec 001, Files, Nested inputs). If no directory on p as
// written is an area's, or the walk from it stops at a directory that
// cannot be listed, p may run through a link that leads elsewhere, so it is
// tried once more with the links of its existing part resolved.
func (t *tree) lookup(from, p string) *File {
	if f, found := t.lookupFrom(from, p); found {
		return f
	}
	d, rest := p, []string(nil)
	for d != filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil {
			break
		}
		rest = append([]string{filepath.Base(d)}, rest...)
		d = filepath.Dir(d)
	}
	anchor := common(from, p)
	if !t.exact(anchor, d) {
		return nil
	}
	base, err := filepath.EvalSymlinks(anchor)
	if err != nil {
		return nil
	}
	rel, _ := below(anchor, d)
	if _, ok := t.follow(base, segments(rel)); !ok {
		return nil
	}
	// The system decides what d names: filepath.EvalSymlinks follows more
	// links than it does.
	if _, err := os.Stat(d); err != nil {
		return nil
	}
	real, err := filepath.EvalSymlinks(d)
	if err != nil || real == d {
		return nil
	}
	if r, err := filepath.EvalSymlinks(from); err == nil {
		from = r
	}
	f, _ := t.lookupFrom(from, filepath.Join(append([]string{real}, rest...)...))
	return f
}

// lookupFrom is lookup without resolving the links of p; found reports
// whether a directory on p is an area's and decides: one from which the
// walk stops at a directory it cannot list does not.
func (t *tree) lookupFrom(from, p string) (f *File, found bool) {
	ids := t.identities()
	anchor := common(from, p)
	base, err := filepath.EvalSymlinks(anchor)
	if err != nil {
		base = anchor
	}
	var rest []string
	for d := p; ; d = filepath.Dir(d) {
		// Below anchor, a link of d counts only if its target is written
		// exactly; what d names is what the system resolves.
		ok := true
		if rel, in := below(anchor, d); in && rel != "" {
			_, ok = t.follow(base, segments(rel))
		}
		if info, err := os.Stat(d); ok && err == nil && info.IsDir() {
			if as := ids[dirID(info, d)]; as != nil {
				if slices.ContainsFunc(rest, func(s string) bool { return strings.HasPrefix(s, ".") }) || !t.exact(anchor, d) {
					return nil, true
				}
				// Above anchor, the segments are from's, as its input
				// writes them, so the walk starts at anchor.
				start, segs := as[0].abs, rest
				if r, ok := below(d, anchor); ok && r != "" {
					start, segs = anchor, rest[len(segments(r)):]
				}
				if w, _ := t.walk(start, segs, lenient); !w.regular() {
					return nil, !w.unlisted
				}
				return t.key(p), true
			}
		}
		if d == filepath.Dir(d) {
			return nil, false
		}
		rest = append([]string{filepath.Base(d)}, rest...)
	}
}

// follow reports whether the links on the path that segs write below dir,
// a directory with its links resolved, have targets written exactly: each
// segment of a link's target must equal the entry of its directory
// (tree.entry), so that a target in another letter case names nothing, as
// on a file system that compares case (spec 001, Files, Links and dot
// names). segs are taken as written, and a link that the path of an input
// runs through is resolved as the system resolves it. It returns the path
// it reached, but what a path names is decided by the system: follow does
// not check that a segment before "", "." or ".." is a directory, or the
// system's limit of links.
func (t *tree) follow(dir string, segs []string) (string, bool) {
	t.identities()
	hops := 0
	return t.followFrom(dir, segs, false, &hops)
}

// followFrom is follow; target says that segs are a link's target, and hops
// counts the links followed, at most 255, so that a cycle ends.
func (t *tree) followFrom(dir string, segs []string, target bool, hops *int) (string, bool) {
	for _, seg := range segs {
		switch seg {
		case "", ".":
			continue
		case "..":
			dir = filepath.Dir(dir)
			continue
		}
		if target && !t.entry(dir, seg) {
			return "", false
		}
		p := filepath.Join(dir, seg)
		info, err := os.Lstat(p)
		if err != nil {
			return "", false
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			dir = p
			continue
		}
		if t.linkIDs[linkID(info, p)] {
			r, err := filepath.EvalSymlinks(p)
			if err != nil {
				return "", false
			}
			dir = r
			continue
		}
		*hops++
		to, err := os.Readlink(p)
		if err != nil || *hops > 255 {
			return "", false
		}
		start := dir
		if filepath.IsAbs(to) {
			start = filepath.VolumeName(to) + string(filepath.Separator)
			to = strings.TrimPrefix(to, start)
		}
		r, ok := t.followFrom(start, strings.Split(filepath.ToSlash(to), "/"), true, hops)
		if !ok {
			return "", false
		}
		dir = r
	}
	return dir, true
}

// common returns the deepest directory that a and b both lie at or below,
// compared as written.
func common(a, b string) string {
	for d := a; ; d = filepath.Dir(d) {
		if _, ok := below(d, b); ok || d == filepath.Dir(d) {
			return d
		}
	}
}

// stored returns p, a path with its links resolved, with each segment
// spelled as its directory lists it, or as the file system stores it where
// the directory cannot be listed: filepath.EvalSymlinks keeps the spelling
// of a link's target, which a file system that ignores letter case
// resolves in any case.
func (t *tree) stored(p string) string {
	vol := filepath.VolumeName(p)
	sep := string(filepath.Separator)
	dir := vol + sep
	rest := strings.TrimPrefix(p[len(vol):], sep)
	if rest == "" {
		return dir
	}
	for _, seg := range strings.Split(rest, sep) {
		if !t.entry(dir, seg) {
			seg = t.storedSegment(dir, seg)
		}
		dir = filepath.Join(dir, seg)
	}
	return dir
}

// storedSegment returns the name of the entry of dir that seg names in
// another letter case: the one that dir lists and that is the same file,
// else the name the file system stores, else seg.
func (t *tree) storedSegment(dir, seg string) string {
	want, err := os.Lstat(filepath.Join(dir, seg))
	if err != nil {
		return seg
	}
	if entries, err := t.list(dir); err == nil {
		for _, e := range entries {
			if !strings.EqualFold(e.Name(), seg) {
				continue
			}
			if info, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && os.SameFile(info, want) {
				return e.Name()
			}
		}
	}
	if name, ok := storedName(filepath.Join(dir, seg)); ok {
		return name
	}
	return seg
}

// exact reports whether each segment from the directory anchor down to d
// equals an entry of its directory exactly; d that does not lie below
// anchor has none.
func (t *tree) exact(anchor, d string) bool {
	rel, ok := below(anchor, d)
	if !ok {
		return true
	}
	dir := anchor
	for _, seg := range segments(rel) {
		if !t.entry(dir, seg) {
			return false
		}
		dir = filepath.Join(dir, seg)
	}
	return true
}

// entry reports whether seg equals the name of an entry of dir exactly: as
// dir lists it, or, where dir cannot be listed, as the file system stores
// it, so that letter case never leads into another input (spec 001, Files,
// Nested inputs).
func (t *tree) entry(dir, seg string) bool {
	if entries, err := t.list(dir); err == nil {
		return slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == seg })
	}
	name, ok := storedName(filepath.Join(dir, seg))
	return ok && name == seg
}

// owners returns the inputs a path below the area a belongs to: the input
// of its file in the inventory; else the directory input whose directory
// lies deepest on the path; else the file inputs whose directory lies
// deepest on it, which share it. Directories are compared by identity, so
// that the spelling of an input, through links or in another letter case,
// does not matter.
func (t *tree) owners(a area, rel string, f *File) []*Input {
	if f != nil {
		return []*Input{f.Input}
	}
	ids := t.identities()
	var files []*Input
	filesAt := -1
	for i, id := range t.chain(a, rel) {
		for _, b := range ids[id] {
			if b.dir {
				return []*Input{b.in}
			}
			if filesAt < 0 || filesAt == i {
				files, filesAt = append(files, b.in), i
			}
		}
	}
	return files
}

// chain returns the identities of the directories a path below the area a
// lies in, deepest first: those that rel names below the directory of a,
// as far as each segment equals an entry of its directory exactly and is a
// directory, not a link, then that directory and every directory above it
// with links resolved. Below a directory that cannot be listed, a segment
// is compared with the name the file system stores (tree.entry).
func (t *tree) chain(a area, rel string) []any {
	var ids []any
	dir := a.abs
	for _, seg := range segments(rel) {
		if !t.entry(dir, seg) {
			break
		}
		dir = filepath.Join(dir, seg)
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			break
		}
		ids = append(ids, dirID(info, dir))
	}
	slices.Reverse(ids)
	for d := a.real; ; d = filepath.Dir(d) {
		if info, err := os.Stat(d); err == nil {
			ids = append(ids, dirID(info, d))
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	return ids
}
