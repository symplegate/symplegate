package schema

import (
	"encoding/binary"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/andreaseri/gatewright/internal/source"
)

// The credential values that a configSchema names itself, in a default, a
// const and the items of enum and examples (spec 001, Messages and secrets).
// The mark may stand in another subschema than the value, e.g. in another
// branch of an allOf, so it is not enough to look at the subschema that
// holds the value: what counts is which subschemas apply to one value.

// secrets are the locations of the credential values in a configSchema.
type secrets struct {
	// values are all that may be one, whatever branch the mark or the value
	// stands in, also those further down below a marked property; none lies
	// below another in the same default, const or item.
	values [][]string
	// at holds the keys of values.
	at map[string]bool
	// marked holds the keys of the places in a default, const or item that a
	// mark names itself, also those below another one.
	marked map[string]bool
	// certain are those that lie at a marked property wherever the default,
	// const or item that holds them applies, so that they must be a
	// reference; none lies below another.
	certain [][]string
	// tooMany is set if the subschemas combine in more ways than maxSteps
	// allows. Every default, const and item counts as a credential value
	// then, and none is certain.
	tooMany bool
}

// maxSteps bounds the search for credential values, whose cost can grow
// exponentially with the length of a configSchema. A list of 400
// alternatives that refer back to all of them in three properties each and
// have an example each takes about half of it.
const maxSteps = 8_000_000

// secrets returns the credential values that a configSchema as written
// names, searched once.
func (x *markIndex) secrets() secrets {
	if x.found == nil {
		found := x.search()
		found.at = make(map[string]bool, len(found.values))
		for _, l := range found.values {
			found.at[locKey(l)] = true
		}
		x.found = &found
	}
	return *x.found
}

func (x *markIndex) search() secrets {
	nodes := x.nodes()
	if !slices.ContainsFunc(nodes, (*node).marked) {
		return secrets{}
	}
	x.limit = x.steps + maxSteps
	edges, back := make([][]int, len(nodes)), make([][]int, len(nodes))
	for i, n := range nodes {
		edges[i] = n.next()
		for _, j := range edges[i] {
			back[j] = append(back[j], i)
		}
	}
	// Only the subschemas from which a mark can be reached matter to those
	// from which a value can be reached.
	toMark := reached(back, func(i int) bool { return nodes[i].marked() })
	toValue := reached(back, func(i int) (found bool) {
		eachValue(nodes[i].schemaAt, func([]string, any) { found = true })
		return found
	})
	partners := x.together(nodes, func(i, j int) bool { return toMark[i] && toValue[j] || toMark[j] && toValue[i] })
	whole := reached(edges, func(i int) bool {
		return slices.ContainsFunc(partners[i], func(j int) bool { return nodes[j].marked() })
	})
	out := secrets{marked: map[string]bool{}, certain: x.certain(nodes, toMark)}
	x.possible(nodes, toMark, whole, partners, &out)
	if x.steps <= x.limit {
		return out
	}
	out = secrets{tooMany: true}
	for _, n := range nodes {
		eachValue(n.schemaAt, func(l []string, _ any) { out.values = append(out.values, l) })
	}
	return out
}

// possible adds to out the values that may be credentials, and what marks name in
// them. A subschema that can apply to the same value as a marked one, its
// partner, names credential values, and so does every one that describes a
// value inside of that value: these are whole. In any other, they are the
// parts at which a subschema is marked that can apply to the same part.
func (x *markIndex) possible(nodes []*node, toMark, whole []bool, partners [][]int, out *secrets) {
	w := newSetWalk(x, nodes, toMark)
	for i, n := range nodes {
		start := -1
		eachValue(n.schemaAt, func(l []string, v any) {
			if start < 0 {
				start = w.set(partners[i])
			}
			if whole[i] {
				out.values = append(out.values, l)
			}
			w.walk(start, v, l, func(at []string, first bool) {
				out.marked[locKey(at)] = true
				if first && !whole[i] {
					out.values = append(out.values, at)
				}
			})
		})
	}
}

