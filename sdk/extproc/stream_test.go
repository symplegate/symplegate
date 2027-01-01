package extproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/symplegate/symplegate/sdk/policylog"
)

const mib = 1 << 20

// limit is the memory limit of the tests: budgets of 64 MiB each.
const limit = 256 * mib

func body(n int) []byte { return bytes.Repeat([]byte("0123456789abcdef"), n/16+1)[:n] }

func length(n int) []string { return []string{"content-length", strconv.Itoa(n)} }

// TestPass sends requests that the policy lets pass and checks what comes
// back: the body as it arrived, in pieces of 64 KiB, with its end on its own.
func TestPass(t *testing.T) {
	large := body(300<<10 + 7)
	cases := []struct {
		name     string
		messages []*procv3.ProcessingRequest
		body     []byte
		withBody bool
		trailers bool
	}{
		{"no body", []*procv3.ProcessingRequest{requestHeaders(true)}, nil, false, false},
		{"one piece", []*procv3.ProcessingRequest{requestHeaders(false, length(5)...), requestBody([]byte("hello"), true)}, []byte("hello"), true, false},
		{"pieces without length", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(large[:100], false), requestBody(large[100:200<<10], false), requestBody(large[200<<10:], true)}, large, true, false},
		{"one large piece", []*procv3.ProcessingRequest{requestHeaders(false, length(len(large))...), requestBody(large, true)}, large, true, false},
		{"pieces with length", []*procv3.ProcessingRequest{requestHeaders(false, length(len(large))...), requestBody(large[:100], false), requestBody(large[100:200<<10], false), requestBody(large[200<<10:], true)}, large, true, false},
		{"small pieces", append([]*procv3.ProcessingRequest{requestHeaders(false)}, tiny(large[:70<<10])...), large[:70<<10], true, false},
		{"end as an empty piece", []*procv3.ProcessingRequest{requestHeaders(false), requestBody([]byte("hello"), false), requestBody(nil, true)}, []byte("hello"), true, false},
		{"empty body", []*procv3.ProcessingRequest{requestHeaders(false, length(0)...), requestBody(nil, true)}, nil, true, false},
		{"trailers", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(large, false), requestTrailers()}, large, true, true},
		{"trailers only", []*procv3.ProcessingRequest{requestHeaders(false), requestTrailers()}, nil, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{cost: 100}, limit)
			call := ts.open(t, document(nil))
			call.send(c.messages...)
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatalf("the stream ended with %v", err)
			}
			passed(t, out, c.body, c.withBody, c.trailers)
			checked := ts.policy.checked
			if len(checked) != 1 || !bytes.Equal(checked[0].Body, c.body) || (checked[0].Body == nil) != !c.withBody {
				t.Errorf("the policy got %d requests, want one with the body", len(checked))
			}
			if r := checked[0]; r.Method != "POST" || r.Path != "/invoices?limit=5" || len(r.Values(":method")) != 1 {
				t.Errorf("the policy got the request %s %s", r.Method, r.Path)
			}
			records := ts.recorded()
			if len(records) != 1 || records[0].verdict.Result != policylog.Passed {
				t.Fatalf("records %v, want one passed", records)
			}
			f := records[0].facts
			if f.Route != "billing:invoices POST /invoices" || f.RequestID == "" || f.CorrelationID != "order-4711" || f.ClientID != "orders-app" || f.Direction != "request" {
				t.Errorf("the facts are %+v", f)
			}
			eventually(t, "the budgets are free", func() bool { return ts.bodies.reserved() == 0 && ts.checks.reserved() == 0 })
		})
	}
}

// tiny cuts a body into pieces of one byte, the last one with the end.
func tiny(b []byte) []*procv3.ProcessingRequest {
	var out []*procv3.ProcessingRequest
	for i := range b {
		out = append(out, requestBody(b[i:i+1], i == len(b)-1))
	}
	return out
}

