# 002 Policy Resolution

Status: implemented

`gwr` resolves, for every environment, API and route, which policies apply, in which order, with which configuration and where each of them comes from. Resolution combines policy definitions, named policies, bindings and exemptions of the platform and of the groups above an API with the policies of the API and its routes, after `group.<env>.yaml` has been merged. `gwr validate` runs it and reports its findings, `gwr render` (spec 003) renders its result, and `gwr explain` shows it.

Background: [docs/concept.md](../../docs/concept.md), sections "Groups and References", "Enforcing Policies" and "Draft: Standard Policy Format". The resource model and the checks that run before resolution are in [spec 001](../001-resource-model/spec.md).

## Requirements covered

| ID | Requirement | Covered here |
| --- | --- | --- |
| G-03 | Environments override values only | resolution per environment, after merging `group.<env>.yaml` |
| G-04 | Reusable policy sets | named policies, bindings with label selectors |
| G-05 | Mandatory platform policies that teams cannot remove | `require`, `forbid`, cascade, exemptions |
| G-06 | Readable diff of changes in the pull request | `gwr explain` output for pull requests (partly) |
| G-09 | Ownership per group and source | inheritance through the group tree |
| C-01 | `validate` | resolution findings |
| C-13 | `explain` | the command |
| S-06 | No secrets in logs, diffs and error messages | output rules |

## Scope

In scope:

- Fields of `Policy`, `PolicyBinding` and `Exemption`, and the new optional kind `LabelDefinition`. Spec 001 checks their schema and references; this spec defines what they mean.
- Labels and selectors.
- Which bindings apply to an API, through the group tree.
- Building policy instances from entries and merging their configuration across levels (`x-merge`).
- Phases, directions and order of the chain of each route.
- Prohibitions (`forbid`), requirements by category, dependencies between policies.
- Exemptions.
- Contracts that grant access to an API in an environment.
- Time slices: the states that follow from expiry dates.
- Findings and the command `gwr explain`.

Out of scope:

- How instances become Envoy filters, per-route configuration, and whether one instance needs two filters (spec 003).
- Which APIs a gateway serves ([spec 003](../003-renderer/spec.md)) and the `Gateway` kind itself ([spec 011](../011-workload/spec.md)). Decided: a gateway selects APIs with the selector defined here.
- Bindings per gateway, e.g. a WAF only on the external gateway. Decided: later; an optional `gateways` field in `PolicyBinding` can be added without changing existing files. Until then a binding applies to an API on every gateway that serves it, and resolution runs per environment, not per gateway.
- How the bundle stores time slices (spec 005) and how the agent switches between them (spec 004). This spec defines the slices.
- The content of the standard policy catalog.

## Terms

| Term | Meaning |
| --- | --- |
| Owning group | the group whose `group.yaml` lists an API (spec 001) |
| Group path of an API | the groups from the root down to the owning group, e.g. `sales`, then `sales/orders` |
| Entry | one item of a `policies` list, of `require`, or the content of a `Policy` (spec 001, Policy entries) |
| Instance | one policy in a resolved chain: one definition version with merged configuration, directions, phases and sources |
| First entry, last entry | the first and the last of the entries an instance is built from, in the order of the cascade (see Cascade) |
| Route chain | the instances that apply to one route of an API, ordered per direction |
| Declared route | an item of `apis.<name>.routes` |
| Default route | all requests of an API that match no declared route |
| Level | where an entry comes from, see Cascade |
| Incomplete chain | a route chain from which something was left out because of an error, see Incomplete chains |

## Overview

Resolution is a pure function. Its input is the platform, the groups on the group path of each API merged for one environment, the contracts and a reference date; its output is one resolved model per time slice, and findings. It needs no network, no Git and no secret store, and the same input always gives byte-identical output.

For each environment and each API:

1. **Labels:** compute the API's labels.
2. **Bindings:** select the platform bindings and the bindings of every group on the API's group path that match.
3. **Entries:** for each route chain, collect the entries of all levels.
4. **Exemptions from requirements:** remove the entries that active `skip` and `replace` exemptions cover.
5. **Instances:** merge the remaining entries into instances and insert the replacements.
6. **Prohibitions:** evaluate the effective capabilities on the merged configuration and check `forbid`, with the `allow` exemptions. Where an expired `allow` leaves out entries, the instance is built and merged again from the entries that remain. The findings of step 5 and of all later checks come from that result; how prohibitions are judged is stated under Exemptions.
7. **Order and checks:** sort the instances per direction by phase and level, then check requirements by category, dependencies and the completeness of the configuration.
8. **Contracts:** list the contracts that grant access.
9. **Time slices:** repeat for every later expiry date of a contract or exemption (see Time slices).

Exemptions from requirements thus act on entries, before anything is computed from them (decided, Andreas, 2026-12-26).

## Labels and selectors

### Labels

Decided: labels are free, as in Kubernetes. A team can set any label on its API, and selectors match any label without prior definition.

```yaml
apis:
  invoices:
    labels: { exposure: partner, data-class: confidential, team: payments }
```

- Keys and values follow the name pattern of spec 001 (lowercase letters, digits and `-`).
- **Built-in labels:** every API has `gatewright.org/group` with the path of its owning group, `gatewright.org/api` with its name and `gatewright.org/version` with its version, e.g. `v2` for `invoices-v2` and `v1` for a name without suffix (spec 008). Teams cannot set keys with the prefix `gatewright.org/`.
- **Version.** `gatewright.org/version` is `v` with the number of the suffix `-v<number>` of the name, where `<number>` is `0` or digits without a leading zero, taken as text. Every other name has `v1`: `a-v0` gives `v0`, `a-v10` gives `v10`, `a-v2-v3` gives `v3`, and `a-v02`, `a-v` and `v2` give `v1`. The family of an API and `API_VERSION_DUPLICATE` come with spec 008 (decided, Andreas, 2026-12-26).
- **Stage.** An API with an OpenAPI or WSDL document gets `gatewright.org/stage` with `development` or `stable`, from the version of the document in this environment. The label comes with spec 009, which reads that version. Until spec 009 is implemented, no API has it and a selector with this key is `LABEL_RESERVED`, so that no binding on a stage is silently without effect. With spec 009, a document whose version cannot be read because of a finding makes the label unknown, and the chains of an API whose bindings depend on it are incomplete, as for a selector with an error (decided, Andreas, 2026-12-26).
- `metadata.labels` of any kind stay informational and are never used by selectors.
- An API's labels in an environment are its labels after merging `group.<env>.yaml`, plus the built-in labels. Labels are not inherited from groups; the group is selected with `gatewright.org/group`.
- **Labels with a finding.** An API with `LABEL_VALUE`, `LABEL_RESERVED` or `LABEL_MISSING` is still resolved. A `SCHEMA` finding on a label leaves out the whole API (spec 001, Follow-up findings), which is then not resolved (see APIs that are not resolved). A label with `LABEL_VALUE` keeps its value for selectors, and a missing label counts as missing, so a selector with `NotIn` still matches the API. A key with `LABEL_RESERVED` is ignored: a built-in label always has the value that `gwr` computes (decided, Andreas, 2026-12-26).

### LabelDefinition

Decided: optional. For labels that platform rules rely on, the platform team can restrict the values and make the label required. A typo such as `data-class: confidental` then fails validation instead of silently keeping an API out of a binding. Labels without a definition stay unchecked.

```yaml
# platform/label-definitions/exposure.yaml
apiVersion: gatewright.org/v1alpha1
kind: LabelDefinition
metadata:
  name: exposure
spec:
  description: Who can reach the API
  values: [internal, partner, external]
  required: true
```

| Field | Required | Notes |
| --- | --- | --- |
| `description` | yes | shown in `gwr explain` |
| `values` | no | list of unique allowed values; without it, any value is allowed; `[]` allows none |
| `required` | no | default `false`; `true` means every API must set the label |

`metadata.name` is the label key. Selectors on a defined label may only use its allowed values, so a typo in a binding is found as well.

- A `LabelDefinition` whose name has `LOAD_NAME` (spec 001) defines no label. There is thus no definition for a built-in label (decided, Andreas, 2026-12-26).
- If the load stage leaves a `LabelDefinition` out, its label is not checked. If a `SCHEMA` finding leaves out `values` or one of its items, `LABEL_VALUE` and `SELECTOR_VALUE` are skipped for this label, and if it leaves out `required`, `LABEL_MISSING` is skipped; the rest of the definition still applies (decided, Andreas, 2026-12-26).

### Selectors

```yaml
# like matchLabels: exactly this value
selector:
  team: payments

# everything that is not internal, including APIs without the label (fail closed)
selector:
  exposure: NotIn [internal]

# all keys must match
selector:
  exposure: In [partner, external]
  data-class: confidential

# label present, any value
selector:
  pci: Exists

# a whole subtree of groups
selector:
  gatewright.org/group: Under [sales]

# all APIs in the binding's reach
selector: {}
```

| Expression | Matches an API that |
| --- | --- |
| `<value>` | has the label with this value; short form of `In [<value>]` |
| `In [a, b]` | has the label with one of the values |
| `NotIn [a, b]` | does not have the label, or has it with another value |
| `Exists` | has the label, with any value |
| `DoesNotExist` | does not have the label |
| `Under [a, b/c]` | only for `gatewright.org/group`: belongs to one of the groups or to a group below it |

- All keys of a selector must match. `{}` matches every API in the binding's reach: all APIs for a platform binding, the APIs of the group's subtree for a group binding.
- `In`, `NotIn`, `Exists` and `DoesNotExist` have the semantics of Kubernetes set-based selectors, where `notin` also selects resources without the key (documented, [Kubernetes labels](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/)). The short form corresponds to `matchLabels`.
- The short form cannot be confused with an operator, because label values are lowercase and operators start with an uppercase letter.
- `Under [sales]` matches `sales` and `sales/orders`, but not `salesforce`.
- **Grammar.** An expression is a value, `Exists`, `DoesNotExist`, or one of `In`, `NotIn` and `Under` followed by a list in brackets that holds one or more values separated by commas. Spaces at the start and end of the expression and around its brackets, commas and values are ignored, and none is required: `In[a,b]` is `In [a, b]`. Other white space, such as a tab or the line break at the end of a `|` block, is not allowed. Operators are written exactly as in the table. A value has the name pattern and no quotes; for `gatewright.org/group` it is a group path. Anything else is `SELECTOR_SYNTAX`, also an empty expression, an empty list or item as in `In []` and `In [a,]`, and text after the closing bracket. A value listed twice counts once and is no finding. An expression that is no string in YAML, such as `tier: 2`, `pci: true` or `team: [a, b]`, is `SCHEMA` (spec 001) (decided, Andreas, 2026-12-26).
- **Group paths.** For `gatewright.org/group`, a value is a group path in every operator: segments with the name pattern, separated by `/`, with an optional leading `/`, which is ignored. `gatewright.org/group: sales/orders` matches the APIs of exactly this group, `Under [sales/orders]` also those of the groups below it. `Under [/]`, `Under [sales/]` and `Under [Sales]` are `SELECTOR_SYNTAX`, and so is a value with `/` for any other key (decided, Andreas, 2026-12-26).
- **Built-in labels in selectors.** The prefix `gatewright.org/` is allowed in a selector only for the built-in labels. Any other key with it is `LABEL_RESERVED` at the key, and its expression is not checked. Every operator except `Under` can be used with every built-in label. `gwr` does not check whether an API or a version that a selector names exists; for a group path see `BINDING_NO_MATCH` (decided, Andreas, 2026-12-26).
- The expression is a string. In a YAML flow mapping, an expression with brackets must be quoted: `{ exposure: "NotIn [internal]" }`.
- **Fail closed:** a binding that adds protection selects with `NotIn`, so an API without the label gets the stricter policies. Labels that bindings rely on should have a `LabelDefinition` with `required: true`. A gateway that selects APIs with the same form does the opposite and selects narrowly with `In`, so an unlabeled API is never exposed by accident.
- **A selector with an error.** A binding whose selector has `SELECTOR_SYNTAX`, `SELECTOR_VALUE` or `LABEL_RESERVED` is left out, because it is unknown which APIs it should match. The chains of every API in its reach are incomplete in its environments (see Incomplete chains). The APIs are still resolved, so that other errors stay visible (decided, Andreas, 2026-12-26).
- **Every selector.** The rules on selectors apply to a `PolicyBinding` and a `Ruleset`, on the platform and in `group.yaml`, and to a `Gateway` (spec 011). What a ruleset selects is evaluated by spec 008, and which APIs a gateway selects is in spec 003; a gateway that selects none has no counterpart to `BINDING_NO_MATCH` (decided, Andreas, 2026-12-26).

## Policy resources

`Policy`, `PolicyBinding` and `Exemption` have the same `spec` as a platform file and as an entry in `group.yaml` (under `policies`, `policyBindings` and `exemptions`), except where noted.

### Reserved names

Decided (Andreas, 2026-12-23; concept, "Names of Policies"): the prefix `gwr-` belongs to the policies that Gatewright ships, such as `gwr-jwt`. The check (decided, Andreas, 2026-12-26):

- A `PolicyDefinition` whose name starts with `gwr-` must be a standard policy. `gwr` checks against the list of their names. The definitions come from the configuration repository (concept, open decision 12); those that `gwr` carries serve only `gwr catalog import` ([spec 014](../014-catalog-import/spec.md)). Any other name with the prefix is `POLICY_NAME_RESERVED`. The message names the version of `gwr`, because an older `gwr` does not know a policy that a newer catalog brings; a build without a version writes "this version of gwr". The finding on a `Policy` or an `id` names no version, because no version allows the prefix there.
- **The list** holds every name of the table "Standard policies" in the concept, whatever its phase: `gwr-client-contract`, `gwr-jwt`, `gwr-ip-allow-list`, `gwr-contract-rate-limit`, `gwr-rate-limit`, `gwr-size-limit`, `gwr-oas-validation`, `gwr-wsdl-validation`, `gwr-cors`, `gwr-header-mutation`, `gwr-access-log`, `gwr-soap-fault`, `gwr-message-logging` and `gwr-hmac-signature`. A name is added together with its row in that table, also before a release ships the policy, and stays on the list when a later release no longer ships it.
- A `Policy`, on the platform or in a group, and the `id` of an entry never start with `gwr-`. The id of an instance is the name of its definition, the name of its named policy or the entry's `id` (see Ids), so `gwr-jwt` in a log line, in `drop` or in the output of `gwr explain` always means the standard policy.
- `gwr` compares names only, byte by byte: `gwr` and `gwrx` are free. An own definition may use the image or the service of a standard policy, e.g. to offer other defaults.
- **Places.** `POLICY_NAME_RESERVED` is one finding per place: at the value of `metadata.name` of every such `PolicyDefinition` document, so once per version, and of a platform `Policy`; at the key in `policies` of a `Group`; and at the value of `id` of an entry, wherever entries stand, also in a `replacement` and in a list that `group.<env>.yaml` sets. A key of `policies` that an override repeats is reported in the `Group` only. Documents and parts that spec 001 leaves out, entries with `POLICY_ENTRY_FORM` and the `replacement` of an exemption without `ref` are not checked. The finding leaves the resource or entry in: everything else is checked and resolved as if the name were allowed.

### Policy

```yaml
# platform/policies/audit-log.yaml
apiVersion: gatewright.org/v1alpha1
kind: Policy
metadata:
  name: audit-log
spec:
  ref: gwr-message-logging@1
  config: { includeHeaders: false }
  directions: [response]          # optional
```

- A `Policy` is an entry of the `ref` form with a name. It cannot reference another named policy.
- An entry `policy: audit-log` behaves like the named policy written at the place where it is referenced. Its `directions`, if set, must be a subset of the named policy's directions.
- **Lookup:** an entry in a group looks in that group's `policies` first, then in each group above it up to the root, then on the platform. An entry in a platform binding looks only on the platform. The lookup starts at the group where the entry is written, not at the group of the API it is applied to.

### PolicyBinding

```yaml
# platform/policy-bindings/prod-baseline.yaml
apiVersion: gatewright.org/v1alpha1
kind: PolicyBinding
metadata:
  name: prod-baseline
spec:
  environments: [prod]
  selector:
    exposure: NotIn [internal]
  require:
    - ref: gwr-client-contract@1      # insert, with configuration
      phase: auth
      config: { idHeader: x-client-id }
    - ref: gwr-contract-rate-limit@1
      phase: post-auth
    - policy: audit-log               # insert a named platform policy
    - category: authentication        # assert, the owning team chooses how
      oneOf: [gwr-client-contract@1, gwr-jwt@1]
  forbid:
    capabilities: [logs-headers, logs-body]
    definitions: [debug-echo]
  exemptible: true
  reason: Baseline for APIs reachable from outside
```

```yaml
# platform/policy-bindings/sales-jwt-late.yaml
apiVersion: gatewright.org/v1alpha1
kind: PolicyBinding
metadata:
  name: sales-jwt-late
spec:
  selector:
    gatewright.org/group: Under [sales]
  place:
    - ref: gwr-jwt                    # moves gwr-jwt wherever it is used, inserts nothing
      phase: { request: post-auth }
  reason: Sales checks JWTs only after the client contract
```

| Field | Required | Notes |
| --- | --- | --- |
| `environments` | no | default: all environments; `[]` is none, as for an API (spec 001), and a name listed twice counts once |
| `selector` | yes | `{}` selects all APIs; in a group binding, all APIs of the group's subtree |
| `require` | no | entries of the form `ref` or `policy` insert an instance; `{ category, oneOf }` asserts one |
| `require[].phase` | no | only in platform bindings; a phase name, or a map per direction like `defaultPhase` |
| `forbid.capabilities` | no | capability names |
| `forbid.definitions` | no | `name` (any version) or `name@major` |
| `place` | no | only in platform bindings; items `{ ref, phase }` that move every instance of the definition `ref` (`name` or `name@major`) to `phase` without inserting it |
| `exemptible` | no | default `true`; `false` rejects every exemption from this binding |
| `reason` | yes | shown in findings and in `gwr explain` |

- A binding needs at least one of `require`, `forbid` and `place`. Empty lists and maps count as missing, so `require: []` next to `forbid: { capabilities: [] }` is `BINDING_EMPTY`. A group binding with the key `place` gets only `POLICY_PHASE_OUTSIDE_BINDING` (spec 001), and entries that a finding of spec 001 leaves out still count (decided, Andreas, 2026-12-26).
- A group binding applies to the APIs of its group and of all groups below it. It cannot set `phase` and has no `place`.
- `place` lets the platform give a group or a set of APIs another phase for a policy than the definition's default, permanently and without forcing the policy on anyone. Teams still cannot choose phases themselves.
- **Checking phases.** `BINDING_PHASE` is checked on the binding alone, whatever APIs it matches and whether or not one of them uses the policy, so a team can never make the platform's file wrong. A phase given as a string applies to every direction of the entry (its `directions`, otherwise those of the named policy or the definition; for `place`, those of every version of the definition that `ref` matches) and must exist in each of them. Only `custom` exists in both directions, so a policy with both directions and another phase needs the map form, e.g. `{ request: pre-upstream, response: pre-client }`. A key of the map must be a direction of the definition, for `place` of at least one matching version; otherwise the finding is at the key. A phase that does not exist for its direction is reported at its value (decided, Andreas, 2026-12-26).
- **References as patterns.** In `oneOf`, `forbid.definitions` and `place[].ref`, a reference is compared with the resolved version of an instance: `name` matches every version, `name@1` every version 1.x, not only the highest, and `name@1.2.3`, possible only in `oneOf`, exactly this one. Instances with an `id`, instances of named policies and replacements count by their definition like all others (decided, Andreas, 2026-12-26).

### Exemption

