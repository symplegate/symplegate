// Package selector reads and matches the expressions of a label selector
// (spec 002, Selectors), which policy bindings, rulesets and gateways use.
package selector

import (
	"slices"
	"strings"

	"github.com/andreaseri/gatewright/internal/model"
)

// The built-in labels, which every API has and no team can set.
const (
	// Prefix is the prefix of their keys, which no other label may have.
	Prefix = "gatewright.org/"
	// Group is the path of the group that owns the API.
	Group = Prefix + "group"
	// API is the name of the API.
	API = Prefix + "api"
	// Version is the version in the name of the API, v1 without one.
	Version = Prefix + "version"
)

// BuiltIn reports whether a key is that of a built-in label.
func BuiltIn(key string) bool { return key == Group || key == API || key == Version }

// Op is the operator of an expression.
type Op int

const (
	// In matches a label with one of the values. A value alone is its short
	// form.
	In Op = iota + 1
	// NotIn matches a missing label, too, like notin in Kubernetes.
	NotIn
	Exists
	DoesNotExist
	// Under matches the groups and the groups below them. Only the label
	// Group takes it.
	Under
)

// Expression is what a selector demands of one label.
type Expression struct {
	Op Op
	// Values are the values of In, NotIn and Under as written, group paths
	// without their leading "/".
	Values []string
}

// lists are the operators with a list of values.
var lists = map[string]Op{"In": In, "NotIn": NotIn, "Under": Under}

// Parse reads the expression for a label key: false for another form, for
// Under with another key than Group, and for a value that is no name or,
// for Group, no group path. Spaces around the expression, its brackets,
// commas and values are ignored, other white space is not.
func Parse(key, text string) (Expression, bool) {
	text = trim(text)
	switch text {
	case "Exists":
		return Expression{Op: Exists}, true
	case "DoesNotExist":
		return Expression{Op: DoesNotExist}, true
	}
	name, rest, list := strings.Cut(text, "[")
	if !list {
		v, ok := value(key, text)
		if !ok {
			return Expression{}, false
		}
		return Expression{In, []string{v}}, true
	}
	op, ok := lists[trim(name)]
	inner, closed := strings.CutSuffix(rest, "]")
	if !ok || !closed || op == Under && key != Group {
		return Expression{}, false
	}
	e := Expression{Op: op}
	for _, item := range strings.Split(inner, ",") {
		v, ok := value(key, item)
		if !ok {
			return Expression{}, false
		}
		e.Values = append(e.Values, v)
	}
	return e, true
}

func trim(s string) string { return strings.Trim(s, " ") }

// value reads one value of the label key.
func value(key, text string) (string, bool) {
	text = trim(text)
	if key == Group {
		return model.ParseGroupPath(text)
	}
	return text, model.ValidName(text)
}

// Matches reports whether the expression selects an API with the label set
// to value, or without the label if it is not set.
func (e Expression) Matches(value string, set bool) bool {
	switch e.Op {
	case In:
		return set && slices.Contains(e.Values, value)
	case NotIn:
		return !set || !slices.Contains(e.Values, value)
	case Exists:
		return set
	case DoesNotExist:
		return !set
	case Under:
		return set && slices.ContainsFunc(e.Values, func(g string) bool { return model.Within(value, g) })
	}
	return false
}
