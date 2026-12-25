// Package document lists the files a document refers to (spec 001, Files):
// $ref in YAML and JSON, location and schemaLocation of import and include
// in WSDL and XML Schema, and the entries of extends in rule files. The
// format is detected from the content, not from the field that names the
// document or the name of its file. A document that cannot be parsed refers
// to nothing. Spec 009 extends the package.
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
	"unicode/utf8"

	"github.com/andreaseri/gatewright/internal/source"
)

// The namespaces in which import and include refer to files.
var namespaces = map[string]bool{
	"http://schemas.xmlsoap.org/wsdl/": true, // WSDL 1.1
	"http://www.w3.org/ns/wsdl":        true, // WSDL 2.0
	"http://www.w3.org/2001/XMLSchema": true, // XML Schema
}

// bom is the byte-order mark of UTF-8.
var bom = []byte{0xEF, 0xBB, 0xBF}

// References returns the paths a document refers to, each once and in a
// fixed order: the keys of a map sorted, then the entries of extends. A $ref
// and an XML location are URI references: what follows # or ? is cut off
// and %-escapes are decoded. An entry of extends is a plain path. A reference
// with a scheme or a leading //, one that names the document itself, and
// one with a % that is not followed by two hex digits name nothing and are
// left out. The paths are not resolved: whether one leads outside the
// input, through a link or to a file that exists is for the caller.
func References(data []byte) []string {
	if text, ok := utf16Text(data); ok {
		// Only XML is read in UTF-16 here; YAML reads it itself.
		if t := bytes.TrimLeft(text, " \t\r\n"); len(t) > 0 && t[0] == '<' {
			return paths(xmlRefs(text, true))
		}
	}
	data = bytes.TrimPrefix(data, bom)
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	var refs []ref
	switch {
	case len(trimmed) == 0:
		return nil
	case trimmed[0] == '<':
		refs = xmlRefs(data, false)
	default:
		values, ok := jsonValues(trimmed)
		if !ok {
			values, ok = yamlValues(data)
		}
		if !ok {
			return nil
		}
		for _, v := range values {
			refs = append(refs, valueRefs(v)...)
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

// jsonValues parses the JSON values of a document, false if it is not JSON.
// JSON is parsed on its own before YAML is tried, because the YAML library
// rejects some JSON, such as a surrogate pair written as two escapes.
func jsonValues(data []byte) ([]any, bool) {
	if data[0] != '{' && data[0] != '[' {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var out []any
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			return out, true
		}
		if err != nil {
			return nil, false
		}
		out = append(out, v)
	}
}

// yamlValues parses the YAML documents of a file, false if it has a syntax
// error. Anchors, duplicate keys and the like are no problem in a data
// file; an alias reads as null.
func yamlValues(data []byte) ([]any, bool) {
	docs, problems := source.Parse("", data)
	if len(docs) == 0 && len(problems) > 0 {
		return nil, false
	}
	out := make([]any, 0, len(docs))
	for _, d := range docs {
		v, _ := d.Root.Plain()
		out = append(out, v)
	}
	return out, true
}

// valueRefs returns the references of one JSON or YAML document: every $ref
// with a string value, at any depth, and the entries of extends at the root
// and in the items of overrides, in the order they appear.
func valueRefs(root any) []ref {
	var out []ref
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if s, ok := x["$ref"].(string); ok {
				out = append(out, ref{s, true})
			}
			for _, k := range sortedKeys(x) {
				walk(x[k])
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(root)
	if m, ok := root.(map[string]any); ok {
		out = append(out, extends(m["extends"])...)
		if overrides, ok := m["overrides"].([]any); ok {
			for _, o := range overrides {
				if om, ok := o.(map[string]any); ok {
					out = append(out, extends(om["extends"])...)
				}
			}
		}
	}
	return out
}

// extends returns the entries of an extends: a path, a list of paths, or a
// list whose items are a path followed by a rule set, as Spectral writes
// them.
func extends(v any) []ref {
	switch x := v.(type) {
	case string:
		return []ref{{x, false}}
	case []any:
		var out []ref
		for _, item := range x {
			switch e := item.(type) {
			case string:
				out = append(out, ref{e, false})
			case []any:
				if len(e) > 0 {
					if s, ok := e[0].(string); ok {
						out = append(out, ref{s, false})
					}
				}
			}
		}
		return out
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// xmlRefs returns the location and schemaLocation of every import and
// include element of WSDL 1.1, WSDL 2.0 and XML Schema, nil if the document
// is not well-formed XML.
func xmlRefs(data []byte, fromUTF16 bool) []ref {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) { return charsetReader(label, in, fromUTF16) }
	var out []ref
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			return nil
		}
		el, ok := tok.(xml.StartElement)
		if !ok || !namespaces[el.Name.Space] || (el.Name.Local != "import" && el.Name.Local != "include") {
			continue
		}
		for _, a := range el.Attr {
			if a.Name.Space == "" && (a.Name.Local == "location" || a.Name.Local == "schemaLocation") {
				out = append(out, ref{a.Value, true})
			}
		}
	}
}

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

// charsetReader returns the UTF-8 text of an XML document that declares the
// encoding label. fromUTF16 tells that the document was in UTF-16 and is
// UTF-8 already. Any other encoding is an error, so the document refers to
// nothing.
func charsetReader(label string, in io.Reader, fromUTF16 bool) (io.Reader, error) {
	label = strings.ToLower(label)
	switch {
	case slices.Contains(utf16Labels, label):
		if fromUTF16 {
			return in, nil
		}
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
// UTF-16 as UTF-8, false if it does not start with one or is not valid
// UTF-16.
func utf16Text(data []byte) ([]byte, bool) {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	default:
		return nil, false
	}
	data = data[2:]
	if len(data)%2 != 0 {
		return nil, false
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}
	var b strings.Builder
	for _, r := range utf16.Decode(units) {
		if r == utf8.RuneError {
			return nil, false
		}
		b.WriteRune(r)
	}
	return []byte(b.String()), true
}
