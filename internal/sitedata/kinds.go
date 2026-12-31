package sitedata

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

// kind is the data of a resource page, written to site/data/kinds.
type kind struct {
	Kind        string   `yaml:"kind"`
	APIVersion  string   `yaml:"apiVersion"`
	Description string   `yaml:"description"`
	Levels      []*level `yaml:"levels"`
}

// level is an object in a resource with its fields. Path names it in YAML
// terms: "" for the resource itself, spec.apis.<name> for an entry of the
// map spec.apis, spec.apis.<name>.routes[] for an item of a list.
type level struct {
	Path   string   `yaml:"path"`
	Fields []*field `yaml:"fields"`
}

// field is a member of a level. Default is the default of the schema as
// JSON, empty if there is none. Merge says what a lower level may do with
// it, only for the settings of a policy.
type field struct {
	Name        string `yaml:"name"`
	Type        []*alt `yaml:"type"`
	Required    bool   `yaml:"required"`
	Default     string `yaml:"default,omitempty"`
	Merge       string `yaml:"merge,omitempty"`
	Description string `yaml:"description"`
}

// alt is one type that a field allows, as a reader needs it: string,
// integer, number, boolean, null, any, a value as JSON such as "vault",
// object, list of X or map of X. Level names the level that describes the
// object, if it has fields.
type alt struct {
	Text  string  `yaml:"text"`
	Level *string `yaml:"level,omitempty"`
}

// Missing is a field without a description.
type Missing struct {
	Schema string // where the description belongs, e.g. policy.json#/$defs/spec/properties/ref
	Kind   string // the schema file of the first kind that has the field
	Path   string // the path of the field in that kind
}

// Kinds returns the data files of the kinds by file name, group.yaml for
// group.json, from the schema files by name, as schema.Files returns them.
// It also returns the fields without a description, each once.
//
// The fields of a kind are the members of every properties map that the
// root reaches through properties, items, prefixItems, additionalProperties,
// patternProperties, $ref and allOf. The schemas of allOf apply to the same
// value, so their fields and required lists are merged; Group and
// GroupOverride hold their spec there. Conditions (if, then, else, anyOf,
// oneOf, not, dependentSchemas) are not followed. A field that one of the
// merged schemas sets to false is left out.
func Kinds(files map[string][]byte) (map[string][]byte, []Missing, error) {
	docs := map[string]any{}
	for name, data := range files {
		v, err := decodeJSON(data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		docs[name] = v
	}
	out := map[string][]byte{}
	var missing []Missing
	reported := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		k, m, err := walkKind(docs, name)
		if err != nil {
			return nil, nil, err
		}
		if out[strings.TrimSuffix(name, path.Ext(name))+".yaml"], err = dump(k); err != nil {
			return nil, nil, err
		}
		for _, x := range m {
			if !reported[x.Schema] {
				reported[x.Schema] = true
				missing = append(missing, x)
			}
		}
	}
	slices.SortStableFunc(missing, func(a, b Missing) int { return cmp.Compare(a.Schema, b.Schema) })
	return out, missing, nil
}

func walkKind(docs map[string]any, name string) (*kind, []Missing, error) {
	w := &walker{docs: docs, kind: name, seen: map[string]string{}}
	root := node{file: name, v: docs[name]}
	k := &kind{Kind: root.text("title"), Description: root.text("description")}
	if props, ok := root.properties(); ok {
		if v, ok := props.vals["apiVersion"]; ok {
			k.APIVersion = node{v: v}.text("const")
		}
	}
	s := w.expand([]node{root})
	w.seen[s.levelKey()] = ""
	w.level("", s)
	if w.err != nil {
		return nil, nil, w.err
	}
	k.Levels = w.levels
	return k, w.missing, nil
}

// walker collects the levels of one kind, top first, then depth first.
type walker struct {
	docs    map[string]any
	kind    string
	levels  []*level
	seen    map[string]string // the levelKey of every placed level: its path
	missing []Missing
	err     error
	merge   bool            // whether the fields get their Merge: settings of a policy
	whole   map[string]bool // the paths of levels inside a value merged as a whole
}

func (w *walker) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

// child is an object that needs a level. Its level is placed, or named if
// it has a place already, once the fields of the parent level are known.
type child struct {
	path string
	set  set
	ref  *string // the Level of the alt that shows the object
}

