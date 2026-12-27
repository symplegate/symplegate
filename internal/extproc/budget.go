package extproc

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// budget is a number of bytes that requests reserve before they hold them
// (spec 010, Memory). A request that waits does not hold back a smaller one
// behind it that fits: every wait ends with the time limit of its request, so
// a large request waits at most that long.
type budget struct {
	mu      sync.Mutex
	size    int64
	used    int64
	waiting []*waiter
}

type waiter struct {
	n     int64
	ready chan struct{} // closed when the bytes are reserved
}

// errNeverFits is the answer to a reservation larger than the whole budget.
var errNeverFits = errors.New("more than the whole budget")

func newBudget(size int64) *budget { return &budget{size: size} }

// take reserves n bytes if they are free now.
func (b *budget) take(n int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > b.size || b.used+n > b.size {
		return false
	}
	b.used += n
	return true
}

// reserve waits until n bytes are free and reserves them, or returns the error
// of ctx. A reservation of 0 bytes succeeds at once.
func (b *budget) reserve(ctx context.Context, n int64) error {
	if n > b.size {
		return errNeverFits
	}
	b.mu.Lock()
	if b.used+n <= b.size {
		b.used += n
		b.mu.Unlock()
		return nil
	}
	w := &waiter{n: n, ready: make(chan struct{})}
	b.waiting = append(b.waiting, w)
	b.mu.Unlock()
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		b.mu.Lock()
		defer b.mu.Unlock()
		select {
		case <-w.ready:
			// The bytes became free at the same time; give them back.
			b.used -= n
			b.wake()
		default:
			b.remove(w)
		}
		return ctx.Err()
	}
}

// release gives back n reserved bytes.
func (b *budget) release(n int64) {
	if n == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= n
	b.wake()
}

// reserved returns the bytes that are reserved now.
func (b *budget) reserved() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// wake reserves for every waiter that fits, the longest waiting first.
func (b *budget) wake() {
	kept := b.waiting[:0]
	for _, w := range b.waiting {
		if b.used+w.n <= b.size {
			b.used += w.n
			close(w.ready)
			continue
		}
		kept = append(kept, w)
	}
	clear(b.waiting[len(kept):])
	b.waiting = kept
}

func (b *budget) remove(w *waiter) {
	for i, x := range b.waiting {
		if x == w {
			b.waiting = slices.Delete(b.waiting, i, i+1)
			return
		}
	}
}
