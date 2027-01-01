// Package apply brings the files for Envoy and the validators from what lies on
// the disk to what should lie there, in the one order in which no request loses
// what it needs (spec 004, Applying a bundle).
package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/symplegate/symplegate/internal/agent/credentials"
	"github.com/symplegate/symplegate/internal/agent/files"
	"github.com/symplegate/symplegate/internal/agent/source"
	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/canonical"
)

// File is a file for Envoy as it should lie on the disk.
type File struct {
	// SHA256 is that of the content, and Version its version_info.
	SHA256, Version string
	// from is the path in the bundle that has the content with placeholders, and
	// text the hash of that content, "" if the agent knows the file from its state.
	from, text string
	// unknown says that the agent does not know a value in it, after a restart.
	// The file then stays as it is. SHA256 is "" if it is not the one that the
	// agent wrote last.
	unknown bool
}

// Target is what should lie on the disk: a slice of a bundle with the values of
// its credentials.
type Target struct {
	Bundle *source.Bundle
	Slice  int
	// Files are the files for Envoy, by their path below Generated.
	Files map[string]File

	files func() (map[string][]byte, error)
	value func(id string) (any, bool)
	// data are the files of the validators with their hash, by their path below
	// Data, and modules the digests of the modules, by their path below
	// Generated.
	data, modules map[string]string
	// contents are those of the bundle by path, while a change needs them, and
	// held are files as they lay on the disk before it. all are Files without them.
	contents, held map[string][]byte
	all            map[string]File
}

// The places in a bundle, and the names of files in it.
const (
	inEnvoy = "envoy/"
	inData  = "files/"

	clustersFile  = "cds.yaml"
	listenersFile = "lds.yaml"
	publicFile    = "rds/spg---ingress.yaml"
	bootstrapFile = "bootstrap.yaml"
)

// NewTarget returns the slice of a bundle that holds at an instant. known are the
// files that the agent wrote last, for those with a value that it does not know.
func NewTarget(b *source.Bundle, set *credentials.Set, at time.Time, known map[string]File) (*Target, error) {
	return newTarget(b, b.Files, set.Content, at, known)
}

func newTarget(b *source.Bundle, contents func() (map[string][]byte, error), value func(string) (any, bool), at time.Time, known map[string]File) (*Target, error) {
	slice, paths, err := b.Manifest.Effective(at)
	if err != nil {
		return nil, err
	}
	t := &Target{Bundle: b, Slice: slice, Files: map[string]File{}, files: contents, value: value, data: map[string]string{}, modules: map[string]string{}}
	defer t.drop()
	for path, from := range paths {
		path = strings.TrimPrefix(path, inEnvoy)
		data, version, err := t.content(from)
		f := File{from: from, text: sum(t.contents[from])}
		if unknown := (*files.Unknown)(nil); errors.As(err, &unknown) {
			f.unknown = true
			if k := known[path]; k.text == "" || k.text == f.text {
				f.SHA256, f.Version = k.SHA256, k.Version
			}
		} else if err != nil {
			return nil, fmt.Errorf("%q: %w", from, err)
		} else {
			f.SHA256, f.Version = sum(data), version
		}
		t.Files[path] = f
	}
	for _, f := range b.Manifest.Files {
		if f.Type == bundle.TypeData {
			t.data[strings.TrimPrefix(f.Path, inData)] = f.SHA256
		}
	}
	for path, digest := range b.Modules {
		t.modules[path] = strings.TrimPrefix(digest, "sha256:")
	}
	return t, nil
}

