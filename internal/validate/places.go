package validate

import (
	"slices"
	"strconv"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/source"
)

// place is where a finding lies: at a location in a document, or in a file
// that LOAD_YAML leaves out.
type place struct {
	res *load.Resource
	// at is the location of the value that the finding is about, or whose key
	// it points to; empty for the document as a whole.
	at []string
	// file is set instead of res.
	file *load.File
}

// placeIndex finds the places of findings by their positions.
type placeIndex struct {
	docs  map[string][]*indexedDoc // by file, in order
	files map[string][]*load.File
	// schema holds the locations that the SCHEMA findings state themselves:
	// one may be about a property that is missing.
	schema map[seenKey][]place
}

type indexedDoc struct {
	start finding.Position
	res   *load.Resource
	at    map[finding.Position][]string // filled in when it is first needed
}

// newPlaceIndex indexes the documents that no piped one replaces, and the
// files that LOAD_YAML leaves out. masked is what the run did with each
// finding.
func newPlaceIndex(b *index.Built, dropped map[*load.File]bool, masked func(finding.Finding) finding.Finding) *placeIndex {
	p := &placeIndex{docs: map[string][]*indexedDoc{}, files: map[string][]*load.File{}, schema: map[seenKey][]place{}}
	for _, r := range b.Loaded.Resources {
		if r.Replaced {
			continue
		}
		p.docs[r.File.Path] = append(p.docs[r.File.Path], &indexedDoc{start: finding.Position{File: r.File.Path, Line: r.Doc.Line, Column: r.Doc.Column}, res: r})
	}
	for _, docs := range p.docs {
		slices.SortStableFunc(docs, func(a, b *indexedDoc) int { return finding.ComparePosition(a.start, b.start) })
	}
	for _, f := range append(slices.Clone(b.Loaded.Files), b.Loaded.Piped...) {
		if f.Unparsable && !dropped[f] {
			p.files[f.Path] = append(p.files[f.Path], f)
		}
	}
	for r, vs := range b.Violations {
		for _, v := range vs {
			k := keyOf(masked(v.Finding))
			p.schema[k] = append(p.schema[k], place{res: r, at: v.Location})
		}
	}
	return p
}

// of returns the places of a finding: more than one only if an -f input and
// a file of the inventory are the same file.
func (p *placeIndex) of(f finding.Finding) []place {
	if at, ok := p.schema[keyOf(f)]; ok {
		return at
	}
	var out []place
	for _, file := range p.files[f.File] {
		out = append(out, place{file: file})
	}
	docs := p.docs[f.File]
	for n, d := range docs {
		next := slices.IndexFunc(docs[n:], func(o *indexedDoc) bool { return finding.ComparePosition(o.start, d.start) > 0 })
		if finding.ComparePosition(f.Position, d.start) < 0 || next >= 0 && finding.ComparePosition(f.Position, docs[n+next].start) >= 0 {
			continue
		}
		out = append(out, place{res: d.res, at: d.location(f.Position)})
	}
	return out
}

// location returns the location of the value at a position or of the one
// whose key is there. A block map shares its position with its first key,
// which then counts.
func (d *indexedDoc) location(at finding.Position) []string {
	if d.at == nil {
		d.at = map[finding.Position][]string{}
		var walk func(n *source.Node, loc []string)
		walk = func(n *source.Node, loc []string) {
			d.at[pos(n)] = loc
			switch n.Kind {
			case source.Mapping:
				for i := 0; i+1 < len(n.Content); i += 2 {
					member := append(slices.Clip(loc), n.Content[i].Value)
					d.at[pos(n.Content[i])] = member
					walk(n.Content[i+1], member)
				}
			case source.Sequence:
				for i, x := range n.Content {
					walk(x, append(slices.Clip(loc), strconv.Itoa(i)))
				}
			}
		}
		walk(d.res.Doc.Root, nil)
	}
	return d.at[at]
}
