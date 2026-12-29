package load

import (
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the load stage (spec 001, Loading and schema; Groups).
var (
	CodeLoadYAML      = finding.Define("LOAD_YAML", finding.Error, "A file of resources is no valid YAML, uses YAML that gwr does not accept, such as anchors, or holds no document although an input or `-f` names it.")
	CodeLoadName      = finding.Define("LOAD_NAME", finding.Error, "A name breaks the rules for names, or the name of an environment ends like an immutable tag.")
	CodeLoadDuplicate = finding.Define("LOAD_DUPLICATE", finding.Error, "Two resources among the inputs have the same identity.")
	CodeSourceKind    = finding.Define("SOURCE_KIND", finding.Error, "A source holds a platform resource, which gwr accepts only from a platform input.")
	CodeSourceGroup   = finding.Define("SOURCE_GROUP", finding.Error, "A bound source holds a resource of a group that is neither the group of the source nor below it.")
	CodeGroupMissing  = finding.Define("GROUP_MISSING", finding.Error, "The group above a group, or the group of an override, has no `group.yaml` among the inputs.")
	CodeGroupSegment  = finding.Define("GROUP_SEGMENT", finding.Error, "A segment of a group path contains `--`.")
	CodeGroupDepth    = finding.Define("GROUP_DEPTH", finding.Error, "A group path has more than four segments.")
)

// File is one file of the inventory.
type File struct {
	// Path is the file as written in findings.
	Path string
	// Abs is its absolute, lexically cleaned path.
	Abs string
	// Input is the input the file belongs to, nil for an -f input.
	Input *Input
	// Named is true for a file that an input names itself, and for an -f
	// input: each of its documents is a resource.
	Named bool
	// Piped is true for an -f input. It is no file of the inventory, even
	// if an input reaches the same file (spec 001, Scope and context, -f).
	Piped bool
	// dir is the directory the paths of an -f input are resolved from: its
	// own, or the working directory for standard input.
	dir string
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
	// Kind is the value of kind; Known is true if gwr knows it.
	Kind  model.Kind
	Info  model.KindInfo
	Known bool
	// KindNode is the value of kind.
	KindNode *source.Node
	// ID is the identity, if HasID; IDNode is the value that states it:
	// metadata.name, metadata.group of a GroupOverride, metadata.gateway of a
	// GatewayOverride, or spec.api of a Contract.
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
	// Replaced is true for a document that a piped one replaces: it leaves
	// the context and keeps no finding, but still names its files for use
	// and marks credentials (spec 001, -f).
	Replaced bool
	// Takes is the loaded resource whose place a piped one takes, nil for a
	// loaded resource and for a piped one that replaces none: its paths are
	// resolved from the file of Takes, inside its input.
	Takes *Resource
	// badNames are the names and keys that are LOAD_NAME.
	badNames []*source.Node
}

// BadName reports whether a name or a key of the resource is LOAD_NAME.
func (r *Resource) BadName(n *source.Node) bool { return slices.Contains(r.badNames, n) }

// Piped reports whether the resource comes from an -f input.
func (r *Resource) Piped() bool { return r.File.Piped }

// Result is what Load read.
type Result struct {
	// Files is the inventory, sorted by path.
	Files []*File
	// Piped are the -f inputs in the order given, each written once.
	Piped []*File
	// Resources are all documents of resource files and -f inputs, sorted by
	// file and position; documents of an -f input that is also a file of the
	// inventory follow those of the inventory's file.
	Resources []*Resource
	// Findings of the load stage.
	Findings []finding.Finding
	// LeftOut are the documents of the files and -f inputs that LOAD_YAML
	// leaves out for a problem other than syntax, such as an anchor, in file
	// order. They are no resources; masking and the Files stage walk them as
	// written.
	LeftOut []LeftDoc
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

// LeftDoc is a document of a file that LOAD_YAML leaves out.
type LeftDoc struct {
	File *File
	Doc  *source.Document
}

// Load reads the inputs. An error means they cannot be read at all, which is
// exit code 2; problems in the configuration are findings.
func Load(inputs []Input) (*Result, error) { return LoadWith(inputs, nil, nil) }

// LoadWith reads the inputs and then the -f inputs, piped, in the order
// given: a path, or "-" for stdin (spec 001, Exit codes). A piped document
// replaces the document with its identity (spec 001, -f).
func LoadWith(inputs []Input, piped []string, stdin io.Reader) (*Result, error) {
	return loadWith(inputs, piped, stdin, false)
}

// LoadPlatform reads the files that belong to a --platform input and no
// others. A --source input still takes the files it reaches with a longer
// path (spec 001, Overlapping inputs), but nothing in it is read or listed.
func LoadPlatform(inputs []Input) (*Result, error) { return loadWith(inputs, nil, nil, true) }

func loadWith(inputs []Input, piped []string, stdin io.Reader, platform bool) (*Result, error) {
	if err := Check(inputs); err != nil {
		return nil, err
	}
	t, err := inventory(inputs, platform)
	if err != nil {
		return nil, err
	}
	l := &loader{result: &Result{Files: t.files, tree: t}}
	for _, f := range t.files {
		if err := l.read(f); err != nil {
			return nil, err
		}
	}
	loaded := len(l.result.Resources)
	if err := l.readPiped(piped, stdin); err != nil {
		return nil, err
	}
	pipedResources := l.result.Resources[loaded:]
	l.result.Resources = l.result.Resources[:loaded:loaded]
	l.checkInputs()
	l.checkDuplicates()
	l.replace(pipedResources)
	l.result.Resources = append(l.result.Resources, pipedResources...)
	slices.SortStableFunc(l.result.Resources, func(a, b *Resource) int { return strings.Compare(a.File.Path, b.File.Path) })
	l.checkNames()
	l.checkGroups()
	l.result.Findings = l.findings()
	return l.result, nil
}

// readPiped reads the -f inputs. Values written the same are one input, read
// once at the place of the first (spec 001, Findings).
func (l *loader) readPiped(piped []string, stdin io.Reader) error {
	seen := map[string]bool{}
	for _, v := range piped {
		f := &File{Named: true, Piped: true}
		if v == "-" {
			f.Path = "<stdin>"
		} else {
			f.Path = finding.Path(v, "")
		}
		// Values written the same are one input. Cleaning removes a
		// leading ./, . segments and doubled /, but not a trailing /,
		// which names no file (spec 001, Findings).
		key := f.Path
		if v != "-" && strings.HasSuffix(filepath.ToSlash(v), "/") {
			key += "/"
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		var data []byte
		var err error
		if v == "-" {
			if f.dir, err = os.Getwd(); err == nil && stdin != nil {
				data, err = io.ReadAll(stdin)
			}
		} else if f.Abs, err = filepath.Abs(v); err == nil {
			f.dir = filepath.Dir(f.Abs)
			data, err = os.ReadFile(v)
		}
		if err != nil {
			return fmt.Errorf("cannot read -f %s: %w", v, reason(err))
		}
		l.result.Piped = append(l.result.Piped, f)
		l.parse(f, data)
	}
	return nil
}

// replace lets each piped document of a known kind whose identity can be
// read replace the document with its identity: an earlier piped one, else
// the loaded copy that nothing leaves out, else the first loaded copy in
// sort order, also when the piped one is left out itself (spec 001, -f).
// A file that LOAD_YAML leaves out states no identity, so its documents are
// never replaced.
func (l *loader) replace(piped []*Resource) {
	loaded := map[model.Identity][]*Resource{}
	for _, r := range l.result.Resources {
		if r.Known && r.HasID {
			loaded[r.ID] = append(loaded[r.ID], r)
		}
	}
	latest := map[model.Identity]*Resource{}
	for _, r := range piped {
		if !r.Known || !r.HasID {
			continue
		}
		if prev, ok := latest[r.ID]; ok {
			prev.Replaced, r.Takes = true, prev.Takes
		} else if copies := loaded[r.ID]; len(copies) > 0 {
			holder := copies[0]
			for _, c := range copies {
				if !c.Left {
					holder = c
					break
				}
			}
			holder.Replaced, r.Takes = true, holder
		}
		latest[r.ID] = r
	}
}

// findings returns the findings of the load stage without those of the
// documents that a piped one replaces (spec 001, -f).
func (l *loader) findings() []finding.Finding {
	out := make([]finding.Finding, 0, len(l.found))
	for _, x := range l.found {
		if x.of != nil && x.of.Replaced {
			continue
		}
		if x.otherOf != nil && x.otherOf.Replaced {
			x.Other = nil
		}
		out = append(out, x.Finding)
	}
	return out
}

// GroupNames holds the path of every Group whose name can be read, also of
// one that the load stage leaves out, replaces or pipes; a file that
// LOAD_YAML leaves out states none (spec 001, Scope and context, --group).
func (r *Result) GroupNames() map[string]bool {
	out := map[string]bool{}
	for _, res := range r.Resources {
		if res.Kind == model.KindGroup && res.Known && res.HasGroup {
			out[res.Group] = true
		}
	}
	return out
}

// EnvironmentNames holds the name of every Environment whose name can be
// read, also of one that the load stage leaves out, replaces or pipes; a
// file that LOAD_YAML leaves out states none (spec 001, --env).
func (r *Result) EnvironmentNames() map[string]bool {
	out := map[string]bool{}
	for _, res := range r.Resources {
		if res.Kind == model.KindEnvironment && res.Known && res.HasID {
			out[res.ID.Name] = true
		}
	}
	return out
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
// links. With platform, a source is not walked, and neither its directory
// below another input nor the file it names is part of the inventory.
func inventory(inputs []Input, platform bool) (*tree, error) {
	t := &tree{lists: map[string][]fs.DirEntry{}}
	sources := map[any]bool{} // the directories of the sources that are not walked
	if platform {
		for _, in := range inputs {
			if in.Platform {
				continue
			}
			abs, err := filepath.Abs(in.Path)
			if err != nil {
				return nil, fmt.Errorf("cannot read %s: %w", in.Option(), reason(err))
			}
			if info, err := os.Stat(abs); err == nil && info.IsDir() {
				sources[dirID(info, abs)] = true
			}
		}
	}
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
			t.areas[len(t.areas)-1].named = key
			add(key, &File{Path: finding.Path(in.Path, ""), Abs: abs, Input: in, Named: true})
			continue
		}
		if platform && !in.Platform {
			continue
		}
		dirs := map[string]any{".": dirID(info, abs)}
		err = fs.WalkDir(os.DirFS(abs), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("cannot read %s: %w", finding.Path(in.Path, p), reason(err))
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
					return fmt.Errorf("cannot read %s: %w", finding.Path(in.Path, p), reason(err))
				}
				dirs[p] = dirID(info, fileAbs)
				if sources[dirs[p]] {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() { // symbolic links are not followed
				return nil
			}
			add(entryKey{dirs[path.Dir(p)], d.Name()}, &File{Path: finding.Path(in.Path, p), Abs: fileAbs, Input: in})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if platform {
		maps.DeleteFunc(byKey, func(_ entryKey, f *File) bool { return !f.Input.Platform })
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

// isYAML reports whether a file below a directory is read.
func isYAML(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

type loader struct {
	result *Result
	// found are the findings so far, each with the resource it belongs to,
	// if any, so that those of a replaced document can be dropped.
	found []ownFinding
}

// ownFinding is a finding with the resource it belongs to, and the one its
// other side belongs to, so that a piped document's replacement can drop
// them (spec 001, Scope and context, Combining).
type ownFinding struct {
	finding.Finding
	of, otherOf *Resource
}

// add records a finding about a file.
func (l *loader) add(f finding.Finding) { l.found = append(l.found, ownFinding{Finding: f}) }

// addOf records a finding about a resource.
func (l *loader) addOf(r *Resource, f finding.Finding) {
	l.found = append(l.found, ownFinding{Finding: f, of: r})
}

// fileUnit is the scope unit of a finding about a file as a whole; --group
// selects it by the group of the bound source that holds it, if any (spec
// 001, Scope and context, Reporting).
func fileUnit(f *File) finding.Unit {
	u := finding.Unit{Kind: finding.UnitFile, Key: f.Path, Piped: f.Piped}
	if f.Input != nil && f.Input.Group != "" {
		u.Group, u.Grouped = f.Input.Group, true
	}
	return u
}

// Unit is the scope unit of a resource: its group, with the environment of
// a GroupOverride; its contract, grouped by the group in its api or else by
// its bound source; its platform identity, with the name of an Environment
// or the environment of a GatewayOverride, if it names one; or the unit of
// its file if its identity cannot be read.
func (r *Resource) Unit() finding.Unit {
	if !r.HasID {
		return fileUnit(r.File)
	}
	switch r.ID.Kind {
	case model.KindGroup:
		g, _ := r.ID.Group()
		return finding.Unit{Kind: finding.UnitGroup, Key: g, Group: g, Grouped: true}
	case model.KindGroupOverride:
		g, _ := r.ID.Group()
		return finding.Unit{Kind: finding.UnitGroup, Key: g, Group: g, Grouped: true, Env: r.ID.Environment, HasEnv: true}
	case model.KindContract:
		u := finding.Unit{Kind: finding.UnitContract, Key: r.ID.Client + ">" + r.ID.API}
		if g, _, ok := model.ParseReference(r.ID.API); ok {
			u.Group, u.Grouped = g, true
		} else if in := r.File.Input; in != nil && in.Group != "" {
			u.Group, u.Grouped = in.Group, true
		}
		return u
	case model.KindEnvironment:
		return finding.Unit{Kind: finding.UnitPlatform, Key: r.ID.String(), Env: r.ID.Name, HasEnv: true}
	case model.KindGatewayOverride:
		return finding.Unit{Kind: finding.UnitPlatform, Key: r.ID.String(), Env: r.ID.Environment, HasEnv: r.ID.HasEnvironment}
	}
	return finding.Unit{Kind: finding.UnitPlatform, Key: r.ID.String()}
}

func at(code finding.Code, n *source.Node, units []finding.Unit, format string, args ...any) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: code.Severity(),
		Position: finding.Position{File: n.File, Line: n.Line, Column: n.Column},
		Message:  fmt.Sprintf(format, args...),
		Units:    units,
	}
}

func fileFinding(code finding.Code, f *File, line, column int, message string) finding.Finding {
	return finding.Finding{
		Code:     code,
		Severity: code.Severity(),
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
	l.parse(f, data)
	return nil
}

// parse turns the content of a file into resources, or leaves it out.
func (l *loader) parse(f *File, data []byte) {
	docs, problems := source.Parse(f.Path, data)
	syntax := len(docs) == 0 && len(problems) > 0
	f.Syntax = syntax && !f.Named
	switch {
	case !f.Named && !syntax && (len(docs) == 0 || !hasAPIVersion(docs[0].Root)):
		return // a data file
	case f.Named && len(docs) == 0 && len(problems) == 0:
		f.Unparsable = true
		l.add(fileFinding(CodeLoadYAML, f, 1, 1, "the file holds no document"))
		return
	case len(problems) > 0:
		f.Unparsable = true
		for _, p := range problems {
			l.add(fileFinding(CodeLoadYAML, f, p.Line, p.Column, p.Message))
		}
		for _, d := range docs {
			l.result.LeftOut = append(l.result.LeftOut, LeftDoc{f, d})
		}
		return
	}
	f.Resource = true
	for _, doc := range docs {
		l.result.Resources = append(l.result.Resources, newResource(f, doc))
	}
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
	case model.KindGatewayOverride:
		// a missing environment or bundle is a value of its own, but one of
		// them is needed (spec 011)
		gatewayNode := meta.Get("gateway")
		var ok bool
		id.Gateway, ok = gatewayNode.Text()
		if n := meta.Get("environment"); n != nil {
			var okEnv bool
			id.Environment, okEnv = n.Text()
			id.HasEnvironment, ok = true, ok && okEnv
		}
		if n := meta.Get("bundle"); n != nil {
			var okBundle bool
			id.Bundle, okBundle = n.Text()
			id.HasBundle, ok = true, ok && okBundle
		}
		return id, gatewayNode, ok && (id.HasEnvironment || id.HasBundle)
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

// active are the resources that nothing has left out or replaced so far.
func (l *loader) active() []*Resource {
	var out []*Resource
	for _, r := range l.result.Resources {
		if !r.Left && !r.Replaced {
			out = append(out, r)
		}
	}
	return out
}

// checkInputs reports SOURCE_KIND and SOURCE_GROUP, which do not apply to
// an -f input (spec 001, -f).
func (l *loader) checkInputs() {
	for _, r := range l.active() {
		in := r.File.Input
		if in == nil || in.Platform {
			continue
		}
		if r.Info.Platform {
			r.Left = true
			l.addOf(r, at(CodeSourceKind, r.KindNode, []finding.Unit{r.Unit()},
				"%s %s is a platform resource and is read only from --platform", article(string(r.Kind)), r.Kind))
			continue
		}
		if in.Group != "" && r.HasGroup && !model.Within(r.Group, in.Group) {
			r.Left = true
			l.addOf(r, at(CodeSourceGroup, r.GroupNode, []finding.Unit{r.Unit()},
				"group %s lies outside %s", shown(r.Group), in.Option()))
		}
	}
}

func position(n *source.Node) finding.Position {
	return finding.Position{File: n.File, Line: n.Line, Column: n.Column}
}

func comparePosition(a, b finding.Position) int { return finding.ComparePosition(a, b) }

// checkDuplicates reports LOAD_DUPLICATE among the loaded resources that are
// left; the first in sort order stays. A piped document replaces one with
// its identity instead (spec 001, -f).
func (l *loader) checkDuplicates() {
	byID := map[model.Identity][]*Resource{}
	for _, r := range l.active() {
		if r.HasID && !r.Piped() {
			byID[r.ID] = append(byID[r.ID], r)
		}
	}
	for _, rs := range byID {
		slices.SortFunc(rs, func(a, b *Resource) int { return comparePosition(position(a.IDNode), position(b.IDNode)) })
		first := rs[0]
		for _, r := range rs[1:] {
			r.Left = true
			p, q := position(first.IDNode), position(r.IDNode)
			f := at(CodeLoadDuplicate, r.IDNode, []finding.Unit{r.Unit()},
				"%s is already defined at %s:%d:%d", r.ID, p.File, p.Line, p.Column)
			other := at(CodeLoadDuplicate, first.IDNode, []finding.Unit{first.Unit()},
				"%s is defined again at %s:%d:%d", r.ID, q.File, q.Line, q.Column)
			f.Other = &other
			l.found = append(l.found, ownFinding{Finding: f, of: r, otherOf: first})
		}
	}
}

const nameRule = `lower-case letters, digits and "-", at most 63 characters`

// checkNames reports LOAD_NAME on every document whose kind is known, also
// one that a wrong apiVersion, SOURCE_KIND, SOURCE_GROUP or LOAD_DUPLICATE
// leaves out, but not on one that a piped document replaces.
func (l *loader) checkNames() {
	for _, r := range l.result.Resources {
		if !r.Known || r.Replaced {
			continue
		}
		units := []finding.Unit{r.Unit()}
		add := func(n *source.Node, format string, args ...any) {
			l.addOf(r, at(CodeLoadName, n, units, format, args...))
			r.badNames = append(r.badNames, n)
		}
		meta := r.Doc.Root.Get("metadata")
		// A Contract, a GroupOverride and a GatewayOverride have no name of
		// their own; a metadata.name there is SCHEMA only.
		if n := meta.Get(groupField(r.Kind)); n != nil && r.Kind != model.KindContract && r.Kind != model.KindGatewayOverride {
			if name, ok := n.Text(); ok {
				if r.Kind == model.KindGroup || r.Kind == model.KindGroupOverride {
					for _, seg := range strings.Split(name, "/") {
						if !model.ValidName(seg) {
							add(n, "metadata.%s: segment %q is not a valid name (%s)", groupField(r.Kind), seg, nameRule)
						}
					}
				} else if !model.ValidName(name) {
					add(n, "metadata.name: %q is not a valid name (%s)", name, nameRule)
				} else if r.Kind == model.KindEnvironment && bundle.LikeTag(name) {
					add(n, `metadata.name: %q ends like an immutable tag, with "-" and 12 characters 0-9 and a-f`, name)
				}
			}
		}
		var refers []string // the names of other resources in metadata
		switch r.Kind {
		case model.KindGroupOverride:
			refers = []string{"environment"}
		case model.KindGatewayOverride:
			refers = []string{"gateway", "environment", "bundle"}
		}
		for _, field := range refers {
			n := meta.Get(field)
			if name, ok := n.Text(); ok && !model.ValidName(name) {
				add(n, "metadata.%s: %q is not a valid name (%s)", field, name, nameRule)
			}
		}
		spec := r.Doc.Root.Get("spec")
		for _, path := range r.Info.NameKeyedMaps {
			for _, m := range nameKeyedMaps(spec, path, "") {
				for i := 0; i+1 < len(m.node.Content); i += 2 {
					k := m.node.Content[i]
					if !model.ValidName(k.Value) {
						add(k, "%s: key %q is not a valid name (%s)", m.path, k.Value, nameRule)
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
// neither GROUP_SEGMENT nor GROUP_DEPTH. A piped Group counts as among the
// inputs.
func (l *loader) checkGroups() {
	known := l.result.GroupNames()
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
				l.addOf(r, at(CodeGroupSegment, r.GroupNode, units, `group path segment %q contains "--"`, segs[last]))
			}
			if !below && len(segs) == 5 {
				l.addOf(r, at(CodeGroupDepth, r.GroupNode, units, "the group path has more than four segments"))
			}
			if last > 0 {
				parent := strings.Join(segs[:last], "/")
				if !known[parent] {
					l.addOf(r, at(CodeGroupMissing, r.GroupNode, units, "the Group %s above %s is not among the inputs", shown(parent), shown(r.Group)))
				}
			}
		case model.KindGroupOverride:
			if !known[r.Group] {
				l.addOf(r, at(CodeGroupMissing, r.GroupNode, units, "the Group %s of this override is not among the inputs", shown(r.Group)))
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
