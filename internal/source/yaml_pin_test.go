package source

// These tests pin the behaviour of go.yaml.in/yaml/v4 that the loader of
// spec 001 relies on. A failure after a library update means the loader, or
// a sentence of specs/001-resource-model/spec.md, has to be revisited.

import (
	"errors"
	"io"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// loadAll reads every document of in with the loop the loader uses.
func loadAll(t *testing.T, in string) ([]*yaml.Node, error) {
	t.Helper()
	l, err := yaml.NewLoader(strings.NewReader(in))
	if err != nil {
		t.Fatalf("NewLoader: %v", err)
	}
	var docs []*yaml.Node
	for {
		var n yaml.Node
		err := l.Load(&n)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return docs, err
		}
		docs = append(docs, &n)
	}
}

// root returns the single top-level value of a one-document input.
func root(t *testing.T, in string) *yaml.Node {
	t.Helper()
	docs, err := loadAll(t, in)
	if err != nil {
		t.Fatalf("load %q: %v", in, err)
	}
	if len(docs) != 1 || docs[0].Kind != yaml.DocumentNode || len(docs[0].Content) != 1 {
		t.Fatalf("load %q: want one document with one child, got %d documents", in, len(docs))
	}
	return docs[0].Content[0]
}

// value returns the value node of key in a mapping node.
func value(t *testing.T, m *yaml.Node, key string) *yaml.Node {
	t.Helper()
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	t.Fatalf("key %q not found", key)
	return nil
}

func TestYAMLDocuments(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		roots []string // ShortTag of the root of each document
		lines []int    // line of each document node
	}{
		{name: "empty input", in: ""},
		{name: "only a comment", in: "# nothing\n"},
		{name: "lone marker", in: "---\n", roots: []string{"!!null"}, lines: []int{1}},
		{name: "trailing marker", in: "a: 1\n---\n", roots: []string{"!!map", "!!null"}, lines: []int{1, 2}},
		{name: "two documents", in: "a: 1\n---\nb: 2\n", roots: []string{"!!map", "!!map"}, lines: []int{1, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := loadAll(t, tt.in)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if len(docs) != len(tt.roots) {
				t.Fatalf("got %d documents, want %d", len(docs), len(tt.roots))
			}
			for i, d := range docs {
				if d.Kind != yaml.DocumentNode {
					t.Errorf("document %d: kind %v, want DocumentNode", i, d.Kind)
				}
				if got := d.Content[0].ShortTag(); got != tt.roots[i] {
					t.Errorf("document %d: root tag %s, want %s", i, got, tt.roots[i])
				}
				if d.Line != tt.lines[i] || d.Column != 1 {
					t.Errorf("document %d: position %d:%d, want %d:1", i, d.Line, d.Column, tt.lines[i])
				}
			}
		})
	}
}

// yaml.Load requires exactly one document, which is why the loader uses the
// Loader loop instead.
func TestYAMLLoadRequiresOneDocument(t *testing.T) {
	for _, in := range []string{"", "a: 1\n---\nb: 2\n"} {
		var n yaml.Node
		if err := yaml.Load([]byte(in), &n); err == nil {
			t.Errorf("yaml.Load(%q) returned no error", in)
		}
	}
}

