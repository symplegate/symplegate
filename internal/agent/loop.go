package agent

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/agent/credentials"
	"github.com/andreaseri/gatewright/internal/agent/envoy"
	"github.com/andreaseri/gatewright/internal/agent/files"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/secrets"
)

// The times of the loop.
const (
	beat       = time.Second     // it looks this often at what is due
	driftEvery = time.Minute     // it compares the files and Envoy with the state
	soon       = 5 * time.Second // it tries again what costs no request
	firstPause = time.Second
	longPause  = 5 * time.Minute
	newPause   = 30 * time.Second // the longest in a pod that has never applied a bundle
)

// loop brings the bundle that the tag names to Envoy, with the values of the
// secret store and in the time slice that holds, and keeps it there. One
// goroutine runs it and does all the writing. Requests to the registry and to
// the secret store have one goroutine each at a time, so that no slow answer
// holds up a time slice.
//
// The loop has no events and no timers of its own. Once a second it looks at
// everything that can be due, so it does not matter in which order things happen
// or whether somebody sets the clock.
type loop struct {
	*Agent
	loader *source.Loader
	reader *secrets.Reader
	engine *apply.Engine
	store  *state.Store
	blobs  *state.Blobs
	// sockets is the directory with the sockets of the services.
	sockets string

	// applied is what Envoy has confirmed, and written what the agent has written
	// since and Envoy has not confirmed yet, nil if there is none.
	applied, written *version
	// next is the bundle that the tag names if it is neither of them.
	next *candidate
	// desired is the digest that the tag names, "" before the first answer, since
	// when the agent asked for it, and revision that of its bundle, "" before it
	// was read.
	desired, revision string
	since             time.Time
	// refused are the files that Envoy did not take.
	refused []state.Refused

	poll, refresh, drift, clean pause
	// quiet is until when the secret store allows no request.
	quiet time.Time
	// all says that POST /sync has asked for the values of all credentials, also
	// of pinned ones.
	all bool
	// polling and reading say that a goroutine is on its way, and results are
	// what they bring back, to be called by the loop.
	polling, reading bool
	results          chan func()
	lanes            sync.WaitGroup
	// matches says that the files and Envoy were as applied says when the loop
	// looked last.
	matches bool
	// begun says that a change was stopped, by the end of an agent or by a drain.
	begun bool
	// lost says that a file is gone together with the value in it: the store has
	// another one, which Envoy has refused.
	lost bool
	// started is the start of Envoy that the loop knows, starting says that this
	// Envoy was not ready yet, and running is its version, "" if it did not say.
	started  time.Time
	starting bool
	running  string
	// told are the problems that were reported last, by what they are about. For a
	// refused change that is the slice as well.
	told map[string]string
}

// version is a bundle with the values of its credentials.
type version struct {
	bundle *source.Bundle
	// values are nil after a restart, until the agent has read them.
	values secrets.Values
	set    *credentials.Set
	target *apply.Target
	// at is when it was applied, and since when the agent learned that it should.
	at, since time.Time
	// fresh are values that the agent has read since and that are not in use.
	fresh *reading
	// looked is the last slice that the loop has judged for it, -1 if another one
	// is due. retry holds for the slice tried.
	looked, tried int
	retry         pause
}

type reading struct {
	values secrets.Values
	set    *credentials.Set
	// judged says that Envoy has not taken them in the slice that holds.
	judged bool
}

// known returns the values that the agent read last, nil if there are none.
func (v *version) known() secrets.Values {
	if v.fresh != nil {
		return v.fresh.values
	}
	return v.values
}

// candidate is a bundle on its way to Envoy.
type candidate struct {
	digest string
	since  time.Time
	bundle *source.Bundle // nil before it was loaded
	// values are kept for another try: a pinned one never changes.
	// asked is when the agent began to read them.
	values secrets.Values
	asked  time.Time
	set    *credentials.Set // nil before the values were read
	// warnings are for the time when it is applied.
	warnings []*status.Problem
	// final says that only another bundle helps.
	final bool
	// idle says that Envoy has refused the files, and looked in which slice.
	idle   bool
	looked int
	retry  pause
}

// pause says when something is due.
type pause struct {
	at time.Time
	// last is the pause after the last failure, 0 after a success, and until is
	// when a host allows the next request.
	last  time.Duration
	until time.Time
}

func (p *pause) due() bool { return !time.Now().Before(p.at) && !time.Now().Before(p.until) }

// in sets the time after a success. The agents of a gateway do not ask in step.
func (p *pause) in(d time.Duration) { *p = pause{at: time.Now().Add(jitter(d))} }

// failed sets the time for another try: after first, and then each time after
// twice the time, up to longest.
func (p *pause) failed(first, longest time.Duration, until time.Time) {
	p.last = min(max(2*p.last, first), longest)
	p.at, p.until = time.Now().Add(jitter(p.last)), until
}

// now makes it due, as far as the host allows.
func (p *pause) now() { p.at, p.last = time.Time{}, 0 }

func jitter(d time.Duration) time.Duration {
	return d + time.Duration((rand.Float64()-0.5)*0.2*float64(d))
}

