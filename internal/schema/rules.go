package schema

import (
	"cmp"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/source"
)

// Rules say how merging treats one value of a config (spec 002, Merging
// configuration): what the subschemas state for it that merging follows.
// They read a configSchema without DEF_MERGE, so the statements agree. The
// rules of a value that no subschema describes are nil and state nothing.
type Rules struct {
	view *mergeView
	at   applied
	// locked is set for a name that only a pattern matches, whose x-merge
	// does not count.
	locked bool
	// below caches the rules of the properties by name, items those of the
	// elements of a list by their index.
	below map[string]*Rules
	items map[int]*Rules
}

// MergeRules returns the rules of a config as a whole, or nil if the
// configSchema has DEF_MERGE. n, key and path name it as in CompileConfig.
func (cs *ConfigSchema) MergeRules(n, key *source.Node, path string) *Rules {
	if len(cs.MergeProblems(n, key, path, nil, finding.Code(""))) > 0 {
		return nil
	}
	view := newMergeView(cs.raw)
	return &Rules{view: view, at: view.apply([]string{})}
}

// NoOptions reports whether the configSchema is false: the policy takes no
// config, and an instance without one is complete.
func (cs *ConfigSchema) NoOptions() bool { return cs.raw == false }

// Property returns the rules of a property.
func (r *Rules) Property(name string) *Rules {
	if r == nil {
		return nil
	}
	if p, ok := r.below[name]; ok {
		return p
	}
	p := &Rules{view: r.view, at: r.view.property(r.at, name), locked: r.view.onlyPattern(r.at, name)}
	if r.below == nil {
		r.below = map[string]*Rules{}
	}
	r.below[name] = p
	return p
}

// onlyPattern reports whether no properties names a property and a key of a
// patternProperties next to an additionalProperties matches it.
func (m *mergeView) onlyPattern(a applied, name string) bool {
	found := false
	for _, loc := range a {
		s := m.at(loc)
		props, _ := s["properties"].(map[string]any)
		if _, ok := props[name]; ok {
			return false
		}
		if _, ok := s["additionalProperties"]; ok && m.matched(s, name) {
			found = true
		}
	}
	return found
}

// Item returns the rules of the element i of a list, which are the same for
// all elements behind the longest prefixItems.
func (r *Rules) Item(i int) *Rules {
	if r == nil {
		return nil
	}
	i = min(i, r.view.prefixed(r.at))
	if item, ok := r.items[i]; ok {
		return item
	}
	item := &Rules{view: r.view, at: r.view.item(r.at, i)}
	if r.items == nil {
		r.items = map[int]*Rules{}
	}
	r.items[i] = item
	return item
}

// Names returns the names of the properties that the schema names, sorted.
func (r *Rules) Names() []string { return r.view.names(r.at) }

// Merge returns the x-merge, "" for a locked property.
func (r *Rules) Merge() string {
	if r == nil || r.locked {
		return ""
	}
	return r.word("x-merge")
}

// Type returns the x-type, "" without one.
func (r *Rules) Type() string { return r.word("x-type") }

// From returns the x-from, "" without one.
func (r *Rules) From() string { return r.word("x-from") }

func (r *Rules) word(keyword string) string {
	if r == nil {
		return ""
	}
	v, _ := r.view.stated(r.at, keyword)
	s, _ := v.(string)
	return s
}

// Default returns the location of the default in the configSchema, false
// if there is none.
func (r *Rules) Default() ([]string, bool) {
	sts := r.view.statements(r.at, "default")
	if len(sts) == 0 {
		return nil, false
	}
	return sts[0].loc, true
}

// Compare orders two values of a property with min or max: durations by
// their length, strings of an enum by their position, false before true, and
// numbers by their value. It returns false if the values have no order,
// which their check against the configSchema rules out.
func (r *Rules) Compare(a, b *source.Node) (int, bool) {
	if x, ok := a.Text(); ok {
		y, ok := b.Text()
		if !ok {
			return 0, false
		}
		if r.Type() == "duration" {
			d, okD := ParseDuration(x)
			e, okE := ParseDuration(y)
			return cmp.Compare(d, e), okD && okE
		}
		v, _ := r.view.stated(r.at, "enum")
		values, _ := v.([]any)
		i, j := slices.Index(values, any(x)), slices.Index(values, any(y))
		return cmp.Compare(i, j), i >= 0 && j >= 0
	}
	if x, ok := a.Number(); ok {
		y, ok := b.Number()
		if !ok {
			return 0, false
		}
		return x.Cmp(y), true
	}
	v, _ := a.Plain()
	w, _ := b.Plain()
	x, okX := v.(bool)
	y, okY := w.(bool)
	switch {
	case x == y:
		return 0, okX && okY
	case y:
		return -1, okX && okY
	}
	return 1, okX && okY
}
