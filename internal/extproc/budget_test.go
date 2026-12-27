package extproc

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/andreaseri/gatewright/internal/policylog"
)

func TestBudget(t *testing.T) {
	b := newBudget(100)
	ctx := context.Background()
	if err := b.reserve(ctx, 101); !errors.Is(err, errNeverFits) {
		t.Errorf("more than the budget: %v", err)
	}
	if err := b.reserve(ctx, 100); err != nil || b.reserved() != 100 {
		t.Fatalf("the whole budget: %v, %d", err, b.reserved())
	}
	if err := b.reserve(ctx, 0); err != nil {
		t.Errorf("nothing: %v", err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := b.reserve(short, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a full budget: %v", err)
	}
	if len(b.waiting) != 0 {
		t.Errorf("%d waiters stay", len(b.waiting))
	}

	// A large waiter does not hold back a small one that fits.
	large, small := make(chan error, 1), make(chan error, 1)
	go func() { large <- b.reserve(ctx, 80) }()
	eventually(t, "the large one waits", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.waiting) == 1 })
	go func() { small <- b.reserve(ctx, 30) }()
	eventually(t, "the small one waits", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.waiting) == 2 })
	b.release(60) // 40 used: the small one fits, the large one does not
	if err := <-small; err != nil {
		t.Fatal(err)
	}
	select {
	case <-large:
		t.Fatal("the large one got bytes that are not free")
	case <-time.After(20 * time.Millisecond):
	}
	b.release(70) // 0 used
	if err := <-large; err != nil || b.reserved() != 80 {
		t.Fatalf("%v, %d", err, b.reserved())
	}
	b.release(80)
	if b.reserved() != 0 {
		t.Errorf("%d reserved", b.reserved())
	}
}

// TestOverloaded checks the answers when a budget has no room: 503
// policy_overloaded with Retry-After, whatever onFailure says, and passing in
// report mode. A check that alone needs more than its budget is
// request_too_complex.
func TestOverloaded(t *testing.T) {
	const share = limit / 4
	for _, c := range []struct {
		name string
		// fill is what other requests hold of the body and the check budget.
		fill     [2]int64
		cost     int64
		messages []*procv3.ProcessingRequest
	}{
		{"body budget, by Content-Length", [2]int64{share - 10, 0}, 0, []*procv3.ProcessingRequest{requestHeaders(false, length(11)...), requestBody(body(11), true)}},
		{"body budget, piece by piece", [2]int64{share - 10, 0}, 0, []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(5), false), requestBody(body(6), true)}},
		{"check budget", [2]int64{0, share - 10}, 11, []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(5), true)}},
	} {
		for _, mode := range []string{"deny", "allow", "report"} {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				p := &policy{cost: c.cost, report: mode == "report"}
				ts := newTested(p, limit)
				ctx := context.Background()
				if ts.bodies.reserve(ctx, c.fill[0]) != nil || ts.checks.reserve(ctx, c.fill[1]) != nil {
					t.Fatal("the budgets cannot be filled")
				}
				call := ts.open(t, document(func(x *policylog.Context) {
					x.TimeoutMs, x.MaxRequestBytes = 50, share+1
					if mode == "allow" {
						x.OnFailure = "allow"
					}
				}))
				call.send(c.messages...)
				if mode == "report" {
					if m := call.next(); m.GetRequestHeaders() == nil {
						t.Fatalf("the first answer is %v", m)
					}
					call.close()
				} else {
					r := rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_overloaded", "")
					h := r.GetHeaders().GetSetHeaders()
					if len(h) != 1 || h[0].GetHeader().GetKey() != "retry-after" || string(h[0].GetHeader().GetRawValue()) != "1" {
						t.Errorf("the headers are %v", h)
					}
				}
				if _, err := call.wait(); err != nil {
					t.Fatal(err)
				}
				r := ts.recorded()[0]
				want := policylog.EffectDenied
				if mode == "report" {
					want = policylog.EffectPassed
				}
				if r.verdict.Result != policylog.Failed || r.verdict.Code != "policy_overloaded" || r.effect != want {
					t.Errorf("the record is %+v", r)
				}
				if len(p.checked) != 0 {
					t.Error("the policy checked")
				}
				eventually(t, "the budgets are as before", func() bool {
					return ts.bodies.reserved() == c.fill[0] && ts.checks.reserved() == c.fill[1]
				})
			})
		}
	}
	t.Run("too complex", func(t *testing.T) {
		ts := newTested(&policy{cost: share + 1}, limit)
		call := ts.open(t, document(nil))
		call.send(requestHeaders(false), requestBody(body(5), true))
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		rejected(t, out, 400, "request_too_complex", "")
	})
	t.Run("counted violation", func(t *testing.T) {
		v := &Violation{Code: "request_invalid", Status: 400, In: "body", Rule: "syntax"}
		ts := newTested(&policy{counted: v}, limit)
		call := ts.open(t, document(nil))
		call.send(requestHeaders(false), requestBody([]byte("{}{}"), true))
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		rejected(t, out, 400, "request_invalid", "body: syntax")
		if len(ts.policy.checked) != 0 {
			t.Error("the policy checked after the count found a violation")
		}
	})
	t.Run("waits for memory", func(t *testing.T) {
		ts := newTested(&policy{cost: 100}, limit)
		ctx := context.Background()
		_ = ts.checks.reserve(ctx, share)
		call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 2000 }))
		call.send(requestHeaders(true))
		time.Sleep(50 * time.Millisecond)
		ts.checks.release(share)
		call.close()
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		passed(t, out, nil, false, false)
	})
}

