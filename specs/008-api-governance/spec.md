# 008 API Governance

Status: draft

The platform team sets rules for how APIs are defined, and `spg validate` checks every API against them in the pull request: required metadata, naming, documentation, the quality of OpenAPI documents, incompatible changes, and how an API is retired. A new kind `Ruleset` holds these rules and selects APIs by label, like a `PolicyBinding`. New rules can be introduced without blocking existing APIs, exemptions are limited in time, and `spg report` shows which API meets which rule.

Background: [docs/concept.md](../../docs/concept.md), sections "Governing API Definitions" and "Enforcing Policies". The resource model is in [spec 001](../001-resource-model/spec.md); labels, selectors, bindings and exemptions are in [spec 002](../002-policy-resolution/spec.md).

Everything in this spec is a proposal unless marked as decided.

## Requirements covered

The phase column is a proposal.

| ID | Requirement | Phase |
| --- | --- | --- |
| P-01 | Rulesets: the platform, or a group for its subtree, sets rules for API definitions; APIs are selected by label | V1 |
| P-02 | API metadata: description, documentation link, and the OpenAPI or WSDL document as fields of the API | MVP |
| P-03 | Rules as expressions over APIs, routes, plans, contracts and resolved policies | V1 |
| P-04 | Rules for OpenAPI documents in the Spectral ruleset format | V1 |
| P-05 | Detect incompatible changes of OpenAPI documents | V1 |
| P-06 | Introduce rules step by step: warn, then block new violations, then block all | V1 |
| P-07 | Time-limited exemptions from rules, approved by the level that issued the rule | V1 |
| P-08 | API lifecycle: deprecation, sunset and successor in the definition, announced to clients in response headers | V1 |
| P-09 | Governance report per API, group and rule | V1 |
| P-10 | Standard rulesets in the catalog as a starting point | V1 |
| P-11 | Rules for the content of WSDL documents | Later |
| P-12 | Switch an API off after its sunset date, configurable per API (decided) | V1 |
| P-13 | API versions: derived from the name, selectable in rulesets and bindings, rules between versions | V1 |
| P-14 | Rules for clients, e.g. a pinned credential version in prod (decided) | V1 |
| C-14 | `spg report` | V1 |
| G-05 | Mandatory platform policies that teams cannot remove | spec 002; the table below shows which means fits which requirement |
| G-09 | Ownership per group and source | group rulesets, owners in the report |
| C-01 | `validate` | rule findings, `--base` |

**Built so far.** Specs 001 to 003 built what they needed from this spec:

- Spec 001: the API fields, the `Ruleset` schema, and `rule` and `scope.client` in the schema of an `Exemption`.
- Spec 002: `x-from`, the label `symplegate.org/version` and the sunset as a boundary.
- Spec 003: the checks, headers and `410` of the lifecycle (decided, Andreas, 2026-12-27). P-08 and P-12 are thus built ahead of their phase.

Of P-02, only `API_DOCUMENT_INVALID` is left; spec 010 builds it for the documents that a validator uses. `spg` evaluates no rule yet.

## Which means for which requirement

Governance uses four means. Three of them exist already; this spec adds the last two rows of the table.

| Means | Governs | Checked | Defined in |
| --- | --- | --- | --- |
| `PolicyBinding` | what runs on the gateway: required and forbidden policies | `validate` and `render` | spec 002 |
| `LabelDefinition` | which labels an API carries and with which values | `validate` | spec 002 |
| Promotion rule (G-12) | the order of environments | `push` | spec 005 |
| `Ruleset` | how an API is defined and documented, and how it may change | `validate` | this spec |
| API lifecycle | how an API is retired | `validate`; response headers on the gateway | this spec |

**Rule of thumb:** whatever must hold for a request on the gateway is a `PolicyBinding`; whatever must hold for the definition is a `Ruleset`. A binding is applied by `spg` itself, a ruleset only reports.

| Typical requirement | Means |
| --- | --- |
| Every API states its exposure and data class | `LabelDefinition` with `required: true` |
| External APIs need authentication | `PolicyBinding`: `require` with `category: authentication` |
| No body logging in prod | `PolicyBinding`: `forbid` |
| Requests to external APIs are validated against the OpenAPI document, in prod with `mode: reject` | `PolicyBinding`: `require` with `spg-oas-validation`, which takes the document from the API (see API metadata) |
| Every API has a description and an OpenAPI or WSDL document | `Ruleset`: `check` |
| Hosts follow a naming scheme, upstreams use HTTPS | `Ruleset`: `check` |
| Contracts run for at most one year | `Ruleset`: `check` with `target: contract` |
| Clients in prod pin their credential version | `Ruleset`: `check` with `target: client` |
| OpenAPI documents follow the organization's style guide | `Ruleset`: `openapi` |
| A published API stays compatible | `Ruleset`: `builtin: openapi-breaking` |
| At least 180 days between deprecation and sunset | `Ruleset`: `check` |
| A certain team approves certain changes | `CODEOWNERS` and branch protection, not `spg` |

## Scope

In scope:

- New fields of an API: `description`, `docs`, `openapi`, `wsdl`, `lifecycle`.
- The kind `Ruleset`, its three rule forms and its step-by-step introduction.
- Comparison with an earlier state through `--base`.
- Exemptions from rules.
- API versions, as far as rules select or compare them.
- Findings, `spg report` and standard rulesets.

Out of scope:

- Rendering the lifecycle headers and the `410` answer (spec 003). This spec defines their content.
- Rules for platform resources or groups themselves. The platform team reviews its own files. Clients are covered only by `target: client` (see Client rules).
- An API catalog or developer portal with search. `spg report --format json` provides the data for one.
- Approval workflows. `spg` does not know who opened or approved a pull request.
- Checking the behavior of the backend against its document; that is V-01 and V-04.

## API metadata

New optional fields of `apis.<name>` in `group.yaml`:

```yaml
# groups/billing/group.yaml, excerpt
apis:
  invoices:
    description: Create and query invoices for partners
    docs: https://developer.example.com/invoices
    openapi: files/api-specs/invoices/1.4.2/openapi.yaml
    host: invoices.example.com
    upstream: https://invoices.internal
    labels: { exposure: partner }
    lifecycle:
      deprecated: 2027-04-01
      sunset: 2027-12-31
      successor: invoices-v2
```

