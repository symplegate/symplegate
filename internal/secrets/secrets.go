// Package secrets reads credentials from the secret store of an environment and
// puts them into the form that the files of Envoy need (spec 004, Credentials).
// No error and no text of this package holds a value, a token or what a server
// says.
package secrets

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/registry"
)

// Options say where the secrets lie (spec 001, Environment).
type Options struct {
	// Type is vault, file or env.
	Type string
	// PathPrefix is a directory for the type file. For the type vault it begins
	// with the mount.
	PathPrefix string
	// Address, Mount, Role, TokenFile and CAs are for the type vault. Mount is
	// that of the login, and CAs are certificates in PEM that count besides
	// those of the system.
	Address, Mount, Role, TokenFile string
	CAs                             []byte
}

// Error is a store that gives no usable answer.
type Error struct {
	Text string
	// After is how long the store asked to wait, 0 if it did not.
	After time.Duration
	// busy says that there are too many requests.
	busy bool
}

func (e *Error) Error() string { return e.Text }

func failure(format string, args ...any) *Error { return &Error{Text: fmt.Sprintf(format, args...)} }

// Values are the answers of a store, by path and version.
type Values map[key]value

type key struct {
	path    string
	version int64 // 0 for the newest one
}

func keyOf(c bundle.Credential) key {
	if c.Version == nil {
		return key{path: c.Path}
	}
	return key{c.Path, *c.Version}
}

// value is one answer: the fields that lie at a path, or what is wrong.
type value struct {
	fields map[string]jsontext.Value
	// missing says that there is nothing, and wrong what makes it malformed.
	missing bool
	wrong   string
	// known says that the store has something at the path, even if it is a
	// version that was deleted.
	known bool
}

func malformed(why string) value { return value{wrong: why, known: true} }

// store is a kind of secret store.
type store interface {
	// begin is called before every run.
	begin()
	// get returns what lies at a path. An error ends the run.
	get(ctx context.Context, k key) (value, *Error)
	// warning returns an error that did not end the last run.
	warning() *Error
}

// Reader reads from one store. It is for one goroutine at a time.
type Reader struct {
	store store
	// versions says that the store has versions.
	versions bool
	// blind says that the store cannot tell a wrong place from a missing value.
	blind bool
	// second says that a value can seem to be missing for a moment.
	second bool
	// variables says that a path stands for a variable, also of another path.
	variables bool
	// ended says that an error ended the last run.
	ended bool
}

// Open returns the reader for a store. It does not contact the store.
func Open(o Options) (*Reader, error) {
	switch o.Type {
	case "vault":
		s, err := newVault(o)
		if err != nil {
			return nil, err
		}
		return &Reader{store: s, versions: true, blind: true}, nil
	case "file":
		return &Reader{store: directory(o.PathPrefix), blind: true, second: true}, nil
	case "env":
		return &Reader{store: environment{}, variables: true}, nil
	}
	return nil, errors.New("there is no such secret store")
}

// The rules for a store that is busy (spec 004, One run of reads).
const (
	firstPause  = time.Second
	longPause   = time.Minute // a longer one ends the run
	mostRefused = 5           // times in a row
	secondLook  = 100 * time.Millisecond
)

// Read reads the credentials of a bundle, every path and version once. A pinned
// version that old has is not read again, because it never changes. An error is
// one of the store, and then there are no values. What seen has was read just now,
// for another bundle.
func (r *Reader) Read(ctx context.Context, credentials []bundle.Credential, old, seen Values) (Values, *Error) {
	v, err := r.run(ctx, credentials, old, seen)
	r.ended = err != nil
	return v, err
}

