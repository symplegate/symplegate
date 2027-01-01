package extproc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"golang.org/x/net/http2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/symplegate/symplegate/sdk/policylog"
)

// socketDir returns a short directory: a socket path has at most 104
// characters on macOS.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "spg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// service runs the library as the pod does, with the endpoints on a Unix
// socket, so that a test needs no port.
type service struct {
	// address is where a service outside the pod listens.
	socket, web, address string
	out                  *output
	stop                 context.CancelFunc
	// err is what run returned once done is closed.
	done chan struct{}
	err  error
}

func startService(t *testing.T, dir string, p *policy) *service {
	t.Helper()
	return startWith(t, dir, Options{Socket: filepath.Join(dir, "spg-test-1-0-0.sock")}, p)
}

// startWith is startService with options that say where the service listens.
func startWith(t *testing.T, dir string, o Options, p *policy) *service {
	t.Helper()
	s := &service{socket: o.Socket, web: filepath.Join(dir, "web.sock"), out: &output{}, done: make(chan struct{})}
	web, err := net.Listen("unix", s.web)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	o.Service, o.MemoryLimit, o.Version, o.Log = "spg-test-1-0-0", limit, "1.0.0", s.out
	go func() {
		defer close(s.done)
		s.err = run(ctx, o, func(*policylog.Document) (Instance, error) { return p, nil }, web)
	}()
	t.Cleanup(func() {
		cancel()
		<-s.done
	})
	eventually(t, "the service is ready", func() bool {
		code, _ := s.get(t, "/ready")
		select {
		case <-s.done:
			t.Fatalf("the service ended: %v", s.err)
		default:
		}
		return code == 200
	})
	if o.Address != "" {
		eventually(t, "the line of the start", func() bool {
			for _, l := range eventsOf(decoded(t, s.out), "started") {
				s.address, _ = l["data"].(map[string]any)["address"].(string)
			}
			return s.address != ""
		})
	}
	return s
}

func (s *service) get(t *testing.T, path string) (int, string) {
	t.Helper()
	// Nobody answers if the service has ended.
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.web)
	}}}
	resp, err := c.Get("http://service" + path)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestService checks the contract with the pod: a socket file of an earlier