// yaml.Unmarshal reads only the first document and drops the rest silently.
func TestYAMLUnmarshalIgnoresLaterDocuments(t *testing.T) {
	var v map[string]any
	if err := yaml.Unmarshal([]byte("a: 1\n---\nb: 2\n"), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(v) != 1 || v["a"] != 1 {
		t.Errorf("got %v, want only the first document", v)
	}
}

func TestYAMLSyntaxErrorIsLoadErrorWithPosition(t *testing.T) {
	tests := []struct {
		in           string
		line, column int
	}{
		{in: "a: b: c\n", line: 1, column: 5},
		{in: "a: [1,\n", line: 2, column: 1},
		{in: "\tkey: 1\n", line: 1, column: 1},
		{in: "a: *missing\n", line: 1, column: 4},
	}
	for _, tt := range tests {
		_, err := loadAll(t, tt.in)
		var le *yaml.LoadError
		if !errors.As(err, &le) {
			t.Errorf("%q: error %T (%v), want *yaml.LoadError", tt.in, err, err)
			continue
		}
		if le.Mark.Line != tt.line || le.Mark.Column != tt.column {
			t.Errorf("%q: mark %d:%d, want %d:%d", tt.in, le.Mark.Line, le.Mark.Column, tt.line, tt.column)
		}
		if le.Message == "" {
			t.Errorf("%q: empty message", tt.in)
		}
	}
}

// The library checks duplicate keys only when it decodes into Go values, so
// the loader must find them itself.
func TestYAMLDuplicateKeysAreNotReportedForNodes(t *testing.T) {
	m := root(t, "a: 1\na: 2\n")
	if len(m.Content) != 4 {
		t.Fatalf("mapping has %d content nodes, want 4", len(m.Content))
	}
}

// Positions are 1-based and the value node carries the position that spec 001
// shows in its example finding (orders-app.invoices.yaml:6:9).
func TestYAMLPositions(t *testing.T) {
	in := "apiVersion: gatewright.org/v1alpha1\n" +
		"kind: Contract\n" +
		"spec:\n" +
		"  client: sales/orders:orders-app\n" +
		"  api: billing:invoices\n" +
		"  plan: platinum\n"
	spec := value(t, root(t, in), "spec")
	key, val := spec.Content[4], spec.Content[5]
	if key.Value != "plan" || key.Line != 6 || key.Column != 3 {
		t.Errorf("key %q at %d:%d, want plan at 6:3", key.Value, key.Line, key.Column)
	}
	if val.Line != 6 || val.Column != 9 {
		t.Errorf("value at %d:%d, want 6:9", val.Line, val.Column)
	}
}

// Columns count characters, not bytes: counted in bytes, b would be at 15.
func TestYAMLColumnsCountCharacters(t *testing.T) {
	m := root(t, "{a: \"äöü\", b: 1}\n")
	b := m.Content[2]
	if b.Value != "b" || b.Column != 12 {
		t.Errorf("key %q at column %d, want b at column 12", b.Value, b.Column)
	}
}

// The converter maps scalars by tag; dates keep their text, and words such as
// off or yes stay strings.
func TestYAMLScalarTags(t *testing.T) {
	tests := []struct {
		in, tag, value string
	}{
		{in: "2027-12-31", tag: "!!timestamp", value: "2027-12-31"},
		{in: "2027-1-5", tag: "!!timestamp", value: "2027-1-5"},
		{in: "2027-02-30", tag: "!!str", value: "2027-02-30"},
		{in: "'2027-12-31'", tag: "!!str", value: "2027-12-31"},
		{in: "true", tag: "!!bool", value: "true"},
		{in: "off", tag: "!!str", value: "off"},
		{in: "yes", tag: "!!str", value: "yes"},
		{in: "no", tag: "!!str", value: "no"},
		{in: "1s", tag: "!!str", value: "1s"},
		{in: "1.0.0", tag: "!!str", value: "1.0.0"},
		{in: "0755", tag: "!!int", value: "0755"},
		{in: "1e3", tag: "!!float", value: "1e3"},
		{in: "1.0", tag: "!!float", value: "1.0"},
		{in: "9223372036854775808", tag: "!!int", value: "9223372036854775808"},
		{in: "99999999999999999999", tag: "!!float", value: "99999999999999999999"},
		{in: ".inf", tag: "!!float", value: ".inf"},
		{in: "~", tag: "!!null", value: "~"},
		{in: "", tag: "!!null", value: ""},
	}
	for _, tt := range tests {
		v := value(t, root(t, "k: "+tt.in+"\n"), "k")
		if v.Kind != yaml.ScalarNode || v.ShortTag() != tt.tag || v.Value != tt.value {
			t.Errorf("%q: kind %v tag %s value %q, want scalar %s %q", tt.in, v.Kind, v.ShortTag(), v.Value, tt.tag, tt.value)
		}
	}
}

// Numbers are converted by decoding the single scalar node.
func TestYAMLNumberDecoding(t *testing.T) {
	tests := []struct {
		in   string
		want any
	}{
		{in: "8", want: 8},
		{in: "9223372036854775808", want: uint64(9223372036854775808)},
		{in: "0755", want: 493},
		{in: "1e3", want: float64(1000)},
		{in: "1.0", want: float64(1)},
	}
	for _, tt := range tests {
		var got any
		if err := value(t, root(t, "k: "+tt.in+"\n"), "k").Decode(&got); err != nil {
			t.Fatalf("%q: %v", tt.in, err)
		}
		if got != tt.want {
			t.Errorf("%q: got %T(%v), want %T(%v)", tt.in, got, got, tt.want, tt.want)
		}
	}
}

// The library leaves these constructs in the node tree unresolved; the
// loader's walk has to recognise each of them.
func TestYAMLConstructsLeftInTheTree(t *testing.T) {
	t.Run("anchor and alias", func(t *testing.T) {
		m := root(t, "a: &x {k: 1}\nb: *x\n")
		if a := value(t, m, "a"); a.Anchor != "x" {
			t.Errorf("anchor %q, want x", a.Anchor)
		}
		if b := value(t, m, "b"); b.Kind != yaml.AliasNode || b.Alias == nil {
			t.Errorf("kind %v alias %v, want AliasNode with target", b.Kind, b.Alias)
		}
	})
	t.Run("merge key", func(t *testing.T) {
		m := root(t, "<<: {a: 1}\n")
		if k := m.Content[0]; k.Tag != "!!merge" {
			t.Errorf("plain << has tag %q, want !!merge", k.Tag)
		}
		q := root(t, "'<<': 1\n")
		if k := q.Content[0]; k.Tag != "!!str" {
			t.Errorf("quoted << has tag %q, want !!str", k.Tag)
		}
	})
	t.Run("explicit tag", func(t *testing.T) {
		v := value(t, root(t, "k: !!str 5\n"), "k")
		if v.Style&yaml.TaggedStyle == 0 {
			t.Errorf("!!str 5: style %v has no TaggedStyle", v.Style)
		}
		c := value(t, root(t, "k: !custom x\n"), "k")
		if c.Style&yaml.TaggedStyle == 0 || c.Tag != "!custom" {
			t.Errorf("!custom x: style %v tag %q", c.Style, c.Tag)
		}
	})
	t.Run("non-scalar key", func(t *testing.T) {
		m := root(t, "? [a]\n: 1\n")
		if k := m.Content[0]; k.Kind != yaml.SequenceNode {
			t.Errorf("key kind %v, want SequenceNode", k.Kind)
		}
	})
	t.Run("non-specific tag", func(t *testing.T) {
		v := value(t, root(t, "k: ! 5\n"), "k")
		if v.Tag != "!" || v.Style&yaml.TaggedStyle != 0 {
			t.Errorf("! 5: tag %q style %v, want tag ! without TaggedStyle", v.Tag, v.Style)
		}
	})
}

// An XML document is one plain scalar to the library, without an error, so
// internal/document detects XML before it tries YAML.
func TestYAMLReadsXMLAsAScalar(t *testing.T) {
	n := root(t, "<?xml version=\"1.0\"?>\n<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\">\n  <xs:include schemaLocation=\"a.xsd\"/>\n</xs:schema>\n")
	if n.Kind != yaml.ScalarNode {
		t.Errorf("kind %v, want a scalar", n.Kind)
	}
}

// The library rejects some JSON, such as a surrogate pair written as two
// escapes, so internal/document reads JSON with encoding/json first.
func TestYAMLRejectsSomeJSON(t *testing.T) {
	if _, err := loadAll(t, `{"x": "\ud83d\ude00"}`); err == nil {
		t.Error("the library read a surrogate pair written as two escapes")
	}
}
