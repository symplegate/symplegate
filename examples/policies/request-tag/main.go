// Command request-tag is a service that adds the header x-demo-tag with the value of its
// settings to every request. It uses nothing of Symplegate, so this file, policy.go and
// log.go show all that a service in the pod of the gateway has to do.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"
)

const version = "1.0.0"

func main() {
	var err error
	switch {
	case len(os.Args) == 1:
		err = serve()
	case len(os.Args) == 2 && os.Args[1] == "--probe":
		err = probe()
	default:
		err = errors.New("the only argument is --probe")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "request-tag:", err)
		os.Exit(1)
	}
}

// serve runs the service until the pod stops it. The pod sets the variables. It also sets
// SPG_PROC_MEMORY_LIMIT, which a service needs that collects bodies.
func serve() error {
	name, listen := os.Getenv("SPG_PROC_SERVICE"), os.Getenv("SPG_PROC_LISTEN")
	if name == "" || listen == "" {
		return errors.New("SPG_PROC_SERVICE or SPG_PROC_LISTEN is missing")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	socket := "/var/run/spg/proc/" + name + ".sock"
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) { // one that an earlier container left behind
		return err
	}
	calls, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	// Envoy is another user of the same group.
	if err := os.Chmod(socket, 0o660); err != nil {
		return err
	}
	probes, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}

	p := &policy{runtime: name, log: newLog(os.Stdout)}
	// A stop waits for a connection that has not begun, by default for up to 2 minutes.
	server := grpc.NewServer(grpc.ConnectionTimeout(3 * time.Second))
	procv3.RegisterExternalProcessorServer(server, p)
	failed := make(chan error, 2)
	go func() { failed <- server.Serve(calls) }()
	// The pod asks for /ready until the service has started, and then for /healthz.
	ok := func(http.ResponseWriter, *http.Request) {}
	mux := http.NewServeMux()
	mux.HandleFunc("/ready", ok)
	mux.HandleFunc("/healthz", ok)
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "# TYPE spg_proc_log_dropped_total counter\nspg_proc_log_dropped_total %d\n", p.log.dropped.Load())
	})
	go func() { failed <- http.Serve(probes, mux) }()
	p.event("started", map[string]any{"version": version})

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Running calls may end. A stop takes 10 seconds at most, and the last one is for the log.
	late := time.AfterFunc(9*time.Second, server.Stop)
	server.GracefulStop()
	late.Stop()
	p.event("stopped", map[string]any{"droppedLines": p.log.dropped.Load()})
	p.log.close()
	return nil
}

// probe is the health check of the image: it asks the service in the same container
// whether it is ready.
func probe() error {
	_, port, err := net.SplitHostPort(os.Getenv("SPG_PROC_LISTEN"))
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 2 * time.Second}
	answer, err := client.Get("http://127.0.0.1:" + port + "/ready")
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return errors.New("/ready answers " + answer.Status)
	}
	return nil
}

// log writes the lines in a goroutine of its own, so that a slow output never holds a
// request. A line that finds no room is dropped and counted.
type log struct {
	lines   chan []byte
	dropped atomic.Int64
	done    chan struct{}
}

func newLog(out *os.File) *log {
	l := &log{lines: make(chan []byte, 4096), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		for text := range l.lines {
			_, _ = out.Write(append(text, '\n'))
		}
	}()
	return l
}

func (l *log) write(text []byte) {
	if text == nil {
		return
	}
	select {
	case l.lines <- text:
	default:
		l.dropped.Add(1)
	}
}

// close writes what is left, for a second at most. Nobody calls write afterwards.
func (l *log) close() {
	close(l.lines)
	select {
	case <-l.done:
	case <-time.After(time.Second):
	}
}