// newLoop returns the loop of an agent with a root in front of every path.
func (a *Agent) newLoop(release, root string) (*loop, error) {
	c := a.config
	auth := c.SecretStore.Auth
	o := secrets.Options{Type: c.SecretStore.Type, PathPrefix: c.SecretStore.PathPrefix, Address: c.SecretStore.Address, TokenFile: root + tokenFile, CAs: []byte(c.CABundle)}
	if auth != nil {
		o.Mount, o.Role = auth.Mount, auth.Role
	}
	reader, err := secrets.Open(o)
	if err != nil {
		return nil, err
	}
	dir := root + state.Dir
	blobs := state.NewBlobs(dir)
	return &loop{
		Agent: a, reader: reader, store: state.NewStore(dir), blobs: blobs, sockets: root + source.Sockets,
		loader:  source.NewLoader(c, release, blobs, a.report),
		engine:  apply.New(root, a.envoy, blobs, a.report, time.Duration(c.ConfirmTimeout)),
		results: make(chan func(), 2), told: map[string]string{},
	}, nil
}

// tokenFile is the ServiceAccount token for Vault (spec 004, Configuration).
const tokenFile = "/var/run/secrets/gwr/vault/token"

// run runs the loop until ctx ends.
func (l *loop) run(ctx context.Context, root string) {
	defer l.lanes.Wait()
	l.begin(ctx, root)
	ticks := time.NewTicker(beat)
	defer ticks.Stop()
	for ctx.Err() == nil {
		l.act(ctx)
		l.publish()
		select {
		case <-ctx.Done():
		case <-ticks.C:
		case take := <-l.results:
			take()
		case <-l.syncs:
			l.sync()
		}
	}
}

// begin goes on where an agent stopped that ran before in this pod.
func (l *loop) begin(ctx context.Context, root string) {
	// /ready only holds back the start of Envoy. A sidecar that is not ready
	// takes the pod out of service, also if Envoy serves.
	_, err := l.envoy.Ready(ctx)
	runs := !errors.Is(err, envoy.ErrDown)
	l.ready.Store(runs)
	for _, dir := range []string{apply.Generated, apply.Data} {
		_ = files.Volume{Dir: root + dir}.Clean()
	}
	st, begun, err := l.store.Read()
	l.refused = st.Refused
	var parts []string
	if err == nil && st.Digest != "" {
		if err = l.resume(ctx, st); err == nil {
			parts = l.applied.bundle.Parts()
		}
	}
	if err != nil {
		l.report.Report(&status.Problem{Code: status.StateSignature, Digest: st.Digest, Text: "the agent discards its state: " + err.Error()})
		l.confirmed.Store(runs) // what this Envoy runs came from that state
	}
	l.begun = begun
	if err := l.blobs.Keep(parts...); err != nil {
		l.report.Report(&status.Problem{Code: status.Storage, Text: state.Dir + " keeps old parts of bundles: " + err.Error()})
	}
}

// resume takes over the state of before.
func (l *loop) resume(ctx context.Context, st state.State) error {
	b, refusal := l.loader.Stored(ctx, st.Digest, st.Signature)
	if refusal != nil {
		return refusal
	}
	from := b.Manifest.Slices()
	if st.Slice < 0 || st.Slice >= len(from) {
		return state.ErrDamaged
	}
	known := map[string]apply.File{}
	for path, f := range st.Files {
		known[path] = apply.File{SHA256: f.SHA256, Version: f.Version}
	}
	v := &version{bundle: b, set: &credentials.Set{}, at: st.At, looked: st.Slice}
	var err error
	if v.target, err = apply.NewTarget(b, v.set, from[st.Slice], known); err != nil {
		return state.ErrDamaged
	}
	for path := range v.target.Files {
		if _, ok := known[path]; !ok {
			return state.ErrDamaged
		}
	}
	for _, w := range b.Warnings {
		l.report.Report(w)
	}
	l.applied = v
	l.confirmed.Store(true)
	l.clean.at = time.Now().Add(time.Duration(l.config.DrainTime))
	return nil
}

// current is what lies on the disk, nil if that is nothing.
func (l *loop) current() *version {
	if l.written != nil {
		return l.written
	}
	return l.applied
}

// last is what a change goes back to.
func (l *loop) last() *apply.Target {
	if l.applied == nil {
		return nil
	}
	return l.applied.target
}

// act does what is due.
func (l *loop) act(ctx context.Context) {
	l.watch(ctx)
	l.want()
	if !l.draining() {
		if !l.settle(ctx) {
			l.apply(ctx)
			l.renew(ctx)
		}
		l.check(ctx)
		l.tidy(ctx)
	}
	l.askRegistry(ctx)
	l.askStore(ctx)
}

// want makes the bundle that the tag names a candidate if another one lies on the
// disk.
func (l *loop) want() {
	if cur := l.current(); l.desired != "" && l.next == nil && (cur == nil || cur.bundle.Digest != l.desired) {
		l.next = &candidate{digest: l.desired, since: l.since}
	}
}