func (r *Reader) run(ctx context.Context, credentials []bundle.Credential, old, seen Values) (Values, *Error) {
	out := Values{} // what the store says in this run
	kept := Values{}
	var open []key
	for _, c := range credentials {
		k := keyOf(c)
		if k.version != 0 && !r.versions {
			return nil, failure("the bundle pins the version %d of %q, and only a store of the type vault has versions", k.version, k.path)
		}
		if v, ok := old[k]; ok && k.version != 0 && !v.missing {
			kept[k] = v
		} else if v, ok := seen[k]; ok {
			out[k] = v
		} else if !slices.Contains(open, k) {
			open = append(open, k)
		}
	}
	r.store.begin()
	if err := r.read(ctx, open, out); err != nil {
		return nil, err
	}
	if missing := out.keys(func(v value) bool { return v.missing }); r.second && len(missing) > 0 {
		if err := sleep(ctx, secondLook); err != nil {
			return nil, err
		}
		if err := r.read(ctx, missing, out); err != nil {
			return nil, err
		}
	}
	if r.variables {
		out.compare()
	}
	err := r.guard(out)
	if err != nil && len(kept) > 0 {
		// Clients that have no value yet, or a place that has become wrong? A
		// value that was there before tells.
		again := kept.keys(func(value) bool { return true })[:1]
		if err := r.read(ctx, again, out); err != nil {
			return nil, err
		}
		delete(kept, again[0])
		err = r.guard(out)
	}
	if err != nil {
		return nil, err
	}
	maps.Copy(out, kept)
	return out, nil
}

// Warning returns an error of the store that did not keep the last run from
// reading everything, nil if there was none.
func (r *Reader) Warning() *Error {
	if r.ended {
		return nil
	}
	return r.store.warning()
}

func (r *Reader) read(ctx context.Context, keys []key, out Values) *Error {
	for _, k := range keys {
		v, err := r.get(ctx, k)
		if err != nil {
			return err
		}
		out[k] = v
	}
	return nil
}

// get reads one value, and waits if the store is busy.
func (r *Reader) get(ctx context.Context, k key) (value, *Error) {
	pause := firstPause
	for refused := 1; ; refused++ {
		v, err := r.store.get(ctx, k)
		if err == nil || !err.busy || refused == mostRefused || err.After > longPause {
			return v, err
		}
		if err := sleep(ctx, max(err.After, pause)); err != nil {
			return value{}, err
		}
		pause *= 2
	}
}

func sleep(ctx context.Context, d time.Duration) *Error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return failure("%s", registry.Lost(ctx, "", nil))
	case <-t.C:
		return nil
	}
}

// guard refuses the values if the store knows none of several paths: a wrong
// place looks the same, and every client would be denied.
func (r *Reader) guard(v Values) *Error {
	paths := map[string]bool{}
	for k, x := range v {
		if x.known {
			return nil
		}
		paths[k.path] = true
	}
	if !r.blind || len(paths) < 2 {
		return nil
	}
	return failure("the store knows none of the %d paths of the bundle, such as %q; check secretStore.pathPrefix, and that a mount of Vault has KV version 2", len(paths), slices.Min(slices.Collect(maps.Keys(paths))))
}

// compare refuses the values of two paths with the same variable: one client
// could log in with the secret of the other.
func (v Values) compare() {
	paths := map[string][]string{}
	for k := range v {
		name := Variable(k.path)
		paths[name] = append(paths[name], k.path)
	}
	for name, same := range paths {
		if slices.Sort(same); len(same) > 1 {
			for _, p := range same {
				v[key{path: p}] = malformed(fmt.Sprintf("the paths %q have the same variable %s", same, name))
			}
		}
	}
}

// keys returns where the values lie that a function selects, in a fixed order.
func (v Values) keys(is func(value) bool) []key {
	var out []key
	for k, x := range v {
		if is(x) {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b key) int { return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.version, b.version)) })
	return out
}

// maxValue is the longest answer that a store may give for one path.
const maxValue = 1 << 20

const (
	tooLong  = "it has more than 1 MiB"
	noObject = "it is no JSON object in UTF-8"
)

// object reads the JSON object that lies at a path.
func object(data []byte) value {
	if len(data) > maxValue {
		return malformed(tooLong)
	}
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return malformed(noObject)
	}
	return value{fields: fields, known: true}
}
