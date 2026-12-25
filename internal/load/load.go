package load

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the load stage (spec 001, Loading and schema; Groups).
var (
	CodeLoadYAML      = finding.Define("LOAD_YAML")
	CodeLoadName      = finding.Define("LOAD_NAME")
	CodeLoadDuplicate = finding.Define("LOAD_DUPLICATE")
	CodeSourceKind    = finding.Define("SOURCE_KIND")
	CodeSourceGroup   = finding.Define("SOURCE_GROUP")
	CodeGroupMissing  = finding.Define("GROUP_MISSING")
	CodeGroupSegment  = finding.Define("GROUP_SEGMENT")
	CodeGroupDepth    = finding.Define("GROUP_DEPTH")
)

// File is one file of the inventory.
type File struct {
	// Path is the file as written in findings.
	Path string
	// Abs is its absolute, lexically cleaned path.
	Abs string
	// Input is the input the file belongs to.
	Input *Input
	// Named is true for a file that an input names itself.
	Named bool
	// Resource is true for a resource file, which is read as resources.
	Resource bool
	// Unparsable is true for a file left out by LOAD_YAML.
	Unparsable bool
	// Syntax is true for a file below a directory that is not valid YAML;
	// it is also Unparsable. Used as a data file, it loses its LOAD_YAML
	// (spec 001, Files).
	Syntax bool
}

// Unit is the scope unit of a finding about the file: the group of its
// bound source, or the file itself.
func (f *File) Unit() finding.Unit { return fileUnit(f) }

// YAMLData reports whether the file is a data file ending in .yaml or .yml
// below a directory, which FILE_UNUSED looks at, or such a file that is not
// valid YAML. A resource file that LOAD_YAML leaves out for an anchor or
// the like is none.
func (f *File) YAMLData() bool {
	return !f.Named && !f.Resource && (!f.Unparsable || f.Syntax) && isYAML(f.Path)
}

// Resource is one non-empty document of a resource file.
type Resource struct {
	File *File
	Doc  *source.Document
	// Kind is the value of kind; Known is true if it is a kind of spec 001.
	Kind  model.Kind
	Info  model.KindInfo
	Known bool
	// KindNode is the value of kind.
	KindNode *source.Node
	// ID is the identity, if HasID; IDNode is the value that states it:
	// metadata.name, metadata.group of a GroupOverride, or spec.api of a
	// Contract.
	ID     model.Identity
	HasID  bool
	IDNode *source.Node
	// Group is the group a Group, GroupOverride or Contract belongs to, if
	// HasGroup, read from metadata.name, metadata.group or spec.api alone;
	// GroupNode states it.
	Group     string
	HasGroup  bool
	GroupNode *source.Node
	// Left is true for a document that the load stage leaves out. If it has
	// an identity, it still counts as a reference target.
	Left bool
}

// Result is what Load read.
type Result struct {
	// Files is the inventory, sorted by path.
	Files []*File
	// Resources are all documents of resource files, sorted by file and
	// position.
	Resources []*Resource
	// Findings of the load stage.
	Findings []finding.Finding
	// LeftOut are the documents of the files that LOAD_YAML leaves out for
	// a problem other than syntax, such as an anchor, in file order. They
	// are no resources; masking and the Files stage walk them as written.
	LeftOut []*source.Document
	// tree is what the walk knows about the inputs, for Resolve.
	tree *tree
}

// ResourceFiles counts the resource files, including those left out by
// LOAD_YAML (spec 001, Output: summary.files).
func (r *Result) ResourceFiles() int {
	n := 0
	for _, f := range r.Files {
		if f.Resource || f.Unparsable {
			n++
		}
	}
	return n
}

// Load reads the inputs. An error means they cannot be read at all, which is
// exit code 2; problems in the configuration are findings.
func Load(inputs []Input) (*Result, error) {
	if err := Check(inputs); err != nil {
		return nil, err
	}
	t, err := inventory(inputs)
	if err != nil {
		return nil, err
	}
	l := &loader{result: &Result{Files: t.files, tree: t}}
	for _, f := range t.files {
		if err := l.read(f); err != nil {
			return nil, err
		}
	}
	l.checkInputs()
	l.checkDuplicates()
	l.checkNames()
	l.checkGroups()
	return l.result, nil
}

