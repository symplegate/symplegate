// Command helper stands in for what surrounds a gateway in the cluster tests
// of spec 011 and the Compose tests of spec 016. Without arguments it is a
// local service; "backend" is the upstream of the APIs; "client" runs one
// check from another pod or container and prints its result as one line of
// JSON; "--probe" is the health check of its image, as in every image of a
// release.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"

	"github.com/symplegate/symplegate/internal/probe"
)

func main() {
	if len(os.Args) < 2 {
		service()
		return
	}
	switch os.Args[1] {
	case "backend":
		backend()
	case "--probe":
		if err := probe.Ready(os.Getenv("SPG_PROC_LISTEN")); err != nil {
			fatal(err)
		}
	case "client":
		out, err := client(os.Args[2:])
		if err != nil {
			out = map[string]any{"error": err.Error()}
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
	default:
		fmt.Fprintf(os.Stderr, "helper: unknown mode %q\n", os.Args[1])
		os.Exit(2)
	}
}

const procDir = "/var/run/spg/proc"

// service is a local service as spec 011 defines it: its socket in the
// proc volume with mode 0660, and /ready, /healthz and /metrics on
// SPG_PROC_LISTEN. It lets every message pass and counts the requests.
// /checks reports what it can reach in the pod, /open whether a connection to
// an address opens, and /crash ends it.
func service() {
	name := os.Getenv("SPG_PROC_SERVICE")
	socket := filepath.Join(procDir, name+".sock")
	_ = os.Remove(socket) // left by an earlier run of the container
	l, err := net.Listen("unix", socket)
	if err != nil {
		fatal(err)
	}
	if err := os.Chmod(socket, 0o660); err != nil {
		fatal(err)
	}
	var requests atomic.Int64
	server := grpc.NewServer()
	procv3.RegisterExternalProcessorServer(server, &processor{requests: &requests})
	go func() { _ = server.Serve(l) }()

	agentGone := watchAgent()
	go func() {
		terms := make(chan os.Signal, 1)
		signal.Notify(terms, syscall.SIGTERM)
		<-terms
		// The order of spec 011, Start order: Envoy and the agent have
		// stopped before a service gets its signal. The watch asks every
		// 50 ms, so the agent may have ended since it asked last.
		now := time.Now().UnixMilli()
		gone, agentListens := agentGone.Load(), listens("127.0.0.1:8081")
		if gone == 0 && !agentListens {
			gone = now
		}
		line, _ := json.Marshal(map[string]any{"sigterm": now, "agentGone": gone, "agentListens": agentListens, "envoyListens": listens("127.0.0.1:8080")})
		fmt.Println(string(line))
		os.Exit(0)
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "spg_helper_requests_total %d\n", requests.Load())
	})
	mux.HandleFunc("GET /checks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(checks(socket))
	})
	mux.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"open": dialable(r.FormValue("address"))})
	})
	mux.HandleFunc("GET /crash", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Println("crash")
		os.Exit(3)
	})
	fatal(http.ListenAndServe(os.Getenv("SPG_PROC_LISTEN"), mux))
}

// watchAgent returns when the agent stopped answering on its port, in
// milliseconds since 1970, after it had answered once; 0 while it answers.
func watchAgent() *atomic.Int64 {
	var gone atomic.Int64
	go func() {
		seen := false
		for {
			up := listens("127.0.0.1:8081")
			switch {
			case up:
				seen = true
				gone.Store(0)
			case seen && gone.Load() == 0:
				gone.Store(time.Now().UnixMilli())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return &gone
}

func listens(address string) bool {
	c, err := net.DialTimeout("tcp", address, 200*time.Millisecond)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// checks are the rights of spec 011, criteria 5 and 17, as the service sees
// them: true means it can.
func checks(own string) map[string]any {
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	out := map[string]any{
		"generated":      exists("/etc/envoy/generated"),
		"adminSocket":    exists("/var/run/envoy/admin.sock"),
		"token":          exists("/var/run/secrets/kubernetes.io/serviceaccount/token") || exists("/var/run/secrets/spg/vault/token"),
		"writeRoot":      writes("/helper-was-here"),
		"writeTmp":       writes("/tmp/helper-was-here"),
		"writeProc":      writes(filepath.Join(procDir, "helper-was-here")),
		"otherSockets":   0,
		"replacedOthers": false,
	}
	entries, _ := os.ReadDir(procDir)
	for _, e := range entries {
		path := filepath.Join(procDir, e.Name())
		if path == own || !strings.HasSuffix(path, ".sock") {
			continue
		}
		out["otherSockets"] = out["otherSockets"].(int) + 1
		if os.Remove(path) == nil || os.Rename(own, path) == nil {
			out["replacedOthers"] = true
		}
	}
	return out
}

func writes(path string) bool {
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		return false
	}
	_ = os.Remove(path)
	return true
}

// processor lets every message of ext_proc pass unchanged.
type processor struct {
	procv3.UnimplementedExternalProcessorServer
	requests *atomic.Int64
}

func (p *processor) Process(stream procv3.ExternalProcessor_ProcessServer) error {
	headers := &procv3.HeadersResponse{}
	for {
		in, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var out *procv3.ProcessingResponse
		switch r := in.GetRequest().(type) {
		case *procv3.ProcessingRequest_RequestHeaders:
			p.requests.Add(1)
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: headers}}
		case *procv3.ProcessingRequest_ResponseHeaders:
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseHeaders{ResponseHeaders: headers}}
		case *procv3.ProcessingRequest_RequestBody:
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestBody{RequestBody: streamed(r.RequestBody.GetBody(), r.RequestBody.GetEndOfStream())}}
		case *procv3.ProcessingRequest_ResponseBody:
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseBody{ResponseBody: streamed(r.ResponseBody.GetBody(), r.ResponseBody.GetEndOfStream())}}
		case *procv3.ProcessingRequest_RequestTrailers:
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestTrailers{RequestTrailers: &procv3.TrailersResponse{}}}
		case *procv3.ProcessingRequest_ResponseTrailers:
			out = &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_ResponseTrailers{ResponseTrailers: &procv3.TrailersResponse{}}}
		default:
			continue
		}
		if err := stream.Send(out); err != nil {
			return err
		}
	}
}

