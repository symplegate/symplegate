package extproc

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	filterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	procv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/andreaseri/gatewright/sdk/internal/answer"
	"github.com/andreaseri/gatewright/sdk/internal/logline"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// piece is the largest piece of a body that the library returns to Envoy
// (spec 003, Request bodies).
const piece = 64 << 10

// atOnce is how soon after a wait for the body budget the rest of a body
// must arrive to count as on its way during the wait. A body of 8 MB that
// gRPC holds back by its window takes a few milliseconds to come over the
// socket.
const atOnce = 50 * time.Millisecond

// The gRPC errors with which the library ends a stream. Envoy writes their
// texts to its log, so they are fixed (spec 003, Status texts).
var (
	errNoDocument = status.Error(codes.InvalidArgument, "no document of gwr in x-gwr-config")
	errOrder      = status.Error(codes.FailedPrecondition, "a message that the library does not expect")
	errBodyMode   = status.Error(codes.FailedPrecondition, "a body mode other than FULL_DUPLEX_STREAMED")
	errInternal   = status.Error(codes.Internal, "internal error")
	errGone       = status.Error(codes.Canceled, "the stream ended")
)

// server serves the ext_proc streams of one service.
type server struct {
	procv3.UnimplementedExternalProcessorServer
	configs        *configs
	bodies, checks *budget
	// running counts the checks, which may outlive their streams.
	running sync.WaitGroup
	// observe gets what became of every request, for its line and the
	// metrics.
	observe func(record)
	now     func() time.Time
	// service is the name of the service, logs the buffer of its lines.
	service string
	logs    *logBuffer
	metrics *metrics
	// documents is the cache of documents, without a loader for a policy
	// that has none.
	documents *documents
}

// record is what became of a request.
type record struct {
	config  *config
	facts   policylog.Request
	verdict policylog.Verdict
	effect  string // of a failure: whether the request was denied or passed
	took    time.Duration
}

// conn is the part of the gRPC stream that the library uses.
type conn interface {
	Context() context.Context
	Recv() (*procv3.ProcessingRequest, error)
	Send(*procv3.ProcessingResponse) error
}

// Process serves one stream. The policies of this library act on requests
// only, so a stream carries one request.
func (s *server) Process(stream procv3.ExternalProcessor_ProcessServer) error {
	return s.process(stream)
}

func (s *server) process(stream conn) (err error) {
	var x *exchange
	defer func() {
		if r := recover(); r != nil {
			// Only an error keeps Envoy from going on without an answer.
			err = errInternal
			if x != nil && x.answered {
				err = nil
			}
		}
	}()
	raw := metadata.ValueFromIncomingContext(stream.Context(), configKey)
	if len(raw) != 1 {
		return errNoDocument
	}
	c := s.configs.get(raw[0])
	if c == nil {
		return errNoDocument
	}
	x = &exchange{server: s, stream: stream, config: c, ctx: stream.Context(), length: -1, steps: &steps{log: c.log}}
	x.facts.Direction = "request"
	x.body = held{budget: s.bodies}
	x.body.users.Store(1)
	defer x.releaseBody()
	// A request that ends without its line, e.g. one that Envoy ended,
	// takes no more steps either.
	defer x.steps.end()
	defer func() {
		if x.doc != nil {
			x.documents.release(x.doc)
		}
	}()
	return x.run()
}

// exchange is one request on its way through the library. Only the
// goroutine of the stream changes it.
type exchange struct {
	*server
	stream conn
	config *config
	ctx    context.Context

	facts   policylog.Request
	request Request
	// length is the value of Content-Length, -1 without one.
	length int64
	// hasBody is true if a body follows the headers, possibly an empty one.
	hasBody bool
	// pieces hold the body as it arrived until it is joined; size counts
	// every byte that arrived.
	pieces [][]byte
	size   int64
	// whole is true while the pieces are one slice of the size of
	// Content-Length, merged while the last piece is one that add made.
	whole, merged bool
	// trailers is true if the request ended with trailers, ended if its end
	// has arrived.
	trailers, ended bool
	body            held
	released        bool
	// begun is when the headers arrived, complete when the request had
	// arrived completely; answered is true once the last answer is sent.
	begun, complete time.Time
	answered        bool
	// steps writes the steps of the request until its line.
	steps *steps
	// doc is the document of the instance, nil for none. The request uses
	// it from its headers on.
	doc *docEntry
}

