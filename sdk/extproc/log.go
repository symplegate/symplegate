package extproc

import (
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andreaseri/gatewright/sdk/internal/logline"
	"github.com/andreaseri/gatewright/sdk/policylog"
)

// logSize is the size of the buffer of the lines (spec 010, Logs and
// metrics).
const logSize = 1 << 20

// logBuffer writes lines in order to out, through a buffer of size bytes,
// counted with their line feed. A line that does not fit is dropped and
// counted, so that slow output never holds a request. Without out it writes
// nothing, as in most tests.
type logBuffer struct {
	out     io.Writer
	size    int
	dropped atomic.Int64

	mu sync.Mutex
	// pending are the lines that the writer has not taken yet, taken the
	// bytes that it is writing.
	pending []byte
	taken   int
	closed  bool
	wake    chan struct{}
	done    chan struct{} // closed when the writer has ended
}

func newLogBuffer(out io.Writer, size int) *logBuffer {
	b := &logBuffer{out: out, size: size, wake: make(chan struct{}, 1), done: make(chan struct{})}
	if out == nil {
		close(b.done)
		return b
	}
	go b.run()
	return b
}

// write takes a line without its line feed. It never waits for the output.
func (b *logBuffer) write(_ policylog.Level, line []byte) {
	if b.out == nil {
		return
	}
	b.mu.Lock()
	if b.closed || len(b.pending)+b.taken+len(line)+1 > b.size {
		b.mu.Unlock()
		b.dropped.Add(1)
		return
	}
	b.pending = append(append(b.pending, line...), '\n')
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// run writes what is pending until the buffer is closed and empty.
func (b *logBuffer) run() {
	defer close(b.done)
	var spare []byte
	for {
		b.mu.Lock()
		if len(b.pending) == 0 {
			closed := b.closed
			b.mu.Unlock()
			if closed {
				return
			}
			<-b.wake
			continue
		}
		batch := b.pending
		b.pending, b.taken = spare[:0], len(batch)
		b.mu.Unlock()
		_, _ = b.out.Write(batch) // a line that cannot be written is lost
		b.mu.Lock()
		b.taken, spare = 0, batch
		b.mu.Unlock()
	}
}

// close takes no more lines and waits until the rest is written, at most
// until the deadline. It reports whether everything was written.
func (b *logBuffer) close(deadline time.Time) bool {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case <-b.done:
		return true
	case <-t.C:
		return false
	}
}

// steps writes the steps of one request at the level debug, until the line
// of the request is written (spec 010, Logs and metrics). The check of a
// request writes them as well, from its own goroutine.
type steps struct {
	mu    sync.Mutex
	log   *logline.Log
	facts policylog.Request
	ended bool
}

// write writes a step for the request as the stream knows it.
func (s *steps) write(facts policylog.Request, message string, data any) {
	s.writeWith(&facts, message, data)
}

// begin keeps the facts of the request for the steps of its check.
func (s *steps) begin(facts policylog.Request) {
	s.mu.Lock()
	s.facts = facts
	s.mu.Unlock()
}

// add writes a step of the check, with the facts known when it began.
func (s *steps) add(message string, data any) { s.writeWith(nil, message, data) }

// writeWith encodes a step outside the lock, so that data that is slow to
// encode, or that writes a step itself, holds no answer. The line is handed
// over under the lock, so that no step follows the line of its request.
func (s *steps) writeWith(facts *policylog.Request, message string, data any) {
	s.mu.Lock()
	if facts != nil {
		s.facts = *facts
	}
	if s.ended || s.log == nil {
		s.mu.Unlock()
		return
	}
	l, f := *s.log, s.facts
	s.mu.Unlock()
	write := l.Write
	l.Write = func(level policylog.Level, line []byte) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.ended {
			write(level, line)
		}
	}
	l.Step(f, message, data)
}

// end drops every later step.
func (s *steps) end() {
	s.mu.Lock()
	s.ended = true
	s.mu.Unlock()
}

// ms is a duration in milliseconds, as durationMs gives it.
func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// write writes the line of a request and counts it. Neither may hold or
// change what becomes of the request.
func (s *server) write(r record) {
	defer func() { _ = recover() }()
	if r.config.log != nil {
		r.config.log.Verdict(r.facts, r.verdict, r.effect, r.took)
	}
	s.metrics.count(r)
}

// event writes a line of the service, whatever the level of the instances
// (spec 003, Logging of custom policies).
func (s *server) event(level policylog.Level, event, message string, data any) {
	l := &logline.Log{Context: policylog.Context{LogLevel: policylog.Debug}, Type: "extProc", Runtime: s.service, Write: s.logs.write, Now: s.now}
	l.Event(level, event, message, data)
}

// instanceLog returns the log of an instance, filtered by its level.
func (s *server) instanceLog(c policylog.Context) *logline.Log {
	return &logline.Log{Context: c, Type: "extProc", Runtime: s.service, Write: s.logs.write, Now: s.now}
}
