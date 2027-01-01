package apply

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/agent/envoy"
	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/internal/agent/source"
	"github.com/symplegate/symplegate/internal/agent/state"
	"github.com/symplegate/symplegate/internal/agent/status"
)

// run is one way through the stages.
type run struct {
	*Engine
	ctx context.Context
	t   *Target
	// last is what a change goes back to, nil if there is nothing.
	last *Target
	// back says that the run restores what was there: it never stops at a file.
	// rollback says that it does so after a change that failed.
	back, rollback bool
	// blind says that nobody confirms anything: Envoy does not run, is not
	// ready, or has let a run that restores wait for too long. down says that it
	// does not run, mute that it does not answer, and gone that it ended with the
	// files of the change.
	blind, down, mute, gone bool
	// quiet says why Envoy did not answer last.
	quiet   error
	started time.Time
	stage   int

	// want are the files as this run writes them: cds.yaml keeps clusters.
	want map[string]File
	// disk is what lies in generated, by path with its hash. changes says that
	// a file for a subscription differs from it.
	disk    map[string]string
	changes bool
	// subs are the subscriptions of Envoy now, and first as they were before
	// this run wrote the file. gauges are Envoy's other numbers.
	subs, first map[string]sub
	gauges      map[string]uint64

	// clusters is what a rollback writes in the place of cds.yaml, if it is set.
	// joined is the content of cds.yaml in want, and others are contents that the
	// run tries, one after the other, if Envoy refuses it. A run that restores
	// tries the last one only after stage 4.
	clusters, joined []byte
	others           [][]byte
	// sent are the files that this run has written, and wrote is the last one.
	// touched says that a file for a subscription was among them.
	sent    map[string]bool
	wrote   string
	touched bool
	// given are the files for which a run that restores no longer waits, because
	// Envoy has refused them.
	given map[string]bool
	// failed says that something went wrong in a run that restores, ahead that it
	// only prepares a change, which knows every value, and tells that the run has
	// told something.
	failed, ahead, tells bool
}

func (e *Engine) run(ctx context.Context, t *Target, back bool) *run {
	return &run{Engine: e, ctx: ctx, t: t, back: back, want: maps.Clone(t.Files), sent: map[string]bool{}, given: map[string]bool{}}
}

// look reads the disk and asks Envoy what it runs.
func (r *run) look() (err error) {
	if r.disk, err = r.inGenerated(); err != nil {
		return r.refusal(source.Later, status.Storage, "", "%s cannot be read: %v", Generated, cause(err))
	}
	ready, err := r.envoy.Ready(r.ctx)
	r.started, _ = r.envoy.Started()
	if err == nil && ready {
		r.seen = true
		r.subs, r.gauges, err = r.subscriptions(r.ctx)
	}
	switch {
	case r.ctx.Err() != nil:
		return context.Cause(r.ctx)
	case err == nil && !ready, errors.Is(err, envoy.ErrDown):
		r.blind, r.down, r.subs = true, err != nil, nil
	case err != nil && !r.rollback:
		return r.silent(err)
	case err != nil:
		r.blind = r.mute
	}
	r.first = map[string]sub{}
	maps.Copy(r.first, r.subs)
	return nil
}

// ask brings subs up to date, or returns false if Envoy does not answer. Envoy
// may have ended meanwhile, which refuses what this run wrote; a run that
// restores goes on without confirmations.
func (r *run) ask() (answered bool, err error) {
	subs, gauges, err := r.subscriptions(r.ctx)
	started, down := r.envoy.Started()
	switch {
	case r.ctx.Err() != nil:
		return false, context.Cause(r.ctx)
	case errors.Is(err, envoy.ErrDown), down != nil, !started.Equal(r.started):
		if r.back || !r.touched {
			r.blind, r.subs = true, nil
			return true, nil
		}
		return false, r.ended("Envoy ended after the agent had written " + r.wrote)
	case err != nil:
		r.quiet = err
		return false, nil
	}
	r.subs, r.gauges = subs, gauges
	return true, nil
}

// differs reports whether the run has to write a file.
func (r *run) differs(path string) bool {
	want := r.want[path]
	sum, there := r.disk[path]
	return !there || sum != want.SHA256 || r.subs[path].exists && r.subs[path].version != want.Version
}

