# 001 Resource Model and Validation

Status: draft

`gwr validate` loads the resources of a configuration repository, checks them against the resource model and reports all problems in one run, without network access. It can be limited to selected groups, environments or changed files. It is the first gate in every pull request and the foundation that the renderer (spec 003) builds on.

Background: [docs/concept.md](../../docs/concept.md), sections "Resource Model", "Draft: Standard Policy Format" and "Enforcing Policies".

## Design goal: minimal configuration for teams

A team maintains one file per group, `group.yaml`, for everything the group owns. Groups can be nested to mirror the organization. Only contracts are separate files, because the providing team approves them and they have their own lifecycle. Every file states explicitly what it is; paths follow a convention that `gwr validate` checks against the content. Secrets are located by convention, and defaults come from definitions and the platform.

| Team | Writes |
| --- | --- |
| Consuming team | one entry under `clients` in its group's `group.yaml`; an access request via `gwr access request`, which creates a contract file |
| Providing team | its APIs with plans and policies in its group's `group.yaml`; approves contract pull requests |
| Platform team | environments, policy definitions, platform policies, bindings and exemptions |

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| G-01 | Versioned YAML format for APIs, policies, artifacts and credentials | all resource kinds, `apiVersion` |
| G-02 | JSON Schemas for editor autocompletion | published schemas, same ones used for validation |
| G-03 | Environments override values only, never structure | `group.<env>.yaml` |
| G-09 | Ownership per API and directory | one directory and one `group.yaml` per group, nested |
| C-01 | `validate`: schema, references and conflicts, without network | the command |
| C-08 | JSON and JUnit output, stable exit codes | output formats |
| C-12 | Scope selection | `--group`, `--env`, `--changed-files`, `-f`, `--platform`, `--context` |
| S-01 | References instead of values | secrets located by convention, no literal secrets |
| S-06 | No secrets in logs, diffs and error messages | message rules |

## Scope

In scope:

- Loading resources from a configuration repository.
- Schema validation per kind.
- Merging `group.<env>.yaml` overrides.
- Reference resolution and existence checks.
- Rules for groups, clients, APIs, plans, contracts, policies, definitions and environments.
- Structural checks of bindings and exemptions (schema and references only).
- Output in text, JSON and JUnit; exit codes.
- Publishing the JSON Schemas.

Out of scope (later specs):

- Resolving the effective policy chain per API, route and environment: labels and selectors, cascade through the group tree, `require`, `forbid`, `x-merge`, conflicts between bindings, applying exemptions. This is [spec 002](../002-policy-resolution/spec.md) (policy resolution), used by `validate`, `render` and `explain`.
- Rendering Envoy configuration (spec 003).
- Resolving secrets, loading Wasm modules, the agent (spec 004).
- `gwr client create` and `gwr access request` (spec 006, CLI for teams).
- The `Gateway` kind, `gwr workload render` and `gwr workload verify` (later spec). This spec only validates the `local` block of a definition.

## Configuration repository layout

The configuration repository is where teams maintain their resources. It is separate from this tool repository.

```text
<repo>/
├── platform/
│   ├── environments/<env>.yaml                    # kind: Environment
│   ├── policy-definitions/<name>/<version>.yaml   # kind: PolicyDefinition
│   ├── policies/<name>.yaml                       # kind: Policy (optional)
│   ├── policy-bindings/<name>.yaml                # kind: PolicyBinding (optional)
│   ├── exemptions/<name>.yaml                     # kind: Exemption (optional)
│   ├── label-definitions/<name>.yaml              # kind: LabelDefinition (optional, spec 002)
│   ├── rulesets/<name>.yaml                       # kind: Ruleset (optional, spec 008)
│   └── files/                                     # optional: data that platform resources refer to, see Files
│       ├── api-rules/<format>/<file>              # e.g. openapi/style.yaml (spec 008)
│       └── trusted-roots/<name>.json              # Sigstore trusted roots for keyless signers (spec 007)
└── groups/<path>/                                 # e.g. groups/sales/orders/
    ├── group.yaml                                 # kind: Group
    ├── group.<env>.yaml                           # kind: GroupOverride (optional)
    ├── contracts/<client-group-path>/<client>.<api>.yaml   # kind: Contract
    ├── files/                                     # optional: data that the group's resources refer to, see Files
    │   ├── api-specs/<api>/<file>                 # OpenAPI, WSDL, XSD
    │   ├── api-rules/<format>/<file>              # for the group's own rulesets (spec 008)
    │   └── policy-data/<definition>/<file>        # files named in a policy's config
    └── <subgroup>/                                # optional: nested group, same layout
```