// TestHoldsTheHeaders checks that nothing goes back before the verdict: a
// rejected request opens no connection to the backend (spec 003).
func TestHoldsTheHeaders(t *testing.T) {
	release := make(chan struct{})
	p := &policy{check: func(context.Context, *Request) (Outcome, error) {
		<-release
		return Outcome{}, nil
	}}
	ts := newTested(p, limit)
	call := ts.open(t, document(func(c *policylog.Context) { c.TimeoutMs = 5000 }))
	call.send(requestHeaders(false), requestBody([]byte("{}"), false))
	time.Sleep(50 * time.Millisecond)
	select {
	case m := <-call.stream.out:
		t.Fatalf("an answer before the end of the body: %v", m)
	default:
	}
	call.send(requestBody(nil, true))
	eventually(t, "the check starts", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.checked) == 1 })
	select {
	case m := <-call.stream.out:
		t.Fatalf("an answer before the verdict: %v", m)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
}

// TestReject checks the rejection of a violation, with detail, and that it
// is the only answer.
func TestReject(t *testing.T) {
	cases := []struct {
		name      string
		violation Violation
		status    int
		code      string
		detail    string
	}{
		{"body", Violation{Code: "request_invalid", Status: 400, In: "body", At: "/amount/currency", Rule: "enum"}, 400, "request_invalid", "body /amount/currency: enum"},
		{"query", Violation{Code: "request_invalid", Status: 400, In: "query", At: "limit", Rule: "maximum"}, 400, "request_invalid", "query limit: maximum"},
		{"message", Violation{Code: "request_invalid", Status: 400, In: "message", At: "/Envelope/Body/setShipment/Id", Rule: "facet"}, 400, "request_invalid", "/Envelope/Body/setShipment/Id: facet"},
		{"a MIME part", Violation{Code: "attachment_invalid", Status: 400, In: "part", At: "2", Rule: "contentId"}, 400, "attachment_invalid", "part 2: contentId"},
		{"the MIME package", Violation{Code: "attachment_invalid", Status: 400, In: "part", Rule: "syntax"}, 400, "attachment_invalid", "part: syntax"},
		{"no place", Violation{Code: "operation_not_found", Status: 404}, 404, "operation_not_found", ""},
		{"a place that XML cannot hold", Violation{Code: "request_invalid", Status: 400, In: "body", At: "/a<b", Rule: "enum"}, 400, "request_invalid", ""},
		{"a place that ends a CDATA section", Violation{Code: "request_invalid", Status: 400, In: "body", At: "/a]]", Rule: ">x"}, 400, "request_invalid", ""},
		{"a place too long", Violation{Code: "request_invalid", Status: 400, In: "body", At: "/" + string(bytes.Repeat([]byte("a"), 512)), Rule: "enum"}, 400, "request_invalid", ""},
		{"a control character", Violation{Code: "request_invalid", Status: 400, In: "header", At: "X-Tenant\n", Rule: "pattern"}, 400, "request_invalid", ""},
		{"invalid UTF-8", Violation{Code: "request_invalid", Status: 400, In: "body", At: "/\xff", Rule: "enum"}, 400, "request_invalid", ""},
		{"a character that no XML allows", Violation{Code: "request_invalid", Status: 400, In: "header", At: "X-\uffff", Rule: "pattern"}, 400, "request_invalid", ""},
		{"a status that is no error", Violation{Code: "request_invalid", Status: 200}, 503, "policy_unavailable", ""},
		{"a code of another form", Violation{Code: "Request-Invalid", Status: 400}, 503, "policy_unavailable", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &policy{check: func(context.Context, *Request) (Outcome, error) {
				return Outcome{Violations: []Violation{c.violation, {Code: "request_invalid", Status: 400, In: "body", At: "/b", Rule: "type"}}, Total: 3}, nil
			}}
			ts := newTested(p, limit)
			call := ts.open(t, document(nil))
			call.send(requestHeaders(false), requestBody([]byte(`{"amount":{"currency":"MARKER"}}`), true))
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			r := rejected(t, out, c.status, c.code, c.detail)
			if r.GetHeaders() != nil {
				t.Errorf("the rejection sets headers: %v", r.GetHeaders())
			}
			records := ts.recorded()
			if len(records) != 1 {
				t.Fatalf("%d records", len(records))
			}
			v := records[0].verdict
			if c.status == 503 {
				if v.Result != policylog.Failed || records[0].effect != policylog.EffectDenied {
					t.Errorf("the record is %+v", records[0])
				}
				return
			}
			d := v.Data.(data)
			named := 2 // a violation without place and rule is not listed
			if c.violation.In == "" && c.violation.At == "" && c.violation.Rule == "" {
				named = 1
			}
			if v.Result != policylog.Rejected || v.Code != c.code || d.ViolationsTotal != 3 || len(d.Violations) != named || d.Document != "" {
				t.Errorf("the record is %+v", v)
			}
			if c.detail != "" && v.Message != c.detail {
				t.Errorf("the message is %q", v.Message)
			}
		})
	}
}