// differing returns what is not as the target says, on the disk or in Envoy. The
// clusters that stage 2 keeps are not among it.
func (r *run) differing() (out []string, err error) {
	data, err := r.inData()
	if err != nil {
		return nil, r.refusal(source.Later, status.Storage, "", "%s cannot be read: %v", Data, cause(err))
	}
	for path := range r.t.Files {
		if path != clustersFile && r.differs(path) {
			out = append(out, inEnvoy+path)
		}
	}
	for path, digest := range r.t.modules {
		if r.disk[path] != digest {
			out = append(out, path)
		}
	}
	for path, sum := range r.t.data {
		if data[path] != sum {
			out = append(out, inData+path)
		}
	}
	if r.differs(clustersFile) && !r.keeps() {
		out = append(out, inEnvoy+clustersFile)
	}
	slices.Sort(out)
	return out, nil
}

// stages runs stages 1 to 4 (spec 004, Stages).
func (r *run) stages() (settled bool, err error) {
	defer r.t.drop()
	if err := r.look(); err != nil {
		return false, err
	}
	if err := r.keepClusters(); err != nil {
		if err = r.fail(err); err != nil {
			return false, err
		}
	}
	listeners := string(read(r.generated, listenersFile))
	var secrets, early, public, late []string
	for _, path := range slices.Sorted(maps.Keys(r.want)) {
		differs := r.differs(path)
		r.changes = r.changes || differs
		switch {
		case strings.HasPrefix(path, "sds/"):
			secrets = append(secrets, path)
		case path == clustersFile || path == listenersFile:
		case !differs || r.disk[path] == "":
			// Envoy refuses a listener whose route file does not exist.
			early = append(early, path)
		case path == publicFile:
			public = append(public, path)
		case strings.HasPrefix(path, "rds/") && strings.Contains(listeners, "/"+path+`"`):
			data, err := r.content(path)
			if err != nil { // stage 3 tries again and reports it
				early = append(early, path)
				continue
			}
			if loses(read(r.generated, path), data) {
				late = append(late, path)
			} else {
				early = append(early, path)
			}
		default:
			early = append(early, path)
		}
	}

	r.stage = 1
	if err := r.parts(); err != nil {
		return false, err
	}
	for i, s := range []struct {
		stage  int
		write  []string
		others []string
		open   bool
		gauge  string
	}{
		// An SDS file that lies there already gets its subscription only now.
		{2, append(slices.Clone(secrets), clustersFile), secrets, false, warmingClusters},
		{3, early, nil, true, ""},
		{4, []string{listenersFile}, early, false, warmingListeners},
		{4, public, nil, false, ""},
		{4, late, nil, false, ""},
	} {
		r.stage = s.stage
		if i == 4 && len(late) > 0 && !r.blind {
			r.sleep(r.pass)
		}
		err := r.step(s.write, s.others, s.open, s.gauge)
		for err == errOther {
			err = r.other()
		}
		if err != nil {
			return false, err
		}
	}
	if r.given[clustersFile] && len(r.others) > 0 {
		delete(r.given, clustersFile)
		if err := r.other(); err != nil {
			return false, err
		}
	}
	if r.wrote != "" || r.written.IsZero() || !r.blind && !r.failed {
		r.written, _ = r.envoy.Started()
		r.tried = time.Time{}
	}
	if !r.ahead && !r.failed && !r.tells {
		clear(r.told)
	}
	return !r.blind && !r.failed, nil
}

// errOther says that Envoy has refused cds.yaml and that there is another one.
var errOther = errors.New("another cds.yaml")

// other writes the next choice for cds.yaml.
func (r *run) other() error {
	r.joined, r.others = r.others[0], r.others[1:]
	r.want[clustersFile] = File{SHA256: sum(r.joined), Version: versionOf(r.joined)}
	return r.step([]string{clustersFile}, nil, false, warmingClusters)
}

