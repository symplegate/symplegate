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
	// tooMany is set if the subschemas combine in more ways than maxSteps
	// allows. Every default, const and item counts as a credential value
	// then.
	tooMany bool
}

// maxSteps bounds the search for credential values, whose cost can grow
// exponentially with the length of a configSchema. A list of 400
// alternatives that refer back to all of them in three properties each and
// have an example each takes a tenth of it, and a quarter as if and then.
const maxSteps = 8_000_000

// secrets returns the credential values that a configSchema as written
// names, searched once.
func (x *markIndex) secrets() secrets {
	if x.found == nil {
		found := x.search("credential")
		found.at = make(map[string]bool, len(found.values))
		for _, l := range found.values {
			found.at[locKey(l)] = true
		}
		x.found = &found
	}
	return *x.found
}

// search looks for the values that a mark, a value of x-type, can name.
func (x *markIndex) search(mark string) secrets {
	nodes := x.nodes(true, mark)
	if !slices.ContainsFunc(nodes, (*node).marked) {
		return secrets{}
	}
	x.limit = x.steps + maxSteps
	edges, back := edges(nodes)
	// Only the subschemas from which a mark can be reached matter to those
	// from which a value can be reached.
	toMark := reached(back, func(i int) bool { return nodes[i].marked() })
	toValue := reached(back, func(i int) (found bool) {
		eachAnyValue(nodes[i].schemaAt, func([]string, any) { found = true })
		return found
	})
	short, end := shortened(nodes, func(i int) bool { return toMark[i] || toValue[i] })
	partners := x.together(short, end, func(i, j int) bool { return toMark[i] && toValue[j] || toMark[j] && toValue[i] })
	whole := reached(edges, func(i int) bool {
		return slices.ContainsFunc(partners[i], func(j int) bool { return nodes[j].marked() })
	})
	out := secrets{marked: map[string]bool{}}
	x.possible(nodes, toMark, whole, partners, &out)
	if x.steps <= x.limit {
		return out
	}
	out = secrets{tooMany: true}
	for _, n := range nodes {
		eachAnyValue(n.schemaAt, func(l []string, _ any) { out.values = append(out.values, l) })
	}
	return out
}

// edges returns what each node leads to, and what leads to it.
func edges(nodes []*node) (to, from [][]int) {
	to, from = make([][]int, len(nodes)), make([][]int, len(nodes))
	for i, n := range nodes {
		to[i] = n.next()
		for _, j := range to[i] {
			from[j] = append(from[j], i)
		}
	}
	return to, from
}

// shortened returns the nodes without what leads to none that matters, and
// with a detour through a subschema that only refers to one other, such as
// { $ref: … }, cut short, and the end of this detour for each node, which is
// the node itself for most. Many alternatives that refer back to all of
// them meet in a few subschemas then.
func shortened(nodes []*node, matters func(i int) bool) ([]*node, []int) {
	only := make([]int, len(nodes)) // the only one that a node leads to, or -1
	for i, n := range nodes {
		only[i] = -1
		eachAnyValue(n.schemaAt, func([]string, any) { only[i] = i })
		if n.marked() || only[i] == i {
			only[i] = -1
			continue
		}
		next := slices.DeleteFunc(n.next(), func(j int) bool { return !matters(j) })
		applied := slices.DeleteFunc(slices.Clone(n.applied), func(j int) bool { return !matters(j) })
		if len(next) > len(applied) {
			continue // a reference can lead to one of its own properties or items
		}
		slices.Sort(applied)
		if applied = slices.Compact(applied); len(applied) == 1 {
			only[i] = applied[0]
		}
	}
	end := make([]int, len(nodes))
	for i := range nodes {
		end[i] = i
		seen := map[int]bool{}
		for only[end[i]] >= 0 && !seen[end[i]] { // references can lead back
			seen[end[i]] = true
			end[i] = only[end[i]]
		}
	}
	list := func(ids []int) []int {
		var out []int
		for _, i := range ids {
			if matters(i) {
				if i = end[i]; !slices.Contains(out, i) {
					out = append(out, i)
				}
			}
		}
		return out
	}
	lists := func(ls [][]int) [][]int {
		out := make([][]int, len(ls))
		for i, l := range ls {
			out[i] = list(l)
		}
		return out
	}
	out := make([]*node, len(nodes))
	for i, n := range nodes {
		c := *n
		c.applied, c.conditions, c.additional, c.unevaluated = list(n.applied), list(n.conditions), list(n.additional), list(n.unevaluated)
		c.prefix, c.items, c.any, c.about = lists(n.prefix), list(n.items), list(n.any), lists(n.about)
		c.named, c.patterns = make(map[string][]int, len(n.named)), slices.Clone(n.patterns)
		for name, to := range n.named {
			c.named[name] = list(to)
		}
		for j := range c.patterns {
			c.patterns[j].to = list(c.patterns[j].to)
		}
		out[i] = &c
	}
	return out, end
}