// setWalk follows a value through the set of all subschemas that can apply
// to it, as the nodes say. The sets are numbered, and what a set leads to
// for a key is found once, so that the cost of a walk grows with the value
// and not with the number of subschemas.
type setWalk struct {
	*markIndex
	nodes  []*node
	toMark []bool // the subschemas from which a mark can be reached
	sets   []nodeSet
	ids    map[string]int
	next   map[setStep]int
}

func newSetWalk(x *markIndex, nodes []*node, toMark []bool) *setWalk {
	return &setWalk{markIndex: x, nodes: nodes, toMark: toMark, ids: map[string]int{}, next: map[setStep]int{}}
}

type nodeSet struct {
	nodes  []int
	marked bool
	prefix int // the longest prefixItems
}

// setStep is a step from a set to a property, with item -1, or to an
// element of a list.
type setStep struct {
	set  int
	name string
	item int
}

// set returns the number of the set of the subschemas ids and those that
// apply to the same value beside them, without those that lead to no mark.
func (w *setWalk) set(ids []int) int {
	in := map[int]bool{}
	var s nodeSet
	var add func(ids []int)
	add = func(ids []int) {
		for _, i := range ids {
			if w.toMark[i] && !in[i] {
				w.steps++
				in[i] = true
				s.nodes = append(s.nodes, i)
				s.marked = s.marked || w.nodes[i].marked()
				s.prefix = max(s.prefix, len(w.nodes[i].prefix))
				add(w.nodes[i].applied)
				add(w.nodes[i].conditions)
			}
		}
	}
	add(ids)
	slices.Sort(s.nodes)
	key := make([]byte, 0, 4*len(s.nodes))
	for _, i := range s.nodes {
		key = binary.BigEndian.AppendUint32(key, uint32(i))
	}
	id, ok := w.ids[string(key)]
	if !ok {
		id = len(w.sets)
		w.ids[string(key)] = id
		w.sets = append(w.sets, s)
	}
	return id
}

// step returns the set that a set leads to, which find lists.
func (w *setWalk) step(at setStep, find func(n *node) []int) int {
	id, ok := w.next[at]
	if !ok {
		var to []int
		for _, i := range w.sets[at.set].nodes {
			w.steps++
			to = append(to, find(w.nodes[i])...)
		}
		id = w.set(to)
		w.next[at] = id
	}
	return id
}

// walk calls visit with every place in the value v at loc that a mark of
// the set names, and whether it lies below no other.
func (w *setWalk) walk(set int, v any, loc []string, visit func(loc []string, first bool)) {
	var walk func(set int, v any, loc []string, first bool)
	walk = func(set int, v any, loc []string, first bool) {
		s := w.sets[set]
		if w.steps++; len(s.nodes) == 0 || w.steps > w.limit {
			return
		}
		if s.marked {
			visit(loc, first)
			first = false
		}
		switch v := v.(type) {
		case map[string]any:
			if _, bad := v[source.BadKey]; bad && len(v) == 1 {
				return // a value that JSON cannot represent
			}
			for _, k := range slices.Sorted(maps.Keys(v)) {
				walk(w.step(setStep{set, k, -1}, func(n *node) []int { return n.property(k) }), v[k], child(loc, k), first)
			}
		case []any:
			for i, item := range v {
				at := min(i, s.prefix)
				walk(w.step(setStep{set, "", at}, func(n *node) []int { return n.at(at) }), item, child(loc, strconv.Itoa(i)), first)
			}
		}
	}
	walk(set, v, loc, true)
}