```yaml
# platform/exemptions/orders-webhook.yaml
apiVersion: gatewright.org/v1alpha1
kind: Exemption
metadata:
  name: orders-webhook
spec:
  ref: gwr-client-contract
  binding: prod-baseline               # optional
  scope:
    api: sales/orders:orders           # <group-path>:<api>, see below
    routes: [{ path: /webhooks/payment, methods: [POST] }]   # optional, empty = all routes
  environments: [test, prod]           # optional, default: all
  mode: replace                        # skip, replace or allow
  replacement: { ref: gwr-hmac-signature@1 }
  reason: The payment provider's webhook cannot send a client_id
  ticket: SEC-1234                     # optional
  expires: 2027-06-30
```

```yaml
# platform/exemptions/invoices-incident-logging.yaml
apiVersion: gatewright.org/v1alpha1
kind: Exemption
metadata:
  name: invoices-incident-logging
spec:
  ref: gwr-message-logging
  binding: prod-baseline
  scope:
    api: billing:invoices
  environments: [prod]
  mode: allow                          # lifts the prohibition of logs-body
  reason: Analysis of incident INC-4711
  ticket: INC-4711
  expires: 2027-01-22
```

| Field | Required | Notes |
| --- | --- | --- |
| `ref` | yes, unless `rule` | bare definition name |
| `rule` | instead of `ref` | exempts from a rule of a ruleset instead of a policy; form and effect in [spec 008](../008-api-governance/spec.md), all following sections apply to `ref` |
| `binding` | no | limits the exemption to one binding of its level |
| `scope.api` | yes, unless `scope.client` | the API, no wildcards; form see below |
| `scope.client` | instead of `scope.api` | only with `rule` of a rule with `target: client` (spec 008); the client in the same form as `scope.api` |
| `scope.routes` | no | items `{ path, methods? }`, each equal to a declared route of the API; missing or empty means all routes |
| `environments` | no | default: all environments; `[]` is none, and a name listed twice counts once |
| `mode` | with `ref` | `skip` or `replace` for a requirement, `allow` for a prohibition |
| `replacement` | with `replace` | an entry of the form `ref` or `policy` |
| `reason` | yes | shown in findings and in `gwr explain` |
| `ticket` | no | free text |
| `expires` | yes | at most 180 days after the validation date (spec 001) |

`scope.api` and `scope.client` are the only places besides contracts where the cross-group form `<group-path>:<name>` is allowed:

- **Platform exemption:** always `<group-path>:<api>`, because platform resources belong to no group.
- **Group exemption:** `<api>` for an API of the group itself, `<group-path>:<api>` with the full path for an API in a group below it, and also allowed for one of the group itself. An API outside the group's subtree is `EXEMPTION_SCOPE`.

An exemption with `rule` takes no part in resolution, also if it has `ref` as well (`EXEMPTION_FORM`, spec 008): it has no effect on policies, forms no boundary and gets no finding of the section Exemptions (decided, Andreas, 2026-12-26).

## Cascade

The levels, from highest to lowest:

| Level | Entries from |
| --- | --- |
| platform | platform bindings without `environments` |
| environment | platform bindings with `environments` |
| group | bindings of each group on the API's group path, from the root down to the owning group; within one group, bindings without `environments` rank above those with |
| API | `apis.<name>.policies`, after merging `group.<env>.yaml` |
| route | `apis.<name>.routes[].policies` |

- Each group on the group path is a level of its own, and so is each of its two binding sets. For an API in `sales/orders` the order is: platform, environment, `sales`, `sales` with environments, `sales/orders`, `sales/orders` with environments, API, route. At most four groups deep (spec 001), that makes at most twelve levels.
- A binding counts as one with `environments` if the field is present, also if it lists every environment (decided, Andreas, 2026-12-26).
- A lower level may only tighten what higher levels set. Prohibitions apply to all levels.
- **Order of the cascade.** Entries are ordered by level, within a level by resource name, byte by byte (platform bindings by `metadata.name`, group bindings by their key in `group.yaml`), and within a list by position. The *first entry* and the *last entry* of an instance are the first and the last of its entries in this order. It decides everything that depends on an order: which value or phase stays after a conflict, where a finding points and how sources are listed. The names and places of files play no part (decided, Andreas, 2026-12-26).
- A `policy:` entry has the level of the place where it is referenced, not of the place where the named policy is defined.
- An item of `place` is no entry. It has no level, does not appear in the sources, does not make an instance a required one and does not change which entry is the first (decided, Andreas, 2026-12-26).

## Building instances

Each API has one route chain per declared route and one for the default route. A route is identified by its `path` and the set of its `methods`. The default route is resolved and checked for every API, also if a declared route `/` without `methods` takes all requests (decided, Andreas, 2026-12-26). For each route chain:

1. **Collect** the entries that apply: the `ref` and `policy` entries in `require` of every matching binding, the API's `policies`, and, for a declared route, the route's `policies`. Entries that active `skip` and `replace` exemptions cover are removed (see Exemptions), and a declared route leaves out the API's entries that its `drop` names (see Dropping a policy on a route). The default route has no route entries.
2. **Group** the entries that remain into instances:
   - `ref` entries without `id` and with the same definition name form one instance, across all levels.
   - `ref` entries with the same `id` form one instance, across all levels. An `id` gives a policy its own instance next to the one of the same definition without `id`: a team can add its own `gwr-header-mutation` next to the one the platform requires, instead of tightening it. Entries with one `id` must reference the same definition.
   - `policy` entries with the same policy name, resolved to the same named policy, form one instance. A named policy cannot be tightened by lower levels; listing it again changes nothing but its directions.
   - A definition can thus appear in several instances, e.g. a required `policy: audit-log` and the owning team's own `ref: gwr-message-logging@1`.
   - **A definition twice in one list.** If one list holds the same definition more than once as `ref` without `id` (`POLICY_DUPLICATE_IN_CHAIN`, spec 001), each of these entries forms an instance of its own, also with different versions. This works only while no other list of the route chain, of any level, has a `ref` entry without `id` for this definition, because it would be unclear which instance such an entry tightens. An entry in a later list is then `RESOLVE_AMBIGUOUS`. If an earlier list has one, the first entry of the doubled list joins its instance, every further one is `RESOLVE_AMBIGUOUS`, and an entry in a list after the doubled one joins the instance of the earlier list as well. An `id` at the reported entry solves both cases. Entries that the route drops do not count. An entry that is left out because of an error counts as for the ids (see Ids), so that solving the error does not change which instance another entry belongs to; if the route's `drop` names its id, it does not count (decided, Andreas, 2026-12-26).
3. **Version:** all entries of one instance must resolve to the same definition and version. `@1` resolves to the highest version 1.x, as in spec 001. Every entry is compared with the first entry of the instance, and each one that resolves to another definition or version is one `RESOLVE_VERSION_CONFLICT`. The versions the references resolve to are compared, not their form: `@1` and `@1.3.0` agree as long as 1.3.0 is the highest version 1.x. The reported entry is left out of the instance, so the instance has the version of its first entry and is merged from the entries of this version (decided, Andreas, 2026-12-26).
4. **Configuration:** merged from the highest level down, see Merging configuration.
5. **Directions:** the union of the directions of all entries. An entry without `directions` has all directions of the definition, and a `policy` entry without `directions` those of the named policy, which are its `directions` or otherwise all directions of its definition. An empty list counts as if the field were missing, so `directions: []` can never switch a policy off; an item with `POLICY_DIRECTION` (spec 001) is ignored. A lower level can add a direction to an instance but never remove one (decided, Andreas, 2026-12-26).
6. **Phase per direction:** the phase set by platform bindings, through `phase` in a `require` entry or through a matching `place`; otherwise the definition's `defaultPhase`; otherwise `custom`. Entries in groups never set a phase: a policy a team adds goes to the default phase of its definition, which the platform maintains. A phase given as a map counts for every direction it names, also for one that only an entry of another level adds; a phase given as a string counts for the directions stated in Checking phases. A direction for which the platform thus sets no phase has the default phase as well. If an exemption removes a `require` entry, its `phase` goes with it, while a matching `place` stays.
   The phases that platform bindings set for one instance are compared per direction and by value. Only the directions in which the instance runs are compared; a phase for another direction has no effect and is no finding. Equal phases agree, also if one comes from `phase` and the other from `place`, or one is a string and the other a map. Different phases for the same direction are `RESOLVE_CONFLICT`, whatever the levels of the bindings, also within one binding, and also between a `place` for `name` and one for `name@major`; there is no order of precedence. Every phase that differs from the first one in the order of the cascade (within a binding, `require` before `place`) is one finding, and the first one is used (decided, Andreas, 2026-12-26).
7. **Sources:** every contributing entry is recorded with its level, resource, file and line, the line on which the entry starts. For a `policy` entry this is the place where the policy is referenced, not the `Policy` itself.

Decided: both are possible. Listing a required policy again without `id` in a group binding, an API or a route creates no second instance: a `ref` entry tightens the required instance, a `policy` entry changes nothing. With an `id`, the entry adds an instance of its own, which runs in addition to the required one and cannot change its settings. What the two do to one request depends on the policy (see A second instance of a definition).

```yaml
apis:
  orders:
    policies:
      - ref: gwr-rate-limit@1
        config: { requests: 100 }          # tightens the required 1000 per second
      - ref: gwr-header-mutation@1
        id: add-team-headers               # own instance next to the platform's
        config: { request: { set: { x-team: orders } } }
```

Route chains do not inherit from each other. The chain of `/invoices/export` consists of the API's entries and its own, not those of the route `/invoices`.

### A second instance of a definition

A chain holds a definition in two instances if an entry has an `id`, if a named policy stands next to a `ref` entry or another named policy, if one list names the definition twice, or if an exemption puts a replacement next to another instance. No such instance changes the settings of a required one, because its entries do not merge with it. What the two do to one request depends on the policy (proposal):

- **Policies that only reject.** Each instance checks on its own, and a request must pass both, so the second one can only reject more. This holds for `gwr-client-contract`, `gwr-jwt`, `gwr-ip-allow-list`, `gwr-rate-limit`, `gwr-contract-rate-limit` and `gwr-size-limit`. Next to a second instance with a higher limit, the required limit of `gwr-rate-limit` and of `gwr-size-limit` still rejects (tested with Envoy 1.40.2; assessed for the others).
- **Policies that set one thing for the whole route.** A chain holds one instance of `gwr-cors`, of `gwr-access-log` and of `gwr-soap-fault`. A second one is `RENDER_CONFLICT` (spec 003, Route features), whatever it sets. Otherwise the gateway would do what either instance allows: a second `gwr-cors` with `allowCredentials: true` would let pages read answers with cookies where a binding requires `false` (tested, spec 003, `cors`).
- **`gwr-header-mutation`.** Its instances change the headers one after the other. On the response the required instance runs last, so its changes stay. On the request it runs first, so a later instance can set a header that it removes (tested with Envoy 1.40.2). A lower level can do the same inside the required instance, because the policy removes before it sets (spec 003, `header_mutation`). A binding therefore cannot keep a header away from the backend with this policy.
- **Custom policies.** `gwr` does not know what a policy of the type `wasm`, `extProc` or `extAuthz` does, and has no rule for a second instance of it (see Open questions).

### Ids

In a route chain, an id names one instance. `drop`, log lines, the renderer and the resolved model find an instance by its id only (decided, Andreas, 2026-12-26).

- The id of an instance is the `id` of its entries if they have one, otherwise the definition name for `ref` entries and the policy name for `policy` entries. The `id` of an entry has the name pattern of spec 001; another value is `SCHEMA` at the `id`.
- **Doubled definitions.** The second `ref` entry without `id` for the same definition in one list gives its instance the suffix `#2`, the third `#3`, and so on, counted in the list as it is written, before `drop` and exemptions; an entry that is left out because of an error counts as well if its `ref` names the definition, also with an error in the version (decided, Andreas, 2026-12-26). An instance thus has the same id on every route.
- **Two instances with one id.** If the entries of a route chain would form two instances with the same id, e.g. `policy: audit-log` in a binding of `sales` and in an API of `sales/orders` that has its own `audit-log`, a definition and a named policy with the same name, or an `id` that is also the name of a definition, the later one in the order of the cascade is `RESOLVE_AMBIGUOUS`, at the value that gives it the id: `id`, `ref` or `policy`. Another `id` solves it for a `ref` entry, another name of the named policy for a `policy` entry.
- **After `RESOLVE_AMBIGUOUS`,** the reported entry forms an instance of its own with the next free suffix, whose configuration is not checked for completeness (`RESOLVE_CONFIG`). Nothing is left out, so one mistake gives one finding.
- **Replacements.** The replacement of an exemption gets its id from its entry in the same way. If this id is taken, it gets the next free suffix `#2`, `#3` and so on, and the other instance keeps its id; this is no finding. The id is given per API and environment, so that a replacement has the same id on every route of its exemption: it counts as taken if an entry of the API, of one of its routes or of a matching binding forms an instance with it, also where a route drops it. The entries that this exemption covers do not count, also where `scope.routes` leaves them on other routes, because they never stand in one chain with the replacement. So a replacement by the same definition has no suffix if only covered entries have this id. Several replacements get their ids in the order of the levels and names of their exemptions, and those of one exemption in the order of the cascade of the first entries of the instances they replace, as these are without any exemption. For this counts every exemption with `replace` among the inputs whose `environments` include this environment or are omitted and that inserts a replacement here or would do so if it had not expired. A replacement thus has the same id in every slice, and the expiry of one exemption never renames the replacement of another.

### Dropping a policy on a route

Decided. A declared route can leave out a policy that its own API sets, e.g. `gwr-jwt` on a public health check:

```yaml
apis:
  orders:
    policies:
      - ref: gwr-jwt@1
        config: { issuer: https://login.example.com, audiences: [orders], jwksUri: https://login.example.com/jwks }
    routes:
      - path: /health
        methods: [GET]
        drop: [gwr-jwt]
```

- `drop` lists ids as in the resolved model: the definition name, also with a suffix, the entry's `id` or the policy name. `drop: ["gwr-header-mutation#2"]` leaves out only the second entry of a doubled definition, `drop: [gwr-header-mutation]` only the first.
- `drop` leaves out the API's entries for these instances. The route's own entries stay: a route can drop a policy of its API and set its own, e.g. with a higher limit; what bindings require still applies (decided, Andreas, 2026-12-26).
- **Required policies stay.** Only the API's own entries can be dropped. If an entry of a binding remains for the instance after exemptions, `drop` has no effect for this id: the instance is built as on a route without `drop`, and the finding is `RESOLVE_DROP_REQUIRED`; leaving out a required policy needs an `Exemption` (decided, Andreas, 2026-12-26).
- **With an exemption.** If exemptions with `mode: skip` or `replace`, one or several together, cover all entries of bindings for the instance on this route, there is no `RESOLVE_DROP_REQUIRED` in any slice, also after some or all of them have expired, as long as they are among the inputs. Otherwise no route could combine `drop` with an exemption, because every exemption expires. While no entry of a binding remains, `drop` has its normal effect: the instance has only the route's own entries, and without any the route has no such instance. From the first expiry instant on that brings an entry of a binding back, `drop` has no effect for this id, and the instance is built from the entries of bindings that no active exemption covers, those of the API and those of the route. A route that sets a higher limit than its API then gets `RESOLVE_LOOSENED` with the suffix `from <date>` (decided, Andreas, 2026-12-26).
- **Unknown ids.** An id for which the route chain has neither an entry of the API nor one of a binding is `RESOLVE_DROP_UNKNOWN`. This is judged per environment, on the entries without any exemption: an id that only a binding contributes and that an active exemption removes is no finding. `drop: [gwr-client-contract]`, where only a binding for `prod` requires the policy, is `RESOLVE_DROP_REQUIRED` in `prod` and `RESOLVE_DROP_UNKNOWN` in `test` (decided, Andreas, 2026-12-26).
- `drop` never leaves out a replacement, and an exemption with `replace` inserts its replacement also on a route that drops the replaced policy. An id that only a replacement has is `RESOLVE_DROP_UNKNOWN` (decided, Andreas, 2026-12-26).
- An id listed twice counts once; if it is at fault, each item is a finding.
- All checks still run on the route chain. A platform requirement such as `{ category: authentication, oneOf: [...] }` for external APIs fails with `RESOLVE_REQUIREMENT_UNMET` if the route drops its only authentication.
- This keeps new routes protected: a new route gets every policy of its API, so a forgotten `drop` leaves a route protected, while a forgotten policy entry would leave it open.
- `drop` is the same in every environment; `group.<env>.yaml` cannot change it (`OVERRIDE_STRUCTURE`, spec 001).
- In Envoy, the renderer disables the filter for the route (spec 003), with the same per-route `disabled: true` as for `skip` (concept); tested with Envoy 1.40.2.

## Merging configuration

The definition's `configSchema` states per property how values of different levels are merged (`x-merge`):

| `x-merge` | Types | A lower level may | Same level, different values |
| --- | --- | --- | --- |
| none (locked) | any | repeat the inherited value | conflict |
| `override` | any | set any value | conflict |
| `min` | ordered | set a value less than or equal to the inherited one | the smallest wins |
| `max` | ordered | set a value greater than or equal to the inherited one | the largest wins |
| `intersect` | array | set a subset of the inherited value, which must not be empty unless the inherited value is | the intersection, which must not be empty |

