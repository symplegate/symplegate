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
		`gwr_agent_build_info{envoy="1.40.2",formats="1",version="0.1.0"} 1`, "gwr_agent_envoy_live 0",
		`gwr_agent_errors_total{code="AGENT_ENVOY_REJECTED"} 2`, `gwr_agent_errors_total{code="AGENT_REGISTRY"} 1`,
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

func TestCredentials(t *testing.T) {
	m := NewMetrics("0.1.0", "1", "1.40.2")
	lines := func() string {
		w := httptest.NewRecorder()
		promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		var out []string
		for line := range strings.Lines(w.Body.String()) {
			if strings.HasPrefix(line, "gwr_agent_cert") || strings.HasPrefix(line, "gwr_agent_cred") {
				out = append(out, line)
			}
		}
		return strings.Join(out, "")
	}
	m.Credentials(2, map[string]time.Time{"upstream/a": time.Unix(1803902400, 0), "upstream/b": time.Unix(5, 0)})
	if got := lines(); got != "gwr_agent_certificate_expiry_timestamp_seconds{credential=\"upstream/a\"} 1.8039024e+09\ngwr_agent_certificate_expiry_timestamp_seconds{credential=\"upstream/b\"} 5\ngwr_agent_credentials_missing 2\n" {
		t.Errorf("got\n%s", got)
	}
	m.Credentials(0, nil)
	if got := lines(); got != "gwr_agent_credentials_missing 0\n" {
		t.Errorf("got\n%s", got)
	}
}
