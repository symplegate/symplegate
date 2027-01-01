package agent

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"

	"github.com/symplegate/symplegate/internal/agent/config"
	"github.com/symplegate/symplegate/internal/agent/envoy"
	"github.com/symplegate/symplegate/internal/agent/envoy/envoytest"
	"github.com/symplegate/symplegate/internal/agent/status"
)

// newAgent returns an agent next to an Envoy that a test starts.
func newAgent(t *testing.T) (*Agent, *envoytest.Envoy, *buffer) {
	t.Helper()
	e, log := envoytest.New(t), &buffer{}
	return &Agent{
		config: &config.Config{DrainTime: config.Duration(30 * time.Second)},
		report: status.NewReporter(log, time.Now, status.NewMetrics("0.1.0", "1", "1.40.2")),
		envoy:  envoy.New(e.Socket),
	}, e, log
}

func get(h http.Handler, target string, headers ...string) *httptest.ResponseRecorder {
	return request(h, http.MethodGet, target, headers...)
}

func request(h http.Handler, method, target string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestReadiness(t *testing.T) {
	a, e, _ := newAgent(t)
	h := a.endpoints()
	want := func(path string, code int) {
		t.Helper()
		if got := get(h, path).Code; got != code {
			t.Errorf("%s: %d, want %d", path, got, code)
		}
	}
	// Nobody has to probe Envoy for this gauge.
	live := func(n string) {
		t.Helper()
		if body := get(h, "/metrics").Body.String(); !strings.Contains(body, "\nspg_agent_envoy_live "+n+"\n") {
			t.Errorf("spg_agent_envoy_live is not %s in\n%s", n, body)
		}
	}
	want("/healthz", 200)
	want("/ready", 503)
	want("/envoy/ready", 503) // Envoy does not run
	a.ready.Store(true)
	want("/ready", 200)
	e.Start(t)
	live("1")
	want("/envoy/ready", 503) // nothing is confirmed
	a.confirmed.Store(true)
	want("/envoy/ready", 200)
	for name, body := range map[string]string{
		"no listener":        versions("", "v-2"),
		"no public routes":   versions("v-1", ""),
		"only the listeners": `{"stats":[{"name":"listener_manager.lds.version_text","value":"v-1"}]}`,
	} {
		e.Answer("/stats", http.StatusOK, body)
		if code := get(h, "/envoy/ready").Code; code != 503 {
			t.Errorf("%s: %d", name, code)
		}
	}
	live("1")
	e.Answer("/stats", http.StatusOK, versions("v-1", "v-2"))
	want("/envoy/ready", 200)
	if want := "GET /stats?format=json&filter=" + url.QueryEscape(served); !slices.Contains(e.Requests(), want) {
		t.Errorf("requests %q, want %q", e.Requests(), want)
	}
	e.Answer("/ready", http.StatusServiceUnavailable, "PRE_INITIALIZING\n")
	want("/envoy/ready", 503)
	live("0")
	want("/envoy/drain", 404) // on the other address only
	if code := get(a.drainEndpoints(), "/ready").Code; code != 404 {
		t.Errorf("/ready on drainListen: %d", code)
	}
}

// versions is an answer of /stats with those of lds.yaml and of the routes of
// the public listener.
func versions(listeners, routes string) string {
	return fmt.Sprintf(`{"stats":[{"name":"listener_manager.lds.version_text","value":%q},{"name":"http.spg---ingress.rds.spg---ingress.version_text","value":%q}]}`, listeners, routes)
}

// The filter matches the names that Envoy builds from the files of spg.
func TestServed(t *testing.T) {
	data, err := os.ReadFile("../../testdata/render/no-api/bundle.out/envoy/lds.yaml")
	if err != nil {
		t.Fatal(err)
	}
	value := func(key string) string {
		m := regexp.MustCompile(`"` + key + `": "(spg---[^"]*)"`).FindSubmatch(data)
		if m == nil {
			t.Fatalf("lds.yaml has no %s", key)
		}
		return string(m[1])
	}
	for name, want := range map[string]bool{
		"listener_manager.lds.version_text": true, "listener_manager.lds.version": false, "listener_manager.lds.update_time": false,
		"http." + value("stat_prefix") + ".rds." + value("route_config_name") + ".version_text": true,
		"http.sales.rds.sales.version_text":                                                     false, "cluster_manager.cds.version_text": false,
	} {
		if regexp.MustCompile(served).MatchString(name) != want {
			t.Errorf("%s: not %t", name, want)
		}
	}
}

// Envoy answers no check while it compiles modules, and serves.
func TestReadinessOfABusyEnvoy(t *testing.T) {
	a, e, _ := newAgent(t)
	a.config.ConfirmTimeout = config.Duration(time.Minute)
	a.confirmed.Store(true)
	h := a.endpoints()
	e.Start(t)
	check := func(name string, want int) {
		t.Helper()
		start := time.Now()
		if code := get(h, "/envoy/ready").Code; code != want {
			t.Errorf("%s: %d, want %d", name, code, want)
		}
		if d := time.Since(start); d > 900*time.Millisecond {
			t.Errorf("%s: answered after %s", name, d)
		}
	}
	hang := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

	a.changing.Store(true)
	e.Handle("/ready", hang)
	check("busy from the start", 503)
	e.Answer("/ready", http.StatusServiceUnavailable, "INITIALIZING\n")
	check("starting", 503)
	e.Handle("/ready", hang)
	check("busy after it was not ready", 503)
	e.Answer("/ready", http.StatusOK, "LIVE\n")
	check("idle", 200)
	e.Handle("/stats", hang)
	at := a.readiness.at
	check("busy after the first answer", 200)
	e.Handle("/ready", hang)
	check("busy", 200)
	if !a.readiness.at.Equal(at) {
		t.Error("a repeated answer counts as one of Envoy")
	}
	gone, leave := context.WithCancel(t.Context())
	leave()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, http.MethodGet, "/envoy/ready", nil))
	check("busy after a caller who left", 200)
	live := func(want string) {
		t.Helper()
		if body := get(h, "/metrics").Body.String(); !strings.Contains(body, "\nspg_agent_envoy_live "+want+"\n") {
			t.Errorf("spg_agent_envoy_live is not %s", want)
		}
	}
	live("1")
	a.config.ConfirmTimeout = config.Duration(time.Millisecond)
	check("busy for too long", 503)
	a.config.ConfirmTimeout = config.Duration(time.Minute)
	again := func() {
		t.Helper()
		e.Answer("/ready", http.StatusOK, "LIVE\n")
		e.Answer("/stats", http.StatusOK, versions("v-1", "v-2"))
		check("again", 200)
		e.Handle("/ready", hang)
	}
	again()
	a.changing.Store(false)
	check("hanging without a change", 503)
	live("0")
	again()
	a.changing.Store(true)
	e.Stop()
	time.Sleep(10 * time.Millisecond) // file systems count in milliseconds
	e.Start(t)
	check("another Envoy", 503)
	again()
	e.Stop()
	check("ended", 503)
}