- **Order of merging.** Levels are merged from the highest down. Each entry of a level is first compared on its own with the value inherited from the levels above. An entry that sets a value it may not set gets its finding, also if another entry of the same level sets a stricter one, and its value is left out. The remaining values of the level are then combined in the order of the cascade as the last column states. Entries with the same `id` in one list are entries of one level (decided, Andreas, 2026-12-26).
- **Ordered types:** numbers; durations, i.e. strings with `x-type: duration`, by length of time; strings with `enum`, by their position in the enum (the first is the lowest); booleans, `false` before `true`.
- **Supported types.** `min` and `max` need one ordered type that merging finds in the schema: an `enum` whose values are all strings, all numbers or all booleans; or, without an `enum`, the `type` `integer`, `number` or both, `boolean`, or `string` together with `x-type: duration`. `x-type: duration` goes before the position in an `enum`, and numbers and booleans in an `enum` keep the order of their values; a string listed twice has its first position. `intersect` needs the `type` `array`. Any other case supports only `override`, also a property without `type` and `enum`, a list of types with another type in it such as `[integer, "null"]`, an `enum` with mixed values, a `const`, which merging does not read, and a property marked `x-type: credential` (decided, Andreas, 2026-12-26).
- **Example for an enum:** `mode: { enum: [report, reject], x-merge: max }` lets lower levels change `report` to `reject`, never back; a platform binding can thus require `reject` in prod (decided, concept, open decision 7).
- **Equal values.** Two values are equal if they have the same content, whatever their spelling. Numbers are compared by their exact value, so `1` and `1.0` are equal and large integers are not rounded; strings with `x-type: duration` by length of time, so `60s` and `1m` are equal; strings with `x-type: cidr` as networks, so `2001:DB8::/32` and `2001:db8::/32` are equal; maps whatever the order of their keys; lists only with equal items in the same order and number. This holds for every mode. Where merging does not find the mark `duration` or `cidr` (see Where the keywords are found), strings are compared as text. Of two equal values, the earlier one in the order of the cascade stays, with its spelling (decided, Andreas, 2026-12-26).
- **Files.** Which strings of an entry's `config` are paths is decided per entry, before merging, as for the file checks of spec 001 (File marks), so also through a mark below `anyOf`, `then` or `patternProperties`. A path is compared by the file it names, resolved from the file of its entry, also as an element of a list, and is never equal to a string that is no path. The same text in two directories is therefore two values, and two texts for the same file are equal. The full schema checks the text as it is written, also for a value from `x-from`; the resolved model holds the path from the working directory. A value that starts with `/`, contains `://`, holds a backslash or is empty names no such path, always has a finding and is held as written; every other path is held from the working directory, also if its file has a finding (decided, Andreas, 2026-12-26). Once the configuration is merged and filled in, the marks are looked at again, because a default or another entry can change which subschema applies: a string that is a path only now is resolved from its file as well, and one that is no path any more is plain text. A string that is a path only now has no finding of spec 001 yet, so it is `RESOLVE_CONFIG` at the value if its file does not exist or may not be used; in an incomplete chain this is not reported. A value that spec 001 treats as a credential, also because of another version of the definition, stays without a file and gets no such finding (spec 001, Credentials before files) (decided, Andreas, 2026-12-27).
- **Subsets.** A list is a subset of another one if each of its elements is in the other. Elements may have any type; order and repetition do not matter. For items with `x-type: cidr`, an element is in the inherited value if it lies inside one of its networks, e.g. `10.20.0.0/16` inside `10.0.0.0/8`; no IPv4 network lies inside an IPv6 network and none the other way round. Every other element is compared by equality, also one that merging finds no mark for because `prefixItems` describes it. An empty list below a list that is not empty is `RESOLVE_LOOSENED`, because a policy may read an empty list as no restriction (decided, Andreas, 2026-12-26).
- **Result of `intersect`.** If one of two lists is a subset of the other, it is the result, as it is written; if each is a subset of the other, e.g. with the same elements in another order, the first one in the order of the cascade stays. Otherwise, which is possible only within a level, the result holds the elements of the first list that are in the second one; of two networks of which one contains the other, the smaller one, e.g. `[10.0.0.0/8, 192.168.0.0/16]` and `[10.20.0.0/16, 192.168.0.0/16, 172.16.0.0/12]` give `[10.20.0.0/16, 192.168.0.0/16]`. The order is that of the first list and, within one of its networks, that of the second. An element that occurs twice in the result, or a network inside another one of the result, is left out (decided, Andreas, 2026-12-26).
- **Objects.** Two maps are merged property by property, whatever the `type` in the schema says, also a map with free keys: a lower level can add a key that no higher level set, and change one only as the `x-merge` found for it allows. Entries of one level are combined in the same way. In this merge, a map without properties changes nothing in an inherited map, but it sets the map itself if no higher level has it: with `report: {}` the merged configuration holds `report`, so a `default` of `report` does not apply, and the defaults inside `report` are filled in. A map and a value of another kind are different values. On an object, only `x-merge: override` is allowed; the whole object is then one value, also if it has no properties, and is replaced: `{}` at a lower level replaces the inherited map, and on the same level it conflicts with a map that has properties (decided, Andreas, 2026-12-26).
- **Credentials.** `{ credential: <path> }` is one value and is compared as a whole. Findings name the property, never the path or anything below it (decided, Andreas, 2026-12-26).
- **Unset values.** A property no higher level set may be set by the first level that sets it; levels below follow the rules above. `null` is a value and does not unset a property, so no level can remove a value that a higher level set. A default of the schema is not an inherited value, because defaults are filled in after merging: if no higher level sets the property, a lower level may set any value the schema allows, also one beyond the default. A platform binding that relies on a value must set it, e.g. `mode: reject`, even if it is the default (decided, Andreas, 2026-12-26).
- **Values from the API:** a property with `x-from: api.openapi` or `x-from: api.wsdl` that no level sets takes the value of this API field (spec 008). A platform binding can thus require `gwr-oas-validation` for many APIs, and each one uses its own document. An API without the field leaves the property unset. The field is read from the API after merging `group.<env>.yaml`, and its path is relative to the file that sets it. A field whose file has a finding, e.g. `POLICY_FILE_NOT_FOUND`, still counts as set. The value belongs to no level and adds no source (decided, Andreas, 2026-12-26).
- **Filling in.** After merging, the configuration is filled in once, from the root inwards. In every map it contains, also in a map inside a list and in one that a default brought in, a property that is missing takes the value of its API field or else its `default`; an `x-from` has an effect only where every key on the way is named (see Where the keywords are found). Inside a value that a `default` brought in, at any depth, the same `default` is not filled in again, so that a schema that refers to itself does not fill in without end. The configuration itself always exists, `{}` if no entry has a `config`. A map that is missing is not created for the defaults inside it; a definition that wants this gives the map the default `{}`. Only a `default` of a named property counts that is found as described in Where the keywords are found, for maps in a list through `items`; any other, e.g. below `then`, at the root or at `additionalProperties`, has no effect and is no finding, so a `required` property whose only `default` stands below `then` is missing if no level sets it. A path that a `default` holds under `x-type: file` is relative to the file of the definition (spec 001, Files) (decided, Andreas, 2026-12-26).
- **Completeness:** spec 001 checks each entry's `config` against `configSchema` without `required`, so a lower level can name only the property it tightens. After merging and filling in, the instance's configuration must satisfy the full schema, including `required` (`RESOLVE_CONFIG`). Violations are counted like those of `PLAN_RATE_LIMIT` (spec 001, Plans and contracts): one finding per innermost error, per missing and per unknown property, and one for a failed `anyOf`, `oneOf` or `contains`. Errors at or below a credential are dropped as in `POLICY_CONFIG`; a credential that is missing is reported (decided, Andreas, 2026-12-26).
- **No options.** `configSchema: false` means that a policy takes no options: an instance for which no entry has a `config` is complete, and spec 001 reports every `config`. With `configSchema: true`, and below a boolean schema, merging finds no keyword, so every property is locked (decided, Andreas, 2026-12-26).
- **Provenance:** for every value, the resolved model records the entry that set it, or the API field for `x-from`, or that it is a default. This is the entry that last changed the value, in the order of the cascade. An entry whose value is equal to the value merged so far does not change it, so a platform binding remains the source if an API repeats its value. For an intersection of several entries of one level, it is the last entry that removed an element (decided, Andreas, 2026-12-26).

### Durations and networks

Spec 001 accepts `x-type: duration` and `x-type: cidr` without checking a value against them. With this spec they restrict a value like `pattern` does. Like `pattern` they apply only to strings, so a definition puts `type: string` next to them (decided, Andreas, 2026-12-26).

- **`duration`:** `<integer>(ms|s|m|h)`, digits only, e.g. `5s`, and not longer than Go's `time.Duration` can hold; the longest one in hours is `2562047h`. `0s` and leading zeros are allowed, as in `implementation.timeout`.
- **`cidr`:** `<address>/<length>` with an IPv4 or IPv6 address without a zone, whose bits behind the length are all zero: `10.0.0.0/8`, but neither `10.1.2.3/8` nor `10.1.2.3`. A single address is `10.1.2.3/32`. Envoy sets the bits behind the length to zero without a message (documented in the source, `cidr_range.cc` in v1.40.2), so a wrong length would otherwise allow a larger network than the address suggests. The length and the parts of an IPv4 address have no leading zeros; an IPv6 address may be written in upper case and without `::`. An IPv4-mapped IPv6 address such as `::ffff:10.0.0.0/104` is not allowed: `gwr` would compare it as an IPv6 network, so it would lie outside `10.0.0.0/8`; write the IPv4 network.

A value of another form violates the `configSchema`. It is one finding at the value, with the code of its place: `POLICY_CONFIG` in a policy entry, `PLAN_RATE_LIMIT` in a plan, `CONTRACT_OVERRIDE` in a contract, and `DEF_SCHEMA_INVALID` for a `default`, `const` or item of `enum` or `examples` in the definition itself.

Such a `default`, `const` or item is checked as a value of the schema that holds it, wherever that schema stands: every string in it for which `duration` or `cidr` is found from there through `properties`, `additionalProperties`, `items`, `$ref` and `allOf`, as for merging, is one finding at the string if it has another form. With `allow: { type: array, items: { x-type: cidr }, default: [10.1.2.3/8] }` the finding is at `10.1.2.3/8`. A string at or below a credential value (spec 001, Messages and secrets) is not checked, as in a `config`. Marks below `anyOf`, `if` and the like are not applied here, and no other keyword is: a `default` that violates its schema in another way is `RESOLVE_CONFIG` where it takes effect (decided, Andreas, 2026-12-26).

### Where the keywords are found

A `configSchema` may use references and combinations such as `allOf` (spec 001). How a property is merged must be certain before its value is known. Merging therefore reads `x-merge`, `x-type`, `x-from`, `type`, `enum` and `default` of a property only from the subschemas that apply to it whatever the configuration contains: those reached from the root through `properties`, `additionalProperties`, `$ref` and `allOf`, and for the elements of an array also through `items` (decided, Andreas, 2026-12-26).

- **Reached in another way.** An `x-merge` or `x-from` that a path from the root reaches through `patternProperties`, `prefixItems`, `contains`, `propertyNames`, `dependentSchemas`, `unevaluatedProperties`, `unevaluatedItems`, `contentSchema`, `not`, `if`, `then`, `else`, `anyOf`, `oneOf` or `$dynamicRef` is `DEF_MERGE`, so that it is never ignored silently. Everything further down on such a path counts, also below `properties` or a `$ref` there. This holds even if the same subschema is also reached in an allowed way; the keyword then belongs next to the `$ref`. It also holds for a name or an element that `false` rules out (see Contradictions), because a path to it exists.
- **Below a whole value.** The same applies to both keywords below `items`, because an array is merged as a whole, to `x-from` below `additionalProperties`, because the keys there are free, to an `x-merge` below a property with `x-merge: override`, and to both below one with `x-type: credential`. Here too, everything further down counts, so an `x-from` at a property of the maps that `additionalProperties` describes is `DEF_MERGE`. The keywords at the property itself are not below it. If its `x-merge` or its `x-type` contradict each other, that keyword does not make the property a whole value.
- **At the root.** The `configSchema` as a whole is no property. An `x-merge` or `x-from` that applies to it, at its root or through `$ref` and `allOf` from there, is `DEF_MERGE`; a definition that lets lower levels change everything states `override` at each property. This holds also if a `false` there lets no config match.
- **Unused `$defs`.** A schema in `$defs` that no path from the root reaches applies to nothing and gets no `DEF_MERGE`. A reference may lead back to a schema that contains it; its keywords then apply at every depth.
- **Contradictions.** If several of these subschemas apply to one property and state the same keyword, they must state the same value; otherwise it is `DEF_MERGE`. Each statement is compared with the first one in the file for that property, and each that differs from it is one finding. Two values are the same if they are equal in JSON Schema, where `1` equals `1.0`. A `type` with one name equals a list of only this name, and a list of types is compared without its order; an `enum` is compared with its order, because `min` and `max` use it. `integer` and `number` are different, and so are any two values of `x-type`. The elements of an array are compared like a property. A name or an element that one of these subschemas rules out with `false` is checked neither for contradictions nor for its type nor for what lies below it, e.g. every further name next to `additionalProperties: false`; otherwise a further name that no pattern matches is assumed to exist (decided, Andreas, 2026-12-26).
- **Names that only a pattern matches.** `additionalProperties` applies to a name that neither `properties` nor `patternProperties` next to it match, as in draft 2020-12. A property that no `properties` names and that a key of any of these `patternProperties` matches is locked, whatever other subschemas state for it, and so is every property for which no `x-merge` is found. What applies to such a name is not compared for contradictions (decided, Andreas, 2026-12-26).
- **Position.** `DEF_MERGE` is one finding per keyword, at its value, or at its key if the value is a map, however many properties the keyword applies to and however many of these rules it breaks; the message names the first in the order place, contradiction, type. If `type`, `enum` or `x-type` of a property contradict each other, its `x-merge` is not checked against the type. The rule runs once, on every version of every definition, also one that no entry uses, but not on a `configSchema` that a `SCHEMA` finding leaves unknown or that has `DEF_SCHEMA_INVALID`.
- **Bound.** A few lines with references that lead back can combine subschemas in exponentially many ways. A `configSchema` that applies more than 5,000 different sets of these subschemas to its values gets one `DEF_MERGE` at the key `configSchema` instead of all others. A set counts once, however often it is applied; a usual `configSchema` needs about one per property. Defaults that lead to each other can likewise be filled in in a factorial number of ways. If the `default` of each property, together with every `default` that is filled in inside it, adds up to more than 5,000, this is one more `DEF_MERGE` at the key `configSchema` (decided, Andreas, 2026-12-26).
- Checking a value against the schema is not affected: there every keyword applies where draft 2020-12 applies it, also `duration` and `cidr` below `anyOf`. Credentials and paths of files are found as spec 001 defines. A `configSchema` with `DEF_MERGE` is still used by the rules of spec 001, which do not read `x-merge`.

### Violations

- **`RESOLVE_LOCKED`** is a change of a locked value, **`RESOLVE_LOOSENED`** a value against the direction of `min`, `max` or `intersect`. Both point to the value in the entry of the lower level, to its key if the value is a map. For `intersect`, it is one finding per element that is not in the inherited value, at the element, and one at the list if it is empty. The message names the property and the entry that set the inherited value (see Provenance), never one of the two values.
- **`RESOLVE_CONFLICT`** is different values for a locked or `override` property on the same level, or `intersect` values of the same level without a common element; `[]` next to a list with elements has none, while two empty lists are equal. It is one finding per entry that conflicts with the first entry of its level that sets the property and whose value is not left out, at its value, or at its key if the value is a map, and names that first entry. For `intersect`, it is each entry that leaves no element when the entries of the level are combined in order; its value is left out, and the combination goes on without it.
- **After a finding,** resolution goes on, so that one run reports all problems. A value with `RESOLVE_LOCKED` or `RESOLVE_LOOSENED` is left out as a whole: the inherited value stays, and lower levels are compared with it. After `RESOLVE_CONFLICT` the value of the first entry stays, for `intersect` the combination of the entries without this finding, and values of lower levels for this property are neither compared nor merged, because it is open which value they would have to follow. The other properties of the entry are merged as usual.
- **`RESOLVE_CONFIG`** points to the value at fault where it is written: in the entry that is its source, in the field of the API, or at the `default` in the definition; a property that is unknown or that the schema rules out at its key. For a missing property, and for a map that violates the schema as a whole, it points to the key of the map, for a map in a list to its first key, in the last entry that holds this map. A list, or a map with `x-merge: override`, is one value, so it and the maps in it are held only by the entry that is its source. If no entry holds the map, because a `default` brought it in, the finding points to the same place as for the configuration itself. For the configuration itself this is the key `config` of the last entry of the instance, or the start of that entry if it has no `config`. In a `policy` instance it is the place in the named policy, not the entry that refers to it. If the missing property has `x-from`, the API lacks the field: the finding points to the key of the API and names the field, the policy and the last entry of the instance. Where another field makes a property required, the position follows spec 001 (Required properties). For a policy of type `envoy`, the merged configuration must also satisfy the schema of its adapter (spec 003). A violation is `RESOLVE_CONFIG` at the same place as a violation of the `configSchema`; the message ends with the name of the adapter in brackets, in front of the suffixes. This second check is left out if the configuration already violates the `configSchema`, if it is unknown, or if the definition has `DEF_ADAPTER_UNKNOWN` or `DEF_ADAPTER_SCHEMA` (decided, Andreas, 2026-12-27).

(decided, Andreas, 2026-12-26)

```yaml
# platform/policy-bindings/internal-networks.yaml, level platform
- ref: gwr-ip-allow-list@1
  config: { allow: [10.0.0.0/8] }           # allow: x-merge intersect, items x-type cidr
# groups/sales/group.yaml, binding sales-networks, level group sales
- ref: gwr-ip-allow-list@1
  config: { allow: [10.20.0.0/16] }         # narrows: allowed
# groups/sales/orders/group.yaml, api orders, route POST /orders, level route
- ref: gwr-ip-allow-list@1
  config: { allow: [192.168.0.0/16] }       # RESOLVE_LOOSENED
```

## Phases and order

Each instance is placed in the request chain, the response chain or both, according to its directions and its phase per direction.

| Direction | Phases in order |
| --- | --- |
| request | `pre-auth`, `auth`, `post-auth`, `custom`, `pre-upstream` |
| response | `post-upstream`, `custom`, `pre-client` |

