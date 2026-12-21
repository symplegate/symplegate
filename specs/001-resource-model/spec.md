# 001 Resource Model and Validation

Status: draft

`gwr validate` loads every resource of a configuration repository, checks it against the resource model and reports all problems in one run, without network access. It is the first gate in every pull request and the foundation that the renderer (spec 003) builds on.

Background: [docs/concept.md](../../docs/concept.md), sections "Resource Model", "Draft: Standard Policy Format" and "Enforcing Policies".

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| G-01 | Versioned YAML format for APIs, policies, artifacts and credentials | all resource kinds, `apiVersion` |
| G-02 | JSON Schemas for editor autocompletion | published schemas, same ones used for validation |
| G-09 | Ownership per API and directory | domain/directory rules |
| C-01 | `validate`: schema, references and conflicts, without network | the command |
| C-08 | JSON and JUnit output, stable exit codes | output formats |
| S-01 | References instead of values | credential fields, no literal secrets |
| S-06 | No secrets in logs, diffs and error messages | message rules |

## Scope

In scope:

- Loading resources from a configuration repository.
- Schema validation per kind.
- Reference resolution and existence checks.
- Domain and ownership rules.
- Rules for contracts, plans, policies, definitions, credentials, artifacts.
- Structural checks of `PolicyBinding` and `PolicyExemption` (schema and references only).
- Output in text, JSON and JUnit; exit codes.
- Publishing the JSON Schemas.

Out of scope (later specs):

- Resolving the effective policy chain per API, route and environment: cascade, `require`, `forbid`, `x-merge`, conflicts between bindings, applying exemptions. This is spec 002 (policy resolution), used by both `validate` and `render`.
- Rendering Envoy configuration (spec 003).
- Resolving secrets, loading artifacts, the agent (spec 004).

## Configuration repository layout

The configuration repository is the repository in which domain teams maintain their resources. It is separate from this tool repository.

```text
<repo>/
├── platform/                       # platform resources, no domain
│   ├── environments/<name>.yaml
│   ├── secret-providers/<name>.yaml
│   ├── policy-definitions/<name>/<version>.yaml
│   ├── policies/<name>.yaml
│   ├── bindings/<name>.yaml
│   ├── exemptions/<name>.yaml
│   └── artifacts/<name>.yaml
└── domains/<domain>/               # one directory per domain
    ├── apis/<name>.yaml
    ├── clients/<name>.yaml
    ├── credentials/<name>.yaml
    ├── contracts/<name>.yaml
    ├── policies/<name>.yaml
    ├── bindings/<name>.yaml
    └── exemptions/<name>.yaml
```

- **One resource per file.** A file with several YAML documents is an error (`LOAD_MULTI_DOC`).
- **File name = `metadata.name`**, extension `.yaml`. For `PolicyDefinition` the path is `<name>/<version>.yaml`.
- **The directory decides the kind.** A `Client` under `apis/` is an error (`LOAD_WRONG_DIR`).
- Files outside these directories are ignored, except `*.yaml` directly under `platform/` or `domains/<domain>/`, which is an error (`LOAD_UNKNOWN_DIR`).

## Common envelope

Every resource has the same envelope:

```yaml
apiVersion: gateway/v1alpha1
kind: Client
metadata:
  name: billing-app
  domain: billing          # required for domain kinds, forbidden for platform kinds
  labels: { exposure: internal }
spec: { ... }
```

