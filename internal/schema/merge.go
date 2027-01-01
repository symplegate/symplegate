package schema

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/source"
)

// DEF_MERGE and POLICY_CREDENTIAL_LITERAL are reported by validate but
// defined here, because index and resolve pass them too: to ask whether a
// configSchema has merge problems, and to skip the findings about
// credentials.
var (
	CodeDefMerge          = finding.Define("DEF_MERGE", finding.Error, "The `configSchema` of a policy definition breaks a rule of merging, such as `x-merge` on a type it does not fit, `x-merge` or `x-from` where merging does not read it, or two parts that contradict each other for one setting.")
	CodeCredentialLiteral = finding.Define("POLICY_CREDENTIAL_LITERAL", finding.Error, "A setting marked as a credential holds a value instead of `{ credential: <path> }`, a path in the secret store.")
)

// How merging reads a configSchema (spec 002, Where the keywords are found).
// How a property is merged must be certain before its value is known, so
// merging reads its keywords only from the subschemas that apply to it
// whatever the config contains: those reached from the root through
// properties, additionalProperties, $ref and allOf, and for the elements of
// a list also through items.

// mergeView finds those subschemas in a configSchema as written. References
// that name nothing lead nowhere, so it can read an invalid one, too.
type mergeView struct {
	raw       any
	positions map[string]bool
	anchors   map[string][]string
	patterns  map[string]*regexp.Regexp
}

func newMergeView(raw any) *mergeView {
	m := &mergeView{raw: raw, positions: map[string]bool{}, anchors: map[string][]string{}, patterns: map[string]*regexp.Regexp{}}
	twice := map[string]bool{}
	walkSchema(raw, []string{}, "", func(v any, loc []string, _ string) {
		m.positions[locKey(loc)] = true
		s, _ := v.(map[string]any)
		for _, k := range []string{"$anchor", "$dynamicAnchor"} {
			name, ok := s[k].(string)
			if !ok {
				continue
			}
			if first, ok := m.anchors[name]; ok && !slices.Equal(first[:len(first)-1], loc) {
				twice[name] = true
			}
			m.anchors[name] = child(loc, k)
		}
	})
	// Which subschema an anchor names that two declare is not known.
	maps.DeleteFunc(m.anchors, func(name string, _ []string) bool { return twice[name] })
	return m
}

// applied are the locations of the subschemas that apply to one value, each
// once and all of them maps, together with those that $ref and allOf lead
// to from them.
type applied [][]string

func (a applied) key() string {
	keys := make([]string, 0, len(a))
	for _, loc := range a {
		keys = append(keys, locKey(loc))
	}
	slices.Sort(keys)
	return strings.Join(keys, "\n")
}

func (m *mergeView) at(loc []string) map[string]any {
	s, _ := valueAt(m.raw, loc).(map[string]any)
	return s
}

// apply returns the subschemas at the locations and those that $ref and
// allOf lead to from them, none if one of them is false, because no value is
// allowed there.
func (m *mergeView) apply(locs ...[]string) applied {
	out, ruledOut := m.closure(locs...)
	if ruledOut {
		return nil
	}
	return out
}

// root returns the subschemas that apply to the config as a whole, also if
// one of them is false: a config is no name or element that it rules out.
func (m *mergeView) root() applied {
	out, _ := m.closure([]string{})
	return out
}

func (m *mergeView) closure(locs ...[]string) (out applied, ruledOut bool) {
	seen := map[string]bool{}
	var add func(loc []string)
	add = func(loc []string) {
		if allowed, ok := valueAt(m.raw, loc).(bool); ok && !allowed {
			ruledOut = true
			return
		}
		s := m.at(loc)
		if s == nil || seen[locKey(loc)] {
			return
		}
		seen[locKey(loc)] = true
		out = append(out, loc)
		if text, ok := s["$ref"].(string); ok {
			if target, problem := resolveRef(text, m.positions, m.anchors); problem == "" {
				add(target)
			}
		}
		for _, next := range listed(s, loc, "allOf") {
			add(next)
		}
	}
	for _, loc := range locs {
		add(loc)
	}
	return out, ruledOut
}