// streamed returns a piece of a body unchanged, as the full duplex mode of
// spec 003 needs it.
func streamed(data []byte, end bool) *procv3.BodyResponse {
	return &procv3.BodyResponse{Response: &procv3.CommonResponse{BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_StreamedResponse{
		StreamedResponse: &procv3.StreamedBodyResponse{Body: data, EndOfStream: end}}}}}
}

// backend answers every request with 200 and the host it was sent to, on
// 8080 and, with a certificate in /tls, on 8443.
func backend() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, "backend %s\n", r.Host)
	})
	if _, err := os.Stat("/tls/tls.crt"); err == nil {
		go func() { fatal(http.ListenAndServeTLS(":8443", "/tls/tls.crt", "/tls/tls.key", mux)) }()
	}
	fatal(http.ListenAndServe(":8080", mux))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "helper:", err)
	os.Exit(1)
}

// client runs one check:
//
//	get <url> [<host>]          the status, the body and connection: close
//	open <host:port>            whether a connection opens within 2 s
//	connections <host:port> <host> <n>
//	                            opens n connections, then sends a request on each
//	watch <url> <host> <ms>     requests every 50 ms for a time, from now: the
//	                            results, when the first request that failed
//	                            began and ended, why it failed, and how many
//	                            connections got no answer before that
//	flood <url> <host> <agent>  uploads without their last byte until the
//	                            metrics of the agent say that Envoy refuses
//	                            every request; then a request to <url>, the
//	                            status of /envoy/ready and the heap pressure
func client(args []string) (map[string]any, error) {
	if len(args) < 2 {
		return nil, errors.New("client: too few arguments")
	}
	web := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	host := func(i int) string {
		if len(args) > i {
			return args[i]
		}
		return ""
	}
	switch args[0] {
	case "get":
		return get(web, args[1], host(2))
	case "open":
		return map[string]any{"open": dialable(args[1])}, nil
	case "connections":
		n, _ := strconv.Atoi(host(3))
		return connections(args[1], host(2), n), nil
	case "watch":
		ms, _ := strconv.Atoi(host(3))
		return watch(args[1], host(2), time.Duration(ms)*time.Millisecond), nil
	case "flood":
		return flood(web, args[1], host(2), host(3))
	}
	return nil, fmt.Errorf("client: unknown check %q", args[0])
}