// level adds the level at path with the fields of s, then the levels of
// their objects, in the order of the fields. An object whose level has a
// place already names it, so a shared definition is described once and a
// cycle ends.
func (w *walker) level(at string, s set) {
	lv := &level{Path: at, Fields: []*field{}}
	w.levels = append(w.levels, lv)
	required := map[string]bool{}
	for _, n := range s.post {
		r, _ := n.get("required")
		l, _ := r.([]any)
		for _, name := range l {
			if name, ok := name.(string); ok {
				required[name] = true
			}
		}
	}
	var children []*child
	for _, name := range s.names() {
		// In the order of pre, a schema that refers to a definition and
		// describes the field itself comes before the definition.
		var roots []node
		for _, n := range s.pre {
			if p, ok := n.properties(); ok {
				if v, ok := p.vals[name]; ok {
					roots = append(roots, n.child(v, "properties", name))
				}
			}
		}
		fs := w.expand(roots)
		if fs.excluded() {
			continue
		}
		p := name
		if at != "" {
			p = at + "." + name
		}
		types, c := w.describe(fs, p, map[string]bool{})
		f := &field{Name: name, Type: types, Required: required[name], Description: description(roots)}
		if d, ok := fs.first("default"); ok {
			f.Default = encodeJSON(d)
		}
		if w.merge {
			// A list or an override is merged as a whole, and so is
			// everything below it (spec 002, Where the keywords are found).
			whole := w.whole[at] || strings.Contains(at, "[")
			if !whole {
				f.Merge = w.mergeText(fs, types)
			}
			if whole || textOf(fs, "x-merge") == "override" || textOf(fs, "x-type") == "credential" {
				for _, ch := range c {
					w.whole[ch.path] = true
				}
			}
		}
		if f.Description == "" {
			w.missing = append(w.missing, Missing{Schema: roots[0].key(), Kind: w.kind, Path: p})
		}
		lv.Fields = append(lv.Fields, f)
		children = append(children, c...)
	}
	for _, c := range children {
		k := c.set.levelKey()
		if place, ok := w.seen[k]; ok {
			*c.ref = place
			continue
		}
		w.seen[k] = c.path
		*c.ref = c.path
		w.level(c.path, c.set)
	}
}

// description returns the first description of the subschemas of a field
// itself. One of a definition that a field refers to does not count: it
// says what the definition is, not what the field is for.
func description(roots []node) string {
	for _, n := range roots {
		if d := strings.TrimSpace(n.text("description")); d != "" {
			return d
		}
	}
	return ""
}

// describe returns the types that a value of s at path may have and the
// objects among them that need a level. stack holds the schemas of the
// values being described, so that a schema that holds itself through items
// or additionalProperties ends.
func (w *walker) describe(s set, at string, stack map[string]bool) ([]*alt, []*child) {
	if s.excluded() {
		return nil, nil
	}
	for _, n := range s.post {
		if stack[n.key()] {
			return nil, nil
		}
	}
	for _, n := range s.post {
		stack[n.key()] = true
	}
	defer func() {
		for _, n := range s.post {
			delete(stack, n.key())
		}
	}()
	if v, ok := s.first("const"); ok {
		return []*alt{{Text: encodeJSON(v)}}, nil
	}
	if v, ok := s.first("enum"); ok {
		var alts []*alt
		l, _ := v.([]any)
		for _, e := range l {
			alts = append(alts, &alt{Text: encodeJSON(e)})
		}
		return alts, nil
	}
	var alts []*alt
	var children []*child
	for _, t := range s.types() {
		a, c := []*alt{{Text: t}}, []*child(nil)
		switch t {
		case "string":
			// A setting of a policy names the form that x-type gives a
			// string (spec 002, Merging configuration).
			if x := textOf(s, "x-type"); w.merge && xTypes[x] != "" {
				a = []*alt{{Text: xTypes[x]}}
			}
		case "object":
			a, c = w.object(s, at, stack)
		case "array":
			a, c = w.array(s, at, stack)
		}
		alts = append(alts, a...)
		children = append(children, c...)
	}
	return alts, children
}