func TestEnvoyMetrics(t *testing.T) {
	a, e, _ := newAgent(t)
	h := a.endpoints()
	if code := get(h, "/envoy/metrics").Code; code != 503 {
		t.Errorf("without Envoy: %d", code)
	}
	if code := get(h, "/metrics").Code; code != 200 {
		t.Errorf("/metrics without Envoy: %d", code)
	}
	e.Start(t)
	const body = "# TYPE envoy_x counter\nenvoy_x{} 1\n"
	w := get(h, "/envoy/metrics?filter=secret&format=json")
	if w.Code != 200 || w.Body.String() != body || w.Header().Get("Content-Encoding") != "" || w.Header().Get("Content-Type") != "text/plain; charset=UTF-8" {
		t.Errorf("got %d %q, %v", w.Code, w.Body, w.Header())
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	if families, err := parser.TextToMetricFamilies(w.Body); err != nil || families["envoy_x"] == nil {
		t.Errorf("a parser reads %v, %v", families, err)
	}
	w = get(h, "/envoy/metrics", "Accept-Encoding", "br, gzip;q=0.5")
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("not compressed: %v", w.Header())
	}
	z, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(z); err != nil || string(data) != body {
		t.Errorf("got %q, %v", data, err)
	}
	if want := []string{"GET /stats/prometheus?usedonly", "GET /stats/prometheus?usedonly"}; !slices.Equal(e.Requests(), want) {
		t.Errorf("requests %q, want %q", e.Requests(), want)
	}

	// An answer that Envoy does not finish is not finished here either.
	e.Handle("/stats/prometheus", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("a part was passed on as the whole")
		}
	}()
	get(h, "/envoy/metrics")
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"": false, "gzip": true, "GZIP": true, "deflate, gzip": true, "gzip;q=1.0": true, "gzip; q=0.5": true, "gzip;q=0": false, "gzip; q=0.0": false, "identity": false, "xgzip": false,
	} {
		if acceptsGzip([]string{header}) != want {
			t.Errorf("%q is not %t", header, want)
		}
	}
	if !acceptsGzip([]string{"br", "gzip"}) {
		t.Error("the second header is not read")
	}
}