// TestWaitsForTheBodyBudget checks that a request waits for the body budget
// and goes on once bytes become free, by Content-Length and piece by piece.
func TestWaitsForTheBodyBudget(t *testing.T) {
	const share = limit / 4
	for _, c := range []struct {
		name     string
		messages []*procv3.ProcessingRequest
		// unread is how many messages the library has not read while it
		// waits: by Content-Length it reserves before the first piece.
		unread int
	}{
		{"by Content-Length", []*procv3.ProcessingRequest{requestHeaders(false, length(11)...), requestBody(body(11), true)}, 1},
		{"piece by piece", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(11)[:5], false), requestBody(body(11)[5:], true)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			if ts.bodies.reserve(context.Background(), share-10) != nil {
				t.Fatal("the budget cannot be filled")
			}
			call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 2000 }))
			call.send(c.messages...)
			time.Sleep(50 * time.Millisecond)
			select {
			case m := <-call.stream.out:
				t.Fatalf("an answer while the budget is full: %v", m)
			default:
			}
			if n := len(call.stream.in); n != c.unread {
				t.Errorf("%d messages unread while the budget is full, want %d", n, c.unread)
			}
			ts.bodies.release(share - 10)
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			passed(t, out, body(11), true, false)
		})
	}
}

// TestOneTimeLimit checks that once the body is complete, the wait for the
// body budget and the check share one time limit: the answer comes at most
// timeoutMs after the last piece. Without a size limit Envoy sends the end
// as an empty piece of its own.
func TestOneTimeLimit(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers []string
		ends    []*procv3.ProcessingRequest
	}{
		{"without Content-Length", nil, []*procv3.ProcessingRequest{requestBody(body(500), true)}},
		{"with Content-Length", length(500), []*procv3.ProcessingRequest{requestBody(body(500), true)}},
		{"without Content-Length/end of its own", nil, []*procv3.ProcessingRequest{requestBody(body(500), false), requestBody(nil, true)}},
		{"with Content-Length/end of its own", length(500), []*procv3.ProcessingRequest{requestBody(body(500), false), requestBody(nil, true)}},
		{"trailers", nil, []*procv3.ProcessingRequest{requestBody(body(500), false), requestTrailers()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &policy{check: func(ctx context.Context, _ *Request) (Outcome, error) {
				<-ctx.Done()
				return Outcome{}, ctx.Err()
			}}
			ts := newTested(p, 4000) // a body budget of 1000 bytes
			if ts.bodies.reserve(context.Background(), 900) != nil {
				t.Fatal("the budget cannot be filled")
			}
			call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 400 }))
			start := time.Now()
			call.send(requestHeaders(false, c.headers...))
			call.send(c.ends...)
			time.AfterFunc(300*time.Millisecond, func() { ts.bodies.release(900) })
			rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "")
			if took := time.Since(start); took < 350*time.Millisecond || took > 650*time.Millisecond {
				t.Errorf("the answer came %v after the last piece, want about 400ms", took)
			}
			call.close()
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestLateRest checks that the rest of a body that arrives well after a
// wait for the body budget gets the whole time limit: the client was slower
// than the wait.
func TestLateRest(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers []string
		early   []*procv3.ProcessingRequest
		late    []*procv3.ProcessingRequest
	}{
		{"by Content-Length", length(500), nil, []*procv3.ProcessingRequest{requestBody(body(500), true)}},
		{"by Content-Length/in two pieces", length(500), []*procv3.ProcessingRequest{requestBody(body(500)[:200], false)}, []*procv3.ProcessingRequest{requestBody(body(500)[200:], true)}},
		{"end of its own", nil, []*procv3.ProcessingRequest{requestBody(body(500), false)}, []*procv3.ProcessingRequest{requestBody(nil, true)}},
		{"trailers", nil, []*procv3.ProcessingRequest{requestBody(body(500), false)}, []*procv3.ProcessingRequest{requestTrailers()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, 4000) // a body budget of 1000 bytes
			if ts.bodies.reserve(context.Background(), 900) != nil {
				t.Fatal("the budget cannot be filled")
			}
			call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 300 }))
			call.send(requestHeaders(false, c.headers...))
			call.send(c.early...)
			time.Sleep(50 * time.Millisecond)
			ts.bodies.release(900)
			time.Sleep(350 * time.Millisecond)
			call.send(c.late...)
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			passed(t, out, body(500), true, c.name == "trailers")
		})
	}
}