func (x *exchange) run() error {
	in, err := x.stream.Recv()
	if err != nil {
		return errGone
	}
	x.begun = x.now()
	headers := in.GetRequestHeaders()
	if headers == nil {
		return errOrder
	}
	x.attributes(in)
	bodyMode := filterv3.ProcessingMode_NONE
	if c := in.GetProtocolConfig(); c != nil {
		bodyMode = c.GetRequestBodyMode()
	}
	switch bodyMode {
	case filterv3.ProcessingMode_NONE:
	case filterv3.ProcessingMode_FULL_DUPLEX_STREAMED:
		x.hasBody = !headers.GetEndOfStream()
	default:
		return errBodyMode
	}
	x.headers(headers.GetHeaders())
	x.ended = !x.hasBody
	limit := x.config.doc.Context.MaxRequestBytes
	switch {
	case x.config.failure != "":
		return x.fail(x.config.failure, answer.UnavailableCode)
	case bodyMode == filterv3.ProcessingMode_FULL_DUPLEX_STREAMED && limit <= 0:
		return x.fail("the document has no maxRequestBytes", answer.UnavailableCode)
	case x.hasBody && x.length > limit:
		return x.tooLarge()
	case x.config.document != "" && x.documents.loader == nil:
		return x.fail("the service loads no documents", answer.UnavailableCode)
	case x.config.document != "":
		// The load runs during the upload (spec 010, Documents).
		x.doc = x.documents.use(x.config.document, x.config.dir, x.config.name)
		if x.doc.failedNow() {
			return x.fail(documentFailure, answer.UnavailableCode)
		}
	}
	// waited and free are when the latest wait for the body budget began
	// and ended, zero without one. The library reserves the Content-Length
	// before the first piece (spec 010, Library for local services).
	var waited, free time.Time
	got := func(start time.Time) {
		if !start.IsZero() {
			waited, free = start, x.now()
			x.steps.write(x.facts, "waited for the body budget", map[string]float64{"ms": ms(free.Sub(waited))})
		}
	}
	if x.hasBody && x.length > 0 {
		start, err := x.reserve(x.length, time.Time{})
		if err != nil {
			return x.noRoom(err)
		}
		got(start)
	}
	for !x.ended {
		in, err := x.stream.Recv()
		if err != nil {
			return errGone
		}
		x.attributes(in)
		switch r := in.GetRequest().(type) {
		case *procv3.ProcessingRequest_RequestBody:
			x.add(r.RequestBody.GetBody())
			x.ended = r.RequestBody.GetEndOfStream()
			if x.ended {
				x.startLimit(waited, free)
			}
			if x.size > limit {
				return x.tooLarge()
			}
			var deadline time.Time
			if x.ended {
				deadline = x.complete.Add(x.config.timeout)
			}
			if need := x.size - x.body.n; need > 0 {
				start, err := x.reserve(need, deadline)
				if err != nil {
					return x.noRoom(err)
				}
				got(start)
			}
		case *procv3.ProcessingRequest_RequestTrailers:
			x.trailers, x.ended = true, true
			x.startLimit(waited, free)
		default:
			return errOrder
		}
	}
	return x.decide()
}

// startLimit starts the time limit once the end of the body has arrived: one
// limit then covers the wait for the body budget and the check. An end that
// arrives at once after a wait was on its way during the wait, so the limit
// counts from the start of the wait (spec 010, Memory).
func (x *exchange) startLimit(waited, free time.Time) {
	x.complete = x.now()
	if !waited.IsZero() && x.complete.Sub(free) < atOnce {
		x.complete = waited
	}
}

