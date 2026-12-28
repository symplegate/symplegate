// Package merge merges the override of one environment into a group (spec
// 001, GroupOverride and Overrides) and the overrides of a gateway into it
// (spec 011, Values per environment). The merged tree is built from the nodes
// of both files, so that every value keeps the file, line and column it
// came from.
package merge

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/source"
)

// The codes of the merge.
var (
	CodeEnvironment = finding.Define("OVERRIDE_ENVIRONMENT", finding.Error, "A `GroupOverride` or `GatewayOverride` names an environment that does not exist.")
	CodeStructure   = finding.Define("OVERRIDE_STRUCTURE", finding.Error, "An override adds a key that its group lacks, changes the shape of a value, or changes a field that cannot differ per environment.")
)

// Problem is a part of an override that breaks a merge rule
// (OVERRIDE_STRUCTURE). It is left out; the rest of the override is merged.
type Problem struct {
	Node    *source.Node
	Message string
}

// Options say which parts of the two documents a SCHEMA finding leaves out.
// Locations start at the root of the document, so with "spec".
type Options struct {
	BaseUnknown     func(location []string) bool
	OverrideUnknown func(location []string) bool
}

// Merge merges the spec of an override into the spec of a group: maps are
// merged recursively, single values are replaced, lists are replaced as a
// whole and keep their length, and every value keeps its kind. Every key of
// the override must exist in the group, except credential, credential.path
// and credential.version of a client and upstreamTls.clientCertificate.version
// of an API. A route's drop and an API's environments and lifecycle cannot
// change. A part that a SCHEMA finding leaves out of either document is not
// merged and not checked: the group keeps its own. Inside an item of a list
// of the override, which replaces the group's item as a whole, such a part
// is only not checked; it is unknown in the result anyway. Neither input is
// changed.
func Merge(base, override *source.Node, o Options) (*source.Node, []Problem) {
	m := &merger{o: o}
	if m.o.BaseUnknown == nil {
		m.o.BaseUnknown = never
	}
	if m.o.OverrideUnknown == nil {
		m.o.OverrideUnknown = never
	}
	if override == nil {
		return base, nil
	}
	if base == nil {
		base = &source.Node{Kind: source.Mapping, Tag: "!!map"}
	}
	merged := m.merge(base, override, []string{"spec"}, "")
	return merged, m.problems
}

// Values merges the spec of a GatewayOverride into that of its Gateway, or
// into the result of an earlier merge: maps are merged recursively, single
// values, lists and the kubernetes.credentialsVolume are replaced as a
// whole, and a key need not exist. A part that a SCHEMA finding leaves out
// of either document is not merged. It also returns the locations of the
// values it replaced. Neither input is changed.
func Values(base, override *source.Node, o Options) (merged *source.Node, replaced [][]string) {
	var merge func(base, over *source.Node, location []string) *source.Node
	merge = func(base, over *source.Node, location []string) *source.Node {
		if o.BaseUnknown(location) || o.OverrideUnknown(location) {
			return base
		}
		volume := slices.Equal(location, []string{"spec", "kubernetes", "credentialsVolume"})
		if volume || over.Kind != source.Mapping || base.Kind != source.Mapping {
			replaced = append(replaced, location)
			return over
		}
		out := &source.Node{Kind: source.Mapping, Tag: base.Tag, File: base.File, Line: base.Line, Column: base.Column, Content: slices.Clone(base.Content)}
		for i := 0; i+1 < len(over.Content); i += 2 {
			k, v := over.Content[i], over.Content[i+1]
			l := child(location, k.Value)
			switch j := keyIndex(out, k.Value); {
			case o.OverrideUnknown(l):
			case j >= 0:
				out.Content[j+1] = merge(out.Content[j+1], v, l)
			case !o.BaseUnknown(l):
				out.Content = append(out.Content, k, v)
			}
		}
		return out
	}
	if base == nil || override == nil {
		return base, nil
	}
	return merge(base, override, []string{"spec"}), replaced
}

func never([]string) bool { return false }

type merger struct {
	o        Options
	problems []Problem
}

func (m *merger) problem(n *source.Node, format string, args ...any) {
	m.problems = append(m.problems, Problem{Node: n, Message: fmt.Sprintf(format, args...)})
}

// merge merges over into base at location; path names it in messages.
func (m *merger) merge(base, over *source.Node, location []string, path string) *source.Node {
	if m.o.BaseUnknown(location) || m.o.OverrideUnknown(location) {
		return base
	}
	if frozen(location) {
		if !source.Equal(plain(base), plain(over)) {
			m.problem(over, "%s: an override cannot change it", path)
		}
		return base
	}
	if over.Kind != base.Kind {
		m.problem(over, "%s: must be %s, as in the Group", path, kindName(base))
		return base
	}
	switch over.Kind {
	case source.Mapping:
		return m.mapping(base, over, location, path)
	case source.Sequence:
		if len(over.Content) != len(base.Content) {
			m.problem(over, "%s: has %s and the Group %s; an override keeps the length of a list", path, count(len(over.Content)), count(len(base.Content)))
			return base
		}
		if isRoutes(location) {
			return m.routes(base, over, location, path)
		}
		return items(over)
	}
	return over
}