// watch looks whether another Envoy runs than before.
func (l *loop) watch(ctx context.Context) {
	if started, err := l.envoy.Started(); err == nil && !started.Equal(l.started) {
		l.started, l.starting, l.running, l.matches = started, true, "", false
		if l.written != nil {
			l.written.retry.now()
		}
	}
	if !l.starting {
		return
	}
	if live, err := l.envoy.Ready(ctx); err == nil && live {
		l.starting = false
		l.ready.Store(true) // see begin
		l.askVersion(ctx)
		l.drift.now()
	}
}

// askVersion compares the version of Envoy with the configured one.
func (l *loop) askVersion(ctx context.Context) {
	running, err := l.envoy.Version(ctx)
	if err != nil {
		return // the next check asks again
	}
	l.running = running
	if want := l.config.Envoy.Version; semver.MajorMinor("v"+running) != semver.MajorMinor("v"+want) {
		l.report.Report(&status.Problem{Code: status.EnvoyMismatch, Warning: true, Text: "Envoy " + running + " runs, and envoy.version is " + want})
	}
}

// settle asks Envoy for what the agent wrote without it. busy says that Envoy
// runs and does not answer yet, so that every other change waits.
func (l *loop) settle(ctx context.Context) (busy bool) {
	v := l.written
	if v == nil {
		return false
	}
	if !v.retry.due() {
		return false
	}
	settled, err := false, error(nil)
	l.write(ctx, func(ctx context.Context) { settled, err = l.engine.Settle(ctx, v.target, l.last()) })
	refusal := (*source.Refusal)(nil)
	if errors.As(err, &refusal) && refusal.Again == source.Soon {
		l.tell("", refusal.Problem, "")
		return true
	}
	if settled || err != nil {
		if _, refusal = l.outcome(v, settled, err); refusal != nil {
			l.blame(v, refusal)
		}
	}
	return false
}

// apply brings the bundle that the tag names to Envoy, once it is complete.
func (l *loop) apply(ctx context.Context) {
	c := l.next
	if c == nil || c.set == nil || !c.retry.due() {
		return
	}
	from := c.bundle.Manifest.Slices()
	slice := sliceAt(from)
	if c.idle && slice == c.looked {
		return
	}
	if !l.served(c) {
		return
	}
	target, err := apply.NewTarget(c.bundle, c.set, from[slice], nil)
	if err != nil {
		l.postpone(c, l.unreadable(c.bundle, err))
		return
	}
	if c.idle, c.looked = l.wasRefused(c.bundle, target) != nil, slice; c.idle {
		return
	}
	done, refusal := l.change(ctx, &version{bundle: c.bundle, values: c.values, set: c.set, target: target, since: c.since, looked: slice, tried: slice})
	switch {
	case done || l.written != nil && l.written.bundle == c.bundle:
		for _, w := range c.warnings {
			l.report.Report(w)
		}
		l.next = nil
		if !l.all {
			l.refreshAfter(c.asked)
		}
	case refusal != nil && refusal.Again == source.Never:
		c.idle = true
	case refusal != nil:
		l.again(c, refusal) // change has said why
	}
}

// served reports whether the services that a bundle needs run in the pod.
func (l *loop) served(c *candidate) bool {
	refusal := source.Services(l.sockets, c.bundle.Manifest)
	if refusal != nil {
		refusal.Digest, refusal.Revision = c.digest, c.bundle.Manifest.Revision
		l.postpone(c, refusal)
	}
	return refusal == nil
}

// unreadable is the refusal for a bundle that the agent's own volume does not
// give back.
func (l *loop) unreadable(b *source.Bundle, err error) *source.Refusal {
	return l.storage(b, "does not give the bundle back", err)
}

func (l *loop) storage(b *source.Bundle, what string, err error) *source.Refusal {
	return &source.Refusal{Again: source.Later, Problem: &status.Problem{
		Code: status.Storage, Digest: b.Digest, Revision: b.Manifest.Revision, Text: state.Dir + " " + what + ": " + err.Error()}}
}

// postpone says why the bundle that the tag names is not applied, and when the
// agent tries again.
func (l *loop) postpone(c *candidate, refusal *source.Refusal) {
	l.tell(ofBundle, refusal.Problem, "refused")
	l.again(c, refusal)
}

func (l *loop) again(c *candidate, refusal *source.Refusal) {
	switch refusal.Again {
	case source.Never:
		c.final = true
	case source.Soon:
		c.retry.at = time.Now().Add(soon)
	default:
		// The next try begins from the start: it looks at the parts on the disk
		// again, and reads the values that can have changed.
		c.bundle, c.set = nil, nil
		c.retry.failed(firstPause, l.longest(), refusal.Until)
	}
}

// blame says why a version did not come to Envoy.
func (l *loop) blame(v *version, refusal *source.Refusal) {
	about, rejected := l.about(v.bundle, v.target.Slice)
	if refusal.Code == status.EnvoyRejected {
		refusal.Code = rejected
	}
	refusal.Slice = other(rejected, v.target)
	result := "refused"
	if refusal.Again == source.Never || refusal.Code == rejected || refusal.Code == status.EnvoyTimeout {
		result = "rejected"
	}
	if refusal.Again == source.Never {
		delete(l.told, about) // the agent tries no files again that Envoy refused
	}
	l.tell(about, refusal.Problem, result)
}