// The operation that Cost names goes into the line of a violation that Cost
// finds, of a request too complex for the budget, and of an Outcome of Check
// that names none (spec 010, Logs and metrics).
func TestOperationOfCost(t *testing.T) {
	scan := &Violation{Code: "request_invalid", Status: 400, In: "body", Rule: "duplicateName"}
	named := func(r *Request) { r.SetOperation("POST /invoices") }
	for _, c := range []struct {
		name string
		p    *policy
		want string
	}{
		{"a violation of Cost", &policy{counting: named, counted: scan}, "POST /invoices"},
		{"too complex", &policy{counting: named, cost: 2 * limit}, "POST /invoices"},
		{"an Outcome without one", &policy{counting: named, check: func(context.Context, *Request) (Outcome, error) {
			return Outcome{Violations: []Violation{*scan}, Total: 1}, nil
		}}, "POST /invoices"},
		{"an Outcome with its own", &policy{counting: named, check: func(context.Context, *Request) (Outcome, error) {
			return Outcome{Violations: []Violation{*scan}, Total: 1, Operation: "PUT /other"}, nil
		}}, "PUT /other"},
		{"none", &policy{counted: scan}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(c.p, limit)
			call := ts.open(t, document(nil))
			call.send(requestHeaders(false), requestBody([]byte(`{"a":1,"a":2}`), true))
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
			records := ts.recorded()
			if len(records) != 1 {
				t.Fatalf("%d records", len(records))
			}
			if d, ok := records[0].verdict.Data.(data); !ok || d.Operation != c.want {
				t.Errorf("the record is %+v, want the operation %q", records[0].verdict, c.want)
			}
		})
	}
}

// TestReport checks that a violation in report mode passes, with the code in
// the record.
func TestReport(t *testing.T) {
	p := &policy{report: true, check: func(context.Context, *Request) (Outcome, error) {
		return Outcome{Violations: []Violation{{Code: "request_invalid", Status: 400, In: "body", At: "/amount", Rule: "required"}}, Document: "1.4.2"}, nil
	}}
	ts := newTested(p, limit)
	call := ts.open(t, document(nil))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
	v := ts.recorded()[0].verdict
	if v.Result != policylog.Reported || v.Code != "request_invalid" || v.Status != 0 || v.Data.(data).Mode != "report" || v.Data.(data).Document != "1.4.2" {
		t.Errorf("the record is %+v", v)
	}
}

// TestTooLarge checks context.maxRequestBytes: 413 above it, also before the
// first piece if Content-Length says so; in report mode the body passes
// unchecked, completely.
func TestTooLarge(t *testing.T) {
	max := func(c *policylog.Context) { c.MaxRequestBytes = 1000 }
	t.Run("equal passes", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(max))
		call.send(requestHeaders(false), requestBody(body(1000), true))
		call.close()
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		passed(t, out, body(1000), true, false)
	})
	t.Run("by Content-Length, before the body", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(max))
		call.send(requestHeaders(false, length(1001)...))
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		rejected(t, out, 413, "request_too_large", "")
		if len(ts.policy.checked) != 0 || ts.recorded()[0].verdict.Result != policylog.Rejected {
			t.Errorf("checked %d, records %+v", len(ts.policy.checked), ts.recorded())
		}
	})
	t.Run("while collecting", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(max))
		call.send(requestHeaders(false), requestBody(body(600), false), requestBody(body(401), false))
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		rejected(t, out, 413, "request_too_large", "")
	})
	report := &policy{report: true}
	for _, c := range []struct {
		name     string
		messages []*procv3.ProcessingRequest
		body     []byte
	}{
		{"report, by Content-Length", []*procv3.ProcessingRequest{requestHeaders(false, length(3000)...), requestBody(body(3000)[:1500], false), requestBody(body(3000)[1500:], true)}, body(3000)},
		{"report, while collecting", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(3000)[:900], false), requestBody(body(3000)[900:2000], false), requestBody(body(3000)[2000:], true)}, body(3000)},
		{"report, with trailers", []*procv3.ProcessingRequest{requestHeaders(false), requestBody(body(3000), false), requestTrailers()}, body(3000)},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(report, limit)
			call := ts.open(t, document(max))
			call.send(c.messages...)
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			passed(t, out, c.body, true, c.messages[len(c.messages)-1].GetRequestTrailers() != nil)
			if r := ts.recorded(); len(r) != 1 || r[0].verdict.Result != policylog.Unchecked || r[0].verdict.Code != "" {
				t.Errorf("records %+v, want one unchecked", r)
			}
			eventually(t, "the budget is free", func() bool { return ts.bodies.reserved() == 0 })
		})
	}
}

