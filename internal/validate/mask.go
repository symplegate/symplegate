package validate

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/load"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// The keys of a map below a property marked x-type: credential count as
// part of its value, which never appears in any output (spec 001, Messages
// and secrets): a message names them <key> in a path. The properties are
// found in every document as written, also in the parts that a SCHEMA
// finding leaves out of the merge and the checks, and in a document whose
// identity cannot be read, because those findings are where such a key
// would appear. The configSchema is read as written too, from every
// definition of the name a ref names, whatever its version and also if the
// load stage leaves it out, so that neither an invalid configSchema nor a
// definition that cannot be resolved switches masking off. A plan's
// rateLimit and a contract's overrides are masked the same way with every
// gwr-rate-limit definition.

// maskedPath is the path of a node as messages write it, and the same path
// with the keys below the credential property written <key>.
type maskedPath struct{ path, masked string }

// masks returns the masked paths of the nodes strictly below a credential
// property, by position. A block map shares its position with its first
// key, so a position can hold several paths.
func masks(b *index.Built) map[finding.Position][]maskedPath {
	out := map[finding.Position][]maskedPath{}
	credentialPlaces(b, func(n *source.Node, path string) { below(out, n, path, path) })
	return out
}

// credentialPlaces calls visit for every place that masking treats as a
// credential, with its path for messages: the node at each credential
// location of the config of every entry, the rateLimit of every plan and the
// overrides of every contract, and of the default, const, enum and examples
// values of a marked property in every definition, in every document that
// walkDocs returns. The Files stage takes the same places, so that a value
// masking hides is never a path (spec 001, Files, Credentials before
// files).
func credentialPlaces(b *index.Built, visit func(n *source.Node, path string)) {
	w := &entryWalk{
		config: func(n *source.Node, path string, schemas []any) {
			v, _ := n.Plain()
			for _, cs := range schemas {
				for _, loc := range schema.Credentials(cs, v) {
					if at, p, ok := locate(n, path, loc); ok {
						visit(at, p)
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
			for _, loc := range schema.CredentialValues(v) {
				if n, p, ok := locate(cs, "interface.configSchema", loc); ok {
					visit(n, p)
				}
			}
		},
	}
	w.run(walkDocs(b))
}

// walkDocs returns every parsed document of a known kind, also one that the
// load stage leaves out: the documents in which masking finds credentials
// and the Files stage finds the files that are named (spec 001, Messages
// and secrets; Files, Which documents name files). The refs of an override
// that LOAD_YAML leaves out count for the entries of its group.
func walkDocs(b *index.Built) []walkDoc {
	var out []walkDoc
	for _, d := range append(resourceDocs(b), leftOutDocs(b)...) {
		if _, known := model.Lookup(string(d.kind)); known {
			out = append(out, d)
		}
	}
	return out
}

// walkDoc is a document as entryWalk reads it: its kind and, for a Group
// or a GroupOverride, its group path, and where the paths it names are
// resolved from.
type walkDoc struct {
	kind   model.Kind
	root   *source.Node
	group  groupOf
	origin load.Origin
	// res is the resource of the document, nil for one in a file that
	// LOAD_YAML leaves out; file is its file.
	res  *load.Resource
	file *load.File
}

// resourceDocs returns the documents of the resource files, also those the
// load stage leaves out. The group path is read on its own, so that an
// override whose environment cannot be read counts too, and it may be "".
func resourceDocs(b *index.Built) []walkDoc {
	var out []walkDoc
	for _, r := range b.Loaded.Resources {
		if r.Doc != nil && r.Doc.Root != nil {
			out = append(out, walkDoc{r.Kind, r.Doc.Root, groupOf{r.Group, r.HasGroup}, r.Origin(), r, r.File})
		}
	}
	return out
}

// leftOutDocs returns the documents of the files that LOAD_YAML leaves out
// for a problem other than syntax, with the group path read from metadata.
func leftOutDocs(b *index.Built) []walkDoc {
	var out []walkDoc
	for _, ld := range b.Loaded.LeftOut {
		doc := ld.Doc
		k := kindOf(doc.Root)
		d := walkDoc{kind: k, root: doc.Root, origin: ld.File.Origin(), file: ld.File}
		switch k {
		case model.KindGroup:
			d.group.path, d.group.ok = doc.Root.Get("metadata").Get("name").Text()
		case model.KindGroupOverride:
			d.group.path, d.group.ok = doc.Root.Get("metadata").Get("group").Text()
		}
		out = append(out, d)
	}
	return out
}

// kindOf returns the kind a document states, "" if none.
func kindOf(root *source.Node) model.Kind {
	if k := root.Get("kind").Resolved(); k != nil && k.Kind == source.Scalar {
		return model.Kind(k.Value)
	}
	return ""
}

// entryWalk walks documents as written (spec 001, Messages and secrets) and
// calls config for the config of every policy entry, the rateLimit of every
// plan and the overrides of every contract, with the configSchema of every
// definition that may apply to it, and definition for the spec of every
// definition. An override may give an entry of its group another ref, so an
// entry's config gets the definitions of every ref it has at its place in
// the group's documents.
type entryWalk struct {
	config     func(n *source.Node, path string, schemas []any)
	definition func(spec *source.Node)
	// collect is true in the first pass, which only records the refs of
	// group entries by group and path, and the configSchemas of the
	// definitions by name.
	collect bool
	refs    map[string][]string
	schemas map[string][]any
	// cur is the document the second pass is in, for the visitors.
	cur walkDoc
}

// run walks docs in two passes: the first records the refs of every entry
// and the configSchemas of every definition, the second calls the visitors.
func (w *entryWalk) run(docs []walkDoc) {
	w.refs, w.schemas = map[string][]string{}, map[string][]any{}
	for _, collect := range []bool{true, false} {
		w.collect = collect
		for _, d := range docs {
			spec := d.root.Get("spec")
			if spec == nil || spec.Kind != source.Mapping {
				continue
			}
			w.cur = d
			switch d.kind {
			case model.KindGroup, model.KindGroupOverride:
				w.group(spec, d.group)
			case model.KindPolicy:
				w.entry(spec, "", groupOf{})
			case model.KindPolicyBinding:
				w.entries(spec.Get("require"), "require", groupOf{})
			case model.KindExemption:
				w.entry(spec.Get("replacement"), "replacement", groupOf{})
			case model.KindContract:
				w.rateLimit(spec.Get("overrides"), "overrides")
			case model.KindPolicyDefinition:
				if collect {
					w.addDefinition(d.root.Get("metadata").Get("name"), spec)
				} else {
					w.definition(spec)
				}
			}
		}
	}
}

// maskIndex holds the masked paths of each document and of each node.
type maskIndex struct {
	// starts are where the documents of each file start, in order.
	starts map[string][]finding.Position
	// docs holds the masked paths of each document by its start, the
	// longest first. A path that names two nodes of the document, because a
	// key holds a dot, keeps the masked form that shows fewer characters.
	docs map[finding.Position][]maskedPath
	// recorded holds the paths of each document.
	recorded map[finding.Position]map[string]bool
	// at holds the masked paths of the nodes at a position, the longest
	// first.
	at map[finding.Position][]maskedPath
}

// indexMasks collects the masked paths by document and by position. A
// message names fields by their path in a document, so a path below a
// credential in one document of a file is not one in the others.
func indexMasks(b *index.Built, masks map[finding.Position][]maskedPath) maskIndex {
	idx := maskIndex{
		starts:   map[string][]finding.Position{},
		docs:     map[finding.Position][]maskedPath{},
		recorded: map[finding.Position]map[string]bool{},
		at:       map[finding.Position][]maskedPath{},
	}
	for _, r := range b.Loaded.Resources {
		if r.Doc != nil && r.Doc.Root != nil {
			p := finding.Position{File: r.Doc.Root.File, Line: r.Doc.Line, Column: r.Doc.Column}
			idx.starts[p.File] = append(idx.starts[p.File], p)
		}
	}
	for file, s := range idx.starts {
		slices.SortFunc(s, finding.ComparePosition)
		idx.starts[file] = slices.Compact(s)
	}
	byDoc := map[finding.Position]map[string]string{}
	for p, ms := range masks {
		d, ok := idx.doc(p)
		if !ok {
			continue // a node of a file that LOAD_YAML leaves out: no message names a path there
		}
		if byDoc[d] == nil {
			byDoc[d] = map[string]string{}
		}
		for _, m := range ms {
			if old, ok := byDoc[d][m.path]; !ok || hidesMore(m.masked, old) {
				byDoc[d][m.path] = m.masked
			}
		}
		idx.at[p] = slices.SortedFunc(slices.Values(ms), longestFirst)
	}
	for d, paths := range byDoc {
		idx.recorded[d] = map[string]bool{}
		for p, m := range paths {
			idx.docs[d] = append(idx.docs[d], maskedPath{p, m})
			idx.recorded[d][p] = true
		}
		slices.SortFunc(idx.docs[d], longestFirst)
	}
	return idx
}

// doc returns the start of the document that holds p: the last start at or
// before it.
func (idx maskIndex) doc(p finding.Position) (finding.Position, bool) {
	s := idx.starts[p.File]
	i, found := slices.BinarySearchFunc(s, p, finding.ComparePosition)
	switch {
	case found:
		return s[i], true
	case i == 0:
		return finding.Position{}, false
	}
	return s[i-1], true
}

// hidesMore reports whether the masked form a starts to mask its path before
// b does, since everything after that start is masked, or at the same place
// and shows fewer characters, or as many and sorts first.
func hidesMore(a, b string) bool {
	start := func(m string) int {
		if i := strings.Index(m, "<key>"); i >= 0 {
			return i
		}
		return len(m)
	}
	shown := func(m string) int { return len(m) - len("<key>")*strings.Count(m, "<key>") }
	return cmp.Or(cmp.Compare(start(a), start(b)), cmp.Compare(shown(a), shown(b)), strings.Compare(a, b)) < 0
}

func longestFirst(a, b maskedPath) int {
	if c := cmp.Or(cmp.Compare(len(b.path), len(a.path)), strings.Compare(a.path, b.path)); c != 0 {
		return c
	}
	switch {
	case a.masked == b.masked:
		return 0
	case hidesMore(a.masked, b.masked):
		return -1
	}
	return 1
}

// mask rewrites the paths below a credential property in the message of a
// finding: every path recorded in its document that stands at the start of
// the message or after a space and ends where the path does, the longest
// first. A path at the start of the message that names the node the finding
// is at takes that node's masked form. A message can name such a path beside
// its own, as the other of two equal items does, or start with the path of
// the map that holds the field it is reported at. A key that a message
// quotes as "<map>: key "<key>"" is written <key> if it is below a
// credential property.
func mask(f finding.Finding, idx maskIndex) finding.Finding {
	d, ok := idx.doc(f.Position)
	paths := idx.docs[d]
	if !ok || len(paths) == 0 {
		return f
	}
	msg := maskKeys(maskFields(f.Message, idx.recorded[d]), idx.recorded[d])
	own := idx.at[f.Position]
	var b strings.Builder
	for i := 0; i < len(msg); {
		if i == 0 || msg[i-1] == ' ' {
			m, ok := longestAt(msg[i:], paths)
			if o, isOwn := longestAt(msg, own); i == 0 && isOwn && (!ok || len(o.path) >= len(m.path)) {
				m, ok = o, true
			}
			if ok {
				b.WriteString(m.masked)
				i += len(m.path)
				continue
			}
		}
		b.WriteByte(msg[i])
		i++
	}
	f.Message = b.String()
	return f
}

// maskKeys writes <key> for every key that msg quotes after ": key " whose
// path, the text before it joined with the key, is recorded. Every
// occurrence is tried, since a key of the map's path or the quoted key
// itself can hold ": key ".
func maskKeys(msg string, recorded map[string]bool) string {
	const marker = ": key "
	// The quoted spans of every occurrence whose path is recorded, in order
	// of their start. A span that the path of the map holds can reach into
	// the quote of the real key, so overlapping spans are written as one.
	var spans [][2]int
	for i := 0; ; {
		j := strings.Index(msg[i:], marker)
		if j < 0 {
			break
		}
		j += i
		at := j + len(marker)
		if q, err := strconv.QuotedPrefix(msg[at:]); err == nil {
			if k, err := strconv.Unquote(q); err == nil && recorded[join(msg[:j], k)] {
				spans = append(spans, [2]int{at, at + len(q)})
			}
		}
		i = j + 1
	}
	var b strings.Builder
	done := 0
	for n := 0; n < len(spans); {
		from, to := spans[n][0], spans[n][1]
		for n++; n < len(spans) && spans[n][0] < to; n++ {
			to = max(to, spans[n][1])
		}
		b.WriteString(msg[done:from])
		b.WriteString("<key>")
		done = to
	}
	b.WriteString(msg[done:])
	return b.String()
}

// maskFields writes <key> for the field that msg names at its end after
// " is required with " or " is required with this ", the present field of a
// dependentRequired or the field an if tests, if the path of the map, the
// text before a ": " in front of it, joined with the field is recorded.
func maskFields(msg string, recorded map[string]bool) string {
	const marker = " is required with "
	for i := 0; ; {
		j := strings.Index(msg[i:], marker)
		if j < 0 {
			return msg
		}
		j += i
		at := j + len(marker)
		for _, from := range []int{at, at + len("this ")} {
			if from != at && !strings.HasPrefix(msg[at:], "this ") {
				continue
			}
			for k := 0; ; {
				c := strings.Index(msg[k:j], ": ")
				if c < 0 {
					break
				}
				c += k
				if recorded[join(msg[:c], msg[from:])] {
					return msg[:from] + "<key>"
				}
				k = c + 1
			}
		}
		i = j + 1
	}
}

// longestAt returns the longest of the paths that s starts with, followed
// by its end or by a character that ends a path in a message.
func longestAt(s string, paths []maskedPath) (maskedPath, bool) {
	for _, m := range paths {
		rest, ok := strings.CutPrefix(s, m.path)
		if ok && (rest == "" || strings.ContainsAny(rest[:1], ":.[ ,)")) {
			return m, true
		}
	}
	return maskedPath{}, false
}

// groupOf is the group of the document an entry is in, if it is a Group or a
// GroupOverride whose group path can be read.
type groupOf struct {
	path string
	ok   bool
}

// group walks the entries of a Group or a GroupOverride.
func (w *entryWalk) group(spec *source.Node, path groupOf) {
	each(spec.Get("apis"), func(name string, api *source.Node) {
		p := "apis." + name
		w.entries(api.Get("policies"), p+".policies", path)
		each(api.Get("plans"), func(plan string, n *source.Node) {
			w.rateLimit(n.Get("rateLimit"), p+".plans."+plan+".rateLimit")
		})
		if routes := api.Get("routes"); routes != nil && routes.Kind == source.Sequence {
			for i, r := range routes.Content {
				w.entries(r.Get("policies"), p+".routes["+strconv.Itoa(i)+"].policies", path)
			}
		}
	})
	each(spec.Get("policies"), func(name string, e *source.Node) {
		w.entry(e, "policies."+name, path)
	})
	each(spec.Get("policyBindings"), func(name string, b *source.Node) {
		w.entries(b.Get("require"), "policyBindings."+name+".require", path)
	})
	each(spec.Get("exemptions"), func(name string, e *source.Node) {
		w.entry(e.Get("replacement"), "exemptions."+name+".replacement", path)
	})
}

// each calls f for every entry of a map node whose value is a map.
func each(n *source.Node, f func(string, *source.Node)) {
	if n == nil || n.Kind != source.Mapping {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i+1].Kind == source.Mapping {
			f(n.Content[i].Resolved().Value, n.Content[i+1])
		}
	}
}

// entries walks a list of entries.
func (w *entryWalk) entries(n *source.Node, path string, group groupOf) {
	if n == nil || n.Kind != source.Sequence {
		return
	}
	for i, e := range n.Content {
		w.entry(e, path+"["+strconv.Itoa(i)+"]", group)
	}
}

// entry records the ref of an entry, or visits its config with the
// definitions of the names of its refs.
func (w *entryWalk) entry(e *source.Node, path string, group groupOf) {
	if e == nil || e.Kind != source.Mapping {
		return
	}
	var refs []string
	if n := e.Get("ref").Resolved(); n != nil && n.Kind == source.Scalar {
		refs = append(refs, n.Value)
	}
	key := group.path + "\x00" + path
	if w.collect {
		if group.ok {
			w.refs[key] = append(w.refs[key], refs...)
		}
		return
	}
	config := e.Get("config")
	if config == nil {
		return
	}
	if group.ok {
		refs = append(refs, w.refs[key]...)
	}
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, refName(ref))
	}
	slices.Sort(names)
	var schemas []any
	for _, name := range slices.Compact(names) {
		schemas = append(schemas, w.schemas[name]...)
	}
	w.config(config, join(path, "config"), schemas)
}

