# 002 Policy Resolution

Status: draft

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
| Entry | one item of a `policies` list, of `require`, or the content of a `Policy` (spec 001, "Policy entries") |
| Instance | one policy in a resolved chain: one definition version with merged configuration, directions, phases and sources |
| Route chain | the instances that apply to one route of an API, ordered per direction |
| Declared route | an item of `apis.<name>.routes` |
| Default route | all requests of an API that match no declared route |
| Level | where an entry comes from, see Cascade |

## Overview

Resolution is a pure function. Its input is the platform, the groups on the group path of each API merged for one environment, the contracts and a reference date; its output is one resolved model per time slice, and findings. It needs no network, no Git and no secret store, and the same input always gives byte-identical output.

For each environment and each API:

1. **Labels:** compute the API's labels.
2. **Bindings:** select the platform bindings and the bindings of every group on the API's group path that match.
3. **Instances:** for each route chain, collect the entries of all levels and merge them into instances.
4. **Exemptions:** skip or replace instances.
5. **Capabilities:** evaluate them on the merged configuration.
6. **Checks:** prohibitions, requirements by category, dependencies, completeness of the configuration.
7. **Order:** sort the instances per direction by phase and level.
8. **Contracts:** list the contracts that grant access.
9. **Time slices:** repeat for every later expiry date of a contract or exemption (see Time slices).

## Labels and selectors

### Labels

Decided: labels are free, as in Kubernetes. A team can set any label on its API, and selectors match any label without prior definition.

```yaml
apis:
  invoices:
    labels: { exposure: partner, data-class: confidential, team: payments }
```

- Keys and values follow the name pattern of spec 001 (lowercase letters, digits and `-`).
- **Built-in labels:** every API has `gatewright.org/group` with the path of its owning group, `gatewright.org/api` with its name and `gatewright.org/version` with its version, e.g. `v2` for `invoices-v2` and `v1` for a name without suffix (spec 008). An API with an OpenAPI or WSDL document also has `gatewright.org/stage` with `development` or `stable`, from the version of the document in this environment (spec 009). Teams cannot set keys with the prefix `gatewright.org/`.
- `metadata.labels` of any kind stay informational and are never used by selectors.
- An API's labels in an environment are its labels after merging `group.<env>.yaml`, plus the built-in labels. Labels are not inherited from groups; the group is selected with `gatewright.org/group`.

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
| `description` | yes | shown in `gwr explain` and in editor hints |
| `values` | no | list of unique allowed values; without it, any value is allowed |
| `required` | no | default `false`; `true` means every API must set the label |

`metadata.name` is the label key. Selectors on a defined label may only use its allowed values, so a typo in a binding is found as well.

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
- `Under [sales]` matches `sales` and `sales/orders`, but not `salesforce`. A leading `/` is optional, as in the CLI.
- The expression is a string. In a YAML flow mapping, an expression with brackets must be quoted: `{ exposure: "NotIn [internal]" }`.
- **Fail closed:** a binding that adds protection selects with `NotIn`, so an API without the label gets the stricter policies. Labels that bindings rely on should have a `LabelDefinition` with `required: true`. A gateway that selects APIs with the same form does the opposite and selects narrowly with `In`, so an unlabeled API is never exposed by accident.

## Policy resources

`Policy`, `PolicyBinding` and `Exemption` have the same `spec` as a platform file and as an entry in `group.yaml` (under `policies`, `policyBindings` and `exemptions`), except where noted.

### Reserved names

Decided (Andreas, 2026-12-23; concept, "Names of Policies"): the prefix `gwr-` belongs to the policies that Gatewright ships, such as `gwr-jwt`. The check is a proposal:

- A `PolicyDefinition` whose name starts with `gwr-` must be a standard policy. `gwr` contains the list of their names, not the definitions, which come from the configuration repository (concept, open decision 12). Any other name with the prefix is `POLICY_NAME_RESERVED`. The message names the version of `gwr`, because an older `gwr` does not know a policy that a newer catalog brings.
- A `Policy`, on the platform or in a group, and the `id` of an entry never start with `gwr-`. The id of an instance is the name of its definition, the name of its named policy or the entry's `id` (see Resolved model), so `gwr-jwt` in a log line, in `drop` or in the output of `gwr explain` always means the standard policy.
- A name stays on the list when a later release no longer ships the policy.
- `gwr` compares names only. An own definition may use the image or the service of a standard policy, e.g. to offer other defaults.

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
| `environments` | no | default: all environments |
| `selector` | yes | `{}` selects all APIs; in a group binding, all APIs of the group's subtree |
| `require` | no | entries of the form `ref` or `policy` insert an instance; `{ category, oneOf }` asserts one |
| `require[].phase` | no | only in platform bindings; a phase name, or a map per direction like `defaultPhase` |
| `forbid.capabilities` | no | capability names |
| `forbid.definitions` | no | `name` (any version) or `name@major` |
| `place` | no | only in platform bindings; items `{ ref, phase }` that move every instance of the definition `ref` (`name` or `name@major`) to `phase` without inserting it |
| `exemptible` | no | default `true`; `false` rejects every exemption from this binding |
| `reason` | yes | shown in findings and in `gwr explain` |

