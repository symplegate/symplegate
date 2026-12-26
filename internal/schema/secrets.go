package schema

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
)

// The credential values that a configSchema names itself, in a default, a
// const and the items of enum and examples (spec 001, Messages and secrets).
// The mark may stand in another subschema than the value, e.g. in another
// branch of an allOf, so it is not enough to look at the subschema that
// holds the value: what counts is which subschemas apply to one value.

// secret is a credential value in a configSchema: its location there, and
// whether the property it belongs to is certainly marked, so that it must be
// a reference. It is not certain if the mark or the value stands in a branch
// that applies only sometimes, nor for a value further down below a marked
// property.
type secret struct {
	loc     []string
	certain bool
}

// secrets returns the credential values that a configSchema as written
// names.
func (x *markIndex) secrets() []secret {
	marks := x.marked()
	if len(marks) == 0 {
		return nil
	}
	// A mark below not, if and the like marks no value of a config, only what
	// its own subschema holds.
	inert := map[string]bool{}
	walkSchema(x.raw, nil, "", func(_ any, loc []string, below string) { inert[locKey(loc)] = below != "" })
	marked := func(i int) bool { return marks[locKey(x.maps[i].loc)] }
	holds := func(i int) (found bool) {
		eachValue(x.maps[i], func([]string, any) { found = true })
		return found
	}
	edges := x.edges()
	back := make([][]int, len(edges))
	for i, next := range edges {
		for _, j := range next {
			back[j] = append(back[j], i)
		}
	}
	// Only the subschemas from which a mark can be reached matter to those
	// from which a value can be reached.
	toMark, toValue := reached(back, marked), reached(back, holds)
	matter := func(i, j int) bool { return toMark[i] && toValue[j] || toMark[j] && toValue[i] }
	always, ever := x.together(false, matter), x.together(true, matter)
	among := func(partners [][]int, i int) []int {
		return slices.DeleteFunc(partners[i], func(j int) bool { return i != j && inert[locKey(x.maps[j].loc)] })
	}
	for i := range x.maps {
		always[i], ever[i] = among(always, i), among(ever, i)
	}
	whole := reached(edges, func(i int) bool { return slices.ContainsFunc(ever[i], marked) })
	var out []secret
	for i, s := range x.maps {
		certain := slices.ContainsFunc(always[i], marked)
		eachValue(s, func(l []string, v any) {
			if whole[i] {
				out = append(out, secret{l, certain})
				return
			}
			switch v.(type) {
			case map[string]any, []any:
			default:
				return // no property lies inside it
			}
			found := map[string]bool{}
			for n, partners := range [][]int{always[i], ever[i]} {
				for _, j := range partners {
					for _, loc := range x.find(x.maps[j].loc, v, "credential") {
						if k := locKey(loc); !found[k] {
							found[k] = true
							out = append(out, secret{slices.Concat(l, loc), n == 0})
						}
					}
				}
			}
		})
	}
	return out
}

// CredentialValues returns the locations in a configSchema of the
// credential values that it names itself. The keys below them are masked
// like those of a config.
func CredentialValues(schema any) [][]string {
	var out [][]string
	for _, s := range indexMarks(schema).secrets() {
		out = append(out, s.loc)
	}
	return out
}

// hidden is the set of locations at which a configSchema names a credential
// value.
type hidden map[string]bool

func hide(secrets []secret) hidden {
	h := hidden{}
	for _, s := range secrets {
		h[locKey(s.loc)] = true
	}
	return h
}

// covers reports whether a location lies at or below a credential value.
func (h hidden) covers(loc []string) bool {
	for i := range loc {
		if h[locKey(loc[:i+1])] {
			return true
		}
	}
	return false
}

// together returns for each subschema, by its index in x.maps, those that
// apply to the same value, itself included: whatever the value is, as
// merging finds them (spec 002), or, with ever, in any branch and for any
// keyword that describes the value. It relates pairs, starting with each
// subschema and itself, so that its cost does not grow with the number of
// ways in which they combine, and leaves out the pairs that do not matter.
func (x *markIndex) together(ever bool, matter func(i, j int) bool) [][]int {
	id := x.ids()
	to := func(loc []string) (int, bool) { i, ok := id[locKey(loc)]; return i, ok }
	beside := make([][]int, len(x.maps))
	for i, s := range x.maps {
		for _, loc := range x.beside(s, ever) {
			if j, ok := to(loc); ok {
				beside[i] = append(beside[i], j)
			}
		}
	}
	type pair struct{ a, b int }
	seen := map[pair]bool{}
	var queue []pair
	add := func(a, b int) {
		if !seen[pair{a, b}] && matter(a, b) {
			seen[pair{a, b}] = true
			seen[pair{b, a}] = true
			queue = append(queue, pair{a, b})
		}
	}
	for i := range x.maps {
		add(i, i)
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, next := range beside[p.a] {
			add(next, p.b)
		}
		for _, next := range beside[p.b] {
			add(p.a, next)
		}
		x.children(x.maps[p.a], x.maps[p.b], ever, func(a, b []string) {
			i, ok := to(a)
			j, also := to(b)
			switch {
			case ok && also:
				add(i, j)
			}
		})
	}
	out := make([][]int, len(x.maps))
	for p := range seen {
		out[p.a] = append(out[p.a], p.b)
	}
	for _, l := range out {
		slices.Sort(l)
	}
	return out
}

