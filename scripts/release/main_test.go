package main

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/symplegate/symplegate/internal/bundle"
)

func TestNotes(t *testing.T) {
	files := fstest.MapFS{
		"spg-cors/1.0.0.yaml":             {Data: []byte("spec: {implementation: {type: envoy, filter: spg.cors}}\n")},
		"spg-client-contract/1.10.0.yaml": {Data: []byte("spec: {implementation: {type: wasm, image: r.io/policies/spg-client-contract:1.10.0, digest: 'sha256:c'}}\n")},
		"spg-client-contract/1.9.0.yaml":  {Data: []byte("spec: {implementation: {type: wasm, image: r.io/policies/spg-client-contract:1.9.0, digest: 'sha256:b'}}\n")},
		"spg-wsdl-validation/1.0.0.yaml":  {Data: []byte("spec: {implementation: {type: extProc, local: {image: r.io/validators/spg-wsdl-validation:1.0.0, digest: 'sha256:d'}}}\n")},
	}
	named, err := artifacts(files)
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		named []artifact
		newer []bundle.Feature
		want  string
	}{
		"with newer features": {named, []bundle.Feature{{Name: "x", Since: "0.10.0"}, {Name: "y", Since: "0.11.0"}}, `## Agent

~r.io:5000/spg-agent:0.10.0@sha256:a~

The bundles of this ~spg~ need an agent of version 0.9.0 or newer. A bundle that uses one of these needs at least the version behind it:

- x: 0.10.0
- y: 0.11.0

## Catalog

The definitions of the catalog name these modules and images:

| Policy | Version | Module or image |
| --- | --- | --- |
| ~spg-client-contract~ | 1.9.0 | ~r.io/policies/spg-client-contract:1.9.0@sha256:b~ |
| ~spg-client-contract~ | 1.10.0 | ~r.io/policies/spg-client-contract:1.10.0@sha256:c~ |
| ~spg-wsdl-validation~ | 1.0.0 | ~r.io/validators/spg-wsdl-validation:1.0.0@sha256:d~ |

## Checksums

~sha256sum --ignore-missing -c checksums.txt~ checks a downloaded archive.
`},
		"without images": {nil, nil, `## Agent

~r.io:5000/spg-agent:0.10.0@sha256:a~

The bundles of this ~spg~ need an agent of version 0.9.0 or newer.

## Catalog

No definition of the catalog names a module or an image.

## Checksums

~sha256sum --ignore-missing -c checksums.txt~ checks a downloaded archive.
`},
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			if err := notes(&b, "r.io:5000/spg-agent:0.10.0", "sha256:a", tt.named, "0.9.0", tt.newer); err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(tt.want, "~", "`")
			if b.String() != want {
				t.Errorf("got\n%s\nwant\n%s", b.String(), want)
			}
			b.Reset()
			if err := notes(&b, "r.io:5000/spg-agent:0.10.0-rc.1", "sha256:a", tt.named, "0.9.0", tt.newer); err != nil {
				t.Fatal(err)
			}
			want = strings.Replace(want, "spg-agent:0.10.0", "spg-agent:0.10.0-rc.1", 1)
			want = strings.Replace(want, "\n\n## Catalog", "\n\nA release includes its candidates, such as the agent above.\n\n## Catalog", 1)
			if b.String() != want {
				t.Errorf("a candidate: got\n%s\nwant\n%s", b.String(), want)
			}
		})
	}
}