- A binding needs at least one of `require`, `forbid` and `place`.
- A group binding applies to the APIs of its group and of all groups below it. It cannot set `phase` and has no `place`.
- `place` lets the platform give a group or a set of APIs another phase for a policy than the definition's default, permanently and without forcing the policy on anyone. Teams still cannot choose phases themselves.
- A phase given as a string must exist in every direction of the instance. Only `custom` exists in both directions; a policy with both directions and a platform phase needs the map form, e.g. `{ request: pre-upstream, response: pre-client }`.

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
| `scope.routes` | no | items `{ path, methods? }`, each equal to a declared route of the API |
| `environments` | no | default: all environments |
| `mode` | with `ref` | `skip` or `replace` for a requirement, `allow` for a prohibition |
| `replacement` | with `replace` | an entry of the form `ref` or `policy` |
| `reason` | yes | shown in findings and in `gwr explain` |
| `ticket` | no | free text |
| `expires` | yes | at most 180 days after the validation date (spec 001) |

`scope.api` and `scope.client` are the only places besides contracts where the cross-group form `<group-path>:<name>` is allowed:

- **Platform exemption:** always `<group-path>:<api>`, because platform resources belong to no group.
- **Group exemption:** `<api>` for an API of the group itself, `<group-path>:<api>` with the full path for an API in a group below it. An API outside the group's subtree is `EXEMPTION_SCOPE`.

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
- A lower level may only tighten what higher levels set. Prohibitions apply to all levels.
- Within a level, entries are ordered by resource name (platform bindings by `metadata.name`, group bindings by their key in `group.yaml`), then by their position in the list.
- A `policy:` entry has the level of the place where it is referenced, not of the place where the named policy is defined.

## Building instances

Each API has one route chain per declared route and one for the default route. For each route chain:

1. **Collect** the entries that apply: the `ref` and `policy` entries in `require` of every matching binding, the API's `policies`, and, for a declared route, the route's `policies`. A declared route leaves out the API's entries for the instances in its `drop` list (see below). The default route has no route entries.
2. **Group** entries into instances:
   - `ref` entries without `id` and with the same definition name form one instance, across all levels.
   - `ref` entries with the same `id` form one instance, across all levels. An `id` gives a policy its own instance next to the one of the same definition without `id`: a team can add its own `gwr-header-mutation` next to the one the platform requires, instead of tightening it. Entries with one `id` must reference the same definition.
   - `policy` entries with the same policy name, resolved to the same named policy, form one instance. A named policy cannot be tightened by lower levels; listing it again changes nothing but its directions.
   - A definition can thus appear in several instances, e.g. a required `policy: audit-log` and the owning team's own `ref: gwr-message-logging@1`.
   - If the same definition appears twice as `ref` without `id` in one list (`POLICY_DUPLICATE_IN_CHAIN`, spec 001), both become separate instances, and a `ref` entry without `id` of a lower level for that definition is `RESOLVE_AMBIGUOUS`.
3. **Version:** all entries of one instance must resolve to the same definition and version (`RESOLVE_VERSION_CONFLICT`). `@1` resolves to the highest version 1.x, as in spec 001.
4. **Configuration:** merged from the highest level down, see Merging Configuration.
5. **Directions:** the union of the directions of all entries; an entry without `directions` has all directions of the definition. A lower level can add a direction to an instance but never remove one.
6. **Phase per direction:** the phase set by platform bindings, through `phase` in a `require` entry or through a matching `place`; otherwise the definition's `defaultPhase`; otherwise `custom`. Entries in groups never set a phase: a policy a team adds goes to the default phase of its definition, which the platform maintains. Platform bindings that set different phases for one instance are `RESOLVE_CONFLICT`.
7. **Sources:** every contributing entry is recorded with its level, resource, file and line.

Decided: both are possible. Listing a required policy again without `id` in a group binding, an API or a route creates no second instance: a `ref` entry tightens the required instance, a `policy` entry changes nothing. With an `id`, the entry adds an instance of its own, which runs in addition to the required one and can never weaken it.

```yaml
apis:
  orders:
    policies:
      - ref: gwr-rate-limit@1
        config: { requests: 100 }          # tightens the required 1000 per second
      - ref: gwr-header-mutation@1
        id: add-team-headers               # own instance next to the platform's
        config: { add: { x-team: orders } }
```

Route chains do not inherit from each other. The chain of `/invoices/export` consists of the API's entries and its own, not those of the route `/invoices`.

**Dropping a policy on a route** (decided). A declared route can leave out a policy that its own API sets, e.g. `gwr-jwt` on a public health check:

```yaml
apis:
  orders:
    policies:
      - ref: gwr-jwt@1
        config: { issuer: https://login.example.com }
    routes:
      - path: /health
        methods: [GET]
        drop: [gwr-jwt]
```

- `drop` lists instance ids as in the resolved model: the definition name, the entry's `id` or the policy name. The route chain ignores the API's entries for these instances.
- Only the API's own entries can be dropped. If an entry of a binding remains for the instance after exemptions, the instance stays and the finding is `RESOLVE_DROP_REQUIRED`; leaving out a required policy needs an `Exemption`.
- An id that matches no instance with an entry of the API is `RESOLVE_DROP_UNKNOWN`.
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
| `intersect` | array | set a subset of the inherited value | the intersection, which must not be empty |

