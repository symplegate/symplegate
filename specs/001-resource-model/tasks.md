# 001 Tasks

Work through in order. Tick off each task when its tests pass.

## Setup

- [ ] Initialize Go module `github.com/andreaseri/gatewright`, Go 1.24
- [ ] Add `cmd/gwr` with cobra root command and `validate` and `schema export` subcommands (no logic yet)
- [ ] Add CI workflow: `go vet`, `staticcheck`, `go test ./...`

## Load

- [ ] Walk `platform/` and `domains/<domain>/`, map directory to kind
- [ ] Parse YAML into `yaml.Node`, keep file and position
- [ ] Findings `LOAD_YAML`, `LOAD_MULTI_DOC`, `LOAD_WRONG_DIR`, `LOAD_UNKNOWN_DIR`, `LOAD_FILENAME`

## Schema

- [ ] JSON Schema per kind in `internal/schema/kinds/`, embedded
- [ ] Validate each resource, map errors to node positions, finding `SCHEMA`
- [ ] `gwr schema export <dir>`

## Model and index

- [ ] Typed structs per kind in `internal/model`
- [ ] Index by kind, domain, name and definitions by name and version
- [ ] Finding `DUPLICATE`

## Rules

- [ ] Domains: `DOMAIN_MISMATCH`, `DOMAIN_FORBIDDEN`
- [ ] References: `REF_NOT_FOUND`, `REF_CROSS_DOMAIN`, `REF_WRONG_TYPE`, `REF_VERSION`, `REF_FORM`
- [ ] Definitions: `DEF_SCHEMA_INVALID`, `DEF_WHEN`, `DEF_PHASE`
- [ ] Policy entries: `POLICY_ENTRY_FORM`, `POLICY_CONFIG`, `POLICY_DIRECTION`, `POLICY_PHASE_DOMAIN`, `POLICY_CREDENTIAL_LITERAL`, `POLICY_DUPLICATE_IN_CHAIN`
- [ ] Plans and contracts: `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION`, `CONTRACT_API_DOMAIN`, `CONTRACT_PLAN`, `CONTRACT_DUPLICATE`, `CONTRACT_ENVIRONMENT`, `CONTRACT_EXPIRED`, `CONTRACT_EXPIRING`, `CONTRACT_OVERRIDE`
- [ ] Clients and credentials: `CLIENT_ID_DUPLICATE`, `CLIENT_OWNER`, `CREDENTIAL_PROVIDER`, `CREDENTIAL_UNUSED`
- [ ] Exemptions: `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING`, `EXEMPTION_WILDCARD`, `EXEMPTION_REPLACEMENT`
- [ ] `--now` flag for the validation date

## Report

- [ ] Text, JSON and JUnit writers, sorted findings
- [ ] Exit codes 0, 1, 2 and `--strict`
- [ ] Mask values of `x-type: credential` properties in all outputs

## Acceptance

- [ ] Test repository `valid-concept-examples` with all examples from `docs/concept.md`, no findings
- [ ] One golden test case per rule
- [ ] Test run with networking disabled
- [ ] Schema export test
- [ ] Benchmark with 500 resources under 2 seconds
- [ ] Set status in `spec.md` to "implemented"
