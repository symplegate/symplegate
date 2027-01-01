package extproc

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/symplegate/symplegate/sdk/internal/logline"
	"github.com/symplegate/symplegate/sdk/policylog"
)

// FilesDir is where the agent writes the documents, and how a configuration
// names them (spec 003, Data files).
const FilesDir = "/etc/spg/files/"

// Loader reads the documents of one type (spec 010, Documents). Is runs on
// the goroutine of the poll, and Load there or on a goroutine of its own, so
// Is and Load may run at the same time. Load runs in parallel for different
// paths, but only once at a time for one path. A loader must therefore be
// safe for concurrent use.
type Loader interface {
	// Is reports whether a file is a document of this type, for the
	// preload: openapi at the top level, or the root element
	// wsdl:definitions.
	Is(dir fs.FS, name string) bool
	// Load reads a document and the files it refers to. dir is the
	// document's @<digest> directory and nothing else. It is closed once
	// Load returns, so a loader cannot read from it later. An error may
	// name its place with a method Position() (file string, line int); its
	// text is logged.
	Load(dir fs.FS, name string) (Document, error)
}

// Document is a loaded document. The policy keeps what it derives from it
// with it, so that a configuration that changes only in other values loads
// nothing again. The checks of every configuration that names the path use
// one Document at the same time, so it and what the policy keeps in it must
// be safe for concurrent use.
type Document interface {
	// Version is info.version, or empty: the library then names the
	// digest.
	Version() string
	// Bytes estimates the memory that the document holds.
	Bytes() int64
}

// WithDocument is an Instance that checks against a document. DocumentPath
// is the path as its configuration states it,
// /etc/spg/files/<group-path>/@<digest>/<path> with a digest of 12 lower-case
// hexadecimal digits. Request.Document is then the loaded document.
type WithDocument interface{ DocumentPath() string }

// The times of the cache, variables for the tests.
var (
	pollEvery    = 2 * time.Second
	failurePause = 60 * time.Second
	removalGrace = 30 * time.Second // the default drainTime of the agent (spec 004)
)

// What the lines take from a document is cut to these lengths: the reason
// and the file of document_failed, and the version, which every line of a
// request names (spec 010, Logs and metrics).
const (
	maxReason  = 1024
	maxVersion = 256
)

const documentFailure = "the document could not be loaded"

var (
	digestDir = regexp.MustCompile(`^@[0-9a-f]{12}$`)
	groupName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// splitPath splits the path of a document into its @<digest> directory,
// relative to FilesDir, and the name inside that directory. ok is false for
// a path of another form (spec 010, Documents).
func splitPath(p string) (dir, name string, ok bool) {
	rest, found := strings.CutPrefix(p, FilesDir)
	if !found {
		return "", "", false
	}
	segments := strings.Split(rest, "/")
	for i, s := range segments {
		switch {
		case digestDir.MatchString(s):
			name = strings.Join(segments[i+1:], "/")
			return strings.Join(segments[:i+1], "/"), name, i > 0 && fs.ValidPath(name) && name != "."
		case !groupName.MatchString(s):
			return "", "", false
		}
	}
	return "", "", false
}

// documents is the cache of documents by path (spec 010, Documents).
type documents struct {
	loader Loader // nil for a service without documents
	files  string // the directory behind FilesDir; only the tests move it
	warnAt int64  // a quarter of the memory limit
	now    func() time.Time
	event  func(level policylog.Level, event, message string, data any)
	took   prometheus.Histogram

	mu     sync.Mutex
	byPath map[string]*docEntry // by the path below FilesDir
	// dirs holds the @<digest> directories that the last poll found, with
	// the list of their files when they were last preloaded.
	dirs           map[string]string
	sum            int64 // what the loaded documents hold
	warned         bool
	loaded, failed int
	stop           chan struct{}
	stopOnce       sync.Once
}

// docEntry is a path in the cache. done is closed once its load has ended
// and its line is written; doc, version, size and failure are fixed then.
// The other fields are guarded by documents.mu.
type docEntry struct {
	path, dir, name string
	done            chan struct{}
	doc             Document
	version         string
	size            int64
	failure         string

	named    bool // a configuration names the path
	retried  bool // it replaces a document whose load failed
	failedAt time.Time
	users    int // requests and checks that use it
	lastUse  time.Time
}

func newDocuments(loader Loader, files string, limit int64, now func() time.Time, event func(policylog.Level, string, string, any)) *documents {
	return &documents{
		loader: loader, files: files, warnAt: limit / 4, now: now, event: event,
		took: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "spg_proc_document_load_seconds", Help: "Time to load a document.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
		}),
		byPath: map[string]*docEntry{}, dirs: map[string]string{}, stop: make(chan struct{}),
	}
}