// items returns the list of the override, of the same length as that of
// the group. An item that a SCHEMA finding leaves out of either document
// stays unknown at its location, and the item of the group does not take
// its place, so that no other item of the override changes its meaning.
func items(over *source.Node) *source.Node {
	return &source.Node{Kind: over.Kind, Tag: over.Tag, File: over.File, Line: over.Line, Column: over.Column, Content: slices.Clone(over.Content)}
}

func (m *merger) mapping(base, over *source.Node, location []string, path string) *source.Node {
	out := &source.Node{Kind: source.Mapping, Tag: base.Tag, File: base.File, Line: base.Line, Column: base.Column, Content: slices.Clone(base.Content)}
	for i := 0; i+1 < len(over.Content); i += 2 {
		k, v := over.Content[i], over.Content[i+1]
		l, p := child(location, k.Value), join(path, k.Value)
		if m.o.OverrideUnknown(l) {
			continue
		}
		j := keyIndex(out, k.Value)
		switch {
		case j >= 0:
			out.Content[j+1] = m.merge(out.Content[j+1], v, l, p)
		case m.o.BaseUnknown(l):
		case mayAdd(l):
			out.Content = append(out.Content, k, v)
		default:
			m.problem(k, "%s: does not exist in the Group; an override cannot add it", p)
		}
	}
	return out
}

// routes merges the routes of an API, a list of equal length: the routes of
// the override replace those of the group, but each keeps the drop of the
// route at its position in the group.
func (m *merger) routes(base, over *source.Node, location []string, path string) *source.Node {
	out := items(over)
	for i, item := range over.Content {
		l := child(location, strconv.Itoa(i))
		if m.o.OverrideUnknown(l) || m.o.BaseUnknown(l) || item.Kind != source.Mapping || base.Content[i].Kind != source.Mapping {
			continue
		}
		bk, bv := base.Content[i].Entry("drop")
		ok, ov := item.Entry("drop")
		p := path + "[" + strconv.Itoa(i) + "]"
		switch {
		case bv == nil && ov == nil, bv != nil && ov != nil && source.Equal(plain(bv), plain(ov)):
			continue
		case bv == nil:
			m.problem(ok, "%s.drop: does not exist in the Group; an override cannot add it", p)
		case ov == nil:
			m.problem(firstKey(item), "%s: drop is missing; an override cannot change it", p)
		default:
			m.problem(ov, "%s.drop: an override cannot change it", p)
		}
		out.Content[i] = withDrop(item, bk, bv)
	}
	return out
}

// withDrop returns a copy of a route with the drop of the group.
func withDrop(route, key, value *source.Node) *source.Node {
	out := *route
	out.Content = nil
	for i := 0; i+1 < len(route.Content); i += 2 {
		if route.Content[i].Value != "drop" {
			out.Content = append(out.Content, route.Content[i], route.Content[i+1])
		}
	}
	if key != nil {
		out.Content = append(out.Content, key, value)
	}
	return &out
}

// frozen reports whether the value at location cannot change in an
// override: an API's environments and the fields of its lifecycle.
func frozen(location []string) bool {
	switch {
	case len(location) == 4 && location[1] == "apis" && location[3] == "environments":
		return true
	case len(location) == 5 && location[1] == "apis" && location[3] == "lifecycle":
		return true
	}
	return false
}

func isRoutes(location []string) bool {
	return len(location) == 4 && location[1] == "apis" && location[3] == "routes"
}

// mayAdd reports whether an override may add the key at location although
// the group lacks it: credential, credential.path and credential.version of
// a client, and upstreamTls.clientCertificate.version of an API, because
// they are values of one environment's secret store.
func mayAdd(location []string) bool {
	switch {
	case len(location) >= 4 && location[1] == "clients" && location[3] == "credential":
		return len(location) == 4 || (len(location) == 5 && (location[4] == "path" || location[4] == "version"))
	case len(location) == 6 && location[1] == "apis":
		return location[3] == "upstreamTls" && location[4] == "clientCertificate" && location[5] == "version"
	}
	return false
}

func count(n int) string {
	if n == 1 {
		return "1 item"
	}
	return strconv.Itoa(n) + " items"
}

func kindName(n *source.Node) string {
	switch n.Kind {
	case source.Mapping:
		return "a map"
	case source.Sequence:
		return "a list"
	}
	return "a single value"
}

func plain(n *source.Node) any {
	v, _ := n.Plain()
	return v
}

func keyIndex(n *source.Node, key string) int {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// firstKey is where a finding about a list item that lacks a field points:
// its first key (spec 001, Findings).
func firstKey(item *source.Node) *source.Node {
	if item.Kind == source.Mapping && len(item.Content) > 0 {
		return item.Content[0]
	}
	return item
}

func child(location []string, token string) []string {
	out := make([]string, len(location), len(location)+1)
	copy(out, location)
	return append(out, token)
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}