// listed returns the locations of the items of the list under a keyword.
func listed(s map[string]any, loc []string, keyword string) [][]string {
	l, _ := s[keyword].([]any)
	out := make([][]string, 0, len(l))
	for i := range l {
		out = append(out, child(child(loc, keyword), strconv.Itoa(i)))
	}
	return out
}

// property returns what applies to the property name of a map that a
// applies to. additionalProperties applies to a name that neither
// properties nor patternProperties next to it match.
func (m *mergeView) property(a applied, name string) applied { return m.apply(m.stating(a, name)...) }

// stating returns the subschemas that the subschemas a apply to the
// property name through properties and additionalProperties.
func (m *mergeView) stating(a applied, name string) [][]string {
	var next [][]string
	for _, loc := range a {
		s := m.at(loc)
		props, _ := s["properties"].(map[string]any)
		if _, ok := props[name]; ok {
			next = append(next, child(child(loc, "properties"), name))
		} else if _, ok := s["additionalProperties"]; ok && !m.matched(s, name) {
			next = append(next, child(loc, "additionalProperties"))
		}
	}
	return next
}

// matching returns those that they apply to it through patternProperties,
// which merging does not follow. A pattern that is not valid RE2 matches
// none here.
func (m *mergeView) matching(a applied, name string) [][]string {
	var next [][]string
	for _, loc := range a {
		patterns, _ := m.at(loc)["patternProperties"].(map[string]any)
		for _, p := range slices.Sorted(maps.Keys(patterns)) {
			if re := m.pattern(p); re != nil && re.MatchString(name) {
				next = append(next, child(child(loc, "patternProperties"), p))
			}
		}
	}
	return next
}

// matched reports whether a key of the patternProperties of s matches name.
// Which names a pattern matches that is not valid RE2 is not known, so it
// matches every one; it is DEF_SCHEMA_INVALID.
func (m *mergeView) matched(s map[string]any, name string) bool {
	patterns, _ := s["patternProperties"].(map[string]any)
	for p := range patterns {
		if re := m.pattern(p); re == nil || re.MatchString(name) {
			return true
		}
	}
	return false
}

// pattern compiles a key of patternProperties, nil if it is not valid RE2.
func (m *mergeView) pattern(p string) *regexp.Regexp {
	re, ok := m.patterns[p]
	if !ok {
		re, _ = regexp.Compile(p)
		m.patterns[p] = re
	}
	return re
}