- **One resource per file.** A file with several YAML documents is an error.
- **Files are self-describing.** Each file states its identity in its content: `metadata.name` (and `metadata.version` for definitions), or `client` and `api` for contracts. A file read on its own, in a diff or a log, says what it is.
- **Paths are a checked convention.** Directory and file name must match the content and `kind` (`PATH_MISMATCH`). Renaming or moving a file therefore never changes a resource's identity silently.
- **Directories are named after their kind:** the kind in plural, in lower case with `-` between words, without abbreviations, e.g. `PolicyBinding` in `policy-bindings/` and `LabelDefinition` in `label-definitions/`. Directories that hold data instead of resources, such as `files/`, keep their own name.
- Names (group path segments, clients, APIs, plans, environments, policies, bindings, exemptions, labels, rulesets, rules) match `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, at most 63 characters.
- **An API's version is part of its name** (decided): an incompatible version is an API of its own with the suffix `-v<number>`, e.g. `invoices-v2`. A name without suffix is version 1. Rules for versions are in spec 008.

### Files

Decided: data files lie in one directory `files/` per group and for the platform. The first level below it states the purpose, the second what the file belongs to.

| Directory | Content | Second level | Named by |
| --- | --- | --- | --- |
| `files/api-specs/` | OpenAPI documents (YAML or JSON), WSDL, XSD | the API, below it the version, e.g. `invoices/1.4.2/openapi.yaml` (spec 009) | `openapi` or `wsdl` of an API, `x-type: file` in a policy's config |
| `files/api-rules/` | rules for API documents, e.g. in the Spectral format | the format, e.g. `openapi/style.yaml` | `openapi` of a rule in a `Ruleset` (spec 008) |
| `files/policy-data/` | other files a policy needs | the policy definition, e.g. `waf/custom-rules.conf` | `x-type: file` in a policy's config |
| `files/trusted-roots/` | Sigstore trusted roots (JSON), only below `platform/` | none, e.g. `github.json` | `keyless.trustedRoot` of a signer in `Environment.spec.trust` (spec 007) |

- **The field decides the type, not the file name.** `openapi` of an API expects an OpenAPI document, `openapi` of a rule a file in the Spectral format, and a policy defines what it expects.
- **The first level is checked** (`FILE_LOCATION`), the second is a convention. Files that several APIs share can lie in a directory of their own, e.g. `api-specs/shared/types.xsd`.
- **Unused files are reported** (`FILE_UNUSED`), so that old documents do not remain. Files that a used document refers to, e.g. with `$ref` or an XSD import, count as used.
- **No resources and no secrets.** Resources never lie below `files/`. Secrets appear only as references, and Wasm modules come from the registry.

## Common envelope

```yaml
apiVersion: gatewright.org/v1alpha1
kind: Group
metadata:
  name: billing
  labels: { team: billing }  # optional
spec: { ... }
```

- `apiVersion` must be `gatewright.org/v1alpha1`. The group follows the Kubernetes convention so the kinds can become CRDs later without renaming.
- `metadata.name` is required for every kind except `Contract`, whose identity is its `client` and `api`. `PolicyDefinition` additionally requires `metadata.version`, `GroupOverride` requires `metadata.environment`.
- `metadata.labels` is optional (string to string) and informational only. Binding and gateway selectors use the labels of APIs (`apis.<name>.labels`), which are free as in Kubernetes; an optional `LabelDefinition` restricts the values of a label and can make it required (spec 002).
- Unknown fields are errors everywhere (`additionalProperties: false`), except inside `config` blocks, which are checked against the definition's `configSchema`.

## Resource kinds

### Group

Everything a group owns, in one file. Groups can be nested; see "Groups and references" below.

```yaml
# groups/billing/group.yaml
apiVersion: gatewright.org/v1alpha1
kind: Group
metadata:
  name: billing