// certain returns the values that must be references. The subschemas that
// always apply to one value are those that merging finds (spec 002), with
// the patternProperties that match a name that one of them states. They are
// followed from the root and from every subschema on its own, such as a
// branch. Each of them marks what it marks in a config, so also through a
// branch, but not under if or not.
func (x *markIndex) certain(nodes []*node, toMark []bool) [][]string {
	inConfig := make([]*node, len(nodes))
	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		c := *n
		c.conditions, c.unevaluated, c.any = nil, nil, nil
		inConfig[i] = &c
		index[locKey(n.loc)] = i
	}
	view, w := newMergeView(x.raw), newSetWalk(x, inConfig, toMark)
	// The maps and lists among the default, const and items of a subschema,
	// which can have a marked part, and where these parts are.
	type value struct {
		loc   []string
		v     any
		parts [][]string
	}
	values := make([][]value, len(nodes))
	for i, n := range nodes {
		eachValue(n.schemaAt, func(l []string, v any) {
			switch v.(type) {
			case map[string]any, []any:
				values[i] = append(values[i], value{loc: l, v: v})
			}
		})
	}
	whole := make([]bool, len(nodes))
	tried, seen := map[[2]int]bool{}, map[string]bool{}
	var follow func(heads [][]string, a applied)
	next := func(heads [][]string) { follow(heads, view.apply(heads...)) }
	follow = func(heads [][]string, a applied) {
		at := a.key()
		if x.steps += 25 * (1 + len(a)); len(a) == 0 || seen[at] || x.steps > x.limit {
			return
		}
		seen[at] = true
		var ids []int
		for _, h := range heads {
			if i, ok := index[locKey(h)]; ok {
				ids = append(ids, i)
			}
		}
		set := w.set(ids)
		for _, loc := range a {
			i, ok := index[locKey(loc)]
			if !ok || whole[i] || tried[[2]int{i, set}] {
				continue
			}
			tried[[2]int{i, set}] = true
			if w.sets[set].marked {
				whole[i] = true
				continue
			}
			for k := range values[i] {
				v := &values[i][k]
				w.walk(set, v.v, []string{}, func(part []string, first bool) {
					if first {
						v.parts = append(v.parts, part)
					}
				})
			}
		}
		for _, name := range view.names(a) {
			next(append(view.stating(a, name), view.matching(a, name)...))
		}
		next(view.holding(a, "additionalProperties"))
		next(view.holding(a, "items"))
		for i := range view.prefixed(a) {
			next(view.behind(a, i))
		}
	}
	follow([][]string{{}}, view.root())
	for _, n := range nodes {
		next([][]string{n.loc})
	}
	var out [][]string
	for i, n := range nodes {
		if whole[i] {
			eachValue(n.schemaAt, func(l []string, _ any) { out = append(out, l) })
			continue
		}
		for _, v := range values[i] {
			for _, p := range outermost(v.parts) {
				out = append(out, slices.Concat(v.loc, p))
			}
		}
	}
	return out
}

// CredentialValues returns the locations in a configSchema of the
// credential values that it names itself. The keys below them are masked
// like those of a config.
func CredentialValues(schema any) [][]string { return indexMarks(schema).secrets().values }

// covers reports whether a location lies at or below a credential value.
func (s secrets) covers(loc []string) bool {
	for i := range loc {
		if s.at[locKey(loc[:i+1])] {
			return true
		}
	}
	return false
}

// node is a subschema that is a map, with what its keywords lead to, by
// the index in the list of all.
type node struct {
	schemaAt
	// applied apply to the same value, in any branch, and conditions, which
	// are if and not, are applied to it as well.
	applied, conditions []int
	// named are its properties, patterns its patternProperties, and
	// additional and unevaluated the subschema for the names that nothing
	// else describes. A property or pattern whose schema is no map, such as
	// true, is there without a subschema.
	named                   map[string][]int
	patterns                []patternNode
	additional, unevaluated []int
	// prefix are its prefixItems by position, none for one that is no map,
	// items what describes the elements behind them, and any what can
	// describe every element: contains and unevaluatedItems.
	prefix     [][]int
	items, any []int
	// about are the propertyNames and the contentSchema, which describe the
	// names and the content of the value.
	about [][]int
}