// TestBodyLargerThanTheBudget checks a body that could never fit into the
// body budget: the service cannot check it, so it is policy_unavailable
// without Retry-After, and onFailure decides.
func TestBodyLargerThanTheBudget(t *testing.T) {
	const share = limit / 4
	large := body(share + 1)
	for _, c := range []struct {
		name     string
		messages []*procv3.ProcessingRequest
	}{
		{"by Content-Length", []*procv3.ProcessingRequest{requestHeaders(false, length(len(large))...), requestBody(large, true)}},
		{"piece by piece", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(large[:share/2], false), requestBody(large[share/2:share], false), requestBody(large[share:], true)}},
	} {
		for _, mode := range []string{"deny", "allow", "report"} {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				ts := newTested(&policy{report: mode == "report"}, limit)
				call := ts.open(t, document(func(x *policylog.Context) {
					x.TimeoutMs, x.MaxRequestBytes = 2000, share+1
					if mode == "allow" {
						x.OnFailure = "allow"
					}
				}))
				start := time.Now()
				call.send(c.messages...)
				call.close()
				out, err := call.wait()
				if err != nil {
					t.Fatal(err)
				}
				if took := time.Since(start); took > time.Second {
					t.Errorf("the answer came after %v, want one at once", took)
				}
				if mode == "deny" {
					if r := rejected(t, out, 503, "policy_unavailable", ""); r.GetHeaders() != nil {
						t.Errorf("the rejection sets headers: %v", r.GetHeaders())
					}
				} else {
					passed(t, out, large, true, false)
				}
				if r := ts.recorded(); len(r) != 1 || r[0].verdict.Code != "policy_unavailable" || r[0].verdict.Message != "the body is larger than the body budget of the service" {
					t.Errorf("the records are %+v", r)
				}
				if len(ts.policy.requests()) != 0 {
					t.Error("the policy checked")
				}
				eventually(t, "the budget is free", func() bool { return ts.bodies.reserved() == 0 })
			})
		}
	}
}

// TestEndedWhileWaiting checks that a stream that Envoy ends while it waits
// for the body budget, or while its check runs, gets no record: it was
// neither overloaded nor answered.
func TestEndedWhileWaiting(t *testing.T) {
	for _, c := range []struct {
		name     string
		messages []*procv3.ProcessingRequest
	}{
		{"by Content-Length", []*procv3.ProcessingRequest{requestHeaders(false, length(10)...)}},
		{"piece by piece", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(10), false)}},
	} {
		for _, report := range []bool{false, true} {
			t.Run(c.name+"/"+strconv.FormatBool(report), func(t *testing.T) {
				ts := newTested(&policy{report: report}, limit)
				if ts.bodies.reserve(context.Background(), limit/4) != nil {
					t.Fatal("the budget cannot be filled")
				}
				call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 2000 }))
				call.send(c.messages...)
				time.Sleep(50 * time.Millisecond)
				call.cancel()
				if out, err := call.wait(); status.Code(err) != codes.Canceled || len(out) != 0 {
					t.Errorf("%v, %v", err, out)
				}
				if r := ts.recorded(); len(r) != 0 {
					t.Errorf("records %+v, want none", r)
				}
				ts.bodies.release(limit / 4)
				eventually(t, "the budget is free", func() bool { return ts.bodies.reserved() == 0 })
			})
		}
	}
	t.Run("while checking", func(t *testing.T) {
		p := &policy{check: func(ctx context.Context, _ *Request) (Outcome, error) {
			<-ctx.Done()
			return Outcome{}, ctx.Err()
		}}
		ts := newTested(p, limit)
		call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 2000 }))
		call.send(requestHeaders(false), requestBody([]byte("{}"), true))
		eventually(t, "the check runs", func() bool { return len(p.requests()) == 1 })
		call.cancel()
		if out, err := call.wait(); status.Code(err) != codes.Canceled || len(out) != 0 {
			t.Errorf("%v, %v", err, out)
		}
		time.Sleep(50 * time.Millisecond)
		if r := ts.recorded(); len(r) != 0 {
			t.Errorf("records %+v, want none", r)
		}
	})
}

