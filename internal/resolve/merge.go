package resolve

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/schema"
	"github.com/andreaseri/gatewright/internal/source"
)

// merger merges the configs of the entries of one instance (spec 002,
// Merging configuration) and collects what it finds.
type merger struct {
	*Resolver
	id string
	// group and api are the API whose fields x-from reads.
	group    *model.Group
	api      *model.API
	problems []*Problem
}

// merge merges the configs of the entries, which are in the order of the
// cascade, from the highest level down. It returns nil if no entry has one.
func (m *merger) merge(rules *schema.Rules, entries []*Entry) *Value {
	var merged *Value
	for i := 0; i < len(entries); {
		var level []*Value
		rank := entries[i].rank
		for ; i < len(entries) && entries[i].rank == rank; i++ {
			if v := m.tree(entries[i], m.configOf(entries[i])); v != nil {
				level = append(level, v)
			}
		}
		if len(level) > 0 {
			merged = m.level(rules, merged, level)
		}
	}
	return merged
}

// level merges the values that the entries of one level set for a property
// with the one inherited from the levels above, nil if none sets it: each
// value is first compared with the inherited one, and left out if it may
// not be set; the others are then combined in the order of the cascade.
func (m *merger) level(r *schema.Rules, above *Value, values []*Value) *Value {
	if above != nil && above.open {
		return above
	}
	var kept []*Value
	for _, v := range values {
		if above == nil || byProperty(r, above, v) || m.allowed(r, above, v) {
			kept = append(kept, v)
		}
	}
	if len(kept) == 0 {
		return above
	}
	switch r.Merge() {
	case "min", "max":
		out := above
		for _, v := range kept {
			if out == nil || m.stricter(r, v, out) {
				out = v
			}
		}
		return out
	case "intersect":
		return m.intersect(r, above, kept)
	}
	first := kept[0]
	if above != nil && byProperty(r, above, first) {
		return m.properties(r, above, kept)
	}
	same, conflict := []*Value{first}, false
	for _, v := range kept[1:] {
		switch {
		case byProperty(r, first, v):
			same = append(same, v)
		case !equal(r, first, v):
			m.conflict(v, first, "sets another value than %s on the same level", "%s sets another value on the same level")
			conflict = true
		}
	}
	out := first
	switch {
	case above != nil && equal(r, above, first):
		out = above
	case len(same) > 1:
		out = m.properties(r, nil, same)
	}
	if conflict {
		out = opened(out)
	}
	return out
}

// opened returns the value that stays after a RESOLVE_CONFLICT.
func opened(v *Value) *Value {
	out := *v
	out.open = true
	return &out
}

// byProperty reports whether two values are maps that are merged property
// by property.
func byProperty(r *schema.Rules, a, b *Value) bool {
	return a.isMap() && b.isMap() && !a.credential && !b.credential && r.Type() != "credential" && r.Merge() != "override"
}