// TestTimeLimit checks context.timeoutMs: 503 policy_unavailable, or the
// request passes with onFailure: allow and in report mode. The check keeps
// its memory until it ends.
func TestTimeLimit(t *testing.T) {
	for _, c := range []struct {
		name   string
		allow  bool
		report bool
	}{{"deny", false, false}, {"allow", true, false}, {"report", false, true}} {
		t.Run(c.name, func(t *testing.T) {
			release := make(chan struct{})
			p := &policy{report: c.report, cost: 4096, check: func(context.Context, *Request) (Outcome, error) {
				<-release // ignores ctx, as kin-openapi does
				return Outcome{}, nil
			}}
			ts := newTested(p, limit)
			call := ts.open(t, document(func(x *policylog.Context) {
				x.TimeoutMs = 100
				if c.allow {
					x.OnFailure = "allow"
				}
			}))
			start := time.Now()
			call.send(requestHeaders(false, length(5)...), requestBody([]byte("hello"), true))
			if c.allow || c.report {
				first := call.next()
				if first.GetRequestHeaders() == nil {
					t.Fatalf("the first answer is %v", first)
				}
			} else {
				m := call.next()
				rejected(t, []*procv3.ProcessingResponse{m}, 503, "policy_unavailable", "")
			}
			if took := time.Since(start); took < 100*time.Millisecond || took > 2*time.Second {
				t.Errorf("the answer came after %v", took)
			}
			r := ts.recorded()[0]
			want := policylog.EffectDenied
			if c.allow || c.report {
				want = policylog.EffectPassed
			}
			if r.verdict.Result != policylog.Failed || r.effect != want || r.verdict.Code != "policy_unavailable" {
				t.Errorf("the record is %+v", r)
			}
			if ts.checks.reserved() != 4096 || ts.bodies.reserved() != 5 {
				t.Errorf("the running check holds %d and %d bytes, want 4096 and 5", ts.checks.reserved(), ts.bodies.reserved())
			}
			close(release)
			eventually(t, "the budgets are free", func() bool { return ts.bodies.reserved() == 0 && ts.checks.reserved() == 0 })
			call.close()
			if _, err := call.wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestTimeLimitStartsAtTheEnd checks that the time limit counts from the
// last piece of the body: an upload may take longer (spec 003, Request
// bodies).
func TestTimeLimitStartsAtTheEnd(t *testing.T) {
	ts := newTested(&policy{}, limit)
	call := ts.open(t, document(func(x *policylog.Context) { x.TimeoutMs = 100 }))
	call.send(requestHeaders(false), requestBody([]byte("{"), false))
	time.Sleep(250 * time.Millisecond)
	call.send(requestBody([]byte("}"), true))
	call.close()
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	passed(t, out, []byte("{}"), true, false)
}

// TestRequestWithoutBodyHasATimeLimit checks that the limit holds for a
// request without a body as well (spec 003, ext_proc filter).
func TestRequestWithoutBodyHasATimeLimit(t *testing.T) {
	p := &policy{check: func(ctx context.Context, _ *Request) (Outcome, error) {
		<-ctx.Done()
		return Outcome{}, ctx.Err()
	}}
	ts := newTested(p, limit)
	call := ts.open(t, document(func(c *policylog.Context) { c.TimeoutMs = 50 }))
	call.send(requestHeaders(true))
	out, err := call.wait()
	if err != nil {
		t.Fatal(err)
	}
	rejected(t, out, 503, "policy_unavailable", "")
}

// TestFailures checks what the library answers if the policy cannot check:
// an error, a panic, a configuration it refuses.
func TestFailures(t *testing.T) {
	panics := &policy{check: func(context.Context, *Request) (Outcome, error) { panic("MARKER") }}
	fails := &policy{check: func(context.Context, *Request) (Outcome, error) { return Outcome{}, errFixed }}
	for _, c := range []struct {
		name    string
		p       *policy
		message string
	}{
		{"panic", panics, "internal error: string"},
		{"error", fails, errFixed.Error()},
	} {
		for _, onFailure := range []string{"deny", "allow"} {
			t.Run(c.name+"/"+onFailure, func(t *testing.T) {
				ts := newTested(c.p, limit)
				call := ts.open(t, document(func(x *policylog.Context) { x.OnFailure = onFailure }))
				call.send(requestHeaders(false), requestBody([]byte("{}"), true))
				call.close()
				out, err := call.wait()
				if err != nil {
					t.Fatal(err)
				}
				if onFailure == "deny" {
					rejected(t, out, 503, "policy_unavailable", "")
				} else {
					passed(t, out, []byte("{}"), true, false)
				}
				r := ts.recorded()[0]
				if r.verdict.Result != policylog.Failed || r.verdict.Message != c.message {
					t.Errorf("the record is %+v", r)
				}
			})
		}
	}
	t.Run("configuration", func(t *testing.T) {
		for _, configure := range []Configure{
			func(*policylog.Document) (Instance, error) { return nil, errors.New("mode is no string") },
			func(*policylog.Document) (Instance, error) { panic("MARKER") },
			func(*policylog.Document) (Instance, error) { return nil, nil },
		} {
			ts := &tested{policy: &policy{}}
			ts.server = newServer(configure, limit)
			ts.observe = func(r record) { ts.records = append(ts.records, r) }
			call := ts.open(t, document(nil))
			call.send(requestHeaders(false), requestBody([]byte("{}"), true))
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			rejected(t, out, 503, "policy_unavailable", "")
			if m := ts.records[0].verdict.Message; m == "" || bytes.Contains([]byte(m), []byte("MARKER")) {
				t.Errorf("the message is %q", m)
			}
		}
	})
	noConfig, err := json.Marshal(map[string]any{"context": testContext()})
	if err != nil {
		t.Fatal(err)
	}
	for _, onFailure := range []string{"deny", "allow"} {
		t.Run("no config/"+onFailure, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			doc := strings.Replace(string(noConfig), `"onFailure":"deny"`, `"onFailure":"`+onFailure+`"`, 1)
			call := ts.open(t, doc)
			call.send(requestHeaders(false), requestBody([]byte("{}"), true))
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			if onFailure == "deny" {
				rejected(t, out, 503, "policy_unavailable", "")
			} else {
				passed(t, out, []byte("{}"), true, false)
			}
			if r := ts.recorded()[0]; r.verdict.Message != "the document has no config" || len(ts.policy.requests()) != 0 {
				t.Errorf("the record is %+v", r)
			}
		})
		t.Run("no maxRequestBytes/"+onFailure, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			call := ts.open(t, document(func(x *policylog.Context) { x.MaxRequestBytes, x.OnFailure = 0, onFailure }))
			call.send(requestHeaders(false, length(2)...), requestBody([]byte("{}"), true))
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			if onFailure == "deny" {
				rejected(t, out, 503, "policy_unavailable", "")
			} else {
				passed(t, out, []byte("{}"), true, false)
			}
			if r := ts.recorded()[0]; r.verdict.Message != "the document has no maxRequestBytes" || len(ts.policy.requests()) != 0 {
				t.Errorf("the record is %+v", r)
			}
		})
	}
	t.Run("directions", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(func(c *policylog.Context) { c.Directions = []string{"request", "response"}; c.OnFailure = "allow" }))
		call.send(requestHeaders(false), requestBody([]byte("{}"), true))
		call.close()
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		passed(t, out, []byte("{}"), true, false)
		if r := ts.recorded()[0]; r.verdict.Result != policylog.Failed || r.effect != policylog.EffectPassed {
			t.Errorf("the record is %+v", r)
		}
	})
}

