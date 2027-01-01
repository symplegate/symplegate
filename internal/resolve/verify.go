package resolve

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/schema"
	"github.com/symplegate/symplegate/internal/source"
)

// The merged config is checked as a tree of its own, because its values
// come from several resources. The position of a node in it is its number
// in values as the line, and what it is as the column.
const (
	columnKey   = 1
	columnValue = 2
)

// base stands for the path of the config in the messages about that tree. A
// key holds this character only if it is written as an escape.
const base = "\x00"

// checked numbers the values of the tree under check, the config itself is 0.
type checked struct {
	values []*Value
	// paths are the paths of the values from base on, and locations where
	// they stand; above are the numbers of the maps and lists that hold them.
	paths     []string
	locations [][]string
	above     []int
	// at holds the numbers by location.
	at map[string]int
	// adapter is the name of the adapter whose schema is checked, "" for the
	// configSchema.
	adapter string
}

// rules names the schema that is checked in messages.
func (c *checked) rules() string {
	if c.adapter != "" {
		return "the adapter " + c.adapter
	}
	return "the configSchema"
}

// tree builds the node of a value and of everything below it.
func (c *checked) tree(v *Value, path string, location []string, above int) *source.Node {
	n := *v.Node.Resolved()
	i := len(c.values)
	n.File, n.Line, n.Column, n.Content = base, i, columnValue, nil
	c.values, c.paths, c.locations, c.above = append(c.values, v), append(c.paths, path), append(c.locations, location), append(c.above, above)
	c.at[locationKey(location)] = i
	member := func(v *Value, path, token string) *source.Node {
		return c.tree(v, path, append(slices.Clip(location), token), i)
	}
	for _, name := range slices.Sorted(maps.Keys(v.Props)) {
		key := &source.Node{Kind: source.Scalar, Tag: "!!str", Value: name, File: base, Line: len(c.values), Column: columnKey}
		n.Content = append(n.Content, key, member(v.Props[name], path+"."+name, name))
	}
	for j, item := range v.Items {
		token := strconv.Itoa(j)
		n.Content = append(n.Content, member(item, path+"["+token+"]", token))
	}
	return &n
}

func locationKey(location []string) string { return fmt.Sprintf("%q", location) }

// verify checks the merged and filled in config of an instance against the
// whole configSchema, with required, and if it satisfies that, against the
// schema of the adapter (RESOLVE_CONFIG).
func (m *merger) verify(d *definition, config *Value, entries []*Entry) {
	c := &checked{at: map[string]int{}}
	root := c.tree(config, base, nil, 0)
	by := d.schema
	check := func(required bool) []schema.Violation {
		key := &source.Node{File: base, Line: 0, Column: columnKey}
		vs, err := by.CheckConfig(root, key, base, nil, schema.ConfigCheck{Config: codeConfig, Credential: codeConfig, Required: required, Partial: !required})
		must(err)
		return vs
	}
	var whole []schema.Violation
	if !d.schema.NoOptions() { // then no entry has a config, or its check would have failed
		whole = check(true)
		for _, v := range m.paths(d, c) {
			m.violation(d, c, v, entries, true, false)
		}
	}
	if len(whole) == 0 && d.adapter != nil && d.adapter.Config != nil {
		by, c.adapter = d.adapter.Config, d.adapter.Name
		whole = check(true)
	}
	if len(whole) == 0 {
		return
	}
	// What an incomplete chain has does not depend on what may be missing.
	same := func(v schema.Violation) func(schema.Violation) bool {
		return func(w schema.Violation) bool {
			return v.Message == w.Message && v.Position == w.Position && slices.Equal(v.Location, w.Location)
		}
	}
	partial := check(false)
	for _, v := range whole {
		m.violation(d, c, v, entries, !slices.ContainsFunc(partial, same(v)), false)
	}
	for _, v := range partial {
		if !slices.ContainsFunc(whole, same(v)) {
			m.violation(d, c, v, entries, false, true)
		}
	}
}

