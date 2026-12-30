// Package source reads YAML into a tree in which every node knows its file,
// line and column. It is the only package of the validate pipeline that
// imports the YAML library.
//
// Resource files use plain YAML (spec 001, Inputs): Parse reports anchors,
// aliases, merge keys, explicit tags, duplicate and non-scalar keys as
// problems, because the library leaves them in a node tree unchecked.
package source

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Kind is the kind of a node.
type Kind int

const (
	Scalar Kind = iota + 1
	Mapping
	Sequence
)

// Node is one node of a document. A mapping holds its keys and values in
// Content as key, value, key, value; a sequence holds its items.
type Node struct {
	Kind Kind
	// Tag is the resolved tag of a scalar: !!str, !!int, !!float, !!bool,
	// !!null or !!timestamp.
	Tag string
	// Value is the text of a scalar.
	Value string
	// File is the file as written in findings.
	File    string
	Line    int
	Column  int
	Content []*Node
	// Alias is the node an alias refers to, nil for any other node. An
	// alias is a !!null scalar itself. Text and Plain read an alias of a
	// scalar as that scalar, as a value and, in Plain, as a key; this
	// matters only in a file that LOAD_YAML leaves out (spec 001, Messages
	// and secrets), the only resource file with aliases. An alias of a map
	// or a list stays empty for them, so that aliases cannot expand without
	// bound. Entry compares keys as written: the load stage reads every
	// YAML file with it, data files too, which may use aliases, and tells
	// a resource from a data file by its keys. The readers of data files
	// follow every alias.
	Alias *Node
	// decoded is the value of an !!int, !!float or !!bool scalar as the
	// library decodes it, or an error if it cannot.
	decoded    any
	decodedErr error
}

// Get returns the value of key in a mapping, or nil.
func (n *Node) Get(key string) *Node {
	_, v := n.Entry(key)
	return v
}

// Entry returns the key node and the value of key in a mapping, or nils.
func (n *Node) Entry(key string) (*Node, *Node) {
	if n == nil || n.Kind != Mapping {
		return nil, nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i], n.Content[i+1]
		}
	}
	return nil, nil
}

// Resolved returns the scalar an alias of a scalar refers to, n itself for
// any other node.
func (n *Node) Resolved() *Node {
	if n != nil && n.Alias != nil && n.Alias.Kind == Scalar {
		return n.Alias
	}
	return n
}

// Text returns the value of a string scalar, and whether n is one. A date
// counts as a string, as in the schema stage.
func (n *Node) Text() (string, bool) {
	n = n.Resolved()
	if n == nil || n.Kind != Scalar || (n.Tag != "!!str" && n.Tag != "!!timestamp") {
		return "", false
	}
	return n.Value, true
}

// Document is one non-empty document of a file.
type Document struct {
	Root *Node
	// Line and Column are where the document starts.
	Line   int
	Column int
}

// Problem is a reason why a file is not plain, valid YAML.
type Problem struct {
	Line    int
	Column  int
	Message string
	// Valid is true for an anchor, an alias, an explicit tag or a merge
	// key: valid YAML that a resource file must not use, but a data file
	// may.
	Valid bool
}

// Parse reads every document of data. Empty documents are skipped. A syntax
// error ends the file: Parse returns the problem and no documents. Other
// problems are returned with the documents; the caller leaves the file out
// if there are any.
func Parse(file string, data []byte) (docs []*Document, problems []Problem) {
	defer func() {
		if recover() != nil {
			docs, problems = nil, []Problem{{Line: 1, Column: 1, Message: "the YAML parser failed on this file"}}
		}
	}()
	l, err := yaml.NewLoader(bytes.NewReader(data))
	if err != nil {
		return nil, []Problem{{Line: 1, Column: 1, Message: "the file cannot be read as YAML"}}
	}
	for {
		var n yaml.Node
		err := l.Load(&n)
		if errors.Is(err, io.EOF) {
			return docs, problems
		}
		if err != nil {
			return nil, []Problem{syntaxProblem(err)}
		}
		if len(n.Content) != 1 {
			continue
		}
		root := n.Content[0]
		if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" && root.Value == "" && root.Style&yaml.TaggedStyle == 0 && root.Tag != "!" && root.Anchor == "" {
			continue // an empty document, such as the one after a trailing ---; an explicit null is a document
		}
		c := converter{file: file, anchored: map[*yaml.Node]*Node{}}
		docs = append(docs, &Document{Root: c.node(root), Line: n.Line, Column: n.Column})
		problems = append(problems, c.problems...)
	}
}

