package apply

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/files"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/agent/status"
)

// The volumes that the agent writes to for others.
const (
	Generated = "/etc/envoy/generated"
	Data      = "/etc/gwr/files"
)

// Engine writes targets to the disk. It is for one goroutine at a time.
type Engine struct {
	generated, data files.Volume
	envoy           *envoy.Client
	blobs           *state.Blobs
	report          *status.Reporter
	// confirm is confirmTimeout. poll is the time between two looks at Envoy,
	// and use the longest wait for what Envoy has confirmed and does not use. pass
	// is the time for requests that Envoy has sent to a group by its old routes.
	confirm, poll, use, pass time.Duration
	// young is the age up to which a socket on which nobody listens can belong
	// to an Envoy that starts.
	young time.Duration

	// After is called with every file that was written or removed. It is for
	// tests, which stop the agent there.
	After func(path string)

	// seen says that Envoy was ready since the agent reported last that it is not.
	seen bool
	// written is the start of the Envoy whose end says nothing about the files:
	// it ran before the agent had written them, or has confirmed them. tried is a
	// later one that Settle has seen.
	written, tried time.Time
	// waits is the target that lies on the disk and that Envoy has not confirmed
	// yet, nil if there is none.
	waits *Target
	// told are the problems that a run has reported and that still hold.
	told map[string]bool
}

// New returns an engine that writes below root, which is "" in a pod.
func New(root string, e *envoy.Client, b *state.Blobs, r *status.Reporter, confirmTimeout time.Duration) *Engine {
	return &Engine{
		generated: files.Volume{Dir: root + Generated, Mode: files.Mode, DirMode: files.DirMode},
		// The validators run as other users than the agent.
		data:  files.Volume{Dir: root + Data, Mode: 0o644, DirMode: 0o755},
		envoy: e, blobs: b, report: r,
		confirm: confirmTimeout, poll: 200 * time.Millisecond, use: 10 * time.Second, pass: time.Second,
		young: 5 * time.Second,
		After: func(string) {}, told: map[string]bool{},
	}
}

// Apply writes stages 1 to 4 of a new target. If Envoy does not take it, Apply
// goes back to last, the target that Envoy confirmed last, nil if there is none.
// settled says that Envoy has confirmed the target that then lies on the disk.
// An error is a *source.Refusal, or that of ctx, which ends the change before
// its next write. A refusal with source.Never holds as long as next.Mark stays.
func (e *Engine) Apply(ctx context.Context, next, last *Target) (settled bool, err error) {
	for _, path := range slices.Sorted(maps.Keys(next.Files)) {
		if f := next.Files[path]; f.unknown && f.SHA256 == "" {
			return false, e.run(ctx, next, false).refusal(source.Later, status.CredentialMissing, inEnvoy+path, "the file changes, and the agent does not know a value in it")
		}
	}
	if last != nil {
		// Whatever is missing on the disk would otherwise be missing during the
		// change (spec 004, Two kinds of change).
		r := e.run(ctx, cmp.Or(e.waits, last), true)
		r.ahead = true
		_, err := r.stages()
		if refusal := (*source.Refusal)(nil); errors.As(err, &refusal) {
			refusal.Digest, refusal.Revision = next.Bundle.Digest, next.Bundle.Manifest.Revision
		}
		if err != nil {
			return false, err
		}
		last.hold(e.generated)
		defer e.release(last)
	}
	clusters := read(e.generated, clustersFile)
	r := e.run(ctx, next, false)
	r.last = last
	settled, err = r.stages()
	// Without a file for a subscription, nothing has changed for anybody.
	if err != nil && !r.touched {
		return false, err
	}
	if e.waits = nil; !settled && err == nil {
		e.waits = next
	}
	refusal := (*source.Refusal)(nil)
	if !errors.As(err, &refusal) {
		return settled, err
	}
	if r.stage > 2 {
		clusters = nil
	}
	return e.back(r, refusal, clusters)
}

// release gives the memory for what last held back, unless a change can still go
// back to it.
func (e *Engine) release(last *Target) {
	if e.waits == nil {
		last.release()
	}
}

// Waits reports whether a target lies on the disk and Envoy can still confirm it.
func (e *Engine) Waits(t *Target) bool {
	return e.waits != nil && e.waits.Bundle.Digest == t.Bundle.Digest && e.waits.Mark() == t.Mark()
}