// about returns what the loop tells about if a slice of a bundle does not come to
// Envoy, and the code for one that Envoy refuses.
func (l *loop) about(b *source.Bundle, slice int) (about string, rejected status.Code) {
	about, rejected = ofBundle, status.EnvoyRejected
	if a := l.applied; a != nil && a.bundle.Digest == b.Digest {
		about = ofRenewal
		if a.target.Slice != slice {
			rejected = status.SliceRejected
		}
	}
	return about + " " + strconv.Itoa(slice), rejected
}

// other returns the number of a slice for the log if its bundle runs in another one.
func other(rejected status.Code, t *apply.Target) string {
	if rejected != status.SliceRejected {
		return ""
	}
	return strconv.Itoa(t.Slice)
}

// longest is the longest pause between two tries.
func (l *loop) longest() time.Duration {
	if l.applied == nil {
		return newPause
	}
	return longPause
}

// What the loop tells about.
const (
	ofBundle  = "bundle"
	ofRenewal = "renewal"
	ofDrift   = "drift"
	ofEnvoy   = "envoy"

	ofBootstrap = "bootstrap"
)

// tell reports a problem unless it is the one that was reported last about the
// same thing. result counts it as the end of a change, "" if it is none. An Envoy
// that does not answer holds up everything, and that is one problem. A change
// that waits for it has not ended.
func (l *loop) tell(about string, p *status.Problem, result string) {
	text := strings.Join([]string{string(p.Code), p.Digest, p.File, p.Credential, p.Text}, "\n")
	if p.Code == status.EnvoyUnavailable {
		about, text, result = ofEnvoy, ofEnvoy, ""
	}
	if l.told[about] == text {
		return
	}
	l.told[about] = text
	l.report.Report(p)
	if result != "" {
		l.report.Changes.WithLabelValues(result).Inc()
	}
}

// forget lets the loop tell the same about something again.
func (l *loop) forget(about string) {
	maps.DeleteFunc(l.told, func(k, _ string) bool { return strings.HasPrefix(k, about) })
}

// renew brings the bundle that lies on the disk up to date: with the time slice
// that holds, and with the values that were read last.
func (l *loop) renew(ctx context.Context) {
	cur := l.current()
	if cur == nil {
		return
	}
	from := cur.bundle.Manifest.Slices()
	slice := sliceAt(from)
	due := slice != cur.looked && (cur.values != nil || cur.fresh != nil)
	if slice != cur.tried { // it does not wait for the pause after another one
		cur.tried, cur.retry = slice, pause{}
	}
	if !cur.retry.due() || !due && (cur.fresh == nil || cur.fresh.judged) {
		return
	}
	target := func(s int, r *reading) *apply.Target {
		t, err := apply.NewTarget(cur.bundle, r.set, from[s], cur.target.Files)
		if err != nil {
			l.tell(ofRenewal, l.unreadable(cur.bundle, err).Problem, "refused")
			cur.retry.failed(firstPause, longPause, time.Time{})
		}
		return t
	}
	if f := cur.fresh; f != nil {
		t := target(cur.target.Slice, f)
		if t == nil {
			return
		}
		if t.Mark() == cur.target.Mark() { // the files stay the same with them
			cur.values, cur.set, cur.target, cur.fresh = f.values, f.set, t, nil
			due = due || slice != cur.target.Slice
		}
	}
	// If Envoy does not take the new values, the slice begins with those in use.
	// If it does not take the slice, the values still belong into the one that it
	// has.
	type try struct {
		slice int
		with  *reading
		kept  bool // some of the new values are missing in it
	}
	var tries []try
	if cur.fresh != nil {
		tries = append(tries, try{slice: slice, with: cur.fresh})
	}
	if due {
		tries = append(tries, try{slice: slice, with: &reading{values: cur.values, set: cur.set}})
	}
	if cur.fresh != nil && slice != cur.target.Slice {
		tries = append(tries, try{slice: cur.target.Slice, with: cur.fresh})
	}
	// One value that Envoy does not take holds up no other one.
	keep := func(i int, file string) {
		if set := tries[i].with.set.Keep(cur.bundle.Manifest.Credentials, file, cur.set); set != nil {
			tries = slices.Insert(tries, i+1, try{tries[i].slice, &reading{values: tries[i].with.values, set: set}, true})
		}
	}
	// late says that Envoy did not confirm a file in time, so that the agent tries
	// the same again.
	late := false
	for i := 0; i < len(tries); i++ {
		try := tries[i]
		t := target(try.slice, try.with)
		if t == nil {
			return
		}
		if t.Slice == cur.target.Slice && t.Mark() == cur.target.Mark() {
			continue
		}
		if r := l.wasRefused(cur.bundle, t); r != nil && !l.lost {
			keep(i, r.File)
			continue
		}
		v := &version{bundle: cur.bundle, values: try.with.values, set: try.with.set, target: t, at: cur.at, since: time.Now(), looked: slice, tried: slice, retry: cur.retry}
		if try.with != cur.fresh {
			v.fresh = cur.fresh
		}
		if late {
			v.looked = -1
		}
		done, refusal := l.change(ctx, v)
		switch {
		case done || refusal == nil:
			if try.kept {
				cur.fresh.judged = true
			}
			return
		case refusal.Again == source.Soon:
			cur.retry.at = time.Now().Add(soon)
			return
		case l.current() != cur: // Envoy had never confirmed it
			return
		case refusal.Code == status.CredentialMissing: // only another value helps
		case refusal.Again == source.Later:
			cur.retry.failed(firstPause, longPause, time.Time{})
			late = true
		default:
			if keep(i, refusal.File); l.lost {
				cur.retry.failed(firstPause, longPause, time.Time{})
			}
		}
	}
	if late {
		return
	}
	cur.looked = slice
	if cur.fresh != nil {
		cur.fresh.judged = true
	}
	if !l.ready.Load() {
		l.drift.now()
	}
}

