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

// secrets are the locations of the credential values in a configSchema.
type secrets struct {
	// values are all that may be one, whatever branch the mark or the value
	// stands in, also those further down below a marked property.
	values [][]string
	// at holds the keys of values.
	at map[string]bool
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
// alternatives that refer to each other takes about half of it.
const maxSteps = 2_000_000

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
	out := secrets{values: x.possible(nodes), certain: x.certain(nodes)}
	if x.steps <= x.limit {
		return out
	}
	out = secrets{tooMany: true}
	for _, n := range nodes {
		eachValue(n.schemaAt, func(l []string, _ any) { out.values = append(out.values, l) })
	}
	return out
}

// possible returns the values that may be credentials. A subschema that can
// apply to the same value as a marked one names credential values, and so
// does every one that describes a value inside of that value; in any other,
// they are the parts that a mark names which can apply to the same value.
func (x *markIndex) possible(nodes []*node) [][]string {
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
	var out [][]string
	for i, n := range nodes {
		eachValue(n.schemaAt, func(l []string, v any) {
			switch v.(type) {
			case map[string]any, []any:
			default:
				if !whole[i] {
					return // no property lies inside it
				}
			}
			if whole[i] {
				out = append(out, l)
				return
			}
			var parts [][]string
			for _, j := range partners[i] {
				if toMark[j] && x.steps <= x.limit {
					parts = append(parts, x.find(nodes[j].loc, v, "credential")...)
				}
			}
			for _, p := range outermost(parts) {
				out = append(out, slices.Concat(l, p))
			}
		})
	}
	return out
}

// certain returns the values that must be references. The subschemas that
// always apply to one value are those that merging finds (spec 002), with
// the patternProperties that match a name that one of them states. They are
// followed from the root and from every subschema that no path from there
// reaches, such as a branch. Each of them marks what it marks in a config,
// so also through a branch.
func (x *markIndex) certain(nodes []*node) [][]string {
	view := newMergeView(x.raw)
	parts := map[string][][]string{} // by the location of the default, const or item
	tried := map[[2]string]bool{}
	seen, covered := map[string]bool{}, map[string]bool{}
	var follow func(heads [][]string)
	follow = func(heads [][]string) {
		a := view.apply(heads...)
		set := a.key()
		if x.steps += 5 * (1 + len(a)); len(a) == 0 || seen[set] || x.steps > x.limit {
			return
		}
		seen[set] = true
		for _, loc := range a {
			covered[locKey(loc)] = true
			eachValue(schemaAt{loc: loc, m: view.at(loc)}, func(l []string, v any) {
				k := locKey(l)
				for _, h := range heads {
					try := [2]string{k, locKey(h)}
					if x.steps++; !tried[try] && x.steps <= x.limit {
						tried[try] = true
						parts[k] = append(parts[k], x.find(h, v, "credential")...)
					}
				}
			})
		}
		for _, name := range view.names(a) {
			follow(append(view.stating(a, name), view.matching(a, name)...))
		}
		follow(view.holding(a, "additionalProperties"))
		follow(view.holding(a, "items"))
		for i := range view.prefixed(a) {
			follow(view.behind(a, i))
		}
	}
	follow([][]string{{}})
	var out [][]string
	for _, n := range nodes {
		if !covered[locKey(n.loc)] {
			follow([][]string{n.loc})
		}
	}
	for _, n := range nodes {
		eachValue(n.schemaAt, func(l []string, _ any) {
			for _, p := range outermost(parts[locKey(l)]) {
				out = append(out, slices.Concat(l, p))
			}
		})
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
	// beside apply to the same value, in any branch, also under if and not.
	beside []int
	// named are its properties, patterns its patternProperties, and
	// additional and unevaluated the subschema for the names that nothing
	// else describes, none if there is none.
	named                   map[string]int
	patterns                []patternNode
	additional, unevaluated []int
	// prefix are its prefixItems, items what describes the elements behind
	// them, and any what can describe every element: contains and
	// unevaluatedItems.
	prefix, items, any []int
	// about are the propertyNames and the contentSchema, which describe the
	// names and the content of the value.
	about [][]int
}

type patternNode struct {
	text string
	re   *regexp.Regexp // nil if it is not valid RE2
	to   int
}

func (n *node) marked() bool { return n.m["x-type"] == "credential" }

// next returns the subschemas that n applies to its value or to a part of
// it.
func (n *node) next() []int {
	out := slices.Concat(n.beside, n.additional, n.unevaluated, n.prefix, n.items, n.any)
	for _, to := range n.named {
		out = append(out, to)
	}
	for _, p := range n.patterns {
		out = append(out, p.to)
	}
	return append(out, slices.Concat(n.about...)...)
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
		n.beside = append(at(x.applied(n.loc, n.m)...), slices.Concat(key("if"), key("not"))...)
		n.named = map[string]int{}
		props, _ := n.m["properties"].(map[string]any)
		for name := range props {
			for _, to := range at(child(child(n.loc, "properties"), name)) {
				n.named[name] = to
			}
		}
		patterns, _ := n.m["patternProperties"].(map[string]any)
		for _, p := range slices.Sorted(maps.Keys(patterns)) {
			for _, to := range at(child(child(n.loc, "patternProperties"), p)) {
				n.patterns = append(n.patterns, patternNode{p, x.pattern(p), to})
			}
		}
		n.additional, n.unevaluated = key("additionalProperties"), key("unevaluatedProperties")
		n.prefix, n.items = at(listed(n.m, n.loc, "prefixItems")...), key("items")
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
	type pair struct{ a, b int }
	seen := map[pair]bool{}
	var queue []pair
	add := func(a, b int) {
		x.steps++
		if a > b {
			a, b = b, a
		}
		if x.steps <= x.limit && matter(a, b) && !seen[pair{a, b}] {
			seen[pair{a, b}] = true
			queue = append(queue, pair{a, b})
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
		each(a.beside, []int{p.b})
		each([]int{p.a}, b.beside)
		x.properties(a, b, add)
		x.properties(b, a, add)
		each(slices.Concat(a.additional, a.unevaluated), slices.Concat(b.additional, b.unevaluated))
		for _, p := range a.patterns {
			for _, q := range b.patterns {
				add(p.to, q.to) // whether both match a common name is not known
			}
		}
		x.elements(a, b, each)
		for i := range a.about {
			each(a.about[i], b.about[i])
		}
	}
	out := make([][]int, len(nodes))
	for p := range seen {
		out[p.a] = append(out[p.a], p.b)
		if p.a != p.b {
			out[p.b] = append(out[p.b], p.a)
		}
	}
	for _, l := range out {
		slices.Sort(l)
	}
	return out
}

// properties relates every property that a names, or a pattern of a, with
// what b states for it. A pattern that is not valid RE2 matches every name,
// and additionalProperties still applies to it.
func (x *markIndex) properties(a, b *node, add func(a, b int)) {
	each := func(at int, to []int) {
		for _, j := range to {
			add(at, j)
		}
	}
	for name, at := range a.named {
		to, matched := b.named[name]
		if matched {
			add(at, to)
		}
		for _, p := range b.patterns {
			x.steps++
			if p.re == nil || p.re.MatchString(name) {
				add(at, p.to)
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
		return append([]int{n.prefix[i]}, n.any...)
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