// TestPolicyCannotChangeTheBody checks that the body goes back as it
// arrived, whatever the policy assigns to its request: with the Content-Length
// that Envoy keeps, a longer body would become a request of its own.
func TestPolicyCannotChangeTheBody(t *testing.T) {
	for _, change := range []func(*Request){
		func(r *Request) { r.Body = append(r.Body[:len(r.Body):len(r.Body)], "GET /admin HTTP/1.1\r\n\r\n"...) },
		func(r *Request) { r.Body = nil },
		func(r *Request) { r.Body = r.Body[3:] },
	} {
		for _, p := range []*policy{
			{counting: change},
			{check: func(_ context.Context, r *Request) (Outcome, error) { change(r); return Outcome{}, nil }},
		} {
			ts := newTested(p, limit)
			call := ts.open(t, document(nil))
			call.send(requestHeaders(false, length(5)...), requestBody([]byte("hello"), true))
			call.close()
			out, err := call.wait()
			if err != nil {
				t.Fatal(err)
			}
			passed(t, out, []byte("hello"), true, false)
		}
	}
}

// TestPanicInTheLibrary checks that a panic in the stream itself ends the
// stream with an error, not the service.
func TestPanicInTheLibrary(t *testing.T) {
	ts := newTested(&policy{}, limit)
	ts.observe = func(record) { panic("MARKER") }
	call := ts.open(t, document(nil))
	call.send(requestHeaders(false), requestBody([]byte("{}"), true))
	out, err := call.wait()
	if status.Code(err) != codes.Internal || len(out) != 0 {
		t.Errorf("%v, %v", err, out)
	}
}

