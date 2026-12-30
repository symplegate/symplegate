package document

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestReferences(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{"yaml $ref with a fragment", "paths:\n  /a:\n    $ref: 'paths/a.yaml#/get'\n", []string{"paths/a.yaml"}},
		{"yaml $ref in an example", "examples:\n  x:\n    value: { $ref: other.yaml }\n", []string{"other.yaml"}},
		{"fragment only", "a: { $ref: '#/components/schemas/x' }\n", nil},
		{"query cut off", "a: { $ref: 'x.yaml?v=1#/y' }\n", []string{"x.yaml"}},
		{"escapes decoded", "a: { $ref: 'my%20api.yaml' }\n", []string{"my api.yaml"}},
		{"bad escape", "a: { $ref: 'rates%zz.yaml' }\n", nil},
		{"scheme", "a: { $ref: 'https://example.com/x.yaml' }\nb: { $ref: 'C:/x.yaml' }\n", nil},
		{"network path", "a: { $ref: '//example.com/x.yaml' }\n", nil},
		{"absolute path kept", "a: { $ref: /etc/x.yaml }\n", []string{"/etc/x.yaml"}},
		{"not a string", "a: { $ref: 5 }\n", nil},
		{"each once", "a: { $ref: x.yaml }\nb: { $ref: 'x.yaml#/b' }\n", []string{"x.yaml"}},
		{"several documents", "a: { $ref: x.yaml }\n---\nb: { $ref: y.yaml }\n", []string{"x.yaml", "y.yaml"}},
		{"anchors are fine in a data file", "a: &s { $ref: x.yaml }\nb: *s\n", []string{"x.yaml"}},
		{"yaml syntax error", "a: { $ref: x.yaml\n", nil},
		{"json", `{"paths": {"/a": {"$ref": "a.json"}}}`, []string{"a.json"}},
		{"json the yaml library rejects", `{"x": "\ud83d\ude00", "y": {"$ref": "y.json"}}`, []string{"y.json"}},
		{"json after a byte-order mark", "\ufeff{\"$ref\": \"b.json\"}", []string{"b.json"}},
		{"yaml flow mapping that is no json", "{a: {$ref: f.yaml}}\n", []string{"f.yaml"}},
		{"extends string", "extends: base.yaml\n", []string{"base.yaml"}},
		{"extends plain path", "extends: 'my%20rules.yaml'\n", []string{"my%20rules.yaml"}},
		{"extends list and pairs", "extends: [spectral:oas, ./a.yaml, [../b.yaml, recommended]]\n", []string{"./a.yaml", "../b.yaml"}},
		{"extends in overrides", "overrides:\n  - files: ['*.yaml']\n    extends: c.yaml\n", []string{"c.yaml"}},
		{"extends below the root", "rules:\n  x:\n    extends: d.yaml\n", nil},
		{"xsd import and include", `<?xml version="1.0"?>
<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:import namespace="urn:a" schemaLocation="a.xsd"/>
  <xs:include schemaLocation="types/b.xsd#x"/>
</xs:schema>`, []string{"a.xsd", "types/b.xsd"}},
		{"wsdl 1.1 import", `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import namespace="urn:a" location="other.wsdl"/><types><schema xmlns="http://www.w3.org/2001/XMLSchema"><import schemaLocation="c.xsd"/></schema></types></definitions>`, []string{"other.wsdl", "c.xsd"}},
		{"wsdl 2.0 include", `<description xmlns="http://www.w3.org/ns/wsdl"><include location="d.wsdl"/></description>`, []string{"d.wsdl"}},
		{"xsd redefine", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:redefine schemaLocation="base.xsd" location="other.xsd"/></xs:schema>`, []string{"base.xsd"}},
		{"redefine of wsdl", `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><redefine schemaLocation="x.xsd" location="y.xsd"/></definitions>`, nil},
		{"xsd schemaLocation with white space", "<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\" plain.xsd \"/><xs:import schemaLocation=\"\t\ntypes/b.xsd\r\n\"/><xs:redefine schemaLocation=\" c.xsd\"/></xs:schema>", []string{"plain.xsd", "types/b.xsd", "c.xsd"}},
		{"wsdl location with white space", `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import namespace="urn:a" location=" other.wsdl"/></definitions>`, []string{" other.wsdl"}},
		{"other namespace", `<root xmlns="urn:other"><import location="x.xsd"/><include schemaLocation="y.xsd"/></root>`, nil},
		{"no namespace", `<import location="x.xsd"/>`, nil},
		{"xml not well formed", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:import schemaLocation="a.xsd">`, nil},
		{"xml in iso-8859-1", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<!-- caf\xe9 -->\n<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"caf\xe9.xsd\"/></xs:schema>", []string{"café.xsd"}},
		{"xml in windows-1252", "<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n<!-- \x93quoted\x94 -->\n<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"a.xsd\"/></xs:schema>", []string{"a.xsd"}},
		{"xml in us-ascii", `<?xml version="1.0" encoding="us-ascii"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`, []string{"a.xsd"}},
		{"xml in utf-16le with a byte-order mark", utf16le(`<?xml version="1.0" encoding="UTF-16"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), []string{"a.xsd"}},
		{"xml in utf-16be with a byte-order mark", utf16be(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="b.xsd"/></xs:schema>`), []string{"b.xsd"}},
		{"xml that declares utf-16 in utf-8", `<?xml version="1.0" encoding="UTF-16"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`, nil},
		{"xml in another encoding", `<?xml version="1.0" encoding="Shift_JIS"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`, nil},
		{"xml with space around = that declares another encoding", `<?xml version="1.0" encoding = "Shift_JIS"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`, nil},
		{"xml with a line break before = in iso-8859-1", "<?xml version=\"1.0\" encoding\n='ISO-8859-1'?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"caf\xe9.xsd\"/></xs:schema>", []string{"café.xsd"}},
		{"xml with a utf-8 mark and space around =", "\ufeff<?xml version=\"1.0\" encoding = \"ISO-8859-1\"?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"a.xsd\"/></xs:schema>", nil},
		{"xml with a utf-16 mark and space around =", utf16le(`<?xml version="1.0" encoding = "ISO-8859-1"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml with a little-endian mark that declares utf-16le", utf16le(`<?xml version="1.0" encoding="UTF-16LE"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), []string{"a.xsd"}},
		{"xml with a little-endian mark that declares utf-16be", utf16le(`<?xml version="1.0" encoding="UTF-16BE"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml with a big-endian mark that declares csutf16be", utf16be(`<?xml version="1.0" encoding="csUTF16BE"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), []string{"a.xsd"}},
		{"xml with a big-endian mark that declares utf-16le", utf16be(`<?xml version="1.0" encoding="utf-16le"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml with a big-endian mark that declares csutf16", utf16be(`<?xml version="1.0" encoding="csUTF16"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), []string{"a.xsd"}},
		{"xml that declares csutf8", "<?xml version=\"1.0\" encoding=\"csUTF8\"?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"caf\u00e9.xsd\"/></xs:schema>", []string{"café.xsd"}},
		{"xml with a utf-8 mark that declares csutf8", "\ufeff<?xml version=\"1.0\" encoding=\"CSUTF8\"?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"a.xsd\"/></xs:schema>", []string{"a.xsd"}},
		{"xml with a utf-16 mark that declares csutf8", utf16le(`<?xml version="1.0" encoding="csUTF8"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml that declares utf8", `<?xml version="1.0" encoding="utf8"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`, nil},
		{"xml with a utf-8 mark that declares iso-8859-1", "\ufeff<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"caf\u00e9.xsd\"/></xs:schema>", nil},
		{"xml with a utf-8 mark that declares utf-8", "\ufeff<?xml version=\"1.0\" encoding=\"utf-8\"?><xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"caf\u00e9.xsd\"/></xs:schema>", []string{"café.xsd"}},
		{"xml with a utf-8 mark and no declaration", "\ufeff<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><xs:include schemaLocation=\"a.xsd\"/></xs:schema>", []string{"a.xsd"}},
		{"xml with a utf-16 mark that declares utf-8", utf16le(`<?xml version="1.0" encoding='UTF-8'?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml with a utf-16 mark that declares iso-8859-1", utf16be(`<?xml version="1.0" encoding="ISO-8859-1"?><xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="a.xsd"/></xs:schema>`), nil},
		{"xml in utf-16 with a written U+FFFD", utf16le("<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><!-- \ufffd --><xs:include schemaLocation=\"a.xsd\"/></xs:schema>"), []string{"a.xsd"}},
		{"xml in utf-16 with an unpaired surrogate", utf16le("<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\"><!-- ") + "\x00\xd8" + utf16le(" --><xs:include schemaLocation=\"a.xsd\"/></xs:schema>")[2:], nil},
		{"in the order written", "b: { $ref: b.yaml }\na: { $ref: a.yaml }\n", []string{"b.yaml", "a.yaml"}},
		{"yaml alias of a string", "x-money: &money money.yaml\nPrice: { $ref: *money }\n", []string{"money.yaml"}},
		{"yaml first of two $ref keys", "a:\n  $ref: first.yaml\n  $ref: second.yaml\n", []string{"first.yaml", "second.yaml"}},
		{"json first of two $ref keys", `{"a": {"$ref": "first.json", "$ref": "second.json"}}`, []string{"first.json", "second.json"}},
		{"json numbers of any size", `{"n": 1e400, "s": "\ud83d\ude00", "a": {"$ref": "a.json"}}`, []string{"a.json"}},
		{"yaml alias that contains itself", "a: &a [ *a, { $ref: x.yaml } ]\n", []string{"x.yaml"}},
		{"yaml aliases that would expand without end", laughs(), []string{"deep.yaml"}},
		{"extends through an alias", "x: &b base.yaml\nextends: [ *b ]\n", []string{"base.yaml"}},
		{"pem", "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n", nil},
		{"empty", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := References([]byte(tt.doc)); !slices.Equal(got, tt.want) {
				t.Errorf("References = %q, want %q", got, tt.want)
			}
		})
	}
}

func utf16le(text string) string {
	out := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(text)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return string(out)
}

func utf16be(text string) string {
	out := []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(text)) {
		out = append(out, byte(u>>8), byte(u))
	}
	return string(out)
}

// laughs returns YAML whose aliases expand to 10^40 copies of a $ref.
func laughs() string {
	var b strings.Builder
	b.WriteString("l0: &l0 { $ref: deep.yaml }\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "l%d: &l%d [", i, i)
		for j := 0; j < 10; j++ {
			fmt.Fprintf(&b, "*l%d, ", i-1)
		}
		b.WriteString("]\n")
	}
	return b.String()
}