// rateLimit visits a plan's rateLimit or a contract's overrides, which are
// checked against gwr-rate-limit.
func (w *entryWalk) rateLimit(n *source.Node, path string) {
	if n != nil && !w.collect {
		w.config(n, path, w.schemas[rateLimitName])
	}
}

// refName returns the definition name a reference names: without a
// <group-path>: prefix, which is REF_CROSS_GROUP, and without its version,
// also if the reference is malformed.
func refName(ref string) string {
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		ref = ref[i+1:]
	}
	name, _, _ := strings.Cut(ref, "@")
	return name
}

// addDefinition records the configSchema of a definition, as written, by
// the name its metadata.name states.
func (w *entryWalk) addDefinition(name, spec *source.Node) {
	cs := spec.Get("interface").Get("configSchema")
	name = name.Resolved()
	if name == nil || name.Kind != source.Scalar || cs == nil {
		return
	}
	v, _ := cs.Plain()
	w.schemas[name.Value] = append(w.schemas[name.Value], v)
}

// locate returns the node at loc below n and its path in messages.
func locate(n *source.Node, path string, loc []string) (*source.Node, string, bool) {
	for _, token := range loc {
		if n.Kind == source.Sequence {
			path += "[" + token + "]"
		} else {
			path = join(path, token)
		}
		var ok bool
		if _, n, ok = n.At([]string{token}); !ok {
			return nil, "", false
		}
	}
	return n, path, true
}

// below records the masked paths of the nodes below n.
func below(out map[finding.Position][]maskedPath, n *source.Node, path, masked string) {
	add := func(n *source.Node, p, m string) {
		out[pos(n)] = append(out[pos(n)], maskedPath{p, m})
	}
	switch n.Kind {
	case source.Mapping:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			p, m := join(path, k.Value), masked+".<key>"
			add(k, p, m)
			add(v, p, m)
			below(out, v, p, m)
		}
	case source.Sequence:
		for i, item := range n.Content {
			p, m := path+"["+strconv.Itoa(i)+"]", masked+"["+strconv.Itoa(i)+"]"
			add(item, p, m)
			below(out, item, p, m)
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
