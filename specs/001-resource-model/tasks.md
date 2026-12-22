# 001 Tasks

Work through in order. Tick off each task when its tests pass.

## Setup

- [x] Initialize Go module `github.com/andreaseri/gatewright`, Go 1.26
- [x] Add `cmd/gwr` with cobra root command and `validate` and `schema export` subcommands (no logic yet)
- [x] Add CI workflow: `go vet`, `staticcheck`, `go test ./...`

## Load

- [ ] Walk `platform/` and the tree below `groups/`, check paths against kind and names in the content
- [ ] Parse YAML into `yaml.Node`, keep file and position
- [ ] Findings `LOAD_YAML`, `LOAD_MULTI_DOC`, `LOAD_UNKNOWN_FILE`, `LOAD_NAME`, `PATH_MISMATCH`

## Schema

- [ ] JSON Schema per kind (`Group`, `GroupOverride`, `Contract`, `Environment`, `PolicyDefinition`, `Policy`, `PolicyBinding`, `Exemption`, `LabelDefinition`) in `schemas/v1alpha1/`, embedded via `schemas/schemas.go`; fields of the policy kinds and `LabelDefinition` as in spec 002
- [ ] Validate each resource, map errors to node positions, finding `SCHEMA`
- [ ] `gwr schema export <dir>`

## Merge

- [ ] Merge `group.<env>.yaml` into `group.yaml` with source positions
- [ ] Findings `OVERRIDE_ENVIRONMENT`, `OVERRIDE_STRUCTURE`

## Model and index

- [ ] Typed structs per kind in `internal/model`
- [ ] Index for the base and per environment

## Rules

- [ ] References: `REF_NOT_FOUND`, `REF_CROSS_GROUP`, `REF_VERSION`, `REF_FORM`
- [ ] Groups, clients, APIs: `GROUP_OWNER`, `GROUP_MISSING`, `GROUP_SEGMENT`, `GROUP_DEPTH`, `CLIENT_ID_DUPLICATE`, `CLIENT_CREDENTIAL_VERSION`, `API_HOST_DUPLICATE`, `API_ROUTE_DUPLICATE`, `API_ENVIRONMENT`, `API_UPSTREAM_TLS`
- [ ] Definitions: `DEF_SCHEMA_INVALID`, `DEF_WHEN`, `DEF_PHASE`, `DEF_SERVICE_IMAGE_CONFLICT`
- [ ] Policy entries: `POLICY_ENTRY_FORM`, `POLICY_CONFIG` (without `required`), `POLICY_DIRECTION`, `POLICY_PHASE_OUTSIDE_BINDING`, `POLICY_CREDENTIAL_LITERAL`, `POLICY_FILE_NOT_FOUND`, `POLICY_DUPLICATE_IN_CHAIN`
- [ ] Files: `FILE_LOCATION`, `FILE_UNUSED` incl. files referred to by documents
- [ ] Plans and contracts: `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION`, `CONTRACT_PLAN`, `CONTRACT_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT`, `CONTRACT_SUSPENDED_REASON`, `CONTRACT_OVERRIDE`, `CONTRACT_EXPIRED`, `CONTRACT_EXPIRING`
- [ ] Trust (spec 007): `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_ROOT_MISSING`, `TRUST_SIGNER_UNUSED`
- [ ] Exemptions: `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_WILDCARD`, `EXEMPTION_REPLACEMENT`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING`
- [ ] `--now` flag for the validation date

## Scope and context

- [ ] Separate scope and context in the index; report findings only for resources in scope
- [ ] `--group` (subtrees) and `--env` as comma-separated, repeatable lists; `--platform`, `--context`
- [ ] `-f <file>` and `-f -`: multi-document input, replace by identity, findings point to `<stdin>` or the file
- [ ] `--changed-files`: read changed paths from a file or standard input, map them to scope and environments as in the spec
- [ ] Finding `SCOPE_UNCHECKED` with severity `info`

## Report

- [ ] Text, JSON and JUnit writers, sorted and deduplicated findings
- [ ] Exit codes 0, 1, 2 and `--strict`
- [ ] Mask values of `x-type: credential` properties in all outputs

## Acceptance

- [ ] Test repository `valid-examples` with all examples from `spec.md`, no findings
- [ ] One golden test case per rule
- [ ] Test run with networking disabled
- [ ] Schema export test
- [ ] Benchmark (50 groups, 200 clients, 100 APIs, 500 contracts) under 2 seconds
- [ ] Set status in `spec.md` to "implemented"