spec:
  owner: team-billing@example.com

  clients:                                 # billing as consumer
    billing-app: {}                        # clientId defaults to the name
    billing-batch:
      clientId: billing-batch-2024         # optional override

  apis:                                    # billing as provider
    invoices:
      description: Create and query invoices for partners
      openapi: files/api-specs/invoices/1.4.2/openapi.yaml
      host: invoices.example.com
      upstream: https://invoices.internal
      labels: { exposure: partner }
      plans:
        basic: { rateLimit: { requests: 10, per: 1s } }
        gold:  { rateLimit: { requests: 100, per: 1s } }
      policies:
        - ref: jwt@1
          config: { issuer: https://login.example.com, audiences: [invoices] }
        - ref: oas-validation@1            # takes the document from openapi (spec 008)
      routes:
        - path: /invoices
          methods: [POST]
          policies:
            - ref: rate-limit@1
              config: { requests: 5, per: 1s }

  policies: {}                             # optional named policies of the group
  policyBindings: {}                       # optional bindings for the group's subtree
  exemptions: {}                           # optional exemptions from the group's bindings and rulesets
  rulesets: {}                             # optional rules for API definitions in the group's subtree (spec 008)
```

| Field | Required | Notes |
| --- | --- | --- |
| `owner` | top level only | e-mail address, contact for all clients and APIs of the group; inherited by subgroups that do not set it |
| `clients.<name>.clientId` | no | defaults to `<name>`; must be unique across all groups |
| `clients.<name>.credential.path` | no | overrides the secret location; default `<secretStore.pathPrefix>/<group-path>/<client>` |
| `clients.<name>.credential.version` | no | pins the credential to one version of Vault KV version 2 (positive integer); without it the agent refreshes the newest value periodically, with it a rotation is a commit (spec 004) |
| `apis.<name>.host` | yes | unique across all groups |
| `apis.<name>.upstream` | yes | `http` or `https` URL |
| `apis.<name>.upstreamTls` | no | only with an `https` upstream: `{ clientCertificate?: { credential: <path>, version? }, ca?: <file> }`; `clientCertificate` is the certificate and key Envoy presents to the backend (mTLS), located in the secret store like a client's credential; `ca` is a PEM file relative to the group directory that the backend's certificate must chain to; both may differ per environment (S-07, proposal, spec 004) |
| `apis.<name>.description` | no | one or two sentences |
| `apis.<name>.docs` | no | `https` URL of the documentation |
| `apis.<name>.openapi`, `apis.<name>.wsdl` | no | OpenAPI or WSDL document, relative to the group directory; at most one of the two (spec 008); its version gives the stage `development` or `stable` (spec 009) |
| `apis.<name>.environments` | no | environments in which the API exists, e.g. `[test]` for an API in development; default: all; cannot be overridden (spec 009) |
| `apis.<name>.lifecycle` | no | `{ deprecated, sunset?, successor?, afterSunset? }` (spec 008) |
| `apis.<name>.labels` | no | free labels (keys and values with the name pattern), used by binding and gateway selectors; optionally checked by a `LabelDefinition` (spec 002) |
| `apis.<name>.plans` | no | map of plan name to `{ rateLimit }` |
| `apis.<name>.policies` | no | policy entries, see below |
| `apis.<name>.routes` | no | list of `{ path, methods?, policies?, drop? }`; `path` is a prefix (format: `API_ROUTE_PATH`); `drop` lists ids of the API's policies that the route leaves out (spec 002) |
| `policies`, `policyBindings`, `exemptions`, `rulesets` | no | maps of name to the `spec` of `Policy`, `PolicyBinding`, `Exemption`, `Ruleset`; keys are named after the kind, like the platform directories |

#### Groups and references

```text
groups/
├── sales/
│   ├── group.yaml               # metadata.name: sales, owner required
│   └── orders/
│       └── group.yaml           # metadata.name: sales/orders, owner inherited
└── billing/
    └── group.yaml               # metadata.name: billing
```

- **Identity is the path.** `metadata.name` holds the full path below `groups/`, segments separated by `/`, and must match the directory (`PATH_MISMATCH`).
- **Every group directory has a `group.yaml`,** also when it only structures, e.g. `sales` above.
- **Segments** follow the name pattern, must not contain `--` and must not be `contracts` or `files`. A path has at most four segments.
- **Exactly one owning group per resource:** a client or API belongs to the group whose `group.yaml` lists it.
- **References within the own group** use the name only. **References across groups** have the form `<group-path>:<name>`, e.g. `sales/orders:orders-app`, and are allowed only in `Contract.spec.client`, `Contract.spec.api` and `scope.api` of an `Exemption` (spec 002).
- **Inheritance** of bindings, named policies and exemptions through the tree is resolved in spec 002. This spec checks only that `owner` is set on every top-level group.

### GroupOverride

Values for one environment. It may only change values that exist in `group.yaml`; it can never add or remove clients, APIs, plans, routes or policies.

```yaml
# groups/billing/group.prod.yaml
apiVersion: gatewright.org/v1alpha1
kind: GroupOverride
metadata:
  name: billing
  environment: prod
spec:
  apis:
    invoices:
      upstream: https://invoices.prod.internal
      plans:
        gold: { rateLimit: { requests: 200 } }
```

Merge rules: maps are merged recursively, scalars are replaced, lists are replaced as a whole and must keep their length. Every key in the override must exist in the base. Exception: `clients.<name>.credential.path` and `clients.<name>.credential.version` may be set in an override even if the base does not set them, because they are values of one environment's secret store, not structure.

### Contract

```yaml
# groups/billing/contracts/sales/orders/orders-app.invoices.yaml
apiVersion: gatewright.org/v1alpha1
kind: Contract
spec:
  client: sales/orders:orders-app
  api: billing:invoices
  plan: gold
  environments: [test, prod]     # optional, default: all
  expires: 2027-12-31            # optional
  suspended: false               # optional, default false
  reason: Create invoices for orders
  overrides: { requests: 250 }   # optional
```

- A contract has no `metadata.name`; it is identified by `client` and `api`, both written as `<group-path>:<name>`.
- It lives in the directory of the group in `api`, under `contracts/<client-group-path>/<client>.<api>.yaml`.
- **Suspend:** `suspended: true` blocks the client temporarily; `reason` is then required. The gateway answers `403 contract_suspended`.
- **Revoke:** deleting the file ends access permanently. The gateway answers `403 no_contract`.
- **Expire:** `expires` holds through the end of that day in UTC; from the following midnight the contract grants no access. The gateway switches at that instant by itself, without a new push (spec 002, "Time slices"). `validate` reports a warning. Expiry never fails validation, so it cannot block unrelated pull requests.

### Environment

```yaml
# platform/environments/prod.yaml
apiVersion: gatewright.org/v1alpha1
kind: Environment
metadata:
  name: prod
spec:
  secretStore:
    type: vault                  # vault, file, env
    address: https://vault.internal:8200
    auth: { method: kubernetes, role: gateway-agent }
    pathPrefix: kv/gateway
```

`type` is `vault` or `file`; `env` is meant for local runs. There is no `kubernetes` type, because the agent does not talk to the Kubernetes API; a Secret mounted as a volume works with `file` (decided, Andreas, 2026-12-22; spec 004). The secret store replaces a separate `SecretProvider` resource. A client's secret hash is found at `<pathPrefix>/<group-path>/<client>` unless the client overrides `credential.path`.

`trust` is optional and holds the public keys or keyless identities whose signatures the environment accepts, and a verification mode per artifact class. Without it nothing is verified (decided). Fields, modes and their effect are defined in [spec 007](../007-artifact-signing/spec.md); `gwr validate` checks them with the rules under Trust.

```yaml
spec:
  trust:
    signers:
      - name: config-pipeline-prod
        publicKey: |
          -----BEGIN PUBLIC KEY-----
          ...
    verify:
      bundle: { signers: [config-pipeline-prod] }    # mode enforce by default
```

### PolicyDefinition

```yaml
# platform/policy-definitions/rate-limit/1.0.0.yaml
apiVersion: gatewright.org/v1alpha1
kind: PolicyDefinition
metadata:
  name: rate-limit
  version: 1.0.0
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
- `configSchema` must be a valid JSON Schema (draft 2020-12). Allowed extensions: `x-merge` (`intersect`, `min`, `max`, `override`), `x-type: credential`, `x-type: file`, `x-type: duration`, `x-type: cidr` and `x-from` (`api.openapi` or `api.wsdl`, only together with `x-type: file`). How `x-merge`, `duration`, `cidr` and `x-from` take effect is defined in spec 002.
- `provides` and `requires` are optional lists of facts, free names with the name pattern chosen by the platform team, e.g. `client-identity`; their effect on the order of policies is defined in spec 002.
- `implementation.type`:
  - `envoy`: requires `filter`.
  - `wasm`: requires `image` (OCI reference) and `digest` (`sha256:` + 64 hex); `onFailure` is optional, default `deny`. This replaces a separate `Artifact` resource.
  - `extProc` or `extAuthz`: require `service`, `timeout` and `onFailure` (`deny` or `allow`). `service` matches the name pattern.
  - `extProc` or `extAuthz` may have a `local` block: the service then runs in the gateway pod and is reached via the Unix socket `/var/run/gwr/proc/<service>.sock`. Without `local`, `service` is an external service. `local` requires `image` (OCI reference) and `digest` (`sha256:` + 64 hex); `resources` (`cpu`, `memory` as Kubernetes quantities) is optional.

```yaml
implementation:
  type: extProc
  service: oas
  local:                         # optional: runs in the gateway pod
    image: registry.internal/gateway/validators/oas:1.0.0
    digest: sha256:9c2f...
    resources: { cpu: 500m, memory: 256Mi }
  needs: [requestHeaders, requestBody]
  timeout: 200ms
  onFailure: deny
```

- `needs` is optional and states what a custom policy receives (proposal, spec 003): `requestHeaders`, `requestBody`, `responseHeaders`, `responseBody` for `extProc`; `contracts` for all three custom types: the API's contracts with client, plan and status; `credentialHashes` only for `wasm`: in addition the hashes of the client secrets. Other combinations are `DEF_NEEDS`.
- An external service, i.e. without `local`, gets its address per environment from `Environment.spec.services.<service>.url` (proposal, V1, spec 003).

### Policy, PolicyBinding, Exemption, LabelDefinition

On platform level these are files under `platform/policies/`, `platform/policy-bindings/` and `platform/exemptions/`. On group level they are entries in `group.yaml`. The `spec` is the same in both places. `LabelDefinition` exists only on platform level, under `platform/label-definitions/`. Their fields and meaning are defined in [spec 002](../002-policy-resolution/spec.md); this spec checks their schema and references only.

### Ruleset

Rules for the definition of APIs, as files under `platform/rulesets/` or as entries under `rulesets` in `group.yaml`. Fields, meaning and findings are defined in [spec 008](../008-api-governance/spec.md).

### Policy entries

A policy entry appears in `apis.<name>.policies`, in `routes[].policies`, in a `Policy` and in `PolicyBinding.require`. It is exactly one of:

```yaml
- ref: rate-limit@1          # definition reference
  config: { ... }            # validated against the definition's configSchema, without required
  directions: [request]      # optional subset of the definition's directions
  id: add-team-headers       # optional: own instance instead of tightening (spec 002)
- policy: audit-log          # named policy: own group, then up the tree, then platform
  directions: [response]
```

In `PolicyBinding.require`, entries may additionally carry `phase` (only in platform bindings), and a third form `{ category, oneOf: [<definition refs>] }`.

Each entry's `config` is checked against `configSchema` without `required`, because an entry may only tighten a policy that a higher level set (spec 002). Whether the merged configuration is complete is checked on the resolved policy (`RESOLVE_CONFIG`, spec 002).

Config properties marked `x-type: credential` take `{ credential: <path> }`, a location in the environment's secret store. Properties marked `x-type: file` take a path relative to the group directory, which must exist and lie below `files/policy-data/` or `files/api-specs/`.

### Definition references

| Form | Meaning |
| --- | --- |
| `name@1` | highest version with major 1 |
| `name@1.2.3` | exactly this version |
| `name` | the definition name, any version (only in `Exemption.ref` and `forbid.definitions`) |

## Validation rules

Every finding has a stable code, a severity, the file, line and column, and a message. All rules run; validation does not stop at the first error.

### Loading and schema

| Code | Severity | Rule |
| --- | --- | --- |
| `LOAD_YAML` | error | file is not valid YAML, including duplicate map keys |
| `LOAD_MULTI_DOC` | error | file contains more than one YAML document |
| `LOAD_UNKNOWN_FILE` | error | YAML file at a path that holds no resources (files under `files/` are exempt) |
| `LOAD_NAME` | error | a name in `metadata.name` or a map key does not match the name pattern; for `Group` and `GroupOverride` each path segment is checked |
| `PATH_MISMATCH` | error | directory or file name does not match `kind`, `metadata.name`, `metadata.version`, `metadata.environment`, or a contract's `client` and `api` |
| `SCHEMA` | error | resource violates the JSON Schema of its kind; one finding per violation |

### Overrides

| Code | Severity | Rule |
| --- | --- | --- |
| `OVERRIDE_ENVIRONMENT` | error | `group.<env>.yaml` names an environment that does not exist |
| `OVERRIDE_STRUCTURE` | error | override adds a key that does not exist in `group.yaml` (except `credential.path` and `credential.version` of a client), changes the length of a list, or changes a route's `drop` or an API's `lifecycle` or `environments` |

All later rules run once on `group.yaml` and once per environment on the merged result. In an environment that is not in its `environments`, an API is left out together with its contracts. A finding that occurs only after merging points to the line in the override file.

### References

| Code | Severity | Rule |
| --- | --- | --- |
| `REF_NOT_FOUND` | error | referenced client, API, plan, environment, policy, binding or definition does not exist |
| `REF_CROSS_GROUP` | error | `<group-path>:<name>` used anywhere except `Contract.spec.client`, `Contract.spec.api` and `Exemption.spec.scope.api` |
| `REF_VERSION` | error | no definition version matches `name@major` or `name@x.y.z` |
| `REF_FORM` | error | bare definition name used where a version is required, or `Contract.spec.client` or `Contract.spec.api` not in the form `<group-path>:<name>` |

### Groups, clients and APIs

| Code | Severity | Rule |
| --- | --- | --- |
| `GROUP_OWNER` | error | `owner` is not an e-mail address, or missing on a top-level group |
| `GROUP_MISSING` | error | a directory below `groups/` holds a subgroup or resources but no `group.yaml` |
| `GROUP_SEGMENT` | error | a path segment contains `--` or is `contracts` or `files` |
| `GROUP_DEPTH` | error | a group path has more than four segments |
| `CLIENT_ID_DUPLICATE` | error | the same effective `clientId` in two clients, across all groups |
| `CLIENT_CREDENTIAL_VERSION` | error | `credential.version` is not a positive integer, or is set for an environment whose `secretStore.type` is not `vault` |
| `API_HOST_DUPLICATE` | error | the same `host` in two APIs, across all groups |
| `API_ROUTE_DUPLICATE` | error | two routes of one API with the same path and an overlapping method |
| `API_ROUTE_PATH` | error | `path` of a route does not start with `/`, ends with `/` (except `/` itself) or contains `?`, `#`, `%`, `//` or a segment `.` or `..`; it could never match a normalized request path (spec 003) |
| `API_ENVIRONMENT` | error | `environments` of an API names an environment that does not exist |
| `API_UPSTREAM_TLS` | error | `upstreamTls` with an `http` upstream, or `clientCertificate.version` with a secret store other than `vault` (proposal) |

### Policies and definitions

| Code | Severity | Rule |
| --- | --- | --- |
| `DEF_SCHEMA_INVALID` | error | `configSchema` is not a valid JSON Schema |
| `DEF_WHEN` | error | `when` names a property that is missing or not boolean |
| `DEF_PHASE` | error | `defaultPhase` names a phase that does not exist for that direction |
| `DEF_NEEDS` | error | unknown entry in `needs`, or an entry that the implementation type does not support |
| `DEF_ADAPTER_UNKNOWN`, `DEF_ADAPTER_SCHEMA` | error | `gwr` has no adapter for `implementation.filter`, or `configSchema` does not fit the adapter's configuration (spec 003) |
| `DEF_SERVICE_IMAGE_CONFLICT` | error | two definitions (any versions) use the same `service`, but one has `local` and the other not, or their `local.image` or `local.digest` differ |
| `POLICY_ENTRY_FORM` | error | entry has none or more than one of `ref`, `policy`, `category` |
| `POLICY_CONFIG` | error | `config` violates the definition's `configSchema`, ignoring `required` |
| `POLICY_DIRECTION` | error | `directions` not a subset of the definition's directions |
| `POLICY_PHASE_OUTSIDE_BINDING` | error | `phase` or `place` set outside a platform `PolicyBinding` |
| `POLICY_CREDENTIAL_LITERAL` | error | a property marked `x-type: credential` holds anything other than `{ credential: <path> }` |
| `POLICY_FILE_NOT_FOUND` | error | a property marked `x-type: file`, `openapi` or `wsdl` of an API, or `openapi` of a rule names a file that does not exist in the group directory, or below `platform/` for platform rulesets |
| `FILE_LOCATION` | error | a field names a file outside the directory for its purpose, see Files |
| `FILE_UNUSED` | warning | a file below `files/` that no resource refers to, directly or through a document that refers to it |
| `POLICY_DUPLICATE_IN_CHAIN` | warning | the same definition appears twice without `id` in one `policies` list, or two entries in one list share an `id` |

### Plans and contracts

| Code | Severity | Rule |
| --- | --- | --- |
| `PLAN_RATE_LIMIT` | error | `plans.<name>.rateLimit` violates the `configSchema` of the latest `rate-limit` definition |
| `PLAN_NO_DEFINITION` | error | plans exist but no `rate-limit` definition exists |
| `CONTRACT_PLAN` | error | plan does not exist in that API |
| `CONTRACT_ENVIRONMENT` | error | an environment that does not exist |
| `CONTRACT_API_ENVIRONMENT` | error | the contract lists an environment in which the API does not exist; without a list, it applies wherever the API exists |
| `CONTRACT_SUSPENDED_REASON` | error | `suspended: true` without `reason` |
| `CONTRACT_OVERRIDE` | error | an `overrides` key is not a property of `rateLimit`, or the value violates its schema |
| `CONTRACT_EXPIRED` | warning | `expires` lies in the past; the contract grants no access |
| `CONTRACT_EXPIRING` | warning | `expires` lies within the next 30 days |

### Exemptions

| Code | Severity | Rule |
| --- | --- | --- |
| `EXEMPTION_EXPIRES_MISSING` | error | `expires` missing |
| `EXEMPTION_TOO_LONG` | error | `expires` more than 180 days after the validation date |
| `EXEMPTION_WILDCARD` | error | `*` in `scope.api` or in a route path |
| `EXEMPTION_REPLACEMENT` | error | `mode: replace` without `replacement`, or `replacement` with another mode |
| `EXEMPTION_EXPIRED` | warning | `expires` in the past; the exemption no longer applies |
| `EXEMPTION_EXPIRING` | warning | `expires` within the next 30 days |

### Trust

Rules for `Environment.spec.trust`, defined in spec 007:

| Code | Severity | Rule |
| --- | --- | --- |
| `TRUST_SIGNER_INVALID` | error | invalid PEM or key type, both or neither of `publicKey` and `keyless`, both or neither of `subject` and `subjectRegexp`, invalid or unanchored regexp |
| `TRUST_SIGNER_UNKNOWN` | error | `verify.<class>.signers` names a signer not in `signers` |
| `TRUST_SIGNERS_MISSING` | error | `mode` is `enforce` or `warn` but `signers` is empty |
| `TRUST_ROOT_MISSING` | error | `keyless.trustedRoot` names no existing file, or the file is not a Sigstore trusted root; a path outside `files/trusted-roots/` produces `FILE_LOCATION` |
| `TRUST_SIGNER_UNUSED` | warning | a signer no class refers to |

An environment without `trust` produces no finding.

Expiry is always a warning. Time passing must never turn a passing repository into a failing one; expired contracts and exemptions are simply left out, and the gateway switches them off at their expiry instant by itself (spec 002). `EXEMPTION_TOO_LONG` can only become true when an exemption is written or changed, never by time passing.

The validation date is today in UTC, or the value of `--now` (`YYYY-MM-DD`) for reproducible runs. `gwr render` takes the same option as its reference date (spec 002).

## Messages and secrets

- Messages name fields by path (`apis.invoices.plans.gold.rateLimit.requests`), never by value, except names, references, versions and dates.
- A value under a property marked `x-type: credential` never appears in any output.
- Findings are sorted by file, line, column and code.

## Command

```text
gwr validate [path] [--group <path>[,<path>]...]... [--env <env>[,<env>]...]... [--changed-files <file> | --changed-files -]
             [-f <file> | -f -]... [--platform <dir>] [--context repository|platform]
             [--base <dir>] [--format text|json|junit] [--strict] [--now YYYY-MM-DD]
gwr schema export <dir>
```

- `path` is the root of the configuration repository and defaults to the current directory.
- `--strict` treats warnings as errors.
- `--base <dir>` names a directory with the state before the change, for rules that compare (spec 008).
- `gwr schema export` writes one JSON Schema file per kind into `<dir>`. These are the same schemas `validate` uses.

### Scope and context

Not every run has to check every group and environment. Two sets are distinguished:

- **Scope:** the resources whose findings are reported. Default: all resources of the repository.
- **Context:** the resources loaded to resolve references and to run rules across groups. The platform is always part of the context, the rest of the repository by default as well.

| Option | Effect |
| --- | --- |
| `--group <path>[,<path>]` | adds all resources of each group and its subgroups to the scope, including their `contracts/` directories; comma-separated or repeated, a leading `/` is optional |
| `--changed-files <file>`, `--changed-files -` | reads changed paths, one per line and relative to `path`, from a file or standard input and adds the affected resources, see below |
| `-f <file>`, `-f -` | adds resources from a file or from standard input, see below |
| `--env <env>[,<env>]` | merges and checks only these environments, comma-separated or repeated; checks on `group.yaml` itself always run. Default: all environments |
| `--platform <dir>` | reads platform resources from `<dir>` instead of `<path>/platform/`, e.g. when the platform lives in another repository |
| `--context platform` | loads only the platform and the resources in scope; default is `repository` |

- **Combining:** `--group`, `--changed-files` and `-f` each add to the scope; without any of them, the scope is the whole repository. `--env` narrows the environments independently. `-f -` and `--changed-files -` cannot be combined, because both read standard input.
- **Reporting:** a finding is reported when the resource it points to is in scope. A finding that involves two resources, such as `API_HOST_DUPLICATE`, is reported when one of them is in scope.
- **No Git.** `gwr` reads only the files below `path`, the platform directory, the `-f` inputs and the `--base` directory. It neither needs Git nor reads branches or history; the pipeline checks out the state to validate and passes everything else as options.
- **The platform is required.** Without a readable platform directory, `validate` stops with exit code 2. Platform resources can be in scope (e.g. via `-f`), but never be left out of the context.

**`--changed-files`** maps changed paths to the scope. The pipeline decides what counts as changed, e.g. `git diff --name-only origin/main...HEAD | gwr validate --changed-files -`:

| Changed file | Scope | Environments |
| --- | --- | --- |
| `groups/<g>/group.yaml` | group `<g>`, its subgroups, and every contract that references one of their clients or APIs | all |
| `groups/<g>/group.<env>.yaml` | the same | only `<env>` |
| `groups/<g>/contracts/<file>` | the contract | all of the contract |
| `groups/<g>/files/<file>` | group `<g>` | all |
| `platform/environments/<env>.yaml` | all groups | only `<env>` |
| `platform/policy-definitions/<name>/<version>.yaml` | the definition and every group that references `<name>` | all |
| any other file under `platform/` | all groups | all |

A change to a group puts its subgroups in scope because they inherit its bindings and named policies.

A listed path that no longer exists counts as deleted, so deleting a client puts the contracts that still reference it in scope. Paths outside `platform/` and `groups/` are ignored. An explicit `--env` narrows the environments further.

**`-f`** reads resources that are not, or not yet, in the repository, e.g. an editor buffer or a generated file:

- A file or standard input may contain several YAML documents; each is one resource. `LOAD_MULTI_DOC` applies only to files in the repository.
- A resource replaces the resource with the same identity in the context (kind and `metadata.name`, plus `metadata.version` for definitions and `metadata.environment` for overrides; `client` and `api` for contracts). Otherwise it is added.
- Its group follows from its content: `metadata.name` for `Group` and `GroupOverride`, the group of `api` for a `Contract`. Files referenced via `x-type: file` are resolved in that group's directory in the repository.
- `PATH_MISMATCH` and `LOAD_UNKNOWN_FILE` do not apply. Findings point to `<stdin>` or to the given file.

**`--context platform`** checks resources without the rest of the repository, e.g. in a repository that holds only one group. Checks that need resources outside the context are not run. Instead, `validate` reports one `SCOPE_UNCHECKED` finding per affected field with severity `info`: references to another group in a contract, `CLIENT_ID_DUPLICATE` and `API_HOST_DUPLICATE`. Findings with severity `info` never change the exit code, also not with `--strict`.

### Output

Text, one line per finding:

```text
groups/billing/contracts/sales/orders/orders-app.invoices.yaml:6:9: error CONTRACT_PLAN plan "platinum" does not exist in api invoices
1 error, 0 warnings in 14 files (scope: groups billing, sales/orders; environments: prod)
```

JSON:

```json
{
  "findings": [
    { "code": "CONTRACT_PLAN", "severity": "error",
      "file": "groups/billing/contracts/sales/orders/orders-app.invoices.yaml", "line": 6, "column": 9,
      "message": "plan \"platinum\" does not exist in api invoices" }
  ],
  "summary": { "errors": 1, "warnings": 0, "files": 14 }
}
```

Findings of rulesets additionally have `rule` and, if set, `docs` (spec 008).

JUnit: one `testsuite` named `gwr validate`, one `testcase` per file, one `failure` per error finding.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | no errors (warnings allowed unless `--strict`) |
| 1 | at least one error |
| 2 | usage error, the path or the platform directory cannot be read, an unknown `--group` or `--env`, or `-f -` combined with `--changed-files -` |

## Acceptance criteria

1. A repository with the examples from this spec (groups `billing`, `sales` and `sales/orders` with `group.yaml`, one `GroupOverride`, two contracts, environments `test` and `prod`, definitions `rate-limit`, `jwt` and `oas-validation`) validates with exit code 0 and no findings.
2. Every rule in this spec has at least one test repository that triggers exactly that finding, and the expected output is stored as a golden JSON file.
3. A contract referencing plan `platinum`, which does not exist, produces exactly one `CONTRACT_PLAN` error with the correct file, line and column, and exit code 1.
4. A contract file `contracts/sales/orders/orders-app.invoices.yaml` with `client: shipping:shipping-app` produces `PATH_MISMATCH`, and so does `groups/sales/orders/group.yaml` with `metadata.name: orders`.
5. A `group.prod.yaml` that adds a new client produces `OVERRIDE_STRUCTURE` pointing to the line in the override.
6. A `group.prod.yaml` that raises `rateLimit.requests` to `0` produces `PLAN_RATE_LIMIT` pointing to the line in the override.
7. A policy config value under an `x-type: credential` property written as a literal string produces `POLICY_CREDENTIAL_LITERAL`, and the literal does not appear in text, JSON or JUnit output.
8. With `--now 2027-06-01`, a contract expiring on 2027-05-31 produces only the warning `CONTRACT_EXPIRED` and exit code 0; with `--strict`, exit code 1.
9. `gwr validate` performs no network access (verified by running the test suite with networking disabled).
10. Two definitions `oas-validation@1.0.0` and `oas-validation@1.1.0` with `service: oas` and different `local.digest` values produce exactly one `DEF_SERVICE_IMAGE_CONFLICT`; a `local` block without `digest` produces `SCHEMA`.
11. `gwr schema export` produces schemas that accept every valid test resource and reject every `SCHEMA` test case.
12. Validating a repository with 50 groups, 200 clients, 100 APIs and 500 contracts completes in under 2 seconds on a CI runner.
13. With an error in group `sales/orders`, `gwr validate --group billing` exits with code 0 and reports nothing from `sales/orders`; the contract `contracts/sales/orders/orders-app.invoices.yaml` in `billing` still resolves `sales/orders:orders-app`.
14. `gwr validate --context platform --group billing` on a repository without `groups/sales/` reports `SCOPE_UNCHECKED` (info) for `client: sales/orders:orders-app` and exits with code 0, also with `--strict`.
15. A contract piped with `gwr validate -f -` that references plan `platinum` produces exactly one `CONTRACT_PLAN` pointing to `<stdin>`, replaces the contract with the same `client` and `api` in the repository, and no finding from other resources is reported.
16. An API piped via `-f -` with the same `host` as an API in another group produces `API_HOST_DUPLICATE`.
17. With `--changed-files -` and the single line `groups/sales/group.prod.yaml`, the scope is the groups `sales` and `sales/orders` and the contracts referencing their clients or APIs, checked only for `prod`.
18. `gwr validate` with a missing platform directory exits with code 2.
19. `gwr validate` works without Git installed and in a directory that is not a Git repository.
20. `gwr validate --group sales --env test,prod` checks `sales` and `sales/orders` in `test` and `prod` and nothing else; `--group /sales` and `--env test --env prod` give the same result.
21. `groups/sales/orders/group.yaml` without `owner` is valid because `groups/sales/group.yaml` sets one; `groups/sales/group.yaml` without `owner` produces `GROUP_OWNER`.
22. A group `a/b/c/d/e` produces `GROUP_DEPTH`, a segment `team--x` or `files` produces `GROUP_SEGMENT`, and `groups/sales/orders/group.yaml` without `groups/sales/group.yaml` produces `GROUP_MISSING`.
23. `client: sales/orders/orders-app` in a contract produces `REF_FORM`.
24. An environment whose `trust.verify.bundle.signers` names an unknown signer produces `TRUST_SIGNER_UNKNOWN`; an environment without `trust` produces no finding.

## Open questions

- Should `clientId` default to `<client>` or to `<group-path>.<client>`? The second avoids collisions but makes IDs longer.
- Should a group be able to split `group.yaml` into several files once it grows large, e.g. `apis/<name>.yaml`? With nesting, moving APIs into a subgroup is an alternative.