func dialable(address string) bool {
	c, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

func get(web *http.Client, url, host string) (map[string]any, error) {
	q, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if host != "" {
		q.Host = host
	}
	r, err := web.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	return map[string]any{"status": r.StatusCode, "body": string(body), "close": r.Close}, nil
}

// connections opens all connections first, so that each one counts at
// once, and then asks on each.
func connections(address, host string, n int) map[string]any {
	var results []string
	var conns []net.Conn
	for range n {
		c, err := net.DialTimeout("tcp", address, 2*time.Second)
		if err != nil {
			results = append(results, "refused")
			continue
		}
		conns = append(conns, c)
	}
	time.Sleep(500 * time.Millisecond)
	for _, c := range conns {
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, err := fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", host)
		line := make([]byte, 12)
		if err == nil {
			_, err = io.ReadFull(c, line)
		}
		switch {
		case err != nil:
			results = append(results, "closed")
		default:
			results = append(results, strings.TrimSpace(string(line)))
		}
		c.Close()
	}
	return map[string]any{"results": results}
}

// watch opens a connection anew if it gets no answer within 300 ms. kindnet, the
// network of the cluster, loses the first packet of a connection now and then
// while it rewrites its rules for network policies. The kernel sends it again
// after a second, and by then a pod that stops can be gone: the request would
// wait for its timeout, and its end would say nothing about Envoy. A port that
// is closed refuses the connection, which is an answer.
func watch(url, host string, d time.Duration) map[string]any {
	statuses := map[string]int{}
	var closing, firstClose, failureBegan, failureEnded, unanswered int64
	var reason string
	var silent atomic.Int64
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		for begin := time.Now(); ; silent.Add(1) {
			c, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(ctx, network, address)
			var timeout net.Error
			if err == nil || !errors.As(err, &timeout) || !timeout.Timeout() || time.Since(begin) > 4*time.Second {
				return c, err
			}
		}
	}
	// With keep-alive, so that only Envoy asks to close a connection.
	web := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: dial}}
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		begin := time.Now()
		r, err := get(web, url, host)
		switch {
		case err != nil:
			statuses["error"]++
			if failureBegan == 0 {
				failureBegan, failureEnded = begin.UnixMilli(), time.Now().UnixMilli()
				reason, unanswered = err.Error(), silent.Load()
			}
		default:
			statuses[strconv.Itoa(r["status"].(int))]++
			if r["close"].(bool) {
				closing++
				if firstClose == 0 {
					firstClose = time.Now().UnixMilli()
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return map[string]any{"statuses": statuses, "close": closing, "firstClose": firstClose,
		"failureBegan": failureBegan, "failureEnded": failureEnded, "reason": reason, "unanswered": unanswered}
}

// flood raises Envoy's heap above the threshold at which it refuses every
// new request, then asks <url> and /envoy/ready. Each upload holds back its
// last byte, so that Envoy's size limit keeps the rest in its heap and opens
// no connection to the backend: there the kernel would buffer part of the
// body, which the heap does not count. Envoy refuses some requests from 70 %
// of its heap on, in each of the two connection managers that a request
// passes, so a request gets through fewer and fewer of them, and uploads one
// by one would approach 90 % ever more slowly. flood therefore measures the
// heap of one upload below 70 % and then sends the headers of all uploads
// that it still needs at once, while Envoy takes them all, and their bodies
// only afterwards.
func flood(web *http.Client, target, host, agent string) (map[string]any, error) {
	u, err := neturl.Parse(target)
	if err != nil {
		return nil, err
	}
	const size = 2 << 20
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	open := func(n int) error {
		batch := conns[len(conns):]
		for range n {
			c, err := net.DialTimeout("tcp", u.Host, 2*time.Second)
			if err != nil {
				return err
			}
			batch = append(batch, c)
			conns = append(conns, c)
			if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n\r\n", u.RequestURI(), host, size); err != nil {
				return err
			}
		}
		var wg sync.WaitGroup
		for _, c := range batch {
			wg.Go(func() { _, _ = io.Copy(c, io.LimitReader(zeros{}, size-1)) })
		}
		wg.Wait()
		return nil
	}
	// Envoy measures its heap every 250 ms.
	pressure := func() (int, error) {
		time.Sleep(600 * time.Millisecond)
		return metric(web, agent, "envoy_overload_envoy_resource_monitors_fixed_heap_pressure{} ")
	}
	start, err := pressure()
	if err != nil {
		return nil, err
	}
	now, uploads := start, 0
	for now < 50 {
		if uploads >= 500 {
			return map[string]any{"uploads": uploads, "pressure": now}, nil
		}
		if err := open(10); err != nil {
			return nil, err
		}
		uploads += 10
		if now, err = pressure(); err != nil {
			return nil, err
		}
	}
	more := int(math.Ceil(float64(94-now) * float64(uploads) / float64(now-start)))
	if err := open(more); err != nil {
		return nil, err
	}
	uploads += more
	for end := time.Now().Add(10 * time.Second); ; {
		scale, err := metric(web, agent, "envoy_overload_envoy_overload_actions_stop_accepting_requests_scale_percent{} ")
		if err != nil {
			return nil, err
		}
		if scale == 100 {
			break
		}
		if time.Now().After(end) {
			now, _ = pressure()
			return map[string]any{"uploads": uploads, "pressure": now, "refused": scale}, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	if now, err = pressure(); err != nil {
		return nil, err
	}
	last, err := get(web, target, host)
	if err != nil {
		return nil, err
	}
	r, err := get(web, agent+"/envoy/ready", "")
	if err != nil {
		return nil, err
	}
	last["ready"], last["uploads"], last["pressure"] = r["status"], uploads, now
	return last, nil
}

// metric returns a gauge of Envoy without labels.
func metric(web *http.Client, agent, name string) (int, error) {
	r, err := get(web, agent+"/envoy/metrics", "")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(fmt.Sprint(r["body"])) {
		if v, ok := strings.CutPrefix(line, name); ok {
			return strconv.Atoi(strings.TrimSpace(v))
		}
	}
	return 0, errors.New("the metrics of Envoy lack " + strings.TrimSpace(name))
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
