package agent

import (
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/status"
)

// endpoints are those on listen (spec 004, Endpoints).
func (a *Agent) endpoints() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) { answer(w, a.ready.Load()) })
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /envoy/ready", func(w http.ResponseWriter, _ *http.Request) { answer(w, a.envoyReady()) })
	metrics := promhttp.HandlerFor(a.report.Registry, promhttp.HandlerOpts{})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		a.serves() // sets gwr_agent_envoy_live, also where nothing probes Envoy
		metrics.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /envoy/metrics", a.envoyMetrics)
	mux.HandleFunc("GET /status", a.answerStatus)
	mux.HandleFunc("POST /sync", a.answerSync)
	return mux
}

// syncEvery is the shortest time between two calls of /sync.
const syncEvery = 5 * time.Second

type syncLimit struct {
	mu   sync.Mutex
	last time.Time
}

// answerSync lets the loop ask for the tag and the credentials at once. It reads
// nothing of the request.
func (a *Agent) answerSync(w http.ResponseWriter, _ *http.Request) {
	a.sync.mu.Lock()
	defer a.sync.mu.Unlock()
	if !a.sync.last.IsZero() && time.Since(a.sync.last) < syncEvery {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	a.sync.last = time.Now()
	select {
	case a.syncs <- struct{}{}:
	default: // the loop has not taken the last one yet
	}
	w.WriteHeader(http.StatusAccepted)
}

// answerStatus answers with what the loop said last, and with what Envoy says
// now.
func (a *Agent) answerStatus(w http.ResponseWriter, _ *http.Request) {
	s := *a.report.Status()
	s.Envoy.Live, s.Envoy.Confirmed = a.live(), a.confirmed.Load()
	s.LastError = a.report.Last()
	data, err := json.Marshal(s, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		answer(w, false)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(data, '\n'))
}

// drainEndpoints are those on drainListen.
func (a *Agent) drainEndpoints() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /envoy/drain", func(w http.ResponseWriter, r *http.Request) { answer(w, a.drainEnvoy(r.Context())) })
	return mux
}

func answer(w http.ResponseWriter, ok bool) {
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}

// readyLimit is how long Envoy may take for a check of its readiness: half of
// what the probe of the kubelet allows, which counts the way to the agent as
// well (spec 011, Containers).
const readyLimit = 500 * time.Millisecond

// served are the two files without which Envoy answers no host. An Envoy that
// refuses one of them at its start is LIVE nevertheless.
const served = `^(listener_manager\.lds|http\.[a-z0-9-]+\.rds\.gwr---ingress)\.version_text$`

// readiness is the last answer of Envoy to a check.
type readiness struct {
	mu   sync.Mutex
	last bool
	at   time.Time
	// of is the start of the Envoy that gave it.
	of time.Time
}

// envoyReady reports whether Envoy may get requests.
func (a *Agent) envoyReady() bool {
	return a.serves() && a.confirmed.Load() && !a.draining()
}

// live reports whether Envoy's /ready answers 200.
func (a *Agent) live() bool {
	_, live := a.ask()
	return live
}

// serves reports whether Envoy answers requests, as far as it says so.
func (a *Agent) serves() bool {
	serves, _ := a.ask()
	return serves
}

// ask asks Envoy for both. It goes on without its caller: one who leaves early is
// no answer of Envoy.
func (a *Agent) ask() (serves, live bool) {
	ctx, cancel := context.WithTimeout(context.Background(), readyLimit)
	defer cancel()
	started, _ := a.envoy.Started()
	live, err := a.envoy.Ready(ctx)
	versions := 0
	if live {
		var stats envoy.Stats
		stats, err = a.envoy.Stats(ctx, served)
		for _, version := range stats.Texts {
			if version != "" {
				versions++
			}
		}
	}
	r := &a.readiness
	r.mu.Lock()
	defer r.mu.Unlock()
	if errors.Is(err, context.DeadlineExceeded) && r.last && a.changing.Load() &&
		started.Equal(r.of) && time.Since(r.at) < time.Duration(a.config.ConfirmTimeout) {
		// Envoy compiles new modules on the thread that answers here, and
		// serves requests meanwhile.
		return true, true
	}
	a.report.EnvoyLive.Set(map[bool]float64{true: 1}[live])
	r.last, r.at, r.of = err == nil && versions == 2, time.Now(), started
	return r.last, live
}

