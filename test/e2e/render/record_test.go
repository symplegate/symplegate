package render_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The trial of spec 019 records what the pages show (The documentation tests itself,
// rule 3): each answer of its table and the line of each policy for the first request.
// The files lie below site/examples/external-policies/trial/ of the clone. Times, IDs,
// durations and the digests of the modules that the trial built stand there as fixed
// values, so that a file changes only when an answer or a line does.

// recordUpdate is how the files are written again.
const recordUpdate = "SPG_UPDATE_GOLDEN=1 make e2e-validators writes them"

// recording says that the trial writes its files in place of comparing them.
var recording = os.Getenv("SPG_UPDATE_GOLDEN") == "1"

// The fixed values of a recorded file. The correlation ID is that of the pages on
// log formats, the trace ID that of the W3C recommendation.
const (
	fixedTime        = "2027-01-15T10:42:07.123Z"
	fixedRequest     = "8d0f6c3e-5b2a-4e7f-9a1c-3d4b5e6f7a8b"
	fixedCorrelation = "order-4711"
	fixedTrace       = "4bf92f3577b34da6a3ce929d0e0e4736"
	fixedDuration    = "0.4"
)

var (
	recordTime     = regexp.MustCompile(`"time":"[^"]*"`)
	recordRequest  = regexp.MustCompile(`"requestId":"[^"]*"`)
	recordCorrelat = regexp.MustCompile(`"correlationId":"[^"]*"`)
	recordTrace    = regexp.MustCompile(`"traceId":"[^"]*"`)
	recordDuration = regexp.MustCompile(`"durationMs":[0-9.eE+-]+`)
)

// recorder compares or writes the files of the trial.
type recorder struct {
	t   *testing.T
	dir string
	// digests maps the digest of a module that the trial built to the digest in the
	// definition as it lies in the repository.
	digests map[string]string
	files   []string
}

// newRecorder returns a recorder for the files below dir.
func newRecorder(t *testing.T, dir string, digests map[string]string) *recorder {
	t.Helper()
	if recording {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	return &recorder{t: t, dir: dir, digests: digests}
}

// fixed returns text with the fixed values.
func (r *recorder) fixed(text string) string {
	text = recordTime.ReplaceAllString(text, `"time":"`+fixedTime+`"`)
	text = recordRequest.ReplaceAllString(text, `"requestId":"`+fixedRequest+`"`)
	text = recordCorrelat.ReplaceAllString(text, `"correlationId":"`+fixedCorrelation+`"`)
	text = recordTrace.ReplaceAllString(text, `"traceId":"`+fixedTrace+`"`)
	text = recordDuration.ReplaceAllString(text, `"durationMs":`+fixedDuration)
	for built, committed := range r.digests {
		text = strings.ReplaceAll(text, built, committed)
	}
	return text
}

// record compares the file name with text, or writes it.
func (r *recorder) record(name, text string) {
	r.t.Helper()
	r.files = append(r.files, name)
	file := filepath.Join(r.dir, filepath.FromSlash(name))
	text = r.fixed(text)
	if recording {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			r.t.Fatal(err)
		}
		return
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != text {
		r.t.Errorf("%s differs from what the trial recorded, or is missing; %s:\n%s", file, recordUpdate, text)
	}
}

// answer records a request and its answer as one file of HTTP: the request line, the
// headers that the trial set and the body, then the status, the headers that a page
// shows and the body of the answer.
func (r *recorder) answer(name string, req request, got response) {
	r.t.Helper()
	var b strings.Builder
	host := req.host
	if host == "" {
		host = "invoices.example.com"
	}
	fmt.Fprintf(&b, "%s %s HTTP/1.1\nhost: %s\n", req.method, req.path, host)
	for _, h := range req.headers {
		fmt.Fprintf(&b, "%s: %s\n", h[0], h[1])
	}
	fmt.Fprintf(&b, "\n%s\n\nHTTP/1.1 %d %s\n", req.body, got.status, http.StatusText(got.status))
	for _, h := range slices.Sorted(func(yield func(string) bool) {
		for k := range got.header {
			if k == "Content-Type" || k == "Retry-After" || strings.HasPrefix(k, "X-Demo-") {
				if !yield(k) {
					return
				}
			}
		}
	}) {
		fmt.Fprintf(&b, "%s: %s\n", strings.ToLower(h), got.header.Get(h))
	}
	fmt.Fprintf(&b, "\n%s\n", bytes.TrimSuffix(got.body, []byte("\n")))
	r.record("answers/"+name+".http", b.String())
}

// line records the line of a policy, as the JSON that it wrote.
func (r *recorder) line(policy, text string) {
	r.t.Helper()
	r.record("lines/"+policy+".json", text+"\n")
}

// done fails the test for a file below the directory that the trial did not record.
func (r *recorder) done() {
	r.t.Helper()
	err := filepath.WalkDir(r.dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(r.dir, path)
		if !slices.Contains(r.files, filepath.ToSlash(rel)) {
			r.t.Errorf("%s is no file that the trial records; %s", path, recordUpdate)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
}

// rawLines returns the JSON of the lines of a file in which a field has a value, as
// they were written: behind Envoy's prefix for a Wasm policy.
func rawLines(file, field, value string) []string {
	data, _ := os.ReadFile(file)
	var out []string
	for line := range bytes.Lines(data) {
		at, fields := bytes.IndexByte(line, '{'), map[string]any{}
		if at >= 0 && json.Unmarshal(line[at:], &fields) == nil && fields[field] == value {
			out = append(out, string(bytes.TrimRight(line[at:], "\n")))
		}
	}
	return out
}
