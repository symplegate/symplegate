# Third-party code

## jsonschema

`jsonschema/` is a copy of [github.com/santhosh-tekuri/jsonschema/v6](https://github.com/santhosh-tekuri/jsonschema) v6.0.3 (commit `b0fc661f4939578bc429f408c18202573dbafcc4`), under the Apache License 2.0 in `jsonschema/LICENSE`. `go.mod` replaces the module with it. It holds the files of the module that are not tests: the Go sources, `kind/`, `metaschemas/`, `go.mod`, `go.sum`, `LICENSE` and `README.md`.

One change, in `validator.go`: the location of a `propertyNames` error, and of a `contentSchema` error, is a copy of the validator's location, as for every other error. In the release it is the validator's own slice, so validating later properties overwrites its tokens and the error can name the wrong map. Each changed place carries a comment.

To update: copy the same files of the new release, apply the change again, and run `make check`. `TestJSONSchemaPropertyNamesLocationIsCopied` in `internal/schema` fails if the change is missing.

## Notices

`notices/<package>.txt` is what the notices of a release say about a package whose module does not hold the license itself (spec 015, plan). A package of others that embeds files needs one: read where the files come from, and write down their origin and license.

## Licenses of linked modules

`licenses.txt` lists the license texts that a person has read, by their hash (spec 013, Third-party code). `make licenses`, which is part of `make check`, fails if a released binary links a module whose text is not listed. It names the file to read and prints the line to add. A text may only be listed under a license that spec 013 allows.

## Schemas of the WSDL validator

`internal/wsdl` embeds six W3C schemas and one of its own. `go:embed` reaches only files in the package's directory, so they lie there and not in `third_party/`. Each W3C file keeps its notice, carries the full text of the W3C Software License it names, and lists our changes with their date in a comment. Each was downloaded on 2026-12-28; the hash is that of the download.

| File | Source | sha256 of the source | Changes |
| --- | --- | --- | --- |
| `envelope11.xsd` | SOAP 1.1 envelope, `http://schemas.xmlsoap.org/soap/envelope/`, W3C Software License 1998 | `9c66f88b79ad60d6d5b63839bbb709b0cdfd591898c35ac187c3c272c47b52ae` | no wildcard after `Body`; `Body` holds at most one element, which the schemas must declare; LF line ends |
| `envelope12.xsd` | SOAP 1.2 envelope, `http://www.w3.org/2003/05/soap-envelope`, W3C Software License 1998 | `3ae8caa9a74e83528cc0e1a59fc12784435e8e0086e890d0e1b04d881c079bec` | the licence text added; the import of `xml.xsd` removed, with `Fault` and the declarations of responses; `Body` as in 1.1 |
| `xmlmime.xsd` | `http://www.w3.org/2005/05/xmlmime`, W3C Software License 2002 | `330ab79ecdd3a8628f12ef4cbe34351e448f9b9231bacad339881ce1a61237a2` | the licence text added |
| `xmldsig-core-schema.xsd` | XML Signature, `http://www.w3.org/TR/xmldsig-core/xmldsig-core-schema.xsd`, W3C Software License 1998 | `d102ad3df7664c307e0c2c776ba4a90513b1969974d8a940bae1a77f9f21e15d` | the licence text added; the `DOCTYPE` removed, which the XSD library refuses. Its entities are unused, so nothing had to be written out |
| `exc-c14n.xsd` | Exclusive XML Canonicalization, `http://www.w3.org/TR/xml-exc-c14n/exc-c14n.xsd`, W3C Software License 1998 | `6aa6e1addf74d5a1a90c728937235909dce5aba83e072389a34475ce439dbc3b` | as for XML Signature; `PrefixList` is a list of name tokens and `#default` in place of `NMTOKENS`, which refuses the `#default` of the Recommendation |
| `xenc-schema.xsd` | XML Encryption 1.1, `http://www.w3.org/TR/xmlenc-core/xenc-schema.xsd`, W3C Software License 2002 | `c5301a890b0265a705f0806269aa37345aa47d7245a78900b941af65290b16fa` | as for XML Signature |
| `xsdstub.xsd` | our own | – | declares the element `schema` of XML Schema with skipped content, for .NET DataSets |

To update one: download it again, apply the changes again, and run `go test ./internal/wsdl`. `TestEmbeddedSchemas` compiles every file and compares the components it declares with the list in `wellknown.go`, and `TestEnvelopeVerdicts` checks the changes of the envelopes. `TestEmbeddedDigests` pins the hash of each W3C file without our comments and changes; a new download changes it.