// entryKey identifies a file by its directory entry: the directory and the
// name it lists. A file that several inputs reach, also through a link or
// another letter case, has one key; two hard links are two entries.
type entryKey struct {
	dir  any
	name string
}

// inventory walks the inputs. A file that several inputs reach is read once
// and belongs to the input with the longest path, compared after resolving
// links.
func inventory(inputs []Input) (*tree, error) {
	t := &tree{lists: map[string][]fs.DirEntry{}}
	byKey := map[entryKey]*File{}
	inputLen := map[*Input]int{}
	add := func(key entryKey, f *File) {
		if old, ok := byKey[key]; ok && inputLen[old.Input] >= inputLen[f.Input] {
			return
		}
		byKey[key] = f
	}
	for i := range inputs {
		in := &inputs[i]
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", in.Option(), reason(err))
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			real = abs
		}
		inputLen[in] = len(real)
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", in.Option(), reason(err))
		}
		t.areas = append(t.areas, newArea(in, abs, real, info.IsDir()))
		if !info.IsDir() {
			key, err := namedKey(real, info)
			if err != nil {
				return nil, fmt.Errorf("cannot read %s: %w", in.Option(), reason(err))
			}
			add(key, &File{Path: written(in.Path, ""), Abs: abs, Input: in, Named: true})
			continue
		}
		dirs := map[string]any{".": dirID(info, abs)}
		err = fs.WalkDir(os.DirFS(abs), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("cannot read %s: %w", written(in.Path, p), reason(err))
			}
			if p == "." {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			fileAbs := filepath.Join(abs, filepath.FromSlash(p))
			if d.IsDir() {
				info, err := d.Info()
				if err != nil {
					return fmt.Errorf("cannot read %s: %w", written(in.Path, p), reason(err))
				}
				dirs[p] = dirID(info, fileAbs)
				return nil
			}
			if !d.Type().IsRegular() { // symbolic links are not followed
				return nil
			}
			add(entryKey{dirs[path.Dir(p)], d.Name()}, &File{Path: written(in.Path, p), Abs: fileAbs, Input: in})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	t.byKey = byKey
	t.files = make([]*File, 0, len(byKey))
	for _, f := range byKey {
		t.files = append(t.files, f)
	}
	slices.SortFunc(t.files, func(a, b *File) int { return strings.Compare(a.Path, b.Path) })
	return t, nil
}

// namedKey is the entry key of a file an input names; real is its path with
// links resolved. The name is the one its directory lists, which differs
// from the one given in letter case only.
func namedKey(real string, info fs.FileInfo) (entryKey, error) {
	dir, name := filepath.Dir(real), filepath.Base(real)
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return entryKey{}, err
	}
	key := entryKey{dirID(dirInfo, dir), name}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return key, nil // a directory that can be searched but not listed
	}
	for _, e := range entries {
		if e.Name() == name {
			return key, nil
		}
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			if ei, err := e.Info(); err == nil && os.SameFile(ei, info) {
				key.name = e.Name()
				return key, nil
			}
		}
	}
	return key, nil
}

// written is the path of a file as findings show it: the path of the input,
// followed by the path below it, without a leading "./", "." segments and
// doubled "/". ".." stays.
func written(input, below string) string {
	p := filepath.ToSlash(input)
	if below != "" && below != "." {
		p += "/" + below
	}
	var segs []string
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}
	out := strings.Join(segs, "/")
	if strings.HasPrefix(p, "/") {
		out = "/" + out
	}
	if out == "" {
		return "."
	}
	return out
}

