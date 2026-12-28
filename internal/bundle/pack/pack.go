// Package pack reads a directory that gwr render wrote and reports what is
// wrong with it (spec 005, Command: gwr bundle).
package pack

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/finding"
)

// CodeFormat is reported by gwr push as well.
var CodeFormat = finding.Define("BUNDLE_FORMAT", finding.Error, "The `bundle.json` of a bundle, or a file it lists, is not in the form that gwr writes.")

var codes = map[string]finding.Code{
	bundle.KindPath:     finding.Define("BUNDLE_PATH", finding.Error, "A bundle holds a link or another entry that is neither a file nor a directory, or `bundle.json` lists a path that no bundle has, or a path below `schedule/` in `files`."),
	bundle.KindName:     finding.Define("BUNDLE_NAME", finding.Error, "A file below `envoy/` has a wrong name, or holds a name or a field that gwr render never writes."),
	bundle.KindUnlisted: finding.Define("BUNDLE_UNLISTED_FILE", finding.Error, "The directory holds a file that `bundle.json` does not list."),
	bundle.KindDigest:   finding.Define("BUNDLE_DIGEST", finding.Error, "A file that `bundle.json` lists is missing or has another content, or the files of a directory `@<digest>` do not give that digest."),
	bundle.KindSchedule: finding.Define("BUNDLE_SCHEDULE", finding.Error, "The time slices in `bundle.json` are out of order, or one writes or removes a file it may not."),
	bundle.KindFormat:   CodeFormat,
}

// Dir is a rendered directory.
type Dir struct {
	name     string // as the command line writes it
	root     *os.Root
	manifest []byte
}

// Open returns the directory with a name. An error is one of exit code 2: the
// name is not that of a directory that gwr render finished.
func Open(name string) (*Dir, error) {
	// "." and ".." are resolved in the text, as gwr render does in -o. Behind a
	// link the system would find another directory.
	path := filepath.Clean(name)
	fail := func(what string, err error) (*Dir, error) {
		return nil, fmt.Errorf("cannot read %s: %w", what, reason(err))
	}
	switch info, err := os.Stat(path); {
	case err != nil:
		return fail(name, err)
	case !info.IsDir():
		return fail(name, errors.New("not a directory"))
	}
	d := &Dir{name: name}
	var err error
	if d.root, err = os.OpenRoot(path); err != nil {
		return fail(name, err)
	}
	entries, err := files{d.root}.ReadDir(".")
	if err != nil {
		return fail(name, err)
	}
	// Not by asking for it: a system that ignores the letter case would take
	// Bundle.json for it.
	switch i := slices.IndexFunc(entries, func(e fs.DirEntry) bool { return e.Name() == bundle.ManifestFile }); {
	case i < 0:
		return fail(name, fmt.Errorf("it holds no %s, which gwr render writes last", bundle.ManifestFile))
	case !entries[i].Type().IsRegular():
		return fail(d.at(bundle.ManifestFile), errors.New("not a regular file"))
	}
	f, err := d.root.Open(bundle.ManifestFile)
	if err != nil {
		return fail(d.at(bundle.ManifestFile), err)
	}
	defer f.Close()
	// One byte more tells that it is too long.
	if d.manifest, err = io.ReadAll(io.LimitReader(f, bundle.MaxManifest+1)); err != nil {
		return fail(d.at(bundle.ManifestFile), err)
	}
	return d, nil
}

// at returns the path of an entry as findings write it.
func (d *Dir) at(name string) string { return finding.Path(d.name, name) }

// Bundle is what a directory holds. Manifest and Files are nil if there is a
// finding.
type Bundle struct {
	Manifest *bundle.Manifest
	Files    map[string][]byte
	// Paths are those of every entry that is no directory, as findings write
	// them.
	Paths    []string
	Findings []finding.Finding
}

// Read reads the directory, sets the revision in its manifest and checks it. It
// reads every file once, so what is packed is what was checked.
func (d *Dir) Read(revision string) (*Bundle, error) {
	defer d.root.Close()
	b := &Bundle{}
	names, err := d.walk(b)
	if err != nil || len(b.Findings) > 0 {
		return b, err
	}
	m, problems := bundle.Read(d.manifest)
	if len(problems) == 0 {
		given := m.Revision != ""
		m.Revision = revision
		switch {
		case given:
			problems = []bundle.Problem{{Kind: bundle.KindFormat, Text: "revision is set, but only gwr bundle sets it"}}
		case len(m.Encode()) > bundle.MaxManifest:
			problems = []bundle.Problem{{Kind: bundle.KindFormat, Text: fmt.Sprintf("the manifest with its revision has more than %d MiB", bundle.MaxManifest>>20)}}
		}
	}
	if len(problems) > 0 {
		d.add(b, problems...)
		return b, nil
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		listed[f.Path] = true
	}
	for _, e := range m.Schedule {
		for _, f := range e.Files {
			listed[f.Path] = true
		}
	}
	contents := map[string][]byte{}
	for _, name := range names {
		contents[name] = nil
		if listed[name] {
			if contents[name], err = d.root.ReadFile(filepath.FromSlash(name)); err != nil {
				return nil, fmt.Errorf("cannot read %s: %w", d.at(name), reason(err))
			}
		}
	}
	d.add(b, bundle.Check(m, contents)...)
	if len(b.Findings) == 0 {
		b.Manifest, b.Files = m, contents
	}
	return b, nil
}

func (d *Dir) add(b *Bundle, problems ...bundle.Problem) {
	for _, p := range problems {
		name := p.Path
		if name == "" {
			name = bundle.ManifestFile
		}
		b.Findings = append(b.Findings, finding.Finding{
			Code: codes[p.Kind], Severity: codes[p.Kind].Severity(), Message: p.Text,
			Position: finding.Position{File: d.at(name), Line: 1, Column: 1},
		})
	}
}

// walk returns the paths of the files besides the manifest and reports every
// entry that is neither a file nor a directory. It follows no link.
func (d *Dir) walk(b *Bundle) (names []string, err error) {
	err = fs.WalkDir(files{d.root}, ".", func(name string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fmt.Errorf("cannot read %s: %w", d.at(name), reason(err))
		case e.IsDir():
			return nil
		}
		b.Paths = append(b.Paths, d.at(name))
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			d.add(b, bundle.Problem{Kind: bundle.KindPath, Path: name, Text: fmt.Sprintf("%q is a symbolic link", name)})
		case !e.Type().IsRegular():
			d.add(b, bundle.Problem{Kind: bundle.KindPath, Path: name, Text: fmt.Sprintf("%q is no regular file", name)})
		case name != bundle.ManifestFile:
			names = append(names, name)
		}
		return nil
	})
	return names, err
}

// files are those of a directory. Unlike the file system that os.Root returns,
// it also reads a directory whose name is not UTF-8.
type files struct{ root *os.Root }

func (f files) Open(name string) (fs.File, error) { return f.root.Open(filepath.FromSlash(name)) }

func (f files) ReadDir(name string) ([]fs.DirEntry, error) {
	dir, err := f.root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

// reason returns what the system says without the path, which the message names
// as the command line writes it.
func reason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}
