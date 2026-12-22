# 001 Tasks

Work through in order, one pull request per section. Tick off each task when its tests pass. From the skeleton on, every section also keeps `valid-examples` free of findings.

> **To revise (2026-12-22):** `spec.md` no longer prescribes a layout; `--platform` and `--source` name the inputs (section Inputs, open decision 27 of the concept). The sections Load, Files, Scope, and Changed files and context below still list the fixed layout: `LOAD_MULTI_DOC`, `LOAD_UNKNOWN_FILE` and `PATH_MISMATCH` are gone, `LOAD_DUPLICATE`, `SOURCE_KIND` and `SOURCE_GROUP` are new, and the acceptance criteria 25 to 28 are new. Revise them before they are implemented.

## Setup

- [x] Initialize Go module `github.com/andreaseri/gatewright`, Go 1.26
- [x] Add `cmd/gwr` with cobra root command and `validate` and `schema export` subcommands (no logic yet)
- [x] Add CI workflow: `go vet`, `staticcheck`, `go test ./...`
- [x] Pin the behaviour of the YAML and JSON Schema libraries with tests

## Spec update

- [x] Settle the open points of `spec.md`, replace the design in `plan.md`, regroup this list, set the status to "approved"

## Skeleton

- [x] Finding type: code, severity, file, line, column, message, scope units; sort and deduplication
- [x] JSON and text writers with `summary`; `--format text|json`
- [x] `[path]`, `--now`, `--strict`; exit codes 0, 1 and 2; one line on standard error for exit code 2
- [x] Pipeline: `index.Build` and `validate.Run`; the stages and rules follow in the next sections
- [x] Golden test harness (`args`, `stdin`, `exit`, `expected.*`, `GWR_UPDATE_GOLDEN`) and the meta test that every code defined so far has a case whose `expected.json` contains only that code
- [x] Pin cobra `StringSlice` and `StringArray` and JSON `SetEscapeHTML(false)` with tests
- [x] Test repository `valid-examples` with all examples from `spec.md`, no findings
- [x] CI: smoke job, `test-offline` job with networking disabled, `make guard-imports`

## Load

- [ ] Walk `platform/` and the tree below `groups/` into a file inventory; skip hidden files and symbolic links
- [ ] Kind registry and the reference grammar `<group-path>:<name>`; pin `golang.org/x/mod/semver` with a test
- [ ] Parse YAML into the source tree, keep file and position; report what the library does not check
- [ ] Findings `LOAD_YAML`, `LOAD_MULTI_DOC`, `LOAD_UNKNOWN_FILE`, `LOAD_NAME`, `PATH_MISMATCH`
- [ ] Findings `GROUP_MISSING`, `GROUP_SEGMENT`, `GROUP_DEPTH`
- [ ] Missing or unreadable platform directory, unreadable repository file: exit code 2
- [ ] Count the resource files for `summary.files`; `valid-examples` then reports 11 files

## Schema

- [ ] JSON Schema per kind (`Group`, `GroupOverride`, `Contract`, `Environment`, `PolicyDefinition`, `Policy`, `PolicyBinding`, `Exemption`, `LabelDefinition`, `Ruleset`) in `schemas/v1alpha1/`, embedded via `schemas/schemas.go`; fields of the policy kinds and `LabelDefinition` as in spec 002, of `Ruleset` as in spec 008, of `trust` as in spec 007
- [ ] Converter from the source tree to generic values; pin format assertion: `2027-02-30` fails `format: date`
- [ ] Validate each resource, map errors to node positions, finding `SCHEMA`
- [ ] `gwr schema export <dir>` and the export test; missing or unwritable `<dir>`: exit code 2
- [ ] Leak test for every schema error kind

## Merge, model and index

- [ ] Merge `group.<env>.yaml` into `group.yaml` with source positions; a test that a merged value reports the override's file and line
- [ ] Findings `OVERRIDE_ENVIRONMENT`, `OVERRIDE_STRUCTURE`
- [ ] Typed structs per kind in `internal/model`, decoded best effort
- [ ] Index for the base and per environment; an API and its contracts absent outside the API's `environments`
- [ ] Deduplication across variants with the environment suffix
- [ ] Finding `CONTRACT_PLAN`