// isYAML reports whether a file below a directory is read.
func isYAML(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

type loader struct {
	result *Result
}

func (l *loader) add(f finding.Finding) {
	l.result.Findings = append(l.result.Findings, f)
}

// fileUnit is the scope unit of a finding about a file: the group of its
// bound source, or the file itself.
func fileUnit(f *File) finding.Unit {
	if f.Input.Group != "" {
		return finding.Unit{Kind: finding.UnitGroup, Key: f.Input.Group}
	}
	return finding.Unit{Kind: finding.UnitFile, Key: f.Path}
}

// Unit is the scope unit of a resource: its group, contract or platform
// identity, or the unit of its file if its identity cannot be read.
func (r *Resource) Unit() finding.Unit {
	if !r.HasID {
		return fileUnit(r.File)
	}
	switch r.ID.Kind {
	case model.KindGroup, model.KindGroupOverride:
		g, _ := r.ID.Group()
		return finding.Unit{Kind: finding.UnitGroup, Key: g}
	case model.KindContract:
		return finding.Unit{Kind: finding.UnitContract, Key: r.ID.Client + ">" + r.ID.API}
	}
	return finding.Unit{Kind: finding.UnitPlatform, Key: r.ID.String()}
}

func at(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: finding.Error,
		Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}

func fileFinding(code finding.Code, f *File, line, column int, message string) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: finding.Error,
		Position: finding.Position{File: f.Path, Line: line, Column: column},
		Message:  message,
		Units:    []finding.Unit{fileUnit(f)},
	}
}

// read reads one file of the inventory and turns its documents into
// resources. Below a directory, a YAML file is a resource file if its first
// non-empty document is a mapping with apiVersion, a data file otherwise; a
// file that is not valid YAML is left out by LOAD_YAML. Anchors, duplicate
// keys and the like count only in resource files.
func (l *loader) read(f *File) error {
	if !f.Named && !isYAML(f.Path) {
		return nil // a data file, read only when a resource names it
	}
	data, err := os.ReadFile(f.Abs)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", f.Path, reason(err))
	}
	docs, problems := source.Parse(f.Path, data)
	syntax := len(docs) == 0 && len(problems) > 0
	f.Syntax = syntax && !f.Named
	switch {
	case !f.Named && !syntax && (len(docs) == 0 || !hasAPIVersion(docs[0].Root)):
		return nil // a data file
	case f.Named && len(docs) == 0 && len(problems) == 0:
		f.Unparsable = true
		l.add(fileFinding(CodeLoadYAML, f, 1, 1, "the file holds no document"))
		return nil
	case len(problems) > 0:
		f.Unparsable = true
		for _, p := range problems {
			l.add(fileFinding(CodeLoadYAML, f, p.Line, p.Column, p.Message))
		}
		l.result.LeftOut = append(l.result.LeftOut, docs...)
		return nil
	}
	f.Resource = true
	for _, doc := range docs {
		l.result.Resources = append(l.result.Resources, newResource(f, doc))
	}
	return nil
}

func hasAPIVersion(root *source.Node) bool {
	return root.Kind == source.Mapping && root.Get("apiVersion") != nil
}

// newResource reads kind and identity of a document. A wrong apiVersion or
// an unknown kind leaves it out; the schema stage reports them.
func newResource(f *File, doc *source.Document) *Resource {
	r := &Resource{File: f, Doc: doc}
	root := doc.Root
	r.KindNode = root.Get("kind")
	kind, _ := r.KindNode.Text()
	r.Kind = model.Kind(kind)
	r.Info, r.Known = model.Lookup(kind)
	version, _ := root.Get("apiVersion").Text()
	if !r.Known || version != model.APIVersion {
		r.Left = true
	}
	if r.Known {
		r.ID, r.IDNode, r.HasID = identity(r.Kind, root)
		r.Group, r.GroupNode, r.HasGroup = group(r.Kind, root)
	}
	return r
}

// group reads the group of a Group, GroupOverride or Contract on its own, so
// that SOURCE_GROUP and GROUP_MISSING need no complete identity. A string
// states a group path, also "", which LOAD_NAME reports and which still lies
// outside every bound source and needs its Group. A contract has a group
// only if its api has the form <group-path>:<name>; otherwise REF_FORM
// reports it and SOURCE_GROUP does not (spec 001, References).
func group(kind model.Kind, root *source.Node) (string, *source.Node, bool) {
	switch kind {
	case model.KindGroup, model.KindGroupOverride:
		n := root.Get("metadata").Get(groupField(kind))
		name, ok := n.Text()
		return name, n, ok
	case model.KindContract:
		n := root.Get("spec").Get("api")
		api, ok := n.Text()
		if !ok {
			return "", nil, false
		}
		g, _, ok := model.ParseReference(api)
		return g, n, ok
	}
	return "", nil, false
}