// attributes reads what Envoy sends along: the IDs and the client (spec 003,
// ext_proc filter).
func (x *exchange) attributes(in *procv3.ProcessingRequest) {
	all := map[string]any{}
	for _, a := range in.GetAttributes() {
		maps.Copy(all, a.AsMap())
	}
	text := func(name string, to *string) {
		if v, ok := all[name].(string); ok {
			*to = v
		}
	}
	text("xds.route_name", &x.facts.Route)
	text("request.id", &x.facts.RequestID)
	text("request.headers['x-correlation-id']", &x.facts.CorrelationID)
	text("request.headers['traceparent']", &x.facts.Traceparent)
	text("filter_state['wasm.client_id']", &x.facts.ClientID)
	text("filter_state['wasm.plan']", &x.facts.Plan)
}

// headers reads the headers of the request.
func (x *exchange) headers(h *corev3.HeaderMap) {
	for _, v := range h.GetHeaders() {
		value := v.GetValue()
		if raw := v.GetRawValue(); raw != nil {
			value = string(raw)
		}
		x.request.Headers = append(x.request.Headers, Header{Name: v.GetKey(), Value: value})
		switch v.GetKey() {
		case ":method":
			x.request.Method = value
		case ":path":
			x.request.Path = value
		case "content-length":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil && n >= 0 && value[0] != '+' {
				x.length = n
			}
		}
	}
}

// add keeps a piece of the body. With Content-Length the pieces go into one
// slice of that size, so that joining them costs no second copy; a single
// piece with the whole body stays as it is. Small pieces without it are
// merged into pieces of up to 64 KiB: each piece costs memory of its own
// that the budget does not count. A merged piece grows as its bytes arrive,
// so that it holds at most about twice what the budget counts.
func (x *exchange) add(data []byte) {
	if len(data) == 0 {
		return
	}
	x.size += int64(len(data))
	last := len(x.pieces) - 1
	switch {
	case last < 0:
		x.pieces = [][]byte{data}
	case x.whole:
		x.pieces[0] = append(x.pieces[0], data...)
	case x.length > 0 && last == 0 && x.size <= x.length:
		x.pieces[0], x.whole = append(append(make([]byte, 0, x.length), x.pieces[0]...), data...), true
	case len(x.pieces[last]) < piece && len(data) < piece:
		if !x.merged {
			// A piece of its own, so that no slice of the message grows.
			x.pieces[last], x.merged = slices.Clip(x.pieces[last]), true
		}
		x.pieces[last] = append(x.pieces[last], data...)
	default:
		x.pieces, x.merged = append(x.pieces, data), false
	}
}

// reserve gets body budget, waiting at most until the deadline, or for the
// time limit without one. It returns when the wait began, zero if the budget
// had room at once.
func (x *exchange) reserve(n int64, deadline time.Time) (time.Time, error) {
	if x.body.n+n > x.bodies.size {
		return time.Time{}, errNeverFits
	}
	if x.bodies.take(n) {
		x.body.n += n
		return time.Time{}, nil
	}
	start := x.now()
	if deadline.IsZero() {
		deadline = start.Add(x.config.timeout)
	}
	ctx, cancel := context.WithDeadline(x.ctx, deadline)
	defer cancel()
	if err := x.bodies.reserve(ctx, n); err != nil {
		return start, err
	}
	x.body.n += n
	return start, nil
}

// releaseBody gives back the body budget as far as the request is
// concerned; a check that still runs keeps it until it ends.
func (x *exchange) releaseBody() {
	if !x.released {
		x.released = true
		x.body.done()
	}
}