// sliceAt returns the slice that holds now.
func sliceAt(from []time.Time) int {
	now := time.Now()
	for i := len(from) - 1; i > 0; i-- {
		if !from[i].After(now) {
			return i
		}
	}
	return 0
}

// wasRefused returns what is known of these files if Envoy has refused them, or nil.
// After a restart of the agent, the log says so again.
func (l *loop) wasRefused(b *source.Bundle, t *apply.Target) *state.Refused {
	mark := t.Mark()
	i := slices.IndexFunc(l.refused, func(r state.Refused) bool { return r.Files == mark })
	if i < 0 {
		return nil
	}
	if about, rejected := l.about(b, t.Slice); l.told[about] == "" {
		p := &status.Problem{Code: rejected, Digest: b.Digest, Revision: b.Manifest.Revision, Slice: other(rejected, t), Text: "Envoy has refused these files before"}
		if l.refused[i].Code == status.Storage {
			p.Code, p.Text = status.Storage, apply.Generated+" did not take these files before"
		}
		l.tell(about, p, "")
	}
	return &l.refused[i]
}

// change writes a version. done says that it lies on the disk, and the loop goes
// on with it. Without a refusal the change was stopped before its end.
func (l *loop) change(ctx context.Context, v *version) (done bool, refusal *source.Refusal) {
	// Whoever changed a file learns of it before the change covers it up.
	l.drift.now()
	if refusal = l.check(ctx); refusal != nil && refusal.Code == status.EnvoyUnavailable {
		l.blame(v, refusal)
		return false, refusal
	}
	if v.at.IsZero() {
		v.at = time.Now().UTC().Truncate(time.Second)
	}
	if err := l.store.Begin(l.state(v)); err != nil {
		refusal = l.storage(v.bundle, "does not take the state", err)
	} else {
		l.matches = false
		l.publish()
		settled, err := false, context.Canceled
		l.write(ctx, func(ctx context.Context) { settled, err = l.engine.Apply(ctx, v.target, l.last()) })
		done, refusal = l.outcome(v, settled, err)
	}
	if refusal != nil {
		l.blame(v, refusal)
	}
	return done, refusal
}

// write calls a function that writes files. Its context ends when Envoy is to
// drain, and it is not called while Envoy drains.
func (l *loop) write(ctx context.Context, f func(context.Context)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if !l.guard(cancel) {
		return
	}
	defer l.guard(nil)
	l.changing.Store(true)
	defer l.changing.Store(false)
	f(ctx)
}

// outcome takes over what became of a version that the engine has written.
func (l *loop) outcome(v *version, settled bool, err error) (done bool, refusal *source.Refusal) {
	l.matches = settled
	if !errors.As(err, &refusal) || refusal.Code != status.EnvoyUnavailable {
		l.forget(ofEnvoy)
	}
	switch {
	case err == nil && settled:
		l.adopt(v)
		return true, nil
	case err == nil:
		l.written, l.lost = v, false
		l.ready.Store(true)
		return true, nil
	case refusal != nil:
		if refusal.Again == source.Never {
			l.mark(v, refusal)
		}
		if l.engine.Waits(v.target) {
			l.written = v
			if refusal.Code == status.EnvoyTimeout {
				v.retry.failed(firstPause, l.longest(), time.Time{})
			}
		}
		if l.written != nil && l.engine.Waits(l.written.target) {
			l.save()
			return false, refusal // its files lie there, and Envoy can still confirm them
		}
		if refusal.Again == source.Never {
			l.save()
		}
		l.store.Forget()
	default:
		l.begun = true
	}
	// The files of before are on the disk, or a part of them. The agent has read no
	// values for them while others lay there.
	if l.written != nil {
		l.written = nil
		l.refresh.now()
	}
	l.drift.now()
	l.clean.at = time.Now().Add(time.Duration(l.config.DrainTime))
	return false, refusal
}

// mark notes that Envoy does not get the files of a version again.
func (l *loop) mark(v *version, refusal *source.Refusal) {
	const most = 16 // a store that has a new bad value every minute does not fill the state
	files := v.target.Mark()
	l.refused = slices.DeleteFunc(l.refused, func(r state.Refused) bool { return r.Files == files })
	l.refused = append(l.refused, state.Refused{Digest: v.bundle.Digest, Code: refusal.Code, File: refusal.File, Files: files})
	l.refused = l.refused[max(0, len(l.refused)-most):]
}