// groupField is the metadata field that names the group of a Group or a
// GroupOverride: an override has no name of its own and refers to its group
// with metadata.group (spec 001, Inputs).
func groupField(kind model.Kind) string {
	if kind == model.KindGroupOverride {
		return "group"
	}
	return "name"
}

func identity(kind model.Kind, root *source.Node) (model.Identity, *source.Node, bool) {
	id := model.Identity{Kind: kind}
	meta := root.Get("metadata")
	switch kind {
	case model.KindContract:
		spec := root.Get("spec")
		client, ok1 := spec.Get("client").Text()
		api, ok2 := spec.Get("api").Text()
		id.Client, id.API = client, api
		return id, spec.Get("api"), ok1 && ok2
	case model.KindGroupOverride:
		groupNode := meta.Get("group")
		g, ok := groupNode.Text()
		e, oke := meta.Get("environment").Text()
		id.GroupPath, id.Environment = g, e
		return id, groupNode, ok && oke
	}
	nameNode := meta.Get("name")
	name, ok := nameNode.Text()
	id.Name = name
	if kind == model.KindPolicyDefinition {
		v, okv := meta.Get("version").Text()
		id.Version, ok = v, ok && okv
	}
	return id, nameNode, ok
}

// active are the resources that nothing has left out so far.
func (l *loader) active() []*Resource {
	var out []*Resource
	for _, r := range l.result.Resources {
		if !r.Left {
			out = append(out, r)
		}
	}
	return out
}

// checkInputs reports SOURCE_KIND and SOURCE_GROUP.
func (l *loader) checkInputs() {
	for _, r := range l.active() {
		in := r.File.Input
		if in.Platform {
			continue
		}
		if r.Info.Platform {
			r.Left = true
			l.add(at(CodeSourceKind, r.KindNode, []finding.Unit{r.Unit()},
				"%s %s is a platform resource and is read only from --platform", article(string(r.Kind)), r.Kind))
			continue
		}
		if in.Group != "" && r.HasGroup && !model.Within(r.Group, in.Group) {
			r.Left = true
			l.add(at(CodeSourceGroup, r.GroupNode, []finding.Unit{r.Unit()},
				"group %s lies outside %s", shown(r.Group), in.Option()))
		}
	}
}

func position(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}

func comparePosition(a, b finding.Position) int { return finding.ComparePosition(a, b) }

// checkDuplicates reports LOAD_DUPLICATE among the resources that are left;
// the first in sort order stays.
func (l *loader) checkDuplicates() {
	byID := map[model.Identity][]*Resource{}
	for _, r := range l.active() {
		if r.HasID {
			byID[r.ID] = append(byID[r.ID], r)
		}
	}
	for _, rs := range byID {
		slices.SortFunc(rs, func(a, b *Resource) int { return comparePosition(position(a.IDNode), position(b.IDNode)) })
		first := rs[0]
		for _, r := range rs[1:] {
			r.Left = true
			p := position(first.IDNode)
			l.add(at(CodeLoadDuplicate, r.IDNode, []finding.Unit{r.Unit(), first.Unit()},
				"%s is already defined at %s:%d:%d", r.ID, p.File, p.Line, p.Column))
		}
	}
}

const nameRule = `lower-case letters, digits and "-", at most 63 characters`

