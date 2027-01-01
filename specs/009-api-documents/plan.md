# 009 Plan

How versions and stages of API documents and `spg document import` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Libraries

| Purpose | Library | Notes |
| --- | --- | --- |
| Semantic versions | `golang.org/x/mod/semver` | expects a leading `v`, which is added before the call; it also accepts `v1` and `v1.5`, so the full form is checked separately |
| OpenAPI documents | `github.com/getkin/kin-openapi`, the loader of the validators (spec 010) | also resolves `$ref` |
| WSDL and XSD | `encoding/xml` | only finds `import` and `include`; the content is checked by the validator's library (`github.com/jacoelho/xsd`; decided, open decision 10) |
| Editing `group.yaml` | the YAML library of spec 001 | only to find the position of the value; the line is replaced as text, so comments and formatting stay |

## Module layout

```text
internal/document/
  document.go      # the references of a document (built with spec 001)
  pack.go          # path and digest of a document in the bundle (built with spec 003)
  version.go       # version and stage from info.version or wsdlVersion
  compare.go       # same content without comments and formatting, for document-immutable
  importer.go      # copy, set the field, remove unused versions
cmd/spg/document.go  # cobra command
testdata/document/   # one directory per test case
```

## Notes

- **One implementation of the closure** for `validate`, `render`, `import` and `document-immutable`, so all four agree on what belongs to a document.
- **Import in two phases:** first compute all changes and check them, then write. An error leaves the repository unchanged.
- **Comparison:** YAML and JSON documents are compared as parsed values, XML documents in canonical form.

## Testing

- **Golden tests** per case as in spec 001; for `import` with the repository before and after.
- **Table test** for version and stage.
- **Closure:** `$ref` across several files, WSDL with XSD, a cycle, a missing file, a path outside the directory, a URL.
- **End to end:** a changed document while requests are running, to confirm that no request sees old and new files mixed (assessed in the spec).