// back returns to the last target after a refusal of a change. clusters is the
// cds.yaml of before if nothing uses the new clusters yet, or nil.
func (e *Engine) back(from *run, refusal *source.Refusal, clusters []byte) (settled bool, err error) {
	e.waits = nil
	last := from.last
	if last == nil {
		if from.gone {
			// Envoy can have had another reason. The next one tells.
			refusal.Again = source.Later
		}
		if refusal.Again != source.Never {
			e.waits = from.t // the files stay
		}
		return false, refusal
	}
	if last.Bundle.Digest == from.t.Bundle.Digest {
		refusal.Text += "; the gateway goes back to the files of before"
	} else {
		refusal.Text += "; the gateway goes back to " + last.Bundle.Digest
	}
	r := e.run(from.ctx, last, true)
	r.rollback, r.mute, r.gone, r.clusters = true, from.mute, from.gone, clusters
	if settled, err = r.stages(); from.ctx.Err() != nil {
		return false, err
	}
	return settled, refusal
}

// Restore writes stages 1 to 4 of the target that the agent wrote last, as far
// as the disk or Envoy differs from it: after a restart or drift. It reports
// what goes wrong, goes on, and returns false. Its error is that of Apply, for a
// change that has not begun or that ctx ended.
func (e *Engine) Restore(ctx context.Context, t *Target) (settled bool, err error) {
	settled, err = e.run(ctx, t, true).stages()
	if err == nil {
		if e.waits = nil; !settled {
			e.waits = t
		}
	}
	return settled, err
}

// Settle confirms next once Envoy runs, after Apply wrote it without Envoy. Until
// then it returns false and no error, or a refusal with source.Soon if Envoy does
// not answer. If Envoy refuses a file, or has read the files and ended, Settle
// goes back to last.
func (e *Engine) Settle(ctx context.Context, next, last *Target) (settled bool, err error) {
	ready, err := e.envoy.Ready(ctx)
	if ctx.Err() != nil {
		return false, context.Cause(ctx)
	}
	defer e.release(last)
	r := e.run(ctx, next, false)
	r.last = last
	refusal := (*source.Refusal)(nil)
	switch {
	case err == nil && ready:
		if settled, err = r.stages(); !errors.As(err, &refusal) || refusal.Again == source.Soon {
			if settled {
				e.waits = nil
			}
			return settled, err
		}
		return e.back(r, refusal, nil)
	case err != nil && !errors.Is(err, envoy.ErrDown):
		return false, r.silent(err)
	}
	started, none := e.envoy.Started()
	if none != nil || started.Equal(e.written) {
		return false, nil
	}
	// Nobody listens on the socket, or it is that of the next Envoy already.
	ended := errors.Is(err, envoy.ErrDown) && time.Since(started) >= e.young || !e.tried.IsZero() && !e.tried.Equal(started)
	if e.tried = started; !ended {
		return false, nil
	}
	e.written, e.tried = started, time.Time{}
	return e.back(r, r.ended("Envoy read the files and ended"), nil)
}

// Drift returns the files that are not as t says, on the disk or in Envoy, and
// whether Envoy answers. What only waits for stage 5 is not among them.
func (e *Engine) Drift(ctx context.Context, t *Target) (differ []string, live bool, err error) {
	defer t.drop()
	r := e.run(ctx, t, true)
	if err := r.look(); err != nil {
		return nil, false, err
	}
	differ, err = r.differing()
	return differ, err == nil && !r.blind, err
}

// Clean is stage 5: it removes what t does not need. The caller waits drainTime
// after the last file of stage 4. done is false if something had to stay: the
// disk or Envoy differs from t, or Envoy does not take the file of clusters.
func (e *Engine) Clean(ctx context.Context, t *Target) (done bool, err error) {
	defer t.drop()
	r := e.run(ctx, t, true)
	if err := r.look(); err != nil {
		return false, err
	}
	differ, err := r.differing()
	if err != nil {
		return false, r.fail(err)
	}
	if len(differ) > 0 {
		return false, nil
	}
	r.stage, r.changes = 5, true
	if err := r.step([]string{clustersFile}, nil, false, ""); err != nil {
		return false, err
	}
	if !r.failed {
		err = r.remove()
	}
	return err == nil && !r.failed, err
}