// syntaxProblem turns a library error into a problem without its text,
// which may quote the content (spec 001, Messages and secrets).
func syntaxProblem(err error) Problem {
	line, column := 1, 1
	var le *yaml.LoadError
	if errors.As(err, &le) && le.Mark.Line > 0 {
		line, column = le.Mark.Line, max(le.Mark.Column, 1)
	}
	return Problem{Line: line, Column: column, Message: "the file is not valid YAML"}
}

type converter struct {
	file     string
	problems []Problem
	// anchored holds the converted node of every anchored node so far.
	anchored map[*yaml.Node]*Node
}

func (c *converter) problem(n *yaml.Node, format string, args ...any) {
	c.problems = append(c.problems, Problem{Line: n.Line, Column: n.Column, Message: fmt.Sprintf(format, args...)})
}

// notPlain records valid YAML that a resource file must not use.
func (c *converter) notPlain(n *yaml.Node, message string) {
	c.problems = append(c.problems, Problem{Line: n.Line, Column: n.Column, Message: message, Valid: true})
}

// decimal is the form in which the library takes a text for a decimal number.
var decimal = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$`)

// tooLarge reports whether a plain scalar is a number that fits into no type
// of the library, which then reads it as a text: a decimal number beyond
// float64, or an integer in another base beyond 64 bits.
func tooLarge(text string) bool {
	if strings.HasPrefix(text, "_") {
		return false
	}
	if !strings.HasPrefix(text, ".") {
		text = strings.ReplaceAll(text, "_", "")
	}
	_, err := strconv.ParseInt(text, 0, 64)
	if decimal.MatchString(text) {
		_, err = strconv.ParseFloat(text, 64)
	}
	return errors.Is(err, strconv.ErrRange)
}

// node converts a library node and records what plain YAML does not allow.
// It never follows an alias.
func (c *converter) node(n *yaml.Node) *Node {
	out := &Node{File: c.file, Line: n.Line, Column: n.Column}
	if n.Anchor != "" {
		c.notPlain(n, "anchors are not allowed")
		c.anchored[n] = out
	}
	if n.Style&yaml.TaggedStyle != 0 || n.Tag == "!" {
		c.notPlain(n, "explicit tags are not allowed")
	}
	switch n.Kind {
	case yaml.AliasNode:
		c.notPlain(n, "aliases are not allowed")
		out.Kind = Scalar
		out.Tag = "!!null"
		out.Alias = c.anchored[n.Alias]
	case yaml.ScalarNode:
		out.Kind = Scalar
		out.Tag = n.ShortTag()
		out.Value = n.Value
		switch out.Tag {
		case "!!int", "!!float", "!!bool":
			out.decodedErr = n.Decode(&out.decoded)
		case "!!str":
			if n.Style == 0 && tooLarge(n.Value) {
				out.Tag, out.decodedErr = "!!float", strconv.ErrRange
			}
		}
	case yaml.SequenceNode:
		out.Kind = Sequence
		for _, item := range n.Content {
			out.Content = append(out.Content, c.node(item))
		}
	case yaml.MappingNode:
		out.Kind = Mapping
		first := map[string]*yaml.Node{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			switch {
			case k.Kind == yaml.AliasNode:
				// reported as an alias by c.node(k)
			case k.Kind != yaml.ScalarNode:
				c.problem(k, "a map key must be a scalar")
			case k.Tag == "!!merge":
				c.notPlain(k, "merge keys are not allowed")
			case first[k.Value] != nil:
				// The key is not named: it may lie below a credential
				// property, which the load stage cannot know.
				f := first[k.Value]
				c.problem(k, "duplicate key; the first is at line %d, column %d", f.Line, f.Column)
			default:
				first[k.Value] = k
			}
			out.Content = append(out.Content, c.node(k), c.node(v))
		}
	}
	return out
}
