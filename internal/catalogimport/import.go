package catalogimport

import (
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/outdir"
)

// Options configure an import.
type Options struct {
	Catalog Catalog
	Inputs  []load.Input
	// To is the directory below which the definitions go.
	To string
	// Policies are the names to import, nil for all of the catalog.
	Policies []string
	// Prefix begins every image of the catalog; Mirror takes its place, if
	// it is not "".
	Prefix, Mirror string
}

// Added is a definition that the import wrote.
type Added struct {
	Name, Version string
	// File is its path as findings write it.
	File string
}

// Result is what an import did.
type Result struct {
	// Added is sorted by name and version.
	Added []Added
	// Findings are sorted. If one is an error, nothing was written.
	Findings []finding.Finding
	written  *outdir.Dir
}

// Undo removes what the import wrote.
func (r *Result) Undo() { r.written.Undo() }

// Run imports the definitions. An error means that the run could not be done
// and wrote nothing, which is exit code 2; the checks run in the order of
// spec 014, Exit codes, after those of the command line.
func Run(o Options) (*Result, error) {
	if err := load.Check(o.Inputs); err != nil {
		return nil, err
	}
	abs, dir, err := load.Place(o.Inputs, o.To)
	if err != nil {
		return nil, fmt.Errorf("cannot use --to %s: %w", o.To, err)
	}
	loaded, err := load.LoadPlatform(o.Inputs)
	if err != nil {
		return nil, err
	}
	r := &Result{written: outdir.Existing(abs, dir)}
	for _, f := range loaded.Findings {
		if f.Code == load.CodeLoadYAML {
			r.Findings = append(r.Findings, f)
		}
	}
	if len(r.Findings) > 0 {
		r.Findings = finding.Sort(r.Findings)
		return r, nil
	}
	held, versions := definitions(loaded)
	r.Findings = finding.Sort(o.Catalog.modified(held))
	chosen := o.Catalog.choose(versions, o.Policies)
	if err := o.free(abs, dir, chosen); err != nil {
		return nil, err
	}
	for _, d := range chosen {
		data := d.Data
		if o.Mirror != "" {
			data, err = d.mirrored(o.Prefix, o.Mirror)
		}
		if err == nil {
			err = r.written.Write(file(d), data)
		}
		if err != nil {
			r.Undo()
			return nil, err
		}
		r.Added = append(r.Added, Added{Name: d.Name, Version: d.Version, File: finding.Path(dir, file(d))})
	}
	return r, nil
}

// file is the path of a definition below --to.
func file(d Definition) string { return path.Join(d.Name, d.Version+".yaml") }

// definitions returns the definitions of the platform, also those that the
// load stage leaves out, and their valid versions by name.
func definitions(loaded *load.Result) ([]*load.Resource, map[string][]string) {
	var held []*load.Resource
	versions := map[string][]string{}
	for _, r := range loaded.Resources {
		if r.Known && r.Kind == model.KindPolicyDefinition && r.HasID {
			held = append(held, r)
			if model.ValidVersion(r.ID.Version) {
				versions[r.ID.Name] = append(versions[r.ID.Name], r.ID.Version)
			}
		}
	}
	return held, versions
}

// free checks that no file of the definitions exists in the directory abs,
// which messages write as dir, and that gwr will read each of them.
func (o Options) free(abs, dir string, chosen []Definition) error {
	for _, d := range chosen {
		if _, err := os.Lstat(filepath.Join(abs, d.Name, d.Version+".yaml")); err == nil {
			return fmt.Errorf("cannot write %s: it exists already", finding.Path(dir, file(d)))
		}
	}
	for _, d := range chosen {
		if _, _, err := load.Place(o.Inputs, filepath.Join(o.To, d.Name)); err != nil {
			return fmt.Errorf("cannot write %s: %w", finding.Path(dir, file(d)), err)
		}
	}
	return nil
}