// object describes an object: one with fields gets a level, one with
// entries is a map, and the entries of patternProperties and
// additionalProperties are described together.
func (w *walker) object(s set, at string, stack map[string]bool) ([]*alt, []*child) {
	if len(s.names()) > 0 {
		ref := new(string)
		return []*alt{{Text: "object", Level: ref}}, []*child{{path: at, set: s, ref: ref}}
	}
	var entries []node
	for _, n := range s.post {
		if pp, ok := n.get("patternProperties"); ok {
			if pp, ok := pp.(*object); ok {
				for _, k := range pp.keys {
					entries = append(entries, n.child(pp.vals[k], "patternProperties", k))
				}
			}
		}
		if ap, ok := n.get("additionalProperties"); ok {
			if _, ok := ap.(*object); ok {
				entries = append(entries, n.child(ap, "additionalProperties"))
			}
		}
	}
	if len(entries) == 0 {
		return []*alt{{Text: "object"}}, nil
	}
	inner, children := w.describe(w.expand(entries), at+".<name>", stack)
	return wrap("map of", inner), children
}

// array describes a list by the types of its items: those of prefixItems,
// by position, then those of items.
func (w *walker) array(s set, at string, stack map[string]bool) ([]*alt, []*child) {
	var inner []*alt
	var children []*child
	add := func(nodes []node, at string) {
		a, c := w.describe(w.expand(nodes), at, stack)
		inner = append(inner, a...)
		children = append(children, c...)
	}
	for i := 0; ; i++ {
		var nodes []node
		for _, n := range s.post {
			l, _ := n.get("prefixItems")
			if l, ok := l.([]any); ok && i < len(l) {
				nodes = append(nodes, n.child(l[i], "prefixItems", strconv.Itoa(i)))
			}
		}
		if len(nodes) == 0 {
			break
		}
		add(nodes, fmt.Sprintf("%s[%d]", at, i))
	}
	var items []node
	for _, n := range s.post {
		if v, ok := n.get("items"); ok {
			items = append(items, n.child(v, "items"))
		}
	}
	if len(items) > 0 {
		add(items, at+"[]")
	}
	return wrap("list of", inner), children
}

// wrap puts prefix, list of or map of, before the types of the values
// inside. They stay one type unless more than one of them has a level;
// then each keeps its own.
func wrap(prefix string, inner []*alt) []*alt {
	if len(inner) == 0 {
		return []*alt{{Text: strings.TrimSuffix(prefix, " of")}}
	}
	var texts []string
	var linked []*alt
	for _, a := range inner {
		if !slices.Contains(texts, a.Text) {
			texts = append(texts, a.Text)
		}
		if a.Level != nil {
			linked = append(linked, a)
		}
	}
	if len(linked) > 1 {
		out := make([]*alt, len(inner))
		for i, a := range inner {
			out[i] = &alt{Text: prefix + " " + a.Text, Level: a.Level}
		}
		return out
	}
	a := &alt{Text: prefix + " " + joinOr(texts)}
	if len(linked) == 1 {
		a.Level = linked[0].Level
	}
	return []*alt{a}
}

// joinOr joins a, b and c as "a, b or c".
func joinOr(l []string) string {
	if len(l) < 2 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " or " + l[len(l)-1]
}

// node is a subschema: its file, the JSON pointer to it there, and its
// value, an *object or a bool.
type node struct {
	file string
	ptr  string
	v    any
}

func (n node) key() string { return n.file + "#" + n.ptr }

func (n node) get(keyword string) (any, bool) {
	o, ok := n.v.(*object)
	if !ok {
		return nil, false
	}
	v, ok := o.vals[keyword]
	return v, ok
}

// text returns the string of a keyword, "" if n has none.
func (n node) text(keyword string) string {
	v, _ := n.get(keyword)
	s, _ := v.(string)
	return s
}

func (n node) properties() (*object, bool) {
	p, _ := n.get("properties")
	o, ok := p.(*object)
	return o, ok
}

// child returns the subschema v below n, at the keys or indexes tokens.
func (n node) child(v any, tokens ...string) node {
	p := n.ptr
	for _, t := range tokens {
		p += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(t)
	}
	return node{file: n.file, ptr: p, v: v}
}

