package validate

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/load"
	"github.com/symplegate/symplegate/internal/oasload"
	"github.com/symplegate/symplegate/internal/wsdl"
)

// A version is semantic only with all three numbers and without a leading v
// (spec 009, acceptance criterion 2).
func TestSemanticVersion(t *testing.T) {
	for _, v := range []string{"1.0.0", "1.5.0-dev.3", "1.5.0-rc.1", "1.5.0-SNAPSHOT", "1.5.0+build.7", "0.0.0", "10.20.30-alpha+001"} {
		if !semanticVersion(v) {
			t.Errorf("%q is semantic", v)
		}
	}
	for _, v := range []string{"", "1", "1.5", "v1", "v1.0.0", "01.0.0", "1.0.0-", "1.0.0-01", "1.0.0+", "1.0.0+a..b", "2026-12-21", " 1.0.0", "1.0.0 "} {
		if semanticVersion(v) {
			t.Errorf("%q is no semantic version", v)
		}
	}
}

// The message of a load is cut to 1024 bytes of valid UTF-8, between two
// characters (spec 010, Findings of a load).
func TestClipMessage(t *testing.T) {
	long := "\xff" + strings.Repeat("é", 600)
	for _, c := range []struct{ in, want string }{
		{"short", "short"},
		{"a\xffb", "a\uFFFDb"},
		{strings.Repeat("a", 1024), strings.Repeat("a", 1024)},
		{strings.Repeat("a", 1025), strings.Repeat("a", 1024)},
		{long, "\uFFFD" + strings.Repeat("é", 510)},
	} {
		got := clipMessage(c.in)
		if got != c.want || !utf8.ValidString(got) || len(got) > maxMessage {
			t.Errorf("clipMessage(%.20q…) = %.20q… with %d bytes, want %.20q… with %d", c.in, got, len(got), c.want, len(c.want))
		}
	}
}

// The files of a pack form a file system with the directories that their
// names imply.
func TestPackFS(t *testing.T) {
	p := packFS{"svc.wsdl": []byte("<definitions/>"), "x/a.xsd": []byte("<schema/>"), "x/y/b.xsd": []byte("")}
	if err := fstest.TestFS(p, "svc.wsdl", "x/a.xsd", "x/y/b.xsd"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing.xsd", "x/missing.xsd", "svc.wsdl/x", "X/a.xsd"} {
		if _, err := p.Open(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Open(%q): %v, want fs.ErrNotExist", name, err)
		}
	}
	for _, name := range []string{"../svc.wsdl", "/svc.wsdl", "x/../svc.wsdl", ""} {
		if _, err := p.Open(name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Open(%q): %v, want fs.ErrInvalid", name, err)
		}
	}
	if err := fstest.TestFS(packFS{}); err != nil {
		t.Errorf("an empty pack: %v", err)
	}
}

// A finding of a load points to the file and line that the loader names, at
// column 1; without a line to line 1, without a file of the pack to the
// document (spec 010, Findings of a load).
func TestLoadPosition(t *testing.T) {
	p := docPack{name: "soap/svc.wsdl", written: map[string]string{"soap/svc.wsdl": "groups/a/soap/svc.wsdl", "x/a.xsd": "groups/a/x/a.xsd"}}
	for _, c := range []struct {
		x    loadFinding
		want finding.Position
	}{
		{loadFinding{File: "x/a.xsd", Line: 7}, finding.Position{File: "groups/a/x/a.xsd", Line: 7, Column: 1}},
		{loadFinding{File: "soap/svc.wsdl", Line: 0}, finding.Position{File: "groups/a/soap/svc.wsdl", Line: 1, Column: 1}},
		{loadFinding{File: "spg:envelope11.xsd", Line: 12}, finding.Position{File: "groups/a/soap/svc.wsdl", Line: 1, Column: 1}},
		{loadFinding{File: "", Line: 3}, finding.Position{File: "groups/a/soap/svc.wsdl", Line: 1, Column: 1}},
	} {
		if got := p.position(c.x); got != c.want {
			t.Errorf("%+v: got %+v, want %+v", c.x, got, c.want)
		}
	}
}

// documentRepo holds one document that three APIs load, two through the
// field of their API, in two environments, and one through an entry that
// names another document. The definition is no validator of spg: the x-from
// of a property chooses the loader.
func documentRepo(t *testing.T) Options {
	t.Helper()
	env := func(name string) string {
		return header + "kind: Environment\nmetadata: { name: " + name + " }\nspec: { secretStore: { type: env } }\n"
	}
	writeRepo(t, map[string]string{
		"platform/prod.yaml": env("prod"),
		"platform/dev.yaml":  env("dev"),
		"platform/check.yaml": header + `kind: PolicyDefinition
metadata: { name: acme-check, version: 1.0.0 }
spec:
  interface:
    category: validation
    directions: [request]
    defaultPhase: { request: custom }
    capabilities: [reads-body, can-reject]
    configSchema:
      type: object
      additionalProperties: false
      properties:
        document: { type: string, x-type: file, x-from: api.wsdl }
  implementation:
    type: extProc
    service: acme-check
    local: { image: registry.internal/acme-check:1.0.0, digest: "sha256:` + strings.Repeat("b", 64) + `" }
    needs: [requestHeaders, requestBody]
    timeout: 5s
    onFailure: deny
`,
		"groups/soap/group.yaml": header + `kind: Group
metadata: { name: soap }
spec:
  owner: o@example.com
  apis:
    a: { host: a.example.com, upstream: https://a, wsdl: svc.wsdl, wsdlVersion: 1.0.0, policies: [{ ref: acme-check@1 }] }
    b: { host: b.example.com, upstream: https://b, wsdl: svc.wsdl, wsdlVersion: 1.0.0, policies: [{ ref: acme-check@1 }] }
    c: { host: c.example.com, upstream: https://c, wsdl: svc.wsdl, wsdlVersion: 1.0.0, policies: [{ ref: acme-check@1, config: { document: other.wsdl } }] }
`,
		"groups/soap/svc.wsdl":   `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"><import namespace="urn:a" location="x/a.xsd"/></definitions>`,
		"groups/soap/x/a.xsd":    `<schema xmlns="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:a"/>`,
		"groups/soap/other.wsdl": `<definitions xmlns="http://schemas.xmlsoap.org/wsdl/"/>`,
	})
	platform, err := load.ParsePlatform("platform")
	if err != nil {
		t.Fatal(err)
	}
	source, err := load.ParseSource("groups")
	if err != nil {
		t.Fatal(err)
	}
	return Options{Inputs: []load.Input{platform, source}}
}

