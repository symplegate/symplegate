// Package document lists the files a document refers to (spec 001, Files):
// $ref in YAML and JSON, location and schemaLocation of import and include
// in WSDL and XML Schema, schemaLocation of redefine in XML Schema, and the
// entries of extends in rule files. The format is detected from the
// content, not from the field that names the document or the name of its
// file. A document that cannot be parsed refers to nothing. Spec 009 extends
// the package.
package document

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/symplegate/symplegate/internal/source"
)

// The namespaces in which import and include refer to files, and the one in
// which redefine does as well.
var namespaces = map[string]bool{
	"http://schemas.xmlsoap.org/wsdl/": true, // WSDL 1.1
	"http://www.w3.org/ns/wsdl":        true, // WSDL 2.0
	nsXMLSchema:                        true,
}

const nsXMLSchema = "http://www.w3.org/2001/XMLSchema"

// refers reports whether an element refers to files: import and include in
// the namespaces above, and redefine of XML Schema.
func refers(name xml.Name) bool {
	switch name.Local {
	case "import", "include":
		return namespaces[name.Space]
	case "redefine":
		return name.Space == nsXMLSchema
	}
	return false
}

// bom is the byte-order mark of UTF-8.
var bom = []byte{0xEF, 0xBB, 0xBF}

// References returns the paths a document refers to, each once and in a
// fixed order: every $ref in pre-order, the $ref of a map before those
// below it and otherwise as written, then the entries of extends. Each
// $ref with a string value counts, also the first of two equal keys and one
// whose value is a YAML alias of a string. A $ref
// and an XML location are URI references: what follows # or ? is cut off
// and %-escapes are decoded. An entry of extends is a plain path. A reference
// with a scheme or a leading //, one that names the document itself, and
// one with a % that is not followed by two hex digits name nothing and are
// left out. The paths are not resolved: whether one leads outside the
// input, through a link or to a file that exists is for the caller.
func References(data []byte) []string {
	if text, m, ok := utf16Text(data); ok {
		// Only XML is read in UTF-16 here; YAML reads it itself.
		if t := bytes.TrimLeft(text, " \t\r\n"); len(t) > 0 && t[0] == '<' {
			return paths(xmlRefs(text, m))
		}
	}
	m := noMark
	if bytes.HasPrefix(data, bom) {
		m = utf8Mark
	}
	data = bytes.TrimPrefix(data, bom)
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	var refs []ref
	switch {
	case len(trimmed) == 0:
		return nil
	case trimmed[0] == '<':
		refs = xmlRefs(data, m)
	default:
		roots, ok := jsonNodes(trimmed)
		if !ok {
			roots, ok = yamlNodes(data)
		}
		if !ok {
			return nil
		}
		for _, root := range roots {
			refs = append(refs, nodeRefs(root)...)
		}
	}
	return paths(refs)
}