// keepClusters sets what stage 2 writes to cds.yaml: the clusters of the target
// and those on the disk, which routes can still need. If Envoy refuses the file,
// one of these can be the reason, from a bundle that Envoy has never confirmed. A
// change then keeps only those of the last target. A run that restores keeps none,
// but only after stage 4: Envoy has taken over all other clusters of the file, and
// its routes can still need them.
// The last choice is the first if Envoy does not run, or has ended with these files.
// If Envoy runs the file on the disk, the fault lies in the target.
func (r *run) keepClusters() error {
	disk := read(r.generated, clustersFile)
	if disk == nil || r.want[clustersFile].unknown {
		return nil
	}
	// The memory of the agent does not hold the contents of two bundles, so those
	// of the last one go before the others come.
	last := disk
	if r.last != nil {
		if data, _, err := r.last.content(r.last.Files[clustersFile].from); err == nil {
			last = data
		}
		r.last.drop()
	}
	target, err := r.content(clustersFile)
	if err != nil {
		return err
	}
	// An Envoy that starts refuses the whole file for a cluster without its SDS
	// file. One that serves has taken over the cluster before.
	keep := func(cluster string) bool {
		return !r.blind || !slices.ContainsFunc(secretFile.FindAllString(cluster, -1), func(path string) bool {
			_, comes := r.want[path]
			return !comes && r.disk[path] == ""
		})
	}
	all := [][]byte{r.clusters, join(target, disk, keep), target}
	if r.clusters == nil {
		all = all[1:]
	}
	if r.last != nil {
		all[1] = join(target, last, keep)
	}
	if r.gone || r.down && !r.back {
		all = all[len(all)-1:]
	}
	if s := r.subs[clustersFile]; s.exists && s.version != "" && s.version == versionOf(disk) {
		all = all[:1]
	}
	all = slices.CompactFunc(all, bytes.Equal)
	r.joined, r.others = all[0], all[1:]
	r.want[clustersFile] = File{SHA256: sum(r.joined), Version: versionOf(r.joined)}
	return nil
}

// keeps reports whether cds.yaml differs from the target only by the clusters
// that stage 2 keeps.
func (r *run) keeps() bool {
	want, err := r.content(clustersFile)
	if err != nil {
		return false
	}
	disk := join(want, read(r.generated, clustersFile), nil)
	s := r.subs[clustersFile]
	return sum(disk) == r.disk[clustersFile] && (!s.exists || s.version == versionOf(disk))
}

// content returns what the run writes to a file.
func (r *run) content(path string) ([]byte, error) {
	if path == clustersFile && r.joined != nil {
		return r.joined, nil
	}
	if data, ok := r.t.held[path]; ok {
		return data, nil
	}
	data, _, err := r.t.content(r.t.Files[path].from)
	if err != nil {
		return nil, r.lost(inEnvoy+path, err)
	}
	return data, nil
}