// swapLoader replaces the loader for a keyword until the test ends.
func swapLoader(t *testing.T, from string, l func(fs.FS, string) ([]loadFinding, error)) {
	t.Helper()
	old := loaders[from]
	loaders[from] = l
	t.Cleanup(func() { loaders[from] = old })
}

// spg loads each document once per run and loader, with the files of its
// pack, and reports each finding once, for the group of every API that
// loads it, in no environment (spec 010, The same check in the pipeline).
func TestDocumentLoads(t *testing.T) {
	o := documentRepo(t)
	var loads []string
	swapLoader(t, "api.wsdl", func(dir fs.FS, name string) ([]loadFinding, error) {
		files, err := fs.Glob(dir, "*")
		if err != nil {
			t.Fatal(err)
		}
		sub, _ := fs.Glob(dir, "*/*")
		loads = append(loads, fmt.Sprintf("%s %q", name, append(files, sub...)))
		if name != "svc.wsdl" {
			return nil, nil
		}
		return []loadFinding{
			{Code: wsdl.CodeDocumentInvalid, File: "x/a.xsd", Line: 0, Message: "bad\xff"},
			{Code: wsdl.CodeDocumentUnchecked, File: "spg:envelope11.xsd", Line: 4, Message: "unchecked"},
		}, nil
	})
	res, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(loads)
	if want := []string{`other.wsdl ["other.wsdl"]`, `svc.wsdl ["svc.wsdl" "x" "x/a.xsd"]`}; !slices.Equal(loads, want) {
		t.Errorf("loads:\n%q\nwant\n%q", loads, want)
	}
	var got []string
	for _, f := range res.Findings {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %s %s %v", f.File, f.Line, f.Column, f.Severity, f.Code, f.Message, f.Units))
	}
	want := []string{
		"groups/soap/svc.wsdl:1:1 warning DOCUMENT_UNCHECKED unchecked [group soap]",
		"groups/soap/x/a.xsd:1:1 error API_DOCUMENT_INVALID bad\uFFFD [group soap]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// A load that fails without a finding fails the run, which is exit code 2,
// and the error names where the document is named (spec 010, Findings of a
// load).
func TestDocumentLoadFails(t *testing.T) {
	o := documentRepo(t)
	swapLoader(t, "api.wsdl", func(fs.FS, string) ([]loadFinding, error) { return nil, errors.New("the compiler failed") })
	_, err := Run(o)
	if err == nil || !strings.Contains(err.Error(), "the compiler failed") || !strings.HasPrefix(err.Error(), "cannot load the document named at groups/soap/group.yaml:") {
		t.Errorf("got %v, want the failure of the loader at the group", err)
	}
}

// spg explain lists no finding of a load, so it loads no document, and a
// loader that fails does not fail it.
func TestExplainLoadsNothing(t *testing.T) {
	o := documentRepo(t)
	o.Envs = []string{"prod"}
	swapLoader(t, "api.wsdl", func(fs.FS, string) ([]loadFinding, error) {
		t.Error("spg explain loads a document")
		return nil, errors.New("the compiler failed")
	})
	if _, err := Explain(o, Request{Group: "soap", API: "a"}); err != nil {
		t.Error(err)
	}
}

// A code that no loader may report is a mistake of spg.
func TestUnknownLoadCode(t *testing.T) {
	o := documentRepo(t)
	swapLoader(t, "api.wsdl", func(fs.FS, string) ([]loadFinding, error) { return []loadFinding{{Code: "OTHER"}}, nil })
	defer func() {
		if recover() == nil {
			t.Error("an unknown code does not panic")
		}
	}()
	_, _ = Run(o)
}

// Both loaders write the codes of spec 010 as spg defines them.
func TestLoadCodes(t *testing.T) {
	for from, c := range loadCodes {
		if string(c) != from || c.Severity() == 0 {
			t.Errorf("%s is %s with severity %v", from, c, c.Severity())
		}
	}
	for _, c := range []string{oasload.CodeDocumentInvalid, oasload.CodeDocumentUnsupported, oasload.CodeDocumentUnchecked} {
		if _, ok := loadCodes[c]; !ok {
			t.Errorf("the OpenAPI loader writes %s, which spg does not know", c)
		}
	}
}