// paths decides once more which strings are paths, for the merged and filled
// in config: a default or another entry can turn a string into one, or end
// that it is one (spec 002, Files). It returns those that are paths only now
// and whose file does not exist or may not be used; no rule of spec 001 has
// reported them.
func (m *merger) paths(d *definition, c *checked) []schema.Violation {
	locations, err := d.schema.Files(c.values[0].Plain(), true)
	must(err)
	marked := map[int]bool{}
	var out []schema.Violation
	for _, at := range locations {
		i := c.at[locationKey(at)]
		marked[i] = true
		v := c.values[i]
		if v.File != "" || v.Origin == FromAPI || d.paths[v.Node] {
			continue
		}
		file, ok := m.know.File(v.Node)
		if !ok {
			out = append(out, schema.Violation{Location: at, Where: at, Finding: finding.Finding{
				Message: c.paths[i] + ": must name an existing file that may be used here, because the merged configuration makes it a path"}})
		}
		v.File = file
	}
	for i, v := range c.values {
		if v.File != "" && !marked[i] {
			v.File = ""
		}
	}
	return out
}

// violation reports a violation of the configSchema, missing or partial as
// in Problem.
func (m *merger) violation(d *definition, c *checked, v schema.Violation, entries []*Entry, missing, partial bool) {
	if c.adapter != "" {
		v.Message += " (adapter " + c.adapter + ")"
	}
	last := entries[len(entries)-1]
	if v.Missing() {
		if from := ruleAt(d.rules, v.Location).From(); from != "" {
			m.fieldMissing(strings.TrimPrefix(from, "api."), entries)
			return
		}
	}
	about := m.publicText(c, v, "config", configsOf(entries))
	t := last.target()
	m.add(&Problem{
		Code: codeConfig,
		Places: []Place{
			m.configPlace(d, c, v, entries),
			last.place(t.Node, "%s: policy %s: %s", t.Path, m.id, about),
		},
		About:    func(*model.Group) Said { return Say("policy %s: %s", m.id, about) },
		Bindings: bindingsOf(entries...),
		missing:  missing,
		partial:  partial,
	})
}

// configPlace is where a violation points first (spec 002, Violations): to
// the value where its source writes it, a property that is unknown or not
// allowed at its key; for a map as a whole, also one that lacks a property,
// to the key of the map in the last entry that holds it; for the config
// itself and for a map that a default brought in, to the last entry.
func (m *merger) configPlace(d *definition, c *checked, v schema.Violation, entries []*Entry) Place {
	i := c.at[locationKey(v.Where)]
	at := c.values[i]
	if i == 0 || !v.Key && at.isMap() && at.Origin == FromDefault {
		last := entries[len(entries)-1]
		// The path of an entry in a group or a binding never starts with spec.
		path := strings.TrimPrefix(last.settings().Path+".config", "spec.")
		return last.settingsPlace(last.configAt(), "%s", m.publicText(c, v, path, configsOf(entries)))
	}
	w := at.Written
	var node *source.Node
	switch {
	case v.Key && at.Key != nil:
		node = at.Key
	case !v.Key && at.isMap() && len(at.holders) > 0:
		w = at.holders[len(at.holders)-1]
		node = w.at()
	default:
		node = w.at()
	}
	text := c.rename(v, i, w)
	switch at.Origin {
	case FromAPI:
		return Place{Node: node, Units: m.group.Units, Group: m.group, Parts: []*source.Node{node}}.with(text)
	case FromDefault:
		return Place{Node: node, Units: d.units, Parts: []*source.Node{node}}.with(text)
	}
	return w.Entry.settingsPlace(node, "%s", text)
}