- `apiVersion` must be `gateway/v1alpha1`.
- `metadata.name` matches `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, at most 63 characters.
- `metadata.domain` follows the same pattern and must equal the `<domain>` directory (`DOMAIN_MISMATCH`).
- `metadata.labels` is a map of string to string. Which keys and values are allowed is defined in spec 002; here only the type is checked.
- Unknown fields are errors everywhere (`additionalProperties: false`), except inside `config` blocks, which are checked against the definition's `configSchema`.

## Resource kinds

| Kind | Scope | Key fields |
| --- | --- | --- |
| `Environment` | platform | `spec: {}` (name only for now) |
| `SecretProvider` | platform | `type` (`vault`, `kubernetes`, `file`, `env`), type-specific fields; for `vault`: `address`, `auth.method`, `auth.role` |
| `Artifact` | platform | `type` (`wasm`, `oas`, `wsdl`, `xsd`, `ca-bundle`), `image` (OCI reference), `digest` (`sha256:` + 64 hex), `signedBy` |
| `PolicyDefinition` | platform | `metadata.version` (semver), `interface`, `implementation` |
| `Policy` | platform or domain | `ref`, `config`, `directions` |
| `PolicyBinding` | platform or domain | `environments`, `selector`, `require`, `forbid`, `exemptible`, `reason` |
| `PolicyExemption` | platform or domain | `ref`, `scope`, `environments`, `mode`, `replacement`, `reason`, `ticket`, `expires` |
| `Api` | domain | `host`, `upstream`, `plans`, `policies`, `routes` |
| `Client` | domain | `clientId`, `owner`, `credentialRef` |
| `Credential` | domain | `type` (`client-secret-hash`), `provider`, `path`, `key` |
| `Contract` | domain | `client`, `api`, `plan`, `environments`, `reason`, `expires`, `suspended`, `overrides` |

### PolicyDefinition

```yaml
apiVersion: gateway/v1alpha1
kind: PolicyDefinition
metadata: { name: rate-limit, version: 1.0.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    defaultPhase: { request: custom }
    capabilities: [can-reject]
    configSchema: { type: object, ... }
  implementation:
    type: envoy
    filter: envoy.filters.http.local_ratelimit
```

- `category` is one of `authentication`, `authorization`, `validation`, `traffic`, `transformation`, `logging`.
- `directions` is a non-empty subset of `request`, `response`.
- `defaultPhase` has one entry per direction. Request phases: `pre-auth`, `auth`, `post-auth`, `custom`, `pre-upstream`. Response phases: `post-upstream`, `custom`, `pre-client`. Default: `custom`.
- `capabilities` entries are either a capability name or `{ name, when?, directions? }`. Names: `reads-body`, `modifies-headers`, `modifies-body`, `logs-metadata`, `logs-headers`, `logs-body`, `reads-secrets`, `calls-external`, `can-reject`. `when` has the form `config.<property>` and must name a boolean property of `configSchema`.
- `configSchema` must be a valid JSON Schema (draft 2020-12). Allowed extensions: `x-merge` (`intersect`, `min`, `max`, `override`) and `x-type: credential`.
- `implementation.type` is `envoy` (requires `filter`), `wasm` (requires `artifact`), `extProc` or `extAuthz` (require `service`, `timeout`, `onFailure` = `deny` or `allow`).

### Policy entries

A policy appears inline in `Api.spec.policies`, `Api.spec.routes[].policies` and `PolicyBinding.spec.require`, or as a named `Policy` resource. An entry is exactly one of:

```yaml
- ref: rate-limit@1          # definition reference
  config: { ... }            # validated against the definition's configSchema
  directions: [request]      # optional subset of the definition's directions
- policy: audit-log          # named Policy
  directions: [response]
```

In `PolicyBinding.spec.require`, entries may additionally carry `phase`, and a third form `{ category, oneOf: [<definition refs>] }`.

### Definition references

| Form | Meaning |
| --- | --- |
| `name@1` | highest version with major 1 |
| `name@1.2.3` | exactly this version |
| `name` | the definition name, any version (only in `PolicyExemption.ref` and `forbid.definitions`) |

## Validation rules

Every finding has a stable code, a severity, the file, line and column, and a message. All rules run; validation does not stop at the first error.

### Loading and schema

| Code | Severity | Rule |
| --- | --- | --- |
| `LOAD_YAML` | error | file is not valid YAML |
| `LOAD_MULTI_DOC` | error | file contains more than one YAML document |
| `LOAD_WRONG_DIR` | error | kind does not match its directory |
| `LOAD_UNKNOWN_DIR` | error | YAML file in a directory that holds no resources |
| `LOAD_FILENAME` | error | file name does not match `metadata.name` (and `metadata.version` for definitions) |
| `SCHEMA` | error | resource violates the JSON Schema of its kind; one finding per violation |
| `DUPLICATE` | error | two resources with the same kind, domain and name (definitions: name and version) |

### Domains and references

| Code | Severity | Rule |
| --- | --- | --- |
| `DOMAIN_MISMATCH` | error | `metadata.domain` differs from the directory |
| `DOMAIN_FORBIDDEN` | error | platform kind carries `metadata.domain` |
| `REF_NOT_FOUND` | error | referenced resource does not exist |
| `REF_CROSS_DOMAIN` | error | `domain/name` used anywhere except `Contract.spec.client` |
| `REF_WRONG_TYPE` | error | reference points to the wrong kind or type, e.g. a `wasm` implementation to an `Artifact` of type `oas` |
| `REF_VERSION` | error | no definition version matches `name@major` or `name@x.y.z` |
| `REF_FORM` | error | bare definition name used where a version is required |

Reference lookup order for names without domain: the resource's own domain, then the platform. `credentialRef` resolves in the own domain only.

### Policies and definitions

| Code | Severity | Rule |
| --- | --- | --- |
| `DEF_SCHEMA_INVALID` | error | `configSchema` is not a valid JSON Schema |
| `DEF_WHEN` | error | `when` names a property that is missing or not boolean |
| `DEF_PHASE` | error | `defaultPhase` names a phase that does not exist for that direction |
| `POLICY_ENTRY_FORM` | error | entry has none or more than one of `ref`, `policy`, `category` |
| `POLICY_CONFIG` | error | `config` violates the definition's `configSchema` |
| `POLICY_DIRECTION` | error | `directions` not a subset of the definition's directions |
| `POLICY_PHASE_DOMAIN` | error | `phase` set outside a `PolicyBinding` |
| `POLICY_CREDENTIAL_LITERAL` | error | a property marked `x-type: credential` holds anything other than `{ credential: <name> }` |
| `POLICY_DUPLICATE_IN_CHAIN` | warning | the same definition appears twice in one `policies` list |

### APIs, plans and contracts

| Code | Severity | Rule |
| --- | --- | --- |
| `PLAN_RATE_LIMIT` | error | `plans.<name>.rateLimit` violates the `configSchema` of the latest `rate-limit` definition |
| `PLAN_NO_DEFINITION` | error | plans exist but no `rate-limit` definition exists |
| `CONTRACT_API_DOMAIN` | error | `Contract.spec.api` is not an API of the contract's own domain |
| `CONTRACT_PLAN` | error | plan does not exist in that API |
| `CONTRACT_DUPLICATE` | error | more than one contract for the same client and API |
| `CONTRACT_ENVIRONMENT` | error | an environment that does not exist |
| `CONTRACT_EXPIRED` | error | `expires` lies in the past |
| `CONTRACT_EXPIRING` | warning | `expires` lies within the next 30 days |
| `CONTRACT_OVERRIDE` | error | an `overrides` key is not a property of `rateLimit`, or the value violates its schema |

### Clients and credentials

| Code | Severity | Rule |
| --- | --- | --- |
| `CLIENT_ID_DUPLICATE` | error | the same `clientId` in two clients, across all domains |
| `CLIENT_OWNER` | error | `owner` is not an e-mail address |
| `CREDENTIAL_PROVIDER` | error | `provider` does not exist |
| `CREDENTIAL_UNUSED` | warning | no client references the credential |

### Exemptions

| Code | Severity | Rule |
| --- | --- | --- |
| `EXEMPTION_EXPIRES_MISSING` | error | `expires` missing |
| `EXEMPTION_TOO_LONG` | error | `expires` more than 180 days after the validation date |
| `EXEMPTION_EXPIRED` | error | `expires` in the past |
| `EXEMPTION_EXPIRING` | warning | `expires` within the next 30 days |
| `EXEMPTION_WILDCARD` | error | `*` in `scope.api` or in a route path |
| `EXEMPTION_REPLACEMENT` | error | `mode: replace` without `replacement`, or `replacement` with `mode: skip` |

The validation date is today in UTC, or the value of `--now` (`YYYY-MM-DD`) for reproducible runs.

## Messages and secrets

- Messages name fields by path (`spec.plans.gold.rateLimit.requests`), never by value, except names, references, versions and dates.
- A value under a property marked `x-type: credential` never appears in any output.
- Findings are sorted by file, line, column and code.

## Command

```text
gwr validate [path] [--format text|json|junit] [--strict] [--now YYYY-MM-DD]
gwr schema export <dir>
```

- `path` defaults to the current directory.
- `--strict` treats warnings as errors.
- `gwr schema export` writes one JSON Schema file per kind into `<dir>`. These are the same schemas `validate` uses.

### Output

Text, one line per finding:

```text
domains/orders/contracts/billing-app.yaml:6:9: error CONTRACT_PLAN plan "platinum" does not exist in api orders
1 error, 0 warnings in 14 files
```

JSON:

```json
{
  "findings": [
    { "code": "CONTRACT_PLAN", "severity": "error",
      "file": "domains/orders/contracts/billing-app.yaml", "line": 6, "column": 9,
      "message": "plan \"platinum\" does not exist in api orders" }
  ],
  "summary": { "errors": 1, "warnings": 0, "files": 14 }
}
```

JUnit: one `testsuite` named `gwr validate`, one `testcase` per file, one `failure` per error finding.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | no errors (warnings allowed unless `--strict`) |
| 1 | at least one error |
| 2 | usage error or the path cannot be read |

## Acceptance criteria

1. A repository containing the examples from `docs/concept.md` (Client, Credential, SecretProvider, Api with plans, Contract, two PolicyDefinitions, PolicyBinding, PolicyExemption, Artifact, Environments `test` and `prod`) validates with exit code 0 and no findings.
2. Every rule in this spec has at least one test repository that triggers exactly that finding, and the expected output is stored as a golden JSON file.
3. A contract referencing plan `platinum`, which does not exist, produces exactly one `CONTRACT_PLAN` error with the correct file, line and column, and exit code 1.
4. A `Client` with `credentialRef: other/billing-app` produces `REF_CROSS_DOMAIN`.
5. A file `domains/orders/apis/orders.yaml` with `metadata.domain: billing` produces `DOMAIN_MISMATCH`.
6. A policy config value under an `x-type: credential` property written as a literal string produces `POLICY_CREDENTIAL_LITERAL`, and the literal does not appear in text, JSON or JUnit output.
7. `--now 2027-06-01` makes an exemption expiring on 2027-06-20 produce `EXEMPTION_EXPIRING`, and one expiring on 2027-05-31 produce `EXEMPTION_EXPIRED`.
8. `gwr validate` performs no network access (verified by running the test suite with networking disabled).
9. `gwr schema export` produces schemas that accept every valid test repository resource and reject every `SCHEMA` test case.
10. Validating 500 resources completes in under 2 seconds on a CI runner.

## Open questions

- Should `Environment` carry more than its name now, for example a default `SecretProvider`?
- Should a missing `owner` on `Api` be an error, so that every API has a contact?