// container is removed, the socket has mode 0660, the endpoints answer, and
// the gRPC server takes a body of any size in one message.
func TestService(t *testing.T) {
	dir := socketDir(t)
	old, err := net.Listen("unix", filepath.Join(dir, "spg-test-1-0-0.sock"))
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = old.Close() // the file stays, as after a restart of the container
	s := startService(t, dir, &policy{})

	info, err := os.Stat(s.socket)
	if err != nil || info.Mode().Perm() != 0o660 || info.Mode().Type() != fs.ModeSocket {
		t.Fatalf("the socket is %v, %v", info.Mode(), err)
	}
	if code, _ := s.get(t, "/healthz"); code != 200 {
		t.Errorf("/healthz: %d", code)
	}
	code, metrics := s.get(t, "/metrics")
	for _, want := range []string{
		`spg_proc_build_info{service="spg-test-1-0-0",version="1.0.0"} 1`,
		`spg_proc_budget_bytes{budget="body"} 6.7108864e+07`,
		`spg_proc_budget_bytes{budget="check"} 6.7108864e+07`,
		`spg_proc_reserved_bytes{budget="body"} 0`,
		`spg_proc_log_dropped_total 0`,
	} {
		if code != 200 || !strings.Contains(metrics, want) {
			t.Errorf("/metrics has no %s:\n%s", want, metrics)
		}
	}

	conn, err := grpc.NewClient("unix:"+s.socket, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(1<<30)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	large := body(6 << 20) // behind a size limit Envoy sends the body in one message
	ctx := metadata.AppendToOutgoingContext(context.Background(), configKey, document(func(c *policylog.Context) { c.MaxRequestBytes = 8 << 20 }))
	stream, err := procv3.NewExternalProcessorClient(conn).Process(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*procv3.ProcessingRequest{requestHeaders(false, length(len(large))...), requestBody(large, true)} {
		if err := stream.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	var got []byte
	for {
		m, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if b := m.GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse(); b != nil {
			if b.GetEndOfStream() {
				break
			}
			got = append(got, b.GetBody()...)
		}
	}
	if !bytes.Equal(got, large) {
		t.Errorf("%d bytes came back, want %d", len(got), len(large))
	}
	_ = stream.CloseSend()
	_, metrics = s.get(t, "/metrics")
	for _, want := range []string{
		`spg_proc_requests_total{api="billing:invoices",code="",mode="reject",policy="spg-oas-validation",result="passed"} 1`,
		`spg_proc_check_duration_seconds_count{api="billing:invoices",policy="spg-oas-validation"} 1`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("/metrics has no %s:\n%s", want, metrics)
		}
	}

	s.stop()
	select {
	case <-s.done:
		if s.err != nil {
			t.Fatal(s.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not stop")
	}
	if _, err := os.Lstat(s.socket); err == nil {
		t.Error("the socket is still there after the stop")
	}
	s.out.mu.Lock()
	defer s.out.mu.Unlock()
	var seen []string
	for raw := range bytes.Lines(s.out.buf.Bytes()) {
		line := map[string]any{}
		if json.Unmarshal(raw, &line) != nil {
			t.Fatalf("no JSON: %s", raw)
		}
		seen = append(seen, line["event"].(string))
		if line["event"] == "started" && line["data"].(map[string]any)["version"] != "1.0.0" {
			t.Errorf("the line %s", raw)
		}
	}
	if e := strings.Join(seen, " "); e != "started policy stopped" {
		t.Errorf("events %s", e)
	}
}

func TestSocketPathTaken(t *testing.T) {
	dir := socketDir(t)
	path := filepath.Join(dir, "spg-test-1-0-0.sock")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := &output{}
	o := Options{Service: "spg-test-1-0-0", MemoryLimit: limit, Socket: path, Log: out}
	web, err := net.Listen("unix", filepath.Join(dir, "web.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), o, nil, web); err == nil || !strings.Contains(err.Error(), "no socket") {
		t.Errorf("a file at the path of the socket: %v", err)
	}
	time.Sleep(50 * time.Millisecond) // the writer would have written a line by now
	if got := decoded(t, out); len(got) != 0 {
		t.Errorf("lines without a socket: %v", got)
	}
	if b, _ := os.ReadFile(path); string(b) != "x" {
		t.Error("the file was changed")
	}
}

// TestRunStopsThePoll checks that a Run that fails ends the poll of the
// documents.
func TestRunStopsThePoll(t *testing.T) {
	old := pollEvery
	pollEvery = 10 * time.Millisecond
	t.Cleanup(func() { pollEvery = old })
	dir := socketDir(t)
	path := filepath.Join(dir, "spg-test-1-0-0.sock")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil { // the listen fails
		t.Fatal(err)
	}
	web, err := net.Listen("unix", filepath.Join(dir, "web.sock"))
	if err != nil {
		t.Fatal(err)
	}
	files, l := t.TempDir(), &loader{}
	o := Options{Service: "spg-test-1-0-0", MemoryLimit: limit, Socket: path, Log: &output{}, Loader: l, Files: files}
	if err := run(context.Background(), o, nil, web); err == nil {
		t.Fatal("run did not fail")
	}
	writeFile(t, files, docDir+"/openapi.yaml", "doc 1.0.0")
	time.Sleep(100 * time.Millisecond)
	if n := l.count("openapi.yaml"); n != 0 {
		t.Errorf("%d loads after run returned", n)
	}
}

// TestFilesDir checks that a service reads the documents below FilesDir
// unless a test moves them.
func TestFilesDir(t *testing.T) {
	v, err := NewService(Options{Service: "spg-test-1-0-0", MemoryLimit: limit, Log: &output{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Stop()
	if got := v.s.documents.files; got != FilesDir {
		t.Errorf("the documents are read below %q", got)
	}
}

func TestOptionsFromEnv(t *testing.T) {
	for _, c := range []struct {
		service, memory, listen string
		ok                      bool
	}{
		{"spg-oas-validation-1-0-0", "536870912", ":8091", true},
		{"", "536870912", ":8091", false},
		{"../etc", "536870912", ":8091", false},
		{"spg-oas-validation-1-0-0", "512Mi", ":8091", false},
		{"spg-oas-validation-1-0-0", "0", ":8091", false},
		{"spg-oas-validation-1-0-0", "536870912", "", false},
	} {
		t.Setenv("SPG_PROC_SERVICE", c.service)
		t.Setenv("SPG_PROC_MEMORY_LIMIT", c.memory)
		t.Setenv("SPG_PROC_LISTEN", c.listen)
		o, err := OptionsFromEnv("1.0.0")
		if (err == nil) != c.ok {
			t.Errorf("%v: %v", c, err)
			continue
		}
		if c.ok && (o.Socket != "/var/run/spg/proc/spg-oas-validation-1-0-0.sock" || o.MemoryLimit != 536870912 || o.Listen != ":8091") {
			t.Errorf("the options are %+v", o)
		}
	}
}

// dial connects to the socket of a service as Envoy does.
func dial(t *testing.T, socket string) procv3.ExternalProcessorClient {
	t.Helper()
	conn, err := grpc.NewClient("unix:"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(1<<30)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return procv3.NewExternalProcessorClient(conn)
}

// open starts a stream with a document and its first messages.
func open(t *testing.T, client procv3.ExternalProcessorClient, doc string, messages ...*procv3.ProcessingRequest) procv3.ExternalProcessor_ProcessClient {
	t.Helper()
	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(context.Background(), configKey, doc))
	t.Cleanup(cancel)
	stream, err := client.Process(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range messages {
		if err := stream.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	return stream
}

// TestWindows checks that the gRPC server keeps fixed windows: a stream that
// waits for the body budget then holds at most 64 KiB outside it.
func TestWindows(t *testing.T) {
	s := startService(t, socketDir(t), &policy{})
	conn, err := net.Dial("unix", s.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, http2.ClientPreface); err != nil {
		t.Fatal(err)
	}
	f := http2.NewFramer(conn, conn)
	if err := f.WriteSettings(); err != nil {
		t.Fatal(err)
	}
	var stream, connection uint32
	for stream == 0 || connection == 0 {
		frame, err := f.ReadFrame()
		if err != nil {
			t.Fatalf("stream window %d, connection window %d: %v", stream, connection, err)
		}
		switch frame := frame.(type) {
		case *http2.SettingsFrame:
			if v, ok := frame.Value(http2.SettingInitialWindowSize); ok {
				stream = v
			}
		case *http2.WindowUpdateFrame:
			if frame.StreamID == 0 {
				connection = 65535 + frame.Increment
			}
		}
	}
	if stream != 64<<10 || connection != 16<<20 {
		t.Errorf("the windows are %d and %d", stream, connection)
	}
}

// TestStopTime checks that the service stops after stopTime even if a
// check never ends.
func TestStopTime(t *testing.T) {
	old := stopTime
	stopTime = 100 * time.Millisecond
	t.Cleanup(func() { stopTime = old })
	never := make(chan struct{})
	p := &policy{check: func(context.Context, *Request) (Outcome, error) {
		<-never // ignores ctx, as kin-openapi does
		return Outcome{}, nil
	}}
	s := startService(t, socketDir(t), p)
	t.Cleanup(func() { close(never) })
	open(t, dial(t, s.socket), document(func(c *policylog.Context) { c.TimeoutMs = 5000 }), requestHeaders(true))
	eventually(t, "the check runs", func() bool { return len(p.requests()) == 1 })
	s.stop()
	select {
	case <-s.done:
		if s.err != nil {
			t.Fatal(s.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the service waits for a check that never ends")
	}
}

// TestReadyAfterTheSocket checks the start: /ready answers 200 only once the
// socket is open (spec 010, Contract with the pod).
func TestReadyAfterTheSocket(t *testing.T) {
	dir := socketDir(t)
	web := &service{web: filepath.Join(dir, "web.sock")}
	var before atomic.Int32
	t.Cleanup(func() { listenSocket = listen })
	listenSocket = func(path string) (net.Listener, error) {
		code, _ := web.get(t, "/ready")
		before.Store(int32(code))
		return listen(path)
	}
	startService(t, dir, &policy{})
	if code := before.Load(); code != 503 {
		t.Errorf("/ready answered %d before the socket was open", code)
	}
}

// TestMainSetsTheGoLimit checks that Main sets Go's soft memory limit before
// it serves. An address that cannot be listened on ends it right after.
func TestMainSetsTheGoLimit(t *testing.T) {
	old := debug.SetMemoryLimit(math.MaxInt64)
	t.Cleanup(func() { debug.SetMemoryLimit(old) })
	t.Setenv("SPG_PROC_SERVICE", "spg-test-1-0-0")
	t.Setenv("SPG_PROC_MEMORY_LIMIT", strconv.Itoa(512*mib))
	t.Setenv("SPG_PROC_LISTEN", "no address")
	arguments(t)
	if code := Main("1.0.0", func(*policylog.Document) (Instance, error) { return &policy{}, nil }, nil); code != 1 {
		t.Errorf("Main returned %d", code)
	}
	if got := debug.SetMemoryLimit(-1); got != goLimit(512*mib) {
		t.Errorf("Go's soft memory limit is %d", got)
	}
}

// arguments sets those of the program, which in a test are the flags of go
// test.
func arguments(t *testing.T, args ...string) {
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = append([]string{"spg-test"}, args...)
}

// TestMainProbe asks a service with --probe: while it starts, while it serves
// and after its end (spec 016, criterion 14). Main itself starts nothing.
func TestMainProbe(t *testing.T) {
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// Only the address: --probe needs no other variable.
	t.Setenv("SPG_PROC_LISTEN", web.Addr().String())
	arguments(t, "--probe")
	ask := func() int { return Main("1.0.0", nil, nil) }
	before := -1
	t.Cleanup(func() { listenSocket = listen })
	listenSocket = func(path string) (net.Listener, error) {
		before = ask()
		return listen(path)
	}
	limit := debug.SetMemoryLimit(-1)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error)
	o := Options{Service: "spg-test-1-0-0", MemoryLimit: 256 * mib, Socket: filepath.Join(socketDir(t), "spg-test-1-0-0.sock"), Log: &output{}}
	go func() {
		done <- run(ctx, o, func(*policylog.Document) (Instance, error) { return &policy{}, nil }, web)
	}()
	eventually(t, "the service is ready", func() bool { return ask() == 0 })
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if before != 1 {
		t.Errorf("before the socket was open: %d", before)
	}
	if code := ask(); code != 1 {
		t.Errorf("after the end of the service: %d", code)
	}
	if got := debug.SetMemoryLimit(-1); got != limit {
		t.Errorf("Main has set Go's soft memory limit to %d", got)
	}
}

// TestMainRefusesArguments checks that a mistake does not start a second
// service beside the one that runs.
func TestMainRefusesArguments(t *testing.T) {
	for _, args := range [][]string{{"-probe"}, {"probe"}, {"--probe", "x"}, {""}} {
		arguments(t, args...)
		if code := Main("1.0.0", nil, nil); code != 2 {
			t.Errorf("%q: %d", args, code)
		}
	}
}

// TestMainOptions checks that Main serves with its loader.
func TestMainOptions(t *testing.T) {
	t.Setenv("SPG_PROC_SERVICE", "spg-test-1-0-0")
	t.Setenv("SPG_PROC_MEMORY_LIMIT", strconv.Itoa(512*mib))
	t.Setenv("SPG_PROC_LISTEN", ":8091")
	l := &loader{}
	if o, err := mainOptions("1.0.0", l); err != nil || o.Loader != l {
		t.Errorf("options %v, %v", o, err)
	}
}

func TestGoLimit(t *testing.T) {
	if got := goLimit(512 * mib); got != 483183821 {
		t.Errorf("Go's limit for 512 MiB is %d", got)
	}
}