// names returns the property names that a names, sorted.
func (m *mergeView) names(a applied) []string {
	set := map[string]bool{}
	for _, loc := range a {
		props, _ := m.at(loc)["properties"].(map[string]any)
		for name := range props {
			set[name] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// byName returns for each property that a names the subschemas that stating
// and matching return for it, and the steps this took. Most subschemas
// state only a few of the names, so it does not ask each for every name.
func (m *mergeView) byName(a applied) (map[string][][]string, int) {
	out, steps := map[string][][]string{}, 0
	for _, loc := range a {
		props, _ := m.at(loc)["properties"].(map[string]any)
		steps += len(props)
		for name := range props {
			out[name] = append(out[name], child(child(loc, "properties"), name))
		}
	}
	for _, loc := range a {
		s := m.at(loc)
		props, _ := s["properties"].(map[string]any)
		_, additional := s["additionalProperties"]
		patterns, _ := s["patternProperties"].(map[string]any)
		if !additional && len(patterns) == 0 {
			continue
		}
		steps += (1 + len(patterns)) * len(out)
		for name := range out {
			if _, ok := props[name]; !ok {
				out[name] = append(out[name], m.stating(applied{loc}, name)...)
			}
			out[name] = append(out[name], m.matching(applied{loc}, name)...)
		}
	}
	return out, steps
}

// others returns what applies to a property that a does not name and no
// pattern next to an additionalProperties matches.
func (m *mergeView) others(a applied) applied { return m.below(a, "additionalProperties") }

// items returns what applies to the elements of a list behind every
// prefixItems.
func (m *mergeView) items(a applied) applied { return m.below(a, "items") }

func (m *mergeView) below(a applied, keyword string) applied {
	return m.apply(m.holding(a, keyword)...)
}

// holding returns the subschemas that the subschemas a hold under a
// keyword.
func (m *mergeView) holding(a applied, keyword string) [][]string {
	var next [][]string
	for _, loc := range a {
		if _, ok := m.at(loc)[keyword]; ok {
			next = append(next, child(loc, keyword))
		}
	}
	return next
}

// prefixed returns how many elements of a list the longest prefixItems
// describes.
func (m *mergeView) prefixed(a applied) int {
	n := 0
	for _, loc := range a {
		prefix, _ := m.at(loc)["prefixItems"].([]any)
		n = max(n, len(prefix))
	}
	return n
}

// lengths returns the positions in a list from which the items of another
// one of a apply: those behind a prefixItems, or 0 without one, sorted.
func (m *mergeView) lengths(a applied) []int {
	var out []int
	for _, loc := range a {
		prefix, _ := m.at(loc)["prefixItems"].([]any)
		out = append(out, len(prefix))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// item returns what applies to the element i of a list. items applies to
// the elements that prefixItems next to it does not describe.
func (m *mergeView) item(a applied, i int) applied { return m.apply(m.behind(a, i)...) }

// behind returns the subschemas under items that the subschemas a apply to
// the element i of a list.
func (m *mergeView) behind(a applied, i int) [][]string {
	var next [][]string
	for _, loc := range a {
		s := m.at(loc)
		prefix, _ := s["prefixItems"].([]any)
		if _, ok := s["items"]; ok && i >= len(prefix) {
			next = append(next, child(loc, "items"))
		}
	}
	return next
}

// statement is a keyword of a subschema: its location and its value.
type statement struct {
	loc   []string
	value any
}

// statements returns what the subschemas a state for a keyword.
func (m *mergeView) statements(a applied, keyword string) []statement {
	var out []statement
	for _, loc := range a {
		if v, ok := m.at(loc)[keyword]; ok {
			out = append(out, statement{child(loc, keyword), v})
		}
	}
	return out
}

// stated returns the value that a states for a keyword: false if it states
// none, or values that contradict each other.
func (m *mergeView) stated(a applied, keyword string) (any, bool) {
	sts := m.statements(a, keyword)
	if len(sts) == 0 || !agree(keyword, sts) {
		return nil, false
	}
	return sts[0].value, true
}

func agree(keyword string, sts []statement) bool {
	return !slices.ContainsFunc(sts, func(s statement) bool { return !sameStatement(keyword, sts[0].value, s.value) })
}

// sameStatement reports whether two values of a keyword say the same: equal
// as in JSON Schema, and for type also a name and a list of only this name,
// and two lists of the same names in another order.
func sameStatement(keyword string, a, b any) bool {
	if keyword == "type" {
		return slices.Equal(typeSet(a), typeSet(b))
	}
	return source.Equal(a, b)
}

// typeSet returns the names in a type, sorted.
func typeSet(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, item := range t {
			name, _ := item.(string)
			out = append(out, name)
		}
		slices.Sort(out)
		return out
	}
	return nil
}

// ordered reports whether the values of a property have an order for min
// and max (spec 002, Supported types): those of an enum of only strings,
// only numbers or only booleans, and without an enum numbers, booleans and
// durations.
func (m *mergeView) ordered(a applied) bool {
	if v, ok := m.stated(a, "enum"); ok {
		values, _ := v.([]any)
		kinds := map[string]bool{}
		for _, item := range values {
			kinds[scalarKind(item)] = true
		}
		return len(kinds) <= 1 && !kinds[""]
	}
	v, _ := m.stated(a, "type")
	switch types := typeSet(v); {
	case len(types) == 0:
		return false
	case slices.Equal(types, []string{"string"}):
		xtype, _ := m.stated(a, "x-type")
		return xtype == "duration"
	case slices.Equal(types, []string{"boolean"}):
		return true
	default:
		return !slices.ContainsFunc(types, func(t string) bool { return t != "integer" && t != "number" })
	}
}

// scalarKind names the kind of a string, number or boolean, "" for any
// other value.
func scalarKind(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case nil, map[string]any, []any:
		return ""
	}
	return "number"
}

// mergeKeywords are the keywords that merging reads.
var mergeKeywords = []string{"x-merge", "x-type", "x-from", "type", "enum", "default"}

// followedKeywords are the keywords with subschemas, and $ref, that merging
// follows.
var followedKeywords = []string{"$ref", "additionalProperties", "allOf", "items", "properties"}

// unfollowedKeywords are the keywords with subschemas, and $dynamicRef,
// that merging does not follow, because what they lead to applies to a
// value only under a condition, only to some names or elements, or to no
// value at all. $defs is not one of them: a schema there applies to nothing
// unless a reference leads to it.
var unfollowedKeywords = []string{
	"$dynamicRef", "anyOf", "contains", "contentSchema", "dependentSchemas", "else", "if", "not", "oneOf",
	"patternProperties", "prefixItems", "propertyNames", "then", "unevaluatedItems", "unevaluatedProperties",
}

// next returns the subschemas that a keyword of the subschema s at loc
// holds or refers to.
func (m *mergeView) next(s map[string]any, loc []string, keyword string) [][]string {
	v, ok := s[keyword]
	switch {
	case !ok:
		return nil
	case slices.Contains(refKeywords, keyword):
		text, _ := v.(string)
		if target, problem := resolveRef(text, m.positions, m.anchors); problem == "" {
			return [][]string{target}
		}
		return nil
	case slices.Contains(schemaListKeyword, keyword):
		return listed(s, loc, keyword)
	case slices.Contains(schemaMapKeywords, keyword):
		named, _ := v.(map[string]any)
		var out [][]string
		for _, name := range slices.Sorted(maps.Keys(named)) {
			out = append(out, child(child(loc, keyword), name))
		}
		return out
	}
	return [][]string{child(loc, keyword)}
}

// MergeProblems checks the keywords of the configSchema that merging reads,
// which n, key and path name as in CompileConfig (spec 002, DEF_MERGE): one
// finding per keyword at fault, at its value, or at its key if the value is a map.
// Its message names the first of its problems in the order place,
// contradiction, type. A configSchema that applies more than maxApplied sets
// of subschemas to its values is one finding at key, because their number can
// grow exponentially with its length, and so is one more if its defaults are
// filled in more than maxFilled times.
func (cs *ConfigSchema) MergeProblems(n, key *source.Node, path string, units []finding.Unit, code finding.Code) []Violation {
	c := mergeCheck{
		checker: checker{locator: locator{root: n, start: key, base: path}, units: units, code: code},
		view:    newMergeView(cs.raw),
		found:   map[string]mergeProblem{},
		seen:    map[string]bool{},
		sets:    map[string]bool{},
		filled:  map[string]bool{},
	}
	c.unfollowed()
	c.follow(c.view.root(), true, whole{})
	if c.tooMany() {
		c.add([]string{}, key, "%s: combines its subschemas in more than %d ways, so how its properties are merged cannot be checked", path, maxApplied)
		return c.out
	}
	for _, k := range slices.Sorted(maps.Keys(c.found)) {
		p := c.found[k]
		c.add(p.loc, c.field(p.loc), "%s: %s", c.path(p.loc), p.text)
	}
	if c.brought > maxFilled {
		c.add([]string{}, key, "%s: its defaults bring in each other in more than %d ways, so a config cannot be filled in", path, maxFilled)
	}
	return c.out
}

// maxApplied bounds the sets of subschemas that MergeProblems follows. A
// configSchema needs about one per property.
const maxApplied = 5_000

// maxFilled bounds how often the defaults of a configSchema are filled in,
// each one counted with those that are filled in inside it. Defaults that
// lead to each other can bring in a factorial number of them.
const maxFilled = 5_000

type mergeCheck struct {
	checker
	view *mergeView
	// found is the problem to report per keyword, by its location.
	found map[string]mergeProblem
	// seen are the sets of subschemas followed, each once per reason why a
	// keyword has no effect there; sets are the same without the reasons.
	seen, sets map[string]bool
	// filled are the sets of the properties whose default is counted, and
	// brought is how many defaults they bring in, with themselves.
	filled  map[string]bool
	brought int
}

func (c *mergeCheck) tooMany() bool { return len(c.sets) > maxApplied }

type mergeRank int

const (
	rankPlace mergeRank = iota
	rankContradiction
	rankType
)

type mergeProblem struct {
	loc  []string
	rank mergeRank
	text string
}

func (c *mergeCheck) problem(loc []string, rank mergeRank, format string, args ...any) {
	k := locKey(loc)
	if p, ok := c.found[k]; ok && p.rank <= rank {
		return
	}
	c.found[k] = mergeProblem{loc, rank, fmt.Sprintf(format, args...)}
}

// unfollowed reports every x-merge and x-from that a path from the root
// reaches through a keyword that merging does not follow, whatever keywords
// come after it on the path, also if another path reaches it in an allowed
// way.
func (c *mergeCheck) unfollowed() {
	type step struct {
		loc     []string
		through string
	}
	queue := []step{{loc: []string{}}}
	seen := map[string]bool{}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		s := c.view.at(at.loc)
		k := fmt.Sprint(at.through != "", locKey(at.loc))
		if s == nil || seen[k] {
			continue
		}
		seen[k] = true
		if at.through != "" {
			for _, keyword := range []string{"x-merge", "x-from"} {
				if _, ok := s[keyword]; ok {
					c.problem(child(at.loc, keyword), rankPlace, "reached through %s, which merging does not follow", at.through)
				}
			}
		}
		for _, keyword := range followedKeywords {
			for _, next := range c.view.next(s, at.loc, keyword) {
				queue = append(queue, step{next, at.through})
			}
		}
		for _, keyword := range unfollowedKeywords {
			through := at.through
			if through == "" {
				through = keyword
			}
			for _, next := range c.view.next(s, at.loc, keyword) {
				queue = append(queue, step{next, through})
			}
		}
	}
}

// whole says why an x-merge or an x-from has no effect where the walk is,
// because it lies below something that is merged as a whole; "" if it has.
type whole struct{ merge, from string }

// follow checks what applies to one value: the configSchema itself, which
// is no property, or a property or the elements of a list, and everything
// below it.
func (c *mergeCheck) follow(a applied, root bool, in whole) {
	set := a.key()
	k := fmt.Sprintf("%t %q %q %s", root, in.merge, in.from, set)
	if len(a) == 0 || c.seen[k] || c.tooMany() {
		return
	}
	c.seen[k], c.sets[set] = true, true
	at := in
	if root {
		at = whole{"applies to the configSchema as a whole, which is no property", "applies to the configSchema as a whole, which is no property"}
	}
	for _, p := range []struct{ keyword, why string }{{"x-merge", at.merge}, {"x-from", at.from}} {
		if p.why == "" {
			continue
		}
		for _, st := range c.view.statements(a, p.keyword) {
			c.problem(st.loc, rankPlace, "%s", p.why)
		}
	}
	if !root {
		c.contradictions(a)
		c.types(a)
		if v, _ := c.view.stated(a, "x-merge"); v == "override" {
			in = in.below(whole{merge: "has no effect below a property with x-merge: override, which is merged as a whole"})
		}
		if v, _ := c.view.stated(a, "x-type"); v == "credential" {
			const why = "has no effect below a property with x-type: credential, which is merged as a whole"
			in = in.below(whole{why, why})
		}
	}
	for _, name := range c.view.names(a) {
		if c.tooMany() {
			return
		}
		p := c.view.property(a, name)
		if k := p.key(); !c.filled[k] {
			c.filled[k] = true
			c.fill(p, nil)
		}
		c.follow(p, false, in)
	}
	c.follow(c.view.others(a), false, in.below(whole{from: "has no effect below additionalProperties, where the keys are free"}))
	const why = "has no effect below items, because a list is merged as a whole"
	in = in.below(whole{why, why})
	c.follow(c.view.items(a), false, in)
	for i := range c.view.prefixed(a) {
		if c.tooMany() {
			return
		}
		c.follow(c.view.item(a, i), false, in)
	}
}

// fill counts the default of a property that is missing and those that are
// filled in inside it, as merging fills a config in (spec 002, Filling in).
// within are the defaults it lies in.
func (c *mergeCheck) fill(a applied, within []string) {
	sts := c.view.statements(a, "default")
	if len(sts) == 0 || slices.Contains(within, locKey(sts[0].loc)) {
		return
	}
	if c.brought++; c.brought > maxFilled {
		return
	}
	within = append(slices.Clone(within), locKey(sts[0].loc))
	var walk func(a applied, v any)
	walk = func(a applied, v any) {
		switch x := v.(type) {
		case map[string]any:
			for name, p := range x {
				walk(c.view.property(a, name), p)
			}
			for _, name := range c.view.names(a) {
				if _, ok := x[name]; !ok && c.brought <= maxFilled {
					c.fill(c.view.property(a, name), within)
				}
			}
		case []any:
			for i, item := range x {
				walk(c.view.item(a, i), item)
			}
		}
	}
	walk(a, sts[0].value)
}

// below adds the reasons of w to those that hold already, which stay.
func (in whole) below(w whole) whole {
	if in.merge == "" {
		in.merge = w.merge
	}
	if in.from == "" {
		in.from = w.from
	}
	return in
}

// contradictions reports each statement of a keyword that differs from the
// first one in the file for the same value.
func (c *mergeCheck) contradictions(a applied) {
	for _, keyword := range mergeKeywords {
		sts := c.view.statements(a, keyword)
		slices.SortStableFunc(sts, func(a, b statement) int {
			return finding.ComparePosition(position(c.value(a.loc)), position(c.value(b.loc)))
		})
		for _, st := range sts {
			if !sameStatement(keyword, sts[0].value, st.value) {
				c.problem(st.loc, rankContradiction, "contradicts %s, which applies to the same value", c.path(sts[0].loc))
			}
		}
	}
}

// types reports an x-merge that the type of the property does not support.
// It is not checked if the type is open because type, enum or x-type
// contradict each other.
func (c *mergeCheck) types(a applied) {
	for _, keyword := range []string{"type", "enum", "x-type"} {
		if !agree(keyword, c.view.statements(a, keyword)) {
			return
		}
	}
	xtype, _ := c.view.stated(a, "x-type")
	t, _ := c.view.stated(a, "type")
	for _, st := range c.view.statements(a, "x-merge") {
		switch mode := st.value; {
		case mode == "override":
		case xtype == "credential":
			c.problem(st.loc, rankType, "a property with x-type: credential allows only override")
		case mode == "intersect" && !slices.Equal(typeSet(t), []string{"array"}):
			c.problem(st.loc, rankType, "intersect needs type: array")
		case mode != "intersect" && !c.view.ordered(a):
			c.problem(st.loc, rankType, "%s needs values with an order: type integer, number or boolean, type string with x-type: duration, or an enum of only strings, only numbers or only booleans", mode)
		}
	}
}