// TestNoCheckAfterTheAnswer checks that a check whose time limit passed
// before it began, or while it counted, neither reserves memory nor runs.
func TestNoCheckAfterTheAnswer(t *testing.T) {
	t.Run("while counting", func(t *testing.T) {
		p := &policy{cost: 1000, counting: func(*Request) { time.Sleep(200 * time.Millisecond) }}
		ts := newTested(p, limit)
		call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 50 }))
		call.send(requestHeaders(false), requestBody(body(10), true))
		rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "")
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the budgets are free", func() bool { return ts.bodies.reserved() == 0 })
		time.Sleep(50 * time.Millisecond)
		if n := len(p.requests()); n != 0 || ts.checks.reserved() != 0 {
			t.Errorf("%d checks ran, %d bytes reserved", n, ts.checks.reserved())
		}
	})
	t.Run("before the check", func(t *testing.T) {
		var counted atomic.Int32
		p := &policy{cost: 100, counting: func(*Request) { counted.Add(1) }}
		ts := newTested(p, limit)
		// A clock an hour behind: the time limit has passed when the
		// check begins.
		ts.now = func() time.Time { return time.Now().Add(-time.Hour) }
		call := ts.open(t, document(nil))
		call.send(requestHeaders(false), requestBody(body(10), true))
		rejected(t, []*procv3.ProcessingResponse{call.next()}, 503, "policy_unavailable", "")
		call.close()
		if _, err := call.wait(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the budgets are free", func() bool { return ts.bodies.reserved() == 0 })
		time.Sleep(50 * time.Millisecond)
		if n := counted.Load(); n != 0 || ts.checks.reserved() != 0 {
			t.Errorf("Cost ran %d times, %d bytes reserved", n, ts.checks.reserved())
		}
	})
}

// TestPassingPiecesCountInTheBudget checks report mode above
// maxRequestBytes: a piece that passes unchecked waits for the body budget,
// so the library holds no more than the budget.
func TestPassingPiecesCountInTheBudget(t *testing.T) {
	ts := newTested(&policy{report: true}, limit)
	if ts.bodies.reserve(context.Background(), limit/4) != nil {
		t.Fatal("the budget cannot be filled")
	}
	call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs, x.MaxRequestBytes = 2000, 10 }))
	call.send(requestHeaders(false, length(20)...), requestBody(body(20), true))
	if m := call.next(); m.GetRequestHeaders() == nil {
		t.Fatalf("the first answer is %v", m)
	}
	select {
	case m := <-call.stream.out:
		t.Fatalf("a piece passed while the budget was full: %v", m)
	case <-time.After(100 * time.Millisecond):
	}
	ts.bodies.release(limit / 4)
	if got := call.next().GetRequestBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetBody(); !bytes.Equal(got, body(20)) {
		t.Errorf("the piece is %q", got)
	}
	call.close()
	if _, err := call.wait(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the budget is free", func() bool { return ts.bodies.reserved() == 0 })
}

// TestSmallPieces checks that small pieces are kept in pieces of 64 KiB:
// each piece costs memory that the budget does not count. A merged piece
// grows with its bytes, so a slow upload holds little more than the budget
// counts.
func TestSmallPieces(t *testing.T) {
	two := &exchange{length: -1}
	two.add([]byte("a"))
	two.add([]byte("b"))
	if c := cap(two.pieces[0]); c > 64 {
		t.Errorf("two bytes take a piece of %d bytes", c)
	}
	want := body(100_000)
	x := &exchange{length: -1}
	for i := range want {
		x.add(want[i : i+1])
	}
	x.add(body(piece))
	x.add([]byte("x"))
	if len(x.pieces) != 4 || len(x.pieces[0]) != piece || x.size != int64(len(want)+piece+1) {
		t.Errorf("%d pieces of %d bytes", len(x.pieces), x.size)
	}
	if got := join(x.pieces, x.size); !bytes.Equal(got, append(append(append([]byte(nil), want...), body(piece)...), 'x')) {
		t.Error("the body changed")
	}
	held := 0
	for _, p := range x.pieces {
		held += cap(p)
	}
	if held > 2*int(x.size) {
		t.Errorf("%d bytes held for %d", held, x.size)
	}
}