// decide lets the policy check the complete request, at most for the time
// limit, and answers (spec 003, Request bodies).
func (x *exchange) decide() error {
	if x.complete.IsZero() {
		x.complete = x.now()
	}
	if x.hasBody {
		x.request.Body = join(x.pieces, x.size)
	}
	x.pieces = nil
	ctx, cancel := context.WithDeadline(x.ctx, x.complete.Add(x.config.timeout))
	defer cancel()
	if x.doc != nil {
		if answered, err := x.waitForDocument(ctx); answered {
			return err
		}
		if x.doc.failure != "" {
			return x.fail(documentFailure, answer.UnavailableCode)
		}
		x.request.Document = x.doc.doc
		x.documents.pin(x.doc)
	}
	c := &check{done: make(chan result, 1)}
	x.steps.begin(x.facts)
	x.request.steps = x.steps
	x.body.users.Add(1)
	x.running.Add(1)
	// The policy gets a copy of the Request, so that it cannot change the
	// length of what pass returns; the bytes are shared.
	r := x.request
	doc := x.doc
	go c.run(ctx, x.config.instance, &r, x.checks, func() {
		x.body.done()
		if doc != nil {
			x.documents.release(doc)
		}
		x.running.Done()
	})
	select {
	case r := <-c.done:
		return x.answer(r)
	case <-ctx.Done():
		if x.ctx.Err() != nil {
			return errGone
		}
		if c.phase.Load() == waitingForBudget {
			return x.overloaded()
		}
		return x.fail("the check took longer than the time limit", answer.UnavailableCode)
	}
}

// waitForDocument waits within the time limit until the load of the
// document has ended. If the limit passes first, it answers the request and
// returns true; a stream that Envoy ended meanwhile gets no answer.
func (x *exchange) waitForDocument(ctx context.Context) (bool, error) {
	if ended(x.doc) {
		return false, nil
	}
	start := time.Now()
	select {
	case <-x.doc.done:
		x.steps.write(x.facts, "waited for the document", map[string]float64{"ms": ms(time.Since(start))})
		return false, nil
	case <-ctx.Done():
		if x.ctx.Err() != nil {
			return true, errGone
		}
		return true, x.fail("the document was not loaded within the time limit", answer.UnavailableCode)
	}
}

// documentName is data.document of the line: info.version, or the digest in
// the path while the document is not loaded or has no version (spec 010,
// Logs and metrics).
func (x *exchange) documentName() string {
	switch {
	case x.doc == nil:
		return ""
	case ended(x.doc) && x.doc.version != "":
		return x.doc.version
	}
	return x.doc.digest()
}

// answer turns the result of a check into the answer.
func (x *exchange) answer(r result) error {
	switch {
	case r.failure != "":
		return x.fail(r.failure, answer.UnavailableCode)
	case r.overloaded:
		return x.overloaded()
	}
	if r.outcome.Document == "" {
		r.outcome.Document = x.documentName()
	}
	v := verdict(r.outcome, x.config.report, x.size).Checked()
	switch v.Result {
	case policylog.Failed:
		return x.fail(v.Message, answer.UnavailableCode)
	case policylog.Rejected:
		x.record(v, "")
		return x.reject(v.Status, v.Code, r.outcome.Violations[0].Detail(), false)
	}
	x.record(v, "")
	return x.pass()
}

// tooLarge answers a body above context.maxRequestBytes: 413, or in report
// mode the body passes unchecked (spec 010, report).
func (x *exchange) tooLarge() error {
	const message = "the body is larger than context.maxRequestBytes"
	if x.config.report {
		x.record(policylog.Verdict{Result: policylog.Unchecked, Message: message, Data: x.data()}, "")
		return x.pass()
	}
	x.record(policylog.Reject(tooLargeStatus, tooLargeCode, message, x.data()), "")
	return x.reject(tooLargeStatus, tooLargeCode, "", false)
}

// noRoom answers a request for which the body budget had no room. A body
// larger than the whole budget is a failure of the service: it could never
// be checked, and Retry-After would invite the client to try again.
func (x *exchange) noRoom(err error) error {
	if errors.Is(err, errNeverFits) && x.ctx.Err() == nil {
		return x.fail("the body is larger than the body budget of the service", answer.UnavailableCode)
	}
	return x.overloaded()
}

// overloaded answers a request for which no budget became free in time. A
// stream that Envoy ended while it waited gets no answer and no record.
func (x *exchange) overloaded() error {
	if x.ctx.Err() != nil {
		return errGone
	}
	return x.fail("no memory became free within the time limit", answer.OverloadedCode)
}