// checkNames reports LOAD_NAME on every document whose kind is known, also
// one that a wrong apiVersion, SOURCE_KIND, SOURCE_GROUP or LOAD_DUPLICATE
// leaves out.
func (l *loader) checkNames() {
	for _, r := range l.result.Resources {
		if !r.Known {
			continue
		}
		units := []finding.Unit{r.Unit()}
		meta := r.Doc.Root.Get("metadata")
		// A Contract and a GroupOverride have no name of their own; a
		// metadata.name there is SCHEMA only.
		if n := meta.Get(groupField(r.Kind)); n != nil && r.Kind != model.KindContract {
			if name, ok := n.Text(); ok {
				if r.Kind == model.KindGroup || r.Kind == model.KindGroupOverride {
					for _, seg := range strings.Split(name, "/") {
						if !model.ValidName(seg) {
							l.add(at(CodeLoadName, n, units, "metadata.%s: segment %q is not a valid name (%s)", groupField(r.Kind), seg, nameRule))
						}
					}
				} else if !model.ValidName(name) {
					l.add(at(CodeLoadName, n, units, "metadata.name: %q is not a valid name (%s)", name, nameRule))
				}
			}
		}
		if n := meta.Get("environment"); n != nil && r.Kind == model.KindGroupOverride {
			if env, ok := n.Text(); ok && !model.ValidName(env) {
				l.add(at(CodeLoadName, n, units, "metadata.environment: %q is not a valid name (%s)", env, nameRule))
			}
		}
		spec := r.Doc.Root.Get("spec")
		for _, path := range r.Info.NameKeyedMaps {
			for _, m := range nameKeyedMaps(spec, path, "") {
				for i := 0; i+1 < len(m.node.Content); i += 2 {
					k := m.node.Content[i]
					if !model.ValidName(k.Value) {
						l.add(at(CodeLoadName, k, units, "%s: key %q is not a valid name (%s)", m.path, k.Value, nameRule))
					}
				}
			}
		}
	}
}

type namedMap struct {
	node *source.Node
	path string
}

// nameKeyedMaps finds the mappings at path below n; "*" matches every key.
func nameKeyedMaps(n *source.Node, path []string, prefix string) []namedMap {
	if n == nil || n.Kind != source.Mapping {
		return nil
	}
	if len(path) == 0 {
		return []namedMap{{node: n, path: prefix}}
	}
	join := func(key string) string {
		if prefix == "" {
			return key
		}
		return prefix + "." + key
	}
	if path[0] != "*" {
		return nameKeyedMaps(n.Get(path[0]), path[1:], join(path[0]))
	}
	var out []namedMap
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, nameKeyedMaps(n.Content[i+1], path[1:], join(n.Content[i].Value))...)
	}
	return out
}

// checkGroups reports GROUP_SEGMENT, GROUP_DEPTH and GROUP_MISSING. A group
// whose path lies below a segment with "--" or below a fifth segment gets
// neither GROUP_SEGMENT nor GROUP_DEPTH.
func (l *loader) checkGroups() {
	known := map[string]bool{}
	for _, r := range l.result.Resources {
		if r.Kind == model.KindGroup && r.HasGroup {
			known[r.Group] = true
		}
	}
	for _, r := range l.active() {
		if !r.HasGroup {
			continue
		}
		units := []finding.Unit{r.Unit()}
		switch r.Kind {
		case model.KindGroup:
			segs := strings.Split(r.Group, "/")
			last := len(segs) - 1
			below := len(segs) > 5 || slices.ContainsFunc(segs[:last], func(s string) bool { return strings.Contains(s, "--") })
			if !below && strings.Contains(segs[last], "--") {
				l.add(at(CodeGroupSegment, r.GroupNode, units, `group path segment %q contains "--"`, segs[last]))
			}
			if !below && len(segs) == 5 {
				l.add(at(CodeGroupDepth, r.GroupNode, units, "the group path has more than four segments"))
			}
			if last > 0 {
				parent := strings.Join(segs[:last], "/")
				if !known[parent] {
					l.add(at(CodeGroupMissing, r.GroupNode, units, "the Group %s above %s is not among the inputs", shown(parent), shown(r.Group)))
				}
			}
		case model.KindGroupOverride:
			if !known[r.Group] {
				l.add(at(CodeGroupMissing, r.GroupNode, units, "the Group %s of this override is not among the inputs", shown(r.Group)))
			}
		}
	}
}

// shown writes a group path in a message as it is, and the empty one as "".
func shown(group string) string {
	if group == "" {
		return `""`
	}
	return group
}

// article is "an" before a kind that starts with a vowel, else "a".
func article(kind string) string {
	if kind != "" && strings.ContainsRune("AEIOU", rune(kind[0])) {
		return "an"
	}
	return "a"
}