- **Within a phase, request:** sorted by the level, resource name and list position of the instance's first entry. Platform policies thus come before group policies, outer groups before inner ones, and the owning team's list order is the execution order.
- **Within a phase, response:** the reverse of the same key. Envoy invokes decoder filters in the configured order and encoder filters in reverse order (documented, [HTTP filters](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/http/http_filters#filter-ordering)). With the reverse order, platform policies stay outermost on both sides, and an instance whose request and response positions agree can be rendered as one filter. Whether an instance needs two filters is decided in spec 003.
- **Replacements.** A replacement takes the position of the instance it replaces, as it was without any exemption: in each direction of that instance the same phase, level, resource name and list position. The `defaultPhase` of its definition and a `place` count only in a direction that the replaced instance did not have; there it has the same sort key. If the replaced instance stays because entries remain, and both have the same position, it runs before the replacement on the request; replacements at the same position follow the level and then the name of their exemptions. The response has the reverse order (decided, Andreas, 2026-12-26).

## Prohibitions

- A binding's `forbid` applies to every route chain of every API it matches, in its environments, and to instances of all levels, including instances inserted by other bindings.
- An instance is forbidden if its definition is listed in `forbid.definitions`, or if one of its effective capabilities is listed in `forbid.capabilities`.
- **Effective capabilities:** the definition's capabilities, where an item with `when: config.<property>` counts only if the property is `true` in the merged configuration, defaults included (only `true` counts; an unset property does not), and an item with `directions` counts only if the instance runs in one of them.
- **The entry that makes an instance forbidden** is its first entry. If the forbidden capability has `when`, it is the source of that property in the resolved model (see Provenance), or the first entry for a default or an API field; for a `policy` instance, the entry that refers to the named policy. If the capability has `directions`, it is the first entry that adds one of them; with both, the later one of the two. If several items of `capabilities` give the instance the same capability, it is the earliest of their entries (decided, Andreas, 2026-12-26).
- **Findings.** If this entry is in an API, a route or the `replacement` of an exemption, the finding is `RESOLVE_FORBIDDEN` at the value of its `ref` or `policy`. So an API that sets `includeBody: true` on a logging policy that a binding requires without it gets the finding, not the binding. If the entry is in a binding, it is `RESOLVE_REQUIRE_FORBID_CONFLICT` between the two bindings, whichever levels they are on, e.g. a group binding that forbids what a platform binding requires: at the later one in the order of the cascade, at its `ref` or `policy` or at its item of `forbid`, naming the other one, and at the item of `forbid` if one binding holds both. The renderer never resolves a conflict (decided, Andreas, 2026-12-26).
- Each item of `forbid` of each binding that forbids an instance is a finding of its own, so an entry with two forbidden capabilities gets two.
- Lower levels cannot lift a prohibition. Only an exemption with `mode: allow` from the level that issued it can, for a limited time; see Exemptions.

Example: the binding `prod-baseline` forbids `logs-body` in `prod`. An API using `gwr-message-logging@1` with `includeBody: true` gets `RESOLVE_FORBIDDEN` for `prod` only; in `test` it is allowed. With `includeBody: false` it is allowed in both.

## Requirements by category

A `require` entry `{ category, oneOf }` inserts nothing. It asserts that every route chain of every API the binding matches contains an instance whose definition is listed in `oneOf`. The items are patterns (see References as patterns), so an instance of any version 1.x whose definition has the category meets `gwr-jwt@1` (decided, Andreas, 2026-12-26). With the category `authentication` or `authorization`, only an instance that runs in the request direction counts, because on the response alone it keeps no request out; with every other category, either direction counts. Otherwise the finding is `RESOLVE_REQUIREMENT_UNMET`. Every definition in `oneOf` must have the given category (`BINDING_ONEOF_CATEGORY`).

- `RESOLVE_REQUIREMENT_UNMET` points to what lacks the policy. If the default route is affected, it is one finding at the key of the API, with the number of affected route chains; otherwise it is one finding per affected route, at the start of the route. Each requirement that is not met gives findings of its own (decided, Andreas, 2026-12-26).
- `BINDING_ONEOF_CATEGORY` is one finding per item, for the definition the item resolves to. It is checked once, on every binding, whether or not it matches an API. A requirement with an item that has this or an error of spec 001, such as `REF_NOT_FOUND`, is left out as a whole and not checked; so is one with an item that resolves to a definition that the load stage leaves out or whose `interface.category` is not known, because it is open whether the item has the category. No chain becomes incomplete because of it, since it inserts nothing, but it can stop `gwr render` (spec 003, Command, Checks) (decided, Andreas, 2026-12-26).
- An exemption does not lift such a requirement, because the requirement inserts no instance that `skip` or `replace` could match. After a `skip`, another instance has to satisfy it; a replacement takes over what the removed instance satisfied (see Exemptions). An API to which the requirement should not apply is taken out with the selector of the binding (decided, Andreas, 2026-12-26).

## Dependencies between policies

Decided. A definition can declare facts it provides to later policies and facts it requires from earlier ones, in two new interface fields:

```yaml
kind: PolicyDefinition
metadata: { name: gwr-contract-rate-limit, version: 1.0.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    defaultPhase: { request: post-auth }
    requires: [client-identity]
```

Facts of the standard policies:

| Fact | Meaning | Typically provided by |
| --- | --- | --- |
| `client-identity` | `client_id` and plan of the calling client as filter state (concept, "Custom Policy Contract"; spec 003) | `gwr-client-contract` |
| `jwt-claims` | validated claims of the token; V1, together with A-06 (access by scopes, roles and claims) | `gwr-jwt` |
| `plan-limits` | the limit of the client's plan is applied | a custom policy that does so; `gwr-contract-rate-limit` does not provide it, because `gwr` knows its filter |

- **Facts are free names** with the name pattern, like labels (decided). `gwr` checks only the order and needs no knowledge of what a fact means, except that the two warnings about plans below look for `client-identity` and `plan-limits`. A typo does not pass unnoticed: a `requires` that no earlier instance satisfies is `RESOLVE_DEPENDENCY`, and a fact that no definition provides is `DEF_FACT_UNPROVIDED`.
- Only the platform team defines facts, because a `PolicyDefinition` is accepted only from a platform input (spec 001). Example: a custom Wasm policy `geo-lookup` with `provides: [geo-country]` and a policy `geo-block` with `requires: [geo-country]` that reads its result.
- The standard policies document their facts in the table above: `client-identity` in the MVP, `jwt-claims` in V1 with A-06, so that a check of scopes or claims cannot run before the token is validated (decided).
- **`RESOLVE_DEPENDENCY`.** An instance that requires a fact needs an instance that provides it at an earlier position of the request chain. An instance that runs only in the response direction may rely on any instance of the request chain. Only an instance that runs in the request direction provides facts, also for the response, and none provides a fact to itself. An instance with both directions is checked at its position in the request chain. Otherwise the finding is `RESOLVE_DEPENDENCY`, one per instance and missing fact, at the `ref` or `policy` of the first entry of the instance that requires the fact. The message says whether no instance provides the fact or only a later one (decided, Andreas, 2026-12-26).
- **`DEF_FACT_UNPROVIDED`** is one warning per item of `requires`, at the item, in every version of a definition, also for a fact listed twice. A fact counts as provided if any version of any definition lists it under `provides`, also the definition itself, whatever its directions and whether or not an API uses it. It does not replace `RESOLVE_DEPENDENCY`. It is not checked while the facts of a definition cannot be known: one that the load stage leaves out though its identity can be read, or one whose `interface`, `provides` or an item of it a `SCHEMA` finding leaves out. An item of `requires` with a `SCHEMA` finding is not checked either (decided, Andreas, 2026-12-26).
- This enforces the rule from the concept that the plan-based rate limit runs after `gwr-client-contract`, so nobody can use up another client's quota.
- **`RESOLVE_CONTRACTS_UNENFORCED`.** An API with plans, where a route chain has no instance that provides `client-identity` in the request direction, gets this warning at the key `plans`: its contracts would grant nothing and its plans would limit nothing. It is one finding per API, with the number of route chains and the first one. Contracts are not looked at, because a contract names a plan of its API (`CONTRACT_PLAN`, spec 001); `plans: {}` counts as no plans. A route is not reported if it would have such an instance without the active `skip` and `replace` exemptions, also if its `drop` names it, because the exemption documents the reason. Any other route that drops the instance is reported (decided, Andreas, 2026-12-26).
- **`RESOLVE_PLANS_UNENFORCED`.** An API with plans, where a route chain has an instance that provides `client-identity` in the request direction but none that applies the limits of the plans, gets this warning at the key `plans`: its contracts count, but its plans limit nothing. An instance applies the limits if it runs in the request direction and its definition has the filter `gwr.contract_rate_limit` (spec 003) or provides the fact `plan-limits`. One whose definition does not say how it runs, because of an error, counts as applying them. A chain without `client-identity` does not get the warning, because `RESOLVE_CONTRACTS_UNENFORCED` or an exemption already says that the plans have no effect there. It is one finding per API, with the number of route chains and the first one; `plans: {}` counts as no plans. Exemptions count as for `RESOLVE_CONTRACTS_UNENFORCED`. A route whose `drop` names such an instance is not reported, because the team that sets the limits states there that they do not apply. The message names `gwr-contract-rate-limit`, so that a team knows what to add (decided, Andreas, 2026-12-31, instead of the decision of 2026-12-27 to report nothing; the fact `plan-limits`, recognising `gwr-contract-rate-limit` by its filter instead of a fact in its definition, and the rule for `drop` are proposals).

## Exemptions

An exemption is active in an environment at an instant if the environment is listed (or `environments` is omitted) and its expiry instant (see Time slices) is later. An active exemption applies to an instance in a route chain of an API when:

- the API is `scope.api`;
- the route is listed in `scope.routes`, or `scope.routes` is empty (all route chains of the API, including the default route);
- the instance's definition name is `ref`, whether the instance has an `id`, comes from a named policy or neither;
- for `skip` and `replace`, the instance has an entry from a binding of the exemption's level; for `allow`, a binding of the exemption's level forbids the instance. A platform exemption covers platform bindings (levels platform and environment), a group exemption the bindings of its own group; with `binding`, only that binding.

Approval follows the level of the rule: an exemption from a platform rule is a platform resource, accepted only from a platform input (spec 001), whose paths `CODEOWNERS` assigns to the platform team, so the platform team must approve every exemption from its requirements and prohibitions.

**Routes.** A route in `scope.routes` equals a declared route if the `path` is the same as written and both list the same methods, in any order. An item without `methods` equals only a route without `methods`. Only an empty or missing `scope.routes` means all routes, so an exemption whose every item is unknown applies to none (decided, Andreas, 2026-12-26).

Effect:

- **`skip`** removes the entries of the covered bindings. Entries of other levels for the same definition remain and form the instance as if the binding did not require it; an exemption removes a rule, not the owning team's own choice. Without remaining entries, there is no instance. Version, configuration, directions, phases, position and sources of what remains come from the remaining entries only, and so do the findings about them.
- **`replace`** does the same and inserts the replacement as a new instance at the position of the removed one (see Phases and order). The directions of the replacement, its own `directions` or else those of its named policy or definition, must include every direction of the entries that the exemption removes; directions that an API or a route adds do not count. Otherwise it is `EXEMPTION_DIRECTION`, and the exemption has no effect in this environment (decided, Andreas, 2026-12-26).
- **The replacement** is an instance of its own: no entry of an API, a route or a binding merges with it. It is checked like every instance: prohibitions, dependencies and configuration apply, and findings about it point into the `replacement` of the exemption. It satisfies every `oneOf` requirement that the removed instance satisfied, as long as the requirement comes from the exemption's level or a lower one and its binding does not have `exemptible: false`. If the exemption has `binding`, a requirement of its own level counts only if it is in this binding. A group exemption thus never satisfies a requirement of the platform or of a group above it. For any other requirement the replacement counts like every instance, by its own definition (decided, Andreas, 2026-12-26).
- **`allow`** lifts the prohibitions of the covered bindings for the instance in the scope, every item of `forbid`, by name and by capability. Prohibitions of other bindings still apply. Example: during an incident, `invoices-incident-logging` allows `gwr-message-logging` with `includeBody: true` for `billing:invoices` in `prod` for one month, although `prod-baseline` forbids `logs-body`.
- **After an `allow` expires,** the entries of the API and its routes are left out of the instance it allowed, in every slice from the expiry instant on in which a prohibition that it lifted is not covered by another active `allow`; without remaining entries the instance is left out. An entry of a binding and a replacement are never left out, because a required policy must not vanish: if what remains is still forbidden, the prohibition is reported as without the exemption, in `validate` already today with the suffix "from <date>". An `allow` can therefore not settle a conflict between two bindings (decided, Andreas, 2026-12-26).
- **`RESOLVE_ALLOW_EXPIRED`.** If an `allow` has expired before the validation date, `validate` reports this warning instead of `RESOLVE_FORBIDDEN` at an entry of an API or a route. The prohibition thus applies again without a pull request failing; the team then removes the entry. An expired `allow` is matched like an active one, except for its date. Each prohibition is looked at on its own, before anything is left out: one that an active `allow` covers is lifted; one that only an expired `allow` covers and whose entry (see Prohibitions) is in an API or a route is `RESOLVE_ALLOW_EXPIRED` at this entry; any other is reported as without the exemption, as `RESOLVE_FORBIDDEN` or `RESOLVE_REQUIRE_FORBID_CONFLICT`, also next to the warning and on routes outside `scope.routes`, and so is one that still holds after the entries are left out. The message names the binding, the exemption and its date; of several expired ones, the last to expire. All other checks run on the chain without the entries left out, so a requirement or a fact that they fulfilled counts as missing (decided, Andreas, 2026-12-26).
- **Several exemptions** do not act on each other. `skip` and `replace` are matched against the entries of the route chain as they are without any exemption, and `allow` against the instances that result. An entry is removed once, however many exemptions cover it, and every `replace` that removes an entry of an instance inserts its replacement, one per instance. With a `skip` and a `replace` for the same policy the replacement therefore runs, and with two `replace` both replacements run. A replacement has no entry from a binding, so no `skip` or `replace` matches it (decided, Andreas, 2026-12-26).
- **Exemptions with an error.** An exemption with an error of spec 001 has no effect, neither as an active one nor as an expired `allow`, so what it would exempt is reported as without it. Three cases are excepted. One with `EXEMPTION_TOO_LONG` applies until its date, which forms a boundary as usual. One without `expires` (`EXEMPTION_EXPIRES_MISSING`) applies in every slice and forms no boundary. One whose only errors lie in the `config` of its `replacement` applies, and the configuration of the replacement is unknown (see What is left out). But if the replacement would be left out like an entry, because a `SCHEMA` finding lies in it or its target is unknown, the exemption has no effect, because it would remove a policy and insert nothing. An unknown name in `environments` is passed over. As these are errors, nothing is rendered; applying the exemption only avoids a second finding for the same mistake. An exemption that an error leaves without effect gets none of the findings below except `EXEMPTION_SCOPE` and `EXEMPTION_ROUTE_NOT_FOUND`, which need only its `scope` (decided, Andreas, 2026-12-26).

Findings:

- **`EXEMPTION_SCOPE`:** a group exemption whose `scope.api` lies outside the group's subtree. Such an exemption is not checked further. A `scope.api` with `EXEMPTION_WILDCARD` or `REF_FORM` (spec 001) names no API and is not compared (decided, Andreas, 2026-12-26).
- **`EXEMPTION_NOT_EXEMPTIBLE`:** an exemption does not cover a binding with `exemptible: false`. If it would cover one otherwise, this is one finding per such binding: for `skip` and `replace` a binding that requires the policy, for `allow` one that forbids it. The entry of that binding stays and its prohibition applies, so a forbidden instance is reported as well. For the other bindings of its level the exemption has its effect; `binding` limits it to one of them. A replacement is inserted only where an entry was removed.
- **`EXEMPTION_LEVEL`** follows the mode of a group exemption. For `skip` and `replace`, a binding of another level requires the policy for the API and no binding of the group itself does; for `allow`, a binding of another level forbids an instance of it in the scope and no binding of the group itself does. Other levels are the platform and the other groups on the API's group path, above and below. It is judged in every slice from the validation date on, over all environments of the exemption together, and reported once if this holds in one of them (decided, Andreas, 2026-12-26). The finding names the first such binding in the order of the cascade; the exemption belongs with the platform or the group that issued the rule. A platform exemption from a rule that only a group sets matches nothing and is `EXEMPTION_UNUSED`.
- **`EXEMPTION_ROUTE_NOT_FOUND`:** an item of `scope.routes` that equals no declared route of the API after merging, in an environment of the exemption in which the API exists. It is one finding per item, and the item has no effect there; the other items keep theirs. An item with `EXEMPTION_WILDCARD` (spec 001) is not looked up, and the code is not reported for an environment in which the API is not resolved or a `SCHEMA` finding leaves out one of its routes.
- **`EXEMPTION_DIRECTION`:** see `replace` above; one finding per exemption, naming the missing directions.
- **`EXEMPTION_UNUSED`** is a warning: an active exemption that matches nothing in any of its environments. It is judged once, at the validation date, and only for an exemption without any other finding of this list. An `allow` also counts as used if it matches an instance in a later slice in which it is still active, e.g. once a `skip` for the same policy has expired. An exemption whose API exists in none of its environments is unused as well.

`EXEMPTION_LEVEL` means that no binding is covered, so `EXEMPTION_NOT_EXEMPTIBLE` and `EXEMPTION_DIRECTION` do not occur with it in the same slice; an exemption with `allow` can have `EXEMPTION_LEVEL` for one slice and `EXEMPTION_NOT_EXEMPTIBLE` for another (decided, Andreas, 2026-12-26). All codes except `EXEMPTION_UNUSED` are checked for an expired exemption as well, as if it were active, because `validate` checks expired exemptions with every rule (spec 001): `skip` and `replace` against the entries without any exemption, `allow` against the chain of every slice from the validation date on, after the `skip` and `replace` exemptions that are active in it. A finding that occurs in several of these slices is reported once, without a date. A later run looks only at slices that an earlier run has seen, so an expiry never adds one (decided, Andreas, 2026-12-26).

## Route selection

`gwr explain` selects the route chain for a method and a path the same way the renderer routes requests (spec 003):

- A declared route matches if the path equals its `path` or starts with its `path` followed by `/`, ignoring the query string, and, if it has `methods`, the method is listed. The path `/` matches every path. This is the behavior of Envoy's `path_separated_prefix` (documented, [route_components.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/route/v3/route_components.proto)), so `/api/dev` does not match `/api/developer`.
- Of several matching routes, the one with the longest path wins; for equal paths, a route with `methods` wins over one without. If two routes still match equally, which is `API_ROUTE_DUPLICATE` (spec 001), the first in the order of routes (see Resolved model) is used.
- A request that matches no declared route uses the default route.

## Contracts per API

For each API and environment, the resolved model lists the contracts of the owning group that grant access to it:

- contracts whose `environments` include the environment or are omitted, and that have not expired at the slice's start (see Time slices); `environments: []` is none, as for an API (spec 001), so a contract with an empty list grants no access and forms no boundary, and a name listed twice counts once (decided, Andreas, 2026-12-26);
- with status `active`, or `suspended` if `suspended: true` (the gateway answers `403 contract_suspended`);
- with the effective rate limit, see below;
- with the client's effective `clientId` and its credential reference: the path, which is the client's `credential.path` or otherwise `<group-path>/<client>`, both relative to the environment's `pathPrefix` (specs 004 and 005), and the optional `credential.version`, after merging `group.<env>.yaml`. With a version, the agent reads exactly that version and rotation goes through a commit; without one, it refreshes the latest value (decided, spec 004). Never a value.

Expired contracts and contracts for other environments are left out.

**Effective rate limit.** It is computed in this order: the plan's `rateLimit` after merging `group.<env>.yaml`; then each key of the contract's `overrides`, which replaces the plan's value of this key as a whole or is added if the plan does not set it, whatever its `x-merge`; then the defaults of the `configSchema`, as for a merged configuration (see Merging configuration). The `configSchema` is that of the `gwr-rate-limit` definition with the highest version (spec 001); if it cannot be used, or has a `DEF_MERGE`, no defaults are applied and the result is not checked; with a `DEF_MERGE`, the credentials and the paths of files in the limits are found all the same. The result is checked against the full `configSchema` once per environment that the `environments` of the contract include, or of all without a list, and in which its API exists. This covers every contract that is not left out because of a finding (see Contracts with findings), also a suspended one and one that has expired (spec 001, Expiry and validation date). What neither the plan nor a key shows on its own, such as `overrides: { per: 1h }` where the schema requires `burst` for hours, is `CONTRACT_OVERRIDE` at the key `overrides` of the contract, or at the value of its `plan` without `overrides`, counted like `PLAN_RATE_LIMIT`; the check is skipped if the plan has a `PLAN_RATE_LIMIT` or the contract another `CONTRACT_OVERRIDE`, or if the `GroupOverride` of the API's group is left out (spec 001, Effective rate limit) (decided, Andreas, 2026-12-26).

**Contracts with findings.** A contract is left out, and forms no boundary, if the load stage leaves its document out or its identity cannot be read (spec 001). The same holds if a `SCHEMA` finding reports its `environments`, `expires` or `suspended`, because `gwr` then cannot tell whether it grants access. Every other contract is listed, also with another finding of spec 001, and what `gwr` does not know is missing from it: `clientId` and `credential`, if the client does not exist, is left out by a `SCHEMA` finding, or belongs to a group that is not loaded (`SCOPE_UNCHECKED`, spec 001), or if the load stage leaves out the `Group` of the client or its `GroupOverride` for the environment; `rateLimit`, if the plan does not exist in the API or is left out by a `SCHEMA` finding; and `plan` itself only if it is not a string. Other values are listed as written, for example an `overrides` value with `CONTRACT_OVERRIDE`. A key of `overrides` that a `SCHEMA` finding reports is ignored. In a preview with `--context platform`, `gwr render` leaves out a contract whose client is not loaded (`SCOPE_UNCHECKED`). Every other unknown value comes from an error, which stops `gwr render` (see Rendering) (decided, Andreas, 2026-12-26).

## Time slices

Contracts and exemptions expire on a date. So that an expiry takes effect on the gateway on time, even if no pipeline runs that day, resolution computes a sequence of time slices instead of a single state, and the gateway switches between them by itself (decided). Revoking a contract, i.e. deleting its file, needs no slice: the contract is missing from the next bundle.

- **Expiry instant:** `expires: <date>` holds through the end of that day in UTC. The expiry instant is the following midnight UTC: `expires: 2027-03-31` ends at `2027-04-01T00:00:00Z`, which is 01:00 in Berlin in winter and 02:00 in summer. An instant after the year 9999 has no form in RFC 3339 and forms no boundary: a contract with `expires: 9999-12-31` never expires (decided, Andreas, 2026-12-26).
- **Reference date:** today in UTC, or `--now`, as the validation date in spec 001. Resolution at a date uses midnight UTC of that date; since every expiry instant is a midnight, the state holds for the whole day.
- **Boundaries:** the distinct expiry instants after the reference date, sorted ascending; several on the same day form one boundary. A boundary comes from:
  - every contract whose `environments` include the environment or are omitted, whose API exists there, and that is not left out (see Contracts per API), whether it is suspended or not;
  - every exemption with `ref` and without `rule`, of the platform or of a group, whose `environments` include the environment or are omitted, whose API exists there, and that no finding leaves without effect (see Exemptions), other than `EXEMPTION_DIRECTION` and `EXEMPTION_NOT_EXEMPTIBLE`, because the boundaries of an environment do not depend on its route chains;
  - the sunset of every API with `afterSunset: gone` (spec 008) that exists in the environment.

  Whether the state changes at the instant does not matter: an exemption that matches no instance and a contract of an API that is already gone form a boundary as well. An API that is not resolved in the environment because of an error (see APIs that are not resolved), or whose group is not loaded (`--context platform`), forms none, neither through its contracts and exemptions nor through its sunset. Exemptions from rules (`rule`) have no effect on the gateway and form no boundary (decided, Andreas, 2026-12-26).
- **Sunset:** `sunset: <date>` holds through the end of that day in UTC, like `expires`. In the slices from the following midnight on, an API with `afterSunset: gone` has `gone: true` in the resolved model, no contracts, and only the chain of its default route (see Resolved model). `afterSunset: gone` without `sunset` has no effect. If the sunset lies before the reference date, `gone` holds from slice 0 on and there is no boundary. Resolution reads only `sunset` and `afterSunset`; the findings about these dates (`API_LIFECYCLE_DATES`, `API_SUNSET_PASSED`) come with spec 008, and the answer `410` with spec 003 (decided, Andreas, 2026-12-26).
- **Slices:** slice 0 is the resolved model at the reference date. Slice *n* is the resolved model at boundary *n*. Each slice is complete and independent of the others. A contract that expired before the reference date is in no slice. An exemption that expired before it exempts nothing in any slice, but is still read for the entries that an expired `allow` permitted (see Exemptions), for `RESOLVE_DROP_REQUIRED` (see Dropping a policy on a route) and for the ids of replacements (see Ids). Two neighbouring slices can be equal, for example when a contract expires for an API that a gateway does not serve; they are not merged, so slice *n* means the same boundary everywhere (decided, Andreas, 2026-12-26).

Example: with the reference date 2027-01-15, the contract `sales/orders:orders-app` for `billing:invoices`, here expiring on 2027-03-31 instead of the date in spec 001, and the exemption `orders-webhook` expiring on 2027-06-30 give three slices for `prod`:

| Slice | From | Difference from the previous slice |
| --- | --- | --- |
| 0 | `2027-01-15T00:00:00Z` | |
| 1 | `2027-04-01T00:00:00Z` | `billing:invoices` no longer lists the contract of `orders-app` |
| 2 | `2027-07-01T00:00:00Z` | `POST /webhooks/payment` of `sales/orders:orders` has `gwr-client-contract` again instead of `gwr-hmac-signature` |

How the slices reach the gateway (decided; details in the specs named):

- The renderer renders every slice (spec 003). The bundle holds slice 0 as its configuration and, for every boundary, only the files that differ from the previous slice, with the boundary instant (spec 005).
- The agent applies the latest slice whose instant has passed: when it loads a bundle, after a restart and at every boundary (spec 004). It knows nothing about contracts or policies; it replaces files at a given instant. Slices whose instant has already passed when the bundle is loaded are applied at once.
- A new bundle replaces the previous one together with its boundaries. Changing an expiry date therefore takes effect with the next push, like any other change.
- **Same revision, same bundle:** the pipeline templates (G-11) pass the commit date of the revision as `--now` to `gwr render`. One release of `gwr` then always renders the same bundle for the same revision. Another release can give another one, which its immutable tag refuses (spec 005, Tags, `PUSH_TAG_CONFLICT`) (decided, Andreas, 2026-12-27).
- No daily pipeline run is needed. A failed pipeline delays changes, never an expiry. The agent depends on the node's clock; Kubernetes nodes are normally synchronized via NTP (assessed).

### Validation of all slices

`gwr validate` resolves every slice from the validation date on, so every future state is checked today. A finding that occurs only in a later slice is reported with the suffix "from <date>", the first day of the earliest slice in which it occurs, e.g. `RESOLVE_CONFIG ... from 2027-07-01`. Every exemption has an expiry date (spec 001), so the last slice is the state without exemptions. This keeps the rule from spec 001 that time passing never turns a passing repository into a failing one: a state that would fail later already fails when it is written.

- **Codes per slice.** Only the codes `RESOLVE_*`, except `RESOLVE_ALLOW_EXPIRED`, and the findings `RENDER_*` that `gwr validate` reports, except `RENDER_ENVOY_VERSION` and `RENDER_CREDENTIAL_TARGET` (see Integration with validate and render) are evaluated in every slice, of the codes `GATEWAY_*` only `GATEWAY_SERVICE_MISSING` and `GATEWAY_SOURCE` (spec 011). Like these two, `RENDER_CONFIG_SIZE` and `RENDER_SERVICE_BUDGET` run per gateway and bundle (spec 003). The rules on labels, selectors, bindings and definitions do not depend on a date, run without slices and also apply to an API after its sunset. `RESOLVE_ALLOW_EXPIRED` and the rules on exemptions run once, at the validation date, so their messages never carry a date; for an `allow` they also look at the chains of the later slices (see Exemptions) (decided, Andreas, 2026-12-26).
- Findings about an expiry itself are not reported for later slices: there an expired contract is simply missing and the entries that an expired `allow` permitted are simply left out.
- No code `RESOLVE_*` depends on a contract, so `gwr validate` need not resolve a slice for a date on which only contracts expire.

## Resolved model

The resolved model is the output of resolution and the main input of the renderer. `gwr explain --format json` prints it for the selected API.

It holds what resolution computes and does not repeat what already stands in a resource. The renderer (spec 003) therefore also reads the merged API entry, e.g. `host`, `upstream` and `lifecycle`, and the `implementation` of each instance's `PolicyDefinition`.

There is one model per environment and slice. The example shows `billing:invoices` in the repository of acceptance criterion 1 with the reference date 2027-01-15. Of the instances only `gwr-client-contract` is printed here; `audit-log` stands before it, because `instances` is sorted by id.

```json
{
  "environment": "prod",
  "from": "2027-01-15T00:00:00Z",
  "until": "2027-04-01T00:00:00Z",
  "apis": [
    {
      "api": "billing:invoices",
      "labels": { "exposure": "partner", "gatewright.org/api": "invoices", "gatewright.org/group": "billing",
                  "gatewright.org/version": "v1" },
      "bindings": ["prod-baseline"],
      "routes": [
        {
          "route": { "path": "/invoices", "methods": ["POST"] },
          "instances": [
            ...,
            {
              "id": "gwr-client-contract",
              "definition": "gwr-client-contract@1.3.0",
              "directions": ["request"],
              "phase": { "request": "auth" },
              "config": { "idHeader": "x-client-id" },
              "capabilities": ["can-reject", "reads-secrets"],
              "provides": ["client-identity"],
              "sources": [
                { "level": "environment", "resource": "prod-baseline",
                  "file": "platform/policy-bindings/prod-baseline.yaml", "line": 10 }
              ],
              "configSources": { "idHeader": 0 }
            },
            ...
          ],
          "request": ["gwr-client-contract", "gwr-jwt", "gwr-contract-rate-limit", "gwr-oas-validation", "gwr-rate-limit"],
          "response": ["audit-log"]
        },
        {
          "route": { "default": true },
          "instances": [ ... ],
          "request": ["gwr-client-contract", "gwr-jwt", "gwr-contract-rate-limit", "gwr-oas-validation"],
          "response": ["audit-log"]
        }
      ],
      "contracts": [
        { "client": "sales/orders:orders-app", "clientId": "orders-app", "plan": "gold", "status": "active",
          "rateLimit": { "per": "1s", "requests": 250 }, "credential": { "path": "sales/orders/orders-app" },
          "expires": "2027-03-31" }
      ]
    }
  ]
}
```

With spec 009, `labels` also holds `gatewright.org/stage`. The path in the comment above an example resource is not part of its file, so the entry of `gwr-client-contract` is on line 10.

**Fields** (decided, Andreas, 2026-12-26):

- `from` is the start of the slice, `until` the next boundary; the last slice has no `until`.
- An API whose `environments` do not include the environment is missing (spec 009).
- An API after its sunset with `afterSunset: gone` has `gone: true`, empty `contracts` and in `routes` only the default route. The renderer answers all its requests with `410` and runs no policy; it reads the chain only to see whether `gwr-soap-fault` applies, so that the `410` has the right format (spec 003). For such an API no finding is reported that needs a route chain: no `RESOLVE_*`, also not at a binding, and none of `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_LEVEL`, `EXEMPTION_DIRECTION` and `EXEMPTION_UNUSED` for its exemptions. Its route chains are not counted in messages. The other rules still apply, and a binding that selects the API still matches it (`BINDING_NO_MATCH`).
- `id` is the id of the instance, see Ids.
- `capabilities` holds the effective capabilities of the instance (see Prohibitions); one that cannot be checked, because the configuration is unknown or its `when` has `DEF_WHEN`, is not listed. `provides` holds the facts that the instance provides: those of its definition if it runs in the request direction, otherwise none.
- Platform resources are named by their name, group resources as `<group-path>:<name>`, e.g. a group binding `sales:sales-networks`.
- `sources` lists the entries in the order of the cascade, the first entry first. `level` is `platform`, `environment`, `group`, `api` or `route`; a group's bindings have `group` with and without `environments`, and `resource` names the group. `resource` is the binding, the API for the levels `api` and `route`, and the exemption for a replacement, whose only source is the exemption with its level, `platform` or `group`. `file` and `line` say where the entry starts: the first key of the list item, or the key `replacement`; for a list that `group.<env>.yaml` replaces, in that file.
- `configSources` has the shape of `config`. For a map that is merged property by property it holds a map with the same keys; for every other value, and for an empty map, it holds the index in `sources` of the entry that set the final value, the API field, e.g. `"api.openapi"`, or `"default"` for a default of the `configSchema`. The configuration itself always counts as a map that is merged property by property: if it has no property, `configSources` is `{}`, also if an entry has `config: {}`. A list, a map with `x-merge: override` and a credential count as one value. In a `policy` instance, every value set by the named policy has index 0, the first entry.
- `apiFields` is added to an instance with a value from `x-from`: the field with the file and line of its value after merging, e.g. `{ "api.openapi": { "file": "groups/billing/group.yaml", "line": 17 } }` (spec 009).
- `placedBy` is added behind `phase` if a `place` set the phase of a direction in which the instance runs: the names of all bindings with a matching `place` that states the phase used, also if a `require` entry states the same. A replacement has it only for a direction in which a `place` counts for it (see Phases and order).
- `exemption` is added to an instance that replaced another one: `{ "name": "orders-webhook", "mode": "replace", "replaces": "gwr-client-contract", "expires": "2027-06-30" }`. `replaces` is the id of the replaced instance.
- `allowed` is added to an instance that a binding forbids and an exemption with `mode: allow` keeps, with one item per active exemption: `[{ "exemption": "invoices-incident-logging", "expires": "2027-01-22" }]`. It names every active exemption that lifts at least one prohibition of the instance, also if another binding still forbids it, and so does `; allowed by exemption <name>` in the text.
- `dropped` holds, for a route, the ids of the instances that are missing from the chain because its `drop` left out entries of the API, also if an exemption removed the entries of bindings for them. An id for which the API has no entry is not in it, and neither is one with `RESOLVE_DROP_REQUIRED`, because nothing was left out.
- `skipped` holds, for a route, the instances that exemptions with `mode: skip` removed, with one item per active exemption: `[{ "id": "gwr-client-contract", "exemption": "orders-legacy", "expires": "2027-03-31" }]`. An instance that entries of other levels keep in the chain is not listed, also if they have its id only because the entries of the binding are gone, and neither is one for which a `replace` inserted a replacement. An instance that is missing because an exemption removed the entries of bindings and the route's `drop` those of the API is in both `skipped` and `dropped`.

**Order** (decided, Andreas, 2026-12-26). Strings are compared byte by byte.

- APIs are sorted by group path, then by name, so `sales:z` comes before `sales/orders:a`; `contracts` in the same way by their client, which is split at its first `:`; one without `:` (`REF_FORM`, spec 001) counts as a group path with an empty name; `bindings`, `placedBy`, `allowed` and `skipped` in the order of the cascade, `skipped` by id first; `instances` and `dropped` by id; `capabilities` and `provides` by name, each once. `directions` and `phase` have `request` before `response`. `methods` of a route has the order of the resource. `request` and `response` hold the execution order.
- **Routes** are sorted by the length of `path`, longest first; for equal length by `path`; for the same path, routes with `methods` before one without, then by their methods, sorted and joined with `,`; routes that are still equal (`API_ROUTE_DUPLICATE`, spec 001) by their position in the list; the default route last. Which route a message names first follows the order of APIs and routes.

**Form of the JSON** (decided, Andreas, 2026-12-26).

- The keys of an object appear in the order of the example; `gone` stands after `api`, `placedBy` after `phase`, `apiFields`, `exemption` and `allowed` after `configSources`, `dropped` and `skipped` after `response`. The keys of maps whose keys are free (`labels`, `config`, `configSources`, `apiFields`, `rateLimit` and the maps inside them) are sorted.
- Always present, empty as `[]` or `{}`: `apis`, `labels`, `bindings`, `routes`, `contracts`, `instances`, `request`, `response`, `directions`, `phase`, `capabilities`, `provides` and `sources`.
- Present only if they apply: `until`, `gone`, `placedBy`, `apiFields`, `exemption`, `allowed`, `dropped`, `skipped`, `methods` and `default` of a route, and `version` and `expires`. Missing only if they are unknown: `config` and `configSources` (see What is left out), and `clientId`, `plan`, `rateLimit` and `credential` of a contract (see Contracts with findings). `gone` and `default` are never `false`, and nothing is `null` except a null inside `config` or `rateLimit`.
- An instant is written `2027-04-01T00:00:00Z` and a date as in the resource. A number that is an integer is written without a fraction and without an exponent (`1.0` as `1`, `1e3` as `1000`), any other number as a decimal fraction with all its digits, without an exponent and without zeros at the end (`1e-3` as `0.001`, `2.50` as `2.5`).
- The text is indented by two spaces with one member or item per line, `<`, `>` and `&` are not escaped, and it ends with a line feed, as in spec 001. The example shortens this layout.

**Credentials.** Values of properties marked `x-type: credential` appear only as their reference `{ "credential": "<path>" }` (S-06). Which properties count is decided as for messages (spec 001, Messages and secrets), so also those that only another version of the definition marks, and those in `rateLimit`. A value there that is not such a reference is printed as `"<credential>"`, in text and in JSON. Such a place has exactly one value in the output, also in `configSources`, where it is the index of the entry that last changed anything at or below it, so no key below it appears. If no entry changed anything there, but the value or one below it comes from a field of the API, this is shown at the place itself as for any other value, in `configSources`, in `apiFields` and in the text. If a version marks the whole configuration, `config` and `configSources` hold one value each, and the text names the property `config`; `config: {}` changes nothing there, and a configuration without any property is `{}` in both. This concerns the output only; the renderer reads the model unmasked (decided, Andreas, 2026-12-26).

**After an error.** All checks run on every route chain. An instance with an error stays in the chain with what the higher level has set, so that one mistake gives one finding; Merging configuration, Building instances and Prohibitions state what holds after each code. `gwr explain` prints this state together with the findings. `gwr render` never uses it, except to see whether an API that is `gone` has `gwr-soap-fault` (see Fields) (decided, Andreas, 2026-12-26).

## Command

```text
gwr explain <group-path>:<api> [<method> <path>] --env <env>[,<env>]...
            --platform <path>... [--source [<group-path>=]<path>]... [--context repository|platform] [-f <file> | -f -]...
            [--format text|json] [--now YYYY-MM-DD] [--slices]
gwr explain --binding <name> | --binding <group-path>:<name> [--env <env>[,<env>]...]
            --platform <path>... [--source [<group-path>=]<path>]... [--context repository|platform] [-f <file> | -f -]...
            [--format text|json]
```

The rules of this section are decided (Andreas, 2026-12-26) unless marked otherwise.

- With `<method> <path>`, `explain` shows the route chain that a request would use. Without them, it shows all route chains of the API.
- `explain` takes either an API or `--binding`. Both, or neither, is a usage error, and so are an empty `--binding` and `--now` or `--slices` with `--binding`, because which APIs a binding matches does not depend on the date. If `--binding` is given twice, the last value counts, as for the other options that take one value (spec 001).
- **Names.** An API is named `<group-path>:<api>` and a group binding `<group-path>:<name>`; a leading `/` is optional and does not appear in the output. `--binding <name>` without a group path always means a platform binding, also if a group has a binding of that name. A value that does not have one of these forms is a usage error. The form is only the `:`: a value is split at the first one, an empty part is a usage error, and the parts are compared with the names of the resources as written, so that an API with `LOAD_NAME` (spec 001) can be named. A `--binding` value without `:` is the name of a platform binding as written, also with a `/` in it.
- `--env` takes a comma-separated list and can be repeated, as in spec 001. For an API it is required; leaving it out is a usage error. With `--binding` it is optional, and the default is every environment, also one that the load stage leaves out although its name can be read. The output has one section per environment, sorted by name whatever the order given; an environment named twice appears once.
- `<method>` is one that `methods` of a route may list (spec 001, HTTP methods), and `<path>` starts with `/`; anything else is a usage error, and so is one of the two without the other or a further argument. A method that no route lists is allowed: the request then uses a route without `methods` or the default route.
- **Path.** `?` and everything behind it is ignored. The path is compared as written, so it must have the form in which the gateway compares paths after normalizing them (spec 003): a path that holds `%`, `#`, `;`, a backslash, `//` or a segment `.` or `..` is a usage error. A trailing `/` is allowed: `/invoices/` selects the route `/invoices`.
- `explain` knows only method and path. A CORS preflight, i.e. `OPTIONS` with the header `access-control-request-method`, uses the chain of the method it asks for if a policy with the filter `cors` applies to a route of the API (spec 003); `OPTIONS` in `explain` means a request without this header.
- `--binding` lists the APIs a binding matches per environment, with their number. This belongs in every pull request that changes a binding or a label.
- `explain` shows the slice that contains `--now` (default: today in UTC), and `changes` lists what changes at the later boundaries, as Text output states. `--slices` shows every slice of the environment from the reference date on instead. The slices, with `from` and `until`, are always those of the environment, also those in which the shown API does not change. An environment that the load stage leaves out has one slice, from the reference date on and without `until`, because nothing is resolved for it.
- `-f` shows the effect of resources that are not yet in the repository, e.g. a changed binding in an editor. They replace or extend the resources of the inputs as in spec 001, and `--context` works as there. `explain` has no scope: the arguments say what is shown, and `-f` does not limit the findings to the piped resources. `--group`, `--changed-files`, `--base` and `--strict` do not exist here, and `--format` takes only `text` and `json`.

**Exit codes:** 0 if no finding that `explain` lists is an error, 1 if one is, 2 for usage errors and an unknown API, binding or environment.

- **Unknown or left out.** An environment is unknown if no `Environment` among the inputs or `-f` has its name, a platform binding if no `PolicyBinding` there has it, and an API or a group binding if no `Group` there with the name of its group lists it. A name that only another resource mentions, such as an exemption, a contract, an override or a list `environments`, is unknown. One whose name can be read counts as known even if a finding of spec 001, or for a binding one on its selector, leaves it, its group or a group above it out: `explain` then shows no chains or matches for it, lists the findings, and the exit code is 1. A name that only a file left out by `LOAD_YAML` could state is unknown, as for `--group` in spec 001. In the text, the section of an API then holds only the line `not resolved, see findings` behind its first line, not indented; in the JSON, `apis` is `[]`.
- **Not in this environment.** An API that exists, but not in a chosen environment (spec 009), is no error: the section of this environment holds only the line `the API does not exist in this environment` behind its first line, not indented, and in the JSON `apis` is `[]`. This is decided first, also if a group above the API, an override or the environment is left out: `environments` stands in the entry of the API and no override changes it. Only if the `Group` of the API or the API itself is left out are its `environments` unknown (spec 001, Overrides), and the line is `not resolved, see findings`. The errors that `explain` lists are listed all the same and set the exit code.
- **Order of usage errors:** as in spec 001. In step 1, the arguments come where `validate` rejects a positional argument: their number, then the API, the method and the path; the options follow in the order given there, `--binding` and `--slices` after `--context`, and a missing `--env` counts at `--env`. An API next to `--binding`, and neither of the two, count with the number of the arguments; `--now` and `--slices` next to `--binding` count at their own place, `--now` whatever its value. In step 6, an unknown API or binding comes before an unknown environment.

### Findings in explain

`explain` runs the checks of `gwr validate` for the chosen environments and has no finding codes of its own. Code, position and message are those of `gwr validate` with the same `--env`; the number of affected routes in a message counts all routes, not only the shown ones. It lists:

- every finding of the table Resolution that occurs in a shown route chain, also if it points into an exemption, and every finding of the table Exemptions about an exemption for the shown API, whatever routes the exemption names, errors and warnings, also those of later slices with the suffix `from <date>`, with and without `--slices`;
- every error, but no warning, of spec 001 and of the rules for labels, selectors, bindings and definitions in anything that the result is resolved from, also if it leaves the resource out:
  - the `Group` of every group on the API's group path, its overrides for the environments shown and those for an environment that does not exist (`OVERRIDE_ENVIRONMENT`), because the misspelt name can mean a shown one. Its clients, its other APIs and the routes that are not shown do not count. An entry of its `policies`, `policyBindings` or `exemptions` counts only if one of the following points names it, for an entry of `policies` in `group.<env>.yaml` in a chain of this environment, and an entry of its `rulesets` never; a finding that leaves out one of these fields as a whole counts. A route of the API that a `SCHEMA` finding leaves out counts as shown, because the request might use it. Which routes are shown is decided for each list of routes on its own, because `group.<env>.yaml` can hold them in another order; if several of the environments shown use a list, a route that is shown in one of them counts; of a list that is not used, in an override that is not merged or in a `Group` that the load stage leaves out, every route counts as shown;
  - the contracts of the API and the clients they name, also an error that leaves out such a client together with more, i.e. its `Group`, the `spec` or `clients` that hold it, or the same in its override for an environment shown, and an `OVERRIDE_ENVIRONMENT` of this group;
  - the shown environments, the label definitions, the bindings whose selector matches the API and those that are left out as a whole and thus make a shown chain incomplete (see Incomplete chains), and the exemptions for the API;
  - the definitions and named policies that an entry of a shown chain names and, if the API has plans, the `gwr-rate-limit` definition with the highest version, because the rate limits of the contracts are computed with it (see Contracts per API). The entries of a chain are here all that apply to its route before exemptions and `drop` leave any out, and the replacements of the exemptions that cover the route, also of expired ones, so the list is the same for every slice and with and without `--slices`;
  - the definitions that an item of `oneOf`, `forbid.definitions` or `place` of a binding that matches the API names, in the version to which the reference resolves or, for a reference without a version, in every one, also if the load stage leaves it out, because an error there can take the requirement or the item out of the binding (see Rendering);
  - a file left out by `LOAD_YAML`, or a document whose `kind` or identity cannot be read, that could hold one of these.

What such a file or document could hold follows from its input (spec 001, Inputs): in a platform input and in an `-f` input every resource, in a source the resources of every group, and in a source bound to a group only those of this group and of the groups below it. What can be read of the `kind` and the identity of a document limits this further: one with `kind: Contract` and `api: sales:portal`, but without `client`, could hold only a contract of this API, a `GroupOverride` with `group: sales`, but without `environment`, only an override of this group, a `PolicyDefinition` without `version` only a version of the definition it names, and a `Ruleset`, a `Gateway` and a `GatewayOverride` none of these, because no route chain and no match of a binding depends on them. A copy that is left out next to one that is used (see What is left out) counts like that one: its errors, such as `LOAD_DUPLICATE`, are listed, although the result is resolved without it.

Three rules hold for all these points:

- **Environments.** A binding, a contract or an exemption counts only if it can apply in a shown environment: its `environments` are missing, cannot be read, or name a shown environment or one that does not exist. A binding that the load stage or a `SCHEMA` finding leaves out, or whose name cannot be read, counts whatever its `environments`: they count as unknown, so that it makes the chains of every environment incomplete (see Incomplete chains).
- **Exemptions.** An exemption counts only if it has no `rule`, belongs to the platform or to a group on the API's group path, and its `scope.api` is the API or, because of `SCHEMA`, `REF_FORM` or `EXEMPTION_WILDCARD`, names none.
- **Without chains.** In an environment in which the API is not resolved or does not exist, it has no route chain, so no binding, definition or named policy counts there; the other points apply as usual.

An error in another API, in a route that is not shown or in another group is not listed and does not change the exit code. A finding that involves two resources (spec 001, Findings that involve two resources), and `API_ROUTE_DUPLICATE` with the route it points to and the one it names, is listed if one of the two counts, with the position and message of `gwr validate`, also if it points to the other one. The findings of specs 003, 008 and 011 are left to `gwr validate`, except `API_ROUTE_PATH`, `RENDER_CREDENTIAL_TARGET` and the codes `DEF_*`, which are listed like the rules of spec 001 at the same place (decided, Andreas, 2026-12-27).

With `--binding`, `explain` lists the errors that can change which APIs match: `REF_NOT_FOUND` for a name in the `environments` of the binding, and `LOAD_*`, `SOURCE_*`, `SCHEMA`, `OVERRIDE_*`, `GROUP_MISSING`, `API_ENVIRONMENT`, `LABEL_*` and `SELECTOR_*` in the binding, in the label definitions, in the groups in the binding's reach, and in a file left out by `LOAD_YAML` or a document whose `kind` or identity cannot be read that could hold one of them, which follows from its input as for an API. An error that leaves out a chosen environment is listed as well. In a group and its overrides, a finding in a client, a plan, a route, a policy entry or an entry of `policies`, `policyBindings`, `exemptions` or `rulesets` does not count, because the APIs keep their labels and environments; in the binding itself every finding with one of these codes counts. For a group binding, an error in a group above its group, or in the override of such a group for a shown environment, counts only if it leaves the group of the binding unresolved. A binding that matches no API is no error.

The findings are part of the output, on standard output. In the text they follow the last section after an empty line, under the line `findings`, one line each in the form of spec 001 and not indented, sorted as there; without findings this part is missing. The chains are printed also with exit code 1, as far as they are resolved. With exit code 2 there is only the line on standard error (spec 001).

### Text output

One section per environment and, with `--slices`, per slice in ascending order, separated by an empty line. A section starts with the line `<group-path>:<api> in <env> from <date>`, where the date is the first day of the slice. Then follow, each part under a line with its name and its lines indented by two spaces:

- with `<method> <path>`: the chosen route chain and `changes`;
- without them: `labels`, `bindings`, `exemptions`, all route chains in the order of the resolved model, `contracts` and `changes`.

The examples leave out the options that name the inputs.

```text
$ gwr explain sales/orders:orders POST /webhooks/payment --env prod --now 2027-01-15
sales/orders:orders in prod from 2027-01-15
route POST /webhooks/payment
request
  auth        gwr-hmac-signature@1.0.0       ← exemption orders-webhook, replaces gwr-client-contract (until 2027-06-30)
  post-auth   gwr-contract-rate-limit@1.0.0  ← platform binding prod-baseline
  custom      gwr-ip-allow-list@1.2.0        ← group binding sales:sales-networks; allow narrowed from platform binding internal-networks
response
  pre-client  audit-log                      ← platform binding prod-baseline (gwr-message-logging@1.1.0)
changes
  2027-07-01  auth  gwr-client-contract@1.3.0 replaces gwr-hmac-signature@1.0.0  ← exemption orders-webhook expires
```

In this example `gwr-hmac-signature` identifies the payment provider as a registered client and declares `provides: [client-identity]`, so `gwr-contract-rate-limit` keeps working on the webhook route.

```text
$ gwr explain billing:invoices --env prod --now 2027-01-15
billing:invoices in prod from 2027-01-15
labels
  exposure                partner   Who can reach the API
  gatewright.org/api      invoices
  gatewright.org/group    billing
  gatewright.org/version  v1
bindings
  platform binding prod-baseline  Baseline for APIs reachable from outside
exemptions
  none
route POST /invoices
request
  auth        gwr-client-contract@1.3.0      ← platform binding prod-baseline
  auth        gwr-jwt@1.0.0                  ← api
  post-auth   gwr-contract-rate-limit@1.0.0  ← platform binding prod-baseline
  custom      gwr-oas-validation@1.1.0       ← api; spec from api.openapi (groups/billing/group.yaml:17)
  custom      gwr-rate-limit@1.0.0           ← route
response
  pre-client  audit-log                      ← platform binding prod-baseline (gwr-message-logging@1.1.0)
route default
...
contracts
  sales/orders:orders-app  gold  active  until 2027-03-31
changes
  2027-04-01  contract sales/orders:orders-app removed  ← contract expires
```

- **Layout.** Columns are separated by two spaces and as wide as their longest value in the part; `request` and `response` of a route share their column widths. The width of a value is its number of characters (Unicode code points), as for the columns of a finding (spec 001, Findings). A missing value leaves its column blank in this line, and a column without any value in the part is left out. A part without content holds the line `  none`, and so does `request` or `response` if no instance runs in this direction. The output is UTF-8 without colours and without spaces at the end of a line.
- **Notation of a route,** in the text output, in messages and in the route names of spec 003: the methods in the order of the resource, joined by `,`, then a space and the path, e.g. `POST /invoices` or `POST,PUT /orders`; only the path for a route without `methods`, e.g. `/health`; `default` for the default route. With the API in front it reads `billing:invoices POST /invoices`. The output names the route that was chosen, not the request: `POST /webhooks/payment/7` shows `route POST /webhooks/payment`.
- **Instances.** Each instance is one line per direction it runs in, in execution order: the phase, the instance and, behind `←`, where it comes from. An instance whose id is the name of its definition is written `<id>@<version>`; any other, i.e. one with an `id`, a named policy or one with a suffix such as `#2`, is written with its id, and the line ends with `(<definition>@<version>)`.
- **Where an instance comes from.** Behind `←` stand the entries it is built from, in the order of the cascade, joined by `, `: `platform binding <name>`, also for one with `environments`; `group binding <group-path>:<name>`; `api`; `route`. A replacement is written `exemption <name>, replaces <id> (until <date>)`. Wherever the text names an exemption, also in `skipped`, `allowed by`, the part `exemptions` and the cause of a change, `<name>` is its name as in the JSON: the name alone for one of the platform, `<group-path>:<name>` for one of a group, e.g. `exemption sales:webhook-networks`. For an exemption without `expires`, ` (until <date>)` and the value `until <date>` are missing everywhere.
- **Changed properties.** For every property that a lower level changed, sorted by path, `; <property> narrowed from <entry>` follows, or `; <property> changed from <entry>` with `x-merge: override`. `<entry>` is the entry that set the property first and is left out of the list in front of it. `<property>` is the path inside the `config`, its keys joined by `.`, e.g. `limits.burst`; paths are compared as a whole, byte by byte, here and for the values from `x-from`, and two properties with the same path, because a key holds a `.`, key by key. A place that counts as a credential (see Credentials) is one property: if a lower level changed or added anything at or below it, the text has once `; <property> changed from <entry>`, where `<entry>` is the first entry that set anything at or below it, and it names nothing below it. Example with five levels: `← group binding sales:limits, group binding sales/orders:limits, api, route; requests narrowed from platform binding limits`. Which entry set the final value of each property is in `configSources` of the JSON.
- For a value from `x-from`, `; <property> from <field> (<file>:<line>)` follows, for the phase of this line, `; placed by platform binding <name>` for each binding whose `place` set it, and for an active `allow`, `; allowed by exemption <name> (until <date>)`, one per exemption.
- **Left out on a route.** Behind the part `response` follow, not indented, one line `dropped <id> ← route` per id in `dropped` and one line `skipped <id> ← exemption <name> (until <date>)` per item of `skipped`.
- The text names properties, but shows no configuration values and no limits of contracts; they are in the JSON output.
- **Labels, bindings, exemptions.** `labels` has one line per effective label: key, value and the `description` of its `LabelDefinition`, if there is one. `bindings` has one line per matching binding, with its `reason`; this includes bindings that only forbid or move policies. `exemptions` has one line per exemption that is active and applies to a shown chain: its name, `until <date>` and its `reason`, sorted by the level of the exemption, the platform first and then the groups from the root down, and then by name. An exemption applies to a chain in this sense if it covers an entry of a binding that is removed there, also if another exemption covers the same entry or the entry is left out because of an error, as long as the name of its definition can be read from its `ref` or from that of its named policy, or if it lifts a prohibition of one of the instances in the chain; one without effect there, e.g. because of `EXEMPTION_DIRECTION` or `exemptible: false`, is not listed. A description or reason is printed on one line: every run of white space becomes one space, and any other control character U+FFFD. White space is every character with the Unicode property White_Space; at the start and at the end of the text it is dropped. In every other value of the text output, such as a plan, a path, a name or a property, a control character or a line separator is written as an escape such as `\n`, as in the text of findings (spec 001, Output), and the width of a column counts the escape. The JSON output does not contain them, because they stand in the resources.
- **`contracts`** has one line per contract: client, plan, status and, if it has `expires`, `until <date>`.
- **`changes`** ends every section, except with `--slices`. It compares each later slice with the one before it and has one line per instance or contract of the section that changes, and one for the sunset, sorted by date, then by route as in the section, then by direction and phase, within a phase the `removed` lines first and otherwise in execution order; within a date, contracts come last, in the order of the resolved model. A boundary that changes only the part `exemptions`, a `skipped` line or an `allowed by` gives no line. The lines about instances share their columns. A line about a contract or the sunset takes no part in them; its values are separated by two spaces.
  - An instance: the date, `route <route>` if the section shows more than one chain, the phase, the change and the cause. Instances are compared by id. An id that is in both slices is `<instance> changed` if it has other sources, another version, configuration, phase or direction. A new id is `<instance> replaces <instance>` if a replacement that stood for it is gone, naming the first one in execution order if there are several, and otherwise `<instance> added`. An id that is gone and not named behind `replaces` is `<instance> removed`, with the phase it had. An instance has one line, with its phase in the request direction, or in the response direction if it runs only there. It is written `<id>@<version>` or, if its id is not the name of its definition, `<id> (<definition>@<version>)`, e.g. `audit-log (gwr-message-logging@1.1.0) added`. Except for `removed`, the phase and the direction of the line and the version of its first instance are those after the change, and the line is sorted by them. The cause is `← exemption <name> expires`, or `← exemptions <name>, <name> expire` in the order of the cascade if several exemptions that end at this boundary applied to an instance of the line. For this, an exemption with `replace` also applied to the replacement that it inserted, but not to that of another exemption. If none of them applied to an instance of the line, which happens only after `RESOLVE_AMBIGUOUS`, the cause names those that end at this boundary and applied to its route chain.
  - A contract, if contracts are shown: `<date>  contract <client> removed  ← contract expires`.
  - The sunset of an API with `afterSunset: gone`: only the line `<date>  every request gets 410  ← sunset`. It stands in place of every other line of this date, also of a contract or an exemption that expires on the same day, and no later boundary gives a line, because no policy runs any more.
- **With `--slices`,** a section whose lines, except the first, are those of the slice before it holds only the line `unchanged` behind its first line, not indented.
- For an API with `gone: true`, the line `every request gets 410 since <date>`, not indented, with the first day after the sunset, stands in place of the route chains, `contracts` and `changes`. Without `<method> <path>`, the parts `labels`, `bindings` and `exemptions` stay in front of it, and `exemptions` holds `none`, because no chain is shown. The JSON shows the model as described above.

`--binding` prints a line that names the binding with its reason, then per environment the number of APIs and the APIs. Every chosen environment has its lines, with `0 APIs` where the binding does not apply or matches nothing; for one API the noun is in the singular, `prod: 1 API`. An API that does not exist or is not resolved in an environment (see APIs that are not resolved) is neither counted nor listed there. The first line ends behind the name, without the colon, if the reason holds nothing but white space or the binding is left out as a whole (see What is left out). For a binding that is left out, the line of every chosen environment is `<env>: not resolved, see findings` instead; in the JSON, it has `apis: []` and no `count`. The same holds for a chosen environment that the load stage leaves out, and in an environment in which the group of a group binding is not resolved because of an error in it or in a group above it:

```text
$ gwr explain --binding prod-baseline
platform binding prod-baseline: Baseline for APIs reachable from outside
prod: 2 APIs
  billing:invoices
  sales/orders:orders
test: 0 APIs
```

### JSON output

`gwr explain --format json` prints one object with two members, whatever the number of environments and slices:

```json
{
  "models": [ { "environment": "prod", "from": "2027-01-15T00:00:00Z", ... } ],
  "findings": []
}
```

- `models` holds one resolved model per environment and shown slice, sorted by environment and then by `from`. `apis` holds only the API that was asked for. With `<method> <path>`, `routes` holds only the chosen route chain; `labels`, `bindings` and `contracts` stay complete.
- `findings` holds the findings in the form of spec 001; it is `[]` when there are none.
- There is no counterpart to `changes`: `--slices` gives the later states.

With `--binding`:

```json
{
  "binding": "prod-baseline",
  "environments": [
    { "environment": "prod", "count": 2, "apis": ["billing:invoices", "sales/orders:orders"] },
    { "environment": "test", "count": 0, "apis": [] }
  ],
  "findings": []
}
```

## Integration with validate and render

`gwr validate` resolves every API in the context for every environment in `--env` (default: all) and reports the findings of this spec together with those of spec 001. Without an `Environment` that can be checked there is nothing to resolve: only the rules that run once or on `group.yaml` report findings.

With specs 003 and 011, `gwr validate` also reports findings of the renderer that need no rendered files, e.g. `RENDER_ORDER` and `GATEWAY_GROUP_NOT_LISTED`, and those about the gateways. The tables of findings in both specs name the commands; they are not part of this spec.

### When a rule runs

(decided, Andreas, 2026-12-26)

| Runs | Codes | Environments in the message |
| --- | --- | --- |
| once, on platform resources | `DEF_FACT_UNPROVIDED`, `DEF_MERGE`; on platform resources also `POLICY_NAME_RESERVED`, `LABEL_RESERVED` in a selector, `SELECTOR_SYNTAX`, `SELECTOR_VALUE`, `BINDING_EMPTY`, `BINDING_ONEOF_CATEGORY` and `BINDING_PHASE` | none |
| on `group.yaml` and once per environment | `LABEL_VALUE`, `LABEL_RESERVED`, `LABEL_MISSING`, `EXEMPTION_SCOPE`; in a group also `POLICY_NAME_RESERVED`, `SELECTOR_SYNTAX`, `SELECTOR_VALUE`, `BINDING_EMPTY` and `BINDING_ONEOF_CATEGORY` | only if the finding does not occur on `group.yaml` |
| per environment, by resolution | every `RESOLVE_*`, `RENDER_ORDER`, `RENDER_CONFLICT` and `RENDER_SERVICE_ADDRESS` (spec 003), `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_DIRECTION`, `EXEMPTION_ROUTE_NOT_FOUND`, `CONTRACT_OVERRIDE` for the effective rate limit, and `PLAN_RATE_LIMIT` and `CONTRACT_OVERRIDE` for the limits against the adapter (spec 001, Limits and the adapter) | always, also when these are all of them |
| once for all environments together | `BINDING_NO_MATCH`, `EXEMPTION_LEVEL`, `EXEMPTION_UNUSED` | none |

- An override can change the value of a label but neither add nor remove one, so `LABEL_MISSING` always occurs on `group.yaml` and has no suffix, while a value that `group.<env>.yaml` sets gives `LABEL_VALUE` there, with the environments.
- `BINDING_NO_MATCH`, `EXEMPTION_LEVEL` and `EXEMPTION_UNUSED` are judged over all environments that the resource applies to: those that its `environments` name, or all without a list. For the slices, see Exemptions. They are not reported, except for an unknown group path (see below), if one of them does not exist or is not checked, because `--env` or the load stage leaves it out or, for a resource without a list, because the name of an `Environment` cannot be read: `orders-webhook` matches nothing in `test`, but is used in `prod`. `EXEMPTION_LEVEL` and `EXEMPTION_UNUSED` are not reported either if there is no `Environment` among the inputs or if the API of the exemption is not resolved in one of these environments. For an `allow` they are also not reported if a prohibition of an instance of its `ref` in its scope cannot be checked there, because the configuration of the instance is unknown, the capability has `DEF_WHEN` or the item of `forbid` is left out (see What is left out). A route that a `SCHEMA` finding leaves out hides them as well if the exemption could cover it: for an item of `scope.routes` that equals no other route of the API, and for an `allow` without `scope.routes` (decided, Andreas, 2026-12-26).
- **`BINDING_NO_MATCH`** is one finding per binding, at the key `selector`. An API counts if it exists in one of the binding's environments and the selector matches its labels there; exemptions, `afterSunset: gone` and the question whether the binding changes a chain play no part. For a group binding only the APIs of the group's subtree count. The warning is not reported for a binding whose selector has a finding, if there is no `Environment` among the inputs, or if a group or an API in its reach cannot be resolved because of an error, because the binding might match there. With `environments: []` it matches nothing. A group path in the short form, `In` or `Under` that no loaded `Group` has is this warning as well, then at the expression, also if the other values match: `gatewright.org/group: Under [sales, biling]` would otherwise leave the APIs of `billing` unprotected without a finding. Whether a group exists depends on no environment, so this finding is reported also if one of the binding's environments does not exist or is not checked; the other conditions of this paragraph apply to it as well. A binding with this finding gets none at the key `selector`. For a `Ruleset`, spec 008 defines the warning.
- **An error in the binding's reach.** A group or an API cannot be resolved for the reasons that APIs that are not resolved lists, in an environment of the binding that is checked or on `group.yaml`. The group of a `GroupOverride` that has no `Group` counts as well, and so does a file left out by `LOAD_YAML`, or a document whose `kind` or identity cannot be read, that could hold a `Group` or a `GroupOverride` for a group in the reach or above it; what it could hold follows from its input (see Findings in explain). A `GroupOverride` whose group cannot be read, but whose environment can, counts only if the binding applies in this environment and it is checked; a group without a `Group` counts in every environment, because its `group.yaml` could hold APIs for all of them (decided, Andreas, 2026-12-26).

### What is left out

Entries with errors from spec 001, e.g. `REF_NOT_FOUND`, are left out of resolution, so the same problem is not reported twice. Only errors leave something out, warnings do not. In this spec, the load stage leaves a resource out only if it leaves out every document with its identity. A copy that is left out next to one that is used, such as a later one with `LOAD_DUPLICATE` (spec 001), has no effect: nothing becomes incomplete, unresolved or unchecked because of it (decided, Andreas, 2026-12-26).

- **Entries.** An entry is left out if its target or its form is unknown: if a `SCHEMA` finding leaves it out (spec 001, Follow-up findings), its reference has a `REF_*` finding or ends in an unknown target, it has `POLICY_ENTRY_FORM`, a `SCHEMA` finding lies in the `interface` of its definition outside the `configSchema`, or the named policy it uses is left out for one of these reasons.
- **Unknown configuration.** Every other entry stays. If an entry has an error in its `config` (`POLICY_CONFIG`, `POLICY_CREDENTIAL_LITERAL`, `POLICY_FILE_NOT_FOUND`, `FILE_LOCATION`), or its definition has `DEF_SCHEMA_INVALID` or `DEF_MERGE` or a `configSchema` that a `SCHEMA` finding leaves unknown, the instance keeps its version, directions, phases, facts and sources, but its configuration is not merged. `RESOLVE_LOCKED`, `RESOLVE_LOOSENED`, `RESOLVE_CONFIG`, `RESOLVE_CONFLICT` about values, and capabilities with `when` are not checked for it, and it has no `config` in the resolved model. Requirements, dependencies and `drop` are still judged.
- **Phases.** A `phase` with `BINDING_PHASE` or `POLICY_PHASE_OUTSIDE_BINDING` (spec 001) counts as not set, and a direction with `DEF_PHASE` (spec 001) has the phase `custom`. For a chain with such an instance, and for one with a `RESOLVE_CONFLICT` about phases, `RESOLVE_DEPENDENCY` is not reported. A capability whose `when` has `DEF_WHEN` (spec 001) is not checked against `forbid`.
- **Bindings.** A binding is left out as a whole if the load stage or a `SCHEMA` finding leaves it out or its selector has a finding. An item of `forbid` or `place` is left out alone if no definition that is known matches its reference, and a requirement by category as Requirements by category states. A `place` in a group binding is ignored. An unknown name in `environments` is passed over.
- **Exemptions and contracts:** see Exemptions and Contracts per API.
- After `RESOLVE_VERSION_CONFLICT`, `RESOLVE_CONFIG` is not reported for the instance, because the missing value may stand in the entry left out.

### Incomplete chains

A route chain is incomplete if something that could belong to it is left out (decided, Andreas, 2026-12-26):

- an entry of the API, of the route, or of a binding that matches, or an item of its `place`; an entry left out by `RESOLVE_VERSION_CONFLICT` does not count, because its instance is still there, and neither does a requirement by category (see Requirements by category);
- a binding that is left out as a whole, for every API in its reach, in its environments, or in all environments if these are unknown, as for a binding that the load stage or a `SCHEMA` finding leaves out; one with an unknown name in `environments`, for every API it matches in the environments it does not name;
- the `policyBindings`, `policies` or `exemptions` of a group that a `SCHEMA` finding leaves out, for every API in the subtree of the group;
- a file left out by `LOAD_YAML`, or a document whose `kind` or identity cannot be read, that could hold a `PolicyBinding`, whatever its `environments`, or a `Group` or `GroupOverride` for the group of the API or one above it; what it could hold follows from its input (see Findings in explain).

What is in an incomplete chain is checked as usual. Findings that say that something is missing are not reported for it, because the missing part may be the one left out: `RESOLVE_REQUIREMENT_UNMET`, `RESOLVE_DEPENDENCY`, `RESOLVE_CONTRACTS_UNENFORCED`, `RESOLVE_PLANS_UNENFORCED`, `RESOLVE_DROP_UNKNOWN`, `RESOLVE_CONFIG` for what is no violation if the configuration is checked without `required`, `dependentRequired` and `minProperties` (e.g. a missing property, or an `anyOf` that fails only because of `required`), `EXEMPTION_LEVEL` and `EXEMPTION_UNUSED`. They appear once the first problem is solved. `RESOLVE_FORBIDDEN` is reported also if an exemption that would allow the policy has no effect because of an error.

### APIs that are not resolved

(decided, Andreas, 2026-12-26)

- An API is not resolved in an environment if a group on its group path has no `Group` among the inputs (`GROUP_MISSING`), or one that the load stage leaves out, that states no identity or whose `spec` or `apis` a `SCHEMA` finding leaves out, or if a `SCHEMA` finding leaves out the API itself: the bindings and named policies above it are then not known. A route that a `SCHEMA` finding leaves out has no route chain; the others are resolved.
- **Overrides with errors.** A part of `group.<env>.yaml` that a `SCHEMA` finding leaves out counts as left out in this environment (spec 001, Follow-up findings): an API whose part is not merged is not resolved there, and a route or policy entry in a list of the override is left out like one in `group.yaml`. If the load stage leaves out an override whose group and environment can be read, or a `SCHEMA` finding leaves out its `spec`, no API of this group or of a group below it is resolved in this environment, because the groups below use its named policies as well. A value that `OVERRIDE_STRUCTURE` leaves out changes nothing else: the API is resolved with the rest of the override.
- There is no finding of its own for this. `gwr explain` for such an API prints the findings that cause it and ends with exit code 1.

### Reporting

(decided, Andreas, 2026-12-26)

- **One finding per cause.** A finding is reported once per code, place and cause, in however many route chains, slices and environments it occurs. The cause is what the message names besides the route: the binding with the item of `forbid`, the requirement, the missing fact, the property, the exemption or another entry. An entry that two bindings forbid thus gets two findings.
- **Suffixes.** Up to three suffixes follow the message, before its reasons, in this order: the route chains, ` from <date>`, and the environments, e.g. ` on 12 routes (first: billing:invoices POST /invoices) from 2027-07-01 (in prod)`. The suffix for the route chains reads ` on <api> <route>` for one route chain and ` on <n> routes (first: <api> <route>)` for several; the default route counts as a route. All `RESOLVE_*` findings have it. `<date>` has the form `YYYY-MM-DD` and is the first day of the earliest slice with the finding, per environment.
- **Equal findings.** Two findings are the same if code, file, line, column and message are equal without the suffixes for the route chains and the environments; the date counts. A finding that occurs in `test` today and in `prod` only from a later date is therefore two findings. For each environment only the earliest slice with the finding counts, also if other route chains have it in a later one. The first suffix counts every route chain once that has the finding in one of the environments the last suffix names, and names the first one in the order of the resolved model.
- **Places of a finding.** A finding of resolution has an ordered list of places: the entry or value at fault; the other entry, binding or exemption that the message names; and the key of the API in whose route chain it occurs. It belongs to the resources of all these places and is one finding: it points to the first place whose resource is in scope, whatever the order of the files, and is not reported if none is. If `--changed-files` selects units for different environments (spec 001, Environments per unit), a place counts as in scope only if its resource is selected for one of the environments in which the finding occurs, and the last suffix names only the environments for which one of its places is selected. Environments that have the finding first at different dates have two findings (see Equal findings), so the place is chosen for each of them on its own (decided, Andreas, 2026-12-26). At the key of the API it is one finding per API. At a place in a binding, the message names an affected API only in the suffix for the route chains, so the findings of several APIs with the same cause are one there. `EXEMPTION_ROUTE_NOT_FOUND` names the route of the item at both places, so it is one finding per item at the key of the API as well. A team that changes a label of its API thus sees a conflict between two platform bindings with `--group`, at its own API, and `gwr validate --group billing` does not pass while a `RESOLVE_*` error occurs in a chain of `billing`. An error of another rule that keeps these chains from being rendered, such as `SELECTOR_SYNTAX` in a platform binding or `REF_NOT_FOUND` in a group above, is reported only if its own resource is in scope (spec 001); a run without scope options reports it.
- **Expiring exemptions.** A finding with `from <date>` also belongs to every exemption that expires at the start of this slice and applied to the route chain before, in the same sense as in the part `exemptions` of `gwr explain`. If no other place is in scope, it points to the value of `expires` of the exemption, the first one in the order of the cascade if there are several. There, only the route chains to which the exemption applied count, each from the first slice in which this route chain has the finding, also if another route chain of the environment has it earlier; a route chain that has the finding in an earlier slice as well does not count. The same holds at the key of the API, while at a place in a binding, an exemption or an entry two findings with different messages are both reported. It is the same finding if it is about the same policy at the same first place, even if it names another further place there; `RESOLVE_REQUIREMENT_UNMET` is the same for one requirement and `RESOLVE_DEPENDENCY` for one policy and missing fact, wherever they point. A route chain that lacks a requirement in an earlier slice gets no second `RESOLVE_REQUIREMENT_UNMET` for it either, if only the place moves between the API and the route, also if the API is in `group.yaml` and the route in `group.<env>.yaml` (decided, Andreas, 2026-12-26). An exemption checked on its own with `-f` thus shows what fails after it expires.
- **Names in messages.** A message names paths only within the resource it points to and names every other resource by its name, e.g. `binding prod-baseline` or `sales:sales-networks`, never by a path in it, so that the masking of spec 001 (Messages and secrets) covers every path a message names. It names no value of a configuration. Path and methods of a route count as names.
- **Reasons.** A finding of this spec whose message names a binding or an exemption by its name ends with its `reason`, after the suffixes: `: <reason>`, e.g. `binding prod-baseline forbids the capability logs-headers on billing:invoices default (in prod): Baseline for APIs reachable from outside`. A message that names several ends with their reasons in the order of the names, separated by `; `. A reason equal to an earlier one appears once. Spaces, tabs and line breaks in a reason become single spaces, as in `gwr explain`. A binding or an exemption that the message names only by a path in it, at its own place, adds no reason, and neither does one without `reason`. The reasons are not part of the cause and do not decide whether two findings are equal, because a name has one reason. A team that a finding stops thus reads why the platform set the rule, without opening the binding (decided, Andreas, 2026-12-29).
- **Overrides.** Whether a finding of resolution occurs only after merging is decided as in spec 001 (Overrides): it does if resolving the same environment with every `group.yaml` as it is, without the overrides, does not give the same finding. If such a finding points to `group.yaml` and one of the values that take part comes from `group.<env>.yaml` of the same group, it points to that value, to the first one in sort order if there are several. The values that take part are the entry it points to with everything below it; the named policy that a `policy` entry uses; for `RESOLVE_LOCKED` and `RESOLVE_LOOSENED` the inherited value; the `policies` of the API and of the route for `RESOLVE_REQUIREMENT_UNMET`, `RESOLVE_DEPENDENCY`, `RESOLVE_CONTRACTS_UNENFORCED`, `RESOLVE_PLANS_UNENFORCED` and `RESOLVE_DROP_UNKNOWN`; the `routes` of the API for `EXEMPTION_ROUTE_NOT_FOUND`; and a label that the selector of a binding reads, if its expression would not match the value of `group.yaml`, for every binding that the finding names, for `RESOLVE_CONFIG` for every one that contributes an entry to the instance, and for a `RESOLVE_CONFLICT` between `intersect` values for every one whose list is combined. A place that a finding has for several APIs moves once: to the first value in sort order that takes part for one of them. A value in another group or on the platform never moves a finding. This applies to every place of a finding, before the first place in scope is chosen, and a moved place belongs to the `GroupOverride`. An override piped alone with `-f` thus shows the findings in which one of its values takes part, but not one that occurs because a label of it keeps a binding from matching (decided, Andreas, 2026-12-26).

### Scope and context

(decided, Andreas, 2026-12-26)

- The scope options work as in spec 001; a finding of resolution is in scope as Places of a finding states, all others with the resource they point to. The findings on labels and selectors belong to the group of the API or to the resource that holds the selector, not to the `LabelDefinition`: one piped with `-f` alone shows only its own findings.
- A change to a group's `group.yaml` puts its subgroups in scope (spec 001), because they inherit its bindings and named policies.
- **`-f`.** The effect of a piped binding, exemption or definition on the chains of other resources is reported at the piped resource if it is one of the places of the finding.
- **`--context platform`.** All rules of this spec run for the APIs of the loaded groups: their chains depend only on the platform, their own group and the groups above it, which must be among the inputs also for their bindings. `BINDING_NO_MATCH` is not run, and no `SCOPE_UNCHECKED` stands for it. An exemption whose `scope.api` is in a group that is not loaded has its `SCOPE_UNCHECKED` (spec 001) and gets none of `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_LEVEL`, `EXEMPTION_ROUTE_NOT_FOUND`, `EXEMPTION_DIRECTION` and `EXEMPTION_UNUSED`. `EXEMPTION_SCOPE` compares only group paths and is reported in any case.

### Rendering

`gwr render` resolves every slice of one environment from the reference date (`--now`) and refuses to render if any slice has errors (exit code 1). An error of resolution counts if it occurs in a route chain of an API that this run renders, in any slice, wherever the finding points and whatever the scope. An error that occurs only in chains of other APIs, for example in a group outside the bundle (spec 011), does not stop it, also if it points to a platform binding. Every other error that `gwr explain` lists for an API that this run renders, in this environment, counts in the same way (see Findings in explain), because the API would otherwise be rendered from incomplete or wrong input: for example one that makes a chain incomplete, leaves the API unresolved, takes a requirement by category or an item of `forbid` out of a binding that matches the API, or lies in the `config` of an entry, in an exemption or in an override of a group above the API. `gwr render` then writes nothing, ends with exit code 1 and reports the finding that causes this, also if that finding is out of scope. It never leaves out a single API because of an error. What else counts is defined in spec 003, Command (decided, Andreas, 2026-12-26).

## Validation rules

All rules follow spec 001: stable code, severity, file, line, column and message; all rules run; messages name fields by path, never by value, except the reasons of Reporting. A finding points to the value of the field at fault, to its key if the value is a map, and to the key of the map if something is missing (spec 001, Findings).

### Labels and selectors

| Code | Severity | Rule | Points to |
| --- | --- | --- | --- |
| `LABEL_VALUE` | error | an API label value not listed in `values` of the label's `LabelDefinition` | the value of the label |
| `LABEL_RESERVED` | error | a key with the prefix `gatewright.org/` in the `labels` of an API, or in a selector a key with the prefix that is no built-in label | the key |
| `LABEL_MISSING` | error | an API without a label marked `required`; one finding per missing label | the key `labels`, or the key of the API without one |
| `SELECTOR_SYNTAX` | error | an expression that is not a value, `In [...]`, `NotIn [...]`, `Exists`, `DoesNotExist` or `Under [...]`, or `Under` on another key than `gatewright.org/group` | the expression |
| `SELECTOR_VALUE` | error | a selector value not listed in `values` of the label's `LabelDefinition` | the expression |

- `SELECTOR_SYNTAX` and `SELECTOR_VALUE` are one finding per expression, whatever the number of its faults. `SELECTOR_VALUE` checks the values of the short form, of `In` and of `NotIn`, and not an expression with `SELECTOR_SYNTAX`. Messages name the field and the values that the `LabelDefinition` allows, never the value found (decided, Andreas, 2026-12-26).
- `LABEL_RESERVED` is one finding per key, also for a key that is no built-in label. `metadata.labels` take any key (spec 001). The name of a `LabelDefinition` with the prefix is `LOAD_NAME`, and a key that only `group.<env>.yaml` sets is `OVERRIDE_STRUCTURE` (both spec 001) (decided, Andreas, 2026-12-26).

### Bindings and definitions

| Code | Severity | Rule | Points to |
| --- | --- | --- | --- |
| `BINDING_EMPTY` | error | none of `require`, `forbid` and `place` | the key `spec` of a platform binding, the key of a group binding |
| `BINDING_PHASE` | error | `phase` in `require` or `place` names a phase that does not exist for a direction of the entry, or a direction that the definition does not have | the phase, or the key of the direction |
| `BINDING_ONEOF_CATEGORY` | error | a definition in `oneOf` has another category than `category` | the item of `oneOf` |
| `BINDING_NO_MATCH` | warning | the binding matches no API in any of its environments, or its selector names a group that does not exist; only with `--context repository` | the key `selector`, or the expression |
| `DEF_FACT_UNPROVIDED` | warning | a definition requires a fact that no definition in the platform provides | the item of `requires` |
| `DEF_MERGE` | error | `x-merge` on a type that does not support it, e.g. `min` on a string without `enum` or `x-type: duration`, `intersect` on a scalar; `x-merge` or `x-from` reached in a way that merging does not follow; subschemas that contradict each other for one property (see Where the keywords are found) | the value of the keyword |
| `POLICY_NAME_RESERVED` | error | the prefix `gwr-` in the name of a `PolicyDefinition` that is no standard policy, in the name of a `Policy` or in the `id` of an entry (see Reserved names) | the name, the key in `policies`, or the `id` |

### Resolution

The places are those of Reporting, in their order; the key of the API is the last place of every finding, except of the three warnings `RESOLVE_CONTRACTS_UNENFORCED`, `RESOLVE_PLANS_UNENFORCED` and `RESOLVE_ALLOW_EXPIRED`, which have only their first place.

| Code | Severity | Rule | First place | Second place |
| --- | --- | --- | --- | --- |
| `RESOLVE_AMBIGUOUS` | error | a `ref` entry without `id` could belong to two instances of its definition, or two instances of a route chain would have the same id | the `ref` of the later entry; for two equal ids the `id`, `ref` or `policy` that gives the later instance its id | the same value of the other entry |
| `RESOLVE_VERSION_CONFLICT` | error | entries of one instance resolve to different definitions or versions | the `ref` that differs from the first entry's | the `ref` of the first entry |
| `RESOLVE_LOCKED` | error | a lower level changes a property without `x-merge` | the value of the lower level | the inherited value |
| `RESOLVE_LOOSENED` | error | a lower level changes a property against the direction of its `x-merge` | the value of the lower level; for `intersect` the element | the inherited value |
| `RESOLVE_CONFLICT` | error | entries of the same level set different values for a locked or `override` property or `intersect` values without a common element, or platform bindings set different phases | the value or phase that differs from the first one | the first one |
| `RESOLVE_CONFIG` | error | the merged configuration of an instance violates `configSchema`, e.g. a `required` property is missing | see Violations | the `ref` or `policy` of the last entry of the instance |
| `RESOLVE_FORBIDDEN` | error | an instance added by an API, a route or an exemption is forbidden by a binding | the `ref` or `policy` of the entry that makes the instance forbidden | the item of `forbid` |
| `RESOLVE_REQUIRE_FORBID_CONFLICT` | error | an instance that a binding makes forbidden is forbidden by a binding | the `ref` or `policy` in `require` or the item of `forbid`, that of the later binding | the other one |
| `RESOLVE_REQUIREMENT_UNMET` | error | a route chain has no instance from `oneOf` of a category requirement | the key of the API, or the start of the route | `category` of the requirement |
| `RESOLVE_DEPENDENCY` | error | an instance requires a fact that no earlier instance provides | the `ref` or `policy` of the first entry of the instance | of an exemption that removed an instance providing the fact, the key `replacement`, or with `skip` the `ref` |
| `RESOLVE_CONTRACTS_UNENFORCED` | warning | an API with plans has a route chain without `client-identity` | the key `plans` | – |
| `RESOLVE_PLANS_UNENFORCED` | warning | an API with plans has a route chain that identifies the client, but no instance in it applies the limits of the plans | the key `plans` | – |
| `RESOLVE_ALLOW_EXPIRED` | warning | a forbidden instance was allowed by an exemption that has expired; its entries of the API and its routes are left out | as `RESOLVE_FORBIDDEN` | – |
| `RESOLVE_DROP_REQUIRED` | error | a route drops an instance that a binding still contributes to | the item of `drop` | the `ref` or `policy` of the first entry of a binding |
| `RESOLVE_DROP_UNKNOWN` | error | a route drops an id for which neither the API nor a binding has an entry | the item of `drop` | – |

### Exemptions

| Code | Severity | Rule | Points to |
| --- | --- | --- | --- |
| `EXEMPTION_NOT_EXEMPTIBLE` | error | the exemption matches a requirement or prohibition of a binding with `exemptible: false` | the `ref`; second place: `exemptible` of the binding |
| `EXEMPTION_LEVEL` | error | a group exemption for a policy that only bindings of other levels require or forbid | the `ref` |
| `EXEMPTION_SCOPE` | error | a group exemption names an API outside the group's subtree | the value of `scope.api` |
| `EXEMPTION_ROUTE_NOT_FOUND` | error | a route in `scope.routes` is not a declared route of the API | the `path` of the item; second place: the key of the API |
| `EXEMPTION_DIRECTION` | error | the replacement does not support every direction of the entries it replaces | `directions` of the replacement, or its `ref` or `policy` without them |
| `EXEMPTION_UNUSED` | warning | an active exemption matches no instance | the `ref` |

`EXEMPTION_NOT_EXEMPTIBLE` and `EXEMPTION_ROUTE_NOT_FOUND` also belong to the resource of their second place and point there if only that is in scope, as Places of a finding states: a team that renames a route sees the exemption it breaks. The other codes belong to the exemption only (decided, Andreas, 2026-12-26).

## Acceptance criteria

1. The example repository of spec 001, extended with the bindings `prod-baseline` and `internal-networks`, the group binding `sales-networks` in `sales`, the label `exposure` and the exemption `orders-webhook` from this spec, and with the contract of `orders-app` expiring on 2027-03-31, validates with `--now 2027-01-15` with exit code 0 and no findings. `internal-networks` selects `gatewright.org/group: Under [sales]` and `sales-networks` selects `{}`; the binding `client-contract`, which covers every environment in spec 001, has `environments: [test]` here, because `prod-baseline` requires `gwr-client-contract@1` in `prod` and `orders-webhook` exempts only from `prod-baseline`; `sales/orders:orders` has the label `exposure: partner` and the route `POST /webhooks/payment`; every definition and the named policy `audit-log` that these resources name are added in the versions that the examples show, also `debug-echo`, which only `forbid` names; `gwr-oas-validation` has the interface of spec 010, which runs only on the request. `gwr explain` with the same `--now` for every route of every API in `test` and `prod` matches stored golden files in text and JSON.
2. Every rule in this spec has at least one test repository that triggers exactly that finding, stored as a golden JSON file next to those of spec 001. `RESOLVE_ALLOW_EXPIRED` always comes with `EXEMPTION_EXPIRED` (spec 001); it has a case with both findings and one with `--group`, in which the exemption, a platform resource, is out of scope. The codes in the tables of specs 001, 002, 003, 005, 008 and 011 are together exactly the codes that `gwr` defines, and each code stands in one table only. Codes of a spec that is only partly implemented are listed by name in the test until the milestone that adds them (decided, Andreas, 2026-12-26).
3. A platform binding requires `gwr-ip-allow-list@1` with `allow: [10.0.0.0/8]` (`x-merge: intersect`, items `x-type: cidr`); a binding in `sales` sets `[10.20.0.0/16]`. For an API in `sales/orders`, the result is one instance with `[10.20.0.0/16]` whose `allow` comes from the `sales` binding. A route setting `[192.168.0.0/16]` produces `RESOLVE_LOOSENED` at the route's line, at the element.
4. `gwr-rate-limit` with `requests` (`x-merge: min`): platform 1000, binding in `sales` 500, binding in `sales/orders` 200, API 100, route 5 gives 5 on the route and 100 on the default route. A binding in `sales/orders` with 800 produces `RESOLVE_LOOSENED`. Changing the locked `per` produces `RESOLVE_LOCKED`.
5. Two platform bindings without `environments` require `gwr-rate-limit@1` with `requests` 100 and 50 and the same `per`: one instance with 50, no finding. With `per` 1s and 1m: one `RESOLVE_CONFLICT` at `per` of the binding that comes later by name, naming the other one.
6. The `prod` binding forbids `logs-body`. An API using `gwr-message-logging@1` with `includeBody: true` produces `RESOLVE_FORBIDDEN` for `prod` and no finding for `test`; with `includeBody: false`, no finding.
7. A platform binding requires `gwr-message-logging@1` with `includeBody: true`, and `prod-baseline` forbids `logs-body`: one `RESOLVE_REQUIRE_FORBID_CONFLICT` naming the other binding, exit code 1. The same holds for a binding in `sales` that forbids a capability of a policy a platform binding requires. If the binding requires the policy without `includeBody` and an API sets it, the finding is `RESOLVE_FORBIDDEN` at the API's entry.
8. `exposure: NotIn [internal]` matches an API without the label and an API with `partner`, but not one with `internal`. `exposure: In [external]` does not match an API without the label. `team: payments` matches exactly like `team: In [payments]`. `gatewright.org/group: Under [sales]` matches APIs in `sales` and `sales/orders`, not in `salesforce`.
9. An API label `cost-center: c42` without a `LabelDefinition` produces no finding and can be selected. With a `LabelDefinition` for `data-class` listing `confidential`, an API label `data-class: confidental` produces `LABEL_VALUE`, and a binding selector `data-class: confidental` produces `SELECTOR_VALUE`.
10. A binding in `sales` with `selector: {}` applies to the APIs of `sales` and `sales/orders`, not to those of `billing`.
11. An API in `sales/orders` with `policy: audit-log` uses the named policy of `sales/orders` if it exists, otherwise that of `sales`, otherwise that of the platform.
12. A team adds `gwr-jwt@1` with `defaultPhase: { request: auth }`: the instance is in phase `auth`, after the `auth` instances of platform bindings. A `phase` in a group binding produces `POLICY_PHASE_OUTSIDE_BINDING` (spec 001).
13. Two instances in phase `custom` with both directions, one from a platform binding and one from the API, run platform first on the request and API first on the response.
14. With the exemption `orders-webhook`, the route chain of `POST /webhooks/payment` in `prod` has `gwr-hmac-signature` at the position of `gwr-client-contract`; the default route still has `gwr-client-contract`. With `--now 2027-07-01`, the route has `gwr-client-contract` again, `validate` reports only the warnings `EXEMPTION_EXPIRED` and, for the contract that expired on 2027-03-31, `CONTRACT_EXPIRED` (spec 001) and exits with code 0.
15. An exemption from a binding with `exemptible: false` produces `EXEMPTION_NOT_EXEMPTIBLE`. An exemption in `sales/orders` from a policy that only a binding in `sales` requires produces `EXEMPTION_LEVEL`. An exemption in `sales` for `billing:invoices` produces `EXEMPTION_SCOPE`.
16. A platform binding requires `gwr-header-mutation@1` that removes `x-internal`. An API entry `gwr-header-mutation@1` with `id: add-team-headers` gives two instances in the request phase `pre-upstream`, the platform's first. The same entry without `id` and with a different value for a locked property produces `RESOLVE_LOCKED`.
17. With the binding `sales-jwt-late`, `gwr-jwt` of an API in `sales/orders` is in phase `post-auth`, of an API in `billing` in `auth`, and APIs under `sales` without `gwr-jwt` get none. A second platform binding that places `gwr-jwt` in `pre-auth` for the same API produces `RESOLVE_CONFLICT`; `place` in a group binding produces `POLICY_PHASE_OUTSIDE_BINDING` (spec 001).
18. In a test repository of its own, with the exemption `invoices-incident-logging`, `gwr-message-logging` with `includeBody: true` on `billing:invoices` produces no `RESOLVE_*` finding in `prod`; within 30 days of its expiry the exemption itself gives `EXEMPTION_EXPIRING` (spec 001). With `--now 2027-01-23`, the instance is missing from the chain, `validate` reports `RESOLVE_ALLOW_EXPIRED` and `EXEMPTION_EXPIRED` as warnings and exits with code 0. Against a binding with `exemptible: false`, the exemption produces `EXEMPTION_NOT_EXEMPTIBLE` and the entry `RESOLVE_FORBIDDEN`.
19. `gwr-contract-rate-limit` requires `client-identity`; replacing `gwr-client-contract` with a replacement that does not provide it produces `RESOLVE_DEPENDENCY` on that route.
20. A binding in `sales` forbids a capability of a policy that a platform binding requires, and a platform exemption skips that policy for the API: `validate` reports `RESOLVE_REQUIRE_FORBID_CONFLICT` with the suffix "from" and the day after the exemption's `expires`. Piping only the exemption with `-f` reports it at `expires` of the exemption.
21. A contract with plan `gold` (`requests: 100`, `200` in `group.prod.yaml`) and `overrides: { requests: 250 }` resolves to 250 in `prod`; with `suspended: true` its status is `suspended`; after `expires` and in an environment it does not list, it is absent.
22. `gwr explain --binding prod-baseline --env prod` lists every matching API and their number.
23. Resolving the same input with the same `--now` twice gives byte-identical `gwr explain --format json --slices` output.
24. Resolution performs no network access and works without Git, as in spec 001.
25. `gwr validate` on the benchmark repository of spec 001, extended with 3 environments, groups three levels deep, 10 platform bindings, 20 group bindings, 5 exemptions and 50 contracts with different expiry dates, still completes in under 2 seconds.
26. With the repository of criterion 1 and `--now 2027-01-15`, `prod` has the three slices of the example in "Time slices", with boundaries `2027-04-01T00:00:00Z` and `2027-07-01T00:00:00Z`. With `--now 2027-04-01`, there are two slices and the contract of `orders-app` is in neither. A second contract expiring on 2027-03-31 adds no boundary. An API with `sunset: 2027-05-31` and `afterSunset: gone` adds the boundary `2027-06-01T00:00:00Z`; from there on it has `gone: true` and no contracts.
27. An exemption expiring on 2027-06-30 skips a required policy whose configuration the API does not complete: with `--now 2027-01-15`, `validate` reports `RESOLVE_CONFIG` with the suffix "from 2027-07-01" and exits with code 1.
28. An API in `sales/orders` with `gwr-jwt@1` and a route `GET /health` with `drop: [gwr-jwt]`: that route has no `gwr-jwt`; every other route and the default route keep it. `drop: [gwr-client-contract]` where `prod-baseline` requires it produces `RESOLVE_DROP_REQUIRED` for `prod` and `RESOLVE_DROP_UNKNOWN` for an environment in which no binding requires it; `drop: [waf]` without such an API entry produces `RESOLVE_DROP_UNKNOWN`. With a platform requirement `{ category: authentication, oneOf: [gwr-jwt@1] }`, `drop: [gwr-jwt]` produces `RESOLVE_REQUIREMENT_UNMET` on that route. With an exemption that skips `gwr-client-contract` on this route in `prod`, `drop: [gwr-client-contract]` produces neither `RESOLVE_DROP_REQUIRED` nor `RESOLVE_DROP_UNKNOWN` for `prod`, in any slice.
29. A definition `geo-block` with `requires: [geo-country]` runs before `geo-lookup` with `provides: [geo-country]` in a route chain: `RESOLVE_DEPENDENCY`; after it, no finding. A definition with `requires: [geo-countyr]` produces `DEF_FACT_UNPROVIDED`.
30. A definition `gwr-geo-block`, a platform `Policy` named `gwr-audit`, one with this key in `group.yaml` and an entry with `id: gwr-headers` each produce `POLICY_NAME_RESERVED` at the name. The definitions `gwr-jwt` and `geo-block` produce no finding, and neither does a definition `strict-oas-validation` with the service of `gwr-oas-validation`.
31. For `gwr-ip-allow-list@1`, the values `10.0.0.0/99`, `foo`, `10.1.2.3/8` and `10.1.2.3` in `allow` produce one `POLICY_CONFIG` each, at the value, and `2001:db8::/32` produces none. With `per` marked `x-type: duration`, `per: five minutes` produces `POLICY_CONFIG` in an entry and `PLAN_RATE_LIMIT` in a plan; as the `default` of the definition it produces `DEF_SCHEMA_INVALID`.
32. An `x-merge: min` that a property gets through `$ref` or `allOf` works like one written at the property. Below `anyOf` it produces `DEF_MERGE`, and so do `x-merge: min` and `x-merge: max` for the same property in two branches of `allOf`.
33. Two platform bindings that conflict only for an API of `billing` because of its label: `gwr validate --group billing` reports one `RESOLVE_CONFLICT` at the key of the API, naming both bindings, and exits with code 1; without a scope option it points to the later binding (decided, Andreas, 2026-12-26).
34. A platform binding with `exposure: NotIn [internal` produces `SELECTOR_SYNTAX`. An API in its reach that loosens a value of another binding still gets `RESOLVE_LOOSENED`, but no `RESOLVE_REQUIREMENT_UNMET`, and `gwr explain` for it lists the `SELECTOR_SYNTAX` and exits with code 1 (decided, Andreas, 2026-12-26).
35. Three platform bindings forbid the same entry of `billing:invoices`. One has a `reason` that spans lines and has tabs, and one a reason of only spaces. Each `RESOLVE_FORBIDDEN` ends with the reason of its own binding, with single spaces; that of the binding with only spaces ends without one. A `RESOLVE_REQUIRE_FORBID_CONFLICT` at the item of `forbid` ends with the reason of the binding that requires the policy (decided, Andreas, 2026-12-29).
36. An API with plans and `gwr-client-contract`, but without `gwr-contract-rate-limit`, produces one `RESOLVE_PLANS_UNENFORCED` at its `plans`. A copy of `gwr-contract-rate-limit` under another name produces none, and neither does a custom policy with `provides: [plan-limits]` or a route with `drop: [gwr-contract-rate-limit]`. Without `gwr-client-contract` as well, the API gets only `RESOLVE_CONTRACTS_UNENFORCED`.
37. A group binding requires `gwr-cors@1` with `allowCredentials: false`. An API that adds `gwr-cors@1` with an `id` and `allowCredentials: true` gets `RENDER_CONFLICT` (spec 003) from `gwr validate`, and `gwr render` writes nothing. The same holds if the API uses a named policy with this definition instead, and for an API outside the binding whose list names `gwr-cors@1` twice. The same entry without `id` produces `RESOLVE_LOOSENED` (proposal).

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | the standard policies in the examples get the prefix `gwr-`; `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION` and `CONTRACT_OVERRIDE` look for the definition `gwr-rate-limit` instead of `rate-limit`, and so do the descriptions in `group.json` and `contract.json` | adopted |
| 001 | the `id` of a policy entry has the name pattern; another value is `SCHEMA` | adopted |
| 001 | `CONTRACT_OVERRIDE` also checks the effective rate limit of a contract, also of an expired one, against the full `configSchema`, once per environment in which the contract applies, at the key `overrides` | adopted |
| 001 | `environments: []` in a contract, a binding and an exemption is none | adopted |
| 001 | Overrides: the suffix for the route chains comes before `from <date>`, and neither it nor the environments count when two findings are compared | adopted |
| 001 | `--changed-files`: the row for a `PolicyDefinition` also selects a platform `Policy` that references the name and a platform `PolicyBinding` or `Exemption` that references it, itself or through a platform `Policy`, as if they were listed, and a group that references it in one of its `policyBindings` with its subgroups, because their APIs inherit the binding | adopted |
| 001 | Output: a `PolicyBinding` and an `Exemption` with `ref` are checked for each merged environment that their `environments` name, or for every merged one without a list, and a platform `Policy` and a `PolicyDefinition` for every merged one, instead of for no environment, because findings of resolution can point to them | adopted |
| 001 | the example repository and the test repositories whose APIs have plans or contracts get the definition `gwr-client-contract` with `provides: [client-identity]` and the platform binding `client-contract` with `selector: {}` and without `environments` that requires it, because `RESOLVE_CONTRACTS_UNENFORCED` would otherwise be reported there; acceptance criterion 1 names both | adopted |
| 001 | the example repository also gets the definition `gwr-contract-rate-limit`, which its binding `client-contract` requires, because `RESOLVE_PLANS_UNENFORCED` would otherwise be reported there; acceptance criterion 1 names it. In the other test repositories whose expected output would change, the policy that provides `client-identity` provides `plan-limits` too | adopted |
| 003 | Contracts: `gwr validate` reports a route whose plans no policy applies, instead of nothing | adopted |
| 001 | Expiry and validation date: an expired contract is left out of resolution and rendering; an expired exemption exempts nothing, but resolution still reads it for the entries that an expired `allow` permitted, for `drop` and for the ids of replacements | adopted |
| 001 | Policy entries, Directions: an empty `directions` of a named policy counts as not set, so the target of a `policy` entry that uses it is the directions of the definition | adopted |
| 001 | Messages and secrets: a value below a property marked `x-type: credential` never appears in a finding or another message; the resolved model that `gwr explain` prints shows a reference `{ credential: <path> }` as it is and any other value there as `<credential>` | adopted |
| 003 | Command: an error of resolution stops `render` only if it occurs in a route chain of an API that this run renders (see Rendering), also without `--bundle`; so far every error of this spec stops it | adopted, with a wider rule |
| 003 | the bucket of a plan uses the plan's `rateLimit` with the same defaults as the contracts in the resolved model; the order of routes is that of the resolved model | adopted in spec 003 |
| 003 | a route chain holds at most one instance with the filter `cors`; a second one is `RENDER_CONFLICT`, and `RENDER_ORDER` reports only a filter that runs in one direction | adopted in spec 003 |
| 005 | `BUNDLE_SCHEDULE` no longer rejects an entry with neither `files` nor `remove`, because a boundary of the environment may change nothing on one gateway | adopted |
| 008 | the tasks for `gatewright.org/version` and for the sunset as a boundary with `gone` are done with this spec | adopted |
| 008 | a `Ruleset` whose selector names a group that does not exist gets the same warning as a binding (`RULESET_NO_MATCH`) | adopted in spec 008 |
| 009 | `gatewright.org/stage` becomes a built-in label that selectors may use; the golden files of `gwr explain` get it | adopted in spec 009 |
| 011 | `--bundle`: errors of resolution, and every other error that `gwr explain` lists for an API in the bundle, stop the run also if the finding points to a resource or a file outside the bundle, e.g. to a group above the API, to the client of a contract or to a file that `LOAD_YAML` leaves out; only other errors of a group outside the bundle do not stop it | adopted, see spec 003, Command |

## Open questions

- **One instance of a custom policy.** Should a `PolicyDefinition` be able to state that a route chain holds at most one instance of it? The built-in filters have this rule where they need it (see A second instance of a definition). A custom policy that sets one thing for the whole route cannot state it.
