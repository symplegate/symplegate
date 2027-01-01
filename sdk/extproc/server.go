package extproc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	"github.com/andreaseri/gatewright/sdk/internal/probe"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// SocketDir holds the sockets of the local services (spec 010, Contract with
// the pod).
const SocketDir = "/var/run/gwr/proc"

// Options are what a service learns from the pod, or from the deployment of a
// service outside it.
type Options struct {
	// Service is the name of the service, e.g. gwr-oas-validation-1-0-0.
	Service string
	// MemoryLimit is the limit of the container in bytes; all budgets follow
	// from it.
	MemoryLimit int64
	// Listen is the address of /ready, /healthz and /metrics, e.g. :8091.
	Listen string
	// Socket is the path of the gRPC socket, SocketDir/<Service>.sock. It is
	// not used with an Address.
	Socket string
	// Address is where a service outside the pod listens for the gateway,
	// e.g. :8443. Such a service has no Loader, because the agent writes the
	// documents into the pod.
	Address string
	// TLSCert and TLSKey are the files with the certificate and the key for
	// the Address. Without them the service speaks plain HTTP/2. TLSClientCA
	// is a file of CA certificates: with it, only a caller with a
	// certificate of one of them gets in. The library reads the files again
	// every minute.
	TLSCert, TLSKey, TLSClientCA string
	// Version is the version of the image, for gwr_proc_build_info.
	Version string
	// Log gets the lines, standard output if nil.
	Log io.Writer
	// Loader reads the documents of the policy, nil for a policy without
	// documents. Files is the directory behind FilesDir; only the tests
	// move it.
	Loader Loader
	Files  string
}

// serviceName is the form of a service name (spec 001).
var serviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// OptionsFromEnv reads the variables GWR_PROC_SERVICE,
// GWR_PROC_MEMORY_LIMIT and GWR_PROC_LISTEN, and for a service outside the pod
// GWR_PROC_ADDRESS, GWR_PROC_TLS_CERT, GWR_PROC_TLS_KEY and
// GWR_PROC_TLS_CLIENT_CA.
func OptionsFromEnv(version string) (Options, error) {
	o := Options{Service: os.Getenv("GWR_PROC_SERVICE"), Listen: os.Getenv("GWR_PROC_LISTEN"), Version: version}
	if !serviceName.MatchString(o.Service) {
		return o, errors.New("GWR_PROC_SERVICE is no service name")
	}
	limit, err := strconv.ParseInt(os.Getenv("GWR_PROC_MEMORY_LIMIT"), 10, 64)
	if err != nil || limit <= 0 {
		return o, errors.New("GWR_PROC_MEMORY_LIMIT is no number of bytes")
	}
	if o.Listen == "" {
		return o, errors.New("GWR_PROC_LISTEN is empty")
	}
	o.MemoryLimit = limit
	o.Socket = filepath.Join(SocketDir, o.Service+".sock")
	for _, v := range []struct {
		name string
		to   *string
	}{
		{"GWR_PROC_ADDRESS", &o.Address}, {tlsVariables[0], &o.TLSCert}, {tlsVariables[1], &o.TLSKey}, {tlsVariables[2], &o.TLSClientCA},
	} {
		set := false
		if *v.to, set = os.LookupEnv(v.name); set && *v.to == "" {
			return o, errors.New(v.name + " is empty")
		}
	}
	return o, nil
}

// check refuses options with which the service would start, but not as the
// platform meant it: without TLS, or open to every caller.
func (o Options) check() error {
	switch {
	case o.Address == "" && o.TLSCert+o.TLSKey+o.TLSClientCA != "":
		return errors.New("GWR_PROC_TLS_CERT, GWR_PROC_TLS_KEY and GWR_PROC_TLS_CLIENT_CA need GWR_PROC_ADDRESS")
	case (o.TLSCert == "") != (o.TLSKey == ""):
		return errors.New("GWR_PROC_TLS_CERT and GWR_PROC_TLS_KEY need each other")
	case o.TLSClientCA != "" && o.TLSCert == "":
		return errors.New("GWR_PROC_TLS_CLIENT_CA needs GWR_PROC_TLS_CERT and GWR_PROC_TLS_KEY")
	case o.Address != "" && o.Loader != nil:
		return errors.New("the policy reads documents, which only the pod of a gateway has: it cannot run with GWR_PROC_ADDRESS")
	}
	return nil
}

// The shares of the memory limit (spec 010, Memory).
const (
	bodyShare  = 4 // a quarter for collected bodies
	checkShare = 4 // a quarter for running checks
	// goShare is what Go's soft memory limit leaves of the container's:
	// a tenth, so the limit is 90 %.
	goShare = 10
)

// configLimit is how many documents of instances the library keeps.
const configLimit = 4096

