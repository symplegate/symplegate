# 001 Tasks

Work through in order, one pull request per section. Tick off each task when its tests pass. From the skeleton on, every section also keeps `valid-examples` free of findings.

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
- [x] `[path]` (replaced by `--platform` and `--source`, see Inputs), `--now`, `--strict`; exit codes 0, 1 and 2; one line on standard error for exit code 2
- [x] Pipeline: `index.Build` and `validate.Run`; the stages and rules follow in the next sections
- [x] Golden test harness (`args`, `stdin`, `exit`, `expected.*`, `GWR_UPDATE_GOLDEN`) and the meta test that every code defined so far has a case whose `expected.json` contains only that code
- [x] Pin cobra `StringSlice` and `StringArray` and JSON `SetEscapeHTML(false)` with tests
- [x] Test repository `valid-examples` with all examples from `spec.md`, no findings
- [x] CI: smoke job, `test-offline` job with networking disabled, `make guard-imports`

## Inputs

- [x] `--platform <path>` and `--source [<group-path>=]<path>` replace `[path]`; at least one `--platform`
- [x] Exit code 2 for no `--platform`, a positional argument, a malformed `--source`, the same path in two inputs, and an input that does not exist or cannot be read
- [x] Golden harness: each case runs inside its `repo/` with the inputs of the example arrangement, unless `args` names its own; CI smoke commands
- [x] `plan.md` and this list revised for explicit inputs

## Load

- [x] Walk the inputs into the inventory; a file that several inputs reach belongs to the one with the longest path; skip names that start with `.` and symbolic links
- [x] Kind registry (platform kinds, name-keyed maps, schema files), identities and the reference grammar `<group-path>:<name>`; pin `golang.org/x/mod/semver` with a test
- [x] Parse YAML into the source tree, keep file and position; resource and data files by their first document; several resources per file; report what the library does not check
- [x] Findings `LOAD_YAML`, `LOAD_NAME`, `LOAD_DUPLICATE`, `SOURCE_KIND`, `SOURCE_GROUP`; an unparsable `.yaml` below a directory keeps its `LOAD_YAML` until the Files section drops it for used data files
- [x] Findings `GROUP_MISSING`, `GROUP_SEGMENT`, `GROUP_DEPTH`
- [x] Scope units on every finding: the group, the contract, the platform resource by kind and identity, or the file
- [x] A file below an input that cannot be read: exit code 2
- [x] Count the resource files for `summary.files`; `valid-examples` then reports 11 files, and 14 with the three that spec 002 adds
- [x] Cases for criterion 1: the resources of `valid-examples` in another arrangement, and read with one source per group

## Schema

- [x] JSON Schema per kind (`Group`, `GroupOverride`, `Contract`, `Environment`, `PolicyDefinition`, `Policy`, `PolicyBinding`, `Exemption`, `LabelDefinition`, `Ruleset`) in `schemas/v1alpha1/`, embedded via `schemas/schemas.go`; fields of the policy kinds and `LabelDefinition` as in spec 002, of `Ruleset` as in spec 008, of `trust` as in spec 007
- [x] Converter from the source tree to generic values; pin format assertion: `2027-02-30` fails `format: date`
- [x] Validate each resource, map errors to node positions, finding `SCHEMA`
- [x] `gwr schema export -o <dir>` and the export test; missing `-o` or unwritable `<dir>`: exit code 2
- [x] Leak test for every schema error kind (text and JSON; JUnit is added with the JUnit writer)

## Merge, model and index

- [x] Merge `group.<env>.yaml` into `group.yaml` with source positions; a test that a merged value reports the override's file and line
- [x] Findings `OVERRIDE_ENVIRONMENT`, `OVERRIDE_STRUCTURE`
- [x] Typed structs per kind in `internal/model`, decoded best effort; a `SCHEMA` finding leaves out the smallest part that contains it
- [x] Index for the base and per environment; an API and its contracts absent outside the API's `environments`
- [x] Deduplication across variants with the environment suffix
- [x] Finding `CONTRACT_PLAN`
- [x] `GroupOverride` refers to its group with `metadata.group` instead of `metadata.name`: schema, load stage, model, messages and test data; cases for criterion 29