// properties merges maps property by property.
func (m *merger) properties(r *schema.Rules, above *Value, values []*Value) *Value {
	out := Value{Origin: FromEntry, Props: map[string]*Value{}, name: values[0].name}
	names := map[string]bool{}
	if above != nil {
		out.Written, out.holders = above.Written, slices.Clone(above.holders)
		maps.Copy(out.Props, above.Props)
	} else {
		out.Written = values[0].Written
	}
	for _, v := range values {
		out.holders = append(out.holders, v.holders...)
		for name := range v.Props {
			names[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		var level []*Value
		for _, v := range values {
			if p, ok := v.Props[name]; ok {
				level = append(level, p)
			}
		}
		out.Props[name] = m.level(r.Property(name), out.Props[name], level)
	}
	// The map was last changed where one of its properties was.
	var last *Entry
	for _, p := range out.Props {
		if last == nil || compareEntries(p.Entry, last) > 0 {
			last = p.Entry
		}
	}
	for _, h := range out.holders {
		if h.Entry == last {
			out.Written = h
		}
	}
	return &out
}

// allowed reports whether a lower level may set v instead of the inherited
// value, and reports it if not.
func (m *merger) allowed(r *schema.Rules, above, v *Value) bool {
	if equal(r, above, v) {
		return true
	}
	mode := r.Merge()
	switch mode {
	case "override":
		return true
	case "min", "max":
		if m.stricter(r, v, above) {
			return true
		}
		word := "less than or equal to"
		if mode == "max" {
			word = "greater than or equal to"
		}
		m.inherited(codeLoosened, v, above, "must be "+word+" the value")
		return false
	case "intersect":
		if len(v.Items) == 0 {
			m.inherited(codeLoosened, v, above, "must not be empty below the list")
			return false
		}
		out := outside(elements(r, v), elements(r, above))
		for _, item := range out {
			m.inherited(codeLoosened, item.Value, above, "must be in the list")
		}
		return len(out) == 0
	}
	m.inherited(codeLocked, v, above, "must not change the value")
	return false
}

// stricter reports whether a comes before b in the direction of min or max.
func (m *merger) stricter(r *schema.Rules, a, b *Value) bool {
	c, ok := r.Compare(a.Node.Resolved(), b.Node.Resolved())
	if r.Merge() == "max" {
		c = -c
	}
	return ok && c < 0
}

// intersect combines the lists of one level and compares the result with
// the inherited list, of which each is a subset.
func (m *merger) intersect(r *schema.Rules, above *Value, kept []*Value) *Value {
	out, conflict := kept[0], false
	common := elements(r, out)
	entries := []*Entry{out.Entry}
	for _, v := range kept[1:] {
		both, removed, ok := intersection(common, elements(r, v))
		if !ok {
			p := m.conflict(v, kept[0], "leaves no element when it is combined with the lists before it on the same level, the first one in %s", "the list of %s on the same level leaves no element when it is combined with this one and those between them")
			p.About = func(g *model.Group) string {
				return fmt.Sprintf("policy %s: the list that %s sets in %s leaves no element when it is combined with the lists before it on the same level, the first one in %s", m.id, v.Entry.seenIn(g), v.name, kept[0].Entry.seenIn(g))
			}
			p.Bindings = bindingsOf(append(slices.Clip(entries), v.Entry)...)
			conflict = true
			continue
		}
		entries = append(entries, v.Entry)
		if !removed {
			continue
		}
		common = both
		combined := *v // the last entry that removed an element
		combined.Items = make([]*Value, 0, len(both))
		for _, e := range both {
			combined.Items = append(combined.Items, e.Value)
		}
		out = &combined
	}
	if above != nil && len(outside(elements(r, above), common)) == 0 {
		out = above
	}
	if conflict {
		out = opened(out)
	}
	return out
}

// conflict reports a value that conflicts with the first entry of its level
// that sets the property. text and other are what it says at each of the two
// places about the other entry.
func (m *merger) conflict(v, first *Value, text, other string) *Problem {
	a, b := v.Entry, first.Entry
	p := &Problem{
		Code: codeConflict,
		Places: []Place{
			a.settingsPlace(v.at(), "%s: "+text, v.Path, b.seenFrom(a)),
			b.settingsPlace(first.at(), "%s: "+other, first.Path, a.seenFrom(b)),
		},
		About: func(g *model.Group) string {
			x, y := b.seenIn(g), a.seenIn(g)
			if x == y {
				return fmt.Sprintf("policy %s: two entries of %s conflict in %s", m.id, x, v.name)
			}
			return fmt.Sprintf("policy %s: %s and %s conflict in %s", m.id, x, y, v.name)
		},
		Bindings: bindingsOf(a, b),
	}
	m.add(p)
	return p
}

// inherited reports a value that a lower level may not set.
func (m *merger) inherited(code finding.Code, v, above *Value, text string) {
	a, b := v.Entry, above.Entry
	p := &Problem{
		Code: code,
		Places: []Place{
			a.settingsPlace(v.at(), "%s: %s that %s sets", v.Path, text, b.seenFrom(a)),
			b.settingsPlace(above.at(), "%s: %s sets a value that is not allowed below it", above.Path, a.seenFrom(b)),
		},
		About: func(g *model.Group) string {
			return fmt.Sprintf("policy %s: %s sets %s to a value that is not allowed below %s", m.id, a.seenIn(g), above.name, b.seenIn(g))
		},
		Parts:    []*source.Node{above.Node},
		Bindings: bindingsOf(a, b),
	}
	m.add(p)
}

func (m *merger) add(p *Problem) {
	m.problems = append(m.problems, p)
}

// fill fills in what the merged config lacks (spec 002, Filling in): in
// every map it contains, a property that is missing takes the value of its
// field of the API or else its default. loc is where v stands in the config,
// and brought are the defaults that brought in a value above, which are not
// filled in again.
func (m *merger) fill(d *definition, r *schema.Rules, v *Value, loc []step, brought []string) *Value {
	out := *v
	out.Mode, out.from = r.Merge(), r.From()
	if v.credential || r.Type() == "credential" {
		out.credential = true
		return &out
	}
	switch {
	case v.isMap():
		out.Props = make(map[string]*Value, len(v.Props))
		for name, p := range v.Props {
			out.Props[name] = m.fill(d, r.Property(name), p, below(loc, property(name)), brought)
		}
		for _, name := range r.Names() {
			if _, ok := out.Props[name]; ok {
				continue
			}
			if p := m.missing(d, r.Property(name), v.name+"."+name, below(loc, property(name)), brought); p != nil {
				out.Props[name] = p
			}
		}
	case v.isList():
		out.Items = make([]*Value, len(v.Items))
		for i, x := range v.Items {
			out.Items[i] = m.fill(d, r.Item(i), x, below(loc, item(i)), brought)
		}
	}
	return &out
}

// step leads from a map to a property or from a list to an element.
type step struct {
	token string
	item  bool
	index int
}

func property(name string) step { return step{token: name} }

func item(i int) step { return step{token: strconv.Itoa(i), item: true, index: i} }

// below returns the location of a member of the value at loc.
func below(loc []step, s step) []step { return append(slices.Clip(loc), s) }

// missing returns the value of the property at loc, which no entry sets, or
// nil.
func (m *merger) missing(d *definition, r *schema.Rules, name string, loc []step, brought []string) *Value {
	if from := r.From(); from != "" {
		field := m.api.OpenAPI
		if from == "api.wsdl" {
			field = m.api.WSDL
		}
		if field.Set() {
			file, _ := m.know.File(field.Node)
			return &Value{Origin: FromAPI, Written: Written{nil, field.Key, field.Node, field.Path}, File: file, from: from, name: name}
		}
	}
	at, ok := r.Default()
	if !ok {
		return nil
	}
	id := fmt.Sprintf("%q", at)
	if slices.Contains(brought, id) {
		return nil
	}
	w := locate(d.node, d.path, at)
	c := d.credentials(loc, w.Node)
	c.files = m.defaultFiles(d, w.Node)
	v := m.treeOf(Value{Origin: FromDefault, Written: w, name: name}, c)
	return m.fill(d, r, v, loc, append(slices.Clone(brought), id))
}

// defaultFiles returns the paths in a default, with the file each one names.
// Which of its strings are paths is decided for the subschema that holds it
// (spec 001, Other places of file marks).
func (r *Resolver) defaultFiles(d *definition, n *source.Node) map[*source.Node]string {
	if d.paths == nil {
		d.paths = map[*source.Node]bool{}
		locs, err := d.schema.DefaultFiles()
		must(err)
		for _, loc := range locs {
			if _, at, ok := d.node.At(loc); ok {
				d.paths[at] = true
			}
		}
	}
	if len(d.paths) == 0 {
		return nil
	}
	out := map[*source.Node]string{}
	var walk func(n *source.Node)
	walk = func(n *source.Node) {
		if d.paths[n] {
			out[n], _ = r.know.File(n)
		}
		for _, x := range n.Content {
			walk(x)
		}
	}
	walk(n)
	return out
}

// credentials returns which values of a default are credentials when the
// property at loc of a config takes it. The marks are found as in the config
// of an entry, so also in a branch that merging does not follow.
func (d *definition) credentials(loc []step, n *source.Node) *entryConfig {
	c := &entryConfig{credentials: map[*source.Node]bool{}}
	if n.Resolved().Kind == source.Scalar {
		return c
	}
	config, _ := n.Plain()
	tokens := make([]string, len(loc))
	for i, s := range slices.Backward(loc) {
		tokens[i] = s.token
		if !s.item {
			config = map[string]any{s.token: config}
			continue
		}
		list := make([]any, s.index+1)
		list[s.index] = config
		config = list
	}
	for _, at := range d.schema.Credentials(config) {
		if len(at) >= len(loc) && slices.Equal(at[:len(loc)], tokens) {
			_, marked, _ := n.At(at[len(loc):])
			c.credentials[marked] = true
		}
	}
	return c
}

// locate returns the value at loc below n, which has one there. path is the
// path of n.
func locate(n *source.Node, path string, loc []string) Written {
	w := Written{Node: n, Path: path}
	for _, token := range loc {
		if w.Node.Kind == source.Sequence {
			w.Path += "[" + token + "]"
		} else {
			w.Path += "." + token
		}
		w.Key, w.Node, _ = w.Node.At([]string{token})
	}
	return w
}