// TestNoDocument checks the streams that the library cannot serve: they end
// with an error and a fixed text, never with OK before the last answer.
func TestNoDocument(t *testing.T) {
	for _, doc := range []string{"", "{", `{"context":{"logLevel":"loud"}}`, document(func(c *policylog.Context) { c.TimeoutMs = 0 }), document(func(c *policylog.Context) { c.OnFailure = "" })} {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, doc)
		call.send(requestHeaders(true))
		out, err := call.wait()
		if status.Code(err) != codes.InvalidArgument || len(out) != 0 {
			t.Errorf("document %q: %v, %v", doc, err, out)
		}
	}
}

// TestBrokenStreams checks that a stream that ends early or brings
// messages out of order ends with an error, and gives its budget back.
func TestBrokenStreams(t *testing.T) {
	for _, c := range []struct {
		name     string
		messages []*procv3.ProcessingRequest
		code     codes.Code
	}{
		{"ends while collecting", []*procv3.ProcessingRequest{requestHeaders(false, length(10)...), requestBody([]byte("hello"), false)}, codes.Canceled},
		{"body first", []*procv3.ProcessingRequest{requestBody([]byte("x"), true)}, codes.FailedPrecondition},
		{"response headers", []*procv3.ProcessingRequest{requestHeaders(false), {Request: &procv3.ProcessingRequest_ResponseHeaders{}}}, codes.FailedPrecondition},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := newTested(&policy{}, limit)
			call := ts.open(t, document(nil))
			call.send(c.messages...)
			call.close()
			out, err := call.wait()
			if status.Code(err) != c.code || len(out) != 0 {
				t.Errorf("%v, %v", err, out)
			}
			if ts.bodies.reserved() != 0 {
				t.Errorf("%d bytes stay reserved", ts.bodies.reserved())
			}
		})
	}
	t.Run("an unknown body mode", func(t *testing.T) {
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(nil))
		m := requestHeaders(false)
		m.ProtocolConfig.RequestBodyMode = 2 // BUFFERED
		call.send(m)
		if _, err := call.wait(); status.Code(err) != codes.FailedPrecondition {
			t.Errorf("%v", err)
		}
	})
	t.Run("headers only", func(t *testing.T) {
		// A policy without requestBody: Envoy sends no body, also if one follows.
		ts := newTested(&policy{}, limit)
		call := ts.open(t, document(nil))
		m := requestHeaders(false)
		m.ProtocolConfig = nil
		call.send(m)
		call.close()
		out, err := call.wait()
		if err != nil {
			t.Fatal(err)
		}
		passed(t, out, nil, false, false)
		if ts.policy.checked[0].Body != nil {
			t.Error("the policy got a body")
		}
	})
}