// parts is stage 1.
func (r *run) parts() error {
	for _, path := range slices.Sorted(maps.Keys(r.t.modules)) {
		digest := r.t.modules[path]
		if r.disk[path] == digest {
			continue
		}
		if err := r.write(r.generated, path, path, func(w io.Writer) error { return r.blobs.Copy("sha256:"+digest, w) }); err != nil {
			return err
		}
	}
	disk, err := r.inData()
	if err != nil {
		return r.fail(r.refusal(source.Later, status.Storage, "", "%s cannot be read: %v", Data, cause(err)))
	}
	for _, path := range slices.Sorted(maps.Keys(r.t.data)) {
		if disk[path] == r.t.data[path] {
			continue
		}
		data, err := r.t.open(inData + path)
		if err != nil {
			err = r.fail(r.lost(inData+path, err))
		} else {
			err = r.write(r.data, path, inData+path, files.Bytes(data))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// write writes a file, which messages call name.
func (r *run) write(v files.Volume, path, name string, content func(io.Writer) error) error {
	if r.ctx.Err() != nil {
		return context.Cause(r.ctx)
	}
	if r.down && r.seen && !r.rollback && r.wrote == "" {
		r.seen = false
		p := r.refusal(source.Soon, status.EnvoyUnavailable, "", "Envoy is not ready, so it confirms the files later").Problem
		p.Warning = true
		r.report.Report(p)
	}
	r.wrote = name
	r.touched = r.touched || v == r.generated && isXDS(path)
	free(v, path)
	err := v.Write(path, content)
	disk := (*files.Error)(nil)
	if errors.As(err, &disk) && r.room(v) {
		err = v.Write(path, content)
	}
	if err == nil {
		r.After(name)
		if v == r.generated {
			r.sent[path] = true
			r.disk[path] = cmp.Or(r.want[path].SHA256, r.t.modules[path])
		}
		return nil
	}
	switch {
	case !errors.As(err, &disk):
		return r.fail(r.lost(name, err))
	case v == r.data:
		return r.fail(r.refusal(source.Later, status.Storage, name, "%s does not take the file: %v", Data, err))
	}
	return r.fail(r.refusal(source.Never, status.Storage, name, "%s does not take the file: %v", Generated, err))
}

// room removes from a volume that takes no more what nobody needs, and returns
// false if there is no such thing. Envoy has loaded its files and does not notice
// that they are gone. An SDS file stays, because Envoy refuses a cluster without
// its file. A request can still need a file of a validator, so those stay until
// stage 5, unless the pod has never served one.
func (r *run) room(v files.Volume) (found bool) {
	first := !r.back && r.last == nil
	last := r.last
	if last == nil {
		last = r.t
	}
	if v == r.data {
		disk, _ := r.inData()
		for path := range disk {
			if first && r.t.data[path] == "" {
				found = os.RemoveAll(filepath.Join(v.Dir, path)) == nil || found
				parents(v, path)
			}
		}
		return found
	}
	for path := range r.disk {
		_, xds := r.t.Files[path]
		_, lasts := last.Files[path]
		if xds || lasts || r.t.modules[path] != "" || last.modules[path] != "" || strings.HasPrefix(path, "sds/") || isXDS(path) && !first && !r.rollback {
			continue
		}
		if os.RemoveAll(filepath.Join(v.Dir, path)) == nil {
			delete(r.disk, path)
			found = true
		}
	}
	return found
}

// step writes those of the files that differ. Then it waits until Envoy has
// confirmed them and others, and uses them. open says that a file without a
// subscription needs no confirmation yet; gauge has to be 0.
func (r *run) step(paths, others []string, open bool, gauge string) error {
	paths = slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return !r.differs(path) })
	if len(paths) > 0 {
		if err := r.answer(); err != nil {
			return err
		}
	}
	for _, path := range paths {
		if r.want[path].unknown {
			if r.ahead {
				r.failed = true
				continue
			}
			refusal := r.refusal(source.Later, status.CredentialMissing, inEnvoy+path, "the file has to be written, and the agent does not know a value in it")
			if r.blind && !r.back && r.disk[path] == "" {
				return refusal // an Envoy that starts refuses a cluster without its SDS file
			}
			// A change that is about another file does not wait for this one.
			r.tell(refusal.Problem)
			r.failed = r.failed || r.back
			continue
		}
		data, err := r.content(path)
		if err != nil {
			if err = r.fail(err); err != nil {
				return err
			}
			continue
		}
		r.first[path] = r.subs[path]
		if err := r.write(r.generated, path, inEnvoy+path, files.Bytes(data)); err != nil {
			return err
		}
	}
	wait := slices.DeleteFunc(append(paths, others...), func(path string) bool {
		return r.differs(path) && !r.sent[path]
	})
	return r.wait(wait, open, gauge)
}

// answer waits until Envoy says what it runs.
func (r *run) answer() error {
	for end := time.Now().Add(r.confirm); !r.blind; {
		answered, err := r.ask()
		switch {
		case answered || err != nil:
			return err
		case time.Now().Before(end):
		case r.back:
			r.blind = true
			return nil
		case !r.touched:
			return r.silent(r.quiet)
		default:
			r.mute = true
			return r.refusal(source.Later, status.EnvoyTimeout, "", "Envoy does not answer")
		}
		r.sleep(r.poll)
	}
	return nil
}

func (r *run) sleep(d time.Duration) {
	select {
	case <-r.ctx.Done():
	case <-time.After(d):
	}
}

// wait waits until Envoy has confirmed files and uses them (spec 004,
// Confirmation). A run that restores waits only once for as long as
// confirmTimeout, and then writes the rest as if Envoy did not run.
func (r *run) wait(paths []string, open bool, gauge string) error {
	if !r.changes {
		return nil
	}
	var used time.Time
	warned := false
	for end := time.Now().Add(r.confirm); !r.blind; r.sleep(r.poll) {
		answered, err := r.ask()
		if err != nil || r.blind {
			return err
		}
		if !answered && time.Now().Before(end) {
			continue
		}
		r.mute = !answered
		var pending []string
		for _, path := range paths {
			now, first := r.subs[path], r.first[path]
			switch {
			case r.given[path], open && !now.exists,
				now.exists && now.version == r.want[path].Version && (!r.sent[path] || now.updated != first.updated):
			case now.refused > first.refused && path == clustersFile && len(r.others) > 0:
				if !r.back || len(r.others) > 1 {
					return errOther
				}
				r.given[path] = true
			case now.refused > first.refused:
				if err := r.fail(r.refusal(source.Never, status.EnvoyRejected, inEnvoy+path, "Envoy refused the file; its log says why")); err != nil {
					return err
				}
				r.given[path] = true
			default:
				pending = append(pending, path)
			}
		}
		switch {
		case pending != nil && time.Now().Before(end):
			continue
		case pending != nil:
			r.blind = r.back
			return r.fail(r.refusal(source.Later, status.EnvoyTimeout, inEnvoy+pending[0], "Envoy did not confirm the file within %s", r.confirm))
		case r.uses(paths) && (r.gauges[gauge] == 0 || r.rollback && gauge == warmingClusters):
			return nil
		case used.IsZero():
			used = time.Now().Add(r.use)
		case !time.Now().Before(used):
			return nil
		case !warned && gauge == warmingClusters && !time.Now().Before(used.Add(-r.use/2)):
			// Envoy can give up on DNS before the agent goes on, and then no
			// statistic says so.
			warned = true
			r.warm()
		}
	}
	return nil
}

// uses reports whether Envoy uses the content of the route files that this run
// wrote. It says so by config_reload, unless it had the version before.
func (r *run) uses(paths []string) bool {
	return !slices.ContainsFunc(paths, func(path string) bool {
		now, first := r.subs[path], r.first[path]
		return strings.HasPrefix(path, "rds/") && r.sent[path] && !r.given[path] &&
			now.exists && first.exists && first.version != r.want[path].Version && now.reloaded == first.reloaded
	})
}

// warm reports the clusters that Envoy does not use yet.
func (r *run) warm() {
	names, _ := r.warming(r.ctx)
	p := r.refusal(source.Never, status.EnvoyWarming, "", "these clusters still wait for DNS after %s, and their hosts can answer 503 until then: %s", r.use/2, strings.Join(names, ", ")).Problem
	p.Warning = true
	r.tell(p)
}

// remove removes the files that no part of the target names.
func (r *run) remove() error {
	for _, path := range slices.Sorted(maps.Keys(r.disk)) {
		if _, stays := r.t.Files[path]; !stays && r.t.modules[path] == "" {
			if err := r.delete(r.generated, path); err != nil {
				return err
			}
		}
	}
	disk, err := r.inData()
	if err != nil {
		return r.fail(r.refusal(source.Later, status.Storage, "", "%s cannot be read: %v", Data, cause(err)))
	}
	for _, path := range slices.Sorted(maps.Keys(disk)) {
		if r.t.data[path] == "" {
			if err := r.delete(r.data, path); err != nil {
				return err
			}
			parents(r.data, path)
		}
	}
	return nil
}

func (r *run) delete(v files.Volume, path string) error {
	if r.ctx.Err() != nil {
		return context.Cause(r.ctx)
	}
	if err := os.RemoveAll(filepath.Join(v.Dir, path)); err != nil {
		return r.fail(r.refusal(source.Later, status.Storage, path, "a file cannot be removed: %v", cause(err)))
	}
	r.After(path)
	return nil
}

// fail ends a run with a refusal, or reports it if the run restores.
func (r *run) fail(err error) error {
	refusal := (*source.Refusal)(nil)
	if !r.back || !errors.As(err, &refusal) {
		return err
	}
	r.tell(refusal.Problem)
	r.failed = true
	return nil
}

// tell reports a problem once, until a run had nothing to tell.
func (r *run) tell(p *status.Problem) {
	r.tells = true
	if key := fmt.Sprint(*p); !r.told[key] {
		r.told[key] = true
		r.report.Report(p)
	}
}

func (r *run) refusal(again source.Again, code status.Code, file, format string, args ...any) *source.Refusal {
	return &source.Refusal{Again: again, Problem: &status.Problem{
		Code: code, Text: fmt.Sprintf(format, args...), File: file,
		Digest: r.t.Bundle.Digest, Revision: r.t.Bundle.Manifest.Revision,
	}}
}

// silent is the refusal of a change that has to wait for Envoy.
func (r *run) silent(err error) *source.Refusal {
	refusal := r.refusal(source.Soon, status.EnvoyUnavailable, "", "%v, so the change waits", err)
	refusal.Warning = true
	return refusal
}

// ended is the refusal of files with which Envoy ended.
func (r *run) ended(text string) *source.Refusal {
	r.gone = true
	return r.refusal(source.Never, status.EnvoyRejected, "", "%s", text)
}

// lost is the refusal for a content that the agent's own volume does not give.
func (r *run) lost(name string, err error) *source.Refusal {
	return r.refusal(source.Later, status.Storage, name, "%s does not give the file back: %v", state.Dir, cause(err))
}

// cause returns an error of the system without the path in it.
func cause(err error) error {
	if p := (*os.PathError)(nil); errors.As(err, &p) {
		return p.Err
	}
	return err
}