// fail answers a request that the policy could not check. It passes in
// report mode, and with onFailure: allow unless the cause is the load, which
// always gives 503 policy_overloaded (decided, Andreas, 2026-12-27).
func (x *exchange) fail(message, code string) error {
	v := policylog.Verdict{Result: policylog.Failed, Status: answer.UnavailableStatus, Code: code, Message: message, Data: x.data()}
	if x.config.report || x.config.doc.Context.OnFailure == "allow" && code == answer.UnavailableCode {
		x.record(v, policylog.EffectPassed)
		return x.pass()
	}
	x.record(v, policylog.EffectDenied)
	return x.reject(v.Status, code, "", code == answer.OverloadedCode)
}

// data is the field data of a line without a check. A configuration that
// the policy or the library refused has no mode, as in the metrics.
func (x *exchange) data() data {
	d := data{Document: x.documentName(), BodyBytes: x.size}
	switch {
	case x.config.instance == nil:
	case x.config.report:
		d.Mode = "report"
	default:
		d.Mode = "reject"
	}
	return d
}

// record hands what became of the request to its line and the metrics.
// durationMs counts from the end of the body, or from the headers for an
// answer before it (spec 010, Logs and metrics).
func (x *exchange) record(v policylog.Verdict, effect string) {
	x.steps.end()
	from := x.complete
	if from.IsZero() {
		from = x.begun
	}
	x.observe(record{config: x.config, facts: x.facts, verdict: v.Checked(), effect: effect, took: x.now().Sub(from)})
}

// reject answers the request itself. Envoy then ignores the stream.
func (x *exchange) reject(status int, code, detail string, retry bool) error {
	if x.stream.Send(rejection(status, code, detail, retry)) != nil {
		return errGone
	}
	x.answered = true
	return nil
}

// pass lets the request go on: the answer to its headers, its body as
// collected, the pieces that are still to come as they arrive, and its end on
// its own (spec 003, Request bodies). The bytes stay as they are.
func (x *exchange) pass() error {
	if x.stream.Send(headersPass()) != nil {
		return errGone
	}
	collected := x.pieces
	if x.request.Body != nil {
		collected = [][]byte{x.request.Body}
	}
	for _, p := range collected {
		if err := x.send(p); err != nil {
			return err
		}
	}
	x.pieces = nil
	x.releaseBody()
	for !x.ended {
		in, err := x.stream.Recv()
		if err != nil {
			return errGone
		}
		switch r := in.GetRequest().(type) {
		case *procv3.ProcessingRequest_RequestBody:
			if err := x.passOn(r.RequestBody.GetBody()); err != nil {
				return err
			}
			x.ended = r.RequestBody.GetEndOfStream()
		case *procv3.ProcessingRequest_RequestTrailers:
			x.trailers, x.ended = true, true
		default:
			return errOrder
		}
	}
	switch {
	case !x.hasBody:
	case x.trailers:
		if x.stream.Send(trailersPass()) != nil {
			return errGone
		}
	default:
		if x.stream.Send(bodyPiece(nil, true)) != nil {
			return errGone
		}
	}
	x.answered = true
	x.drain()
	return nil
}

// passOn returns a piece of a body that passes unchecked. It counts in the
// body budget while the library holds it, and waiting for the budget holds
// the client back. A piece for which no budget becomes free within the time
// limit passes all the same: the request has already been let through, in
// report mode or after a failure with onFailure: allow.
func (x *exchange) passOn(data []byte) error {
	n := int64(len(data))
	ctx, cancel := context.WithTimeout(x.ctx, x.config.timeout)
	err := x.bodies.reserve(ctx, n)
	cancel()
	if err != nil {
		if x.ctx.Err() != nil {
			return errGone
		}
		n = 0
	}
	defer x.bodies.release(n)
	return x.send(data)
}

// send returns a piece of the body in pieces of at most 64 KiB, none of them
// with the end.
func (x *exchange) send(data []byte) error {
	for len(data) > 0 {
		n := min(len(data), piece)
		if x.stream.Send(bodyPiece(data[:n], false)) != nil {
			return errGone
		}
		data = data[n:]
	}
	return nil
}