// The windows of gRPC. A stream that waits for the body budget reads nothing,
// so gRPC holds at most its window for it, outside the budget; without a
// fixed window it grows up to 16 MiB per stream (documented in the source,
// bdp_estimator.go of grpc-go v1.84.0). The window of the connection only
// bounds what is on its way: gRPC opens it again as the bytes arrive.
const (
	window     = 64 << 10
	connWindow = 16 << 20
)

// questionEvery is how often a gateway may ask whether the service is alive.
// Envoy asks before a call that follows 10 s of silence. gRPC allows one
// question in 5 minutes by default and closes the connection at the third that
// comes too early, with every call on it (spec 019, A service of its own). Only
// an answer to a call makes it forget one that came a moment too early, so its
// limit is half of this. The tests shorten it.
var questionEvery = 5 * time.Second

// handshakeTime is how long a new connection may take to begin. A stop of gRPC
// waits for such connections before it tells the others to end, by default for
// up to 2 minutes, and everyone who reaches the address can open one and say
// nothing. The tests shorten it.
var handshakeTime = 3 * time.Second

// connectionAge is how long a connection to an address takes new calls, give or
// take a tenth. Kubernetes picks a pod for each connection, so without an end
// new replicas get nothing from a gateway that is connected. gRPC closes the
// connection once its calls have ended. The tests shorten it.
var connectionAge = 5 * time.Minute

// stopTime is how long running streams and checks may go on after
// SIGTERM. Kubernetes stops Envoy before the services of its pod, so streams
// have mostly ended by then (spec 011). The tests shorten it.
var stopTime = 10 * time.Second

// listenSocket opens the socket; a test looks at /ready meanwhile.
var listenSocket = listen

// Main runs a service as the pod starts it: it reads the variables, sets
// Go's soft memory limit and serves until SIGTERM. It returns the exit code.
// With the argument --probe it starts nothing and asks the service that runs
// in the same container whether it is ready: 0 if it is, otherwise 1.
func Main(version string, configure Configure, loader Loader) int {
	switch args := os.Args[1:]; {
	case slices.Equal(args, []string{"--probe"}):
		if err := probe.Ready(os.Getenv("GWR_PROC_LISTEN")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case len(args) > 0:
		fmt.Fprintf(os.Stderr, "the only argument is --probe, got %q\n", args)
		return 2
	}
	o, err := mainOptions(version, loader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	debug.SetMemoryLimit(goLimit(o.MemoryLimit))
	if err := serve(o, configure, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// mainOptions are the options with which Main serves.
func mainOptions(version string, loader Loader) (Options, error) {
	o, err := OptionsFromEnv(version)
	o.Loader = loader
	return o, err
}

// goLimit is Go's soft memory limit for a container limit: 90 %.
func goLimit(limit int64) int64 { return limit - limit/goShare }

// serve runs the service until SIGTERM, or an interrupt when it runs by hand.
func serve(o Options, configure Configure, web net.Listener) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return run(ctx, o, configure, web)
}

// Run serves the policy until ctx ends. It returns once the service has
// stopped. Unlike Main, it changes nothing for the whole process.
func Run(ctx context.Context, o Options, configure Configure) error {
	return run(ctx, o, configure, nil)
}

// Service is the ext_proc service of a policy without its socket and
// endpoints. Run serves one; the log test calls one directly, because the
// offline job of CI has no loopback (spec 003, How the rule is enforced).
type Service struct{ s *server }

// NewService returns the service of a policy. Its lines go to o.Log.
func NewService(o Options, configure Configure) (*Service, error) {
	if o.MemoryLimit <= 0 {
		return nil, errors.New("no memory limit")
	}
	out := o.Log
	if out == nil {
		out = os.Stdout
	}
	s := newServer(configure, o.MemoryLimit)
	s.service, s.logs = o.Service, newLogBuffer(out, logSize)
	files := o.Files
	if files == "" {
		files = FilesDir
	}
	s.documents = newDocuments(o.Loader, files, o.MemoryLimit, s.now, s.event)
	if o.Loader != nil {
		go s.documents.run(pollEvery)
	}
	return &Service{s}, nil
}

// Process serves one stream.
func (v *Service) Process(stream procv3.ExternalProcessor_ProcessServer) error {
	return v.s.process(stream)
}

// Stop waits for the running checks, writes stopped and empties the buffer
// of the lines, all within stopTime.
func (v *Service) Stop() {
	deadline := time.Now().Add(stopTime)
	done := make(chan struct{})
	go func() {
		v.s.running.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Until(flushFrom(deadline))):
	}
	v.s.stop(deadline)
}

// flushFrom is when the stop gives up on running checks, so that a tenth
// of stopTime is left to write stopped and the buffer (spec 010, Logs and
// metrics).
func flushFrom(deadline time.Time) time.Time { return deadline.Add(-stopTime / 10) }

// stop writes stopped and empties the buffer of the lines until the
// deadline.
func (s *server) stop(deadline time.Time) {
	s.documents.close()
	s.event(policylog.Info, "stopped", "the service stopped", nil)
	s.logs.close(deadline)
}

// run is Run with a listener for the HTTP endpoints, which the tests pass.
func run(ctx context.Context, o Options, configure Configure, web net.Listener) error {
	if err := o.check(); err != nil {
		return err
	}
	options := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(math.MaxInt), grpc.StaticStreamWindowSize(window), grpc.StaticConnWindowSize(connWindow),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: questionEvery / 2, PermitWithoutStream: true}), grpc.ConnectionTimeout(handshakeTime),
	}
	if o.Address != "" {
		options = append(options, grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionAge: connectionAge}))
	}
	var certs *certificates
	if o.TLSCert != "" {
		var err error
		if certs, err = newCertificates(o); err != nil {
			return err
		}
		options = append(options, grpc.Creds(certs.credentials()))
	}
	v, err := NewService(o, configure)
	if err != nil {
		return err
	}
	s := v.s
	defer s.logs.close(time.Now()) // ends the writer after an error; after a stop, nothing
	defer s.documents.close()      // ends the poll after an error
	registry := prometheus.NewRegistry()
	s.register(registry, o)

	ready := &atomic.Bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	web, err = listenWeb(o.Listen, web)
	if err != nil {
		return err
	}
	endpoints := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = endpoints.Serve(web) }()
	defer func() { _ = endpoints.Close() }()

	gateway, err := o.listen()
	if err != nil {
		return err
	}
	g := grpc.NewServer(options...)
	procv3.RegisterExternalProcessorServer(g, s)
	served := make(chan error, 1)
	go func() { served <- g.Serve(gateway) }()
	if certs != nil {
		done := make(chan struct{})
		defer close(done)
		go certs.watch(done, certificatesEvery, s.event)
	}
	about := map[string]any{"version": o.Version}
	if o.Address != "" { // a misspelt variable shows here
		about["address"], about["tls"], about["clientCertificates"] = gateway.Addr().String(), o.TLSCert != "", o.TLSClientCA != ""
	}
	s.event(policylog.Info, "started", "the service started", about)
	ready.Store(true)

	select {
	case err := <-served:
		s.stop(time.Now().Add(stopTime))
		return fmt.Errorf("the gRPC server stopped: %w", err)
	case <-ctx.Done():
	}
	ready.Store(false)
	deadline := time.Now().Add(stopTime)
	stopped := make(chan struct{})
	go func() {
		g.GracefulStop()
		s.running.Wait() // checks that outlived their streams
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Until(flushFrom(deadline))):
		g.Stop()
	}
	s.stop(deadline)
	return nil
}