// Mark returns a hash over the files for Envoy. Two targets with the same one
// are the same to Envoy.
func (t *Target) Mark() string {
	h := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(t.Files)) {
		fmt.Fprintf(h, "%s %s\n", path, t.Files[path].SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Known reports whether the agent knows every value in the files.
func (t *Target) Known() bool {
	for _, f := range t.Files {
		if f.unknown {
			return false
		}
	}
	return true
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// open returns a content of the bundle with its placeholders.
func (t *Target) open(from string) ([]byte, error) {
	if t.contents == nil {
		contents, err := t.files()
		if err != nil {
			return nil, err
		}
		t.contents = contents
	}
	data, ok := t.contents[from]
	if !ok {
		return nil, errors.New("it is not in the bundle")
	}
	return data, nil
}

// drop gives the memory of the contents back.
func (t *Target) drop() { t.contents = nil }

// content returns a file for Envoy with the values of its credentials.
func (t *Target) content(from string) (data []byte, version string, err error) {
	if data, err = t.open(from); err != nil {
		return nil, "", err
	}
	return files.Final(data, t.value)
}

// hold keeps what the agent wrote last of the files with a value that it does not
// know, so that a change can go back to it, until release is called.
func (t *Target) hold(v files.Volume) {
	if t.held != nil {
		return // the disk has the files of the change by now
	}
	t.all = t.Files
	t.Files, t.held = maps.Clone(t.all), map[string][]byte{}
	for path, f := range t.all {
		if data := read(v, path); f.unknown && data != nil && (f.SHA256 == "" || f.SHA256 == sum(data)) {
			t.Files[path], t.held[path] = File{SHA256: sum(data), Version: versionOf(data)}, data
		}
	}
}

func (t *Target) release() {
	if t != nil && t.held != nil {
		t.Files, t.held, t.all = t.all, nil, nil
	}
}

// item is one resource of a file for Envoy, as it stands there.
type item struct{ name, text string }

const itemStart = "  - "

// items returns the resources of a file for Envoy in canonical form.
func items(data []byte) ([]item, error) {
	var names []string
	err := canonical.Strings(data, func(at []string, text string, key bool) {
		if !key && len(at) == 3 && at[0] == "resources" && at[2] == "name" {
			names = append(names, text)
		}
	})
	if err != nil {
		return nil, err
	}
	var out []item
	for line := range strings.Lines(string(data)) {
		switch {
		case strings.HasPrefix(line, itemStart):
			out = append(out, item{text: line})
		case strings.HasPrefix(line, " ") && len(out) > 0:
			out[len(out)-1].text += line
		}
	}
	if len(out) != len(names) {
		return nil, errors.New("a resource has no name")
	}
	for i := range out {
		out[i].name = names[i]
	}
	return out, nil
}

// join returns the file of clusters with those of target, and with those of disk
// that target lacks and that keep takes, if it is not nil. Without any such one it
// is target.
func join(target, disk []byte, keep func(cluster string) bool) []byte {
	want, err := items(target)
	if err != nil {
		return target
	}
	have, err := items(disk)
	if err != nil {
		return target // whoever changed the file by hand has lost the others
	}
	names := map[string]bool{}
	for _, w := range want {
		names[w.name] = true
	}
	have = slices.DeleteFunc(have, func(h item) bool { return names[h.name] || keep != nil && !keep(h.text) })
	if len(have) == 0 {
		return target
	}
	slices.SortFunc(have, func(a, b item) int { return strings.Compare(a.name, b.name) })
	var b strings.Builder
	b.WriteString("\"resources\":\n")
	for _, i := range append(want, have...) {
		b.WriteString(i.text)
	}
	data, _ := files.Versioned([]byte(b.String()))
	return data
}

// secretFile finds the SDS files that a cluster names.
var secretFile = regexp.MustCompile(`sds/[^/"]+\.yaml`)

var lastLine = regexp.MustCompile(`"version_info": "([^"]*)"\n$`)

// versionOf returns the version_info of a file that the agent wrote.
func versionOf(data []byte) string {
	if m := lastLine.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

// domains returns the hosts that a route file serves.
func domains(data []byte) map[string]bool {
	out := map[string]bool{}
	_ = canonical.Strings(data, func(at []string, text string, key bool) {
		if !key && len(at) == 6 && at[2] == "virtual_hosts" && at[4] == "domains" {
			out[text] = true
		}
	})
	return out
}

// loses reports whether a route file no longer serves a host that it served.
func loses(old, new []byte) bool {
	have := domains(new)
	for host := range domains(old) {
		if !have[host] {
			return true
		}
	}
	return false
}
