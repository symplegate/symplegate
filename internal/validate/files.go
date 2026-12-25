package validate

import (
	"fmt"
	"path"
	"path/filepath"

	"github.com/andreaseri/gatewright/internal/document"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The Files stage (spec 001, Files) runs before the rules, because it reads
// files and a file that cannot be read is exit code 2, which no rule can
// return. It walks every document of a known kind as written, also one the
// load stage or a SCHEMA finding leaves out, and finds every value that
// names a file: openapi, wsdl and upstreamTls.ca of an API, openapi of a
// rule, keyless.trustedRoot of a signer, and the strings that a file mark
// of a configSchema names in any branch, in a config, a rateLimit,
// overrides or a default. It resolves each, records the file of the
// inventory it names as used, reads each one that lies inside the input of
// its resource and belongs to it, and follows the references of what it
// reads. The rules look the paths up afterwards.

// fileKey identifies a value that names a file: the file that holds it,
// which decides where it is resolved from, and its text.
type fileKey struct{ file, value string }

// files is what the Files stage found.
type files struct {
	loaded *load.Result
	// resolved holds each path by the file that names it and its value.
	resolved map[fileKey]load.Resolved
	// credential holds the position of every node at or below a place that
	// masking treats as a credential, whichever definition marks it; such a
	// value is never a path.
	credential map[finding.Position]bool
	// used holds the files of the inventory that a resource names, directly
	// or through documents.
	used map[*load.File]bool
	// content holds each file that was read, by its absolute path, and
	// followed the files whose references were followed for an input.
	content  map[string][]byte
	followed map[followKey]bool
	// err is an error that resolving a path met during the rules: a
	// directory inside an input that cannot be listed, exit code 2.
	err error
}

type followKey struct {
	abs string
	in  *load.Input
}

// collectFiles runs the Files stage. An error means a file that a resource
// names, directly or through documents, cannot be read.
func collectFiles(b *index.Built) (*files, error) {
	f := &files{
		loaded:     b.Loaded,
		resolved:   map[fileKey]load.Resolved{},
		credential: map[finding.Position]bool{},
		used:       map[*load.File]bool{},
		content:    map[string][]byte{},
		followed:   map[followKey]bool{},
	}
	var values []*source.Node
	add := func(n *source.Node) {
		if _, ok := n.Text(); ok {
			values = append(values, n)
		}
	}
	var docs []walkDoc
	for _, d := range append(resourceDocs(b), leftOutDocs(b)...) {
		if _, known := model.Lookup(string(d.kind)); known {
			docs = append(docs, d)
			namedFields(d.kind, d.root.Get("spec"), add)
		}
	}
	credentialPlaces(b, func(n *source.Node, _ string) {
		for _, p := range positions(n) {
			f.credential[p] = true
		}
	})
	w := &entryWalk{
		config: func(n *source.Node, _ string, schemas []any) {
			v, _ := n.Plain()
			for _, cs := range schemas {
				for _, loc := range schema.FileMarks(cs, []string{}, v) {
					if at, _, ok := locate(n, "", loc); ok {
						add(at)
					}
				}
			}
		},
		definition: func(spec *source.Node) {
			cs := spec.Get("interface").Get("configSchema")
			if cs == nil {
				return
			}
			v, _ := cs.Plain()
			for _, loc := range schema.DefaultFileMarks(v) {
				if at, _, ok := locate(cs, "", loc); ok {
					add(at)
				}
			}
		},
	}
	w.run(docs, nil)
	for _, n := range values {
		if f.credential[pos(n)] {
			continue
		}
		res, err := f.resolve(n)
		if err != nil {
			return nil, err
		}
		f.use(res)
		if res.Problem == load.PathOK {
			if err := f.follow(res, f.origin(n).Input, n, true); err != nil {
				return nil, err
			}
		}
	}
	return f, nil
}

// namedFields calls add for the value of every field of a document's spec
// that names a file, whatever its type.
func namedFields(kind model.Kind, spec *source.Node, add func(*source.Node)) {
	if spec == nil || spec.Kind != source.Mapping {
		return
	}
	value := func(n *source.Node) {
		if n != nil {
			add(n)
		}
	}
	rules := func(rs *source.Node) {
		each(rs.Get("rules"), func(_ string, r *source.Node) { value(r.Get("openapi")) })
	}
	switch kind {
	case model.KindGroup, model.KindGroupOverride:
		each(spec.Get("apis"), func(_ string, api *source.Node) {
			value(api.Get("openapi"))
			value(api.Get("wsdl"))
			value(api.Get("upstreamTls").Get("ca"))
		})
		each(spec.Get("rulesets"), func(_ string, rs *source.Node) { rules(rs) })
	case model.KindRuleset:
		rules(spec)
	case model.KindEnvironment:
		if signers := spec.Get("trust").Get("signers"); signers != nil && signers.Kind == source.Sequence {
			for _, s := range signers.Content {
				value(s.Get("keyless").Get("trustedRoot"))
			}
		}
	}
}

// use records the file of the inventory that a path names as used, also
// for a path with FILE_LOCATION (spec 001, Files).
func (f *files) use(res load.Resolved) {
	if res.File != nil {
		f.used[res.File] = true
	}
}

// follow reads the file of a path that is PathOK and follows the references
// of the document it holds: from its directory, inside in, the input of the
// resource that names the first document. A reference that leaves the
// input, belongs to another input or goes through a link still uses its
// file but is not followed; one that is not valid, leads through a name
// starting with "." or names no regular file names nothing. root is the
// value that names the first document; an error names its position.
func (f *files) follow(res load.Resolved, in *load.Input, root *source.Node, first bool) error {
	k := followKey{res.Abs, in}
	if f.followed[k] {
		return nil
	}
	f.followed[k] = true
	data, ok := f.content[res.Abs]
	if !ok {
		var err error
		if data, err = f.loaded.Read(res); err != nil {
			if first {
				return fmt.Errorf("cannot read the file named at %s: %w", where(root), err)
			}
			return fmt.Errorf("cannot read a file that the file named at %s refers to: %w", where(root), err)
		}
		f.content[res.Abs] = data
	}
	o := load.Origin{Dir: filepath.Dir(res.Abs), Written: path.Dir(res.Written), Input: in}
	for _, ref := range document.References(data) {
		r, err := f.loaded.Resolve(o, ref)
		if err != nil {
			return fmt.Errorf("cannot read a file that the file named at %s refers to: %w", where(root), err)
		}
		switch r.Problem {
		case load.PathOK:
			f.use(r)
			if err := f.follow(r, in, root, false); err != nil {
				return err
			}
		case load.PathAbsolute, load.PathOutside, load.PathOwner, load.PathLink:
			f.use(r)
		}
	}
	return nil
}

// data returns the content of the file of a resolved path that is PathOK,
// read by the stage, or now if a rule asks for one the stage did not see;
// an error then is kept for Run.
func (f *files) data(res load.Resolved, n *source.Node) ([]byte, bool) {
	if data, ok := f.content[res.Abs]; ok {
		return data, true
	}
	data, err := f.loaded.Read(res)
	if err != nil {
		if f.err == nil {
			f.err = fmt.Errorf("cannot read the file named at %s: %w", where(n), err)
		}
		return nil, false
	}
	f.content[res.Abs] = data
	return data, true
}

// origin returns where the value n is resolved from: the directory of its
// file, inside the file's input.
func (f *files) origin(n *source.Node) load.Origin {
	file := f.loaded.File(n.File)
	if file == nil {
		panic(fmt.Sprintf("validate: %s is no file of the inventory", n.File))
	}
	return file.Origin()
}

// resolve resolves the path that the string n names, each once.
func (f *files) resolve(n *source.Node) (load.Resolved, error) {
	k := fileKey{n.File, n.Value}
	if res, ok := f.resolved[k]; ok {
		return res, nil
	}
	res, err := f.loaded.Resolve(f.origin(n), n.Value)
	if err != nil {
		return res, fmt.Errorf("cannot read the file named at %s: %w", where(n), err)
	}
	f.resolved[k] = res
	return res, nil
}

// lookup returns the resolved path of a value that a rule checks, false if
// it is no path: not a string, or at or below a credential. A value the
// stage did not see is resolved now; an error then is kept for Run.
func (f *files) lookup(n *source.Node) (load.Resolved, bool) {
	if _, ok := n.Text(); !ok || f.credential[pos(n)] {
		return load.Resolved{}, false
	}
	res, err := f.resolve(n)
	if err != nil {
		if f.err == nil {
			f.err = err
		}
		return res, false
	}
	return res, true
}

// where writes the position of a node for the line of exit code 2, which
// names no value of a resource (spec 001, Exit codes).
func where(n *source.Node) string { return fmt.Sprintf("%s:%d:%d", n.File, n.Line, n.Column) }