// adopt makes a version the applied one, once Envoy has confirmed it.
func (l *loop) adopt(v *version) {
	before := l.applied
	l.applied, l.written = v, nil
	l.begun = l.begun && !v.target.Known() // a file that nobody can write can still differ
	l.confirmed.Store(true)
	l.ready.Store(true)
	l.drift = pause{at: time.Now().Add(driftEvery)}
	l.clean = pause{at: time.Now().Add(time.Duration(l.config.DrainTime))}
	if l.store.Commit() != nil {
		l.save()
	}
	l.report.Changes.WithLabelValues("applied").Inc()
	l.report.Duration.Observe(time.Since(v.since).Seconds())
	delete(l.told, ofRenewal)
	delete(l.told, ofRenewal+" "+strconv.Itoa(v.target.Slice))
	text := "the agent has applied new values of credentials"
	switch {
	case before == nil || before.bundle.Digest != v.bundle.Digest:
		text = "the agent has applied the bundle"
		l.forget(ofBundle)
		l.forget(ofRenewal)
	case before.target.Slice != v.target.Slice:
		text = "the agent has applied the time slice"
	}
	l.report.Info(text, "digest", v.bundle.Digest, "revision", v.bundle.Manifest.Revision, "slice", strconv.Itoa(v.target.Slice))
}

// state returns what state.json says once a version is applied.
func (l *loop) state(v *version) state.State {
	out := state.State{Refused: l.refused}
	if v == nil {
		return out
	}
	out.Digest, out.Signature, out.Slice, out.At = v.bundle.Digest, v.bundle.Signature, v.target.Slice, v.at
	out.Files = map[string]state.File{}
	for path, f := range v.target.Files {
		out.Files[path] = state.File{SHA256: f.SHA256, Version: f.Version}
	}
	return out
}

// save writes the state as it is, also that of a version that Envoy has not
// confirmed yet.
func (l *loop) save() {
	err := l.store.Write(l.state(l.applied))
	if l.written != nil {
		err = cmp.Or(err, l.store.Begin(l.state(l.written)))
	}
	if err != nil {
		l.report.Report(&status.Problem{Code: status.Storage, Text: state.Dir + " does not take the state: " + err.Error()})
	}
}

// check compares the files and Envoy with what the agent wrote last, and writes
// back what differs. A refusal says why it could not.
func (l *loop) check(ctx context.Context) *source.Refusal {
	cur := l.applied
	if cur == nil || l.written != nil || !l.drift.due() {
		return nil
	}
	l.drift = pause{at: time.Now().Add(driftEvery)}
	l.keepBootstrap()
	differ, live, err := l.engine.Drift(ctx, cur.target)
	if err != nil {
		return l.fault(err)
	}
	l.forget(ofEnvoy)
	if live && l.running == "" {
		l.askVersion(ctx)
	}
	if len(differ) == 0 {
		l.matches = live
		l.end()
		l.serve(cur)
		l.forget(ofDrift)
		return nil
	}
	l.matches = false
	text := "the agent writes back what differs from its state: " + strings.Join(differ, ", ")
	if !l.begun {
		l.tell(ofDrift, &status.Problem{Code: status.Drift, Warning: true, Digest: cur.bundle.Digest, Revision: cur.bundle.Manifest.Revision, Text: text}, "")
	}
	if cur.values == nil && (cur.fresh == nil || !cur.fresh.judged) {
		return nil // askStore gets them, and then the drift is due
	}
	if l.begun && l.told[ofDrift] != text {
		l.told[ofDrift] = text
		l.report.Info("a change was stopped before its end; " + text)
	}
	l.publish()
	settled, err := false, context.Canceled
	l.write(ctx, func(ctx context.Context) { settled, err = l.engine.Restore(ctx, cur.target) })
	if err != nil {
		return l.fault(err)
	}
	if settled {
		l.end()
		l.forget(ofDrift)
	}
	l.matches = settled
	l.clean.at = time.Now().Add(time.Duration(l.config.DrainTime))
	if !l.ready.Load() {
		// Kubernetes must not start Envoy while a file is missing.
		if differ, _, err = l.engine.Drift(ctx, cur.target); err == nil && len(differ) == 0 {
			l.end()
			l.serve(cur)
		} else {
			l.drift.at = time.Now().Add(soon)
			if cur.values == nil && cur.fresh.judged {
				// A new pod would start with the values in the store, and Envoy
				// serves what does not need them.
				l.lost, cur.looked = true, -1
			}
		}
	}
	return nil
}

// keepBootstrap writes the bootstrap again if somebody has changed it. An Envoy
// that runs has read it, but the next one reads it again.
func (l *loop) keepBootstrap() {
	wrote, err := l.engine.Bootstrap(l.bootstrap)
	if err != nil {
		l.tell(ofBootstrap, &status.Problem{Code: status.Storage, Text: "the bootstrap cannot be written: " + err.Error()}, "")
		return
	}
	l.forget(ofBootstrap)
	if wrote {
		l.report.Report(&status.Problem{Code: status.Drift, Warning: true, Text: "the agent writes back what differs from its state: envoy/bootstrap.yaml"})
	}
}

