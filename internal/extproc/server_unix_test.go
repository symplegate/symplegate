//go:build unix

package extproc

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/andreaseri/gatewright/internal/policylog"
)

// TestStop checks SIGTERM: /ready answers 503, new streams are refused,
// running streams get their answers, and the service ends only when its
// checks have ended, also one whose stream has already been answered.
func TestStop(t *testing.T) {
	dir := socketDir(t)
	s := &service{socket: filepath.Join(dir, "gwr-test-1-0-0.sock"), web: filepath.Join(dir, "web.sock"), done: make(chan struct{})}
	web, err := net.Listen("unix", s.web)
	if err != nil {
		t.Fatal(err)
	}
	release := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{}), "c": make(chan struct{})}
	close(release["c"])
	p := &policy{check: func(_ context.Context, r *Request) (Outcome, error) {
		<-release[r.Values("x-test")[0]] // ignores ctx, as kin-openapi does
		return Outcome{}, nil
	}}
	out := &output{}
	o := Options{Service: "gwr-test-1-0-0", MemoryLimit: limit, Socket: s.socket, Log: out}
	go func() {
		defer close(s.done)
		s.err = serve(o, func(*policylog.Document) (Instance, error) { return p, nil }, web)
	}()
	t.Cleanup(func() {
		for _, c := range release {
			select {
			case <-c:
			default:
				close(c)
			}
		}
		select {
		case <-s.done:
		case <-time.After(10 * time.Second):
			t.Error("the service did not stop")
		}
	})
	eventually(t, "the service is ready", func() bool { code, _ := s.get(t, "/ready"); return code == 200 })

	client := dial(t, s.socket)
	a := open(t, client, document(func(c *policylog.Context) { c.TimeoutMs = 5000 }), requestHeaders(true, "x-test", "a"))
	b := open(t, client, document(func(c *policylog.Context) { c.TimeoutMs = 50 }), requestHeaders(true, "x-test", "b"))
	if m, err := b.Recv(); err != nil || m.GetImmediateResponse() == nil {
		t.Fatalf("b: %v, %v", m, err)
	}
	eventually(t, "both checks run", func() bool { return len(p.requests()) == 2 })

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	eventually(t, "/ready answers 503", func() bool { code, _ := s.get(t, "/ready"); return code == 503 })
	eventually(t, "new streams are refused", func() bool { return refused(t, s.socket) })
	close(release["a"])
	if m, err := a.Recv(); err != nil || m.GetRequestHeaders() == nil {
		t.Fatalf("a: %v, %v", m, err)
	}
	_ = a.CloseSend()
	select {
	case <-s.done:
		t.Fatal("the service ended while a check was running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release["b"])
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
	// stopped comes after the line of a, which was answered after SIGTERM.
	var got []string
	for _, l := range decoded(t, out) {
		got = append(got, l["event"].(string)+":"+fmt.Sprint(l["result"]))
	}
	if e := strings.Join(got, " "); e != "started:<nil> policy:failed policy:passed stopped:<nil>" {
		t.Errorf("events %s", e)
	}
}

// refused tells whether a new stream to the socket is refused.
func refused(t *testing.T, socket string) bool {
	ctx, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(context.Background(), configKey, document(nil)), time.Second)
	defer cancel()
	stream, err := dial(t, socket).Process(ctx)
	if err == nil {
		_ = stream.Send(requestHeaders(true, "x-test", "c"))
		_, err = stream.Recv()
	}
	return status.Code(err) == codes.Unavailable
}
