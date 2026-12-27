# 009 API Documents

Status: draft

An API document is the OpenAPI or WSDL file that describes an API. This spec defines how it gets from the repository where a team writes it into the policy that validates requests, how its version is determined, and how a version in development is told apart from a stable one. A development version can run in `test` while `prod` keeps the last stable one, and the same rules apply to both kinds of document.

Background: [docs/concept.md](../../docs/concept.md), sections "Versions of API Documents" and "Local ext_proc Services". The API fields `openapi` and `wsdl` and the rulesets are in [spec 008](../008-api-governance/spec.md), environments and overrides in [spec 001](../001-resource-model/spec.md), the bundle in [spec 005](../005-bundle-format/spec.md).

Everything in this spec is a proposal unless marked as decided.

## Requirements covered

The phase column is a proposal.

| ID | Requirement | Phase |
| --- | --- | --- |
| G-13 | Version and stage of API documents: `development` or `stable`; stable versions never change, `prod` takes only stable ones | V1; the form of the version is checked from the MVP on (decided, Andreas, 2026-12-27) |
| G-14 | Take over documents from the team's own repository, with all files they reference | V1 |
| C-15 | `gwr document import` | V1 |
| E-04, E-12 | Load OAS, WSDL and XSD at runtime | the referenced files, see "On the gateway" |
| P-05 | Detect incompatible changes | comparison for development versions |

**Built so far.** Spec 001 built the fields `wsdlVersion` and `environments` with `API_ENVIRONMENT` and `CONTRACT_API_ENVIRONMENT`, and it follows the references of a document. Spec 003 puts a document with its files into the bundle, under the path with the digest (spec 005). Of what is left, the MVP needs only `DOCUMENT_VERSION` (see Validation rules). Stages, the rules about them and `gwr document import` are V1.

## Scope

In scope:

- The way of a document from the team's repository to the validator.
- Version and stage of a document, and which stage an environment accepts.
- Documents that consist of several files.
- The command `gwr document import`.

Out of scope:

- The validator itself, e.g. which parts of a request it checks ([spec 010](../010-validators/spec.md)).
- Schemas that belong to a single policy instead of an API, e.g. a JSON Schema for V-03. They stay a property with `x-type: file` in the policy's `config` (spec 001, Files); versions and stages do not apply to them.
- Generating `group.yaml` from a document (G-10).
- A portal that publishes documents. `gwr report --format json` provides version, stage and path per environment for one.

## From the team's repository to the policy

| Step | Who | What happens | Defined in |
| --- | --- | --- | --- |
| 1 | team's repository | the document is written by hand or generated from code | – |
| 2 | its pipeline | `gwr document import` copies the document into the configuration repository and sets `openapi` of the API; the pipeline opens the pull request | this spec |
| 3 | pull request | `gwr validate` checks the document, the governance rules and incompatible changes | spec 008 |
| 4 | `gwr render` | a policy with `x-from: api.openapi` gets the document of its API; the document goes into the bundle | specs 002, 005, 008 |
| 5 | agent | writes the document to `/etc/gwr/files/` and then the configuration that points to it | specs 004, 005 |
| 6 | validator | loads the document and checks requests against it, without a restart | V-01, V-02 |

Teams therefore name the document once, at the API, and never in the policy:

```yaml
# groups/billing/group.yaml, excerpt
apis:
  invoices:
    openapi: files/api-specs/invoices/1.4.2/openapi.yaml
    policies:
      - ref: gwr-oas-validation@1        # takes the document from openapi
```

The policy entry can also be missing here: a platform binding can require `gwr-oas-validation` for many APIs, and each one uses its own document (spec 008).

**The configuration repository holds the content, not a link.** A reference such as `oci://...` or a URL would save the copy, but `validate`, the governance rules and the comparison with the previous version need the content, and they run without network access (decided, concept). With a copy, the pull request shows what changes in the document. A registry such as Exchange or Apicurio can still be the source: the pipeline downloads the file and passes it to `gwr document import`.

## Three versions

Three things have a version, and they change independently:

| What | Example | Where | Changes |
| --- | --- | --- | --- |
| Policy definition | `gwr-oas-validation@1` | `platform/policy-definitions/` | when the platform releases a new validator or new options |
| API | `invoices-v2` | name of the API (spec 008, open decision 23) | with an incompatible change; both versions run side by side |
| API document | `1.5.0` | `info.version` in the document | with every change of the document |

This spec is about the third one.

## Version and stage of a document

Decided (open decision 24): the version of a document shows whether it is in development or stable. The version of an OpenAPI document is its field `info.version`. The field is required and means the version of the document, not of the implementation (documented, [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0.html)). It must be a [semantic version](https://semver.org/), and its form gives the stage:

| `info.version` | Stage | Rule |
| --- | --- | --- |
| `1.5.0-dev.3`, `1.5.0-rc.1`, `1.5.0-SNAPSHOT` | `development` | content may change at any time, also without a new version |
| `1.5.0` | `stable` | content never changes; every change needs a new version |

- **Why the version:** semantic versioning already defines both rules. A version with a suffix after a hyphen is a pre-release that may still break, and a released version must not be modified (documented, [items 3 and 9](https://semver.org/)). Build tools already produce such versions, the stage cannot contradict the document, and everyone who reads the document sees it.
- **`deprecated` is not a stage of a document.** An API is deprecated, not a file; see `lifecycle` in spec 008.
- **Development and `v0` differ.** `v0` is an API without a promise of compatibility that real clients may use, also in `prod`. A development document is an unfinished version that never reaches `prod`.
- **WSDL has no version field** (documented, [WSDL 1.1](https://www.w3.org/TR/wsdl.html)). The API states the version next to the document, `wsdlVersion: 2.1.0` (proposal). Until 2026-12-22 it was the name of the directory; names of directories no longer carry meaning (spec 001, Inputs).
- **For OpenAPI, `info.version` is the only source.** Where the document lies is up to the organization: `files/api-specs/invoices/openapi.yaml` is enough as long as there is only one version at a time, and one directory per version, `files/api-specs/invoices/1.4.2/openapi.yaml`, allows several side by side. The name of the directory is not read. `gwr document import` always uses one directory per version. When a new version replaces an old one, Git recognizes the moved file as a rename and the pull request shows only the changed lines. The first development version next to a stable one appears as a new file (both tested with a small document); there `openapi-breaking` points out what matters for clients.

The stage is available in three places:

| Place | Name | Example |
| --- | --- | --- |
| Rules in CEL (spec 008) | `api.document.stage`: `development`, `stable`, or `""` without a document | `api.document.stage != "development"` |
| Selectors of bindings, rulesets and gateways | built-in label `gatewright.org/stage`; not set without a document | `gatewright.org/stage: development` |
| Report | version and stage per environment | `document 1.5.0-dev.3 (development) in test` |

- **Until this spec is built,** no API has the label, and a selector with its key is `LABEL_RESERVED`, so that no binding on a stage is silently without effect (spec 002, Built-in labels).
- **Unknown stage.** A document whose version cannot be read because of a finding, e.g. `DOCUMENT_VERSION` or `API_DOCUMENT_INVALID`, makes the label unknown. The chains of an API whose bindings depend on the label are then incomplete, as for a selector with an error (decided, Andreas, 2026-12-26, spec 002).

## Development in test, stable in prod

`openapi` and `wsdl` are values, so `group.<env>.yaml` can override them like `upstream` (spec 001). The stable version stands in `group.yaml`, the development version only in the override:

```yaml
# groups/billing/group.yaml, excerpt
apis:
  invoices:
    upstream: https://invoices.internal
    openapi: files/api-specs/invoices/1.4.2/openapi.yaml
```

```yaml
# groups/billing/group.test.yaml, excerpt
apis:
  invoices:
    upstream: https://invoices.test.internal
    openapi: files/api-specs/invoices/1.5.0-dev.3/openapi.yaml
```

| Step | `group.yaml` | `group.test.yaml` | `test` validates against | `prod` validates against |
| --- | --- | --- | --- | --- |
| Start | 1.4.2 | – | 1.4.2 | 1.4.2 |
| Development begins | 1.4.2 | 1.5.0-dev.1 | 1.5.0-dev.1 | 1.4.2 |
| Further changes | 1.4.2 | 1.5.0-dev.3 | 1.5.0-dev.3 | 1.4.2 |
| Release | 1.5.0 | – | 1.5.0 | 1.5.0, after `test` (G-12) |

A rule keeps development versions out of `prod`. It needs no new mechanism, only a platform ruleset from the catalog:

```yaml
# platform/rulesets/stable-documents.yaml
apiVersion: gatewright.org/v1alpha1
kind: Ruleset
metadata:
  name: stable-documents
spec:
  description: Production uses released API documents only, and they never change
  selector: {}
  enforce: all
  rules:
    immutable:
      builtin: document-immutable
      message: Raise info.version, a released document never changes
    released:
      check: environment != "prod" || api.document.stage != "development"
      message: Release the document first, e.g. 1.5.0 instead of 1.5.0-dev.3
```

- **`document-immutable`** is a new built-in rule and, like `openapi-breaking`, a change rule that needs `--base`. It is violated if the document of the API has the same stable version as in the base but other content. Comments and formatting do not count, files the document references do. Going back to an older version is allowed, so a rollback by Git revert (G-08) passes.
- **Shared files,** e.g. `files/api-specs/shared/types.xsd`, belong to every document that references them. Changing one violates `immutable` for all stable documents that use it. A shared file therefore needs a new path for new content, e.g. `shared/1.1.0/types.xsd`.
- **`openapi-breaking`** (spec 008) compares a stable document with the base, as before. A development document is compared with the document in `group.yaml` instead, and violations are only warnings. The team thus sees early that `1.5.0` would break clients, but can keep working. If `group.yaml` itself names a development version, there is nothing to compare with.
- **Bindings can treat both stages differently,** e.g. only report violations of a development document but reject requests that violate a stable one:

```yaml
# platform/policy-bindings/validate-development.yaml, excerpt
spec:
  selector: { gatewright.org/stage: development }
  require:
    - ref: gwr-oas-validation@1
      config: { mode: report }
---
# platform/policy-bindings/validate-stable.yaml, excerpt
spec:
  selector: { gatewright.org/stage: stable }
  require:
    - ref: gwr-oas-validation@1
      config: { mode: reject }
```

### A new API in development

A new API has no stable document yet, so its first version, e.g. `1.0.0-dev.1`, stands in `group.yaml` and would violate `released` in `prod`. The API therefore needs a way to exist only in some environments. `Contract` has the field `environments` for this; the API gets the same:

```yaml
# groups/billing/group.yaml, excerpt
apis:
  refunds:
    environments: [test]             # optional, default: all
    openapi: files/api-specs/refunds/1.0.0-dev.1/openapi.yaml
```

- In other environments the API does not exist: no routes, no checks, no contracts.
- Removing the line together with the release of `1.0.0` puts the API into `prod`.
- `group.<env>.yaml` cannot change `environments` (`OVERRIDE_STRUCTURE`).

## Importing a document

```text
gwr document import <group-path>:<api> <file> --to <dir> [--env <env>[,<env>]...] [--version <version>]
                    --platform <path>... [--source [<group-path>=]<path>]...
```

```text
$ gwr document import billing:invoices ../invoices/build/openapi.yaml --env test \
      --to groups/billing/files/api-specs/invoices --platform platform/ --source groups/
version    1.5.0-dev.3 (development)
written    groups/billing/files/api-specs/invoices/1.5.0-dev.3/openapi.yaml
           groups/billing/files/api-specs/invoices/1.5.0-dev.3/schemas/money.yaml
changed    groups/billing/group.test.yaml: openapi 1.5.0-dev.2 -> 1.5.0-dev.3
removed    groups/billing/files/api-specs/invoices/1.5.0-dev.2/
```

- **Copies** the document and every file it references into `<dir>/<version>/`. `--to <dir>` names the directory for the documents of this API; it must lie inside the input of the group's `group.yaml` (spec 001, Files). References must be relative and stay inside the directory of the document.
- **Stable version:** sets `openapi` or `wsdl` in `group.yaml` and removes overrides that name a lower version. An override with a higher one, e.g. `1.6.0-dev.1`, stays.
- **Development version:** sets the override of the environments in `--env`; `group.yaml` must already name a document, because an override cannot add a field (spec 001). Without `--env`, it is written to `group.yaml`, which is allowed only if no stable version stands there.
- **Removes** the directories directly below `<dir>` that are named like a semantic version and hold no file that a resource still names. Otherwise `gwr validate` would report their YAML files as `FILE_UNUSED` (spec 001). Older versions remain in the Git history.
- **`--version`** is required for WSDL, where it also sets `wsdlVersion`, and not allowed for OpenAPI.
- **Refuses** a stable version that already exists with other content (`DOCUMENT_CHANGED`) and leaves all files unchanged.
- **Changes only files.** Like the other team commands (spec 006, not written) it uses neither Git nor the network; the pipeline commits and opens the pull request (decided, concept). All other lines and comments in `group.yaml` stay as they are.

The command is a convenience. Teams that maintain the document in the configuration repository edit it there and need no import.

## On the gateway

- **All files of a document belong together.** `gwr render` puts the document and every file it references, directly or indirectly, into the bundle: `$ref` in OpenAPI, `import` and `include` in WSDL and XSD. Otherwise a WSDL would arrive without its XSD files.
- **One directory per content.** The path in the bundle is `files/<group-path>/@<digest>/<path>`, with the group of the API (spec 003). `<digest>` is the start of a SHA-256 over the paths and contents of all files of the document, and `<path>` starts at the lowest directory that holds them all (spec 005, Validator data; decided, Andreas, 2026-12-27). A changed document gets a new path, like a Wasm module. The agent writes it first, then the configuration that points to it, and deletes the old directory last. No request then sees a mix of old and new files, and a rollback of the configuration also brings back the old document (assessed, to be tested with the validator).
- **Version and stage are not needed on the gateway.** The path alone decides which document applies. The validator writes `info.version` into its log entries, for WSDL the digest of the path (spec 010), so a rejected request can be traced to a version.
- **Origin:** the documents are part of the bundle and therefore covered by its signature (spec 007).

## Validation rules

All rules follow spec 001: stable code, severity, file, line, column and message.

| Code | Severity | Rule |
| --- | --- | --- |
| `DOCUMENT_VERSION` | error | `info.version` of an OpenAPI document or `wsdlVersion` is not a semantic version, or an API with `wsdl` has no `wsdlVersion` |
| `DOCUMENT_CHANGED` | error | only `gwr document import`: the stable version already exists with other content |

**`DOCUMENT_VERSION` is part of the MVP** (decided, Andreas, 2026-12-27). The validators are in the MVP (open decision 3), the rest of this spec is V1. Without the check, a document with `info.version: "1.0"` or a WSDL without `wsdlVersion` would pass in the MVP and fail in V1, although nobody changed it. The details are proposals:

- **Every document.** The check covers every document that an API names, with or without a validator policy. It is built with the check of documents of spec 010.
- **Form.** A version is `MAJOR.MINOR.PATCH` with an optional pre-release and build part, as [semver.org](https://semver.org/) defines it, without a leading `v`.
- **Position.** The finding points to the value of `info.version` in the document, to the value of `wsdlVersion`, or to the value of `wsdl` if `wsdlVersion` is missing.
- **No version to read.** A document that cannot be parsed, or whose `info.version` is missing or no string, gets no `DOCUMENT_VERSION`. It is not a valid document, which `API_DOCUMENT_INVALID` reports.
- **No effect yet.** Until the rest of this spec is built, the version decides nothing: no stage, no label, no rule.

`API_ENVIRONMENT` and `CONTRACT_API_ENVIRONMENT` for the field `environments` are in spec 001. Violations of `released` and `immutable` are `RULE_VIOLATED`, an invalid document is `API_DOCUMENT_INVALID` (both spec 008).

## Changes in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | field `environments` of an API; `API_ENVIRONMENT`, `CONTRACT_API_ENVIRONMENT`; versioned paths in the examples | adopted |
| 002 | built-in label `gatewright.org/stage`; APIs outside their `environments` are missing from the resolved model | adopted; spec 002 reserves the label until this spec is built |
| 003 | the absolute path on the gateway replaces the path in `config`; the group of the API names the directory | adopted in spec 003 |
| 005 | referenced files in the bundle; path with digest | adopted |
| 008 | `api.document.stage`; `builtin: document-immutable`; `openapi-breaking` for development documents; standard ruleset `stable-documents`; version and stage in `gwr report` | adopted |
| 004 | data files under new paths instead of replacing them; delete old directories last | adopted |
| 010 | the validators log `info.version`, for WSDL the digest of the path | in spec 010 |

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| A field `stage: development` or `stable` in `group.yaml` (rejected, open decision 24) | the document stays byte-identical when it is released, and WSDL needs no special case. But the team maintains the stage next to the version, both can contradict each other, and the document itself does not show the stage |
| Stage from the place: a document in an override is in development, one in `group.yaml` is stable (rejected, open decision 24) | needs no marking at all, but a new API without a stable version cannot be expressed, and neither can a stable version that only `test` uses |
| States in a registry, as in MuleSoft Exchange with `development`, `stable` and `deprecated` | the rules are the same: development versions can be overwritten and are not available to API Manager, stable ones are immutable (documented, [Exchange](https://docs.mulesoft.com/exchange/lifecycle)). But the state would live outside Git, and a change of state would leave no commit |
| A reference to a registry, pinned by digest | see "From the team's repository to the policy" |
| Only the Git revision as version | already there and enough for a rollback, but clients see no version, and `test` and `prod` could not use different documents |

## Acceptance criteria

1. In the example of "Development in test, stable in prod", `gwr-oas-validation` resolves to `groups/billing/files/api-specs/invoices/1.5.0-dev.3/openapi.yaml` in `test` and to `groups/billing/files/api-specs/invoices/1.4.2/openapi.yaml` in `prod`, the paths from the working directory (spec 001, Files). `gwr explain` shows the API field and the file that sets it.
2. `1.5.0-dev.3`, `1.5.0-rc.1` and `1.5.0-SNAPSHOT` have the stage `development`; `1.5.0` and `1.5.0+build.7` have the stage `stable`; `1.5`, `v1` and `2026-12-21` are `DOCUMENT_VERSION`, and so is an API with `wsdl` and without `wsdlVersion`. A document with `info.version: 1.5.0` in a directory named `1.4.2` is valid, because names of directories are not read.
3. With the ruleset `stable-documents`, a development version in `group.yaml` produces `RULE_VIOLATED` for `released` in `prod`, unless the API has `environments: [test]`.
4. A changed description in the stable version 1.4.2 produces `RULE_VIOLATED` for `immutable`, also if only a referenced file changed. A changed comment, a new version, going back from 1.5.0 to 1.4.2 and a changed development version do not.
5. A development document that removes an operation of the document in `group.yaml` produces a warning for `openapi-breaking`; the same document released as stable produces an error.
6. A binding with `gatewright.org/stage: stable` matches `invoices` in `prod` and not in `test`. An API without a document does not match.
7. `gwr document import` with 1.5.0 changes `group.yaml` in exactly one line, removes the override with 1.5.0-dev.3 and keeps one with 1.6.0-dev.1. A second run changes nothing.
8. `gwr document import` with 1.4.2 and other content fails with `DOCUMENT_CHANGED` and exit code 1, and no file changes. It works with networking disabled and without a `.git` directory.
9. A WSDL document that imports an XSD, which includes a second one, leads to three files below the same `@<digest>` in the bundle. If only the second XSD changes, the path changes.
10. An API with `environments: [test]` appears in no file of the `prod` bundle. A contract for it with `environments: [prod]` is `CONTRACT_API_ENVIRONMENT`.

## Open questions

1. Should `released` be part of the platform's standard, or does each organization decide? It is a ruleset and therefore optional so far.
2. The bundle has one layer for everything (spec 005). With a directory per content, one layer per group would let the agent fetch only what changed. This belongs to the open question in spec 005.
