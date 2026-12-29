package wsdl

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

// declaredComponents reads the global components of a schema document.
func declaredComponents(t *testing.T, data []byte) []component {
	t.Helper()
	kinds := map[string]componentKind{
		"element": kindElement, "complexType": kindType, "simpleType": kindType,
		"attribute": kindAttribute, "attributeGroup": kindAttributeGroup, "group": kindGroup,
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	var out []component
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
			if kind, ok := kinds[tok.Name.Local]; ok && depth == 2 && tok.Name.Space == nsXSD {
				for _, a := range tok.Attr {
					if a.Name == (xml.Name{Local: "name"}) {
						out = append(out, component{kind, a.Value})
					}
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return sortedComponents(out)
}

func sortedComponents(c []component) []component {
	return slices.SortedFunc(slices.Values(c), func(a, b component) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), strings.Compare(a.name, b.name))
	})
}

// TestEmbeddedSchemas compiles the embedded schemas in the sets the loader
// builds, and checks what each one declares.
func TestEmbeddedSchemas(t *testing.T) {
	for _, w := range wellKnownSchemas {
		t.Run(w.name, func(t *testing.T) {
			sources := alwaysEmbedded()
			if w.join != joinAlways {
				sources = append(sources, w.source())
			}
			for _, r := range w.requires {
				sources = append(sources, embeddedNamed(t, r))
			}
			if _, err := CompileSchemas(sources); err != nil {
				t.Fatalf("compile: %v", err)
			}
			if got := declaredComponents(t, w.data); !slices.Equal(got, sortedComponents(w.components)) {
				t.Errorf("components:\n got  %v\n want %v", got, sortedComponents(w.components))
			}
			for _, c := range w.omitted {
				if slices.Contains(w.components, c) {
					t.Errorf("%v is listed as present and as omitted", c)
				}
			}
			if embeddedSource(w.source()) != w {
				t.Error("embeddedSource does not find the schema")
			}
			if embeddedSource(Source{Name: w.name, Data: bytes.Clone(w.data)}) != nil {
				t.Error("a copy of the bytes counts as the embedded schema")
			}
		})
	}
	t.Run("the SOAP 1.2 envelope imports nothing", func(t *testing.T) {
		if bytes.Contains(envelope12XSD, []byte("<xs:import")) {
			t.Error("it imports a schema")
		}
	})
	t.Run("XML Encryption with XML Signature", func(t *testing.T) {
		s := mustCompile(t, append(alwaysEmbedded(), embeddedNamed(t, nameXMLEnc), embeddedNamed(t, nameXMLDSig))...)
		body := `<xenc:EncryptedData xmlns:xenc="http://www.w3.org/2001/04/xmlenc#"><xenc:CipherData><xenc:CipherValue>QUJD</xenc:CipherValue></xenc:CipherData></xenc:EncryptedData>`
		if got := verdict(check(t, s, envelope(12, "-", body))); got != "valid" {
			t.Errorf("got %q", got)
		}
		signature := `<ds:Signature xmlns:ds="http://www.w3.org/2000/09/xmldsig#"><ds:SignedInfo>` +
			`<ds:CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"/>` +
			`<ds:SignatureMethod Algorithm="http://www.w3.org/2000/09/xmldsig#rsa-sha1"/>` +
			`<ds:Reference URI="#b"><ds:DigestMethod Algorithm="http://www.w3.org/2000/09/xmldsig#sha1"/><ds:DigestValue>QUJD</ds:DigestValue></ds:Reference>` +
			`</ds:SignedInfo><ds:SignatureValue>QUJD</ds:SignatureValue></ds:Signature>`
		wsse := `<wsse:Security xmlns:wsse="urn:wsse">` + signature + `</wsse:Security>`
		if got := verdict(check(t, s, envelope(11, wsse, ""))); got != "valid" {
			t.Errorf("a signature in a header block: got %q", got)
		}
		// The block is not declared, but the signature in it is.
		broken := strings.Replace(wsse, "<ds:SignatureValue>QUJD</ds:SignatureValue>", "", 1)
		if got := verdict(check(t, s, envelope(11, broken, ""))); got != "invalid content /Envelope/Header/" {
			t.Errorf("a signature without its value: got %q", got)
		}
	})
}

// TestWellKnownLookup finds the embedded schemas by namespace.
func TestWellKnownLookup(t *testing.T) {
	for _, ns := range []string{nsEnvelope11, nsEnvelope12, nsXMLMime, nsXMLDSig, nsXMLEnc, nsXSD} {
		if w := wellKnownFor(ns); w == nil || w.namespace != ns {
			t.Errorf("%s: %v", ns, w)
		}
	}
	if wellKnownFor("urn:t") != nil {
		t.Error("urn:t is embedded")
	}
	seen := map[string]bool{}
	for _, w := range wellKnownSchemas {
		if seen[w.namespace] {
			t.Errorf("two schemas for %s", w.namespace)
		}
		seen[w.namespace] = true
		if !strings.HasPrefix(w.name, "gwr:") {
			t.Errorf("%s: a name a document could have", w.name)
		}
		for _, loc := range w.locations {
			if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
				t.Errorf("%s: location %s", w.name, loc)
			}
		}
		for loc, to := range w.refs {
			if !slices.Contains(w.requires, to) || !slices.Contains(wellKnownFor(nsXMLDSig).locations, loc) {
				t.Errorf("%s: ref %s to %s", w.name, loc, to)
			}
		}
	}
	for _, loc := range []string{
		"http://schemas.xmlsoap.org/soap/envelope/", "https://schemas.xmlsoap.org/soap/envelope",
	} {
		if !slices.Contains(wellKnownFor(nsEnvelope11).locations, loc) {
			t.Errorf("the 1.1 envelope lacks %s", loc)
		}
	}
}