// possible adds to out the values that may be credentials, and what marks
// name in them. A subschema that can apply to the same value as a marked one, its
// partner, names credential values, and so does every one that describes a
// value inside of that value: these are whole. In any other, they are the
// parts at which a subschema is marked that can apply to the same part.
func (x *markIndex) possible(nodes []*node, toMark, whole []bool, partners [][]int, out *secrets) {
	w := newSetWalk(x, nodes, toMark)
	for i, n := range nodes {
		start := -1
		eachAnyValue(n.schemaAt, func(l []string, v any) {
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
	end    []int  // where a detour ends, see shortened
	sets   []nodeSet
	ids    map[string]int
	from   map[string]int // the number of the set for the ids given to set
	next   map[setStep]int
}

func newSetWalk(x *markIndex, nodes []*node, toMark []bool) *setWalk {
	short, end := shortened(nodes, func(i int) bool { return toMark[i] })
	return &setWalk{markIndex: x, nodes: short, toMark: toMark, end: end, ids: map[string]int{}, from: map[string]int{}, next: map[setStep]int{}}
}

type nodeSet struct {
	nodes  []int
	marked bool
	prefix int // the longest prefixItems
	// stating are the members that state a property, open those that can
	// describe any name, and patterns the keys of their patternProperties,
	// all nil before the first use.
	stating  map[string][]int
	open     []int
	patterns map[string]*regexp.Regexp
}

// setStep is a step from a set to a property, with item -1, to any property
// that no member states or matches, with item -2, or to an element of a
// list.
type setStep struct {
	set  int
	name string
	item int
}

// set returns the number of the set of the subschemas ids and those that
// apply to the same value beside them, without those that lead to no mark.
func (w *setWalk) set(ids []int) int {
	var heads []int
	for _, i := range ids {
		if w.toMark[i] {
			heads = append(heads, w.end[i])
		}
	}
	slices.Sort(heads)
	heads = slices.Compact(heads)
	from := setKey(heads)
	if id, ok := w.from[from]; ok {
		return id
	}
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
	add(heads)
	slices.Sort(s.nodes)
	key := setKey(s.nodes)
	id, ok := w.ids[key]
	if !ok {
		id = len(w.sets)
		w.ids[key] = id
		w.sets = append(w.sets, s)
	}
	w.from[from] = id
	return id
}

func setKey(ids []int) string {
	key := make([]byte, 0, 4*len(ids))
	for _, i := range ids {
		key = binary.BigEndian.AppendUint32(key, uint32(i))
	}
	return string(key)
}

// step returns the set that members of a set lead to, which find lists.
func (w *setWalk) step(at setStep, members []int, find func(n *node) []int) int {
	id, ok := w.next[at]
	if !ok {
		var to []int
		for _, i := range members {
			w.steps++
			to = append(to, find(w.nodes[i])...)
		}
		id = w.set(to)
		w.next[at] = id
	}
	return id
}

// property returns the set that a set leads to for a property. The names
// that no member states or matches all lead to the same one.
func (w *setWalk) property(set int, name string) int {
	s := &w.sets[set]
	if s.stating == nil {
		s.stating, s.patterns = map[string][]int{}, map[string]*regexp.Regexp{}
		for _, i := range s.nodes {
			n := w.nodes[i]
			w.steps += 1 + len(n.named)
			for k := range n.named {
				s.stating[k] = append(s.stating[k], i)
			}
			if len(n.patterns)+len(n.additional)+len(n.unevaluated) > 0 {
				s.open = append(s.open, i)
			}
			for _, p := range n.patterns {
				if p.re != nil { // one that is not valid RE2 matches every name
					s.patterns[p.text] = p.re
				}
			}
		}
	}
	stating := s.stating[name]
	known := len(stating) > 0
	for _, re := range s.patterns {
		w.steps++
		known = known || re.MatchString(name)
	}
	at := setStep{set, name, -1}
	if !known {
		at = setStep{set, "", -2}
	}
	return w.step(at, slices.Concat(stating, s.open), func(n *node) []int { return n.property(name) })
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
				walk(w.property(set, k), v[k], child(loc, k), first)
			}
		case []any:
			for i, item := range v {
				at := min(i, s.prefix)
				walk(w.step(setStep{set, "", at}, s.nodes, func(n *node) []int { return n.at(at) }), item, child(loc, strconv.Itoa(i)), first)
			}
		}
	}
	walk(set, v, loc, true)
}

