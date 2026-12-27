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
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/trust"
)

// The Files stage (spec 001, Files) runs before the rules, because it reads
// files and a file that cannot be read is exit code 2, which no rule can
// return. It walks every document of a known kind as written, also one the
// load stage or a SCHEMA finding leaves out, and finds every value that
// names a file: openapi, wsdl and upstreamTls.ca of an API, openapi of a
// rule, keyless.trustedRoot of a signer, agent.ca of a gateway, and the strings that a file mark
// of a configSchema names in any branch, in a config, a rateLimit,
// overrides or a default. It resolves each, records the file of the
// inventory it names as used, reads each one that lies inside the input of
// its resource and belongs to it, and follows the references of what it
// reads. The rules look the paths up afterwards.

// fileKey identifies a value that names a file: where it is resolved from,
// with the directory as findings write it, which differs between two -f
// inputs in one directory, and its text. One file can hold documents with
// different origins, such as
// an -f input with a piped document that replaces a loaded one and one that
// is added (spec 001, -f).
type fileKey struct {
	dir, written string
	in           *load.Input
	value        string
}

// namedValue is a value that names a file, with where it is resolved from
// and the document that holds it.
type namedValue struct {
	n      *source.Node
	origin load.Origin
	doc    walkDoc
}

// docStart is where a document of the context starts, with its origin.
type docStart struct {
	pos    finding.Position
	origin load.Origin
}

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
	// certificates holds the result for each file of CA certificates, by its
	// absolute path: every variant and every bundle asks for it.
	certificates map[string]trust.CertificatesProblem
	// refs holds the paths that the references of each followed document
	// name, for namedBy.
	refs map[followKey][]load.Resolved
	// packs holds the results of packed.
	packs map[followKey]pack
	// namedBy holds the documents that name each file of the inventory,
	// directly or through documents, and namedAt the same by the absolute
	// path a value or reference names, also for a file the inventory does
	// not hold; a piped resource names none (spec 001, --changed-files).
	namedBy map[*load.File][]walkDoc
	namedAt map[string][]walkDoc
	// starts are the documents of the context by file, in order, so that a
	// value a rule checks is resolved from the origin of its document.
	starts map[string][]docStart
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
		loaded:       b.Loaded,
		resolved:     map[fileKey]load.Resolved{},
		credential:   map[finding.Position]bool{},
		used:         map[*load.File]bool{},
		content:      map[string][]byte{},
		followed:     map[followKey]bool{},
		certificates: map[string]trust.CertificatesProblem{},
		refs:         map[followKey][]load.Resolved{},
		packs:        map[followKey]pack{},
		namedBy:      map[*load.File][]walkDoc{},
		namedAt:      map[string][]walkDoc{},
		starts:       map[string][]docStart{},
	}
	for _, r := range b.Loaded.Resources {
		if !r.Left && !r.Replaced && r.Doc != nil && r.Doc.Root != nil {
			p := finding.Position{File: r.Doc.Root.File, Line: r.Doc.Line, Column: r.Doc.Column}
			f.starts[p.File] = append(f.starts[p.File], docStart{p, r.Origin()})
		}
	}
	var values []namedValue
	var cur walkDoc
	add := func(n *source.Node) {
		if _, ok := n.Text(); ok {
			values = append(values, namedValue{n, cur.origin, cur})
		}
	}
	docs := walkDocs(b)
	for _, d := range docs {
		cur = d
		namedFields(d.kind, d.root.Get("spec"), add)
	}
	credentialPlaces(b, func(n *source.Node, _ string) {
		for _, p := range positions(n) {
			f.credential[p] = true
		}
	})
	var w *entryWalk
	w = &entryWalk{
		config: func(n *source.Node, _ string, schemas []any) {
			cur = w.cur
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
			cur = w.cur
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
	w.run(docs)
	for _, v := range values {
		if f.credential[pos(v.n)] {
			continue
		}
		res, err := f.resolveFrom(v.n, v.origin)
		if err != nil {
			return nil, err
		}
		f.use(res)
		if res.Problem == load.PathOK {
			if err := f.follow(res, v.origin.Input, v.n, true); err != nil {
				return nil, err
			}
		}
	}
	for _, v := range values {
		if !f.credential[pos(v.n)] {
			f.name(v)
		}
	}
	return f, nil
}

// name records the files that a value names, directly or through
// documents, as named by its document; a piped resource names none.
func (f *files) name(v namedValue) {
	if v.doc.res != nil && v.doc.res.Piped() {
		return
	}
	res, err := f.resolveFrom(v.n, v.origin)
	if err != nil {
		return
	}
	seen := map[followKey]bool{}
	var walk func(load.Resolved)
	walk = func(r load.Resolved) {
		if r.File != nil {
			f.namedBy[r.File] = appendDoc(f.namedBy[r.File], v.doc)
		}
		if r.Abs != "" {
			f.namedAt[r.Abs] = appendDoc(f.namedAt[r.Abs], v.doc)
		}
		k := followKey{r.Abs, v.origin.Input}
		if r.Problem != load.PathOK || seen[k] {
			return
		}
		seen[k] = true
		for _, next := range f.refs[k] {
			walk(next)
		}
	}
	walk(res)
}

// appendDoc adds a document to a list once.
func appendDoc(docs []walkDoc, d walkDoc) []walkDoc {
	for _, x := range docs {
		if x.root == d.root {
			return docs
		}
	}
	return append(docs, d)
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
	case model.KindGateway, model.KindGatewayOverride:
		value(spec.Get("agent").Get("ca"))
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
// resource that names the first document, or from an open origin if in is
// nil. A reference that leaves the input, belongs to another input or goes
// through a link still uses its file but is not followed; one that is not
// valid, leads through a name that starts with "." or that a bundle cannot
// hold, or names no regular file names nothing. root is the value that names the first document; an error
// names its position.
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
		case load.PathOK, load.PathAbsolute, load.PathOutside, load.PathOwner, load.PathLink:
			f.refs[k] = append(f.refs[k], r)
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

// origin returns where a value that a rule checks is resolved from: the
// origin of the document of the context that holds it. Rules check only the
// documents of the context.
func (f *files) origin(n *source.Node) load.Origin {
	var at *docStart
	p := pos(n)
	for i, d := range f.starts[n.File] {
		if finding.ComparePosition(d.pos, p) <= 0 {
			at = &f.starts[n.File][i]
		}
	}
	if at != nil {
		return at.origin
	}
	if file := f.loaded.File(n.File); file != nil {
		return file.Origin()
	}
	panic(fmt.Sprintf("validate: %s:%d:%d lies in no document of the context", n.File, n.Line, n.Column))
}

// resolve resolves the path that the string n of a document of the context
// names.
func (f *files) resolve(n *source.Node) (load.Resolved, error) {
	return f.resolveFrom(n, f.origin(n))
}

// resolveFrom resolves the path that the string n names from o, each once.
func (f *files) resolveFrom(n *source.Node, o load.Origin) (load.Resolved, error) {
	text, _ := n.Text()
	k := fileKey{o.Dir, o.Written, o.Input, text}
	if res, ok := f.resolved[k]; ok {
		return res, nil
	}
	res, err := f.loaded.Resolve(o, text)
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

// pack is where a file and those that it refers to lie below the files of a
// group (spec 005, Validator data).
type pack struct {
	at    string
	files map[string][]byte
}

// packed returns the pack of the file that a value of a config names, "" for
// one that was not read. Which files belong to it depends on the input that
// the value stands in, as only what lies inside is followed.
func (f *files) packed(v *resolve.Value) (at string, files map[string][]byte) {
	from := followKey{v.File, f.origin(v.Node).Input}
	if p, ok := f.packs[from]; ok {
		return p.at, p.files
	}
	all := map[string][]byte{}
	var collect func(string)
	collect = func(abs string) {
		k, name := followKey{abs, from.in}, filepath.ToSlash(abs)
		if _, ok := all[name]; ok || !f.followed[k] {
			return
		}
		all[name] = f.content[abs]
		for _, r := range f.refs[k] {
			if r.Problem == load.PathOK {
				collect(r.Abs)
			}
		}
	}
	collect(v.File)
	if len(all) > 0 {
		at, files = document.Pack(filepath.ToSlash(v.File), all)
	}
	f.packs[from] = pack{at, files}
	return at, files
}

// where writes the position of a node for the line of exit code 2, which
// names no value of a resource (spec 001, Exit codes).
func where(n *source.Node) string { return fmt.Sprintf("%s:%d:%d", n.File, n.Line, n.Column) }
