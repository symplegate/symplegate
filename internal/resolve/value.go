package resolve

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/schema"
	"github.com/symplegate/symplegate/internal/source"
)

// Origin says where a value of a merged config comes from.
type Origin int

const (
	// FromEntry is a value that the config of a policy entry sets.
	FromEntry Origin = iota + 1
	// FromAPI is a value that x-from takes from a field of the API.
	FromAPI
	// FromDefault is a default of the configSchema.
	FromDefault
	// FromLimit is a value of a plan's rateLimit or a contract's overrides.
	FromLimit
)

// Written is a value where a resource holds it. Path is the path of the
// field in that resource. Entry is nil for a field of the API and for a
// default.
type Written struct {
	Entry     *Entry
	Key, Node *source.Node
	Path      string
}

// at is where a finding about the value points: the value, or its key if it
// is a map, for one in a list its first key.
func (w Written) at() *source.Node {
	n := w.Node.Resolved()
	switch {
	case n.Kind != source.Mapping:
		return w.Node
	case w.Key != nil:
		return w.Key
	case len(n.Content) > 0:
		return n.Content[0]
	}
	return w.Node
}

// Value is a value of a config, of one entry or merged from several (spec
// 002, Merging configuration). Values are shared, so none is changed once
// it is built.
type Value struct {
	Origin Origin
	// Written is the value in the entry that last changed it, or in the
	// field of the API or the default it comes from.
	Written
	// Props are the properties of a map, Items the elements of a list,
	// which can come from several entries after an intersect.
	Props map[string]*Value
	Items []*Value
	// index is the position of an element in the list of its entry, which an
	// intersect can change in the merged list.
	index int
	// File is the file that a path names, by its absolute path, "" for a
	// value that is no path.
	File string
	// Mode is the x-merge of the property, "" without one, set when the
	// merged config is filled in.
	Mode string
	// from is the x-from of the property, "" without one, set when the
	// merged config is filled in, also for a value that an entry sets.
	from string
	// holders are the entries that hold a map, in the order of the cascade,
	// each with the map as it writes it.
	holders []Written
	// credential is set for a value of a property marked x-type:
	// credential, which is one value.
	credential bool
	// open is set after a RESOLVE_CONFLICT: it is open which value lower
	// levels would have to follow.
	open bool
	// name names the property in the messages of other resources. It ends
	// at a credential, of any version of the definition.
	name string
}

// Merged reports whether a value of a filled in config is a map that was
// merged property by property, so that each property has a source of its own.
// Any other value is one, also a list, a credential and an empty map.
func (v *Value) Merged() bool {
	return v.isMap() && !v.credential && v.Mode != "override" && len(v.Props) > 0
}

// Credential reports whether the value is one of a property that its
// definition marks x-type: credential.
func (v *Value) Credential() bool { return v.credential }

// Plain returns the value as map[string]any, []any, string, bool, int64,
// float64 or nil.
func (v *Value) Plain() any {
	switch {
	case v.isMap():
		out := make(map[string]any, len(v.Props))
		for name, p := range v.Props {
			out[name] = p.Plain()
		}
		return out
	case v.isList():
		out := make([]any, len(v.Items))
		for i, item := range v.Items {
			out[i] = item.Plain()
		}
		return out
	}
	out, _ := v.Node.Plain()
	return out
}

// Nodes returns the value in the resource that sets it, and of a map that
// was merged property by property the one of every entry that holds it.
func (v *Value) Nodes() []*source.Node {
	out := []*source.Node{v.Node}
	for _, h := range v.holders {
		out = append(out, h.Node)
	}
	return out
}

// Field returns the field of the API that a value from x-from comes from,
// such as api.openapi.
func (v *Value) Field() string { return "api" + v.Path[strings.LastIndexByte(v.Path, '.'):] }

// From returns the x-from of the property that a value of a filled in config
// stands at, such as api.openapi, whoever sets the value, "" without one.
func (v *Value) From() string { return v.from }

func (v *Value) isMap() bool  { return v.Node.Resolved().Kind == source.Mapping }
func (v *Value) isList() bool { return v.Node.Resolved().Kind == source.Sequence }