// paths returns the paths the references name, each once.
func paths(refs []ref) []string {
	var out []string
	for _, r := range refs {
		p, ok := r.path()
		if ok && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// ref is a reference as written; uri is true for a URI reference.
type ref struct {
	text string
	uri  bool
}

// schemePattern is the scheme of a URI (RFC 3986, section 3.1). A relative
// reference cannot have a ":" in its first segment, so a reference that
// starts like a scheme has one or is invalid, and a drive letter such as
// C: counts as a scheme too.
var schemePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// path returns the path a reference names, false if it names nothing.
func (r ref) path() (string, bool) {
	text := r.text
	if r.uri {
		if i := strings.IndexAny(text, "#?"); i >= 0 {
			text = text[:i]
		}
	}
	if text == "" || schemePattern.MatchString(text) || strings.HasPrefix(text, "//") {
		return "", false
	}
	if !r.uri {
		return text, true
	}
	p, err := url.PathUnescape(text)
	if err != nil {
		return "", false
	}
	return p, true
}

// maxDepth is the deepest nesting of a JSON document that is read, as for
// encoding/json; a deeper one refers to nothing.
const maxDepth = 10000

// jsonNodes parses the JSON values of a document as nodes, false if it is
// not JSON. Every key of an object is kept, also the first of two equal
// ones. JSON is parsed on its own before YAML is tried, because the YAML
// library rejects some JSON, such as a surrogate pair written as two
// escapes.
func jsonNodes(data []byte) ([]*source.Node, bool) {
	if data[0] != '{' && data[0] != '[' {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out []*source.Node
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, true
		}
		if err != nil {
			return nil, false
		}
		n, ok := jsonNode(dec, tok, 0)
		if !ok {
			return nil, false
		}
		out = append(out, n)
	}
}

// jsonNode reads the value that starts with tok. A string is a !!str scalar;
// a number, true, false and null are !!null scalars, because only strings
// matter here.
func jsonNode(dec *json.Decoder, tok json.Token, depth int) (*source.Node, bool) {
	switch t := tok.(type) {
	case string:
		return &source.Node{Kind: source.Scalar, Tag: "!!str", Value: t}, true
	case json.Delim:
		if (t != '{' && t != '[') || depth >= maxDepth {
			return nil, false
		}
		n := &source.Node{Kind: source.Sequence}
		if t == '{' {
			n.Kind = source.Mapping
		}
		for dec.More() {
			if n.Kind == source.Mapping {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok {
					return nil, false
				}
				n.Content = append(n.Content, &source.Node{Kind: source.Scalar, Tag: "!!str", Value: key})
			}
			v, err := dec.Token()
			if err != nil {
				return nil, false
			}
			item, ok := jsonNode(dec, v, depth+1)
			if !ok {
				return nil, false
			}
			n.Content = append(n.Content, item)
		}
		if _, err := dec.Token(); err != nil {
			return nil, false
		}
		return n, true
	}
	return &source.Node{Kind: source.Scalar, Tag: "!!null"}, true
}

// yamlNodes parses the YAML documents of a data file, false if it is not
// YAML. Anchors, aliases, duplicate keys and tags are fine in a data file.
func yamlNodes(data []byte) ([]*source.Node, bool) {
	docs, problems := source.Parse("", data)
	if len(docs) == 0 && len(problems) > 0 {
		return nil, false
	}
	out := make([]*source.Node, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.Root)
	}
	return out, true
}