type patternNode struct {
	text string
	re   *regexp.Regexp // nil if it is not valid RE2
	to   []int
}

func (n *node) marked() bool { return n.m["x-type"] == "credential" }

// next returns the subschemas that n applies to its value or to a part of
// it.
func (n *node) next() []int {
	out := slices.Concat(n.applied, n.conditions, n.additional, n.unevaluated, slices.Concat(n.prefix...), n.items, n.any)
	for _, to := range n.named {
		out = append(out, to...)
	}
	for _, p := range n.patterns {
		out = append(out, p.to...)
	}
	return append(out, slices.Concat(n.about...)...)
}

// property returns what can describe the property name. A pattern that is
// not valid RE2 matches every name, and additionalProperties still applies
// to it.
func (n *node) property(name string) []int {
	to, matched := n.named[name]
	out := slices.Clone(to)
	for _, p := range n.patterns {
		if p.re == nil || p.re.MatchString(name) {
			out = append(out, p.to...)
			matched = matched || p.re != nil
		}
	}
	if !matched {
		out = append(out, n.additional...)
	}
	return append(out, n.unevaluated...)
}

// nodes returns the subschemas of a configSchema that are maps: those at
// the places for subschemas and those that a reference leads to, and every
// map in the value of a key that is not allowed, since it may be meant as
// one. A map in another value, such as a default, is data.
func (x *markIndex) nodes() []*node {
	var out []*node
	id := map[string]int{}
	whole := map[string]bool{} // walked with every map in them
	var walk func(v any, loc []string, all bool)
	walk = func(v any, loc []string, all bool) {
		if l, ok := v.([]any); ok && all {
			for i, item := range l {
				walk(item, child(loc, strconv.Itoa(i)), true)
			}
		}
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		at := locKey(loc)
		if _, seen := id[at]; whole[at] || seen && !all {
			return
		} else if !seen {
			id[at] = len(out)
			out = append(out, &node{schemaAt: schemaAt{loc: loc, m: m}})
		}
		whole[at] = all
		for _, k := range slices.Sorted(maps.Keys(m)) {
			next := child(loc, k)
			switch {
			case all || !keywords[k]:
				walk(m[k], next, true)
			case slices.Contains(schemaKeywords, k):
				walk(m[k], next, false)
			case slices.Contains(schemaMapKeywords, k):
				named, _ := m[k].(map[string]any)
				for _, name := range slices.Sorted(maps.Keys(named)) {
					walk(named[name], child(next, name), false)
				}
			case slices.Contains(schemaListKeyword, k):
				l, _ := m[k].([]any)
				for i, item := range l {
					walk(item, child(next, strconv.Itoa(i)), false)
				}
			}
		}
		for _, k := range refKeywords {
			text, _ := m[k].(string)
			for _, target := range x.targets(text) {
				walk(valueAt(x.raw, target), target, false)
			}
		}
	}
	walk(x.raw, []string{}, false)
	at := func(locs ...[]string) []int {
		var to []int
		for _, loc := range locs {
			if i, ok := id[locKey(loc)]; ok {
				to = append(to, i)
			}
		}
		return to
	}
	for _, n := range out {
		key := func(k string) []int { return at(child(n.loc, k)) }
		n.applied, n.conditions = at(x.applied(n.loc, n.m)...), slices.Concat(key("if"), key("not"))
		n.named = map[string][]int{}
		props, _ := n.m["properties"].(map[string]any)
		for name := range props {
			n.named[name] = at(child(child(n.loc, "properties"), name))
		}
		patterns, _ := n.m["patternProperties"].(map[string]any)
		for _, p := range slices.Sorted(maps.Keys(patterns)) {
			n.patterns = append(n.patterns, patternNode{p, x.pattern(p), at(child(child(n.loc, "patternProperties"), p))})
		}
		n.additional, n.unevaluated = key("additionalProperties"), key("unevaluatedProperties")
		for _, l := range listed(n.m, n.loc, "prefixItems") {
			n.prefix = append(n.prefix, at(l))
		}
		n.items = key("items")
		n.any = slices.Concat(key("contains"), key("unevaluatedItems"))
		n.about = [][]int{key("propertyNames"), key("contentSchema")}
	}
	return out
}