// entryConfig is the config of an entry for one definition.
type entryConfig struct {
	// known is false if the config has an error, or its definition one that
	// keeps it from being merged (spec 002, What is left out).
	known bool
	// files are the values that are paths, with the file each one names.
	files map[*source.Node]string
	// credentials are the values marked as credentials.
	credentials map[*source.Node]bool
}

// definition is what merging knows of a definition: how its configs merge,
// rules, nil if no config of it can be merged.
type definition struct {
	schema *schema.ConfigSchema
	rules  *schema.Rules
	// adapter is what renders it, nil if the definition does not fit one.
	adapter *schema.Adapter
	// node is the configSchema, with its path and the units of its
	// definition, for a finding at a default.
	node  *source.Node
	path  string
	units []finding.Unit
	// paths are the strings in the defaults of the configSchema that name a
	// file, nil before they are looked up.
	paths map[*source.Node]bool
}

// configOf checks and reads the config of an entry, once.
func (r *Resolver) configOf(e *Entry) *entryConfig {
	k := configKey{e.settings(), e.Definition}
	if c, ok := r.cache.configs[k]; ok {
		return c
	}
	c := r.readConfig(k)
	r.cache.configs[k] = c
	return c
}

func (r *Resolver) readConfig(k configKey) *entryConfig {
	c := &entryConfig{files: map[*source.Node]string{}, credentials: map[*source.Node]bool{}}
	d := r.definition(k.definition)
	v := k.entry.Config
	if d.rules == nil || v.Unknown {
		return c
	}
	if v.Node == nil {
		c.known = true
		return c
	}
	problems, err := d.schema.CheckConfig(v.Node, v.Key, v.Path, nil, schema.ConfigCheck{Config: codeConfig, Credential: codeConfig})
	must(err)
	if len(problems) > 0 {
		return c
	}
	value, _ := v.Node.Plain()
	for _, loc := range d.schema.Credentials(value) {
		if _, n, ok := v.Node.At(loc); ok {
			c.credentials[n] = true
		}
	}
	paths, err := d.schema.Files(value, false)
	must(err)
	for _, loc := range paths {
		if _, n, ok := v.Node.At(loc); ok {
			file, ok := r.know.File(n)
			if !ok {
				return c
			}
			c.files[n] = file
		}
	}
	c.known = true
	return c
}

// tree returns the config of an entry as a value, nil if it has none.
func (r *Resolver) tree(e *Entry, c *entryConfig) *Value {
	v := e.settings().Config
	if v.Node == nil {
		return nil
	}
	return r.treeOf(Value{Origin: FromEntry, Written: Written{e, v.Key, v.Node, v.Path}, name: "config"}, c)
}

// treeOf completes a value with everything below it.
func (r *Resolver) treeOf(v Value, c *entryConfig) *Value {
	n := v.Node.Resolved()
	v.File, v.credential = c.files[n], c.credentials[n]
	below := func(key, n *source.Node, path, token string) *Value {
		name := v.name
		if !v.credential && !r.know.Credential(v.Node) {
			name += token
		}
		return r.treeOf(Value{Origin: v.Origin, Written: Written{v.Entry, key, n, path}, name: name}, c)
	}
	switch n.Kind {
	case source.Mapping:
		v.Props = map[string]*Value{}
		if v.Origin == FromEntry {
			v.holders = []Written{v.Written}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			v.Props[key.Value] = below(key, n.Content[i+1], v.Path+"."+key.Value, "."+key.Value)
		}
	case source.Sequence:
		v.Items = make([]*Value, 0, len(n.Content))
		for i, item := range n.Content {
			token := "[" + strconv.Itoa(i) + "]"
			element := below(nil, item, v.Path+token, token)
			element.index = i
			v.Items = append(v.Items, element)
		}
	}
	return &v
}

// equal reports whether two values of a property have the same content,
// whatever their spelling (spec 002, Equal values).
func equal(r *schema.Rules, a, b *Value) bool { return equalBy(r, a, r, b) }