// drain keeps the stream open until Envoy closes it: a stream that ends with
// the status OK lets Envoy go on without the service (spec 003, What
// onFailure: deny does not cover).
func (x *exchange) drain() {
	for {
		if _, err := x.stream.Recv(); err != nil {
			return
		}
	}
}

// join returns the pieces of a body as one slice, an empty one for none.
func join(pieces [][]byte, size int64) []byte {
	if len(pieces) == 1 {
		return pieces[0]
	}
	out := make([]byte, 0, size)
	for _, p := range pieces {
		out = append(out, p...)
	}
	return out
}

// held is the body budget of a request. The bytes are given back when the
// request and its check, which reads the body, are both done with them.
type held struct {
	budget *budget
	// n is changed by the request before its check starts.
	n     int64
	users atomic.Int32
}

func (h *held) done() {
	if h.users.Add(-1) == 0 {
		h.budget.release(h.n)
	}
}

// The phases of a check, for the answer when the time limit passes.
const (
	counting int32 = iota
	waitingForBudget
	checking
)

// check runs the policy on a complete request. It may outlive the answer and
// then keeps its memory until it ends (spec 010, Library for local services).
type check struct {
	phase atomic.Int32
	done  chan result
}

type result struct {
	outcome    Outcome
	failure    string // why the policy could not check
	overloaded bool
}

func (c *check) run(ctx context.Context, instance Instance, r *Request, checks *budget, release func()) {
	defer release()
	defer func() {
		if p := recover(); p != nil {
			c.done <- result{failure: logline.Crash(p)}
		}
	}()
	// A request that has its answer needs no check. Its end has been
	// answered by the time limit or by Envoy.
	if ctx.Err() != nil {
		return
	}
	c.phase.Store(counting)
	start := time.Now()
	cost, v := instance.Cost(r)
	r.Step("scanned the request", map[string]float64{"ms": ms(time.Since(start)), "bytes": float64(max(cost, 0))})
	if v != nil {
		c.done <- result{outcome: Outcome{Violations: []Violation{*v}, Total: 1, Operation: r.operation}}
		return
	}
	cost = max(cost, 0)
	c.phase.Store(waitingForBudget)
	if !checks.take(cost) {
		start = time.Now()
		switch err := checks.reserve(ctx, cost); {
		case errors.Is(err, errNeverFits):
			c.done <- result{outcome: Outcome{Violations: []Violation{{Code: TooComplexCode, Status: tooComplexStatus}}, Total: 1, Operation: r.operation}}
			return
		case err != nil:
			c.done <- result{overloaded: true}
			return
		}
		r.Step("waited for the check budget", map[string]float64{"ms": ms(time.Since(start))})
	}
	defer checks.release(cost)
	if ctx.Err() != nil {
		return
	}
	c.phase.Store(checking)
	start = time.Now()
	o, err := instance.Check(ctx, r)
	r.Step("checked the request", map[string]float64{"ms": ms(time.Since(start))})
	if err != nil {
		c.done <- result{failure: err.Error()}
		return
	}
	if o.Operation == "" {
		o.Operation = r.operation
	}
	c.done <- result{outcome: o}
}

// The answers that let a request pass.

func headersPass() *procv3.ProcessingResponse {
	return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestHeaders{RequestHeaders: &procv3.HeadersResponse{Response: &procv3.CommonResponse{}}}}
}

func trailersPass() *procv3.ProcessingResponse {
	return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestTrailers{RequestTrailers: &procv3.TrailersResponse{}}}
}

func bodyPiece(data []byte, end bool) *procv3.ProcessingResponse {
	return &procv3.ProcessingResponse{Response: &procv3.ProcessingResponse_RequestBody{RequestBody: &procv3.BodyResponse{Response: &procv3.CommonResponse{
		BodyMutation: &procv3.BodyMutation{Mutation: &procv3.BodyMutation_StreamedResponse{StreamedResponse: &procv3.StreamedBodyResponse{Body: data, EndOfStream: end}}},
	}}}}
}