## Rules: references, groups, clients and APIs

- [x] A finding that occurs only after merging and points to `group.yaml` moves to the override value of its resource that takes part; a finding that involves two resources carries both occurrences and points to the one from an override (spec 001, Overrides; Findings that involve two resources)
- [x] Lookups: clients, environments, definitions by version, named policies up the tree, bindings of a level; whether a position lies in an override of the variant
- [x] References: `REF_NOT_FOUND`, `REF_CROSS_GROUP`, `REF_VERSION`, `REF_FORM`; `SOURCE_GROUP` only for a contract `api` in the form `<group-path>:<name>`
- [x] Groups, clients, APIs: `GROUP_OWNER`, `CLIENT_ID_DUPLICATE`, `CLIENT_CREDENTIAL_VERSION`, `API_HOST_DUPLICATE`, `API_ROUTE_DUPLICATE`, `API_ENVIRONMENT`, `API_UPSTREAM_TLS`; `methods: []` is `SCHEMA`
- [x] Cases: one per clause, plus findings only in an environment, moved findings and follow-up findings

## Rules: definitions and policy entries

- [x] Compile each `configSchema` with the extension vocabulary; validation without `required`
- [x] Definitions: `DEF_SCHEMA_INVALID`, `DEF_WHEN`, `DEF_PHASE`, `DEF_SERVICE_IMAGE_CONFLICT`
- [x] Policy entries: `POLICY_ENTRY_FORM`, `POLICY_CONFIG`, `POLICY_DIRECTION`, `POLICY_PHASE_OUTSIDE_BINDING`, `POLICY_CREDENTIAL_LITERAL`, `POLICY_DUPLICATE_IN_CHAIN`
- [x] Case: an entry with `POLICY_ENTRY_FORM` still has its references checked (spec 001, Follow-up findings): `policy-entry-form-references`
- [x] Mask values of `x-type: credential` properties in all outputs: text and JSON now, JUnit with the report milestone; `TestCredentialValuesNeverAppear`

## Rules: plans and contracts

- [x] Names of the standard policies (decided, open decision 29 of the concept): `gwr-rate-limit`, `gwr-jwt` and `gwr-oas-validation` in `valid-examples`, its two variants and every case whose API has plans, and in the two descriptions in `schemas/v1alpha1/group.json` and `contract.json`
- [x] `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION`
- [x] `CONTRACT_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT`, `CONTRACT_SUSPENDED_REASON`, `CONTRACT_OVERRIDE`, `CONTRACT_EXPIRED`, `CONTRACT_EXPIRING`

## Rules: exemptions and trust