// together returns for each subschema those that can apply to the same
// value, itself included. It relates pairs, starting with each subschema
// and itself, and leaves out those that do not matter, so that its cost
// does not grow with the number of ways in which they combine.
func (x *markIndex) together(nodes []*node, matter func(i, j int) bool) [][]int {
	type pair struct{ a, b int32 }
	seen := map[pair]bool{}
	var queue []pair
	add := func(a, b int) {
		x.steps++
		if a > b {
			a, b = b, a
		}
		p := pair{int32(a), int32(b)}
		if x.steps <= x.limit && matter(a, b) && !seen[p] {
			seen[p] = true
			queue = append(queue, p)
		}
	}
	each := func(as, bs []int) {
		for _, a := range as {
			for _, b := range bs {
				add(a, b)
			}
		}
	}
	for i := range nodes {
		add(i, i)
	}
	for len(queue) > 0 && x.steps <= x.limit {
		p := queue[0]
		queue = queue[1:]
		a, b := nodes[p.a], nodes[p.b]
		for _, i := range [][]int{a.applied, a.conditions} {
			each(i, []int{int(p.b)})
		}
		for _, i := range [][]int{b.applied, b.conditions} {
			each([]int{int(p.a)}, i)
		}
		for name, at := range a.named {
			each(at, b.named[name])
		}
		x.properties(a, b, each)
		x.properties(b, a, each)
		each(slices.Concat(a.additional, a.unevaluated), slices.Concat(b.additional, b.unevaluated))
		for _, p := range a.patterns {
			for _, q := range b.patterns {
				each(p.to, q.to) // whether both match a common name is not known
			}
		}
		x.elements(a, b, each)
		for i := range a.about {
			each(a.about[i], b.about[i])
		}
	}
	out := make([][]int, len(nodes))
	for p := range seen {
		out[p.a] = append(out[p.a], int(p.b))
		if p.a != p.b {
			out[p.b] = append(out[p.b], int(p.a))
		}
	}
	for _, l := range out {
		slices.Sort(l)
	}
	return out
}

// properties relates every property that a names, or a pattern of a, with
// what b states for it, except for a name that both state. A pattern that is not valid RE2 matches every name,
// and additionalProperties still applies to it.
func (x *markIndex) properties(a, b *node, each func(as, bs []int)) {
	for name, at := range a.named {
		_, matched := b.named[name]
		for _, p := range b.patterns {
			x.steps++
			if p.re == nil || p.re.MatchString(name) {
				each(at, p.to)
				matched = matched || p.re != nil
			}
		}
		if !matched {
			each(at, b.additional)
		}
		each(at, b.unevaluated)
	}
	for _, p := range a.patterns {
		if p.re == nil || !slices.ContainsFunc(b.patterns, func(q patternNode) bool { return p.text == q.text }) {
			each(p.to, b.additional)
		}
		each(p.to, b.unevaluated)
	}
}

// elements relates what a and b state for the same element of a list.
func (x *markIndex) elements(a, b *node, each func(as, bs []int)) {
	for i := range max(len(a.prefix), len(b.prefix)) {
		each(a.at(i), b.at(i))
	}
	each(append(slices.Clone(a.items), a.any...), append(slices.Clone(b.items), b.any...))
}

// at returns what can describe the element i of a list.
func (n *node) at(i int) []int {
	if i < len(n.prefix) {
		return append(slices.Clone(n.prefix[i]), n.any...)
	}
	return append(slices.Clone(n.items), n.any...)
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