// target returns the node an alias refers to, n itself for any other node.
func target(n *source.Node) *source.Node {
	for n != nil && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// text returns the string value of a node, false if it has none.
func text(n *source.Node) (string, bool) {
	n = target(n)
	if n == nil || n.Kind != source.Scalar {
		return "", false
	}
	v, _ := n.Plain()
	s, ok := v.(string)
	return s, ok
}

// pairs calls f for every key and value of a mapping, keys that are aliases
// resolved.
func pairs(n *source.Node, f func(key string, value *source.Node)) {
	n = target(n)
	if n == nil || n.Kind != source.Mapping {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, ok := text(n.Content[i]); ok {
			f(k, n.Content[i+1])
		}
	}
}

// nodeRefs returns the $ref values below root in pre-order,
// then the entries of extends at the root and in the items of overrides.
// Each node is visited once, also when aliases reach it several times, so
// that aliases cannot make the walk grow beyond the size of the document.
func nodeRefs(root *source.Node) []ref {
	var out []ref
	seen := map[*source.Node]bool{}
	stack := []*source.Node{root}
	for len(stack) > 0 {
		n := target(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		if n == nil || seen[n] {
			continue
		}
		seen[n] = true
		var children []*source.Node
		switch n.Kind {
		case source.Mapping:
			pairs(n, func(key string, value *source.Node) {
				if s, ok := text(value); ok && key == "$ref" {
					out = append(out, ref{s, true})
				}
			})
			for i := 1; i < len(n.Content); i += 2 {
				children = append(children, n.Content[i])
			}
		case source.Sequence:
			children = n.Content
		}
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	pairs(root, func(key string, value *source.Node) {
		switch key {
		case "extends":
			out = append(out, extends(value)...)
		case "overrides":
			if v := target(value); v != nil && v.Kind == source.Sequence {
				for _, o := range v.Content {
					pairs(o, func(key string, value *source.Node) {
						if key == "extends" {
							out = append(out, extends(value)...)
						}
					})
				}
			}
		}
	})
	return out
}

// extends returns the entries of an extends value: a name, or a list of
// names and of [name, severity] pairs. Entries are plain paths.
func extends(v *source.Node) []ref {
	if s, ok := text(v); ok {
		return []ref{{s, false}}
	}
	v = target(v)
	if v == nil || v.Kind != source.Sequence {
		return nil
	}
	var out []ref
	for _, item := range v.Content {
		if s, ok := text(item); ok {
			out = append(out, ref{s, false})
		} else if e := target(item); e != nil && e.Kind == source.Sequence && len(e.Content) > 0 {
			if s, ok := text(e.Content[0]); ok {
				out = append(out, ref{s, false})
			}
		}
	}
	return out
}

// mark is the byte-order mark a document starts with.
type mark int

const (
	noMark mark = iota
	utf8Mark
	// A mark of UTF-16 little-endian or big-endian; the text has been
	// decoded to UTF-8.
	utf16LEMark
	utf16BEMark
)

// utf16 tells whether m is a mark of UTF-16.
func (m mark) utf16() bool { return m == utf16LEMark || m == utf16BEMark }

// encodingPattern is the encoding declaration of an XML declaration.
var encodingPattern = regexp.MustCompile(`\bencoding\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// xmlRefs returns the location and schemaLocation of every import and
// include element of WSDL 1.1, WSDL 2.0 and XML Schema, and of every
// redefine element of XML Schema, nil if the document is not well-formed
// XML or declares an encoding spg does not read or that differs from its
// byte-order mark (spec 001, Files, How references are read). The white
// space of a schemaLocation of XML Schema is collapsed.
func xmlRefs(data []byte, m mark) []ref {
	dec := xml.NewDecoder(bytes.NewReader(tightDeclaration(data)))
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) { return charsetReader(label, in, m) }
	var out []ref
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			return nil
		}
		if pi, ok := tok.(xml.ProcInst); ok && pi.Target == "xml" && m.utf16() {
			// encoding/xml asks the CharsetReader about every label but
			// UTF-8, which contradicts a mark of UTF-16.
			if d := encodingPattern.FindSubmatch(pi.Inst); d != nil && strings.EqualFold(string(d[1])+string(d[2]), "utf-8") {
				return nil
			}
		}
		el, ok := tok.(xml.StartElement)
		if !ok || !refers(el.Name) {
			continue
		}
		for _, a := range el.Attr {
			switch {
			case a.Name.Space != "":
			case a.Name.Local == "schemaLocation" && el.Name.Space == nsXMLSchema:
				// An xs:anyURI: XML Schema collapses its white space, and
				// so does the loader of spg-wsdl-validation.
				out = append(out, ref{strings.Join(strings.FieldsFunc(a.Value, xmlSpace), " "), true})
			case a.Name.Local == "schemaLocation", a.Name.Local == "location" && el.Name.Local != "redefine":
				// redefine has a schemaLocation only.
				out = append(out, ref{a.Value, true})
			}
		}
	}
}

// xmlSpace reports whether r is white space in XML: space, tab, line feed or
// carriage return.
func xmlSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// The encodings an XML document is read in besides UTF-8 (spec 001, Files,
// How references are read): UTF-16 with a byte-order mark, which XML
// requires, and three that encoding/xml does not read itself. Labels are
// compared without case, with the aliases of the IANA registry.
var (
	asciiLabels  = []string{"us-ascii", "ascii", "us", "ansi_x3.4-1968", "ansi_x3.4-1986", "iso-ir-6", "iso_646.irv:1991", "iso646-us", "ibm367", "cp367", "csascii"}
	latin1Labels = []string{"iso-8859-1", "iso_8859-1", "iso_8859-1:1987", "iso8859-1", "iso-ir-100", "latin1", "l1", "ibm819", "cp819", "csisolatin1"}
	cp1252Labels = []string{"windows-1252", "cp1252", "cswindows1252"}
	utf16Labels  = []string{"utf-16", "utf-16le", "utf-16be", "csutf16", "csutf16le", "csutf16be"}
)

// cp1252 holds the characters of windows-1252 from 0x80 to 0x9F; the five
// bytes it leaves undefined are read as in ISO-8859-1.
var cp1252 = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

// spaceAroundEq is the encoding declaration with the white space around "="
// that XML allows.
var spaceAroundEq = regexp.MustCompile(`\bencoding\s*=\s*`)

// tightDeclaration removes the white space around "=" of the encoding
// declaration in the XML declaration, which encoding/xml would not see, so
// that it asks the CharsetReader about every label.
func tightDeclaration(data []byte) []byte {
	start := len(data) - len(bytes.TrimLeft(data, " \t\r\n"))
	rest := data[start:]
	if len(rest) < 6 || !bytes.HasPrefix(rest, []byte("<?xml")) || !strings.ContainsRune(" \t\r\n", rune(rest[5])) {
		return data
	}
	end := bytes.Index(rest, []byte("?>"))
	if end < 0 {
		return data
	}
	out := append([]byte{}, data[:start]...)
	out = append(out, spaceAroundEq.ReplaceAll(rest[:end], []byte("encoding="))...)
	return append(out, rest[end:]...)
}

// charsetReader returns the UTF-8 text of an XML document that declares the
// encoding label. m is the byte-order mark of the document; after a mark of
// UTF-16 the text is UTF-8 already. Any other encoding, and one that
// contradicts the mark, is an error, so the document refers to nothing.
func charsetReader(label string, in io.Reader, m mark) (io.Reader, error) {
	label = strings.ToLower(label)
	switch {
	case slices.Contains(utf16Labels, label):
		// A label of one byte order goes only with the mark of that order.
		if m.utf16() && (label == "utf-16" || label == "csutf16" ||
			m == utf16LEMark && (label == "utf-16le" || label == "csutf16le") ||
			m == utf16BEMark && (label == "utf-16be" || label == "csutf16be")) {
			return in, nil
		}
	case label == "csutf8":
		// encoding/xml reads every other label of UTF-8 itself.
		if !m.utf16() {
			return in, nil
		}
	case m != noMark:
		// A single-byte encoding contradicts any byte-order mark.
	case slices.Contains(asciiLabels, label), slices.Contains(latin1Labels, label), slices.Contains(cp1252Labels, label):
		data, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		windows := slices.Contains(cp1252Labels, label)
		var b strings.Builder
		for _, c := range data {
			r := rune(c)
			if windows && c >= 0x80 && c <= 0x9F {
				r = cp1252[c-0x80]
			}
			b.WriteRune(r)
		}
		return strings.NewReader(b.String()), nil
	}
	return nil, errors.New("unsupported encoding")
}

// utf16Text returns a document that starts with the byte-order mark of
// UTF-16 as UTF-8, with the mark, false if it does not start with one or is
// not valid UTF-16.
func utf16Text(data []byte) ([]byte, mark, bool) {
	var order binary.ByteOrder
	m := utf16BEMark
	switch {
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order, m = binary.LittleEndian, utf16LEMark
	default:
		return nil, noMark, false
	}
	data = data[2:]
	if len(data)%2 != 0 {
		return nil, noMark, false
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}
	// An unpaired surrogate is not UTF-16. A U+FFFD written in the text is.
	for i := 0; i < len(units); i++ {
		switch u := units[i]; {
		case u >= 0xD800 && u < 0xDC00:
			if i+1 == len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return nil, noMark, false
			}
			i++
		case u >= 0xDC00 && u <= 0xDFFF:
			return nil, noMark, false
		}
	}
	var b strings.Builder
	for _, r := range utf16.Decode(units) {
		b.WriteRune(r)
	}
	return []byte(b.String()), m, true
}