// equalBy is equal for two values with rules of their own, such as elements of
// lists that a prefixItems describes or not. A mark counts where merging
// finds it for both.
func equalBy(r *schema.Rules, a *Value, q *schema.Rules, b *Value) bool {
	if a.File != "" || b.File != "" {
		return a.File == b.File
	}
	switch {
	case a.isMap() || b.isMap():
		if !a.isMap() || !b.isMap() || len(a.Props) != len(b.Props) {
			return false
		}
		for name, x := range a.Props {
			y, ok := b.Props[name]
			if !ok || !equalBy(r.Property(name), x, q.Property(name), y) {
				return false
			}
		}
		return true
	case a.isList() || b.isList():
		if !a.isList() || !b.isList() || len(a.Items) != len(b.Items) {
			return false
		}
		for i, x := range a.Items {
			if !equalBy(r.Item(i), x, q.Item(i), b.Items[i]) {
				return false
			}
		}
		return true
	}
	x, okX := a.Node.Text()
	y, okY := b.Node.Text()
	if okX && okY {
		mark := r.Type()
		if q.Type() != mark {
			mark = ""
		}
		return equalText(mark, x, y)
	}
	if n, ok := a.Node.Number(); ok {
		if m, ok := b.Node.Number(); ok {
			return n.Cmp(m) == 0
		}
	}
	v, _ := a.Node.Plain()
	w, _ := b.Node.Plain()
	return source.Equal(v, w)
}

func equalText(mark, x, y string) bool {
	switch mark {
	case "duration":
		d, okD := schema.ParseDuration(x)
		e, okE := schema.ParseDuration(y)
		if okD && okE {
			return d == e
		}
	case "cidr":
		p, okP := schema.ParseCIDR(x)
		q, okQ := schema.ParseCIDR(y)
		if okP && okQ {
			return p == q
		}
	}
	return x == y
}

// element is an element of a list with what the list says about it: its
// rules, by its position where its entry writes it, and its network if it is
// marked as one.
type element struct {
	*Value
	rules   *schema.Rules
	network netip.Prefix
}

// elements returns the elements of a list with the rules r.
func elements(r *schema.Rules, list *Value) []element {
	out := make([]element, 0, len(list.Items))
	for _, v := range list.Items {
		e := element{Value: v, rules: r.Item(v.index)}
		if e.rules.Type() == "cidr" {
			if s, ok := v.Node.Text(); ok {
				e.network, _ = schema.ParseCIDR(s)
			}
		}
		out = append(out, e)
	}
	return out
}

// within reports whether an element of a list is in one of another list:
// equal to it or, for networks, inside it (spec 002, Subsets).
func (e element) within(o element) bool {
	if e.network.IsValid() && o.network.IsValid() {
		return o.network.Bits() <= e.network.Bits() && o.network.Contains(e.network.Addr())
	}
	return equalBy(e.rules, e.Value, o.rules, o.Value)
}

func (e element) in(list []element) bool { return slices.ContainsFunc(list, e.within) }

// outside returns the elements that are in no element of the list.
func outside(elements, list []element) []element {
	var out []element
	for _, e := range elements {
		if !e.in(list) {
			out = append(out, e)
		}
	}
	return out
}

// intersection returns the common elements of two lists, which are none only
// if both are empty or ok is false (spec 002, Result of intersect). removed
// is false if they are the first list as it is.
func intersection(a, b []element) (common []element, removed, ok bool) {
	switch {
	case len(a) == 0 && len(b) == 0:
		return a, false, true
	case len(a) == 0 || len(b) == 0:
		return nil, false, false
	case len(outside(a, b)) == 0:
		return a, false, true
	case len(outside(b, a)) == 0:
		return b, true, true
	}
	var all []element
	for _, x := range a {
		if x.in(b) {
			all = append(all, x)
			continue
		}
		for _, y := range b {
			if y.within(x) {
				all = append(all, y)
			}
		}
	}
	for i, x := range all {
		double := false
		for j, y := range all {
			if i != j && x.within(y) && (j < i || !y.within(x)) {
				double = true
			}
		}
		if !double {
			common = append(common, x)
		}
	}
	return common, true, len(common) > 0
}