// resolve returns the subschema that ref, a $ref in from, names: a JSON
// pointer into the same file or into another schema file.
func (w *walker) resolve(from node, ref string) (node, error) {
	file, frag, _ := strings.Cut(ref, "#")
	if file == "" {
		file = from.file
	} else {
		file = path.Join(path.Dir(from.file), file)
	}
	doc, ok := w.docs[file]
	if !ok {
		return node{}, fmt.Errorf("%s: $ref %q names no schema file", from.key(), ref)
	}
	frag, err := url.PathUnescape(frag)
	if err != nil || frag != "" && !strings.HasPrefix(frag, "/") {
		return node{}, fmt.Errorf("%s: $ref %q holds no JSON pointer", from.key(), ref)
	}
	n := node{file: file, v: doc}
	if frag == "" {
		return n, nil
	}
	for _, token := range strings.Split(frag[1:], "/") {
		token = strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
		var next any
		found := false
		switch v := n.v.(type) {
		case *object:
			next, found = v.vals[token]
		case []any:
			if i, err := strconv.Atoi(token); err == nil && i >= 0 && i < len(v) {
				next, found = v[i], true
			}
		}
		if !found {
			return node{}, fmt.Errorf("%s: $ref %q names nothing", from.key(), ref)
		}
		n = n.child(next, token)
	}
	return n, nil
}

// set holds the subschemas that apply to a value together: the roots and,
// each once, the targets of their $ref and the members of their allOf. pre
// lists each before them, post after them. A const, an enum or a default
// is taken in the order of pre; the fields come in the order of post, so
// that the fields of a shared definition come first.
type set struct{ pre, post []node }

func (w *walker) expand(roots []node) set {
	var s set
	seen := map[string]bool{}
	var visit func(n node)
	visit = func(n node) {
		if seen[n.key()] {
			return
		}
		seen[n.key()] = true
		s.pre = append(s.pre, n)
		if ref, ok := n.get("$ref"); ok {
			if ref, ok := ref.(string); ok {
				target, err := w.resolve(n, ref)
				if err != nil {
					w.fail(err)
				} else {
					visit(target)
				}
			}
		}
		all, _ := n.get("allOf")
		l, _ := all.([]any)
		for i, member := range l {
			visit(n.child(member, "allOf", strconv.Itoa(i)))
		}
		s.post = append(s.post, n)
	}
	for _, r := range roots {
		visit(r)
	}
	return s
}

func (s set) first(keyword string) (any, bool) {
	for _, n := range s.pre {
		if v, ok := n.get(keyword); ok {
			return v, true
		}
	}
	return nil, false
}

func (s set) has(keywords ...string) bool {
	for _, n := range s.post {
		for _, k := range keywords {
			if _, ok := n.get(k); ok {
				return true
			}
		}
	}
	return false
}

// excluded reports whether s allows no value: one of its schemas is false.
func (s set) excluded() bool {
	for _, n := range s.post {
		if n.v == false {
			return true
		}
	}
	return false
}

// names returns the names of the fields of s in the order of post, without
// those that one of its schemas forbids with false.
func (s set) names() []string {
	var names []string
	forbidden := map[string]bool{}
	for _, n := range s.post {
		p, ok := n.properties()
		if !ok {
			continue
		}
		for _, k := range p.keys {
			if p.vals[k] == false {
				forbidden[k] = true
			}
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	return slices.DeleteFunc(names, func(k string) bool { return forbidden[k] })
}

// levelKey identifies the level of s by the schemas that give it fields or
// required fields; two sets that differ only in a $ref share their level.
func (s set) levelKey() string {
	var keys []string
	for _, n := range s.post {
		_, props := n.get("properties")
		_, required := n.get("required")
		if props || required {
			keys = append(keys, n.key())
		}
	}
	slices.Sort(keys)
	return strings.Join(keys, "\n")
}

// types returns the types that s allows, in the order of the first schema
// that names them, and only those that every schema that names types
// allows. Without a type, a keyword of objects or lists decides; else s
// allows any value.
func (s set) types() []string {
	var out []string
	declared := false
	for _, n := range s.pre {
		t, ok := n.get("type")
		if !ok {
			continue
		}
		var l []string
		switch t := t.(type) {
		case string:
			l = []string{t}
		case []any:
			for _, x := range t {
				if x, ok := x.(string); ok {
					l = append(l, x)
				}
			}
		}
		if !declared {
			out, declared = l, true
		} else if both := intersect(out, l); len(both) > 0 {
			out = both
		}
	}
	switch {
	case declared:
		return out
	case s.has("properties", "additionalProperties", "patternProperties", "propertyNames"):
		return []string{"object"}
	case s.has("items", "prefixItems"):
		return []string{"array"}
	}
	return []string{"any"}
}

// intersect returns the types of a that b allows too. An integer is a
// number.
func intersect(a, b []string) []string {
	var out []string
	for _, t := range a {
		switch {
		case slices.Contains(b, t):
		case t == "number" && slices.Contains(b, "integer"):
			t = "integer"
		default:
			continue
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
