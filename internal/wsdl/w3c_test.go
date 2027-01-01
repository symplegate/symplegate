package wsdl_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jacoelho/xsd"
	"github.com/jacoelho/xsd/xsderrors"
)

// The W3C suite for XSD 1.0 (spec 010, acceptance criterion 17). The test
// downloads the suite at a fixed commit and runs the XSD library on it with
// its defaults, as the counts of the criterion were measured. The suite may
// be copied but not changed (W3C Document License), so it is not stored in
// the repository.
const (
	suiteCommit = "3d686a51975b4136fc957e1f006aefbe85a8a410"
	suiteURL    = "https://github.com/w3c/xsdtests/archive/" + suiteCommit + ".tar.gz"
	suitePrefix = "xsdtests-" + suiteCommit + "/"
	// suiteHash is the h1 hash of go.sum over the files, named
	// xsdtests/<path>. GitHub keeps the files of an archive, not its
	// compressed bytes.
	suiteHash  = "h1:APM5TG5aJsGLzFSNm1SWuGbwWtFyijJZ46bpaovXRho="
	suiteFiles = 42264
	suiteBytes = 128 << 20

	schemaTests, schemaMatches     = 14393, 14190
	instanceTests, instanceMatches = 25068, 24788

	xsdModule       = "github.com/jacoelho/xsd"
	recordedLibrary = "testdata/w3c/library"
)

// TestW3CSuiteRecorded runs in every go test, without network: the library
// in use must be the one the suite last passed with.
func TestW3CSuiteRecorded(t *testing.T) {
	data, err := os.ReadFile(recordedLibrary)
	if err != nil {
		t.Fatal(err)
	}
	recorded, current := strings.TrimSpace(string(data)), libraryLine(t)
	if recorded != current {
		t.Errorf("the W3C suite last passed with %q, the build uses %q: run make xsd-suite", recorded, current)
	}
}

// TestW3CSuiteWorkflow: the workflow of the suite runs on every change of
// what decides its verdict, itself and the make target it runs included.
// A path filter skips it otherwise, and a broken edit of either would show
// only at the next update of the library.
func TestW3CSuiteWorkflow(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/xsd-suite.yml")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".github/workflows/xsd-suite.yml", "Makefile", "go.sum", "internal/wsdl/testdata/w3c/library", "internal/wsdl/w3c_test.go"}
	blocks := strings.Split(string(data), "paths:\n")[1:]
	if len(blocks) != 2 {
		t.Fatalf("%d path filters, want 2 (pull_request and push)", len(blocks))
	}
	for i, b := range blocks {
		var paths []string
		for _, line := range strings.Split(b, "\n") {
			p, ok := strings.CutPrefix(strings.TrimSpace(line), "- ")
			if !ok {
				break
			}
			paths = append(paths, p)
		}
		slices.Sort(paths)
		if !slices.Equal(paths, want) {
			t.Errorf("path filter %d: %v, want %v", i+1, paths, want)
		}
	}
}

// libraryLine names the XSD library of the build as go.sum does.
func libraryLine(t *testing.T) string {
	t.Helper()
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("no build information")
	}
	for _, m := range info.Deps {
		if m.Path != xsdModule {
			continue
		}
		if m.Replace != nil {
			m = m.Replace
		}
		return fmt.Sprintf("%s %s %s", m.Path, m.Version, m.Sum)
	}
	t.Fatalf("the build does not hold %s", xsdModule)
	return ""
}