// end says that nothing on the disk is left of a change that was stopped.
func (l *loop) end() {
	if l.begun {
		l.begun = false
		l.store.Forget()
	}
}

// serve lets Envoy start with the files on the disk, unless the slice that holds
// comes first. It waits neither for a store that does not answer nor for a slice
// that failed.
func (l *loop) serve(cur *version) {
	if sliceAt(cur.bundle.Manifest.Slices()) == cur.looked || cur.values == nil && l.refresh.last > 0 || cur.retry.last > 0 {
		l.ready.Store(true)
	}
}

// fault reports why the agent could not compare or repair, and lets it try soon.
func (l *loop) fault(err error) (refusal *source.Refusal) {
	l.matches = false
	l.drift.at = time.Now().Add(soon)
	if errors.As(err, &refusal) {
		l.tell(ofDrift, refusal.Problem, "")
	}
	return refusal
}

// tidy is stage 5.
func (l *loop) tidy(ctx context.Context) {
	if l.applied == nil || l.written != nil || l.clean.at.IsZero() || !l.clean.due() {
		return
	}
	done, err := false, context.Canceled
	l.write(ctx, func(ctx context.Context) { done, err = l.engine.Clean(ctx, l.applied.target) })
	l.clean.at = time.Time{}
	if !done || err != nil {
		l.clean.at = time.Now().Add(driftEvery)
	}
	if err != nil {
		l.fault(err)
	}
}

// askRegistry sends the next request to the registry.
func (l *loop) askRegistry(ctx context.Context) {
	if l.polling {
		return
	}
	if l.poll.due() {
		began := time.Now()
		l.poll.at = began.Add(time.Hour) // the answer sets it
		l.lane(&l.polling, func() func() {
			digest, refusal := l.loader.Resolve(ctx)
			return func() { l.resolved(digest, refusal, began) }
		})
		return
	}
	c := l.next
	if c == nil || c.bundle != nil || c.final || !c.retry.due() {
		return
	}
	var parts []string
	for _, v := range []*version{l.applied, l.written} {
		if v != nil {
			parts = append(parts, v.bundle.Parts()...)
		}
	}
	l.lane(&l.polling, func() func() {
		b, refusal := l.loader.Load(ctx, c.digest, parts)
		return func() { l.loaded(c, b, refusal) }
	})
}

// lane runs a function beside the loop, which then calls what it returns.
func (l *loop) lane(busy *bool, f func() func()) {
	*busy = true
	l.lanes.Go(func() {
		take := f()
		l.results <- func() { *busy = false; take() }
	})
}

// resolved takes over which bundle the tag names.
func (l *loop) resolved(digest string, refusal *source.Refusal, began time.Time) {
	every := time.Duration(l.config.Bundle.PollInterval)
	synced := l.poll.at.IsZero() // POST /sync came meanwhile
	if refusal != nil {
		l.report.Report(refusal.Problem)
		first, longest := every, max(every, longPause)
		if l.applied == nil {
			first, longest = firstPause, newPause
		}
		l.poll.failed(first, longest, refusal.Until)
	} else {
		l.poll.in(every)
	}
	if synced {
		l.poll.now()
	}
	if refusal != nil || digest == l.desired {
		return
	}
	restarted := l.desired == ""
	l.desired, l.revision, l.since, l.next = digest, "", began, nil
	l.forget(ofBundle)
	cur := l.current()
	marks := len(l.refused)
	// A tag that comes back to a bundle lets the agent try it anew. After a restart
	// the agent does not know whether the tag was elsewhere.
	l.refused = slices.DeleteFunc(l.refused, func(r state.Refused) bool {
		return !(restarted && r.Digest == digest) && (cur == nil || r.Digest != cur.bundle.Digest)
	})
	if len(l.refused) < marks {
		l.save()
	}
	if cur != nil && cur.bundle.Digest == digest {
		l.revision = cur.bundle.Manifest.Revision
	}
}

// loaded takes over a bundle.
func (l *loop) loaded(c *candidate, b *source.Bundle, refusal *source.Refusal) {
	if l.next != c {
		return
	}
	if refusal != nil {
		l.revision = refusal.Revision
		l.postpone(c, refusal)
		return
	}
	c.bundle = b
	l.revision = b.Manifest.Revision
}

// askStore reads the values that are due.
func (l *loop) askStore(ctx context.Context) {
	if l.reading || time.Now().Before(l.quiet) {
		return
	}
	cur, c, began := l.current(), l.next, time.Now()
	// After a restart the values of the bundle that runs come first: without them
	// the agent cannot go back to it.
	first := cur != nil && cur.values == nil && l.refresh.due()
	if !first && c != nil && c.bundle != nil && c.set == nil && c.retry.due() && l.served(c) {
		// Where the bundle pins a version that runs already, its value is known.
		old := c.values
		if old == nil && cur != nil {
			old = cur.known()
		}
		l.lane(&l.reading, func() func() {
			values, err := l.reader.Read(ctx, c.bundle.Manifest.Credentials, old, nil)
			warning := l.reader.Warning()
			return func() { l.read(c, values, err, warning, began) }
		})
		return
	}
	// The bundle that Envoy refused can pass with other values.
	if c != nil && c.set == nil {
		c = nil
	}
	if !l.refresh.due() || cur == nil && c == nil {
		return
	}
	// The bundle that runs comes first, so that the other one does not hold up its
	// values.
	var asks []*ask
	if cur != nil {
		asks = append(asks, &ask{b: cur.bundle, old: cur.known()})
	}
	if c != nil {
		asks = append(asks, &ask{b: c.bundle, old: c.values})
	}
	all := l.all
	if all {
		for _, a := range asks {
			a.old = nil
		}
	}
	l.all, l.refresh.at = false, began.Add(time.Hour) // the answer sets it
	l.lane(&l.reading, func() func() {
		var seen secrets.Values
		for _, a := range asks {
			a.values, a.err = l.reader.Read(ctx, a.b.Manifest.Credentials, a.old, seen)
			if a.warning = l.reader.Warning(); a.err != nil {
				break
			}
			seen = a.values
		}
		return func() { l.refreshed(asks, began, all) }
	})
}

