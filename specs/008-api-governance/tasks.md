# 008 Tasks

Work through in order, after the tasks of specs 001 and 002. Tick off each task when its tests pass.

## API metadata

The three tasks on `lifecycle` are built with spec 003 (decided, Andreas, 2026-12-27).

- [ ] API fields `description`, `docs`, `openapi`, `wsdl` in schema and model; finding `API_DOCUMENT_INVALID` (spec 001 built the fields; `API_DOCUMENT_INVALID` is left)
- [ ] `x-from` in `configSchema`: allowed sources, applied after merging, source shown in `gwr explain` (spec 001 checks the values of `x-from` with `DEF_SCHEMA_INVALID`; applying them is left)
- [x] `lifecycle`: schema, no override per environment, findings `API_LIFECYCLE_DATES`, `API_SUNSET_PASSED`, unknown successor
- [ ] API versions: family, version and `gatewright.org/version` from the name; finding `API_VERSION_DUPLICATE`
- [x] Header values from `lifecycle` for the renderer
- [x] `afterSunset`: sunset as a boundary of time slices with `gone`, `410` with `api_sunset` in the resolved model

## Rulesets

- [ ] JSON Schema for `Ruleset`; load from `platform/rulesets/` and from `rulesets` in `group.yaml`; `files/api-rules/` as a known directory (spec 001 built the schema and loads `Ruleset` resources from the platform input and `rulesets` from a `Group`; nothing is evaluated)
- [ ] Select APIs per ruleset and environment; finding `RULESET_NO_MATCH`
- [ ] Input variables per target, unset values as in the spec, credentials only as references
- [ ] Variables `previous` and `versions`
- [ ] Target `client`: all clients in the ruleset's reach without `selector`, effective `credential.path`, `credential.version` `0` if unset, location in `group.<env>.yaml`; `scope.client` in exemptions; standard ruleset `pinned-credentials`
- [ ] Compile expressions with type check, `days()`, cost limit; findings `RULESET_EXPRESSION`, `RULE_FAILED`
- [ ] Evaluate rules per target, deduplicate across environments; finding `RULE_VIOLATED` with `rule` and `docs` in all output formats

## OpenAPI

- [ ] Compare `vacuum` with Spectral on the standard rulesets and at least one published style guide
- [ ] Check Spectral files: only local `extends`, no custom functions; finding `RULESET_OPENAPI`
- [ ] Run OpenAPI rules, map severity and location; the same document in YAML and JSON gives the same findings

## Base and enforcement

- [ ] `--base`: load, merge and resolve `groups/` of the base with the current platform; compare targets by identity
- [ ] Change rules: `old`, `today`, `target: removed-api`; finding `RULE_NEEDS_BASE`
- [ ] Decide between `oasdiff` and `libopenapi/what-changed`; `builtin: openapi-breaking`
- [ ] `enforce: warn`, `new` and `all`

## Exemptions

- [ ] `rule` in `Exemption`; finding `EXEMPTION_FORM`; existing exemption findings for rules
- [ ] Severity after expiry, depending on whether the target changed

## Report and catalog

- [ ] `gwr report` with text, JSON and Markdown output, `--ruleset`, `--base`
- [ ] Standard rulesets in `catalog/rulesets/` with one page each
- [ ] Pipeline templates (G-11) pass `--base` in pull requests

## Acceptance

- [ ] Test repository with all examples of this spec
- [ ] One golden test case per rule
- [ ] Table test for severities
- [ ] Benchmarks: expression rules under 2 seconds, OpenAPI rules under 15 seconds
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): API governance, `Ruleset`, Set rules for API definitions, Deprecate and retire an API
