package status

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func TestReport(t *testing.T) {
	var log bytes.Buffer
	now := time.Date(2027, 6, 1, 2, 0, 0, 5000, time.FixedZone("", 7200))
	m := NewMetrics("0.1.0", "1", "1.40.2")
	r := NewReporter(&log, func() time.Time { return now }, m)
	if r.Last() != nil {
		t.Errorf("last %v", r.Last())
	}
	r.Info("the agent runs", "version", "0.1.0", "gateway", "")
	r.Report(&Problem{Code: Registry, Warning: true, Text: "no answer"})
	r.Report(&Problem{Code: EnvoyRejected, Text: `refused "x"`, Digest: "sha256:a", Revision: "3f2c", File: "envoy/lds.yaml", Credential: "a.b"})
	r.Report(&Problem{Code: EnvoyRejected, Text: "again"})
	want := `{"time":"2027-06-01T00:00:00.000005Z","level":"info","message":"the agent runs","version":"0.1.0"}
{"time":"2027-06-01T00:00:00.000005Z","level":"warning","message":"no answer","code":"AGENT_REGISTRY"}
{"time":"2027-06-01T00:00:00.000005Z","level":"error","message":"refused \"x\"","code":"AGENT_ENVOY_REJECTED","digest":"sha256:a","revision":"3f2c","file":"envoy/lds.yaml","credential":"a.b"}
{"time":"2027-06-01T00:00:00.000005Z","level":"error","message":"again","code":"AGENT_ENVOY_REJECTED"}
`
	if log.String() != want {
		t.Errorf("got\n%s\nwant\n%s", log.String(), want)
	}
	if last := r.Last(); last.Code != EnvoyRejected || last.At.Format(time.RFC3339Nano) != "2027-06-01T00:00:00Z" {
		t.Errorf("last %+v", last)
	}
	got := httptest.NewRecorder()
	promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}).ServeHTTP(got, httptest.NewRequest("GET", "/metrics", nil))
	for _, line := range []string{
		`spg_agent_build_info{envoy="1.40.2",formats="1",version="0.1.0"} 1`, "spg_agent_envoy_live 0",
		`spg_agent_errors_total{code="AGENT_ENVOY_REJECTED"} 2`, `spg_agent_errors_total{code="AGENT_REGISTRY"} 1`,
	} {
		if !strings.Contains(got.Body.String(), "\n"+line+"\n") {
			t.Errorf("no line %s in\n%s", line, got.Body)
		}
	}
	// Whoever pushes a bundle can choose a part of a text.
	log.Reset()
	long := strings.Repeat("x", 1999) + "é" + "y"
	r.Info(long, "file", long, "short", long[:2000])
	if cut := long[:1999] + " ..."; log.String() != fmt.Sprintf(`{"time":"2027-06-01T00:00:00.000005Z","level":"info","message":%q,"file":%q,"short":%q}`+"\n", cut, cut, long[:1999]+"\ufffd") {
		t.Errorf("got\n%s", log.String())
	}
	if got := (&Problem{Code: Config, Text: "x"}).Error(); got != "AGENT_CONFIG: x" {
		t.Error(got)
	}
}

func TestStatus(t *testing.T) {
	m := NewMetrics("0.1.0", "1", "1.40.2")
	lines := func() string {
		w := httptest.NewRecorder()
		promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		var out []string
		for line := range strings.Lines(w.Body.String()) {
			if strings.HasPrefix(line, "spg_agent_") && !strings.HasPrefix(line, "spg_agent_build_info") && !strings.HasPrefix(line, "spg_agent_apply_duration") {
				out = append(out, strings.TrimPrefix(line, "spg_agent_"))
			}
		}
		return strings.Join(out, "")
	}
	const always = `apply_total{result="applied"} 0
apply_total{result="refused"} 0
apply_total{result="rejected"} 0
`
	const others = `envoy_live 0
in_sync 0
registry_throttled_total 0
`
	if got, want := lines(), always+"credentials_missing 0\n"+others; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	s := &Status{InSync: true, Desired: &Bundle{Digest: "sha256:b", Revision: "r"},
		Applied:      &Bundle{Digest: "sha256:a", At: time.Unix(7, 0), Slice: &Slice{}},
		Certificates: []Certificate{{"upstream/a", time.Unix(1803902400, 0)}, {"upstream/b", time.Unix(5, 0)}}}
	s.Credentials.Missing = []string{"x", "y"}
	m.SetStatus(s)
	want := always + `bundle_info{digest="sha256:a",revision="",state="applied"} 1
bundle_info{digest="sha256:b",revision="r",state="desired"} 1
certificate_expiry_timestamp_seconds{credential="upstream/a"} 1.8039024e+09
certificate_expiry_timestamp_seconds{credential="upstream/b"} 5
credentials_missing 2
envoy_live 0
in_sync 1
last_apply_timestamp_seconds 7
registry_throttled_total 0
slice 0
`
	if got := lines(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	s.Applied.Slice, s.NextSlice = &Slice{1, time.Unix(3, 0)}, &Slice{2, time.Unix(9, 0)}
	for _, line := range []string{"slice 1\n", "slice_from_timestamp_seconds 3\n", "next_slice_timestamp_seconds 9\n"} {
		if got := lines(); !strings.Contains(got, line) {
			t.Errorf("no line %q in\n%s", line, got)
		}
	}
}
