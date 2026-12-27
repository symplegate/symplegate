package extproc

import (
	"errors"
	"io/fs"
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

	"github.com/andreaseri/gatewright/internal/policylog"
)

// FilesDir is where the agent writes the documents, and how a configuration
// names them (spec 003, Data files).
const FilesDir = "/etc/gwr/files/"

// Loader reads the documents of one type (spec 010, Documents). The library
// calls it from one goroutine per load.
type Loader interface {
	// Is reports whether a file is a document of this type, for the
	// preload: openapi at the top level, or the root element
	// wsdl:definitions.
	Is(dir fs.FS, name string) bool
	// Load reads a document and the files it refers to. dir is the
	// document's @<digest> directory and nothing else. An error may name
	// its place with a method Position() (file string, line int); its text
	// is logged.
	Load(dir fs.FS, name string) (Document, error)
}

// Document is a loaded document. The policy keeps what it derives from it
// with it, so that a configuration that changes only in other values loads
// nothing again.
type Document interface {
	// Version is info.version, or empty: the library then names the
	// digest.
	Version() string
	// Bytes estimates the memory that the document holds.
	Bytes() int64
}

// WithDocument is an Instance that checks against a document. DocumentPath
// is the path as its configuration states it; Request.Document is then the
// loaded document.
type WithDocument interface{ DocumentPath() string }

// The times of the cache, variables for the tests.
var (
	pollEvery    = 2 * time.Second
	failurePause = 60 * time.Second
	removalGrace = 30 * time.Second // the default drainTime of the agent (spec 004)
)

// maxReason is the length of a reason in a line of document_failed.
const maxReason = 1024

const documentFailure = "the document could not be loaded"

var (
	digestDir = regexp.MustCompile(`^@[0-9a-f]{12}$`)
	groupName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// splitPath splits the path of a document into its @<digest> directory and
// the path inside it, both relative to FilesDir. ok is false for a path of
// another form (spec 010, Documents).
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

// docEntry is a path in the cache. done is closed once its load has ended;
// doc, version, size and failure are fixed then. The other fields are
// guarded by documents.mu.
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
			Name: "gwr_proc_document_load_seconds", Help: "Time to load a document.",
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
		data := map[string]any{"path": FilesDir + d.path, "bytes": bytes, "ms": ms(took)}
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
			data["document"] = cmpOr(d.version, d.digest())
		} else {
			d.failedAt = ds.now()
			if !d.retried {
				ds.failed++
			}
			level, event, message = policylog.Error, "document_failed", d.failure
			delete(data, "bytes")
			delete(data, "ms")
			if file != "" {
				data["file"], data["line"] = file, line
			}
		}
		d.lastUse = ds.now()
		close(d.done)
		ds.mu.Unlock()
		ds.took.Observe(took.Seconds())
		ds.event(level, event, message, data)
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
			doc, d.failure = nil, policylog.Crash(r)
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
		d.failure = reason(err.Error())
		return nil, 0, file, line
	}
	d.version, d.size = doc.Version(), max(doc.Bytes(), 0)
	return doc, 0, "", 0
}

// reason shortens the text of an error to maxReason bytes of valid UTF-8.
func reason(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= maxReason {
		return s
	}
	cut := maxReason
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// open opens an @<digest> directory below the files. No component of its
// path may be a symbolic link.
func (ds *documents) open(dir string) (*restricted, error) {
	files, err := os.OpenRoot(ds.files)
	if err != nil {
		return nil, err
	}
	defer files.Close()
	parts := strings.Split(dir, "/")
	for i := range parts {
		info, err := files.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errNotRegular
		}
	}
	root, err := files.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &restricted{root: root}, nil
}

var errNotRegular = errors.New("neither a regular file nor a directory")

// restricted is an @<digest> directory as a loader sees it. os.Root keeps
// every path inside it; a symbolic link and a file that is neither regular
// nor a directory are refused, and the bytes read are countingFile.
type restricted struct {
	root *os.Root
	read atomic.Int64
}

func (r *restricted) close() { _ = r.root.Close() }

func (r *restricted) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if name != "." {
		parts := strings.Split(name, "/")
		for i := range parts {
			info, err := r.root.Lstat(strings.Join(parts[:i+1], "/"))
			if err != nil {
				return nil, err
			}
			last := i == len(parts)-1
			if !info.IsDir() && (!last || !info.Mode().IsRegular()) {
				return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
			}
		}
	}
	f, err := r.root.Open(name)
	if err != nil {
		return nil, err
	}
	// Again for a file that was replaced since Lstat.
	if info, err := f.Stat(); err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
	}
	return &countingFile{f: f, n: &r.read}, nil
}

// countingFile is a file whose reads are countingFile. It offers only what fs.File
// and fs.ReadDirFile need, so that no read passes by the count.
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

// run polls the files until close.
func (ds *documents) run() {
	t := time.NewTicker(pollEvery)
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

// poll looks for @<digest> directories. It preloads the documents of a new
// one, and of one whose files changed, one at a time, and drops the
// documents whose directory is gone once no request has used them for
// removalGrace.
func (ds *documents) poll() {
	found := map[string]string{}
	ds.walk("", 0, found)
	dirs := make([]string, 0, len(found))
	for dir := range found {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		select {
		case <-ds.stop:
			return
		default:
		}
		ds.mu.Lock()
		seen, ok := ds.dirs[dir]
		ds.mu.Unlock()
		if !ok || seen != found[dir] {
			ds.preload(dir)
		}
		ds.mu.Lock()
		ds.dirs[dir] = found[dir]
		ds.mu.Unlock()
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	for dir := range ds.dirs {
		if _, ok := found[dir]; !ok {
			delete(ds.dirs, dir)
		}
	}
	for p, d := range ds.byPath {
		if _, ok := found[d.dir]; ok || !ended(d) || d.users > 0 || ds.now().Sub(d.lastUse) < removalGrace {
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

// walk finds the @<digest> directories below dir, with a list of their
// files: path, size and time of change. It follows no symbolic link.
func (ds *documents) walk(dir string, depth int, found map[string]string) {
	if depth > maxDepth {
		return
	}
	entries, err := os.ReadDir(path.Join(ds.files, dir))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub := path.Join(dir, e.Name())
		switch {
		case digestDir.MatchString(e.Name()) && depth > 0:
			var list strings.Builder
			_ = fs.WalkDir(os.DirFS(path.Join(ds.files, sub)), ".", func(p string, f fs.DirEntry, err error) error {
				if err != nil || f.IsDir() {
					return nil
				}
				if info, err := f.Info(); err == nil {
					list.WriteString(p + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + info.ModTime().String() + "\n")
				}
				return nil
			})
			found[sub] = list.String()
		case groupName.MatchString(e.Name()):
			ds.walk(sub, depth+1, found)
		}
	}
}

// preload loads the documents of this type in an @<digest> directory that
// are not in the cache.
func (ds *documents) preload(dir string) {
	r, err := ds.open(dir)
	if err != nil {
		return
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
			return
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
			Name: "gwr_proc_documents", Help: "Documents in the cache, loaded or failed.", ConstLabels: prometheus.Labels{"state": state},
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