| Field | Required | Notes |
| --- | --- | --- |
| `description` | no | one or two sentences |
| `docs` | no | `https` URL for people who use the API, at most 2048 characters, because a deprecated API sends it in a header (spec 001) |
| `openapi` | no | path of an OpenAPI 3.x document in YAML or JSON, relative to the file that names it (spec 001, Files) |
| `wsdl` | no | path of a WSDL document, relative in the same way; only one of `openapi` and `wsdl` |
| `lifecycle` | no | see API lifecycle |

All fields stay optional in the resource model. Whether an organization requires them is the decision of its rulesets.

**The document belongs to the API, not to a policy.** As an API field it is available to rules and reports, also for APIs that do not validate requests. Validator policies take it from there: a property of a `configSchema` can name an API field as its source with `x-from`.

```yaml
# platform/policy-definitions/spg-oas-validation/1.1.0.yaml, excerpt
configSchema:
  type: object
  required: [spec]
  properties:
    spec: { type: string, x-type: file, x-from: api.openapi }
    mode: { type: string, enum: [report, reject], default: reject, x-merge: max }
```

If no level sets the property, it takes the value of the API field after merging and before the completeness check of spec 002. A platform binding can then require `spg-oas-validation@1` for all external APIs without knowing their documents. Without `x-from`, the owning team would have to list the policy again just to set `spec`. An API without a document gets `RESOLVE_CONFIG`. Allowed sources are `api.openapi` and `api.wsdl`.