func TestDrain(t *testing.T) {
	a, e, log := newAgent(t)
	h := a.drainEndpoints()
	start := time.Now()
	if code := get(h, "/envoy/drain").Code; code != 503 || a.draining() || time.Since(start) > 5*time.Second {
		t.Errorf("without Envoy: %d after %s", code, time.Since(start))
	}
	if !strings.Contains(log.String(), `"level":"warning","message":"nobody listens on the admin socket of Envoy","code":"AGENT_ENVOY_UNAVAILABLE"`) {
		t.Errorf("log %s", log)
	}
	e.Start(t)
	a.confirmed.Store(true)
	a.config.DrainTime = config.Duration(300 * time.Millisecond)
	start = time.Now()
	answers := make(chan int)
	for range 2 {
		go func() { answers <- get(h, "/envoy/drain").Code }()
	}
	for !a.draining() {
		time.Sleep(time.Millisecond)
	}
	if code := get(a.endpoints(), "/envoy/ready").Code; code != 503 {
		t.Errorf("/envoy/ready during the drain: %d", code)
	}
	for range 2 {
		if code := <-answers; code != 200 {
			t.Errorf("answer %d", code)
		}
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Errorf("answered after %s", d)
	}
	if code := get(h, "/envoy/drain").Code; code != 200 { // at once
		t.Errorf("after the drain: %d", code)
	}
	drains := func(want int) {
		t.Helper()
		n := 0
		for _, r := range e.Requests() {
			if r == "POST /drain_listeners?graceful" {
				n++
			}
		}
		if n != want {
			t.Errorf("%d requests to drain, want %d", n, want)
		}
	}
	drains(1)
	if strings.Count(log.String(), `"message":"Envoy drains"`) != 1 {
		t.Errorf("log %s", log)
	}
	e.Stop()
	if !a.draining() {
		t.Error("the drain is over because Envoy ended")
	}

	// The next Envoy serves, and drains on its own account.
	time.Sleep(10 * time.Millisecond) // file systems count in milliseconds
	e.Start(t)
	if code := get(a.endpoints(), "/envoy/ready").Code; code != 200 {
		t.Errorf("/envoy/ready of the next Envoy: %d", code)
	}
	if code := get(h, "/envoy/drain").Code; code != 200 {
		t.Errorf("the drain of the next Envoy: %d", code)
	}
	drains(2)
	if err := os.Remove(e.Socket); err != nil {
		t.Error(err)
	}
	if !a.draining() {
		t.Error("the drain is over because the socket is gone")
	}
}

// A busy Envoy drains once it reads the request, so the hook waits.
func TestDrainOfABusyEnvoy(t *testing.T) {
	a, e, log := newAgent(t)
	a.confirmed.Store(true)
	a.config.DrainTime = config.Duration(200 * time.Millisecond)
	a.envoy.Limit = 300 * time.Millisecond
	e.Start(t)
	e.Handle("/drain_listeners", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	h := a.drainEndpoints()

	// The first caller leaves; the drain goes on.
	ctx, leave := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer leave()
	start, w := time.Now(), httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/envoy/drain", nil))
	if d := time.Since(start); w.Code != 503 || d > 250*time.Millisecond {
		t.Errorf("a caller who left: %d after %s", w.Code, d)
	}
	start = time.Now()
	if code := get(a.endpoints(), "/envoy/ready").Code; code != 503 || time.Since(start) > 200*time.Millisecond {
		t.Errorf("/envoy/ready: %d after %s", code, time.Since(start))
	}
	if code := get(h, "/envoy/drain").Code; code != 200 || time.Since(start) < 300*time.Millisecond {
		t.Errorf("/envoy/drain: %d after %s", code, time.Since(start))
	}
	if !a.draining() || strings.Count(strings.Join(e.Requests(), "\n"), "POST /drain_listeners?graceful") != 1 {
		t.Errorf("draining %t, requests %q", a.draining(), e.Requests())
	}
	if !strings.Contains(log.String(), `"no answer of Envoy to /drain_listeners within 300ms","code":"AGENT_ENVOY_UNAVAILABLE"`) {
		t.Errorf("log %s", log)
	}

	// An answer that is no drain is none.
	time.Sleep(10 * time.Millisecond)
	e.Stop()
	e.Start(t)
	e.Answer("/drain_listeners", http.StatusNotFound, "")
	if code := get(h, "/envoy/drain").Code; code != 503 || a.draining() {
		t.Errorf("a wrong answer: %d", code)
	}
}
