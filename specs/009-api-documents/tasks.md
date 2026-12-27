# 009 Tasks

Work through in order, after the tasks of specs 001, 002 and 008. Tick off each task when its tests pass.

## Version and stage

- [x] Adopt the change in spec 004 (see "Changes in other specs")
- [ ] Finding `DOCUMENT_VERSION` for every document that an API names: `info.version` and `wsdlVersion` are semantic versions, and `wsdl` needs `wsdlVersion` (MVP, built with spec 010; decided, Andreas, 2026-12-27)
- [ ] Stage from the version in `info.version`, for WSDL in `wsdlVersion`; the name of a directory is not read
- [ ] `api.document.stage` in CEL, built-in label `gatewright.org/stage`: a selector with the key is no longer `LABEL_RESERVED`, a version that cannot be read makes the label unknown, and the golden files of `gwr explain` get the label (spec 002)
- [x] Field `environments` of an API; findings `API_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT` (built with spec 001; spec 002 leaves the API out of the resolved model)

## Rules

- [ ] `builtin: document-immutable`
- [ ] `openapi-breaking` for development documents against `group.yaml`, as a warning
- [ ] Standard ruleset `stable-documents` in the catalog
- [ ] Version and stage in `gwr report`

## Files

- [x] All files a document references, for OpenAPI, WSDL and XSD (spec 001 follows them for `FILE_UNUSED`, through `$ref`, `import`, `include` and `extends`; spec 003 puts them into the bundle)
- [x] Bundle path with digest in `gwr render`

## Import

- [ ] `gwr document import` with `--env` and `--version`; finding `DOCUMENT_CHANGED`
- [ ] Set the field and remove outdated overrides without touching other lines
- [ ] Remove version directories that nothing references
- [ ] Pipeline template (G-11) for the team's repository: import and pull request

## Acceptance

- [ ] Test repository with all examples of this spec
- [ ] One golden test case per rule
- [ ] End-to-end test: document change under load
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): API governance, with spec 008