// ask is a bundle whose values are read again.
type ask struct {
	b            *source.Bundle
	old, values  secrets.Values
	err, warning *secrets.Error
}

// refreshAfter sets the time for the next values after a success.
func (l *loop) refreshAfter(asked time.Time) {
	l.refresh = pause{at: asked.Add(jitter(time.Duration(l.config.Credentials.RefreshInterval)))}
}

// read takes over the values of the bundle that the tag names.
func (l *loop) read(c *candidate, values secrets.Values, err, warning *secrets.Error, began time.Time) {
	l.storeWarning(warning)
	l.quiet = until(err)
	if l.next != c {
		return
	}
	if err != nil {
		p := &status.Problem{Code: status.SecretStore, Warning: true, Text: err.Text, Digest: c.digest, Revision: c.bundle.Manifest.Revision}
		l.postpone(c, &source.Refusal{Problem: p, Again: source.Later, Until: until(err)})
		return
	}
	c.values, c.asked = values, began
	if l.current() == nil && !l.all {
		l.refreshAfter(began)
	}
	set, problems := credentials.Load(c.bundle.Manifest.Credentials, values, time.Now())
	if set == nil {
		for _, p := range problems {
			if !p.Warning {
				p.Digest, p.Revision = c.digest, c.bundle.Manifest.Revision
				l.postpone(c, &source.Refusal{Problem: p, Again: source.Later})
				return
			}
		}
	}
	c.set, c.warnings = set, slices.Concat(c.bundle.Warnings, problems)
}

// until returns when the secret store allows the next request.
func until(err *secrets.Error) time.Time {
	if err == nil || err.After == 0 {
		return time.Time{}
	}
	return time.Now().Add(min(err.After, time.Hour))
}

func (l *loop) storeWarning(err *secrets.Error) {
	if err != nil {
		l.report.Report(&status.Problem{Code: status.SecretStore, Warning: true, Text: err.Text})
	}
}

// refreshed takes over new values.
func (l *loop) refreshed(asks []*ask, began time.Time, all bool) {
	synced := l.refresh.at.IsZero() // POST /sync came meanwhile
	if asks[0].err != nil {
		l.refresh.failed(firstPause, longPause, time.Time{})
		l.all = l.all || all
		if !l.ready.Load() {
			l.drift.now()
		}
	} else {
		l.refreshAfter(began)
	}
	if synced {
		l.refresh.now()
	}
	now := time.Now()
	for _, a := range asks {
		l.storeWarning(a.warning)
		l.storeWarning(a.err)
		l.quiet = until(a.err)
		if a.err != nil {
			return
		}
		if cur := l.current(); cur != nil && cur.bundle == a.b {
			set, problems := cur.set.Refresh(a.b.Manifest.Credentials, a.values, now)
			for _, p := range problems {
				l.report.Report(p)
			}
			waits := cur.set
			if cur.fresh != nil {
				waits = cur.fresh.set
			}
			same := reflect.DeepEqual(waits, set)
			slice := sliceAt(cur.bundle.Manifest.Slices())
			switch {
			case same && cur.fresh == nil && cur.values != nil && slice == cur.target.Slice && l.ready.Load():
				// No file changes, so nobody has to unpack the bundle, maybe while the
				// loader unpacks another one (spec 004, Memory).
				cur.values = a.values
			case !same || cur.fresh == nil:
				cur.fresh = &reading{values: a.values, set: set}
				if !same {
					cur.retry.now() // what waited can pass now
					l.forget(ofRenewal)
				}
			}
			if cur.values == nil {
				l.drift.now() // a file can wait for its value
			}
		}
		if c := l.next; c != nil && c.bundle == a.b && c.set != nil {
			if set, problems := credentials.Load(a.b.Manifest.Credentials, a.values, now); set != nil {
				c.values, c.asked, c.set, c.idle = a.values, began, set, false
				c.warnings = slices.Concat(a.b.Warnings, problems)
			}
		}
	}
}

// sync is POST /sync: everything is due that asks somebody.
func (l *loop) sync() {
	l.poll.now()
	l.refresh.now()
	l.all = true
	if l.next != nil {
		l.next.retry.now()
	}
	if cur := l.current(); cur != nil {
		cur.retry.now()
	}
}