## Rules: references, groups, clients and APIs

- [ ] References: `REF_NOT_FOUND`, `REF_CROSS_GROUP`, `REF_VERSION`, `REF_FORM`
- [ ] Groups, clients, APIs: `GROUP_OWNER`, `CLIENT_ID_DUPLICATE`, `CLIENT_CREDENTIAL_VERSION`, `API_HOST_DUPLICATE`, `API_ROUTE_DUPLICATE`, `API_ENVIRONMENT`, `API_UPSTREAM_TLS`

## Rules: definitions and policy entries

- [ ] Compile each `configSchema` with the extension vocabulary; validation without `required`
- [ ] Definitions: `DEF_SCHEMA_INVALID`, `DEF_WHEN`, `DEF_PHASE`, `DEF_SERVICE_IMAGE_CONFLICT`
- [ ] Policy entries: `POLICY_ENTRY_FORM`, `POLICY_CONFIG`, `POLICY_DIRECTION`, `POLICY_PHASE_OUTSIDE_BINDING`, `POLICY_CREDENTIAL_LITERAL`, `POLICY_DUPLICATE_IN_CHAIN`
- [ ] Mask values of `x-type: credential` properties in all outputs

## Rules: plans and contracts

- [ ] `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION`
- [ ] `CONTRACT_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT`, `CONTRACT_SUSPENDED_REASON`, `CONTRACT_OVERRIDE`, `CONTRACT_EXPIRED`, `CONTRACT_EXPIRING`

## Rules: exemptions and trust

- [ ] Exemptions: `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_WILDCARD`, `EXEMPTION_REPLACEMENT`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING`
- [ ] Trust (spec 007): `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_SIGNER_UNUSED`

## Files

- [ ] One collector for every field that names a file
- [ ] Files a document refers to: `$ref`, `import`, `include`, `extends`
- [ ] `FILE_LOCATION`, `POLICY_FILE_NOT_FOUND`, `TRUST_ROOT_MISSING`, `FILE_UNUSED`
- [ ] Cases for a `$ref`, an XSD import chain, a rule file's `extends`, and a file named in the wrong letter case

## Scope

- [ ] Separate scope and context; report findings only for units in scope
- [ ] `--group` (subtrees, leading `/` optional) and `--env` as comma-separated, repeatable lists; `--platform`; `--base`; unknown `--group` or `--env`, unreadable `--platform` or `--base`: exit code 2
- [ ] `-f <file>` and `-f -`: multi-document input, replace by identity, findings point to `<stdin>` or the file; unreadable input and `-f -` given twice: exit code 2

## Changed files and context

- [ ] `--changed-files`: read changed paths from a file or standard input, map them to scope and environments as in the spec; one test per row of the table; unreadable input and `-f -` with `--changed-files -`: exit code 2
- [ ] `--context platform`; finding `SCOPE_UNCHECKED` with severity `info`; an invalid `--context` value: exit code 2

## Report and acceptance

- [ ] JUnit writer and `--format junit`, added to the leak test; scope and environments in the text summary
- [ ] The meta test also fails when one of the 56 codes of `spec.md` is not defined
- [ ] Performance test (50 groups, 200 clients, 100 APIs, 500 contracts) under 2 seconds
- [ ] Run without Git, outside a Git repository
- [ ] Every acceptance criterion names its test; set status in `spec.md` to "implemented"

## Acceptance criteria by section

| Criterion | Section |
| --- | --- |
| 1, 2, 9 | Skeleton, confirmed in Report and acceptance |
| 4, 18, 22 | Load |
| 10 (`SCHEMA`), 11 | Schema |
| 3, 5 | Merge, model and index |
| 21, 23 | Rules: references, groups, clients and APIs |
| 7 (text and JSON), 10 (`DEF_SERVICE_IMAGE_CONFLICT`) | Rules: definitions and policy entries |
| 6, 8 | Rules: plans and contracts |
| 24 | Rules: exemptions and trust |
| 13, 15, 16, 20 | Scope |
| 14, 17 | Changed files and context |
| 7 (JUnit), 12, 19 | Report and acceptance |