// newServer returns a server whose lines go nowhere; NewService gives it
// its name and its output.
func newServer(configure Configure, limit int64) *server {
	s := &server{
		bodies:  newBudget(limit / bodyShare),
		checks:  newBudget(limit / checkShare),
		logs:    newLogBuffer(nil, 0),
		metrics: newMetrics(),
		now:     time.Now,
	}
	s.documents = newDocuments(nil, FilesDir, limit, s.now, s.event)
	s.configs = newConfigs(configure, configLimit, s.instanceLog)
	s.observe = s.write
	return s
}

func listenWeb(address string, given net.Listener) (net.Listener, error) {
	if given != nil {
		return given, nil
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("the endpoints cannot listen on %s: %w", address, err)
	}
	return l, nil
}

// listen opens the address for the gateway, or the socket.
func (o Options) listen() (net.Listener, error) {
	if o.Address == "" {
		return listenSocket(o.Socket)
	}
	l, err := net.Listen("tcp", o.Address)
	if err != nil {
		return nil, fmt.Errorf("the service cannot listen on %s: %w", o.Address, err)
	}
	return l, nil
}

// listen opens the socket of the service. A socket file that an earlier
// container left behind is removed first, and the socket gets mode 0660, so
// that Envoy's group can connect (spec 010, Contract with the pod).
func listen(path string) (net.Listener, error) {
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("%s is there and is no socket", path)
	default:
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// register adds the metrics of the library to a registry.
func (s *server) register(r *prometheus.Registry, o Options) {
	r.MustRegister(s.metrics.requests, s.metrics.duration, prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "gwr_proc_log_dropped_total", Help: "Lines dropped because the buffer was full.",
	}, func() float64 { return float64(s.logs.dropped.Load()) }))
	s.documents.register(r)
	r.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "gwr_proc_build_info", Help: "Always 1, with the service and its version.",
		ConstLabels: prometheus.Labels{"service": o.Service, "version": o.Version},
	}, func() float64 { return 1 }))
	for name, b := range map[string]*budget{"body": s.bodies, "check": s.checks} {
		labels := prometheus.Labels{"budget": name}
		r.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "gwr_proc_reserved_bytes", Help: "Bytes reserved now.", ConstLabels: labels,
		}, func() float64 { return float64(b.reserved()) }))
		r.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "gwr_proc_budget_bytes", Help: "Size of the budget.", ConstLabels: labels,
		}, func() float64 { return float64(b.size) }))
	}
}