**YAML or JSON.** An OpenAPI document may be written in either format (documented, [OpenAPI Specification](https://spec.openapis.org/oas/v3.0.3#format)). Rules, comparison and validation work on the content, so switching the format alone is not a change of the API. A minified JSON document is valid too, but all findings then point to line 1.

## Ruleset

```yaml
# platform/rulesets/external-apis.yaml
apiVersion: symplegate.org/v1alpha1
kind: Ruleset
metadata:
  name: external-apis
spec:
  description: Definition standards for APIs that partners or customers use
  docs: https://platform.example.com/standards/external-apis
  selector:
    exposure: NotIn [internal]
  enforce: all
  rules:
    documented:
      check: api.description.size() >= 20 && (api.openapi != "" || api.wsdl != "")
      message: Set a description of at least 20 characters and an OpenAPI or WSDL document
    host-domain:
      check: api.host.endsWith(".example.com")
      message: Hosts of external APIs end with .example.com
    https-upstream:
      check: api.upstream.startsWith("https://")
      message: The upstream must use HTTPS
      exemptible: false
    plan-limit:
      target: plan
      check: plan.rateLimit.requests <= 1000
      message: Plans above 1000 requests need an exemption
    contract-duration:
      target: contract
      check: contract.expires != null && contract.expires <= today + days(366)
      message: Contracts must expire within one year
    openapi-style:
      openapi: ../files/api-rules/openapi/style.yaml   # relative to this file
      enforce: new
    compatible:
      builtin: openapi-breaking
      message: Publish incompatible changes as a new API, e.g. invoices-v2
```

| Field | Required | Notes |
| --- | --- | --- |
| `description` | yes | shown in the report |
| `docs` | no | `https` URL with the reasoning; shown with every finding |
| `selector` | yes | same form as in `PolicyBinding` (spec 002); `{}` selects all APIs in reach |
| `environments` | no | default: all; `[]` is none, as for a binding (spec 001); rules run on the merged state of each environment |
| `enforce` | yes | `warn`, `new` or `all`, see Introducing rules |
| `exemptible` | no | default `true`; `false` rejects every exemption from this ruleset |
| `rules.<name>` | yes | at least one rule |

A rule has exactly one of `check`, `openapi` and `builtin`, and:

| Field | Required | Notes |
| --- | --- | --- |
| `target` | no | only with `check`: `api` (default), `route`, `plan`, `contract`, `client` or `removed-api` |
| `message` | with `check` and `builtin` | what to do, not only what is wrong |
| `enforce`, `exemptible` | no | override the values of the ruleset |

- **Levels:** platform rulesets are platform resources (spec 001) and apply to all APIs. A group can define its own under `rulesets` in `group.yaml`; they apply to the APIs of its subtree, like group bindings. A rule names its file with a path relative to the file of the ruleset; no directory is prescribed (spec 001, Files).
- **Rules only add up.** Every matching ruleset of every level is checked. There is no merging, no order and no way for a lower level to switch off a rule of a higher one, so conflicts cannot occur; two contradicting rules both report.
- **Rulesets do not stop a delivery.** `spg validate` checks them, `spg render` does not. A new rule can thus never block a rollback or an urgent change to an API that was fine yesterday. The platform team makes `spg validate` a required check of the configuration repository; what must hold on the gateway in any case belongs in a binding.

### Files

Where the files of this spec lie in the example arrangement of [spec 001](../001-resource-model/spec.md), which also holds the rules for data files. No directory is prescribed.

```text
platform/                                   # owned by the platform team (CODEOWNERS)
├── rulesets/
│   ├── external-apis.yaml                  # one Ruleset per file: selector, environments, enforce, rules
│   ├── stable-versions.yaml
│   └── version-change.yaml
├── files/
│   └── api-rules/openapi/style.yaml        # Spectral file, named by a rule: ../files/api-rules/openapi/style.yaml
├── label-definitions/
│   └── exposure.yaml                       # allowed values of a label that selectors rely on
└── exemptions/
    └── orders-legacy-host.yaml             # exemptions from platform rules
groups/
├── billing/
│   ├── group.yaml                          # APIs invoices and invoices-v2 with labels, openapi, lifecycle
│   └── files/
│       └── api-specs/                      # one directory per API and version (spec 009)
│           ├── invoices/1.4.2/openapi.yaml # named by the API: files/api-specs/invoices/1.4.2/openapi.yaml
│           └── invoices-v2/2.0.0/openapi.yaml
└── sales/
    ├── group.yaml                          # optional: rulesets and exemptions for sales and below
    └── orders/
        └── group.yaml                      # API orders; the rulesets of sales apply here as well
```

### Where a ruleset applies

Four settings limit a ruleset, and all of them must fit: its level (platform or group), `selector`, `environments` and `enforce`. A rule that needs another area goes into a ruleset of its own; several rulesets can use the same Spectral file.

| Applies to | Setting |
| --- | --- |
| all APIs | platform ruleset with `selector: {}` |
| APIs reachable from outside, incl. those without the label | `exposure: NotIn [internal]` |
| exactly the partner APIs | `exposure: partner` |
| APIs that meet several conditions | `exposure: In [partner, external]` and `data-class: confidential` |
| a group and everything below it | `symplegate.org/group: Under [sales]`, or a ruleset in the `group.yaml` of `sales` |
| a single API | `symplegate.org/group: billing` and `symplegate.org/api: invoices` |
| only one environment | `environments: [prod]` |
| all versions from 2 on | `symplegate.org/version: NotIn [v1]` (see API versions) |
| new APIs and new violations only | `enforce: new` |
| certain routes, e.g. below `/v2/` | `target: route` and a condition on `route.path` |

- **Teams cannot leave the area of a platform ruleset.** The built-in labels for group, name and version are set by `spg`. For labels that teams set themselves, a `LabelDefinition` with `required: true` and a selector with `NotIn` make a missing or misspelled label lead to the stricter rules.
- **Stricter from now on:** use `enforce: new` and not a selector on the version. It also covers a new API with a completely new name.

### Expression rules

Decided (open decision 21). `check` is an expression in the Common Expression Language (CEL) that must be true. CEL is the language of Kubernetes `ValidatingAdmissionPolicy` ([documented](https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/)); it is not Turing complete ([documented](https://github.com/google/cel-go)) and has no access to files or the network.

| `target` | Evaluated for | Variables besides `environment`, `today` and `old` |
| --- | --- | --- |
| `api` | every matching API | `api` |
| `route` | every declared route and the default route | `api`, `route` |
| `plan` | every plan | `api`, `plan` |
| `contract` | every contract of the API that applies in the environment | `api`, `contract` |
| `client` | every client in the ruleset's reach, see Client rules | `client` |
| `removed-api` | every API that exists in the base but no longer in the repository | none; `old` is the removed API |

| Variable | Fields |
| --- | --- |
| `api` | `group`, `name`, `family`, `version` (see API versions), `owner` (inherited if the group sets none), `host`, `upstream`, `labels`, `description`, `docs`, `openapi`, `wsdl`, `lifecycle` (`deprecated`, `sunset`, `successor`, `afterSunset`), `document` (`title`, `version`, `stage` from spec 009, `servers`, `securitySchemes`), `routes`, `plans`, `contracts` |
| `route` | `path`, `methods`, `default`, `drop`, `policies` |
| `route.policies[]` | the resolved instances of spec 002: `id`, `name`, `version`, `category`, `directions`, `config`, `required` (true if a binding contributes) |
| `plan` | `name`, `rateLimit` |
| `contract` | `client`, `clientOwner`, `plan`, `environments`, `expires`, `suspended`, `reason`, `overrides` |
| `client` | `group`, `name`, `clientId`, `owner` (inherited if the group sets none), `credential` (`path` as the effective location below `pathPrefix`, `version`, `0` if the client pins none) |
| `environment` | name of the environment |
| `today` | validation date (spec 001), midnight UTC |
| `old` | the target as it is in the base, `null` if it is new |
| `previous`, `versions` | other versions of the API, see API versions; not with `removed-api` |

- **Unset is never missing.** An unset string is `""`, an unset list or map is empty, an unset date is `null`. Expressions need no `has()`.
- **Dates** are timestamps at midnight UTC. `days(<n>)` is a duration; CEL itself has no unit for days.
- **Type-checked when loading.** An unknown field, a variable that does not exist for the target or a result that is not a boolean is `RULESET_EXPRESSION` at the ruleset, independent of the APIs.
- **Fail closed.** If evaluation fails for a target, e.g. on a missing map key, the finding is `RULE_FAILED` and counts like a violation.
- **Secrets:** `config` contains credentials only as references (S-01).

### Client rules

Decided (Andreas, 2026-12-22): rules with `target: client` check the clients of the groups, e.g. that every client in `prod` pins its credential to a version (spec 001, `credential.version`; spec 004, Rotation). A pinned version makes every rotation a commit, so the hash that is valid on the gateway is always visible in Git.

```yaml
# platform/rulesets/pinned-credentials.yaml
apiVersion: symplegate.org/v1alpha1
kind: Ruleset
metadata:
  name: pinned-credentials
spec:
  description: Clients in prod pin their credential version, so that a rotation is a commit
  selector: {}
  environments: [prod]
  enforce: new
  rules:
    pinned-version:
      target: client
      check: client.credential.version > 0
      message: Set credential.version in group.prod.yaml and raise it in a pull request to rotate
```

- **Reach:** clients carry no labels, so `selector` does not narrow client rules. A platform ruleset checks all clients, a group ruleset the clients of its subtree; `environments` and a condition on `client.group` narrow further.
- **Merged state:** like all rules, client rules see the merged state of each environment, so a version set in `group.prod.yaml` counts for `prod`.
- **Stores:** `credential.version` exists only with the secret store `vault` (`CLIENT_CREDENTIAL_VERSION`, spec 001). A ruleset that requires it lists only environments with `vault` in `environments`.
- **Exemptions** name the client with `scope.client: <group-path>:<name>` instead of `scope.api`.
- **Location:** a finding points to the client's entry in `group.yaml`, or in `group.<env>.yaml` if the environment's override sets the field the rule reads.

### OpenAPI rules

Decided (open decision 21). `openapi` names a ruleset file in the Spectral format, the format most API style guides are published in. `spg` runs it on the document in `openapi` of every matching API. APIs without an OpenAPI document are skipped; a `check` can require one.

```yaml
# platform/files/api-rules/openapi/style.yaml (Spectral format)
extends: [[spectral:oas, recommended]]
rules:
  operation-operationId: error
  paths-kebab-case:
    description: Paths use lower case and hyphens
    severity: error
    given: $.paths[*]~
    then:
      function: pattern
      functionOptions: { match: "^(/|[a-z0-9-.]+|{[a-zA-Z0-9_]+})+$" }
```

- **Severity:** `error` in the Spectral file follows `enforce`; `warn` is always a warning; `info` and `hint` are shown as `info`.
- **Offline:** `extends` may name the built-in rulesets and files next to the ruleset file, no URLs. `$ref` in a document must stay inside the input of the resource that names the document (spec 001, Files).
- **No custom functions.** Spectral allows functions in JavaScript. They would run foreign code in every pipeline, so they are `RULESET_OPENAPI` for now (open question 1).
- **Location:** the finding points to the line in the OpenAPI document and names both rules, e.g. `external-apis/openapi-style/paths-kebab-case`.

### Built-in rules

`builtin: openapi-breaking` compares the API's OpenAPI document with the one in the base and reports every change that breaks existing clients, e.g. a removed operation, a new required parameter or a narrower type. An operation marked `deprecated` may be removed, and if it has an `x-sunset` date, only from that date on; this is the behavior of `oasdiff` ([documented](https://github.com/oasdiff/oasdiff/blob/main/docs/DEPRECATION.md)).

An incompatible version is a new API with its own name, e.g. `invoices-v2`, and its own host, contracts and lifecycle. Both run side by side until the old one is retired. If all clients agree to an incompatible change, an exemption with a short expiry allows it.

A document in development, e.g. `1.5.0-dev.3` (spec 009), is compared with the document in `group.yaml` instead of the base, and violations are only warnings.

`builtin: document-immutable` is violated if the document has the same stable version as in the base but other content. Details are in spec 009.

The list of built-in rules is fixed per `spg` version. It is meant for checks that cannot be written as an expression.

## Comparing with the state before the change

Some rules concern a change, not a state: a compatible document, a host that must not move, a contract that runs for at most one year from now. `spg` reads no Git (decided, concept), so the pipeline checks out the state before the change into a second directory and passes it:

```text
git worktree add ../base "$(git merge-base origin/main HEAD)"
spg validate --base ../base
```

- `spg` reads the same inputs below `<dir>`, i.e. the paths of `--platform` and `--source` resolved there, takes only `Group`, `GroupOverride` and `Contract` from them and combines these with the platform resources of the current state. Both sides are thus judged by the same rules. Inputs must be relative paths when `--base` is given.
- **Change rules** are rules whose expression reads `old` or `today`, rules with `target: removed-api`, `openapi-breaking` and `document-immutable`. They are checked only for targets that are new or differ from the base. `today` belongs here so that, without `--strict`, time alone never turns a passing repository into a failing one (principle of spec 001): a contract is judged when it is written or changed, not every day.
- **Identity:** an API is the same if group path and name are the same, a route if path and methods are the same, a plan by its name, a contract by client and API, a client by group path and name.
- **Without `--base`,** change rules are not checked, and `validate` reports `RULE_NEEDS_BASE` (severity `info`) once per ruleset. The pipeline templates (G-11) always pass a base in pull requests.

Examples:

```yaml
rules:
  stable-host:
    check: old == null || api.host == old.host
    message: Clients depend on the host; publish a new API instead
  no-new-contracts:
    target: contract
    check: old != null || api.lifecycle.deprecated == null
    message: The API is deprecated; request access to its successor
  announced-removal:
    target: removed-api
    check: old.lifecycle.sunset != null && old.lifecycle.sunset < today
    message: Announce the sunset and wait for it before removing the API
```

## API versions

Decided (open decision 23): the version is part of the name. An incompatible version is an API of its own (see Built-in rules). So that rules can select versions and compare them, `spg` derives the version from the name:

| Name | Family (`api.family`) | Version (`api.version`) | Label `symplegate.org/version` |
| --- | --- | --- | --- |
| `invoices` | `invoices` | 1 | `v1` |
| `invoices-v2` | `invoices` | 2 | `v2` |
| `payments-v0` | `payments` | 0 | `v0` |
| `invoices-2` | `invoices-2` | 1 | `v1` |

- The version is the suffix `-v<number>` without leading zeros. Without a suffix it is 1, so an API with a single version needs no version at all.
- Any other ending is part of the name. `invoices-2` in the table is thus a different API, most likely a typo; the rule `version-suffix` below warns about it.
- A family consists of the APIs of one group with the same family name. Two APIs with the same version in it, e.g. `invoices` and `invoices-v1`, are `API_VERSION_DUPLICATE`.
- `symplegate.org/version` is a built-in label (spec 002). It therefore also works in a `PolicyBinding`, e.g. to require another policy from version 2 on.
- Every version has its own host, because a host belongs to exactly one API (spec 001). Versions in the path (`/v1/...`, `/v2/...`) on one host are routes of a single API. They share contracts, labels and lifecycle, and rules tell them apart with `target: route`.
- A minor version is a compatible change of the same API. It appears only in the OpenAPI document (`api.document.version`, spec 009).

**Within a version** the API stays compatible, except for a preview `v0`:

```yaml
# platform/rulesets/stable-versions.yaml, excerpt
selector:
  symplegate.org/version: NotIn [v0]
enforce: all
rules:
  compatible:
    builtin: openapi-breaking
    message: Publish incompatible changes as the next version, e.g. invoices-v2
  stable-host:
    check: old == null || api.host == old.host
    message: Clients depend on the host; publish a new version instead
```

**Between versions**, expressions read two more variables: `previous` is the next lower existing version of the family, or `null`; `versions` lists all versions of the family in ascending order, including the API itself. Both have the fields of `api`.

```yaml
# platform/rulesets/version-change.yaml, excerpt
selector: {}
enforce: all
rules:
  previous-deprecated:
    check: previous == null || previous.lifecycle.deprecated != null
    message: Deprecate the previous version together with the new one
  deprecated-needs-newer:
    check: api.lifecycle.deprecated == null || versions.exists(v, v.version > api.version)
    message: Offer a newer version before deprecating this one
    enforce: warn
  parallel-versions:
    check: versions.filter(v, v.lifecycle.deprecated == null).size() <= 2
    message: At most two versions may be active at the same time
  same-exposure:
    check: previous == null || api.labels.exposure == previous.labels.exposure
    message: A new version keeps the exposure of the previous one
  document-version:
    check: api.openapi == "" || api.document.version.startsWith(string(api.version) + ".")
    message: The major version in the OpenAPI document matches the name of the API
  version-suffix:
    check: '!api.name.matches("[0-9]$") || api.name.matches("-v(0|[1-9][0-9]*)$")'
    message: Write versions as -v<number>, e.g. invoices-v2
    enforce: warn
```

`previous` and `versions` describe the current state, so these rules need no `--base` and are not change rules.

## Introducing rules

A new rule usually meets APIs that violate it. `enforce` says what happens:

| `enforce` | New violation | Violation that already exists in the base |
| --- | --- | --- |
| `warn` | warning | warning |
| `new` | error | warning |
| `all` | error | error |

1. The platform team adds the rule with `warn`. `spg report` shows which APIs violate it.
2. With `new`, no API can get worse and no new API starts with a violation, while existing ones keep working.
3. With `all`, the rule applies to everyone. A platform change puts all groups in scope (spec 001), so the pull request that sets `all` fails as long as APIs violate the rule. The platform team sees the remaining ones before the merge and fixes or exempts them.

- A violation already exists if the same rule fails for the same target and environment in the base. For OpenAPI rules, the location inside the document (JSON path) must be the same as well.
- Without `--base`, `spg` cannot tell new from existing violations. A rule with `new` then reports warnings, together with `RULE_NEEDS_BASE`.
- A new configuration repository without APIs needs no steps: its rules start with `all`, because there is nothing that could violate them yet. The steps are for rules that come later.
- There is no date at which a rule switches from `warn` to `all` by itself. That would turn passing repositories into failing ones overnight; the switch is a pull request.

## Exemptions

`Exemption` (spec 002) gets the field `rule` as an alternative to `ref`. The kind was called `PolicyExemption` before; because it now covers policies and rules, it is named `Exemption` (decided).

```yaml
# platform/exemptions/orders-legacy-host.yaml
apiVersion: symplegate.org/v1alpha1
kind: Exemption
metadata:
  name: orders-legacy-host
spec:
  rule: external-apis/host-domain
  scope:
    api: sales/orders:orders
  reason: Partners have the old host in their firewalls; migration until May
  ticket: API-311
  expires: 2027-05-31
```

- `rule` is `<ruleset>/<rule>`, or `<ruleset>/<rule>/<openapi rule>` for a single rule of a Spectral file. Exactly one of `ref` and `rule` is set (`EXEMPTION_FORM`); with `rule`, `mode`, `replacement`, `binding` and `scope.routes` are not allowed.
- Location, approval, `environments`, the maximum of 180 days and the findings for expiry are the same as for policies: a platform rule is exempted by a platform `Exemption`, a group rule under `exemptions` in the `group.yaml` that defines the ruleset.
- An exemption from a rule with `target: client` names the client in `scope.client` (`<group-path>:<name>`) instead of `scope.api`; a group exemption for a client outside its subtree is `EXEMPTION_SCOPE`.
- An exemption from a rule with `target: removed-api` names an API that is gone after the change. A missing API is therefore `EXEMPTION_UNUSED` instead of `REF_NOT_FOUND` for these rules.
- For a group of APIs that can never meet a rule, the selector of the ruleset is the right place, not a chain of exemptions.
- **After expiry,** the violation is a warning as long as the target is unchanged. As soon as someone changes the target, `enforce` applies again. Without `--strict`, time alone never blocks a pull request, and an expired exemption still does not last forever.

Which severity a violation gets, first match wins:

| Situation | Result |
| --- | --- |
| active exemption | no finding; listed in the report |
| `enforce: warn` | warning |
| expired exemption and target unchanged, or no `--base` | warning |
| `enforce: new`, and the violation exists in the base, or no `--base` | warning |
| otherwise | error |

## API lifecycle

An API without `lifecycle` is active. `lifecycle` announces its end:

| Field | Required | Notes |
| --- | --- | --- |
| `deprecated` | yes | first day on which the API is deprecated; may be in the future |
| `sunset` | no | last day on which the API is available, like `expires` of a contract; not before `deprecated` |
| `successor` | no | name of an API in the same group; for an API of another group, the page behind `docs` names it |
| `afterSunset` | no | `keep` (default) or `gone`, see below |

`lifecycle` cannot differ per environment (`OVERRIDE_STRUCTURE`), because clients see one API.

**Response headers.** The gateway adds standard headers to the responses of the API, without a policy and without configuration by the team. For the example above:

```text
Deprecation: @1806537600
Sunset: Sat, 01 Jan 2028 00:00:00 GMT
Link: <https://developer.example.com/invoices>; rel="deprecation"; type="text/html"
Link: <https://invoices-v2.example.com/>; rel="successor-version"
```

- `Deprecation` is a structured date and may lie in the future; `Sunset` must not be earlier (documented, [RFC 9745](https://datatracker.ietf.org/doc/html/rfc9745)). `Sunset` is an HTTP date and only a hint; the API may stay available after it (documented, [RFC 8594](https://datatracker.ietf.org/doc/html/rfc8594)). It carries the midnight UTC after the last day. `successor-version` is defined in [RFC 5829](https://datatracker.ietf.org/doc/rfc5829) (documented).
- `Deprecation` is `@` and the seconds since 1970 of midnight UTC at the start of the first day. The order is `deprecation`, `sunset`, `link` for `docs`, `link` for the successor, each `link` as a header of its own. `docs` is sent as written. `Deprecation` and `Sunset` replace a value that the backend or a policy sets; `Link` headers of the backend stay, and those of the gateway follow. An API without `sunset` sends none, and a `Sunset` of its backend passes (decided, Andreas, 2026-12-27).
- The `Link` headers appear only if `docs` or `successor` is set.
- **Successor.** The URL is `https://<host>/` with the `host` of the successor in the environment. An unknown `successor` is `REF_NOT_FOUND` at its value; it is looked up as written among the APIs of the group, so a name with a group is unknown as well. If the successor does not exist in an environment, its `Link` header is missing there, without a finding. It does not matter which gateway serves the successor or whether it is deprecated or gone itself (decided, Andreas, 2026-12-27).
- The values do not depend on the current date, so the headers need no time slice.
- Both RFCs apply the header to the requested resource only. That it covers the whole API should be stated in the documentation behind `docs`.
- In Envoy, `response_headers_to_add` of the API's virtual host on the public listener adds them (spec 003). There they also appear on answers that a policy creates, e.g. `401` (tested with Envoy 1.36.2 and 1.40.2); spec 003 names the few answers without them.

**After the sunset date** (decided: configurable per API). `afterSunset` says what the gateway does once the last day is over:

| `afterSunset` | Gateway | Suited for |
| --- | --- | --- |
| `keep` (default) | nothing changes, clients keep working | APIs whose clients may be late; the owning team decides when to remove the API |
| `gone` | answers every request to the API with `410 Gone` | a binding end date, e.g. agreed in a contract or for security reasons |

- **`keep` is the default** (proposal), because an API that goes offline by itself at midnight although a partner has not migrated is an outage. The team that wants this says so explicitly.
- **`gone` uses a time slice** (spec 002): the sunset is a boundary like the expiry of a contract. The state after it is validated in the pull request and part of the bundle, and the agent switches at midnight UTC after the last day, without a pipeline run. Until then nothing changes.
- **The answer** is `410` with the error code `api_sunset` in the uniform error format (O-08) and the same headers as before, so clients find the successor. Policies no longer run: a client gets `410` instead of `401` or `403`, and no backend is contacted. In Envoy this is a `direct_response` in the API's virtual host on the public listener, in front of all policies, with the same `response_headers_to_add` (tested, spec 003).
- **Every request.** Every method gets `410`, also `HEAD` (without a body) and the preflight of a browser, whose answer has no CORS headers, so the browser reports a CORS error. With `spg-soap-fault` the fault has the status `500` or `400` (spec 003, SOAP faults). gRPC gets `200` with `grpc-status: 2` and the error in `grpc-message`. The exceptions are requests for which Envoy finds no API: `CONNECT`, requests that Envoy rejects before it looks for the API, e.g. for `%2F` in the path, and a host with a dot at the end, which is `404 unknown_host` for every API. A request that asks to switch the protocol, e.g. to WebSocket, gets `403 gateway_error` as before the sunset, but without the headers, because `spg` supports this for no API (spec 003, Scope) (tested; decided, Andreas, 2026-12-27).
- **Undo:** a later `sunset` or `keep` brings the API back with the next push.
- **The platform can prescribe a value** with a rule, e.g. `check: api.lifecycle.sunset == null || api.lifecycle.afterSunset == "gone"` for all external APIs.
- In both cases `validate` reports `API_SUNSET_PASSED` after the date until the owning team removes the API with a pull request.

**Contracts** are the list of clients that must migrate. `spg report` shows them for every deprecated API with the owner of the client's group. The standard rulesets contain rules for no new contracts on deprecated APIs and for contracts that end with the sunset at the latest.

## Report

```text
spg report --platform <path>... [--source [<group-path>=]<path>]...
           [--group <path>[,<path>]...]... [--env <env>[,<env>]...]... [--ruleset <name>]
           [--base <dir>] [--format text|json|markdown] [--now YYYY-MM-DD]
```

```text
$ spg report --group billing,sales/orders --env prod --now 2027-01-15
billing:invoices      team-billing@example.com   exposure=partner
  document            1.4.2 (stable)
  lifecycle           deprecated 2027-04-01, sunset 2027-12-31, successor invoices-v2
  contracts           sales/orders:orders-app (team-sales@example.com), until 2027-12-31
  external-apis       4 met, 1 violated, 2 not checked
    violated          openapi-style/operation-operationId: 3 places, first groups/billing/files/api-specs/invoices/1.4.2/openapi.yaml:41
billing:invoices-v2   team-billing@example.com   exposure=partner
  external-apis       5 met, 2 not checked
sales/orders:orders   team-sales@example.com     exposure=partner
  external-apis       4 met, 1 exempt, 2 not checked
    exempt            host-domain: orders-legacy-host, until 2027-05-31 (API-311)

3 APIs: 1 with violations, 1 with exemptions. Change rules not checked (no --base).
```

- The report covers what `validate` leaves out: rules that are met, active and expired exemptions, lifecycle and affected clients. `--ruleset` limits it to one ruleset, e.g. to see before a change to `all` who still violates it.
- `json` is the interface for dashboards and catalogs, `markdown` for pull requests and job summaries.
- Exit code 0 if the report could be created, also with violations; 2 for usage errors and unreadable paths. The gate is `spg validate`.
- Like all commands, it needs neither network nor Git. A history over time is a matter of storing the JSON output, e.g. as a pipeline artifact.

## Standard rulesets

The catalog contains rulesets as a starting point (P-10). Like definitions, they are copied into the configuration repository and adapted there. Open decision 12 settles the copy for definitions, with `spg catalog import` (C-17, [spec 014](../014-catalog-import/spec.md)); whether the command copies rulesets as well is open question 7. In a repository without APIs, all of them start with `all`, except for rules the organization wants only as advice.

| Ruleset | Content | Suggested start with existing APIs |
| --- | --- | --- |
| `api-baseline` | description, OpenAPI or WSDL document, HTTPS upstream | `new` |
| `api-lifecycle` | 180 days between deprecation and sunset, successor or documentation for deprecated APIs, no new contracts on deprecated APIs, contracts end with the sunset, no removal before the sunset | `all` |
| `openapi-baseline` | operation ids, descriptions, declared error responses, `servers` contains the API's host | `warn` |
| `openapi-security` | rules based on the OWASP API Security Top 10 | `warn` |
| `openapi-compatible` | `builtin: openapi-breaking` for every version except `v0` | `new` |
| `stable-documents` | only released documents in `prod`, and `builtin: document-immutable` (spec 009) | `all` |
| `pinned-credentials` | every client in `prod` pins its credential version (see Client rules) | `warn` |
| `api-versions` | rules between versions as in the example above | `warn` |

## Validation rules

All rules follow spec 001: stable code, severity, file, line, column and message.

| Code | Severity | Rule |
| --- | --- | --- |
| `API_DOCUMENT_INVALID` | error | the file in `openapi` or `wsdl` is not a valid document of this type, or the file in `openapi` refers to something outside the input of the resource that names it; a location of WSDL that does is `DOCUMENT_UNSUPPORTED` (spec 010) |
| `API_VERSION_DUPLICATE` | error | two APIs of a group have the same family and version, e.g. `invoices` and `invoices-v1` |
| `API_LIFECYCLE_DATES` | error | `sunset` lies before `deprecated` |
| `API_SUNSET_PASSED` | warning | `sunset` lies in the past, but the API still exists |
| `RULESET_EXPRESSION` | error | `check` does not compile, uses a variable its target does not have, or is not a boolean |
| `RULESET_OPENAPI` | error | the Spectral file is invalid, extends a URL or uses custom functions |
| `RULESET_NO_MATCH` | warning | the ruleset matches no API in any of its environments, or, if it has only client rules, no client, or its selector names a group that does not exist; only with `--context repository` |
| `RULE_VIOLATED` | error or warning | a target violates a rule; `info` for OpenAPI rules with severity `info` or `hint` |
| `RULE_FAILED` | error or warning | a rule could not be evaluated for a target; severity as for `RULE_VIOLATED` |
| `RULE_NEEDS_BASE` | info | rules of the ruleset were not checked, or only as warnings, because `--base` is missing |
| `EXEMPTION_FORM` | error | none or both of `ref` and `rule`, or a field that is not allowed with `rule` |

- **Existing codes apply:** a missing document file is `POLICY_FILE_NOT_FOUND`, one named with an absolute path or outside the input of its resource `FILE_LOCATION`, an unknown `successor` or `rule` is `REF_NOT_FOUND`, and `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_LEVEL`, `EXEMPTION_SCOPE`, `EXEMPTION_UNUSED`, `EXEMPTION_EXPIRES_MISSING`, `EXEMPTION_TOO_LONG`, `EXEMPTION_EXPIRED`, `EXEMPTION_EXPIRING` and `EXEMPTION_WILDCARD` apply to rules as they do to policies. For change rules, `EXEMPTION_UNUSED` is not reported, because after the merge nothing is left to exempt.
- **Selectors and environments.** The selector of a ruleset gets `SELECTOR_SYNTAX`, `SELECTOR_VALUE` and `LABEL_RESERVED` like the selector of a binding (spec 002). An unknown name in `environments` of a ruleset is `REF_NOT_FOUND` (spec 001).
- **Exemptions with `rule`.** Spec 001 looks up no reference of an exemption with `rule`. This spec looks up its `scope.api`, `scope.client` and `environments` as spec 001 does for an exemption with `ref`: `REF_FORM`, `REF_NOT_FOUND` and, with `--context platform`, `SCOPE_UNCHECKED`.
- **Documents.** The loader of the validators decides whether a document is valid (spec 010, The same check in the pipeline). A document thus gets the same verdict with and without a validator policy. Spec 010 builds the check for the documents that a validator uses; this spec extends it to every document that an API names.
- **`RULESET_NO_MATCH`** follows `BINDING_NO_MATCH` (spec 002, When a rule runs). It is one finding per ruleset, at the key `selector`, judged over all environments of the ruleset together, and it names no environment. A group path in the selector that no loaded `Group` has is the same warning, at the expression, also if the other values match: `symplegate.org/group: Under [sales, biling]` would otherwise leave the APIs of `billing` without the rules. Where spec 002 does not report the warning for a binding, e.g. after an error in its reach, it is not reported for a ruleset either.
- **Location:** findings point to the target, i.e. the entry of the API, route, plan or client in `group.yaml` (or `group.<env>.yaml`, see Client rules), the contract file or the line in the OpenAPI document. A removed API has no location of its own; the finding points to the start of the group's `group.yaml`, or to its former path if the file is gone.
- **Lifecycle.** `API_LIFECYCLE_DATES` and `API_SUNSET_PASSED` are reported by `validate` and `render`. They and the check of `successor` run once, on `group.yaml`, because an override cannot change `lifecycle`; the message names no environment. Both point to the value of `sunset`. The same day for `deprecated` and `sunset` is allowed. `API_SUNSET_PASSED` appears from the day after `sunset`, measured with `--now`, for `keep` and for `gone`. A `sunset: 9999-12-31` never passes, forms no boundary and sends no `Sunset` header (decided, Andreas, 2026-12-27).
- **Rule name:** JSON findings of rules have the additional fields `rule` and, if set, `docs`; the text output shows the rule in brackets:

```text
groups/billing/group.yaml:14:13: error RULE_VIOLATED [external-apis/host-domain] Hosts of external APIs end with .example.com (in prod, test)
```

- **Environments:** a rule runs per environment and never on `group.yaml` alone. A violation is reported once, with the environments in which it occurs as the suffix of spec 001 (Overrides), also when these are all of them, like a finding of resolution (spec 002, When a rule runs). `RULESET_EXPRESSION`, `RULESET_OPENAPI` and `RULE_NEEDS_BASE` name no environment.

## Changes in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | API fields `description`, `docs`, `openapi`, `wsdl`, `lifecycle`; kind `Ruleset` as a platform resource and `rulesets` in `group.yaml`; `openapi` of an API and of a rule in the Files table, findings `FILE_LOCATION` and `FILE_UNUSED`; option `--base`; finding fields `rule` and `docs`; `lifecycle` cannot be overridden | adopted |
| 002 | `x-from` in `configSchema`; `PolicyExemption` renamed to `Exemption` (also in spec 001) with the field `rule`; the sunset of an API with `afterSunset: gone` as a boundary of time slices | adopted |
| 005 | files named by `x-from` go into the bundle like every `x-type: file`; documents that no policy uses stay out | adopted |
| 003 | lifecycle headers in the public virtual host; `410` after the sunset with `afterSunset: gone`; no evaluation of rulesets in `render` | adopted in spec 003 |
| 001, 002 | version derived from the API name; built-in label `symplegate.org/version` | adopted |
| 002 | `scope.client` in `Exemption` as an alternative to `scope.api`, only with `rule` of a client rule | adopted |
| 004 | rotation by pinned versions can be required per environment with a client rule | adopted |
| 010 | `API_DOCUMENT_INVALID` for the documents that a validator uses, with the loader of the validators | in spec 010 |

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| `invoices@2` like the reference to a policy definition (rejected, open decision 23) | looks the same but means something else: `spg-jwt@1` picks the highest version 1.x, `invoices@2` would be the name of one API. Names would also need a second form for Envoy, where `@` is not allowed (spec 005) |
| A list of versions without names, the version coming from the document (rejected, open decision 23) | contracts, exemptions and `group.<env>.yaml` could not refer to one version, and an API without a document would have none |
| A field `version` and a reference to the previous version (rejected, open decision 23) | names stay free, but every team has to maintain two more fields, and a forgotten one takes the API out of the rules |
| Several versions inside one API entry (rejected, open decision 23) | shows versions as one unit, but contracts, routes, labels, host and lifecycle would all need a version level in specs 001 and 002 |
| Rego (OPA) instead of CEL | more powerful, but the common case, a condition on one field, gets longer, and it does not replace the Spectral format for OpenAPI documents; see [rule-languages.md](rule-languages.md). Organizations that already use OPA can run it as a separate pipeline step on the same files |
| Spectral for all rules, also for `group.yaml` | sees only one file: no values of an environment, no inherited owner, no contracts, no resolved policies |
| JSON Schema fragments | good for required fields and patterns, but no conditions across several fields, and the messages are hard to understand |
| A fixed list of checks with parameters | simple to use, but every new requirement of an organization would need an `spg` release |
| Rulesets and profiles as separate kinds, as in MuleSoft API Governance, where a [profile](https://docs.mulesoft.com/api-governance) applies rulesets to a filtered set of APIs (documented) | one more kind for little gain; two `Ruleset` files can share one Spectral file |
| A kind of its own for exemptions from rules | same life cycle, approval and findings as `Exemption`; one place shows all exemptions |

## Acceptance criteria

1. The example repository of spec 001, extended with the examples of this spec, validates with `--now 2027-01-15` and `--base` set to the same state with exit code 0. `spg report` for `prod` matches stored golden files in all formats.
2. Every rule in "Validation rules" has at least one test repository that triggers exactly that finding, stored as a golden JSON file.
3. An API with `exposure: partner` and host `invoices.example.org` produces `RULE_VIOLATED` with `rule: external-apis/host-domain` at the line of the API, exit code 1. The same API with `exposure: internal` produces no finding; without the label `exposure`, it produces the finding.
4. `check: api.hostname != ""` (unknown field), `check: route.path != ""` with target `api`, and `check: api.host` (not a boolean) each produce `RULESET_EXPRESSION` at the ruleset, also in a repository without APIs. `check: plan.rateLimit.burst <= 10` with target `plan` compiles and produces `RULE_FAILED` for a plan without `burst`.
5. `enforce: new`: an API that violates `documented` in the base and in the current state produces a warning and exit code 0. A second API added with the same violation produces an error. Without `--base`, both produce warnings, and `RULE_NEEDS_BASE` is reported once.
6. A contract with `expires` two years after `--now` that is not in the base produces `RULE_VIOLATED` for `contract-duration`. The same contract, unchanged in the base, produces nothing, at any `--now`.
7. Removing an operation from the OpenAPI document of `invoices` produces `RULE_VIOLATED` for `compatible`; adding an optional parameter does not. With an exemption for `external-apis/compatible`, the removal produces no finding.
8. Removing the API `invoices` produces `RULE_VIOLATED` for `announced-removal`, unless its `sunset` in the base lies before `--now`.
9. An OpenAPI document with the path `/invoiceItems` produces `RULE_VIOLATED` with `rule: external-apis/openapi-style/paths-kebab-case` at the line in the document. A Spectral file with `extends: https://...` or `functions` produces `RULESET_OPENAPI`, and no network access takes place.
10. With the exemption `orders-legacy-host`, `orders` produces no finding for `host-domain` until `--now 2027-05-31`. With `--now 2027-06-01`, it produces a warning; if the pull request also changes `orders`, an error.
11. An exemption with `rule` and `mode` produces `EXEMPTION_FORM`; one for a rule with `exemptible: false` produces `EXEMPTION_NOT_EXEMPTIBLE`; one in the group `sales` for a platform rule produces `EXEMPTION_LEVEL`.
12. A ruleset in `sales` applies to `sales/orders:orders` and not to `billing:invoices`.
13. A platform binding that requires `spg-oas-validation@1` without `spec` resolves for `billing:invoices` to `spec: groups/billing/files/api-specs/invoices/1.4.2/openapi.yaml`, the path from the working directory (spec 001, Files), with the API field as its source in `spg explain`. For a matching API without `openapi`, it produces `RESOLVE_CONFIG`.
14. `lifecycle` with `sunset` before `deprecated` produces `API_LIFECYCLE_DATES`. The example in "API lifecycle" yields exactly the headers shown. With `afterSunset: gone`, `prod` has the boundary `2028-01-01T00:00:00Z`; the slice from there on answers `410` with `api_sunset` for `invoices` and is unchanged for all other APIs. With `keep`, there is no such boundary.
15. `spg render` produces the same output with and without rulesets.
16. A repository with 100 APIs, 5 rulesets with 10 expression rules each and 500 contracts still validates in under 2 seconds without OpenAPI rules. With 100 OpenAPI documents of 100 KB each and `openapi-baseline`, it stays under 15 seconds on a CI runner (target, not measured).
17. `billing:invoices-v2` has the family `invoices`, version 2 and the label `symplegate.org/version: v2`; `billing:invoices` has version 1. With `invoices-v1` added, `API_VERSION_DUPLICATE` is reported. A ruleset with `symplegate.org/version: NotIn [v1]` applies to `invoices-v2` only.
18. Without `lifecycle` on `invoices`, `invoices-v2` produces `RULE_VIOLATED` for `previous-deprecated`, also without `--base`. A third active version produces it for `parallel-versions`.
19. `openapi` of an API that names a file in the Spectral format produces `API_DOCUMENT_INVALID`, and an OpenAPI rule that names an OpenAPI document produces `RULESET_OPENAPI`; neither produces `FILE_LOCATION`, because no directory is prescribed. A YAML file below a directory input that nothing refers to produces the warning `FILE_UNUSED`; a file that is only referenced with `$ref` from a used document does not.
20. With `pinned-credentials`, a client without `credential.version` produces `RULE_VIOLATED` with `rule: pinned-credentials/pinned-version` at its entry in `group.yaml` for `prod` and nothing for `test`; with `credential: { version: 8 }` in `group.prod.yaml`, nothing. An exemption with `scope.client` for that client lifts the finding, and `check: client.host != ""` with `target: client` produces `RULESET_EXPRESSION`.

## Open questions

1. Should platform rulesets be allowed to use custom JavaScript functions in Spectral files? Proposal: only when a real style guide needs one, and then only in files that a platform ruleset names.
2. Should a deprecated API log which clients still use it? The access log contains `client_id` anyway (O-01); an evaluation is a matter of the log system.
3. Which rules make sense for WSDL documents (P-11)? Spectral reads only JSON and YAML.
4. How does a platform binding pass a file of its own to all APIs, e.g. WAF rules? Answered by spec 001 (decided, Andreas, 2026-12-22, open decision 27): a path in a policy's config is relative to the file that names it and must lie inside the input of that resource. A platform binding therefore names a file of the platform, e.g. `../files/policy-data/waf/rules.conf` in the example arrangement.
5. Which options for the scope does `spg report` take? C-12 gives `--changed-files`, `-f` and `--context` to every command that reads resources; the command above has only `--group` and `--env`. Proposal: add `--context`, because a report over part of the groups needs it, and leave out `--changed-files` and `-f`, because a report describes a state and not a change.
6. Which time slice do rules see? Spec 002 resolves one state per slice, and `route.policies` and `api.contracts` differ between slices. Proposal: every slice from the validation date on, with the suffix `from <date>` of spec 002, so that a pull request shows today what a rule will report later.
7. Does `spg catalog import` (C-17) copy the standard rulesets? The command adds versions of a definition and never changes one that exists (open decision 12). A ruleset has no version, and the platform adapts it after the copy. Proposal: the command copies a ruleset only if no ruleset of that name exists, with an option of its own (spec 014, open question 2). In the MVP it copies definitions only.
8. What does `--base` read if an input does not exist below `<dir>`, e.g. a source that the pull request adds? Proposal: the input counts as empty there, so every API in it is new.
9. Should a rule limit which paths a group may name in `{ credential: <path> }` and in `upstreamTls.clientCertificate.credential`? A policy can send such a value to a backend of its own group, also the value of another group, and an API can present the certificate of another group (spec 004, Security). `client.credential.path` covers only clients. Proposal: a target for these credentials, with the group and the path.