// beside returns the subschemas that s applies to its own value: always, or
// also only sometimes.
func (x *markIndex) beside(s schemaAt, ever bool) [][]string {
	if ever {
		next := x.applied(s.loc, s.m)
		for _, k := range []string{"if", "not"} {
			next = append(next, child(s.loc, k))
		}
		return next
	}
	next := listed(s.m, s.loc, "allOf")
	if text, ok := s.m["$ref"].(string); ok {
		next = append(next, x.targets(text)...)
	}
	return next
}

// children calls f with every two subschemas, one of a and one of b, that
// describe the same property or element of the value of a and b.
func (x *markIndex) children(a, b schemaAt, ever bool, f func(a, b []string)) {
	x.properties(a, b, ever, f)
	x.properties(b, a, ever, func(b, a []string) { f(a, b) })
	others := []string{"additionalProperties"}
	elements := []string{"items"}
	if ever {
		others = append(others, "unevaluatedProperties")
		elements = append(elements, "contains", "unevaluatedItems")
	}
	each := func(ka, kb []string) {
		for _, p := range ka {
			for _, q := range kb {
				f(child(a.loc, p), child(b.loc, q))
			}
		}
	}
	each(others, others)
	each(elements, elements)
	pa, _ := a.m["prefixItems"].([]any)
	pb, _ := b.m["prefixItems"].([]any)
	at := func(s schemaAt, i int) []string { return child(child(s.loc, "prefixItems"), strconv.Itoa(i)) }
	for i := range max(len(pa), len(pb)) {
		switch {
		case i < len(pa) && i < len(pb):
			f(at(a, i), at(b, i))
		case i < len(pa):
			f(at(a, i), child(b.loc, "items"))
		default:
			f(child(a.loc, "items"), at(b, i))
		}
		if ever {
			for _, k := range []string{"contains", "unevaluatedItems"} {
				if i < len(pa) {
					f(at(a, i), child(b.loc, k))
				}
				if i < len(pb) {
					f(child(a.loc, k), at(b, i))
				}
			}
		}
	}
	if !ever {
		return
	}
	// Whether two patterns match a common name is not known.
	for _, p := range patternsOf(a) {
		for _, q := range patternsOf(b) {
			f(child(child(a.loc, "patternProperties"), p), child(child(b.loc, "patternProperties"), q))
		}
	}
}

// properties calls f with every property that a names, or with ever a
// pattern of a, and what b states for it.
func (x *markIndex) properties(a, b schemaAt, ever bool, f func(a, b []string)) {
	named, _ := a.m["properties"].(map[string]any)
	theirs, _ := b.m["properties"].(map[string]any)
	patterns := patternsOf(b)
	for name := range named {
		at := child(child(a.loc, "properties"), name)
		_, matched := theirs[name]
		if matched {
			f(at, child(child(b.loc, "properties"), name))
		}
		for _, p := range patterns {
			if re := x.pattern(p); re == nil && ever || re != nil && re.MatchString(name) {
				f(at, child(child(b.loc, "patternProperties"), p))
				matched = matched || re != nil
			}
		}
		if !matched {
			f(at, child(b.loc, "additionalProperties"))
		}
		if ever {
			f(at, child(b.loc, "unevaluatedProperties"))
		}
	}
	if !ever {
		return
	}
	for _, p := range patternsOf(a) {
		at := child(child(a.loc, "patternProperties"), p)
		if !slices.Contains(patterns, p) {
			f(at, child(b.loc, "additionalProperties"))
		}
		f(at, child(b.loc, "unevaluatedProperties"))
	}
}

func patternsOf(s schemaAt) []string {
	patterns, _ := s.m["patternProperties"].(map[string]any)
	return slices.Sorted(maps.Keys(patterns))
}

// ids returns the index in x.maps of each subschema, by its location.
func (x *markIndex) ids() map[string]int {
	id := make(map[string]int, len(x.maps))
	for i, s := range x.maps {
		id[locKey(s.loc)] = i
	}
	return id
}

// edges returns for each subschema those that it applies to its value or to
// a value inside it.
func (x *markIndex) edges() [][]int {
	id := x.ids()
	out := make([][]int, len(x.maps))
	for i, s := range x.maps {
		next := x.beside(s, true)
		for _, k := range []string{"additionalProperties", "unevaluatedProperties", "items", "contains", "unevaluatedItems"} {
			next = append(next, child(s.loc, k))
		}
		next = append(next, listed(s.m, s.loc, "prefixItems")...)
		for _, k := range []string{"properties", "patternProperties"} {
			named, _ := s.m[k].(map[string]any)
			for name := range named {
				next = append(next, child(child(s.loc, k), name))
			}
		}
		for _, loc := range next {
			if j, ok := id[locKey(loc)]; ok {
				out[i] = append(out[i], j)
			}
		}
	}
	return out
}

// reached returns which nodes can be reached along edges from one for which
// from holds, these included.
func reached(edges [][]int, from func(int) bool) []bool {
	out := make([]bool, len(edges))
	var queue []int
	add := func(i int) {
		if !out[i] {
			out[i] = true
			queue = append(queue, i)
		}
	}
	for i := range edges {
		if from(i) {
			add(i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range edges[i] {
			add(j)
		}
	}
	return out
}

// pattern compiles a key of patternProperties, nil if it is not valid RE2.
func (x *markIndex) pattern(p string) *regexp.Regexp {
	re, ok := x.patterns[p]
	if !ok {
		re, _ = regexp.Compile(p)
		x.patterns[p] = re
	}
	return re
}