// envoyMetrics passes on Envoy's own metrics. The query of the caller stays
// here.
func (a *Agent) envoyMetrics(w http.ResponseWriter, r *http.Request) {
	body, contentType, err := a.envoy.Prometheus(r.Context())
	if err != nil {
		answer(w, false)
		return
	}
	defer body.Close()
	// A client that stops reading would keep its connection to Envoy.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Vary", "Accept-Encoding")
	out, end := io.Writer(w), func() error { return nil }
	if acceptsGzip(r.Header.Values("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		out, end = z, z.Close
	}
	if _, err := io.Copy(out, body); err != nil {
		// Without it the client would take a part for the whole.
		panic(http.ErrAbortHandler)
	}
	_ = end()
}

// acceptsGzip reads the headers Accept-Encoding of a request.
func acceptsGzip(headers []string) bool {
	for part := range strings.SplitSeq(strings.Join(headers, ","), ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			q := strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(params), " ", ""), "q=")
			return strings.Trim(q, "0.") != "" || q == ""
		}
	}
	return false
}

// drain is the shutdown of Envoy that its preStop hook asks for (spec 004,
// Shutdown).
type drain struct {
	mu sync.Mutex
	// last is nil before the first drain.
	last *drainRun
	// stop ends the change that runs, nil if none does.
	stop func()
}

// guard keeps the function that ends a change, nil at its end. It returns false
// if no change may begin, because Envoy drains.
func (a *Agent) guard(stop func()) bool {
	a.drain.mu.Lock()
	defer a.drain.mu.Unlock()
	if stop != nil && a.drainingLocked() {
		return false
	}
	a.drain.stop = stop
	return true
}

// drainRun is one drain, for everybody who asks for it.
type drainRun struct {
	// of is the start of the Envoy that drains.
	of time.Time
	// over is closed at the end. down then says that Envoy did not run.
	over chan struct{}
	down bool
}

// draining reports whether Envoy drains or has drained. An Envoy that started
// later serves again.
func (a *Agent) draining() bool {
	a.drain.mu.Lock()
	defer a.drain.mu.Unlock()
	return a.drainingLocked()
}

func (a *Agent) drainingLocked() bool {
	if a.drain.last == nil {
		return false
	}
	started, err := a.envoy.Started()
	return err != nil || started.Equal(a.drain.last.of)
}

// drainEnvoy tells Envoy to drain unless it does already, and returns once the
// drain is over, or false if Envoy does not run.
func (a *Agent) drainEnvoy(ctx context.Context) bool {
	a.drain.mu.Lock()
	if !a.drainingLocked() {
		started, _ := a.envoy.Started()
		a.drain.last = &drainRun{of: started, over: make(chan struct{})}
		if a.drain.stop != nil {
			a.drain.stop()
		}
		// Envoy drains also if the caller is gone meanwhile.
		go a.runDrain(a.drain.last)
	}
	run := a.drain.last
	a.drain.mu.Unlock()
	select {
	case <-run.over:
		return !run.down
	case <-ctx.Done():
		return false
	}
}

func (a *Agent) runDrain(run *drainRun) {
	defer close(run.over)
	if err := a.envoy.Drain(context.Background()); err != nil {
		a.report.Report(unavailable(err))
		if !errors.Is(err, envoy.ErrSilent) {
			run.down = true
			a.drain.mu.Lock()
			a.drain.last = nil
			a.drain.mu.Unlock()
			return
		}
		// Envoy reads the request as soon as it is free, and serves until then.
	}
	a.report.Info("Envoy drains")
	time.Sleep(time.Duration(a.config.DrainTime))
}

// unavailable is the problem for an admin interface that does not answer.
func unavailable(err error) *status.Problem {
	return &status.Problem{Code: status.EnvoyUnavailable, Warning: true, Text: err.Error()}
}
