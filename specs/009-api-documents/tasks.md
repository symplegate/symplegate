# 009 Tasks

Work through in order, after the tasks of specs 001, 002 and 008. Tick off each task when its tests pass.

## Version and stage

- [x] Adopt the change in spec 004 (see "Changes in other specs")
- [ ] Version and stage from `info.version` or the version directory, which must match for OpenAPI; finding `DOCUMENT_VERSION`
- [ ] `api.document.stage` in CEL, built-in label `gatewright.org/stage`
- [ ] Field `environments` of an API; findings `API_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT` (spec 001 built the field and both findings)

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