// rename writes the paths in the message of a violation as the resource
// names them that holds the value i as w: its own path, those of the maps
// and lists above it, and that of an equal element of the same list. A field
// of the API and a default hold only what is written in them, so what stands
// above has the path of the field or the default as well. The text carries
// the reason of a binding or an exemption that holds the equal element.
func (c *checked) rename(v schema.Violation, i int, w Written) Said {
	message, other := v.Message, unnamed("")
	if v.Same != nil {
		j := c.at[locationKey(v.Same)]
		o := c.values[j].Written
		path := o.Path
		if o.Entry != nil && w.Entry != nil && !o.Entry.sameSettings(w.Entry) {
			other = o.Entry.seenFrom(w.Entry)
			path = "an element that " + other.text + " sets"
		}
		message = strings.ReplaceAll(message, c.paths[j], path)
	}
	message = strings.ReplaceAll(message, c.paths[i], w.Path)
	origin, inside := c.values[i].Origin, true
	for path := w.Path; i != 0; i = c.above[i] {
		above := c.values[c.above[i]]
		inside = inside && (origin == FromEntry || above.Origin == origin && above.Path != "" && strings.HasPrefix(path, above.Path))
		switch {
		case !inside:
		case above.isList():
			// The element has another place in the list of its entry after an
			// intersect.
			path = path[:strings.LastIndexByte(path, '[')]
		default:
			path = strings.TrimSuffix(path, strings.TrimPrefix(c.paths[i], c.paths[c.above[i]]))
		}
		message = strings.ReplaceAll(message, c.paths[c.above[i]], path)
	}
	return Said{Text: message, Reasons: addReason(nil, other.reason)}
}

// configsOf returns the configs that the entries of an instance state.
func configsOf(entries []*Entry) []*source.Node {
	var out []*source.Node
	for _, e := range entries {
		out = append(out, e.settings().Config.Node)
	}
	return out
}

// publicText is the message for other resources than the one that holds the
// value; name stands for the value that was checked. Masking knows only the
// paths in the resource that a finding points to, so nothing at or below a
// credential, of any version of the definition and in any of the values that
// were merged, is named here.
func (r *Resolver) publicText(c *checked, v schema.Violation, name string, merged []*source.Node) string {
	i := c.at[locationKey(v.Where)]
	if v.Missing() { // the map that lacks the property, not the field that requires it
		i = c.at[locationKey(v.Location[:len(v.Location)-1])]
	}
	secret := r.secretIn(c.locations[i], merged)
	text := strings.ReplaceAll(v.Message, base, name)
	for ; ; i = c.above[i] {
		if at := c.values[i]; at.credential || r.know.Credential(at.Node) || len(c.locations[i]) == secret {
			text = strings.Replace(c.paths[i], base, name, 1) + ": does not satisfy " + c.rules()
		}
		if i == 0 {
			return text
		}
	}
}

// secretIn returns how deep on the way to a location the first value stands
// that is a credential in one of the values that were merged, -1 if there is
// none. The elements of a list may stand elsewhere in one of them, so all of
// them count.
func (r *Resolver) secretIn(location []string, merged []*source.Node) int {
	secret := -1
	for _, v := range merged {
		if v == nil {
			continue
		}
		at := []*source.Node{v}
		for depth := 0; ; depth++ {
			if slices.ContainsFunc(at, r.know.Credential) {
				if secret < 0 || depth < secret {
					secret = depth
				}
				break
			}
			if depth == len(location) {
				break
			}
			var next []*source.Node
			for _, n := range at {
				if n = n.Resolved(); n != nil && n.Kind == source.Sequence {
					next = append(next, n.Content...)
				} else if n != nil && n.Kind == source.Mapping {
					if _, v := n.Entry(location[depth]); v != nil {
						next = append(next, v)
					}
				}
			}
			at = next
		}
	}
	return secret
}

// fieldMissing reports a property that is required and that x-from takes
// from a field that the API does not have.
func (m *merger) fieldMissing(field string, entries []*Entry) {
	last := entries[len(entries)-1]
	t := last.target()
	m.add(&Problem{
		Code: codeConfig,
		Places: []Place{
			apiPlace(m.group, m.api, "policy %s of %s needs %s", m.id, last.seenIn(m.group), field),
			last.place(t.Node, "%s: policy %s needs %s of the API", t.Path, m.id, field),
		},
		About:    func(*model.Group) Said { return Say("policy %s needs %s of the API", m.id, field) },
		Placed:   true,
		Bindings: bindingsOf(entries...),
		missing:  true,
	})
}

// ruleAt returns the rules of the property at a location of a config, which
// state nothing for one inside a list.
func ruleAt(r *schema.Rules, location []string) *schema.Rules {
	for _, token := range location {
		r = r.Property(token)
	}
	return r
}