- **Ordered types:** numbers; durations, i.e. strings with `x-type: duration`, by length of time; strings with `enum`, by their position in the enum (the first is the lowest); booleans, `false` before `true`.
- **Example for an enum:** `mode: { enum: [report, reject], x-merge: max }` lets lower levels change `report` to `reject`, never back; a platform binding can thus require `reject` in prod (decided, concept, open decision 7).
- **Subsets:** array elements are compared by equality. For items with `x-type: cidr`, an element is in the inherited value if it lies inside one of its networks, e.g. `10.20.0.0/16` inside `10.0.0.0/8`.
- **Objects** without `x-merge` are merged property by property. On an object, only `override` is allowed; it replaces the whole object.
- **Unset values:** a property no higher level set may be set by the first level that sets it; levels below follow the rules above.
- **Values from the API:** a property with `x-from: api.openapi` or `x-from: api.wsdl` that no level sets takes the value of this API field (spec 008). A platform binding can thus require `gwr-oas-validation` for many APIs, and each one uses its own document. An API without the field leaves the property unset.
- **Completeness:** spec 001 checks each entry's `config` against `configSchema` without `required`, so a lower level can name only the property it tightens. After merging, the instance's configuration must satisfy the full schema, including `required` (`RESOLVE_CONFIG`). Defaults of the schema are applied after merging and before this check, so a `required` property with a default is never missing. A path that a `default` of the schema holds under `x-type: file` is relative to the file of the definition (spec 001, Files).
- **Provenance:** for every property, the resolved model records the level and the entry that set the final value, or the API field for `x-from`.

### Durations and networks

Proposal. Spec 001 accepts `x-type: duration` and `x-type: cidr` without checking a value against them. With this spec they restrict a value like `pattern` does. Like `pattern` they apply only to strings, so a definition puts `type: string` next to them.

- **`duration`:** `<integer>(ms|s|m|h)`, digits only, e.g. `5s`, and not longer than Go's `time.Duration` can hold. `0s` is allowed.
- **`cidr`:** `<address>/<length>` with an IPv4 or IPv6 address without a zone, whose bits behind the length are all zero: `10.0.0.0/8`, but neither `10.1.2.3/8` nor `10.1.2.3`. A single address is `10.1.2.3/32`. Envoy sets the bits behind the length to zero without a message (documented in the source, `cidr_range.cc` in v1.40.2), so a wrong length would otherwise allow a larger network than the address suggests.

A value of another form violates the `configSchema`. It is reported at the value with the code of its place: `POLICY_CONFIG` in a policy entry, `PLAN_RATE_LIMIT` in a plan, `CONTRACT_OVERRIDE` in a contract, and `DEF_SCHEMA_INVALID` for a `default`, `const` or item of `enum` or `examples` in the definition itself.

### Where the keywords are found

Proposal. A `configSchema` may use references and combinations such as `allOf` (spec 001). How a property is merged must be certain before its value is known. Merging therefore reads `x-merge`, `x-type: duration`, `x-type: cidr`, `x-from`, `type`, `enum` and `default` of a property only from the subschemas that apply to it whatever the configuration contains: those reached from the root through `properties`, `additionalProperties`, `$ref` and `allOf`, and for the elements of an array also through `items`.

- An `x-merge` or `x-from` that is reached in any other way, e.g. below `anyOf`, `if`, `patternProperties` or `$dynamicRef`, is `DEF_MERGE` at the keyword, so that it is never ignored silently. The same applies to both below `items`, because an array is merged as a whole, and to `x-from` below `additionalProperties`, because no property is named there. This holds even if the same subschema is also reached in an allowed way; the keyword then belongs next to the `$ref`.
- If several of these subschemas apply to one property and state the same keyword, they must state the same value; otherwise it is `DEF_MERGE` at the later one in the file.
- A property for which no `x-merge` is found is locked.
- Checking a value against the schema is not affected: there every keyword applies where draft 2020-12 applies it, also `duration` and `cidr` below `anyOf`. Credentials are found as spec 001 defines.

### Violations

Changing a locked value is `RESOLVE_LOCKED`; a value against the direction of `min`, `max` or `intersect` is `RESOLVE_LOOSENED`; different values for a locked or `override` property on the same level are `RESOLVE_CONFLICT`.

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