- [x] Exemptions: `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_WILDCARD`, `EXEMPTION_REPLACEMENT`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING`; the expiry dates shared with `CONTRACT_EXPIRED` and `CONTRACT_EXPIRING`
- [x] `POLICY_CREDENTIAL_LITERAL` on the `replacement` of an exemption without `ref`
- [x] Trust (spec 007): `TRUST_SIGNER_INVALID`, `TRUST_SIGNER_UNKNOWN`, `TRUST_SIGNERS_MISSING`, `TRUST_SIGNER_UNUSED`; key and regexp checks in `internal/trust`; case for criterion 24 (`trust-signer-unknown`)

## Files

- [x] One collector for every field that names a file; paths relative to the file that names them and inside the input of its resource
- [x] Files a document refers to: `$ref`, `import`, `include`, `extends`
- [x] `FILE_LOCATION`, `POLICY_FILE_NOT_FOUND`, `TRUST_ROOT_MISSING`, `FILE_UNUSED`; drop `LOAD_YAML` for an unparsable `.yaml` that is used as a data file
- [x] A named file that cannot be read: exit code 2
- [x] Cases for a `$ref`, an XSD import chain, a rule file's `extends`, a file named in the wrong letter case, a path that leaves the input, an absolute path, a path through a symbolic link, a named file next to a file input, and the same `openapi` value in a `group.yaml` and a `group.<env>.yaml` that lie in different directories

## Scope

- [x] Separate scope and context; report findings only for units in scope; a finding about a file in a bound source belongs to the group of the source; a finding that involves two resources points to the side in scope, also `LOAD_DUPLICATE` (`scope-group-bound-source`, `scope-group-duplicate`)
- [x] `--group` (subtrees, leading `/` optional) and `--env` as comma-separated, repeatable lists; `--base`; unknown `--group` or `--env`, unreadable `--base`, an empty value or item: exit code 2, in the order of spec 001, Exit codes; cases for criterion 13 (`scope-group`, `TestScopeGroupHidesOtherGroups`) and 20 (`scope-group-env`, `TestScopeListForms`), `scope-group-contracts`, `scope-group-left-out`, `scope-env`, `scope-env-left-out`; `TestScopeExitCode2`, `TestScopeOrderOfExitCode2`
- [x] `-f <file>` (long form `--file`) and `-f -`: multi-document input, replace by identity, named files resolved from the replaced resource's file or, for an added resource, from the `-f` file, findings point to `<stdin>` or the file; unreadable input and `-f -` given twice: exit code 2; cases for criterion 15 (`scope-pipe-contract`) and 16 (`scope-pipe-host`, `scope-pipe-host-file`, `scope-pipe-host-group`), the other `scope-pipe-*` and the `scope-merge-*` cases, `TestScopePipedFileTwice`, `TestScopePipedDataFile`, `TestScopePipedFileInputs`, `TestFilesUnreadableNamedByAPipedResource`, `TestFilesPipedOpenOrigin`, `TestFilesPipedLink`; the leak test also reads standard input (`scope-pipe-credential`)

## Changed files and context

- [x] `--changed-files`: read changed paths from a file or standard input and look each up in the inventory; map a resource file by the kinds of its resources, a data file by the resources that name it, and a path that does not exist by its input; one test per row of the table; unreadable input and `-f -` with `--changed-files -`: exit code 2 (rows: `changed-marked-all` (the line `.`), `changed-identity-renamed` and `changed-identity-renamed-group` (a change of identity in place), `changed-group`, `changed-override`, `changed-contract`, `changed-environment`, `changed-definition`, `changed-definition-rate-limit`, `changed-platform-resource`, `changed-data-used`, `changed-data-through-document`, `changed-data-unused`, `changed-deleted-bound`, `changed-deleted-unbound`, `changed-deleted-platform`, `changed-load-yaml-bound`, `changed-load-yaml-unbound`, `changed-load-yaml-platform`, `changed-no-identity`, `changed-no-identity-unbound`, `changed-no-identity-platform`, `changed-nothing`; what the rows select and environments per unit: `changed-definition-rate-limit-contract`, `changed-definition-rate-limit-context`, `changed-override-unknown-env`, `changed-override-unknown-env-other`, `changed-override-left-out-env`, `changed-data-unused-bound`, `changed-several`, `changed-several-rows`, `changed-several-resources`, `changed-env-per-unit`, `changed-env-per-unit-side`, `changed-env-narrow`, `changed-env-suffix`, `TestContractEnvironments`, `TestChangedDefinitionReferences`, `TestChangedDataFiles`, `TestChangedUnreadableDocuments`, `TestChangedNamedAcrossInputs`, `TestChangedDefinitionReferencesWithoutIdentity`; reading the list: `TestParse`, `TestParseErrors`, `TestChangedLineForms`, `TestChangedInputsOfAPath`, `TestChangedLinks`, `TestChangedLetterCase`, `TestChangedSpellings`, `TestChangedDotFileInput`, `TestChangedUnlistable`, `TestChangedPiped`; exit code 2 and its order: `TestScopeExitCode2`, `TestScopeOrderOfExitCode2`, `TestChangedListExitCode2`, `TestChangedOrderOfExitCode2`)
- [x] `--context platform`; finding `SCOPE_UNCHECKED` with severity `info`; an invalid `--context` value: exit code 2 (`context-platform`, `context-platform-changed`, `TestContextPlatform`, `TestScopeExitCode2`)

## Report and acceptance

- [x] JUnit writer and `--format junit`, added to the leak tests; scope and environments in the text summary (`TestWriteJUnit`, `TestWriteJUnitEscapesEveryValue`, `TestScopeInTheSummary`, `scope-summary-no-environment`, `scope-summary-left-out-environment`, `scope-pipe-left-out-environments`, `TestScopeSummaryOfPipedInputs`, `expected.txt` of `scope-pipe-written-dir`, `expected.xml` in `valid-examples`, `contract-plan`, `contract-expired`, `context-platform`, `load-yaml-syntax`, `scope-pipe-contract`, `policy-credential-literal-masked`; `expected.txt` in the scope cases)
- [x] The meta test also fails when one of the 57 codes of `spec.md` is not defined (`TestSpecCodesAreDefined`)
- [x] Cases for clauses that had no case holding only their code (`load-name-entry-keys`, `policy-duplicate-in-chain-lists`, `override-structure-key-name`), for criterion 28 in files and directories named freely (`names-arranged`), and the scope checks of criteria 14, 17 and 20 (`TestContextPlatformWithoutStrict`; an unrelated contract in `changed-override` and `changed-deleted-bound`; an override for prod in `scope-group-env`)
- [x] Performance test (50 groups, 200 clients, 100 APIs, 500 contracts) under 2 seconds (`TestPerformance`)
- [x] Run without Git, outside a Git repository (`TestWithoutGit`, CI job `smoke`)
- [x] Every acceptance criterion names its test; set status in `spec.md` to "implemented" (see the table below)

## Trust decisions

Decided on 2026-12-27, after the status was set to "implemented". The code follows with these tasks.

- [x] An Ed25519 key is `TRUST_SIGNER_INVALID` as a key of the wrong type; the check of its point goes, with its message and its tests; `plan.md` updated; the example key of the test data, an Ed25519 key in 75 files, becomes an ECDSA P-256 key
- [x] No class `release`: removed from `schemas/v1alpha1/environment.json` and the model, so `verify.release` is `SCHEMA`; cases updated
- [x] `TRUST_CLASS_UNVERIFIED`: a warning at the key of a class with `mode` `enforce` or `warn` that is not `bundle`; one list of the verified classes in `internal/trust`; a case that holds only this code; the row in the Trust table of `spec.md`, and 57 codes in `TestSpecCodesAreDefined`

## Registry of codes

Decided on 2026-12-28, for the page Findings of the documentation site (spec 012).

- [x] `finding.Define` takes the severity and the meaning of a code, and at most one lower severity with its condition; a finding takes its severity from its code everywhere it is built (`TestDefineNeedsSeverityAndMeaning`, `TestCodeSeverity`); `DEF_MERGE` and `POLICY_CREDENTIAL_LITERAL` move to `internal/schema`, because index and resolve pass them
- [x] Every code gets its severity and one sentence of meaning
- [x] `TestSpecCodesAreDefined` compares the severity of each code with its code table; a test fails if code outside `internal/finding` sets a severity of its own (`TestSeverityComesFromTheCode`, `TestChosenSeverities`)

## Acceptance criteria by section

| Criterion | Section |
| --- | --- |
| 1, 2, 9 | Skeleton; the other arrangements of 1 in Load; confirmed in Report and acceptance |
| 18 | Inputs |
| 4, 22, 25 | Load |
| 10 (`SCHEMA`), 11 | Schema |
| 3, 5 | Merge, model and index |
| 21, 23 | Rules: references, groups, clients and APIs |
| 7 (text and JSON), 10 (`DEF_SERVICE_IMAGE_CONFLICT`) | Rules: definitions and policy entries |
| 6, 8 | Rules: plans and contracts |
| 24 | Rules: exemptions and trust |
| 13, 15, 16, 20 | Scope |
| 14, 17 | Changed files and context |
| 26, 27 | Files |
| 7 (JUnit), 12, 19, 28 | Report and acceptance |

## Acceptance criteria and their tests

Golden cases are those of `testdata/validate/`, run by `TestGolden`; the other names are Go tests or CI jobs.

| Criterion | Tests |
| --- | --- |
| 1 | `valid-examples`, `valid-examples-arranged`, `valid-examples-per-group`; CI job `smoke` |
| 2 | `TestEveryDefinedCodeHasACase`, `TestSpecCodesAreDefined`; a clause whose finding always comes with another (decided in criterion 2): `policy-duplicate-in-chain-prefix`; clauses a repository cannot hold: `TestFilesSymbolicLink` and the other table tests in `cmd/gwr/files_test.go`, `changed_test.go` and `internal/load` |
| 3 | `contract-plan`, `contract-expired-still-checked` |
| 4 | `source-group-contract`, `source-group-group`, `source-group-unbound`, `source-kind` |
| 5 | `override-structure-key` |
| 6 | `plan-rate-limit-override` |
| 7 | `policy-credential-literal`, `policy-credential-literal-masked` (with `expected.xml`); `TestCredentialValuesNeverAppear` in text, JSON and JUnit |
| 8 | `contract-expired`, `contract-expired-strict`; `TestValidateExitCodesWithFindings` |
| 9 | CI job `test-offline` (sandbox without network, and the traced sockets of the tests of `cmd/gwr`); `make guard-imports` for linux, darwin and windows on amd64 and arm64, and for the binary of `go install` (imports, cgo, code that is not Go and Go files only a cgo build compiles, direct system calls, and the socket functions each binary links) |
| 10 | `def-service-image-conflict`, `def-service-image-conflict-schema`, `schema-local-digest` |
| 11 | `TestExportedSchemasAgreeWithTheGoldenCases`, `TestExportedDatesWithoutFormatAssertion`, `TestSchemaExportWritesTheFiles` |
| 12 | `TestPerformance` |
| 13 | `scope-group`, `TestScopeGroupHidesOtherGroups` |
| 14 | `context-platform` (with `--strict`), `TestContextPlatformWithoutStrict`, `TestContextPlatform` |
| 15 | `scope-pipe-contract` |
| 16 | `scope-pipe-host`, `scope-pipe-host-file`, `scope-pipe-host-group` |
| 17 | `changed-override`, `changed-deleted-bound` (each with a contract that references neither group) |
| 18 | `TestValidateExitCode2`, `TestScopeOrderOfExitCode2` |
| 19 | `TestWithoutGit`; CI job `smoke`; `make guard-imports` for linux, darwin and windows on amd64 and arm64, and for the binary of `go install` (no `os/exec`, no direct system call, and no function each binary links starts a program); the traced programs of `test-offline` |
| 20 | `scope-group-env`, `TestScopeListForms` (findings and text summary) |
| 21 | `group-owner-missing`, `valid-examples` |
| 22 | `group-depth`, `group-segment`, `group-named-files`, `group-missing` |
| 23 | `ref-form-contract-client` |
| 24 | `trust-signer-unknown`, `valid-examples`; an Ed25519 key: `trust-signer-invalid-public-key`; `verify.release`: `trust-class-release`; a class that nothing verifies: `trust-class-unverified` |
| 25 | `load-duplicate`, `TestTheFirstDuplicateIsUsed` |
| 26 | `file-location`, `file-override-directory`, `TestResolve` |
| 27 | `file-unused` |
| 28 | `names-arranged`, `valid-examples-arranged`, `valid-examples-per-group`, `group-named-files`, `changed-several-resources` |
| 29 | `schema-override-name`, `schema-override-name-and-group`, `group-missing-override` |

## Documentation

- [x] Its pages on the documentation site (spec 012): its concepts, the guides for API, client and platform teams that use it, `gwr validate`, `gwr schema export`, its kinds and JSON Schemas