func ended(d *docEntry) bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// failedNow is true if the load of the document has failed: the request
// gets its answer at once.
func (d *docEntry) failedNow() bool { return ended(d) && d.failure != "" }

// digest is the digest in the path of the document, without its @.
func (d *docEntry) digest() string { return path.Base(d.dir)[1:] }

// use pins the document of a path for a request and starts its load if it
// is not in the cache. A document whose load failed less than failurePause
// ago is returned as it is; after that the request loads it again.
func (ds *documents) use(p, dir, name string) *docEntry {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	d := ds.byPath[p]
	if d == nil || d.failedNow() && ds.now().Sub(d.failedAt) >= failurePause {
		d = &docEntry{path: p, dir: dir, name: name, done: make(chan struct{}), retried: d != nil}
		ds.byPath[p] = d
		go ds.load(d, false)
	}
	d.named = true
	d.users++
	return d
}

// pin and release count the requests and checks that use a document.
func (ds *documents) pin(d *docEntry) {
	ds.mu.Lock()
	d.users++
	ds.mu.Unlock()
}

func (ds *documents) release(d *docEntry) {
	ds.mu.Lock()
	d.users--
	d.lastUse = ds.now()
	ds.mu.Unlock()
}

// load reads a document. A preload that fails is no failure yet (decided,
// Andreas, 2026-12-27). If a request named the path meanwhile, it loads the
// document again for the request, because the preload may have met a
// directory that the agent was still writing.
func (ds *documents) load(d *docEntry, preload bool) {
	for {
		start := time.Now()
		read, bytes, file, line := ds.read(d)
		took := time.Since(start)
		ds.mu.Lock()
		if d.failure != "" && preload {
			if d.named {
				ds.mu.Unlock()
				d.failure, preload = "", false
				continue
			}
			delete(ds.byPath, d.path)
			close(d.done) // nobody waits: a request would have named the path
			ds.mu.Unlock()
			return
		}
		level, event, message := policylog.Info, "document_loaded", "the document was loaded"
		data := map[string]any{"path": FilesDir + d.path}
		if d.failure == "" {
			d.doc = read
			ds.loaded++
			ds.sum += d.size
			if d.retried {
				ds.failed--
			}
			if ds.sum > ds.warnAt && !ds.warned {
				ds.warned = true
				level, message = policylog.Warning, "the documents take more than a quarter of the memory limit"
			}
			data["document"], data["bytes"], data["ms"] = cmpOr(d.version, d.digest()), bytes, ms(took)
		} else {
			d.failedAt = ds.now()
			if !d.retried {
				ds.failed++
			}
			level, event, message = policylog.Error, "document_failed", d.failure
			if file != "" {
				data["file"] = file
			}
			if line > 0 {
				data["line"] = line
			}
		}
		d.lastUse = ds.now()
		ds.mu.Unlock()
		// The line comes before the requests wake, so that it is in the
		// buffer before their answers and before a stop.
		ds.took.Observe(took.Seconds())
		ds.event(level, event, message, data)
		close(d.done)
		return
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// read calls the loader on the @<digest> directory of a document. It sets
// d.version, d.size and d.failure, and returns the document, the bytes that
// the loader read, and the place of a failure as far as the loader names it.
func (ds *documents) read(d *docEntry) (doc Document, bytes int64, file string, line int) {
	d.failure, d.version, d.size = "", "", 0
	dir, err := ds.open(d.dir)
	if err != nil {
		d.failure = "the directory of the document cannot be opened"
		return nil, 0, "", 0
	}
	defer dir.close()
	defer func() {
		if r := recover(); r != nil {
			doc, d.failure = nil, logline.Crash(r)
		}
		bytes = dir.read.Load()
	}()
	doc, err = ds.loader.Load(dir, d.name)
	if err == nil && doc == nil {
		err = errors.New("the loader gave no document")
	}
	if err != nil {
		var p interface{ Position() (string, int) }
		if errors.As(err, &p) {
			file, line = p.Position()
		}
		d.failure = cut(err.Error(), maxReason)
		return nil, 0, cut(file, maxReason), line
	}
	d.version, d.size = cut(doc.Version(), maxVersion), max(doc.Bytes(), 0)
	return doc, 0, "", 0
}

// cut shortens a text to at most n bytes of valid UTF-8.
func cut(s string, n int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// open opens an @<digest> directory below the files. No component of its
// path may be a symbolic link.
func (ds *documents) open(dir string) (*restricted, error) {
	files, err := os.OpenRoot(ds.files)
	if err != nil {
		return nil, err
	}
	defer files.Close()
	root, err := openDirs(files, strings.Split(dir, "/"))
	if err != nil {
		return nil, err
	}
	return &restricted{root: root}, nil
}

// openDirs opens a path of directories below root, one at a time, and
// returns the last. None of them may be a symbolic link. Each step looks at
// one name, so a path of k directories costs O(k) system calls; an os.Root
// call per prefix would walk each prefix again. The caller closes the
// result unless it is root.
func openDirs(root *os.Root, names []string) (*os.Root, error) {
	dir := root
	for _, name := range names {
		next, err := openDir(dir, name)
		if dir != root {
			_ = dir.Close()
		}
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

// openDir opens a directory in root that is no symbolic link.
func openDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
	}
	return root.OpenRoot(name)
}

var errNotRegular = errors.New("neither a regular file nor a directory")

// restricted is an @<digest> directory as a loader sees it. os.Root keeps
// every path inside it; a symbolic link and a file that is neither regular
// nor a directory are refused, and the bytes read are counted.
type restricted struct {
	root *os.Root
	read atomic.Int64
}

func (r *restricted) close() { _ = r.root.Close() }

func (r *restricted) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	f, err := r.open(name)
	if err != nil {
		// The error names the whole path, not the component that failed.
		var p *fs.PathError
		if errors.As(err, &p) {
			err = p.Err
		}
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &countingFile{f: f, n: &r.read}, nil
}

func (r *restricted) open(name string) (*os.File, error) {
	if name == "." {
		return openFile(r.root, name)
	}
	names := strings.Split(name, "/")
	dir, err := openDirs(r.root, names[:len(names)-1])
	if err != nil {
		return nil, err
	}
	if dir != r.root {
		defer dir.Close()
	}
	last := names[len(names)-1]
	info, err := dir.Lstat(last)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return openFile(dir, last)
}

// openFile opens a regular file or a directory in root for reading. It
// refuses a file of another kind that replaced the one that Lstat saw: with
// nonBlock a named pipe opens at once instead of waiting for a writer, and
// Stat then refuses it.
func openFile(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
	}
	return f, nil
}

// countingFile is a file whose reads are counted. It offers only what
// fs.File and fs.ReadDirFile need, so that no read passes by the count.
type countingFile struct {
	f *os.File
	n *atomic.Int64
}

func (c *countingFile) Stat() (fs.FileInfo, error) { return c.f.Stat() }
func (c *countingFile) Close() error               { return c.f.Close() }

func (c *countingFile) Read(p []byte) (int, error) {
	n, err := c.f.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func (c *countingFile) ReadDir(n int) ([]fs.DirEntry, error) { return c.f.ReadDir(n) }

// run polls the files every so often until close.
func (ds *documents) run(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		ds.poll()
		select {
		case <-ds.stop:
			return
		case <-t.C:
		}
	}
}

func (ds *documents) close() { ds.stopOnce.Do(func() { close(ds.stop) }) }

// listing is what the walk found in an @<digest> directory: its files with
// size and time of change, which the poll compares, and their names.
type listing struct {
	files string
	names map[string]bool
}

// poll looks for @<digest> directories. Right after the walk it drops the
// documents that are gone, so that the removal uses a fresh walk and waits
// for no preload. It then preloads the documents of a new directory, and of
// one whose files changed, one at a time. A walk that could not read a
// directory removes nothing.
func (ds *documents) poll() {
	found, blind := map[string]listing{}, map[string]bool{}
	ds.walk("", 0, found, blind)
	ds.remove(found, blind)
	for _, dir := range slices.Sorted(maps.Keys(found)) {
		select {
		case <-ds.stop:
			return
		default:
		}
		ds.mu.Lock()
		seen, ok := ds.dirs[dir]
		ds.mu.Unlock()
		if ok && seen == found[dir].files || !ds.preload(dir) {
			continue
		}
		ds.mu.Lock()
		ds.dirs[dir] = found[dir].files
		ds.mu.Unlock()
	}
}

// under reports whether dir is one of the directories that the walk could
// not read, or below one.
func under(dir string, blind map[string]bool) bool {
	for b := range blind {
		if b == "" || dir == b || strings.HasPrefix(dir, b+"/") {
			return true
		}
	}
	return false
}

// remove forgets the directories that the walk did not find. It drops a
// document whose directory the walk did not find once no request has used
// it for removalGrace, and a loaded document whose file it did not find: a
// preload may catch a temporary file of the agent before its rename (spec
// 004). A failed document stays while its directory does, so that its pause
// holds. Below a directory that the walk could not read, nothing goes. A
// directory that appeared between the walk and the removal holds no
// document unused for that long: its documents were loaded after the walk.
func (ds *documents) remove(found map[string]listing, blind map[string]bool) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	for dir := range ds.dirs {
		if _, ok := found[dir]; !ok && !under(dir, blind) {
			delete(ds.dirs, dir)
		}
	}
	for p, d := range ds.byPath {
		l, ok := found[d.dir]
		kept := ok && (l.names[d.name] || d.failure != "")
		if kept || under(d.dir, blind) || !ended(d) || d.users > 0 || ds.now().Sub(d.lastUse) < removalGrace {
			continue
		}
		delete(ds.byPath, p)
		if d.failure != "" {
			ds.failed--
			continue
		}
		ds.loaded--
		ds.sum -= d.size
		if ds.sum <= ds.warnAt {
			ds.warned = false
		}
	}
}

// maxDepth bounds the walk through the directories of groups.
const maxDepth = 64

// walk finds the @<digest> directories below dir and lists their files. It
// follows no symbolic link. A directory that is gone is no error. One that
// it cannot read, or whose files it cannot all list, goes into blind, and
// the walk goes on with the others.
func (ds *documents) walk(dir string, depth int, found map[string]listing, blind map[string]bool) {
	if depth > maxDepth {
		return
	}
	entries, err := os.ReadDir(path.Join(ds.files, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		blind[dir] = true
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub := path.Join(dir, e.Name())
		switch {
		case digestDir.MatchString(e.Name()) && depth > 0:
			l, err := listFiles(path.Join(ds.files, sub))
			found[sub] = l
			if err != nil {
				blind[sub] = true
			}
		case groupName.MatchString(e.Name()):
			ds.walk(sub, depth+1, found, blind)
		}
	}
}

// listFiles lists the files of an @<digest> directory. A file that is gone
// is no error. Another one means that the list may lack files; listFiles
// returns the first.
func listFiles(dir string) (listing, error) {
	l := listing{names: map[string]bool{}}
	var files strings.Builder
	var first error
	_ = fs.WalkDir(os.DirFS(dir), ".", func(p string, f fs.DirEntry, err error) error {
		if err == nil && !f.IsDir() {
			var info fs.FileInfo
			if info, err = f.Info(); err == nil {
				files.WriteString(p + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + info.ModTime().String() + "\n")
				l.names[p] = true
			}
		}
		if !errors.Is(err, fs.ErrNotExist) {
			first = cmp.Or(first, err)
		}
		return nil
	})
	l.files = files.String()
	return l, first
}

// preload loads the documents of this type in an @<digest> directory that
// are not in the cache. It returns false if it could not open the
// directory: the next poll tries again.
func (ds *documents) preload(dir string) bool {
	r, err := ds.open(dir)
	if err != nil {
		return false
	}
	var names []string
	_ = fs.WalkDir(r, ".", func(p string, f fs.DirEntry, err error) error {
		if err == nil && !f.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	var docs []string
	for _, name := range names {
		if ds.is(r, name) {
			docs = append(docs, name)
		}
	}
	r.close()
	for _, name := range docs {
		select {
		case <-ds.stop:
			return false
		default:
		}
		p := dir + "/" + name
		ds.mu.Lock()
		if ds.byPath[p] != nil {
			ds.mu.Unlock()
			continue
		}
		d := &docEntry{path: p, dir: dir, name: name, done: make(chan struct{})}
		ds.byPath[p] = d
		ds.mu.Unlock()
		ds.load(d, true)
	}
	return true
}

// is asks the loader whether a file is a document of its type; a panic
// means no.
func (ds *documents) is(dir fs.FS, name string) (yes bool) {
	defer func() {
		if recover() != nil {
			yes = false
		}
	}()
	return ds.loader.Is(dir, name)
}

// register adds the metrics of the documents.
func (ds *documents) register(r *prometheus.Registry) {
	r.MustRegister(ds.took)
	for _, state := range []string{"loaded", "failed"} {
		r.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "spg_proc_documents", Help: "Documents in the cache, loaded or failed.", ConstLabels: prometheus.Labels{"state": state},
		}, func() float64 {
			ds.mu.Lock()
			defer ds.mu.Unlock()
			if state == "loaded" {
				return float64(ds.loaded)
			}
			return float64(ds.failed)
		}))
	}
}