// TestEmbeddedNotices: the notice that each embedded W3C file carries is
// the whole text of its licence (third_party/README.md), from the sentence
// before its heading on. TestEmbeddedDigests cuts the notice, so it cannot
// tell.
func TestEmbeddedNotices(t *testing.T) {
	for name, data := range map[string][]byte{
		"envelope12.xsd": envelope12XSD, "xmlmime.xsd": xmlmimeXSD, "xmldsig-core-schema.xsd": xmldsigXSD,
		"exc-c14n.xsd": excC14NXSD, "xenc-schema.xsd": xencXSD,
	} {
		_, notice, ok := strings.Cut(string(data), "<!-- The text of [1], as published at")
		notice, _, _ = strings.Cut(notice, "-->")
		if !ok {
			t.Errorf("%s has no notice", name)
			continue
		}
		text := strings.Join(strings.Fields(notice), " ")
		for _, want := range []string{
			"is being provided by the copyright holders under the following license.",
			"Permission to", "COPYRIGHT HOLDERS MAKE NO REPRESENTATIONS OR WARRANTIES",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the notice of %s lacks %q", name, want)
			}
		}
	}
}

// TestEmbeddedDigests pins the W3C parts of every embedded W3C file: the
// file without the comments that Gatewright added and without the parts it
// changed has a fixed hash. The published file without the same parts, and
// without what Gatewright removed, has the same hash (tested, 2026-12-28,
// with the downloads of third_party/README.md; the line ends of envelope
// 1.1 as LF).
func TestEmbeddedDigests(t *testing.T) {
	notice := []string{"<!-- The text of [1], as published at", "-->\n"}
	changes := []string{"<!-- Changes made by Gatewright on 2026-12-28", "-->\n"}
	tests := []struct {
		name string
		data []byte
		cuts [][]string // a start and an end, or one exact text
		want string
	}{
		{"envelope11.xsd", envelope11XSD, [][]string{
			{"Changes made by Gatewright on 2026-12-28", "- line ends changed from CRLF to LF\n"},
			{"  <xs:complexType name=\"Body\" >\n    <xs:sequence>\n      <xs:any namespace=\"##any\" minOccurs=\"0\" maxOccurs=\"1\" processContents=\"strict\" />\n"},
		}, "fe50b07b71f8e870ab4b4f108c32de95494581417c395492adcc7455f1156156"},
		{"envelope12.xsd", envelope12XSD, [][]string{notice, changes,
			{"      <xs:any namespace=\"##any\" processContents=\"strict\" minOccurs=\"0\" maxOccurs=\"1\" />\n"},
		}, "b44f81b9bc54cf6433deba1ffff9763d867528821bc682461dc2d55dbddf7bc6"},
		{"xmlmime.xsd", xmlmimeXSD, [][]string{notice, changes}, "330ab79ecdd3a8628f12ef4cbe34351e448f9b9231bacad339881ce1a61237a2"},
		{"xmldsig-core-schema.xsd", xmldsigXSD, [][]string{notice, changes}, "60ca42bebd2ace722f54ced9928b63cbf2b08405c66d91163716fc4ae55ef566"},
		{"exc-c14n.xsd", excC14NXSD, [][]string{notice, changes,
			{"      <attribute name=\"PrefixList\">\n", "      </attribute>\n"},
		}, "6227000091150e2824479f9f5fa233acc56ca2438e30d2c7edeacd9161c8afb8"},
		{"xenc-schema.xsd", xencXSD, [][]string{notice, changes}, "514ee2b9b50cd926034ab8c7c89c9bce95a702c272ea38dde32804bf75e9b8bd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := string(tt.data)
			for _, c := range tt.cuts {
				if n := strings.Count(s, c[0]); n != 1 {
					t.Fatalf("%q appears %d times", c[0], n)
				}
				i := strings.Index(s, c[0])
				j := i + len(c[0])
				if len(c) == 2 {
					k := strings.Index(s[i:], c[1])
					if k < 0 {
						t.Fatalf("no %q after %q", c[1], c[0])
					}
					j = i + k + len(c[1])
					if strings.HasPrefix(s[j:], "\n") {
						j++ // the blank line after it
					}
				}
				s = s[:i] + s[j:]
			}
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(s))); got != tt.want {
				t.Errorf("the W3C parts have the sha256 %s, want %s", got, tt.want)
			}
		})
	}
}