// certain returns the values that must be references, because they lie at a
// marked property wherever the default, const or item that holds them
// applies, none below another. It returns true instead if the subschemas
// combine in more ways than maxSteps allows. The subschemas that
// always apply to one value are those that merging finds (spec 002), with
// the patternProperties that match a name that one of them states. They are
// followed from the root and from every subschema that is not reached from
// there, such as a branch; one that is reached is followed with all that
// apply beside it, which mark at least what it marks on its own. Each of
// them marks what it marks in a config, so also through a branch, but not
// under if or not. What leads to a property that false rules out does not
// count as reached, because it can apply elsewhere without the false. A
// subschema in a keyword of the wrong form does not count, because the
// keyword has a finding.
func (x *markIndex) certain() ([][]string, bool) {
	nodes := x.nodes(false, "credential")
	if !slices.ContainsFunc(nodes, (*node).marked) {
		return nil, false
	}
	x.limit = x.steps + maxSteps
	_, back := edges(nodes)
	toMark := reached(back, func(i int) bool { return nodes[i].marked() })
	inConfig := make([]*node, len(nodes))
	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		c := *n
		c.conditions, c.unevaluated, c.any = nil, nil, nil
		// Which names a pattern matches that is not valid RE2 is not known,
		// nor which ones additionalProperties next to it describes.
		c.patterns = slices.DeleteFunc(slices.Clone(n.patterns), func(p patternNode) bool { return p.re == nil })
		if len(c.patterns) < len(n.patterns) {
			c.additional = nil
		}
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
	// What applies to one value, once per combination, and by its heads.
	type together struct {
		members []int
		next    []int
		cut     bool // leads to a property that false rules out
	}
	const none, never = -1, -2
	ends := map[string][]string{} // of the detours, by where they begin
	var all []*together
	tried, seen, from := map[[2]int]bool{}, map[string]int{}, map[string]int{}
	// follow returns the place in all of what applies with the heads, none if
	// they lead to no mark, or never if false rules it out, which does not
	// matter for a start.
	var follow func(heads [][]string, start bool) int
	follow = func(heads [][]string, start bool) int {
		x.steps += len(heads)
		var short applied
		var ids []int
		for _, h := range heads {
			h = x.detour(view, ends, h)
			short = append(short, h)
			if i, ok := index[locKey(h)]; ok && toMark[i] {
				ids = append(ids, i)
			}
		}
		if len(ids) == 0 {
			return none
		}
		key := short.key()
		if id, ok := from[key]; ok && (id != never || !start) {
			return id
		}
		if x.steps > x.limit {
			return none
		}
		a, ruledOut := view.closure(short...)
		x.steps += 25 * (1 + len(a))
		if ruledOut && !start {
			from[key] = never
			return never
		}
		if len(a) == 0 {
			return none
		}
		at := a.key()
		id, ok := seen[at]
		if !ok {
			id = len(all)
			seen[at] = id
			all = append(all, &together{})
		}
		if !ruledOut {
			from[key] = id
		}
		if ok {
			return id
		}
		t := all[id]
		set := w.set(ids)
		for _, loc := range a {
			i, ok := index[locKey(loc)]
			if !ok {
				continue
			}
			t.members = append(t.members, i)
			if whole[i] || tried[[2]int{i, set}] {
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
		next := func(heads [][]string) {
			switch to := follow(heads, false); to {
			case none:
			case never:
				t.cut = true
			default:
				t.next = append(t.next, to)
			}
		}
		names, steps := view.byName(a)
		x.steps += steps
		for _, name := range slices.Sorted(maps.Keys(names)) {
			next(names[name])
		}
		next(view.holding(a, "additionalProperties"))
		for _, i := range view.lengths(a) {
			x.steps += len(a)
			next(view.behind(a, i))
		}
		return id
	}
	reached := make([]bool, len(nodes))
	start := func(loc []string) {
		first := len(all)
		follow([][]string{loc}, true)
		// Those before first are complete, so only the new ones can still
		// learn that they lead to one that is cut.
		back := map[int][]int{}
		var cut []int
		for id := first; id < len(all); id++ {
			for _, to := range all[id].next {
				all[id].cut = all[id].cut || to < first && all[to].cut
				back[to] = append(back[to], id)
			}
			if all[id].cut {
				cut = append(cut, id)
			}
		}
		for len(cut) > 0 {
			id := cut[len(cut)-1]
			cut = cut[:len(cut)-1]
			for _, from := range back[id] {
				if !all[from].cut {
					all[from].cut = true
					cut = append(cut, from)
				}
			}
		}
		for _, t := range all[first:] {
			for _, i := range t.members {
				reached[i] = reached[i] || !t.cut
			}
		}
	}
	start([]string{})
	for i, n := range nodes {
		if !reached[i] && toMark[i] {
			start(n.loc)
		}
	}
	if x.steps > x.limit {
		return nil, true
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
	return out, false
}

// detour returns the subschema that the one at loc only refers to, through
// any number of others, or loc if it says anything else that applies. ends
// keeps the results.
func (x *markIndex) detour(view *mergeView, ends map[string][]string, loc []string) []string {
	var way []string
	for seen := map[string]bool{}; ; {
		key := locKey(loc)
		if end, ok := ends[key]; ok {
			loc = end
			break
		}
		if seen[key] { // references can lead back
			break
		}
		seen[key] = true
		way = append(way, key)
		next, ok := x.only(view, loc)
		if !ok {
			break
		}
		loc = next
	}
	for _, key := range way {
		ends[key] = loc
	}
	return loc
}

// only returns the one subschema that the one at loc refers to, with $ref
// or as the only item of allOf, if it says nothing else that applies. A
// reference to an anchor declared twice leads to more than one.
func (x *markIndex) only(view *mergeView, loc []string) ([]string, bool) {
	s := view.at(loc)
	for k := range s {
		if k != "$ref" && k != "allOf" && k != "type" && k != "title" && k != "description" && k != "$comment" {
			return nil, false
		}
	}
	text, isRef := s["$ref"].(string)
	items := listed(s, loc, "allOf")
	switch _, more := s["allOf"]; {
	case isRef && !more:
		target, problem := resolveRef(text, view.positions, view.anchors)
		return target, problem == "" && len(x.targets(text)) == 1
	case !isRef && len(items) == 1:
		return items[0], true
	}
	return nil, false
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
	list int    // the length of a list in the place of a subschema, which has no map
	mark string // the value of x-type that is searched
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

func (n *node) marked() bool { return n.m["x-type"] == n.mark }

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
// one. The same holds for a map or a list where none is allowed, such as a
// list under items or a map under type, if wrong is true; otherwise a keyword
// of the wrong form is left out. A list in the place of a subschema is then
// one that applies each of its elements. A map in another value, such as a
// default, is data. mark is the value of x-type that is searched.
func (x *markIndex) nodes(wrong bool, mark string) []*node {
	var out []*node
	id := map[string]int{}
	whole := map[string]bool{} // walked with every map in them
	var walk func(v any, loc []string, all bool)
	walk = func(v any, loc []string, all bool) {
		if l, ok := v.([]any); ok && (all || wrong) {
			if _, seen := id[locKey(loc)]; !all && !seen {
				id[locKey(loc)] = len(out)
				out = append(out, &node{schemaAt: schemaAt{loc: loc}, list: len(l), mark: mark})
			}
			for i, item := range l {
				walk(item, child(loc, strconv.Itoa(i)), true)
			}
		}
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		at := locKey(loc)
		if !wrong {
			m = maps.Clone(m)
			maps.DeleteFunc(m, wrongForm)
		}
		if _, seen := id[at]; whole[at] || seen && !all {
			return
		} else if !seen {
			id[at] = len(out)
			out = append(out, &node{schemaAt: schemaAt{loc: loc, m: m}, mark: mark})
		}
		whole[at] = all
		for _, k := range slices.Sorted(maps.Keys(m)) {
			next := child(loc, k)
			switch {
			case all || !keywords[k] || wrong && wrongForm(k, m[k]):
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
			case wrong && !slices.Contains([]string{"default", "const", "enum", "examples"}, k):
				walk(m[k], next, true)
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
	// at returns the subschemas at the locations, and the elements of a list
	// in the value of a key that is not allowed.
	var at func(locs ...[]string) []int
	at = func(locs ...[]string) []int {
		var to []int
		for _, loc := range locs {
			if i, ok := id[locKey(loc)]; ok {
				to = append(to, i)
			} else if l, ok := valueAt(x.raw, loc).([]any); ok && wrong {
				for i := range l {
					to = append(to, at(child(loc, strconv.Itoa(i)))...)
				}
			}
		}
		return to
	}
	for _, n := range out {
		key := func(k string) []int { return at(child(n.loc, k)) }
		n.applied, n.conditions = at(x.applied(n.loc, n.m)...), slices.Concat(key("if"), key("not"))
		for i := range n.list {
			n.applied = append(n.applied, key(strconv.Itoa(i))...)
		}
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
		if _, ok := n.m["prefixItems"].(map[string]any); ok { // meant for every element
			n.any = append(n.any, key("prefixItems")...)
		}
		n.about = [][]int{key("propertyNames"), key("contentSchema")}
	}
	return out
}

// wrongForm reports whether a keyword for a subschema or for a map of them
// has a list, or one for a list of them a map. Both are DEF_SCHEMA_INVALID.
func wrongForm(k string, v any) bool {
	_, isMap := v.(map[string]any)
	_, isList := v.([]any)
	return isList && (slices.Contains(schemaKeywords, k) || slices.Contains(schemaMapKeywords, k)) ||
		isMap && slices.Contains(schemaListKeyword, k)
}

// together returns for each subschema those that can apply to the same
// value, itself included. It relates pairs, starting with each subschema
// and itself, and leaves out those that do not matter, so that its cost
// does not grow with the number of ways in which they combine. A detour is
// left out as well, because its end stands for it, see shortened.
func (x *markIndex) together(nodes []*node, end []int, matter func(i, j int) bool) [][]int {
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
		if end[i] == i {
			add(i, i)
		}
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