- **Within a phase, request:** sorted by the level, resource name and list position of the instance's highest-level entry. Platform policies thus come before group policies, outer groups before inner ones, and the owning team's list order is the execution order.
- **Within a phase, response:** the reverse of the same key. Envoy invokes decoder filters in the configured order and encoder filters in reverse order (documented, [HTTP filters](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/http/http_filters#filter-ordering)). With the reverse order, platform policies stay outermost on both sides, and an instance whose request and response positions agree can be rendered as one filter. Whether an instance needs two filters is decided in spec 003.
- A replacement takes the position of the instance it replaces.

## Prohibitions

- A binding's `forbid` applies to every route chain of every API it matches, in its environments, and to instances of all levels, including instances inserted by other bindings.
- An instance is forbidden if its definition is listed in `forbid.definitions`, or if one of its effective capabilities is listed in `forbid.capabilities`.
- **Effective capabilities:** the definition's capabilities, where an item with `when: config.<property>` counts only if the property is `true` in the merged configuration (its schema default if unset, otherwise `false`), and an item with `directions` counts only if the instance runs in one of them.
- **Findings:** if the instance's highest-level entry is in an API or a route, the finding is `RESOLVE_FORBIDDEN` at that entry. If a binding inserted it, it is `RESOLVE_REQUIRE_FORBID_CONFLICT` at both bindings, whichever levels they are on, e.g. a group binding that forbids what a platform binding requires. The renderer never resolves a conflict.
- Lower levels cannot lift a prohibition. Only an exemption with `mode: allow` from the level that issued it can, for a limited time; see Exemptions.

Example: the binding `prod-baseline` forbids `logs-body` in `prod`. An API using `gwr-message-logging@1` with `includeBody: true` gets `RESOLVE_FORBIDDEN` for `prod` only; in `test` it is allowed. With `includeBody: false` it is allowed in both.

## Requirements by category

A `require` entry `{ category, oneOf }` inserts nothing. It asserts that every route chain of every API the binding matches contains an instance whose definition is listed in `oneOf`, in any direction. Otherwise the finding is `RESOLVE_REQUIREMENT_UNMET`. Every definition in `oneOf` must have the given category (`BINDING_ONEOF_CATEGORY`).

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

- **Facts are free names** with the name pattern, like labels (decided). `gwr` checks only the order and needs no knowledge of what a fact means. A typo does not pass unnoticed: a `requires` that no earlier instance satisfies is `RESOLVE_DEPENDENCY`, and a fact that no definition provides is `DEF_FACT_UNPROVIDED`.
- Only the platform team defines facts, because a `PolicyDefinition` is accepted only from a platform input (spec 001). Example: a custom Wasm policy `geo-lookup` with `provides: [geo-country]` and a policy `geo-block` with `requires: [geo-country]` that reads its result.
- The standard policies document their facts in the table above: `client-identity` in the MVP, `jwt-claims` in V1 with A-06, so that a check of scopes or claims cannot run before the token is validated (decided).
- An instance that requires a fact needs an instance that provides it at an earlier position of the request chain. An instance in the response direction may rely on any instance of the request chain. Otherwise the finding is `RESOLVE_DEPENDENCY`.
- This enforces the rule from the concept that the plan-based rate limit runs after `gwr-client-contract`, so nobody can use up another client's quota.
- An API with plans or with contracts active in the environment, where a route chain has no instance providing `client-identity`, gets the warning `RESOLVE_CONTRACTS_UNENFORCED`: its contracts would grant nothing and its plans would limit nothing. Routes where an active exemption removed the providing instance are not reported; the exemption documents the reason.

## Exemptions

An exemption is active in an environment at an instant if the environment is listed (or `environments` is omitted) and its expiry instant (see Time slices) is later. An active exemption applies to an instance in a route chain of an API when:

- the API is `scope.api`;
- the route is listed in `scope.routes`, or `scope.routes` is empty (all route chains of the API, including the default route);
- the instance's definition name is `ref`;
- for `skip` and `replace`, the instance has an entry from a binding of the exemption's level; for `allow`, a binding of the exemption's level forbids the instance. A platform exemption covers platform bindings (levels platform and environment), a group exemption the bindings of its own group; with `binding`, only that binding.

Approval follows the level of the rule: an exemption from a platform rule is a platform resource, accepted only from a platform input (spec 001), whose paths `CODEOWNERS` assigns to the platform team, so the platform team must approve every exemption from its requirements and prohibitions.

Effect:

- **`skip`** removes the entries of the covered bindings from the instance. Entries of other levels for the same definition remain and form the instance as if the binding did not require it; an exemption removes a rule, not the owning team's own choice. Without remaining entries, the instance is removed.
- **`replace`** does the same and inserts the replacement as a new instance at the position of the removed one. It must support every direction of the removed instance (`EXEMPTION_DIRECTION`). It satisfies every `oneOf` requirement that the removed instance satisfied, as long as the requirement comes from the exemption's level or a lower one, so a group exemption never satisfies a requirement of the platform or of a group above it.
- The replacement is checked like every instance: prohibitions, dependencies and configuration apply.
- **`allow`** lifts the prohibitions of the covered bindings for the instance in the scope. Prohibitions of other bindings still apply. Example: during an incident, `invoices-incident-logging` allows `gwr-message-logging` with `includeBody: true` for `billing:invoices` in `prod` for one month, although `prod-baseline` forbids `logs-body`.
- **After an `allow` expires,** the instance it allowed is left out of the chain in every slice from the expiry instant on. If that already holds at the validation date, `validate` reports the warning `RESOLVE_ALLOW_EXPIRED` instead of `RESOLVE_FORBIDDEN`. The prohibition thus applies again without a pull request failing; the team then removes the entry.

Findings:

- An exemption that matches an instance of a binding with `exemptible: false`, as a requirement or as a prohibition, is `EXEMPTION_NOT_EXEMPTIBLE`.
- An exemption in a group whose `ref` is required or forbidden for the API only by bindings of other levels is `EXEMPTION_LEVEL`; it belongs with the platform or the group that issued the rule.
- A group exemption whose `scope.api` lies outside the group's subtree is `EXEMPTION_SCOPE`.
- A route in `scope.routes` that is not a declared route of the API, with the same path and the same methods, is `EXEMPTION_ROUTE_NOT_FOUND`.
- An active exemption that matches no instance in any of its environments is the warning `EXEMPTION_UNUSED`.

## Route selection

`gwr explain` selects the route chain for a method and a path the same way the renderer routes requests (spec 003):

- A declared route matches if the path equals its `path` or starts with its `path` followed by `/`, ignoring the query string, and, if it has `methods`, the method is listed. The path `/` matches every path. This is the behavior of Envoy's `path_separated_prefix` (documented, [route_components.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/route/v3/route_components.proto)), so `/api/dev` does not match `/api/developer`.
- Of several matching routes, the one with the longest path wins; for equal paths, a route with `methods` wins over one without.
- A request that matches no declared route uses the default route.

## Contracts per API

For each API and environment, the resolved model lists the contracts of the owning group that grant access to it:

- contracts whose `environments` include the environment or are omitted, and that have not expired at the slice's start (see Time slices);
- with status `active`, or `suspended` if `suspended: true` (the gateway answers `403 contract_suspended`);
- with the effective rate limit: the plan's `rateLimit` after merging `group.<env>.yaml`, where each key in the contract's `overrides` replaces the plan's value;
- with the client's effective `clientId` and its credential reference: the path, which is the client's `credential.path` or otherwise `<group-path>/<client>`, both relative to the environment's `pathPrefix` (specs 004 and 005), and the optional `credential.version`, after merging `group.<env>.yaml`. With a version, the agent reads exactly that version and rotation goes through a commit; without one, it refreshes the latest value (decided, spec 004). Never a value.

Expired contracts and contracts for other environments are left out.

## Time slices

Contracts and exemptions expire on a date. So that an expiry takes effect on the gateway on time, even if no pipeline runs that day, resolution computes a sequence of time slices instead of a single state, and the gateway switches between them by itself (decided). Revoking a contract, i.e. deleting its file, needs no slice: the contract is missing from the next bundle.

- **Expiry instant:** `expires: <date>` holds through the end of that day in UTC. The expiry instant is the following midnight UTC: `expires: 2027-03-31` ends at `2027-04-01T00:00:00Z`, which is 01:00 in Berlin in winter and 02:00 in summer.
- **Reference date:** today in UTC, or `--now`, as the validation date in spec 001. Resolution at a date uses midnight UTC of that date; since every expiry instant is a midnight, the state holds for the whole day.
- **Boundaries:** the distinct expiry instants after the reference date of all contracts and exemptions that apply in the environment, and the sunset of every API with `afterSunset: gone` (spec 008), sorted ascending. Several on the same day form one boundary. Exemptions from rules (`rule`) have no effect on the gateway and form no boundary.
- **Sunset:** `sunset: <date>` holds through the end of that day in UTC, like `expires`. In the slices from the following midnight on, an API with `afterSunset: gone` has `gone: true` in the resolved model, no contracts, and only the chain of its default route (see Resolved model).
- **Slices:** slice 0 is the resolved model at the reference date. Slice *n* is the resolved model at boundary *n*. Each slice is complete and independent of the others. Contracts and exemptions that expired before the reference date are in no slice.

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
- **Same revision, same bundle:** the pipeline templates (G-11) pass the commit date of the revision as `--now` to `gwr render`. The same revision then always renders the same bundle, and an immutable tag never has to point to different content (spec 005, `PUSH_TAG_CONFLICT`).
- No daily pipeline run is needed. A failed pipeline delays changes, never an expiry. The agent depends on the node's clock; Kubernetes nodes are normally synchronized via NTP (assessed).

### Validation of all slices

`gwr validate` resolves every slice from the validation date on, so every future state is checked today. A finding that occurs only in a later slice is reported with the suffix "from <date>", the first day of the earliest slice in which it occurs, e.g. `RESOLVE_CONFIG ... from 2027-07-01`. Every exemption has an expiry date (spec 001), so the last slice is the state without exemptions. This keeps the rule from spec 001 that time passing never turns a passing repository into a failing one: a state that would fail later already fails when it is written.

Findings about an expiry itself are not reported for later slices: there an expired contract is simply missing and an instance of an expired `allow` is simply left out. `EXEMPTION_UNUSED` is evaluated only at the validation date.

## Resolved model

The resolved model is the output of resolution and the main input of the renderer. `gwr explain --format json` prints it for the selected APIs.

It holds what resolution computes and does not repeat what already stands in a resource. The renderer (spec 003) therefore also reads the merged API entry, e.g. `host`, `upstream` and `lifecycle`, and the `implementation` of each instance's `PolicyDefinition`.

The example shows `billing:invoices` of spec 001 with the binding `prod-baseline`. Of the instances only the first one is printed here.

```json
{
  "environment": "prod",
  "from": "2027-01-15T00:00:00Z",
  "until": "2027-04-01T00:00:00Z",
  "apis": [
    {
      "api": "billing:invoices",
      "labels": { "exposure": "partner", "gatewright.org/api": "invoices", "gatewright.org/group": "billing",
                  "gatewright.org/stage": "stable", "gatewright.org/version": "v1" },
      "bindings": ["prod-baseline"],
      "routes": [
        {
          "route": { "path": "/invoices", "methods": ["POST"] },
          "instances": [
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
                  "file": "platform/policy-bindings/prod-baseline.yaml", "line": 12 }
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
          "rateLimit": { "requests": 250, "per": "1s" }, "credential": { "path": "sales/orders/orders-app", "version": 8 },
          "expires": "2027-03-31" }
      ]
    }
  ]
}
```

- `from` is the start of the slice, `until` the next boundary; the last slice has no `until`.
- An API whose `environments` do not include the environment is missing (spec 009).
- A route that drops policies has `dropped` with their ids.
- An API after its sunset with `afterSunset: gone` has `gone: true`, empty `contracts` and in `routes` only the default route. The renderer answers all its requests with `410` and runs no policy; it reads the chain only to see whether `gwr-soap-fault` applies, so that the `410` has the right format (spec 003). Resolution reports no findings for such an API (proposal).
- `id` is the entry's `id` if set, otherwise the definition name for `ref` instances and the policy name for `policy` instances; a second instance of the same definition without `id` in one list gets the suffix `#2`.
- Platform resources are named by their name, group resources as `<group-path>:<name>`, e.g. a group binding `sales:sales-networks`.
- `configSources` maps each property to the index of the entry in `sources` that set its final value, or to the API field, e.g. `"api.openapi"`.
- `exemption` is added to an instance that replaced another one, with the exemption's name, mode, replaced instance and expiry date.
- APIs are sorted by group path and name, routes from most to least specific with the default route last, instances in `instances` by id; `request` and `response` hold the execution order.
- Values of properties marked `x-type: credential` appear only as their reference `{ "credential": "<path>" }` (S-06).

## Command

```text
gwr explain <group-path>:<api> [<method> <path>] --env <env>[,<env>]...
            --platform <path>... [--source [<group-path>=]<path>]... [--context repository|platform] [-f <file> | -f -]...
            [--format text|json] [--now YYYY-MM-DD] [--slices]
gwr explain --binding <name> | --binding <group-path>:<name> [--env <env>[,<env>]...]
            --platform <path>... [--source [<group-path>=]<path>]... [--format text|json]
```

- With `<method> <path>`, `explain` shows the route chain that a request would use. Without them, it shows all route chains of the API.
- `--env` takes a comma-separated list and can be repeated, as in spec 001; the output has one section per environment.
- `--binding` lists the APIs a binding matches per environment, with their number. This belongs in every pull request that changes a binding or a label.
- `explain` shows the slice that contains `--now` (default: today in UTC). The text output ends with `changes`: the later boundaries that change the shown chains or contracts, with their date and cause. `--slices` shows every slice from `--now` on.
- Instances that a route drops are listed after the chain as `dropped <id> ← route`.
- `-f` shows the effect of resources that are not yet in the repository, e.g. a changed binding in an editor; scope and context work as in spec 001.
- Exit codes: 0 if the shown chains resolve without errors, 1 if they have errors (the output then lists the findings), 2 for usage errors and an unknown API, binding or environment.

```text
$ gwr explain sales/orders:orders POST /webhooks/payment --env prod
route POST /webhooks/payment
request
  auth       gwr-hmac-signature@1.0.0       ← exemption orders-webhook, replaces gwr-client-contract (until 2027-06-30)
  post-auth  gwr-contract-rate-limit@1.0.0  ← platform binding prod-baseline
  custom     gwr-ip-allow-list@1.2.0        ← group binding sales:sales-networks; allow narrowed from platform binding internal-networks
response
  pre-client audit-log                      ← platform binding prod-baseline (gwr-message-logging@1.1.0)
changes
  2027-07-01 auth  gwr-client-contract@1.3.0 replaces gwr-hmac-signature@1.0.0  ← exemption orders-webhook expires
```

In this example `gwr-hmac-signature` identifies the payment provider as a registered client and declares `provides: [client-identity]`, so `gwr-contract-rate-limit` keeps working on the webhook route.

## Integration with validate and render

- `gwr validate` resolves every API in the context for every environment in `--env` (default: all) and reports the findings of this spec together with those of spec 001. A finding is reported when the resource it points to is in scope; a finding that involves two resources is reported when one of them is in scope.
- A change to a group's `group.yaml` puts its subgroups in scope (spec 001), because they inherit its bindings and named policies.
- Entries with errors from spec 001, e.g. `REF_NOT_FOUND`, are left out of resolution, so the same problem is not reported twice. An API whose `group.yaml`, or the `group.yaml` of a group above it, cannot be decoded is skipped.
- A finding that occurs in many route chains is reported once per code and location. Its message names the number of affected route chains and the first one, e.g. `on 12 routes (first: billing:invoices POST /invoices)`; the environments follow at the end, as in spec 001 (` (in prod)`).
- `gwr validate` also reports findings of the renderer that need no rendered files, e.g. `RENDER_ORDER` and `GATEWAY_GROUP_NOT_LISTED` (spec 003), and those about the gateways (spec 011). The tables of findings in both specs name the commands.
- `gwr render` resolves every slice of one environment from the reference date (`--now`) and refuses to render if any slice has errors (exit code 1).

## Validation rules

All rules follow spec 001: stable code, severity, file, line, column and message; all rules run; messages name fields by path, never by value.

### Labels and selectors

| Code | Severity | Rule |
| --- | --- | --- |
| `LABEL_VALUE` | error | an API label value not listed in `values` of the label's `LabelDefinition` |
| `LABEL_RESERVED` | error | a key with the prefix `gatewright.org/` set in a resource |
| `LABEL_MISSING` | error | an API without a label marked `required`, checked per environment after merging |
| `SELECTOR_SYNTAX` | error | an expression that is not a value, `In [...]`, `NotIn [...]`, `Exists`, `DoesNotExist` or `Under [...]`, or `Under` on another key than `gatewright.org/group` |
| `SELECTOR_VALUE` | error | a selector value not listed in `values` of the label's `LabelDefinition` |

### Bindings and definitions

| Code | Severity | Rule |
| --- | --- | --- |
| `BINDING_EMPTY` | error | none of `require`, `forbid` and `place` |
| `BINDING_PHASE` | error | `phase` in `require` or `place` names a phase that does not exist in a direction of the instance |
| `BINDING_ONEOF_CATEGORY` | error | a definition in `oneOf` has another category than `category` |
| `BINDING_NO_MATCH` | warning | the binding matches no API in any of its environments; only with `--context repository` |
| `DEF_FACT_UNPROVIDED` | warning | a definition requires a fact that no definition in the platform provides |
| `DEF_MERGE` | error | `x-merge` on a type that does not support it, e.g. `min` on a string without `enum` or `x-type: duration`, `intersect` on a scalar; `x-merge` or `x-from` where merging does not find it; subschemas that contradict each other for one property (see Where the keywords are found) |
| `POLICY_NAME_RESERVED` | error | the prefix `gwr-` in the name of a `PolicyDefinition` that is no standard policy, in the name of a `Policy` or in the `id` of an entry (see Reserved names) |

### Resolution

| Code | Severity | Rule |
| --- | --- | --- |
| `RESOLVE_AMBIGUOUS` | error | a `ref` entry without `id` of a lower level matches two instances of the same definition |
| `RESOLVE_VERSION_CONFLICT` | error | entries of one instance resolve to different definitions or versions |
| `RESOLVE_LOCKED` | error | a lower level changes a property without `x-merge` |
| `RESOLVE_LOOSENED` | error | a lower level changes a property against the direction of its `x-merge` |
| `RESOLVE_CONFLICT` | error | entries of the same level set different values for a locked or `override` property, or platform bindings set different phases |
| `RESOLVE_CONFIG` | error | the merged configuration of an instance violates `configSchema`, e.g. a `required` property is missing |
| `RESOLVE_FORBIDDEN` | error | an instance added by an API or route is forbidden by a binding |
| `RESOLVE_REQUIRE_FORBID_CONFLICT` | error | an instance inserted by a binding is forbidden by a binding |
| `RESOLVE_REQUIREMENT_UNMET` | error | a route chain has no instance from `oneOf` of a category requirement |
| `RESOLVE_DEPENDENCY` | error | an instance requires a fact that no earlier instance provides |
| `RESOLVE_CONTRACTS_UNENFORCED` | warning | an API with plans or active contracts has a route chain without `client-identity` |
| `RESOLVE_ALLOW_EXPIRED` | warning | a forbidden instance was allowed by an exemption that has expired; it is left out |
| `RESOLVE_DROP_REQUIRED` | error | a route drops an instance that a binding still contributes to |
| `RESOLVE_DROP_UNKNOWN` | error | a route drops an id that matches no instance with an entry of the API |

### Exemptions

| Code | Severity | Rule |
| --- | --- | --- |
| `EXEMPTION_NOT_EXEMPTIBLE` | error | the exemption matches a requirement or prohibition of a binding with `exemptible: false` |
| `EXEMPTION_LEVEL` | error | a group exemption for a policy that only bindings of other levels require or forbid |
| `EXEMPTION_SCOPE` | error | a group exemption names an API outside the group's subtree |
| `EXEMPTION_ROUTE_NOT_FOUND` | error | a route in `scope.routes` is not a declared route of the API |
| `EXEMPTION_DIRECTION` | error | the replacement does not support every direction of the replaced instance |
| `EXEMPTION_UNUSED` | warning | an active exemption matches no instance |

## Acceptance criteria

1. The example repository of spec 001, extended with the bindings `prod-baseline` and `internal-networks`, the group binding `sales-networks` in `sales`, the label `exposure` and the exemption `orders-webhook` from this spec, and with the contract of `orders-app` expiring on 2027-03-31, validates with exit code 0. `gwr explain` for every route of every API in `test` and `prod` matches stored golden files in text and JSON.
2. Every rule in this spec has at least one test repository that triggers exactly that finding, stored as a golden JSON file.
3. A platform binding requires `gwr-ip-allow-list@1` with `allow: [10.0.0.0/8]` (`x-merge: intersect`, items `x-type: cidr`); a binding in `sales` sets `[10.20.0.0/16]`. For an API in `sales/orders`, the result is one instance with `[10.20.0.0/16]` whose `allow` comes from the `sales` binding. A route setting `[192.168.0.0/16]` produces `RESOLVE_LOOSENED` at the route's line.
4. `gwr-rate-limit` with `requests` (`x-merge: min`): platform 1000, binding in `sales` 500, binding in `sales/orders` 200, API 100, route 5 gives 5 on the route and 100 on the default route. A binding in `sales/orders` with 800 produces `RESOLVE_LOOSENED`. Changing the locked `per` produces `RESOLVE_LOCKED`.
5. Two platform bindings without `environments` require `gwr-rate-limit@1` with `requests` 100 and 50 and the same `per`: one instance with 50, no finding. With `per` 1s and 1m: `RESOLVE_CONFLICT` pointing to both bindings.
6. The `prod` binding forbids `logs-body`. An API using `gwr-message-logging@1` with `includeBody: true` produces `RESOLVE_FORBIDDEN` for `prod` and no finding for `test`; with `includeBody: false`, no finding.
7. A platform binding requires `gwr-message-logging@1` with `includeBody: true`, and `prod-baseline` forbids `logs-body`: `RESOLVE_REQUIRE_FORBID_CONFLICT` naming both bindings, exit code 1. The same holds for a binding in `sales` that forbids a capability of a policy a platform binding requires.
8. `exposure: NotIn [internal]` matches an API without the label and an API with `partner`, but not one with `internal`. `exposure: In [external]` does not match an API without the label. `team: payments` matches exactly like `team: In [payments]`. `gatewright.org/group: Under [sales]` matches APIs in `sales` and `sales/orders`, not in `salesforce`.
9. An API label `cost-center: c42` without a `LabelDefinition` produces no finding and can be selected. With a `LabelDefinition` for `data-class` listing `confidential`, an API label `data-class: confidental` produces `LABEL_VALUE`, and a binding selector `data-class: confidental` produces `SELECTOR_VALUE`.
10. A binding in `sales` with `selector: {}` applies to the APIs of `sales` and `sales/orders`, not to those of `billing`.
11. An API in `sales/orders` with `policy: audit-log` uses the named policy of `sales/orders` if it exists, otherwise that of `sales`, otherwise that of the platform.
12. A team adds `gwr-jwt@1` with `defaultPhase: { request: auth }`: the instance is in phase `auth`, after the `auth` instances of platform bindings. A `phase` in a group binding produces `POLICY_PHASE_OUTSIDE_BINDING` (spec 001).
13. Two instances in phase `custom` with both directions, one from a platform binding and one from the API, run platform first on the request and API first on the response.
14. With the exemption `orders-webhook`, the route chain of `POST /webhooks/payment` in `prod` has `gwr-hmac-signature` at the position of `gwr-client-contract`; the default route still has `gwr-client-contract`. With `--now 2027-07-01`, the route has `gwr-client-contract` again, `validate` reports only `EXEMPTION_EXPIRED` (spec 001) and exits with code 0.
15. An exemption from a binding with `exemptible: false` produces `EXEMPTION_NOT_EXEMPTIBLE`. An exemption in `sales/orders` from a policy that only a binding in `sales` requires produces `EXEMPTION_LEVEL`. An exemption in `sales` for `billing:invoices` produces `EXEMPTION_SCOPE`.
16. A platform binding requires `gwr-header-mutation@1` that removes `x-internal`. An API entry `gwr-header-mutation@1` with `id: add-team-headers` gives two instances in phase `custom`, the platform's first. The same entry without `id` and with a different value for a locked property produces `RESOLVE_LOCKED`.
17. With the binding `sales-jwt-late`, `gwr-jwt` of an API in `sales/orders` is in phase `post-auth`, of an API in `billing` in `auth`, and APIs under `sales` without `gwr-jwt` get none. A second platform binding that places `gwr-jwt` in `pre-auth` for the same API produces `RESOLVE_CONFLICT`; `place` in a group binding produces `POLICY_PHASE_OUTSIDE_BINDING` (spec 001).
18. With the exemption `invoices-incident-logging`, `gwr-message-logging` with `includeBody: true` on `billing:invoices` produces no finding in `prod`. With `--now 2027-01-23`, the instance is missing from the chain, `validate` reports `RESOLVE_ALLOW_EXPIRED` and `EXEMPTION_EXPIRED` as warnings and exits with code 0. Against a binding with `exemptible: false`, the exemption produces `EXEMPTION_NOT_EXEMPTIBLE`.
19. `gwr-contract-rate-limit` requires `client-identity`; replacing `gwr-client-contract` with a replacement that does not provide it produces `RESOLVE_DEPENDENCY` on that route.
20. A binding in `sales` forbids a capability of a policy that a platform binding requires, and a platform exemption skips that policy for the API: `validate` reports `RESOLVE_REQUIRE_FORBID_CONFLICT` with the suffix "from" and the day after the exemption's `expires`.
21. A contract with plan `gold` (`requests: 100`, `200` in `group.prod.yaml`) and `overrides: { requests: 250 }` resolves to 250 in `prod`; with `suspended: true` its status is `suspended`; after `expires` and in an environment it does not list, it is absent.
22. `gwr explain --binding prod-baseline --env prod` lists every matching API and their number.
23. Resolving the same input with the same `--now` twice gives byte-identical `gwr explain --format json --slices` output.
24. Resolution performs no network access and works without Git, as in spec 001.
25. `gwr validate` on the benchmark repository of spec 001, extended with 3 environments, groups three levels deep, 10 platform bindings, 20 group bindings, 5 exemptions and 50 contracts with different expiry dates, still completes in under 2 seconds.
26. With `--now 2027-01-15`, `prod` has the three slices of the example in "Time slices", with boundaries `2027-04-01T00:00:00Z` and `2027-07-01T00:00:00Z`. With `--now 2027-04-01`, there are two slices and the contract of `orders-app` is in neither. A second contract expiring on 2027-03-31 adds no boundary. An API with `sunset: 2027-05-31` and `afterSunset: gone` adds the boundary `2027-06-01T00:00:00Z`; from there on it has `gone: true` and no contracts.
27. An exemption expiring on 2027-06-30 skips a required policy whose configuration the API does not complete: with `--now 2027-01-15`, `validate` reports `RESOLVE_CONFIG` with the suffix "from 2027-07-01" and exits with code 1.
28. An API in `sales/orders` with `gwr-jwt@1` and a route `GET /health` with `drop: [gwr-jwt]`: that route has no `gwr-jwt`; every other route and the default route keep it. `drop: [gwr-client-contract]` where `prod-baseline` requires it produces `RESOLVE_DROP_REQUIRED` for `prod`; `drop: [waf]` without such an API entry produces `RESOLVE_DROP_UNKNOWN`. With a platform requirement `{ category: authentication, oneOf: [gwr-jwt@1] }`, `drop: [gwr-jwt]` produces `RESOLVE_REQUIREMENT_UNMET` on that route.
29. A definition `geo-block` with `requires: [geo-country]` runs before `geo-lookup` with `provides: [geo-country]` in a route chain: `RESOLVE_DEPENDENCY`; after it, no finding. A definition with `requires: [geo-countyr]` produces `DEF_FACT_UNPROVIDED`.
30. A definition `gwr-geo-block`, a platform `Policy` named `gwr-audit`, one with this key in `group.yaml` and an entry with `id: gwr-headers` each produce `POLICY_NAME_RESERVED` at the name. The definitions `gwr-jwt` and `geo-block` produce no finding, and neither does a definition `strict-oas-validation` with the service of `gwr-oas-validation`.
31. For `gwr-ip-allow-list@1`, the values `10.0.0.0/99`, `foo`, `10.1.2.3/8` and `10.1.2.3` in `allow` produce one `POLICY_CONFIG` each, at the value, and `2001:db8::/32` produces none. With `per` marked `x-type: duration`, `per: five minutes` produces `POLICY_CONFIG` in an entry and `PLAN_RATE_LIMIT` in a plan; as the `default` of the definition it produces `DEF_SCHEMA_INVALID`.
32. An `x-merge: min` that a property gets through `$ref` or `allOf` works like one written at the property. Below `anyOf` it produces `DEF_MERGE`, and so do `x-merge: min` and `x-merge: max` for the same property in two branches of `allOf`.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| 001 | the standard policies in the examples get the prefix `gwr-`; `PLAN_RATE_LIMIT`, `PLAN_NO_DEFINITION` and `CONTRACT_OVERRIDE` look for the definition `gwr-rate-limit` instead of `rate-limit`, and so do the descriptions in `group.json` and `contract.json` | adopted; the code follows with the rules for plans and contracts |

## Open questions

None at the moment.