func TestW3CSuite(t *testing.T) {
	if os.Getenv("SPG_XSD_SUITE") != "1" {
		t.Skip("downloads the W3C suite: run make xsd-suite")
	}
	files := fetchSuite(t)
	r := runSuite(t, files)
	t.Logf("schema tests: %d of %d match; instance tests: %d of %d match", r.schemaMatches, r.schemaTests, r.instanceMatches, r.instanceTests)
	slices.Sort(r.mismatches)
	for _, m := range r.mismatches[:min(50, len(r.mismatches))] {
		t.Log(m)
	}
	if r.schemaTests != schemaTests || r.instanceTests != instanceTests {
		t.Fatalf("the suite holds %d schema and %d instance tests, want %d and %d", r.schemaTests, r.instanceTests, schemaTests, instanceTests)
	}
	if r.schemaMatches < schemaMatches || r.instanceMatches < instanceMatches {
		t.Fatalf("%d schema and %d instance tests match, want at least %d and %d", r.schemaMatches, r.instanceMatches, schemaMatches, instanceMatches)
	}
	if err := os.WriteFile(recordedLibrary, []byte(libraryLine(t)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fetchSuite downloads the suite and reads its files into memory: writing
// 42,264 files to disk takes ten times as long.
func fetchSuite(t *testing.T) map[string][]byte {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(suiteURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", suiteURL, resp.Status)
	}
	z, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	var total int64
	tr := tar.NewReader(z)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, ok := strings.CutPrefix(h.Name, suitePrefix)
		switch {
		case !ok:
			t.Fatalf("%s lies outside %s", h.Name, suitePrefix)
		case h.Typeflag == tar.TypeDir:
			if name = strings.TrimSuffix(name, "/"); name != "" && !fs.ValidPath(name) {
				t.Fatalf("directory %q", h.Name)
			}
			continue
		case h.Typeflag != tar.TypeReg:
			t.Fatalf("%s is no regular file", h.Name)
		case !fs.ValidPath(name):
			t.Fatalf("file %q", h.Name)
		case len(files) == suiteFiles:
			t.Fatalf("more than %d files", suiteFiles)
		}
		total += h.Size
		if h.Size < 0 || total > suiteBytes {
			t.Fatalf("more than %d bytes", suiteBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	sum := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(sum, "%x  xsdtests/%s\n", sha256.Sum256(files[name]), name)
	}
	if got := "h1:" + base64.StdEncoding.EncodeToString(sum.Sum(nil)); got != suiteHash {
		t.Fatalf("the suite has hash %s, want %s", got, suiteHash)
	}
	return files
}

// The parts of the suite's metadata that the test reads.
type (
	link struct {
		Href string `xml:"http://www.w3.org/1999/xlink href,attr"`
	}
	suiteIndex struct {
		Sets []link `xml:"testSetRef"`
	}
	testSet struct {
		Name    string      `xml:"name,attr"`
		Version string      `xml:"version,attr"`
		Groups  []testGroup `xml:"testGroup"`
	}
	testGroup struct {
		Name      string      `xml:"name,attr"`
		Version   string      `xml:"version,attr"`
		Schema    *suiteTest  `xml:"schemaTest"`
		Instances []suiteTest `xml:"instanceTest"`
	}
	suiteTest struct {
		Name     string     `xml:"name,attr"`
		Version  string     `xml:"version,attr"`
		Schemas  []link     `xml:"schemaDocument"`
		Instance link       `xml:"instanceDocument"`
		Expected []expected `xml:"expected"`
	}
	expected struct {
		Validity string `xml:"validity,attr"`
		Version  string `xml:"version,attr"`
	}
)

// forXSD10 tells whether a test set, group or test applies to XSD 1.0: it
// names no version, or 1.0 among its versions.
func forXSD10(version string) bool {
	return version == "" || slices.Contains(strings.Fields(version), "1.0")
}

// expectation is the expected result for XSD 1.0: the one for version 1.0,
// else the one without a version. Only valid and invalid count; "" leaves
// the test out.
func expectation(es []expected) string {
	i := slices.IndexFunc(es, func(e expected) bool { return e.Version == "1.0" })
	if i < 0 {
		i = slices.IndexFunc(es, func(e expected) bool { return e.Version == "" })
	}
	if i < 0 || (es[i].Validity != "valid" && es[i].Validity != "invalid") {
		return ""
	}
	return es[i].Validity
}

// outcome is the library's verdict. An unsupported feature matches nothing.
func outcome(err error) string {
	switch {
	case err == nil:
		return "valid"
	case xsderrors.IsUnsupported(err):
		return "unsupported"
	default:
		return "invalid"
	}
}

type suiteResult struct {
	schemaTests, schemaMatches     int
	instanceTests, instanceMatches int
	mismatches                     []string
}

func (r *suiteResult) add(other suiteResult) {
	r.schemaTests += other.schemaTests
	r.schemaMatches += other.schemaMatches
	r.instanceTests += other.instanceTests
	r.instanceMatches += other.instanceMatches
	r.mismatches = append(r.mismatches, other.mismatches...)
}

// suiteSources builds each schema document of the suite once, named
// file:///xsdtests/<path>, and resolves locations among them in memory.
type suiteSources struct {
	files   map[string][]byte
	sources sync.Map // path to func() xsd.SchemaSource
}

func (s *suiteSources) source(p string) xsd.SchemaSource {
	once, _ := s.sources.LoadOrStore(p, sync.OnceValue(func() xsd.SchemaSource {
		return xsd.Bytes("file:///xsdtests/"+p, s.files[p])
	}))
	return once.(func() xsd.SchemaSource)()
}

func (s *suiteSources) resolve(base, location string) (xsd.SchemaSource, error) {
	b, err := url.Parse(base)
	if err != nil {
		return xsd.SchemaSource{}, xsderrors.ErrSchemaNotFound
	}
	l, err := url.Parse(location)
	if err != nil {
		return xsd.SchemaSource{}, xsderrors.ErrSchemaNotFound
	}
	u := b.ResolveReference(l)
	p, ok := strings.CutPrefix(u.Path, "/xsdtests/")
	if u.Scheme != "file" || u.Host != "" || !ok {
		return xsd.SchemaSource{}, xsderrors.ErrSchemaNotFound
	}
	if _, ok := s.files[p]; !ok {
		return xsd.SchemaSource{}, xsderrors.ErrSchemaNotFound
	}
	return s.source(p), nil
}

type groupJob struct {
	set     testSet
	setPath string
	group   testGroup
}

func runSuite(t *testing.T, files map[string][]byte) suiteResult {
	t.Helper()
	var index suiteIndex
	if err := xml.Unmarshal(files["suite.xml"], &index); err != nil {
		t.Fatal(err)
	}
	var jobs []groupJob
	for _, ref := range index.Sets {
		setPath := path.Clean(ref.Href)
		var set testSet
		if err := xml.Unmarshal(files[setPath], &set); err != nil {
			t.Fatalf("%s: %v", setPath, err)
		}
		if !forXSD10(set.Version) {
			continue
		}
		for _, g := range set.Groups {
			if forXSD10(g.Version) {
				jobs = append(jobs, groupJob{set: set, setPath: setPath, group: g})
			}
		}
	}
	src := &suiteSources{files: files}
	results := make([]suiteResult, len(jobs))
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				results[i] = runGroup(src, jobs[i])
			}
		})
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()
	var total suiteResult
	for _, r := range results {
		total.add(r)
	}
	return total
}

// runGroup compiles the schema test of a group and validates its instance
// tests against it. An instance without a compiled schema is a mismatch.
func runGroup(src *suiteSources, job groupJob) suiteResult {
	var r suiteResult
	id := func(test string) string { return job.set.Name + "/" + job.group.Name + "/" + test }
	dir := path.Dir(job.setPath)
	var engine *xsd.Engine
	if st := job.group.Schema; st != nil {
		got := "missing"
		roots := make([]xsd.SchemaSource, 0, len(st.Schemas))
		for _, doc := range st.Schemas {
			p := path.Join(dir, doc.Href)
			if _, ok := src.files[p]; !ok {
				roots = nil
				break
			}
			roots = append(roots, src.source(p).WithResolver(src.resolve))
		}
		if roots != nil {
			var err error
			engine, err = xsd.Compile(roots...)
			got = outcome(err)
		}
		if want := expectation(st.Expected); want != "" && forXSD10(st.Version) {
			r.schemaTests++
			if got == want {
				r.schemaMatches++
			} else {
				r.mismatches = append(r.mismatches, fmt.Sprintf("schema %s: %s, want %s", id(st.Name), got, want))
			}
		}
	}
	for _, it := range job.group.Instances {
		want := expectation(it.Expected)
		if want == "" || !forXSD10(it.Version) {
			continue
		}
		r.instanceTests++
		got := "no schema"
		if engine != nil {
			got = "missing"
			if data, ok := src.files[path.Join(dir, it.Instance.Href)]; ok {
				got = outcome(engine.Validate(bytes.NewReader(data)))
			}
		}
		if got == want {
			r.instanceMatches++
		} else {
			r.mismatches = append(r.mismatches, fmt.Sprintf("instance %s: %s, want %s", id(it.Name), got, want))
		}
	}
	return r
}

// TestW3CSuiteRules checks the counting rules offline: the counts of the
// criterion hold only under them.
func TestW3CSuiteRules(t *testing.T) {
	for v, want := range map[string]bool{"": true, "1.0": true, "1.0 1.1": true, "1.1": false, "1.1 1.0": true, "XSD-1.0": false} {
		if forXSD10(v) != want {
			t.Errorf("forXSD10(%q) = %v", v, !want)
		}
	}
	cases := []struct {
		es   []expected
		want string
	}{
		{[]expected{{"invalid", ""}, {"valid", "1.0"}}, "valid"},
		{[]expected{{"valid", "1.1"}, {"invalid", ""}}, "invalid"},
		{[]expected{{"valid", "1.1"}}, ""},
		{[]expected{{"indeterminate", "1.0"}, {"valid", ""}}, ""},
		{[]expected{{"notKnown", ""}}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := expectation(c.es); got != c.want {
			t.Errorf("expectation(%v) = %q, want %q", c.es, got, c.want)
		}
	}
	unsupported := xsderrors.New(xsderrors.CodeUnsupportedRedefine, "redefine", nil)
	for err, want := range map[error]string{
		nil:         "valid",
		unsupported: "unsupported",
		xsderrors.New(xsderrors.CodeSchemaReference, "reference", nil): "invalid",
	} {
		if got := outcome(err); got != want {
			t.Errorf("outcome(%v) = %q, want %q", err, got, want)
		}
	}
}
